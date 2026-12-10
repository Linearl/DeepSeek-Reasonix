// tl2159 — 任务面板/详情弹窗共享的 8 态字典与标签出口（原 TasklistPanel
// 内联表上提：弹窗复用同一映射，展示口径单点不漂移）。

import type { Translator } from "./i18n";

/** tl.py 的 8 态（固定序；状态分布按此展示）。 */
export const TASKLIST_STATUS_KEYS = ["pending", "in_progress", "partial", "watching", "blocked", "done", "verified", "cancelled"] as const;

/** 8 态 → 三语字典键（显式映射；t() 的 DictKey 是逐键验字典的 union，
 * 模板字面量动态键类型过不了——显式表既类型安全又保未知态原样展示）。 */
export type TasklistStatusDictKey =
  | "tasklist.status.pending"
  | "tasklist.status.in_progress"
  | "tasklist.status.partial"
  | "tasklist.status.watching"
  | "tasklist.status.blocked"
  | "tasklist.status.done"
  | "tasklist.status.verified"
  | "tasklist.status.cancelled";

export const TASKLIST_STATUS_DICT: Record<string, TasklistStatusDictKey> = {
  pending: "tasklist.status.pending",
  in_progress: "tasklist.status.in_progress",
  partial: "tasklist.status.partial",
  watching: "tasklist.status.watching",
  blocked: "tasklist.status.blocked",
  done: "tasklist.status.done",
  verified: "tasklist.status.verified",
  cancelled: "tasklist.status.cancelled",
};

/** 状态标签统一出口：命中字典走三语；未登记态原样展示（防御性）。 */
export function tasklistStatusLabel(status: string, t: Translator): string {
  const key = TASKLIST_STATUS_DICT[status];
  return key ? t(key) : status;
}
