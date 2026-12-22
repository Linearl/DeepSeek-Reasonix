// Run: tsx src/__tests__/tl2232-combo-mouse-hub-stays-open.test.tsx
// tl2232 R2 返修（20261216 16:4x 用户报，三截图）：信件页发信方/收信方 combobox
// 输入关键词后鼠标点击下拉选项，会关闭整个协作中心面板（键盘 ↑↓+Enter 正常）。
//
// 根因（事件时序）：选项 onMouseDown commit → setOpen(false) 同步 flush → 列表
// <ul> 卸载、目标 li 变 detached 节点 → 同一 mousedown 事件冒泡到 document 时，
// Hub 980① 外点判定 panelRef.contains(detached)=false → 误判「面板外按下」→
// setCollabHubOpen(false) 连带关 Hub。键盘路径不产生 document mousedown，故不受
// 影响（与用户实测「键盘正常」吻合）。
//
// 破坏即红（返修判据，tl changelog 20261216 16:44 原文）：鼠标 mousedown 选项后
// ①面板仍开 ②值已选中。本 harness 把 Hub 壳真实挂载（面板级 46 断言的
// collab-inbox-panel.test.tsx 不挂壳，逮不住这条关闭链）。
// 同场回归：键盘路径不回归；Esc 还原不回归；真外点仍关 Hub（豁免不得扩大成
// 「点哪都不关」）；收信方下拉同路径同证。
//
// Harness note: react/react-dom must be imported AFTER the JSDOM globals are
// in place（同 collab-inbox-panel.test.tsx）。

// tsconfig jsx=react-jsx：JSX 走自动 runtime，无需显式绑定 React。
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

// ═══ 机制级破坏即红（tl2232 R2 返修判据本体）═══
// 真实浏览器时序：mousedown 落在选项 li → React 委托监听器内 commit → 列表同步
// 卸载 → 同一事件到达 Hub 的 document 外点处理器时，目标 li 已 detach，
// panelRef.contains(detached)=false → 误判「面板外按下」→ 整个 Hub 关闭。
// jsdom 的 React 离散事件 flush 时机与浏览器不同（act 内/外都复现不出关闭，
// 实测），故红证直钉判定函数本体：detached 选项必须判为面板域内。
{
  const { collabHubTargetInsideDomain } = await import("../components/CollabHubPanel");
  // detached 选项 li（类在自身，祖先链已断——closest 只能命中自身类）
  const detachedOption = dom.window.document.createElement("li");
  detachedOption.className = "collab-inbox-panel__combooption";
  assert.equal(
    collabHubTargetInsideDomain(null, detachedOption), true,
    "R2 破坏即红：detached 选项 li 判为面板域内（修前此处红：误判外点 → 连带关 Hub）",
  );
  // detached 列表容器同证（ul 与 li 同批卸载，语义整体豁免）
  const detachedList = dom.window.document.createElement("ul");
  detachedList.className = "collab-inbox-panel__combolist";
  assert.equal(
    collabHubTargetInsideDomain(null, detachedList), true,
    "R2 破坏即红：detached 列表容器判为面板域内",
  );
  // 对照组：真外点目标不得被豁免（排除表扩大即红的对偶护栏）
  const outsideDiv = dom.window.document.createElement("div");
  assert.equal(
    collabHubTargetInsideDomain(null, outsideDiv), false,
    "对照组：无语义类名的真外点目标仍判为面板域外",
  );
}

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { CollabHubPanel, setCollabHubOpen, isCollabHubOpen } = await import("../components/CollabHubPanel");
const { LocaleProvider } = await import("../lib/i18n");
type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;
type CollabSessionDirectory = import("../components/CollabInboxPanel").CollabSessionDirectory;
type CollabMailEntry = import("../components/CollabInboxPanel").CollabMailEntry;
type CollabMailSnapshot = import("../components/CollabInboxPanel").CollabMailSnapshot;
type CollabSessionDirectoryRow = import("../components/CollabInboxPanel").CollabSessionDirectoryRow;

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

const fixtureEntries: CollabMailEntry[] = [
  entry({ id: "m_hb_weekly", from: "sc_hb_weekly", bucket: "automation", preview: "weekly scan report" }),
  entry({ id: "m_hb_guard", from: "sc_hb_guard", bucket: "automation", preview: "guard heartbeat" }),
  entry({ id: "m_mention", preview: "please investigate" }),
];
let snapshot: CollabMailSnapshot = {
  revision: "1.5.1700000000000",
  settings: { retention: "7d" },
  total: fixtureEntries.length,
  returned: fixtureEntries.length,
  truncated: false,
  entries: fixtureEntries,
  allTotal: fixtureEntries.length,
};

type Call = { name: string; args: unknown[] };
const calls: Call[] = [];
const lastListCall = () => calls.filter((c) => c.name === "ListCollabMail").pop();

// 最小 bindings fake：本 harness 只走「列表读取 + 目录读取」两条缝，其余写路径
// 不触达（面板测试拥有全量行为契约，这里只证 Hub 开合与选中透传）。
// 目录缝在类型上也是独立 seam（CollabSessionDirectory）——面板运行时 duck-check
// Partial<CollabSessionDirectory>，fake 挂上该方法即采用，与生产契约同形。
const bindings: CollabInboxBindings & Partial<CollabSessionDirectory> = {
  async ListCollabMail(bucket, from, to, state, limit, includeDismissed, order) {
    calls.push({ name: "ListCollabMail", args: [bucket, from, to, state, limit, includeDismissed, order] });
    const filtered = snapshot.entries.filter((e) => (bucket === "all" ? true : e.bucket === bucket))
      .filter((e) => (from ? e.from === from : true))
      .filter((e) => (to ? e.to === to : true));
    return { ...snapshot, entries: filtered, total: filtered.length, returned: filtered.length, allTotal: snapshot.entries.length };
  },
  async ListCollabMailChains(bucket, limit) {
    calls.push({ name: "ListCollabMailChains", args: [bucket, limit] });
    return { revision: snapshot.revision, settings: snapshot.settings, total: 0, chains: [] };
  },
  async CountUnreadCollabMail() { calls.push({ name: "CountUnreadCollabMail", args: [] }); return 0; },
  async DismissCollabMail(ids) { calls.push({ name: "DismissCollabMail", args: [ids] }); return snapshot; },
  async MarkCollabMailRead(ids) { calls.push({ name: "MarkCollabMailRead", args: [ids] }); return snapshot; },
  async UndismissCollabMail(ids) { calls.push({ name: "UndismissCollabMail", args: [ids] }); return snapshot; },
  async MarkCollabMailDecided(messageID, by) { calls.push({ name: "MarkCollabMailDecided", args: [messageID, by] }); return snapshot; },
  async SetCollabMailRetention(retention) { calls.push({ name: "SetCollabMailRetention", args: [retention] }); return snapshot; },
  async SetCollabMailCleanupRule(rule) { calls.push({ name: "SetCollabMailCleanupRule", args: [rule] }); return snapshot; },
  async CleanCollabMailNow() { calls.push({ name: "CleanCollabMailNow", args: [] }); return { removed: 0, snapshot }; },
  async ClearAllCollabMail() { calls.push({ name: "ClearAllCollabMail", args: [] }); return { removed: 0, snapshot }; },
  async DeleteCollabMail(ids) { calls.push({ name: "DeleteCollabMail", args: [ids] }); return snapshot; },
  // 目录缝挂 bindings 上（面板的 dir seam 第二分支：bindings 携带该方法即采用）。
  async ListAddressableSessions(): Promise<CollabSessionDirectoryRow[]> {
    calls.push({ name: "ListAddressableSessions", args: [] });
    return [
      { contactId: "sc_hb_weekly", title: "Heartbeat 周扫", sessionPath: "/tmp/global/hb-weekly.session.jsonl", scope: "global", open: false },
      { contactId: "sc_hb_guard", title: "heartbeat 守护", sessionPath: "/tmp/global/hb-guard.session.jsonl", scope: "global", open: false },
      { contactId: "sc_main", title: "主对话", sessionPath: "/tmp/global/main.session.jsonl", scope: "global", open: true },
    ];
  },
};

const root = createRoot(document.getElementById("root")!);
await act(async () => {
  root.render(
    <LocaleProvider>
      <CollabHubPanel inboxBindings={bindings} />
    </LocaleProvider>,
  );
});

const hub = () => document.querySelector(".collab-hub-panel");
const senderInput = () =>
  document.querySelector<HTMLInputElement>('input[role="combobox"][aria-label="Filter by sender"]');
const recipientInput = () =>
  document.querySelector<HTMLInputElement>('input[role="combobox"][aria-label="Filter by recipient"]');
const comboList = (input: HTMLInputElement) =>
  input.closest(".collab-inbox-panel__combo")!.querySelector<HTMLUListElement>('[role="listbox"]');
const comboOptions = (input: HTMLInputElement) =>
  Array.from(comboList(input)?.querySelectorAll<HTMLElement>('[role="option"]') ?? []);
const isExpanded = (input: HTMLInputElement) => input.getAttribute("aria-expanded") === "true";
const typeInto = async (input: HTMLInputElement, text: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!.call(input, text);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  });
};
const keyOn = async (input: HTMLInputElement, key: string) => {
  await act(async () => {
    input.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
  });
};
// 用户报障路径原样：输入关键词后「鼠标按下选项」。必须走真实 DOM 事件派发
// （bubbles 到 document），Hub 的外点监听才在同一次事件里收到它。
// 关键：裸派发（act 外）。act() 会把 React 的离散事件同步 flush 推迟到 act 出口，
// 真实应用没有这层——mousedown 在 React 委托监听器里 commit 后立即 flush，列表
// 卸载、li detach，然后同一次事件才到达 Hub 的 document 外点处理器（正是用户
// 实测的关面板时序）。act 包裹下时序被掩蔽、红证出不来（实测）。
const mousePick = async (input: HTMLInputElement, value: string) => {
  const el = comboOptions(input).find((o) => o.dataset.value === value);
  assert.ok(el, `option "${value}" is offered`);
  const prevAct = (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT;
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
  try {
    el.dispatchEvent(new dom.window.MouseEvent("mousedown", { bubbles: true, cancelable: true }));
  } finally {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = prevAct;
  }
  await tick();
};
const tick = () => act(async () => { await new Promise((r) => setTimeout(r, 0)); });

// ── 场景前置：打开 Hub（默认信件视图），等目录拉回。
setCollabHubOpen(true);
await tick();
assert.ok(hub(), "the hub panel renders");
if (!senderInput() || !recipientInput()) {
  console.log("DEBUG inputs:", document.querySelectorAll('input[role="combobox"]').length);
  console.log("DEBUG filters row:", document.querySelector(".collab-inbox-panel__filters")?.outerHTML?.slice(0, 300) ?? "MISSING");
}
assert.ok(senderInput() && recipientInput(), "the mail view renders both searchable comboboxes");

// ── 破坏即红（返修判据）：输入关键词 → 鼠标点选 → ①面板仍开 ②值已选中。
await act(async () => { senderInput()!.focus(); });
assert.equal(isExpanded(senderInput()!), true, "focusing opens the sender list");
await typeInto(senderInput()!, "Heartbeat");
await mousePick(senderInput()!, "sc_hb_weekly");
assert.ok(hub(), "R2 判据① 鼠标点选后协作中心面板仍开（修前此处红：整面板被连带关闭）");
assert.equal(lastListCall()?.args[1], "sc_hb_weekly", "R2 判据② 鼠标点选的值已透传后端筛选（contact_id 精确匹配语义不变）");
assert.equal(isExpanded(senderInput()!), false, "committing closes the list as before");
assert.equal(senderInput()!.placeholder, "Heartbeat 周扫", "the committed selection shows as the placeholder");
assert.equal(document.querySelector(".collab-inbox-panel__combolist"), null, "the listbox leaves the DOM after the pick");

// ── 收信方同路径同证（用户截图三连里两个下拉都在报障面）。
await act(async () => { recipientInput()!.focus(); });
await typeInto(recipientInput()!, "守护");
await mousePick(recipientInput()!, "sc_hb_guard");
assert.ok(hub(), "recipient mouse-pick keeps the hub open too");
assert.equal(lastListCall()?.args[2], "sc_hb_guard", "the recipient pick reaches the backend query");

// ── 键盘路径不回归（用户实测键盘正常的路径必须原样保留）：↓ 开列表 →
// ↓↓ 移动 → Enter 选中，全程面板仍开。
await keyOn(recipientInput()!, "ArrowDown");
assert.equal(isExpanded(recipientInput()!), true, "ArrowDown on the focused input opens the list");
await keyOn(recipientInput()!, "ArrowDown");
await keyOn(recipientInput()!, "Enter");
assert.ok(hub(), "keyboard commit keeps the hub open");
assert.equal(isExpanded(recipientInput()!), false, "keyboard commit closes the list");

// ── Esc 还原不回归（开列表态）：关列表、不改选择、不连带关 Hub。
// 注意序列：Enter 提交后列表已关，直接输入不会重开列表（onChange 不 setOpen），
// 关闭态 Esc 走「不拦截」分支向上传播关 Hub——那是 980① 的设计内路径。这里先
// 重开列表再输入，测的是「开列表态 Esc 只关本下拉」的契约。
const listCallsBeforeEsc = calls.filter((c) => c.name === "ListCollabMail").length;
await keyOn(recipientInput()!, "ArrowDown");
assert.equal(isExpanded(recipientInput()!), true, "reopening the list before Esc");
await typeInto(recipientInput()!, "zzz");
await keyOn(recipientInput()!, "Escape");
assert.ok(hub(), "Esc with an open list must not close the hub (stopPropagation contract)");
assert.equal(isExpanded(recipientInput()!), false, "Esc closes the list");
assert.equal(
  calls.filter((c) => c.name === "ListCollabMail").length, listCallsBeforeEsc,
  "Esc restores the previous selection — no backend change",
);
assert.ok(hub(), "Esc on the combobox must not close the hub (stopPropagation contract)");

// ── 真外点仍关 Hub（豁免不得扩大：combobox 列表语义属面板，面板外仍算外）。
await act(async () => {
  document.body.dispatchEvent(new dom.window.MouseEvent("mousedown", { bubbles: true, cancelable: true }));
});
await tick();
assert.equal(isCollabHubOpen(), false, "a press outside the panel still closes the hub (980① unchanged)");
assert.equal(hub(), null, "the hub unmounts on a genuine outside press");

// ── 关闭态复位：重开恢复信件视图，一切从默认态再来一次（防跨场景状态渗漏）。
setCollabHubOpen(true);
await tick();
assert.ok(hub() && senderInput(), "reopening restores the mail view");

await act(async () => root.unmount());
console.log("PASS tl2232 R2: mouse-pick keeps the hub open and commits the value; keyboard/Esc/true-outside unchanged");
