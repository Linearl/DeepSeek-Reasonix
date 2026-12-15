// Run: tsx src/__tests__/use-controller-startup-single-source-tl2238.test.tsx
//
// tl2238 启动激活竞态根治（单一真相源化）破坏即红 + 验收测试。
// 替代 use-controller-startup-race-tl153.test.tsx（包154/tl2235 的守护断言
// 全部迁入并升级：remembered provisional 语义 → tabs[0] provisional 语义）。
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
// 场景剧本（单 mount 连续演進 + 二次 mount 模拟新启动）：
//   A 启动恢复场景：localStorage 残留 remembered=tab-b 必须被无视，
//     provisional=tabs[0]（tab-a），零 SetActiveTab 回写，镜像不被更新。
//   B settle 收敛：tabs:restored 权威广播 → 重对齐 tab-a（tl153 守卫③④）。
//   C settle 后快切：switchTab(tab-b) → SetActiveTab 正当写入 + 后端真值
//     更新 + 前后端一致（单一真相源的正向形态）。
//   D 恢复窗快切 vs settle 竞态（根治面对偶）：二次 mount 模拟新启动，
//     恢复窗内用户快切 tab-b（SetActiveTab 已落）→ settle 广播存活值
//     tab-b（新后端语义，Go 测试 TestRestoreWindowUserClickSurvivesSettle
//     钉死广播值=存活值）→ 前端不乱跳；对照注入：旧后端形态会广播
//     f.ActiveTab=tab-a，前端按契约跟随后广播值=乱跳复现面（证明该竞态
//     的根治点在后端广播值，前端无 guard 挡 settle 权威信号是 by design）。
//
// 破坏即红（前端侧）：把 useController.ts activeTabFromBackend 改回读取
// localStorage remembered（loadLastActiveTabId + provisional match）→
// 断言 A2 红（activeTabId 被选成 remembered tab-b）、A3 红（镜像写入路径
// 复活则 sync 后 payload 变化）。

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

window.runtime = {
  EventsOn: (name: string, callback: (...data: unknown[]) => void) => {
    if (name === "tabs:restored") tabsRestoredHandlers.push(callback as (payload?: unknown) => void);
    return () => {};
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

await act(async () => {
  root.unmount();
});
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
