// Run: node scripts/tsx-test.mjs src/__tests__/tl2588-session-routing.test.tsx
import { strict as assert } from "node:assert";
import { isDeepStrictEqual } from "node:util";
import { JSDOM } from "jsdom";
import type { RemoteTabOpenOptions, TabMeta } from "../lib/types";
import type { RemoteNavigationCommand } from "../lib/remoteNavigationCommands";
import type { PendingNavigationRequest } from "../lib/openTopicCoalescing";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage,
  Node: dom.window.Node, Element: dom.window.Element, HTMLElement: dom.window.HTMLElement,
  Event: dom.window.Event, CustomEvent: dom.window.CustomEvent, MouseEvent: dom.window.MouseEvent, KeyboardEvent: dom.window.KeyboardEvent,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window), IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
window.HTMLElement.prototype.scrollIntoView = () => {};
const writes: string[] = [];
Object.defineProperty(navigator, "clipboard", { value: { writeText: async (s: string) => { writes.push(s); } } });
const { act, StrictMode, useRef, useState } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider, preloadLocale, t } = await import("../lib/i18n");
const { ToastProvider } = await import("../lib/toast");
const { ProjectTree } = await import("../components/ProjectTree");
const { RemoteNavigationHarness } = await import("./helpers/RemoteNavigationHarness");
const { RemoteNavigationContext, useRemoteNavigationCommand } = await import("../lib/remoteNavigationCommands");
const { captureRemoteForeground, useRemoteTabSwitch } = await import("../lib/useRemoteTabSwitch");
const { enqueueNavigationRequest } = await import("../lib/openTopicCoalescing");
const { readActivityKeyFromTab, loadReadActivityStore, READ_ACTIVITY_STORAGE_KEY } = await import("../lib/readActivity");
const { topicIsActive, projectTreeTopicHasUnreadActivity } = await import("../lib/projectTreeTopic");
const { TopicbarMoreMenuContent } = await import("../components/TopicbarMoreMenuContent");
const { useRemoteStore } = await import("../store/remote");
const { useTopicShortcuts } = await import("../lib/topicShortcuts");
const { TabBar } = await import("../components/TabBar");
const { channelTabMeta, openChannelTab, activateChannelTab, loadActiveChannelTabId } = await import("../lib/channelTabStore");
const { subagentReplayTabMeta, openSubagentReplayTab, activateSubagentReplayTab, loadActiveSubagentReplayTabId } = await import("../lib/subagentReplayTabs");
const { setSplitViewEnabled } = await import("../lib/splitView");
const { useSplitView } = await import("../lib/useSplitView");

let passed = 0;
let failed = 0;
function check(actual: unknown, expected: unknown, label: string) {
  if (isDeepStrictEqual(actual, expected)) {
    passed++;
  } else {
    failed++;
    process.stderr.write(`FAIL ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
  }
}
const root = createRoot(document.getElementById("root")!);
const buttons = (selector: string) => Array.from(document.querySelectorAll<HTMLButtonElement>(selector));
const click = async (button: HTMLButtonElement) => act(async () => button.click());
async function key(target: Document | Element, key: string, ctrlKey = false) {
  await act(async () => {
    target.dispatchEvent(new window.KeyboardEvent("keydown", { key, ctrlKey, shiftKey: key === "F10", bubbles: true, cancelable: true }));
  });
}
async function locale(lang: "zh" | "en" | "zh-TW") {
  Object.defineProperty(navigator, "language", { configurable: true, value: lang });
  await preloadLocale(lang);
}

const workspace = "/repo";
const hosts = ["host-a", "host-b"];
const channelEntry = { ref: "room", name: "Shared" };
const replayEntry = { sessionPath: "/sessions/one", ref: "child", title: "Shared", running: false };
const channel = channelTabMeta(channelEntry, false);
const replay = subagentReplayTabMeta(replayEntry, false);
let pinned = "host-b";
let offline = false;
let blockOpen: Promise<void> | undefined;
let blockFocus: Promise<void> | undefined;
let rejectFocus = false;
let intent = 0;
function gate() {
  let release!: () => void;
  const pending = new Promise<void>(resolve => { release = resolve; });
  return { pending, release };
}
const sessions = (host: string) => ["one", "two", "three"].map((name, index) => ({
  name, title: "Shared", path: "/sessions/" + name, turns: 1, lastActivityAt: 1000, pinned: host === pinned && index === 0,
}));
const local = sessions("local").map(({ name, path, title }, index) => ({
  key: "topic-" + name, kind: "topic" as const, root: workspace, label: title, sessionPath: path, lastActivityAt: 1000,
  topicId: "topic_20261231-120000_" + String(index + 1).repeat(16),
}));
const opened: unknown[] = [];
const focused: string[] = [];
const normal: TabMeta = {
  id: "tab_" + "1".repeat(32), label: "Shared", topicTitle: "Shared", topicId: local[0].topicId, scope: "project", mode: "normal",
  workspaceName: "Same", workspaceRoot: workspace, cwd: workspace, ready: true, running: false, active: false,
};
// The Go registry reuses a tab per host and workspace. Only the qualified topic and path change.
function remoteMeta(hostId: string, name: string): TabMeta {
  return { ...normal, id: "tab_" + hostId.slice(-1).repeat(32), remote: { hostId, workspace },
    remoteState: "ready", topicId: [hostId, workspace, name].join("\0"), sessionPath: "/sessions/" + name };
}
const remoteTab = remoteMeta("host-a", "one");
const handleOpenTopic = (scope: string, root: string, id: string, path?: string) => {
  opened.push(["local", scope, root, id, path]);
};
const bridge: Record<string, unknown> = {
  GetProjectTreeSnapshot: async () => ({
    revision: 1, catalog: { state: "ready" }, projects: [
      { key: "local", kind: "project", label: "Same", root: workspace, children: local },
      ...hosts.map(hostId => ({ key: hostId, kind: "project", label: "Same",
        root: "remote-project:" + hostId + ":" + workspace, remote: { hostId, workspace }, children: [] })),
    ],
  }),
  ListProjectTopics: async ({ workspaceRoot }: { workspaceRoot: string }) =>
    ({ items: workspaceRoot === workspace ? local : [], revision: 1, complete: true, nextCursor: "" }),
  GetProjectTreeRuntimeSnapshot: async () => ({ revision: 0, topics: [] }),
  GetProjectGroups: async () => ({ groups: [], revision: 1, applied: true }),
  IsolatedWorktreeAvailability: async () => ({ available: false }),
  ExternalOpeners: async () => ({ openers: [] }),
  ManageSessionsList: async () => [],
  Platform: async () => "windows",
  RemoteConnectionStatuses: async () => hosts.map(hostId => ({ hostId, state: "connected" })),
  RemoteServerStatus: async (hostId: string) => ({ hostId, workspace, state: "ready" }),
  RemoteProjectSessions: async (hostId: string) => sessions(hostId),
  EnsureRemoteProjectSessions: async (hostId: string) => sessions(hostId),
  SetActiveTab: async (id: string) => {
    focused.push(id);
    await blockFocus;
    if (rejectFocus) throw new Error("focus failed");
  },
  OpenRemoteProjectTab: async (hostId: string, root: string, options: RemoteTabOpenOptions) => {
    opened.push([hostId, root, options]);
    await blockOpen;
    if (offline) throw new Error("offline");
    return remoteMeta(hostId, options.sessionName ?? "");
  },
};
Object.defineProperty(window, "go", { value: { main: { App: new Proxy(bridge, {
  get: (target, prop: string) => target[prop] ?? (async () => undefined),
}) } } });

function Sidebar({ enabled, initial }: { enabled: boolean; initial?: TabMeta }) {
  const open = useRemoteNavigationCommand();
  const [active, setActive] = useState<string | undefined>(initial?.id ?? normal.id);
  const [adopted, setAdopted] = useState(initial);
  const queue = useRef({ seqRef: { current: 0 }, runningRef: { current: false },
    pendingRef: { current: null as PendingNavigationRequest<{ run: () => Promise<void> }> | null } });
  const switchRemote = useRemoteTabSwitch({
    activeTabIdRef: useRef<string | undefined>(active), setActiveTabId: setActive,
    beginNavigation: () => 1, requireRegisteredNavigation: async () => {},
    navigationCanComplete: seq => seq === intent, navigationIsCurrent: seq => seq === intent,
    confirmBackendActiveTab: () => {}, reassertVisibleTab: async () => {},
  });
  const { showBadges, onVisibleTopicsChange } = useTopicShortcuts(enabled, "windows");
  const navigate: RemoteNavigationCommand = async (ref, options) => {
    const foregroundCurrent = captureRemoteForeground();
    const seqIntent = ++intent;
    let result: Awaited<ReturnType<RemoteNavigationCommand>> = { status: "cancelled", reason: "superseded" };
    const run = async () => {
      const outcome = await open(ref, options);
      if (seqIntent !== intent) return;
      if (outcome.status === "completed" && outcome.value) {
        try {
          if (!await switchRemote(outcome.value, seqIntent, foregroundCurrent)) return;
        } catch (error) {
          result = { status: "failed", error };
          return;
        }
        if (seqIntent !== intent) return;
        setAdopted(outcome.value);
      }
      result = outcome;
    };
    await enqueueNavigationRequest(queue.current, { run }, request => request.run());
    return result;
  };
  return <RemoteNavigationContext.Provider value={navigate}>
    <output data-focused={active} data-topic={adopted?.topicId} />
    <ProjectTree variant={initial ? "workbench" : "classic"} timeFilter="all" onTimeFilterChange={() => {}} searchExpanded
      activeScope={adopted?.scope} activeWorkspaceRoot={adopted?.workspaceRoot} activeTopicId={adopted?.topicId}
      activeSessionPath={adopted?.sessionPath} activeRemote={adopted?.remote}
      onAddProject={async () => {}} onOpenTopic={handleOpenTopic} shortcutPlatform="windows"
      showShortcutBadges={showBadges} onVisibleTopicsChange={onVisibleTopicsChange} />
  </RemoteNavigationContext.Provider>;
}
async function mountSidebar(enabled = true, initial?: TabMeta) {
  await act(async () => root.render(<StrictMode><LocaleProvider><ToastProvider><RemoteNavigationHarness>
    <Sidebar enabled={enabled} initial={initial} />
  </RemoteNavigationHarness></ToastProvider></LocaleProvider></StrictMode>));
}
async function search(query: string) {
  const input = document.querySelector<HTMLInputElement>(".project-tree__search input")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!.call(input, query);
    input.dispatchEvent(new window.Event("input", { bubbles: true }));
  });
}
async function shortcut(index: number) {
  await key(document, String(index), true);
  return opened.splice(0);
}
async function clickRow(index: number) {
  await click(buttons(".project-tree__topic-main")[index - 1]);
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 215)); });
  return opened.splice(0);
}
function remote(host: string, name = "one") {
  return [host, workspace, { sessionName: name, sessionPath: "/sessions/" + name, sessionTitle: "Shared" }];
}

await locale("zh");
await mountSidebar();
const folders = buttons(".project-tree__folder-main");
assert.equal(folders.length, 3);
for (const folder of folders) if (folder.getAttribute("aria-expanded") !== "true") await click(folder);
assert.equal(buttons(".project-tree__topic-main").length, 9, document.body.textContent ?? "");
const targets: unknown[] = [];
for (let i = 1; i <= 9; i++) {
  const clicked = await clickRow(i);
  assert.equal(clicked.length, 1);
  targets.push(clicked[0]);
  const clickFocus = focused.splice(0);
  if (i === 1) check(clickFocus, [remoteMeta("host-b", "one").id], "pinned click binds the remote tab");
  const topic = document.querySelector("output")?.dataset.topic;
  check(await shortcut(i), clicked, "Ctrl+" + i + " matches the clicked bridge target");
  check(document.querySelector("output")?.dataset.topic, topic, "Ctrl+" + i + " adopted topic");
  check(focused.splice(0), clickFocus, "Ctrl+" + i + " backend focus");
  if (clickFocus.length) check(document.querySelector("output")?.dataset.focused, clickFocus[0], "active tab");
}
check(targets[0], remote("host-b"), "pinned remote row");
for (const name of ["one", "two", "three"]) {
  for (const host of hosts) check(targets.some(x => isDeepStrictEqual(x, remote(host, name))), true, host + "/" + name);
  const id = local.find(row => row.sessionPath === "/sessions/" + name)!.topicId;
  check(targets.some(x => isDeepStrictEqual(x, ["local", "project", workspace, id, "/sessions/" + name])), true, "local/" + name);
}
await key(document, "Control", true);
await act(async () => { await new Promise(resolve => setTimeout(resolve, 265)); });
check(Array.from(document.querySelectorAll(".project-tree__topic-shortcut"), el => el.textContent),
  Array.from({ length: 9 }, (_, i) => "Ctrl+" + (i + 1)), "badges follow committed row order");
await click(buttons(".project-tree__topic-main")[4]);
await key(document, "1", true);
await act(async () => { await new Promise(resolve => setTimeout(resolve, 215)); });
check(opened.splice(0), [remote("host-b")], "older click cannot steal focus after shortcut");
await click(folders[1]);
check(await shortcut(9), [], "collapsed rows cannot be opened");
await search("host-b");
check(await shortcut(1), [remote("host-b")], "filtered host");
check(await shortcut(4), [], "filtered-out slot");
await search("absent");
check(await shortcut(1), [], "no visible match");
await search("host-b");
offline = true;
await act(async () => useRemoteStore.getState().setStatuses([{ hostId: "host-b", state: "stopped" }]));
focused.length = 0;
check(await clickRow(1), [remote("host-b")], "offline click never falls through");
check(document.body.textContent?.includes(t("remote.tree.retryHint")), true, "click recovery hint");
check(await shortcut(1), [remote("host-b")], "offline attempt never falls through");
check(focused, [], "failed open cannot rebind focus");
check(document.body.textContent?.includes("offline"), true, "remote open error");
check(document.body.textContent?.includes(t("remote.tree.retryHint")), true, "recovery hint");
offline = false;
pinned = "host-a";
await act(async () => useRemoteStore.getState().setStatuses(hosts.map(hostId => ({ hostId, state: "connected" }))));
await search("Shared");
check(await shortcut(1), [remote("host-a")], "new pin after reconnect");
await search("host-b");
check(await shortcut(1), [remote("host-b")], "reconnected host");
await mountSidebar(false);
check(await shortcut(1), [], "sidebar navigation disabled");
await act(async () => root.render(null));

const readKeys = () => Object.keys(loadReadActivityStore()).sort();
const current = () => document.querySelector("output")!.dataset;
const hostB = remoteMeta("host-b", "one");
for (const node of [local[0], { ...local[0], kind: "session" as const }]) {
  const active = [hostB.scope, workspace, hostB.topicId, hostB.sessionPath] as const;
  check(topicIsActive(node, ...active), false, node.kind + " cannot match a remote path");
  check(projectTreeTopicHasUnreadActivity(node, {}, ...active), true, node.kind + " remains unread");
}
localStorage.removeItem(READ_ACTIVITY_STORAGE_KEY);
pinned = "host-b";
await mountSidebar(true, hostB);
const workbenchFolders = buttons(".project-tree__folder-main");
for (const folder of workbenchFolders) if (folder.getAttribute("aria-expanded") !== "true") await click(folder);
const localFolder = workbenchFolders.find(el => !el.querySelector(".project-tree__remote-badge"))!;
check(Boolean(localFolder.closest(".project-tree__folder--active")), false, "same-root local project inactive");
check(buttons(".project-tree__folder--active .project-tree__remote-badge").length, 1, "one active remote project");
check(buttons(".project-tree__topic--active").length, 1, "one active topic across identical paths");
check(readKeys(), [readActivityKeyFromTab(hostB)], "active effect reads only host B");
await key(localFolder, "F10");
check(item(t("projectTree.archiveConversation")).disabled, true, "local project cannot archive a remote topic");
await key(document, "Escape");
await key(buttons(".project-tree__topic--pinned .project-tree__topic-main")[0], "F10");
await click(item(t("projectTree.markRead")));
check(readKeys(), sessions("host-b").map(s => readActivityKeyFromTab(remoteMeta("host-b", s.name))).sort(),
  "mark-read menu stays on the selected host");
await act(async () => root.render(null));

localStorage.removeItem(READ_ACTIVITY_STORAGE_KEY);
await mountSidebar();
await search("host-b");
opened.length = focused.length = 0;
const first = gate();
blockOpen = first.pending;
await key(document, "1", true);
await key(document, "2", true);
check(readKeys(), [], "pending opens do not mark either session read");
blockOpen = undefined;
await act(async () => { first.release(); });
const second = remoteMeta("host-b", "three");
check(opened.splice(0), [remote("host-b"), remote("host-b", "three")], "latest session in same workspace reaches bridge");
check(focused.splice(0), [second.id], "only latest request takes focus");
check(current().topic, second.topicId, "reused tab adopts the second topic");
check(readKeys(), [readActivityKeyFromTab(second)], "only the adopted topic is read");
const intervening = gate();
blockFocus = intervening.pending;
await search("host-a");
const beforeOverlay = { ...current() };
await key(document, "1", true);
openChannelTab(channelEntry);
blockFocus = undefined;
await act(async () => { intervening.release(); });
check(loadActiveChannelTabId(), channel.id, "newer channel foreground is not dismissed by late focus");
check({ ...current() }, beforeOverlay, "newer channel selection cancels pending remote adoption");
for (const overlay of [channel, replay]) {
  const isChannel = overlay === channel;
  const activeOverlay = isChannel ? loadActiveChannelTabId : loadActiveSubagentReplayTabId;
  if (isChannel) openChannelTab(channelEntry);
  else openSubagentReplayTab(replayEntry);
  const host = isChannel ? "host-a" : "host-b";
  await search(host);
  const previous = { ...current() };
  const previousRead = readKeys();
  const stale = gate();
  blockFocus = stale.pending;
  await key(document, "1", true);
  check(activeOverlay(), overlay.id, "still covered pending focus " + overlay.id);
  check({ ...current() }, previous, "no optimistic foreground " + overlay.id);
  intent++;
  blockFocus = undefined;
  await act(async () => { stale.release(); });
  check({ ...current() }, previous, "stale focus keeps previous foreground " + overlay.id);
  check(activeOverlay(), overlay.id, "stale focus keeps overlay " + overlay.id);
  rejectFocus = true;
  await key(document, "1", true);
  rejectFocus = false;
  check({ ...current() }, previous, "failed focus keeps previous foreground " + overlay.id);
  check(activeOverlay(), overlay.id, "failed focus keeps overlay " + overlay.id);
  check(readKeys(), previousRead, "stale/failed focus keeps unread " + overlay.id);
  await key(document, "1", true);
  check(activeOverlay(), null, "confirmed remote activation dismisses " + overlay.id);
  check(current().topic, remoteMeta(host, "one").topicId, "confirmed remote topic " + overlay.id);
  activateChannelTab(null);
  activateSubagentReplayTab(null);
}
opened.length = focused.length = 0;
await act(async () => root.render(null));

// A stale shell can retain a remote key after the corresponding host has gone.
bridge.GetProjectTreeSnapshot = async () => ({
  revision: 2, catalog: { state: "ready" }, projects: [{
    key: "orphan", kind: "project", label: "Same", root: workspace,
    children: [{ ...local[0], pinned: true, topicId: "gone\0/repo\0one" }],
  }],
});
await mountSidebar();
assert.equal(buttons(".project-tree__topic-main").length, 1);
check(await clickRow(1), [], "missing host blocks click");
check(await shortcut(1), [], "missing host blocks shortcut");
check(document.body.textContent?.includes(t("remote.tree.retryHint")), true, "missing host has recovery hint");
await act(async () => root.render(null));

const blank = { ...normal, id: "tab_" + "2".repeat(32), topicId: "" };
const other = { ...normal, id: "tab_" + "3".repeat(32), topicId: local[1].topicId };
const tabs = [normal, channel, replay, remoteTab, other, blank];
let split: string | null;
let view!: ReturnType<typeof useSplitView>;
const splitRequests: string[] = [];
function Strip({ active }: { active: string }) {
  view = useSplitView(tabs, active);
  split = view.splitState.secondaryTabId;
  return <TabBar tabs={tabs} activeTabId={active} splitTabId={split}
    onToggleSplit={id => { splitRequests.push(id); view.toggleSplit(id); }}
    onTabChange={() => {}} onTabClose={() => {}} onTabsClose={() => {}} onTabStopAndClose={() => {}}
    onTabsReorder={() => {}} onNewTab={() => {}} />;
}
function item(label: string) {
  const button = buttons('[role="menuitem"]').find(el => el.textContent?.replace("▸", "").trim() === label);
  assert.ok(button, `missing ${label} in ${document.body.textContent}`);
  return button;
}
async function menu(index: number, keyboard: boolean) {
  const tab = buttons(".tabbar__tab")[index];
  if (keyboard) await key(tab, index % 2 ? "ContextMenu" : "F10");
  else await act(async () => {
    tab.dispatchEvent(new window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, button: 2 }));
  });
}

setSplitViewEnabled(true);
for (const lang of ["zh", "zh-TW", "en"] as const) {
  await locale(lang);
  await act(async () => root.render(<LocaleProvider key={lang}><Strip active={blank.id} /></LocaleProvider>));
  for (const keyboard of [false, true]) {
    for (const [index, tab] of tabs.entries()) {
      const label = [lang, keyboard ? "keyboard" : "mouse", tab.id].join(" ");
      await menu(index, keyboard);
      const canSplit = tab === normal || tab === other;
      const splitButton = item(t("tabBar.splitView"));
      check(splitButton.disabled, !canSplit, label + " split availability");
      if (!canSplit && splitButton.disabled) {
        await click(splitButton);
        check(split!, null, label + " no unsupported split");
      }
      if (tab.remote) {
        check(buttons('[aria-haspopup="menu"][role="menuitem"]').length, 0, label + " no local copy menu");
      } else {
        const trigger = item(t("topicBar.copyInfo"));
        if (keyboard) {
          await key(trigger, "ArrowRight");
          await key(document.activeElement!, "End");
        } else await click(trigger);
        const copy = item(t("topicBar.copySessionId"));
        const publicId = tab === normal || tab === other;
        check(copy.disabled, !publicId, label + " ID availability");
        if (keyboard) check(document.activeElement === copy, publicId, label + " keyboard skips disabled ID");
        await click(copy);
        check(writes.splice(0), publicId ? [tab.topicId] : [], label + " clipboard");
      }
      await key(document, "Escape");
    }
  }
  await menu(0, true);
  await click(item(t("tabBar.splitView")));
  check(split!, normal.id, lang + " split the requested tab");
  await menu(tabs.length - 1, false);
  await click(item(t("tabBar.closeSplitView")));
  check(split!, null, lang + " close split");
}
for (const tab of [channel, replay, remoteTab]) {
  await act(async () => root.render(<LocaleProvider><Strip active={tab.id} /></LocaleProvider>));
  await menu(0, true);
  check(item(t("tabBar.splitView")).disabled, true, tab.scope + " cannot host a split");
  await key(document, "Escape");
}
await act(async () => root.render(<LocaleProvider><Strip active={blank.id} /></LocaleProvider>));
await act(async () => view.toggleSplit(normal.id));
await act(async () => view.setSplitTarget("both"));
splitRequests.length = 0;
async function dropOnSecondary(id: string) {
  const transfer = new Map([["text/plain", id]]);
  const dataTransfer = { setData: transfer.set.bind(transfer), getData: transfer.get.bind(transfer) };
  const drag = async (target: HTMLElement, type: string) => act(async () => {
    const event = new window.MouseEvent(type, { bubbles: true, cancelable: true });
    Object.defineProperty(event, "dataTransfer", { value: dataTransfer });
    target.dispatchEvent(event);
  });
  const source = tabs.filter(tab => tab.id !== split).findIndex(tab => tab.id === id);
  const strip = buttons(".tabbar__tab");
  if (source >= 0) await drag(strip[source], "dragstart");
  await drag(strip.at(-1)!, "drop");
}
for (const id of [channel.id, replay.id, remoteTab.id, blank.id, "unknown"]) {
  await dropOnSecondary(id);
  check(splitRequests.splice(0), [], "drop rejected before dispatch " + id);
  check(split!, normal.id, "drop preserves secondary " + id);
  await act(async () => view.toggleSplit(id));
  check(split!, normal.id, "execution rejects " + id);
  check(view.splitTarget, "both", "rejection preserves send target " + id);
}
await act(async () => setSplitViewEnabled(false));
await dropOnSecondary(other.id);
check(splitRequests.splice(0), [], "disabled feature blocks a valid local cross-group drop");
check(split!, normal.id, "disabled drop preserves the existing split");
await act(async () => setSplitViewEnabled(true));
await dropOnSecondary(other.id);
check(splitRequests.splice(0), [other.id], "valid drop dispatches once");
check(split!, other.id, "valid drop replaces the secondary pane");
await act(async () => view.toggleSplit(other.id));
check(view.splitTarget, "primary", "closing resets send target");
const savedToggle = view.toggleSplit;
await act(async () => view.toggleSplit(normal.id));
await act(async () => root.render(<LocaleProvider><Strip active={normal.id} /></LocaleProvider>));
check(split!, null, "switching to the right tab cannot leave a self-split");
await act(async () => savedToggle(normal.id));
check(split!, null, "stale callback checks the current primary");
await act(async () => setSplitViewEnabled(false));
await act(async () => view.toggleSplit(other.id));
check(split!, null, "disabled feature rejects direct entry");

await locale("zh");
for (const tab of [blank, remoteTab, { ...remoteTab, remote: undefined }, normal]) {
  await act(async () => root.render(<LocaleProvider key={tab.id + Boolean(tab.remote)}><TopicbarMoreMenuContent
    activeTab={tab} sessionHasContent={false} getSessionMarkdown={async () => ""}
    exportSession={() => {}} openChangedDock={() => {}} toggleTerminal={() => {}} openSessionSummary={() => {}}
    tasksOpen={false} copied={false} initialFocus="first" onClose={() => {}} onCopied={() => {}}
  /></LocaleProvider>));
  await click(item("复制和导出"));
  const moreId = item(t("topicBar.copySessionId"));
  check(moreId.disabled, tab !== normal, "More only offers public session IDs");
  await click(moreId);
  check(writes.splice(0), tab === normal ? [normal.topicId] : [], "More never copies a container or routing ID");
}
await act(async () => root.unmount());
dom.window.close();
process.stdout.write(`tl2588: ${passed} passed, ${failed} failed\n`);
if (failed) process.exitCode = 1;
