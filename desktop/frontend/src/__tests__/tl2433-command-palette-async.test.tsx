// Run: node scripts/tsx-test.mjs src/__tests__/tl2433-command-palette-async.test.tsx
// tl2433 命令面板异步刷新保留搜索词、输入焦点和键盘选中项。
// 验收矩阵三行 + 交付范围第 3 条（宫格行列移动 / 输入后单列）。
// 反例对应：恢复 items.length 初始化 → 用例 1/3 红；长列表不滚动 → 用例 6 红。
// 20261224 重派重放：自 wt-tl2433（报废基线 0eca4847a4）原样移植 52 断言族，
// 断言形态不动（tl2438 rebase 依赖），仅实现面按主线 tip d5d62a5f3c 适配。

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { CommandPalette, type PaletteItem } from "../components/CommandPalette";
import { LocaleProvider } from "../lib/i18n";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

function installDom() {
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLInputElement = dom.window.HTMLInputElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  // React 19 input polyfill（ChangeEventPlugin）探 IE 旧接口，jsdom 缺失时抛错。
  Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

// —— harness：可变 props 的受控挂载，模拟 App 侧「打开后异步补充 items」 ——

interface Harness {
  dom: JSDOM;
  root: Root;
  setOpen: (open: boolean) => Promise<void>;
  setItems: (items: PaletteItem[]) => Promise<void>;
  rerender: () => Promise<void>;
  input: HTMLInputElement | null;
  queryInput: () => HTMLInputElement | null;
  runs: string[];
  closes: () => number;
}

let closeCount = 0;
let currentOpen = true;
let currentItems: PaletteItem[] = [];
const runLog: string[] = [];

function makeItem(id: string, title: string, group: string, extra: Partial<PaletteItem> = {}): PaletteItem {
  return {
    id,
    group,
    title,
    run: () => {
      runLog.push(id);
    },
    ...extra,
  };
}

// 12 项命令组（compact 宫格）+ 12 项会话组（单列），共 24 项的初始子集形态
function twelveCommandItems(): PaletteItem[] {
  return Array.from({ length: 12 }, (_, i) =>
    makeItem(`cmd-${i}`, `Command ${i}`, "Commands", { compact: true }),
  );
}

function sessionItems(count: number): PaletteItem[] {
  return Array.from({ length: count }, (_, i) =>
    makeItem(`sess-${i}`, `Session ${i}`, "Sessions", { hint: `project-${i}` }),
  );
}

async function mountHarness(dom: JSDOM, initialItems: PaletteItem[]): Promise<Harness> {
  closeCount = 0;
  runLog.length = 0;
  currentOpen = true;
  currentItems = initialItems;
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);

  const rerender = async () => {
    await act(async () => {
      root.render(
        <LocaleProvider>
          <CommandPalette
            open={currentOpen}
            onClose={() => {
              closeCount += 1;
              currentOpen = false; // App 真实行为：onClose 后 open prop 翻 false
            }}
            items={currentItems}
            placeholder="Search"
            emptyText="No results"
          />
        </LocaleProvider>,
      );
      await flush();
    });
  };
  await rerender();
  return {
    dom,
    root,
    rerender,
    setOpen: async (open: boolean) => {
      currentOpen = open;
      await rerender();
    },
    setItems: async (items: PaletteItem[]) => {
      currentItems = items;
      await rerender();
    },
    queryInput: () => document.querySelector<HTMLInputElement>(".palette__input"),
    get input() {
      return document.querySelector<HTMLInputElement>(".palette__input");
    },
    runs: runLog,
    closes: () => closeCount,
  };
}

// jsdom 下 React 走 change-detection polyfill，onChange 在随后的 keyup 交付
// （先例：composer-ime.test.tsx dispatchInput）。native prototype setter 绕过
// React 对实例 value 的劫持，等价浏览器把 IME/DOM 文本写入输入框。
function typeText(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(
    (input.ownerDocument.defaultView as unknown as typeof globalThis).HTMLInputElement.prototype,
    "value",
  )?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
  input.dispatchEvent(new KeyboardEvent("keyup", { key: "Process", bubbles: true }));
}

function pressKey(key: string, init: Partial<KeyboardEventInit> = {}) {
  const ev = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init });
  if (init.isComposing && !(ev as KeyboardEvent & { isComposing?: boolean }).isComposing) {
    // jsdom 的 KeyboardEvent init 不一定携带 isComposing；补属性保证语义。
    Object.defineProperty(ev, "isComposing", { configurable: true, value: true });
  }
  document.dispatchEvent(ev);
  return ev;
}

function activeElement(): HTMLElement | null {
  return document.querySelector<HTMLElement>('[aria-selected="true"]');
}

async function teardown(h: Harness) {
  await act(async () => {
    h.root.unmount();
  });
  h.dom.window.close();
}

console.log("\ntl2433 command palette async refresh");

// ── 验收矩阵行 1：12→24 项复现（光标在词中）——输入、选区、当前候选、焦点不丢 ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(0)]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    typeText(input, "会议");
    input.setSelectionRange(1, 1); // 光标停在词中
    await h.rerender();
  });

  ok(input.value === "会议", "typed query is present before late items arrive");
  ok(document.activeElement === input, "input holds focus before late items arrive");

  // App 侧迟到的补充列表（sessionItems 12 项 → 共 24 项）
  await h.setItems([...twelveCommandItems(), ...sessionItems(12)]);

  const after = h.queryInput();
  ok(after !== null && after.value === "会议", "query survives late 12→24 item refresh");
  ok(document.activeElement === after, "focus stays on the input after late refresh");
  ok(
    after !== null && after.selectionStart === 1 && after.selectionEnd === 1,
    "caret position inside the word survives late refresh",
  );
  ok(h.runs.length === 0, "no command executed by the refresh itself");

  await teardown(h);
}

// ── 验收矩阵行 1：中文组词中——刷新不清词、焦点不丢、组词回车不执行命令 ──
{
  const dom = installDom();
  // 组词用例：查询词「会议」必须能命中一项（否则空列表上测的是空守卫而非组词路径）
  const h = await mountHarness(dom, [
    ...twelveCommandItems(),
    makeItem("sess-meeting", "会议纪要整理", "Sessions", { hint: "meeting" }),
  ]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    typeText(input, "会议");
    await h.rerender();
  });

  // IME 组词进行中（composition 未结束），迟到的补充列表到达
  await act(async () => {
    input.dispatchEvent(new dom.window.Event("compositionstart", { bubbles: true }));
    await h.rerender();
  });
  await h.setItems([
    ...twelveCommandItems(),
    makeItem("sess-meeting", "会议纪要整理", "Sessions", { hint: "meeting" }),
    ...sessionItems(12),
  ]);

  const after = h.queryInput();
  ok(after !== null && after.value === "会议", "composing text survives late refresh");
  ok(document.activeElement === after, "focus stays on input while composing");

  // 组词中的 Enter（isComposing=true）：不得执行命令、不得关闭面板
  await act(async () => {
    pressKey("Enter", { isComposing: true });
    await h.rerender();
  });
  ok(h.runs.length === 0, "Enter during IME composition does not execute a command");
  ok(h.closes() === 0, "Enter during IME composition does not close the palette");

  // 组词结束后（compositionend）回车正常执行高亮项
  await act(async () => {
    input.dispatchEvent(new dom.window.Event("compositionend", { bubbles: true }));
    await h.rerender();
    pressKey("Enter");
    await h.rerender();
  });
  ok(h.runs.join(",") === "sess-meeting", "composed Enter runs the matched item");
  ok(h.runs.length === 1, "Enter after composition ends executes exactly once");
  ok(h.closes() === 1, "palette closes after composed Enter");

  await teardown(h);
}

// ── 验收矩阵行 1：同长度换序（刷新前后 items 数量相同但顺序/内容重排）——候选跟随 ──
{
  const dom = installDom();
  const h = await mountHarness(dom, twelveCommandItems());
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    typeText(input, "Command 7");
    await h.rerender();
  });
  ok(activeElement()?.textContent === "Command 7", "highlight lands on the matched item");

  // 同长度换序：数量不变，但原高亮项移到末尾并插入同名重排项
  const reordered = twelveCommandItems().filter((it) => it.id !== "cmd-7");
  reordered.push(makeItem("cmd-7", "Command 7", "Commands", { compact: true }));
  await h.setItems(reordered);

  ok(activeElement()?.textContent === "Command 7", "highlight follows the same item after same-length reorder");
  ok(h.runs.length === 0, "no execution during reorder");

  await act(async () => {
    pressKey("Enter");
    await h.rerender();
  });
  ok(h.runs.join(",") === "cmd-7", "Enter after reorder runs the followed item");

  await teardown(h);
}

// ── 验收矩阵行 2：越界与末行——键盘移动时就近滚入视野（scrollIntoView 接线） ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(12)]);
  const scrollCalls: { target: HTMLElement | null; opts: ScrollIntoViewOptions | undefined }[] = [];
  Object.defineProperty(dom.window.HTMLElement.prototype, "scrollIntoView", {
    configurable: true,
    value: function (this: HTMLElement, opts?: ScrollIntoViewOptions) {
      scrollCalls.push({ target: this, opts });
    },
  });
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    // 输入查询词强制单列（jsdom 无布局，宫格 chips 全部同 offsetTop 退化成
    // 一行；单列模式每项一行，行列模型才有「末行」语义）。
    typeText(input, "Session");
    await h.rerender();
  });
  scrollCalls.length = 0;

  // 连续向下 11 次：到列表末行（第 12 项）后再按越界，钳制在末项
  await act(async () => {
    for (let i = 0; i < 11; i += 1) {
      pressKey("ArrowDown");
      await h.rerender();
    }
  });
  const last = scrollCalls[scrollCalls.length - 1];
  ok(scrollCalls.length > 0, "keyboard navigation triggers scroll follow-up");
  ok(last?.target?.getAttribute("data-palette-id") === "sess-11", "scrolled target is the highlighted last-row item");
  ok(last?.opts?.block === "nearest", "scroll uses nearest-edge behaviour");
  ok(activeElement()?.getAttribute("data-palette-id") === "sess-11", "highlight clamps at the list end (no wrap past end)");

  // 上移也保持跟随
  await act(async () => {
    pressKey("ArrowUp");
    await h.rerender();
  });
  ok(activeElement()?.getAttribute("data-palette-id") === "sess-10", "ArrowUp moves from the clamped end");

  await teardown(h);
}

// ── 验收矩阵行 2：执行标识等于看到的选项，仅一次；快速连按方向键和回车 ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(0)]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    // 输入查询词强制单列（jsdom 宫格全同行，down 会被钳在行内——见用例 4 注）。
    typeText(input, "Command");
    for (let i = 0; i < 3; i += 1) {
      pressKey("ArrowDown");
    }
    pressKey("Enter");
    await h.rerender();
  });
  ok(h.runs.join(",") === "cmd-3", "rapid arrows+Enter runs the visible highlighted item exactly once");
  ok(h.closes() === 1, "palette closes once after rapid enter");

  await teardown(h);
}

// ── 验收矩阵行 2：无结果与原项删除——空时不执行 ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(0)]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    typeText(input, "zzz-no-match");
    await h.rerender();
  });
  ok(document.querySelector(".palette__empty") !== null, "empty state renders for no-match query");
  ok(activeElement() === null, "no highlight when list is empty");

  await act(async () => {
    pressKey("Enter");
    await h.rerender();
  });
  ok(h.runs.length === 0, "Enter on empty result list does not execute");
  ok(h.closes() === 0, "Enter on empty result list does not close the palette");

  // 旧实现空结果 Enter 会关面板；原项删除场景独立重开
  await h.setOpen(true);
  const reopenedInput = h.queryInput();
  if (!reopenedInput) throw new Error("missing palette input after reopen");

  // 原项删除：宽词匹配多项，键盘走到第 4 项后删除该项 → 可见地重选第一项
  await act(async () => {
    reopenedInput?.focus();
    typeText(reopenedInput!, "Command");
    await h.rerender();
    ok(activeElement()?.getAttribute("data-palette-id") === "cmd-0", "wide query highlights the first match");
    pressKey("ArrowDown");
    await h.rerender();
    pressKey("ArrowDown");
    await h.rerender();
    pressKey("ArrowDown");
    await h.rerender();
  });
  ok(activeElement()?.getAttribute("data-palette-id") === "cmd-3", "highlight on the target item before removal");
  const removed = twelveCommandItems().filter((it) => it.id !== "cmd-3");
  await h.setItems(removed);
  ok(activeElement() !== null && activeElement()?.getAttribute("data-palette-id") !== "cmd-3", "removed item is no longer highlighted");
  ok(activeElement()?.getAttribute("data-palette-id") === "cmd-0", "visible re-selection lands on the first remaining match");
  ok(activeElement()?.getAttribute("aria-selected") === "true", "a visible re-selection exists after item removal");

  await act(async () => {
    pressKey("Enter");
    await h.rerender();
  });
  ok(h.runs.join(",") === "cmd-0", "Enter after removal runs the visible re-selected item");
  ok(!h.runs.includes("cmd-3"), "removed item is never executed");

  await teardown(h);
}

// ── 验收矩阵行 2：指针未动时不得抢走高亮（重排后 hover 高亮跟随同一 id） ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(12)]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    await h.rerender();
  });
  const target = document.querySelector<HTMLElement>('[data-palette-id="cmd-5"]');
  await act(async () => {
    // React 的 onMouseEnter 由委托的 mouseover 驱动，派发 mouseover 才会触发。
    target?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
    await h.rerender();
  });
  ok(activeElement()?.getAttribute("data-palette-id") === "cmd-5", "hover sets the highlight");

  // 迟到会话项插到前面（指针未动，鼠标仍停在原处）
  await h.setItems([...twelveCommandItems(), ...sessionItems(12)]);
  ok(activeElement()?.getAttribute("data-palette-id") === "cmd-5", "highlight stays on the hovered item after late refresh");

  await teardown(h);
}

// ── 验收矩阵行 3：Esc 关闭后立即重开，旧异步响应晚到——新一轮只初始化一次 ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(0)]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    typeText(input, "first-round");
    await h.rerender();
  });

  // Esc 关闭（App 层随后卸载；这里保留挂载仅翻转 open，验证 open 边沿语义）
  await act(async () => {
    pressKey("Escape");
    await h.rerender();
  });
  ok(h.closes() === 1, "Esc closes the palette");

  await h.setOpen(true);
  const reopened = h.queryInput();
  ok(reopened !== null && reopened.value === "", "reopen re-initializes the query once (empty input)");

  // 重开后立即输入新词，此时上一轮的迟到响应（items 12→24）到达
  await act(async () => {
    reopened?.focus();
    typeText(reopened!, "second-round");
    await h.rerender();
  });
  await h.setItems([...twelveCommandItems(), ...sessionItems(12)]);
  const after = h.queryInput();
  ok(after !== null && after.value === "second-round", "stale round's late response does not clear the new round's query");
  ok(document.activeElement === after, "stale round's late response does not steal focus");
  ok(h.runs.length === 0, "stale round's late response executes nothing");
  ok(h.closes() === 1, "stale round's late response does not close the new round");

  await teardown(h);
}

// ── 交付范围 3：空查询保留宫格；输入后切单列（长标题带 hint 上下文） ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(0)]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  ok(document.querySelector(".palette__grid") !== null, "empty query keeps the compact grid view");

  await act(async () => {
    input.focus();
    typeText(input, "Command 1");
    await h.rerender();
  });
  const grid = document.querySelector(".palette__grid");
  const rows = document.querySelectorAll<HTMLElement>(".palette__item");
  ok(grid === null, "non-empty query switches compact groups to the single-column list");
  ok(rows.length > 0, "single-column rows render after typing");
  ok(
    Array.from(rows).some((row) => row.textContent?.includes("Command 1")),
    "single-column rows keep a recognisable title context",
  );

  await teardown(h);
}

// ── 交付范围 3：宫格按行列移动（stub 3 列布局） ──
{
  const dom = installDom();
  const h = await mountHarness(dom, [...twelveCommandItems(), ...sessionItems(0)]);
  const input = h.input;
  if (!input) throw new Error("missing palette input");

  await act(async () => {
    input.focus();
    await h.rerender();
  });

  // stub 3 列布局：12 个 chip → 4 行 3 列
  const chips = Array.from(document.querySelectorAll<HTMLElement>(".palette__chip"));
  for (let i = 0; i < chips.length; i += 1) {
    Object.defineProperty(chips[i], "offsetTop", { configurable: true, value: Math.floor(i / 3) * 100 });
    Object.defineProperty(chips[i], "offsetLeft", { configurable: true, value: (i % 3) * 100 });
  }

  const activeId = () => activeElement()?.getAttribute("data-palette-id") ?? "";

  await act(async () => {
    pressKey("ArrowRight"); // 0 → 行内右移 1
    await h.rerender();
  });
  ok(activeId() === "cmd-1", "grid ArrowRight moves within the row");

  await act(async () => {
    pressKey("ArrowDown"); // 1 → 下一行同列 = 4
    await h.rerender();
  });
  ok(activeId() === "cmd-4", "grid ArrowDown moves down the same column");

  await act(async () => {
    pressKey("ArrowLeft"); // 4 → 3
    await h.rerender();
  });
  ok(activeId() === "cmd-3", "grid ArrowLeft moves within the row");

  await act(async () => {
    pressKey("ArrowUp"); // 3 → 0
    await h.rerender();
  });
  ok(activeId() === "cmd-0", "grid ArrowUp moves up the same column");

  // 行末右移折到下一行首
  await act(async () => {
    pressKey("ArrowDown"); // 0 → 3（行首）
    pressKey("ArrowRight"); // 3 → 4
    pressKey("ArrowRight"); // 4 → 5（行末）
    pressKey("ArrowRight"); // 5 → 下一行首 6
    await h.rerender();
  });
  ok(activeId() === "cmd-6", "grid ArrowRight at row end wraps to next row start");

  await teardown(h);
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
