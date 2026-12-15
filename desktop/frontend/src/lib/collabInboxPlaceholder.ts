// tl2233 方案 B（前端旧快照先行 / stale-while-revalidate）：协作中心信件列表
// 「上次快照」占位的持久化与读取。
//
// 为什么落 localStorage：信件面板在协作中心里按视图挂载/卸载（离开信件视图即
// 卸载，组件状态随之清空），「上次快照」必须活得比组件久。写法沿用仓内既有
// 先例（channelTabStore / collabHubState：reasonix.<域>.<名> 键 + try/catch +
// 形状校验；损坏按全新处理；存储失败只影响「先出旧数据」，绝不阻塞面板）。
//
// 口径（三条规则合起来 = 占位可证明不陈旧）：
//   ① 占位只由「默认查询的成功列表读取」写入。面板重开时筛选恒为默认值，所以
//      只需单份，不造按键映射。各写操作回读的快照口径不一（MarkRead 回默认页，
//      Delete/SetRetention 等回 Limit:1 的省流快照），一律不拿来刷新占位。
//   ② 本面板任何写操作成功即作废占位——避免重开时闪现已删除/已清理的信。
//   ③ 降级快照（锁繁忙，行集可能因锁而空）不写；超过 MAX_AGE 的占位不展示。
//
// 占位不代表新鲜：读取方只把它当「先出旧数据 + 更新中微标」的占位，挂载后
// 紧随的刷新必把它替换；刷新失败则旧数据保留并走任务 587 的错误细条。别的
// 进程在此期间的投递/清理，由那次刷新兜住（方案 A 的缓存哨兵保证刷新本身新鲜）。

/** 占位需要的最小快照形状（组件的 CollabMailSnapshot 结构上满足它）。 */
export type CollabInboxPlaceholderSnapshot = {
  revision: string;
  total: number;
  returned: number;
  truncated: boolean;
  entries: unknown[];
  degraded?: boolean;
};

/** 一次列表读取的筛选条件（页大小不在内——占位恒裁到首屏）。 */
export type CollabInboxQueryParts = {
  bucket: string;
  state: string;
  from: string;
  to: string;
  order: string;
  showDismissed: boolean;
};

/** 面板挂载时的默认查询（筛选状态初值）；占位只为它服务。 */
export const DEFAULT_COLLAB_INBOX_QUERY: CollabInboxQueryParts = {
  bucket: "all",
  state: "all",
  from: "",
  to: "",
  order: "desc",
  showDismissed: false,
};

/** isDefaultCollabInboxQuery 报告一次列表读取是否就是默认查询。 */
export function isDefaultCollabInboxQuery(parts: CollabInboxQueryParts): boolean {
  const d = DEFAULT_COLLAB_INBOX_QUERY;
  return parts.bucket === d.bucket && parts.state === d.state && parts.from === d.from
    && parts.to === d.to && parts.order === d.order && parts.showDismissed === d.showDismissed;
}

const STORE_KEY = "reasonix.collabInbox.placeholder";
const RECORD_VERSION = 1;
/** 超过这个时长的占位不再展示：隔了多天的旧信列表闪一下再被替换，不如直接读取。 */
export const COLLAB_INBOX_PLACEHOLDER_MAX_AGE_MS = 24 * 60 * 60 * 1000;

type PlaceholderRecord = { v?: unknown; at?: unknown; snapshot?: unknown };

function isSnapshotLike(value: unknown): value is CollabInboxPlaceholderSnapshot {
  if (!value || typeof value !== "object") return false;
  const v = value as Record<string, unknown>;
  if (typeof v.revision !== "string"
    || typeof v.total !== "number" || !Number.isFinite(v.total)
    || typeof v.returned !== "number" || !Number.isFinite(v.returned)
    || typeof v.truncated !== "boolean"
    || !Array.isArray(v.entries)) {
    return false;
  }
  // 条目逐个核形状：渲染面按 entry.id 取键，缺 id 的残行会让列表崩——记录只由
  // 本模块写入，正常恒通过；被外部写坏时整份按「无占位」处理。
  return v.entries.every((e) => !!e && typeof e === "object" && typeof (e as Record<string, unknown>).id === "string");
}

/** 把快照裁到首屏：占位只承载「打开即有内容」的第一页，总数与截断位照实。 */
export function trimCollabInboxSnapshotToFirstPage<T extends CollabInboxPlaceholderSnapshot>(
  snapshot: T,
  firstPageSize: number,
): T {
  if (snapshot.entries.length <= firstPageSize) return snapshot;
  return {
    ...snapshot,
    entries: snapshot.entries.slice(0, firstPageSize),
    returned: Math.min(snapshot.returned, firstPageSize),
    truncated: true,
  };
}

/** loadCollabInboxPlaceholder 读取默认查询的上次快照；无/损坏/过期一律回 null。 */
export function loadCollabInboxPlaceholder(now: number = Date.now()): CollabInboxPlaceholderSnapshot | null {
  try {
    if (typeof window === "undefined") return null;
    const raw = window.localStorage.getItem(STORE_KEY);
    if (!raw) return null;
    const rec: unknown = JSON.parse(raw);
    if (!rec || typeof rec !== "object") return null;
    const { v, at, snapshot } = rec as PlaceholderRecord;
    if (v !== RECORD_VERSION || typeof at !== "number" || !Number.isFinite(at)) return null;
    if (now - at > COLLAB_INBOX_PLACEHOLDER_MAX_AGE_MS || at - now > 60_000) return null; // 过期，或时钟明显回拨
    if (snapshot && isSnapshotLike(snapshot) && !snapshot.degraded) return snapshot;
    return null;
  } catch {
    return null;
  }
}

/** saveCollabInboxPlaceholder 以一次成功的默认查询读取刷新占位（降级快照不写）。 */
export function saveCollabInboxPlaceholder<T extends CollabInboxPlaceholderSnapshot>(
  snapshot: T,
  firstPageSize: number,
  now: number = Date.now(),
): void {
  if (snapshot.degraded) return;
  try {
    const record = { v: RECORD_VERSION, at: now, snapshot: trimCollabInboxSnapshotToFirstPage(snapshot, firstPageSize) };
    window.localStorage.setItem(STORE_KEY, JSON.stringify(record));
  } catch {
    // 私密模式 / 配额：只影响下次打开「先出旧数据」，不阻塞任何操作。
  }
}

/** invalidateCollabInboxPlaceholder 作废占位（写操作成功后调用；无占位时为空操作）。 */
export function invalidateCollabInboxPlaceholder(): void {
  try {
    if (typeof window === "undefined") return;
    window.localStorage.removeItem(STORE_KEY);
  } catch {
    // 同上：作废失败最多让占位多活到下一次成功读取，由紧随的刷新兜住。
  }
}
