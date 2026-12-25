// Run: node scripts/tsx-test.mjs src/__tests__/tl2482-inbox-sticky-cache.test.tsx
// tl2482 acceptance: two mailbox-panel defects (pack 169 B-group user report):
//   ① the top filter/control region scrolled out of view — fixed by a sticky
//     top block (toolbar + buckets + states + filters + multi checkall), z
//     over the list; tl2439 manage bar / manage region stay in flow AFTER it
//     (never nested/overlapping — read-first hierarchy preserved).
//   ② lazy-loaded pages were lost when switching Mail → Chat → Mail (the inbox
//     unmounts inside the Hub) — fixed by a Hub-owned session view-state cache
//     that restores loaded pages + filters + scrollTop on return with ZERO new
//     list requests, while an empty/corrupt cache still takes the original
//     first-page lazy-load path (counter-example red line).
// Plus: closing the Hub drops the cache so reopening still refreshes (tl2233
// placeholder semantics untouched), and the restore scroll event never causes
// an extra page fetch by itself (a real user scroll still does).
// All data is an in-memory fake bindings — no real mailbox is touched.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { CollabHubPanel, setCollabHubOpen } = await import("../components/CollabHubPanel");
const { LocaleProvider, preloadDetectedLocale } = await import("../lib/i18n");
const placeholder = await import("../lib/collabInboxPlaceholder");
type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;
type CollabMailSnapshot = import("../components/CollabInboxPanel").CollabMailSnapshot;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

const entryOf = (id: string) => ({
  id,
  from: "sc_alice",
  to: "sc_main",
  at: 1_700_000_000_000,
  threadId: id,
  bucket: "mention",
  preview: `preview ${id}`,
  delivered: true,
  read: false,
});

// ── CSS contract: sticky top block + manage region stays in flow ──────────
{
  const testDir = dirname(fileURLToPath(import.meta.url));
  const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8");
  const ruleBlock = (selector: string): string => {
    const start = styles.indexOf(`${selector} {`);
    assert.ok(start >= 0, `styles.css defines ${selector}`);
    return styles.slice(start, styles.indexOf("}", start));
  };
  const stickyRule = ruleBlock(".collab-inbox-panel__sticky");
  assert.match(stickyRule, /position:\s*sticky/, "① the top control block sticks while the list scrolls");
  assert.match(stickyRule, /top:\s*0/, "① the sticky block pins to the panel top");
  assert.match(stickyRule, /z-index:\s*var\(--z-/, "① the sticky block stacks above the list via an existing z token");
  assert.match(stickyRule, /background:/, "① the sticky block is opaque (rows never bleed through it)");
  // tl2439 manage toggle/region remain ordinary flow content (no sticky/absolute
  // positioning that could paint over or under the sticky top block).
  assert.doesNotMatch(ruleBlock(".collab-inbox-panel__managebar"), /position:\s*(sticky|absolute|fixed)/,
    "① the manage toggle bar stays in flow (does not overlap the sticky bar)");
  assert.doesNotMatch(ruleBlock(".collab-inbox-panel__maint"), /position:\s*(sticky|absolute|fixed)/,
    "① the manage region stays in flow (does not overlap the sticky bar)");
  // tl1238 sticky checkall base rule stays (visibility contract kept), but inside
  // the sticky block it must not re-stick over the toolbar.
  const checkallOverride = ruleBlock(".collab-inbox-panel__sticky .collab-inbox-panel__checkall");
  assert.match(checkallOverride, /position:\s*static/,
    "① the list-header select-all rides the sticky block instead of double-sticking");
}

// ── fake backend: 65 entries, page sizes recorded ─────────────────────────
const fixture = Array.from({ length: 65 }, (_, i) => entryOf(`m_${i}`));
const listLimits: number[] = [];
const calls: string[] = [];
const snapshotFor = (limit: number): CollabMailSnapshot => {
  const size = Math.min(limit, fixture.length);
  return {
    revision: "tl2482.1.0",
    settings: { retention: "7d" },
    total: fixture.length,
    returned: size,
    truncated: size < fixture.length,
    entries: fixture.slice(0, size),
    allTotal: fixture.length,
  };
};
const bindings: CollabInboxBindings = {
  async ListCollabMail(_bucket, _from, _to, _state, limit) {
    calls.push("ListCollabMail");
    listLimits.push(limit);
    return snapshotFor(limit);
  },
  async ListCollabMailChains() {
    calls.push("ListCollabMailChains");
    return { revision: "tl2482.1.0", settings: { retention: "7d" }, total: fixture.length, chains: [] };
  },
  async CountUnreadCollabMail() { return fixture.filter((e) => !e.read).length; },
  async DismissCollabMail() { calls.push("DismissCollabMail"); return snapshotFor(20); },
  async MarkCollabMailRead() { calls.push("MarkCollabMailRead"); return snapshotFor(20); },
  async UndismissCollabMail() { return snapshotFor(20); },
  async MarkCollabMailDecided() { return snapshotFor(20); },
  async SetCollabMailRetention() { return snapshotFor(20); },
  async SetCollabMailCleanupRule() { return snapshotFor(20); },
  async CleanCollabMailNow() { return { removed: 0, snapshot: snapshotFor(20) }; },
  async DeleteCollabMail() { return snapshotFor(20); },
  async ClearAllCollabMail() { return { removed: 0, snapshot: snapshotFor(20) }; },
};

await preloadDetectedLocale();
placeholder.invalidateCollabInboxPlaceholder();
window.localStorage.removeItem("collabHub.view");

const root = createRoot(document.getElementById("root")!);
await act(async () => {
  root.render(
    <LocaleProvider>
      <CollabHubPanel inboxBindings={bindings} />
    </LocaleProvider>,
  );
});
await act(async () => { setCollabHubOpen(true); });
await act(async () => { await sleep(10); });

const panel = (): HTMLElement | null => document.querySelector<HTMLElement>(".collab-inbox-panel");
const virtualTotal = (): string | null =>
  panel()?.querySelector(".collab-inbox-panel__vrows")?.getAttribute("data-virtual-total") ?? null;
const pin = (el: HTMLElement, prop: string, value: number) =>
  Object.defineProperty(el, prop, { configurable: true, value });

// ════════════════ ① top filter region sticky + manage isolation ═══════════
assert.ok(panel(), "the mail view renders the inbox panel");
assert.deepEqual(listLimits, [20], "counter-example (empty cache, first entry): original first-page lazy load runs");
assert.equal(virtualTotal(), "20", "counter-example: first page of 20 entries is rendered");
{
  const sticky = panel()!.querySelector<HTMLElement>(".collab-inbox-panel__sticky");
  assert.ok(sticky, "① the top filter block renders as one sticky container");
  assert.ok(sticky!.querySelector(".collab-inbox-panel__toolbar"), "① the view/sort/multi toolbar lives in the sticky block");
  assert.ok(sticky!.querySelector(".collab-inbox-panel__buckets"), "① the bucket tabs live in the sticky block");
  assert.ok(sticky!.querySelector(".collab-inbox-panel__filters"), "① the sender/recipient filters live in the sticky block");
  const managebar = panel()!.querySelector<HTMLElement>(".collab-inbox-panel__managebar");
  assert.ok(managebar, "① the manage toggle bar renders");
  assert.equal(sticky!.contains(managebar), false, "① the manage bar is NOT nested inside the sticky block");
  assert.ok(
    sticky!.compareDocumentPosition(managebar!) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING,
    "① the manage bar follows the sticky block in document order (no overlap at top of list)",
  );
  // Open manage region: stays in flow after the sticky block.
  await act(async () => { (managebar!.querySelector(".collab-inbox-panel__managetoggle") as HTMLButtonElement).click(); });
  await act(async () => { await sleep(0); });
  const maint = panel()!.querySelector<HTMLElement>(".collab-inbox-panel__maint");
  assert.ok(maint, "① the manage region expands");
  assert.equal(sticky!.contains(maint), false, "① the manage region is NOT swallowed by the sticky block");
  assert.ok(
    sticky!.compareDocumentPosition(maint!) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING,
    "① the manage region follows the sticky block (same-screen stack, no overlap)",
  );
  // Collapse manage again.
  await act(async () => { (panel()!.querySelector(".collab-inbox-panel__managetoggle") as HTMLButtonElement).click(); });
  await act(async () => { await sleep(0); });
  // Multi-select header check-all joins the sticky block (stays visible, no double stick).
  const multiBtn = Array.from(panel()!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__toolbar button"))
    .find((b) => b.textContent === "Multi-select");
  assert.ok(multiBtn, "① the multi-select toggle is reachable in the sticky toolbar");
  await act(async () => { multiBtn!.click(); });
  await act(async () => { await sleep(0); });
  const checkall = panel()!.querySelector<HTMLElement>(".collab-inbox-panel__checkall");
  assert.ok(checkall, "① the header select-all renders in multi mode");
  assert.ok(sticky!.contains(checkall!), "① the header select-all rides the sticky block");
  const exitBtn = Array.from(panel()!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__toolbar button"))
    .find((b) => b.textContent === "Exit multi-select");
  await act(async () => { exitBtn!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(panel()!.querySelector(".collab-inbox-panel__sticky .collab-inbox-panel__checkall"), null,
    "① the select-all leaves the sticky block with multi mode");
}

// ════════════════ ② lazy-loaded pages survive Mail → Chat → Mail ══════════
{
  const scroller = panel()!;
  pin(scroller, "clientHeight", 400);
  pin(scroller, "scrollHeight", 1000);
  // Scroll near the bottom → +20 (second segment).
  scroller.scrollTop = 600;
  await act(async () => { scroller.dispatchEvent(new dom.window.Event("scroll", { bubbles: true })); });
  await act(async () => { await sleep(10); });
  assert.deepEqual(listLimits, [20, 40], "② scrolling near the bottom lazy-loads the next segment");
  assert.equal(virtualTotal(), "40", "② 40 entries are loaded after the first lazy segment");
  // Scroll near the bottom again → +20 (third segment).
  await act(async () => { scroller.dispatchEvent(new dom.window.Event("scroll", { bubbles: true })); });
  await act(async () => { await sleep(10); });
  assert.deepEqual(listLimits, [20, 40, 60], "② the second scroll loads another segment (≥2 segments loaded)");
  assert.equal(virtualTotal(), "60", "② 60 entries are loaded");
  const requestsBeforeSwitch = listLimits.length;
  // Park the reading position at 600 with a tall scrollHeight so this write itself
  // does not grow another page; a restore-triggered scroll event will look "near
  // bottom" under a shorter scrollHeight to prove the restore guard suppresses it.
  pin(scroller, "scrollHeight", 5000);
  scroller.scrollTop = 600;
  await act(async () => { scroller.dispatchEvent(new dom.window.Event("scroll", { bubbles: true })); });
  assert.equal(listLimits.length, requestsBeforeSwitch, "② parking the scroll position fires no request");

  const tabs = () => Array.from(document.querySelectorAll<HTMLButtonElement>(".collab-hub-panel__view"));
  await act(async () => { tabs().find((b) => b.textContent === "Chat")!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(panel(), null, "② switching to the chat tab unmounts the inbox panel");
  assert.equal(listLimits.length, requestsBeforeSwitch, "② switching tabs fires no request");

  await act(async () => { tabs().find((b) => b.textContent === "Mail")!.click(); });
  await act(async () => { await sleep(10); });
  const restored = panel();
  assert.ok(restored, "② switching back to mail remounts the inbox panel");
  assert.equal(virtualTotal(), "60", "② all three already-loaded pages (60 entries) come back as-is");
  assert.equal(listLimits.length, requestsBeforeSwitch, "② switching back re-issues ZERO list requests (no re-lazy-load)");
  assert.equal(restored!.scrollTop, 600, "② the reading scroll position is restored in place");
  assert.equal(restored!.querySelector(".collab-inbox-panel__refreshing"), null, "② restored cache is not marked as a stale placeholder");

  // Restore-triggered scroll event (browser fires after programmatic scrollTop):
  // even though scrollTop 600 looks near-bottom under scrollHeight 1000, the
  // guard suppresses the lazy-load once — restoring must not re-request a page.
  pin(restored!, "clientHeight", 400);
  pin(restored!, "scrollHeight", 1000);
  await act(async () => { restored!.dispatchEvent(new dom.window.Event("scroll", { bubbles: true })); });
  await act(async () => { await sleep(10); });
  assert.equal(listLimits.length, requestsBeforeSwitch, "② the scroll event caused by restoring does not trigger a lazy fetch");
  // A real subsequent user scroll still lazy-loads (guard is one-shot; lazy-load
  // mechanism itself is unchanged).
  await act(async () => { restored!.dispatchEvent(new dom.window.Event("scroll", { bubbles: true })); });
  await act(async () => { await sleep(10); });
  assert.deepEqual(listLimits, [20, 40, 60, 80], "② a real user scroll after restore lazy-loads normally");
  assert.equal(virtualTotal(), "65", "② the tail page fills to the full fixture (65 entries)");

  // The query travels with the snapshot: a filtered view restored after a tab
  // round-trip keeps its filter selection (never pairs old rows with a new
  // filter) and still issues zero requests on return.
  const approvalBucket = Array.from(panel()!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__bucket"))
    .find((b) => b.textContent === "Approvals")!;
  await act(async () => { approvalBucket.click(); });
  await act(async () => { await sleep(10); });
  assert.equal(listLimits[listLimits.length - 1], 20, "② switching bucket starts the new query from its first page");
  const limitsAfterBucket = listLimits.length;
  await act(async () => { tabs().find((b) => b.textContent === "Chat")!.click(); });
  await act(async () => { await sleep(0); });
  await act(async () => { tabs().find((b) => b.textContent === "Mail")!.click(); });
  await act(async () => { await sleep(10); });
  assert.equal(listLimits.length, limitsAfterBucket, "② returning restores the cached filtered view without a new request");
  assert.equal(
    panel()!.querySelector(".collab-inbox-panel__bucket--on")?.textContent,
    "Approvals",
    "② the cached filter selection comes back together with its snapshot",
  );
}

// ════════════════ close/reopen still refreshes (cache is session-scoped) ═══
{
  // Clear the placeholder so the reopen path is observable purely from requests.
  placeholder.invalidateCollabInboxPlaceholder();
  const beforeClose = listLimits.length;
  await act(async () => {
    (document.querySelector(".collab-hub-panel__close") as HTMLButtonElement).click();
  });
  await act(async () => { await sleep(0); });
  assert.equal(document.querySelector(".collab-hub-panel"), null, "closing the hub unmounts the panel");
  await act(async () => { setCollabHubOpen(true); });
  await act(async () => { await sleep(10); });
  assert.ok(panel(), "reopening the hub remounts the inbox panel");
  assert.deepEqual(listLimits.slice(beforeClose), [20], "closing the hub drops the in-memory cache — reopening refreshes from the first page");
  assert.equal(virtualTotal(), "20", "reopened panel starts at the first page again");
}

placeholder.invalidateCollabInboxPlaceholder();
await act(async () => { setCollabHubOpen(false); });
await act(async () => { root.unmount(); });
console.log("tl2482 inbox sticky + view-state cache: all assertions passed");
