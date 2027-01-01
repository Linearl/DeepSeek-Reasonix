// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1907-tasklist-filter-memory.test.tsx
// tl1907 验收 harness —— 任务面板任务列表筛选条件按项目独立记忆 + 重置按钮：
//  ① 存储模块契约（tasklistFilterMemory.ts）：
//     - key 隔离（global vs project，Windows 斜杠/尾斜杠/大小写归一，根路径 `/` 不撞 global）；
//     - 6 字段归一化 + 全空删 key（不留 `{}` 垃圾）；
//     - 脏 JSON / 类型错误 / 私密模式异常静默回落 `{}`；
//     - SSOT 直读 storage 对偶钉（外部删 key 后立即可见，无模块缓存漂移）。
//  ② 组件行为面（jsdom + 真 TasklistPanel + 注入 bindings + listProjectTree）：
//     - 验收 1：设筛选 → 关面板（卸载重挂）筛选完整保留（全局态 + activeTab 项目态）；
//     - 验收 2：项目 A 设筛选 → 切项目 B（B 回默认、不污染 B storage、不发脏查询 `(pathB, filtersA)`）→
//       B 设独立筛选 → 切回 A（A 筛选恢复）→ 再切 B（B 筛选恢复）；
//     - 验收 3：无筛选时重置禁用；有筛选点重置 → 回默认 + 清除当前项目记忆 + 不波及其他项目 + 重开仍默认；
//       保活跨开合（open false->true）同样重读 storage；
//     - 边界态：记忆的 domain/priority 不在当前 overview 选项时仍准确回显
//       （tl2654 起显示在触发器 button 上，原回退 option 形态退役）；同 tick 连改两项不丢字段。
//  ⚠ tl2654 适配：筛选行四控件已换 SettingsSelect 自定义下拉（placement="bottom"
//     固定向下展开、9 项免滚动），选项设置走 pickFilter（触发器 button + 门控
//     listbox），读值走触发器 button value；tl-scope 仍原生 select 走 setSelect。
//  ③ 验收 4：重置按钮三语文案齐全 + 只读红线静态核对。
//
// ⚠ harness 约束（tl1746 同款）：jsdom 必须在 import react-dom 之前装好；
// react/react-dom/组件一律动态 import。

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import { en } from "../locales/en";
import type { TasklistOverview, TasklistQueryFilters, TasklistQueryResult } from "../lib/bridge";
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
  clearTasklistFilters,
  hasActiveTasklistFilters,
  normalizeTasklistFilters,
  readTasklistFilters,
  tasklistFilterStorageKey,
  writeTasklistFilters,
} = await import("../lib/tasklistFilterMemory");

const PROJECT_A = "D:/workspace/proj-alpha";
const PROJECT_B = "D:/workspace/proj-beta";
const PROJECT_A_DB = `${PROJECT_A}/.reasonix/tasklist/tasklist.db`;
const PROJECT_B_DB = `${PROJECT_B}/.reasonix/tasklist/tasklist.db`;

const PROJECT_TREE: ProjectNode[] = [
  {
    key: "project:a",
    kind: "project",
    label: "Proj Alpha",
    root: PROJECT_A,
    children: [
      {
        key: "topic:a1",
        kind: "topic",
        label: "Topic A1",
        root: PROJECT_A,
        topicId: "topic-a1",
      },
    ],
  },
  {
    key: "project:b",
    kind: "project",
    label: "Proj Beta",
    root: PROJECT_B,
    children: [
      {
        key: "topic:b1",
        kind: "topic",
        label: "Topic B1",
        root: PROJECT_B,
        topicId: "topic-b1",
      },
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

function makeOverview(path: string): TasklistOverview {
  return {
    path,
    total: 3,
    pending: 2,
    done: 1,
    cancelled: 0,
    byStatus: [
      { key: "pending", count: 1 },
      { key: "in_progress", count: 1 },
      { key: "done", count: 1 },
    ],
    byDomain: [
      { key: "UI与交互", count: 2 },
      { key: "记忆", count: 1 },
    ],
    byPriority: [
      { key: "P1", count: 1 },
      { key: "P2", count: 2 },
    ],
    openByDomain: [
      { key: "UI与交互", count: 1 },
      { key: "记忆", count: 1 },
    ],
    openByPriority: [
      { key: "P1", count: 1 },
      { key: "P2", count: 1 },
    ],
    generatedAt: "2026-12-01T10:00:00+08:00",
    cached: false,
  };
}

interface QueryCall {
  path: string;
  filters: TasklistQueryFilters;
}

function makeBindings(
  calls: QueryCall[],
  options: { withProjects?: boolean } = {},
): TasklistPanelBindings {
  const base: TasklistPanelBindings = {
    getOverview: (path) => Promise.resolve(makeOverview(path || "D:/global/tasklist.db")),
    queryTasks: (path, filters) => {
      calls.push({ path, filters: { ...filters } });
      const result: TasklistQueryResult = {
        path: path || "D:/global/tasklist.db",
        total: 1,
        limited: false,
        elapsedMs: 1,
        rows: [
          {
            num: 1907,
            title: "筛选条件记忆",
            status: "pending",
            priority: "P2",
            domain: "UI与交互",
            createdAt: "2026-12-01",
            doneAt: "",
            leftover: "",
            blockReason: "",
            groupTag: "", note: "",
          },
        ],
      };
      return Promise.resolve(result);
    },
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

function setInput(testId: string, value: string) {
  const el = document.querySelector<HTMLInputElement>(`[data-testid='${testId}']`);
  if (!el) throw new Error(`missing input ${testId}`);
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  if (!setter) throw new Error("missing HTMLInputElement value setter");
  setter.call(el, value);
  el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}

function setSelect(testId: string, value: string) {
  const el = document.querySelector<HTMLSelectElement>(`[data-testid='${testId}']`);
  if (!el) throw new Error(`missing select ${testId}`);
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLSelectElement.prototype, "value")?.set;
  if (!setter) throw new Error("missing HTMLSelectElement value setter");
  setter.call(el, value);
  el.dispatchEvent(new dom.window.Event("change", { bubbles: true }));
}

// tl2654：筛选行四控件（status/priority/domain/target）已换 SettingsSelect 自定义
// 下拉——选项经「点触发器 → 门控 listbox → 点选项」设置；testid 落在触发器
// button 上。触发器若回退成原生 select（tagName 不是 BUTTON）直接抛错即红。
// tl-scope（toolbar 数据源）仍是原生 select，继续走 setSelect。
async function pickFilter(testId: string, optionValue: string) {
  const trigger = document.querySelector<HTMLElement>(`[data-testid='${testId}']`);
  if (!trigger) throw new Error(`missing filter trigger ${testId}`);
  if (!(trigger instanceof dom.window.HTMLButtonElement)) {
    throw new Error(`${testId} regressed to a native <select> (tl2654 red line)`);
  }
  trigger.click();
  await flush();
  const option = Array.from(document.querySelectorAll<HTMLElement>(".settings-select-menu__option"))
    .find((el) => el.dataset.value === optionValue);
  if (!option) throw new Error(`missing option ${optionValue} for ${testId}`);
  option.click();
  await flush();
}

function readControlValue(testId: string): string {
  const el = document.querySelector<HTMLInputElement | HTMLSelectElement | HTMLButtonElement>(`[data-testid='${testId}']`);
  if (!el) throw new Error(`missing control ${testId}`);
  return el.value;
}

async function openListTab() {
  const btn = document.querySelector<HTMLButtonElement>("[data-testid='tl-tab-list']");
  if (!btn) throw new Error("missing tl-tab-list");
  await act(async () => {
    btn.click();
    await flush();
    await flush();
  });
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

console.log("\ntl1907 tasklist filter memory: per-project persistence + reset button + locales");

// ── ① 存储模块单测 ──────────────────────────────────────────────────
{
  window.localStorage.clear();

  ok(
    tasklistFilterStorageKey("") === "reasonix.tasklist.filters:global" &&
      tasklistFilterStorageKey("   ") === "reasonix.tasklist.filters:global",
    "empty/blank root maps to the global storage key",
  );
  ok(
    tasklistFilterStorageKey("D:\\Workspace\\Proj-Alpha\\") ===
      tasklistFilterStorageKey("d:/workspace/proj-alpha"),
    "Windows backslash, trailing slash, and case drift normalize to the same project key",
  );
  ok(
    tasklistFilterStorageKey("/") === "reasonix.tasklist.filters:project:/" &&
      tasklistFilterStorageKey("/") !== tasklistFilterStorageKey(""),
    "POSIX root path `/` does not collide with global key",
  );

  writeTasklistFilters(PROJECT_A, { status: "pending", search: "cache" });
  ok(
    readTasklistFilters(PROJECT_A).status === "pending" &&
      readTasklistFilters(PROJECT_A).search === "cache",
    "project A writes and reads back its own filters",
  );
  ok(
    !hasActiveTasklistFilters(readTasklistFilters(PROJECT_B)) &&
      !hasActiveTasklistFilters(readTasklistFilters("")),
    "project B and global remain empty when only project A wrote filters",
  );

  // 全空写穿删除 key，不留 "{}" 垃圾。
  writeTasklistFilters(PROJECT_A, { status: "", search: "" });
  ok(
    window.localStorage.getItem(tasklistFilterStorageKey(PROJECT_A)) === null,
    "writing all-empty filters removes the storage key instead of leaving `{}`",
  );

  // 脏 JSON / 类型错误归一化容错。
  window.localStorage.setItem(tasklistFilterStorageKey(PROJECT_A), "{broken-json");
  ok(
    !hasActiveTasklistFilters(readTasklistFilters(PROJECT_A)),
    "corrupt JSON degrades silently to default `{}`",
  );
  window.localStorage.setItem(
    tasklistFilterStorageKey(PROJECT_A),
    JSON.stringify({ status: 42, search: "kept", domain: "", extra: "ignored", priority: "P1" }),
  );
  const sanitized = readTasklistFilters(PROJECT_A);
  ok(
    sanitized.search === "kept" &&
      sanitized.priority === "P1" &&
      sanitized.status === undefined &&
      sanitized.domain === undefined &&
      !("extra" in sanitized),
    "normalize strips non-string, empty, and unknown keys",
  );
  ok(
    Object.keys(normalizeTasklistFilters(["not", "object"])).length === 0,
    "array payload normalizes to empty object",
  );

  // 清除隔离：清 A 不影响 B 和 global。
  writeTasklistFilters("", { status: "blocked" });
  writeTasklistFilters(PROJECT_A, { status: "pending" });
  writeTasklistFilters(PROJECT_B, { priority: "P1" });
  clearTasklistFilters(PROJECT_A);
  ok(
    window.localStorage.getItem(tasklistFilterStorageKey(PROJECT_A)) === null &&
      readTasklistFilters(PROJECT_B).priority === "P1" &&
      readTasklistFilters("").status === "blocked",
    "clearTasklistFilters removes only target scope without touching other projects or global",
  );

  // SSOT 对偶钉（破坏即红）：外部直接删 key 后立即可见，绝无陈旧模块缓存。
  window.localStorage.removeItem(tasklistFilterStorageKey(PROJECT_B));
  ok(
    !hasActiveTasklistFilters(readTasklistFilters(PROJECT_B)),
    "SSOT guard: external localStorage removal is immediately observed by readTasklistFilters",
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
    const r = readTasklistFilters(PROJECT_A);
    writeTasklistFilters(PROJECT_A, { status: "pending" });
    clearTasklistFilters(PROJECT_A);
    ok(!hasActiveTasklistFilters(r), "storage failure degrades read to `{}`");
  } catch {
    threw = true;
  } finally {
    origProto.getItem = origGet;
    origProto.setItem = origSet;
    origProto.removeItem = origRemove;
  }
  ok(!threw, "storage exceptions never throw out of memory helpers");
}

// ── ② 行为面：验收 1（关面板重开筛选保留：全局态 + 项目态）──────────
{
  window.localStorage.clear();
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");

  // 2a. 全局态设 6 项筛选 → 卸载重挂 → 全量保留。
  const calls1: QueryCall[] = [];
  const root1 = createRoot(rootEl);
  await renderPanel(root1, makeBindings(calls1));
  await openListTab();

  const resetBtnInit = document.querySelector<HTMLButtonElement>("[data-testid='tl-reset-filters']");
  ok(Boolean(resetBtnInit) && resetBtnInit?.disabled === true, "reset button renders disabled when no filters are active");

  await act(async () => {
    setInput("tl-search", "记忆");
    await pickFilter("tl-status-filter", "pending");
    await pickFilter("tl-priority-filter", "P2");
    await pickFilter("tl-domain-filter", "UI与交互");
    setInput("tl-from", "2026-11-01");
    setInput("tl-to", "2026-12-01");
    await flush();
    await flush();
  });

  ok(
    document.querySelector<HTMLButtonElement>("[data-testid='tl-reset-filters']")?.disabled === false,
    "reset button enables once any filter is set (same-tick multi-field updates preserved)",
  );
  const lastCallBeforeClose = calls1[calls1.length - 1];
  ok(
    lastCallBeforeClose?.filters.search === "记忆" &&
      lastCallBeforeClose?.filters.status === "pending" &&
      lastCallBeforeClose?.filters.priority === "P2" &&
      lastCallBeforeClose?.filters.domain === "UI与交互" &&
      lastCallBeforeClose?.filters.createdFrom === "2026-11-01" &&
      lastCallBeforeClose?.filters.createdTo === "2026-12-01",
    "all 6 filter fields are sent together on queryTasks without dropping earlier same-tick edits",
  );

  // 关闭（卸载）→ 重新挂载打开 → 切列表 tab → 6 项筛选全部恢复。
  await act(async () => { root1.unmount(); });
  await flush();

  const calls2: QueryCall[] = [];
  const root2 = createRoot(rootEl);
  await renderPanel(root2, makeBindings(calls2));
  await openListTab();

  ok(
    readControlValue("tl-search") === "记忆" &&
      readControlValue("tl-status-filter") === "pending" &&
      readControlValue("tl-priority-filter") === "P2" &&
      readControlValue("tl-domain-filter") === "UI与交互" &&
      readControlValue("tl-from") === "2026-11-01" &&
      readControlValue("tl-to") === "2026-12-01",
    "reopening panel restores all 6 global filter controls",
  );
  const reopenCall = calls2[calls2.length - 1];
  ok(
    reopenCall?.filters.search === "记忆" &&
      reopenCall?.filters.status === "pending" &&
      reopenCall?.filters.priority === "P2" &&
      reopenCall?.filters.domain === "UI与交互" &&
      reopenCall?.filters.createdFrom === "2026-11-01" &&
      reopenCall?.filters.createdTo === "2026-12-01",
    "reopening panel queries with the restored global filters",
  );
  await act(async () => { root2.unmount(); });
  await flush();
}

// ── ③ 行为面：验收 2（项目 A/B 独立记忆 + 切项目自动套用 + 防串写对偶）──
{
  window.localStorage.clear();
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");

  const calls: QueryCall[] = [];
  const bindings = makeBindings(calls, { withProjects: true });
  const root = createRoot(rootEl);
  // 打开时前台会话在项目 A → 自动选中项目 A。
  await renderPanel(root, bindings, { activeTab: TAB_PROJECT_A });
  ok(readControlValue("tl-scope") === PROJECT_A, "activeTab auto-selects project A scope");

  await openListTab();
  await act(async () => {
    setInput("tl-search", "alpha");
    await pickFilter("tl-status-filter", "pending");
    await pickFilter("tl-domain-filter", "记忆");
    await flush();
    await flush();
  });

  // 切换到项目 B：B 必须是默认筛选、不能把 A 筛选串写进 B、也不能发中间态 `(PROJECT_B_DB, filtersA)` 查询！
  const callsBeforeSwitchB = calls.length;
  await act(async () => {
    setSelect("tl-scope", PROJECT_B);
    await flush();
    await flush();
  });

  // tl1971 起 tab 按作用域记忆：B 无记忆 → 重开停默认「总览」，进列表 tab 再验筛选。
  await openListTab();

  ok(readControlValue("tl-scope") === PROJECT_B, "scope switches to project B");
  ok(
    readControlValue("tl-search") === "" &&
      readControlValue("tl-status-filter") === "" &&
      readControlValue("tl-priority-filter") === "" &&
      readControlValue("tl-domain-filter") === "" &&
      readControlValue("tl-from") === "" &&
      readControlValue("tl-to") === "",
    "project B starts with default empty filters after switching from project A",
  );
  ok(
    document.querySelector<HTMLButtonElement>("[data-testid='tl-reset-filters']")?.disabled === true,
    "reset button is disabled on project B default state",
  );
  ok(
    window.localStorage.getItem(tasklistFilterStorageKey(PROJECT_B)) === null,
    "anti-leak guard: switching A -> B never writes A's filters into B's storage",
  );
  const callsToB = calls.slice(callsBeforeSwitchB).filter((c) => c.path === PROJECT_B_DB);
  ok(
    callsToB.length >= 1 &&
      callsToB.every((c) => !hasActiveTasklistFilters(c.filters)),
    "anti-race guard: queryTasks for project B never receives project A's stale filters",
  );

  // 项目 B 设独立筛选，再切回项目 A → A 恢复自己的筛选。
  await act(async () => {
    setInput("tl-search", "beta");
    await pickFilter("tl-priority-filter", "P1");
    await flush();
    await flush();
  });
  await act(async () => {
    setSelect("tl-scope", PROJECT_A);
    await flush();
    await flush();
  });
  ok(
    readControlValue("tl-search") === "alpha" &&
      readControlValue("tl-status-filter") === "pending" &&
      readControlValue("tl-domain-filter") === "记忆" &&
      readControlValue("tl-priority-filter") === "",
    "switching back to project A restores A's exact filters (unpolluted by B)",
  );
  const lastA = calls[calls.length - 1];
  ok(
    lastA?.path === PROJECT_A_DB &&
      lastA?.filters.search === "alpha" &&
      lastA?.filters.status === "pending" &&
      lastA?.filters.domain === "记忆" &&
      lastA?.filters.priority === undefined,
    "switching back to project A queries project A db with A's restored filters",
  );

  // 切回 B → B 也保留了 B 的筛选；切全局 → 全局独立默认。
  await act(async () => {
    setSelect("tl-scope", PROJECT_B);
    await flush();
    await flush();
  });
  ok(
    readControlValue("tl-search") === "beta" &&
      readControlValue("tl-priority-filter") === "P1" &&
      readControlValue("tl-status-filter") === "",
    "switching to project B again restores B's independent filters",
  );
  await act(async () => {
    setSelect("tl-scope", "");
    await flush();
    await flush();
  });
  // tl1971：全局作用域视图同样是自己的（无记忆 → 默认「总览」），进列表 tab 再验筛选。
  await openListTab();
  ok(
    readControlValue("tl-search") === "" && readControlValue("tl-priority-filter") === "",
    "global scope remains independent from both project A and project B",
  );

  // 关面板重开（activeTab 仍在项目 A）→ 自动套用项目 A 的记忆筛选。
  await act(async () => { root.unmount(); });
  await flush();

  const reopenCalls: QueryCall[] = [];
  const rootReopen = createRoot(rootEl);
  await renderPanel(rootReopen, makeBindings(reopenCalls, { withProjects: true }), { activeTab: TAB_PROJECT_A });
  await openListTab();
  ok(
    readControlValue("tl-scope") === PROJECT_A &&
      readControlValue("tl-search") === "alpha" &&
      readControlValue("tl-status-filter") === "pending" &&
      readControlValue("tl-domain-filter") === "记忆",
    "reopening panel with activeTab in project A automatically restores project A filters",
  );

  // ── ④ 行为面：验收 3（点击重置按钮 → 回默认 + 清当前项目记忆 + 重开仍默认）──
  const resetBtn = document.querySelector<HTMLButtonElement>("[data-testid='tl-reset-filters']");
  if (!resetBtn) throw new Error("missing tl-reset-filters");
  ok(resetBtn.textContent?.includes(en["tasklist.list.resetFilters"]) ?? false, "reset button renders locale label");
  await act(async () => {
    resetBtn.click();
    await flush();
    await flush();
  });

  ok(
    readControlValue("tl-search") === "" &&
      readControlValue("tl-status-filter") === "" &&
      readControlValue("tl-priority-filter") === "" &&
      readControlValue("tl-domain-filter") === "" &&
      readControlValue("tl-from") === "" &&
      readControlValue("tl-to") === "",
    "clicking reset restores all filter controls to default empty values",
  );
  ok(resetBtn.disabled === true, "reset button disables itself after resetting");
  const afterResetCall = reopenCalls[reopenCalls.length - 1];
  ok(
    afterResetCall?.path === PROJECT_A_DB && !hasActiveTasklistFilters(afterResetCall.filters),
    "clicking reset re-queries current project with empty default filters",
  );
  ok(
    window.localStorage.getItem(tasklistFilterStorageKey(PROJECT_A)) === null,
    "clicking reset removes project A's persisted filter key from localStorage",
  );
  ok(
    readTasklistFilters(PROJECT_B).search === "beta" && readTasklistFilters(PROJECT_B).priority === "P1",
    "resetting project A preserves project B's persisted filters",
  );

  // 关闭重开项目 A → 仍为默认（记忆已清）。
  await act(async () => { rootReopen.unmount(); });
  await flush();
  const afterClearCalls: QueryCall[] = [];
  const rootAfterClear = createRoot(rootEl);
  await renderPanel(rootAfterClear, makeBindings(afterClearCalls, { withProjects: true }), { activeTab: TAB_PROJECT_A });
  await openListTab();
  ok(
    readControlValue("tl-scope") === PROJECT_A &&
      readControlValue("tl-search") === "" &&
      readControlValue("tl-status-filter") === "" &&
      readControlValue("tl-domain-filter") === "",
    "reopening project A after reset stays on default empty filters",
  );
  await act(async () => { rootAfterClear.unmount(); });
  await flush();
}

// ── ⑤ 边界态：保活跨开合（open false->true）+ 记忆值不在 overview 选项 ──
{
  window.localStorage.clear();
  writeTasklistFilters("", { domain: "已归档领域", priority: "P0" });
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const calls: QueryCall[] = [];
  const bindings = makeBindings(calls);
  const root = createRoot(rootEl);

  await renderPanel(root, bindings, { open: true });
  await openListTab();
  ok(
    readControlValue("tl-domain-filter") === "已归档领域" &&
      readControlValue("tl-priority-filter") === "P0",
    "remembered domain/priority absent from overview options still display accurately on the trigger",
  );

  // 保持组件挂载：open false → 外部清 storage → open true，重新同步 storage。
  await renderPanel(root, bindings, { open: false });
  window.localStorage.removeItem(tasklistFilterStorageKey(""));
  await renderPanel(root, bindings, { open: true });
  ok(
    readControlValue("tl-domain-filter") === "" && readControlValue("tl-priority-filter") === "",
    "kept-mounted reopen (open false -> true) resyncs filters from localStorage",
  );

  await act(async () => { root.unmount(); });
  await flush();
}

dom.window.close();

// ── ⑥ 验收 4：三语文案 + 只读红线静态检查 ─────────────────────────────
{
  ok(zh["tasklist.list.resetFilters"] === "重置筛选", "zh resetFilters copy");
  ok(zhTW["tasklist.list.resetFilters"] === "重設篩選", "zh-TW resetFilters copy");
  ok(en["tasklist.list.resetFilters"] === "Reset filters", "en resetFilters copy");

  const here = fileURLToPath(new URL(".", import.meta.url));
  const panelSrc = readFileSync(`${here}../components/TasklistPanel.tsx`, "utf8");
  ok(
    panelSrc.includes('data-testid="tl-reset-filters"') &&
      panelSrc.includes("readTasklistFilters") &&
      panelSrc.includes("writeTasklistFilters") &&
      panelSrc.includes("clearTasklistFilters"),
    "TasklistPanel wires reset button and tasklistFilterMemory helpers",
  );
  // 只读红线守卫：本件纯前端 localStorage 偏好，不新增任务写桥接。
  // tl2160 语义演进（任务书批2 拍板：写 UI 进面板，走 tl.py 通道）：退役
  // 旧桥 UpdateTask/DeleteTask 仍禁；写调用必须经 bindings 注入缝
  // （b.saveTask/b.addTask → Go 拼 tl.py set/edit/add，护栏1 probe 闸门），
  // db 直读仍恒 mode=ro（Go 面钉死）。
  ok(
    !panelSrc.includes("UpdateTask") && !panelSrc.includes("DeleteTask"),
    "read-only red line intact: no legacy UpdateTask/DeleteTask bridge calls in TasklistPanel",
  );
  ok(
    panelSrc.includes("b.saveTask") && panelSrc.includes("b.addTask") && panelSrc.includes("probeWrite"),
    "tl2160: writes ride the bindings seam (tl.py channel) behind the probe gate",
  );
}

console.log(`\ntl1907: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
