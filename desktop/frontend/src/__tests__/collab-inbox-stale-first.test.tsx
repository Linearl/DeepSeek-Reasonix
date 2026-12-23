// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/collab-inbox-stale-first.test.tsx
//
// tl2233 方案 B（前端旧快照先行 / stale-while-revalidate）验收 + 破坏即红对偶。
//
// 验收 2：首开（冷启动）先出上次快照 + 更新中标记，刷新完成后无标记。
// 验收 3（对偶）：新信到达后，下一次打开可见变化——占位只准当占位，挂载后
//   必有一次刷新把它替换；去掉那次刷新，本测试第一幕立即红。
// 验收 4：读失败仍走任务 587——微标不滞留、旧数据保留、「上次刷新失败」细条在，
//   绝不渲染成「暂无信件」。
//
// Harness note: react/react-dom must be imported AFTER the JSDOM globals are
// in place (same order as collab-inbox-panel); LocaleProvider 的字典经 dynamic
// import 异步就绪，render 前显式预载（collab-inbox-degraded 同款）。

import assert from "node:assert/strict";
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
const { CollabInboxPanel, setCollabInboxOpen } = await import("../components/CollabInboxPanel");
const { LocaleProvider, preloadDetectedLocale } = await import("../lib/i18n");
const placeholder = await import("../lib/collabInboxPlaceholder");
type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;
type CollabMailEntry = import("../components/CollabInboxPanel").CollabMailEntry;
type CollabMailSnapshot = import("../components/CollabInboxPanel").CollabMailSnapshot;

const entry = (over: Partial<CollabMailEntry> & { id: string }): CollabMailEntry => ({
  from: "sc_alice",
  to: "sc_main",
  at: 1_700_000_000_000,
  threadId: over.id,
  bucket: "mention",
  preview: "hello",
  delivered: true,
  read: false,
  ...over,
});
const snapOf = (entries: CollabMailEntry[], extra: Partial<CollabMailSnapshot> = {}): CollabMailSnapshot => ({
  revision: `r-${entries.length}`,
  settings: { retention: "7d" },
  total: entries.length,
  returned: entries.length,
  truncated: false,
  entries,
  allTotal: entries.length,
  ...extra,
});

// ── 第一部分：占位模块的纯函数口径 ─────────────────────────────────────────
{
  const P = placeholder;
  const KEY = "reasonix.collabInbox.placeholder";
  P.invalidateCollabInboxPlaceholder();
  assert.equal(P.loadCollabInboxPlaceholder(), null, "no placeholder before any successful read");

  // 裁到首屏：条目/returned 裁到页大小，truncated 翻真，总数照实。
  const big = snapOf(Array.from({ length: 60 }, (_, i) => entry({ id: `m${i}` })));
  P.saveCollabInboxPlaceholder(big, 20);
  const loaded = P.loadCollabInboxPlaceholder();
  assert.ok(loaded, "the saved placeholder loads back");
  assert.equal(loaded.entries.length, 20, "the placeholder carries only the first page");
  assert.equal(loaded.returned, 20, "returned is trimmed with the entries");
  assert.equal(loaded.truncated, true, "a trimmed placeholder reports itself truncated");
  assert.equal(loaded.total, 60, "the totals ride along untouched");
  assert.equal(big.entries.length, 60, "saving never mutates the caller's snapshot");

  // 降级快照不写（行集可能因锁而空）。
  P.invalidateCollabInboxPlaceholder();
  P.saveCollabInboxPlaceholder({ ...snapOf([entry({ id: "d1" })]), degraded: true }, 20);
  assert.equal(P.loadCollabInboxPlaceholder(), null, "a degraded snapshot is never persisted");

  // 过期不展示；时钟明显回拨的记录也不展示。
  const now = Date.now();
  P.saveCollabInboxPlaceholder(snapOf([entry({ id: "old1" })]), 20, now);
  assert.ok(P.loadCollabInboxPlaceholder(now), "a fresh placeholder is shown");
  assert.equal(
    P.loadCollabInboxPlaceholder(now + P.COLLAB_INBOX_PLACEHOLDER_MAX_AGE_MS + 1), null,
    "an expired placeholder is not shown",
  );
  assert.equal(P.loadCollabInboxPlaceholder(now - 120_000), null, "a record stamped in the future is not shown");

  // 损坏 / 形状不对的存储按「无占位」处理，绝不抛。
  window.localStorage.setItem(KEY, "{not json");
  assert.equal(P.loadCollabInboxPlaceholder(), null, "corrupted storage degrades to no placeholder");
  window.localStorage.setItem(KEY, JSON.stringify({ v: 1, at: Date.now(), snapshot: { revision: "x", total: "no", entries: "nope" } }));
  assert.equal(P.loadCollabInboxPlaceholder(), null, "a malformed snapshot is rejected");
  window.localStorage.setItem(KEY, JSON.stringify({ v: 99, at: Date.now(), snapshot: snapOf([]) }));
  assert.equal(P.loadCollabInboxPlaceholder(), null, "an unknown record version is rejected");
  window.localStorage.setItem(KEY, JSON.stringify({
    v: 1, at: Date.now(), snapshot: { ...snapOf([]), entries: [{ preview: "a row without an id" }] },
  }));
  assert.equal(P.loadCollabInboxPlaceholder(), null, "a record whose rows lost their id is rejected whole (the list keys rows by id)");

  // 默认查询判定：占位只为默认查询服务。
  assert.equal(P.isDefaultCollabInboxQuery(P.DEFAULT_COLLAB_INBOX_QUERY), true, "the default query is the default");
  assert.equal(P.isDefaultCollabInboxQuery({ ...P.DEFAULT_COLLAB_INBOX_QUERY, bucket: "approval" }), false, "a bucket filter is not the default");
  assert.equal(P.isDefaultCollabInboxQuery({ ...P.DEFAULT_COLLAB_INBOX_QUERY, showDismissed: true }), false, "showing hidden mail is not the default");
  assert.equal(P.isDefaultCollabInboxQuery({ ...P.DEFAULT_COLLAB_INBOX_QUERY, order: "asc" }), false, "ascending order is not the default");

  P.invalidateCollabInboxPlaceholder();
  assert.equal(P.loadCollabInboxPlaceholder(), null, "invalidate drops the placeholder");
}

// ── 第二部分：面板级行为 ───────────────────────────────────────────────────
// outcome = 下一次列表读取的结果（Error = 读取失败）；gate 不为 null 时读取
// 挂起到放行——用来观察「占位在屏 + 刷新在途」这段窗口。
let outcome: CollabMailSnapshot | Error = snapOf([]);
let gate: Promise<void> | null = null;
let listCalls = 0;
let listArgs: unknown[][] = [];
const bindings: CollabInboxBindings = {
  async ListCollabMail(...args) {
    listCalls += 1;
    listArgs.push(args);
    const held = gate;
    if (held) await held;
    if (outcome instanceof Error) throw outcome;
    return outcome;
  },
  async ListCollabMailChains() {
    return { revision: "r", settings: { retention: "7d" }, total: 0, chains: [] };
  },
  async CountUnreadCollabMail() {
    return 0;
  },
  async DismissCollabMail() {
    return outcome instanceof Error ? snapOf([]) : outcome;
  },
  async MarkCollabMailRead() {
    return outcome instanceof Error ? snapOf([]) : outcome;
  },
  async UndismissCollabMail() {
    return outcome instanceof Error ? snapOf([]) : outcome;
  },
  async MarkCollabMailDecided() {
    return outcome instanceof Error ? snapOf([]) : outcome;
  },
  async SetCollabMailRetention() {
    return outcome instanceof Error ? snapOf([]) : outcome;
  },
  async SetCollabMailCleanupRule() {
    return outcome instanceof Error ? snapOf([]) : outcome;
  },
  async CleanCollabMailNow() {
    return { removed: 0, snapshot: outcome instanceof Error ? snapOf([]) : outcome };
  },
  async DeleteCollabMail() {
    return outcome instanceof Error ? snapOf([]) : outcome;
  },
  async ClearAllCollabMail() {
    return { removed: 0, snapshot: outcome instanceof Error ? snapOf([]) : outcome };
  },
};

const text = () => document.body.textContent ?? "";
const holdRefresh = () => {
  let release!: () => void;
  gate = new Promise<void>((resolve) => { release = resolve; });
  return () => {
    gate = null;
    release();
  };
};
// 协作中心嵌入形态下离开信件视图即卸载——用「卸载再挂载」重现「重新打开」。
const mountOpen = async () => {
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <CollabInboxPanel bindings={bindings} />
      </LocaleProvider>,
    );
  });
  await act(async () => setCollabInboxOpen(true));
  return root;
};
const marker = () => document.querySelector('.collab-inbox-panel__refreshing[role="status"]');

await preloadDetectedLocale();
placeholder.invalidateCollabInboxPlaceholder();

// 第一幕（验收 2 + 对偶）：上次快照 1 封；关闭期间到了 1 封新信。重开 → 占位先出
// + 更新中微标、无「读取中」；放行刷新 → 新信可见、微标消失、占位被新结果刷新。
placeholder.saveCollabInboxPlaceholder(snapOf([entry({ id: "old_mail", preview: "stale preview" })]), 20);
outcome = snapOf([
  entry({ id: "new_mail", preview: "arrived while closed" }),
  entry({ id: "old_mail", preview: "stale preview" }),
]);
let release = holdRefresh();
let root = await mountOpen();
assert.match(text(), /stale preview/, "the previous snapshot renders at once on reopen");
assert.doesNotMatch(text(), /arrived while closed/, "the new mail is not on screen yet (the refresh is held)");
assert.ok(marker(), "the updating marker shows while the placeholder is on screen");
assert.doesNotMatch(text(), /Loading mail…/, "no loading state once a placeholder is available");
assert.equal(listCalls, 1, "mounting kicks exactly one refresh — the placeholder never replaces it");
release();
await act(async () => {});
assert.match(text(), /arrived while closed/, "the fresh result replaces the placeholder (new mail is visible)");
assert.doesNotMatch(text(), /Updating…/, "the marker is gone once the refresh lands");
assert.equal(marker(), null, "the marker leaves the DOM");
assert.equal(
  (placeholder.loadCollabInboxPlaceholder()?.entries[0] as CollabMailEntry | undefined)?.id, "new_mail",
  "the successful default-query read refreshes the placeholder",
);
await act(async () => root.unmount());

// 第二幕（写操作作废占位；非默认查询不写占位）：占位此刻是 2 封的默认快照。
// 点「立即清理」（写操作）→ 占位作废（重开不得闪现已清理的信）。
assert.equal(placeholder.loadCollabInboxPlaceholder()?.entries.length, 2, "precondition: the placeholder holds the default snapshot");
outcome = snapOf([entry({ id: "old_mail", preview: "stale preview" })]);
root = await mountOpen();
await act(async () => {});
// tl2439：维护区收进「管理信箱」折叠区（默认收起）——先展开再取「立即清理」。
const manageToggleBtn = document.querySelector<HTMLButtonElement>(".collab-inbox-panel__managetoggle");
assert.ok(manageToggleBtn, "the manage-mailbox toggle renders");
await act(async () => { manageToggleBtn.click(); });
await act(async () => {});
const cleanNow = Array.from(document.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__maint button"))
  .find((btn) => btn.textContent === "Clean now");
assert.ok(cleanNow, "the clean-now button is in the maintenance region");
await act(async () => { cleanNow!.click(); });
assert.equal(placeholder.loadCollabInboxPlaceholder(), null, "a successful write invalidates the placeholder");

// 非默认查询（审批桶）读取成功 → 占位仍为空（占位只服务默认查询）。
listArgs = [];
await act(async () => {
  Array.from(document.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__bucket"))
    .find((btn) => btn.textContent === "Approvals")!.click();
});
await act(async () => {});
assert.equal(listArgs.pop()?.[0], "approval", "precondition: the approvals bucket was queried");
assert.equal(placeholder.loadCollabInboxPlaceholder(), null, "a non-default query never writes the placeholder");
// 切回「全部」= 默认查询 → 占位重新写入。
await act(async () => {
  Array.from(document.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__bucket"))
    .find((btn) => btn.textContent === "All")!.click();
});
await act(async () => {});
assert.equal(placeholder.loadCollabInboxPlaceholder()?.entries.length, 1, "the default query writes the placeholder again");
await act(async () => root.unmount());

// 第三幕（验收 4）：重开时占位在屏、刷新失败 → 微标不滞留；旧数据保留；任务 587
// 的「上次刷新失败」细条在；绝不渲染成「暂无信件」；占位不被失败刷新改写。
outcome = new Error("gateway closed (tl2233 fixture)");
release = holdRefresh();
root = await mountOpen();
assert.match(text(), /stale preview/, "precondition: the placeholder is on screen");
assert.ok(marker(), "precondition: the marker shows while the refresh is in flight");
release();
await act(async () => {});
await act(async () => {});
assert.equal(marker(), null, "the marker does not linger after a failed refresh");
assert.doesNotMatch(text(), /Updating…/, "no updating text after a failed refresh");
assert.match(text(), /stale preview/, "the previous result stays on screen (可用性 > 新鲜度)");
assert.match(text(), /Last refresh failed/, "the 任务587 strip names the failure");
assert.doesNotMatch(text(), /No mail yet/, "a failed refresh never renders as the honest empty state");
assert.equal(placeholder.loadCollabInboxPlaceholder()?.entries.length, 1, "a failed refresh leaves the placeholder untouched");
await act(async () => root.unmount());
placeholder.invalidateCollabInboxPlaceholder();

console.log("collab inbox stale-first (tl2233 B) checks passed");
