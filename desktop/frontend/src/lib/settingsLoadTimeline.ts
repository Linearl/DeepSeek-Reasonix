// tl 2040（c）：设置打开慢例自动归因。
//
// 20261030 拆出的成分②（settingsPrefetch.ts 头注）与 20261205 的 08:38 例
// （后端 4485ms 就绪、前端 dataReadyMs 11.8s）都止步于「如实计量」——慢窗口
// 究竟慢在后端加载链（成分①）还是慢在渲染进程把 IPC 投递/消费排在 hydrate
// 长任务后面（成分②排队饿），每例都要人工拆。本模块让 dataReadyMs 超阈值的
// 慢例自动落归因行到 desktop.log（reportFrontendLog 同款 lab 通道）：
//
//   fired→resolved   = 后端耗时 + IPC 投递在渲染进程任务队列的排队等待。两者
//                      在前端侧物理不可拆（任务队列 FIFO，JS 无法插队）——
//                      但渲染进程与 Go 主进程同机同时钟（bootTimeline 同款
//                      口径），拿行内 epochs.resolved/epochs.fired 的 epochMs
//                      去 desktop.log 配对 `desktop: settings view loaded`
//                      （settings_app.go 每次读取必落，含分段 `desktop:
//                      settings step`）的时间戳即得后端占比，差值即排队时长。
//   resolved→ready   = promise 续体（同一微任务排空内）+ normalize，恒小；
//                      显著变大=消费续体被后续长任务挤掉（罕见）。
//   ready→paint      = 内容提交+首帧。b 修后 flushSync 同帧提交，正常个位
//                      毫秒；长期 pending = 提交后连渲染机会都拿不到（rAF
//                      被饿），极端风暴证据。
//   verdictHint      = 用同窗 long task 覆盖率给的软判读：等待窗被渲染进程
//                      长任务盖住 ≥60% → queueStarved（排队饿）；几乎没盖住
//                      → backendSlow（主线程闲着，时间花在后端）；其余 mixed。
//                      只是 hint，最终判读以 epochMs 与后端行配对为准。
//
// long task 采集走 PerformanceObserver（buffered）常驻环形缓冲——观测器回调
// 本身也是任务，风暴中会迟到，所以归因合成由调用方延一拍（SettingsPanel 里
// 200ms timer）再读缓冲。纯诊断：观测器安装失败（无 PerformanceObserver 的
// 环境/测试）静默降级为 count=0，绝不反噬加载链路。

import { formatLongTaskAttribution } from "./crash";
import { reportFrontendLog } from "./frontendLog";

/** 慢例阈值：dataReadyMs 超过它才落归因行（对齐任务书 2s；正常档 0.4-0.9s）。 */
export const SETTINGS_SLOW_OPEN_MS = 2_000;

/** 归因行单次携带的 long task 明细上限（按时长取 top，全量只报条数+总时长）。 */
const SLOW_ATTRIBUTION_TOP_TASKS = 5;

/** long task 环形缓冲上限：按 50ms 阈值，256 条 ≈ 12.8s 纯阻塞时长，覆盖
 * 一次启动风暴还有余；溢出 shift 丢最老的（归因只看近窗）。 */
const LONG_TASK_RING_MAX = 256;

export interface LongTaskSample {
  /** performance.now() 时间轴上的起始时刻（毫秒，四舍五入）。 */
  startMs: number;
  durationMs: number;
  /** crash.ts 同款归因串（culprit/容器名；"self"/"unknown" 为空串）。 */
  attribution: string;
}

const longTaskRing: LongTaskSample[] = [];

/** 记录一条 long task（观测器回调与测试共用的唯一入口）。 */
export function recordLongTaskSample(startMs: number, durationMs: number, attribution: string): void {
  longTaskRing.push({ startMs: Math.round(startMs), durationMs: Math.round(durationMs), attribution });
  if (longTaskRing.length > LONG_TASK_RING_MAX) longTaskRing.shift();
}

let observerInstalled = false;

/** 模块导入即安装（越早越好——buffered 只能覆盖安装后浏览器缓冲里的条目，
 *  加上 buffered 本身可回放安装前浏览器仍持有的条目）。失败静默：测试环境
 *  与部分 WebView 没有 longtask 观测面，降级为 count=0。 */
function installLongTaskObserver(): void {
  if (observerInstalled || typeof PerformanceObserver === "undefined") return;
  observerInstalled = true;
  try {
    const observer = new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) {
        const attribution = formatLongTaskAttribution(
          entry.name,
          (entry as PerformanceEntry & { attribution?: Array<{ containerName?: string; containerId?: string; containerSrc?: string; containerType?: string }> }).attribution,
        );
        recordLongTaskSample(entry.startTime, entry.duration, attribution);
      }
    });
    observer.observe({ type: "longtask", buffered: true } as PerformanceObserverInit);
  } catch {
    // 有的 WebView 暴露 PerformanceObserver 但不支持 longtask 条目类型。
  }
}
installLongTaskObserver();

/** 同一时刻的两个时钟读数：epoch（Date.now，与 Go 主进程可配对）+ perf
 *  （performance.now，与 long task 条目同轴，窗口过滤用）。 */
interface ClockStamp {
  epoch: number;
  perfMs: number;
}

function stampNow(): ClockStamp {
  const epoch = Date.now();
  const perfMs = typeof performance !== "undefined" ? performance.now() : epoch;
  return { epoch, perfMs };
}

/** 一次设置加载的归因时间线。字段按 note 顺序填充，null=尚未到达。 */
export interface SettingsLoadTimeline {
  /** prefetch=消费了入口预取的请求；direct=TTL 过期/写后读的现拉请求。 */
  readonly source: "prefetch" | "direct";
  /** 请求发起时刻（预取 fire 或本次 reload 现拉发起）。 */
  readonly startedAt: ClockStamp;
  /** 响应 promise resolve（=IPC 投递被渲染进程处理）的时刻。 */
  resolvedAt: ClockStamp | null;
  /** 面板消费时刻（takeSettingsViewPrefetch 调用帧；direct 路径无独立消费帧）。 */
  takenAt: ClockStamp | null;
  /** 数据就绪（normalize 完成、dataReadyMs 打点同帧）。 */
  readyAt: ClockStamp | null;
  /** 首帧内容 paint（面板 first-paint effect 的 rAF 回调帧）。 */
  paintedAt: ClockStamp | null;
  /** 归因行只落一次（防止重试/延迟拍重复上报）。 */
  attributed: boolean;
}

/** 发起时刻建时间线（settingsPrefetch 预取 fire 与面板 direct 现拉共用）。 */
export function beginSettingsLoadTimeline(source: "prefetch" | "direct", startedAtEpoch: number): SettingsLoadTimeline {
  const at = stampNow();
  return {
    source,
    // startedAtEpoch 允许调用方传入自己的取时（预取模块在 fire 帧已取过），
    // perf 轴只能此刻取——两钟偏差在本场景（秒级窗口）可忽略。
    startedAt: { epoch: startedAtEpoch, perfMs: at.perfMs },
    resolvedAt: null,
    takenAt: null,
    readyAt: null,
    paintedAt: null,
    attributed: false,
  };
}

/** 响应到达（promise resolve 的第一个微任务）。静默钩子：拒绝路径不记。 */
export function noteSettingsResponseArrived(timeline: SettingsLoadTimeline): void {
  if (timeline.resolvedAt) return;
  timeline.resolvedAt = stampNow();
}

/** 面板消费预取的时刻（prefetch 路径专用；direct 路径发起即消费，不记）。 */
export function noteSettingsPrefetchTaken(timeline: SettingsLoadTimeline): void {
  if (timeline.takenAt) return;
  timeline.takenAt = stampNow();
}

/** 数据就绪（dataReadyMs 打点同帧调用）。 */
export function noteSettingsDataReady(timeline: SettingsLoadTimeline): void {
  if (timeline.readyAt) return;
  timeline.readyAt = stampNow();
}

/** 首帧 paint（first-paint effect 的 rAF 回调帧）。 */
export function noteSettingsFirstPaint(timeline: SettingsLoadTimeline): void {
  if (timeline.paintedAt) return;
  timeline.paintedAt = stampNow();
}

const fmtMs = (ms: number | null): string => (ms == null ? "null" : String(Math.max(0, Math.round(ms))));

/** 同窗（[startedAt.perfMs, endPerfMs]）内的 long task 汇总。 */
function longTasksInWindow(startPerfMs: number, endPerfMs: number): { samples: LongTaskSample[]; totalMs: number } {
  const samples = longTaskRing.filter((e) => e.startMs + e.durationMs > startPerfMs && e.startMs < endPerfMs);
  return { samples, totalMs: samples.reduce((sum, e) => sum + e.durationMs, 0) };
}

/**
 * 合成并上报慢例归因（两行：timeline + longtasks）。只上报一次。
 * dataReadyMs 由调用方带上（与既有 `settings data ready` 行同源同值）。
 */
export function reportSlowSettingsAttribution(timeline: SettingsLoadTimeline, info: { dataReadyMs: number }): void {
  if (timeline.attributed) return;
  timeline.attributed = true;
  const firedToResolved = timeline.resolvedAt ? timeline.resolvedAt.perfMs - timeline.startedAt.perfMs : null;
  const resolvedToReady = timeline.readyAt && timeline.resolvedAt ? timeline.readyAt.perfMs - timeline.resolvedAt.perfMs : null;
  const readyToPaint = timeline.paintedAt && timeline.readyAt ? timeline.paintedAt.perfMs - timeline.readyAt.perfMs : null;

  // verdictHint：等待窗（fired→resolved）被渲染进程 long task 覆盖的比例。
  // 长任务是渲染主线程的观测面，Go 后端忙不产生条目——覆盖率即「排队饿」
  // 的直接证据；覆盖率低而等待窗大 = 主线程闲等后端。
  const waitEndPerf = timeline.resolvedAt?.perfMs ?? timeline.readyAt?.perfMs ?? stampNow().perfMs;
  const { samples, totalMs } = longTasksInWindow(timeline.startedAt.perfMs, waitEndPerf);
  const coverage = firedToResolved != null && firedToResolved > 0 ? totalMs / firedToResolved : 0;
  const hint =
    firedToResolved == null ? "unresolved"
      : coverage >= 0.6 ? "queueStarved"
        : coverage <= 0.3 ? "backendSlow"
          : "mixed";

  reportFrontendLog("lab", "settings slow attribution",
    `phase=timeline dataReadyMs=${Math.round(info.dataReadyMs)} source=${timeline.source}`
    + ` fired->resolved=${fmtMs(firedToResolved)}ms resolved->ready=${fmtMs(resolvedToReady)}ms`
    + ` ready->paint=${timeline.paintedAt ? `${fmtMs(readyToPaint)}ms` : "pending"}`
    + ` verdictHint=${hint}`
    + ` backendAnchor="desktop: settings view loaded" epochs fired=${timeline.startedAt.epoch}`
    + ` resolved=${timeline.resolvedAt?.epoch ?? "null"} ready=${timeline.readyAt?.epoch ?? "null"}`
    + ` paint=${timeline.paintedAt?.epoch ?? "null"}`);

  if (samples.length === 0) {
    reportFrontendLog("lab", "settings slow attribution",
      "phase=longtasks count=0 (no >50ms renderer task in window, or longtask observer unavailable)");
    return;
  }
  const top = [...samples]
    .sort((a, b) => b.durationMs - a.durationMs)
    .slice(0, SLOW_ATTRIBUTION_TOP_TASKS)
    .map((e) => `${e.durationMs}ms@+${Math.max(0, e.startMs - Math.round(timeline.startedAt.perfMs))}ms${e.attribution ? `(${e.attribution})` : ""}`)
    .join(" ");
  reportFrontendLog("lab", "settings slow attribution",
    `phase=longtasks count=${samples.length} totalMs=${Math.round(totalMs)} top=${top}`);
}
