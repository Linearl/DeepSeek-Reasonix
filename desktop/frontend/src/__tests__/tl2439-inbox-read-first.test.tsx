// Run: node scripts/tsx-test.mjs src/__tests__/tl2439-inbox-read-first.test.tsx
// tl2439 acceptance (desktop-experience review item #8): the mailbox reads
// FIRST and manages SECOND — the maintenance controls (retention, cleanup
// rule, clean-now, clear-all) collapse into an in-panel "Manage mailbox"
// region while the reading path keeps letters, approval/mention buckets and
// the common filters up front. Matrix rows:
//   ① the reading path never crosses a clear action: while collapsed the
//      destructive controls are ABSENT from the DOM (the counter-example red
//      line — not merely hidden), and the three views, buckets, sort, filters
//      and detail entry all stay reachable; expanding still offers the
//      whole-library confirm (tl2435 semantics kept).
//   ② mid-list manage/multi toggling plus a newly arrived mail: original
//      filter and reading position survive, ZERO extra read/hide/maintenance
//      requests fire, the selection count matches the current scope, and
//      selected / filtered / whole-library stay three distinct labeled
//      numbers. Collapsing manage never loses a filter (counter-example).
//      Scroll-anchor compensation math is verified with an explicit height
//      stub (jsdom has no layout — the stub proves the mechanism's direction).
//   ③ keyboard: the manage entry is a real focusable button (aria-expanded /
//      aria-controls), Escape inside the region collapses it and returns
//      focus to the toggle; from the manage entry the whole-library confirm,
//      cancel-with-zero-side-effects, explicit failure and the lost-receipt
//      (unknown → read-only verify refresh) story all still work exactly as
//      tl2435 pinned them.
// All data is in-memory fake bindings — no real mailbox is ever touched.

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
const { LocaleProvider } = await import("../lib/i18n");
type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;
type CollabMailSnapshot = import("../components/CollabInboxPanel").CollabMailSnapshot;
type CollabInboxCleanResult = import("../components/CollabInboxPanel").CollabInboxCleanResult;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

const entryOf = (id: string, bucket = "mention") => ({
  id,
  from: "sc_alice",
  to: "sc_main",
  at: 1_700_000_000_000,
  threadId: id,
  bucket,
  preview: `preview ${id}`,
  delivered: true,
  read: false,
});

// ── fake backend, fully scripted per case ──────────────────────────────
let entries: ReturnType<typeof entryOf>[] = [];
let allTotalNow: number | undefined = 0;
type Call = { name: string; args: unknown[] };
const calls: Call[] = [];
let cleanMode: "ok" | "reject" | "defer" = "ok";
let cleanAppliesServerSide = false;

const snapshotNow = (): CollabMailSnapshot => ({
  revision: `${entries.length}.0.0`,
  settings: { retention: "7d" },
  total: entries.length,
  returned: entries.length,
  truncated: false,
  entries,
  ...(allTotalNow === undefined ? {} : { allTotal: allTotalNow }),
});

const bindings: CollabInboxBindings = {
  async ListCollabMail(bucket?: string) {
    calls.push({ name: "ListCollabMail", args: [bucket] });
    return snapshotNow();
  },
  async ListCollabMailChains() {
    calls.push({ name: "ListCollabMailChains", args: [] });
    return { revision: "1.0.0", settings: { retention: "7d" }, total: entries.length, chains: [] };
  },
  async CountUnreadCollabMail() { return entries.filter((e) => !e.read).length; },
  async DismissCollabMail(_ids) {
    calls.push({ name: "DismissCollabMail", args: [_ids] });
    return snapshotNow();
  },
  async MarkCollabMailRead(_ids) {
    calls.push({ name: "MarkCollabMailRead", args: [_ids] });
    return snapshotNow();
  },
  async UndismissCollabMail(_ids) { return snapshotNow(); },
  async MarkCollabMailDecided() { return snapshotNow(); },
  async SetCollabMailRetention() { return snapshotNow(); },
  async SetCollabMailCleanupRule() { return snapshotNow(); },
  async CleanCollabMailNow() {
    calls.push({ name: "CleanCollabMailNow", args: [] });
    if (cleanMode === "defer") {
      // 回执丢失：本套矩阵不回收迟到回执（迟到不覆盖已核对视图的深覆盖归
      // tl2435 文件），promise 永不 settle，靠 ack 超时转 unknown。
      if (cleanAppliesServerSide) entries = [];
      return new Promise<CollabInboxCleanResult>(() => {});
    }
    if (cleanMode === "reject") throw new Error("boom secret-internal-detail");
    return { removed: 0, snapshot: snapshotNow() };
  },
  async DeleteCollabMail(_ids) {
    calls.push({ name: "DeleteCollabMail", args: [_ids] });
    return snapshotNow();
  },
  async ClearAllCollabMail() {
    calls.push({ name: "ClearAllCollabMail", args: [] });
    return { removed: entries.length, snapshot: snapshotNow() };
  },
};

const root = createRoot(document.getElementById("root")!);
// 短窗口注入：ack 80ms（回执等待）、成功提示保留 120ms——生产默认 15s/6s。
await act(async () => {
  root.render(
    <LocaleProvider>
      <CollabInboxPanel bindings={bindings} cleanAckTimeoutMs={80} cleanNoteTtlMs={120} />
    </LocaleProvider>,
  );
});
setCollabInboxOpen(true);
await act(async () => { await sleep(0); });

const panel = document.querySelector(".collab-inbox-panel");
assert.ok(panel, "the panel renders");

const buttonByText = (text: string, scope: ParentNode = panel!): HTMLButtonElement | undefined =>
  Array.from(scope.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === text);
const manageToggle = (): HTMLButtonElement =>
  panel!.querySelector<HTMLButtonElement>(".collab-inbox-panel__managetoggle")!;
const maintRegion = (): HTMLElement | null => panel!.querySelector<HTMLElement>(".collab-inbox-panel__maint");
const maintButton = (startsWith: string): HTMLButtonElement | undefined =>
  Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__maint button"))
    .find((b) => b.textContent?.startsWith(startsWith));
const openManage = async () => {
  if (manageToggle().getAttribute("aria-expanded") !== "true") {
    await act(async () => { manageToggle().click(); });
    await act(async () => { await sleep(0); });
  }
};
const closeManage = async () => {
  if (manageToggle().getAttribute("aria-expanded") === "true") {
    await act(async () => { manageToggle().click(); });
    await act(async () => { await sleep(0); });
  }
};
const rowsText = (): string =>
  Array.from(panel!.querySelectorAll(".collab-inbox-panel__row")).map((r) => r.textContent).join("|");
const writeCallCount = (): number =>
  calls.filter((c) =>
    c.name === "MarkCollabMailRead" || c.name === "DismissCollabMail" || c.name === "UndismissCollabMail"
    || c.name === "DeleteCollabMail" || c.name === "ClearAllCollabMail" || c.name === "CleanCollabMailNow"
    || c.name === "MarkCollabMailDecided",
  ).length;
// refresh 只在视图切换时重跑（面板不监听外部数据变化）——fixture 改动后用
// 视图往返强制重拉（与 tl2435 同款手法）。
const refetch = async () => {
  const tabs = () => Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__viewtoggle button"));
  await act(async () => { tabs().find((b) => b.textContent === "Chains")!.click(); });
  await act(async () => { await sleep(30); });
  await act(async () => { tabs().find((b) => b.textContent === "List")!.click(); });
  await act(async () => { await sleep(30); });
};
const dialogText = (): string => document.querySelector(".reasonix-confirm-dialog")?.textContent ?? "";
const dialogButton = (text: string): HTMLButtonElement | undefined =>
  Array.from(document.querySelectorAll<HTMLButtonElement>(".reasonix-confirm-dialog button"))
    .find((b) => b.textContent?.trim() === text || b.textContent?.startsWith(text));

// ════════════════ 矩阵行 ①：读信路径不经过清空操作 ════════════════
{
  entries = [entryOf("a1", "approval"), entryOf("a2", "mention"), entryOf("a3")];
  allTotalNow = 3;
  calls.length = 0;
  await refetch();

  // 反例红线：收起态下维护控件完全不在 DOM——清空按钮不存在即不可能被
  // 默认阅读顺序聚焦（比 display:none 更强：无元素可 Tab）。断言用布尔形态
  // （失败时打印消息本身，不深检 JSDOM 元素）。
  assert.ok(maintRegion() === null, "① collapsed: the maintenance region is not in the DOM at all");
  assert.ok(panel!.querySelector(".collab-inbox-panel__clearall") === null, "① collapsed: no clear-all button to focus");
  assert.ok(panel!.querySelector(".collab-inbox-panel__cleannow") === null, "① collapsed: no clean-now button");
  assert.equal(panel!.querySelectorAll(".collab-inbox-panel__maint select").length, 0, "① collapsed: no retention/cleanup selects");

  // 管理入口：真按钮、收起态播报、指向的区域尚未渲染。
  const toggle = manageToggle();
  assert.ok(toggle, "① the manage-mailbox toggle renders on the reading path");
  assert.equal(toggle.getAttribute("aria-expanded"), "false", "① the toggle announces collapsed state");
  const controlsId = toggle.getAttribute("aria-controls");
  assert.ok(controlsId, "① the toggle names its region via aria-controls");
  assert.ok(document.getElementById(controlsId!) === null, "① the region is absent while collapsed");

  // 读信面完整可达：三视图 + 排序 + 五桶 + from/to 筛选 + 显示已隐藏。
  assert.ok(buttonByText("List") && buttonByText("Chains") && buttonByText("Dispatches"),
    "① all three views keep their entry points");
  assert.ok(panel!.querySelector(".collab-inbox-panel__ordertoggle"), "① the sort segmented control stays in the toolbar");
  assert.ok(panel!.querySelectorAll(".collab-inbox-panel__bucket").length >= 5, "① all five bucket tabs render");
  assert.equal(panel!.querySelectorAll<HTMLInputElement>('.collab-inbox-panel__filterwrap input[role="combobox"]').length, 2,
    "① sender/recipient filters stay reachable");
  assert.ok(panel!.querySelector(".collab-inbox-panel__showdismissed input"), "① the show-hidden checkbox stays reachable");

  // 从信件页找一封审批信：审批桶 → 状态行出现 → 后端按桶查询；再切提及、
  // 对话链、派发三视图各自可达。
  await act(async () => { buttonByText("Approvals")!.click(); });
  await act(async () => { await sleep(30); });
  assert.equal(calls.filter((c) => c.name === "ListCollabMail").pop()?.args[0], "approval",
    "① picking the approvals bucket queries the approval bucket");
  assert.ok(panel!.querySelector(".collab-inbox-panel__states"), "① the approval states row appears for the approvals bucket");
  assert.ok(buttonByText("Mentions"), "① the mentions tab is next to approvals");
  await act(async () => { buttonByText("Mentions")!.click(); });
  await act(async () => { await sleep(30); });
  await act(async () => { buttonByText("Chains")!.click(); });
  await act(async () => { await sleep(30); });
  assert.ok(calls.some((c) => c.name === "ListCollabMailChains"), "① the chains view is reachable");
  await act(async () => { buttonByText("Dispatches")!.click(); });
  await act(async () => { await sleep(30); });
  await act(async () => { buttonByText("List")!.click(); });
  await act(async () => { await sleep(30); });

  // 展开管理：清空入口回来，全库二次确认仍在（tl2435 语义不回退）；取消零请求。
  await openManage();
  assert.ok(maintRegion(), "① expanding reveals the maintenance region");
  const clearBtn = maintButton("Clear entire");
  assert.ok(clearBtn, "① the clear-all entry lives inside the manage region");
  await act(async () => { clearBtn!.click(); });
  await act(async () => { await sleep(0); });
  assert.match(dialogText(), /entire mailbox/i, "① the whole-library confirm still opens from the manage region");
  await act(async () => { dialogButton("Cancel")!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(calls.filter((c) => c.name === "ClearAllCollabMail").length, 0, "① canceling fires ZERO clear requests");
  await closeManage();
}

// ════════════════ 矩阵行 ②：中段开关管理/进出多选 + 新信到达 ════════════════
{
  entries = [entryOf("m1"), entryOf("m2"), entryOf("m3")];
  allTotalNow = 3;
  calls.length = 0;
  await refetch();

  // 长列表中段：手动落一个滚动位置（jsdom 无布局，scrollTop 可直接置值）。
  const scroller = panelScroll();
  scroller.scrollTop = 300;

  // 开关管理 × 进出多选：读/写请求零增量、滚动位置不动、多选与选择保留。
  const writesBefore = writeCallCount();
  const listBefore = calls.filter((c) => c.name === "ListCollabMail" || c.name === "ListCollabMailChains").length;
  await openManage();
  await closeManage();
  assert.equal(scroller.scrollTop, 300, "② toggling manage does not move the reading position");
  await act(async () => { buttonByText("Multi-select")!.click(); });
  await act(async () => { await sleep(0); });
  const firstCheck = panel!.querySelector<HTMLInputElement>(".collab-inbox-panel__check input");
  assert.ok(firstCheck, "② multi-select mode grows row checkboxes");
  await act(async () => { firstCheck!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(scroller.scrollTop, 300, "② entering multi-select does not move the reading position");
  // 选择数量与当前范围一致：3 封全在视图中，已选 1、筛选命中 3、全库 3 同条可辨。
  const bar = panel!.querySelector(".collab-inbox-panel__batchbar")!;
  assert.match(bar.textContent ?? "", /1 selected/, "② the batch bar counts the actual selection");
  assert.match(bar.textContent ?? "", /3 match the filter/, "② the filtered scope is a distinct labeled number");
  assert.match(bar.textContent ?? "", /3 in the whole library/, "② the whole-library scope is a distinct labeled number");
  await act(async () => { buttonByText("Exit multi-select")!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(writeCallCount(), writesBefore, "② manage/multi toggling fires ZERO write requests");
  assert.equal(calls.filter((c) => c.name === "ListCollabMail" || c.name === "ListCollabMailChains").length, listBefore,
    "② manage/multi toggling fires ZERO extra reads");

  // 期间到达一封新信（多选+管理开着）：先重开多选选 1 封，再模拟新信。
  await act(async () => { buttonByText("Multi-select")!.click(); });
  await act(async () => { (panel!.querySelector<HTMLInputElement>(".collab-inbox-panel__check input") as HTMLInputElement).click(); });
  await act(async () => { await sleep(0); });
  await openManage();
  entries = [...entries, entryOf("m4")]; // 新信到达（服务端实况）
  allTotalNow = 4;
  const writesMid = writeCallCount();
  await refetch();
  assert.ok(rowsText().includes("preview m4"), "② the newly arrived mail becomes visible after the refresh");
  assert.equal(scroller.scrollTop, 300, "② the refresh does not reset the reading position");
  assert.match(panel!.querySelector(".collab-inbox-panel__batchbar")!.textContent ?? "", /1 selected/,
    "② the selection count still matches the actual selection after the refresh");
  assert.equal(writeCallCount(), writesMid, "② the refetch fired no extra hide/read-marking/maintenance writes");

  // 反例红线：收起管理不丢筛选——切到审批桶后开合管理，桶选中态保持。
  await act(async () => { buttonByText("Exit multi-select")!.click(); });
  await act(async () => { await sleep(0); });
  await act(async () => { buttonByText("Approvals")!.click(); });
  await act(async () => { await sleep(30); });
  await openManage();
  await closeManage();
  const approvalTab = buttonByText("Approvals")!;
  assert.ok(approvalTab.className.includes("collab-inbox-panel__bucket--on"),
    "② collapsing manage keeps the bucket filter (counter-example red line)");
  assert.ok(buttonByText("All states"), "② the approval states row survives the manage toggle");
  // 排序与显示已隐藏同样保留。
  assert.ok(panel!.querySelector(".collab-inbox-panel__ordertoggle .collab-inbox-panel__state--on"),
    "② the sort choice survives the manage toggle");
  assert.equal((panel!.querySelector(".collab-inbox-panel__showdismissed input") as HTMLInputElement).checked, false,
    "② the show-hidden choice survives the manage toggle");
  await act(async () => { buttonByText("All")!.click(); });
  await act(async () => { await sleep(30); });

  // 滚动锚定补偿算术：jsdom 无布局恒 0（补偿惰性）——挂显式高度桩证明
  // 机制方向：上方块增高 H → scrollTop 同额 +H；收起回落 −H；不越 0。
  const proto = dom.window.HTMLElement.prototype as unknown as Record<string, PropertyDescriptor>;
  const original = Object.getOwnPropertyDescriptor(proto, "offsetHeight")!;
  Object.defineProperty(proto, "offsetHeight", { configurable: true, get: () => 240 });
  try {
    scroller.scrollTop = 50;
    await openManage();
    assert.equal(scroller.scrollTop, 290, "② anchor math: expanding inserts 240px above → scrollTop +240");
    await closeManage();
    assert.equal(scroller.scrollTop, 50, "② anchor math: collapsing removes 240px above → scrollTop −240");
    // 极端：接近顶部时补偿钳到 0，不出现负滚动位置。
    scroller.scrollTop = 10;
    await openManage();
    assert.equal(scroller.scrollTop, 250, "② anchor math: compensation applies from a near-top position");
    await closeManage();
    assert.equal(scroller.scrollTop, 10, "② anchor math: near-top collapse lands back where it started");
  } finally {
    Object.defineProperty(proto, "offsetHeight", original);
  }
}

// ════════════════ 矩阵行 ③：键盘展开 + 全库四态（tl2435 同逻辑）════════════════
{
  entries = [entryOf("k1"), entryOf("k2")];
  allTotalNow = 2;
  cleanMode = "ok";
  cleanAppliesServerSide = false;
  calls.length = 0;
  await refetch();

  // 键盘发现：真按钮可聚焦；展开不抢焦点（焦点留在触发点，Tab 顺位进区域）。
  const toggle = manageToggle();
  toggle.focus();
  assert.equal(document.activeElement, toggle, "③ the manage entry is keyboard-focusable");
  await act(async () => { toggle.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(document.activeElement, toggle, "③ expanding does not steal focus from the trigger");
  const region = maintRegion();
  assert.ok(region, "③ the manage region renders on expand");
  assert.equal(region!.id, toggle.getAttribute("aria-controls"), "③ aria-controls resolves to the rendered region");
  assert.equal(region!.getAttribute("role"), "region", "③ the region exposes a role with its label");
  assert.ok(region!.getAttribute("aria-label"), "③ the region carries an accessible name");

  // Esc 在区域内收起 + 焦点返回触发点。
  region!.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
  await act(async () => { await sleep(0); });
  assert.equal(maintRegion(), null, "③ Escape inside the region collapses it");
  assert.equal(document.activeElement, toggle, "③ closing returns focus to the trigger");

  // 全库确认（tl2435 同逻辑）：确数用全库 allTotal 而非筛选数；取消无副作用。
  entries = [entryOf("w1"), entryOf("w2")];
  allTotalNow = 6;
  calls.length = 0;
  await refetch();
  await openManage();
  await act(async () => { maintButton("Clear entire")!.click(); });
  await act(async () => { await sleep(0); });
  assert.match(dialogText(), /all 6 archive entries/, "③ the whole-library confirm states allTotal, not the filtered count");
  await act(async () => { dialogButton("Cancel")!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(writeCallCount(), 0, "③ canceling the whole-library confirm has zero side effects");

  // 已知失败：role=alert 就地可见，内部异常不回显，列表与筛选保留。
  cleanMode = "reject";
  await refetch();
  const before = rowsText();
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(0); });
  const statusSlot = panel!.querySelector<HTMLElement>(".collab-inbox-panel__cleanstatus");
  assert.equal(statusSlot!.getAttribute("role"), "alert", "③ the failure surfaces with role=alert");
  assert.ok(!statusSlot!.textContent!.includes("secret-internal-detail"), "③ internal error text is never echoed");
  assert.equal(rowsText(), before, "③ a failed clean keeps the list and filters untouched");
  cleanMode = "ok";

  // 回执丢失：unknown + 只读「刷新核对」+ 恰 1 次删除调用 + 刷新成功解除。
  cleanMode = "defer";
  cleanAppliesServerSide = true;
  calls.length = 0;
  await refetch();
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(250); });
  const unknownSlot = panel!.querySelector<HTMLElement>(".collab-inbox-panel__cleanstatus");
  assert.match(unknownSlot!.textContent ?? "", /Could not confirm the cleanup result/, "③ a lost receipt surfaces as UNKNOWN");
  assert.equal((maintButton("Clean now") as HTMLButtonElement).disabled, true, "③ unknown locks the destructive actions");
  const verifyBtn = buttonByText("Refresh & verify");
  assert.ok(verifyBtn, "③ the unknown state offers the read-only verify refresh");
  await act(async () => { verifyBtn!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(calls.filter((c) => c.name === "CleanCollabMailNow").length, 1,
    "③ the whole lost-receipt story issues the destructive call exactly ONCE");
  assert.equal(rowsText(), "", "③ the successful verify reflects the server reality (empty)");
  assert.ok(panel!.querySelector(".collab-inbox-panel__cleanstatus") === null, "③ verification clears the unknown banner");
  cleanMode = "ok";
  cleanAppliesServerSide = false;
  await closeManage();
}

function panelScroll(): HTMLElement {
  return document.querySelector<HTMLElement>(".collab-inbox-panel")!;
}

setCollabInboxOpen(false);
await act(async () => { root.unmount(); });
console.log("tl2439-inbox-read-first: all assertions passed");
