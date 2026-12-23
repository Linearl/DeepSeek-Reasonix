// Run: tsx src/__tests__/tl2436-statusbar-default-preset.test.tsx
//
// tl2436 验收③：底栏默认组合精简，已有定制原样保留。
//   - DEFAULT_STATUS_BAR_ITEMS 收为精简组合（上下文+费用等常看数据），
//     全集 STATUS_BAR_ITEM_IDS（18 项）仍是设置面板池与 normalize 白名单。
//   - 反例（破坏即红）：旧全量列表/乱序自定义子集被 normalize 重置为新默认
//     ——「无法区分默认和定制时优先保留原值」被打破即红。
//   - 设置面板隐藏池必须仍是全集口径：精简默认下其余 12 项（含
//     mcp / session_requests / session_elapsed 次要计数）都能加回。
//     若池跟着 DEFAULT 缩水成 6 项，砍掉的项永远无法在面板恢复——红。

import { JSDOM } from "jsdom";
import { useState } from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { StatusBarItemsEditor } from "../components/StatusBarItemsEditor";
import { LocaleProvider } from "../lib/i18n";
import {
  DEFAULT_STATUS_BAR_ITEMS,
  STATUS_BAR_ITEM_IDS,
  normalizeStatusBarItems,
  type StatusBarItemId,
} from "../lib/statusBarItems";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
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
  if (JSON.stringify(actual) === JSON.stringify(expected)) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

function flush() {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

// ---------- 纯函数层 ----------

console.log("\ntl2436 底栏默认精简 + 定制保留（normalize / DEFAULT / 全集池）");

// ① 新默认 = 精简组合（硬编码期望值，破坏即红）。
eq(
  [...DEFAULT_STATUS_BAR_ITEMS],
  ["workspace", "session_tokens", "turn_cost", "context", "compact", "cost"],
  "默认组合=精简 6 项（工作区/会话tokens/本轮费用/上下文/压缩/会话费用）",
);
eq(STATUS_BAR_ITEM_IDS.length, 18, "全集仍为 18 项（面板池与白名单不缩水）");
ok(
  STATUS_BAR_ITEM_IDS.every((id) => typeof id === "string") && new Set(STATUS_BAR_ITEM_IDS).size === STATUS_BAR_ITEM_IDS.length,
  "全集无重复项",
);

// ② 反例钉：旧全量定制列表原样保留，不被重置为新默认。
const legacyFull = [...STATUS_BAR_ITEM_IDS];
eq(
  normalizeStatusBarItems(legacyFull),
  legacyFull,
  "反例：旧全量 18 项定制原样保留（不重置为新默认）",
);

// ③ 反例钉：自定义顺序与显隐逐项保留（验收矩阵③「旧偏好逐项一致」）。
const custom = ["cost", "compact", "cache", "balance", "plan"];
eq(
  normalizeStatusBarItems(custom),
  custom,
  "反例：自定义顺序/子集逐项保留",
);
eq(
  normalizeStatusBarItems(["turn_tps", "workspace", "turn_tps"]),
  ["turn_tps", "workspace"],
  "重复项去重但首个位置保留",
);

// ④ 未定制回落新默认（model 旧 ID 兼容链保持）。
eq(normalizeStatusBarItems(undefined), DEFAULT_STATUS_BAR_ITEMS, "未设置回落新精简默认");
eq(normalizeStatusBarItems(null), DEFAULT_STATUS_BAR_ITEMS, "null 回落新精简默认");
eq(normalizeStatusBarItems([]), DEFAULT_STATUS_BAR_ITEMS, "空列表回落新精简默认");
eq(normalizeStatusBarItems(["model"]), ["workspace"], "旧 model 单项仍映射 workspace（不回落全量）");
eq(
  normalizeStatusBarItems(["git_branch", "cache"]),
  ["workspace", "cache"],
  "git_branch 仍映射 workspace 并保留位置",
);

// ---------- 组件层：设置面板池不缩水 ----------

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
globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
globalThis.HTMLInputElement = dom.window.HTMLInputElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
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

let latestItems: StatusBarItemId[] = [];

function Harness() {
  const [items, setItems] = useState<StatusBarItemId[]>([...DEFAULT_STATUS_BAR_ITEMS]);
  latestItems = items;
  return (
    <LocaleProvider>
      <StatusBarItemsEditor
        items={items}
        busy={false}
        onChange={setItems}
        itemLabel={(id) => id}
      />
    </LocaleProvider>
  );
}

const rootElement = document.getElementById("root");
if (!rootElement) throw new Error("missing root");
const root = createRoot(rootElement);

console.log("\ntl2436 设置面板：精简默认下隐藏池=全集-可见（12 项可加回）");

await act(async () => {
  root.render(<Harness />);
  await flush();
});

const expand = document.querySelector<HTMLButtonElement>('button[aria-label="Expand status bar items"]');
ok(expand instanceof HTMLButtonElement, "折叠态暴露可访问展开按钮");

await act(async () => {
  expand?.click();
  await flush();
});

// en 字典："{visible}/{total} shown" / "Shown · {count}" / "Hidden · {count}"
ok(
  document.body.textContent?.includes(`${DEFAULT_STATUS_BAR_ITEMS.length}/${STATUS_BAR_ITEM_IDS.length} shown`) === true,
  `摘要行显示 ${DEFAULT_STATUS_BAR_ITEMS.length}/${STATUS_BAR_ITEM_IDS.length}（可见/全集，不是 6/6）`,
);
ok(
  document.body.textContent?.includes(`Hidden · ${STATUS_BAR_ITEM_IDS.length - DEFAULT_STATUS_BAR_ITEMS.length}`) === true,
  "隐藏池初始 12 项（全集-默认可见）",
);

// 次要计数（mcp / session_requests / session_elapsed）在隐藏池里，可勾选加回。
for (const id of ["mcp", "session_requests", "session_elapsed"] as StatusBarItemId[]) {
  ok(
    document.querySelector(`[data-statusbar-drop-zone="hidden"] [data-statusbar-setting-item="${id}"]`) != null,
    `隐藏池含 ${id}（次要计数可按需加回）`,
  );
}

// 勾选隐藏项 → 追加到当前列表尾部，既有顺序不被重排（定制优先）。
const mcpToggle = document.querySelector<HTMLInputElement>(
  '[data-statusbar-drop-zone="hidden"] [data-statusbar-setting-item="mcp"] input[type="checkbox"]',
);
await act(async () => {
  mcpToggle?.click();
  await flush();
});
eq(
  latestItems,
  [...DEFAULT_STATUS_BAR_ITEMS, "mcp"],
  "加回 mcp：追加尾部，原默认顺序不重排",
);

// 恢复默认 = 新精简组合。
const restore = Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find(
  (node) => node.textContent === "Restore default",
);
await act(async () => {
  restore?.click();
  await flush();
});
eq(latestItems, [...DEFAULT_STATUS_BAR_ITEMS], "恢复默认回到精简 6 项组合");

await act(async () => {
  root.unmount();
});
dom.window.close();

process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exitCode = 1;
