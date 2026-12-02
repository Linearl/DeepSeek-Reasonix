// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1939-scroll-bounce-trace.test.tsx
//
// tl1939 — 滚底回弹日志增强（纯日志、零行为变更）。
//
// 验收矩阵：
//   A  流式输出 + 用户向下滚到底部竞争回弹：完整采集 5 类关键事件
//      （stream-height-change / auto-follow-trigger / user-scroll-interrupt /
//        at-bottom-flip / bounce-detected），desktop.log 通道（reportFrontendLog）
//      落 warn 且自带 winner 归因与 +Δms 紧凑时序链，单行可还原谁赢了竞争。
//   B  smooth 动画未结卡死竞争：连续 smooth-follow-pending + 高度持续拉大 →
//      触发 smooth-pending-stall 回弹告警（winner=smooth-outstanding-gate）。
//   C  合法用户主动上滚查看历史：记录 user-scroll-interrupt(up) + at-bottom-flip，
//      但零 bounce-detected / 零 warn 误报。
//   D  高频节流与有界采样护栏：50 次流式增高/自动滚底零刷盘 desktop.log，
//      24 条环形缓冲有界，连续中断按 250ms 窗口节流并带 suppressed 计数，
//      连续回弹按 500ms 冷却防暴风雨。
//   E  破坏即红对偶用例：回弹场景缺失任一关键事件或缺少 winner 归因 → 校验必红。
//   F  useReasoningScrollFollow 零行为变更（开关关不挂额外 listener）+
//      开关开下完整打点。

import { JSDOM } from "jsdom";
import { act, useCallback } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { useTranscriptKernel as UseTranscriptKernelFn } from "../lib/useTranscriptKernel";
import { setTranscriptScrollDiagnosticSink } from "../lib/transcriptScrollProbe";
import { drainFrontendLogRing } from "../lib/frontendLog";
import { applyLabFlags } from "../lib/labFlags";
import {
  createScrollBounceTracer,
  type ScrollTraceEventKind,
} from "../lib/scrollBounceTrace";
import { TranscriptTestClock } from "./transcript-test-clock";

let passed = 0;
let failed = 0;
function ok(condition: unknown, label: string): void {
  if (condition) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}
function eq(actual: unknown, expected: unknown, label: string): void {
  const good = actual === expected;
  ok(good, good ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

// ── DOM globals before dynamic hook import ──────────────────────────────
const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.WheelEvent = dom.window.WheelEvent;

// Capture ReportFrontendLog calls routed to desktop.log (Go slog bridge)
type BackendLogCall = { feature: string; level: string; message: string; detail: string };
const backendLogs: BackendLogCall[] = [];
(dom.window as unknown as {
  go?: { main?: { App?: { ReportFrontendLog?: (f: string, l: string, m: string, d: string) => Promise<void> } } };
}).go = {
  main: {
    App: {
      ReportFrontendLog: (feature: string, level: string, message: string, detail: string) => {
        backendLogs.push({ feature, level, message, detail });
        return Promise.resolve();
      },
    },
  },
};

type FrameCallback = (time: number) => void;
let frameCallbacks: FrameCallback[] = [];
globalThis.requestAnimationFrame = (callback: FrameCallback): number => {
  frameCallbacks.push(callback);
  return frameCallbacks.length;
};
globalThis.cancelAnimationFrame = (handle: number): void => {
  frameCallbacks = frameCallbacks.filter((_, index) => index !== handle - 1);
};
function bumpFrame(): void {
  const callbacks = frameCallbacks;
  frameCallbacks = [];
  callbacks.forEach((callback) => callback(0));
}

type ROEntry = { target: Element; contentRect: { width: number; height: number } };
class FakeResizeObserver {
  static all: FakeResizeObserver[] = [];
  private callback: (entries: ROEntry[]) => void;
  private observed = new Set<Element>();
  constructor(callback: (entries: ROEntry[]) => void) {
    this.callback = callback;
    FakeResizeObserver.all.push(this);
  }
  observe(element: Element): void { this.observed.add(element); }
  unobserve(element: Element): void { this.observed.delete(element); }
  disconnect(): void { this.observed.clear(); }
  fire(width: number, height: number): void {
    for (const element of this.observed) this.callback([{ target: element, contentRect: { width, height } }]);
  }
  static fireAll(width: number, height: number): void {
    FakeResizeObserver.all.forEach((observer) => observer.fire(width, height));
  }
  static reset(): void { FakeResizeObserver.all = []; }
}
(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = FakeResizeObserver;

// ── Structured diagnostic collector ─────────────────────────────────────
type RecordedDiag = { type: string; fields: Record<string, unknown> };
const diagnostics: RecordedDiag[] = [];
setTranscriptScrollDiagnosticSink((type, fields) => {
  diagnostics.push({ type, fields });
});

const TRACE_KINDS: readonly ScrollTraceEventKind[] = [
  "stream-height-change",
  "auto-follow-trigger",
  "user-scroll-interrupt",
  "at-bottom-flip",
  "bounce-detected",
];

function validateBounceTimeline(events: readonly RecordedDiag[]): { ok: boolean; missing: string[] } {
  const missing: string[] = [];
  for (const kind of TRACE_KINDS) {
    if (!events.some((e) => e.type === kind)) missing.push(kind);
  }
  const bounce = events.find((e) => e.type === "bounce-detected");
  if (bounce) {
    if (typeof bounce.fields.winner !== "string" || bounce.fields.winner.length === 0) {
      missing.push("bounce.winner");
    }
    if (typeof bounce.fields.timelineSummary !== "string" || bounce.fields.timelineSummary.length === 0) {
      missing.push("bounce.timelineSummary");
    }
  }
  const seqs = events
    .filter((e) => (TRACE_KINDS as readonly string[]).includes(e.type))
    .map((e) => Number(e.fields.seq));
  for (let i = 1; i < seqs.length; i += 1) {
    if (!(seqs[i]! > seqs[i - 1]!)) {
      missing.push("monotonic-seq");
      break;
    }
  }
  return { ok: missing.length === 0, missing };
}

// ── Scroller geometry stub ──────────────────────────────────────────────
type BlockGeom = { top: number; height: number };
const geom = {
  client: 500,
  clientW: 800,
  height: 4000,
  top: 0,
  blocks: {
    "blk-a": { top: 0, height: 1000 },
    "blk-b": { top: 1000, height: 3000 },
  } as Record<string, BlockGeom>,
};
const bottomOf = (): number => Math.max(0, geom.height - geom.client);
const bottomDistance = (): number => bottomOf() - geom.top;
function resetGeom(): void {
  geom.client = 500;
  geom.clientW = 800;
  geom.height = 4000;
  geom.top = 0;
  geom.blocks = {
    "blk-a": { top: 0, height: 1000 },
    "blk-b": { top: 1000, height: 3000 },
  };
}
function growStream(deltaPx: number): void {
  geom.height += deltaPx;
  const lastKey = "blk-b";
  geom.blocks[lastKey] = { top: geom.blocks[lastKey]!.top, height: geom.blocks[lastKey]!.height + deltaPx };
}
function rect(top: number, height: number): DOMRect {
  return { top, bottom: top + height, left: 0, right: geom.clientW, width: geom.clientW, height, x: 0, y: top, toJSON: () => ({}) } as DOMRect;
}

const scrollToCalls: { top: number; behavior: string }[] = [];
const geomBound = new WeakSet<Element>();
let scrollerNode: HTMLDivElement | null = null;
function ensureScrollerStubs(node: HTMLDivElement): void {
  scrollerNode = node;
  if (geomBound.has(node)) return;
  geomBound.add(node);
  for (const key of Object.keys(geom.blocks)) {
    const block = document.createElement("div");
    block.dataset.transcriptBlockKey = key;
    block.getBoundingClientRect = () => rect(geom.blocks[key]!.top - geom.top, geom.blocks[key]!.height);
    node.appendChild(block);
  }
  node.dataset.transcriptBlockCount = String(Object.keys(geom.blocks).length);
  Object.defineProperties(node, {
    clientHeight: { configurable: true, get: () => geom.client },
    clientWidth: { configurable: true, get: () => geom.clientW },
    scrollHeight: { configurable: true, get: () => geom.height },
    scrollTop: {
      configurable: true,
      get: () => geom.top,
      set: (value: number) => { geom.top = value; },
    },
  });
  (node as unknown as Record<string, unknown>).scrollTo = (arg: { top: number; behavior?: string }) => {
    const behavior = String(arg.behavior ?? "auto");
    scrollToCalls.push({ top: arg.top, behavior });
    if (behavior !== "smooth") node.scrollTop = arg.top;
  };
  node.getBoundingClientRect = () => rect(0, geom.client);
}

type HookHandle = ReturnType<typeof UseTranscriptKernelFn>;
let hookRef: { current: HookHandle | null } = { current: null };
let clock = new TranscriptTestClock();

const rootElement = document.getElementById("root")!;
let root: Root | null = null;

const { TranscriptKernelClockContext, useTranscriptKernel } = await import("../lib/useTranscriptKernel");
const { useReasoningScrollFollow } = await import("../lib/useReasoningScrollFollow");

function Harness({ sessionKey, geometryRevision }: { sessionKey: string; geometryRevision: string }) {
  const hook = useTranscriptKernel({ sessionKey, geometryRevision });
  hookRef.current = hook;
  const setScroller = hook.setScroller;
  const bindScroller = useCallback((node: HTMLDivElement | null) => {
    if (node) ensureScrollerStubs(node);
    setScroller(node);
  }, [setScroller]);
  return <div ref={bindScroller} />;
}

async function mount(sessionKey: string): Promise<void> {
  hookRef.current = null;
  scrollerNode = null;
  const container = document.createElement("div");
  rootElement.appendChild(container);
  root = createRoot(container);
  await act(async () => {
    root!.render(<TranscriptKernelClockContext.Provider value={clock}>
      <Harness key={sessionKey} sessionKey={sessionKey} geometryRevision="rev-1" />
    </TranscriptKernelClockContext.Provider>);
  });
}
async function unmount(): Promise<void> {
  await act(async () => { root?.unmount(); });
  root = null;
  hookRef.current = null;
  scrollerNode = null;
}
function flushAll(): void {
  let guard = 0;
  while (clock.frames.size > 0 && guard < 32) {
    clock.flushFrames();
    guard += 1;
  }
}
async function flushAllAct(): Promise<void> {
  await act(async () => {
    flushAll();
  });
}

process.stdout.write("\n[tl1939] scroll bounce diagnostic trace (pure logging, zero behavior change)\n");

// ── A: 流式输出 + 用户向下滚到底部竞争回弹 — 完整还原竞争时序 ──────────
let capturedBounceEvents: RecordedDiag[] = [];
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  backendLogs.length = 0;
  scrollToCalls.length = 0;
  drainFrontendLogRing();
  applyLabFlags({ smoothScrollFollow: true });

  await mount("tl1939-a");
  await flushAllAct();
  await act(async () => { FakeResizeObserver.fireAll(geom.clientW, geom.client); });
  await flushAllAct();
  // Arrive at initial bottom so we start pinned.
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  eq(bottomDistance(), 0, "A: starts pinned at bottom");
  eq(hookRef.current!.kernel.intent, "tail", "A: initial intent is tail");

  // Step 1 (+20ms): streaming grows content by +240px; settle triggers smooth follow.
  clock.advance(20);
  bumpFrame();
  growStream(240);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  await flushAllAct();
  eq(hookRef.current!.writer.smoothFollowPending, true, "A: smooth follow animation in-flight");

  // Step 2 (+30ms): user scrolls DOWN (deltaY > 0) trying to reach bottom ->
  // interrupts in-flight smooth animation mid-flight and arms 320ms gesture lease.
  clock.advance(30);
  bumpFrame();
  await act(async () => {
    scrollerNode!.dispatchEvent(new dom.window.WheelEvent("wheel", { deltaY: 120, bubbles: true }));
  });
  eq(hookRef.current!.writer.smoothFollowPending, false, "A: downward wheel interrupted smooth animation");

  // Step 3 (+40ms): user wheel moves to the then-bottom (atBottom=true), then
  // streaming appends another +180px while the 320ms gesture lease is still active,
  // and trailing scroll momentum lands short of the grown floor -> intent flips tail -> reader!
  clock.advance(40);
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  eq(hookRef.current!.kernel.intent, "tail", "A: wheel reaches bottom and stays tail");

  clock.advance(30);
  bumpFrame();
  growStream(180);
  geom.top += 20; // trailing downward momentum, still 160px short of new floor
  await act(async () => { hookRef.current!.onScroll(); });
  eq(hookRef.current!.kernel.intent, "reader", "A: existing behavior unchanged (intent demoted to reader during lease)");

  capturedBounceEvents = [...diagnostics];
  const validation = validateBounceTimeline(capturedBounceEvents);
  ok(validation.ok, `A: all 5 trace event classes + winner + timeline captured (${validation.missing.join(",") || "complete"})`);

  const demoteBounce = capturedBounceEvents.find(
    (e) => e.type === "bounce-detected" && e.fields.bounceKind === "tail-demoted-after-growth",
  );
  ok(demoteBounce != null, "A: tail-demoted-after-growth bounce recorded");
  eq(demoteBounce?.fields.winner, "stream-height-growth+downward-gesture-lease",
    "A: bounce winner accurately attributes stream-height-growth+downward-gesture-lease");

  const downwardInterruptBounce = capturedBounceEvents.find(
    (e) => e.type === "bounce-detected" && e.fields.bounceKind === "downward-wheel-interrupt-stall",
  );
  ok(downwardInterruptBounce != null, "A: downward-wheel-interrupt-stall bounce recorded");
  eq(downwardInterruptBounce?.fields.winner, "downward-wheel-interrupt",
    "A: downward wheel interrupt bounce attributes downward-wheel-interrupt");

  const ringLines = drainFrontendLogRing();
  const warnBackend = backendLogs.filter((l) => l.feature === "scroll-follow" && l.level === "warn");
  ok(warnBackend.length >= 2, `A: desktop.log receives warn bounce reports (count=${warnBackend.length})`);
  const demoteLog = warnBackend.find((l) => l.detail.includes("bounce=tail-demoted-after-growth"));
  ok(demoteLog != null && demoteLog.detail.includes("winner=stream-height-growth+downward-gesture-lease") && demoteLog.detail.includes("timeline=["),
    "A: single desktop.log warn line carries winner and compact +Δms timeline");
  ok(ringLines.some((line) => line.includes("[frontend:scroll-follow] scroll bounce detected") && line.includes("timeline=[")),
    "A: local frontendLog ring holds the same bounce timeline evidence");

  process.stdout.write(`  SAMPLE_LOG  ${demoteLog?.detail}\n`);

  await unmount();
  applyLabFlags({});
}

// ── B: smooth 动画挂起未结 + 持续流式增长 → smooth-pending-stall ────────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  backendLogs.length = 0;
  drainFrontendLogRing();
  applyLabFlags({ smoothScrollFollow: true });

  await mount("tl1939-b");
  await flushAllAct();
  await act(async () => { FakeResizeObserver.fireAll(geom.clientW, geom.client); });
  await flushAllAct();
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });

  // Initial smooth follow trigger (settles prior arrival and launches new target)
  clock.advance(16);
  bumpFrame();
  growStream(100);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  await flushAllAct();

  // Simulate stalled smooth animation (scrollTop never advances while height grows 4x)
  for (let i = 0; i < 4; i += 1) {
    clock.advance(50);
    bumpFrame();
    growStream(80);
    await act(async () => { hookRef.current!.commitViewportGeometry(); });
    await flushAllAct();
  }

  const stallBounce = diagnostics.find(
    (e) => e.type === "bounce-detected" && e.fields.bounceKind === "smooth-pending-stall",
  );
  ok(stallBounce != null, "B: smooth-pending-stall bounce detected when outstanding gate stalls");
  eq(stallBounce?.fields.winner, "smooth-outstanding-gate", "B: winner attributes smooth-outstanding-gate");
  const pendingCount = diagnostics.filter(
    (e) => e.type === "auto-follow-trigger" && e.fields.outcome === "smooth-follow-pending",
  ).length;
  ok(pendingCount >= 3, `B: auto-follow-trigger logs each smooth-follow-pending skip (count=${pendingCount})`);

  await unmount();
  applyLabFlags({});
}

// ── C: 合法用户主动上滚查看历史 → 绝不误报回弹 ──────────────────────────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  backendLogs.length = 0;
  drainFrontendLogRing();
  applyLabFlags({ smoothScrollFollow: true });

  await mount("tl1939-c");
  await flushAllAct();
  await act(async () => { FakeResizeObserver.fireAll(geom.clientW, geom.client); });
  await flushAllAct();
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });

  // Streaming grows, then user intentionally scrolls UP (deltaY < 0) to read history.
  clock.advance(20);
  bumpFrame();
  growStream(100);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  await flushAllAct();

  clock.advance(20);
  bumpFrame();
  await act(async () => {
    scrollerNode!.dispatchEvent(new dom.window.WheelEvent("wheel", { deltaY: -160, bubbles: true }));
  });
  bumpFrame();
  geom.top -= 240;
  await act(async () => { hookRef.current!.onScroll(); });
  eq(hookRef.current!.kernel.intent, "reader", "C: upward wheel cleanly demotes to reader");

  const falseBounces = diagnostics.filter((e) => e.type === "bounce-detected");
  eq(falseBounces.length, 0, "C: intentional upward reader scroll emits zero bounce-detected events");
  const falseWarns = backendLogs.filter((l) => l.feature === "scroll-follow" && l.level === "warn");
  eq(falseWarns.length, 0, "C: intentional upward reader scroll emits zero desktop.log warn lines");

  await unmount();
  applyLabFlags({});
}

// ── D: 高频节流与有界采样护栏 ───────────────────────────────────────────
{
  let fakeNow = 10_000;
  const reported: { feature: string; message: string; detail?: string; level?: string }[] = [];
  const diagStream: { type: string; fields: Record<string, unknown> }[] = [];
  const tracer = createScrollBounceTracer({
    now: () => fakeNow,
    ringCapacity: 24,
    transitionThrottleMs: 250,
    bounceCooldownMs: 500,
    reportLog: (feature, message, detail, level) => reported.push({ feature, message, detail, level }),
    recordDiagnostic: (type, fields) => diagStream.push({ type, fields }),
  });

  // 50 rapid streaming height changes + 50 auto-follow triggers in 100ms
  let h = 1000;
  for (let i = 0; i < 50; i += 1) {
    fakeNow += 2;
    h += 20;
    tracer.observeHeight({ scrollTop: h - 500, scrollHeight: h, clientHeight: 500 }, "hook.scroll");
    tracer.recordAutoFollow({
      source: "writer.instant-tail",
      outcome: "accepted",
      geometry: { scrollTop: h - 500, scrollHeight: h, clientHeight: 500 },
      intent: "tail",
    });
  }
  eq(reported.length, 0, "D: high-frequency stream-height-change & auto-follow-trigger emit 0 desktop.log IPC lines");
  eq(tracer.peekEvents().length, 24, "D: in-memory ring stays strictly bounded at capacity=24");

  // 20 rapid wheel interrupts inside 250ms throttle window -> only 1 desktop.log info line,
  // followed by suppressed=19 after window expires.
  for (let i = 0; i < 20; i += 1) {
    fakeNow += 5;
    tracer.recordUserInterrupt({
      source: "hook.wheel",
      deltaY: -60,
      wasAnimating: false,
      geometry: { scrollTop: h - 560, scrollHeight: h, clientHeight: 500 },
      userGesture: true,
      intent: "tail",
    });
  }
  eq(reported.length, 1, "D: 20 rapid wheel interrupts inside 250ms throttled to 1 desktop.log line");
  fakeNow += 300;
  tracer.recordUserInterrupt({
    source: "hook.wheel",
    deltaY: -60,
    wasAnimating: false,
    geometry: { scrollTop: h - 620, scrollHeight: h, clientHeight: 500 },
    userGesture: true,
    intent: "tail",
  });
  eq(reported.length, 2, "D: next interrupt after 250ms window flushes");
  ok(reported[1]?.detail?.includes("suppressed=19"), `D: flushed interrupt carries suppressed=19 (${reported[1]?.detail})`);

  // Rapid bounce storm inside 500ms cooldown -> only 1 warn line
  reported.length = 0;
  fakeNow += 2000; // expire prior upward wheel
  tracer.observeHeight({ scrollTop: h - 500, scrollHeight: h + 100, clientHeight: 500 }, "hook.scroll");
  for (let i = 0; i < 6; i += 1) {
    fakeNow += 20;
    tracer.recordAtBottomFlip({
      source: "kernel.observe-scroll",
      geometry: { scrollTop: h - 500, scrollHeight: h + 100, clientHeight: 500 },
      prevIntent: "tail",
      nextIntent: "reader",
      prevAtBottom: true,
      nextAtBottom: false,
      displaced: false,
      userGesture: true,
    });
  }
  const bounceWarns = reported.filter((r) => r.level === "warn");
  eq(bounceWarns.length, 1, "D: repeated bounces inside 500ms cooldown throttled to 1 warn log");
}

// ── E: 破坏即红对偶用例 — 缺失任一关键事件或缺少 winner 归因即红 ─────────
{
  const baseline = validateBounceTimeline(capturedBounceEvents);
  eq(baseline.ok, true, "E: baseline captured bounce timeline passes completeness gate");

  for (const droppedKind of TRACE_KINDS) {
    const sabotaged = capturedBounceEvents.filter((e) => e.type !== droppedKind);
    const result = validateBounceTimeline(sabotaged);
    eq(result.ok, false, `E (fail-on-break): dropping ${droppedKind} trips completeness gate`);
    ok(result.missing.includes(droppedKind), `E (fail-on-break): missing report names ${droppedKind}`);
  }

  const noWinner = capturedBounceEvents.map((e) =>
    e.type === "bounce-detected" ? { type: e.type, fields: { ...e.fields, winner: "" } } : e,
  );
  const noWinnerResult = validateBounceTimeline(noWinner);
  eq(noWinnerResult.ok, false, "E (fail-on-break): missing winner attribution trips completeness gate");
  ok(noWinnerResult.missing.includes("bounce.winner"), "E (fail-on-break): missing report names bounce.winner");
}

// ── F: useReasoningScrollFollow 零行为变更（铁律 2）+ 开态打点 ───────────
{
  diagnostics.length = 0;
  const proto = dom.window.HTMLElement.prototype as unknown as Record<string, unknown>;
  const origAdd = proto.addEventListener as typeof HTMLElement.prototype.addEventListener;
  const armedListeners: { target: HTMLElement; type: string }[] = [];
  proto.addEventListener = function spy(
    this: HTMLElement,
    type: string,
    listener: EventListenerOrEventListenerObject,
    options?: AddEventListenerOptions | boolean,
  ) {
    armedListeners.push({ target: this, type });
    return origAdd.call(this, type, listener, options);
  } as typeof HTMLElement.prototype.addEventListener;

  function ReasoningHarness({ content, active }: { content: string; active: boolean }) {
    const [ref, onScroll] = useReasoningScrollFollow(content, active);
    return <div ref={ref} onScroll={onScroll} data-testid="reasoning-scroller" />;
  }

  applyLabFlags({ smoothScrollFollow: false });
  const container = document.createElement("div");
  rootElement.appendChild(container);
  const rRoot = createRoot(container);
  await act(async () => {
    rRoot.render(<ReasoningHarness content="chunk-1" active={true} />);
  });
  const el = container.querySelector<HTMLDivElement>("[data-testid='reasoning-scroller']")!;
  const offGestureListeners = armedListeners.filter(
    (entry) => entry.target === el && (entry.type === "wheel" || entry.type === "touchstart" || entry.type === "pointerdown"),
  );
  eq(offGestureListeners.length, 0, "F: smoothScrollFollow=false arms zero extra gesture listeners on reasoning pane");

  // Switch on and verify height change + smooth follow trace
  armedListeners.length = 0;
  diagnostics.length = 0;
  await act(async () => { applyLabFlags({ smoothScrollFollow: true }); });
  let rHeight = 300;
  let rTop = 0;
  Object.defineProperties(el, {
    clientHeight: { configurable: true, get: () => 200 },
    scrollHeight: { configurable: true, get: () => rHeight },
    scrollTop: { configurable: true, get: () => rTop, set: (v: number) => { rTop = v; } },
  });
  (el as unknown as Record<string, unknown>).scrollTo = (arg: { top: number; behavior?: string }) => {
    if (arg.behavior !== "smooth") rTop = arg.top;
  };
  await act(async () => {
    rRoot.render(<ReasoningHarness content="chunk-2" active={true} />);
  });
  rHeight = 520;
  await act(async () => {
    rRoot.render(<ReasoningHarness content="chunk-3" active={true} />);
  });
  ok(diagnostics.some((d) => d.type === "stream-height-change" && d.fields.source === "reasoning.layout"),
    "F: reasoning pane records stream-height-change during streaming");
  ok(diagnostics.some((d) => d.type === "auto-follow-trigger" && d.fields.source === "reasoning.follower"),
    "F: reasoning pane records auto-follow-trigger when smooth follow starts");

  await act(async () => { rRoot.unmount(); });
  proto.addEventListener = origAdd;
  applyLabFlags({});
}

process.stdout.write(`\n[tl1939] passed=${passed} failed=${failed}\n`);
if (failed > 0) process.exit(1);
