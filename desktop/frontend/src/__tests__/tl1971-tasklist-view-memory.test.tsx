// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1971-tasklist-view-memory.test.tsx
// tl1971 验收 harness —— 任务面板 tab 停留位记忆（项目级）+ 任务列表三键排序：
//  ① 存储模块契约（tasklistViewMemory.ts，对齐 tl1907 体系）：
//     - key 隔离（global vs project，Windows 斜杠/尾斜杠/大小写归一，根路径 `/` 不撞 global）；
//     - 白名单归一化（非法枚举逐字段回落默认）；整体默认值删 key（不留垃圾）；
//     - 脏 JSON / 存储异常静默回落默认；SSOT 直读 storage 对偶钉。
//  ② 组件行为面（jsdom + 真 TasklistPanel + 注入 bindings + listProjectTree）：
//     - 验收 1：切「任务列表」→卸载重挂仍「任务列表」；切「总览」→重挂仍「总览」（全局态）；
//     - 验收 2：项目A停「任务列表」→切B（B回默认「总览」、A视图不串写进B）→切回A仍「任务列表」；
//       重开面板（activeTab=A）→ A 仍「任务列表」；
//     - 验收 3/5：编号/优先级/创建日期三键排序，首击惯用方向、同键再点翻转、
//       aria-sort + ▲/▼ 方向标识可见；P0<P1<P2<P3（P0 最前）；非标准优先级/空日期恒末尾；
//     - 验收 4：排序与筛选共存（改筛选后行序保持）；排序选择重开面板后保留（项目级）；
//  ③ 验收 6：三语文案齐全（编号列头 + 升序/降序）+ 只读红线静态核对。
//
// ⚠ harness 约束（tl1746/tl1907 同款）：jsdom 必须在 import react-dom 之前装好；
// react/react-dom/组件一律动态 import。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import { en } from "../locales/en";
import type { TasklistOverview, TasklistTaskRow } from "../lib/bridge";
import type { SettingsView } from "../lib/settingsViewTypes";
import type { ProjectNode, TabMeta } from "../lib/types";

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
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  globalThis.localStorage = dom.window.localStorage;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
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
const { TasklistPanel } = await import("../components/TasklistPanel");
type TasklistPanelBindings = import("../components/TasklistPanel").TasklistPanelBindings;
const { LocaleProvider } = await import("../lib/i18n");
const {
  DEFAULT_TASKLIST_VIEW,
  normalizeTasklistView,
  readTasklistView,
  tasklistViewStorageKey,
  writeTasklistView,
} = await import("../lib/tasklistViewMemory");

const PROJECT_A = "D:/workspace/proj-alpha";
const PROJECT_B = "D:/workspace/proj-beta";

const PROJECT_TREE: ProjectNode[] = [
  {
    key: "project:a",
    kind: "project",
    label: "Proj Alpha",
    root: PROJECT_A,
    children: [
      { key: "topic:a1", kind: "topic", label: "Topic A1", root: PROJECT_A, topicId: "topic-a1" },
    ],
  },
  {
    key: "project:b",
    kind: "project",
    label: "Proj Beta",
    root: PROJECT_B,
    children: [
      { key: "topic:b1", kind: "topic", label: "Topic B1", root: PROJECT_B, topicId: "topic-b1" },
    ],
  },
];

const TAB_PROJECT_A: TabMeta = {
  id: "tab-a1",
  scope: "project",
  cwd: PROJECT_A,
  workspaceRoot: PROJECT_A,
  workspaceName: "Proj Alpha",
  topicId: "topic-a1",
  topicTitle: "Topic A1",
  label: "Topic A1",
  ready: true,
  running: false,
  mode: "normal",
  active: true,
};

/** 查询默认序（Go 侧 ORDER BY num DESC 的 fixture 复刻）：行序刻意让三键
 * 排序都可观察——编号乱中带序、优先级含非标准值、创建日期含空值。 */
const FIXTURE_ROWS: TasklistTaskRow[] = [
  { num: 1907, title: "任务丙", status: "pending", priority: "P2", domain: "UI与交互", createdAt: "2026-12-01", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
  { num: 1905, title: "任务甲", status: "pending", priority: "P0", domain: "UI与交互", createdAt: "2026-11-01", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
  { num: 1903, title: "任务丁", status: "watching", priority: "", domain: "记忆", createdAt: "2026-12-03", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
  { num: 1901, title: "任务乙", status: "pending", priority: "P1", domain: "记忆", createdAt: "", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
];

function rowNums(): number[] {
  const cells = document.querySelectorAll<HTMLTableCellElement>("[data-testid='tl-table'] tbody tr td:first-child");
  return Array.from(cells).map((cell) => Number(cell.textContent));
}

function makeOverview(path: string): TasklistOverview {
  return {
    path,
    total: FIXTURE_ROWS.length,
    pending: 3,
    done: 0,
    cancelled: 0,
    byStatus: [{ key: "pending", count: 3 }],
    byDomain: [{ key: "UI与交互", count: 2 }],
    byPriority: [{ key: "P1", count: 1 }],
    openByDomain: [{ key: "UI与交互", count: 2 }],
    openByPriority: [{ key: "P1", count: 1 }],
    generatedAt: "2026-12-03T10:00:00+08:00",
    cached: false,
  };
}

function makeBindings(options: { withProjects?: boolean } = {}): TasklistPanelBindings {
  const base: TasklistPanelBindings = {
    getOverview: (path) => Promise.resolve(makeOverview(path || "D:/global/tasklist.db")),
    queryTasks: () => Promise.resolve({
      path: "D:/global/tasklist.db",
      total: FIXTURE_ROWS.length,
      limited: false,
      elapsedMs: 1,
      rows: FIXTURE_ROWS.map((row) => ({ ...row })),
    }),
    settings: () => Promise.resolve({ tasklistDbPath: "" } as SettingsView),
    openBoard: () => Promise.resolve({ path: "D:/fixture/tasklist.html", stale: false, opened: true, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    // tl2159 批1：详情弹窗/写通道注入缝（既有用例不触达，给可用桩保形状齐）。
    getTaskDetail: () => Promise.reject(new Error("not wired in this fixture")),
    saveTask: () => Promise.reject(new Error("not wired in this fixture")),
    addTask: () => Promise.resolve({ ok: true, error: "", output: "", num: 0 }),
    probeWrite: () => Promise.resolve({ available: true, reason: "", python: "python", scriptPath: "tl.py" }),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }), // tl2420：旧库形态降级
  };
  if (options.withProjects) {
    base.listProjectTree = () => Promise.resolve(PROJECT_TREE);
  }
  return base;
}

async function renderPanel(
  root: ReturnType<typeof createRoot>,
  bindings: TasklistPanelBindings,
  props: { open?: boolean; activeTab?: TabMeta } = {},
) {
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel
          open={props.open ?? true}
          onClose={() => {}}
          bindings={bindings}
          activeTab={props.activeTab}
        />
      </LocaleProvider>,
    );
    await flush();
    await flush();
  });
}

async function clickElement(testId: string) {
  const el = document.querySelector<HTMLButtonElement>(`[data-testid='${testId}']`);
  if (!el) throw new Error(`missing ${testId}`);
  await act(async () => {
    el.click();
    await flush();
    await flush();
  });
}

async function setSelect(testId: string, value: string) {
  const el = document.querySelector<HTMLSelectElement>(`[data-testid='${testId}']`);
  if (!el) throw new Error(`missing select ${testId}`);
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLSelectElement.prototype, "value")?.set;
  if (!setter) throw new Error("missing HTMLSelectElement value setter");
  await act(async () => {
    setter.call(el, value);
    el.dispatchEvent(new dom.window.Event("change", { bubbles: true }));
    await flush();
    await flush();
  });
}

async function setInput(testId: string, value: string) {
  const el = document.querySelector<HTMLInputElement>(`[data-testid='${testId}']`);
  if (!el) throw new Error(`missing input ${testId}`);
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  if (!setter) throw new Error("missing HTMLInputElement value setter");
  await act(async () => {
    setter.call(el, value);
    el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    await flush();
    await flush();
  });
}

function tabSelected(tab: "overview" | "list"): boolean {
  return document.querySelector<HTMLButtonElement>(`[data-testid='tl-tab-${tab}']`)?.getAttribute("aria-selected") === "true";
}

function ariaSortOf(key: string): string | null {
  const btn = document.querySelector<HTMLButtonElement>(`[data-testid='tl-sort-${key}']`);
  return btn?.closest("th")?.getAttribute("aria-sort") ?? null;
}

function arrowOf(key: string): string {
  return document.querySelector<HTMLElement>(`[data-testid='tl-sort-${key}'] .tlpanel__sort-arrow`)?.textContent ?? "";
}

console.log("\ntl1971 tasklist view memory: per-project tab + three-key sort");

// ── ① 存储模块单测 ──────────────────────────────────────────────────
{
  window.localStorage.clear();

  ok(
    tasklistViewStorageKey("") === "reasonix.tasklist.view:global" &&
      tasklistViewStorageKey("   ") === "reasonix.tasklist.view:global",
    "empty/blank root maps to the global view storage key",
  );
  ok(
    tasklistViewStorageKey("D:\\Workspace\\Proj-Alpha\\") ===
      tasklistViewStorageKey("d:/workspace/proj-alpha"),
    "Windows backslash, trailing slash, and case drift normalize to the same project view key",
  );
  ok(
    tasklistViewStorageKey("/") === "reasonix.tasklist.view:project:/" &&
      tasklistViewStorageKey("/") !== tasklistViewStorageKey(""),
    "POSIX root path `/` does not collide with global view key",
  );
  ok(
    tasklistViewStorageKey(PROJECT_A) !== tasklistViewStorageKey(PROJECT_B),
    "project A and project B view keys are isolated",
  );

  ok(
    JSON.stringify(normalizeTasklistView(null)) === JSON.stringify(DEFAULT_TASKLIST_VIEW) &&
      JSON.stringify(normalizeTasklistView([1])) === JSON.stringify(DEFAULT_TASKLIST_VIEW) &&
      JSON.stringify(normalizeTasklistView("{broken")) === JSON.stringify(DEFAULT_TASKLIST_VIEW),
    "non-object / array / string payloads normalize to the default view",
  );
  ok(
    JSON.stringify(normalizeTasklistView({ tab: "list", sortKey: "priority", sortDir: "desc" })) ===
      JSON.stringify({ tab: "list", sortKey: "priority", sortDir: "desc" }),
    "legal enum values round-trip untouched",
  );
  ok(
    JSON.stringify(normalizeTasklistView({ tab: "grid", sortKey: "domain", sortDir: "up" })) ===
      JSON.stringify(DEFAULT_TASKLIST_VIEW),
    "illegal enum values fall back field-by-field to the default view",
  );

  // 默认值写穿删 key（不留垃圾）；非默认值落盘；SSOT 直读对偶钉。
  writeTasklistView(PROJECT_A, { ...DEFAULT_TASKLIST_VIEW });
  ok(
    window.localStorage.getItem(tasklistViewStorageKey(PROJECT_A)) === null,
    "writing the default view removes the storage key instead of leaving garbage",
  );
  writeTasklistView(PROJECT_A, { tab: "list", sortKey: "num", sortDir: "asc" });
  ok(
    readTasklistView(PROJECT_A).tab === "list" &&
      readTasklistView(PROJECT_A).sortKey === "num" &&
      readTasklistView(PROJECT_B).tab === "overview",
    "project A persists its view while project B stays default",
  );
  window.localStorage.removeItem(tasklistViewStorageKey(PROJECT_A));
  ok(
    readTasklistView(PROJECT_A).sortKey === "",
    "SSOT guard: external localStorage removal is immediately observed by readTasklistView",
  );

  // 存储抛异常容错（私密模式/配额满不崩）。
  const origProto = Object.getPrototypeOf(window.localStorage) as Storage;
  const origGet = origProto.getItem;
  const origSet = origProto.setItem;
  const origRemove = origProto.removeItem;
  let threw = false;
  try {
    origProto.getItem = () => { throw new Error("SecurityError"); };
    origProto.setItem = () => { throw new Error("QuotaExceededError"); };
    origProto.removeItem = () => { throw new Error("SecurityError"); };
    const r = readTasklistView(PROJECT_A);
    writeTasklistView(PROJECT_A, { tab: "list", sortKey: "num", sortDir: "asc" });
    ok(r.tab === "overview", "storage failure degrades read to the default view");
  } catch {
    threw = true;
  } finally {
    origProto.getItem = origGet;
    origProto.setItem = origSet;
    origProto.removeItem = origRemove;
  }
  ok(!threw, "storage exceptions never throw out of view memory helpers");

  // 脏 JSON 落盘 → 读回落默认（破坏即红对偶：记忆损坏不崩面板、不串排序）。
  window.localStorage.setItem(tasklistViewStorageKey(PROJECT_A), "{broken-json");
  ok(
    JSON.stringify(readTasklistView(PROJECT_A)) === JSON.stringify(DEFAULT_TASKLIST_VIEW),
    "corrupt JSON on disk degrades silently to the default view",
  );
}

// ── ② 验收 1：全局态 tab 停留位记忆（关面板重开双向）─────────────────
{
  window.localStorage.clear();
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");

  const root1 = createRoot(rootEl);
  await renderPanel(root1, makeBindings());
  ok(tabSelected("overview"), "panel opens on overview by default");
  await clickElement("tl-tab-list");
  ok(tabSelected("list"), "switching to list tab selects it");

  await act(async () => { root1.unmount(); });
  await flush();

  const root2 = createRoot(rootEl);
  await renderPanel(root2, makeBindings());
  ok(tabSelected("list"), "acceptance 1: reopening the panel stays on list (global memory)");
  await clickElement("tl-tab-overview");
  ok(tabSelected("overview"), "switching back to overview selects it");

  await act(async () => { root2.unmount(); });
  await flush();

  const root3 = createRoot(rootEl);
  await renderPanel(root3, makeBindings());
  ok(tabSelected("overview"), "acceptance 1: reopening the panel stays on overview (memory follows last choice)");
  await act(async () => { root3.unmount(); });
  await flush();
}

// ── ③ 验收 2：项目级 tab 记忆 + 防串写对偶 ──────────────────────────
{
  window.localStorage.clear();
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");

  const bindings = makeBindings({ withProjects: true });
  const root = createRoot(rootEl);
  await renderPanel(root, bindings, { activeTab: TAB_PROJECT_A });
  ok(tabSelected("overview"), "project A starts on overview (no memory yet)");

  await clickElement("tl-tab-list");
  ok(tabSelected("list"), "project A switches to list");

  await setSelect("tl-scope", PROJECT_B);
  ok(tabSelected("overview"), "acceptance 2: project B opens on overview (independent default)");
  ok(
    window.localStorage.getItem(tasklistViewStorageKey(PROJECT_B)) === null,
    "anti-leak guard: switching A -> B never writes A's view into B's storage",
  );

  await setSelect("tl-scope", PROJECT_A);
  ok(tabSelected("list"), "acceptance 2: switching back to A stays on list (A's own memory)");

  await setSelect("tl-scope", PROJECT_B);
  await clickElement("tl-tab-list");
  ok(tabSelected("list"), "project B records its own list choice");
  await setSelect("tl-scope", PROJECT_A);
  ok(tabSelected("list"), "A keeps list while B also on list");
  await setSelect("tl-scope", PROJECT_B);
  ok(tabSelected("list"), "B restores its own list memory (not A's write)");

  // 关面板重开（activeTab=A）→ A 仍「任务列表」。
  await act(async () => { root.unmount(); });
  await flush();
  const rootReopen = createRoot(rootEl);
  await renderPanel(rootReopen, makeBindings({ withProjects: true }), { activeTab: TAB_PROJECT_A });
  ok(
    tabSelected("list"),
    "acceptance 2: reopening with activeTab in project A restores A's list tab from storage",
  );
  await act(async () => { rootReopen.unmount(); });
  await flush();
}

// ── ④ 验收 3/5：三键排序 + 方向标识 + P0 最前 + 未知值恒末尾 ─────────
{
  window.localStorage.clear();
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");

  const root = createRoot(rootEl);
  await renderPanel(root, makeBindings());
  await clickElement("tl-tab-list");

  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1907, 1905, 1903, 1901]),
    "default order mirrors the query default (num DESC), no sorting applied",
  );
  ok(
    ariaSortOf("num") === null && ariaSortOf("priority") === null && ariaSortOf("created") === null &&
      arrowOf("num") === "" && arrowOf("priority") === "" && arrowOf("created") === "",
    "no aria-sort and no arrows before any header click (default state)",
  );

  // 编号：首击升序。
  await clickElement("tl-sort-num");
  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1901, 1903, 1905, 1907]) &&
      ariaSortOf("num") === "ascending" &&
      arrowOf("num") === "▲",
    "num first click sorts ascending with a visible up arrow",
  );
  // 同键再点翻降序。
  await clickElement("tl-sort-num");
  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1907, 1905, 1903, 1901]) &&
      ariaSortOf("num") === "descending" &&
      arrowOf("num") === "▼",
    "second num click flips to descending with a visible down arrow",
  );

  // 优先级：首击升序 = P0 最前（验收 5）；非标准优先级恒末尾不随方向翻转。
  await clickElement("tl-sort-priority");
  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1905, 1901, 1907, 1903]) &&
      ariaSortOf("priority") === "ascending",
    "priority ascending puts P0 first, then P1/P2, non-standard last (acceptance 5)",
  );
  await clickElement("tl-sort-priority");
  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1907, 1901, 1905, 1903]) &&
      ariaSortOf("priority") === "descending" &&
      arrowOf("priority") === "▼",
    "priority descending flips known priorities but keeps non-standard last",
  );

  // 创建日期：首击降序（最新在前）；空日期恒末尾。
  await clickElement("tl-sort-created");
  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1903, 1907, 1905, 1901]) &&
      ariaSortOf("created") === "descending",
    "created first click sorts newest first, empty dates last",
  );
  await clickElement("tl-sort-created");
  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1905, 1907, 1903, 1901]) &&
      ariaSortOf("created") === "ascending" &&
      arrowOf("created") === "▲",
    "created second click flips to oldest first, empty dates still last",
  );

  await act(async () => { root.unmount(); });
  await flush();
}

// ── ⑤ 验收 4：排序与筛选共存 + 排序选择项目级记忆 + 重开保留 ─────────
{
  window.localStorage.clear();
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");

  const bindings = makeBindings({ withProjects: true });
  const root = createRoot(rootEl);
  await renderPanel(root, bindings, { activeTab: TAB_PROJECT_A });
  await clickElement("tl-tab-list");
  await clickElement("tl-sort-num"); // A：编号升序
  ok(JSON.stringify(rowNums()) === JSON.stringify([1901, 1903, 1905, 1907]), "project A sorts by num ascending");

  // 改筛选（搜索词）→ 排序保持。
  await setInput("tl-search", "任务");
  ok(
    JSON.stringify(rowNums()) === JSON.stringify([1901, 1903, 1905, 1907]),
    "acceptance 4: changing filters keeps the active sort order",
  );
  await setInput("tl-search", "");

  // 切项目 B → B 视图是自己的（tab 回默认「总览」、无排序记忆）；进 B 的列表
  // tab 验证查询默认序 + 无排序标识；切回 A → A 的 tab 与排序都恢复。
  await setSelect("tl-scope", PROJECT_B);
  ok(tabSelected("overview"), "project B tab restores to overview (B's own default view)");
  await clickElement("tl-tab-list");
  ok(
    ariaSortOf("num") === null && JSON.stringify(rowNums()) === JSON.stringify([1907, 1905, 1903, 1901]),
    "project B starts unsorted in query default order",
  );
  await setSelect("tl-scope", PROJECT_A);
  ok(
    ariaSortOf("num") === "ascending" && JSON.stringify(rowNums()) === JSON.stringify([1901, 1903, 1905, 1907]),
    "switching back to A restores A's persisted sort",
  );

  // 关面板重开（activeTab=A）→ 排序选择保留（项目级记忆）。
  await act(async () => { root.unmount(); });
  await flush();
  const rootReopen = createRoot(rootEl);
  await renderPanel(rootReopen, makeBindings({ withProjects: true }), { activeTab: TAB_PROJECT_A });
  ok(
    tabSelected("list") && ariaSortOf("num") === "ascending" &&
      JSON.stringify(rowNums()) === JSON.stringify([1901, 1903, 1905, 1907]),
    "acceptance 4: reopening restores A's tab AND sort choice from storage",
  );
  await act(async () => { rootReopen.unmount(); });
  await flush();
}

// ── ⑥ 验收 6：三语文案 + 只读红线静态检查 ─────────────────────────────
{
  ok(zh["tasklist.list.col.num"] === "编号" && zh["tasklist.list.sort.asc"] === "升序" && zh["tasklist.list.sort.desc"] === "降序",
    "zh copies for num column header and sort directions");
  ok(zhTW["tasklist.list.col.num"] === "編號" && zhTW["tasklist.list.sort.asc"] === "升序" && zhTW["tasklist.list.sort.desc"] === "降序",
    "zh-TW copies for num column header and sort directions");
  ok(en["tasklist.list.col.num"] === "Num" && en["tasklist.list.sort.asc"] === "Ascending" && en["tasklist.list.sort.desc"] === "Descending",
    "en copies for num column header and sort directions");

  const here = fileURLToPath(new URL(".", import.meta.url));
  const panelSrc = readFileSync(`${here}../components/TasklistPanel.tsx`, "utf8");
  ok(
    panelSrc.includes("readTasklistView") && panelSrc.includes("writeTasklistView") &&
      panelSrc.includes('data-testid="tl-sort-num"') && panelSrc.includes("aria-sort="),
    "TasklistPanel wires view memory helpers and sortable headers",
  );
  // 只读红线守卫（tl1746 phase 1 承接）。tl2160 语义演进（任务书批2 拍板：
  // 写 UI 进面板，走 tl.py 通道）：退役旧桥 UpdateTask/DeleteTask 仍禁；
  // 写调用必须经 bindings 注入缝（b.saveTask/b.addTask → Go 拼 tl.py
  // set/edit/add，护栏1 probe 闸门），db 直读仍恒 mode=ro（Go 面钉死）。
  ok(
    !panelSrc.includes("UpdateTask") && !panelSrc.includes("DeleteTask"),
    "read-only red line intact: no legacy UpdateTask/DeleteTask bridge calls in TasklistPanel",
  );
  ok(
    panelSrc.includes("b.saveTask") && panelSrc.includes("b.addTask") && panelSrc.includes("probeWrite"),
    "tl2160: writes ride the bindings seam (tl.py channel) behind the probe gate",
  );
}

dom.window.close();

console.log(`\ntl1971: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
