// tl2033：会话「上次实测上下文长度」（context_baseline sidecar 记录）的前端缓存。
//
// 938 purpose 同模式：树 payload 刻意不带 baseline（每行读 sidecar 的代价不值得），
// hover 按需拉取，结果进模块级缓存，订阅者即时重渲染。
//
// 与 purpose 的三点差异（都服务侧栏性能红线与「上次实测」口径）：
//   ① 双入口：行 mouseEnter 走 ensureSessionContextBaseline（30s/路径节流——
//     拖刷多行不逐行读 sidecar，workbench 原生 title 与 classic 卡两个出口共用）；
//     classic 卡开卡走 loadSessionContextBaseline 真读（350ms 去抖=真实 hover
//     意图，保证卡上数字=开卡瞬间的落盘实测）。
//   ② baseline 随会话生长（新可信采样落盘新锚），故无 purpose 式永久短路——
//     节流窗过期即重读，活会话两次 hover 之间读数可能前进。
//   ③ 仅值/状态变化才 notify——不变的重拉静默兑现，hover 不会因无谓 notify
//     触发整树重渲染。
//
// 失败语义（587/938 同款）：拉取失败不缓存失败态（下次 hover 重试），错误交给
// 调用方；本模块只负责「成功读口」的存取与订阅。

import { app } from "./bridge";

export type SessionContextBaseline = {
  promptTokens: number;
  completionTokens: number;
  coveredChars: number;
  imageTokens: number;
  providerName: string;
  modelRef: string;
  sampledAtMs: number;
};

const cache = new Map<string, SessionContextBaseline>();
const loaded = new Set<string>();
const fetchedAt = new Map<string, number>();
const listeners = new Set<() => void>();

// 行 mouseEnter 的重拉节流：拖刷多行不产生逐行 sidecar 读（每路径 30s 至多一次）；
// 活会话的新实测最多迟到 30s——仍是「上次实测」口径。classic 卡开卡另有不节流的
// 真读（350ms 去抖=真实 hover 意图，单文件小读）。
const REFETCH_MIN_INTERVAL_MS = 30_000;

function notify(): void {
  for (const listener of listeners) listener();
}

function sameMeasurement(a: SessionContextBaseline | undefined, b: SessionContextBaseline | null): boolean {
  // 双无=同态：undefined（缓存里没有值）与 null（后端答无实测）都算「无数据」，
  // 反复 hover 一个无实测会话不得每次都 notify。
  if (!a || !b) return !a && !b;
  return a.promptTokens === b.promptTokens && a.sampledAtMs === b.sampledAtMs &&
    a.completionTokens === b.completionTokens && a.coveredChars === b.coveredChars && a.imageTokens === b.imageTokens;
}

/** 已缓存的实测记录；未加载过返回 undefined（区别于「加载过且后端答无数据」）。 */
export function cachedSessionContextBaseline(sessionPath: string): SessionContextBaseline | undefined {
  const key = sessionPath.trim();
  if (!key) return undefined;
  return cache.get(key);
}

/** 该会话是否已拉取过（含「拉过且无实测」）——hover 卡区分「暂无」与「在途」。 */
export function sessionContextBaselineLoaded(sessionPath: string): boolean {
  return loaded.has(sessionPath.trim());
}

/**
 * 行 mouseEnter 的节流入口：fresh（30s 内拉过）直接兑现缓存，否则真读一次。
 * 与 purpose 的 loaded 短路不同——过期后重读（活会话实测会前进；新会话聊过
 * 几轮后也会从无到有）。maxAgeMs=0 强制真读（测试与卡开缝可显式绕过节流）。
 */
export async function ensureSessionContextBaseline(sessionPath: string, maxAgeMs = REFETCH_MIN_INTERVAL_MS): Promise<SessionContextBaseline | null> {
  const key = sessionPath.trim();
  if (!key) return null;
  const last = fetchedAt.get(key);
  if (maxAgeMs >= 0 && last !== undefined && Date.now() - last < maxAgeMs) {
    return cachedSessionContextBaseline(key) ?? null;
  }
  return loadSessionContextBaseline(key);
}

/**
 * 拉取并缓存一个会话的上次实测记录（不节流的真读）。值/状态未变时不 notify
 * （零重渲染）；失败不落失败态（已缓存旧值继续显示，未加载过的下次重试）。
 */
export async function loadSessionContextBaseline(sessionPath: string): Promise<SessionContextBaseline | null> {
  const key = sessionPath.trim();
  if (!key) return null;
  let value: SessionContextBaseline | null = null;
  try {
    value = await app.GetSessionContextBaseline(key);
  } catch {
    // 读失败不落任何状态：已缓存的旧值继续显示（它本就是「上次」口径），
    // 未加载过的下次 hover 重试。
    return cachedSessionContextBaseline(key) ?? null;
  }
  fetchedAt.set(key, Date.now());
  const wasLoaded = loaded.has(key);
  const previous = cache.get(key);
  loaded.add(key);
  if (value) cache.set(key, value);
  else cache.delete(key);
  // 仅真变化才通知：无变化的重拉对订阅者是零事件（hover 不触发整树重渲染）。
  if (!wasLoaded || !sameMeasurement(previous, value)) notify();
  return value;
}

/** 订阅缓存变更（hover 卡上下文行的即时刷新缝）。返回退订函数。 */
export function subscribeSessionContextBaselines(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
