// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2097-channel-rename-pin-search.test.tsx
// tl2097 验收（破坏即红 DOM 断言——群聊名称编辑三入口 + 列表增强）：
//   ① 左栏群列表右键菜单：重命名/置顶(取消置顶)/打开标签页/详情/复制会话 ID；
//      明确无解散/移除类破坏项；menuitem 结构与主界面右键菜单同族（role=menu）。
//   ② chathead 群名原地编辑（主对话框 topicbar 同款交互：Enter 提交/Esc 取消/
//      失焦提交/聚焦全选；空名不提交=回退）。
//   ③ 详情抽屉名称编辑字段生效。
//   ④ 左栏按名实时过滤（空=全量；无命中=诚实空态）。
//   ⑤ 置顶排序+标识（置顶新→旧在前；未置顶保持原相对顺序；取消置顶回原位）。
//   1（验收1）三入口同源：任一入口改名，列表/chathead/抽屉三处同步刷新，
//      且展示覆盖持久化（localStorage）跨重挂存活。
// 数据层口径：channel.name 是后端字段，本件纯前端=展示覆盖唯一写面
// （lib/channelChatOverrides.ts），所有渲染点走唯一投影 channelDisplayName。
// 修前形态断言全红：右键菜单/搜索框/置顶徽标/编辑输入框都不存在。

import * as React from "react"; // tsconfig exclude 了 __tests__，tsx 对本文件走 classic JSX——必须显式绑定 React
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
type Root = ReturnType<typeof createRoot>;
const { LocaleProvider } = await import("../lib/i18n");
const { ChannelChatPanel, HUMAN_LOCAL } = await import("../components/ChannelChatPanel");
type ChannelChatBindings = import("../components/ChannelChatPanel").ChannelChatBindings;
type CollabChannelView = import("../lib/bridge").CollabChannelView;
const { loadOpenChannelTabs } = await import("../lib/channelTabStore");
const { resetChannelChatOverridesCacheForTests } = await import("../lib/channelChatOverrides");

// ── 内存频道实体（803 JSON 形状；两个群足够承载排序断言）──────────────────
const chA: CollabChannelView = {
  id: "ch_a", name: "发布协调", topic: "建群测试", createdAt: 1_699_000_000_000,
  hourlyLimit: 30, members: [HUMAN_LOCAL, "sc_dev6"], messages: 1,
  ownerType: "human", ownerId: HUMAN_LOCAL,
  memberDetails: [
    { contact: HUMAN_LOCAL, type: "human", joinedAt: 1 },
    { contact: "sc_dev6", type: "session", joinedAt: 2 },
  ],
};
const chB: CollabChannelView = {
  id: "ch_b", name: "合并线", createdAt: 1_699_000_003_000,
  hourlyLimit: 30, members: [HUMAN_LOCAL], messages: 0,
  ownerType: "human", ownerId: HUMAN_LOCAL,
  memberDetails: [{ contact: HUMAN_LOCAL, type: "human", joinedAt: 1 }],
};

const state = { channels: [chA, chB] };

const bindings: ChannelChatBindings = {
  async ListCollabChannels() {
    return state.channels.map((c) => ({ ...c, members: [...c.members], memberDetails: c.memberDetails?.map((m) => ({ ...m })) }));
  },
  async ReadCollabChannel(ref, _limit) {
    const channel = state.channels.find((c) => c.id === ref || c.name === ref);
    if (!channel) throw new Error(`no channel ${ref}`);
    return { channel: { ...channel }, messages: [] } as unknown as Awaited<ReturnType<ChannelChatBindings["ReadCollabChannel"]>>;
  },
  async ChannelMessagesForHuman(ref, sinceMs, limit) {
    const channel = state.channels.find((c) => c.id === ref || c.name === ref);
    if (!channel) throw new Error(`no channel ${ref}`);
    void sinceMs; void limit;
    return { channel: { ...channel }, messages: [] };
  },
  async ChannelCreateForHuman(name, topic, hourlyLimit) {
    const created: CollabChannelView = {
      id: `ch_new${state.channels.length + 1}`, name, topic: topic || undefined, createdAt: 2, hourlyLimit,
      members: [HUMAN_LOCAL], messages: 0, ownerType: "human", ownerId: HUMAN_LOCAL,
      memberDetails: [{ contact: HUMAN_LOCAL, type: "human", joinedAt: 2 }],
    };
    state.channels.push(created);
    return { ...created };
  },
  async ChannelLeaveHuman() { /* 非本件路径 */ },
  async ChannelDissolveForHuman() { /* 非本件路径 */ },
  async ChannelClearHistoryForHuman(ref) {
    return { channel: ref, clearedAt: 1, clearedMessages: 0, cancelledQueued: 0, alreadyDelivered: 0, wasCleared: false };
  },
  async ChannelRestoreHistoryForHuman(ref) {
    const channel = state.channels.find((c) => c.id === ref || c.name === ref)!;
    return { ...channel };
  },
  async ChannelSendFromHuman(_ref, body) {
    return { id: `m-${body}`, sender: HUMAN_LOCAL, body, at: 3 } as Awaited<ReturnType<ChannelChatBindings["ChannelSendFromHuman"]>>;
  },
  async ChannelInvite(ref, contactIDs) {
    const channel = state.channels.find((c) => c.id === ref)!;
    return { ...channel, members: [...channel.members, ...contactIDs] };
  },
  async ChannelRemoveMember(_ref, contactID) {
    const channel = state.channels.find((c) => c.members.includes(contactID))!;
    return { ...channel };
  },
  async ChannelSetDeputy(_ref) {
    return { ...state.channels[0] };
  },
  async ChannelSetHumanMuted(_ref, _muted) {
    return { ...state.channels[0] };
  },
  async ChannelCancelFromHuman(_ref, messageID) {
    return { messageId: messageID, channel: "ch_a", cancelledAt: 1, cancelledQueued: 0, alreadyDelivered: 0, alreadyCancelled: false };
  },
  async ListAddressableSessions() {
    return [{ contactId: "sc_dev6", title: "fork开发-新6", sessionPath: "p1", open: true }];
  },
};

async function mountPanel(): Promise<Root> {
  const root = createRoot(document.getElementById("root")!);
  // createElement 显式 FC 标注：默认参数形态的组件签名会让 P 推断塌缩成
  // {}（Attributes 报 unknown property），此处的窄化只为过 tsc，运行时同一函数。
  const Panel = ChannelChatPanel as React.FunctionComponent<{ bindings?: ChannelChatBindings }>;
  await act(async () => {
    root.render(
      React.createElement(
        LocaleProvider,
        null,
        React.createElement(Panel, { bindings }),
      ),
    );
  });
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
  return root;
}

const items = () => Array.from(document.querySelectorAll<HTMLElement>(".channel-chat__item"));
// 纯群名：itemname 行内剔掉 置顶/群主/未读 徽标后取文本（断言只对显示名）。
const itemNames = (): string[] => items().map((el) => {
  const span = el.querySelector(".channel-chat__itemname");
  if (!span) return "";
  const clone = span.cloneNode(true) as Element;
  for (const node of Array.from(clone.querySelectorAll(".channel-chat__pinbadge, .channel-chat__ownerbadge, .channel-chat__unread"))) {
    node.remove();
  }
  return (clone.textContent ?? "").trim();
});

// React 受控输入：走原型原生 setter 绕过 value tracker（React 19 + jsdom 标准做法）。
function setNativeValue(el: HTMLInputElement, value: string): void {
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!;
  setter.call(el, value);
  el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}

async function settle(): Promise<void> {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
}

async function openListMenu(index: number): Promise<void> {
  await act(async () => {
    items()[index]!.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 30 }));
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

async function keydown(el: Element, key: string): Promise<void> {
  await act(async () => {
    el.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

const listMenu = () => document.querySelector(".channel-chat__listmenu");
const menuItems = () => Array.from(listMenu()!.querySelectorAll<HTMLElement>('[role="menuitem"]'));

let root = await mountPanel();

// ── ④ 左栏按名搜索：实时过滤，空=全量，无命中=诚实空态 ────────────────────
const searchInput = () => document.querySelector<HTMLInputElement>(".channel-chat__searchinput");
assert.ok(searchInput(), "tl2097④: the list carries a search input");
assert.equal(items().length, 2, "baseline: both groups visible with empty query");
await act(async () => { setNativeValue(searchInput()!, "合并"); await new Promise((resolve) => setTimeout(resolve, 0)); });
assert.deepEqual(itemNames(), ["合并线"], "tl2097④(2b): typing filters the list in realtime by display name");
await act(async () => { setNativeValue(searchInput()!, "zzz无此群"); await new Promise((resolve) => setTimeout(resolve, 0)); });
assert.equal(items().length, 0, "tl2097④: no match renders zero items (no fake data)");
assert.match(document.querySelector(".channel-chat")!.textContent ?? "", /No groups match/, "tl2097④: honest empty state for a fruitless query");
await act(async () => { setNativeValue(searchInput()!, ""); await new Promise((resolve) => setTimeout(resolve, 0)); });
assert.equal(items().length, 2, "tl2097④(2b): clearing the query restores the full list");

// ── ① 右键菜单结构：五项 + 无破坏项 + role 结构 ───────────────────────────
await openListMenu(0);
assert.ok(listMenu(), "tl2097①: right-clicking a list item opens the context menu (red before this task: no menu exists)");
assert.equal(listMenu()!.getAttribute("role"), "menu", "tl2097①: the menu carries role=menu (主界面菜单同族结构)");
assert.equal(menuItems().length, 5, "tl2097①: exactly five non-destructive entries");
assert.deepEqual(
  menuItems().map((b) => b.textContent?.trim()),
  ["Rename", "Pin group", "Open in tab", "Details", "Copy session ID"],
  "tl2097①: 重命名/置顶/打开标签页/详情/复制会话 ID 全部在场",
);
const menuText = listMenu()!.textContent ?? "";
assert.ok(!/Dissolve|Remove|Leave/i.test(menuText), "tl2097①(Non-goals): no dissolve/remove/leave entries (用户明确不要解散/移除)");

// ── ① Esc / veil 点外收起 ────────────────────────────────────────────────
await keydown(document.body, "Escape");
assert.ok(!listMenu(), "tl2097①: Escape closes the context menu");
await openListMenu(0);
assert.ok(document.querySelector(".channel-chat__menuveil"), "the menu veil renders while the menu is open");
await act(async () => {
  document.querySelector(".channel-chat__menuveil")!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
  await new Promise((resolve) => setTimeout(resolve, 0));
});
assert.ok(!listMenu(), "clicking the veil closes the context menu");

// ── ① 复制会话 ID（与 topicbar 复制 ▸ 同一剪贴板出口）────────────────────
const copied: string[] = [];
Object.defineProperty(dom.window.navigator, "clipboard", {
  configurable: true,
  value: { writeText: async (value: string) => { copied.push(value); } },
});
await openListMenu(0);
await act(async () => { menuItems()[4]!.click(); await new Promise((resolve) => setTimeout(resolve, 0)); });
assert.deepEqual(copied, ["ch_a"], "tl2097①: Copy session ID writes the channel id to the clipboard");
assert.ok(!listMenu(), "the menu closes after the copy action");

// ── ① 打开标签页（tl1441 既有动作挂接）───────────────────────────────────
await openListMenu(0);
await act(async () => { menuItems()[2]!.click(); await new Promise((resolve) => setTimeout(resolve, 0)); });
assert.ok(
  loadOpenChannelTabs().some((entry) => entry.ref === "ch_a" && entry.name === "发布协调"),
  "tl2097①: Open in tab registers the channel tab with the display name",
);

// ── ① 详情（打开该群并展开详情抽屉）──────────────────────────────────────
await openListMenu(0);
await act(async () => { menuItems()[3]!.click(); await new Promise((resolve) => setTimeout(resolve, 0)); });
assert.ok(document.querySelector(".channel-chat__detail"), "tl2097①: Details opens the group and shows the detail drawer");
assert.ok(document.querySelector(".channel-chat__renameinput"), "tl2097③: the drawer carries the name edit field");
await act(async () => { (document.querySelector(".channel-chat__detailtoggle") as HTMLElement).click(); await settle(); });
assert.ok(!document.querySelector(".channel-chat__detail"), "drawer toggles closed again for the rename phases");

// ── ① 列表行内重命名（右键菜单 → Rename → 行内输入框）────────────────────
await openListMenu(1); // 合并线（第二项）
await act(async () => { menuItems()[0]!.click(); await settle(); });
const renameInput = () => document.querySelector<HTMLInputElement>(".channel-chat__itemname-input");
assert.ok(renameInput(), "tl2097①: Rename opens the inline list editor (red before this task)");
assert.equal(renameInput()!.value, "合并线", "the editor starts from the current name");
await act(async () => { setNativeValue(renameInput()!, "合并线二号"); await new Promise((resolve) => setTimeout(resolve, 0)); });
await keydown(renameInput()!, "Enter");
assert.deepEqual(itemNames(), ["发布协调", "合并线二号"], "tl2097①: committing the inline editor repaints the list item");
assert.equal(
  JSON.parse(window.localStorage.getItem("reasonix.channelChat.displayNames") ?? "{}").ch_b,
  "合并线二号",
  "tl2097①: the display-name override persists (纯前端唯一写面)",
);
// Esc 取消：编辑态回退，不提交。
await openListMenu(1);
await act(async () => { menuItems()[0]!.click(); await settle(); });
await act(async () => { setNativeValue(renameInput()!, "草稿不该落盘"); await new Promise((resolve) => setTimeout(resolve, 0)); });
await keydown(renameInput()!, "Escape");
assert.deepEqual(itemNames(), ["发布协调", "合并线二号"], "tl2097①: Escape cancels the rename without committing");

// ── ② chathead 原地编辑（topicbar 同款）+ 同源刷新列表 ───────────────────
await act(async () => { items()[1]!.click(); await settle(); });
const chatnameButton = () => document.querySelector<HTMLElement>(".channel-chat__chatname");
assert.ok(chatnameButton(), "the chathead title renders");
assert.equal(chatnameButton()!.textContent?.trim(), "合并线二号", "tl2097(验收1): the chathead reflects the list rename (同源刷新)");
await act(async () => { chatnameButton()!.click(); await settle(); });
const chatnameInput = () => document.querySelector<HTMLInputElement>(".channel-chat__chatname-input");
assert.ok(chatnameInput(), "tl2097②: clicking the title enters the in-place edit state (red before this task)");
assert.equal(chatnameInput()!.value, "合并线二号", "the chathead editor starts from the current display name");
await act(async () => { setNativeValue(chatnameInput()!, "合并最终名"); await new Promise((resolve) => setTimeout(resolve, 0)); });
await keydown(chatnameInput()!, "Enter");
assert.equal(chatnameButton()!.textContent?.trim(), "合并最终名", "tl2097②: Enter commits the in-place edit");
assert.ok(itemNames().includes("合并最终名"), "tl2097(验收1): the list syncs with the chathead rename");

// 空名回退（验收5：空名策略与主界面一致=不提交）。
await act(async () => { chatnameButton()!.click(); await settle(); });
await act(async () => { setNativeValue(chatnameInput()!, "   "); await new Promise((resolve) => setTimeout(resolve, 0)); });
await keydown(chatnameInput()!, "Enter");
assert.equal(chatnameButton()!.textContent?.trim(), "合并最终名", "tl2097(验收5): an empty/blank name is not committed (falls back)");

// ── ③ 详情抽屉名称字段改名生效 + 三处同步 ────────────────────────────────
await act(async () => { (document.querySelector(".channel-chat__detailtoggle") as HTMLElement).click(); await settle(); });
const drawerRenameInput = () => document.querySelector<HTMLInputElement>(".channel-chat__renameinput");
assert.ok(drawerRenameInput(), "tl2097③: the drawer name field renders when a rename host is wired");
assert.equal(drawerRenameInput()!.value, "合并最终名", "tl2097(验收1): the drawer field reflects the chathead rename (同源)");
await act(async () => { setNativeValue(drawerRenameInput()!, "抽屉定的名"); await new Promise((resolve) => setTimeout(resolve, 0)); });
await keydown(drawerRenameInput()!, "Enter");
assert.equal(drawerRenameInput()!.value, "抽屉定的名", "tl2097③: the drawer field commits via Enter");
assert.ok(itemNames().includes("抽屉定的名"), "tl2097(验收1): the list syncs with the drawer rename");
assert.equal(chatnameButton()!.textContent?.trim(), "抽屉定的名", "tl2097(验收1): the chathead syncs with the drawer rename");

// ── 持久化：重挂面板后覆盖名仍在（改一处全处刷新的存储底座）────────────────
await act(async () => { root.unmount(); });
document.getElementById("root")!.innerHTML = "";
resetChannelChatOverridesCacheForTests();
root = await mountPanel();
assert.ok(itemNames().includes("抽屉定的名"), "tl2097: the override survives a full panel remount (localStorage 底座)");

// ── ⑤(2a) 置顶排序 + 标识；取消置顶回原位 ────────────────────────────────
const pinBadge = () => document.querySelector(".channel-chat__pinbadge");
assert.ok(!pinBadge(), "baseline: no pin badge before pinning");
// 置顶第二项（合并线=ch_b）→ 应排到最前并带标识。
const pinToggleAt = async (index: number) => {
  await openListMenu(index);
  await act(async () => { menuItems()[1]!.click(); await settle(); });
};
await pinToggleAt(1); // Pin group on ch_b
assert.deepEqual(itemNames(), ["抽屉定的名", "发布协调"], "tl2097⑤(2a): the pinned group floats to the top");
assert.ok(pinBadge(), "tl2097⑤(2a): the pinned row carries the pin badge");
// 再置顶第一项（发布协调=ch_a）→ 新置顶者最前（时间新→旧；同毫秒拍平=稳定序，同断言）。
await pinToggleAt(1); // Pin group on ch_a（此时在第二位）
assert.deepEqual(itemNames(), ["发布协调", "抽屉定的名"], "tl2097⑤(2a): the newest pin ranks first");
// 取消置顶 ch_a → 回未置顶原位（ch_b 保持置顶最前）。
await pinToggleAt(0); // Unpin group on ch_a（菜单标签随态翻转）
assert.deepEqual(itemNames(), ["抽屉定的名", "发布协调"], "tl2097⑤(2a): unpinning restores the original position");
// 全部取消置顶 → 原始顺序、无徽标。
await pinToggleAt(0); // Unpin group on ch_b
assert.deepEqual(itemNames(), ["发布协调", "抽屉定的名"], "tl2097⑤(2a): fully unpinned list returns to the backend order");
assert.ok(!pinBadge(), "tl2097⑤(2a): no pin badges remain");

console.log("tl2097-channel-rename-pin-search: all assertions passed");
await act(async () => { root.unmount(); });
