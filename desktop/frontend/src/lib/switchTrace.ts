// tl2310: 会话切换分层关联计时——前端采集侧（阶段①新基线，来源
// docs/reasonix/report/会话内存优化-改进建议-ChatGPT-20261217.md §1.2/§8.3）。
//
// 一次 hydrate 的采集流程（useController.loadSessionDataForTab 接线）：
//   1. beginSwitchTrace        —— hydrate 开始，开一个 collector
//   2. noteState / noteValidity —— 三态口径 + 有效性检查段（reuse 指纹 +
//      fresh-meta 校验）
//   3. noteRead / noteApply    —— 装配段两段（bridge 读 + store 应用）
//   4. noteStaleReload         —— 实测数③：过期重载的 append-only 前缀判定
//   5. apply 落定后 observeSendReady —— 视口段（transcript:first-frame）+
//      实测数①（正确视口→允许发送时差）；齐了或超时即一次性回传 Go 侧聚合行
//
// 零持久化、零 sidecar、fire-and-forget（ReportTabSwitchTiming 同款先例：
// 诊断通道绝不反噬调用方——binding 缺失/失败静默）。开销红线 <1ms/次：
// 同步段只有数组前缀比较（护栏 4000 条）与 map 读写；异步段 200ms 轮询纯
// 内存读，最多 30s 自动停止。

import { app } from "./bridge";
import { stageTimingsFor } from "./sessionMonitor";

/**
 * send-ready 判据，与 useController.runtimeReadyForSubmit 同口径（本地实现
 * 避免模块循环依赖；两处改动必须同步——结构完全一致）。
 */
function sendReadyForSubmit(meta: SwitchTraceMeta | undefined): boolean {
  if (!meta || meta.ready !== true || meta.startupErr) return false;
  return !meta.runtime || meta.runtime.phase === "ready";
}

/** hydrateDecisionReason → 三态样本口径（验收 2）。 */
export function switchTraceState(reason: string): string {
  switch (reason) {
    case "caller":
    case "preserveCachedHistory":
    case "local-snapshot":
      return "resident-hit";
    case "resident-stale":
    case "resident-stale-tail-first":
    case "cache-vetoed":
      return "resident-stale";
    default:
      return "cold";
  }
}

/**
 * 实测数③：过期重载的「可证只追加」判定。旧驻留 items 的 id 序列与新 items
 * 的前缀逐条比较，全部相等且新序列不短于旧序列 → 只追加成立（旧内容是新版
 * 本的无损前缀，重载本可只读尾部）。护栏 4000 条：超过即截断并标记，比例
 * 统计仍成立（前缀证明只需前 4000 条）。
 */
export function prefixAppendOnly(
  oldItems: readonly { id: string }[],
  newItems: readonly { id: string }[],
  cap = 4000,
): { appendOnly: boolean; compared: number; truncated: boolean } {
  const n = Math.min(oldItems.length, cap);
  if (newItems.length < oldItems.length) return { appendOnly: false, compared: 0, truncated: false };
  for (let i = 0; i < n; i++) {
    if (oldItems[i].id !== newItems[i].id) return { appendOnly: false, compared: i, truncated: false };
  }
  return { appendOnly: true, compared: n, truncated: oldItems.length > cap };
}

/** send-ready 观察器的 meta 结构视图（与 useController.Meta 对齐子集）。 */
export type SwitchTraceMeta = {
  ready?: boolean;
  startupErr?: unknown;
  runtime?: { phase?: string };
};

/** 一次 hydrate 的采集器。同步段即时记录；异步段（视口/发送就绪）由
 * observeSendReady 的轮询闭环，齐了自动回传。 */
export type SwitchTraceCollector = {
  /** 三态口径（switchTraceState 的输入 = hydrateDecisionReason）。 */
  noteState: (reason: string) => void;
  noteValidity: (ms: number) => void;
  noteRead: (ms: number) => void;
  noteApply: (ms: number) => void;
  /** 实测数③：过期重载两版 items 的 append-only 前缀判定 + 字节差。 */
  noteStaleReload: (
    oldItems: readonly { id: string }[],
    newItems: readonly { id: string }[],
    oldBytes: number,
    newBytes: number,
  ) => void;
  /** 装配落定：快照 resident 字节 + 回访间隔（实测数②），启动视口/发送就绪
   * 轮询。poll 终态自动回传。 */
  observeSendReady: (opts: {
    getMeta: () => SwitchTraceMeta | undefined;
    /** 装配落定时的 resident 快照（实测数②字节段；store 为空则缺省）。 */
    residency?: {
      top1Bytes?: number;
      top2Bytes?: number;
      idleBytes?: number;
    };
  }) => void;
  /** 取消异步观察（同 tab 新 hydrate 开始时由 beginSwitchTrace 自动调用：
   * 旧 poll 的视口匹配窗口已失效，继续跑会把新切换的帧算进旧样本）。 */
  cancel: () => void;
};

/** 每 tab 最近一次 hydrate 开始时刻——回访间隔（实测数②）的分母。 */
const lastHydrateAtByTab = new Map<string, number>();

/** 回访间隔：距本 tab 上一次 hydrate 的毫秒数；首访无值返回 undefined。 */
export function lastRevisitGapMs(tabId: string, now: number): number | undefined {
  const prev = lastHydrateAtByTab.get(tabId);
  lastHydrateAtByTab.set(tabId, now);
  return prev === undefined ? undefined : Math.max(0, now - prev);
}

/** 测试钩子：清空回访间隔记录与活跃 collector。 */
export function resetSwitchTrace(): void {
  lastHydrateAtByTab.clear();
  for (const collector of activeCollectorByTab.values()) collector.cancel();
  activeCollectorByTab.clear();
}

const SEND_READY_POLL_MS = 200;
const SEND_READY_TIMEOUT_MS = 30_000;
const APPEND_ONLY_COMPARE_CAP = 4000;

/**
 * 开一个切换采集器。与 noteBeginSwitch 的 seq 绑定（Go 聚合行的关联键
 * tab#seq 之前端半边）；sample=报告开关由调用方控制（诊断板关闭即不回传，
 * 与既有 sessionMonitor 的 enabled 语义一致）。
 */
export function beginSwitchTrace(tabId: string, seq: number, sample: boolean): SwitchTraceCollector {
  // 同 tab 同时只有一个活跃 collector：新 hydrate 开始即取消旧异步观察。
  const previous = activeCollectorByTab.get(tabId);
  previous?.cancel();
  const startedAt = Date.now();
  let cancelled = false;
  let state = "";
  let validityMs = 0;
  let readMs = 0;
  let applyMs = 0;
  let viewportMs = 0;
  let viewportReadyFoundAt = 0;
  let staleAppendOnly = "";
  let staleOldBytes = 0;
  let staleNewBytes = 0;
  let staleOldItems = 0;
  let staleNewItems = 0;
  let residency: { top1Bytes?: number; top2Bytes?: number; idleBytes?: number } | undefined;
  let revisitMs: number | undefined;
  let pollTimer: ReturnType<typeof setInterval> | undefined;

  const report = (sendReadyLagMs: number | undefined) => {
    if (!sample || seq <= 0 || cancelled) return;
    const payload: Record<string, unknown> = {
      seq,
      state,
      validMs: validityMs,
      assembleMs: readMs + applyMs,
      viewportMs,
    };
    if (sendReadyLagMs !== undefined) {
      payload.sendReadyLagMs = sendReadyLagMs;
      payload.sendReadyKnown = true;
    }
    if (residency?.top1Bytes) payload.top1Bytes = residency.top1Bytes;
    if (residency?.top2Bytes) payload.top2Bytes = residency.top2Bytes;
    if (residency?.idleBytes) payload.idleBytes = residency.idleBytes;
    if (revisitMs !== undefined) {
      payload.revisitMs = revisitMs;
      payload.revisitKnown = true;
    }
    if (staleAppendOnly !== "") {
      payload.appendOnly = staleAppendOnly;
      payload.staleOldBytes = staleOldBytes;
      payload.staleNewBytes = staleNewBytes;
      payload.staleOldItems = staleOldItems;
      payload.staleNewItems = staleNewItems;
    }
    try {
      void app.ReportSwitchTrace?.(tabId, JSON.stringify(payload))?.catch(() => {});
    } catch {
      // 诊断通道绝不反噬调用方。
    }
  };

  const collector: SwitchTraceCollector = {
    noteState(reason) {
      state = switchTraceState(reason);
    },
    noteValidity(ms) {
      validityMs = Math.max(0, Math.round(ms));
    },
    noteRead(ms) {
      readMs = Math.max(0, Math.round(ms));
    },
    noteApply(ms) {
      applyMs = Math.max(0, Math.round(ms));
    },
    noteStaleReload(oldItems, newItems, oldBytes, newBytes) {
      const verdict = prefixAppendOnly(oldItems, newItems, APPEND_ONLY_COMPARE_CAP);
      staleAppendOnly = verdict.appendOnly ? "true" : "false";
      staleOldBytes = Math.max(0, Math.round(oldBytes));
      staleNewBytes = Math.max(0, Math.round(newBytes));
      staleOldItems = oldItems.length;
      staleNewItems = newItems.length;
    },
    observeSendReady(opts) {
      if (cancelled) return;
      // 采样关闭：不启动轮询（开销=0），也不回传——一键关闭后零残留。
      if (!sample) return;
      residency = opts.residency;
      const applyDoneAt = Date.now();
      revisitMs = lastRevisitGapMs(tabId, startedAt);
      const deadline = applyDoneAt + SEND_READY_TIMEOUT_MS;
      pollTimer = setInterval(() => {
        // 视口段：本次 apply 之后落定的 transcript 首帧（组件层既有埋点，
        // 复用 completeSurfaceFrame → noteStageTiming 链，组件零改动）。
        if (viewportMs === 0) {
          for (const entry of stageTimingsFor(tabId, 8)) {
            if (entry.stage === "transcript:first-frame" && entry.at >= applyDoneAt) {
              viewportMs = Math.max(1, entry.ms);
              viewportReadyFoundAt = entry.at;
              break;
            }
          }
        }
        // 实测数①：允许发送（runtime ready）首真时刻相对视口就绪的时差。
        // runtime 先就绪而视口未落帧 → lag=0（可发送不晚于可读——报告 §1.2
        // 的理想态）；视口先就绪则继续等 runtime。
        if (sendReadyForSubmit(opts.getMeta())) {
          if (pollTimer !== undefined) clearInterval(pollTimer);
          pollTimer = undefined;
          const sendReadyLagMs =
            viewportReadyFoundAt === 0 ? 0 : Math.max(0, Date.now() - viewportReadyFoundAt);
          report(sendReadyLagMs);
        } else if (Date.now() > deadline) {
          if (pollTimer !== undefined) clearInterval(pollTimer);
          pollTimer = undefined;
          report(undefined);
        }
      }, SEND_READY_POLL_MS);
    },
    cancel() {
      cancelled = true;
      if (pollTimer !== undefined) clearInterval(pollTimer);
      pollTimer = undefined;
    },
  };
  activeCollectorByTab.set(tabId, collector);
  return collector;
}

/** 每 tab 当前活跃 collector——新 hydrate 自动取消旧的（防串数据）。 */
const activeCollectorByTab = new Map<string, SwitchTraceCollector>();
