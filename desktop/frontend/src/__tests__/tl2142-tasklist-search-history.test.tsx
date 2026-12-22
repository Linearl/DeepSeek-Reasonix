// Run: node scripts/tsx-test.mjs src/__tests__/tl2142-tasklist-search-history.test.tsx
//
// tl2142 验收 harness —— 任务面板搜索历史（行为面，tl2047 jsdom 同款）：
//  ① 默认零改动：未聚焦不下拉；聚焦且无词才显示本域（search:history:tasklist）
//    历史；输入即隐藏、清空查询词复现、blur/Escape/选中后收起；
//  ② 分域隔离（DOM 级破坏即红）：共用域（search:history，项目栏/设置的词）
//    预置条目不出现在任务面板下拉；任务面板交互只写 tasklist 键，共用键零变化；
//  ③ 选中回填并过滤（queryTasks.search 收到所选词）、Enter 提交当前词入史、
//    单删/清空即时生效且写穿存储；重挂载（重启路径）读回。
//
// ⚠ harness 约束（tl1462/tl1746/tl2047 同款）：jsdom 必须在 import react-dom
// 之前装好；react/react-dom/组件一律动态 import。

import { JSDOM } from "jsdom";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const same = actual === expected || JSON.stringify(actual) === JSON.stringify(expected);
  if (same) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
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
  globalThis.localStorage = dom.window.localStorage;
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
const { SEARCH_HISTORY_STORAGE_KEY, SEARCH_HISTORY_TASKLIST_STORAGE_KEY } = await import("../lib/searchHistory");

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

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
  { num: 2115, title: "含 2115 的任务", status: "pending", priority: "P2", domain: "UI与交互", createdAt: "2026-12-01", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
  { num: 2047, title: "另一条任务", status: "in_progress", priority: "P2", domain: "UI与交互", createdAt: "2026-11-30", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
];

function captureBindings(calls: TasklistQueryFilters[]): TasklistPanelBindings {
  return {
    getOverview: () => Promise.resolve({ ...FIXTURE_OVERVIEW }),
    queryTasks: (_path: string, filters: TasklistQueryFilters) => {
      calls.push({ ...filters });
      return Promise.resolve({
        path: "D:/fixture/tasklist.db", total: FIXTURE_ROWS.length, limited: false, elapsedMs: 1,
        rows: FIXTURE_ROWS.map((r) => ({ ...r })),
      });
    },
    // fixture 只喂面板读的单字段；整体形状 as SettingsView（tl2047 同款 harness 缝）。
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

function searchInput(): HTMLInputElement {
  const input = document.querySelector<HTMLInputElement>("[data-testid='tl-search']");
  if (!input) throw new Error("missing tl-search input");
  return input;
}
function dropdown(): Element | null {
  return document.querySelector(".tlpanel__search-anchor .search-history");
}
function historyRows(): string[] {
  return Array.from(document.querySelectorAll<HTMLElement>(".search-history__term-text")).map((el) => el.textContent ?? "");
}
async function focusInput() {
  await act(async () => { searchInput().focus(); await flush(); });
}
function typeQuery(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  if (!setter) throw new Error("missing value setter");
  setter.call(input, value);
  input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}
async function withQuery(value: string) {
  await act(async () => { typeQuery(searchInput(), value); await flush(); await flush(); });
}
function storedTasklist(): unknown {
  return JSON.parse(dom.window.localStorage.getItem(SEARCH_HISTORY_TASKLIST_STORAGE_KEY) ?? "null");
}
function storedShared(): unknown {
  return JSON.parse(dom.window.localStorage.getItem(SEARCH_HISTORY_STORAGE_KEY) ?? "null");
}

console.log("\ntl2142 tasklist ①② default view untouched; focus shows ONLY the tasklist domain");

dom.window.localStorage.clear();
// 双域预置：本域两条 + 共用域两条（项目栏/设置的词）——共用词条目不得出现。
dom.window.localStorage.setItem(SEARCH_HISTORY_TASKLIST_STORAGE_KEY, JSON.stringify(["2115", "2047"]));
dom.window.localStorage.setItem(SEARCH_HISTORY_STORAGE_KEY, JSON.stringify(["项目甲", "会话乙"]));
const sharedBefore = storedShared();

{
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const calls: TasklistQueryFilters[] = [];
  await renderPanel(root, captureBindings(calls));
  await switchToListTab();

  ok(dropdown() === null, "unfocused by default → no history dropdown (default view zero change)");

  await focusInput();
  ok(dropdown() !== null, "focusing the existing tasklist search box shows the history dropdown");
  ok(historyRows().includes("2115") && historyRows().includes("2047"),
    `tasklist-domain entries render (got ${JSON.stringify(historyRows())})`);
  ok(!historyRows().includes("项目甲") && !historyRows().includes("会话乙"),
    "BREAKS-RED: shared-domain entries (project/session words) never appear here");

  // 输入即隐藏；清空查询词（仍聚焦）复现。
  await withQuery("21");
  ok(dropdown() === null, "typing hides the dropdown (live filter takes over)");
  await withQuery("");
  ok(dropdown() !== null, "clearing the query brings the dropdown back while focused");

  // blur 收起；Escape 收起（blur 关过一次，重新聚焦再发 Escape）。
  await act(async () => { searchInput().blur(); await flush(); });
  ok(dropdown() === null, "blur closes the dropdown");
  await focusInput();
  ok(dropdown() !== null, "refocus reopens the dropdown");
  await act(async () => {
    searchInput().dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await flush();
  });
  ok(dropdown() === null, "Escape closes the dropdown while focus stays in the input");

  console.log("\ntl2142 tasklist ③ Enter commit / select-backfill / domain write-through");

  // Enter 提交当前查询词 → 只写 tasklist 键，共用键零变化。
  await withQuery("1860");
  await act(async () => {
    searchInput().dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    await flush();
  });
  eq(storedTasklist(), ["1860", "2115", "2047"], "Enter records the committed term into the tasklist domain");
  eq(storedShared(), sharedBefore, "BREAKS-RED: tasklist interactions leave the shared domain byte-identical");

  // 选中历史词（点最旧的 "2047"）→ 回填 + 过滤 + 本域置顶 + 收起。
  // Enter 后查询词非空且输入框从未失焦——清词 + 真实 blur→focus 重开（可见性门 = 聚焦且无词）。
  await withQuery("");
  await act(async () => { searchInput().blur(); await flush(); });
  await focusInput();
  ok(historyRows().length === 3, "three tasklist-domain rows render after commit");
  const rows = document.querySelectorAll<HTMLButtonElement>(".search-history__term");
  await act(async () => { rows[rows.length - 1].click(); await flush(); await flush(); });
  ok(searchInput().value === "2047", "clicking a history term backfills the query");
  ok(dropdown() === null, "selection closes the dropdown");
  eq(storedTasklist(), ["2047", "1860", "2115"], "selected term is promoted to front in the tasklist domain");
  const lastCall = calls[calls.length - 1];
  ok(lastCall?.search === "2047", `backfilled term reaches queryTasks.search (got ${lastCall?.search})`);

  // 单条删除（选中后下拉已收起，blur→focus 重开）。
  await act(async () => { searchInput().blur(); await flush(); });
  await focusInput();
  await withQuery("");
  ok(historyRows().length === 3, "three history rows visible before removal");
  const removeBtn = document.querySelectorAll<HTMLButtonElement>(".search-history__remove")[0];
  await act(async () => { removeBtn.click(); await flush(); });
  eq(historyRows(), ["1860", "2115"], "single-row delete removes exactly that term");
  eq(storedTasklist(), ["1860", "2115"], "single delete persists in the tasklist domain");

  // 一键清空。
  const clearBtn = document.querySelector<HTMLButtonElement>(".search-history__clear");
  ok(clearBtn !== null, "clear-all button renders in the dropdown head");
  if (clearBtn) {
    await act(async () => { clearBtn.click(); await flush(); });
    ok(dropdown() === null, "clear-all closes the (now empty) dropdown");
    eq(storedTasklist(), [], "clear-all persists empty tasklist domain");
    await focusInput();
    ok(dropdown() === null, "refocus with empty history shows no dropdown");
  }

  // 重启路径：重挂载读回 tasklist 域（预置词直接出现在新挂载的下拉里）。
  await act(async () => { root.unmount(); await flush(); });
  dom.window.localStorage.setItem(SEARCH_HISTORY_TASKLIST_STORAGE_KEY, JSON.stringify(["1907", "2142"]));
  const root2 = createRoot(rootEl);
  const calls2: TasklistQueryFilters[] = [];
  await renderPanel(root2, captureBindings(calls2));
  await switchToListTab();
  await focusInput();
  eq(historyRows(), ["1907", "2142"], "remount reads back the tasklist-domain store (restart path)");
  await act(async () => { root2.unmount(); await flush(); });
}

console.log(`\ntl2142 tasklist search history: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
