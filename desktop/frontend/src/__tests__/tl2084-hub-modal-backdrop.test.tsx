// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2084-hub-modal-backdrop.test.tsx
// tl2084（来源：桌面版 UI 截图巡检报告 20261207 问题 1+3，方案 A+B 用户批准）：
//   态1 开：全视口 dim 遮罩存在、位于面板之前（画序之下）；面板居中收窄
//           （inset:0+margin:auto，宽 980→860，旧 left/bottom 锚必须消失——
//           破坏即红：回退到左下浮层形态此处即红）；遮罩 z 用
//           --z-overlay-backdrop(1300)（若被抬高到确认弹窗层之上，tl1768r2
//           「确认弹窗可从 Hub 内点出」即被打穿——数值断言 1300<1301<1303）。
//   态2 底层锁定：遮罩 fixed+inset:0 结构性盖住主区（jsdom 无布局，hit-test
//           由浏览器原生保证，此处守结构与行为两层）+ 点遮罩 mousedown 关闭
//           （走 980① 既有外点缝，无新增关闭路径）；自家 .modal-backdrop
//           浮层豁免在遮罩在场时依旧成立。
//   态3 关：遮罩与面板一并卸载（零残留）；关闭按钮 / Esc 既有路径零回归。
//   布局（问题 3）：正文 flex-basis 100% 独占整行（宽度与按钮有无/个数无关，
//           长文换行位置不跳）；按钮行 flex:none 永不压缩 + margin-left:auto
//           顶右；rowactions 在 DOM 中先于 preview（行1=meta+按钮、行2=正文）。
//           破坏即红：任一形态被改回（正文随按钮伸缩 / 按钮可压缩）即红。

import * as React from "react"; // tsconfig exclude 了 __tests__，tsx 对本文件走 classic JSX——必须显式绑定 React
// noUnusedLocals 会把仅 JSX 使用的 React 绑定报成 TS6133——本件不新增基线外诊断
// （tl1756 随件纪律），就地 void 消化。
void React;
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
const { CollabHubPanel, setCollabHubOpen, isCollabHubOpen } = await import("../components/CollabHubPanel");
const { isCollabInboxOpen } = await import("../components/CollabInboxPanel");
const { LocaleProvider } = await import("../lib/i18n");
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

// 两条行：一条普通（详情+隐藏 2 按钮）、一条 approval+refPath（详情+打开来源+
// 决定+隐藏 4 按钮）——按钮个数两档都要在场，守「按钮数不影响正文宽度」。
const LONG_PREVIEW = "已读回执：你的消息 msg_xxx 已进入本次会话语上下文中。".repeat(20);
const fixtureEntries: CollabMailEntry[] = [
  entry({ id: "m_plain", preview: LONG_PREVIEW }),
  entry({ id: "m_approval", bucket: "approval", refPath: "docs/x.md", preview: "approval body" }),
];

const snapshot: CollabMailSnapshot = {
  revision: "1.0.0",
  settings: { retention: "7d" },
  total: fixtureEntries.length,
  returned: fixtureEntries.length,
  truncated: false,
  entries: fixtureEntries,
};

const bindings: CollabInboxBindings = {
  async ListCollabMail() { return snapshot; },
  async ListCollabMailChains() {
    return { revision: "1.0.0", settings: { retention: "7d" }, total: 0, chains: [] };
  },
  async ReadCollabMail(id: string) {
    const e = fixtureEntries.find((x) => x.id === id)!;
    return { id, from: e.from, to: e.to, at: e.at, threadId: e.threadId, bucket: e.bucket, preview: e.preview, body: e.preview };
  },
  async CountUnreadCollabMail() { return 0; },
  async DismissCollabMail() { return snapshot; },
  async MarkCollabMailRead() { return snapshot; },
  async UndismissCollabMail() { return snapshot; },
  async MarkCollabMailDecided() { return snapshot; },
  async SetCollabMailRetention() { return snapshot; },
  async SetCollabMailCleanupRule() { return snapshot; },
  async CleanCollabMailNow() { return { removed: 0, snapshot }; },
  async DeleteCollabMail() { return snapshot; },
  async ClearAllCollabMail() { return { removed: 0, snapshot }; },
};

const hub = () => document.querySelector(".collab-hub-panel");
const backdrop = () => document.querySelector(".collab-hub-backdrop");
const mousedownOn = (target: Element | Document) =>
  target.dispatchEvent(new dom.window.MouseEvent("mousedown", { bubbles: true }));

const testDir = dirname(fileURLToPath(import.meta.url));
const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8");
// 取某选择器「第 occurrence 条规则体」的小工具（CSS 断言用）。
// .collab-inbox-panel__row 在文件里有两块（基础块 + 856 ② 覆盖块），tl2084 的
// wrap 形态落在覆盖块 → 用 occurrence 取最后一处。
const ruleBody = (selector: string, occurrence = 1): string => {
  let at = -1;
  for (let i = 0; i < occurrence; i++) {
    at = styles.indexOf(selector, at + 1);
    assert.ok(at >= 0, `styles.css must still carry ${selector} (#${i + 1})`);
  }
  return styles.slice(at, styles.indexOf("}", at));
};

const root = createRoot(document.getElementById("root")!);
window.localStorage.removeItem("collabHub.view");
await act(async () => {
  root.render(
    <LocaleProvider>
      <CollabHubPanel inboxBindings={bindings} />
    </LocaleProvider>,
  );
});

// ── 态3 前置：关态零痕迹（面板家族 802 零痕迹策略在 tl2084 后仍成立）──────
assert.equal(hub(), null, "closed hub renders nothing");
assert.equal(backdrop(), null, "closed hub leaves NO backdrop behind (zero residue before open)");

// ── 态1 开：遮罩存在 + 面板居中收窄 ─────────────────────────────────────
await act(async () => { setCollabHubOpen(true); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
{
  const bd = backdrop();
  const panel = hub();
  assert.ok(bd, "opening the hub mounts the dim overlay (态1 遮罩存在)");
  assert.ok(panel, "opening the hub mounts the panel");
  assert.notEqual(bd!.compareDocumentPosition(panel!) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING, 0,
    "the backdrop precedes the panel in DOM order (paints beneath at equal stacking)");

  // 遮罩规则：全视口 fixed + scrim 配方（与 .modal-backdrop 同款）+ 层级 token。
  const bdRule = ruleBody(".collab-hub-backdrop {");
  assert.match(bdRule, /position:\s*fixed/, "the overlay is viewport-fixed");
  assert.match(bdRule, /inset:\s*0/, "the overlay covers the whole viewport (底层交互锁定结构位)");
  assert.match(bdRule, /z-index:\s*var\(--z-overlay-backdrop\)/,
    "the overlay z uses --z-overlay-backdrop (1300) — below the panel, above the app content");
  assert.match(bdRule, /--scrim-color/, "the overlay dims via --scrim-color (visible dimming, modal-backdrop recipe)");

  // 面板规则：居中（inset:0+margin:auto，无 transform）+ tl2097 ⑥ 对齐任务面板宽度 min(1180px, 96vw)；旧左下锚必须消失。
  const panelRule = ruleBody(".collab-hub-panel {");
  assert.match(panelRule, /inset:\s*0/, "the panel is centered via inset:0");
  assert.match(panelRule, /margin:\s*auto/, "the panel is centered via margin:auto");
  assert.doesNotMatch(panelRule, /transform/, "no transform — fixed descendants keep their containing block");
  assert.match(panelRule, /width:\s*min\(1180px,\s*96vw\)/,
    "the panel matches the task-panel width min(1180px, 96vw) per tl2097 ⑥ while staying centered");
  assert.doesNotMatch(panelRule, /left:\s*12px/, "the old left:12px floating anchor must NOT come back (破坏即红)");
  assert.doesNotMatch(panelRule, /bottom:\s*56px/, "the old bottom:56px floating anchor must NOT come back (破坏即红)");

  // 层级序数值断言：遮罩 < 面板 < 确认弹窗（tl1768r2 序不被 tl2084 打穿）。
  // tl2112 (CodeQL js/incomplete-sanitization #359)：补全标准 RegExp 全元字符
  // 与反斜杠转义，与仓内 hostProtocolNotice/tl1439 同款，tokenValue 断言行为零变化。
  const tokenValue = (name: string): number => {
    const m = styles.match(new RegExp(`${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}:\\s*(\\d+);`));
    assert.ok(m, `token ${name} must exist in styles.css`);
    return Number(m[1]);
  };
  assert.ok(tokenValue("--z-overlay-backdrop") < tokenValue("--z-popover"),
    "overlay (1300) sits below the panel (1301)");
  assert.ok(tokenValue("--z-popover") < tokenValue("--z-popover-elevated"),
    "panel (1301) sits below confirm dialogs (1303) — hub-internal confirms stay clickable above the overlay");
}

// ── 态2 底层锁定 + 点遮罩关闭（B）────────────────────────────────────────
{
  // 遮罩上的 mousedown = 外点目标 → 走 980① 既有缝关闭。
  await act(async () => { mousedownOn(backdrop()!); });
  assert.equal(hub(), null, "mousedown anywhere on the overlay closes the hub (= close button, 态2→态3)");
  assert.equal(isCollabHubOpen(), false, "module open flag follows the overlay click");
  assert.equal(isCollabInboxOpen(), false, "sub-panel module open resets (badge timing unchanged)");

  // 零残留：遮罩与面板一并卸载，body 上无孤儿层。
  assert.equal(backdrop(), null, "closing unmounts the overlay too (零残留)");

  // 自家 portal 浮层豁免在遮罩在场时依旧成立（确认弹窗语义不被外点连带关闭）。
  await act(async () => { setCollabHubOpen(true); });
  await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
  assert.ok(backdrop() && hub(), "hub reopens with its overlay");
  {
    const confirm = document.createElement("div");
    confirm.className = "modal-backdrop";
    document.body.appendChild(confirm);
    await act(async () => { mousedownOn(confirm); });
    assert.ok(hub(), "a mousedown on a hub-owned .modal-backdrop still does NOT close the hub (overlay-present world)");
    confirm.remove();
  }

  // 既有关闭路径零回归（验收 #4）：关闭按钮、Esc。
  await act(async () => {
    (hub()!.querySelector(".collab-hub-panel__close") as HTMLButtonElement).click();
  });
  assert.equal(hub(), null, "the explicit close button keeps working (验收 #4 零回归)");
  assert.equal(backdrop(), null, "close-button path unmounts the overlay too");
  await act(async () => { setCollabHubOpen(true); });
  await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
  await act(async () => {
    hub()!.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  assert.equal(hub(), null, "Escape keeps closing the hub (既有路径零回归)");
  assert.equal(backdrop(), null, "Escape path unmounts the overlay too");
}

// ── 布局（问题 3 / C 项）：正文独占整行 + 按钮行永不压缩 ─────────────────
await act(async () => { setCollabHubOpen(true); });
await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
{
  // CSS 形态：正文 basis 100%（宽度恒等行宽，与按钮无关）；按钮 flex:none。
  const rowRule = ruleBody(".collab-inbox-panel__row {", 2); // 第 2 处 = 856 ② 覆盖块（tl2084 wrap 落点）
  assert.match(rowRule, /flex-wrap:\s*wrap/, "rows wrap so the actions line can drop beneath (tl2084 C)");
  const previewRule = ruleBody(".collab-inbox-panel__row > .collab-inbox-panel__preview {");
  assert.match(previewRule, /flex:\s*1 1 100%/,
    "the preview takes a FULL line (basis 100%) — its width is button-independent (换行位置不跳)");
  const actionsRule = ruleBody(".collab-inbox-panel__row > .collab-inbox-panel__rowactions {");
  assert.match(actionsRule, /flex:\s*none/,
    "the actions row keeps its natural width (破坏即红：改回可压缩=按钮压正文复发)");
  assert.match(actionsRule, /margin-left:\s*auto/, "the actions row pins to the meta line's right end");

  // DOM 形态：rowactions 先于 preview（行1=meta+按钮、行2=正文独占）。
  const row = document.querySelector(".collab-inbox-panel__row")!;
  const actions = row.querySelector(".collab-inbox-panel__rowactions")!;
  const preview = row.querySelector(".collab-inbox-panel__preview")!;
  assert.notEqual(actions.compareDocumentPosition(preview) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING, 0,
    "rowactions precedes the preview inside the row (tl2084 C DOM shape)");
  assert.ok(row.querySelector(".collab-inbox-panel__meta"), "the meta block still renders on the row");

  // 按钮个数两档在场（2 与 4），它们同处 meta 行、不影响 preview 行的宽度。
  const plainRow = Array.from(document.querySelectorAll(".collab-inbox-panel__row"))
    .find((r) => r.querySelector(".collab-inbox-panel__preview--btn")?.textContent === LONG_PREVIEW)!;
  const approvalRow = Array.from(document.querySelectorAll(".collab-inbox-panel__row"))
    .find((r) => r.querySelector(".collab-inbox-panel__preview--btn")?.textContent === "approval body")!;
  assert.equal(plainRow.querySelectorAll(".collab-inbox-panel__rowactions button").length, 2,
    "the plain row carries 2 actions (详情+隐藏)");
  assert.equal(approvalRow.querySelectorAll(".collab-inbox-panel__rowactions button").length, 4,
    "the approval row carries 4 actions (详情+打开来源+决定+隐藏) — the widest case stays on its own line");
}

// 收尾：外点收工复验（遮罩在场时 body 外点仍关闭）。
await act(async () => { mousedownOn(document.body); });
assert.equal(hub(), null, "outside click still closes the hub after the layout round-trip");
assert.equal(backdrop(), null, "final close leaves zero residue");

await act(async () => { root.unmount(); });
dom.window.close();
console.log("tl2084 hub modal backdrop + row width: all assertions passed");
