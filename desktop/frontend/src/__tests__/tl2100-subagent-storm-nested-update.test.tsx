// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2100-subagent-storm-nested-update.test.tsx
//
// tl2100 候拍板项 A（用户拍板落地）：subagent live store notify 的同族第二漏网
// 点守护。机制：subagent 进度风暴（每事件 subagentLiveStoreRecord → notify →
// App 级 useSyncExternalStore setState，App.tsx:2082）× 大会话慢渲染 → commit 尾
// root 永有 pending → nestedUpdateCount 连续 50 轮 → #185。与主修（settle-paced
// bump）同熔断点、不同刺激源——bump 修复在场时本形态仍独立撞线（notify 是每
// 事件的第二渲染刺激源）。
//
// 复现形态与 tl2100 主 harness 相同：Probe 的 useLayoutEffect（commit 阶段）
// 在每次 commit 内经真实 wire 泵派发一批 progress 事件，渲染体 busy-wait 叶子
// 模拟慢渲染。
//
// 实证修正（20261208）：React 19.3.1 的 uSES store-rerender 走非计数 lane，
// 本形态在 harness 中不触发 #185 计数器——故红绿判据采用**折叠判据**：
// 绿=settle-paced notify（首发即通知、在途折叠、post-commit 排干）下
// renders < events（监听扫动收敛）；红=恢复逐事件直通 notify，renders==events
// 且每事件一次 App 全树渲染（性能风暴面）。#185 断言保留作 belt。
// 绿形态同时断言全部增量按序入账（折叠只约束通知时机，不丢状态）。

import { JSDOM } from "jsdom";
import { act, useLayoutEffect } from "react";
import { createRoot } from "react-dom/client";
import { useController, subagentLiveStoreSnapshot, subscribeSubagentLiveStore } from "../lib/useController";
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
// 与主 harness 同参数：64 叶 × 0.3ms busy ≈ 单次渲染 20ms；120 发 progress 事件。
const LEAVES = 64;
const BUSY_PER_LEAF_MS = 0.3;
const STORM_EVENTS = 120;
const EVENTS_PER_COMMIT = 4;

let stormRemaining = 0;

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
  // 风暴驱动：commit 窗口内派发下一批 subagent progress 事件（经真实 wire 泵，
  // observeSubagentLiveStoreFromWire → store record → notify 路径）。每窗口 K
  // 发使折叠可分辨（首发即通知、K-1 折叠、drain 一次扫）——K=1 时 pace 与
  // 不 pace 渲染数无差，判据失真。
  useLayoutEffect(() => {
    if (stormRemaining <= 0 || uncaught !== undefined) return;
    for (let k = 0; k < EVENTS_PER_COMMIT && stormRemaining > 0; k += 1) {
      const i = STORM_EVENTS - stormRemaining;
      stormRemaining -= 1;
      for (const handler of eventHandlers) {
        handler({
          kind: "tool_progress",
          tabId: "tab-a",
          tool: { id: "sa-storm", name: "reasonix.subagent.reasoning", output: `d${i} `, readOnly: true },
        });
      }
    }
  });
  return <div>{leaves}</div>;
}

// React 19：无 ErrorBoundary 时致命渲染错误投递到 onUncaughtError；事件栈形态
// 另走进程级 uncaughtException——两条通道都捕获后再断言（与主 harness 同口径）。
let uncaught: unknown = undefined;
const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");
const root = createRoot(rootEl, {
  onUncaughtError(error) {
    if (uncaught === undefined) uncaught = error;
  },
});

async function runSubagentStorm(count: number): Promise<void> {
  // layout effect 需要 commit 才运行：kickoff 先落一个 tool_dispatch 建卡点火
  // （有卡后 progress 走 applySubagentProgress 带卡分支），后续自续驱动。
  stormRemaining = count;
  for (const handler of eventHandlers) {
      handler({
        kind: "tool_dispatch",
        tabId: "tab-a",
        tool: { id: "sa-storm", name: "task", args: '{"prompt":"storm"}', readOnly: true },
      });
  }
  for (let guard = 0; guard < 2000 && stormRemaining > 0 && uncaught === undefined; guard += 1) {
    await flushPromises(10);
  }
}

console.log("\ntl2100 subagent live store storm vs React #185 nested update limit (拍板 A 守护)");

// store 订阅计数器：监听扫动次数是 pace/unpace 的可分辨信号（渲染数被
// React 同任务自动批处理抹平，不可分辨——实证）。
let storeSweeps = 0;
let countingSweeps = false;
const unsubscribeSweeps = subscribeSubagentLiveStore(() => {
  if (countingSweeps) storeSweeps += 1;
});

await act(async () => {
  root.render(<Probe />);
  await flushPromises();
});
ok(controller?.activeTabId === "tab-a", "controller mounted with the active tab");

const renderCountAtMount = renderCount;

const realConsoleInfo = console.info;
const realConsoleError = console.error;
console.info = () => {};
console.error = () => {};
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;

let uncaughtTask: unknown = undefined;
const onUncaughtTask = (err: unknown) => {
  if (uncaughtTask === undefined) uncaughtTask = err;
};
process.on("uncaughtException", onUncaughtTask);

countingSweeps = true;
await runSubagentStorm(STORM_EVENTS);
countingSweeps = false;
unsubscribeSweeps();

await flushPromises(50);
await new Promise<void>((resolve) => setImmediate(resolve));
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
console.info = realConsoleInfo;
console.error = realConsoleError;

const stormRenderDelta = renderCount - renderCountAtMount;

// A1：subagent 进度风暴期间 React 不得抛 #185（belt 断言——实证修正：React
// 19.3.1 的 uSES store-rerender 走非计数 lane，本形态在 harness 中不撞线；
// 保留作回归 belt，防未来 React lane 语义变化）。
const uncaughtAny = uncaught ?? uncaughtTask;
const thrown185 = uncaughtAny instanceof Error && /Maximum update depth exceeded/.test(uncaughtAny.message);
ok(!thrown185, `no React #185 under a sustained ${STORM_EVENTS}-event subagent progress storm${thrown185 ? " — #185 thrown (pre-fix shape)" : ""}`);
ok(uncaughtAny === undefined, `no fatal uncaught render error at all${uncaughtAny === undefined ? "" : ` — got: ${String(uncaughtAny)}`}`);

// A2（核心红绿判据）：notify 监听扫动折叠。store 订阅计数器在风暴窗口内清零
// 后计数——settle-paced 形态：每 commit 窗口首发 1 次 + drain 1 次 ≈ 2·窗口数
// ≪ 事件数；逐事件直通形态（revert）：每事件 1 次扫动 = 事件数，本断言红。
// （渲染数判据不可用：同一任务内的多次 uSES setState 被 React 自动批处理，
// paced/unpaced 渲染数同为 ≈2·窗口数——实证。）
ok(stormRenderDelta > 0, `tree re-rendered during the storm (renders=${stormRenderDelta})`);
ok(
  storeSweeps > 0 && storeSweeps < STORM_EVENTS,
  `notify folding collapses listener sweeps (sweeps=${storeSweeps} < events=${STORM_EVENTS})`,
);

// A3（折叠后无更新丢失）：store 快照里 sa-storm 条目的 reasoning 必须收齐全部
// 增量——节奏合流只约束渲染调度，不丢任何状态更新。
const snapshot = subagentLiveStoreSnapshot();
const stormEntry = snapshot ? (snapshot as Record<string, { reasoning?: string }>)["sa-storm"] : undefined;
const expectReasoning = Array.from({ length: STORM_EVENTS }, (_, i) => `d${i} `).join("");
ok(stormEntry !== undefined, "store snapshot carries the sa-storm entry");
ok(
  stormEntry?.reasoning === expectReasoning,
  `all progress deltas landed in the store entry in order${stormEntry?.reasoning === expectReasoning ? "" : ` — got ${JSON.stringify((stormEntry?.reasoning ?? "").slice(0, 40))}…len=${(stormEntry?.reasoning ?? "").length}`}`,
);

// A4（树仍活着）：风暴后再派一发 progress 必须还能真实渲染。
const renderCountBeforeTail = renderCount;
await act(async () => {
  for (const handler of eventHandlers) {
    handler({
      kind: "tool_progress",
      tabId: "tab-a",
      tool: { id: "sa-storm", name: "reasonix.subagent.reasoning", output: "tail ", readOnly: true },
    });
  }
  await flushPromises();
});
const tailSnapshot = subagentLiveStoreSnapshot();
const tailEntry = tailSnapshot ? (tailSnapshot as Record<string, { reasoning?: string }>)["sa-storm"] : undefined;
ok(
  renderCount > renderCountBeforeTail && (tailEntry?.reasoning ?? "").endsWith("tail "),
  `tree still renders after the storm (post-storm event rendered${renderCount > renderCountBeforeTail ? "" : " — no render cycle, root likely unmounted"})`,
);

process.off("uncaughtException", onUncaughtTask);
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
