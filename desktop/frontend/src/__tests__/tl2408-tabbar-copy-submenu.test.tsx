// Run: tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2408-tabbar-copy-submenu.test.tsx
// （A3 段动态 import TopicbarMoreMenuContent，其 .css import 需要 css-stub 钩子）
//
// tl2408：标签页右键菜单「复制 ▸」二级子菜单（对话名称/会话路径/日志路径/会话 ID）。
// 验收对照（任务书 tl2408）：
//   A1 菜单出现「复制」二级项，位于「全部已读」与「关闭标签页」之间（DOM 顺序）
//   A2 展开后四叶顺序 = 对话名称/会话路径/日志路径/会话 ID（DOM 顺序）
//   A3 同一会话：标签页右键四叶剪贴板值与标题栏「更多」菜单四叶逐字相等
//      （两处各自渲染点击取值，不硬编码期望值——B2 的对偶即本条）
//   A4 取值源缺失 → 对应叶置灰、点击无动作（真机 ×1 留装机验收）
//   A5 既有各项文案/顺序不变（全序全等断言）+ 既有 tabbar 测试族另跑全绿
//   A6 键盘打开（ContextMenu 键 / Shift+F10）同样可见「复制 ▸」
//   A7 三语 locale 五键存在 + zh 渲染无原始 key 外露（真机三语截图留装机验收）
// 对偶：
//   B1 删子菜单/少一叶 → A1/A2 红；B2 更多菜单取值口径改动未同步 → A3 红；
//   B3 远端标签页出现「复制 ▸」→ 本文件 B3 段红。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
// 语言钉 zh：i18n 在 import 阶段读 navigator.language，必须先改再 import。
// Proxy 透传 JSDOM navigator 全部原型 getter（spread 会丢 userAgent——react-dom
// import 阶段就读它），仅 language 重写。
Object.defineProperty(globalThis, "navigator", { configurable: true, value: new Proxy(dom.window.navigator, {
  get: (target, prop) => (prop === "language" ? "zh" : Reflect.get(target, prop)),
}) });
Object.defineProperty(globalThis, "Node", { configurable: true, value: dom.window.Node });
Object.defineProperty(globalThis, "HTMLElement", { configurable: true, value: dom.window.HTMLElement });
Object.defineProperty(globalThis, "Event", { configurable: true, value: dom.window.Event });
Object.defineProperty(globalThis, "KeyboardEvent", { configurable: true, value: dom.window.KeyboardEvent });
Object.defineProperty(globalThis, "MouseEvent", { configurable: true, value: dom.window.MouseEvent });
Object.defineProperty(globalThis, "PointerEvent", { configurable: true, value: dom.window.MouseEvent });
// TabBar 的活跃标签滚动效果用到 rAF / scrollIntoView，jsdom 默认不提供。
Object.defineProperty(globalThis.window, "requestAnimationFrame", {
  configurable: true,
  value: ((cb: FrameRequestCallback) => setTimeout(() => cb(dom.window.performance.now()), 0)) as unknown as typeof window.requestAnimationFrame,
});
Object.defineProperty(globalThis.window, "cancelAnimationFrame", { configurable: true, value: (id: number) => clearTimeout(id) });
// 更多菜单 flyout 展开时 focusSubmenu 裸调 requestAnimationFrame（与
// topicbar-more-menu.test.tsx 同款 stub），jsdom 不提供会 ReferenceError。
Object.defineProperty(globalThis, "requestAnimationFrame", { configurable: true, value: dom.window.requestAnimationFrame.bind(dom.window) });
Object.defineProperty(globalThis, "cancelAnimationFrame", { configurable: true, value: dom.window.cancelAnimationFrame.bind(dom.window) });
(dom.window.Element.prototype as unknown as { scrollIntoView?: () => void }).scrollIntoView = () => {};

// 剪贴板捕获口：两处菜单的叶点击最终都走 lib/clipboard.writeClipboardText →
// navigator.clipboard.writeText（同源出口），mock 在此捕获写入序列供 A3 对比。
const clipboardWrites: string[] = [];
Object.defineProperty(globalThis.navigator, "clipboard", { configurable: true, value: {
  writeText: async (value: string) => { clipboardWrites.push(value); },
} });

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected || JSON.stringify(actual) === JSON.stringify(expected)) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}
function ok(value: boolean, label: string) {
  eq(value, true, label);
}

async function flushTimers(): Promise<void> {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
}
async function waitFor(label: string, predicate: () => boolean) {
  for (let attempt = 0; attempt < 30; attempt += 1) {
    await flushTimers();
    if (predicate()) return;
  }
  throw new Error(`timed out waiting for ${label}`);
}
async function click(target: Element) {
  await act(async () => {
    target.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true }));
  });
}
async function contextMenuOn(target: Element) {
  await act(async () => {
    target.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 30, clientY: 30 }));
  });
}
async function pressKey(target: Element, key: string, shift = false) {
  await act(async () => {
    target.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, shiftKey: shift, bubbles: true, cancelable: true }));
  });
}
/** 菜单项展示文本：submenu 触发项剥掉 ▸ 箭头 span（箭头是组件自带的形态，
 * 不属于文案）；普通项直接 textContent。 */
function itemLabel(item: Element): string {
  const spans = Array.from(item.querySelectorAll(":scope > span")).filter((s) => !s.classList.contains("context-menu__submenu-arrow"));
  if (spans.length === 0) return item.textContent?.trim() ?? "";
  return (spans[0]?.textContent ?? "").trim();
}

const { TabBar } = await import("../components/TabBar");
const { LocaleProvider, preloadLocale, detectLocale } = await import("../lib/i18n");
const { setSplitViewEnabled } = await import("../lib/splitView");
const React = await import("react");
const { createElement } = React;
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");
// zh 词典懒加载，断言中文文案前必须 await 到位。
await preloadLocale(detectLocale(""));

import type { TabMeta } from "../lib/types";

// tl2408 派单要求：splitView 实验开关在测试里显式钉关（默认即关，此处防环境残留）。
setSplitViewEnabled(false);

let nextIndex = 0;
function makeTab(overrides: Partial<TabMeta> = {}): TabMeta {
  nextIndex += 1;
  return {
    id: `tab-${nextIndex}`,
    scope: "project",
    workspaceRoot: "/ws",
    workspaceName: "工作区",
    topicId: `topic-${nextIndex}`,
    topicTitle: `会话标题${nextIndex}`,
    label: `会话标题${nextIndex}`,
    ready: true,
    running: false,
    mode: "normal",
    toolApprovalMode: "ask",
    active: false,
    cwd: "/ws",
    ...overrides,
  } as TabMeta;
}

const LOG_DIR = "/logs/desktop";
// A3 共享 fixture：TabBar 与更多菜单两侧用同一份会话字段与 logDirectory。
const SHARED_SESSION = { id: "tab-77", topicId: "topic-77", topicTitle: "会话甲", sessionPath: "/ws/.reasonix/sessions/topic-77" };

interface RenderResult { unmount: () => Promise<void>; }
async function renderTabBar(tabs: TabMeta[], options: { logDirectory?: string } = {}): Promise<RenderResult> {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(TabBar, {
      tabs,
      activeTabId: undefined,
      onTabChange: () => {},
      onTabClose: () => {},
      onTabsClose: () => {},
      onTabStopAndClose: () => {},
      onTabsReorder: () => {},
      onNewTab: () => {},
      logDirectory: options.logDirectory,
    })));
  });
  return {
    unmount: async () => {
      await act(async () => { root.unmount(); });
      container.remove();
    },
  };
}

function tabMenuRoot(): Element {
  const root = document.querySelector('div[role="menu"][aria-label="标签页操作"]');
  if (!root) throw new Error("tab context menu not open");
  return root;
}
function topItemLabels(): string[] {
  return Array.from(tabMenuRoot().querySelectorAll<Element & { disabled?: boolean }>(":scope > [role=\"menuitem\"]"))
    .map(itemLabel);
}
function copyTrigger(): Element {
  const hit = Array.from(tabMenuRoot().querySelectorAll<Element>(":scope > [role=\"menuitem\"]"))
    .find((item) => itemLabel(item) === "复制");
  if (!hit) throw new Error("copy trigger not found in tab menu");
  return hit;
}
function copyFlyout(): Element {
  const flyout = document.querySelector('div.context-menu--flyout[role="menu"][aria-label="复制"]');
  if (!flyout) throw new Error("copy flyout not open");
  return flyout;
}
function leafButtons(): (Element & { disabled?: boolean })[] {
  return Array.from(copyFlyout().querySelectorAll<Element & { disabled?: boolean }>("[role=\"menuitem\"]"));
}
function leafByLabel(label: string): Element & { disabled?: boolean } {
  const hit = leafButtons().find((item) => itemLabel(item) === label);
  if (!hit) throw new Error(`leaf not found: ${label}`);
  return hit;
}
/** 右键 → 点「复制」展开 flyout。 */
async function openCopyFlyout(tabButton: Element) {
  await contextMenuOn(tabButton);
  await waitFor("tab menu open", () => document.querySelector('div[role="menu"][aria-label="标签页操作"]') !== null);
  await click(copyTrigger());
  await waitFor("copy flyout open", () => document.querySelector('div.context-menu--flyout[role="menu"][aria-label="复制"]') !== null);
}

console.log("\ntl2408：标签页右键「复制 ▸」二级子菜单");
const TAB_BUTTON = ".tabbar__tab";
const FIXTURE_TAB = makeTab({ id: SHARED_SESSION.id, topicId: SHARED_SESSION.topicId, topicTitle: SHARED_SESSION.topicTitle, sessionPath: SHARED_SESSION.sessionPath });

// ---- A1：菜单出现「复制」项，位置在「全部已读」与「关闭标签页」之间 ----
{
  const view = await renderTabBar([FIXTURE_TAB], { logDirectory: LOG_DIR });
  const tabButton = document.querySelector(TAB_BUTTON)!;
  await contextMenuOn(tabButton);
  await waitFor("A1 tab menu open", () => document.querySelector('div[role="menu"][aria-label="标签页操作"]') !== null);
  const labels = topItemLabels();
  eq(labels, ["全部已读", "复制", "关闭标签页", "停止任务并关闭", "关闭其他标签页", "关闭非活跃标签页", "关闭右侧标签页（0）"],
    "A1/A5 顶层项全序：全部已读 → 复制 → 关闭标签页 → 停止任务并关闭 → 关闭其他 → 关闭非活跃 → 关闭右侧");
  eq(labels.indexOf("复制") > labels.indexOf("全部已读") && labels.indexOf("复制") < labels.indexOf("关闭标签页"),
    true, "A1 「复制」位于「全部已读」与「关闭标签页」之间");
  const trigger = copyTrigger();
  eq(trigger.getAttribute("aria-haspopup"), "menu", "A1 「复制」是子菜单触发项（aria-haspopup=menu）");
  eq(trigger.textContent?.includes("▸"), true, "A1 触发项带 ▸ 展开引导（与项目栏 submenu 同形态）");
  await view.unmount();
}

// ---- A2：展开后四叶顺序 = 对话名称/会话路径/日志路径/会话 ID ----
{
  const view = await renderTabBar([FIXTURE_TAB], { logDirectory: LOG_DIR });
  const tabButton = document.querySelector(TAB_BUTTON)!;
  await openCopyFlyout(tabButton);
  const leafLabels = leafButtons().map((item) => item.textContent?.trim() ?? "");
  eq(leafLabels, ["对话名称", "会话路径", "日志路径", "会话 ID"],
    "A2 四叶顺序 = 对话名称 / 会话路径 / 日志路径 / 会话 ID");
  eq(leafButtons().every((item) => !item.disabled), true, "A2 全值 fixture 下四叶均可用");
  await view.unmount();
}

// ---- A3：标签页右键四叶剪贴板值 ≡ 更多菜单四叶（同 fixture 两处各自点击取值） ----
{
  const tabWrites: string[] = [];
  {
    const view = await renderTabBar([{ ...FIXTURE_TAB }], { logDirectory: LOG_DIR });
    const tabButton = document.querySelector(TAB_BUTTON)!;
    const leaves = ["对话名称", "会话路径", "日志路径", "会话 ID"];
    for (const leafLabel of leaves) {
      const before = clipboardWrites.length;
      await openCopyFlyout(tabButton);
      await click(leafByLabel(leafLabel));
      // 叶点击 → copyToClipboard 异步写 → 菜单自动关闭（ContextMenu nested 契约）
      await waitFor(`A3 tab leaf ${leafLabel} written`, () => clipboardWrites.length > before);
      await waitFor(`A3 menu closed after ${leafLabel}`, () => document.querySelector('div[role="menu"][aria-label="标签页操作"]') === null);
    }
    tabWrites.push(...clipboardWrites);
    await view.unmount();
  }
  clipboardWrites.length = 0;

  const moreCalls: string[] = [];
  const moreWrites: string[] = [];
  {
    const { TopicbarMoreMenuContent } = await import("../components/TopicbarMoreMenuContent");
    const container = document.createElement("div");
    container.id = "root";
    document.body.appendChild(container);
    let root = createRoot(container);
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(TopicbarMoreMenuContent, {
        sessionHasContent: true,
        getSessionMarkdown: async () => "# session",
        exportSession: () => {},
        openChangedDock: () => {},
        toggleTerminal: () => {},
        openSessionSummary: () => {},
        tasksOpen: false,
        copied: false,
        initialFocus: "first",
        onClose: () => { moreCalls.push("close"); },
        onCopied: () => { moreCalls.push("copied"); },
        activeTab: { id: SHARED_SESSION.id, scope: "project", topicId: SHARED_SESSION.topicId, sessionPath: SHARED_SESSION.sessionPath, topicTitle: SHARED_SESSION.topicTitle },
        logDirectory: LOG_DIR,
      })));
    });
    await waitFor("A3 more menu render", () => container.querySelectorAll('[role="menuitem"]').length > 0);
    // 一级「复制和导出」展开二级（与 topicbar-more-menu.test.tsx 同路径）
    const topItems = Array.from(container.querySelectorAll<HTMLButtonElement>('.topicbar__more-menu .topicbar__menu-item'));
    const copyExport = topItems.find((item) => item.textContent?.trim() === "复制和导出");
    ok(copyExport !== undefined, "A3 更多菜单含「复制和导出」一级项");
    if (copyExport) {
      await click(copyExport);
      await waitFor("A3 copyExport flyout", () => container.querySelector('.topicbar__more-submenu [role="menuitem"]') !== null);
      const moreLeaves = Array.from(container.querySelectorAll<HTMLButtonElement>('.topicbar__more-submenu [role="menuitem"]'));
      for (const leafLabel of ["对话名称", "会话路径", "日志路径", "会话 ID"]) {
        const before = clipboardWrites.length;
        const leaf = moreLeaves.find((item) => item.textContent?.trim() === leafLabel);
        ok(leaf !== undefined, `A3 更多菜单二级含「${leafLabel}」`);
        if (leaf) {
          ok(!leaf.disabled, `A3 更多菜单「${leafLabel}」可达（同 fixture）`);
          await click(leaf);
          await waitFor(`A3 more leaf ${leafLabel} written`, () => clipboardWrites.length > before);
        }
      }
    }
    moreWrites.push(...clipboardWrites);
    await act(async () => { root.unmount(); });
    container.remove();
  }
  clipboardWrites.length = 0;

  eq(tabWrites.length, 4, "A3 标签页侧捕获 4 次写入");
  eq(moreWrites.length, 4, "A3 更多菜单侧捕获 4 次写入");
  eq(tabWrites, moreWrites,
    `A3 四组剪贴板值逐字相等（tab=${JSON.stringify(tabWrites)} more=${JSON.stringify(moreWrites)}）`);
  ok(moreCalls.length >= 4, "A3 更多菜单侧叶点击确实落到 copyInfoValue 出口（onCopied 回执）");
}

// ---- A4：取值源缺失 → 对应叶置灰、点击无动作（真机 ×1 留装机验收） ----
{
  const bareTab = makeTab({ id: "tab-bare", topicId: "topic-bare", topicTitle: "全局会话", scope: "global", sessionPath: undefined });
  const view = await renderTabBar([bareTab], {});
  const tabButton = document.querySelector(TAB_BUTTON)!;
  await openCopyFlyout(tabButton);
  eq(leafByLabel("会话路径").disabled, true, "A4 无 sessionPath → 「会话路径」置灰");
  eq(leafByLabel("日志路径").disabled, true, "A4 无 logDirectory → 「日志路径」置灰");
  eq(leafByLabel("对话名称").disabled, false, "A4 topicTitle 在 → 「对话名称」可用（不隐藏）");
  eq(leafByLabel("会话 ID").disabled, false, "A4 topicId||id 在 → 「会话 ID」可用（不隐藏）");
  const before = clipboardWrites.length;
  await click(leafByLabel("会话路径"));
  await click(leafByLabel("日志路径"));
  await flushTimers();
  eq(clipboardWrites.length, before, "A4 置灰叶点击无写入（disabled 按钮吞 click）");
  await view.unmount();
  clipboardWrites.length = 0;
}

// ---- A6：键盘打开（ContextMenu 键 / Shift+F10）同样可见「复制 ▸」 ----
{
  const view = await renderTabBar([FIXTURE_TAB], { logDirectory: LOG_DIR });
  const tabButton = document.querySelector(TAB_BUTTON)!;
  await pressKey(tabButton, "ContextMenu");
  await waitFor("A6 menu open via ContextMenu key", () => document.querySelector('div[role="menu"][aria-label="标签页操作"]') !== null);
  ok(topItemLabels().includes("复制"), "A6 ContextMenu 键打开的菜单含「复制」");
  await click(copyTrigger());
  await waitFor("A6 flyout via keyboard-open", () => document.querySelector('div.context-menu--flyout[role="menu"][aria-label="复制"]') !== null);
  eq(leafButtons().length, 4, "A6 键盘路径展开后同样四叶");
  // Escape 收起，换 Shift+F10 再开
  await act(async () => {
    tabButton.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
  });
  await pressKey(tabButton, "F10", true);
  await waitFor("A6 menu open via Shift+F10", () => document.querySelector('div[role="menu"][aria-label="标签页操作"]') !== null);
  ok(topItemLabels().includes("复制"), "A6 Shift+F10 打开的菜单含「复制」");
  await view.unmount();
}

// ---- A7：三语 locale 五键存在 + zh 渲染无原始 key 外露（真机三语截图留装机验收） ----
{
  const here = dirname(fileURLToPath(import.meta.url));
  const fiveKeys = ["topicBar.copyInfo", "topicBar.copyName", "topicBar.copySessionPath", "topicBar.copyLogPath", "topicBar.copySessionId"];
  for (const file of ["zh.ts", "en.ts", "zh-TW.ts"]) {
    const source = readFileSync(join(here, "..", "locales", file), "utf8");
    for (const key of fiveKeys) {
      ok(source.includes(`"${key}"`), `A7 ${file} 含 ${key}`);
    }
  }
  const view = await renderTabBar([FIXTURE_TAB], { logDirectory: LOG_DIR });
  const tabButton = document.querySelector(TAB_BUTTON)!;
  await contextMenuOn(tabButton);
  await waitFor("A7 menu open", () => document.querySelector('div[role="menu"][aria-label="标签页操作"]') !== null);
  const menuText = tabMenuRoot().textContent ?? "";
  ok(!menuText.includes("topicBar."), "A7 zh 渲染无原始 key 外露（不含 topicBar. 前缀）");
  await view.unmount();
}

// ---- B3：远端会话标签页不显示「复制 ▸」（对偶：一旦出现即红） ----
{
  const remoteTab = makeTab({ id: "tab-remote", topicId: "topic-remote", topicTitle: "远端会话", remote: { hostId: "host-1", workspace: "/remote/ws" } });
  const view = await renderTabBar([remoteTab], { logDirectory: LOG_DIR });
  const tabButton = document.querySelector(TAB_BUTTON)!;
  await contextMenuOn(tabButton);
  await waitFor("B3 menu open (remote tab)", () => document.querySelector('div[role="menu"][aria-label="标签页操作"]') !== null);
  const labels = topItemLabels();
  eq(labels.includes("复制"), false, "B3 远端标签页菜单无「复制」项");
  ok(!labels.some((label) => ["对话名称", "会话路径", "日志路径", "会话 ID"].includes(label)), "B3 远端标签页菜单无四叶外露");
  await view.unmount();
}

console.log(`\ntl2408 result: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
