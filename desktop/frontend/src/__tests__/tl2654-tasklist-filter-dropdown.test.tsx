// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs --import ./scripts/svg-stub-register.mjs src/__tests__/tl2654-tasklist-filter-dropdown.test.tsx
// tl2654 验收 harness —— 任务面板筛选行下拉位置失控修复：
// 用户 20270101 20:48 实测：原生 <select> 弹层由 Chromium 按可视空间判定，
// 面板容器在滚动约束内被判定**向上**展开，越出窗口上沿被裁切 + 强加滚动条
// （「已完成」以下选项要点开再滚才能选）。
//
// 修复形态：四筛选控件换 SettingsSelect（AnchoredPopover 门控弹层），
// placement="bottom" 固定向下 + 视口内钳制；菜单 max-height 320px 容纳状态
// 9 项免滚动。破坏即红钉面：
//  ① 几何钉（placement="bottom"）：
//     - 原缺陷形态（锚点贴近窗口上沿、菜单高于上方空间）：菜单顶 = 锚点底 +
//       offset，整体在锚点下方，不越窗口上下沿（原生 select/auto/flip 的
//       向上形态在此几何里不满足「菜单顶 ≥ 锚点底」，即红）；
//     - 下方空间不足：钳制在视口内（底 = vh - EDGE_GAP），绝不翻转向上
//       （flip 同几何给 68px = 整体翻到锚点上方，红），也绝不越界。
//  ② SettingsSelect 集成钉（placement="bottom" + 9 选项）：触发器
//     aria-haspopup/aria-expanded、9 个 option 全量在 DOM（无滚动裁切的
//     DOM 前提）、键盘 ArrowDown+Enter 可选值且焦点回触发器（等价可达）。
//  ③ TasklistPanel 集成钉：四筛选 testid 落在 BUTTON 触发器上（回退原生
//     select 即 tagName 断言红），状态菜单 9 项全渲染，选中即入查询；
//     静态钉 SettingsSelect.css 菜单 max-height ≥ 296px（9 项免滚动）。
//
// ⚠ harness 约束（tl1746/tl1907 同款）：jsdom 必须在 import react-dom 之前装好；
// react/react-dom/组件一律动态 import。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { useRef } from "react";
import type { ReactElement } from "react";
import type { TasklistQueryFilters, TasklistOverview, TasklistQueryResult } from "../lib/bridge";
import type { SettingsView } from "../lib/settingsViewTypes";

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

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    ok(true, label);
  } else {
    ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.HTMLInputElement = dom.window.HTMLInputElement;
globalThis.HTMLSelectElement = dom.window.HTMLSelectElement;
globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
globalThis.Event = dom.window.Event;
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
window.matchMedia = (() => ({
  matches: true,
  media: "(prefers-reduced-motion: reduce)",
  onchange: null,
  addEventListener() {},
  removeEventListener() {},
  addListener() {},
  removeListener() {},
  dispatchEvent: () => false,
})) as never;
// jsdom 不提供 scrollIntoView（键盘导航滚动用），settings-select.test.tsx 同款。
dom.window.HTMLElement.prototype.scrollIntoView = function scrollIntoView() {};

Object.defineProperty(window, "innerWidth", { configurable: true, value: 800 });
Object.defineProperty(window, "innerHeight", { configurable: true, value: 600 });

// 可变几何：各用例重摆锚点/菜单（settings-select-flip.test.tsx 同款做法）。
let anchorRect: DOMRect;
let menuRect: DOMRect;
const originalGetBoundingClientRect = dom.window.HTMLElement.prototype.getBoundingClientRect;
dom.window.HTMLElement.prototype.getBoundingClientRect = function getBoundingClientRect() {
  if (this instanceof dom.window.HTMLElement && this.dataset.testid === "anchor") return anchorRect;
  if (this instanceof dom.window.HTMLElement && this.classList.contains("settings-select")) return anchorRect;
  if (this instanceof dom.window.HTMLElement && this.dataset.anchoredPopover === "active") return menuRect;
  return originalGetBoundingClientRect.call(this);
};

function rect({ left, top, right, bottom, width, height }: { left: number; top: number; right: number; bottom: number; width: number; height: number }): DOMRect {
  return { left, top, right, bottom, width, height, x: left, y: top, toJSON: () => ({}) } as DOMRect;
}

async function nextFrame() {
  const { act } = await import("react");
  await act(async () => {
    await new Promise((resolve) => requestAnimationFrame(() => resolve(undefined)));
  });
}

function activePopover(): HTMLElement {
  const node = document.querySelector<HTMLElement>("[data-anchored-popover='active']");
  if (!node) throw new Error("popover did not render");
  return node;
}

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { AnchoredPopover } = await import("../components/AnchoredPopover");
const { SettingsSelect } = await import("../components/SettingsSelect");

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");
let root = createRoot(rootEl);

async function mount(node: ReactElement) {
  await act(async () => root.render(node));
  await nextFrame();
}

async function reset() {
  await act(async () => root.unmount());
  root = createRoot(rootEl);
}

console.log("\ntl2654 tasklist filter dropdown: bottom placement + no upward clipping");

// ── ① 几何钉：placement="bottom" 固定向下 + 视口内钳制 ────────────────
{
  function Harness() {
    const anchorRef = useRef<HTMLButtonElement>(null);
    return (
      <>
        <button ref={anchorRef} data-testid="anchor">Anchor</button>
        <AnchoredPopover open anchorRef={anchorRef} onClose={() => {}} className="test-popover" placement="bottom" offset={4}>
          <div>Menu</div>
        </AnchoredPopover>
      </>
    );
  }

  // 原缺陷形态：锚点贴近窗口上沿（筛选行在面板顶部），菜单 296px（9 项）
  // 远高于上方 20px 空间——原生 select 在此被判定向上展开并被窗口上沿裁切。
  anchorRect = rect({ left: 60, top: 20, right: 260, bottom: 48, width: 200, height: 28 });
  menuRect = rect({ left: 0, top: 0, right: 240, bottom: 296, width: 240, height: 296 });
  await mount(<Harness />);
  const popover = activePopover();
  const top = parseFloat(popover.style.top);
  const left = parseFloat(popover.style.left);
  eq(top, 52, "bug geometry: menu top = anchor.bottom + offset (opens below the anchor)");
  ok(top >= 48, "bug geometry: menu top is not above the anchor bottom (upward form is red)");
  ok(top >= 8, "bug geometry: menu top stays below the viewport top edge (no clipping)");
  ok(top + 296 <= 600 - 8, "bug geometry: menu bottom stays above the viewport bottom edge");
  ok(left >= 8, "bug geometry: menu left stays inside the viewport");

  // 下方空间不足（矮窗口）：钳制在视口内（底 = vh - 8），绝不翻转向上。
  // 对照：placement="flip" 同几何给 top = 368 - 296 - 4 = 68 —— 整体翻到锚点
  // 上方（向上展开形态）。bottom 语义不允许这个形态。
  anchorRect = rect({ left: 60, top: 368, right: 260, bottom: 400, width: 200, height: 32 });
  menuRect = rect({ left: 0, top: 0, right: 240, bottom: 296, width: 240, height: 296 });
  await act(async () => window.dispatchEvent(new Event("scroll", { bubbles: true })));
  await nextFrame();
  eq(popover.style.top, "296px", "short window: menu is clamped inside the viewport, never flips above");
  ok(parseFloat(popover.style.top) + 296 === 600 - 8, "short window: menu bottom pins exactly at the viewport bottom edge minus gap");
  ok(parseFloat(popover.style.top) + 296 > 368, "short window: menu is not wholly above the anchor (upward form is red)");
  ok(parseFloat(popover.style.top) >= 8, "short window: menu top never crosses the viewport top edge");

  await reset();
}

// ── ② SettingsSelect 集成钉：placement="bottom" + 9 选项 + 键盘可达 ──
{
  const picked: string[] = [];
  anchorRect = rect({ left: 60, top: 20, right: 260, bottom: 48, width: 200, height: 28 });
  menuRect = rect({ left: 0, top: 0, right: 240, bottom: 296, width: 240, height: 296 });
  const options = [
    { value: "", label: "All" },
    ...["pending", "in_progress", "partial", "watching", "blocked", "done", "verified", "cancelled"]
      .map((key) => ({ value: key, label: key })),
  ];
  await mount(
    <SettingsSelect
      data-testid="filter"
      aria-label="Status"
      placement="bottom"
      value=""
      onValueChange={(v) => picked.push(v)}
      options={options}
    />,
  );
  const trigger = document.querySelector<HTMLButtonElement>("[data-testid='filter']");
  if (!trigger) throw new Error("settings select trigger did not render");
  ok(trigger.tagName === "BUTTON", "trigger is a real button (keyboard focusable, form semantics preserved)");
  eq(trigger.getAttribute("aria-haspopup"), "listbox", "trigger declares listbox popup semantics");

  await act(async () => { trigger.click(); });
  await nextFrame();
  const listbox = document.querySelector<HTMLElement>("[role='listbox']");
  const optionNodes = Array.from(document.querySelectorAll<HTMLElement>("[role='option']"));
  eq(trigger.getAttribute("aria-expanded"), "true", "trigger aria-expanded=true while the menu is open");
  ok(!!listbox, "listbox renders in the DOM (portaled, viewport-clamped — not a browser-drawn popup)");
  eq(optionNodes.length, 9, "all 9 options render (all + 8 statuses) — no scrolled-away items");

  // 键盘等价可达：开菜单后 listbox 持焦点，ArrowDown + Enter 选中下一项。
  eq(document.activeElement?.getAttribute("role"), "listbox", "listbox takes focus on open (keyboard nav ready)");
  const keyboard = new dom.window.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true });
  await act(async () => { listbox?.dispatchEvent(keyboard); await flush(); });
  await act(async () => {
    listbox?.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    await flush();
  });
  eq(picked[picked.length - 1], "pending", "ArrowDown + Enter picks the next option (keyboard parity with native select)");
  eq(document.querySelector("[data-testid='filter']")?.getAttribute("aria-expanded"), "false", "menu closes after picking");
  await nextFrame();

  await reset();
}

// ── ③ TasklistPanel 集成钉：四筛选控件 = BUTTON 触发器 + 9 项菜单 ─────
{
  const calls: { path: string; filters: TasklistQueryFilters }[] = [];
  const overview: TasklistOverview = {
    path: "D:/global/tasklist.db",
    total: 3, pending: 2, done: 1, cancelled: 0,
    byStatus: [{ key: "pending", count: 1 }, { key: "in_progress", count: 1 }, { key: "done", count: 1 }],
    byDomain: [{ key: "UI与交互", count: 2 }, { key: "记忆", count: 1 }],
    byPriority: [{ key: "P1", count: 1 }, { key: "P2", count: 2 }],
    openByDomain: [{ key: "UI与交互", count: 1 }],
    openByPriority: [{ key: "P1", count: 1 }],
    generatedAt: "2027-01-01T00:00:00+08:00",
    cached: false,
  };
  const bindings = {
    getOverview: () => Promise.resolve(overview),
    queryTasks: (_path: string, filters: TasklistQueryFilters) => {
      calls.push({ path: _path, filters: { ...filters } });
      const result: TasklistQueryResult = {
        path: _path || "D:/global/tasklist.db",
        total: 1, limited: false, elapsedMs: 1,
        rows: [{
          num: 2654, title: "筛选下拉", status: "pending", priority: "P2", domain: "UI与交互",
          createdAt: "2027-01-01", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "",
        }],
      };
      return Promise.resolve(result);
    },
    settings: () => Promise.resolve({ tasklistDbPath: "" } as SettingsView),
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: () => Promise.reject(new Error("not wired")),
    saveTask: () => Promise.reject(new Error("not wired")),
    addTask: () => Promise.resolve({ ok: true, error: "", output: "", num: 0 }),
    probeWrite: () => Promise.resolve({ available: true, reason: "", python: "python", scriptPath: "tl.py" }),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }),
  };

  const { LocaleProvider } = await import("../lib/i18n");
  const { TasklistPanel } = await import("../components/TasklistPanel");
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel open onClose={() => {}} bindings={bindings} />
      </LocaleProvider>,
    );
    await flush();
    await flush();
  });
  const listBtn = document.querySelector<HTMLButtonElement>("[data-testid='tl-tab-list']");
  if (!listBtn) throw new Error("missing tl-tab-list");
  await act(async () => { listBtn.click(); await flush(); await flush(); });

  // 破坏即红主钉：四筛选控件必须落在 BUTTON 触发器上；回退原生 <select>
  // （弹层由浏览器绘制、方向失控的形态）在此断言即红。
  const FILTER_IDS = ["tl-status-filter", "tl-priority-filter", "tl-domain-filter", "tl-target-filter"];
  ok(
    FILTER_IDS.every((id) => {
      const trigger = document.querySelector<HTMLElement>(`[data-testid='${id}']`);
      if (!trigger || trigger.tagName !== "BUTTON") return false;
      if (trigger.getAttribute("aria-haspopup") !== "listbox") return false;
      return document.querySelector(`select[data-testid='${id}']`) === null;
    }),
    "all 4 filter controls are custom dropdown triggers (BUTTON + listbox), no native select regression",
  );

  const statusTrigger = document.querySelector<HTMLButtonElement>("[data-testid='tl-status-filter']");
  if (!statusTrigger) throw new Error("missing tl-status-filter");
  await act(async () => { statusTrigger.click(); await flush(); });
  const optionNodes = Array.from(document.querySelectorAll<HTMLElement>(".settings-select-menu__option"));
  const values = optionNodes.map((o) => o.dataset.value ?? "");
  eq(values.length, 9, "status menu renders all 9 options in the DOM (nothing scrolled away)");
  eq(
    values.join(","),
    ",pending,in_progress,partial,watching,blocked,done,verified,cancelled",
    "status menu holds all + 8 statuses in order",
  );

  // 选中即入查询：点「进行中」→ queryTasks filters.status 更新，触发器回显。
  const target = optionNodes.find((o) => o.dataset.value === "in_progress");
  if (!target) throw new Error("missing in_progress option");
  await act(async () => { target.click(); await flush(); await flush(); });
  const lastCall = calls[calls.length - 1];
  eq(lastCall?.filters.status, "in_progress", "picking a status feeds queryTasks filters (filter behavior unchanged)");
  ok(
    document.querySelector("[data-testid='tl-status-filter']")?.getAttribute("aria-expanded") === "false",
    "menu closes after picking",
  );
  await act(async () => { root.unmount(); });
  await flush();
}

// ── ④ 静态钉：菜单 max-height 足容 9 项免滚动 ─────────────────────────
{
  // 9 × 32px option + 8px list padding = 296px；jsdom 不算布局，只能钉 CSS 事实。
  const here = fileURLToPath(new URL(".", import.meta.url));
  const css = readFileSync(`${here}../components/SettingsSelect.css`, "utf8");
  const match = css.match(/max-height:\s*min\((\d+(?:\.\d+)?)px/);
  const maxPx = match ? parseFloat(match[1]) : 0;
  ok(maxPx >= 296, `settings-select-menu max-height holds 9 options without a scrollbar (got ${maxPx}px, need >= 296px)`);
}

dom.window.close();

console.log(`\ntl2654: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
