// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2100-tool-storm-nested-update.test.tsx
//
// tl2100：React #185（Maximum update depth exceeded）同族第二形态复现 harness。
//
// 现场（tl2100 body，装机 build d36c416f6b）：tool 事件风暴（≈8/s，97 秒 790 个
// tool_dispatch/tool_result）× 大会话慢渲染（1461 条会话单次 load 457~900ms，
// perf-sample cpuPercent=217），使每次 commit 完成时 root 仍有 pending lane →
// nestedUpdateCount 连续 50 轮累加（react-dom-client.development.js:20021-20024）
// → 下一个任意 setState（ChannelChatPanel onChange 的 setDraft）在 enqueue 时
// 撞线抛 #185（:4915）。onChange 是撞线者不是根因。
//
// 本 harness 以确定性形态复现同一机制：React 的计数检查在 commit 尾（root 有
// pending lane 即累加），因此「commit 窗口内入队一个更新」就是现场「渲染窗口内
// 事件风暴插入 setState」的确定性等价形态——Probe 的 useLayoutEffect（运行于
// commit 阶段，#185 错误文案原文点名的经典触发位）在每次 commit 内经真实 wire
// 泵派发下一发 tool 事件，渲染体以 busy-wait 叶子模拟大会话树慢渲染 → 计数
// 逐 commit 累加 → 50 轮撞线 #185。Node 的事件循环相位使 macrotask 自然交错
// 不可复现（实证：timers/setImmediate 事件插不进渲染窗口、port 链独占 poll 相位），
// 故采用 commit 阶段驱动而非真实到达节奏。
//
// 破坏即红对偶：恢复「逐事件 bump」形态（bump 直接 setVersion、无折叠）即本用例
// 红（#185 抛出，~53 次渲染后撞线、root 卸载）；修复形态（settle-paced bump）绿
// （全部事件入账、树存活）。判定源=React 自身行为，非实现细节探针。

import { JSDOM } from "jsdom";
import { act, useLayoutEffect } from "react";
import { createRoot } from "react-dom/client";
import { useController } from "../lib/useController";
import type { AppBindings } from "../lib/bridge";
import type { ContextInfo, EffortInfo, HistorySliceRequest, Meta, TabMeta, WireEvent } from "../lib/types";
import { historySliceFromMessages } from "./mockHistorySlice";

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

function flushPromises(ms = 0): Promise<void> {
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
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const eventHandlers: Array<(e: WireEvent) => void> = [];

window.runtime = {
  EventsOn: (name: string, cb: (payload: unknown) => void) => {
    if (name === "agent:event") eventHandlers.push(cb as (e: WireEvent) => void);
    return () => {};
  },
  BrowserOpenURL: () => {},
};

const tabMeta: TabMeta = {
  id: "tab-a",
  scope: "project",
  workspaceRoot: "/repo",
  workspaceName: "repo",
  workspacePath: "/repo",
  topicId: "topic-a",
  topicTitle: "General",
  label: "model",
  ready: true,
  running: false,
  cancellable: false,
  mode: "normal",
  toolApprovalMode: "ask",
  tokenMode: "full",
  active: true,
  cwd: "/repo",
};
const meta: Meta = {
  label: "model",
  ready: true,
  eventChannel: "agent:event",
  cwd: "/repo",
  workspaceRoot: "/repo",
  workspaceName: "repo",
  workspacePath: "/repo",
  autoApproveTools: false,
  bypass: false,
  collaborationMode: "normal",
  toolApprovalMode: "ask",
  tokenMode: "full",
  goal: "",
  goalStatus: "stopped",
};
const context: ContextInfo = { used: 0, window: 100, sessionTokens: 0 };
const effort: EffortInfo = { supported: true, current: "auto", default: "auto", levels: ["auto"] };

const appBindingsMock = {
  ListTabs: async () => [tabMeta],
  MetaForTab: async () => meta,
  ContextUsageForTab: async () => context,
  EffortForTab: async () => effort,
  BalanceForTab: async () => ({ available: false, display: "" }),
  JobsForTab: async () => [],
  CheckpointsForTab: async () => [],
  HistoryForTab: async () => [],
  HistorySliceForTab: async (tabID: string, req: HistorySliceRequest) => historySliceFromMessages(tabID, [], req),
  HistoryCheckpointTurnsForTab: async () => [],
  TurnEventsForTab: async (_tabID: string, afterSeq: number) => ({
    events: [],
    floorSeq: 1,
    latestSeq: afterSeq,
    nextAfterSeq: afterSeq,
    hasMore: false,
    resetRequired: false,
  }),
  ReplayPendingPrompts: async () => {},
  SubmitToTabWithID: async () => {},
  CancelTabWithInboxItemsResult: async () => ({ discardedItemIds: [] }),
  SetActiveTab: async () => true,
} as unknown as AppBindings;

window.go = {
  main: {
    // 未列出的绑定一律 no-op async——挂载路径之外的绑定缺失不应打断风暴复现。
    App: new Proxy(appBindingsMock, {
      get(target, prop) {
        if (typeof prop !== "string") return undefined;
        return (target as unknown as Record<string, unknown>)[prop] ?? (async () => undefined);
      },
    }),
  },
};

type Controller = ReturnType<typeof useController>;
let controller: Controller | undefined;
let renderCount = 0;
// 模拟大会话慢渲染：现场单次渲染 457~900ms（1461 条会话），tool 事件 ≈8/s 持续
// 到达 → 「commit 完成时 root 仍有 pending lane」连续 50 轮 → nestedUpdateCount
// 撞线（react-dom-client.development.js:20021-20024 累加 / :4915 抛出）。
//
// harness 的确定性复现：React 检查发生在 commit 尾（pendingLanes 非空即累加），
// 而「commit 窗口内入队」的确定性等价形态就是 commit 阶段的 useLayoutEffect 内
// setState（#185 的经典触发形态，错误文案原文即点名 componentDidUpdate）。Probe
// 的 layout effect 在每次 commit 内经真实 wire 泵（handleWireEvent → dispatchTo
// → bump）派发下一批风暴事件，渲染体以 busy-wait 叶子模拟大会话树慢渲染。
const LEAVES = 64;
const BUSY_PER_LEAF_MS = 0.3;
const STORM_EVENTS = 120;

let stormRemaining = 0;
let stormFatal = false;

function busyWait(ms: number): void {
  const end = performance.now() + ms;
  while (performance.now() < end) { /* 模拟大会话单组件渲染耗时 */ }
}

function Leaf({ i }: { i: number }) {
  busyWait(BUSY_PER_LEAF_MS);
  return <span data-leaf={i} />;
}

function Probe() {
  controller = useController();
  renderCount += 1;
  const leaves = [];
  for (let i = 0; i < LEAVES; i += 1) leaves.push(<Leaf key={i} i={i} />);
  // 风暴驱动：commit 窗口内派发下一批 tool 事件（经真实 wire 泵路径）。
  useLayoutEffect(() => {
    if (stormRemaining <= 0 || stormFatal || uncaught !== undefined) return;
    const i = STORM_EVENTS - stormRemaining;
    stormRemaining -= 1;
    for (const handler of eventHandlers) {
      handler({
        kind: "tool_dispatch",
        tabId: "tab-a",
        tool: { id: `storm-${i}`, name: "read_file", args: `{"path":"p/${i}.txt"}`, readOnly: true },
      });
    }
  });
  return <div>{leaves}</div>;
}

// React 19：无 ErrorBoundary 时致命渲染错误投递到 onUncaughtError。红形态的
// #185 从 commit 阶段（layout effect）抛出，走此通道（随后宿主可能二次 rethrow，
// 由下方进程级 uncaughtException 监听兜住）；现场的事件栈形态（onChange 内
// enqueue 时抛）则只走进程级通道——两条通道都捕获后再断言。
let uncaught: unknown = undefined;
const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");
const root = createRoot(rootEl, {
  onUncaughtError(error) {
    if (uncaught === undefined) uncaught = error;
  },
});

async function runToolStorm(count: number): Promise<void> {
  // 风暴驱动在 Probe 的 layout effect 内（commit 窗口内派发）。layout effect
  // 需要 commit 才运行，因此 0 号事件先在外部落一个 commit 点火，之后每次
  // commit 内派发下一发，自续驱动。红形态下 root 会在撞线时卸载，循环自然停。
  stormRemaining = count;
  stormFatal = false;
  for (const handler of eventHandlers) {
    handler({
      kind: "tool_dispatch",
      tabId: "tab-a",
      tool: { id: "storm-kickoff", name: "read_file", args: '{"path":"kickoff.txt"}', readOnly: true },
    });
  }
  for (let guard = 0; guard < 2000 && stormRemaining > 0 && uncaught === undefined; guard += 1) {
    await flushPromises(10);
  }
  stormFatal = uncaught !== undefined;
}

console.log("\ntl2100 tool event storm vs React #185 nested update limit");

await act(async () => {
  root.render(<Probe />);
  await flushPromises();
});
ok(controller?.activeTabId === "tab-a", "controller mounted with the active tab");

const renderCountAtMount = renderCount;
const itemsAtMount = controller?.state.items.length ?? 0;

// ── 风暴主体 ──────────────────────────────────────────────────────────────────
// 安静期：降噪（事件心跳 console.info + act 环境外更新的开发警告都会刷屏），
// 断言本身不依赖这些输出。
const realConsoleInfo = console.info;
const realConsoleError = console.error;
console.info = () => {};
console.error = () => {};
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;

// #185 在 enqueue 时同步抛出（getRootForUpdatedFiber，react-dom-client:4915），
// 落点在事件任务栈内 → 通道为进程级 uncaughtException（ErrorBoundary 与 root 的
// onUncaughtError 都够不着——这正是 tl2030 防线之后仍产生 crash 上报的原因）。
let uncaughtTask: unknown = undefined;
const onUncaughtTask = (err: unknown) => {
  if (uncaughtTask === undefined) uncaughtTask = err;
};
process.on("uncaughtException", onUncaughtTask);

await runToolStorm(STORM_EVENTS);

// 风暴收尾：让最后一个折叠周期 drain 完成（修复形态下 post-commit effect 还要
// 追加一次渲染），并恢复被静音的通道。uncaughtException 监听器保留到断言结束
// （红形态下 React/宿主可能对同一致命错误二次 rethrow，提前 off 会崩进程）。
await flushPromises(50);
await new Promise<void>((resolve) => setImmediate(resolve));
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
console.info = realConsoleInfo;
console.error = realConsoleError;

const stormRenderDelta = renderCount - renderCountAtMount;
const finalItems = controller?.state.items ?? [];
const lastTool = finalItems.find((it) => it.kind === "tool" && it.id === `storm-${STORM_EVENTS - 1}`);
const firstTool = finalItems.find((it) => it.kind === "tool" && it.id === "storm-kickoff");

// A1（核心红绿）：持续 tool 事件风暴期间 React 不得抛 #185。修复前形态
// （逐事件 bump，渲染慢于事件）必然撞线——这就是破坏即红的红。
const uncaughtAny = uncaught ?? uncaughtTask;
const thrown185 = uncaughtAny instanceof Error && /Maximum update depth exceeded/.test(uncaughtAny.message);
ok(!thrown185, `no React #185 under a sustained ${STORM_EVENTS}-event tool storm${thrown185 ? " — #185 thrown (pre-fix shape)" : ""}`);
ok(uncaughtAny === undefined, `no fatal uncaught render error at all${uncaughtAny === undefined ? "" : ` — got: ${String(uncaughtAny)}`}`);

// A2：风暴期间树在持续渲染（修复形态下每个 settle 周期一渲；红形态在 50 轮内
// 撞线终止）。
ok(stormRenderDelta > 0, `tree re-rendered during the storm (renders=${stormRenderDelta})`);

// A3（合流后 tool 展示无回归）：首尾工具卡都必须落进 items——节奏合流只约束
// 渲染调度，不丢任何状态更新（工具项状态仍实时，逐帧渲染的验收口径）。
// kickoff + STORM_EVENTS 发风暴事件，逐发入账一次。
ok(firstTool !== undefined, "first storm tool card landed in items");
ok(lastTool !== undefined, "last storm tool card landed in items (no dropped updates)");
eqish(finalItems.length - itemsAtMount, STORM_EVENTS + 1, "all storm tool cards landed exactly once");

// A4（树仍活着）：风暴后再派一个 tool 事件必须还能真实渲染（渲染计数增长且
// 上屏）——#185 的致命形态会把整个 root 卸载，之后任何事件都无法渲染（现场
// 表现为白屏崩溃）。state 同步入账不算数，必须见到真实渲染周期。
const renderCountBeforeTail = renderCount;
await act(async () => {
  for (const handler of eventHandlers) {
    handler({
      kind: "tool_dispatch",
      tabId: "tab-a",
      tool: { id: "storm-tail", name: "read_file", args: '{"path":"tail.txt"}', readOnly: true },
    });
  }
  await flushPromises();
});
const tailTool = (controller?.state.items ?? []).find((it) => it.kind === "tool" && it.id === "storm-tail");
ok(
  renderCount > renderCountBeforeTail && tailTool !== undefined,
  `tree still renders after the storm (post-storm event rendered${renderCount > renderCountBeforeTail ? "" : " — no render cycle, root likely unmounted"})`,
);

function eqish(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${String(expected)}, got ${String(actual)}`}`);
}

process.off("uncaughtException", onUncaughtTask);
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
