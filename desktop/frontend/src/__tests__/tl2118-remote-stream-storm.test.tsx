// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2118-remote-stream-storm.test.tsx
//
// tl2118（实号 tl2118）头号修复面（lib/useRemoteSession.ts:538）双确定性验收 harness：
//
//  1. 远端高 TPS 流式渲染计数实测（场景 A）：
//     经真实 remote-tab:<id>:event 通道跨 4 个 rAF 帧分独立事件任务派发 120 发
//     reasoning/text 增量（每帧 30 发，真实复现 Wails IPC 逐事件投递节奏）。
//     - 修前（逐事件直调 setTranscript，无 streamDeltaBatch、无 liveStore 隔离）：
//       每发 delta 触发一次宿主全树渲染（~120 次宿主渲染 + ~120 次 liveStore 通知）。
//     - 修后（createRafBatch + coalesceStreamDeltas + liveStore 局部订阅）：
//       宿主渲染骤降（降幅 >= 80%，目标 -70%~-85%），liveStore 按帧合流通知（~4 次），
//       全部 120 段文本与 reasoning→text 边界语义逐字无损。
//
//  2. 远端 tool 事件风暴 × 大会话慢渲染 React #185 确定性复现（场景 B，照 tl2100 形态）：
//     commit 窗口（useLayoutEffect）经真实 remote-tab:<id>:event 派发 120 发
//     tool_dispatch，配合 64 个 busy-wait 叶子模拟慢渲染。
//     - 修前（破坏即红）：~53 轮撞线抛 #185（Maximum update depth exceeded），root 卸载。
//     - 修后（settle-paced bump）：零 #185，121 发 tool 卡全入账，风暴后树仍存活可渲染。
//
//  3. 混合因果序 + 离散单发语义零变化（场景 C）：
//     reasoning → text → tool_dispatch → text → turn_done 严格保序（非流式前 drain），
//     离散事件首个立即渲染（settle-paced 首发零延迟）。

import { JSDOM } from "jsdom";
import { act, useLayoutEffect, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import type { AppBindings } from "../lib/bridge";
import type { WireEvent } from "../lib/types";
import { useRemoteSession, type RemoteSessionApi } from "../lib/useRemoteSession";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function flushTask(ms = 0): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.localStorage = dom.window.localStorage;

// 可控 rAF 队列（在场景 A/C 精确控制帧边界；场景 B 切回 real timer rAF）。
let manualRafMode = false;
let nextRafId = 1;
const rafQueue = new Map<number, FrameRequestCallback>();

function installRafBridge() {
  const schedule = (cb: FrameRequestCallback): number => {
    if (manualRafMode) {
      const id = nextRafId++;
      rafQueue.set(id, cb);
      return id;
    }
    return setTimeout(() => cb(performance.now()), 16) as unknown as number;
  };
  const cancel = (id: number): void => {
    if (rafQueue.has(id)) {
      rafQueue.delete(id);
      return;
    }
    clearTimeout(id);
  };
  globalThis.requestAnimationFrame = schedule;
  globalThis.cancelAnimationFrame = cancel;
  dom.window.requestAnimationFrame = schedule;
  dom.window.cancelAnimationFrame = cancel;
}

function flushOneRafFrame() {
  const entries = [...rafQueue.entries()];
  rafQueue.clear();
  for (const [, cb] of entries) cb(performance.now());
}

installRafBridge();

const channelHandlers = new Map<string, Set<(payload: unknown) => void>>();
function emitChannel(name: string, payload: unknown) {
  for (const cb of [...(channelHandlers.get(name) ?? [])]) cb(payload);
}

window.runtime = {
  EventsOn: (name: string, cb: (payload: unknown) => void) => {
    let set = channelHandlers.get(name);
    if (!set) {
      set = new Set();
      channelHandlers.set(name, set);
    }
    set.add(cb);
    return () => {
      set?.delete(cb);
    };
  },
  BrowserOpenURL: () => {},
};

const authoritativeStatus = {
  running: true,
  label: "Remote-Model",
  plan: false,
  toolApprovalMode: "ask",
  goal: "",
};

const appBindingsMock = {
  RemoteTabSnapshot: async () => ({
    history: [],
    checkpoints: [],
    commands: [],
    status: authoritativeStatus,
  }),
  RemoteTabStatus: async () => ({
    ...authoritativeStatus,
    running: false,
  }),
  ReplayRemoteTabPrompts: async () => [],
  SetActiveTab: async () => true,
  GetRuntimeStateSnapshot: async () => null,
} as unknown as AppBindings;

window.go = {
  main: {
    App: new Proxy(appBindingsMock, {
      get(target, prop) {
        if (typeof prop !== "string") return undefined;
        return (target as unknown as Record<string, unknown>)[prop] ?? (async () => undefined);
      },
    }),
  },
};

async function waitHydrated(getSession: () => RemoteSessionApi | undefined): Promise<void> {
  for (let i = 0; i < 60 && !getSession()?.hydrated; i += 1) {
    await act(async () => {
      await flushTask(10);
    });
  }
}

console.log("\ntl2118 remote session stream batching & tool storm (#185)");

// ── 场景 A：远端高 TPS 流式渲染计数实测（4 帧 × 30 delta = 120 delta） ────────
{
  manualRafMode = true;
  rafQueue.clear();

  const tabId = "tab-remote-stream-bench";
  const channel = `remote-tab:${tabId}:event`;
  let session: RemoteSessionApi | undefined;
  let hostRenders = 0;
  let liveBubbleRenders = 0;
  let liveNotifications = 0;

  function LiveBubble({ liveStore }: { liveStore: RemoteSessionApi["liveStore"] }) {
    liveBubbleRenders += 1;
    const live = useSyncExternalStore(
      (listener) => liveStore.subscribe(tabId, listener),
      () => liveStore.getSnapshot(tabId),
    );
    return <span data-live-text={live?.text ?? ""} data-live-reasoning={live?.reasoning ?? ""} />;
  }

  function StreamHost() {
    hostRenders += 1;
    session = useRemoteSession(tabId, "ready");
    return <LiveBubble liveStore={session.liveStore} />;
  }

  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);

  await act(async () => {
    root.render(<StreamHost />);
  });
  await waitHydrated(() => session);
  ok(session?.hydrated === true, "A0 remote session hydrated before stream benchmark");

  const offCount = session!.liveStore.subscribe(tabId, () => {
    liveNotifications += 1;
  });

  // 先点火一次 turn_started 让会话进入运行态，再开始计流式渲染基线。
  await act(async () => {
    emitChannel(channel, { kind: "turn_started", turnId: "turn-stream-1" } satisfies WireEvent);
    await flushTask(0);
  });

  const hostRendersBefore = hostRenders;
  const bubbleRendersBefore = liveBubbleRenders;
  liveNotifications = 0;

  // 模拟真实 Wails IPC：4 帧 × 每帧 30 个独立事件宏任务（15 reasoning + 15 text，
  // 含 reasoning→text 边界切换），总计 120 个流式 delta。
  const FRAMES = 4;
  const DELTAS_PER_FRAME = 30;
  const TOTAL_DELTAS = FRAMES * DELTAS_PER_FRAME;
  let expectedReasoning = "";
  let expectedText = "";

  // 关掉 act 警告噪音（真实异步事件宏任务到达形态）。
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
  for (let f = 0; f < FRAMES; f += 1) {
    for (let j = 0; j < DELTAS_PER_FRAME; j += 1) {
      const idx = f * DELTAS_PER_FRAME + j;
      const isReasoning = idx < 30;
      const chunk = isReasoning ? `r${idx}.` : `t${idx}.`;
      if (isReasoning) expectedReasoning += chunk;
      else expectedText += chunk;
      // 独立事件宏任务模拟每条 Wails EventsEmit 回调（用 setImmediate 避免
      // Windows setTimeout(0) ~15.6ms 粒度跨出 200ms rAF stall 兜底窗口）
      await new Promise<void>((resolve) => {
        setImmediate(() => {
          emitChannel(
            channel,
            isReasoning
              ? ({ kind: "reasoning", reasoning: chunk } satisfies WireEvent)
              : ({ kind: "text", text: chunk } satisfies WireEvent),
          );
          resolve();
        });
      });
    }
    // 推进一帧 rAF，让合流批刷新上屏
    flushOneRafFrame();
    await flushTask(0);
  }
  await flushTask(10);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

  const hostRenderDelta = hostRenders - hostRendersBefore;
  const bubbleRenderDelta = liveBubbleRenders - bubbleRendersBefore;
  const finalLive = session!.liveStore.getSnapshot(tabId);
  const reductionPct = (((TOTAL_DELTAS - hostRenderDelta) / TOTAL_DELTAS) * 100).toFixed(1);

  process.stdout.write(
    `  [METRIC:remote-stream] deltas=${TOTAL_DELTAS} frames=${FRAMES} hostRenders=${hostRenderDelta} bubbleRenders=${bubbleRenderDelta} liveNotifications=${liveNotifications} hostReduction=${reductionPct}%\n`,
  );

  // 目标：流式 delta 合流 + liveStore 隔离后，宿主渲染降幅 >= 80%（需求 -70%~-85%+），
  // 且 liveStore 通知折叠到每帧一次级（<= FRAMES * 2）。
  ok(
    hostRenderDelta <= Math.floor(TOTAL_DELTAS * 0.2),
    `A1 host renders collapsed by >=80% under ${TOTAL_DELTAS} remote stream deltas (hostRenders=${hostRenderDelta}, reduction=${reductionPct}%)`,
  );
  ok(
    liveNotifications > 0 && liveNotifications <= FRAMES * 2,
    `A2 liveStore notifications coalesced to frame cadence (notifications=${liveNotifications} <= ${FRAMES * 2})`,
  );
  ok(
    finalLive?.reasoning === expectedReasoning && finalLive?.reasoningComplete === true,
    `A3 all reasoning deltas preserved in order and completed at text boundary (len=${finalLive?.reasoning.length ?? 0}/${expectedReasoning.length})`,
  );
  ok(
    finalLive?.text === expectedText,
    `A4 all text deltas preserved verbatim without loss (len=${finalLive?.text.length ?? 0}/${expectedText.length})`,
  );

  offCount();
  await act(async () => root.unmount());
  container.remove();
  manualRafMode = false;
}

// ── 场景 C：流式与非流式混合因果序 + 离散首事件零延迟 ────────────────────────
{
  manualRafMode = true;
  rafQueue.clear();

  const tabId = "tab-remote-causal";
  const channel = `remote-tab:${tabId}:event`;
  let session: RemoteSessionApi | undefined;

  function CausalHost() {
    session = useRemoteSession(tabId, "ready");
    return null;
  }

  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);

  await act(async () => {
    root.render(<CausalHost />);
  });
  await waitHydrated(() => session);

  // 1. 派发未 flush 的 text delta，然后立刻派发非流式 tool_dispatch（不手动推 rAF）
  //    期望：tool_dispatch 到达前自动 drain textBatch，不丢前置文本且严格保因果序。
  await act(async () => {
    emitChannel(channel, { kind: "turn_started", turnId: "turn-causal-1" } satisfies WireEvent);
    emitChannel(channel, { kind: "text", text: "before-tool-1 " } satisfies WireEvent);
    emitChannel(channel, { kind: "text", text: "before-tool-2" } satisfies WireEvent);
    emitChannel(channel, {
      kind: "tool_dispatch",
      tool: { id: "causal-tool-1", name: "read_file", args: '{"path":"a.ts"}', readOnly: true },
    } satisfies WireEvent);
    await flushTask(0);
  });

  const itemsAfterTool = session?.transcript.items ?? [];
  const hasToolCard = itemsAfterTool.some((it) => it.kind === "tool" && it.id === "causal-tool-1");
  const hasBeforeText =
    itemsAfterTool.some((it) => it.kind === "assistant" && it.text.includes("before-tool-1 before-tool-2")) ||
    (session?.liveStore.getSnapshot(tabId)?.text ?? "").includes("before-tool-1 before-tool-2");
  ok(hasToolCard, "C1 discrete tool_dispatch renders immediately (leading-edge settle-paced)");
  ok(hasBeforeText, "C2 pending stream deltas drain before non-stream tool_dispatch (causal ordering preserved)");

  // 2. tool 之后继续流式 text，随后收到 message 结算帧（无额外 rAF）：
  //    message 到达前必须先 drain 待刷 textBatch，否则 live.text 未拼齐就被结算。
  await act(async () => {
    emitChannel(channel, { kind: "text", text: "after-tool-" } satisfies WireEvent);
    emitChannel(channel, { kind: "text", text: "tail" } satisfies WireEvent);
    emitChannel(channel, { kind: "message" } satisfies WireEvent);
    await flushTask(0);
  });
  const itemsAfterMessage = session?.transcript.items ?? [];
  const tailPreserved = itemsAfterMessage.some(
    (it) => it.kind === "assistant" && it.text.includes("after-tool-tail"),
  );
  ok(tailPreserved, "C3 trailing stream deltas drain before message settlement without dropping text");

  await act(async () => root.unmount());
  container.remove();
  manualRafMode = false;
}

// ── 场景 B：远端 tool 事件风暴 × 慢渲染 React #185 确定性复现（照 tl2100） ─────
{
  manualRafMode = false;
  rafQueue.clear();

  const tabId = "tab-remote-storm";
  const channel = `remote-tab:${tabId}:event`;
  const LEAVES = 64;
  const BUSY_PER_LEAF_MS = 0.3;
  const STORM_EVENTS = 120;

  let session: RemoteSessionApi | undefined;
  let renderCount = 0;
  let stormRemaining = 0;
  let uncaught: unknown = undefined;

  function busyWait(ms: number): void {
    const end = performance.now() + ms;
    while (performance.now() < end) { /* 模拟大会话单次渲染耗时 */ }
  }

  function Leaf({ i }: { i: number }) {
    busyWait(BUSY_PER_LEAF_MS);
    return <span data-leaf={i} />;
  }

  function StormProbe() {
    session = useRemoteSession(tabId, "ready");
    renderCount += 1;
    const leaves = [];
    for (let i = 0; i < LEAVES; i += 1) leaves.push(<Leaf key={i} i={i} />);
    useLayoutEffect(() => {
      if (stormRemaining <= 0 || uncaught !== undefined) return;
      const i = STORM_EVENTS - stormRemaining;
      stormRemaining -= 1;
      emitChannel(channel, {
        kind: "tool_dispatch",
        tool: { id: `remote-storm-${i}`, name: "read_file", args: `{"path":"r/${i}.txt"}`, readOnly: true },
      } satisfies WireEvent);
    });
    return <div>{leaves}</div>;
  }

  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl, {
    onUncaughtError(error) {
      if (uncaught === undefined) uncaught = error;
    },
  });

  await act(async () => {
    root.render(<StormProbe />);
  });
  await waitHydrated(() => session);
  ok(session?.hydrated === true, "B0 remote storm probe hydrated");

  const renderCountAtMount = renderCount;
  const itemsAtMount = session?.transcript.items.length ?? 0;

  const realConsoleError = console.error;
  console.error = () => {};
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;

  let uncaughtTask: unknown = undefined;
  const onUncaughtTask = (err: unknown) => {
    if (uncaughtTask === undefined) uncaughtTask = err;
  };
  process.on("uncaughtException", onUncaughtTask);

  stormRemaining = STORM_EVENTS;
  emitChannel(channel, {
    kind: "tool_dispatch",
    tool: { id: "remote-storm-kickoff", name: "read_file", args: '{"path":"kickoff.txt"}', readOnly: true },
  } satisfies WireEvent);

  for (let guard = 0; guard < 1500 && stormRemaining > 0 && uncaught === undefined && uncaughtTask === undefined; guard += 1) {
    await flushTask(10);
  }
  await flushTask(50);
  await new Promise<void>((resolve) => setImmediate(resolve));

  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  console.error = realConsoleError;

  const stormRenderDelta = renderCount - renderCountAtMount;
  const finalItems = session?.transcript.items ?? [];
  const firstTool = finalItems.find((it) => it.kind === "tool" && it.id === "remote-storm-kickoff");
  const lastTool = finalItems.find((it) => it.kind === "tool" && it.id === `remote-storm-${STORM_EVENTS - 1}`);
  const uncaughtAny = uncaught ?? uncaughtTask;
  const thrown185 = uncaughtAny instanceof Error && /Maximum update depth exceeded/.test(uncaughtAny.message);

  process.stdout.write(
    `  [METRIC:remote-storm] events=${STORM_EVENTS + 1} renders=${stormRenderDelta} landed=${finalItems.length - itemsAtMount} thrown185=${thrown185}\n`,
  );

  ok(!thrown185, `B1 no React #185 under sustained ${STORM_EVENTS}-event remote tool storm${thrown185 ? " — #185 thrown (pre-fix shape)" : ""}`);
  ok(uncaughtAny === undefined, `B2 no fatal uncaught render error${uncaughtAny === undefined ? "" : ` — got: ${String(uncaughtAny)}`}`);
  ok(stormRenderDelta > 0, `B3 tree re-rendered during remote tool storm (renders=${stormRenderDelta})`);
  ok(firstTool !== undefined && lastTool !== undefined && finalItems.length - itemsAtMount === STORM_EVENTS + 1,
    `B4 all ${STORM_EVENTS + 1} remote storm tool cards landed exactly once (landed=${finalItems.length - itemsAtMount})`);

  // B5：风暴后再发一条 tool 事件，树必须仍活着且真实渲染上屏。
  const renderCountBeforeTail = renderCount;
  await act(async () => {
    emitChannel(channel, {
      kind: "tool_dispatch",
      tool: { id: "remote-storm-tail", name: "read_file", args: '{"path":"tail.txt"}', readOnly: true },
    } satisfies WireEvent);
    await flushTask(10);
  });
  const tailTool = (session?.transcript.items ?? []).find((it) => it.kind === "tool" && it.id === "remote-storm-tail");
  ok(
    renderCount > renderCountBeforeTail && tailTool !== undefined,
    `B5 remote tree still renders after storm (rendersDelta=${renderCount - renderCountBeforeTail})`,
  );

  process.off("uncaughtException", onUncaughtTask);
  try {
    await act(async () => root.unmount());
  } catch {
    // 红形态下 root 可能已在 #185 时卸载
  }
}

dom.window.close();
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
process.exit(failed > 0 ? 1 : 0);
