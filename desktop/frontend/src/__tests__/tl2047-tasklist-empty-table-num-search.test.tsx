// Run: node scripts/tsx-test.mjs src/__tests__/tl2047-tasklist-empty-table-num-search.test.tsx
// tl2047 验收 harness —— 任务面板两改动（行为面，tl1746 jsdom 同款）：
//  ① A 改动「0 命中显示空表格」：筛选无命中仍渲染完整表头（含目标版本、详情）+ 空表体，
//     且不再出现「没有命中的任务。」文字说明行（破坏即红：旧实现无表头且
//     有文字行，两组断言在旧代码上必红）。
//  ② A 零回归：有命中时表格行渲染与现状一致（行数/行 testid）。
//  ③ B 改动「搜索支持编号」前端面：搜索框把纯数字词原样透传 queryFilters.
//     search（Go 侧 buildTasklistWhere 负责编号匹配，Go 测试见
//     TestQueryTasksSearchByNum）；placeholder 三语言键换新文案且删空态键
//     （键同步破坏即红：旧 placeholder 文案/残留 empty 键必红）。
//
// ⚠ harness 约束（tl1462/tl1746 同款）：jsdom 必须在 import react-dom 之前
// 装好；react/react-dom/组件一律动态 import。

import { JSDOM } from "jsdom";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import { en } from "../locales/en";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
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

const dom = installDom();
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const TasklistPanelModule = await import("../components/TasklistPanel");
const { TasklistPanel } = TasklistPanelModule;
type TasklistPanelBindings = import("../components/TasklistPanel").TasklistPanelBindings;
type TasklistQueryFilters = import("../lib/bridge").TasklistQueryFilters;
type TasklistQueryResult = import("../lib/bridge").TasklistQueryResult;
type TasklistOverview = import("../lib/bridge").TasklistOverview;
type SettingsView = import("../lib/settingsViewTypes").SettingsView;
const { LocaleProvider } = await import("../lib/i18n");

const FIXTURE_OVERVIEW: TasklistOverview = {
  path: "D:/fixture/tasklist.db",
  total: 2, pending: 2, done: 0, cancelled: 0,
  byStatus: [{ key: "pending", count: 2 }],
  byDomain: [],
  byPriority: [{ key: "P2", count: 2 }],
  openByDomain: [],
  openByPriority: [{ key: "P2", count: 2 }],
  generatedAt: "2026-12-05T08:00:00+08:00",
  cached: false,
};

const FIXTURE_ROWS: TasklistQueryResult["rows"] = [
  { num: 1860, title: "旧标题含 1860 的任务", status: "pending", priority: "P2", domain: "UI与交互", createdAt: "2026-12-01", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
  { num: 1842, title: "另一条任务", status: "in_progress", priority: "P2", domain: "记忆", createdAt: "2026-11-30", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
];

/** queryTasks 注入桩：可指定回包行集，并捕获每次调用的 filters（编号搜索
 * 透传断言的读数口）。 */
function captureBindings(rows: TasklistQueryResult["rows"], calls: TasklistQueryFilters[]): TasklistPanelBindings {
  return {
    getOverview: () => Promise.resolve({ ...FIXTURE_OVERVIEW }),
    queryTasks: (_path: string, filters: TasklistQueryFilters) => {
      calls.push({ ...filters });
      return Promise.resolve({
        path: "D:/fixture/tasklist.db", total: rows.length, limited: false, elapsedMs: 1,
        rows: rows.map((r) => ({ ...r })),
      });
    },
    // fixture 只喂面板读的单字段；整体形状 as SettingsView（harness 缝，
    // 不登记 tsc 基线——tl1746 同语义走基线是历史欠账，本件不新增）。
    settings: () => Promise.resolve({ tasklistDbPath: "" } as SettingsView),
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    // tl2159 批1：详情弹窗/写通道注入缝（既有用例不触达，给可用桩保形状齐）。
    getTaskDetail: () => Promise.reject(new Error("not wired in this fixture")),
    saveTask: () => Promise.reject(new Error("not wired in this fixture")),
    addTask: () => Promise.resolve({ ok: true, error: "", output: "", num: 0 }),
    probeWrite: () => Promise.resolve({ available: true, reason: "", python: "python", scriptPath: "tl.py" }),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }), // tl2420：旧库形态降级
  };
}

async function renderPanel(root: ReturnType<typeof createRoot>, bindings: TasklistPanelBindings) {
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel open onClose={() => {}} bindings={bindings} />
      </LocaleProvider>,
    );
    await flush();
    await flush();
  });
}

async function switchToListTab() {
  await act(async () => {
    (document.querySelector("[data-testid='tl-tab-list']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
}

async function typeSearch(query: string) {
  const input = document.querySelector<HTMLInputElement>("[data-testid='tl-search']");
  if (!input) throw new Error("missing tl-search input");
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
    if (!setter) throw new Error("missing value setter");
    setter.call(input, query);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    await flush();
    await flush();
  });
}

console.log("\ntl2047 tasklist panel: 0-hit empty table + num search passthrough + locale keys");

// tl2159 增加详情，tl2420 在详情前增加目标版本。空表和有命中时列名与顺序一致。
const columns = ["num", "status", "priority", "domain", "title", "created", "done", "target", "detail"] as const;
const expectedHeaders = columns.map((column) => en[`tasklist.list.col.${column}` as const]);
function headerLabels(table: Element | null) {
  return Array.from(table?.querySelectorAll("thead th") ?? [], (th) => {
    const copy = th.cloneNode(true) as HTMLElement;
    copy.querySelector(".tlpanel__sort-arrow[aria-hidden='true']")?.remove();
    return copy.textContent?.trim() ?? "";
  });
}
function completeHeader(labels: string[]) {
  return labels.length === columns.length && expectedHeaders.every((label, i) => !!label && labels[i] === label);
}

// ── ① A 改动：0 命中 → 完整表头 + 空表体，无文字说明行 ──────────────
{
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const calls: TasklistQueryFilters[] = [];
  await renderPanel(root, captureBindings([], calls));
  await switchToListTab();

  // 破坏即红（旧实现）：0 命中时无 tl-table → 断言必红。
  const table = document.querySelector("[data-testid='tl-table']");
  ok(Boolean(table), "0-hit: table block still renders (full header + empty body)");

  const labels = headerLabels(table);
  ok(completeHeader(labels), `0-hit: all nine headers in order (got ${labels.join(" | ")})`);
  const target = columns.indexOf("target");
  const detail = columns.indexOf("detail");
  ok(!completeHeader(labels.filter((_, i) => i !== target)), "reject a missing target column");
  const changed = labels.slice();
  changed[detail] = labels[target];
  ok(!completeHeader(changed), "reject a duplicate target in place of detail");
  [changed[target], changed[detail]] = [labels[detail], labels[target]];
  ok(!completeHeader(changed), "reject swapped target and detail columns");

  const trs = table?.querySelectorAll("tbody tr") ?? [];
  ok(trs.length === 0, `0-hit: body is empty (got ${trs.length} rows)`);

  // 破坏即红（旧实现）：文字说明行渲染 → 两条必红。
  ok(!document.querySelector("[data-testid='tl-empty']"), "0-hit: tl-empty hint line is gone");
  const bodyText = document.querySelector(".res-panel__body")?.textContent ?? "";
  ok(!bodyText.includes("没有命中的任务") && !bodyText.includes("No matching tasks"),
    "0-hit: no empty-state copy anywhere in the panel body");

  // ③ B 改动前端面：placeholder 换新文案 + 纯数字词原样透传。
  const search = document.querySelector<HTMLInputElement>("[data-testid='tl-search']");
  // tl2159：搜索口径扩 title+body → placeholder 三语换新（body 可见化）。
  ok(search?.placeholder === en["tasklist.list.search"] && en["tasklist.list.search"] === "Search ID/title/body…",
    "search input placeholder = new ID/title/body copy (en fallback)");
  await typeSearch("1860");
  const last = calls[calls.length - 1];
  ok(last?.search === "1860", `digit query passes through to queryTasks.search (got ${last?.search})`);

  await act(async () => { root.unmount(); });
  await flush();
}

// ── ② A 零回归：有命中时行渲染与现状一致 ────────────────────────────
{
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const calls: TasklistQueryFilters[] = [];
  await renderPanel(root, captureBindings(FIXTURE_ROWS, calls));
  await switchToListTab();
  const table = document.querySelector("[data-testid='tl-table']");
  ok(completeHeader(headerLabels(table)), "hits: same nine headers as the empty table");
  const trs = table?.querySelectorAll("tbody tr") ?? [];
  ok(trs.length === 2, `hits: rows render as before (got ${trs.length})`);
  ok(Array.from(trs).every((row) => row.querySelectorAll("td").length === columns.length),
    "hits: each result has a cell for every column");
  ok(Boolean(document.querySelector("[data-testid='tl-row-1860']")), "hits: per-row testid intact (tl-row-<num>)");
  const rowText = table?.querySelector("tbody")?.textContent ?? "";
  ok(rowText.includes("旧标题含 1860 的任务"), "hits: title column renders the fixture title");
  await act(async () => { root.unmount(); });
  await flush();
}

// ── ④ 三语言键同步：placeholder 换新 + 空态键三语全删（残留即红）─────
{
  ok(zh["tasklist.list.search"] === "搜索编号/标题/正文…", "zh placeholder updated");
  ok(zhTW["tasklist.list.search"] === "搜尋編號/標題/正文…", "zh-TW placeholder updated");
  ok(en["tasklist.list.search"] === "Search ID/title/body…", "en placeholder updated");
  const emptyLike = (d: Record<string, string>) => Object.keys(d).filter((k) => k.startsWith("tasklist.list."));
  for (const [name, dict] of [["zh", zh], ["zh-TW", zhTW], ["en", en]] as const) {
    ok(!emptyLike(dict).includes("tasklist.list.empty"), `${name}: tasklist.list.empty key removed`);
  }
  const zhKeys = emptyLike(zh).sort();
  const twKeys = emptyLike(zhTW).sort();
  const enKeys = emptyLike(en).sort();
  ok(JSON.stringify(zhKeys) === JSON.stringify(twKeys) && JSON.stringify(zhKeys) === JSON.stringify(enKeys),
    "tasklist.list.* key sets stay in parity across the three locales");
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
