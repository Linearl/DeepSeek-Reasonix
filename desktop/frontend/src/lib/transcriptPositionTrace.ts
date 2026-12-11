/**
 * tl2174: panorama observation tracer for NON-USER-INITIATED transcript
 * position changes (滚动贴底族定位观测件, feeds tl2131/tl2017).
 *
 * Zero behavior change: this module NEVER mutates scrollTop, kernel intent,
 * anchor or animation state. It only formats and throttles log lines. The
 * single production scroll owner (TranscriptViewportWriter.write) calls
 * `recordWrite` after an actual displacement (instant landed delta > 0.5px
 * or a smooth follow whose animation will move the viewport); rejected and
 * no-op writes move nothing and are NOT logged here (tl1939's tracer already
 * covers the reject/race diagnostics stream).
 *
 * 判定口径（任务书 tl2174 §范围1）:
 *  - 打点 = 程序性位移：贴底补偿(tail-follow) / hydrate restore(writer:restore,
 *    tl2017 winner 路径必覆盖) / 折叠展开回位(display-change) / 输入框回位
 *    (composer-resize) / 历史加载锚定(history-prepend) / 虚拟化窗口调整
 *    (block-window-prepend)。
 *  - 不打点 = 用户主动滚动：wheel / touch / 键盘翻页 / 滚动条拖动（kernel 的
 *    user-controlled owner 族：selection-edge-scroll / custom-scrollbar /
 *    nested-scroll，经 writeUserControlled 直达 writer，本模块按 owner 值二次
 *    拦截兜底）/ 点击锚点跳转（question-jump，查找命中与提问跳转的用户点击）/
 *    跳底按钮（scrollToBottom，hook 经 noteUserInitiatedJump 开抑制窗）。
 *    这些路径本就不产生位移写或被抑制窗吸收——用户滚动零日志。
 *
 * 通道与控量（任务书 §范围3/4，防 4MB 滚动日志刷爆判例）:
 *  - reportFrontendLog("transcript-position", ...) → desktop.log 既有前端
 *    日志通道，时间戳与用户现场截图可对照（detail 带 t=<epoch ms>）。
 *  - 同源（调用源标识相同）1 秒内合并 1 条，下一条携带 merged=N；
 *  - 单会话视图每分钟上限 minuteCap(20) 条，溢出按源聚合计数，窗口滚动后
 *    下一次事件先落一条 "minute-cap aggregate" 汇总行再继续正常打点。
 *
 * Non-goals（任务书）：不修回弹本身；不改滚动/锚定/贴底补偿/restore 任何逻辑
 * 语义；无用户可见 UI 变化；不动存储层/sidecar/消息渲染通道。
 */

import { reportFrontendLog } from "./frontendLog";
import type { TranscriptScrollOwner } from "./transcriptKernel";
import type { ViewportIntent } from "./transcriptKernel";

export type PositionWriteSample = {
  /** 调用源标识：writer.<owner>（任务书 §范围2 要求的「哪个函数发起位移」） */
  source: string;
  owner: TranscriptScrollOwner;
  session: string;
  generation: number;
  intent: ViewportIntent;
  /** 写入前 scrollTop（位移起点） */
  beforeTop: number;
  /** 写入落点（instant 已落地的 scrollTop / smooth 动画的目标 floor） */
  afterTop: number;
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
  smoothEnabled?: boolean;
  smoothAnimating?: boolean;
  smoothTarget?: number | null;
  /** accepted / native-clamp / smooth-follow */
  outcome?: string;
};

export type TranscriptPositionTraceOptions = {
  now?: () => number;
  /** 同源合并窗口（默认 1000ms，任务书 §范围4） */
  mergeWindowMs?: number;
  /** 每分钟本视图打点上限（默认 20 条） */
  minuteCap?: number;
  /** 分钟窗口长度（默认 60000ms） */
  minuteWindowMs?: number;
  /** 用户发起跳转的抑制窗（默认 750ms：覆盖按钮跳底的同步写 + smooth 起步） */
  userJumpWindowMs?: number;
  reportLog?: (feature: string, message: string, detail?: string, level?: "info" | "warn" | "error") => void;
};

/** kernel 自己归类为 user-controlled 的 owner（滚动条拖动/选区/嵌套滚动）。
 * 这些是用户主动滚动语义，本模块永不落行（验收 1 的滚动条腿兜底）。 */
const USER_CONTROLLED_OWNERS: ReadonlySet<TranscriptScrollOwner> = new Set([
  "selection-edge-scroll",
  "custom-scrollbar",
  "nested-scroll",
] as TranscriptScrollOwner[]);

/** 点击锚点/查找命中跳转 = 用户操作（任务书判定口径明确排除）。 */
const USER_CLICK_JUMP_OWNER: TranscriptScrollOwner = "question-jump";

const FEATURE_TAG = "transcript-position";
const DEFAULT_MERGE_WINDOW_MS = 1_000;
const DEFAULT_MINUTE_CAP = 20;
const DEFAULT_MINUTE_WINDOW_MS = 60_000;
const DEFAULT_USER_JUMP_WINDOW_MS = 750;
const MOVED_EPSILON_PX = 0.5;

function roundPx(value: number): number {
  return Math.round(value * 10) / 10;
}

export class TranscriptPositionTracer {
  private readonly now: () => number;
  private readonly mergeWindowMs: number;
  private readonly minuteCap: number;
  private readonly minuteWindowMs: number;
  private readonly userJumpWindowMs: number;
  private readonly reportLog: (feature: string, message: string, detail?: string, level?: "info" | "warn" | "error") => void;

  private seq = 0;
  /** 同源合并：source -> 上次落行时刻 */
  private readonly lastLoggedAt = new Map<string, number>();
  /** 同源合并：source -> 本窗口内被合并掉的条数 */
  private readonly mergedCount = new Map<string, number>();
  /** 用户跳底抑制窗内被跳过的写（按源计数，挂到该源下一条落行上） */
  private readonly userJumpSkip = new Map<string, number>();
  private userJumpAt: number | null = null;

  /** 分钟窗口：窗口起点 / 窗内已落行数 / 溢出聚合（source -> 条数） */
  private minuteWindowStart: number | null = null;
  private loggedInMinuteWindow = 0;
  private readonly minuteOverflow = new Map<string, number>();

  constructor(options: TranscriptPositionTraceOptions = {}) {
    this.now = options.now ?? (() => Date.now());
    this.mergeWindowMs = Math.max(0, options.mergeWindowMs ?? DEFAULT_MERGE_WINDOW_MS);
    this.minuteCap = Math.max(1, options.minuteCap ?? DEFAULT_MINUTE_CAP);
    this.minuteWindowMs = Math.max(1_000, options.minuteWindowMs ?? DEFAULT_MINUTE_WINDOW_MS);
    this.userJumpWindowMs = Math.max(0, options.userJumpWindowMs ?? DEFAULT_USER_JUMP_WINDOW_MS);
    this.reportLog = options.reportLog ?? reportFrontendLog;
  }

  /** 跳底按钮（scrollToBottom）等用户发起的显式跳转入口：hook 在发起前调用，
  * 抑制窗内的位移写不落行（用户操作零日志），仅计数挂在同源下一条上。 */
  noteUserInitiatedJump(): void {
    this.userJumpAt = this.now();
  }

  /** 记录一次已发生（或动画已排队必将发生）的程序性位移。纯格式化+控量，
   * 无任何行为副作用。 */
  recordWrite(sample: PositionWriteSample): void {
    const now = this.now();

    // 判定口径守卫：用户主动滚动族零日志（writer 不会为这些 owner 调进来，
    // 这里按 owner 值二次拦截兜底——判定口径与实现同处一处，防调用侧漂移）。
    if (USER_CONTROLLED_OWNERS.has(sample.owner)) return;
    if (sample.owner === USER_CLICK_JUMP_OWNER) return;
    // 跳底按钮抑制窗（用户点击发起的 tail-follow 写）。
    const inUserJumpWindow = this.userJumpAt !== null && now - this.userJumpAt <= this.userJumpWindowMs;
    if (inUserJumpWindow) {
      this.userJumpSkip.set(sample.source, (this.userJumpSkip.get(sample.source) ?? 0) + 1);
      return;
    }
    // 无实际位移的写不落行（no-op 在 writer 侧已过滤，这里按位移量兜底）。
    if (Math.abs(sample.afterTop - sample.beforeTop) <= MOVED_EPSILON_PX) return;

    // 分钟窗口滚动：溢出聚合先落一条汇总行（下限守卫防 0 除）。
    if (this.minuteWindowStart === null || now - this.minuteWindowStart >= this.minuteWindowMs) {
      this.flushMinuteOverflow(now);
      this.minuteWindowStart = now;
      this.loggedInMinuteWindow = 0;
    }
    // 分钟上限：溢出改记聚合计数（任务书 §范围4）。
    if (this.loggedInMinuteWindow >= this.minuteCap) {
      this.minuteOverflow.set(sample.source, (this.minuteOverflow.get(sample.source) ?? 0) + 1);
      return;
    }
    // 同源 1 秒合并：窗口内只留 1 条，计数挂到下一条落行。
    const lastAt = this.lastLoggedAt.get(sample.source);
    if (lastAt !== undefined && now - lastAt < this.mergeWindowMs) {
      this.mergedCount.set(sample.source, (this.mergedCount.get(sample.source) ?? 0) + 1);
      return;
    }

    this.lastLoggedAt.set(sample.source, now);
    this.loggedInMinuteWindow += 1;
    const seq = ++this.seq;
    const merged = this.mergedCount.get(sample.source) ?? 0;
    this.mergedCount.set(sample.source, 0);
    const userSkipped = this.userJumpSkip.get(sample.source) ?? 0;
    this.userJumpSkip.set(sample.source, 0);
    this.reportLog(
      FEATURE_TAG,
      "programmatic position change",
      [
        `seq=${seq}`,
        `src=${sample.source}`,
        `owner=${sample.owner}`,
        `sess=${sample.session}`,
        `gen=${sample.generation}`,
        `intent=${sample.intent}`,
        `top=${roundPx(sample.beforeTop)}->${roundPx(sample.afterTop)}`,
        `moved=${roundPx(Math.abs(sample.afterTop - sample.beforeTop))}`,
        `h=${roundPx(sample.scrollHeight)}`,
        `ch=${roundPx(sample.clientHeight)}`,
        `gap=${roundPx(Math.max(0, sample.scrollHeight - sample.clientHeight) - sample.scrollTop)}`,
        `out=${sample.outcome ?? "accepted"}`,
        `smooth=${sample.smoothEnabled ? 1 : 0}`,
        `anim=${sample.smoothAnimating ? 1 : 0}`,
        sample.smoothTarget != null ? `tgt=${roundPx(sample.smoothTarget)}` : null,
        merged > 0 ? `merged=${merged}` : null,
        userSkipped > 0 ? `userJumpSkip=${userSkipped}` : null,
        `t=${now}`,
      ].filter((field): field is string => field !== null).join(" "),
      "info",
    );
  }

  /** 分钟窗口溢出聚合：一条汇总行携带各源被抑制的条数。 */
  private flushMinuteOverflow(now: number): void {
    if (this.minuteOverflow.size === 0) return;
    const entries = [...this.minuteOverflow.entries()]
      .sort((a, b) => b[1] - a[1])
      .map(([source, count]) => `${source}x${count}`)
      .join(",");
    this.minuteOverflow.clear();
    this.reportLog(
      FEATURE_TAG,
      "minute-cap aggregate",
      `seq=${++this.seq} suppressedAboveCap ${entries} windowMs=${this.minuteWindowMs} t=${now}`,
      "info",
    );
  }

  /** 测试/诊断只读视图。 */
  peekCounters(): {
    minuteLogged: number;
    minuteOverflowTotal: number;
    mergedPendingTotal: number;
    userJumpSkipTotal: number;
  } {
    const sum = (map: Map<string, number>) => [...map.values()].reduce((acc, value) => acc + value, 0);
    return {
      minuteLogged: this.loggedInMinuteWindow,
      minuteOverflowTotal: sum(this.minuteOverflow),
      mergedPendingTotal: sum(this.mergedCount),
      userJumpSkipTotal: sum(this.userJumpSkip),
    };
  }
}

export function createTranscriptPositionTracer(options?: TranscriptPositionTraceOptions): TranscriptPositionTracer {
  return new TranscriptPositionTracer(options);
}
