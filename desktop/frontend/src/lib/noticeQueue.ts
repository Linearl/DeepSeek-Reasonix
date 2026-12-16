// tl2274：统一通知队列 store —— 三面板（AskBackgroundToasts / DevNotificationsPanel /
// CollabNotificationsPanel）共用的底层队列与生命周期层。
//
// 立项依据（任务书 tl2274）：三套通知面板并存各管各队列；竞品 zcode 有统一 toast
// 组件按 item.id 队列渲染（packages/ui/src/components/ui/toast.tsx:147-165，协调线
// 补证）。本模块把「id 键、去重、TTL/手动关、max 同屏」收口为一处，三面板只保留
// 各自 UI 外壳（UI 准则 9 常显面零改动）与家族副作用（切 tab / markRead / 清空）。
//
// 三族（family）与真相源（防双真相源腐化——失败模式族①）：
//   ask-bg  活队列：前端 ask:background 事件权威，条目实体存本 store；
//   dev     活队列：后端 DevNotifySnapshot 权威，面板 reconcile 效应把 snapshot
//           同步进 store（store 不持久，snapshot 外的条目即被清）；本族 TTL 关闭
//           （expiresAt 仅入 payload 语义由后端裁决，前端提前收走=行为变更）；
//   collab  读投影：notifyArchive（localStorage 留档）权威，本 store 只按数组
//           身份校验重投影——归档浏览器的 200 FIFO + 1s 去重 + 分页语义全留在
//           archive 层，store 不复制第二份真相。
//
// 生命周期词汇（三族同一套）：
//   enqueueNotice  入队/同 id 刷新（去重收口：同 id 双发只占一条）；
//   dismissNotice  手动关闭（「点击消亡」= dismiss + 家族副作用，同一条 removal 路）；
//   sweepExpiredNotices  TTL 到期清扫（200ms tick，仅有 TTL 条目时起 interval）；
//   clearFamilyNotices   活族卸载清场（面板 unmount 调用；collab 是投影，no-op）。
//
// max 同屏：活族默认 5（ask-bg/dev），超出逐出族内最旧；collab 不限。测试缝
// setNoticeQueueMaxForTest 可调。深层「持久化通知中心」不在本期（任务书 non-goal）。

import { useCallback, useSyncExternalStore } from "react";
import { listNotifications, onNotifyArchiveChange, type NotifyArchiveEntry } from "./notifyArchive";

/** 三面板对应的队列族。 */
export type NoticeFamily = "ask-bg" | "dev" | "collab";

/** 条目实体存本 store 的族（collab 是读投影，不入 Map）。 */
export type LiveNoticeFamily = Exclude<NoticeFamily, "collab">;

export type NoticeLevel = "info" | "warn" | "error";

export interface NoticeInput<T = unknown> {
  /** 全局唯一键（同族双发去重的依据；跨族带前缀防撞）。 */
  id: string;
  family: NoticeFamily;
  text: string;
  level: NoticeLevel;
  detail?: string;
  /** epoch ms 到期时刻；缺省/null = 无自动到期（消亡只走手动/事件/清场）。 */
  expiresAt?: number | null;
  /** 家族私有数据（ask-bg 的 tab/ask 元数据、dev 的原始 DevNotification、collab 的留档条目）。 */
  payload?: T;
}

export interface NoticeEntry<T = unknown> {
  id: string;
  family: NoticeFamily;
  text: string;
  level: NoticeLevel;
  detail?: string;
  /** 首次入队时刻（epoch ms）；同 id 刷新不改。 */
  createdAt: number;
  expiresAt: number | null;
  payload: T;
}

/** 活族同屏上限默认值；collab 不限（archive 200 FIFO + 面板分页兜底）。 */
const DEFAULT_FAMILY_MAX: Record<LiveNoticeFamily, number> = { "ask-bg": 5, dev: 5 };

/** TTL 清扫粒度：与原 AskBackgroundToasts 的 200ms tick 同档（到期感知精度不变）。 */
const SWEEP_TICK_MS = 200;

// ── store 本体 ──────────────────────────────────────────────────────────────
// Map 保插入序：族内最旧 = 首个该族条目（cap 逐出目标）；moveToEnd 刷新 =
// delete+set（对齐旧 ask-bg「filter+push」的重现语义：同 ask 重发沉底）。
const entries = new Map<string, NoticeEntry>();
const familyMaxOverrides = new Map<LiveNoticeFamily, number>();
const familyVersions = new Map<NoticeFamily, number>();
const familySnapshots = new Map<NoticeFamily, { version: number; list: NoticeEntry[] }>();
const listeners = new Set<() => void>();

let sweepTimer: ReturnType<typeof setInterval> | null = null;

// collab 投影缓存（按 listNotifications() 数组身份校验失效——archive 复位缝
// resetNotifyArchiveForTest 不发事件，身份校验是唯一可靠的失效信号）。
let collabSource: readonly NotifyArchiveEntry[] | null = null;
let collabProjection: NoticeEntry[] = [];
let collabListenerInstalled = false;

function familyVersion(family: NoticeFamily): number {
  return familyVersions.get(family) ?? 0;
}

function bumpFamily(family: NoticeFamily): void {
  familyVersions.set(family, familyVersion(family) + 1);
}

function emit(): void {
  for (const cb of listeners) cb();
}

function familyMax(family: LiveNoticeFamily): number {
  return familyMaxOverrides.get(family) ?? DEFAULT_FAMILY_MAX[family];
}

/** 族内超限逐出最旧（Map 插入序首个该族条目）。 */
function evictFamilyOverflow(family: LiveNoticeFamily): void {
  let count = 0;
  for (const e of entries.values()) {
    if (e.family === family) count++;
  }
  while (count > familyMax(family)) {
    let oldest: NoticeEntry | null = null;
    for (const e of entries.values()) {
      if (e.family === family) {
        oldest = e;
        break;
      }
    }
    if (!oldest) break;
    entries.delete(oldest.id);
    count--;
  }
}

function hasTtlEntries(): boolean {
  for (const e of entries.values()) {
    if (e.expiresAt !== null) return true;
  }
  return false;
}

function ensureSweepTimer(): void {
  if (sweepTimer) return;
  sweepTimer = setInterval(() => {
    sweepExpiredNotices();
  }, SWEEP_TICK_MS);
}

function stopSweepTimerIfIdle(): void {
  if (!sweepTimer) return;
  if (hasTtlEntries()) return;
  clearInterval(sweepTimer);
  sweepTimer = null;
}

/**
 * 入队或同 id 刷新（去重收口）。返回 "enqueued"（新条目）| "refreshed"（同 id
 * 刷新——只渲染一条的语义由本方法的 id 键保证）。opts.moveToEnd：刷新时把条目
 * 沉到队尾（旧 ask-bg「filter+push」的重现语义）；缺省原地刷新（dev reconcile
 * 重放 snapshot 时不打乱首见顺序）。
 */
export function enqueueNotice<T>(
  input: NoticeInput<T>,
  opts: { moveToEnd?: boolean } = {},
): "enqueued" | "refreshed" {
  const existing = entries.get(input.id);
  const expiresAt = input.expiresAt ?? null;
  if (existing) {
    existing.text = input.text;
    existing.level = input.level;
    existing.detail = input.detail;
    existing.expiresAt = expiresAt;
    existing.payload = input.payload;
    if (opts.moveToEnd) {
      entries.delete(input.id);
      entries.set(input.id, existing);
    }
  } else {
    entries.set(input.id, {
      id: input.id,
      family: input.family,
      text: input.text,
      level: input.level,
      ...(input.detail !== undefined ? { detail: input.detail } : {}),
      createdAt: Date.now(),
      expiresAt,
      payload: input.payload as T,
    });
    if (input.family !== "collab") evictFamilyOverflow(input.family);
  }
  if (expiresAt !== null) ensureSweepTimer();
  bumpFamily(input.family);
  emit();
  stopSweepTimerIfIdle();
  return existing ? "refreshed" : "enqueued";
}

/**
 * 手动关闭（「关闭」与「点击」两路消亡共用同一条 removal 收口——点击路径 =
 * dismiss + 家族副作用，互不干扰性由此平凡成立）。collab 投影条目不在 Map
 * （archive 行无关闭钮，清空走 clearNotifications → 投影重建），返回 false。
 */
export function dismissNotice(id: string): boolean {
  const existing = entries.get(id);
  if (!existing) return false;
  entries.delete(id);
  bumpFamily(existing.family);
  emit();
  stopSweepTimerIfIdle();
  return true;
}

/** 按谓词批量移除某族（ask-bg 的终态收尾 / 自切 tab 退场 / dev reconcile 对账）。 */
export function dismissNoticesWhere(
  family: NoticeFamily,
  pred: (entry: NoticeEntry) => boolean,
): number {
  let removed = 0;
  for (const e of [...entries.values()]) {
    if (e.family === family && pred(e)) {
      entries.delete(e.id);
      removed++;
    }
  }
  if (removed > 0) {
    bumpFamily(family);
    emit();
    stopSweepTimerIfIdle();
  }
  return removed;
}

/** 活族卸载清场：面板 unmount 调用（无展示面即无活条目；既有测试的卸载清场契约）。 */
export function clearFamilyNotices(family: NoticeFamily): void {
  if (family === "collab") return; // 投影族无实体可清（真相源在 notifyArchive）
  dismissNoticesWhere(family, () => true);
}

/**
 * TTL 到期清扫。公开为测试缝（用例直接喂 now，免真等表）；interval tick 亦走
 * 此收口。到期判定 `expiresAt <= now` 与原组件 `deadlineAt > clock` 保留式同刻。
 */
export function sweepExpiredNotices(now: number = Date.now()): number {
  let removed = 0;
  const touched = new Set<NoticeFamily>();
  for (const e of [...entries.values()]) {
    if (e.expiresAt !== null && e.expiresAt <= now) {
      entries.delete(e.id);
      touched.add(e.family);
      removed++;
    }
  }
  if (removed > 0) {
    for (const f of touched) bumpFamily(f);
    emit();
    stopSweepTimerIfIdle();
  }
  return removed;
}

function installCollabListener(): void {
  if (collabListenerInstalled) return;
  collabListenerInstalled = true;
  // archive 变化 → 重建投影 + 通知订阅者。archive 是唯一写者，本投影无第二真相。
  onNotifyArchiveChange((next) => {
    collabSource = next;
    collabProjection = projectCollab(next);
    bumpFamily("collab");
    emit();
  });
}

function projectCollab(source: readonly NotifyArchiveEntry[]): NoticeEntry[] {
  return source.map((e) => ({
    id: e.id,
    family: "collab" as const,
    text: e.text,
    level: e.level,
    ...(e.detail !== undefined ? { detail: e.detail } : {}),
    createdAt: e.at,
    expiresAt: null,
    payload: e,
  }));
}

/**
 * 某族当前可见条目（插入序）。useSyncExternalStore 的 getSnapshot 必须返回稳定
 * 身份——按族版本缓存；collab 按 archive 数组身份校验（复位缝不发事件，身份校验
 * 是唯一可靠失效信号）。
 */
export function getVisibleNotices(family: NoticeFamily): NoticeEntry[] {
  if (family === "collab") {
    const source = listNotifications();
    if (collabSource !== source) {
      installCollabListener();
      collabSource = source;
      collabProjection = projectCollab(source);
    }
    return collabProjection;
  }
  const version = familyVersion(family);
  const cached = familySnapshots.get(family);
  if (cached && cached.version === version) return cached.list;
  const list: NoticeEntry[] = [];
  for (const e of entries.values()) {
    if (e.family === family) list.push(e);
  }
  familySnapshots.set(family, { version, list });
  return list;
}

/** 订阅缝（useSyncExternalStore 用；模块级稳定身份，React 只重订用于真卸载）。 */
export function subscribeNoticeQueue(cb: () => void): () => void {
  listeners.add(cb);
  return () => {
    listeners.delete(cb);
  };
}

/** 面板消费 hook：某族可见条目 + 手动关闭。 */
export function useNoticeQueue<T = unknown>(family: NoticeFamily): {
  notices: NoticeEntry<T>[];
  dismiss: (id: string) => void;
} {
  const notices = useSyncExternalStore(
    subscribeNoticeQueue,
    () => getVisibleNotices(family),
  ) as NoticeEntry<T>[];
  const dismiss = useCallback((id: string) => {
    dismissNotice(id);
  }, []);
  return { notices, dismiss };
}

// ── 测试缝 ──────────────────────────────────────────────────────────────────

/** 临时改写活族同屏上限（null = 复位默认）；破坏即红用例用大上限证零丢失。 */
export function setNoticeQueueMaxForTest(family: LiveNoticeFamily, max: number | null): void {
  if (max === null) familyMaxOverrides.delete(family);
  else familyMaxOverrides.set(family, max);
}

/** 复位 store 内存态（interval 停、投影缓存清；collab 监听器保持模块级幂等）。 */
export function resetNoticeQueueForTest(): void {
  entries.clear();
  familyMaxOverrides.clear();
  familyVersions.clear();
  familySnapshots.clear();
  if (sweepTimer) {
    clearInterval(sweepTimer);
    sweepTimer = null;
  }
  collabSource = null;
  collabProjection = [];
}
