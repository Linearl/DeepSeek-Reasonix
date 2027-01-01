// ProcessFoldHeader: the fold header row of one process segment.
// The fold body is NOT rendered here: an open fold contributes its body rows
// to the virtual row model (they mount only when scrolled into view), a closed
// fold presents image results without mounting any body rows.
// tl 1141: while a CONCISE fold is closed and its segment still runs, a
// single-line live status (current action + reasoning preview) renders under
// the head button — all state stays local to this component.

import { useContext, useMemo } from "react";
import { ChevronRight } from "lucide-react";
import { useT } from "../lib/i18n";
import type { CompactionItem, SegmentModel } from "../lib/transcriptRows";
import { countTools } from "../lib/turnToolTally";
import { useTick, resolveRunningDurationMs, workStatusLabel } from "../lib/workStatus";
import { compactionLiveReadout } from "../lib/compactionLive";
import { clampLine, hasLiveAssistant, latestReasoningText, latestRunningTool, LIVE_TEXT_THROTTLE_MS, useThrottledValue } from "../lib/workProcessLiveStatus";
import { useWorkProcessPresentation } from "../lib/sessionExperience";
import {
  findMatchingJobTps,
  formatSubagentTps,
  lookupSubagentLiveProgress,
  resolveSubagentTps,
  subagentLivePreviewTail,
} from "../lib/subagentLiveStream";
import { isTerminalSubagentPhase } from "../lib/useController";
import { subjectOf } from "../lib/tools";
import { LiveStreamContext, SubagentLiveContext } from "./LiveStreamContext";
import { ReasoningSummary } from "./ReasoningSummary";
import { CollapsedToolImages, useCollapsedToolImages } from "./ToolImageGallery";

export function ProcessFoldHeader({
  segment,
  open,
  onToggle,
  tabId,
  turnStartAt,
}: {
  segment: SegmentModel;
  open: boolean;
  onToggle: () => void;
  tabId?: string;
  turnStartAt?: number;
}) {
  const t = useT();
  const live = useContext(LiveStreamContext);
  const subagentCtx = useContext(SubagentLiveContext);
  const displayItems = segment.displayItems;
  const images = useCollapsedToolImages(open ? undefined : displayItems, tabId);

  // A process fold that coalesces context-compaction events must not show a
  // bare "worked Xm" label — the chunked /compact fallback (over-length
  // sessions) runs minutes and produces no tool/assistant rows, so the fold
  // reads as a mysteriously empty "worked" segment. Label it by the actual
  // compaction state instead: "compacting (N/M)" while the fold is still
  // pending, "context compacted" only once it has finished. Hide the
  // duration/counts that would otherwise imply timing for work that is really
  // async summarization.
  // tl2134: the header must read the segment's STATE-DRIVING card — the LAST
  // compaction item. A resolved pass kept as trace (tl1648) must not mask a
  // later pending pass in the same fold, or the header claims「已压缩」while
  // a Started is still in flight.
  const compactionItem = [...displayItems].reverse().find((it): it is CompactionItem => it.kind === "compaction");
  const hasCompaction = compactionItem !== undefined;
  const hasRunningWork = segment.hasRunningWork;
  // 任务 973: a pending compaction also keeps the tick alive — segment
  // hasRunningWork only counts tool/assistant rows, and a pure summarization
  // fold has neither, which would freeze the「已 XXs」leg at its first value.
  const now = useTick(hasRunningWork || (compactionItem?.pending ?? false));
  // Task 341: with no start timestamp the resolver anchors the count at the
  // first render that saw this segment running and grows from the static
  // snapshot, so the duration keeps ticking through long quiet stretches
  // instead of freezing on a stale segment.durationMs.
  const effectiveDurationMs = resolveRunningDurationMs({
    now,
    running: hasRunningWork,
    segmentKey: segment.key,
    staticDurationMs: segment.durationMs,
    turnStartAt,
    reasoningStartedAt: live?.reasoningStartedAt,
  });

  // 任务 1021: pending labels carry the multi-pass round (「第 N 轮」) so a
  // mid-session round never reads as the final「已压缩」state; the resolved
  // terminal card names its total rounds.
  const compactionBaseLabel = compactionItem
    ? compactionItem.pending
      ? ((compactionItem.done ?? 0) > 0
          ? t("compaction.progress", { done: (compactionItem.done ?? 0), total: (compactionItem.total ?? 0) })
          : t("compaction.working")) + ((compactionItem.pass ?? 0) > 1 ? ` ${t("compaction.round", { n: compactionItem.pass ?? 0 })}` : "")
      : compactionItem.failed
        ? (compactionItem.attempt ?? 0) > 0
          ? t("compaction.failedAttempt", { n: compactionItem.attempt ?? 0 })
          : t("compaction.failed")
        // tl2134: the terminal copy only once the episode has settled — a
        // resolved card whose segment still streams (post-compaction thinking
        // in flight, projection not yet switched) keeps the intermediate
        // 「压缩中」title instead of prematurely claiming「上下文已压缩」.
        // pass>1 keeps the rounds suffix in both states (任务 1021).
        : (hasRunningWork ? t("context.windowStatusCompacting") : t("compaction.title"))
          + ((compactionItem.pass ?? 0) > 1 ? ` · ${t("compaction.rounds", { n: compactionItem.pass ?? 0 })}` : "")
    : undefined;
  const baseLabel = compactionBaseLabel ?? workStatusLabel(effectiveDurationMs, hasRunningWork, t);
  // 任务 556/973: live "40s · 12.3k tokens · 45 tokens/s" readout while the
  // pass is pending, fed by throttled backend CompactionProgress events plus
  // the reducer's compaction_started stamp. The shared compactionLiveReadout
  // is the single formatting seam (fold header + compaction card); tps stays
  // hidden until the backend's 500ms noise floor passes (it sends 0).
  // tl1559: 头条是用户注视点，首个 token 估计到达前（summarizer TTFT 空窗）
  // 显式「估算中…」占位——裸秒数读作半截读数。数据源与语义零改动，仅降级
  // 形态启用（压缩卡 973 不启用，输出逐字节不变）。
  const readout = compactionLiveReadout(compactionItem ?? {}, now, t, { estimatingWhenEmpty: true });
  // Surface what the closed fold hides — a bare duration reads as pure timing
  // and users have no way to know process detail sits behind it. 任务 1082:
  // toolCount moves to the shared turnToolTally single source so the fold
  // header and the run-strip tally can never drift apart.
  const toolCount = countTools(displayItems);
  const thoughtCount = displayItems.reduce((n, it) => n + (it.kind === "assistant" ? 1 : 0), 0);
  const countParts: string[] = [];
  if (!hasCompaction) {
    if (toolCount > 0) countParts.push(t("transcript.toolCount", { n: toolCount }));
    if (thoughtCount > 0) countParts.push(t("transcript.thoughtCount", { n: thoughtCount }));
  }
  const baseSegmentLabel = hasCompaction
    ? baseLabel + readout
    : segment.labelStyle === "counts"
      ? (countParts.length > 0 ? countParts.join(" · ") : t("transcript.processed"))
      : countParts.length > 0
        ? `${baseLabel} · ${countParts.join(" · ")}`
        : baseLabel;
  // ── tl 1141: concise 档运行中的动态过程状态行（当前动作 + 思考摘要）──
  // standard/deep 渲染路径零改动：conciseLive 为 false 时以下全部短路，
  // 渲染输出与本节引入前逐字节一致（不叠状态行）。
  const presentation = useWorkProcessPresentation();
  const conciseLive = presentation.experience === "concise" && !open && hasRunningWork;
  const runningTool = useMemo(
    () => (!open && hasRunningWork ? latestRunningTool(displayItems) : undefined),
    [open, hasRunningWork, displayItems],
  );
  const resolvedProgress = runningTool
    ? lookupSubagentLiveProgress(
        subagentCtx?.liveProgress,
        { ref: runningTool.subagentProgress?.ref ?? runningTool.subagentOutcome?.[0], callId: runningTool.id, itemId: runningTool.id },
        runningTool.subagentProgress,
      )
    : undefined;
  const runningSubagentProgress = resolvedProgress && !isTerminalSubagentPhase(resolvedProgress.phase)
    ? resolvedProgress
    : undefined;
  const matchingJobTps = runningTool ? findMatchingJobTps(subagentCtx?.activeJobs, { callId: runningTool.id }) : undefined;
  const resolvedTps = runningTool
    ? resolveSubagentTps(runningSubagentProgress, matchingJobTps, Boolean(runningSubagentProgress || matchingJobTps !== undefined))
    : undefined;
  const subagentTpsLabel = formatSubagentTps(resolvedTps);
  // tl1928 live3: when a running process fold is collapsed in standard/deep
  // mode, surface the active sub-agent's live TPS on the fold header label
  // without mounting [data-live-status] (preserving tl1141 contract D).
  const label = !hasCompaction && !open && !conciseLive && subagentTpsLabel
    ? `${baseSegmentLabel} · ${subagentTpsLabel}`
    : baseSegmentLabel;
  // 帧预算约束①：扫描只在此渲染期发生，useMemo 以 displayItems 引用为依赖
  // ——仅工具/思考事件到达（行模型重建）时重算；秒 tick 重渲染引用不变，
  // 缓存命中零扫描。纯函数从尾部倒序首中即返，与千步会话规模无关。
  const liveReasoning = useMemo(() => {
    if (!conciseLive) return "";
    const streaming = hasLiveAssistant(displayItems, live?.id);
    // tl 1160: live 指针命中只说明"尾部 assistant 就是当前流式项"，不保证
    // 缓冲非空——中断恢复/重连把指针重新挂上（或回滚清空缓冲）时 id 命中而
    // reasoning=""，此时直接取空值会把 item 上已落盘的快照顶成空白（动态行
    // 消失、时长行照走的现场构象）。缓冲有内容才优先 live（比快照及时），
    // 空缓冲一律回退 latestReasoningText。
    const liveText = streaming ? (live?.reasoning ?? "") : "";
    return liveText || latestReasoningText(displayItems);
  }, [conciseLive, displayItems, live?.id, live?.reasoning]);
  const throttledReasoning = useThrottledValue(liveReasoning, LIVE_TEXT_THROTTLE_MS);
  const liveActionText = useMemo(() => {
    if (!conciseLive || !runningTool) return "";
    const base = t("transcript.liveAction", { name: runningTool.resolvedName || runningTool.name });
    const subject = runningTool.subject || subjectOf(runningTool.name, runningTool.args);
    const parts = [subject ? `${base} · ${subject}` : base, subagentTpsLabel].filter(Boolean);
    return clampLine(parts.join(" · "));
  }, [conciseLive, runningTool, subagentTpsLabel, t]);
  const subagentLiveTail = useMemo(
    () => (conciseLive ? subagentLivePreviewTail(runningSubagentProgress, Boolean(runningTool), 160) : ""),
    [conciseLive, runningSubagentProgress, runningTool],
  );
  // tl 1212: 思考腿第三态——「思考进行中但暂无任何文本」。1160 修复覆盖了快照
  // 存在时的空缓冲指针挂；本腿覆盖快照也不在的窗口（恢复/重连/采样回滚清缓冲
  // 后、首 delta 前）：live 指针挂在本段流式 assistant 上、缓冲与落盘皆空。
  // 没有文本可摘，但「时长行照走而思考行消失」正是用户报告的现场——显示纯标
  // 签腿（无摘要），首 delta 到达即切回实文本。指针未挂到本段 assistant（挂
  // 到未落 item 的新 id）或思考已完/正文已流时不显示。
  const thinkingPending = useMemo(() => {
    if (!conciseLive || !live?.id || live.reasoningComplete) return false;
    if ((live.text ?? "") !== "" || (live.reasoning ?? "") !== "") return false;
    for (let index = segment.processItems.length - 1; index >= 0; index -= 1) {
      const item = segment.processItems[index];
      if (item.kind === "assistant") return item.id === live.id;
    }
    return false;
  }, [conciseLive, live?.id, live?.reasoning, live?.text, live?.reasoningComplete, segment.processItems]);
  const showLiveStatus = conciseLive && Boolean(liveActionText || subagentLiveTail || throttledReasoning || thinkingPending);
  return (
    <div className={`turn-collapse${open ? " turn-collapse--open" : ""}`} data-kind="reasoning" data-entrance={displayItems[0]?.id || undefined}>
      <button
        type="button"
        className="reasoning__head"
        onClick={onToggle}
        aria-expanded={open}
      >
        <span className="turn-collapse__label">{label}</span>
        {!hasRunningWork && <ChevronRight className={`reasoning__chevron${open ? " reasoning__chevron--open" : ""}`} size={12} />}
      </button>
      {showLiveStatus && (
        <div className="turn-collapse__live-status" data-live-status="">
          {/* tl 1269: 思考腿与执行腿分两行——并行时（bash 跑着+思考流式中）挤一行
              会互相截断（用户 20261030 现场截图）。每腿独立一行，单腿时视觉不变。 */}
          {liveActionText && (
            <div className="turn-collapse__live-row">
              <span className="turn-collapse__live-action">{liveActionText}</span>
            </div>
          )}
          {subagentLiveTail && (
            <div className="turn-collapse__live-row" data-subagent-fold-live="true">
              <span className="turn-collapse__live-summary">{subagentLiveTail}</span>
            </div>
          )}
          {(throttledReasoning || thinkingPending) && (
            <div className="turn-collapse__live-row">
              <span className="turn-collapse__live-thinking">{t("transcript.liveThinking")}</span>
              {throttledReasoning && (
                <ReasoningSummary
                  text={throttledReasoning}
                  streaming
                  maxChars={160}
                  onOpen={onToggle}
                  className="turn-collapse__live-summary"
                />
              )}
            </div>
          )}
        </div>
      )}
      {images && (
        <div className="turn-collapse__body">
          <CollapsedToolImages group={images} tabId={tabId} />
        </div>
      )}
    </div>
  );
}
