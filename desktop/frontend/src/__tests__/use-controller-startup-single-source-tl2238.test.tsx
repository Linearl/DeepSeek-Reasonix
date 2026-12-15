// Run: tsx src/__tests__/use-controller-startup-single-source-tl2238.test.tsx
//
// tl2238 启动激活竞态根治（单一真相源化）破坏即红 + 验收测试。
// 替代 use-controller-startup-race-tl153.test.tsx（包154/tl2235）与
// active-tab-persistence.test.ts（task 126），旧断言逐条承接见下方映射表。
//
// tl2235 压住了症状（fire-and-forget 回写 + settle 覆盖的错位窗），tl2238
// 消灭双真相源本体：
//   ① 前端 localStorage remembered（task 126）退役——useController
//     activeTabFromBackend 不再读取它；后端在骨架发布前用
//     seedRestoredActiveTabIntent 把恢复意图种进 activeTabID，「有 tab 无
//     active」窗口归零，fallback 只有 tabs[0]（provisional paint hint）。
//   ② 后端 settle 只校验存活值，不再无条件执行 desktop-tabs.json
//     ActiveTab（Go 侧 startup_race_tl2238_test.go 钉死）。
//
// 场景剧本（单 mount 连续演进 + 二次 mount 模拟新启动）：
//   A 启动恢复场景：localStorage 残留 remembered=tab-b 必须被无视，
//     provisional=tabs[0]（tab-a），零 SetActiveTab 回写，镜像不被更新。
//   B settle 收敛：tabs:restored 权威广播 → 重对齐 tab-a。
//   C settle 后快切：switchTab(tab-b) → SetActiveTab 正当写入 + 后端真值
//     更新 + 前后端一致（单一真相源的正向形态）。
//   D 恢复窗快切 vs settle 竞态：二次 mount 模拟新启动，恢复窗内用户快切
//     tab-b（SetActiveTab 已落）→ settle 广播存活值 tab-b（Go 侧
//     TestRestoreWindowUserClickSurvivesSettle 钉死广播值=存活值）→ 前端稳定。
//   E 残留镜像键清理：升级前留下的 activeTabId 键不再被消费、下次写入丢弃。
//   F 在途点击 vs settle：点击的 SetActiveTab 尚未到达后端时 settle 广播到达
//     （后端此刻只能广播持久化意图）→ 强制对齐不得把视图拉离点击的 tab；
//     点击落地后对齐收敛到用户点的 tab。
//
// D5 是对照组而非破坏即红：它注入「旧形态后端」（settle 把自己的 activeTabID
// 回退到持久化意图），断言前端会跟随这个错误的权威值——该断言恒绿，说明的
// 是：前端按契约不设 guard 拦 settle 权威信号，故此竞态的唯一防线是后端的
// settle 校验（由 Go 侧 R1 红证守护）。
//
// 旧 tl153 十条断言 → 本文件：
//   #1 backend starts unsettled                      → A1（原样）
//   #2 mount does not write back                     → A2（原样）
//   #3 syncActiveTab queried ListTabs                → A5（原样）
//   #4 remembered fallback does not fire-and-forget  → A6（仅改标签）
//   #5 remembered fallback returns provisional hint  → A3 + A7（期望值反转：
//       remembered=tab-b 时旧期望 tab-b，新期望 tabs[0]=tab-a，因该源已退役）
//   #6 tabs:restored force-realigns                  → B1（原样）
//   #7 force re-align does not write back            → B2（原样）
//   #8 backend active remains authoritative           → B3（原样）
//   #9 post-settle sync keeps tab_a                  → B4（原样）
//   #10 post-settle sync still does not write back   → B5（原样；R6 红证）
// 旧 active-tab-persistence 七条断言 → 本文件：
//   p1 starts empty / p2-p5 save-load 往返·幂等·空值忽略·覆盖
//       → 无等价物：被测的两个访问器已删除，功能刻意移除；E1 钉其不在导出面
//   p6 activeTabId is stored inside layoutPreferences.v1
//       → E2（期望反转：残留键在下次写入时被丢弃）
//   p7 sizes payload is preserved                    → E3
// 未承接（如实登记）：旧 tl153 文件头声称的「破坏即红③ →
// TestProvisionalRememberedNotConfirmed 红」在旧文件中并不存在（0 处定义），
// 「provisional 不 confirmBackendActiveTab」这一性质从未有直接断言；本文件
// 未补——useController 未暴露 waitForBackendActiveTab，无便宜的可观察面。
//
// 破坏即红（全部实操往返，数字=红断言数）：
//   R3 activeTabFromBackend 恢复只读 remembered 分支          → 3 红：A3 A7 D1
//   R4 恢复 activeTabId 变化时回写 localStorage 的 effect     → 1 红：A4
//   R5 恢复 remembered 分支 + fire-and-forget SetActiveTab
//      （包154 之前的原始形态）                                → 9 红：A1 A2 A3 A6 A7 B2 B5 C1 D1
//   R6 权威分支里冗余回写 SetActiveTab                        → 3 红：B2 B5 C1
//   R7 onTabsRestored 改回「立即强制对齐、不等在途激活」（包154 形态）
//      → 4 红：F3 F4 F5 F6（F6 = SetActiveTab 调用序列多出一次把用户点击改回去
//        的 reassert）；修复前探针读数 frontend=tab_a backend=tab_a
// 后端红证见 startup_race_tl2238_test.go 文件头（R1 settle 改回无条件覆盖
// → 2 红；R2 删 seed 接线 → 1 红）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { AppBindings } from "../lib/bridge";
import { LocaleProvider } from "../lib/i18n";
import * as layoutPrefs from "../lib/layoutPreferences";
import { useController } from "../lib/useController";
import type { BalanceInfo, CheckpointMeta, ContextInfo, EffortInfo, HistoryMessage, JobView, Meta, TabMeta } from "../lib/types";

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

function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

function flushPromises(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

function tabMeta(overrides: Partial<TabMeta> = {}): TabMeta {
  return {
    id: "tab-a",
    scope: "project",
    workspaceRoot: "/repo/a",
    workspaceName: "a",
    workspacePath: "/repo/a",
    gitBranch: "main",
    topicId: "topic-a",
    topicTitle: "A",
    label: "model-a",
    ready: true,
    running: false,
    mode: "normal",
    toolApprovalMode: "ask",
    tokenMode: "full",
    active: false,
    cwd: "/repo/a",
    ...overrides,
  };
}

function metaFor(tab: TabMeta): Meta {
  return {
    label: tab.label,
    ready: tab.ready,
    startupErr: tab.startupErr,
    eventChannel: "agent:event",
    cwd: tab.cwd || tab.workspaceRoot,
    workspaceRoot: tab.workspaceRoot,
    workspaceName: tab.workspaceName,
    workspacePath: tab.workspacePath,
    gitBranch: tab.gitBranch,
    autoApproveTools: false,
    bypass: false,
    collaborationMode: tab.collaborationMode ?? "normal",
    toolApprovalMode: tab.toolApprovalMode ?? "ask",
    tokenMode: tab.tokenMode ?? "full",
    goal: "",
    goalStatus: "stopped",
  };
}

console.log("\nuse controller startup single source tl2238");

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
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
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.localStorage = dom.window.localStorage;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const tabA = tabMeta({ id: "tab-a", workspaceRoot: "/repo/a", topicId: "topic-a", topicTitle: "A", label: "model-a", active: false });
const tabB = tabMeta({ id: "tab-b", workspaceRoot: "/repo/b", topicId: "topic-b", topicTitle: "B", label: "model-b", active: false });

const context: ContextInfo = { used: 0, window: 100, sessionTokens: 0 };
const effort: EffortInfo = { supported: true, current: "auto", default: "auto", levels: ["auto"] };
const balance: BalanceInfo = { available: false, display: "" };
const jobs: JobView[] = [];
const checkpoints: CheckpointMeta[] = [];

// Simulated tl2238 backend: activeTabID is the single source of truth.
// ListTabs projects the active flag from it; SetActiveTab writes it (the
// legitimate live-write path); tabs:restored carries whatever value the
// backend settles on (the test decides whether the simulated backend is the
// new validating shape or the old unconditional-overwrite shape).
let backendActiveTabId: string | undefined = undefined;
let listTabsCalls = 0;
let setActiveTabCalls: string[] = [];
const tabsRestoredHandlers: Array<(payload?: unknown) => void> = [];
// In-flight mode: SetActiveTab parks until the test releases it, and writes
// the backend only then — the shape of a click whose IPC has not yet reached
// the backend's activeTabID.
let deferSetActiveTab = false;
let releaseSetActiveTab: (() => void) | undefined;

window.runtime = {
  EventsOn: (name: string, callback: (...data: unknown[]) => void) => {
    if (name !== "tabs:restored") return () => {};
    const handler = callback as (payload?: unknown) => void;
    tabsRestoredHandlers.push(handler);
    return () => {
      const index = tabsRestoredHandlers.indexOf(handler);
      if (index >= 0) tabsRestoredHandlers.splice(index, 1);
    };
  },
  BrowserOpenURL: () => {},
};
window.go = {
  main: {
    App: {
      ListTabs: async () => {
        listTabsCalls += 1;
        // Race window: before settle, every tab.active is false. After settle,
        // exactly the backendActiveTabId tab reports active=true.
        return [tabA, tabB].map((t) => ({ ...t, active: t.id === backendActiveTabId }));
      },
      SetActiveTab: async (tabId: string) => {
        setActiveTabCalls.push(tabId);
        if (deferSetActiveTab) {
          await new Promise<void>((resolve) => {
            releaseSetActiveTab = () => {
              backendActiveTabId = tabId;
              resolve();
            };
          });
          return;
        }
        backendActiveTabId = tabId;
      },
      RegisterNavigationIntent: async () => {},
      MetaForTab: async (tabId: string) => metaFor(tabId === "tab-b" ? tabB : tabA),
      ContextUsageForTab: async () => context,
      EffortForTab: async () => effort,
      BalanceForTab: async () => balance,
      JobsForTab: async () => jobs,
      CheckpointsForTab: async () => checkpoints,
      HistoryForTab: async (): Promise<HistoryMessage[]> => [],
      HistoryPageForTab: async () => ({ messages: [], startTurn: 0, endTurn: 0, totalTurns: 0, hasOlder: false }),
      HistorySliceForTab: async () => ({ entries: [], nextCursor: "", hasOlder: false, totalTurns: 0, startTurn: 0, endTurn: 0, stale: false, revision: 0 }),
      HistoryCheckpointTurnsForTab: async () => [],
      ReplayPendingPrompts: async () => {},
      ReplayPendingPromptsForTab: async () => {},
      SubmitToTab: async () => {},
      SubmitToTabWithID: async () => {},
    } as Partial<AppBindings> as AppBindings,
  },
};

type Controller = ReturnType<typeof useController>;
let controller: Controller | undefined;

function Probe() {
  controller = useController();
  return null;
}

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");
// Explicit annotation keeps the narrowed type across closures (tsc loses
// narrowing inside unmountController without it).
const container: HTMLElement = rootEl;
let root: Root = createRoot(container);

function rememberLegacyTab(id: string): void {
  // Simulates a pre-tl2238 localStorage mirror left behind by an older build.
  localStorage.setItem("reasonix.layoutPreferences.v1", JSON.stringify({ activeTabId: id }));
}

async function mountController(): Promise<void> {
  await act(async () => {
    root.render(<LocaleProvider><Probe /></LocaleProvider>);
    await flushPromises();
  });
}

async function unmountController(): Promise<void> {
  await act(async () => {
    root.unmount();
  });
  root = createRoot(container);
  controller = undefined;
}

// ---------- 场景 A：启动恢复（升级残留 remembered 必须被无视） ----------
rememberLegacyTab("tab-b");
// backendActiveTabId stays undefined: the degraded restore window (persisted
// intent failed admission). Normal restores seed activeTabID before publish
// (Go-side TestSeedRestoredActiveTabIntentPublishesBeforeSkeletons).
backendActiveTabId = undefined;
setActiveTabCalls = [];
await mountController();

eq(backendActiveTabId, undefined, "A1 backend starts unsettled (no active tab published)");
ok(setActiveTabCalls.length === 0, "A2 mount does not write back via SetActiveTab when backend is unsettled");
eq(controller?.activeTabId, "tab-a", "A3 provisional paint hint is tabs[0] — the legacy localStorage remembered tab-b is ignored");
eq(localStorage.getItem("reasonix.layoutPreferences.v1"), JSON.stringify({ activeTabId: "tab-b" }), "A4 localStorage mirror is neither read for activation nor rewritten by the controller");

// ---------- 场景 A'：显式 sync 同契约 ----------
const beforeSyncListTabs = listTabsCalls;
await act(async () => {
  await controller?.syncActiveTab(false, true);
  await flushPromises();
});
ok(listTabsCalls > beforeSyncListTabs, "A5 syncActiveTab queried ListTabs");
ok(setActiveTabCalls.length === 0, "A6 sync does not fire-and-forget SetActiveTab (tl153 guard ① preserved)");
eq(controller?.activeTabId, "tab-a", "A7 sync keeps the tabs[0] provisional hint (remembered stays retired)");

// ---------- 场景 B：settle 收敛（tl153 守卫②④） ----------
backendActiveTabId = "tab-a";
await act(async () => {
  for (const handler of tabsRestoredHandlers) handler({ activeTabId: "tab-a" });
  await flushPromises();
});
eq(controller?.activeTabId, "tab-a", "B1 tabs:restored force-realigns to the authoritative activeTabId");
ok(setActiveTabCalls.length === 0, "B2 settle re-align does not write back SetActiveTab (single source of truth)");
eq(backendActiveTabId, "tab-a", "B3 backend active tab remains authoritative tab_a");

await act(async () => {
  await controller?.syncActiveTab(false, true);
  await flushPromises();
});
eq(controller?.activeTabId, "tab-a", "B4 post-settle sync keeps authoritative tab_a (converged, no re-divergence)");
ok(setActiveTabCalls.length === 0, "B5 post-settle sync still does not write back SetActiveTab");

// ---------- 场景 C：settle 后快切（实时态正当写入，单源一致） ----------
await act(async () => {
  await controller?.switchTab("tab-b");
  await flushPromises();
});
eq(JSON.stringify(setActiveTabCalls), JSON.stringify(["tab-b"]), "C1 user click goes through SetActiveTab exactly once (legitimate live write)");
eq(backendActiveTabId, "tab-b", "C2 backend active tab follows the user click (live state, not reverted)");
eq(controller?.activeTabId, "tab-b", "C3 frontend activeTabId agrees with the backend (single source, zero drift)");
await act(async () => {
  await controller?.syncActiveTab(false, true);
  await flushPromises();
});
eq(controller?.activeTabId, "tab-b", "C4 post-click sync converges on tab-b (authoritative from the backend snapshot)");

await unmountController();

// ---------- 场景 D：恢复窗快切 vs settle 竞态（根治面对偶，二次 mount 模拟新启动） ----------
rememberLegacyTab("tab-b");
backendActiveTabId = undefined;
setActiveTabCalls = [];
await mountController();
eq(controller?.activeTabId, "tab-a", "D1 second boot lands on the tabs[0] provisional hint inside the restore window");

// 快切 lands inside the restore window: SetActiveTab already persisted the
// live choice into the backend's activeTabID.
await act(async () => {
  await controller?.switchTab("tab-b");
  await flushPromises();
});
eq(backendActiveTabId, "tab-b", "D2 restore-window click wrote the live choice into the backend");
eq(controller?.activeTabId, "tab-b", "D3 frontend shows the clicked tab");

// The new validating backend settles: the broadcast carries the SURVIVING
// live choice (Go-side TestRestoreWindowUserClickSurvivesSettle pins the
// broadcast value to the surviving activeTabID).
await act(async () => {
  for (const handler of tabsRestoredHandlers) handler({ activeTabId: "tab-b" });
  await flushPromises();
});
eq(controller?.activeTabId, "tab-b", "D4 settle broadcasting the surviving live choice leaves the view stable (no jump)");

// 竞态注入面（旧缺陷复现面）：a backend still running the OLD shape reverts
// its OWN activeTabID to the persisted intent (unconditional
// `activeTabID = f.ActiveTab`) — so both ListTabs and the settle broadcast
// point at tab-a while the user just clicked tab-b. The frontend follows the
// authoritative backend truth by contract, which reproduces the "乱跳"
// (the clicked tab loses the view). This documents why the root fix lives in
// the backend's settle validation (Go-side
// TestRestoreWindowUserClickSurvivesSettle pins the surviving value), not in
// a frontend guard: the settle signal is authoritative BY DESIGN.
backendActiveTabId = "tab-a";
await act(async () => {
  for (const handler of tabsRestoredHandlers) handler({ activeTabId: "tab-a" });
  await flushPromises();
});
eq(controller?.activeTabId, "tab-a", "D5 injection: an old-shape backend (persisted intent overwrites the live click) reproduces the jump — the root fix is the backend settle validation");

// ---------- 场景 E：残留镜像键的清理（承接 active-tab-persistence 的 payload 断言） ----------
// An activeTabId key left by a pre-tl2238 build is consumed by no read path
// and is dropped the next time layoutPreferences writes (writePrefs only
// carries sizes/layoutStyle/theme/themeStyle); the other first-paint caches
// are unaffected.
const prefsExports = Object.keys(layoutPrefs);
ok(!prefsExports.includes("loadLastActiveTabId") && !prefsExports.includes("saveLastActiveTabId"), "E1 the localStorage mirror accessors are no longer exported");
layoutPrefs.saveLayoutSize("sidebarWidth", 333);
const prefsAfterWrite = JSON.parse(localStorage.getItem("reasonix.layoutPreferences.v1") ?? "null") as Record<string, unknown>;
eq(prefsAfterWrite?.activeTabId, undefined, "E2 a leftover activeTabId key is dropped on the next layoutPreferences write");
eq((prefsAfterWrite?.sizes as Record<string, unknown> | undefined)?.sidebarWidth, 333, "E3 other first-paint caches survive the write (sizes preserved)");

// ---------- 场景 F：在途点击 vs settle（第三次 mount 模拟新启动） ----------
// The backend half (Go R1) keeps a click that has already LANDED in the
// backend's activeTabID. This is the other half: the click's SetActiveTab is
// still in flight when "tabs:restored" arrives, so the backend cannot know
// about it yet and broadcasts the persisted intent. Force-aligning right then
// would yank the view back to the intent tab, and the click's own completion
// callback would then reassert that tab onto the backend — the user's click
// undone on both sides (probe reading before the fix: frontend=tab_a
// backend=tab_a, SetActiveTab calls ["tab_b","tab_a"]). The frontend already
// tracks in-flight user activations (backendActivationPromises); the settle
// re-align must wait for them.
await unmountController();
backendActiveTabId = undefined;
setActiveTabCalls = [];
await mountController();
// Read through the current render's `controller` only: a cached controller
// object is one render's snapshot and never sees later state.
if (!controller) throw new Error("controller not mounted for scenario F");
eq(controller?.activeTabId, "tab-a", "F1 third boot starts on the tabs[0] provisional hint");

deferSetActiveTab = true;
let clickSwitch: Promise<unknown> = Promise.resolve();
await act(async () => {
  clickSwitch = controller?.switchTab("tab-b") ?? Promise.resolve();
  await flushPromises();
  await flushPromises();
});
eq(controller?.activeTabId, "tab-b", "F2 user click shows tab-b optimistically while its SetActiveTab is in flight");
eq(backendActiveTabId, undefined, "F2b the in-flight click has not reached the backend yet");

backendActiveTabId = "tab-a";
await act(async () => {
  for (const handler of [...tabsRestoredHandlers]) handler({ activeTabId: "tab-a" });
  await flushPromises();
});
eq(controller?.activeTabId, "tab-b", "F3 tabs:restored does not yank the view away from an in-flight user click");

deferSetActiveTab = false;
await act(async () => {
  releaseSetActiveTab?.();
  await clickSwitch;
  await flushPromises();
  await flushPromises();
});
eq(backendActiveTabId, "tab-b", "F4 the in-flight click lands on the backend and stays there");
eq(controller?.activeTabId, "tab-b", "F5 after the click settles, the deferred settle re-align converges on the user's tab");
eq(JSON.stringify(setActiveTabCalls), JSON.stringify(["tab-b"]), "F6 no reassert call reverted the user's click");

await act(async () => {
  root.unmount();
});
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
