// Coalesces text/reasoning stream deltas into one flush per animation frame.
// Non-text events must drain() first so causal ordering is preserved.
//
// A best-effort timer backs up rAF when frame callbacks pause but the JS task
// queue still runs, as can happen in a throttled or occluded WebView. It is not
// a main-thread watchdog: browser timer throttling and long tasks can delay
// both callbacks. Whichever callback runs first flushes and cancels the other,
// preserving one-flush-per-frame behavior while frames are being produced.

type Flush<T> = (batch: T[]) => void;

export interface BatchHandle<T> {
  push: (item: T) => void;
  drain: () => void;
  cancel: () => void;
  size: () => number;
}

export interface LatestHandle<T> {
  push: (value: T) => void;
  drain: () => void;
  cancel: () => void;
}

export interface SignalHandle {
  schedule: () => void;
  drain: () => void;
  cancel: () => void;
}

// Request the fallback after 200ms. Timers are minimum-delay only, so a
// throttled WebView or blocked task queue can deliver it later.
const STALL_TIMEOUT_MS = 200;

function createFrameRunner(run: () => void) {
  let scheduled: number | null = null; // rAF id; 1 = microtask fallback (no rAF)
  let stallTimer: ReturnType<typeof setTimeout> | null = null;
  // Microtask token prevents a canceled microtask fallback from still firing.
  let generation = 0;

  const clearScheduled = () => {
    if (scheduled !== null && scheduled !== 1 && typeof cancelAnimationFrame !== "undefined") {
      cancelAnimationFrame(scheduled);
    }
    scheduled = null;
  };

  const clearStallTimer = () => {
    if (stallTimer !== null) {
      clearTimeout(stallTimer);
      stallTimer = null;
    }
  };

  const fire = (expectedGen: number) => {
    if (expectedGen !== generation) return;
    clearScheduled();
    clearStallTimer();
    run();
  };

  return {
    arm() {
      if (scheduled !== null) return;
      const gen = generation;
      if (typeof requestAnimationFrame !== "undefined") {
        scheduled = requestAnimationFrame(() => fire(gen));
      } else {
        // No rAF (SSR / JSDOM) — fall back to a microtask.
        scheduled = 1;
        Promise.resolve().then(() => fire(gen));
      }
      if (stallTimer === null && typeof setTimeout !== "undefined") {
        stallTimer = setTimeout(() => fire(gen), STALL_TIMEOUT_MS);
      }
    },
    clear() {
      generation += 1;
      clearScheduled();
      clearStallTimer();
    },
  };
}

export function createRafBatch<T>(flush: Flush<T>): BatchHandle<T> {
  let buffer: T[] = [];
  const run = () => {
    // Snapshot + clear before flushing so a re-entrant push() lands next frame.
    const out = buffer;
    buffer = [];
    if (out.length > 0) flush(out);
  };
  const frame = createFrameRunner(run);

  return {
    push(item: T) {
      buffer.push(item);
      frame.arm();
    },
    drain() {
      frame.clear();
      run();
    },
    cancel() {
      frame.clear();
      buffer = [];
    },
    size() {
      return buffer.length;
    },
  };
}

// tl2117: 覆盖型帧级批刷原语（最新状态快照/进度类 Wails 事件通道共用）。
// 同帧高频到达只保留最后一次值，每帧至多 flush 一次；无 rAF（SSR/未绑定 rAF 的
// JSDOM 测试）自动退化到微任务合并，与 createRafBatch 保持同一节拍与 200ms 后台兜底。
export function createRafLatest<T>(flush: (latest: T) => void): LatestHandle<T> {
  let hasLatest = false;
  let latest!: T;
  const run = () => {
    if (!hasLatest) return;
    const value = latest;
    hasLatest = false;
    flush(value);
  };
  const frame = createFrameRunner(run);

  return {
    push(value: T) {
      latest = value;
      hasLatest = true;
      frame.arm();
    },
    drain() {
      frame.clear();
      run();
    },
    cancel() {
      frame.clear();
      hasLatest = false;
    },
  };
}

// tl2117: 无载荷帧级信号合流（store 订阅广播 / window.resize 等仅通知「已脏」的场景）。
export function createRafSignal(flush: () => void): SignalHandle {
  let dirty = false;
  const run = () => {
    if (!dirty) return;
    dirty = false;
    flush();
  };
  const frame = createFrameRunner(run);

  return {
    schedule() {
      dirty = true;
      frame.arm();
    },
    drain() {
      frame.clear();
      run();
    },
    cancel() {
      frame.clear();
      dirty = false;
    },
  };
}

// tl2118 面 2（App.tsx window.resize）：帧级批刷 + 值相等守卫。
// 拖窗缩放每像素触发多次 resize 时合流为每帧至多一次 state 写入；宽高未变时
// 直接跳过 setter 调用（避免 React 触发试探重渲），卸载时自动取消挂起帧。
export function bindCoalescedWindowResize(
  setWidth: (value: number) => void,
  setHeight: (value: number) => void,
): () => void {
  if (typeof window === "undefined") return () => {};
  let lastWidth = window.innerWidth;
  let lastHeight = window.innerHeight;
  const signal = createRafSignal(() => {
    const nextWidth = window.innerWidth;
    const nextHeight = window.innerHeight;
    if (nextWidth !== lastWidth) {
      lastWidth = nextWidth;
      setWidth(nextWidth);
    }
    if (nextHeight !== lastHeight) {
      lastHeight = nextHeight;
      setHeight(nextHeight);
    }
  });
  const onResize = () => signal.schedule();
  window.addEventListener("resize", onResize);
  return () => {
    window.removeEventListener("resize", onResize);
    signal.cancel();
  };
}
