// Run: node scripts/tsx-test.mjs src/__tests__/tl2144r3-collab-selection-menu.test.tsx
//
// tl2144 r3（rx 装机逐条实测第二次打回）：r2 合入包148 后，群聊/信件两面
// 划选菜单仍不弹（主会话/工具卡正常）——r2 的 marker+扫描根双臂修的是
// DOM 契约层，真机拦截在更上游。r2 报告自留复测指引（App.tsx enabled 门
// 五项）+本轮锁死的三层拦截门：
//
//   门A（z 序，恒定拦截 hub 两面）：划选工具条 .transcript-selection-action
//      portal 到 body、z=--z-floating-menu(110)，协作中心 hub overlay
//      （遮罩 1300/不透明面板 1301）同根层叠直接比较——工具条"弹出但
//      不可见"。修复=提升到 --z-popover-elevated(1303)（tl2084 层级序/
//      tl1768r2 先例层）；同机制第三实例 .context-menu（右键复制菜单，
//      1300<1301）一并提层。
//   门B（selector 缺员，信件弹窗专属）：.collab-inbox-detail__body 不在
//      MESSAGE_SELECTION_SELECTOR——r2 §九自留缺口收口。
//   门C（enabled 门，无活动会话时）：App.tsx:8068 旧门一刀切——菜单监听
//      链安装以 onAddToChat 在位为前提，协作面（hub 两面/群聊 tab）划选
//      复制不依赖会话却被整体禁掉。修复=lib/selectionMenuGate 按功能拆
//      （复制在协作面恒通；会话绑定动作保留 0152a8ebf5 防跨会话误路由
//      语义，仅会话门通过且协作面未激活时挂 props）。
//
// 断言面：
//   ① 门组合断言：五项会话门 × 协作面开关的取值组合表（纯函数表驱动）。
//   ② 信件弹窗端到端（复制-only 形态）：真实 CollabHubPanel+CollabInboxPanel
//      夹具 + 真实 TranscriptSelectionMenu（无 onAddToChat/onQuickAction——
//      协作面接线形态）——marker 契约、划选工具条弹出、工具条无死钮、
//      右键复制菜单弹出且 payload 实抄、负对照（非成员子树不弹）。
//   ③ hub 外点排除：点划选工具条不连带关闭 hub（tl2097 同款语义）。
//   ④ 层级/接线锚（fs 源码断言）：jsdom 不 paint、z 序不可达——CSS token
//      与 App 接线用源码锚钉死防静默回退（诚实声明：真机 paint 顺序以
//      此锚+token 数学为证）。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

let passed = 0;
let failed = 0;
function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

const here = dirname(fileURLToPath(import.meta.url));

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  url: "http://localhost/",
  pretendToBeVisual: true,
});
Object.assign(globalThis, {
  window: dom.window as unknown as Window & typeof globalThis,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
  MutationObserver: dom.window.MutationObserver,
  InputEvent: dom.window.InputEvent,
  KeyboardEvent: dom.window.KeyboardEvent,
  MouseEvent: dom.window.MouseEvent,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const { LocaleProvider } = await import("../lib/i18n");
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");

// 剪贴板 spy：右键复制菜单 payload 实测（copySelection → writeClipboardText）。
const clipboardWrites: string[] = [];
Object.defineProperty(dom.window.navigator, "clipboard", {
  configurable: true,
  value: { writeText: async (text: string) => { clipboardWrites.push(text); } },
});
// TranscriptSelectionMenu 右键链有 window.runtime 在位检查（App 壳在真机恒有）。
(dom.window as unknown as { runtime?: unknown }).runtime = {};

const rootEl = document.getElementById("root")!;
const flush = async (): Promise<void> => {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
};
async function drainFrame(): Promise<void> {
  await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
  await flush();
}

const toolbar = (): HTMLElement | null =>
  document.querySelector<HTMLElement>('.transcript-selection-action[data-surface="transcript"]');

async function openToolbar(target: HTMLElement): Promise<void> {
  const range = document.createRange();
  range.selectNodeContents(target.firstChild as Node);
  const selection = document.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
  await act(async () => {
    target.dispatchEvent(new window.MouseEvent("pointerup", { bubbles: true, button: 0 }));
    await drainFrame();
    await flush();
    await flush();
  });
}
async function dismissToolbar(): Promise<void> {
  await act(async () => { document.dispatchEvent(new window.MouseEvent("pointerdown", { bubbles: true, button: 0 })); });
  await flush();
}

// ── ① 门组合断言：五项会话门 × 协作面 ───────────────────────────────────────
console.log("\ntl2144r3 ① enabled 门按功能拆：组合断言表（lib/selectionMenuGate）");
{
  const { selectionMenuGate } = await import("../lib/selectionMenuGate");
  const base = {
    activeTabId: "tab-1" as string | null,
    activeTabReadOnly: false,
    decisionSurfaceActive: false,
    sidebarImDetailConnectionActive: false,
    hydratePlaceholderActive: false,
    collabSurfaceActive: false,
  };
  const cases: Array<{ name: string; over: Partial<typeof base>; enabled: boolean; actions: boolean }> = [
    { name: "会话干净+无协作面（主会话基线）", over: {}, enabled: true, actions: true },
    { name: "会话干净+hub 开（信件/聊天面）", over: { collabSurfaceActive: true }, enabled: true, actions: false },
    { name: "无活动会话+hub 开（启动直进协作面）", over: { activeTabId: null, collabSurfaceActive: true }, enabled: true, actions: false },
    { name: "无活动会话+无协作面", over: { activeTabId: null }, enabled: false, actions: false },
    { name: "会话 readOnly+无协作面", over: { activeTabReadOnly: true }, enabled: false, actions: false },
    { name: "会话 readOnly+hub 开", over: { activeTabReadOnly: true, collabSurfaceActive: true }, enabled: true, actions: false },
    { name: "决策面接管+无协作面", over: { decisionSurfaceActive: true }, enabled: false, actions: false },
    { name: "决策面接管+hub 开", over: { decisionSurfaceActive: true, collabSurfaceActive: true }, enabled: true, actions: false },
    { name: "bot 详情页（sidebarImDetailConnection）", over: { sidebarImDetailConnectionActive: true }, enabled: false, actions: false },
    { name: "hydrate 占位期+无协作面", over: { hydratePlaceholderActive: true }, enabled: false, actions: false },
    { name: "hydrate 占位期+hub 开", over: { hydratePlaceholderActive: true, collabSurfaceActive: true }, enabled: true, actions: false },
    { name: "群聊 tab 叠层（channelSurfaceActive）", over: { collabSurfaceActive: true }, enabled: true, actions: false },
  ];
  for (const c of cases) {
    const out = selectionMenuGate({ ...base, ...c.over });
    eq(out.enabled, c.enabled, `① ${c.name}：enabled=${c.enabled}`);
    eq(out.allowSessionActions, c.actions, `① ${c.name}：allowSessionActions=${c.actions}`);
  }
}

// ── 挂载：真实 TranscriptSelectionMenu（复制-only 形态）+ 真实 hub ──────────
console.log("\ntl2144r3 ② 信件弹窗端到端（复制-only 形态）");
const { TranscriptSelectionMenu } = await import("../components/TranscriptSelectionMenu");
const menuRoot = createRoot(rootEl); // 全套件唯一 root（工具条 portal 到 body，与挂载区无关）
await act(async () => {
  menuRoot.render(
    <LocaleProvider>
      {/* 协作面接线形态：无 onAddToChat/onQuickAction（App.tsx
          allowSessionActions=false 时传 undefined 的同款 props 形状） */}
      <TranscriptSelectionMenu resetKey="tab-r3" tabId="tab-r3" />
      <div id="r3-hub-mount" />
    </LocaleProvider>,
  );
  await flush();
});

// hub + 信件夹具（collab-hub-interactions 同款 bindings 形状）。
const LONG_BODY = "首行速览（preview 只有这一行）\n\n第二段：用户验收要看的完整正文内容。\n"
  + "第三段：详情弹窗必须原样展示，不截断。".repeat(30);
let letterBodyEl: HTMLElement | null = null;
let hubRoot: ReturnType<typeof createRoot> | null = null;
{
  const { CollabHubPanel, setCollabHubOpen } = await import("../components/CollabHubPanel");
  type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;
  type CollabMailEntry = import("../components/CollabInboxPanel").CollabMailEntry;
  type CollabMailSnapshot = import("../components/CollabInboxPanel").CollabMailSnapshot;
  type CollabMailDetail = import("../components/CollabInboxPanel").CollabMailDetail;
  const entry = (over: Partial<CollabMailEntry> & { id: string }): CollabMailEntry => ({
    from: "sc_alice", to: "sc_main", at: 1_700_000_000_000, threadId: over.id,
    bucket: "mention", preview: "hello", delivered: true, read: false, ...over,
  });
  const fixtureEntries: CollabMailEntry[] = [
    entry({ id: "m_long", preview: "long mail", at: 1_700_000_100_000 }),
    entry({ id: "m_plain", preview: "plain mail", at: 1_700_000_200_000 }),
  ];
  const snapshot: CollabMailSnapshot = {
    revision: "1.0.0", settings: { retention: "7d" },
    total: fixtureEntries.length, returned: fixtureEntries.length, truncated: false,
    entries: fixtureEntries,
  };
  const bindings: CollabInboxBindings = {
    async ListCollabMail() { return snapshot; },
    async ListCollabMailChains() { return { revision: "1.0.0", settings: { retention: "7d" }, total: 0, chains: [] }; },
    async ReadCollabMail(id: string): Promise<CollabMailDetail> {
      const e = fixtureEntries.find((x) => x.id === id)!;
      return { id, from: e.from, to: e.to, at: e.at, threadId: e.threadId, bucket: e.bucket, preview: e.preview, body: LONG_BODY };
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
  const hubMount = document.getElementById("r3-hub-mount")!;
  hubRoot = createRoot(hubMount);
  await act(async () => {
    hubRoot.render(<LocaleProvider><CollabHubPanel inboxBindings={bindings} /></LocaleProvider>);
  });
  window.localStorage.removeItem("collabHub.view");
  await act(async () => { setCollabHubOpen(true); });
  await flush();
  ok(document.querySelector(".collab-hub-panel") != null, "② hub 打开（协作中心 overlay 真实挂载）");
  ok(document.querySelector(".collab-inbox-panel") != null, "② 信件视图嵌入（mail 视图默认）");

  // 打开信件详情弹窗。
  const detailButtons = Array.from(
    document.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__rowactions button"),
  ).filter((b) => b.textContent === "Details");
  ok(detailButtons.length > 0, "② 信件行 Details 入口在位");
  await act(async () => { detailButtons[0]!.click(); });
  await flush();
  const dialog = document.querySelector(".collab-inbox-detail");
  ok(dialog != null, "② 信件阅读弹窗渲染（portal 到 body）");
  letterBodyEl = dialog!.querySelector<HTMLElement>(".collab-inbox-detail__body");
  ok(letterBodyEl != null, "② 弹窗正文容器在位（.collab-inbox-detail__body）");
  ok(letterBodyEl?.dataset.transcriptSelectable === "message",
    "② 门B：正文 marker data-transcript-selectable=message 在位（可读子树契约）");
  ok((letterBodyEl?.textContent ?? "").includes("不截断"), "② 弹窗展示全文（fixture 长正文尾部在位）");
}

// 门B 端到端：信件弹窗正文划选 → 工具条弹出（复制-only 形态=无 onAddToChat）。
{
  await openToolbar(letterBodyEl!);
  ok(toolbar()?.dataset.state === "open",
    "② 门B+门C：信件弹窗正文划选 → 工具条弹出（复制-only 监听链安装+selector 成员）");
  ok(toolbar()?.querySelector("button") != null, "② 工具条按钮组渲染（朗读等免会话项在位）");
  const toolbarText = toolbar()?.textContent ?? "";
  ok(!toolbarText.includes("Add to chat"),
    "② 复制-only：工具条无「加入会话」钮（无 onAddToChat 不渲染死钮）");
  ok(!toolbarText.includes("Translate") && !toolbarText.includes("Explain"),
    "② 复制-only：工具条无翻译/解释（会话绑定侧查询不挂 props）");
  await dismissToolbar();

  // 右键复制菜单：门B selector 成员 + 门A 提层后的载体端到端。
  const range = document.createRange();
  range.selectNodeContents(letterBodyEl!.firstChild as Node);
  const selection = document.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
  await act(async () => {
    letterBodyEl!.dispatchEvent(new window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 30, clientY: 30 }));
    await flush();
  });
  const copyItem = Array.from(document.querySelectorAll<HTMLButtonElement>(".context-menu button"))
    .find((b) => (b.textContent ?? "").startsWith("Copy"));
  ok(copyItem != null, "② 门A：右键复制菜单在 hub 信件弹窗上渲染（ContextMenu 载体）");
  clipboardWrites.length = 0;
  if (copyItem) {
    await act(async () => { copyItem.click(); });
    await flush();
  }
  ok(clipboardWrites[0] === LONG_BODY, "② 复制 payload=信件全文 body 实抄");

  // 负对照：非成员子树（信件列表行 chrome）不弹工具条（selector 门语义钉）。
  await dismissToolbar();
  const listMeta = document.querySelector<HTMLElement>(".collab-inbox-panel__rowactions");
  if (listMeta) {
    await openToolbar(listMeta);
    ok(toolbar()?.dataset.state !== "open", "② 负对照：信件列表行 chrome（非成员子树）不弹工具条");
    await dismissToolbar();
  }
}

// ── ③ hub 外点排除：点划选工具条不连带关闭 hub ──────────────────────────────
console.log("\ntl2144r3 ③ hub 外点排除：工具条点击=复制动作，非外点");
{
  ok(document.querySelector(".collab-hub-panel") != null, "③ 前置：hub 仍开着");
  const fakeToolbar = document.createElement("div");
  fakeToolbar.className = "transcript-selection-action";
  document.body.appendChild(fakeToolbar);
  await act(async () => {
    fakeToolbar.dispatchEvent(new dom.window.MouseEvent("mousedown", { bubbles: true }));
  });
  await flush();
  ok(document.querySelector(".collab-hub-panel") != null,
    "③ mousedown 在划选工具条上不关闭 hub（tl2097 同款排除，点复制不丢选区）");
  fakeToolbar.remove();
  await act(async () => { document.body.dispatchEvent(new dom.window.MouseEvent("mousedown", { bubbles: true })); });
  await flush();
  ok(document.querySelector(".collab-hub-panel") == null,
    "③ 对照：外点空白仍关闭 hub（排除只对工具条生效）");
}

// ── ④ 层级/接线锚（jsdom 不 paint，z 序以源码锚钉死防静默回退）──────────────
console.log("\ntl2144r3 ④ 层级/接线锚（fs 源码断言）");
{
  const css = readFileSync(resolve(here, "../styles.css"), "utf8");
  const blockOf = (sel: string): string => {
    const idx = css.indexOf(`${sel} {`);
    return idx >= 0 ? css.slice(idx, css.indexOf("}", idx)) : "";
  };
  const actionBlock = blockOf(".transcript-selection-action");
  ok(actionBlock.includes("z-index: var(--z-popover-elevated)"),
    "④ 门A 锚：划选工具条 z=--z-popover-elevated(1303)（>hub 面板 1301）");
  ok(!actionBlock.includes("z-index: var(--z-floating-menu)"), "④ 门A 锚：旧 110 层已移除");
  const ctxBlock = blockOf(".context-menu");
  ok(ctxBlock.includes("z-index: var(--z-popover-elevated)"),
    "④ 同类锚：右键复制菜单 z=--z-popover-elevated(1303)（>hub 面板 1301）");

  const appSrc = readFileSync(resolve(here, "../App.tsx"), "utf8");
  ok(appSrc.includes("enabled={selectionMenuGateState.enabled}"),
    "④ 门C 锚：App 划选菜单挂载点 enabled 走 selectionMenuGateState");
  ok(appSrc.includes("allowSessionActions ? addSelectedTextToComposer : undefined"),
    "④ 门C 锚：会话绑定动作 props 按 allowSessionActions 通行（防跨会话误路由保留）");
  ok(appSrc.includes("collabSurfaceActive: channelSurfaceActive || collabHubOpen"),
    "④ 门C 锚：协作面识别=hub 开态 ∪ 群聊 tab 叠层");

  const menuSrc = readFileSync(resolve(here, "../components/TranscriptSelectionMenu.tsx"), "utf8");
  ok(menuSrc.includes("if (!enabled) return;\n    let frame: number | null = null;"),
    "④ 门C 锚：划选监听链安装只看 enabled（复制-only 不再要求 onAddToChat）");
  ok(menuSrc.includes("if (enabled) return;\n    setMenu(null);"),
    "④ 门C 锚：清场 effect 只属完全禁用（复制-only 不清选区）");
  const hubSrc = readFileSync(resolve(here, "../components/CollabHubPanel.tsx"), "utf8");
  ok(hubSrc.includes(".transcript-selection-action"),
    "④ 锚：hub 外点关闭排除 .transcript-selection-action");
}

await act(async () => { hubRoot?.unmount(); });
await act(async () => { menuRoot.unmount(); });
await flush();
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
