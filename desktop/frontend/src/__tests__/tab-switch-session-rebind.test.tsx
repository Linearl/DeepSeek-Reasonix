// Run: tsx src/__tests__/tab-switch-session-rebind.test.tsx

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { AppBindings } from "../lib/bridge";
import { HISTORY_AUTO_RETRY_LIMIT } from "../lib/historyAutoRetry";
import { sessionPipelineDiagnostics } from "../lib/sessionDiagnostics";
import { getTranscriptStore } from "../lib/transcriptStore";
import { useController } from "../lib/useController";
import { historySliceFromMessages } from "./mockHistorySlice";
import type {
  BalanceInfo,
  CheckpointMeta,
  ContextInfo,
  EffortInfo,
  HistoryMessage,
  HistorySliceRequest,
  JobView,
  Meta,
  TabMeta,
  TabMetaRefreshEvent,
} from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else failed += 1;
}

function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, actual === expected ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

function flushPromises(delayMs = 0): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, delayMs));
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

async function waitFor(label: string, predicate: () => boolean, pollMs = 0) {
  for (let attempt = 0; attempt < 30; attempt += 1) {
    await act(async () => { await flushPromises(pollMs); });
    if (predicate()) return;
  }
  throw new Error(`timed out waiting for ${label}`);
}

function tabMeta(id: string, sessionGeneration: number, active = false): TabMeta {
  const workspaceRoot = `/repo/${id}`;
  return {
    id,
    scope: "project",
    workspaceRoot,
    workspaceName: id,
    workspacePath: workspaceRoot,
    gitBranch: "main",
    topicId: `topic-${id}`,
    topicTitle: id,
    sessionPath: `${workspaceRoot}/sessions/${id}.jsonl`,
    sessionGeneration,
    label: `model-${id}`,
    ready: true,
    running: false,
    mode: "normal",
    toolApprovalMode: "ask",
    tokenMode: "full",
    active,
    cwd: workspaceRoot,
  };
}

function metaFor(tab: TabMeta): Meta {
  return {
    label: tab.label,
    ready: tab.ready,
    eventChannel: "agent:event",
    cwd: tab.cwd || tab.workspaceRoot,
    workspaceRoot: tab.workspaceRoot,
    workspaceName: tab.workspaceName,
    workspacePath: tab.workspacePath,
    sessionPath: tab.sessionPath,
    sessionGeneration: tab.sessionGeneration,
    sessionRevision: tab.sessionRevision,
    sessionDigest: tab.sessionDigest,
    gitBranch: tab.gitBranch,
    autoApproveTools: false,
    bypass: false,
    collaborationMode: "normal",
    toolApprovalMode: "ask",
    tokenMode: "full",
    goal: "",
    goalStatus: "stopped",
  };
}

function userMessage(content: string): HistoryMessage {
  return { role: "user", content };
}

console.log("\ntab switch session rebind");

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

const context: ContextInfo = { used: 0, window: 100, sessionTokens: 0 };
const effort: EffortInfo = { supported: true, current: "auto", default: "auto", levels: ["auto"] };
const balance: BalanceInfo = { available: false, display: "" };
const jobs: JobView[] = [];
const checkpoints: CheckpointMeta[] = [];
const tabA = tabMeta("tab-a", 1, true);
const tabO = tabMeta("tab-o", 1);
const continuation = { ...tabO, sessionPath: "/repo/tab-o/sessions/continued.jsonl", sessionGeneration: 5 };
const tabP: TabMeta = { ...tabMeta("tab-p", 0), sessionGeneration: undefined, sessionRevision: 7, sessionDigest: "stable" };
const tabsById = new Map([tabA, tabO, tabP].map((tab) => [tab.id, tab]));
const metaHandlers: Array<(event: TabMetaRefreshEvent) => void> = [];
function pushMeta(tab: TabMeta) {
  for (const handler of metaHandlers) handler({ tabId: tab.id, meta: metaFor(tab) });
}
let pReads = 0;
let pHistory: Promise<HistoryMessage[]> | undefined;
let restoredReads = 0;
const restoredPage = deferred<HistoryMessage[]>();
let backendActiveId = "tab-a";
let heldHistoryReads = 0;
let heldTabOHistory: Promise<HistoryMessage[]> | null = null;
let heldListTabs: Promise<TabMeta[]> | null = null;
let heldListTabsStarted = false;

function currentTabs(): TabMeta[] {
  return Array.from(tabsById.values()).map((tab) => ({ ...tab, active: tab.id === backendActiveId }));
}

window.runtime = {
  EventsOn: (name: string, cb: (...args: unknown[]) => void) => {
    if (name === "tab:meta") metaHandlers.push(cb as (event: TabMetaRefreshEvent) => void);
    return () => {};
  },
  BrowserOpenURL: () => {},
};
window.go = {
  main: {
    App: {
      RegisterNavigationIntent: async () => {},
      ListTabs: async () => {
        if (heldListTabs) {
          const promise = heldListTabs;
          heldListTabs = null;
          heldListTabsStarted = true;
          return promise;
        }
        return currentTabs();
      },
      MetaForTab: async (tabID: string) => metaFor(tabsById.get(tabID) ?? tabA),
      ContextUsageForTab: async () => context,
      EffortForTab: async () => effort,
      BalanceForTab: async () => balance,
      JobsForTab: async () => jobs,
      CheckpointsForTab: async () => checkpoints,
      HistoryForTab: async (tabID: string) => {
        if (tabID === tabP.id) {
          pReads++;
          return pHistory ?? [userMessage("P0")];
        }
        if (tabID === "tab-o" && heldTabOHistory) {
          // Every automatic retry must see the same failure until manual reopen.
          heldHistoryReads += 1;
          return heldTabOHistory;
        }
        const generation = tabsById.get(tabID)?.sessionGeneration ?? 0;
        return [userMessage(tabID === "tab-o" ? `history O generation ${generation}` : "history A")];
      },
      HistorySliceForTab: async (tabID: string, request: HistorySliceRequest) => {
        const messages = await window.go.main.App.HistoryForTab(tabID);
        return historySliceFromMessages(tabID, messages, request, tabID === tabP.id ? { revision: 7, digest: "stable" } : {});
      },
      HistoryCheckpointTurnsForTab: async () => [],
      ReplayPendingPrompts: async () => {},
      SetActiveTab: async (tabID: string) => { backendActiveId = tabID; },
      OpenTopicSession: async () => {
        restoredReads++;
        pHistory = restoredPage.promise;
        return { ...tabsById.get(tabP.id)!, active: true };
      },
      ResumeSessionPageForTab: async (id: string, path: string) => {
        if (id === tabO.id) {
          eq(path, "/repo/tab-o/sessions/parent.jsonl", "resume requests the parent file");
          tabsById.set(id, continuation);
          return { messages: [userMessage("continued O")], startTurn: 1, endTurn: 1, totalTurns: 1, hasOlder: false };
        }
        const resumed = { ...tabP, sessionGeneration: 4 };
        tabsById.set(tabP.id, resumed);
        pushMeta(resumed);
        return { messages: [userMessage("P4")], startTurn: 1, endTurn: 1, totalTurns: 1, hasOlder: false };
      },
      OpenProjectTab: async (workspaceRoot: string) => {
        const target = Array.from(tabsById.values()).find((tab) => tab.workspaceRoot === workspaceRoot) ?? tabA;
        backendActiveId = target.id;
        return { ...target, active: true };
      },
    } as Partial<AppBindings> as AppBindings,
  },
};

type Controller = ReturnType<typeof useController>;
let controller: Controller | undefined;
const mixedRenders: string[] = [];
function Probe() {
  controller = useController();
  if (controller.activeTabId === tabP.id) {
    const generation = controller.state.meta?.sessionGeneration ?? 0;
    for (const row of [...controller.state.items, ...(controller.state.hydratePlaceholderItems ?? [])]) {
      if (row.kind === "user" && row.text !== `P${generation}`) mixedRenders.push(`${generation}/${row.text}`);
    }
  }
  return null;
}

const rootElement = document.getElementById("root");
if (!rootElement) throw new Error("missing root");
const root = createRoot(rootElement);

await act(async () => { root.render(<Probe />); await flushPromises(); });
await waitFor("initial session", () => controller?.state.items.some((item) => item.kind === "user" && item.text === "history A") ?? false);
await act(async () => { await controller?.openProjectTab(tabO.workspaceRoot, tabO.topicId || ""); await flushPromises(); });
await waitFor("generation one", () => controller?.state.items.some((item) => item.kind === "user" && item.text === "history O generation 1") ?? false);
await act(async () => { await controller?.openProjectTab(tabA.workspaceRoot, tabA.topicId || ""); await flushPromises(); });
await waitFor("source restored", () => controller?.activeTabId === "tab-a");

const reboundTabO = { ...tabO, sessionGeneration: 2 };
tabsById.set("tab-o", reboundTabO);
const generationTwoHistory = deferred<HistoryMessage[]>();
ok(getTranscriptStore().isResident(tabO.id, tabO.sessionPath!), "generation one is resident before the rebind");
heldTabOHistory = generationTwoHistory.promise;
let generationTwoSwitch: Promise<TabMeta[] | undefined> | undefined;
await act(async () => {
  generationTwoSwitch = controller?.switchTab("tab-o", reboundTabO);
  await flushPromises();
});

eq(controller?.activeTabId, "tab-o", "generation-rebound tab becomes the selected target");
eq(controller?.state.meta?.sessionGeneration, 2, "the pending target has generation two identity");
eq(heldHistoryReads, 1, "rebind actually requests new history despite the resident page");
eq(getTranscriptStore().peek(tabO.id, tabO.sessionPath!), undefined, "generation one is no longer available for a snapshot retry");
eq(controller?.state.items.length, 0, "generation-rebound tab clears its prior session before history settles");
eq(controller?.state.hydratePlaceholderItems?.length ?? 0, 0, "generation-rebound tab never exposes prior-session placeholders");
eq(controller?.state.hydrating, true, "generation-rebound tab remains in target hydration after the App mask hands off");

await act(async () => {
  generationTwoHistory.reject(new Error("generation 2 history failed"));
  await Promise.all([generationTwoHistory.promise.catch(() => undefined), generationTwoSwitch]);
  await flushPromises();
});
// This failure path includes three 500 ms backoffs before restoring the source.
await waitFor("source restored after target history failure", () => controller?.activeTabId === "tab-a", 100);
eq(heldHistoryReads, 1 + HISTORY_AUTO_RETRY_LIMIT, "only an exhausted history retry budget restores the source");
heldTabOHistory = null;
eq(backendActiveId, "tab-a", "target history failure rebinds backend focus to the retained source session");
ok(controller?.state.items.some((item) => item.kind === "user" && item.text === "history A") ?? false, "target history failure restores the retained source transcript");
ok(!(controller?.state.items.some((item) => item.kind === "user" && item.text === "history O generation 1") ?? false), "target history failure never restores the prior target generation");

await act(async () => {
  await controller?.openProjectTab(reboundTabO.workspaceRoot, reboundTabO.topicId || "");
  await flushPromises();
});
await waitFor("generation two retry", () => controller?.state.items.some((item) => item.kind === "user" && item.text === "history O generation 2") ?? false);
ok(!controller?.state.items.some((item) => item.kind === "user" && item.text === "history O generation 1"), "manual retry does not revive generation one");

// A mount/ready sync can start before a same-tab session rebind and resolve
// afterwards. Its tab id still matches, so the navigation generation — not the
// id — must fence the stale snapshot before it can rewrite optimistic meta.
const staleGenerationTwoTabs = currentTabs();
const staleListTabs = deferred<TabMeta[]>();
heldListTabs = staleListTabs.promise;
heldListTabsStarted = false;
let staleSync: Promise<string | undefined> | undefined;
await act(async () => {
  staleSync = controller?.syncActiveTab(false);
  await flushPromises();
});
ok(heldListTabsStarted, "backend sync is held before the newer same-tab navigation");

// A read for the old generation has the same tab, path and page shape as the new one.
const latePage = deferred<HistoryMessage[]>();
heldTabOHistory = latePage.promise;
const staleRead = getTranscriptStore().loadLatest(tabO.id, tabO.sessionPath!, { turns: 60 });
const readsBeforeRebind = heldHistoryReads;
const reboundTabOGenerationThree = { ...tabO, sessionGeneration: 3, active: true };
tabsById.set("tab-o", reboundTabOGenerationThree);
backendActiveId = "tab-o";
const generationThreeHistory = deferred<HistoryMessage[]>();
heldTabOHistory = generationThreeHistory.promise;
let generationThreeNavigation: Promise<TabMeta> | undefined;
await act(async () => {
  generationThreeNavigation = controller?.openProjectTab(reboundTabOGenerationThree.workspaceRoot, reboundTabOGenerationThree.topicId || "");
  await flushPromises();
});
eq(controller?.state.meta?.sessionGeneration, 3, "newer same-tab navigation installs generation three identity");
eq(controller?.state.items.length, 0, "same-tab rebind clears generation two rows");
eq(controller?.state.hydratePlaceholderItems?.length ?? 0, 0, "same-tab rebind never uses generation two placeholders");
eq(controller?.state.hydrating, true, "generation three history remains pending");
eq(heldHistoryReads, readsBeforeRebind + 1, "new generation does not join an in-flight history read from the old generation");

await act(async () => {
  latePage.resolve([userMessage("late generation 2")]);
  eq(await staleRead, undefined, "late generation two page is discarded by the store");
  staleListTabs.resolve(staleGenerationTwoTabs);
  await flushPromises();
});
eq(controller?.state.meta?.sessionGeneration, 3, "stale same-tab sync cannot restore generation two metadata");
eq(controller?.state.items.length, 0, "stale same-tab sync cannot restore generation two rows");
eq(controller?.state.hydrating, true, "stale same-tab sync cannot cancel generation three hydration");

await act(async () => {
  generationThreeHistory.resolve([userMessage("history O generation 3")]);
  await Promise.all([generationThreeHistory.promise, generationThreeNavigation, staleSync]);
  await flushPromises();
});
await waitFor("generation three history", () => controller?.state.items.some((item) => item.kind === "user" && item.text === "history O generation 3") ?? false);
eq(controller?.state.meta?.sessionGeneration, 3, "generation three remains the settled session identity");
ok(!controller?.state.items.some((item) => item.kind === "user" && item.text === "history O generation 2"), "settled generation three contains no generation two rows");

async function select(tab: TabMeta) {
  await act(async () => { await controller?.switchTab(tab.id, tab); await flushPromises(); });
}
function shows(text: string) {
  return controller?.state.items.some((row) => row.kind === "user" && row.text === text) ?? false;
}

// The page fingerprint is deliberately identical across every binding.
await select(tabP);
await waitFor("bound generation zero", () => shows("P0"));
await select(tabA);
const oldZero = deferred<HistoryMessage[]>();
pHistory = oldZero.promise;
const zeroRead = getTranscriptStore().loadLatest(tabP.id, tabP.sessionPath!, { turns: 60 });
const beforeOne = pReads;
const p1 = { ...tabP, sessionGeneration: 1 };
tabsById.set(tabP.id, p1);
const firstPage = deferred<HistoryMessage[]>();
pHistory = firstPage.promise;
await select(p1);
eq(pReads, beforeOne + 1, "omitted generation to one starts a separate read");
eq(controller?.state.items.length, 0, "generation zero body is gone before first positive generation settles");
eq(getTranscriptStore().peek(tabP.id, tabP.sessionPath!), undefined, "generation zero snapshot is retired");
await act(async () => {
  oldZero.resolve([userMessage("P0")]);
  eq(await zeroRead, undefined, "late generation zero response cannot seed generation one");
  firstPage.resolve([userMessage("P1")]);
});
await waitFor("generation one page", () => shows("P1"));
await select(tabA);
const warmReads = pReads;
await select(p1);
ok(shows("P1"), "same binding returns immediately");
eq(pReads, warmReads, "same binding and fingerprint issue no new history read");

await select(tabA);
const p2 = { ...tabP, sessionGeneration: 2 };
tabsById.set(tabP.id, p2);
const secondPage = deferred<HistoryMessage[]>();
pHistory = secondPage.promise;
await act(async () => { pushMeta(p2); await flushPromises(); });
eq(controller?.activeTabId, tabA.id, "background rebind keeps focus");
eq(controller?.itemsForTab(tabP.id)?.length, 0, "a push clears the old background pane before selection");
await select(p1); // sidebar snapshot still predates the push
eq(controller?.state.meta?.sessionGeneration, 2, "late sidebar identity does not undo the push");
eq(controller?.state.hydrating, true, "push-first selection waits for the replacement page");
eq(pReads, warmReads + 1, "switch and push share only the new generation read");
await act(async () => { pushMeta(p1); secondPage.resolve([userMessage("P2")]); });
await waitFor("pushed generation two", () => shows("P2"));
eq(controller?.state.meta?.sessionGeneration, 2, "a stale metadata push cannot roll back generation two");

const p3 = { ...tabP, sessionGeneration: 3 };
tabsById.set(tabP.id, p3);
const failedPage = deferred<HistoryMessage[]>();
pHistory = failedPage.promise;
const beforeFailure = pReads;
await act(async () => { await controller?.openProjectTab(p3.workspaceRoot, p3.topicId!); await flushPromises(); });
await act(async () => { failedPage.reject(new Error("P3 unavailable")); await failedPage.promise.catch(() => {}); });
await waitFor("same-tab source restoration", () => restoredReads === 1 && controller?.state.hydrating === true, 100);
eq(pReads, beforeFailure + 1 + HISTORY_AUTO_RETRY_LIMIT + 1, "recovery reads generation three after exhausting the failed load");
eq(controller?.state.meta?.sessionGeneration, 3, "restore respects the identity returned by the backend");
ok(!shows("P2") && !controller?.state.hydrateHistoryLoaded, "restore never marks source rows as replacement history");
await act(async () => { restoredPage.resolve([userMessage("P3")]); });
await waitFor("recovered P3", () => shows("P3") && !controller?.state.hydrating);

const beforeResume = pReads;
await act(async () => {
  const commit = await controller?.resumeSession(tabP.sessionPath!, tabP.id)?.surfaceReady;
  eq(commit?.outcome, "ready", "metadata accompanying an explicit resume does not supersede the resume");
});
ok(shows("P4") && controller?.state.meta?.sessionGeneration === 4, "post-resume metadata binds the already delivered page");
eq(pReads, beforeResume, "resume does not read the same page twice");
eq(mixedRenders.length, 0, `no render pairs new identity with old rows or placeholders: ${mixedRenders.join(",")}`);
// The click still knows O/3. ListTabs discovers O/4 at the SAME path and
// the follow (rather than switch-tab) owns the failing read.
await select(tabA);
await waitFor("A ready before follow", () => shows("history A") && !controller?.state.hydrating);
const o4 = { ...tabO, sessionGeneration: 4 };
tabsById.set(tabO.id, o4);
const failedFollow = deferred<HistoryMessage[]>();
heldTabOHistory = failedFollow.promise;
const beforeFollow = heldHistoryReads;
let followSwitch: Promise<TabMeta[] | undefined> | undefined;
await act(async () => {
  followSwitch = controller?.switchTab(tabO.id, reboundTabOGenerationThree);
  await flushPromises();
});
await waitFor("same-path follow started", () => controller?.state.hydrateReason === "session-follow" && heldHistoryReads > beforeFollow);
eq(controller?.state.meta?.sessionGeneration, 4, "runtime reconciliation follows generation four");
eq(controller?.state.items.length, 0, "the superseded click leaves no old rows during follow");
await act(async () => {
  failedFollow.reject(new Error("O4 follow failed"));
  await failedFollow.promise.catch(() => {});
});
await waitFor("A restored after follow failure", () => controller?.activeTabId === tabA.id, 100);
await followSwitch;
eq(heldHistoryReads, beforeFollow + 1 + HISTORY_AUTO_RETRY_LIMIT, "failed follow uses one retry budget");
eq(backendActiveId, tabA.id, "failed follow restores backend focus to A");
ok(shows("history A") && !controller?.state.backendActivationPending && !controller?.state.hydrating, "A is visible and usable again");
eq(sessionPipelineDiagnostics().activation?.outcome, "failed", "the failed click has a terminal activation record");

// Hold the O/4 runtime snapshot across a push to another file. The bridge
// reads by tab id, so following that stale path would cache O/5 under O/4.
const delayedList = deferred<TabMeta[]>();
heldListTabs = delayedList.promise;
heldListTabsStarted = false;
let delayedSwitch: Promise<TabMeta[] | undefined> | undefined;
await act(async () => {
  delayedSwitch = controller?.switchTab(tabO.id, o4);
  await flushPromises();
});
await waitFor("delayed runtime snapshot", () => heldListTabsStarted && backendActiveId === tabO.id);
const oldTabs = currentTabs();
const parent = { ...tabO, sessionGeneration: 5, sessionPath: "/repo/tab-o/sessions/parent.jsonl" };
tabsById.set(tabO.id, parent);
heldTabOHistory = Promise.resolve([userMessage("parent O")]);
await act(async () => { pushMeta(parent); });
await waitFor("parent page before stale ListTabs", () => shows("parent O") && !controller?.state.hydrating);
const beforeStale = heldHistoryReads;
await act(async () => { delayedList.resolve(oldTabs); await delayedSwitch; await flushPromises(); });
eq(controller?.state.meta?.sessionPath, parent.sessionPath, "late runtime snapshot cannot reinstall the previous path");
eq(controller?.state.meta?.sessionGeneration, 5, "late runtime snapshot cannot roll back the generation");
eq(heldHistoryReads, beforeStale, "late runtime snapshot triggers no stale-path read");
ok(shows("parent O") && !controller?.state.hydrating, "pushed history survives stale reconciliation");
await waitFor("replacement activation settled", () => sessionPipelineDiagnostics().activation?.outcome !== undefined);
eq(sessionPipelineDiagnostics().activation?.outcome, "ready", "a successful replacement settles the original click");
heldListTabs = Promise.resolve(oldTabs);
await act(async () => { await controller?.syncActiveTab(false); await flushPromises(); });
eq(controller?.state.meta?.sessionPath, parent.sessionPath, "a delayed active-tab sync also rejects the lower generation");
eq(heldHistoryReads, beforeStale, "active-tab sync does not read the retired path");
await select(tabA);
// Inspect the optimistic paint before a fresh list can hide a rollback.
const sidebarList = deferred<TabMeta[]>();
heldListTabs = sidebarList.promise;
heldListTabsStarted = false;
await act(async () => {
  delayedSwitch = controller?.switchTab(tabO.id, o4);
  await flushPromises();
});
await waitFor("sidebar reconciliation held", () => heldListTabsStarted && backendActiveId === tabO.id);
eq(controller?.state.meta?.sessionPath, parent.sessionPath, "stale click never publishes the retired path");
ok(shows("parent O"), "stale click does not clear the newer surface");
await act(async () => { sidebarList.resolve(currentTabs()); await delayedSwitch; });
await waitFor("stale sidebar click settled", () => !controller?.state.hydrating);
eq(controller?.state.meta?.sessionPath, parent.sessionPath, "a stale sidebar click keeps the newer file");
eq(getTranscriptStore().peek(tabO.id, o4.sessionPath!), undefined, "the old path never caches the new file's rows");

// An unsolicited same-generation path change stays fenced. The explicit
// resume, however, has already delivered the continuation's authoritative page.
await act(async () => { pushMeta(continuation); await flushPromises(); });
eq(controller?.state.meta?.sessionPath, parent.sessionPath, "a same-generation push cannot redirect history");
const beforeContinuation = heldHistoryReads;
await act(async () => {
  const commit = await controller?.resumeSession(parent.sessionPath, tabO.id)?.surfaceReady;
  eq(commit?.outcome, "ready", "resuming a parent settles on its continuation");
});
eq(controller?.state.meta?.sessionPath, continuation.sessionPath, "resume binds the actual continuation path");
eq(controller?.state.meta?.sessionGeneration, 5, "continuation keeps the same generation");
ok(shows("continued O") && !shows("parent O"), "only the directly returned continuation page is visible");
eq(heldHistoryReads, beforeContinuation, "no duplicate history request after explicit resume");
await act(async () => { root.unmount(); });
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
