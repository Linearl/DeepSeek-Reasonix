// tl2160 第12项 — watching 观察期解析（note → 起算日/进度/满两周提示）。
//
// 格式约定（随件定义，交付报告同步）：
//   现行 note（tl.py `set watching --note` 落 commit_ref 列）格式：
//     「观察期 20261216→20261230」
//   解析规则：note 中含「观察期」字样，其后第一个 8 位数字串=起算日；
//   「→」（或 ASCII "->"）后第一个 8 位数字串=截止日；箭头两侧空白容忍。
//   观察窗 = 14 天（宪法 D13 watching 语义：满两周无复发 → verified）。
// 降级：无「观察期」字样 / 数字串缺位 / 日期非法（如 20261332）→ 返回
// null，调用方不渲染进度、不报错（验收：解析失败优雅降级）。

/** 观察窗天数（满两周 → 可升 verified 提示）。 */
export const TASKLIST_WATCH_WINDOW_DAYS = 14;

export interface TasklistWatchPeriod {
  /** 起算日 YYYY-MM-DD（展示用，从 YYYYMMDD 归一）。 */
  start: string;
  /** 截止日 YYYY-MM-DD（note 未给时为空串）。 */
  end: string;
  /** 已过整天数（今天−起算日，未满 1 天=0，未来起算钳 0）。 */
  elapsedDays: number;
  /** 满 14 天（观察窗走完）→ 「可升 verified」提示。 */
  windowDone: boolean;
}

const WATCH_RE = /观察期\s*(\d{8})\s*(?:→|->)\s*(\d{8})/;
const WATCH_START_ONLY_RE = /观察期\s*(\d{8})/;

function yyyymmddToDate(s: string): Date | null {
  const y = Number(s.slice(0, 4));
  const mo = Number(s.slice(4, 6));
  const d = Number(s.slice(6, 8));
  if (mo < 1 || mo > 12 || d < 1 || d > 31) return null;
  const date = new Date(Date.UTC(y, mo - 1, d));
  // 反向校验：Date 自动进位（20261332 → 2027 月溢出）≠ 原串即非法。
  if (date.getUTCFullYear() !== y || date.getUTCMonth() !== mo - 1 || date.getUTCDate() !== d) return null;
  return date;
}

function toDisplay(s: string): string {
  return `${s.slice(0, 4)}-${s.slice(4, 6)}-${s.slice(6, 8)}`;
}

/** 解析 watching 行的观察期。today 缺省=当前 UTC 日（测试注入固定日）。
 *  返回 null = 无观察期字段或非法（调用方零渲染零报错）。 */
export function parseTasklistWatchPeriod(note: string, today: Date = new Date()): TasklistWatchPeriod | null {
  const m = (note ?? "").match(WATCH_RE) ?? (note ?? "").match(WATCH_START_ONLY_RE);
  if (!m) return null;
  const start = yyyymmddToDate(m[1]);
  if (!start) return null;
  const end = m[2] ? yyyymmddToDate(m[2]) : null;
  // 截止日在但非法 → 整体降级（note 格式已破坏，半截信息不可信）。
  if (m[2] && !end) return null;
  const todayUtc = Date.UTC(today.getUTCFullYear(), today.getUTCMonth(), today.getUTCDate());
  const elapsedMs = todayUtc - Date.UTC(start.getUTCFullYear(), start.getUTCMonth(), start.getUTCDate());
  const elapsedDays = Math.max(0, Math.floor(elapsedMs / 86400000));
  return {
    start: toDisplay(m[1]),
    end: end ? toDisplay(m[2]) : "",
    elapsedDays,
    windowDone: elapsedDays >= TASKLIST_WATCH_WINDOW_DAYS,
  };
}
