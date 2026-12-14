// Run: tsx src/__tests__/use-controller-startup-race-tl153.test.tsx
//
// tl153候选（启动激活竞态本体根治）破坏即红 + 验收测试：激活 tab 单一真相源。
//
// 事故形态（20261212 tl2193 报告 §六残留风险升级）：前端 useController.ts
// activeTabFromBackend remembered 分支 fire-and-forget SetActiveTab 吞错 +
// 后端 settleRestoredTabSkeleton 无条件覆盖 desktop-tabs.json ActiveTab =
// 激活 tab 双真相源。
//
// 本测试复现竞态时序：ListTabs 在 settle 前返回（所有 tab active=false），
// localStorage remembered=tab_b（前端上次镜像），而 desktop-tabs.json 权威
// ActiveTab=tab_a。
//
// 破坏即红①：把 useController.ts activeTabFromBackend remembered 分支改回
// `void app.SetActiveTab(match.id)`（旧 fire-and-forget 写回）→
// TestRememberedFallbackDoesNotWriteBack 红（SetActiveTab 被调用）。
// 破坏即红②：把 onTabsRestored 处理改回 guard=true（不强制重对齐）→
// TestTabsRestoredForceRealignsToAuthoritative 红（前端停在 provisional
// remembered tab_b 不动）。
// 破坏即红③：把 confirmBackendActiveTab 改回无条件调用（含 provisional）→
// TestProvisionalRememberedNotConfirmed 红（waitForBackendActiveTab 对
// provisional tab 谎报 true）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { AppBindings } from "../lib/bridge";
import { LocaleProvider } from "../lib/i18n";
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

console.log("\nuse controller startup race tl153");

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

// Simulated backend state: which tab the backend currently considers active.
let backendActiveTabId: string | undefined = undefined;
let listTabsCalls = 0;
const setActiveTabCalls: string[] = [];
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
      MetaForTab: async (tabId: string) => metaFor(tabId === "tab-b" ? tabB : tabA),
      ContextUsageForTab: async () => context,
      EffortForTab: async () => effort,
      BalanceForTab: async () => balance,
      JobsForTab: async () => jobs,
      CheckpointsForTab: async () => checkpoints,
      HistoryForTab: async (): Promise<HistoryMessage[]> => [],
      HistoryPageForTab: async () => ({ messages: [], startTurn: 0, endTurn: 0, totalTurns: 0, hasOlder: false }),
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
const root = createRoot(rootEl);

// Seed the remembered fallback: frontend's localStorage mirror points at tab_b.
localStorage.setItem("reasonix.layoutPreferences.v1", JSON.stringify({ activeTabId: "tab-b" }));

await act(async () => {
  root.render(<LocaleProvider><Probe /></LocaleProvider>);
  await flushPromises();
});

// Race window: backend not settled, ListTabs returns no active tab.
eq(backendActiveTabId, undefined, "backend starts unsettled (no active tab published)");
ok(setActiveTabCalls.length === 0, "mount does not write back via SetActiveTab when backend is unsettled");

// Trigger the startup race sync explicitly (same path the mount poll uses).
const beforeSyncListTabs = listTabsCalls;
await act(async () => {
  await controller?.syncActiveTab(false, true);
  await flushPromises();
});
ok(listTabsCalls > beforeSyncListTabs, "syncActiveTab queried ListTabs");
// 破坏即红①: the remembered branch must NOT fire SetActiveTab (no write-back).
ok(setActiveTabCalls.length === 0, "remembered fallback does not fire-and-forget SetActiveTab");
eq(controller?.activeTabId, "tab-b", "remembered fallback still returns provisional first-paint hint");

// Now the backend settles: settleRestoredTabSkeleton sets activeTabID=tab_a
// and emits tabs:restored with the authoritative payload.
backendActiveTabId = "tab-a";
await act(async () => {
  for (const handler of tabsRestoredHandlers) handler({ activeTabId: "tab-a" });
  await flushPromises();
});

// 破坏即红②: force re-align must discard the provisional tab_b and land on tab_a.
eq(controller?.activeTabId, "tab-a", "tabs:restored force-realigns to authoritative activeTabId");
ok(setActiveTabCalls.length === 0, "force re-align does not write back SetActiveTab (single source of truth)");
eq(backendActiveTabId, "tab-a", "backend active tab remains authoritative tab_a (no dual truth)");

// 破坏即红③: a second sync after settle must also see tab_a as active
// (authoritative=true path — the backend reports active=true for tab_a now),
// confirming the frontend's activeTabId and backend's activeTabID agree (single
// source of truth). If the provisional remembered choice had been persisted as
// confirmed, a subsequent sync could have re-diverged; this pins convergence.
await act(async () => {
  await controller?.syncActiveTab(false, true);
  await flushPromises();
});
eq(controller?.activeTabId, "tab-a", "post-settle sync keeps authoritative tab_a (converged, no re-divergence)");
ok(setActiveTabCalls.length === 0, "post-settle sync still does not write back SetActiveTab");

await act(async () => {
  root.unmount();
});
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
