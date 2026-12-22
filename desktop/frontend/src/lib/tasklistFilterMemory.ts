// tl1907：任务面板任务列表筛选条件按项目独立记忆。
//
// 持久化形态对齐仓内面板级 UI 偏好先例（collabChatMemory.ts /
// recoveryExpandedMemory.ts / sessionWallPrefs.ts / WorkspaceMediaPreview.tsx）：
//   - 纯前端 localStorage 单一真相源（无模块级内存缓存，避免与 storage 漂移），
//     不碰 Go 侧配置面、不改 TasklistQueryFilters 结构与只读查询红线；
//   - 按数据源作用域分 key：
//       * 全局态（selRoot 为空） → `reasonix.tasklist.filters:global`
//       * 项目态（非空 root）    → `reasonix.tasklist.filters:project:<normRoot>`
//     路径归一化统一反斜杠→正斜杠、去尾斜杠、全小写（同 recoveryExpandedMemory.ts
//     防 Windows 路径大小写/斜杠漂移）；
//   - 仅持久化 7 个筛选字段的非默认值（6 个字符串字段存非空串；tl2420 的
//     targetPack 数值字段存非 0 整数——0=不过滤不落盘）；全空时直接删除对应 key，
//     不留 `{}` 垃圾；
//   - 损坏 JSON / 私密模式 / 存储配额异常静默回落默认 `{}`，绝不阻塞面板。

import type { TasklistQueryFilters } from "./bridge";

export const TASKLIST_FILTER_STORAGE_PREFIX = "reasonix.tasklist.filters:";

const FILTER_STRING_FIELDS = [
  "search",
  "status",
  "priority",
  "domain",
  "createdFrom",
  "createdTo",
] as const;

/** tl2420：数值筛选字段（目标版本）。0 = 不过滤（与「未持久化」同义）。 */
const FILTER_NUMBER_FIELDS = ["targetPack"] as const;

/** tl1971 起导出共用：任务面板视图态记忆（tasklistViewMemory.ts）走同一条
 * 路径归一化，保证整个任务面板命名空间下 key 隔离口径只有这一套。 */
export function normalizeProjectRoot(root: string): string {
  const unified = root.trim().replaceAll("\\", "/");
  if (!unified) return "";
  const stripped = unified.length > 1 ? unified.replace(/\/+$/, "") : unified;
  return (stripped || "/").toLowerCase();
}

/** 根据项目 root（空串 = 全局）推导 localStorage key，保证全局与各项目严格隔离。 */
export function tasklistFilterStorageKey(root: string): string {
  const normalized = normalizeProjectRoot(root);
  return normalized
    ? `${TASKLIST_FILTER_STORAGE_PREFIX}project:${normalized}`
    : `${TASKLIST_FILTER_STORAGE_PREFIX}global`;
}

/** 仅保留 TasklistQueryFilters 中 7 个 UI 筛选字段的非默认值（6 字符串存非空
 * 串 + tl2420 targetPack 存非 0 整数），过滤脏数据与空串/0。 */
export function normalizeTasklistFilters(raw: unknown): TasklistQueryFilters {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const src = raw as Record<string, unknown>;
  const out: TasklistQueryFilters = {};
  for (const field of FILTER_STRING_FIELDS) {
    const value = src[field];
    if (typeof value === "string" && value.length > 0) {
      out[field] = value;
    }
  }
  for (const field of FILTER_NUMBER_FIELDS) {
    const value = src[field];
    if (typeof value === "number" && Number.isInteger(value) && value !== 0) {
      out[field] = value;
    }
  }
  return out;
}

/** 是否存在任意非默认筛选条件（驱动「重置筛选」按钮可用态与空存储清理）。 */
export function hasActiveTasklistFilters(filters: TasklistQueryFilters): boolean {
  for (const field of FILTER_STRING_FIELDS) {
    const value = filters[field];
    if (typeof value === "string" && value.length > 0) return true;
  }
  for (const field of FILTER_NUMBER_FIELDS) {
    const value = filters[field];
    if (typeof value === "number" && value !== 0) return true;
  }
  return false;
}

/** 现读指定作用域记忆的筛选条件（SSOT 直读 storage；无记录或损坏值回落 `{}`）。 */
export function readTasklistFilters(root: string): TasklistQueryFilters {
  if (typeof window === "undefined") return {};
  try {
    const raw = window.localStorage.getItem(tasklistFilterStorageKey(root));
    if (!raw) return {};
    return normalizeTasklistFilters(JSON.parse(raw));
  } catch {
    return {};
  }
}

/** 写入指定作用域筛选记忆；所有筛选均为空时直接清 key，避免残留 `{}`。 */
export function writeTasklistFilters(root: string, filters: TasklistQueryFilters): void {
  if (typeof window === "undefined") return;
  const clean = normalizeTasklistFilters(filters);
  const key = tasklistFilterStorageKey(root);
  try {
    if (hasActiveTasklistFilters(clean)) {
      window.localStorage.setItem(key, JSON.stringify(clean));
    } else {
      window.localStorage.removeItem(key);
    }
  } catch {
    // 存储失败（私密模式/配额满）仅损失跨开合记忆，不阻塞当次会话筛选。
  }
}

/** 显式清除指定作用域的筛选记忆（重置按钮调用；不影响其他项目记忆）。 */
export function clearTasklistFilters(root: string): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.removeItem(tasklistFilterStorageKey(root));
  } catch {
    // 存储不可用时静默忽略。
  }
}
