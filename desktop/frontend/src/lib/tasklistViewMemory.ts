// tl1971：任务面板视图态（tab 停留位 + 任务列表排序选择）按项目独立记忆。
//
// 持久化体系对齐 tl1907（tasklistFilterMemory.ts）——同命名空间同后端，不建
// 第二套真相源：
//   - 纯前端 localStorage 单一真相源（无模块级内存缓存，storage 外部变化立即可见）；
//   - 路径归一化直接复用 tasklistFilterMemory.normalizeProjectRoot（反斜杠→正
//     斜杠、去尾斜杠、全小写，防 Windows 路径漂移）；
//   - key 形态同族：
//       * 全局态（selRoot 为空） → `reasonix.tasklist.view:global`
//       * 项目态（非空 root）    → `reasonix.tasklist.view:project:<normRoot>`
//   - 视图态整体等于默认值时直接删除对应 key，不留垃圾；
//   - 损坏 JSON / 私密模式 / 存储配额异常静默回落默认视图，绝不阻塞面板。
//
// 排序语义（任务书口径）：三键 = 编号 / 优先级 / 创建日期；P0<P1<P2<P3（P0
// 最前）；排序在前端本地排（QueryTasks 返回后），Go 侧查询通道无 order 参数。

import { normalizeProjectRoot } from "./tasklistFilterMemory";

export const TASKLIST_VIEW_STORAGE_PREFIX = "reasonix.tasklist.view:";

export type TasklistTab = "overview" | "list";
/** "" = 未排序（保持查询默认序，Go 侧 ORDER BY num DESC）。 */
export type TasklistSortKey = "" | "num" | "priority" | "created";
export type TasklistSortDir = "asc" | "desc";

export interface TasklistViewState {
  /** 上次停留的 tab；重开面板按当前作用域恢复。 */
  tab: TasklistTab;
  /** 排序键；"" = 查询默认序。 */
  sortKey: TasklistSortKey;
  /** 排序方向；仅 sortKey 非空时有意义。 */
  sortDir: TasklistSortDir;
}

export const DEFAULT_TASKLIST_VIEW: TasklistViewState = {
  tab: "overview",
  sortKey: "",
  sortDir: "asc",
};

const TAB_VALUES: readonly TasklistTab[] = ["overview", "list"];
const SORT_KEY_VALUES: readonly TasklistSortKey[] = ["", "num", "priority", "created"];
const SORT_DIR_VALUES: readonly TasklistSortDir[] = ["asc", "desc"];

/** 根据项目 root（空串 = 全局）推导 localStorage key，保证全局与各项目严格隔离。 */
export function tasklistViewStorageKey(root: string): string {
  const normalized = normalizeProjectRoot(root);
  return normalized
    ? `${TASKLIST_VIEW_STORAGE_PREFIX}project:${normalized}`
    : `${TASKLIST_VIEW_STORAGE_PREFIX}global`;
}

/** 白名单归一化：只收合法枚举值，脏数据逐字段回落默认（ tab=overview / 不排序）。 */
export function normalizeTasklistView(raw: unknown): TasklistViewState {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return { ...DEFAULT_TASKLIST_VIEW };
  const src = raw as Record<string, unknown>;
  const tab = TAB_VALUES.includes(src.tab as TasklistTab) ? (src.tab as TasklistTab) : DEFAULT_TASKLIST_VIEW.tab;
  const sortKey = SORT_KEY_VALUES.includes(src.sortKey as TasklistSortKey)
    ? (src.sortKey as TasklistSortKey)
    : DEFAULT_TASKLIST_VIEW.sortKey;
  const sortDir = SORT_DIR_VALUES.includes(src.sortDir as TasklistSortDir)
    ? (src.sortDir as TasklistSortDir)
    : DEFAULT_TASKLIST_VIEW.sortDir;
  return { tab, sortKey, sortDir };
}

function isDefaultView(view: TasklistViewState): boolean {
  return (
    view.tab === DEFAULT_TASKLIST_VIEW.tab &&
    view.sortKey === DEFAULT_TASKLIST_VIEW.sortKey &&
    view.sortDir === DEFAULT_TASKLIST_VIEW.sortDir
  );
}

/** 现读指定作用域记忆的视图态（SSOT 直读 storage；无记录或损坏值回落默认）。 */
export function readTasklistView(root: string): TasklistViewState {
  if (typeof window === "undefined") return { ...DEFAULT_TASKLIST_VIEW };
  try {
    const raw = window.localStorage.getItem(tasklistViewStorageKey(root));
    if (!raw) return { ...DEFAULT_TASKLIST_VIEW };
    return normalizeTasklistView(JSON.parse(raw));
  } catch {
    return { ...DEFAULT_TASKLIST_VIEW };
  }
}

/** 写入指定作用域视图态；整体等于默认值时直接清 key，避免残留垃圾。 */
export function writeTasklistView(root: string, view: TasklistViewState): void {
  if (typeof window === "undefined") return;
  const key = tasklistViewStorageKey(root);
  try {
    if (isDefaultView(view)) {
      window.localStorage.removeItem(key);
    } else {
      window.localStorage.setItem(key, JSON.stringify(view));
    }
  } catch {
    // 存储失败（私密模式/配额满）仅损失跨开合记忆，不阻塞当次会话视图。
  }
}

/** 显式清除指定作用域的视图态记忆（预留对称出口；不影响其他项目记忆）。 */
export function clearTasklistView(root: string): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.removeItem(tasklistViewStorageKey(root));
  } catch {
    // 存储不可用时静默忽略。
  }
}

// ── tl2281 — 统计子卡片图表形态（bar|pie）跨会话记忆 ─────────────────
// 全局单键：图表形态是显示偏好，与数据作用域（tab/排序的 per-scope 语义）
// 无关——随作用域切换会让「全局开饼图、项目内变条形」无意义跳变（决策
// 待裁见交付报告；同命名空间同后端，不构成第二真相源）。

export const TASKLIST_CHART_MODES_STORAGE_KEY = "reasonix.tasklist.chartmodes";

export type TasklistChartCard = "status" | "domain" | "prio";
export type TasklistChartMode = "bar" | "pie";

export interface TasklistChartModes {
  status: TasklistChartMode;
  domain: TasklistChartMode;
  prio: TasklistChartMode;
}

export const DEFAULT_TASKLIST_CHART_MODES: TasklistChartModes = {
  status: "bar",
  domain: "bar",
  prio: "bar",
};

const CHART_CARD_VALUES: readonly TasklistChartCard[] = ["status", "domain", "prio"];
const CHART_MODE_VALUES: readonly TasklistChartMode[] = ["bar", "pie"];

/** 白名单归一化：脏 JSON 逐卡回落 bar（缺字段/非法值一律默认形态）。 */
export function normalizeTasklistChartModes(raw: unknown): TasklistChartModes {
  const next: TasklistChartModes = { ...DEFAULT_TASKLIST_CHART_MODES };
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return next;
  const src = raw as Record<string, unknown>;
  for (const card of CHART_CARD_VALUES) {
    if (CHART_MODE_VALUES.includes(src[card] as TasklistChartMode)) next[card] = src[card] as TasklistChartMode;
  }
  return next;
}

function isDefaultChartModes(modes: TasklistChartModes): boolean {
  return CHART_CARD_VALUES.every((card) => modes[card] === DEFAULT_TASKLIST_CHART_MODES[card]);
}

/** 现读图表形态记忆（SSOT 直读 storage；无记录或损坏值回落全 bar）。 */
export function readTasklistChartModes(): TasklistChartModes {
  if (typeof window === "undefined") return { ...DEFAULT_TASKLIST_CHART_MODES };
  try {
    const raw = window.localStorage.getItem(TASKLIST_CHART_MODES_STORAGE_KEY);
    if (!raw) return { ...DEFAULT_TASKLIST_CHART_MODES };
    return normalizeTasklistChartModes(JSON.parse(raw));
  } catch {
    return { ...DEFAULT_TASKLIST_CHART_MODES };
  }
}

/** 写入图表形态记忆；整体等于默认值时直接清 key，避免残留垃圾（同视图态约定）。 */
export function writeTasklistChartModes(modes: TasklistChartModes): void {
  if (typeof window === "undefined") return;
  try {
    if (isDefaultChartModes(modes)) {
      window.localStorage.removeItem(TASKLIST_CHART_MODES_STORAGE_KEY);
    } else {
      window.localStorage.setItem(TASKLIST_CHART_MODES_STORAGE_KEY, JSON.stringify(modes));
    }
  } catch {
    // 存储失败（私密模式/配额满）仅损失跨开合记忆，不阻塞当次会话形态。
  }
}
