// Run: tsx src/__tests__/collab-inbox-delete.test.tsx
// 任务 856 ② acceptance on the panel side:
//   ① 多选模式：工具条「多选」开关 → 行首复选框 → 全选 → 浮动条计数；
//   ② 批量删除：确认对话框带「对话留档不影响已注入内容」语义句（铁律文案），
//      确认后 DeleteCollabMail 收到所选 id、面板收敛到新快照、退出多选；
//   ③ 对话链视图：按链选择，删除时展开为链内全部信件 id；
//   ④ 清空全部：维护行入口 + 二次确认 + ClearAllCollabMail（620 形状）。
// The Go tests own the physical-delete contracts (delete_test.go); this
// harness owns the multi-select wiring and the confirm copy.

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { en } from "../locales/en";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
  confirm: () => true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
dom.window.confirm = () => true;

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { CollabInboxPanel, setCollabInboxOpen } = await import("../components/CollabInboxPanel");
const { LocaleProvider } = await import("../lib/i18n");
type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;
type CollabMailSnapshot = import("../components/CollabInboxPanel").CollabMailSnapshot;

const emptySnapshot: CollabMailSnapshot = {
  revision: "0.0.0",
  settings: { retention: "7d" },
  total: 0,
  returned: 0,
  truncated: false,
  entries: [],
};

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

let entries = [entryOf("m1"), entryOf("m2"), entryOf("m3")];
// tl2302①：全库总数（筛选命中 total 与之分离）——清空确认计数读数用。
let allTotalNow = 0;
type Call = { name: string; args: unknown[] };
const calls: Call[] = [];

const snapshotNow = (): CollabMailSnapshot => ({
  revision: `${entries.length}.0.0`,
  settings: { retention: "7d" },
  total: entries.length,
  returned: entries.length,
  truncated: false,
  entries,
  allTotal: allTotalNow,
});

const bindings: CollabInboxBindings = {
  async ListCollabMail() { return snapshotNow(); },
  async ListCollabMailChains() {
    return {
      revision: "1.0.0",
      settings: { retention: "7d" },
      total: 1,
      chains: [{
        threadId: "t1",
        participants: ["sc_alice", "sc_main"],
        count: entries.length,
        firstAt: 1,
        lastAt: 2,
        preview: "chain preview",
        entries,
      }],
    };
  },
  async CountUnreadCollabMail() { return entries.filter((e) => !e.read).length; },
  async DismissCollabMail(ids) {
    calls.push({ name: "DismissCollabMail", args: [ids] });
    entries = entries.filter((e) => !ids.includes(e.id));
    return snapshotNow();
  },
  async MarkCollabMailRead(ids) {
    calls.push({ name: "MarkCollabMailRead", args: [ids] });
    entries = entries.filter((e) => !ids.includes(e.id));
    return snapshotNow();
  },
  async UndismissCollabMail(ids) { return snapshotNow(); },
  async MarkCollabMailDecided() { return snapshotNow(); },
  async SetCollabMailRetention() { return snapshotNow(); },
  async SetCollabMailCleanupRule() { return snapshotNow(); },
  async CleanCollabMailNow() { return { removed: 0, snapshot: snapshotNow() }; },
  async DeleteCollabMail(ids) {
    calls.push({ name: "DeleteCollabMail", args: [ids] });
    entries = entries.filter((e) => !ids.includes(e.id));
    return snapshotNow();
  },
  async ClearAllCollabMail() {
    calls.push({ name: "ClearAllCollabMail", args: [] });
    const removed = entries.length;
    entries = [];
    return { removed, snapshot: snapshotNow() };
  },
};

const root = createRoot(document.getElementById("root")!);
await act(async () => {
  root.render(
    <LocaleProvider>
      <CollabInboxPanel bindings={bindings} />
    </LocaleProvider>,
  );
});
setCollabInboxOpen(true);
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });

const panel = document.querySelector(".collab-inbox-panel");
assert.ok(panel, "the panel renders");
// tl2439：维护操作收进「管理信箱」折叠区（默认收起）——本文件测多选/删除/
// 清空语义，与折叠壳无关；初始展开一次，后续 `.collab-inbox-panel__maint`
// 查询面不变。
const manageToggle = panel.querySelector<HTMLButtonElement>(".collab-inbox-panel__managetoggle");
assert.ok(manageToggle, "tl2439 the manage-mailbox toggle renders");
await act(async () => { manageToggle.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
assert.ok(panel.querySelector(".collab-inbox-panel__maint"), "tl2439 expanding the toggle reveals the maintenance region");
const q = <T extends HTMLElement = HTMLElement>(sel: string) => Array.from(panel!.querySelectorAll<HTMLButtonElement>(sel)).find((b) => b.textContent?.trim() === sel) as T | undefined;

// ① 进入多选：复选框出现，浮动条渲染「已选 0 项」。
const multiBtn = Array.from(panel!.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === "Multi-select");
assert.ok(multiBtn, "the toolbar offers the multi-select toggle");
await act(async () => { multiBtn!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const checkboxes = () => panel!.querySelectorAll<HTMLInputElement>(".collab-inbox-panel__check input");
assert.equal(checkboxes().length, 3, "each list row grows a checkbox in multi-select mode");
assert.match(panel!.querySelector(".collab-inbox-panel__batchbar")!.textContent ?? "", /0 selected/, "the batch bar starts at zero");

// ① 全选 → 计数 3 → 确认对话框带语义句 → 删除调用收到全部 id。
const selectAll = Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__batchbar button")).find((b) => b.textContent === "Select all");
assert.ok(selectAll, "the batch bar offers select-all");
await act(async () => { selectAll!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
assert.match(panel!.querySelector(".collab-inbox-panel__batchbar")!.textContent ?? "", /3 selected/, "select-all counts every row");
let allChecked = Array.from(checkboxes()).every((c) => c.checked);
assert.ok(allChecked, "select-all checks every checkbox");

const deleteBtn = Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__batchbar button")).find((b) => b.textContent === en["collabInbox.deleteSelected"]);
assert.ok(deleteBtn, "the batch bar offers delete");
await act(async () => { deleteBtn!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const dialog = document.querySelector(".reasonix-confirm-dialog");
assert.ok(dialog, "deleting asks for confirmation first");
const dialogText = document.body.textContent ?? "";
assert.match(dialogText, /archive/i, "the confirm names the archive semantics");
assert.match(dialogText, /never touches what a conversation already received|does not affect/i, "the confirm carries the「删除留档不影响已注入内容」semantic line");
const confirmBtn = Array.from(document.querySelectorAll<HTMLButtonElement>(".reasonix-confirm-dialog button")).find((b) => b.textContent === en["collabInbox.deleteSelected"]);
await act(async () => { confirmBtn!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const del = calls.find((c) => c.name === "DeleteCollabMail");
assert.ok(del, "the confirmed delete reaches the backend");
assert.deepEqual([...(del!.args[0] as string[])].sort(), ["m1", "m2", "m3"], "the delete carries exactly the selected ids");
assert.equal(panel!.querySelectorAll<HTMLInputElement>(".collab-inbox-panel__check input").length, 0, "a confirmed delete exits multi-select mode");

// ③ 对话链视图：按链选择，删除展开为链内全部信件 id。
calls.length = 0;
entries = [entryOf("c1"), entryOf("c2")];
const chainsTab = Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__viewtoggle button")).find((b) => b.textContent === "Chains");
assert.ok(chainsTab, "the chain view toggle exists");
await act(async () => { chainsTab!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 50)); });
await act(async () => {
  multiBtn!.click(); // 进入多选（切视图后需重新开启——切视图会退出多选）
});
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const chainCheck = panel!.querySelectorAll<HTMLInputElement>(".collab-inbox-panel__check input");
assert.equal(chainCheck.length, 1, "the chain view offers one checkbox per chain");
await act(async () => {
  (panel!.querySelector<HTMLInputElement>(".collab-inbox-panel__check input") as HTMLInputElement).click();
});
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const chainDelete = Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__batchbar button")).find((b) => b.textContent === en["collabInbox.deleteSelected"]);
await act(async () => { chainDelete!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const confirmBtn2 = Array.from(document.querySelectorAll<HTMLButtonElement>(".reasonix-confirm-dialog button")).find((b) => b.textContent === en["collabInbox.deleteSelected"]);
await act(async () => { confirmBtn2!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const del2 = calls.find((c) => c.name === "DeleteCollabMail");
assert.ok(del2, "the chain delete reaches the backend");
assert.deepEqual([...(del2!.args[0] as string[])].sort(), ["c1", "c2"], "a chain selection expands to every entry id in the chain");

// ④ 清空全部：维护行入口 + 确认 + 620 形状收敛。
calls.length = 0;
entries = [entryOf("m9")];
await act(async () => {
  const refresh = Array.from(panel!.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === "Retry") as HTMLButtonElement | undefined;
  void refresh;
});
const clearAll = Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__maint button")).find((b) => b.textContent?.startsWith("Clear entire"));
assert.ok(clearAll, "the maintenance row offers clear-all");
await act(async () => { clearAll!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const confirmBtn3 = Array.from(document.querySelectorAll<HTMLButtonElement>(".reasonix-confirm-dialog button")).find((b) => b.textContent?.startsWith("Clear entire"));
assert.ok(confirmBtn3, "clearing the whole archive asks for confirmation");
await act(async () => { confirmBtn3!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
assert.ok(calls.some((c) => c.name === "ClearAllCollabMail"), "the confirmed clear-all reaches the backend");
assert.match(panel!.textContent ?? "", /Snapshot 0\.0\.0/, "the panel converges on the emptied snapshot");

// ⑤ tl2302①：清空确认必须报全库数 allTotal 而非筛选数 total（防误删——
// 后端 ClearAll 全量清空含各桶/已处理/已折叠，筛选态下报筛选数会让人误以
// 为只清筛选命中部分）。破坏即红：把确认计数改回筛选数（total）时正文显示
// 2 而非 20，本段失败。取消默认焦点由 ConfirmDialog mount 落取消键承载。
calls.length = 0;
entries = [entryOf("f1"), entryOf("f2")]; // 筛选命中 2（total=2）
allTotalNow = 20; // 全库 20（含隐藏折叠/其他桶）
// 触发 refresh（视图切换重拉列表），让面板拿到带 allTotal=20 的新快照。
const listTab = Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__viewtoggle button")).find((b) => b.textContent === "List")!;
await act(async () => { (Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__viewtoggle button")).find((b) => b.textContent === "Chains") as HTMLButtonElement).click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 30)); });
await act(async () => { listTab.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 30)); });
const clearAllBtn = Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__maint button")).find((b) => b.textContent === en["collabInbox.clearAll"]);
assert.ok(clearAllBtn, "tl2302① the clear button reads「清空整个信箱…」(Clear entire mailbox…)");
await act(async () => { clearAllBtn!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const clearDialog = document.querySelector(".reasonix-confirm-dialog");
assert.ok(clearDialog, "tl2302① clearing still asks for confirmation");
// 断言锁在对话框内部——body 级文本含 tl2233 的「2/20」筛选命中/全库计数器，
// 会让 /20/ 恒真（红态也绿，tl2302 验证期实证）。
const clearDialogText = clearDialog!.textContent ?? "";
assert.match(clearDialogText, /20/, "tl2302① the confirm states the WHOLE-library count (allTotal=20), not the filtered 2");
assert.match(clearDialogText, /entire mailbox/i, "tl2302① the confirm names the entire-mailbox scope");
// 取消默认焦点：danger 弹窗打开时焦点必须落在取消键（ConfirmDialog 承诺）。
const clearCancelBtn = Array.from(document.querySelectorAll<HTMLButtonElement>(".reasonix-confirm-dialog button")).find((b) => b.textContent === en["collabInbox.cancel"]);
assert.ok(clearCancelBtn, "tl2302① the confirm offers a cancel button");
assert.equal(document.activeElement, clearCancelBtn, "tl2302① cancel holds the default focus on open");
// 取消零变化：不触发 ClearAllCollabMail、快照不被清。
await act(async () => { clearCancelBtn!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
assert.ok(!calls.some((c) => c.name === "ClearAllCollabMail"), "tl2302① canceling fires no ClearAllCollabMail");
assert.ok(panel!.querySelector(".collab-inbox-panel__row, .collab-inbox-panel__list"), "tl2302① after cancel the entries remain listed");
// 确认路径仍通（旧用例④已覆盖一次，此处复核新文案按钮）。
await act(async () => { clearAllBtn!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const confirmBtn4 = Array.from(document.querySelectorAll<HTMLButtonElement>(".reasonix-confirm-dialog button")).find((b) => b.textContent?.startsWith("Clear entire"));
assert.ok(confirmBtn4, "tl2302① the confirm button carries the new label");
await act(async () => { confirmBtn4!.click(); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
assert.ok(calls.some((c) => c.name === "ClearAllCollabMail"), "tl2302① the confirmed clear-all still reaches the backend");
allTotalNow = 0;

setCollabInboxOpen(false);
await act(async () => { root.unmount(); });
console.log("collab-inbox-delete: all assertions passed");
