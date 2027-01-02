// useController is the frontend's state machine over the agent event stream. It keeps
// per-tab output, tool state, and approvals while the user switches tabs; components
// render the active tab's state.
import { runtimeStatusSnapshotIsStale } from "./runtimeStatusFreshness";
import { useRuntimeSession } from "./useRuntimeState";
import { deriveTurnRuntime, turnRuntimeSignals, recordTurnRuntimeTransition, type TurnRuntimeDerivation } from "./turnRuntimeState";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { asArray } from "./array";
import { createControllerModelCommands } from "./controllerModelCommands";
import { compactArchivedToolItems } from "./archivedToolItems";
import { historyHeartbeatReceipt, liveHeartbeatReceipt, type HeartbeatReceipt } from "./heartbeatReceipt";
import { addBreadcrumb } from "./breadcrumbs";
import { app, onEffortApplying, onEffortSettled, onEvent, onModelApplying, onReady, onRuntimeRebuilt, onTabMeta, onTabsRestored, onTopicActivation } from "./bridge";
import { clearEffortApplying, handleEffortApplyingEvent, handleEffortSettledEvent } from "../store/effortApplying";
import { clearModelApplying, handleModelApplyingEvent } from "../store/modelApplying";
import { invalidateCache } from "./composerHistory";
import { hydrateQueuedGuidanceBubbles, missingQueuedGuidanceBubbles } from "./inboxSurfaceReconcile";
import { settleForkConversationForTab } from "./forkWorktree";
import type { MessageActionScope, MessageActionState } from "./messageActions";
import { mergeRateBand, type AggregatedRateBand } from "./costRateBand";
import { accumulateTurnCost, normalizeTurnCurrencyCode, sumTurnCostBuckets } from "./costReadout";
import { useTurnCancel } from "./useTurnCancel";
import { answerPromptForActiveTurn, normalizeTurnSubmit, resolveActiveTurnId, resolvePromptForTab } from "./inboxSubmit";
import { findTabAfterSubmitFailure, reduceManagementConfirmation, reduceSubmitDegraded, reduceSubmitFailure } from "./turnSubmissionFailure";
import { formatContextMaintenanceNotice, isNewMaintenanceOperation, rememberMaintenanceOperation } from "./contextMaintenanceTypes";
import { formatGuardianAssessmentNotice } from "./guardianEvents";
import { normalizeCompletionSummary } from "./completionSummary";
import { historicalResultNotice, stripLiveCompletionNotices, withLiveTurnResult, withRunningChecks, withTurnResult } from "./completionResultState";
import { mergeTurnResult } from "./turnResult";
import { invalidateSharedQuery } from "./queryCoalesce";
import { replayPendingPromptsForActiveTab } from "./promptReplay";
import { decideActivationPrompt, describeAskReceipt, judgeAskArrival, judgePromptFenceArrival, judgePromptGoneError, shouldReplayPendingPromptsAfterHydrate, type AskArrivalVerdict } from "./askPanelGate";
import { reportBootHydrateArrival, reportBootSubmission } from "./bootTimeline";
import { createRafBatch } from "./rafBatch";
import { returningTools, reconcileLiveTools, toolPageOwner, settledPageTools } from "./liveToolHistory";
import { foregroundRunningFromRuntimeMeta, type RuntimeMetaSnapshot } from "./runtimeMeta";
import { aliasActivationRequest, noteActivationRequested, noteActivationSettled, noteActivationStarted } from "./sessionDiagnostics";
import { currentSwitchSeq, isSessionMonitorEnabled, noteBeginSwitch, noteEviction, noteHydrateDecision, noteStageTiming, reportStageSummary } from "./sessionMonitor";
import { beginSwitchTrace } from "./switchTrace";
import { applyLiveSegments, coalesceStreamDeltas, completeLiveReasoning, type StreamDeltaEntry, type StreamSegment } from "./streamDeltaBatch";
import { assistantHasContent, ensureActiveAssistant, ensureAssistant, removeEmptyAssistantItems } from "./assistantItems";
// tl1802: 消息渲染通道归一化单一准入闸——七 case 准入判定与行身份 SSOT 的唯一入口。
// tl1902 零份面收口：页面到达方向同文折叠的孪生在场证据（pageUserTwinExtension）
// 与有序 user 同文序列派生（pageUserTextSequence）同样只经闸入口。
import { assistantLiveRowPageTwin, assistantPageTwinGrowth, durableRowPageTwinByID, historyRevisionIsOlder, judgeDurableUserMessageArrival, judgeEventSeq, judgeGuidanceBubble, judgeHistoryRevision, judgeOptimisticUser, judgeSteerNoticeArrival, judgeStreamSegments, pageMessageIdKinds, pageMessageIdSet, pageUserTextSequence, pageUserTwinExtension, replayDuplicatesRenderedTurn, replayUserPageTwin, steerNoticeWithMessageIdRendered, userInputRowWithItemIdRendered, userLiveRowPageTwin } from "./surfaceAdmission";
import { backfillRefSendFaces, refSendFacesByMessageId, type RefSendFace } from "./refSendFace";
import { getTranscriptStore } from "./transcriptStore";
import { recordFrontendDiagnostic } from "./frontendDiagnosticBridge";
import { setDraftRewriteTraceSink } from "./draftRewriteTraceBridge";
import { uiPerfTracker } from "./uiPerf";
import { t } from "./i18n";
// tl1911/tl1913 唯一真相源：显示读数族的双密度估算只经此入口（禁裸 `/ 4`）。
import {
  estimateRawTokensFromChars,
  estimateRawTokensFromText,
  roundEstimatedTokens,
} from "./tokenEstimate";
import {
  appendNoticeItem,
  deliveryReadinessDetail,
  errorMessage,
  isGoalLifecycleNotice,
  isNotActiveTurnRejection,
  isTurnAlreadyRunningRejection,
  localizedNoticeText,
  readinessMissingIds,
  retractStaleWriteAuthorityForRecovery,
} from "./controllerNotices";
// tl1588: 压缩回合状态收敛——分流判定/沉淀/人话 rescue 行的纯逻辑收口。
import {
  appendEpisodeNote,
  episodeRescueLine,
  isEpisodeNoticeCode,
  isTrimRescueMaintenance,
  localizedCompactionFailureReason,
  rescueKindForCode,
  type CompactionEpisodeNote,
} from "./compactionEpisode";
import { applyReadStatusEvent, type ReadStatusHost } from "./readStatus";
import { upsertReadPause } from "./readPause";
import { applyHydrateErrorState, HYDRATE_WATCHDOG_MS, hydrateFailureDetail, hydratePlaceholderItems as resolveHydratePlaceholders, hydrateWatchdogShouldFire } from "./hydrateErrorState";
import { HISTORY_AUTO_RETRY_LIMIT, runBoundedAutoRetry } from "./historyAutoRetry";
import { isHostRecoveryGuidance } from "./hostRecoverySteer";
import { activeTabHydrationPlan, callerSkipOwesFreshnessGate, canAdoptUnboundLiveSurface, countSameIdDuplicates, duplicateLiveItemIds, explainReusableCache, fillChunkStartTurn, fingerprintMatchesMeta, hasResidentSnapshotForEmptySurface, hasReusableCachedTranscript, HISTORY_FILL_CHUNK_ITEMS, HISTORY_TAIL_FIRST_TURNS, hydratedHistoryApplyMode, isStaleResidentProjection, openTopicCache, planHistoryFillChunks, projectionNewerThanResident, residentPageHeavy, residentSurfaceFresh, retainedLiveTail, sameSessionHydrateIdentity, sameSessionPlaceholderItems, sessionChangedReloadNeeded, shouldPreferResidentHistory, type HydrateSurfacePolicy } from "./hydrateHistoryApply";
import { effectiveMaxResidentSessions } from "./resourceBudgets";
import { canReleaseTabState, protectedRuntimeTabs } from "./tabStateEviction";
import { prefetchMruTabs, type PrefetchCandidate } from "./transcriptPrefetch";
import { hydrateIdentityCurrent, olderSessionGeneration, sameGeneration, sessionRefresh } from "./sessionIdentity";
import { historyPageRequestBudget, historyDirectJumpBudget, shouldJumpDirectly } from "./historyPaging";
import { createUniqueItemIDAllocator } from "./historyItemIds";
import { withRemoteProviderUnreachable, withRemoteTurnInterrupted } from "./remoteTurnState";
import type { NavigationResult, SurfaceDataCommit, SurfaceDataOutcome } from "./navigationSurfaceTransition";
import { sameStringList, sameTodoList } from "./todoVisibility";
import { resolveSnapshotTurnStartedAt, resolveTurnStartedAt, snapshotPredatesTurnLifecycle } from "./turnTiming";
import { TurnEventProjector } from "./turnEventProjection";
import { useStaleTurnWatchdog } from "./useStaleTurnWatchdog";
import { useRemoteTabSwitch } from "./useRemoteTabSwitch";
import { useNavigationIntentFence } from "./useNavigationIntentFence";
import type { SearchSource } from "./searchSources";
import { attachWebSearchOutput, historySearchAndAnswer } from "./searchTranscript";
import { fileDiffFromWire, parseTodos, summarize, summarizeFileDiff, type ToolFileDiff } from "./tools";
import { modeHasAutoApproveTools, normalizeMode, normalizeToolApprovalMode, type QualityFloor } from "./types";
import type { CompactionSegmentView, WireCompactionRunStats } from "./types";
import type {
  BalanceInfo,
  CheckpointMeta,
  CollaborationMode,
  ContextInfo,
  DeliveryWorktreeOpenResult,
  EffortInfo,
  HistoryMessage,
  HistoryPage,
  JobView,
  MemoryCitation,
  MemoryView,
  Meta,
  Mode,
  QuestionAnswer,
  RewindResultView,
  SessionMeta,
  TabMeta,
  ToolApprovalMode,
  TopicActivationEvent,
  TurnEventReplayView,
  WireApproval,
  WireAsk,
  WireAskRecord,
  WireMCPInteraction,
  WireCompletionSummary,
  WireDecisionReceipt,
  WireEvent,
  WireExtensionCard,
  WireExtensionForm,
  WireExtensionStatus,
  WireExtensionSurface,
  WireCompaction,
  WireTool,
  WireUsage,
  WireShellExecution,
} from "./types";
import { reportFrontendLog } from "./frontendLog";
import { noteCommit, noteFenceDrop, noteReplaySkip, noteWire } from "./turnTrace";

// 任务1015 会话运行态 SSOT：running 的判定收敛为「后端 RuntimeStatus 投影 ∪
// 本地事件流」的并集。本地事件流（turn_started/turn_done Wire 事件）是后端事
// 件的转发镜像，不是本地推断；它参与并集只为防投影推送延迟（400ms 合批/周期
// 同步）造成的闪断。前端从此没有任何「本地宣布结束」的路径——结束必须投影与
// 本地事件流一致收敛为 idle。
//
// Task 258 相4 / 任务796 的「同 turn id 30s 宽限拒绝」随本件移除：那是本地
// finalize 压过后端 running 的推断路径，正是四信号矛盾（停止按钮消失/可复制
// 出现 vs 后端仍拒绝新 turn → 降级排队提示）的源头。fan-out 卡死（finishing
// 泄漏）由后端 idle-turn bridge（90s）自愈投影，前端从此跟随后端。
export function projectRunningState(
  active: Pick<State, "running" | "lastTurnIdAtDone" | "turnLifecycleObservedAt">,
  runtime: { known: boolean; running?: boolean; state?: { turnId?: string } | null },
): boolean {
  const local = Boolean(active.running);
  if (!runtime.known || runtime.running === undefined) return local;
  return Boolean(runtime.running) || local;
}

export { foregroundRunningFromRuntimeMeta } from "./runtimeMeta";
export {
  deliveryReadinessDetail,
  localizedBackendNoticeText,
  localizedNoticeText,
  quietTranscriptNoticeKey,
  readinessMissingIds,
} from "./controllerNotices";
// tl2056: "unverified" = the host produced a result but its settle confirmation
// never arrived (wire runState="unknown"). It must render as a distinct
// 「结果待核验」face — never as a plain success and never as a running spinner.
export type ToolStatus = "running" | "done" | "error" | "stopped" | "unverified";
// Reserved ToolProgress channel names for sub-agent progress previews (the Go
// tracker emits these; ordinary tool progress must never use them).
export const SUBAGENT_PROGRESS_STATUS = "reasonix.subagent.status";
export const SUBAGENT_PROGRESS_REASONING = "reasonix.subagent.reasoning";
export const SUBAGENT_PROGRESS_TEXT = "reasonix.subagent.text";
export const SUBAGENT_PROGRESS_NOTICE = "reasonix.subagent.notice";
// Reserved names are matched by prefix so a future channel never falls back
// to ordinary tool output on older frontends.
const SUBAGENT_PROGRESS_PREFIX = "reasonix.subagent.";
const TURN_ACTIVITY_KINDS = new Set(["turn_started", "text", "reasoning", "message", "tool_dispatch", "tool_progress", "tool_result_preview", "tool_result"]);
// tl1303 ③: steer_accepted→生效监督（纯观测）的静默阈值与巡检间隔。accepted
// steer 在死 run 里永远不会被注入——2026-10-31 事故的体感就是「发了没反应」。
// acceptance 后静默超过阈值（无 steer 注入、无 tool-round、无输出）即由
// turn-watchdog 面报 desktop.log，让该体感可归因；每次 acceptance 至多一行。
const STEER_SUPERVISION_QUIET_MS = 30_000;
const STEER_SUPERVISION_TICK_MS = 5_000;
// tl2056r1（返修 R1·回合收尾状态不翻）：回合收尾 settle 看门狗的静默阈值与
// 巡检间隔。N 与工具侧 settle 看门狗同参数族（REASONIX_TOOL_SETTLE_WATCHDOG_MS
// 默认 45s，包142 装机 4+ 例零误伤）；同族同参=一个心智模型。前端无 env 通道，
// 常量先例同 steer 30_000。误伤面由双条件压死：会话级卡必须有「本回合统计已到」
// （completionSummary.turnId === activeTurnId，长静默 bash 的统计未到=不触发），
// 且纯残留工作面只在回合已收（activeTurnId 已清）后判定。
export const TURN_FINALIZE_STALL_MS = 45_000;
const TURN_FINALIZE_STALL_TICK_MS = 5_000;
// tl2216 P0-1: delivery-liveness watchdog tick (reads the projector's stall
// verdict). The stall thresholds themselves live in turnEventProjection
// (DELIVERY_STALL_MS / GAP_STALL_MS); this is only the inspection cadence.
const DELIVERY_STALL_TICK_MS = 2_500;
const SUBAGENT_PROGRESS_PHASES = new Set(["queued", "running", "reasoning", "responding", "tool", "retrying", "completed", "partial", "failed", "cancelled"]);
// Tool names that initialize a sub-agent progress card. parallel_tasks/fleet
// are group cards: they settle when their whole child progress tree is
// terminal, since they never receive a terminal status of their own.
// tl1928 live3: cover all built-in subagent dispatch tools (matching ToolCard
// and subagentDirectory) so explore/research/review/security_review/run_skill
// receive live streaming progress and TPS too.
const SUBAGENT_PROGRESS_TOOLS = new Set([
  "task", "read_only_task", "parallel_tasks", "fleet",
  "run_skill", "explore", "research", "review", "security_review",
]);
// Per-channel preview retention. The backend already bounds what it sends
// (8 KiB pending per child); these caps keep one hot card from dominating the
// live conversation memory.
const SUBAGENT_PREVIEW_REASONING_LIMIT = 8 << 10;
const SUBAGENT_PREVIEW_TEXT_LIMIT = 8 << 10;
const SUBAGENT_PREVIEW_NOTICE_LIMIT = 2 << 10;
const RUNTIME_STATUS_ONLY = { hydrateSessionData: false } as const;
export type SubagentPhase = "queued" | "running" | "reasoning" | "responding" | "tool" | "retrying" | "completed" | "partial" | "failed" | "cancelled";
// In-memory-only sub-agent progress preview. Never persisted: history
// hydration rebuilds tool items from the transcript without these fields, and
// the full sub-agent transcript stays the source of truth after a restart.
export type SubagentProgress = {
  phase: SubagentPhase;
  reasoning: string;
  text: string;
  notice: string;
  lastActivityAt: number;
  truncated: boolean;
  durationMs?: number;
  startedAt: number;
  tokensPerSec?: number; // fork #9521: TPS heartbeat for streaming output
  // 任务440: the child's persisted transcript ref, stamped onto progress
  // events once the backend run is prepared (the first queued/running events
  // can legitimately arrive without it — latch the last non-empty value).
  // In-memory only like the rest of the preview; the dock live view reads the
  // transcript through it.
  ref?: string;
  // tl1928: per-turn live streaming buffers for the dock detail and main-area
  // replay Transcript surfaces. Unlike the cumulative `reasoning`/`text`
  // previews, these reset when a new LLM turn starts after a tool/retry
  // boundary so already-persisted turns from ReadSubagentSession are never
  // duplicated while the active turn streams incrementally.
  liveReasoning?: string;
  liveText?: string;
  liveTurnSeq?: number;
  liveTurnSettled?: boolean;
};
import { isTerminalSubagentPhase, type SubagentLiveProgressMap } from "./subagentLiveStream";
export { isTerminalSubagentPhase } from "./subagentLiveStream";
export function isSubagentProgressName(name: string | undefined): boolean {
  return !!name && name.startsWith(SUBAGENT_PROGRESS_PREFIX);
}
// isBackgroundSubagentDispatch reports whether the card's own call set
// run_in_background — the same discrimination the engine makes
// (agent.go isBackgroundTaskCall, execute_one.go SubagentStop): a backgrounded
// task/read_only_task/fleet returns a job id as its result while the child
// keeps working, so the result must not settle the card. parallel_tasks has no
// background form, so its result always means the batch finished.
function isBackgroundSubagentDispatch(name: string, args: string | undefined): boolean {
  if (name !== "task" && name !== "read_only_task" && name !== "fleet") return false;
  if (!args) return false;
  try {
    return (JSON.parse(args) as { run_in_background?: unknown }).run_in_background === true;
  } catch {
    return false; // incomplete/legacy args: treat as foreground
  }
}
function isActiveBackgroundSubagentTool(it: Item): boolean {
  return it.kind === "tool"
    && it.status === "running"
    && isBackgroundSubagentDispatch(it.name, it.args)
    && Boolean(it.subagentProgress)
    && !isTerminalSubagentPhase(it.subagentProgress!.phase);
}

// tl2056r1: the working faces the fold header's 「工作中」 label derives from —
// the session-level flags AND the transcript-level leftovers (a running tool
// item, a live assistant). The turn-finalize watchdog judges this UNION: the
// 20261207 11:39 field scene had State.running already cleared (completion
// panel mounted) while a leftover working face kept the fold header ticking,
// which is exactly why every running-keyed watchdog (frontend stale-turn +
// backend 303/796/tl1288) stayed silent. Exported for the acceptance test.
export function turnWorkingFacesPresent(s: Pick<State, "running" | "turnActive" | "live" | "items">): boolean {
  if (s.running || s.turnActive || s.live) return true;
  return s.items.some((it) => it.kind === "tool" && it.status === "running");
}

/**
 * tl2410：reducer 出口统一摘卡——「工作中」面在场时，最后一个 user 分界之后的
 * completion 卡（「本轮结果」）必须摘（产品契约：两者永不同屏）。
 *
 * 判定收口史：任务522 把摘卡挂在 turn_started 的 startsNewTurn 分支；tl1636
 * 收窄为「卡跟着自己的轮走」（只摘最后一个 user 分界之后，tl2102/tl2216 G5 把
 * 同一判定带进 hydration 面 stripLiveCompletionNotices）。tl2410 现场证明
 * turn_started 单入口不够（H2 结构面）：turn_done 挂卡后，续段 delta 先行
 * （ensureAssistant 把 assistantSegmentOrdinal 0→1、live 尾流重建）+
 * turn_status queued / turn_phase 把 activeTurnId 对齐并置 turnActive=true，
 * startsNewTurn 三分支全不命中 → 摘卡被整体跳过 → 上一轮卡当运行中轮 footer
 * 与「工作中」同屏（随机洗牌 200 序性质测试在单入口修复下仍抓到 152 处违反，
 * 违反源=turn_phase / turn_status / delta 尾流三类置活窗口）。置活信号不止
 * turn_started 一个入口（turn_phase / turn_status / delta 重建 live / 运行中
 * tool item），摘卡必须跟着「面」走而不是跟着「某个事件」走 → 出口统一。
 *
 * 判据与 stripLiveCompletionNotices 调用方实参同源（running || turnActive ||
 * live !== undefined，即 turnWorkingFacesPresent 的 session 级三信号；此处用
 * 完整函数，transcript 级 running tool 遗留面也纳入——同屏契约按面判定）。
 * 例外（既有语义，非本件新增）：exit_plan_mode 审批开启时 turn_done 保留挂卡
 * （「Plan approval can arrive before turn_done...Keep that gate visible」），
 * 审批开启期间不 strip。收尾态（面不在场）零行为——turn_done 挂卡与迟到
 * completion_summary 的 turn_done 挂载语义不受影响。
 */
function stripCompletionOnLiveFace(s: State): State {
  if (s.approval?.tool === "exit_plan_mode") return s;
  if (!turnWorkingFacesPresent(s)) return s;
  if (!s.items.some((item) => item.kind === "notice" && item.variant === "completion")) return s;
  const stripped = stripLiveCompletionNotices(s.items, true);
  return stripped === s.items ? s : { ...s, items: stripped };
}

// tl2056r1: the sweep's trigger verdict, extracted as a pure function so the
// acceptance test pins every gate and the 破坏即红 dual-state (remove the fire
// branch → red) is testable without a timer harness. Gates in order:
// working faces → user-prompt gates (legal non-idle) → cancel flow ownership →
// quiet ≥ N on stamped evidence → content-complete proxy (session-level card
// needs THIS turn's stats; leftover-face-only needs the turn collected).
export type TurnFinalizeStallState = Pick<State, "running" | "turnActive" | "live" | "items" | "activeTurnId" | "completionSummary" | "approval" | "ask" | "mcpInteraction" | "pendingPrompt" | "cancelRequested">;
export function turnFinalizeStallVerdict(
  s: TurnFinalizeStallState,
  lastActivityAt: number,
  now: number,
  timeoutMs = TURN_FINALIZE_STALL_MS,
): { fire: boolean; quietForMs: number } {
  if (!turnWorkingFacesPresent(s)) return { fire: false, quietForMs: 0 };
  if (s.approval || s.ask || s.mcpInteraction || s.pendingPrompt || s.cancelRequested) return { fire: false, quietForMs: 0 };
  if (!lastActivityAt || lastActivityAt <= 0) return { fire: false, quietForMs: 0 };
  const quietForMs = Math.max(0, now - lastActivityAt);
  if (quietForMs < timeoutMs) return { fire: false, quietForMs };
  const sessionStuck = (s.running || s.turnActive) && s.activeTurnId !== undefined
    && s.completionSummary?.turnId === s.activeTurnId;
  const transcriptStuck = !s.running && !s.turnActive && s.activeTurnId === undefined;
  return { fire: sessionStuck || transcriptStuck, quietForMs };
}

// tl2056r2（fence 超时释放·翻态面本体）: the stall flip extracted from the
// turn_finalize_stall case so the fence-release notice can land the exact same
// face — two triggers (sweep dispatch / backend release notice), one flip.
// Exported for the acceptance test.
export function applyFinalizeStallFlip(s: State): State {
  const items = s.items.map((it) => {
    if (it.kind === "tool" && it.status === "running") return { ...it, status: "unverified" as const };
    if (it.kind === "assistant" && (it.streaming || !it.reasoningComplete)) {
      return { ...it, streaming: false, reasoningComplete: true };
    }
    return it;
  });
  return {
    ...s,
    items,
    live: undefined,
    currentAssistant: undefined,
    running: false,
    turnActive: false,
    turnPhase: undefined,
    pendingPrompt: false,
    ...clearedTurnStop,
    cancellable: false,
    finalizeStall: true,
    turnLifecycleObservedAt: promptEventClock(),
  };
}

// tl2056r2: wire contract for the Go fence-release notice (Go side:
// internal/agent/tool_settle_watchdog.go noticeCodeToolSettleFenceReleased).
export const TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE = "tool_settle_fence_released";
// tl2056r2 R2-2: wire contract for the watchdog FIRED notice (Go side:
// noticeCodeToolSettleWatchdog, Detail carries "settle_watchdog_fired call=<id>").
export const TOOL_SETTLE_WATCHDOG_NOTICE_CODE = "tool_settle_watchdog";

// tl2056r2 R2-2（UI 消费 watchdog 标记·消除「显示工作中」的黄牌缺口）: the
// fired notice names the exact call whose settle confirmation broke — flip
// THAT tool card out of its running spinner into the unverified yellow card
// (包142 face, DOM testid tool-card-unverified). Card-targeted only: the turn
// may legitimately still be working on later rounds, so the turn-level faces
// are NOT touched here (the release notice / r1 sweep own those).
export function maybeApplySettleWatchdogCardFlip(s: State, code: string | undefined, detail: string | undefined): State {
  if (code !== TOOL_SETTLE_WATCHDOG_NOTICE_CODE) return s;
  const m = /call=([A-Za-z0-9_\-:.]+)/.exec(detail ?? "");
  if (!m) return s;
  const callId = m[1];
  let changed = false;
  const items = s.items.map((it) => {
    if (it.kind === "tool" && it.id === callId && it.status === "running") {
      changed = true;
      return { ...it, status: "unverified" as const };
    }
    return it;
  });
  return changed ? { ...s, items } : s;
}

// tl2056r2（前端共面·UI 落已结束）: the backend force-release notice rides the
// ordinary notice channel; on THIS code the same user-gate guards as the sweep
// apply and the flip lands — a fence released while residual working faces are
// stuck falls to「已工作」past state immediately instead of waiting for the
// next turn's turn_done. The notice line itself still renders (its append ran
// first; the flip's items.map preserves notices). Exported for the test.
export function maybeApplyFenceReleasedFlip(s: State, code: string | undefined): State {
  if (code !== TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE) return s;
  // Mid-turn safety: a fence can outlive its own turn while the turn keeps
  // working on later rounds — never flip a live turn's session-level faces.
  // Residual faces on a collected turn (running=false) are the target shape.
  if (s.running || s.turnActive) return s;
  if (!turnWorkingFacesPresent(s)) return s;
  if (s.approval || s.ask || s.mcpInteraction || s.pendingPrompt || s.cancelRequested) return s;
  return applyFinalizeStallFlip(s);
}
function terminalStatusOf(phase: string): ToolStatus {
  switch (phase) {
    case "completed": return "done";
    case "partial": return "error";
    case "failed": return "error";
    case "cancelled": return "stopped";
  }
  return "running";
}
function freshSubagentProgress(): SubagentProgress {
  const now = Date.now();
  return { phase: "running", reasoning: "", text: "", notice: "", lastActivityAt: now, truncated: false, startedAt: now };
}
/** Keeps the most recent `limit` code points; surrogate pairs stay intact. */
function tailPreview(text: string, limit: number): string {
  if (text.length <= limit) return text;
  const pts = Array.from(text);
  return pts.slice(pts.length - limit).join("");
}
// --- Sub-agent progress reducer helpers --------------------------------------
function reduceSubagentProgress(prev: SubagentProgress, t: WireTool): SubagentProgress | undefined {
  const sp: SubagentProgress = { ...prev, lastActivityAt: Date.now() };
  // 任务440: latch the transcript ref the moment a progress event carries it —
  // the binding outlives the individual event and feeds the dock live view.
  if (t.subagentRef) sp.ref = t.subagentRef;
  switch (t.name) {
    case SUBAGENT_PROGRESS_STATUS: {
      const phase = t.output ?? "";
      if (!SUBAGENT_PROGRESS_PHASES.has(phase)) return undefined; // unknown phase: ignore
      sp.phase = phase as SubagentPhase;
      if (isTerminalSubagentPhase(phase)) {
        if (typeof t.durationMs === "number") sp.durationMs = t.durationMs;
        sp.liveReasoning = undefined;
        sp.liveText = undefined;
        sp.liveTurnSettled = undefined;
      } else if ((phase === "tool" || phase === "retrying") && (sp.liveReasoning || sp.liveText)) {
        // Hold the just-finished turn's buffer until autosave+poll persists it
        // (or the next turn's first delta resets it) so the detail view never
        // blanks across the 0~3.5s autosave window.
        sp.liveTurnSettled = true;
      }
      // TPS heartbeat (tl1912 / #9521): only live streaming phases carry a
      // positive sampled rate; tool/terminal/stalled frames omit or zero it so
      // a card never renders a stale tok/s.
      sp.tokensPerSec = !isTerminalSubagentPhase(phase) && typeof t.tokensPerSec === "number" && t.tokensPerSec > 0
        ? t.tokensPerSec
        : undefined;
      break;
    }
    case SUBAGENT_PROGRESS_REASONING: {
      const delta = t.output ?? "";
      sp.reasoning = tailPreview(sp.reasoning + delta, SUBAGENT_PREVIEW_REASONING_LIMIT);
      if (delta) {
        // A reasoning delta after a settled turn or after answer text always
        // begins a new LLM turn; reset per-turn buffers and bump the turn id.
        if (sp.liveTurnSettled || (sp.liveText ?? "") !== "") {
          sp.liveReasoning = "";
          sp.liveText = "";
          sp.liveTurnSettled = false;
          sp.liveTurnSeq = (sp.liveTurnSeq ?? 0) + 1;
        }
        sp.liveReasoning = tailPreview((sp.liveReasoning ?? "") + delta, SUBAGENT_PREVIEW_REASONING_LIMIT);
      }
      sp.truncated = sp.truncated || !!t.truncated;
      break;
    }
    case SUBAGENT_PROGRESS_TEXT: {
      const delta = t.output ?? "";
      sp.text = tailPreview(sp.text + delta, SUBAGENT_PREVIEW_TEXT_LIMIT);
      if (delta) {
        if (sp.liveTurnSettled) {
          sp.liveReasoning = "";
          sp.liveText = "";
          sp.liveTurnSettled = false;
          sp.liveTurnSeq = (sp.liveTurnSeq ?? 0) + 1;
        }
        sp.liveText = tailPreview((sp.liveText ?? "") + delta, SUBAGENT_PREVIEW_TEXT_LIMIT);
      }
      sp.truncated = sp.truncated || !!t.truncated;
      break;
    }
    case SUBAGENT_PROGRESS_NOTICE:
      sp.notice = tailPreview(sp.notice + (t.output ?? ""), SUBAGENT_PREVIEW_NOTICE_LIMIT);
      sp.truncated = sp.truncated || !!t.truncated;
      break;
    default:
      return undefined;
  }
  return sp;
}

function recordSubagentLiveProgress(
  prevMap: Record<string, SubagentProgress> | undefined,
  callId: string,
  sp: SubagentProgress,
): Record<string, SubagentProgress> {
  const next: Record<string, SubagentProgress> = prevMap ? { ...prevMap } : {};
  if (callId) next[callId] = sp;
  if (sp.ref) next[`ref:${sp.ref}`] = sp;
  return next;
}

// Re-attaches active (non-terminal) in-memory sub-agent progress onto tool
// items rebuilt by history hydration/rebase (e.g. a background task whose
// "Started background task..." tool_result already landed in persisted history
// while the child continues streaming across turns). Terminal entries are
// ignored so settled cards stay clean.
function reattachLiveSubagentProgress(
  items: Item[],
  liveMap: Record<string, SubagentProgress> | undefined,
): Item[] {
  if (!liveMap || items.length === 0) return items;
  let changed = false;
  const next = items.map((it) => {
    if (it.kind !== "tool" || it.subagentProgress) return it;
    const live = liveMap[it.id];
    if (!live || isTerminalSubagentPhase(live.phase)) return it;
    changed = true;
    return { ...it, subagentProgress: live, status: "running" as const };
  });
  return changed ? next : items;
}

// Applies one reserved ToolProgress event to the target card's in-memory
// preview AND the tab-level live progress map (so ListSubagentsByParent,
// registry rows, and the composer capsule receive live deltas & TPS even when
// no transcript card is mounted in memory). Never writes tool.output, the
// parent LiveStream, or history data.
function applySubagentProgress(s: State, t: WireTool): State {
  if (!t.id) return s;
  const idx = s.items.findIndex((it) => it.kind === "tool" && it.id === t.id);
  if (idx < 0) {
    const existing = s.subagentLiveProgress?.[t.id]
      ?? (t.subagentRef ? s.subagentLiveProgress?.[`ref:${t.subagentRef}`] : undefined);
    if (existing && isTerminalSubagentPhase(existing.phase)) return s;
    const sp = reduceSubagentProgress(existing ?? freshSubagentProgress(), t);
    if (!sp) return s;
    return {
      ...s,
      subagentLiveProgress: recordSubagentLiveProgress(s.subagentLiveProgress, t.id, sp),
    };
  }
  const next = [...s.items];
  const it = next[idx];
  if (it.kind !== "tool") return s;
  const knownLive = it.subagentProgress
    ?? s.subagentLiveProgress?.[t.id]
    ?? (t.subagentRef ? s.subagentLiveProgress?.[`ref:${t.subagentRef}`] : undefined);
  if (knownLive && isTerminalSubagentPhase(knownLive.phase)) return s;
  const baseProgress = knownLive ?? (SUBAGENT_PROGRESS_TOOLS.has(it.name) ? freshSubagentProgress() : undefined);
  if (!baseProgress) return s;
  const sp = reduceSubagentProgress(baseProgress, t);
  if (!sp) return s;
  // Non-terminal progress events prove the child is actively running (including
  // background tasks that outlive their parent turn or survive history rebase).
  const status: ToolStatus = isTerminalSubagentPhase(sp.phase) ? terminalStatusOf(sp.phase) : "running";
  next[idx] = { ...it, subagentProgress: sp, status };
  return {
    ...s,
    items: next,
    subagentLiveProgress: recordSubagentLiveProgress(s.subagentLiveProgress, t.id, sp),
  };
}
// Nested real tool activity refreshes its sub-agent parent's recent activity
// and switches the phase to "tool". Terminal parents are left untouched.
function touchSubagentParent(
  next: Item[],
  parentId: string,
  liveMap?: Record<string, SubagentProgress>,
): Record<string, SubagentProgress> | undefined {
  const idx = next.findIndex((it) => it.kind === "tool" && it.id === parentId && it.subagentProgress);
  if (idx < 0) {
    const existing = liveMap?.[parentId];
    if (!existing || isTerminalSubagentPhase(existing.phase)) return liveMap;
    const settled = existing.liveTurnSettled || Boolean(existing.liveReasoning || existing.liveText);
    const updated: SubagentProgress = {
      ...existing,
      phase: "tool",
      lastActivityAt: Date.now(),
      tokensPerSec: undefined,
      ...(settled ? { liveTurnSettled: true } : {}),
    };
    return recordSubagentLiveProgress(liveMap, parentId, updated);
  }
  const it = next[idx];
  if (it.kind !== "tool" || !it.subagentProgress || isTerminalSubagentPhase(it.subagentProgress.phase)) return liveMap;
  const settled = it.subagentProgress.liveTurnSettled || Boolean(it.subagentProgress.liveReasoning || it.subagentProgress.liveText);
  const updated: SubagentProgress = {
    ...it.subagentProgress,
    phase: "tool",
    lastActivityAt: Date.now(),
    tokensPerSec: undefined,
    ...(settled ? { liveTurnSettled: true } : {}),
  };
  next[idx] = {
    ...it,
    subagentProgress: updated,
  };
  return recordSubagentLiveProgress(liveMap, parentId, updated);
}

// ── tl1928 r5: 跨 tab 共享的子代理 live store（模块级）────────────────────────
//
// 双真相源收口：wire delta 的生产侧写的是**父 tab** 的 State.subagentLiveProgress
// （applySubagentProgress），而消费面（主区 replay 面 / 右侧任务面板 / 工具卡 /
// composer capsule）只读**活跃 tab** 的 State（App.tsx visibleRuntimeState）——
// 切 tab 或父轮结束后消费三键落空，子代理三面一起跳出流式（20261203 用户实报
// 「三面都不流」）。
//
// 本 store 是同一 wire 事件的第二份物化（键 callId + `ref:<ref>`），推进函数与
// reducer 逐字节同语义（reduceSubagentProgress / touchSubagentParent 的 map 分支
// 原样复用），由 wire handler 在 reducer 视野一致的位置（fence/generation/重放
// fence 之后、dispatch 之前）镜像观察——reducer 看得见的事件它才看得见。消费侧
// 用 mergeSubagentLiveProgressMaps 按 lastActivityAt 逐键取新合并（与
// lookupSubagentLiveProgress 的既有新鲜度契约一致），State 的 per-tab map 语义
// 零改动（消费侧兼容）。终态即删：终态进度落盘/转录才是真相，store 只承载
// live 期。容量封顶防无界增长。
const SUBAGENT_LIVE_STORE_MAX = 256;
const subagentLiveStoreByKey = new Map<string, SubagentProgress>();
const subagentLiveStoreListeners = new Set<() => void>();

function subagentLiveStoreNotify(): void {
  // tl2100 候拍板项 A（用户拍板落地）：settle-paced notify，与 bump 同款三态。
  // 同族机制：subagent 进度风暴（每事件 record→notify→App 级 uSES setState）×
  // 大会话慢渲染 → 每事件一次 App 全树渲染（性能风暴面）。bump 侧已
  // settle-paced（本件主修）；notify 是同一事件的第二渲染刺激源，同款收敛：
  // 周期首发立即通知（单事件行为与从前一致），在途折叠，由
  // drainSubagentLiveStoreNotifications（挂 useController 每-commit effect）
  // post-commit 排干。实证备注：React 19.3.1 的 uSES store-rerender 走非
  // 计数 lane，本形态当前不触发 #185 计数器——本收敛的即时收益是风暴下的
  // 渲染/扫动降频（守护=tl2100-subagent-storm-nested-update 折叠判据），
  // 并对 lane 语义未来变化保持防御。
  if (!subagentNotifyCycleOpen) {
    subagentNotifyCycleOpen = true;
    for (const listener of subagentLiveStoreListeners) listener();
    return;
  }
  subagentNotifyDirty = true;
}
// Store 侧 settle 周期旗标（模块级：store 与订阅者生命周期一致）。
let subagentNotifyCycleOpen = false;
let subagentNotifyDirty = false;
// tl2100: post-commit 排干——由 useController 的每-commit drain effect 调用
// （在该 effect 的 version-cycle 早退之前，保证无 bump 的纯 store 风暴也能收周期）。
export function drainSubagentLiveStoreNotifications(): void {
  if (!subagentNotifyCycleOpen) return;
  if (subagentNotifyDirty) {
    subagentNotifyDirty = false;
    for (const listener of subagentLiveStoreListeners) listener();
    return;
  }
  subagentNotifyCycleOpen = false;
}

// useSyncExternalStore 契约：父 tab 不活跃时其 delta 走 stream_delta 抑制路径
// 不 bump 主树，store 订阅是跨 tab 流式的渲染刺激源。
export function subscribeSubagentLiveStore(listener: () => void): () => void {
  subagentLiveStoreListeners.add(listener);
  return () => {
    subagentLiveStoreListeners.delete(listener);
  };
}

function subagentLiveStoreRecord(callId: string, sp: SubagentProgress): void {
  if (callId) subagentLiveStoreByKey.set(callId, sp);
  if (sp.ref) subagentLiveStoreByKey.set(`ref:${sp.ref}`, sp);
  if (subagentLiveStoreByKey.size > SUBAGENT_LIVE_STORE_MAX) {
    // 超限：淘汰最久未活动的条目（store 里只有 live 期条目，终态已删）。
    const entries = Array.from(subagentLiveStoreByKey.entries()).sort((a, b) => a[1].lastActivityAt - b[1].lastActivityAt);
    for (let i = 0; i < entries.length && subagentLiveStoreByKey.size > SUBAGENT_LIVE_STORE_MAX; i += 1) {
      subagentLiveStoreByKey.delete(entries[i][0]);
    }
  }
  subagentLiveStoreNotify();
}

function subagentLiveStoreDrop(callId: string | undefined, ref: string | undefined): void {
  if (callId) subagentLiveStoreByKey.delete(callId);
  if (ref) subagentLiveStoreByKey.delete(`ref:${ref}`);
}

// Mirror of applySubagentProgress + touchSubagentParent + tool_result settle,
// fed from the wire handler at reducer-visibility parity. Pure store side; the
// per-tab State semantics are untouched.
export function observeSubagentLiveStoreFromWire(e: WireEvent): void {
  if (e.kind === "tool_progress" || e.kind === "tool_result" || e.kind === "tool_dispatch") {
    const t = e.tool;
    if (!t?.id) return;
    if (e.kind === "tool_progress" && isSubagentProgressName(t.name)) {
      const existing = subagentLiveStoreByKey.get(t.id)
        ?? (t.subagentRef ? subagentLiveStoreByKey.get(`ref:${t.subagentRef}`) : undefined);
      if (existing && isTerminalSubagentPhase(existing.phase)) return;
      const sp = reduceSubagentProgress(existing ?? freshSubagentProgress(), t);
      if (!sp) return;
      if (isTerminalSubagentPhase(sp.phase)) {
        subagentLiveStoreDrop(t.id, sp.ref ?? t.subagentRef);
        return;
      }
      subagentLiveStoreRecord(t.id, sp);
      return;
    }
    if (t.parentId) {
      const existing = subagentLiveStoreByKey.get(t.parentId) ?? subagentLiveStoreByKey.get(`ref:${t.parentId}`);
      if (!existing || isTerminalSubagentPhase(existing.phase)) return;
      const settled = existing.liveTurnSettled || Boolean(existing.liveReasoning || existing.liveText);
      const updated: SubagentProgress = {
        ...existing,
        phase: "tool",
        lastActivityAt: Date.now(),
        tokensPerSec: undefined,
        ...(settled ? { liveTurnSettled: true } : {}),
      };
      subagentLiveStoreRecord(t.parentId, updated);
    }
  }
}

// Per-key freshness merge (the lookupSubagentLiveProgress contract: a fresher
// wire delta always wins). Both maps are materializations of the same wire
// events; neither outranks the other wholesale.
export function mergeSubagentLiveProgressMaps(
  base: SubagentLiveProgressMap | undefined,
  overlay: SubagentLiveProgressMap | undefined,
): SubagentLiveProgressMap | undefined {
  if (!base || Object.keys(base).length === 0) return overlay;
  if (!overlay || Object.keys(overlay).length === 0) return base;
  const merged: Record<string, SubagentProgress> = { ...base };
  for (const [key, sp] of Object.entries(overlay)) {
    const incumbent = merged[key];
    if (!incumbent || sp.lastActivityAt >= incumbent.lastActivityAt) merged[key] = sp;
  }
  return merged;
}

// Store 侧快照（引用稳定：仅在条目变化时换新对象，避免每次渲染重建整表）。
let subagentLiveStoreSnapshotCache: SubagentLiveProgressMap | undefined;
export function subagentLiveStoreSnapshot(): SubagentLiveProgressMap | undefined {
  if (subagentLiveStoreByKey.size === 0) return undefined;
  const entries = Array.from(subagentLiveStoreByKey.entries());
  if (
    subagentLiveStoreSnapshotCache &&
    entries.length === Object.keys(subagentLiveStoreSnapshotCache).length &&
    entries.every(([key, sp]) => subagentLiveStoreSnapshotCache![key] === sp)
  ) {
    return subagentLiveStoreSnapshotCache;
  }
  subagentLiveStoreSnapshotCache = Object.fromEntries(entries);
  return subagentLiveStoreSnapshotCache;
}
export type LiveStream = {
  id: string;
  text: string;
  reasoning: string;
  reasoningComplete: boolean;
  reasoningStartedAt?: number;
  reasoningCompletedAt?: number;
};
/** Speculative journal for one sampling attempt — rolled back on discard. */
type StreamAttemptJournal = {
  id: string;
  baselineLive?: LiveStream;
  baselineTurnArgChars: number;
  /** Tool cards created by this attempt (running, no result yet). */
  createdToolIds: string[];
  /** Prior state of tools that existed before this attempt and were patched. */
  priorTools: Record<string, Extract<Item, { kind: "tool" }>>;
};
export type ControllerLiveStore = {
  subscribe: (tabId: string | undefined, listener: () => void) => () => void;
  getSnapshot: (tabId: string | undefined) => LiveStream | undefined;
  getModelActiveAt?: (tabId: string | undefined) => number | undefined;
};
export type HistoryMutationKind = "replace" | "prepend" | "append" | "patch";
export type HistoryMutation = { seq: number; kind: HistoryMutationKind };
export type HistoryLoadTrigger = "viewport-user" | "question-jump" | "question-jump-latest" | "retry" | "auto-fill";
export type HydrateReason = "switch-tab" | "new-session" | "resume-session" | "open-topic" | "startup" | "rewind" | "session-changed" | "synthesize-done" | "session-follow" | "delivery-stall";
type SyncActiveTabOptions = { preserveCachedHistory?: boolean; navigationIntentSeq?: number; surfacePolicy?: HydrateSurfacePolicy; deferHydration?: boolean };
// A ticketed StartTopicActivation in flight. Only the latest one is tracked:
// superseded requests get "cancelled" from the backend and are ignored.
type PendingTopicActivation = {
  requestId: string;
  navigationSeq: number;
  tabId?: string;
  placeholderItems?: Item[];
  /** Terminal event that arrived before the ticket resolved. */
  terminal?: TopicActivationEvent;
};
type ModelSwitchQueueResult = "applied" | "superseded";
type ModelSwitchQueueRequest = {
  name: string;
  resolve: (result: ModelSwitchQueueResult) => void;
  reject: (err: unknown) => void;
};
type ModelSwitchQueueState = {
  running: boolean;
  pending?: ModelSwitchQueueRequest;
  fallbackBalance?: BalanceInfo;
};
const HISTORY_PAGE_TURNS = 60;

export type TurnPhaseName = "working" | "checking" | "verifying" | "reviewing" | string;
export type Item =
  | { kind: "user"; id: string; submissionId?: string; text: string; submitText?: string; failed?: boolean; createdAt?: number; checkpointTurn?: number; historyTurn?: number; inboxItemId?: string; /** tl1611: this row is a mid-turn steer's next-turn materialization (the 723 pairing key hit a steer notice) — UserMessage renders the ↪ mark so the entity stays distinguishable from a typed message. */ steerProvenance?: boolean; /** tl1712: in-memory only (never persisted/history). This row came from a no-itemId `user_input` announce — a backend direct submission. The rebase merge uses the marker to collapse the row into its already-persisted page twin; composer rows carry no marker and typed duplicates stay untouched. */ hostAnnounced?: boolean; /** tl2151: the merged carrier's structured segments stamp (mergedSegmentsV1 JSON) from the user_input event. Absent on history/replay-without-stamp rows — MergedMessageBody degrades to the text-split path (两形态兼容). */ mergedSegments?: string; /** tl2256: the transcript message's durable id — the SAME id the live announce (wire key messageId), the ledger replay and the hydrate page (HistoryMessage.messageId) carry. The admission gate adjudicates duplicates by this key first; absent on optimistic composer rows and legacy no-id data (those keep the existing heuristics). */ messageId?: string; /** tl2413（批 B）R2/R6：发送现场的一次组装只读摘要（编号、类型、显示字段、附带结果）。挂在行上、随 tl2256 R4 的 submissionId → messageId 原位替换自然迁移——不另造第三种键，不按正文补挂（A31/B21：同文两条只有带摘要那条有卡）。内存字段，不进历史持久化。 */ refSummary?: string }
  | { kind: "assistant"; id: string; text: string; reasoning: string; streaming: boolean; wasStreamed?: true; reasoningComplete?: boolean; reasoningDurationMs?: number; workDurationMs?: number; createdAt?: number; memoryCitations?: MemoryCitation[]; searchSources?: SearchSource[]; turnDoneAt?: number; turnUsage?: import("./turnToolTally").TurnUsageSnapshot; /** tl2256 R3: the transcript message's durable id (provider Message.ID) — the hydrate page half of the three-channel identity (Go historyMessageRow passes it 1:1 for every role). Absent on live stream rows (the durable id only exists once the segment commit appends the message) and legacy no-id data; the merge-point twin fold adjudicates by id when present, by the growth-evidenced content signature otherwise. */ messageId?: string }
  | { kind: "phase"; id: string; text: string }
  | { kind: "notice"; id: string; level: "info" | "warn"; text: string; detail?: string; code?: string; suggestion?: string; title?: string; variant?: "delivery" | "completion"; action?: "continue_delivery" | "open_changes" | "recover_context" | "consolidate_recovery" | "manual_continue" | "view_versions" | "retry_reasoning_only"; recoveryId?: string; completionSummary?: WireCompletionSummary; decisionReceipt?: WireDecisionReceipt; askRecord?: WireAskRecord; missing?: string[]; inboxItemId?: string; steerDeferred?: boolean; createdAt?: number; /** tl2256 R4: the steer source message's durable id — SteerRows hydrate rows and (B2) live Steer events carry the SAME id the persisted transcript row does, so the receipt bubble / consume notice / history notice join by identity. Absent on every other notice kind (host guidance, system notices) — they never enter the steer identity class. */ messageId?: string; /** tl1427: trajectory-ledger-only record — the chat row projection skips it; the trajectory view still consumes it. */ trajectoryOnly?: boolean }
  | {
      kind: "compaction";
      id: string;
      pending: boolean;
      trigger: string;
      messages: number;
      summary: string;
      archive: string;
      done?: number; // fork: chunked-compaction progress
      total?: number;
      // 任务 556: live readout while pending (backend CompactionProgress).
      // tl1689: the TERMINAL card also carries the pass's FINAL readout —
      // compaction_done inherits the pending card's last values (the backend
      // seal frame's final tokens/tps when it seals, otherwise the last
      // interval-gated frame) so the hover metrics card can state 平均吞吐/
      // 摘要输出 after resolution. Hydrated history cards carry none.
      tokens?: number;
      tokensPerSec?: number;
      // tl2105b 增量3: per-fragment states from CompactionProgress (the
      // pending card's hover popover). Absent = legacy sender / no popover.
      segments?: CompactionSegmentView[];
      // 任务 973: compaction_started stamp — feeds the「已 XXs」elapsed leg of
      // the live readout (compactionLive.ts) so the pending card ticks within
      // 3s even before the summarizer's first token estimate lands. In-memory
      // only, same convention as ToolItem.startedAt: hydrated cards carry no
      // stamp and therefore render no elapsed.
      startedAt?: number;
      // tl1689: terminal stamp — compaction_done records the resolution time
      // next to the inherited startedAt so the hover metrics card states the
      // pass's duration (the 26.6s 式 readout). In-memory only, same
      // convention as startedAt: hydrated cards carry no stamp.
      endedAt?: number;
      // tl2146（tl2129 #5 时间戳补面）：压缩的墙钟锚（compaction_started 时刻，
      // unix ms）——终局/失败卡卡下 CardTime 的显示源，回答「这次压缩在几点」。
      // 双形态可选字段，只加不改：live 卡 started 同刻内存戳（973 同约定）；
      // 水合卡经 wire HistoryMessage.createdAt 透传（Go 侧 legacy 回放从事件
      // 记录自身时间戳读时填充，读路径兼容缺字段旧载荷=降级不显示）。两形态
      // 都不进任何持久化口径，sidecar 零变化。
      createdAt?: number;
      // 任务 867: a failed pass stays visible (failed/attempt/reason) instead
      // of vanishing while the watermark climbs; the next CompactionStarted
      // flips this card back to pending instead of stacking a duplicate.
      failed?: boolean;
      attempt?: number;
      reason?: string;
      // 任务 1021: 1-based pass number inside ONE compression session, echoed
      // by every CompactionStarted/compaction_done of that session (backend
      // event.Compaction.Pass). While a session still has a later pass in
      // flight, an ok compaction_done for an earlier pass keeps THIS card
      // pending — the「上下文已压缩」terminal state shows only after the
      // session's last pass resolves, never alongside a running one.
      pass?: number;
      // 任务 1021: the latest ok summary seen for this card while its session
      // keeps running. The terminal card surfaces it once the session
      // resolves; until then the card stays the in-progress surface.
      interimSummary?: string;
      // tl1588: 压缩回合内部状态沉淀（episode sink）。压缩会话打开期间，
      // 预填充/中断/续轮/裁剪/恢复提示/压缩等待/流中断等状态不再逐条落
      // notice 行刷 transcript，改挂到本卡的详情区（可展开）；兜底动作另出
      // 一条人话 rescue 行。有界 FIFO、仅内存——水合卡不携带（973
      // startedAt 同约定），窗口外的 notice 行为逐字不变。
      episodeNotes?: CompactionEpisodeNote[];
      // tl1648 失败卡事实（failed 卡专用）：本次是否未安装压缩（读数为何
      // 不降的明示）与上次成功压缩时间。水合卡经存档重建路径同样携带。
      foldInstalled?: boolean;
      lastSuccessAt?: number;
      // tl2157 失败卡事实（failed 卡专用）：封闭错误分类 token（"merge" |
      // "compress" | …，遥测 err_type= 同源）——失败卡 err_type 展开行的数据
      // 源。absent = legacy 后端/水合旧载荷，行整行隐藏。
      errType?: string;
      // tl2370: 本 pass 的阶段（"segments" | "segments_done" | "merging" |
      // "committing"）与请求计数（stats=本 pass、sessionStats=整次累计）。
      // absent/undefined = legacy 后端/单发摘要 pass——行不渲染（未知），
      // 绝不据段数推算。替换语义：每次事件整包替换（重放不累加）。
      stage?: string;
      stats?: WireCompactionRunStats;
      sessionStats?: WireCompactionRunStats;
      // tl2370 (ok 终局卡)：摘要带缺尾标记（合并输出被 provider 截断降级，
      // tl2120r3 L3①）——终局卡明示「摘要缺尾」而非读作完整已应用。
      summaryTruncated?: boolean;
      // tl1689 补强 (ok 终局卡)：Done 事件直带的释放指标——释放前后计费
      // tokens（释放量）、摘要请求缓存命中/未命中拆分（摘要输入）、pass
      // begin→Done 墙钟耗时。0 = 未携带（legacy 后端/水合卡），hover 卡
      // 对应行整行隐藏。
      sourceTokens?: number;
      projectionTokens?: number;
      summaryHitTokens?: number;
      summaryMissTokens?: number;
      // tl1914 (ok 终局卡)：Done 事件直带的摘要输出真值（provider usage
      // CompletionTokens），供 CompactionMetricsCard 与流式估算对账；0 = 未携带，降级仅估算。
      summaryOutputTokens?: number;
      durationMs?: number;
    }
  | {
      kind: "tool";
      id: string;
      turnId?: string;
      name: string;
      args: string;
      readOnly: boolean;
      /** Registered static safety metadata (task 426 single source); absent for dynamic tools. */
      riskLevel?: "low" | "medium" | "high";
      destructive?: boolean;
      resolvedName?: string;
      capabilityId?: string; subagentOutcome?: import("./subagentOutcome").SubagentOutcome;
      status: ToolStatus;
      heartbeatReceipt?: HeartbeatReceipt;
      output?: string; searchSources?: SearchSource[]; searchSourcesStatus?: "available" | "not_provided"; searchSummary?: string; // display-only provider search results; replay data stays in output/serverSearch
      error?: string;
      truncated?: boolean;
      dataArchived?: boolean; // args/output trimmed for memory; full data available via backend
      imagePaths?: string[]; // Preview paths only, never image bytes or the full receipt.
      durationMs?: number; startedAt?: number; // Date.now() at dispatch; in-memory only, so hydrated cards show no live elapsed
      subject?: string; // stable collapsed subject from archived history payloads
      summary?: string; // stable collapsed readout kept even after args/output archive
      fileDiff?: ToolFileDiff; // previewed whole-file diff from writer dispatch
      isShell?: boolean; // bash tool or !command — structured shell card presentation
      execution?: WireShellExecution; // local shell metadata
      parentId?: string; // a sub-agent call nests under the `task` call with this id
      profile?: { model?: string; effort?: string }; // subagent model/effort from tool event
      argChars?: number; // args still streaming from the model: cumulative chars received
      argsPreview?: string; // tl1475: bounded head+tail excerpt of the still-streaming args (display-only); cleared by the full dispatch
      subagentProgress?: SubagentProgress; // in-memory-only preview, never hydrated from history
      verifying?: boolean; // Host-confirmed check execution; never inferred from prose.
    }
  | {
      kind: "extension";
      id: string;
      // surfaceKey is "<pluginId>:<surfaceId>"; a re-published card replaces the
      // previous one in place instead of appending a duplicate transcript entry.
      surfaceKey: string;
      pluginId: string;
      surfaceId: string;
      generation?: number;
      card: WireExtensionCard;
    };

type ToolItem = Extract<Item, { kind: "tool" }>;
export type ExtensionItem = Extract<Item, { kind: "extension" }>;
// Extension UI surfaces (stage 8b2) — per-tab state fed by extension_surface /
// extension_status wire events. Statuses and generations key on
// "<pluginId>:<surfaceId>"; the form is the single pending form surface (a new
// form replaces the old, matching the backend's one-blocking-prompt model);
// notifications queue until the App drains them into the toast system.
export interface ExtensionStatusEntry {
  pluginId: string;
  surfaceId: string;
  label: string;
  detail?: string;
  severity?: string;
  progress?: number;
  generation?: number;
}
export interface ExtensionFormState {
  pluginId: string;
  surfaceId: string;
  generation?: number;
  form: WireExtensionForm;
}
export interface ExtensionNotificationEntry {
  id: string;
  pluginId: string;
  title: string;
  body?: string;
  severity?: string;
}
// extensionSurfaceKey is the identity a sidecar re-publishes under to replace
// one of its surfaces.
export function extensionSurfaceKey(surface: Pick<WireExtensionSurface, "pluginId" | "surfaceId">): string {
  return `${surface.pluginId}:${surface.surfaceId}`;
}
// acceptsExtensionGeneration drops a re-ordered surface publication: within
// one runtime, a sidecar's generation is monotonic, so anything older than the
// last accepted generation for the same surface is stale. Events without a
// generation always pass (they carry no ordering claim).
export function acceptsExtensionGeneration(stored: number | undefined, incoming: number | undefined): boolean {
  return incoming === undefined || stored === undefined || incoming >= stored;
}
// Mid-turn steer messages are recorded as info notices carrying this prefix —
// both live (the "steer" event below) and in replayed history (desktop/app.go
// prefixes persisted steers the same way). The prefix is the only durable
// marker, so display code identifies steers by it.
export const STEER_NOTICE_PREFIX = "↪ ";

function isStalePromptError(error: unknown): boolean {
  return /active turn|runtime changed|stale/i.test(errorMessage(error));
}

function handlePromptFailure(dispatchTo: (tabId: string, action: Action) => void, tabId: string, id: string, epoch: number, error: unknown, kind?: "approval" | "ask" | "mcp") {
  // 任务536: "prompt is not pending" / "already resolved" mean the backend
  // dropped the prompt (cancel/timeout/refusal) while a panel was still up.
  // The user-facing outcome is a closed panel — the same expire_prompt route
  // a stale error takes — never a raw English error toast the user would
  // retry against (they did, three times). The message still lands in
  // desktop.log at info so the 469-style trail keeps its evidence.
  if (kind && (isStalePromptError(error) || judgePromptGoneError(errorMessage(error)))) {
    dispatchTo(tabId, { type: "expire_prompt", id, epoch, kind });
  } else if (kind) {
    dispatchTo(tabId, { type: "submit_prompt_failed", id, epoch });
  }
  // Task 272 G5: the "cannot send" incident had zero frontend-side logs —
  // the channel existed (frontendLog.ts) but the send chain never used it.
  // Stale errors are normal tab-switch noise; everything else is real.
  // A prompt-gone error is a real (expected) event, so it keeps a log line —
  // just at info, because the panel close is the intended handling.
  if (isStalePromptError(error)) {
    // tab-switch noise: no log.
  } else if (judgePromptGoneError(errorMessage(error))) {
    reportFrontendLog("ask-panel", "submit raced a closed prompt; panel expired", `tab=${tabId} kind=${kind ?? "turn"} id=${id}: ${errorMessage(error)}`);
  } else {
    reportFrontendLog("send", "prompt resolution failed", `tab=${tabId} kind=${kind ?? "turn"} id=${id}: ${errorMessage(error)}`, "error");
  }
  replayPendingPromptsForActiveTab(tabId);
}

export function isSteerNoticeText(text: string): boolean {
  return text.startsWith(STEER_NOTICE_PREFIX);
}

// 任务723 消费时刻配对（guidance/steer 气泡 ↔ 本次输入物化）的单一判定。
//
// 主键：inboxItemId（气泡与消费事件同属一个 durable inbox 项）——命中即降级
// 该键下全部未降级 notice（现状语义逐字节：hit 不看降级态、map 只动未降级行）。
//
// tl2256 R2 重建面兜底：历史通道的 steer 行（SteerRows）既不带 inboxItemId 也
// 不带 messageId，表面重建（切 tab / 投影器 reset / tl2313 空闲刷新 →
// history_replace/rebase）后收据气泡的配对键消失——injected-but-unconsumed
// steer 转下回合输入时配对脱靶：↪ 气泡全文（含附件缩略图）与实体行同屏双份
// （20261217 包159/2030 复发现场，tl2256 R2）。重建后身份不可恢复（notice 上
// 无任何持久键），兜底只按确定性残迹配对：**最后一个**未降级、且自身不带
// inboxItemId 的 steer 形 notice，正文与本次输入全文相等——
//   ① 尾邻纪律（tl2216 同款）：从尾向头扫，任意更早的同文历史 steer 不配对；
//   ② 带键气泡永不文本偷配：带 inboxItemId 的 notice 属于别的 inbox 项，其
//     归属由主键裁决（580 case 5：同文异项合法）；
//   ③ typed/direct 面不入路径：无 itemId 的消费（composer 从不发 user_input，
//     直提 announce 无键）恒 hit=false，现状不变。
// 与 K9（tl2256 身份闸）的分工：K9 裁 user 行 id 面；notice 通道无 id 可裁，
// 本配对是该通道唯一的消费侧身份残迹判定。启发式定位与退役观察：兜底分支
// 服务「无键重建面」，后端若给 steer 行透传持久键（HistoryMessage.ItemID/
// MessageID）即可按 id 收敛并退役——登记进 surfaceAdmission 头部退役观察
// 清单同源口径，本件不扩 wire。
export function steerConsumePairing(items: readonly Item[], inboxItemId: string | undefined, inputText: string): { hit: boolean; deferIds: ReadonlySet<string> } {
  const deferIds = new Set<string>();
  if (!inboxItemId) return { hit: false, deferIds };
  let primaryPresent = false;
  for (const item of items) {
    if (item.kind === "notice" && item.inboxItemId === inboxItemId && isSteerNoticeText(item.text)) { primaryPresent = true; break; }
  }
  if (primaryPresent) {
    // 现状语义：降级该键下全部未降级 notice（不限 steer 形——原 map 同款）。
    for (const item of items) {
      if (item.kind === "notice" && item.inboxItemId === inboxItemId && !item.steerDeferred) deferIds.add(item.id);
    }
    return { hit: true, deferIds };
  }
  const body = inputText.trim();
  if (!body) return { hit: false, deferIds };
  for (let index = items.length - 1; index >= 0; index -= 1) {
    const item = items[index];
    if (item.kind !== "notice" || !isSteerNoticeText(item.text) || item.steerDeferred) continue;
    if (item.inboxItemId) continue; // 他项气泡：永不文本偷配
    if (item.text.slice(STEER_NOTICE_PREFIX.length).trim() !== body) continue;
    deferIds.add(item.id);
    return { hit: true, deferIds };
  }
  return { hit: false, deferIds };
}
export interface State extends ReadStatusHost {
  items: Item[];
  /** Exact backend-owned turn targeted by Stop/Ask. */
  activeTurnId?: string;
  running: boolean;
  turnActive: boolean;
  pendingPrompt: boolean;
  backgroundJobs: number;
  cancelRequested: boolean;
  cancellable: boolean;
  /** 任务461-P7 三级终止: escalation level (1 normal / 2 force grace / 3 force)
   * and the grace countdown's authoritative end (unix seconds, 0 = none). */
  stopLevel: number;
  stopDeadlineUnix: number;
  /** Host turn phase from turn_phase events (working|checking|verifying|reviewing). */
  turnPhase?: TurnPhaseName;
  /** Latest content-free turn quality summary, shown on demand in the change panel. */
  completionSummary?: WireCompletionSummary;
  approval?: WireApproval;
  ask?: WireAsk;
  mcpInteraction?: WireMCPInteraction;
  usage?: WireUsage;
  context: ContextInfo;
  meta?: Meta;
  balance?: BalanceInfo;
  effort?: EffortInfo;
  jobs: JobView[];
  checkpoints: CheckpointMeta[];
  hydrating: boolean;
  bootHydrated?: boolean; // positive completion, never inferred from initial !hydrating
  hydrateReason?: HydrateReason;
  hydrateError?: string;
  hydrateHistoryLoaded?: boolean;
  hydratePlaceholderItems?: Item[];
  historyStartTurn: number;
  historyTotalTurns: number;
  historyHasOlder: boolean;
  historyOlderLoading: boolean;
  historyOlderError?: string;
  /** True once the transcript proved nothing older is left, so the UI can say
   *  "no more history" instead of showing a failure (task 101 P2). */
  historyOlderExhausted: boolean;
  historyRevision?: number;
  historyDigest?: string;
  /** Number of leading items owned by the persisted transcript projection. */
  historyPrefixCount: number;
  /** Bumped when lazy history content can change already-estimated row sizes. */
  historyLayoutRevision: number;
  historyMutation: HistoryMutation;
  backendActivationPending: boolean;
  messageAction?: MessageActionState;
  currentAssistant?: string;
  /** Next assistant sampling-segment ordinal within activeTurnId. */
  assistantSegmentOrdinal: number;
  pendingSearchSources?: SearchSource[];
  live?: LiveStream;
  pendingUser?: string;
  pendingSubmissionId?: string;
  /** The host acknowledged a submission without a turn ID. Only that submission may be stopped. */
  awaitingTurnSubmissionId?: string;
  deliveryRecoveryActive: boolean;
  discardTurn?: boolean;
  discardSubmissionId?: string;
  turnStartAt: number;
  turnDoneAt: number;
  turnLifecycleObservedAt?: number;
  /** Task 258 相4: turn id finalized by the last locally-observed turn_done —
   * lets the projected running state spot a runtime snapshot that still
   * reports THIS turn as running after its terminal event (fail-turn input
   * lock) instead of rejecting a genuinely newer turn. */
  lastTurnIdAtDone?: string;
  // 任务1015：投递层降级回执——消息在 durable 队列等待下一轮（steer 注入失败
  // 降级）。五态 queued_followup 的事实源；turn_started/turn_done 清除。
  queuedFollowup?: boolean;
  // tl2056r1：回合收尾 stall 翻态标记——看门狗（静默 sweep / 停止 no-op 回执
  // 消费）已把卡死的收尾面强制翻回 idle。挂在那里给 DOM 级证据锚
  // （transcript 根 data-finalize-stall）与「已收尾」语义读取；新回合/
  // 新用户输入清除。
  finalizeStall?: boolean;
  // 任务1015：最后一个 turn 活动事件（TURN_ACTIVITY_KINDS）的到达时间——
  // 长工具链「正在执行 <工具>」+ 心跳的展示数据；由后端事件驱动，非本地推断。
  // 任务1020：epoch 毫秒（Date.now()），与展示层 useTick 的 now 同基准；
  // 禁用 promptEventClock()（页面起点毫秒，只可与自身比较）。
  lastTurnEventAt?: number;
  // 任务 1021: the compression session's bookkeeping, driven entirely by the
  // backend pass counter (event.Compaction.Pass) — the frontend never
  // infers completion. compactionSessionOpen marks a live session whose
  // latest ok pass resolved BEFORE its final pass; compactionSessionPass is
  // the last pass number seen for that session.
  compactionSessionOpen: boolean;
  compactionSessionPass: number;
  /** Last runtime snapshot sequence accepted for this tab/epoch. */
  runtimeStatusEpoch?: string; runtimeStatusSeq?: number; runtimeStatusSnapshotAt?: number;
  // Completion tokens accumulated across executor usage events within the
  // current turn. ReasoningTokens is a subset of CompletionTokens.
  turnOutputTokens: number;
  turnOutputChars: number;
  // Unrounded dual-density token estimate accumulated across the current turn
  // (tl1913: ASCII 0.3 / CJK 0.6) so multi-request turns without usage preserve
  // fractional accuracy across chunks and round once on display/settlement.
  turnOutputEst: number;
  // Live text/reasoning characters already covered by the accumulated usage.
  // This lets the composer estimate only the in-flight provider request.
  turnOutputCharsAtUsage: number;
  // Dual-density unrounded token estimate of live text/reasoning at last usage.
  turnOutputEstAtUsage: number;
  // True when any output-token count in the current turn is estimated.
  turnOutputEstimated: boolean;
  // Active provider-output intervals for the current turn. Tool execution and
  // gaps between provider requests are intentionally excluded from TPS.
  turnModelActiveAt?: number;
  turnModelActiveMs: number;
  // Time spent waiting on the user (approval/ask) within the current turn.
  // Closed intervals accumulate here; an open interval uses promptWaitStartedAt
  // so background tabs keep counting while not rendered by Composer.
  turnWaitAccumMs: number;
  // Last completed turn's values — preserved across turn boundaries so the
  // status bar can display the most recent completed turn's TPS and token
  // counts until the current turn finishes and overwrites them.
  lastTurnOutputTokens: number;
  lastTurnStartAt: number;
  lastTurnDoneAt: number;
  lastTurnWaitAccumMs: number;
  lastTurnModelMs: number;
  lastTurnOutputEstimated: boolean;
  // Per-request rate (null when unmeasurable) and pending interval are tab-local.
  lastRequestTps?: number | null;
  pendingRequestModelMs?: number;
  promptWaitStartedAt?: number;
  // promptEventClock() at the CURRENT prompt's first arrival; not advanced by
  // a same-id replay. Orders the prompt against reconciliation snapshots so a
  // snapshot cannot clear a prompt it never knew about (#6429, #6432).
  promptArrivedAt?: number;
  // Id of the prompt promptArrivedAt is anchored to. A replay re-emitting the
  // same id keeps the original arrival time; only a genuinely new prompt id
  // (backend ids are monotonic within a controller) re-anchors it.
  promptArrivedId?: string;
  // Id of the most recently user-resolved approval/ask (explicit answer,
  // cancel-through-mode-switch, etc). A replay carrying this same id is a
  // stale re-delivery of an already-answered prompt, not a new one — arming
  // it would resurrect a zombie no downstream snapshot may ever get a chance
  // to reject (#6432 round 2: idle-applied-before-replay, and
  // running=true/pendingPrompt=false snapshots that never clear approval/ask).
  resolvedPromptId?: string;
  // Monotonic per-tab prompt-id namespace generation. Approval/ask ids restart
  // from "1" whenever the backend controller is rebuilt, so any id captured
  // before the bump (an in-flight prompt answer or mode-switch RPC) must not
  // touch bookkeeping written after it. Late callbacks from the old controller
  // otherwise act on a different prompt that reused the same numeric id.
  promptEpoch: number;
  turnTokens: number;
  turnTotalTokens: number;
  // 任务 1137: prompt-side tokens accumulated across this turn's usage events
  // (same event chain as turnTokens; prompt derivation mirrors usageTotalTokens).
  // Snapshot onto the turn's last assistant item at turn_done, then reset.
  turnInputTokens: number;
  turnCost: number;
  turnCostByCurrency: Record<string, number>;
  turnRateBand?: AggregatedRateBand;
  // Cumulative argument characters of the tool call currently streaming its
  // args (partial dispatch progress). Folded into the composer pill as an
  // estimated-token tail; cleared when the round's usage arrives (which then
  // includes those tokens for real) and on turn start.
  turnArgChars: number;
  sessionTokens: number;
  sessionCost: number;
  sessionCurrency: string;
  retry?: { attempt: number; max: number; observedAt: number; recovery?: WireEvent["recovery"] };
  // 任务1055-A1: the in-flight "connecting (attempt N)" label. Set the moment
  // an HTTP attempt starts (NOT after a failure — that is what retry covers);
  // attempt 0 is the phase-end clear frame (headers arrived or the start
  // failed). The run strip prefers it over retry: it is the newer, still-true
  // signal; the retry face returns during backoff and after the final failure.
  connecting?: { attempt: number; max: number; observedAt: number };
  seq: number;
  sessionGen: number;
  // Per-session counter bumped after hydration ancillary data (context, effort,
  // jobs) arrives. ContextPanel reads this (merged into refreshKey) so the
  // right-side panel re-fetches after a session rebind instead of showing stale
  // RequestCount / ElapsedMs / SessionCost from before the swap.
  contextPanelSeq: number;
  // Monotonic count of usage events from ANY source (executor, subagent,
  // title…). Drives right-panel snapshot refreshes so sub-agent activity keeps
  // the session metrics live; state.usage stays executor-gated for the gauge.
  usageSeq: number;
  // Bounded set of context_maintenance operationIds already shown as notices
  // so reconnect/replay does not insert duplicate timeline cards.
  seenMaintenanceOps: string[];
  // 任务657: highest turn-event seq already folded into this state. The
  // backend ledger allocates strictly increasing per-epoch seqs, but a
  // re-delivery still reaches the reducer: the checkpoint-reset repair
  // rewinds the projector cursor and re-projects envelopes that were applied
  // before the rewind, and non-projector sources (remote event pump, seq-less
  // fallbacks) feed the same reducer directly. A seq <= this watermark is a
  // replay of an already-applied event and must stay a no-op, or it
  // re-enqueues ghost segments (task 645's duplicate-render shape). Reset to
  // 0 whenever the seq namespace restarts: `reset` (new session) and
  // `controller_rebuilt` (new runtime epoch). It deliberately SURVIVES
  // `history_rebase` — a rebase retains the live tail that earlier seqs
  // produced, so re-applying them after a rebase is duplication, not
  // reconstruction.
  appliedEventSeq: number;
  // Extension UI surfaces (stage 8b2). See the ExtensionStatusEntry block
  // above for the keying/lifecycle rules.
  extensionStatuses: Record<string, ExtensionStatusEntry>;
  extensionForm?: ExtensionFormState;
  extensionNotifications: ExtensionNotificationEntry[];
  // Last accepted generation per extension surface key; guards against
  // re-ordered publications (acceptsExtensionGeneration).
  extensionGenerations: Record<string, number>;
  // Speculative sampling-attempt journal for Codex-style stream replay.
  // Host-local only; never hydrated from history.
  streamAttemptJournal?: StreamAttemptJournal;
  // Most recent discarded sampling attempt's failure reason within this turn
  // (idle_timeout | premature_eof | connection_reset). Host-local; used to
  // explain an interrupted turn whose stream had already been failing (#9560).
  lastStreamInterrupt?: { reason: string; attempt: number; at: number };
  // True after the agent emitted the safe terminal stream-failure notice. The
  // following turn_done carries the same failure in err; suppress that duplicate
  // while keeping the agent notice available to non-Desktop event consumers.
  streamInterruptNoticeShown?: boolean;
  // tl1928 live3: in-memory map of real-time SubagentProgress indexed by
  // dispatch callId and `ref:<subagentRef>`, updated by the single wire
  // ToolProgress reducer path so ListSubagentsByParent, registry rows, and the
  // composer capsule all read the same live deltas & TPS without a second
  // streaming pipeline.
  subagentLiveProgress?: Record<string, SubagentProgress>;
}

type NavigationSourceSnapshot = {
  tabId?: string;
  state?: State;
  tab?: TabMeta;
  tabPromise?: Promise<TabMeta | undefined>;
};
// Stop escalation belongs to one turn. The final cancel probe can finish
// before turn_done, leaving no subsequent ListTabs read to reset its tier.
const clearedTurnStop = { awaitingTurnSubmissionId: undefined, cancelRequested: false, stopLevel: 0, stopDeadlineUnix: 0 } as const;

export const initialState: State = {
  items: [],
  running: false,
  turnActive: false,
  pendingPrompt: false,
  backgroundJobs: 0,
  ...clearedTurnStop,
  cancellable: false,
  queuedFollowup: false,
  activeTurnId: undefined,
  assistantSegmentOrdinal: 0,
  context: { used: 0, window: 0, sessionTokens: 0 },
  jobs: [],
  checkpoints: [],
  hydrating: false,
  historyStartTurn: 0,
  historyTotalTurns: 0,
  historyHasOlder: false,
  historyOlderLoading: false,
  historyOlderExhausted: false,
  historyLayoutRevision: 0,
  historyPrefixCount: 0,
  historyMutation: { seq: 0, kind: "replace" },
  backendActivationPending: false,
  deliveryRecoveryActive: false,
  compactionSessionOpen: false,
  compactionSessionPass: 0,
  promptEpoch: 0,
  turnStartAt: 0,
  turnDoneAt: 0,
  turnOutputTokens: 0,
  turnOutputChars: 0,
  turnOutputEst: 0,
  turnOutputCharsAtUsage: 0,
  turnOutputEstAtUsage: 0,
  turnOutputEstimated: false,
  turnModelActiveMs: 0,
  turnWaitAccumMs: 0,
  lastTurnOutputTokens: 0,
  lastTurnStartAt: 0,
  lastTurnDoneAt: 0,
  lastTurnWaitAccumMs: 0,
  lastTurnModelMs: 0,
  lastTurnOutputEstimated: false,
  turnTokens: 0,
  turnTotalTokens: 0,
  turnInputTokens: 0,
  turnCost: 0,
  turnCostByCurrency: {},
  turnRateBand: undefined,
  turnArgChars: 0,
  sessionTokens: 0,
  sessionCost: 0,
  sessionCurrency: "¥",
  seq: 0,
  sessionGen: 0,
  contextPanelSeq: 0,
  usageSeq: 0,
  seenMaintenanceOps: [],
  appliedEventSeq: 0,
  extensionStatuses: {},
  extensionNotifications: [],
  extensionGenerations: {},
};
function usageTotalTokens(usage?: WireUsage): number {
  if (!usage) return 0;
  if (usage.totalTokens > 0) return usage.totalTokens;
  const promptTokens = usage.promptTokens || usage.cacheHitTokens + usage.cacheMissTokens;
  return Math.max(0, promptTokens + usage.completionTokens);
}
// Clock used to order live prompt events against runtime snapshot fetches.
// Monotonic (immune to wall-clock jumps) with sub-millisecond resolution, so
// an event and a snapshot initiated in the same millisecond still order
// correctly. Only ever compared against itself.
export function promptEventClock(): number {
  return typeof performance !== "undefined" ? performance.now() : Date.now();
}
// True when a runtime snapshot was fetched before the tab's live approval/ask
// event arrived. Such a snapshot reports the tab idle only because it predates
// the prompt (pre-attach ListTabs, activation-time metas); applying it would
// clear the only UI able to answer the prompt — and, since it also carries
// pendingPrompt=false, skip the compensating replay (#6429, #5561, #5481).
// Ties count as stale: keeping a prompt one extra round is recoverable, while
// clearing a live prompt is the bug this guards against.
export function runtimeSnapshotPredatesPrompt(
  state: { approval?: unknown; ask?: unknown; promptArrivedAt?: number } | undefined,
  snapshotAt: number | undefined,
): boolean {
  if (!state || (!state.approval && !state.ask)) return false;
  if (snapshotAt === undefined || state.promptArrivedAt === undefined) return false;
  return snapshotAt <= state.promptArrivedAt;
}
function runtimeSnapshotPredatesRetry(
  state: Pick<State, "retry" | "connecting"> | undefined,
  snapshotAt: number | undefined,
): boolean {
  // 任务1055: a connecting label is activity evidence too — an idle snapshot
  // that started before it is stale and must not clear the in-flight face.
  if (snapshotAt === undefined) return false;
  if (state?.retry?.observedAt !== undefined && snapshotAt <= state.retry.observedAt) return true;
  return state?.connecting?.observedAt !== undefined && snapshotAt <= state.connecting.observedAt;
}
function updatesContextGauge(usage?: WireUsage): boolean {
  const source = usage?.source?.trim();
  return !source || source === "executor";
}
export function metaFromTab(tab: TabMeta, existing?: Meta): Meta {
  const cwd = tab.cwd || tab.workspaceRoot || existing?.cwd || "";
  const toolApprovalMode = normalizeToolApprovalMode(
    tab.toolApprovalMode,
    normalizeMode(tab.mode),
    modeHasAutoApproveTools(tab.mode),
    (tab.toolApprovalMode ?? "").trim() === "" ? existing?.toolApprovalMode : undefined,
  );
  const autoApproveTools = toolApprovalMode === "yolo";
  return {
    label: tab.label || existing?.label || "",
    ready: tab.ready,
    runtime: tab.runtime,
    startupErr: tab.startupErr,
    eventChannel: existing?.eventChannel ?? "agent:event",
    cwd,
    workspaceRoot: tab.workspaceRoot || existing?.workspaceRoot || cwd,
    workspaceName: tab.workspaceName || existing?.workspaceName,
    workspacePath: tab.workspacePath || tab.workspaceRoot || existing?.workspacePath,
    sessionPath: tab.sessionPath !== undefined ? tab.sessionPath : existing?.sessionPath,
    sessionRevision: tab.sessionRevision !== undefined ? tab.sessionRevision : existing?.sessionRevision,
    sessionDigest: tab.sessionDigest !== undefined ? tab.sessionDigest : existing?.sessionDigest,
    sessionGeneration: tab.sessionGeneration ?? (tab.sessionPath === undefined ? existing?.sessionGeneration : undefined),
    // tl2024: checkpoint drift verdict rides the tab meta push; pass-through
    // keeps the reference stable between pushes that don't change it.
    sessionCheckpointDrift: tab.sessionCheckpointDrift !== undefined ? tab.sessionCheckpointDrift : existing?.sessionCheckpointDrift,
    gitBranch: tab.gitBranch || existing?.gitBranch,
    imageInputEnabled: existing?.imageInputEnabled,
    visionFallbackEnabled: existing?.visionFallbackEnabled,
    autoApproveTools,
    bypass: autoApproveTools,
    collaborationMode: tab.collaborationMode ?? existing?.collaborationMode ?? "normal",
    toolApprovalMode,
    tokenMode: tab.tokenMode ?? existing?.tokenMode ?? "full",
    agentPreset: tab.agentPreset ?? existing?.agentPreset,
    qualityFloor: tab.qualityFloor ?? existing?.qualityFloor,
    floorInferred: tab.floorInferred ?? existing?.floorInferred,
    goal: tab.goal ?? existing?.goal,
    goalStatus: tab.goalStatus ?? existing?.goalStatus,
    canonicalTodos: existing?.canonicalTodos, dismissedTodoBatches: (tab.sessionPath !== undefined ? tab.sessionPath : existing?.sessionPath) === existing?.sessionPath ? existing?.dismissedTodoBatches : undefined,
  };
}
function countsTowardCurrentTurn(state: State): boolean {
  return state.turnActive || state.running;
}
export function sameMeta(a?: Meta, b?: Meta): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.label === b.label &&
    a.ready === b.ready &&
    a.runtime?.phase === b.runtime?.phase &&
    a.runtime?.epoch === b.runtime?.epoch &&
    a.runtime?.issue?.code === b.runtime?.issue?.code &&
    a.runtime?.issue?.message === b.runtime?.issue?.message &&
    a.runtime?.issue?.retryable === b.runtime?.issue?.retryable &&
    a.runtime?.issue?.holderPid === b.runtime?.issue?.holderPid &&
    a.runtime?.issue?.holderHost === b.runtime?.issue?.holderHost &&
    a.runtime?.issue?.acquiredAt === b.runtime?.issue?.acquiredAt &&
    a.startupErr === b.startupErr &&
    a.eventChannel === b.eventChannel &&
    a.cwd === b.cwd &&
    a.workspaceRoot === b.workspaceRoot &&
    a.workspaceName === b.workspaceName &&
    a.workspacePath === b.workspacePath &&
    a.sessionPath === b.sessionPath &&
    a.sessionRevision === b.sessionRevision &&
    a.sessionDigest === b.sessionDigest &&
    a.sessionGeneration === b.sessionGeneration &&
    // tl2024: compare by value — each meta push re-marshals a fresh object,
    // reference equality would re-render on every push while the verdict
    // stays the same.
    a.sessionCheckpointDrift?.replayMessages === b.sessionCheckpointDrift?.replayMessages &&
    a.sessionCheckpointDrift?.checkpointMessages === b.sessionCheckpointDrift?.checkpointMessages &&
    a.sessionCheckpointDrift?.checkpointMtimeUnix === b.sessionCheckpointDrift?.checkpointMtimeUnix &&
    a.sessionCheckpointDrift?.eventsMtimeUnix === b.sessionCheckpointDrift?.eventsMtimeUnix &&
    a.gitBranch === b.gitBranch &&
    a.imageInputEnabled === b.imageInputEnabled &&
    a.visionFallbackEnabled === b.visionFallbackEnabled &&
    a.autoApproveTools === b.autoApproveTools &&
    a.bypass === b.bypass &&
    a.collaborationMode === b.collaborationMode &&
    a.toolApprovalMode === b.toolApprovalMode &&

    a.tokenMode === b.tokenMode &&
    a.agentPreset === b.agentPreset &&
    a.qualityFloor === b.qualityFloor &&
    a.floorInferred === b.floorInferred &&
    a.goal === b.goal &&
    a.goalStatus === b.goalStatus &&
    sameTodoList(a.canonicalTodos, b.canonicalTodos) && sameStringList(a.dismissedTodoBatches, b.dismissedTodoBatches)
  );
}

export function runtimeReadyForSubmit(meta?: Meta): boolean {
  if (!meta || meta.ready !== true || meta.startupErr) return false;
  return !meta.runtime || meta.runtime.phase === "ready";
}

export { normalizeTurnSubmit } from "./inboxSubmit";

const frontendSubmissionEpoch = typeof globalThis.crypto?.randomUUID === "function"
  ? globalThis.crypto.randomUUID()
  : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
export function createTurnSubmissionId(tabId: string, sessionGen: number, seq: number, runtimeEpoch?: string): string {
  return JSON.stringify([frontendSubmissionEpoch, tabId, sessionGen, runtimeEpoch ?? "", seq]);
}

export function acceptsRuntimeEventEpoch(acceptedEpoch: string | undefined, eventEpoch: string | undefined): boolean {
  return !eventEpoch || !acceptedEpoch || acceptedEpoch === eventEpoch;
}

export function composerProfileApplicationKey(
  runtimeEpoch: string | undefined,
  collaborationMode: CollaborationMode,
  toolApprovalMode: ToolApprovalMode,
  goal: string,
): string {
  return JSON.stringify([runtimeEpoch ?? "", collaborationMode, toolApprovalMode, goal]);
}

function metaWithoutCanonicalTodos(meta?: Meta): Meta | undefined {
  if (!meta || (meta.canonicalTodos === undefined && meta.dismissedTodoBatches === undefined)) return meta;
  return { ...meta, canonicalTodos: undefined, dismissedTodoBatches: undefined };
}

// tl2567: the chain spans the backend's whole auto-finalization window (30s
// deadline; probes at 10s/20s/31s) so a wedged stop heals from real truth; a
// settled stop converges at the first probe as before.
const CANCEL_RECONCILE_DELAYS_MS = [0, 100, 300, 1_000, 10_000, 20_000, 31_000] as const;
// After a stale runtime snapshot is rejected (its fetch predates the live
// prompt), refetch authoritative backend state once. Short enough to be barely
// perceptible, long enough to let any other in-flight replay events land first
// so the refetch reflects settled backend truth (#6432).
const STALE_PROMPT_RECONCILE_MS = 150;
// 任务469: debounce window for the fence-drop reconcile. Long enough to
// collapse a burst of fenced prompt events into one reconcile, short enough
// that the recovered panel beats the user's attention span.
const PROMPT_FENCE_RECONCILE_MS = 300;
const STARTUP_READY_META_RECONCILE_MS = 250;
const STARTUP_READY_META_RECONCILE_ATTEMPTS = 60;
// 任务 619 ①: startup tab-skeleton poll. The mount probe races
// restoreOrBuildTabs; losing it used to mean no retry until the first
// agent:ready (a full controller build). 120ms×250 = 30s ceiling: far beyond
// any measured migration tail, while each tick is one cheap ListTabs call.
const STARTUP_TAB_POLL_INTERVAL_MS = 120;
const STARTUP_TAB_POLL_MAX_ATTEMPTS = 250;
// tl2238: the "tabs:restored" re-align waits for in-flight user activations
// (a click whose SetActiveTab has not reached the backend yet) before
// force-aligning. The cap only matters when such an IPC never returns; a
// normal round trip is tens of milliseconds, so a capped wait means the
// activation hung, and aligning to the backend's real state is then the
// right recovery.
const TABS_RESTORED_INFLIGHT_CAP_MS = 5000;

function historyFingerprintMatchesMeta(history: { revision: number; revisionKnown?: boolean; digest?: string }, meta: Meta): boolean {
  // 任务580: canonical comparator moved to hydrateHistoryApply.fingerprintMatchesMeta
  // (unit-tested there); this wrapper keeps the projection call sites' shape.
  return fingerprintMatchesMeta(history, meta);
}
/** Mirrors Go backend's ReadOnly() hints. */
export function isReadOnlyTool(name: string): boolean {
  switch (name) {
    case "read_file":
    case "view_image":
    case "ls":
    case "grep":
    case "glob":
    case "web_fetch":
    case "web_search":
    case "code_index":
    case "bash_output":
    case "waitJob":
    case "todo_write":
    case "read_skill":
      return true;
    default:
      return false;
  }
}

export { isBatchedReadOnlyTool } from "./searchTranscript";

// tl1802: historyRevisionIsOlder 判定内迁 surfaceAdmission（K4 revisionBand
// 单一入口）；本文件的预检日志调用点（loadSessionDataForTab）改读闸的导出。

/**
 * tl1342②: how a submitted turn actually settled, resolved when the backend
 * admission receipt (or the refusal) arrives. `sendToTab` used to be
 * fire-and-forget — the only failure face was the reducer's send_failed
 * notice — which made every manual resend press unverifiable: the caller
 * could not tell "delivered" from "refused again" and could not give the
 * user a toast either way (20261101 现场: 按重发无任何反馈).
 */
export interface SendTurnOutcome {
  /** The backend admission receipt arrived — the input became a turn. */
  confirmed: boolean;
  /** The refusal degraded into the durable guidance queue (bubble stays delivered). */
  degraded: boolean;
  /** The refusal reason text when neither confirmed nor degraded. */
  error?: string;
}

type Action =
  | { type: "event"; e: WireEvent; remote?: boolean }
  | { type: "stream_batch"; segments: StreamSegment[] }
  | { type: "user"; text: string; submitText?: string; seq: number; submissionId: string; deliveryRecovery?: boolean; /** tl2413（批 B）R6：发送现场组装摘要，随行挂载（见 Item user refSummary）。 */ refSummary?: string }
  | { type: "unsend" }
  | { type: "send_confirmed"; submissionId: string }
  // tl1342②: a failed submission was resent and the resend's admission
  // receipt arrived — drop the dead optimistic bubble. `turn` numbers user
  // items exactly as handleEditPrompt/transcriptRows do (0-based user count);
  // removal only fires when that item is still the failed bubble, so a
  // rehydrate that already cleaned it is a no-op.
  | { type: "resent_failed_turn"; turn: number }
  | { type: "management_confirmed"; submissionId: string }
  | { type: "turn_admitted"; turnId: string; submissionId: string; /** tl2256 R4 B1: the admission-time minted transcript id — the optimistic row adopts it (update-in-place, never append). */ messageId?: string }
  // tl1446-4: `error` is the localized human line; `detail` carries the raw
  // backend error for the M1 folded form (same shape as the retryExhausted
  // branch — human text first, technical raw in the expandable detail).
  | { type: "turn_submit_rejected"; submissionId: string; error: string; detail?: string }
  | { type: "send_failed"; submissionId: string; error: string; detail?: string }
  // 任务461-P6: a "turn already running" rejection degrades into the durable
  // guidance queue — the bubble stays delivered, the notice names the
  // destination, and the turn face keeps the authoritative running facts.
  // 任务1015: queued=true 时该回执是五态 queued_followup 的事实源（steer 注入
  // 失败降级 durable 队列）；steer_accepted（本轮注入成功）不算排队。
  | { type: "submit_degraded"; submissionId: string; text: string; inboxItemId?: string; turnId?: string; queued?: boolean }
  | { type: "turn_interrupted" }
  // tl2056r1：回合收尾 stall 强制翻态。sweep=看门狗主动发现（静默≥45s）；
  // stop_receipt=停止按钮命中「后端已无活回合」（tl1304 ③ no-op receipt 的
  // 前端消费面）时的即时收敛。两条路径共用同一 reducer 面。
  | { type: "turn_finalize_stall"; reason?: "sweep" | "stop_receipt" }
  | { type: "backend_status"; running: boolean; turnStartedAt?: number; pendingPrompt?: boolean; backgroundJobs?: number; cancelRequested?: boolean; cancellable?: boolean; turnId?: string; turnSubmissionId?: string; turnStatus?: string; snapshotAt?: number; runtimeEpoch?: string; turnEventSeq?: number; stopLevel?: number; stopDeadlineUnix?: number }
  | { type: "cancel_requested" }
  | { type: "meta"; meta: Meta }
  | { type: "optimistic_meta"; meta: Meta }
  | { type: "context"; context: ContextInfo }
  | { type: "balance"; balance: BalanceInfo }
  | { type: "effort"; effort: EffortInfo }
  | { type: "jobs"; jobs: JobView[] }
  | { type: "checkpoints"; checkpoints: CheckpointMeta[] }
  | { type: "hydrate_start"; reason: HydrateReason; placeholderItems?: Item[] }
  | { type: "hydrate_done"; completed?: boolean }
  | { type: "hydrate_error"; reason: HydrateReason; error: string }
  | { type: "backend_activation_start"; backendPendingPrompt?: boolean }
  | { type: "backend_activation_done" }
  | { type: "message_action_start"; action: MessageActionState }
  | { type: "message_action_done" }
  | { type: "history"; messages: HistoryMessage[]; remote?: boolean }
  | { type: "history_page"; page: HistoryPage; mode: "replace" | "prepend" }
  // TranscriptStore-driven history actions (windowed HistorySliceForTab flow).
  // Items carry stable entryId-derived ids; prepend also lists existing item
  // ids superseded by cross-page tool call/result merges.
  | { type: "history_replace"; items: Item[]; startTurn: number; totalTurns: number; hasOlder: boolean; revision?: number; digest?: string;
      /** tl2645: same-transcript stale-cursor reload — the reloaded page cannot carry the unconfirmed submission, so the pending optimistic row survives the replace. */
      retainPendingSubmission?: boolean }
  | { type: "history_rebase"; items: Item[]; startTurn: number; totalTurns: number; hasOlder: boolean; revision?: number; digest?: string }
  | { type: "history_prepend"; items: Item[]; removeIds: string[]; startTurn: number; totalTurns: number; hasOlder: boolean; revision?: number; digest?: string }
  | { type: "history_items_patch"; patches: Record<string, Item> }
  | { type: "history_older_start" }
  | { type: "history_older_error"; error?: string }
  | { type: "history_older_exhausted" }
  | { type: "local_notice"; level: "info" | "warn"; text: string; preserveRuntime?: boolean }
  // tl1427：草稿优化（增强）调用轨迹——只进轨迹台账，不进聊天行投影、不经
  // 后端事件（不进持久化 transcript）。文案不含草稿正文与改写结果。
  | { type: "draft_rewrite_trace"; id: string; outcome: "done" | "cancelled" | "failed"; elapsedMs: number; createdAt: number }
  // Task 258: a queued steer/follow-up renders its transcript bubble at
  // receipt time (the durable hand-off already happened); inboxItemId dedupes
  // against the agent's consume-time steer event. createdAt（任务998）来自
  // inbox 快照的 CreatedAt，缺省时退化为渲染时刻。
  | { type: "guidance_bubble"; text: string; inboxItemId?: string; createdAt?: number }
  | { type: "clearApproval" }
  | { type: "clearAsk" }
  | { type: "expire_prompt"; id: string; epoch: number; kind: "approval" | "ask" | "mcp" }
  | { type: "clearExtensionForm" }
  | { type: "extension_notifications_drained" }
  | { type: "approval_drained"; ids: string[]; epoch: number }
  | { type: "ask_submit_succeeded"; id: string; epoch: number }
  | { type: "submit_prompt_failed"; id: string; epoch: number }
  | { type: "controller_rebuilt" }
  | { type: "reset"; tools?: ToolItem[] }
  | { type: "context_panel_refresh" };

function backendStatusFromRuntimeMeta(meta: RuntimeMetaSnapshot): Extract<Action, { type: "backend_status" }> {
  const foregroundRunning = foregroundRunningFromRuntimeMeta(meta);
  return {
    type: "backend_status",
    running: foregroundRunning,
    turnStartedAt: meta.turnStartedAt,
    pendingPrompt: Boolean(meta.pendingPrompt),
    backgroundJobs: meta.backgroundJobs ?? 0,
    cancelRequested: Boolean(meta.cancelRequested),
    cancellable: foregroundRunning,
    turnId: meta.turnId,
    turnSubmissionId: meta.turnSubmissionId,
    turnStatus: meta.turnStatus,
    runtimeEpoch: meta.runtime?.epoch, turnEventSeq: meta.turnEventSeq,
    stopLevel: meta.stopLevel ?? 0,
    stopDeadlineUnix: meta.stopDeadlineUnix ?? 0,
  };
}

// ---- reducer helpers (unchanged logic) ----

// 645b: tab 状态 LRU 的驱逐选择（纯函数，单测钉死）。在位驻留策略开启时，
// releaseTranscriptState 的 Task-192 守卫会整包保留带 live/active pin 的
// tab（后台正在跑轮的 tab）——LRU 若只删它的 React state，同一条守卫会让
// 订阅+投影器+store 继续活着，dispatchTo 的 getOrCreateState 再给轮内
// live delta 静默重建一个无历史的空壳 state。这里把守卫同款谓词前置：
// 会被保留的 tab 直接不进驱逐名单（对齐 transcript store 自身的 running
// pin 不驱逐原则）。窗口语义不变：最新 limit-1 个非活跃 tab + 活跃 tab
// 存活，窗口外的非 pin tab 按最久未活跃先驱逐。
export function selectTabStateLruEvictions(
  ids: string[],
  lastActiveAt: (tabId: string) => number | undefined,
  limit: number,
  isRetained: (tabId: string) => boolean,
): { id: string; lastActive: number }[] {
  if (limit <= 0) return [];
  return ids
    .map((id) => ({ id, lastActive: lastActiveAt(id) ?? 0 }))
    .sort((a, b) => b.lastActive - a.lastActive)
    .slice(limit - 1)
    .filter((entry) => !isRetained(entry.id));
}

// tl2430：页面到达五通道的发送面过户判定在 ./refSendFace（repolint file-size
// 基线纪律：本文件已超限，净增行数即红；helper 独立成模块后本文件净减行）。

export function historyMessagesToItems(messages: HistoryMessage[], idPrefix: string, startSeq = 0, remote = false): { items: Item[]; seq: number } {
  const resultByID = new Map<string, HistoryMessage>();
  for (const m of messages) {
    if (m.role === "tool" && m.toolCallId && !resultByID.has(m.toolCallId)) {
      resultByID.set(m.toolCallId, m);
    }
  }
  const positionalResults = positionalToolResults(messages);
  const consumedPositionalToolIndexes = new Set(Array.from(positionalResults.values(), (result) => result.index));

  let items: Item[] = [];
  let seq = startSeq;
  const consumedToolIDs = new Set<string>();
	const uniqueItemID = createUniqueItemIDAllocator();
  for (let messageIndex = 0; messageIndex < messages.length; messageIndex += 1) {
    const m = messages[messageIndex];
    if (m.role === "system") continue;
    if (m.role === "phase") {
      if (m.content.trim() !== "") {
        items.push({ kind: "phase", id: `${idPrefix}${seq}`, text: m.content });
        seq++;
      }
      continue;
    }
    if (m.role === "notice") {
      if (m.code === "read_completion") {
        const next = appendNoticeItem(items, seq, `${idPrefix}${seq}`, "info", m.content, m.detail, m.code);
        items = next.items;
        seq = next.seq;
        continue;
      }
      if (m.code === "incomplete_read") {
        items = upsertReadPause(items, m.readPause, `${idPrefix}${seq++}`);
        continue;
      }
      if (m.completionReceipt || m.completionSummary) {
        const result = historicalResultNotice(m, `${idPrefix}${seq}`);
        if (result) { items.push(result); seq++; }
        continue;
      }
      if (m.code === "protocol_recovery" && m.pending && m.protocolRecovery?.id) {
        items.push({kind:"notice",id:`${idPrefix}${seq++}`,level:"info",code:m.code,text:t("notice.protocolRecoveryBody"),action:"recover_context",recoveryId:m.protocolRecovery.id});
        continue;
      }
      if (m.code === "final_readiness" && m.pending) {
        items.push({
          kind: "notice",
          id: `${idPrefix}${seq}`,
          level: "info",
          variant: "delivery",
          title: t("notice.deliveryIncompleteTitle"),
          text: t("notice.deliveryIncompleteBody"),
          detail: deliveryReadinessDetail(m.readiness),
          action: "continue_delivery",
          missing: readinessMissingIds(m.readiness),
        });
        seq++;
        continue;
      }
      if (m.askRecord) {
        // tl2498: the ask question and final answer each rebuild their own
        // row (各自成行); askId pairs them into the rebuilt ask card.
        items.push({
          kind: "notice",
          id: `${idPrefix}${seq}`,
          level: "info",
          text: m.content,
          code: m.code,
          askRecord: m.askRecord,
          createdAt: m.createdAt,
        });
        seq++;
        continue;
      }
      if (m.content.trim() !== "" || m.decisionReceipt) {
        // tl2256 R4 (B2)：steer 水合行（SteerRows）透传源消息 id——通知转换
        // 保留身份，重放/合并点按 id 收敛；其余 notice 种缺字段走原路径。
        const next = appendNoticeItem(items, seq, `${idPrefix}${seq}`, m.level === "warn" ? "warn" : "info", m.content, m.detail, m.code, m.decisionReceipt, m.createdAt, m.suggestion, m.messageId);
        items = next.items;
        seq = next.seq;
        // tl2443: heal 互斥水合面——绿到达撤回未遂红，与 live 通路同一函数，
        // 重载后视图一致（落盘事件流不动，append-only）。
        items = retractStaleWriteAuthorityForRecovery(items, m.code);
      }
      continue;
    }
    if (m.role === "compaction") {
      // tl1648: an archived failed Done rebuilds as the failed card (with the
      // fold/last-success facts), not as an empty-summary pseudo success.
      if (m.failed) {
        items.push({
          kind: "compaction",
          id: `${idPrefix}${seq}`,
          pending: false,
          failed: true,
          attempt: m.attempt ?? 0,
          reason: m.reason ?? "",
          trigger: m.trigger ?? "",
          messages: 0,
          summary: "",
          archive: "",
          foldInstalled: m.foldInstalled,
          lastSuccessAt: m.lastSuccessAt,
          // tl2146: 水合墙钟锚透传（可选字段，缺省 undefined=旧载荷降级不显示）。
          createdAt: m.createdAt,
        });
        seq++;
        continue;
      }
      items.push({
        kind: "compaction",
        id: `${idPrefix}${seq}`,
        pending: Boolean(m.pending),
        trigger: m.trigger ?? "",
        messages: m.messages ?? 0,
        summary: m.summary ?? "",
        archive: m.archive ?? "",
        // tl2146: 水合墙钟锚透传（同上，只加不改——wire 字段本就存在）。
        createdAt: m.createdAt,
      });
      seq++;
      continue;
    }
    if (m.role === "user") {
      if (m.content.trim() === "") continue;
      // tl2256: durable message identity passthrough — hydrated rows carry the
      // same id the live announce / ledger replay did, so page arrival and the
      // user_input materialization join by identity instead of text twins.
      items.push({ kind: "user", id: `${idPrefix}${seq}`, text: m.content, submitText: m.submitText, createdAt: m.createdAt, checkpointTurn: m.checkpointTurn, messageId: m.messageId });
      seq++;
      continue;
    }
    if (m.role === "assistant") {
      const memoryCitations = asArray<MemoryCitation>(m.memoryCitations);
      const built = historySearchAndAnswer(`${idPrefix}${seq}`, {
        content: m.content,
        reasoning: m.reasoning,
        workDurationMs: m.workDurationMs,
        createdAt: m.createdAt,
        // tl2256 R3: durable message identity passthrough (same semantics as the
        // user row above — hydrate half of the three-channel identity; absent on
        // legacy no-id rows, 两形态读取).
        messageId: m.messageId,
        memoryCitations: memoryCitations.length > 0 ? memoryCitations : undefined,
        serverSearch: m.serverSearch,
      });
      for (const item of built) {
        if (item.kind === "assistant") item.id = `${idPrefix}${seq}`;
        items.push(item);
        seq++;
      }
      const toolCalls = m.toolCalls ?? [];
      for (let callIndex = 0; callIndex < toolCalls.length; callIndex += 1) {
        const tc = toolCalls[callIndex];
        const positionalResult = tc.id ? undefined : positionalResults.get(positionalToolResultKey(messageIndex, callIndex));
        const result = tc.id ? resultByID.get(tc.id) : positionalResult?.message;
        if (tc.id) consumedToolIDs.add(tc.id);
        const archived = Boolean(tc.argumentsArchived || result?.toolResultArchived);
        const output = result?.toolResultArchived ? undefined : result?.content ?? "";
        const error = result?.toolResultError || (output ? historyToolError(output) : undefined);
        const fileDiff = fileDiffFromWire(tc);
        items.push({
          kind: "tool",
          id: uniqueItemID(tc.id || "", `${idPrefix}tool${seq}`),
          name: tc.name,
          args: tc.arguments ?? "",
          readOnly: typeof tc.resolvedReadOnly === "boolean" ? tc.resolvedReadOnly : isReadOnlyTool(tc.name),
          resolvedName: tc.resolvedName,
          capabilityId: tc.capabilityId,
          status: result ? (error ? "error" : "done") : "stopped",
          heartbeatReceipt: remote ? undefined : historyHeartbeatReceipt(tc, result),
          output,
          error,
          dataArchived: archived || undefined,
          subject: tc.subject,
          summary: summarizeFileDiff(fileDiff) || tc.summary,
          fileDiff,
          isShell: tc.name === "bash" || (tc.id || "").startsWith("shell-"),
          execution: result?.execution,
        });
        seq++;
      }
      continue;
    }
    if (m.role === "tool") {
      if ((m.toolCallId && consumedToolIDs.has(m.toolCallId)) || consumedPositionalToolIndexes.has(messageIndex)) continue;
      const output = m.toolResultArchived ? undefined : m.content;
      const error = m.toolResultError || (output ? historyToolError(output) : undefined);
      items.push({
        kind: "tool",
        id: uniqueItemID(m.toolCallId || "", `${idPrefix}tool${seq}`),
        name: m.toolName || "tool",
        args: "",
        readOnly: isReadOnlyTool(m.toolName || "tool"),
        status: error ? "error" : "done",
        output,
        error,
        dataArchived: m.toolResultArchived || undefined,
        isShell: (m.toolName || "") === "bash" || (m.toolCallId || "").startsWith("shell-"),
        execution: m.execution,
      });
      seq++;
      continue;
    }
  }
  return { items, seq };
}

function applyTurnCheckpoint(items: Item[], submissionId: string | undefined, turn: number | undefined): Item[] {
  if (!submissionId) return items;
  const validTurn = turn !== undefined && Number.isInteger(turn) && turn >= 0;
  let changed = false;
  const next = items.map((item) => {
    if (item.kind !== "user" || item.submissionId !== submissionId) return item;
    changed = true;
    return { ...item, submissionId: undefined, checkpointTurn: item.checkpointTurn ?? (validTurn ? turn : undefined) };
  });
  return changed ? next : items;
}

function historyPageItems(page: HistoryPage): { items: Item[]; seq: number; firstTurn: number } {
  const converted = historyMessagesToItems(asArray(page.messages), `h${page.startTurn}-`, 0);
  let historyTurn = page.startTurn + 1;
  const items = converted.items.map((item) => {
    if (item.kind !== "user") return item;
    const user = { ...item, historyTurn };
    historyTurn += 1;
    return user;
  });
  return {
    items,
    seq: converted.seq,
    // Legacy HistoryPage is 0-based while HistorySlice is 1-based. State uses
    // the HistorySlice coordinate so every transcript consumer sees one model.
    firstTurn: page.totalTurns > 0 ? page.startTurn + 1 : 0,
  };
}

function positionalToolResults(messages: HistoryMessage[]): Map<string, { message: HistoryMessage; index: number }> {
  const out = new Map<string, { message: HistoryMessage; index: number }>();
  const consumed = new Set<number>();
  for (let messageIndex = 0; messageIndex < messages.length; messageIndex += 1) {
    const message = messages[messageIndex];
    const toolCalls = message.role === "assistant" ? message.toolCalls ?? [] : [];
    if (toolCalls.length === 0) continue;
    let resultIndex = messageIndex + 1;
    for (let callIndex = 0; callIndex < toolCalls.length; callIndex += 1) {
      if (toolCalls[callIndex].id) continue;
      let matched = false;
      while (resultIndex < messages.length) {
        const candidate = messages[resultIndex];
        if (candidate.role !== "tool") break;
        const candidateIndex = resultIndex;
        resultIndex += 1;
        if (candidate.toolCallId || consumed.has(candidateIndex)) continue;
        consumed.add(candidateIndex);
        out.set(positionalToolResultKey(messageIndex, callIndex), { message: candidate, index: candidateIndex });
        matched = true;
        break;
      }
      if (!matched) break;
    }
  }
  return out;
}

function positionalToolResultKey(messageIndex: number, callIndex: number): string {
  return `${messageIndex}:${callIndex}`;
}

export function historyToolError(output: string): string | undefined {
  const trimmed = output.trimStart();
  if (
    trimmed.startsWith("[error") ||
    trimmed.startsWith("Error:") ||
    trimmed.startsWith("error:") ||
    trimmed.startsWith("blocked:")
  ) {
    return output;
  }
  return undefined;
}

/** End the compatibility-path segment before a committed tool dispatch. */
function settleCurrentAssistant(s: State, now = Date.now()): State {
  const settled = endTurnModelActivity(s, now, true);
  if (!s.currentAssistant) return settled;
  const current = settled.items.find((item) => item.id === s.currentAssistant) as Extract<Item, { kind: "assistant" }> | undefined;
  const live = s.live?.id === s.currentAssistant ? s.live : undefined;
  if (!assistantHasContent(current, live)) {
    return { ...settled, items: current ? settled.items.filter((item) => item.id !== current.id) : settled.items, live: undefined, currentAssistant: undefined };
  }
  const completedLive = live ? completeLiveReasoning(live, now) : undefined;
  const items = settled.items.map((item) => item.kind === "assistant" && item.id === s.currentAssistant
    ? {
        ...item, text: completedLive?.text ?? item.text, reasoning: completedLive?.reasoning ?? item.reasoning, streaming: false,
        reasoningComplete: Boolean(completedLive?.reasoning || item.reasoning || completedLive?.reasoningComplete || item.reasoningComplete),
        reasoningDurationMs: liveReasoningDurationMs(completedLive) ?? item.reasoningDurationMs,
      }
    : item);
  return { ...settled, items, live: undefined, currentAssistant: undefined };
}

function liveReasoningDurationMs(live?: LiveStream): number | undefined {
  if (!live?.reasoningStartedAt || !live.reasoning) return undefined;
  const completedAt = live.reasoningCompletedAt;
  if (!completedAt || completedAt < live.reasoningStartedAt) return undefined;
  return completedAt - live.reasoningStartedAt;
}

// 任务 645: a settlement (message event) whose text AND reasoning are
// byte-equal to an already settled segment of the SAME turn is a re-delivery
// — the turn-event ledger re-projects events after a projector cursor rewind,
// and re-applying `message` used to append a ghost bubble carrying the whole
// round again. The persisted rebuild renders one message per settlement, so
// live converges the same way. The scan is bounded to the active turn (after
// the last user item) and skips streaming segments — a genuinely in-flight
// round settles through its own message event, and cross-turn coincidences
// never fire the guard. Byte-equal text+reasoning in two consecutive rounds
// of one turn would merge (not preserved as two rows); the text-repeat guard
// upstream makes that shape unreachable in practice.
export function findRedeliveredSettlement(
  items: readonly Item[],
  text: string,
  reasoning: string,
  excludeId: string | undefined,
): Extract<Item, { kind: "assistant" }> | undefined {
  let turnStart = 0;
  for (let index = items.length - 1; index >= 0; index -= 1) {
    if (items[index].kind === "user") {
      turnStart = index + 1;
      break;
    }
  }
  let match: Extract<Item, { kind: "assistant" }> | undefined;
  for (let index = turnStart; index < items.length; index += 1) {
    const item = items[index];
    if (item.kind !== "assistant" || item.id === excludeId || item.streaming) continue;
    if (item.text === text && item.reasoning === reasoning) match = item;
  }
  return match;
}

// applyDeltaSegments folds ordered stream segments into the assistant's live
// stream in one state transition. Assumes applyEvent's preamble already ran.
function applyDeltaSegments(s: State, segments: StreamSegment[]): State {
  const active = ensureAssistant(s);
  const id = active.currentAssistant!;
  const base = active.live?.id === id ? active.live : { id, text: "", reasoning: "", reasoningComplete: false };
  const now = Date.now();
  const deltaChars = segments.reduce((total, segment) => total + segment.delta.length, 0);
  const deltaEst = segments.reduce((total, segment) => total + estimateRawTokensFromText(segment.delta), 0);
  const next = {
    ...active,
    live: applyLiveSegments(base, segments, now),
    turnOutputChars: active.turnOutputChars + deltaChars,
    turnOutputEst: active.turnOutputEst + deltaEst,
  };
  // tl2177: begin here is now the FALLBACK leg of the request-in-flight
  // caliber — `connecting` opens the segment at dial time (covering TTFT), so
  // this only fires for legacy hosts that never emit `connecting`. Idempotent
  // either way.
  return deltaChars > 0 ? beginTurnModelActivity(next, now) : next;
}

// applyStreamBatch is the stream_batch action: one frame's deltas, one reducer
// pass, one notification. Mirrors applyEvent's preamble for delta events.
function applyStreamBatch(s: State, segments: StreamSegment[]): State {
  if (s.discardTurn) return s;
  if (s.retry || s.connecting) s = { ...s, retry: undefined, connecting: undefined };
  return applyDeltaSegments(s, segments);
}

/** Closed + open user-wait ms for the active turn (approval/ask). */
export function currentTurnWaitMs(
  s: Pick<State, "turnWaitAccumMs" | "promptWaitStartedAt">,
  now = Date.now(),
): number {
  const closed = Math.max(0, s.turnWaitAccumMs || 0);
  const open = s.promptWaitStartedAt && s.promptWaitStartedAt > 0
    ? Math.max(0, now - s.promptWaitStartedAt)
    : 0;
  return closed + open;
}

function currentTurnDurationMs(
  s: Pick<State, "turnStartAt" | "turnWaitAccumMs" | "promptWaitStartedAt">,
  now = Date.now(),
): number | undefined {
  if (!Number.isFinite(s.turnStartAt) || s.turnStartAt <= 0 || now < s.turnStartAt) return undefined;
  return Math.max(1, now - s.turnStartAt - currentTurnWaitMs(s, now));
}

function beginPromptWait(s: State, now = Date.now()): State {
  if (s.promptWaitStartedAt && s.promptWaitStartedAt > 0) return s;
  return { ...s, promptWaitStartedAt: now };
}

function endPromptWait(s: State, now = Date.now()): State {
  if (!s.promptWaitStartedAt || s.promptWaitStartedAt <= 0) {
    return s.promptWaitStartedAt === undefined ? s : { ...s, promptWaitStartedAt: undefined };
  }
  const delta = Math.max(0, now - s.promptWaitStartedAt);
  return {
    ...s,
    turnWaitAccumMs: Math.max(0, s.turnWaitAccumMs || 0) + delta,
    promptWaitStartedAt: undefined,
  };
}

function endPromptWaitIfIdle(s: State, now = Date.now()): State {
  if (s.approval || s.ask) return s;
  return endPromptWait(s, now);
}

function resetTurnTiming(now = Date.now()): Pick<State, "turnStartAt" | "turnDoneAt" | "turnWaitAccumMs" | "promptWaitStartedAt" | "turnTokens" | "turnTotalTokens" | "turnInputTokens" | "turnOutputTokens" | "turnOutputChars" | "turnOutputEst" | "turnOutputCharsAtUsage" | "turnOutputEstAtUsage" | "turnOutputEstimated" | "turnModelActiveAt" | "turnModelActiveMs" | "turnCost" | "turnCostByCurrency" | "turnRateBand" | "turnArgChars" | "pendingRequestModelMs"> {
  return {
    turnStartAt: now,
    turnDoneAt: 0,
    turnWaitAccumMs: 0,
    promptWaitStartedAt: undefined,
    turnTokens: 0,
    turnTotalTokens: 0,
    turnInputTokens: 0,
    turnOutputTokens: 0,
    turnOutputChars: 0,
    turnOutputEst: 0,
    turnOutputCharsAtUsage: 0,
    turnOutputEstAtUsage: 0,
    turnOutputEstimated: false,
    turnModelActiveAt: undefined,
    turnModelActiveMs: 0, pendingRequestModelMs: undefined,
    turnCost: 0,
    turnCostByCurrency: {},
    turnRateBand: undefined,
    turnArgChars: 0,
  };
}

function confirmPendingUser(s: State, submissionId: string | undefined): State {
  if (!submissionId || s.pendingSubmissionId !== submissionId) return s;
  return { ...s, pendingUser: undefined, pendingSubmissionId: undefined,
    awaitingTurnSubmissionId: s.running && !s.activeTurnId ? submissionId : undefined };
}

// tl2256 R4 (B1 桌面直发身份链回送)：受理回执（turn_admitted）或受理帧
// （turn_started userMessage.id）到达时，把 durable messageId 补给本次提交
// 的乐观行——**更新临时行不再追加**。历史先到时（前缀已按同一 id 显示水合
// 行），补身份后立即折叠乐观行——映射到达补执行一次合并。幂等：同
// submissionId 同 messageId 重复到达零变化；键是 submissionId 精确相等，
// 失败/取消/重试/旧会话迟到的回执键不匹配任何行（createTurnSubmissionId
// 内嵌 sessionGen+epoch），永不串到新提交。
function tagOptimisticUserMessageId(s: State, submissionId: string | undefined, messageId: string | undefined): State {
  if (!submissionId || !messageId) return s;
  const idx = s.items.findIndex((item) => item.kind === "user" && item.submissionId === submissionId && item.messageId !== messageId);
  if (idx < 0) return s;
  const prefixEnd = Math.min(s.historyPrefixCount ?? 0, s.items.length);
  const pageTwinShown = s.items.slice(0, prefixEnd).some((item) => item.kind === "user" && item.messageId === messageId);
  const tagged = s.items.map((item, i) => (i === idx ? { ...item, messageId } : item));
  if (!pageTwinShown) return { ...s, items: tagged };
  return { ...s, seq: s.seq + 1, items: tagged.filter((_, i) => i !== idx) };
}

// tl2256 R4 (B2 steer 回执补身份)：Steer 事件（itemId+messageId）到达而已有
// 回执气泡在屏时，按队列项号把 messageId 补给该气泡——**补身份后再去重**
// （不能因「已显示」直接返回：气泡没拿到 id，下一次合并点就无法按身份折叠）。
// 补完若历史前缀已按同一 id 显示水合 steer 行（历史先到），就地折叠回执气泡
// ——映射到达补执行一次合并。宿主引导/未应用通知等无 inboxItemId 的 ↪ 行
// 永不入此路径（队列项号是主键）。
function tagSteerNoticeMessageId(s: State, inboxItemId: string | undefined, messageId: string | undefined): State {
  if (!inboxItemId || !messageId) return s;
  const idx = s.items.findIndex((item) => item.kind === "notice" && item.inboxItemId === inboxItemId && item.messageId !== messageId);
  if (idx < 0) return s;
  const prefixEnd = Math.min(s.historyPrefixCount ?? 0, s.items.length);
  const pageTwinShown = s.items.slice(0, prefixEnd).some((item) => item.kind === "notice" && item.messageId === messageId);
  const tagged = s.items.map((item, i) => (i === idx ? { ...item, messageId } : item));
  if (!pageTwinShown) return { ...s, items: tagged };
  return { ...s, seq: s.seq + 1, items: tagged.filter((_, i) => i !== idx) };
}

function beginTurnModelActivity(s: State, now = Date.now()): State {
  return s.turnModelActiveAt && s.turnModelActiveAt > 0
    ? s
    : { ...s, turnModelActiveAt: now };
}

function endTurnModelActivity(s: State, now = Date.now(), stashForUsage = false): State {
  if (!s.turnModelActiveAt || s.turnModelActiveAt <= 0) return s;
  const closedMs = Math.max(0, now - s.turnModelActiveAt);
  return { ...s, turnModelActiveAt: undefined, turnModelActiveMs: Math.max(0, s.turnModelActiveMs) + closedMs,
    pendingRequestModelMs: stashForUsage ? closedMs : s.pendingRequestModelMs };
}

function snapshotCompletedTurnTelemetry(s: State, now = Date.now()): State {
  if (!s.turnStartAt || s.turnDoneAt > 0) return s;
  const settled = endPromptWait(endTurnModelActivity(s, now), now);
  const liveEst = estimateRawTokensFromText(settled.live?.text ?? "")
    + estimateRawTokensFromText(settled.live?.reasoning ?? "");
  const inFlightEst = settled.turnOutputTokens > 0
    ? Math.max(0, liveEst - settled.turnOutputEstAtUsage) + estimateRawTokensFromChars(settled.turnArgChars)
    : settled.turnOutputEst + estimateRawTokensFromChars(settled.turnArgChars);
  const estimatedInFlightTokens = roundEstimatedTokens(inFlightEst);
  return {
    ...settled,
    turnDoneAt: now,
    lastTurnOutputTokens: settled.turnOutputTokens + estimatedInFlightTokens,
    lastTurnStartAt: settled.turnStartAt,
    lastTurnDoneAt: now,
    lastTurnWaitAccumMs: settled.turnWaitAccumMs,
    lastTurnModelMs: settled.turnModelActiveMs,
    lastTurnOutputEstimated: settled.turnOutputEstimated || estimatedInFlightTokens > 0 || (settled.turnOutputTokens === 0 && settled.turnOutputChars > 0),
  };
}

// applyExtensionSurfaceEvent reduces one extension_surface / extension_status
// wire event. Every publication passes the per-surface generation fence first
// (withAcceptedExtensionGeneration); the per-tab runtime-epoch fence in the
// onEvent handler has already dropped anything from an older runtime
// generation.
function applyExtensionSurfaceEvent(s: State, surface: WireExtensionSurface | undefined): State {
  if (!surface) return s;
  const gated = withAcceptedExtensionGeneration(s, surface);
  if (gated === null) return s;
  s = gated;
  const kind = surface.kind || (surface.status ? "status" : "");
  switch (kind) {
    case "status":
      return applyExtensionStatus(s, surface);
    case "card":
      return applyExtensionCard(s, surface);
    case "form":
      return applyExtensionForm(s, surface);
    case "notification":
      return applyExtensionNotification(s, surface);
    default:
      return s;
  }
}

// withAcceptedExtensionGeneration applies the per-surface generation fence.
// Returns null when the event is a stale re-ordering and must be dropped;
// otherwise returns state with the accepted generation recorded.
function withAcceptedExtensionGeneration(s: State, surface: WireExtensionSurface): State | null {
  const key = extensionSurfaceKey(surface);
  if (!acceptsExtensionGeneration(s.extensionGenerations[key], surface.generation)) return null;
  if (surface.generation === undefined || s.extensionGenerations[key] === surface.generation) return s;
  return { ...s, extensionGenerations: { ...s.extensionGenerations, [key]: surface.generation } };
}

function applyExtensionStatus(s: State, surface: WireExtensionSurface): State {
  const status: WireExtensionStatus | undefined = surface.status;
  if (!status) return s;
  const entry: ExtensionStatusEntry = {
    pluginId: surface.pluginId,
    surfaceId: surface.surfaceId,
    label: status.label,
    detail: status.detail,
    severity: status.severity,
    progress: status.progress,
    generation: surface.generation,
  };
  return { ...s, extensionStatuses: { ...s.extensionStatuses, [extensionSurfaceKey(surface)]: entry } };
}

function applyExtensionCard(s: State, surface: WireExtensionSurface): State {
  const card: WireExtensionCard | undefined = surface.card;
  if (!card) return s;
  const key = extensionSurfaceKey(surface);
  const idx = s.items.findIndex((it) => it.kind === "extension" && it.surfaceKey === key);
  if (idx >= 0) {
    const next = [...s.items];
    const prev = next[idx];
    if (prev.kind === "extension") next[idx] = { ...prev, generation: surface.generation, card };
    return { ...s, items: next };
  }
  return {
    ...s,
    seq: s.seq + 1,
    items: [
      ...s.items,
      { kind: "extension", id: `x${s.seq}`, surfaceKey: key, pluginId: surface.pluginId, surfaceId: surface.surfaceId, generation: surface.generation, card },
    ],
  };
}

function applyExtensionForm(s: State, surface: WireExtensionSurface): State {
  const form = surface.form;
  if (!form) return s;
  return {
    ...s,
    extensionForm: { pluginId: surface.pluginId, surfaceId: surface.surfaceId, generation: surface.generation, form },
  };
}

// streamInterruptReasonText localizes the closed host enum a stream-attempt
// discard carries (idle_timeout | premature_eof | connection_reset |
// server_error).
function streamInterruptReasonText(reason: string): string {
  switch (reason) {
    case "idle_timeout": return t("notice.streamInterruptReason.idleTimeout");
    case "premature_eof": return t("notice.streamInterruptReason.prematureEof");
    case "connection_reset": return t("notice.streamInterruptReason.connectionReset");
    case "server_error": return t("notice.streamInterruptReason.serverError");
    default: return t("notice.streamInterruptReason.unknown");
  }
}

function applyStreamAttempt(s: State, e: WireEvent): State {
  const sa = e.streamAttempt;
  if (!sa?.id || !sa.action) return s;
  switch (sa.action) {
    case "begin": {
      const active = ensureActiveAssistant(s);
      // Snapshot only what this attempt may replace in the visible stream.
      // Provider activity timing is closed at discard but remains accumulated so
      // retry backoff is not counted in the completed TPS denominator.
      const baselineLive = { ...active.live! };
      return {
        ...active,
        running: true,
        turnActive: true,
        cancellable: true,
        turnStartAt: s.turnStartAt || Date.now(),
        streamAttemptJournal: {
          id: sa.id,
          baselineLive,
          baselineTurnArgChars: active.turnArgChars,
          createdToolIds: [],
          priorTools: {},
        },
      };
    }
    case "discard": {
      const journal = s.streamAttemptJournal;
      if (!journal || journal.id !== sa.id) {
        // Stale/out-of-order discard for an older attempt — leave the current
        // journal (and live speculative UI) untouched.
        return s;
      }
      const remove = new Set(journal.createdToolIds);
      const items = s.items
        .filter((it) => !(it.kind === "tool" && remove.has(it.id)))
        .map((it) => {
          if (it.kind !== "tool") return it;
          const prior = journal.priorTools[it.id];
          return prior ? { ...prior } : it;
        });
      // Restore live to the pre-attempt snapshot so partial text/reasoning is
      // replaced, not concatenated with the next attempt.
      const live = journal.baselineLive
        ? { ...journal.baselineLive }
        : s.live
          ? { ...s.live, text: "", reasoning: "", reasoningComplete: false, reasoningStartedAt: undefined, reasoningCompletedAt: undefined }
          : undefined;
      return {
        ...endTurnModelActivity(s),
        items,
        live,
        turnArgChars: journal.baselineTurnArgChars,
        streamAttemptJournal: undefined,
        lastStreamInterrupt: sa.reason
          ? { reason: sa.reason, attempt: sa.attempt ?? 0, at: promptEventClock() }
          : s.lastStreamInterrupt,
        running: true,
        turnActive: true,
        cancellable: true,
      };
    }
    case "commit": {
      if (s.streamAttemptJournal && s.streamAttemptJournal.id !== sa.id) return s;
      // Tool-only samples do not emit a message event. Remove their empty
      // placeholder now so the next sampling round is allocated after the
      // committed tool cards instead of reusing a bubble above them.
      const current = s.items.find((item) => item.id === s.currentAssistant) as Extract<Item, { kind: "assistant" }> | undefined;
      if (s.currentAssistant && !assistantHasContent(current, s.live?.id === s.currentAssistant ? s.live : undefined)) {
        return { ...s, items: current ? s.items.filter((item) => item.id !== current.id) : s.items, live: undefined, currentAssistant: undefined, streamAttemptJournal: undefined };
      }
      return { ...s, streamAttemptJournal: undefined };
    }
    default:
      return s;
  }
}

/** Record a tool card mutation against the active sampling-attempt journal.
 * Only parent-sampling partials with a matching attemptId are journaled —
 * background sub-agent tools (parentId) and committed full dispatches are not.
 */
function noteToolInJournal(
  s: State,
  toolId: string,
  existedBefore: boolean,
  prior: Extract<Item, { kind: "tool" }> | undefined,
  meta?: { attemptId?: string; parentId?: string; partial?: boolean },
): State {
  const journal = s.streamAttemptJournal;
  if (!journal || !toolId) return s;
  // Require explicit attempt membership — do not journal by arrival time alone.
  if (!meta?.attemptId || meta.attemptId !== journal.id) return s;
  if (meta.parentId) return s;
  if (meta.partial === false) return s;
  if (!existedBefore) {
    if (journal.createdToolIds.includes(toolId)) return s;
    return {
      ...s,
      streamAttemptJournal: {
        ...journal,
        createdToolIds: [...journal.createdToolIds, toolId],
      },
    };
  }
  if (prior && !journal.priorTools[toolId] && !journal.createdToolIds.includes(toolId)) {
    return {
      ...s,
      streamAttemptJournal: {
        ...journal,
        priorTools: { ...journal.priorTools, [toolId]: { ...prior } },
      },
    };
  }
  return s;
}

function applyExtensionNotification(s: State, surface: WireExtensionSurface): State {
  const notification = surface.notification;
  if (!notification) return s;
  const entry: ExtensionNotificationEntry = {
    id: `xn${s.seq}`,
    pluginId: surface.pluginId,
    title: notification.title,
    body: notification.body,
    severity: notification.severity,
  };
  return { ...s, seq: s.seq + 1, extensionNotifications: [...s.extensionNotifications, entry] };
}

// Task 428 diagnostic (C1 side): the frontend half of the ask-panel trail.
// Fires only on the branches the pre-428 code used to swallow silently — a
// prompt surfacing through cleared cancel residue, or one dropped after a
// settled cancel. Normal deliveries stay silent. Fields join against the Go
// `[ask-panel]` emit line (internal/control/controller.go) and the 406
// interrupted-turn-recovery record via prompt id + turn id, so the
// emit → frontend verdict → fence outcome chain is reconstructable from
// desktop.log alone.
function reportAskPanelVerdict(verdict: AskArrivalVerdict, s: State, e: WireEvent, promptId?: string): void {
  if (verdict.action === "surface" && !verdict.clearCancelResidue) return;
  if (verdict.action === "drop" && verdict.reason === "already-resolved") return;
  const label = verdict.action === "drop"
    ? `dropped:${verdict.reason}`
    : `residue-cleared`;
  const detail = `verdict=${label} ask=${promptId ?? e.ask?.id ?? "-"} turn=${e.turnId ?? s.activeTurnId ?? "-"} resolved=${s.resolvedPromptId ?? "-"} running=${s.running} turnActive=${s.turnActive}`;
  reportFrontendLog("ask-panel", "ask arrival judged", detail, verdict.action === "drop" ? "info" : "warn");
}

// 任务461-P16 diagnostic: a receipt line for EVERY arriving ask — the 428
// verdict line only fires on the swallow paths, so a normal delivery left no
// frontend-side trace and "backend emitted vs frontend received" could not be
// told apart in desktop.log. Paired with the Go `[ask-panel] ask request
// emitted` line by prompt id + turn id, the emittedAt anchor quantifies the
// backend→webview delivery lag (three user-reported symptoms share this one
// channel: popup late / popup never / P17 user message not rendered).
function reportAskPanelReceipt(e: WireEvent): void {
  const { detail } = describeAskReceipt(e.emittedAt, e.ask?.id, e.turnId, Date.now());
  reportFrontendLog("ask-panel", "ask received", detail);
}

// A withdrawal can miss its terminal frame. Suppress only the withdrawn
// submission, so a successor arriving through a poll or stream can still render.
function releaseWithdrawal(s: State, turnId?: string, submissionId?: string): State {
  if (!s.discardTurn || (turnId && (s.activeTurnId ? s.activeTurnId === turnId :
      !s.discardSubmissionId || s.discardSubmissionId === submissionId))) return s;
  return { ...s, ...clearedTurnStop, discardTurn: false, discardSubmissionId: undefined,
    lastTurnDoneAt: Math.max(Date.now(), s.lastTurnDoneAt + 1) };
}

function applyEvent(s: State, e: WireEvent, preserveToolPayloads = false): State {
  // 任务1015：turn 活动心跳（后端事件到达时间，供「正在执行 <工具>」+ 心跳展示）。
  // 任务1020：改用 Date.now()（epoch 毫秒）——该字段只供展示层与 useTick 的
  // now（Date.now()）相减；此前 promptEventClock()（performance.now()，页面
  // 起点毫秒，只可与自身比较）与 now 混用得出 10^9 量级秒数。
  if (TURN_ACTIVITY_KINDS.has(e.kind)) s = { ...s, lastTurnEventAt: Date.now() };
  if (e.kind === "turn_done" && e.turnId && s.activeTurnId && e.turnId !== s.activeTurnId) return s;
  if (s.discardTurn && e.kind === "turn_started" && e.turnId && e.turnId !== s.lastTurnIdAtDone) {
    s = releaseWithdrawal(s, e.turnId, e.submissionId);
  }
  if (s.discardTurn) {
    if (e.kind === "turn_done") {
      return {
        ...s,
        items: applyTurnCheckpoint(s.items, e.submissionId, e.checkpointTurn),
        // A withdrawn submission may have never acquired a visible turn ID.
        lastTurnDoneAt: Math.max(Date.now(), s.lastTurnDoneAt + 1),
        discardTurn: false,
        discardSubmissionId: undefined,
        running: false,
        turnActive: false,
        pendingPrompt: false,
        ...clearedTurnStop,
        cancellable: false,
        queuedFollowup: false,
        turnLifecycleObservedAt: promptEventClock(),
        currentAssistant: undefined,
        assistantSegmentOrdinal: 0,
        activeTurnId: undefined,
        // Task 258 相4: same stale-snapshot guard as the normal turn_done.
        lastTurnIdAtDone: e.turnId ?? s.activeTurnId ?? s.lastTurnIdAtDone,
        live: undefined,
      };
    }
    return s;
  }
  s = confirmPendingUser(s, e.submissionId);
  if (e.kind === "mcp_surface_ready") {
    // Background readiness remains a no-op unless the sink explicitly
    // correlates it to this submit in the common preamble above.
    return s;
  }
  if (e.kind === "extension_surface" || e.kind === "extension_status") {
    // Sidecar publications without exact sink correlation remain background-
    // only and must not clear the retry indicator.
    return applyExtensionSurfaceEvent(s, e.extension);
  }
  if (e.kind === "retrying") {
    // Recovery keeps Stop/Escape available despite stale idle snapshots.
    // tl2177: the backoff window has NO request in flight — close the
    // in-flight segment here (not stashed; a failed attempt has no usage to
    // pair with) so backoff wall clock never enters the TPS denominator. The
    // next dial reopens it.
    return {
      ...endTurnModelActivity(s, Date.now()),
      retry: {
        recovery: e.recovery,
        attempt: e.retryAttempt ?? 0,
        max: e.retryMax ?? 0,
        observedAt: promptEventClock(),
      },
      // 任务1055: the attempt just failed — the in-flight connecting label is
      // stale; the strip switches to the retrying (n/m) face for the backoff.
      connecting: undefined,
      running: true,
      turnActive: true,
      cancellable: true,
      turnStartAt: s.turnStartAt || Date.now(),
    };
  }
  if (e.kind === "connecting") {
    const attempt = e.retryAttempt ?? 0;
    if (attempt <= 0) {
      // 任务1055-A1/A3: the phase-end clear frame — headers arrived or the
      // start failed. Drop the label so it cannot name the header-wait or
      // prefill silence; a no-op stays reference-equal for the reducer.
      // tl2177: headers arriving does NOT end request flight — the request is
      // still in transit through prefill/streaming until its settlement, so
      // the in-flight segment stays open here.
      return s.connecting ? { ...s, connecting: undefined } : s;
    }
    // Same face as the retrying handler: Stop/Escape stay available despite
    // stale idle snapshots.
    // tl2177 口径归一（分母=模型请求在途墙钟，20261211 用户拍板）：
    // ConnectNotify 在每次 HTTP attempt 发出时触发（internal/provider/retry.go，
    // dial 前），故本事件是「请求发出」的精确前端信号——从这里开段，TTFT、
    // 流式全程（含工具参数流式）都算在途，直到该轮 usage/message 结算关段
    // （关段点既有六处不动）。begin 幂等；delta/partial 开段降级为旧后端无
    // connecting 事件时的兜底。running 守卫防迟到/异轮事件开悬挂段。
    // 工具执行等待（request 之间）天然不在段内——前后台工具无需显式分类。
    return {
      ...(s.running || s.turnActive ? beginTurnModelActivity(s, Date.now()) : s),
      connecting: { attempt, max: e.retryMax ?? 0, observedAt: promptEventClock() },
      running: true,
      turnActive: true,
      cancellable: true,
      turnStartAt: s.turnStartAt || Date.now(),
    };
  }
  if (e.kind === "provider_unreachable") {
    const detail = typeof e.text === "string" ? e.text : "";
    return withRemoteProviderUnreachable(s, detail);
  }
  if (e.kind === "stream_attempt") {
    return applyStreamAttempt(s, e);
  }
  if (s.retry || s.connecting) s = { ...s, retry: undefined, connecting: undefined };
  switch (e.kind) {
    case "turn_started": {
      // Pre-create an empty assistant bubble
      // immediately so the user sees their message + a blinking cursor the
      // instant the backend acknowledges the turn — no dead gap waiting for
      // the first text/reasoning token.
      const differentID = Boolean(e.turnId && e.turnId !== s.activeTurnId);
      // A resumed turn may reuse its own ID when idle. A delayed start for a
      // finished turn cannot replace another live turn or disarm its stop.
      if (differentID && s.activeTurnId && e.turnId === s.lastTurnIdAtDone) return s;
      const startsNewTurn = s.assistantSegmentOrdinal === 0 || !s.turnActive || differentID;
      const fresh = tagOptimisticUserMessageId({
        ...s,
        // A new turn starts from no live read status: the previous turn's
        // progress is history, not this turn's state.
        readStatuses: undefined,
        readStatusClosed: false,
        activeTurnId: e.turnId ?? s.activeTurnId,
        awaitingTurnSubmissionId: e.turnId ? undefined : s.awaitingTurnSubmissionId,
        assistantSegmentOrdinal: startsNewTurn ? 0 : s.assistantSegmentOrdinal,
        pendingSearchSources: undefined,
      // tl2256 R4 (B1)：受理帧携带 userMessage.id（submissionId 经 sink 关联
      // 同帧到达）——受理回执通道（turn_admitted）之外的第二条身份回送路径，
      // 覆盖 void 契约的提交面（SubmitDisplayToTabWithID 等不回 TurnStartView）
      // 与重放帧。幂等：回执已标签则零变化。
      }, e.submissionId, e.userMessage?.id);
      if (fresh.items.some((it) => it.id === "provider-unreachable")) {
        fresh.items = fresh.items.filter((it) => it.id !== "provider-unreachable");
      }
      // 任务522: a new round unmounts the previous round's terminal panel —
      // "本轮结果" may only be on screen while no turn is running. Auto-
      // continued turns (readiness retry / inbox followup / feedback nudge)
      // start without a new user bubble, so the stale notice would otherwise
      // render as the footer of the turn that is now working.
      // tl1636 收窄：原先无条件清空全部 completion notice——只要用户发出下
      // 一条消息，上一轮已挂的卡就地消失，切 tab 全量重建后又从 history
      // turn_result 回来，正是「初始无卡（直出形态）/切回有卡」漂移的主通道。
      // 522 防的是「卡当运行中轮的 footer」，该风险只在卡位于最后一个 user
      // 分界之后（auto-continue 无新气泡，卡与运行中轮同块）时成立；有新
      // user 气泡时卡归上一轮块尾，与新轮不同块，保留之——live 与 hydration
      // （历史 turn_result 无差别重建）由此共用同一判定：卡跟着自己的轮走。
      // tl2410：该判定的收口上移到 reducer 出口统一 strip
      // （stripCompletionOnLiveFace）——本 case 的 startsNewTurn 摘卡被
      // turn_done 挂卡后续段 delta 先行（ordinal 0→1）+ turn_status queued /
      // turn_phase 对齐置 turnActive 的三分支全不命中序整体跳过（H2 实锤），
      // 且置活信号不止 turn_started 一个入口；出口统一覆盖全部置活路径。
      const active = startsNewTurn || fresh.currentAssistant ? ensureActiveAssistant(fresh) : fresh;
      return {
        ...active,
        running: true,
        turnActive: true,
        turnPhase: "working",
        completionSummary: undefined,
        pendingPrompt: false,
        ...(differentID && s.activeTurnId ? clearedTurnStop : {
          cancelRequested: Boolean(e.turnId && e.turnId === s.activeTurnId && s.cancelRequested),
        }),
        cancellable: true,
        // tl2056r1：新回合 = 上一轮的收尾 stall 已成历史，episode 标记解除。
        finalizeStall: undefined,
        // 任务1015：新轮开始 = 上一轮的排队消息已被后端消费发出，排队态解除、
        // 五态转 running。
        queuedFollowup: false,
        lastStreamInterrupt: undefined,
        streamInterruptNoticeShown: undefined,
        turnLifecycleObservedAt: promptEventClock(),
        ...resetTurnTiming(resolveTurnStartedAt(fresh.running || fresh.turnActive ? fresh.turnStartAt : 0, e.turnStartedAt)),
      };
    }
    case "turn_phase": {
      if (e.turnId && s.activeTurnId && e.turnId !== s.activeTurnId) return s;
      const phase = (e.phase ?? e.text ?? "").trim();
      if (!phase) return s;
      const next = { ...s, turnPhase: phase, running: true, turnActive: true, cancellable: true };
      if (phase === "verifying" || phase === "checking") return withLiveTurnResult(next, { ...mergeTurnResult(s.completionSummary, undefined, e.turnId), checking: true });
      return withRunningChecks(next);
    }
    case "turn_status": {
      if (e.turnId && s.activeTurnId && e.turnId !== s.activeTurnId) return s;
      switch (e.status) {
        case "queued":
          return {
            ...s,
            activeTurnId: e.turnId ?? s.activeTurnId,
            running: true,
            turnActive: true,
            pendingPrompt: false,
            cancelRequested: false,
            cancellable: true,
          };
        case "cancelling":
          // tl2177: the stop request kills the in-flight request — close the
          // open segment NOW so the frozen TPS readout cannot keep inflating
          // (open-segment 补段) while the backend unwinds (incident: stop held
          // 1.614s with zero feedback beside a frozen counter). turn_done still
          // settles the final telemetry on top of the capped total.
          return endPromptWait(endTurnModelActivity({ ...s, cancelRequested: true, pendingPrompt: false, approval: undefined, ask: undefined, mcpInteraction: undefined, cancellable: true }, Date.now()));
        case "waiting_user":
          return { ...s, running: true, turnActive: true, pendingPrompt: true, cancellable: true };
        case "in_progress":
          return endPromptWait({ ...s, running: true, turnActive: true, pendingPrompt: false, cancelRequested: false, cancellable: true });
        default:
          return s;
      }
    }
    case "prompt_answered": {
      if (e.turnId && s.activeTurnId && e.turnId !== s.activeTurnId) return s;
      if (e.itemId && s.approval?.id !== e.itemId && s.ask?.id !== e.itemId && s.mcpInteraction?.id !== e.itemId) return s;
      return endPromptWait({
        ...s,
        approval: undefined,
        ask: undefined,
        mcpInteraction: undefined,
        pendingPrompt: false,
        running: true,
        turnActive: true,
        cancellable: true,
        resolvedPromptId: e.itemId ?? s.resolvedPromptId,
      });
    }
    case "prompt_closed": {
      // 任务536: the backend dropped the prompt without an answer (user cancel,
      // prompt timeout, autopilot refusal, controller teardown). Any panel still
      // open for that id is dead — every submission would come back as
      // "prompt is not pending" — so close it and tombstone the id so a delayed
      // replay cannot revive the panel. Unlike prompt_answered this is not a
      // turn resumption: running/turnActive stay as they are (the run may keep
      // going after an autopilot refusal, or settle via its own turn_done).
      const id = e.promptId ?? e.itemId;
      if (!id) return s;
      if (s.approval?.id !== id && s.ask?.id !== id && s.mcpInteraction?.id !== id) return s;
      return endPromptWaitIfIdle({
        ...s,
        approval: s.approval?.id === id ? undefined : s.approval,
        ask: s.ask?.id === id ? undefined : s.ask,
        mcpInteraction: s.mcpInteraction?.id === id ? undefined : s.mcpInteraction,
        pendingPrompt: Boolean(
          (s.approval && s.approval.id !== id) || (s.ask && s.ask.id !== id) || (s.mcpInteraction && s.mcpInteraction.id !== id),
        ),
        resolvedPromptId: id,
      });
    }
    case "completion_summary": {
      if (!e.completion) return s;
      if (e.turnId && s.activeTurnId && e.turnId !== s.activeTurnId) return s;
      // 任务522: while the turn is still running this only feeds the state
      // (dock entry points); the transcript panel mounts at turn_done.
      return withLiveTurnResult(s, normalizeCompletionSummary({ ...s.completionSummary, ...e.completion, turnId: e.turnId ?? s.activeTurnId }));
    }
    case "text":
    case "reasoning": {
      return applyDeltaSegments(s, [{ kind: e.kind, delta: e.text ?? e.reasoning ?? "" }]);
    }
    case "message": {
      const existingAssistant =
        s.currentAssistant === undefined
          ? undefined
          : s.items.find((it): it is Extract<Item, { kind: "assistant" }> => it.kind === "assistant" && it.id === s.currentAssistant);
      const text = e.text ?? s.live?.text ?? existingAssistant?.text ?? "";
      const reasoning = e.reasoning ?? s.live?.reasoning ?? existingAssistant?.reasoning ?? "";
      if (text.trim() === "" && reasoning.trim() === "") {
        const keepEmpty =
          Boolean(existingAssistant?.memoryCitations?.length) || Boolean(existingAssistant?.searchSources?.length);
        const items =
          existingAssistant && existingAssistant.text.trim() === "" && existingAssistant.reasoning.trim() === "" && !keepEmpty
            ? s.items.filter((it) => !(it.kind === "assistant" && it.id === existingAssistant.id))
            : s.items;
        return { ...endTurnModelActivity(s, Date.now(), true), items, live: undefined, currentAssistant: undefined, turnOutputCharsAtUsage: 0, turnOutputEstAtUsage: 0 };
      }
      const now = Date.now();
      const settled = endTurnModelActivity(s, now, true);
      // 任务 645: converge a re-delivered settlement on the segment it
      // duplicates instead of appending a ghost bubble after the turn's later
      // segments (thought block rendered twice, answer split around the stats
      // line). A replay-created duplicate segment — the re-streamed deltas
      // allocated a fresh bubble before this event — is dropped in favor of
      // the original; a pure re-delivery with no live segment settles nothing.
      const redelivered = findRedeliveredSettlement(settled.items, text, reasoning, existingAssistant?.id);
      if (redelivered) {
        const items = existingAssistant && existingAssistant.id !== redelivered.id
          ? settled.items.filter((it) => !(it.kind === "assistant" && it.id === existingAssistant.id))
          : settled.items;
        return { ...settled, items, live: undefined, currentAssistant: undefined, turnOutputCharsAtUsage: 0, turnOutputEstAtUsage: 0 };
      }
      const active = ensureAssistant(settled);
      const id = active.currentAssistant!;
      const streamedChars = active.live?.id === id ? active.live.text.length + active.live.reasoning.length : 0;
      const turnOutputChars = Math.max(0, settled.turnOutputChars - streamedChars + text.length + reasoning.length);
      const streamedEst = active.live?.id === id
        ? estimateRawTokensFromText(active.live.text) + estimateRawTokensFromText(active.live.reasoning)
        : 0;
      const turnOutputEst = Math.max(
        0,
        settled.turnOutputEst - streamedEst + estimateRawTokensFromText(text) + estimateRawTokensFromText(reasoning),
      );
      const completedLive = active.live?.id === id ? completeLiveReasoning({ ...active.live, text, reasoning }, now) : undefined;
      const reasoningDurationMs = liveReasoningDurationMs(completedLive);
      const workDurationMs = currentTurnDurationMs(settled, now);
      const next = active.items.map((it) =>
        it.kind === "assistant" && it.id === id
          ? (() => {
              const memoryCitations = asArray<MemoryCitation>(e.memoryCitations ?? it.memoryCitations);
              return {
                ...it,
                text,
                reasoning,
                streaming: false,
                reasoningComplete: reasoning !== "" || it.reasoningComplete,
                reasoningDurationMs: reasoningDurationMs ?? it.reasoningDurationMs,
                workDurationMs: Math.max(it.workDurationMs ?? 0, workDurationMs ?? 0) || undefined,
                memoryCitations: memoryCitations.length > 0 ? memoryCitations : undefined,
              };
            })()
          : it,
      );
      return { ...active, items: next, live: undefined, currentAssistant: undefined, turnOutputChars, turnOutputEst, turnOutputCharsAtUsage: 0, turnOutputEstAtUsage: 0 };
    }
    case "tool_dispatch": {
      const t = e.tool;
      if (!t) return s;
      // A partial dispatch (args still streaming from the model) upserts a
      // lightweight "receiving" card immediately. Dropping it entirely — the
      // old behavior — left a 30KB write_file body streaming for a minute with
      // zero visible activity, indistinguishable from a hang. The full
      // dispatch that follows merges by ID and fills in args/summary.
      if (t.partial) {
        // tl2177: a partial dispatch IS the model streaming tool-call arguments
        // — the request is in flight and its wall clock belongs in the TPS
        // denominator (the numerator already counts those arg chars via
        // turnArgChars, so this closes the caliber split that produced the
        // 30K+ tokens/s incident readings). begin is idempotent: sub-agent
        // (parentId) partials and re-emitted partials while already open are
        // no-ops; when `connecting` already opened the segment this only
        // re-affirms it. Non-parentId keeps ensureActiveAssistant for the
        // receiving card (unchanged).
        const samplingState = t.parentId || s.currentAssistant ? s : ensureActiveAssistant(s);
        const activeState = beginTurnModelActivity(samplingState);
        const turnArgChars = t.argChars && t.argChars > 0 ? t.argChars : s.turnArgChars;
        // Some OpenAI-compatible streams surface the call name before its ID.
        // Without a stable ID the card could never be merged with the full
        // dispatch (a synthetic `tool${seq}` id would orphan it as a forever-
        // running duplicate), so count the progress but wait for the ID before
        // creating the card.
        if (!t.id) return { ...activeState, turnArgChars };
        const id = t.id;
        const idx = activeState.items.findIndex((it) => it.kind === "tool" && it.id === id);
        if (idx >= 0) {
          const next = [...activeState.items];
          const it = next[idx];
          if (it.kind === "tool" && it.status === "running" && !it.args) {
            const prior = it;
            next[idx] = { ...it, argChars: t.argChars || it.argChars, argsPreview: t.argsPreview || it.argsPreview };
            return noteToolInJournal({ ...activeState, items: next, turnArgChars }, id, true, prior, {
              attemptId: t.attemptId, parentId: t.parentId, partial: true,
            });
          }
          return { ...activeState, turnArgChars };
        }
        return noteToolInJournal({
          ...activeState,
          turnArgChars,
          seq: activeState.seq + 1,
          items: [...activeState.items, { kind: "tool", id, turnId: t.id ? e.turnId ?? s.activeTurnId : undefined, name: t.name, args: "", readOnly: t.readOnly, resolvedName: t.resolvedName, capabilityId: t.capabilityId, status: "running", startedAt: Date.now(), argChars: t.argChars || undefined, argsPreview: t.argsPreview || undefined, parentId: t.parentId, subagentProgress: SUBAGENT_PROGRESS_TOOLS.has(t.name) ? freshSubagentProgress() : undefined }],
        }, id, false, undefined, { attemptId: t.attemptId, parentId: t.parentId, partial: true });
      }
      const settled = t.parentId ? s : settleCurrentAssistant(s);
      const id = t.id || `tool${s.seq}`;
      const idx = settled.items.findIndex((it) => it.kind === "tool" && it.id === id);
      if (idx >= 0) {
        const next = [...settled.items];
        const it = next[idx];
        if (it.kind === "tool") {
          const args = t.args ? t.args : it.args;
          const fileDiff = fileDiffFromWire(t);
          const summary = summarizeFileDiff(fileDiff) || summarize(t.name, args) || (t.name === it.name && args === it.args ? it.summary : undefined);
          next[idx] = { ...it, name: t.name, args, readOnly: t.readOnly, resolvedName: t.resolvedName ?? it.resolvedName, capabilityId: t.capabilityId ?? it.capabilityId, profile: t.profile ?? it.profile, summary, fileDiff, argChars: undefined, argsPreview: undefined, isShell: it.isShell || t.name === "bash" || id.startsWith("shell-"), execution: t.execution ?? it.execution, subagentProgress: it.subagentProgress ?? (SUBAGENT_PROGRESS_TOOLS.has(t.name) ? freshSubagentProgress() : undefined) };
        }
        const subagentLiveProgress = t.parentId
          ? touchSubagentParent(next, t.parentId, settled.subagentLiveProgress)
          : settled.subagentLiveProgress;
        return { ...settled, items: next, subagentLiveProgress };
      }
      const args = t.args ?? "";
      const fileDiff = fileDiffFromWire(t);
      const created: ToolItem = { kind: "tool", id, turnId: t.id ? e.turnId ?? s.activeTurnId : undefined, name: t.name, args, readOnly: t.readOnly, resolvedName: t.resolvedName, capabilityId: t.capabilityId, status: "running", startedAt: Date.now(), summary: summarizeFileDiff(fileDiff) || summarize(t.name, args), fileDiff, isShell: t.name === "bash" || id.startsWith("shell-"), execution: t.execution, parentId: t.parentId, profile: t.profile, subagentProgress: SUBAGENT_PROGRESS_TOOLS.has(t.name) ? freshSubagentProgress() : undefined };
      const items = [...settled.items, created];
      // A sub-agent call nested under a task card refreshes that card's
      // recent activity and switches its phase to "tool".
      const subagentLiveProgress = t.parentId
        ? touchSubagentParent(items, t.parentId, settled.subagentLiveProgress)
        : settled.subagentLiveProgress;
      return { ...settled, seq: settled.seq + 1, items, subagentLiveProgress };
    }
    case "tool_result_preview": case "tool_result": {
      const t = e.tool;
      if (!t) return s;
      const next = [...s.items];
      let idx = t.id ? next.findIndex((it) => it.kind === "tool" && it.id === t.id) : -1;
      if (idx < 0) {
        for (let i = next.length - 1; i >= 0; i--) {
          const it = next[i];
          if (it.kind === "tool" && it.status === "running") { idx = i; break; }
        }
      }
      if (idx >= 0) {
        const it = next[idx];
        if (it.kind === "tool") {
          // Compaction keeps the collapsed subject and image paths. Full details load on demand.
          const existing = it;
          const summary = t.err ? undefined : existing.summary || summarize(existing.name, existing.args, t.output);
          // tl2056: a result the host could not confirm (runState="unknown" —
          // the call finished but the settle confirmation never arrived) must
          // not read as a plain success. Sub-agent group cards keep their
          // precise progress semantics below.
          const resultUnverified = !t.err && t.runState === "unknown" && !existing.subagentProgress;
          let status: ToolStatus = t.err ? "error" : resultUnverified ? "unverified" : "done";
          if (existing.subagentProgress) {
            // A terminal progress phase keeps its precise semantics (a
            // cancelled child stays stopped even when the aggregate result
            // carries an error). Beyond that, the call's own result is
            // authoritative: a run_in_background dispatch returned a job id
            // and the child keeps working, so its card still settles only
            // from the terminal progress event; a foreground dispatch BLOCKS
            // until the child finishes — the backend emits exactly one
            // terminal progress event before this result, but a dropped or
            // reordered event can no longer strand the card as "running"
            // forever (任务 533: the completed-children-stuck-in-running
            // screenshot). Group cards included: parallel_tasks has no
            // background form, and a foreground fleet's aggregate result
            // means every child already finished. The rule still never
            // infers group completion from the children observed so far —
            // only the group's own result/terminal settles it.
            if (isTerminalSubagentPhase(existing.subagentProgress.phase)) {
              status = terminalStatusOf(existing.subagentProgress.phase);
            } else if (isBackgroundSubagentDispatch(existing.name, existing.args)) {
              status = "running";
            } else {
              status = t.err ? "error" : "done";
            }
          }
          next[idx] = {
            ...existing,
            readOnly: t.readOnly,
            resolvedName: t.resolvedName ?? existing.resolvedName,
            capabilityId: t.capabilityId ?? existing.capabilityId,
            heartbeatReceipt: e.kind === "tool_result" && !preserveToolPayloads && !s.meta?.remote && status === "done"
              ? liveHeartbeatReceipt(existing, t) : undefined,
            status,
            output: t.output,
            error: t.err,
            truncated: t.truncated,
            durationMs: t.durationMs,
            summary,
            isShell: existing.isShell || existing.name === "bash" || t.name === "bash",
            execution: t.execution ?? existing.execution,
            subagentOutcome: t.subagentRef || t.subagentStatus
              ? [t.subagentRef, t.subagentStatus, t.subagentErrorCode, t.subagentRetryable] as const
              : existing.subagentOutcome,
          };
        }
      }
      // A nested result refreshes its sub-agent parent's recent activity.
      const subagentLiveProgress = t.parentId
        ? touchSubagentParent(next, t.parentId, s.subagentLiveProgress)
        : s.subagentLiveProgress;
      const items = preserveToolPayloads ? next : compactArchivedToolItems(next);
      return withRunningChecks(attachWebSearchOutput({ ...s, items, subagentLiveProgress }, t.name, t.output, t.err, idx >= 0 && next[idx]?.kind === "tool" ? next[idx].id : t.id));
    }
    case "tool_progress": {
      const t = e.tool;
      if (!t?.id) return s;
      // Reserved sub-agent progress channels update the card's in-memory
      // preview; they never touch tool.output or the parent's live stream.
      if (isSubagentProgressName(t.name)) {
        return applySubagentProgress(s, t);
      }
      const idx = s.items.findIndex((it) => it.kind === "tool" && it.id === t.id);
      if (idx < 0) return s;
      const next = [...s.items];
      const it = next[idx];
      if (it.kind === "tool") next[idx] = { ...it, output: (it.output ?? "") + (t.output ?? ""), verifying: it.verifying || (t.verifying && it.status === "running") };
      // Streaming output of a sub-agent's real tool refreshes its card.
      const subagentLiveProgress = t.parentId
        ? touchSubagentParent(next, t.parentId, s.subagentLiveProgress)
        : s.subagentLiveProgress;
      return withRunningChecks({ ...s, items: next, subagentLiveProgress });
    }
    case "usage": {
      if (!countsTowardCurrentTurn(s)) return s;
      const updateContextGauge = updatesContextGauge(e.usage);
      // Only executor usage belongs to the foreground model stream. Planner,
      // subagent, and auxiliary usage still contributes to session totals and
      // usageSeq, but must not close or inflate the executor TPS interval.
      const settled = updateContextGauge ? endTurnModelActivity(s, Date.now(), true) : s;
      const hasRequestCompletion = (e.usage?.contextCompletionTokens ?? 0) > 0;
      const requestModelMs = updateContextGauge ? (settled.pendingRequestModelMs ?? 0) : 0;
      const requestTokens = updateContextGauge ? (hasRequestCompletion ? (e.usage?.contextCompletionTokens ?? 0) : (e.usage?.completionTokens ?? 0)) : 0;
      const lastRequestTps = updateContextGauge ? (requestTokens > 0 && requestModelMs >= 500 ? requestTokens / (requestModelMs / 1000) : null) : s.lastRequestTps;
      // Context* is the latest sampling attempt; other token fields are billable aggregates.
      // tl1726: `context.used` is NOT rewritten here anymore. The usage-event
      // prompt figure is a different caliber from the authoritative gauge
      // (ContextSnapshot = what the next request sends, observed-anchor aware),
      // and locally overwriting it made the reducer race the per-usage
      // ContextUsageForTab refetch below (two windows could disagree mid-turn).
      // The gauge reads only the authoritative snapshot; the usage event still
      // bumps usageSeq, which is what triggers that refetch.
      const turnTokens = settled.turnTokens + (e.usage?.completionTokens ?? 0);
      // 任务 1137: prompt-side accumulation on the same event chain as
      // turnTokens; prompt 口径与 usageTotalTokens 的推导同式
      // (promptTokens 优先，缺省时 cacheHit+cacheMiss)。
      const turnInputTokens = settled.turnInputTokens + (e.usage
        ? (e.usage.promptTokens || (e.usage.cacheHitTokens + e.usage.cacheMissTokens))
        : 0);
      const turnOutputTokens = updateContextGauge
        ? settled.turnOutputTokens + (e.usage?.completionTokens ?? 0)
        : settled.turnOutputTokens;
      const turnOutputCharsAtUsage = updateContextGauge
        ? (settled.live?.text.length ?? 0) + (settled.live?.reasoning.length ?? 0)
        : settled.turnOutputCharsAtUsage;
      const turnOutputEstAtUsage = updateContextGauge
        ? estimateRawTokensFromText(settled.live?.text ?? "") + estimateRawTokensFromText(settled.live?.reasoning ?? "")
        : settled.turnOutputEstAtUsage;
      const turnOutputEstimated = updateContextGauge
        ? settled.turnOutputEstimated || Boolean(e.usage?.estimated)
        : settled.turnOutputEstimated;
      const usageTokens = usageTotalTokens(e.usage);
      const turnTotalTokens = settled.turnTotalTokens + usageTokens;
      const sessionTokens = settled.sessionTokens + usageTokens;
      const usageCost = e.usage?.cost ?? e.usage?.costUsd ?? 0;
      const turnCostByCurrency = accumulateTurnCost(settled.turnCostByCurrency, e.usage, settled.sessionCurrency);
      const turnCost = sumTurnCostBuckets(turnCostByCurrency);
      const turnRateBand = mergeRateBand(settled.turnRateBand, e.usage?.costQuote?.rateBand);
      const usageCurrency = e.usage?.currencyCode || e.usage?.currency || e.usage?.costQuote?.selected?.currency;
      const sameSessionCurrency =
        !usageCurrency ||
        settled.sessionCost <= 0 ||
        normalizeTurnCurrencyCode(usageCurrency) === normalizeTurnCurrencyCode(settled.sessionCurrency);
      const sessionCost = sameSessionCurrency ? settled.sessionCost + usageCost : settled.sessionCost;
      const sessionCurrency = (sameSessionCurrency && usageCurrency) || settled.sessionCurrency || "¥";
      const usage = updateContextGauge ? e.usage : settled.usage;
      // The completed round's usage now accounts for the streamed tool-call
      // arguments, so drop the live estimate rather than double-count it.
      return { ...settled, usage, context: { ...settled.context, sessionTokens }, turnTokens, turnInputTokens, turnOutputTokens, turnOutputCharsAtUsage, turnOutputEstAtUsage, turnOutputEstimated, turnTotalTokens, turnCost, turnCostByCurrency, turnRateBand, turnArgChars: updateContextGauge ? 0 : settled.turnArgChars, sessionTokens, sessionCost, sessionCurrency, usageSeq: settled.usageSeq + 1, lastRequestTps, pendingRequestModelMs: updateContextGauge ? undefined : settled.pendingRequestModelMs };
    }
    case "read_status":
      return applyReadStatusEvent(s, e);
    case "notice": {
      // tl1303 防风暴: inside a merged unapplied-steer flush the backend emits
      // ONE counted user notice plus per-item restore-only signals (their
      // ItemID drives the durable-inbox uncertain/resendable parking on the
      // Go side). The restore signal's facts already live in the counted
      // notice, so it must not render a second warning per item; failing open
      // keeps older backends' per-item warnings visible.
      if (e.code === "unapplied_steer" && e.detail === "unapplied_steer:restore-only") return s;
      // tl1588: 压缩回合兼容窗内的内部状态（预填充/中断/续轮/恢复提示/压缩
      // 等待/流中断）不逐条落 notice 行刷 transcript，改沉淀为压缩卡详情区；
      // 窗口外逐字不变。streamInterruptNoticeShown 的去重闸照常落（窗口内
      // diverts 也算「已展示」，防止 turn_done 再补一条完整句）。
      const diverted = divertNoticeToEpisode(s, e.text ?? "", e.detail, e.code);
      if (diverted) return e.code?.startsWith("stream_interrupted_") ? { ...diverted, streamInterruptNoticeShown: true } : diverted;
      // tl1645: the header_wait_light line is a ROUND-level wait status
      // ("request sent, waiting for the model"), not a mid-turn event — it
      // reads as a prefix of the current turn's output. Appending it tail-first
      // slotted it UNDER the streaming reasoning block (user 20261116 15:33:
      // 「思考中…」above, the wait line below). Insert it before the current
      // turn's assistant block instead: wait notice → thinking → answer text.
      // Fall back to the plain append when no assistant item exists yet
      // (identical to the legacy order, zero regression for plain turns).
      if (e.code === "header_wait_light") {
        const built = appendNoticeItem(s.items, s.seq, `n${s.seq}`, e.level ?? "info", e.text ?? "", e.detail, e.code, e.decisionReceipt, e.emittedAt ?? Date.now(), e.suggestion);
        if (built.items.length === s.items.length) return { ...s, running: s.turnActive ? s.running : false, seq: built.seq };
        const notice = built.items[built.items.length - 1];
        const at = headerWaitNoticeInsertIndex(s.items);
        const items = at >= 0 ? [...s.items.slice(0, at), notice, ...s.items.slice(at)] : built.items;
        return { ...s, running: s.turnActive ? s.running : false, seq: built.seq, items };
      }
      const appended = appendNoticeToState(s, e.level ?? "info", e.text ?? "", e.detail, e.code, e.decisionReceipt, e.emittedAt ?? Date.now(), e.suggestion);
      // tl2443: write-authority heal 互斥——绿（write_authority_auto_recovered）
      // 到达即撤回未遂红（session_write_authority_stale），杜绝红绿双横幅同刻
      // 并存矛盾；对偶契约与多红一绿语义见 retractStaleWriteAuthorityForRecovery。
      const retractedItems = retractStaleWriteAuthorityForRecovery(appended.items, e.code);
      const next = retractedItems === appended.items ? appended : { ...appended, items: retractedItems };
      // tl2056r2: two backend anchors land here —
      //   R2-2 fired (tool_settle_watchdog): card-targeted unknown→unverified
      //   flip (the stuck card leaves its running spinner);
      //   R2-1 release (tool_settle_fence_released): turn-level 共面翻态 with
      //   the live-turn guard inside.
      // The notice item appended above survives both flips' items.map.
      const cardFlipped = maybeApplySettleWatchdogCardFlip(next, e.code, e.detail);
      const fenceReleased = maybeApplyFenceReleasedFlip(cardFlipped, e.code);
      return e.code?.startsWith("stream_interrupted_") ? { ...next, streamInterruptNoticeShown: true } : fenceReleased;
    }
    case "context_maintenance": {
      const m = e.maintenance;
      if (!m || m.status === "noop") return s;
      if (!isNewMaintenanceOperation(s.seenMaintenanceOps, m.operationId)) return s;
      // tl1588: 压缩回合兼容窗内的维护回执（摘要未形成短视图/已裁剪上下文
      // 视图/摘要未完成）沉淀为压缩卡详情；applied+truncate 是裁剪兜底，
      // 卡上出一条人话 rescue 行（验收③）。operationId 去重照常记账。
      // tl2157: the summary receipt is the pass-failure's SECOND authoritative
      // signal — the same millisecond the failed Done emits (20261210 08:39
      // 现场：两事件同毫秒)。Either signal alone must converge the pending
      // card; when the Done is lost (both incidents' actual shape — the Done
      // never applied), the receipt still flips it, so the card cannot keep
      // ticking「压缩中」on a dead pass (双真相源收口). Judgment mirrors the
      // backend's own lanes: action=summary + foldInstalled=false = THIS pass
      // died with nothing installed; foldInstalled=true is the task-303
      // refresh-only leg (compaction kept, retryable) — the card stays. A
      // Done that landed first makes this a no-op: no pending card remains,
      // and the flow falls through to the note/notice legs unchanged.
      if ((m.status === "failed" || m.status === "blocked") && m.action === "summary" && m.foldInstalled === false) {
        const idx = [...s.items].reverse().findIndex((it) => it.kind === "compaction" && it.pending);
        if (idx >= 0) {
          const at = s.items.length - 1 - idx;
          const cur = s.items[at] as Extract<Item, { kind: "compaction" }>;
          const failedCard: Item = { kind: "compaction", id: cur.id, pending: false, failed: true, attempt: 0, reason: m.reason ?? "", trigger: cur.trigger, messages: 0, summary: "", archive: "", pass: cur.pass, done: cur.done, total: cur.total, segments: cur.segments, foldInstalled: m.foldInstalled, ...(cur.createdAt ? { createdAt: cur.createdAt } : {}), ...(cur.episodeNotes?.length ? { episodeNotes: cur.episodeNotes } : {}) };
          reportFrontendLog("compaction", "maintenance receipt flipped pending card to failed", `status=${m.status} action=${m.action ?? "?"} pass=${cur.pass ?? "?"} done=${cur.done ?? "?"}/${cur.total ?? "?"} reason=${(m.reason ?? "").slice(0, 80)}`, "warn");
          return { ...s, running: s.turnActive ? s.running : false, seq: s.seq + 1, items: s.items.map((it, i) => (i === at ? failedCard : it)), seenMaintenanceOps: rememberMaintenanceOperation(s.seenMaintenanceOps, m.operationId) };
        }
      }
      if (episodeSinkOpen(s)) {
        const rescued = isTrimRescueMaintenance(m.status, m.action);
        const divertedMaintenance = appendEpisodeNoteToState(s, {
          at: Date.now(),
          label: formatContextMaintenanceNotice(m, t),
          ...(m.reason ? { detail: m.reason } : {}),
          ...(rescued ? { rescue: "trim" as const } : {}),
        });
        if (divertedMaintenance) {
          return { ...divertedMaintenance, seenMaintenanceOps: rememberMaintenanceOperation(s.seenMaintenanceOps, m.operationId) };
        }
      }
      // Task 633: a failed refresh with the fold kept is a safe state (compaction
      // live, refresh retryable) — informational, not a warning.
      const level = m.status === "failed" && !m.foldInstalled ? "warn" : "info";
      const next = appendNoticeToState(s, level, formatContextMaintenanceNotice(m, t), m.reason);
      return { ...next, seenMaintenanceOps: rememberMaintenanceOperation(s.seenMaintenanceOps, m.operationId) };
    }
    case "phase":
      return { ...s, seq: s.seq + 1, items: [...s.items, { kind: "phase", id: `p${s.seq}`, text: e.text ?? "" }] };
    case "compaction_started": {
      // 任务 867: a retry after a failed pass reuses that pass's card — the
      // transcript shows one evolving attempt per episode instead of stacking
      // a fresh pending card under every failure.
      // 任务 1021: a pressure episode over a very large transcript runs several
      // back-to-back passes (the ladder plus follow-up Prepare rounds), and a
      // pass's Started can arrive BEFORE the previous pass's Done lands
      // (rounds alternate mid-ladder). Every Started carries its 1-based pass
      // number; a NEW pass reuses the previous card whenever the event flow
      // says it continues (higher pass number, or a pass-less legacy sender
      // after any previous card), so「正在压缩」never stacks under a stale
      //「上下文已压缩」. A pass 1 with a tracked session counter > 1 opens a
      // fresh session (backend closed the previous one): a fresh terminal
      // card stays terminal, a failed card restarts per 任务 867.
      const c = e.compaction;
      const tracked = c?.pass !== undefined && c.pass > 0;
      const pass = tracked ? c!.pass! : 1;
      const continuesSession = tracked
        ? pass > s.compactionSessionPass
        : s.items.some((it) => it.kind === "compaction");
      // tl1648: a RESOLVED (terminal ok) card is never reused — reuse rewrote
      // the previous pass's success in place, so three successful compactions
      // (the 20261116 13:07/13:35/14:04 run) left zero trace once the 14:45
      // failure flipped the same card. Failed cards keep 任务 867's same-card
      // retry semantics; pending cards keep 任务 1021's multi-pass semantics.
      const idx = [...s.items].reverse().findIndex((it) => {
        if (it.kind !== "compaction") return false;
        const card = it as Extract<Item, { kind: "compaction" }>;
        if (!card.pending && card.failed !== true) return false;
        return continuesSession || !card.pending;
      });
      if (idx >= 0) {
        const at = s.items.length - 1 - idx;
        const cur = s.items[at] as Extract<Item, { kind: "compaction" }>;
        // 任务 867: a failed card restarts on the SAME card keeping its
        // attempt counter (the retry's ok outcome clears it); a terminal card
        // this pass continues restarts it clean with the new round number.
        // 任务 1021: a legacy sender (no pass numbers, so the session
        // bookkeeping is inert) keeps 867's historical clearing semantics.
        const failed = cur.failed === true && tracked;
        // tl1648: the failure facts describe the PREVIOUS pass — a restart
        // means a new pass is running, so they clear unconditionally (the
        // next failed Done re-attaches fresh ones; attempt keeps 867's
        // tracked-retry counter semantics).
        // tl2126 (Q2): a reconcile-synthesized Started carries the live
        // readout so a tab that missed the pass's opening comes back with
        // real progress (and the 段进度悬浮卡) instead of a bare spinner.
        // A backend-emitted Started carries none of these — the fields below
        // collapse to the historical zeros and nothing changes.
        // tl2370: stage/stats/sessionStats 替换语义——后端直发的 Started 不带这些
        // 字段（undefined）=新 pass 计数清零；tl2126 reconcile 合成的 Started 预载
        // 同一读数，切标签回来恢复相同进度。
        const restarted: Item = { ...cur, pending: true, failed, attempt: failed ? cur.attempt : undefined, reason: failed ? cur.reason : undefined, foldInstalled: undefined, lastSuccessAt: undefined, errType: undefined, segments: c?.segments, messages: 0, summary: "", archive: "", done: c?.done ?? 0, total: c?.total ?? 0, tokens: c?.tokens ?? 0, tokensPerSec: c?.tokensPerSec ?? 0, startedAt: Date.now(), createdAt: Date.now(), pass, interimSummary: undefined, ...(c?.stats ? { stats: c.stats, sessionStats: c.sessionStats, stage: c.stage } : { stats: undefined, sessionStats: undefined, stage: undefined }), summaryTruncated: undefined };
        return { ...s, seq: s.seq + 1, compactionSessionOpen: true, compactionSessionPass: pass, items: s.items.map((it, i) => (i === at ? restarted : it)) };
      }
      // tl1687: a NEW pending card is a historical anchor — the pass runs
      // before the turn's output exists. When the turn's assistant bubble is
      // still the pre-created empty cursor (turn_started 预建气泡), tail
      // append renders the card BELOW thinking that actually began after
      // compaction completed (20261118 08:50 现场：压缩 26s 完成后新一轮思考
      // 渲染在压缩卡上方——时间顺序反了). Insert before the empty bubble so
      // the card anchors the turn; an assistant already streaming reasoning
      // keeps the tail order (its thinking genuinely began first).
      const lastIdx = s.items.length - 1;
      const last = s.items[lastIdx];
      const emptyLiveAssistant = !!last
        && last.kind === "assistant"
        && last.id === s.currentAssistant
        && !assistantHasContent(last, s.live?.id === last.id ? s.live : undefined);
      // tl2126 (Q2): the reconcile-synthesized Started pre-loads the live
      // readout (done/total/tokens/tps/segments) — the tab switch-back builds
      // the card already showing real progress; a backend-emitted Started
      // carries none of these and reads as the historical zero-state card.
      const card: Item = { kind: "compaction", id: `c${s.seq}`, pending: true, trigger: c?.trigger ?? "", messages: 0, summary: "", archive: "", done: c?.done ?? 0, total: c?.total ?? 0, tokens: c?.tokens ?? 0, tokensPerSec: c?.tokensPerSec ?? 0, ...(c?.segments?.length ? { segments: c.segments } : {}), ...(c?.stats ? { stats: c.stats, sessionStats: c.sessionStats, stage: c.stage } : {}), startedAt: Date.now(), createdAt: Date.now(), pass };
      const items = emptyLiveAssistant
        ? [...s.items.slice(0, lastIdx), card, ...s.items.slice(lastIdx)]
        : [...s.items, card];
      return { ...s, seq: s.seq + 1, compactionSessionOpen: true, compactionSessionPass: pass, items };
    }
    case "compaction_progress": {
      // 任务 556: live tokens/throughput + chunked-fold N/M on the pending
      // card. Bounded to ≤1 event/second by the backend throttle gate; a
      // progress event with no pending card (late arrival after Done/abort)
      // must be dropped — it would otherwise resurrect a stale readout.
      const c = e.compaction;
      if (!c) return s;
      const idx = [...s.items].reverse().findIndex((it) => it.kind === "compaction" && it.pending);
      // tl1637（tl556 复发诊断打点·证「到没到/写没写」）：入口与找卡结果一行
      // 同记，与 Go 侧 "compaction progress emit" 构成三态判读——Go 有 emit
      // 而本行缺席=wire 断；本行在而 readout 仍「估算中」=写入或渲染断。
      // 事件被后端节流 ≤1/s，频度合规。回收候裁。
      reportFrontendLog(
        "compaction",
        idx < 0 ? "progress received, no pending card (dropped)" : "progress received, pending card updated",
        `trigger=${c.trigger ?? ""} pass=${c.pass ?? "?"} tokens=${c.tokens ?? "?"} tps=${c.tokensPerSec ?? "?"} fold=${c.done ?? "?"}/${c.total ?? "?"}`,
      );
      if (idx < 0) return s;
      const at = s.items.length - 1 - idx;
      const cur = s.items[at] as Extract<Item, { kind: "compaction" }>;
      // tl2370: stage/stats/sessionStats 走替换语义（整包替换，重放事件不重复
      // 累加；缺字段保持现值——旧后端 progress 不抹掉已有读数）。
      const updated: Item = { ...cur, done: c.done ?? cur.done, total: c.total ?? cur.total, tokens: c.tokens ?? cur.tokens, tokensPerSec: c.tokensPerSec ?? cur.tokensPerSec, segments: c.segments ?? cur.segments, ...(c.stage !== undefined ? { stage: c.stage } : {}), ...(c.stats !== undefined ? { stats: c.stats } : {}), ...(c.sessionStats !== undefined ? { sessionStats: c.sessionStats } : {}), ...(c.pass && c.pass > 0 ? { pass: c.pass } : {}) };
      return { ...s, seq: s.seq + 1, items: s.items.map((it, i) => (i === at ? updated : it)) };
    }
    case "compaction_done": {
      const c = e.compaction;
      const idx = [...s.items].reverse().findIndex((it) => it.kind === "compaction" && it.pending);
      const at = idx < 0 ? -1 : s.items.length - 1 - idx;
      // 任务 1021: an ok pass of a MULTI-PASS compression session resolves only
      // ITSELF — a later pass is already in flight (its compaction_started
      // arrived with a higher pass number), and flipping to the「上下文已
      // 压缩」terminal state while it still runs is the misreport this task
      // fixes. The interim summary is stashed so the terminal card can surface
      // it once the session's last pass resolves; a legacy sender (no pass
      // number anywhere — session bookkeeping inert) keeps the historical
      // per-pass semantics.
      const tracked = c?.pass !== undefined && c.pass > 0;
      if (c?.outcome === "ok" && c.summary && tracked && s.compactionSessionOpen && c.pass! < s.compactionSessionPass) {
        if (at < 0) return s;
        const cur = s.items[at] as Extract<Item, { kind: "compaction" }>;
        const stillRunning: Item = { ...cur, pending: true, failed: false, attempt: undefined, reason: undefined, interimSummary: c.summary, messages: c.messages ?? cur.messages, trigger: c.trigger || cur.trigger, pass: s.compactionSessionPass };
        return { ...s, seq: s.seq + 1, items: s.items.map((it, i) => (i === at ? stillRunning : it)) };
      }
      // 任务 1021: the session's LAST ok pass resolves it. The terminal card
      // leads with the latest summary.
      const closesSession = c?.outcome === "ok" && (!tracked || c.pass! >= s.compactionSessionPass || !s.compactionSessionOpen);
      if (!c?.summary) {
        // 任务 867: a failed outcome stays on the transcript — the pass burned
        // its request while the watermark kept climbing, and the historical
        // silent card removal is exactly the blind spot this replaces. An
        // aborted outcome (planned skip, no request spent) keeps the legacy
        // drop-the-card behavior, as does a legacy sender with no outcome.
        // 任务 1021: a failed pass does not close its session — the retry
        // ladder re-runs and flips this SAME card back to pending, so the
        // session bookkeeping stays open until an ok pass lands.
        if (c?.outcome === "failed") {
          const prev = at < 0 ? undefined : (s.items[at] as Extract<Item, { kind: "compaction" }>);
          // tl1648: the card carries the fold/last-success facts so the user
          // can tell why the reading did not drop (foldInstalled=false) and
          // when compaction last succeeded (lastSuccessAt).
          // tl2157: the failed card keeps the pass's per-fragment facts —
          // segments/done/total inherit from the pending card it replaces, or
          // ride the Done itself (the backend attaches the sealed snapshot) —
          // so the 15/15 完成分段 stay visible after the flip instead of
          // vanishing with the pending state (信息不丢). errType feeds the
          // expandable err_type line. tokens/tokensPerSec deliberately do NOT
          // inherit: a dead pass has no live readout (TPS 清).
          // tl2370: 失败卡继承终值计数（Done 直带优先，回退 pending 卡现值）——
          // 「15/15 段完成、31 次发送、合并失败」读数与段数不混淆。
          const failedCard: Item = { kind: "compaction", id: at < 0 ? `c${s.seq}` : prev!.id, pending: false, failed: true, attempt: c.attempt ?? 0, reason: c.reason ?? "", trigger: c.trigger || prev?.trigger || "", messages: 0, summary: "", archive: "", pass: (c.pass && c.pass > 0 ? c.pass : undefined) ?? prev?.pass, foldInstalled: c.foldInstalled, lastSuccessAt: c.lastSuccessAt || undefined, errType: c.errType, done: prev?.done ?? c.done ?? 0, total: prev?.total ?? c.total ?? 0, segments: prev?.segments ?? c.segments, stats: c.stats ?? prev?.stats, sessionStats: c.sessionStats ?? prev?.sessionStats, stage: undefined, ...(prev?.createdAt ? { createdAt: prev.createdAt } : {}), ...(prev?.episodeNotes?.length ? { episodeNotes: prev.episodeNotes } : {}) };
          const items = at < 0 ? [...s.items, failedCard] : s.items.map((it, i) => (i === at ? failedCard : it));
          return { ...s, running: s.turnActive ? s.running : false, seq: s.seq + 1, items };
        }
        // tl1588: aborted/planned-skip 落卡路径——卡上已沉淀的内部状态若随卡
        // 摘除会凭空丢失（分流后不再有 notice 行兜底），回灌一条合并 notice
        // 保底：rescue 行人话为正文、逐条状态进 detail。无沉淀时维持原样。
        // tl2216 R2 A（前端半）：烧了摘要请求的 abort（Go 侧 emitCompactionAbortedReason
        // 随 Done 携带 reason）不再是零痕迹静默摘卡——回灌一条 warn notice，
        // 正文=本地化原因（closed-class 精确匹配/未知原文保留，与失败卡同一
        // localizedCompactionFailureReason 契约），detail=reason 技术串原文。
        // 进度徽章与 pending 读数随卡摘除同笔归位（compactionOverride 读
        // items，卡不在即归位）——「失败候选预览必撤 + 徽章不滞留」闭环。
        // planned-skip（无 reason 的 aborted）保持原样零打扰。
        const dropped = at < 0 ? undefined : (s.items[at] as Extract<Item, { kind: "compaction" }>);
        const abortReason = c?.reason ?? "";
        if (abortReason) {
          const reasonNotice: Item = { kind: "notice", id: `n${s.seq}`, level: "warn", text: t("compaction.abortedNotice", { reason: localizedCompactionFailureReason(t, abortReason) }), detail: abortReason };
          const flushed = dropped?.episodeNotes?.length ? { kind: "notice" as const, id: `n${s.seq + 1}`, level: "info" as const, text: episodeRescueLine(dropped.episodeNotes, t) || t("compaction.episodeNotes", { n: dropped.episodeNotes.length }), detail: dropped.episodeNotes.map((note) => note.label).join("\n") } : undefined;
          const items = [...s.items.filter((_, i) => i !== at), reasonNotice, ...(flushed ? [flushed] : [])];
          return { ...s, running: s.turnActive ? s.running : false, compactionSessionOpen: false, compactionSessionPass: 0, seq: flushed ? s.seq + 2 : s.seq + 1, items };
        }
        if (dropped?.episodeNotes?.length) {
          const notes = dropped.episodeNotes;
          const flushText = episodeRescueLine(notes, t) || t("compaction.episodeNotes", { n: notes.length });
          const flushed: Item = { kind: "notice", id: `n${s.seq}`, level: "info", text: flushText, detail: notes.map((note) => note.label).join("\n") };
          const items = [...s.items.filter((_, i) => i !== at), flushed];
          return { ...s, running: s.turnActive ? s.running : false, compactionSessionOpen: false, compactionSessionPass: 0, seq: s.seq + 1, items };
        }
        const items = at < 0 ? s.items : s.items.filter((_, i) => i !== at);
        return { ...s, running: s.turnActive ? s.running : false, compactionSessionOpen: false, compactionSessionPass: 0, items };
      }
      const cur = at < 0 ? undefined : (s.items[at] as Extract<Item, { kind: "compaction" }>);
      // 任务 1021: the terminal card surfaces the session's final summary; a
      // last pass that produced no summary (defensive) falls back to the
      // interim one stashed by the previous pass, so the resolved card never
      // reads as empty after a multi-pass session. The pass metadata prefers
      // the DONE event's number (authoritative close) over a legacy 0.
      const pass = c.pass && c.pass > 0 ? c.pass : undefined;
      const summary = c.summary || cur?.interimSummary || "";
      // tl1588: 终局卡继承本回合沉淀的内部状态详情——「可展开详情区」在压缩
      // 结束后仍然可查（验收②），不是随 pending 态一起蒸发。
      // tl1689: the terminal card inherits the pending card's last live
      // readout (tokens/tps — the seal frame's final figures when the backend
      // seals) plus the started→ended span, so the hover metrics card states
      // 耗时/平均吞吐/折叠消息/摘要输出 after resolution. Hydrated cards carry
      // none of these (in-memory convention); the hover shows only rows with
      // data — no zero-value noise.
      // tl2370: 终局卡携带 Done 直带的终值计数（本 pass + 整次累计）与摘要
      // 完整性判定（summaryTruncated →「摘要缺尾」行）。
      const filled: Item = { kind: "compaction", id: at < 0 ? `c${s.seq}` : cur!.id, pending: false, trigger: c.trigger || cur?.trigger || "", messages: c.messages || cur?.messages || 0, summary, archive: c.archive ?? "", pass, tokens: cur?.tokens ?? 0, tokensPerSec: cur?.tokensPerSec ?? 0, sourceTokens: c.sourceTokens ?? 0, projectionTokens: c.projectionTokens ?? 0, summaryHitTokens: c.summaryHitTokens ?? 0, summaryMissTokens: c.summaryMissTokens ?? 0, summaryOutputTokens: c.summaryOutputTokens ?? 0, durationMs: c.durationMs ?? 0, ...(c.stats ? { stats: c.stats } : cur?.stats ? { stats: cur.stats } : {}), ...(c.sessionStats ? { sessionStats: c.sessionStats } : cur?.sessionStats ? { sessionStats: cur.sessionStats } : {}), ...(c.summaryTruncated ? { summaryTruncated: true } : {}), ...(cur?.startedAt ? { startedAt: cur.startedAt } : {}), ...(cur?.createdAt ? { createdAt: cur.createdAt } : {}), endedAt: Date.now(), ...(cur?.episodeNotes?.length ? { episodeNotes: cur.episodeNotes } : {}) };
      const items = at < 0 ? [...s.items, filled] : s.items.map((it, i) => (i === at ? filled : it));
      return { ...s, running: s.turnActive ? s.running : false, seq: s.seq + 1, compactionSessionOpen: closesSession ? false : s.compactionSessionOpen, items };
    }
    case "steer":
      if (isHostRecoveryGuidance(e.text ?? "")) return s;
      // tl2256 R4 (B2 回执补身份)：回执气泡已在屏（K7 将拒）时先把事件的
      // messageId 补给它——按队列项号补身份后再去重，不能因「已显示」直接
      // 返回。历史前缀已按同一 id 显示（历史先到）时随补随折。无可补行时
      // 零变化，K7 语义不变。
      s = tagSteerNoticeMessageId(s, e.itemId, e.messageId);
      // Task 258: the receipt-time guidance_bubble already rendered this item;
      // the consume-time event must not double it.
      // tl1802: K7 幂等判定收拢到 surfaceAdmission（O(1) 查表，语义逐字节沿现状）。
      if (!judgeSteerNoticeArrival(s, e.itemId).admit) return s;
      // tl2256 R4 (B2 历史先到)：水合页 steer 行（SteerRows 透传 messageId）
      // 已按身份显示该补充——notice 角色同 id 在场即拒，不再追加第二份。
      // 宿主引导/未应用通知不带 steer 身份（无 messageId），不受影响。
      if (steerNoticeWithMessageIdRendered(s, e.messageId)) return s;
      // tl 1152: prefer the event's durable domain time when the backend
      // stamps one (same field user_input uses); steer emitters don't set it
      // yet, so emittedAt (backend emit clock) stays the live fallback — both
      // outrank the local processing clock, which a replay batch would
      // collapse every notice onto.
      return { ...s, seq: s.seq + 1, items: [...s.items, { kind: "notice", id: `s${s.seq}`, level: "info", text: `${STEER_NOTICE_PREFIX}${e.text ?? ""}`, inboxItemId: e.itemId, ...(e.messageId ? { messageId: e.messageId } : {}), createdAt: e.at ?? e.emittedAt ?? Date.now() }] };
    case "user_input": {
      // 任务580: a durable inbox item just became a NEW turn's input. The wire
      // protocol has no other user-message channel (composer submissions
      // render their row optimistically and never emit this kind), so without
      // appending here the transcript stays without the message until a
      // history reload — the 2026-10-07 "到达不渲染" report. Idempotent on
      // itemId: ClaimItem admits one turn per item and replays (mirror queue,
      // turn-event replay) carry the same id. The turn lifecycle itself
      // (running/timing) is turn_started's job, arriving right after.
      const text = e.text ?? "";
      if (!text.trim()) return s;
      // tl2256 K9（身份驱动，先于一切内容启发式）：带 durable messageId 的事件，
      // id 已在屏即拒（单键幂等）；id 不在屏即物化——同文不同 id 是不同消息
      // （重复 prompt），文本启发式在此形态会误杀，故带 id 时跳过下方的全部
      // 文本孪生判定（replayUserPageTwin / 前缀同文扫描）。无 messageId（旧 ledger
      // 重放 / desktop 直提 announce）逐字节走现状路径。
      if (!judgeDurableUserMessageArrival(s, e.messageId).admit) return s;
      // tl1802: K7 user 行幂等收拢到 surfaceAdmission（O(1) 查表，语义沿现状）。
      if (userInputRowWithItemIdRendered(s, e.itemId)) return s;
      // tl2216 G4: 重放方向同文互认——reset→history_replace 落页后，重放重灌该轮
      // user_input（带原 inboxItemId）会物化第二条 u<seq> 行（K7 对不带 inboxItemId
      // 的页面行永不命中）。方向反转折叠：页面尾邻同文 user 行即孪生，折此物化。
      // tl2256: 带 messageId 时跳过（K9 已裁决；此处文本孪生退化为无 id 旧数据兜底，
      // 见 surfaceAdmission 退役观察清单 6）。
      if (!e.messageId && replayUserPageTwin(s, text, e.itemId)) return s;
      // tl2256 R4 (B3 位置3 待确认早退)：带 messageId 的事件身份已裁决（K9
      // 放行 = 该消息的 user 面不在屏），不得再因 pendingUser 同文早退丢行——
      // 同文不同 id 是用户有意重复发送（1712 族钉），文本在此形态无裁决权。
      // 无 id（旧 ledger 重放 / 直提 announce）逐字节走现状。
      if (!e.messageId && s.pendingUser !== undefined && s.pendingUser === text) return s;
      // tl1712 (form-1): a no-itemId user_input event is ALWAYS a backend
      // direct-submission announce — the composer renders its row optimistically
      // and never emits this kind, and durable-inbox events carry an itemId.
      // When the hydrate prefix already drew the same persisted row (the injected
      // prompt landed on disk BEFORE the announce crossed the wire — the 包2016
      // restart scene, two identical "The app updated..." rows side by side),
      // appending again renders the SAME persisted message twice. Scoped to the
      // history prefix on purpose: same-text announces on the live tail (a
      // backend re-firing the same instruction) still each render, and a typed
      // duplicate in history is the user's own message, not this row's twin.
      // tl2256: 带 messageId 时跳过——同形态已由 K9 身份判定接管（前缀行带同一 id
      // 即拒；带不同 id 的同文前缀行是历史消息，文本扫描会误杀）。无 messageId 走现状。
      if (!e.itemId && !e.messageId) {
        const prefixEnd = Math.min(s.historyPrefixCount ?? 0, s.items.length);
        for (let i = 0; i < prefixEnd; i += 1) {
          const item = s.items[i];
          if (item.kind === "user" && item.text === text) return s;
        }
      }
      // 任务723: a receipt-time steer bubble (guidance_bubble / consume-time
      // steer, same inboxItemId) whose message just became THIS turn's input
      // must stop rendering as a full ↪ bubble — the user row below is the
      // entity now, and the older row downgrades to the collapsed
      // "sent · handled next turn" placeholder. Keyed by inboxItemId, never
      // by text (same text from different items is legal — 580 case 5).
      // tl1611: the same pairing also decides the user row's steer
      // provenance — the entity itself carries the ↪ mark (UserMessage), so a
      // steered message stays distinguishable from a typed one even after the
      // ↪ bubble above it collapsed. Follow-up items (no steer notice with
      // this id) keep the plain bubble.
      // 任务723: a receipt-time steer bubble (guidance_bubble / consume-time
      // steer, same inboxItemId) whose message just became THIS turn's input
      // must stop rendering as a full ↪ bubble — the user row below is the
      // entity now, and the older row downgrades to the collapsed
      // "sent · handled next turn" placeholder. Keyed by inboxItemId, never
      // by text (same text from different items is legal — 580 case 5).
      // tl2256 R2: 主键脱靶时按重建面兜底配对（steerConsumePairing——历史通道
      // steer 行无键，尾邻同文残迹判定；带键气泡不偷配、无 itemId 不入路径）。
      // tl1611: the same pairing also decides the user row's steer
      // provenance — the entity itself carries the ↪ mark (UserMessage), so a
      // steered message stays distinguishable from a typed one even after the
      // ↪ bubble above it collapsed. Follow-up items (no steer notice with
      // this id) keep the plain bubble.
      const steerPair = steerConsumePairing(s.items, e.itemId, text);
      const steerNoticeHit = steerPair.hit;
      const items = steerPair.hit
        ? s.items.map((item) => item.kind === "notice" && steerPair.deferIds.has(item.id) ? { ...item, steerDeferred: true } : item)
        : s.items;
      return {
        ...s,
        seq: s.seq + 1,
        // tl 1152: the bubble time is the message's durable send time (the
        // inbox item's enqueue wall clock, persisted in the turn-event ledger),
        // not the moment this event was processed. A next-morning replay batch
        // (seq-gap repair reprojecting overnight turns) used to stamp every
        // bubble with the replay instant — many rows sharing one "09:34" while
        // the transcript's own createdAt says 00:41/01:01. Older backends send
        // no `at`; Date.now() stays the fallback.
        items: [...items, { kind: "user", id: `u${s.seq}`, text, inboxItemId: e.itemId || undefined, createdAt: e.at ?? Date.now(), ...(steerNoticeHit ? { steerProvenance: true } : {}), ...(e.itemId ? {} : { hostAnnounced: true }), ...(e.mergedSegments ? { mergedSegments: e.mergedSegments } : {}), ...(e.messageId ? { messageId: e.messageId } : {}) }],
      };
    }
    case "approval_request": {
      if (s.cancelRequested) return s;
      // A delayed re-delivery of a prompt the user already answered locally
      // (clearApproval) must not resurrect it — no downstream snapshot is
      // guaranteed to ever reject it again (#6432 round 2).
      if (e.approval?.id !== undefined && e.approval.id === s.resolvedPromptId) return s;
      return beginPromptWait({
        ...s,
        activeTurnId: e.turnId ?? s.activeTurnId,
        approval: e.approval ? { ...e.approval, turnId: e.turnId ?? e.approval.turnId, runtimeEpoch: e.runtimeEpoch ?? e.approval.runtimeEpoch } : e.approval,
        // A replay of the SAME prompt (post-answer delayed delivery, or the
        // #6429 re-arm after activation) keeps the original arrival time; only
        // a genuinely new prompt id re-anchors it (#6432 reverse race).
        promptArrivedAt: e.approval?.id === s.promptArrivedId ? s.promptArrivedAt : promptEventClock(),
        promptArrivedId: e.approval?.id,
        pendingPrompt: true,
        running: true,
        turnActive: true,
        cancellable: true,
      });
    }
    case "ask_request": {
      // 任务461-P16: receipt first — every arrival (surfaced or dropped) must
      // leave the frontend-half trace, otherwise "never arrived" and
      // "arrived but swallowed" are indistinguishable in desktop.log.
      reportAskPanelReceipt(e);
      // Task 428 C1: the old blanket `cancelRequested → drop` turned a stale
      // cancel flag (Stop pressed earlier, turn kept running via steer/retry)
      // into a silent ask-panel swallow that left agent and user blocked on
      // each other for the whole prompt timeout. judgeAskArrival keeps the
      // drop only where it is provably right (the prompt was already answered
      // locally, or the turn really settled after a cancel) and otherwise
      // surfaces the prompt, clearing the residue so later prompt kinds are
      // not swallowed by the same stale flag.
      const verdict = judgeAskArrival(
        { cancelRequested: s.cancelRequested, turnLive: s.running || s.turnActive, resolvedPromptId: s.resolvedPromptId },
        e.ask?.id,
      );
      reportAskPanelVerdict(verdict, s, e);
      if (verdict.action === "drop") return s;
      const base = verdict.clearCancelResidue ? { ...s, cancelRequested: false } : s;
      return beginPromptWait({
        ...base,
        activeTurnId: e.turnId ?? base.activeTurnId,
        ask: e.ask ? { ...e.ask, turnId: e.turnId ?? e.ask.turnId, runtimeEpoch: e.runtimeEpoch ?? e.ask.runtimeEpoch } : e.ask,
        promptArrivedAt: e.ask?.id === base.promptArrivedId ? base.promptArrivedAt : promptEventClock(),
        promptArrivedId: e.ask?.id,
        pendingPrompt: true,
        running: true,
        turnActive: true,
        cancellable: true,
      });
    }
    case "mcp_interaction": {
      // 任务496片3（469 遗留③）：此处曾保留 428 之前的旧样式
      // `cancelRequested → 整体丢弃`——stale cancel 旗（Stop 后 turn 经
      // steer/恢复继续跑）会把后续每一张 mcp 核实卡静默吞掉，agent 与用户
      // 双向干等到超时。与 ask 分支共用 judgeAskArrival 同一份判定：已处置
      // 墓碑优先，残留 + turn 存活 → 照常弹出并清残留，turn 落定后的迟到
      // 重放维持丢弃（僵尸卡不复活）。
      const verdict = judgeAskArrival(
        { cancelRequested: s.cancelRequested, turnLive: s.running || s.turnActive, resolvedPromptId: s.resolvedPromptId },
        e.mcpInteraction?.id,
      );
      reportAskPanelVerdict(verdict, s, e, e.mcpInteraction?.id);
      if (verdict.action === "drop") return s;
      const base = verdict.clearCancelResidue ? { ...s, cancelRequested: false } : s;
      return beginPromptWait({
        ...base,
        activeTurnId: e.turnId ?? base.activeTurnId,
        mcpInteraction: e.mcpInteraction ? { ...e.mcpInteraction, turnId: e.turnId ?? e.mcpInteraction.turnId, runtimeEpoch: e.runtimeEpoch ?? e.mcpInteraction.runtimeEpoch } : e.mcpInteraction,
        promptArrivedAt: e.mcpInteraction?.id === base.promptArrivedId ? base.promptArrivedAt : promptEventClock(),
        promptArrivedId: e.mcpInteraction?.id,
        pendingPrompt: true,
        running: true,
        turnActive: true,
        cancellable: true,
      });
    }
    case "guardian_assessment": {
      if (!e.guardian) return s;
      const level = e.guardian.outcome === "deny" ? "warn" : "info";
      return { ...s, seq: s.seq + 1, items: [...s.items, { kind: "notice", id: `g${s.seq}`, level, text: formatGuardianAssessmentNotice(e.guardian) }] };
    }
    case "turn_done": {
      s = { ...s, readStatuses: undefined, readStatusClosed: true };
      const now = Date.now();
      s = snapshotCompletedTurnTelemetry(s, now);
      const workDurationMs = s.turnDoneAt ? Math.max(1, s.turnDoneAt - s.turnStartAt - (s.lastTurnWaitAccumMs ?? 0)) : undefined;
      const completedItems = removeEmptyAssistantItems(s.items.map((it) => {
        if (it.kind === "assistant") {
          const completedLive = s.live?.id === it.id ? completeLiveReasoning(s.live, now) : undefined;
          return {
            ...it,
            text: completedLive?.text ?? it.text,
            reasoning: completedLive?.reasoning ?? it.reasoning,
            streaming: false,
            reasoningComplete: completedLive?.reasoningComplete ?? it.reasoningComplete,
            reasoningDurationMs: liveReasoningDurationMs(completedLive) ?? it.reasoningDurationMs,
          };
        }
        if (it.kind === "tool" && it.status === "running" && !isActiveBackgroundSubagentTool(it)) return { ...it, status: "stopped" as const };
        return it;
      }));
      let lastAssistantIndex = -1;
      for (let i = completedItems.length - 1; i >= 0; i -= 1) {
        if (completedItems[i].kind === "user") break;
        if (completedItems[i].kind === "assistant") { lastAssistantIndex = i; break; }
      }
      // 任务 1137: 回合尾部信息带的 token/完成时刻快照，写在回合最后一个
      // assistant 条目上（与 workDurationMs 同一落点先例）。读数与状态栏
      // 同源：outputTokens = turnTokens（状态栏回合读数同字段），inputTokens
      // = turnInputTokens（usage 事件链累积），estimated = turnOutputEstimated。
      // 整回合零 usage（如本地失败轮）不写 turnUsage——信息带按无值降级。
      const turnUsageSnapshot = s.turnTokens > 0 || s.turnInputTokens > 0
        ? { inputTokens: s.turnInputTokens, outputTokens: s.turnTokens, ...(s.turnOutputEstimated ? { estimated: true } : {}) }
        : undefined;
      const finalized = completedItems.map((it, index) =>
        it.kind === "assistant" && index === lastAssistantIndex
          ? {
              ...it,
              workDurationMs: Math.max(it.workDurationMs ?? 0, workDurationMs ?? 0) || undefined,
              turnDoneAt: now,
              ...(turnUsageSnapshot ? { turnUsage: turnUsageSnapshot } : {}),
            }
          : it,
      );
      // A todo-only readiness card is retracted once the turn's own items
      // show an all-complete todo list (the panel is already green).
      const todoGapResolved = !e.err && latestTodosAllComplete(finalized);
      let items: Item[] = finalized;
      if (s.deliveryRecoveryActive && !e.err) {
        items = finalized.filter((item) => item.kind !== "notice" || item.variant !== "delivery");
      } else if (todoGapResolved) {
        items = finalized.filter((item) => item.kind !== "notice" || item.variant !== "delivery" || !todoOnlyMissing(item.missing));
      }
      if (e.outcome === "incomplete_read") {
        items = upsertReadPause(items, e.readPause, `read-pause-${e.turnId ?? s.seq}`);
      } else if (e.outcome === "final_readiness") {
        const previous = items.map((item) => item.kind === "notice" && item.variant === "delivery"
          ? { ...item, action: undefined }
          : item);
        items = [...previous, {
          kind: "notice",
          id: `e${s.seq}`,
          level: "info",
          variant: "delivery",
          title: t("notice.deliveryIncompleteTitle"),
          text: t("notice.deliveryIncompleteBody"),
          detail: deliveryReadinessDetail(e.readiness, e.err),
          action: "continue_delivery",
          missing: readinessMissingIds(e.readiness),
        }];
      } else if (e.outcome === "recovery_paused") {
        // Informational pause — not a send failure. Composer is immediately free.
        items = [...finalized, {
          kind: "notice",
          id: `e${s.seq}`,
          level: "info",
          title: t("notice.recoveryPausedTitle"),
          text: t("notice.recoveryPausedBody"),
        }];
      } else if (e.outcome === "completion_uncertain") {
        items = [...finalized, { kind: "notice", id: `e${s.seq}`, level: "info", title: t("notice.completionUncertainTitle"), text: t("notice.completionUncertainBody") }];
      } else if (e.status === "interrupted" || e.status === "recovery_required") {
        const interruptItems: Item[] = [{
          kind: "notice",
          id: `e${s.seq}`,
          level: "info",
          text: t("notice.cancelledTurnDisplay"),
        }];
        // A stop during a broken provider stream would otherwise look like an
        // unexplained silence; surface the last known failure reason (#9560).
        if (s.lastStreamInterrupt?.reason) {
          interruptItems.push({
            kind: "notice",
            id: `e${s.seq + 1}`,
            level: "warn",
            text: t("notice.streamInterruptReason", { reason: streamInterruptReasonText(s.lastStreamInterrupt.reason) }),
          });
        }
        // Task 340 (upstream #10778, fixes #10254): an interrupted or
        // recovery_required turn that carries a provider error must keep that
        // error visible - this branch used to emit only the generic
        // interrupted guidance and swallow e.err/e.detail entirely, so an
        // HTTP 402 quota failure read like an unexplained stop. A
        // cancellation (diagnostic.kind "cancelled") is a user stop, not a
        // failure, and a stream-interrupt notice already names its reason.
        if (e.err && e.diagnostic && e.diagnostic.kind !== "cancelled" && !s.streamInterruptNoticeShown) {
          interruptItems.push({
            kind: "notice",
            id: `e${s.seq + interruptItems.length}`,
            level: "warn",
            text: e.err,
            detail: e.detail,
          });
        }
        // tl1588: 压缩回合兼容窗内，中断族（中断说明/流中断原因/供应商错误）
        // 不逐条落 notice 行——三条正是现场「本轮已中断→回复被截断」刷屏的
        // 主体，改沉淀为压缩卡详情，卡上以一条人话 rescue 行说明中断兜底
        // （验收②③）。无卡（防御态）回落既有落行，内容不丢。
        if (episodeSinkOpen(s)) {
          const divertedInterrupt = divertItemsToEpisodeCard(finalized, (existing) => {
            let notes: CompactionEpisodeNote[] = [...existing];
            for (const item of interruptItems) {
              if (item.kind !== "notice") continue;
              notes = appendEpisodeNote(notes, {
                at: now,
                label: item.text,
                ...(item.detail ? { detail: item.detail } : {}),
                ...(item.text === t("notice.cancelledTurnDisplay") ? { rescue: "interrupt" as const } : {}),
              });
            }
            return notes;
          });
          items = divertedInterrupt ?? [...finalized, ...interruptItems];
        } else {
          items = [...finalized, ...interruptItems];
        }
      } else if (e.err && !s.streamInterruptNoticeShown) {
        // Task 372: if the retry loop gave up during this turn (the budget
        // window or the attempt cap refused another round), the error strip
        // must name the termination and offer the manual-continue cue
        // instead of reading like a silent crash. The raw provider error
        // stays in `detail`. Non-exhausted errors keep the original text.
        // Cancellations route through the interrupted branch above, and a
        // cancelled turn never carries an exhausted frame — no extra guard.
        const exhausted = Boolean(s.retry?.recovery?.budget_exhausted);
        const exhaustedLimit = s.retry?.recovery?.budget_limit || s.retry?.max || 0;
        items = [...finalized, exhausted && exhaustedLimit > 0
          ? { kind: "notice", id: `e${s.seq}`, level: "warn", text: t("notice.retryExhausted", { limit: exhaustedLimit }), detail: e.detail ?? e.err, action: "manual_continue" }
          : { kind: "notice", id: `e${s.seq}`, level: "warn", text: e.err, detail: e.detail }];
      }
      if (e.protocolRecovery?.id && e.status !== "interrupted" && !s.cancelRequested) {
        items = items.map(item => item.kind==="notice" && item.action==="recover_context" ? {...item,action:undefined} : item);
        items.push({kind:"notice",id:`e${s.seq}-protocol`,level:"info",code:"protocol_recovery",text:t("notice.protocolRecoveryBody"),action:"recover_context",recoveryId:e.protocolRecovery.id});
      }
      // Plan approval can arrive before turn_done on some Wails event paths.
      // Keep that gate visible instead of clearing the only UI that can answer it.
      const keepPlanApproval = s.approval?.tool === "exit_plan_mode";
      let next: State = {
        ...s,
        items: applyTurnCheckpoint(items, e.submissionId, e.checkpointTurn),
        live: undefined,
        streamAttemptJournal: undefined,
        running: keepPlanApproval,
        turnActive: keepPlanApproval,
        turnPhase: keepPlanApproval ? s.turnPhase : undefined,
        pendingPrompt: keepPlanApproval,
        ...clearedTurnStop,
        cancellable: keepPlanApproval,
        currentAssistant: undefined,
        assistantSegmentOrdinal: 0,
        activeTurnId: undefined,
        // Task 258 相4: remember which turn just finalized so a runtime
        // snapshot still reporting THAT turn as running reads as stale.
        lastTurnIdAtDone: e.turnId ?? s.activeTurnId ?? s.lastTurnIdAtDone,
        approval: keepPlanApproval ? s.approval : undefined,
        ask: undefined,
        mcpInteraction: undefined,
        deliveryRecoveryActive: false,
        turnLifecycleObservedAt: promptEventClock(),
        seq: s.seq + Math.max(items.length - finalized.length, 1),
        lastStreamInterrupt: undefined,
        streamInterruptNoticeShown: undefined,
        // Task 372: the retry strip is per-turn — clear it at turn end so a
        // recovered turn drops the "retrying" line (scope 3: recover →
        // downgrade/vanish) and an exhausted one leaves only the notice card.
        retry: undefined,
        // 任务1055-A1: same per-turn scope for the connecting label.
        connecting: undefined,
      };
      // Close user-wait unless the plan approval gate remains open.
      next = keepPlanApproval ? beginPromptWait(next, now) : endPromptWait(next, now);
      if (e.receipt || s.completionSummary) {
        const summary = mergeTurnResult(s.completionSummary, e.receipt, e.turnId, e.checkpointTurn);
        return withTurnResult(next, { ...summary, checking: false });
      }
      return next;
    }
    default: return s;
  }
}

export function reducer(s: State, a: Action): State {
  // tl2410：出口统一收口——「工作中」面在场时摘最后一个 user 分界之后的
  // completion 卡（详见 stripCompletionOnLiveFace）。挂在 reducer 顶层而非
  // applyEvent case 内：置活 action 不只 wire event 一条通道（stream_batch
  // 的合并 delta 不经 applyEvent），逐入口补会漏（H2 结构面）。
  return stripCompletionOnLiveFace(reduceState(s, a));
}

function reduceState(s: State, a: Action): State {
  switch (a.type) {
    case "user": {
      // tl1802 W5×W5 空白格收口：乐观写入准入最小门（K8 submissionId 幂等）——
      // 同一 submission 的重复派发拒收；不同 submissionId 的同文连续打字合法
      // （tl1712 族钉 580 case 5）不受影响。判定单一入口 surfaceAdmission。
      if (!judgeOptimisticUser(s, a.submissionId).admit) return s;
      const seq = a.seq !== undefined ? a.seq : s.seq;
      const userItemId = `u${seq}`;
      return {
        ...s,
        completionSummary: undefined,
        seq: seq + 1,
        items: [...s.items.map(item => item.kind==="notice" && item.action==="recover_context" ? {...item,action:undefined} : item), { kind: "user", id: userItemId, submissionId: a.submissionId, text: a.text, submitText: a.submitText, ...(a.refSummary ? { refSummary: a.refSummary } : {}), createdAt: Date.now() }],
        running: true,
        pendingPrompt: false,
        cancelRequested: false,
        cancellable: true,
        ...resetTurnTiming(),
        turnLifecycleObservedAt: promptEventClock(),
        // New turn epoch: forget the previous prompt anchor so a genuinely new
        // prompt re-anchors freshly instead of inheriting a stale id/time.
        promptArrivedAt: undefined,
        promptArrivedId: undefined,
        pendingUser: a.text,
        pendingSubmissionId: a.submissionId,
        awaitingTurnSubmissionId: undefined,
        activeTurnId: s.turnActive ? s.activeTurnId : undefined,
        currentAssistant: undefined,
        assistantSegmentOrdinal: 0,
        live: undefined,
        streamAttemptJournal: undefined,
        streamInterruptNoticeShown: undefined,
        deliveryRecoveryActive: Boolean(a.deliveryRecovery),
        discardTurn: false,
        discardSubmissionId: undefined,
      };
    }
    case "unsend": {
      const cleared = endPromptWait({
        ...s,
        pendingUser: undefined,
        pendingSubmissionId: undefined,
        discardTurn: true,
        discardSubmissionId: s.pendingSubmissionId,
        running: false,
        pendingPrompt: false,
        cancelRequested: true,
        cancellable: false,
        // 任务1015：撤回即用户明确放弃本轮提交，排队态随之解除。
        queuedFollowup: false,
        approval: undefined,
        ask: undefined,
        mcpInteraction: undefined,
        promptArrivedAt: undefined,
        promptArrivedId: undefined,
        live: undefined,
        turnLifecycleObservedAt: promptEventClock(),
      });
      return cleared;
    }
    case "resent_failed_turn": {
      let userCount = 0;
      let removed = false;
      const items = s.items.filter((item) => {
        if (item.kind !== "user") return true;
        const matches = userCount === a.turn && Boolean(item.failed);
        userCount += 1;
        if (matches) {
          removed = true;
          return false;
        }
        return true;
      });
      // The resend appended its own fresh bubble before this action ran; the
      // stale failed bubble keeps its position, so removal never shifts the
      // new turn's numbering. A reload already cleaned the bubble = no-op.
      return removed ? { ...s, items } : s;
    }
    case "cancel_requested": {
      return endPromptWait({
        ...s,
        readStatuses: undefined,
        readStatusClosed: true,
        pendingPrompt: false,
        cancelRequested: true,
        approval: undefined,
        ask: undefined,
        mcpInteraction: undefined,
        promptArrivedAt: undefined,
        promptArrivedId: undefined,
        cancellable: s.running || s.turnActive,
      });
    }
    case "send_confirmed": return confirmPendingUser(s, a.submissionId);
    case "management_confirmed": return reduceManagementConfirmation(s, a.submissionId, promptEventClock());
    case "turn_admitted": {
      // tl2256 R4 (B1)：受理回执回送 messageId——乐观行补身份（更新不追加）；
      // 历史先到时随补随折（tagOptimisticUserMessageId 内合并）。先标签再绑
      // activeTurnId，两个消费面共享一次 arrival。
      const admitted = tagOptimisticUserMessageId(s, a.submissionId, a.messageId);
      return admitted.pendingSubmissionId === a.submissionId && a.turnId
        ? { ...admitted, activeTurnId: a.turnId, turnLifecycleObservedAt: promptEventClock() }
        : admitted;
    }
    case "turn_submit_rejected":
    case "send_failed": return reduceSubmitFailure(s, a.submissionId, a.error, a.type === "turn_submit_rejected", promptEventClock(), a.detail);
    case "submit_degraded": return reduceSubmitDegraded(s, a.submissionId, a.text, a.inboxItemId, a.turnId, a.queued);
    case "turn_interrupted": {
      return withRemoteTurnInterrupted(s);
    }
    // tl2056r1：回合收尾 stall 强制翻态（修模式不修形态——同族第 3 形态，
    // TTS toggle→工具结果→回合收尾）。触发面两路：sweep 看门狗（静默≥45s+
    // 本回合统计已到或回合已收）、停止按钮 no-op 回执消费（后端权威 idle）。
    // 翻的是「收尾面」不是内容：running 工具项翻 unverified（复用包142
    // 「结果待核验」面——结果产出过但确认链断了的语义精确吻合），流式
    // assistant 置结算态，live 指针解除——segmentHasRunningWork 三层并集
    // 全部落地，折叠头离开「工作中」。用户门（approval/ask/mcp/pending）
    // 与 cancelRequested 在触发侧已挡，reducer 侧幂等再守一道。
    case "turn_finalize_stall": {
      if (!turnWorkingFacesPresent(s)) return s;
      if (s.approval || s.ask || s.mcpInteraction || s.pendingPrompt || s.cancelRequested) return s;
      return applyFinalizeStallFlip(s);
    }
    case "backend_status": {
      const incomingEpoch = a.runtimeEpoch?.trim();
      const storedEpoch = s.runtimeStatusEpoch?.trim();
      // 645b: 快照自己揭示 epoch 变更时，657 事件水位线必须同点归零。投影器在
      // 同一触发上清游标（observeRuntime，先于本 dispatch）并从活跃轮起点重播种
      // （replayAfter=turnStartSeq-1），重放事件带的是新 epoch 的小 seq；水位线若
      // 还背着旧 epoch 的高位 seq，会把整段重放拦掉而游标已消费这些 seq——活跃轮
      // live tail 丢失且无重放重触发（runtime:rebuilt 推送与状态快照分属 sink FIFO
      // 与 Wails 调用两条通道，快照先到的竞态真实存在）。此处归零与
      // controller_rebuilt 的归零幂等，两种到达序都收敛。
      // 归零与快照采纳解耦：predates 三闸拒收的只是快照的时效字段，而投影器清游标
      // 已经在同一触发上发生了——拒收若连带丢掉归零，重放照样被旧水位线吞掉。故
      // 归零提到闸前，拒收路径带归零返回；epoch 未变时 epochZeroed 恒等于 s，
      // 既有拒收语义（引用相等）逐字节不变。
      // tl1739: 归零条件从「epoch 变了」收紧为「账本序号重启」。同一 session 的
      // runtime 重建（rebindTurnEvents 重开同一账本文件）序号连排——旧 epoch 与
      // 新 epoch 共享同一套单调 seq，此时归零会把重放的已上屏前缀整段重新放行
      // （20261120 实测：转录中同一 turn 内容渲染两次）。重启信号=快照的
      // turnEventSeq 严格低于上一发快照存档的 runtimeStatusSeq（账本倒退）；等值
      // /前进按连续账本处理，水位线保持重放去重闸。真重启形态（新会话头/一键
      // 分析换会话）seq 必然倒退，657 的放行语义由本条件承接。
      const epochChanged = Boolean(incomingEpoch && storedEpoch && incomingEpoch !== storedEpoch);
      const ledgerRestarted = epochChanged && (a.turnEventSeq ?? 0) < (s.runtimeStatusSeq ?? 0);
      const epochZeroed = ledgerRestarted && s.appliedEventSeq !== 0 ? { ...s, appliedEventSeq: 0 } : s;
      if (runtimeStatusSnapshotIsStale(s, a)) return epochZeroed;
      // Reject snapshots that began before newer prompt or turn lifecycle evidence.
      if (runtimeSnapshotPredatesPrompt(s, a.snapshotAt) || snapshotPredatesTurnLifecycle(s.turnLifecycleObservedAt, a.snapshotAt)) return epochZeroed;
      const runtimeStatus = {
        runtimeStatusEpoch: incomingEpoch ?? storedEpoch,
        runtimeStatusSeq: a.turnEventSeq ?? s.runtimeStatusSeq,
        runtimeStatusSnapshotAt: a.snapshotAt,
        ...(ledgerRestarted ? { appliedEventSeq: 0 } : {}),
      };
      const pendingPrompt = Boolean(a.pendingPrompt);
      const backgroundJobs = Math.max(0, a.backgroundJobs ?? s.backgroundJobs ?? 0);
      const foregroundRunning = foregroundRunningFromRuntimeMeta({ running: a.running, pendingPrompt, backgroundJobs, cancellable: a.cancellable });
      // An empty poll before admission does not settle a pending withdrawal.
      if (s.discardTurn && (foregroundRunning ? a.turnId : s.activeTurnId)) {
        s = releaseWithdrawal(s, foregroundRunning ? a.turnId : undefined, a.turnSubmissionId);
      }
      const cancelRequested = Boolean(a.cancelRequested);
      // 任务461-P7 三级终止: the authoritative escalation mirror (undefined on
      // older hosts falls back to the current mirror, never to level 0).
      const stopLevel = a.stopLevel ?? s.stopLevel;
      const stopDeadlineUnix = a.stopDeadlineUnix ?? s.stopDeadlineUnix;
      const turnStartedAt = foregroundRunning ? resolveSnapshotTurnStartedAt(s.running || s.turnActive ? s.turnStartAt : 0, a.turnStartedAt) : s.turnStartAt;
      const activeTurnId = foregroundRunning ? a.turnId ?? s.activeTurnId : undefined;
      // A retry event is newer evidence of foreground activity than an idle
      // snapshot whose fetch started earlier. Keep the turn cancellable until
      // a snapshot started after the retry confirms that it is actually idle.
      // 645b: 同上——本拒收也发生在投影器清游标之后，epoch 变更的归零必须随行。
      if (!foregroundRunning && runtimeSnapshotPredatesRetry(s, a.snapshotAt)) return epochZeroed;
      const cancellable = foregroundRunning;
      const clearsRetry = !foregroundRunning && (s.retry !== undefined || s.connecting !== undefined);
      if (
        foregroundRunning === s.running &&
        pendingPrompt === s.pendingPrompt &&
        backgroundJobs === s.backgroundJobs &&
        cancelRequested === s.cancelRequested &&
        stopLevel === s.stopLevel &&
        stopDeadlineUnix === s.stopDeadlineUnix &&
        cancellable === s.cancellable &&
        turnStartedAt === s.turnStartAt &&
        activeTurnId === s.activeTurnId &&
        !clearsRetry
      ) return incomingEpoch || a.turnEventSeq !== undefined
        ? { ...s, ...runtimeStatus } : s;
      if (foregroundRunning) {
        return {
          ...s,
          ...(s.turnDoneAt > 0 && turnStartedAt !== s.turnStartAt ? resetTurnTiming(turnStartedAt) : {}),
          ...runtimeStatus,
          running: true,
          turnActive: true,
          pendingPrompt,
          backgroundJobs,
          cancelRequested,
          cancellable,
          stopLevel,
          stopDeadlineUnix,
          activeTurnId,
          awaitingTurnSubmissionId: activeTurnId ? undefined : s.awaitingTurnSubmissionId,
          turnStartAt: turnStartedAt,
        };
      }
      const telemetry = snapshotCompletedTurnTelemetry(s);
      const finalized = removeEmptyAssistantItems(telemetry.items.map((it) => {
        if (it.kind === "assistant" && telemetry.live && it.id === telemetry.live.id) return { ...it, text: telemetry.live.text, reasoning: telemetry.live.reasoning, streaming: false };
        if (it.kind === "assistant" && it.streaming) return { ...it, streaming: false };
        if (it.kind === "tool" && it.status === "running" && !isActiveBackgroundSubagentTool(it)) return { ...it, status: "stopped" as const };
        return it;
      }));
      return endPromptWait({
        ...telemetry,
        ...runtimeStatus,
        items: finalized,
        running: false,
        turnActive: false,
        pendingPrompt,
        backgroundJobs,
        cancelRequested,
        cancellable,
        stopLevel,
        stopDeadlineUnix,
        awaitingTurnSubmissionId: undefined,
        activeTurnId: undefined,
        live: undefined,
        currentAssistant: undefined,
        assistantSegmentOrdinal: 0,
        streamAttemptJournal: undefined,
        approval: undefined,
        ask: undefined,
        mcpInteraction: undefined,
        retry: undefined,
        connecting: undefined,
      });
    }
    case "meta": {
      const meta = a.meta.sessionPath === undefined && s.meta?.sessionPath !== undefined ? { ...a.meta, sessionPath: s.meta.sessionPath } : a.meta;
      return sameMeta(s.meta, meta) ? s : { ...s, meta };
    }
    case "optimistic_meta": return sameMeta(s.meta, a.meta) ? s : { ...s, meta: a.meta, hydrateError: undefined };
    case "context": {
      const sessionTokens = typeof a.context.sessionTokens === "number"
        ? Math.max(0, a.context.sessionTokens)
        : s.sessionTokens;
      // tl1922 (Cost-A): authoritative zero (post-reset / partial_priced zero)
      // and bucketed/unavailable quotes must overwrite stale scalar sessionCost
      // to 0 so the status bar never retains pre-reset amounts.
      const incomingQuote = a.context.sessionCostQuote;
      const authoritativeZero =
        incomingQuote?.complete === true &&
        incomingQuote?.selected?.amount !== undefined &&
        Number(incomingQuote.selected.amount) === 0;
      const explicitNonScalar =
        incomingQuote?.displayStatus === "bucketed" ||
        incomingQuote?.aggregateMode === "currency_buckets" ||
        incomingQuote?.displayStatus === "unavailable" ||
        a.context.sessionCostComplete === false;
      const sessionCost = authoritativeZero || explicitNonScalar
        ? 0
        : typeof a.context.sessionCost === "number" && a.context.sessionCost > 0
          ? a.context.sessionCost
          : s.sessionCost;
      const sessionCurrency = a.context.sessionCurrency || incomingQuote?.selected?.currency || s.sessionCurrency;
      // Mid-turn snapshot refreshes can race a rebuilt executor whose
      // LastUsage is still nil: the backend then reports used=0 for a session
      // that visibly holds tokens, and the gauge collapses to "0/1M" until the
      // next executor usage arrives. Keep the last known fill while a turn is
      // live; genuine resets flow through the "reset" action or land when the
      // session is idle.
      const context =
        a.context.used === 0 && s.context.used > 0 && (s.running || s.turnActive) && a.context.window === s.context.window
          ? { ...a.context, used: s.context.used }
          : a.context;
      return { ...s, context, sessionTokens, sessionCost, sessionCurrency };
    }
    case "balance": return { ...s, balance: a.balance };
    case "effort": return { ...s, effort: a.effort };
    case "jobs": return { ...s, jobs: a.jobs };
    case "checkpoints": return { ...s, checkpoints: a.checkpoints };
    case "hydrate_start": return {
      ...s,
      hydrating: true,
      bootHydrated: false,
      hydrateReason: a.reason,
      hydrateError: undefined,
      hydrateHistoryLoaded: false,
      hydratePlaceholderItems: a.placeholderItems?.length ? a.placeholderItems : undefined,
    };
    case "hydrate_done": return s.hydrating || s.hydrateReason || s.hydrateError || s.hydrateHistoryLoaded || s.hydratePlaceholderItems || (a.completed && !s.bootHydrated)
      ? { ...s, bootHydrated: a.completed || s.bootHydrated, hydrating: false, hydrateReason: undefined, hydrateError: undefined, hydrateHistoryLoaded: undefined, hydratePlaceholderItems: undefined }
      : s;
    case "hydrate_error": return applyHydrateErrorState(s, a.reason, a.error);
    case "backend_activation_start": {
      // Task 428 C2: the untagged compatibility path (e.g. restoreNavigationSource)
      // used to wipe whatever prompt wait the tab state still held, so an ask
      // panel vanished the moment a navigation restore crossed it. The tagged
      // fast path keeps its original semantics; decideActivationPrompt adds a
      // guard so a prompt wait on a turn the state still believes is live is
      // never wiped, while a stale cached prompt on a settled turn still is.
      const decision = decideActivationPrompt({
        backendPendingPrompt: a.backendPendingPrompt,
        approval: s.approval,
        ask: s.ask,
        mcpInteraction: s.mcpInteraction,
        running: s.running,
        turnActive: s.turnActive,
      });
      if (decision.guardedKind) {
        reportFrontendLog(
          "ask-panel",
          "activation start kept live prompt wait",
          `kind=${decision.guardedKind} id=${decision.guardedPromptId ?? "-"} tagged=${Boolean(a.backendPendingPrompt)} running=${s.running} turnActive=${s.turnActive}`,
          "warn",
        );
      }
      const preservePrompt = decision.preservePrompt;
      return {
        ...s,
        backendActivationPending: true,
        pendingPrompt: preservePrompt,
        approval: preservePrompt ? s.approval : undefined,
        ask: preservePrompt ? s.ask : undefined,
        // A confirmed cached prompt keeps its original freshness boundary; the
        // guard-kept one drops it so a post-activation replay re-anchors
        // against the activation (#6429), while the panel itself survives.
        promptArrivedAt: preservePrompt && !decision.resetPromptAnchor ? s.promptArrivedAt : undefined,
        promptArrivedId: preservePrompt && !decision.resetPromptAnchor ? s.promptArrivedId : undefined,
        running: preservePrompt,
        turnActive: preservePrompt,
        cancellable: preservePrompt,
      };
    }
    case "backend_activation_done": return s.backendActivationPending ? { ...s, backendActivationPending: false } : s;
    case "message_action_start": return { ...s, messageAction: a.action };
    case "message_action_done": return { ...s, messageAction: undefined };
    case "history": {
      const { items, seq } = historyMessagesToItems(a.messages, "h", s.seq, Boolean(a.remote || s.meta?.remote));
      // tl2102: hydration rebuild must not mount the running turn's partial
      // result card — same last-user-boundary judgment as turn_started.
      const rebuilt = stripLiveCompletionNotices(items, s.running || s.turnActive || s.live !== undefined);
      const hydrated = reattachLiveSubagentProgress(rebuilt, s.subagentLiveProgress);
      // tl2430: 整表重建按 messageId 过户被替换行的发送面（跨水合形态收敛）。
      const refSummaries = refSendFacesByMessageId(s.items);
      const refHydrated = backfillRefSendFaces(hydrated, refSummaries);
      // Remote cards have no local ToolResultForTab fallback; retain expansion data.
      return { ...s, items: a.remote ? refHydrated : compactArchivedToolItems(refHydrated), historyPrefixCount: refHydrated.length, pendingSubmissionId: undefined, seq, hydrateHistoryLoaded: true, hydratePlaceholderItems: undefined, historyStartTurn: 0, historyTotalTurns: 0, historyHasOlder: false, historyOlderLoading: false, historyOlderError: undefined, historyRevision: undefined, historyDigest: undefined, historyMutation: { seq: s.historyMutation.seq + 1, kind: "replace" } };
    }
    case "history_page": {
      if (!judgeHistoryRevision(s, a.page.revision).admit) return s;
      // tl2102: strip the running turn's hydrated partial result card before
      // any count math (same judgment as turn_started; see stripLiveCompletionNotices).
      const built = historyPageItems(a.page);
      const items = stripLiveCompletionNotices(built.items, s.running || s.turnActive || s.live !== undefined);
      const seq = built.seq;
      const firstTurn = built.firstTurn;
      // tl1902 零份面收口（20261211 复发升级）：prepend 模式页在替换区之前落位
      // （loadOlder 旧区页 / tl1332 后台补史分片），live 尾行的持久化孪生不可能
      // 在其中——同文折叠整体撤除。此前按「页面同文全集」折叠没有孪生在场证据
      // （误杀点之一）：重复 prompt + 在途回合 + 旧区页到达 = 在途行被同文历史
      // 行顶掉，气泡整条消失（零份面），回合结束重新水合才恢复。
      // tl2430: replace 页行过户发送面；prepend 保留区原样无需回填。
      const nextItems = a.mode === "prepend" ? [...items, ...s.items] : items;
      const pageRefSummaries = a.mode === "replace" ? refSendFacesByMessageId(s.items) : new Map<string, RefSendFace>();
      const refNextItems = backfillRefSendFaces(nextItems, pageRefSummaries);
      return {
        ...s,
        items: compactArchivedToolItems(reattachLiveSubagentProgress(refNextItems, s.subagentLiveProgress)),
        historyPrefixCount: a.mode === "prepend" ? items.length + s.historyPrefixCount : items.length,
        pendingSubmissionId: a.mode === "replace" ? undefined : s.pendingSubmissionId,
        seq: Math.max(s.seq, seq),
        hydrateHistoryLoaded: true,
        hydratePlaceholderItems: undefined,
        historyStartTurn: firstTurn,
        historyTotalTurns: a.page.totalTurns,
        historyHasOlder: a.page.hasOlder,
        historyOlderLoading: false,
        historyOlderError: undefined,
        historyRevision: a.page.revision,
        historyDigest: a.page.digest,
        historyMutation: { seq: s.historyMutation.seq + 1, kind: a.mode },
      };
    }
    case "history_older_start": return s.historyOlderLoading && !s.historyOlderError ? s : { ...s, historyOlderLoading: true, historyOlderError: undefined, historyOlderExhausted: false };
    case "history_older_error": return { ...s, historyOlderLoading: false, historyOlderError: a.error };
    case "history_older_exhausted": return { ...s, historyOlderLoading: false, historyOlderError: undefined, historyOlderExhausted: true, historyHasOlder: false };
    case "history_replace":
      // tl1802: 准入判定走单一闸口（K4 revisionBand，语义逐字节沿现状）。
      if (!judgeHistoryRevision(s, a.revision).admit) return s;
      // tl2102: switch-tab 全量重建（replace）是 hydration 旁路主现场——mid-turn
      // partial summary 已持久化进 history notice，重建直出「本轮结果」卡与
      // 「工作中」同屏。turn_started 的「卡跟着自己的轮走」判定在此同判
      // （详见 stripLiveCompletionNotices）；turnActive=false（回合已收尾）
      // 的历史卡不受影响。
      const replacePageItems = stripLiveCompletionNotices(a.items, s.running || s.turnActive || s.live !== undefined);
      // tl2645: 同话转的过期游标 reload（loadOlder reload 路径）读页时在途
      // 提交尚未落盘，页面不可能携带该行——待确认乐观行随页保留，原回执
      // （turn_admitted + send_confirmed）照旧命中同一行补身份、清挂起位。
      // 页若在回执窗口后已携带持久化孪生，tagOptimisticUserMessageId 的
      // pageTwinShown 合并仍会按身份折叠，不会双渲染。
      const replaceRetainedPendingId = a.retainPendingSubmission ? s.pendingSubmissionId : undefined;
      const replaceLiveTail = s.items.slice(Math.min(s.historyPrefixCount, s.items.length));
      const replaceRetained = replaceRetainedPendingId
        ? replaceLiveTail.filter((item) => item.kind === "user" && item.submissionId === replaceRetainedPendingId)
        : [];
      // tl1902 验收5（丢弃埋点，20261211）：replace 整表重建会擦掉 live 尾的
      // 在途 user 行（乐观行/announce 行）。行为语义不动（hydratedHistoryApply
      // 四态判定 non-goal），丢弃事实落 desktop.log——下次零份面直接看日志归因，
      // 不再 jsonl↔截图对照。tl2645 保留行不打丢弃埋点。
      for (const item of replaceLiveTail) {
        if (item.kind !== "user" || replaceRetained.includes(item)) continue;
        reportFrontendLog("user-row", "live user row dropped by history replace",
          `mode=replace reason=replace_wipe entryId=${item.id} text=${item.text.slice(0, 80)}`);
      }
      // tl2430: 切回整表重建（replace_wipe 面）按 messageId 过户发送面。
      const replaceRefSummaries = refSendFacesByMessageId(s.items);
      const refReplacePageItems = backfillRefSendFaces(replacePageItems, replaceRefSummaries);
      return {
        ...s,
        items: compactArchivedToolItems(reattachLiveSubagentProgress([...refReplacePageItems, ...replaceRetained], s.subagentLiveProgress)),
        historyPrefixCount: replacePageItems.length,
        pendingSubmissionId: replaceRetained.length > 0 ? replaceRetainedPendingId : undefined,
        hydrateHistoryLoaded: true,
        hydratePlaceholderItems: undefined,
        historyStartTurn: a.startTurn,
        historyTotalTurns: a.totalTurns,
        historyHasOlder: a.hasOlder,
        historyOlderLoading: false,
        historyOlderError: undefined,
        historyRevision: a.revision,
        historyDigest: a.digest,
        historyMutation: { seq: s.historyMutation.seq + 1, kind: "replace" },
      };
    case "history_rebase": {
      // tl1802: 准入判定走单一闸口（K4 revisionBand，语义逐字节沿现状）。
      if (!judgeHistoryRevision(s, a.revision).admit) return s;
      const liveTail = s.items.slice(Math.min(s.historyPrefixCount, s.items.length));
      // Task 316: stable-id union replaces the signature-only filter — the
      // suffix matcher missed same-id rows whose text changed under a
      // ref-resolved patch (L1) and off-head/reset-window overlaps (L2),
      // leaving one entryId twice in items. retainedLiveTail keeps the
      // signature path for id-less rows only.
      // tl1712 (form-2): the stable-id union cannot see that a live announce
      // row (id `u<seq>`) and its persisted page row (id `h<turn>-<n>`) are the
      // SAME message — the two id systems never collide, so a reload rebase
      // after the announce drew its row kept both (the second surface of the
      // 包2016 double-render). Drop live host-announced rows whose exact text
      // the page already carries; composer rows carry no marker, so typed
      // duplicates on the tail are untouched.
      // tl1802: 折叠「判定」内迁 surfaceAdmission（isHostAnnouncedTwin），
      // 过滤动作留在本 case（方案 §6.1 只收判定）。
      // tl1902: 判定升级为 userLiveRowPageTwin（路径归一）——不只盖
      // hostAnnounced 行，乐观行/带 itemId announce 行的同文页面孪生一并收口
      // （W2×W5 空白格，20261201 00:02 双份现场）；retainedLiveTail 已 scope
      // live 尾，前缀行不受影响。
      // tl2102: live-turn rebase（切回 reb/后台 replay reconcile）把持久化页
      // 连同 mid-turn partial 卡一并倒回表面——页条目先过 turn_started 同款
      // 边界判定再参与合并（详见 stripLiveCompletionNotices）。
      const rebasePageItems = reconcileLiveTools(stripLiveCompletionNotices(a.items, s.running || s.turnActive || s.live !== undefined), s);
      // tl1902 零份面收口（20261211 复发升级）：同文折叠改持「孪生在场证据」
      // （pageUserTwinExtension）——页面相对被替换前缀区的持久化 user 序列增长
      // 行才是折叠候选。页面与前缀持平（取页先于落盘，ANC 零份现场）时不折叠，
      // 在途行保留；孪生真随页到达（序列增长）时折叠照旧（双份面判定保持）。
      const rebasePrefixLen = Math.min(s.historyPrefixCount, s.items.length);
      const rebaseTwinTexts = pageUserTwinExtension(
        pageUserTextSequence(s.items.slice(0, rebasePrefixLen)),
        pageUserTextSequence(rebasePageItems),
      );
      // tl2256 K9：页面行的 durable id 集——带 id live 行的折叠判定从这里走身份
      // （确定性），无 id 行回退下方文本孪生（现状不变）。
      // tl2256 R4 (B3)：id 集升级为 id→展示角色位映射（durableRowPageTwinByID
      // 消费）——user/assistant/notice 三行种统一「同角色同 id 折、异 id 绝不
      // 按正文折」。steer 的 ↪ notice 面（B2 透传 messageId）自此入身份折叠。
      const rebasePageMsgIds = pageMessageIdSet(rebasePageItems);
      const rebasePageIdKinds = pageMessageIdKinds(rebasePageItems);
      // tl2256 R3：assistant 行双源收敛——live `a:*` 行与页行 id 永不碰撞
      // （retainedLiveTail id 并集全保留），tl1712/1902/K9 孪生又只裁 user 行，
      // assistant 行是唯一双面共存行种（包161 装机复现：结算轮 + 投影器
      // reset/rebase → 同文本两份 msg__body）。判定=assistantLiveRowPageTwin
      // （id 优先 + 增长证据签名孪生 + multiset 配额），增长证据从被替换前缀区
      // 派生（pageUserTwinExtension 同构——页里任意同文历史行不在增长区不折）。
      const rebaseAssistantGrowth = assistantPageTwinGrowth(s.items.slice(0, rebasePrefixLen), rebasePageItems);
      const rebaseAssistantConsumed = new Map<string, number>();
      const retainedTail = retainedLiveTail(liveTail, rebasePageItems).filter((item) => {
        if (durableRowPageTwinByID(item, rebasePageIdKinds)) {
          const kind = item.kind;
          const messageId = (item as { messageId?: string }).messageId;
          reportFrontendLog("user-row", "live row folded into persisted page twin by identity",
            `mode=rebase reason=twin_fold_by_id kind=${kind} messageId=${messageId} text=${(item as { text?: string }).text?.slice(0, 80) ?? ""}`);
          return false;
        }
        if (assistantLiveRowPageTwin(item, rebaseAssistantGrowth, rebaseAssistantConsumed, rebasePageMsgIds)) {
          reportFrontendLog("assistant-row", "live assistant row folded into persisted page twin",
            `mode=rebase reason=twin_fold entryId=${item.id} text=${item.kind === "assistant" ? item.text.slice(0, 80) : ""}`);
          return false;
        }
        if (!userLiveRowPageTwin(item, rebaseTwinTexts)) return true;
        // tl1902 验收5（丢弃埋点）：折叠事实落 desktop.log，渲染丢弃可观测。
        const userItem = item as Extract<Item, { kind: "user" }>;
        reportFrontendLog("user-row", "live user row folded into persisted page twin",
          `mode=rebase reason=twin_fold entryId=${item.id} text=${userItem.text.slice(0, 80)}`);
        return false;
      });
      // tl2430（主现场）：twin_fold_by_id 折叠乐观行时发送面随 messageId 过户
      // 给接管页行——sidecar 拉页时序窗内的 raw 形态页也直接出卡，不再依赖
      // fallback 对 text 形态的敏感性（判读详情见 ./refSendFace 头注）。
      const rebaseRefSummaries = refSendFacesByMessageId(s.items);
      return {
        ...s,
        items: compactArchivedToolItems(reattachLiveSubagentProgress(backfillRefSendFaces([...rebasePageItems, ...retainedTail], rebaseRefSummaries), s.subagentLiveProgress)),
        historyPrefixCount: rebasePageItems.length,
        hydrateHistoryLoaded: true,
        hydratePlaceholderItems: undefined,
        historyStartTurn: a.startTurn,
        historyTotalTurns: a.totalTurns,
        historyHasOlder: a.hasOlder,
        historyOlderLoading: false,
        historyOlderError: undefined,
        historyRevision: a.revision,
        historyDigest: a.digest,
        historyLayoutRevision: s.historyLayoutRevision + 1,
        historyMutation: { seq: s.historyMutation.seq + 1, kind: "replace" },
      };
    }
    case "history_prepend": {
      // tl1802: 准入判定走单一闸口（K4 revisionBand，语义逐字节沿现状）。
      if (!judgeHistoryRevision(s, a.revision).admit) return s;
      // Task 316: the drop set is caller removeIds (signature path) UNION the
      // stable-id overlap with the incoming page, so both keys agree inside
      // the reducer regardless of what the call site managed to compute.
      // tl1712: same host-announce collapse as history_rebase — a live announce
      // row's `u<seq>` id never collides with the page's `h<turn>-<n>` ids, so
      // the id union alone would keep both faces of one persisted message.
      // tl1802: 折叠「判定」内迁 surfaceAdmission（isHostAnnouncedTwin）。
      // tl1902: 同文互认只折 live 尾（userLiveRowPageTwin 统一判定）——前缀
      // 行走 316 id-drop，同文前缀行是历史消息绝不动；live 尾 = drop 筛选后
      // 再折孪生。分段与原整串 filter(keep) 等价（keep 对两段同效）。
      // tl2102: 页条目先过 turn_started 同款边界判定（prepend 首页落在回合
      // 进行中时，页尾可能携带当前轮的 partial 卡；详见 stripLiveCompletionNotices）。
      const prependPageItems = reconcileLiveTools(stripLiveCompletionNotices(a.items, s.running || s.turnActive || s.live !== undefined), s);
      const drop = new Set(a.removeIds);
      for (const item of prependPageItems) if (item.id) drop.add(item.id);
      const keep = (item: { id?: string }) => !item.id || !drop.has(item.id);
      // tl1902 零份面收口（20261211 复发升级）：同文折叠只保留在「首页落到空
      // 前缀」形态（tl2016 重启形态：announce 行先上屏、首页后到，孪生确在页
      // 中）。前缀非空 = 旧区 prepend（loadOlder / tl1332 补史分片）——页在替
      // 换区之前落位，live 行的孪生不可能在其中，不再折叠（此前同文全集折叠
      // = 零份面误杀点之二：重复 prompt + 在途回合 + 补史页到达，在途行被同文
      // 历史行顶掉）。
      const prefix = s.items.slice(0, Math.min(s.historyPrefixCount, s.items.length));
      const liveTail = s.items.slice(prefix.length);
      const prependTwinTexts = prefix.length === 0
        ? pageUserTwinExtension([], pageUserTextSequence(prependPageItems))
        : new Set<string>();
      // tl2256 K9：id 折叠与文本孪生同 scope（首页落空前缀形态——旧区 prepend
      // 页在替换区之前落位，live 行的持久化孪生不可能在其中，身份判定同样不展开）。
      // tl2256 R4 (B3)：id 集升级为 id→展示角色位映射（rebase 同款，notice 面
      // 随 B2 透传入折叠）；旧区 prepend 同样不展开。
      const prependPageMsgIds = prefix.length === 0 ? pageMessageIdSet(prependPageItems) : new Set<string>();
      const prependPageIdKinds = prefix.length === 0 ? pageMessageIdKinds(prependPageItems) : new Map<string, number>();
      // tl2256 R3：assistant 行同 scope——首页落空前缀时签名增长证据=整页
      // （prev 空）；旧区 prepend 不展开（与身份/文本孪生同一 scope 纪律）。
      const prependAssistantGrowth = prefix.length === 0
        ? assistantPageTwinGrowth([], prependPageItems)
        : new Map<string, number>();
      const prependAssistantConsumed = new Map<string, number>();
      const retainedPrefix = drop.size > 0 ? prefix.filter(keep) : prefix;
      const retainedLive = (drop.size > 0 ? liveTail.filter(keep) : liveTail).filter((item) => {
        if (durableRowPageTwinByID(item, prependPageIdKinds)) {
          const kind = item.kind;
          const messageId = (item as { messageId?: string }).messageId;
          reportFrontendLog("user-row", "live row folded into persisted page twin by identity",
            `mode=prepend reason=twin_fold_by_id kind=${kind} messageId=${messageId} text=${(item as { text?: string }).text?.slice(0, 80) ?? ""}`);
          return false;
        }
        if (assistantLiveRowPageTwin(item, prependAssistantGrowth, prependAssistantConsumed, prependPageMsgIds)) {
          reportFrontendLog("assistant-row", "live assistant row folded into persisted page twin",
            `mode=prepend reason=twin_fold entryId=${item.id} text=${item.kind === "assistant" ? item.text.slice(0, 80) : ""}`);
          return false;
        }
        if (!userLiveRowPageTwin(item, prependTwinTexts)) return true;
        // tl1902 验收5（丢弃埋点）。
        const userItem = item as Extract<Item, { kind: "user" }>;
        reportFrontendLog("user-row", "live user row folded into persisted page twin",
          `mode=prepend reason=twin_fold entryId=${item.id} text=${userItem.text.slice(0, 80)}`);
        return false;
      });
      const rest = [...retainedPrefix, ...retainedLive];
      // tl2430: 首页落空前缀折叠 live 行时发送面同门过户（旧区 prepend 不命中=不变）。
      const prependRefSummaries = refSendFacesByMessageId(s.items);
      return {
        ...s,
        items: compactArchivedToolItems(backfillRefSendFaces([...prependPageItems, ...rest], prependRefSummaries)),
        historyPrefixCount: prependPageItems.length + retainedPrefix.length,
        hydrateHistoryLoaded: true,
        hydratePlaceholderItems: undefined,
        historyStartTurn: a.startTurn,
        historyTotalTurns: a.totalTurns,
        historyHasOlder: a.hasOlder,
        historyOlderLoading: false,
        historyOlderError: undefined,
        historyRevision: a.revision,
        historyDigest: a.digest,
        historyMutation: { seq: s.historyMutation.seq + 1, kind: "prepend" },
      };
    }
    // Ref-resolved full content landed for history items already on screen:
    // patch by stable item id so the live tail and untouched items keep their
    // identity.
    case "history_items_patch": {
      let changed = false;
      const next = s.items.map((item) => {
        const patch = a.patches[item.id];
        if (!patch) return item;
        changed = true;
        return patch;
      });
      return changed ? { ...s, items: next, historyLayoutRevision: s.historyLayoutRevision + 1, historyMutation: { seq: s.historyMutation.seq + 1, kind: "patch" } } : s;
    }
    case "local_notice": return { ...s, running: a.preserveRuntime ? s.running : false, turnActive: a.preserveRuntime ? s.turnActive : false, seq: s.seq + 1, items: [...s.items, { kind: "notice", id: `n${s.seq}`, level: a.level, text: a.text }] };
    case "draft_rewrite_trace": {
      // tl1427：增强调用轨迹（对齐 zcode modelTrajectory.source.promptEnhance）。
      // 只进轨迹台账（trajectoryOnly：聊天行投影跳过、后端零感知=不进持久化
      // transcript）；记录只含结果与耗时，不含草稿正文与改写结果。纯内存记录，
      // 绝不打断 running/turnActive（增强可与 turn 并行）。
      const seconds = (Math.max(0, a.elapsedMs) / 1000).toFixed(1);
      const text = a.outcome === "done"
        ? t("composer.rewriteTrace.done", { n: seconds })
        : a.outcome === "cancelled"
          ? t("composer.rewriteTrace.cancelled")
          : t("composer.rewriteTrace.failed");
      return { ...s, seq: s.seq + 1, items: [...s.items, { kind: "notice", id: a.id, level: "info", code: "promptEnhance", trajectoryOnly: true, text, createdAt: a.createdAt }] };
    }
    case "guidance_bubble": {
      // Receipt first, event later: the same inboxItemId keeps a single bubble.
      // tl1802: K7 幂等走闸（O(1) 查表）+ W4 无 id 同文折叠（空白格收口，P17
      // 重注入不受影响——replace 擦除气泡后表面无同文行，判定放行）。
      if (!judgeGuidanceBubble(s, a.inboxItemId, `${STEER_NOTICE_PREFIX}${a.text}`).admit) return s;
      // Append-only — this bubble rides an already-active turn, so it must
      // never touch running/turnActive/live the way local_notice does.
      // 任务998：气泡补入队时刻（inbox CreatedAt）；无入参时用渲染时刻兜底。
      return { ...s, seq: s.seq + 1, items: [...s.items, { kind: "notice", id: `s${s.seq}`, level: "info", text: `${STEER_NOTICE_PREFIX}${a.text}`, inboxItemId: a.inboxItemId, createdAt: a.createdAt ?? Date.now() }] };
    }
    case "clearApproval": {
      const next = { ...s, approval: undefined, pendingPrompt: Boolean(s.ask), resolvedPromptId: s.approval?.id ?? s.resolvedPromptId };
      return endPromptWaitIfIdle(next);
    }
    case "clearAsk": {
      const next = {
        ...s,
        ask: undefined,
        mcpInteraction: undefined,
        pendingPrompt: Boolean(s.approval),
        resolvedPromptId: s.ask?.id ?? s.mcpInteraction?.id ?? s.resolvedPromptId,
      };
      return endPromptWaitIfIdle(next);
    }
    case "expire_prompt": {
      if (s.promptEpoch !== a.epoch) return s;
      if (a.kind === "approval") {
        if (s.approval?.id !== a.id) return s;
        return endPromptWaitIfIdle({ ...s, approval: undefined, pendingPrompt: Boolean(s.ask || s.mcpInteraction), resolvedPromptId: a.id });
      }
      if (a.kind === "ask") {
        if (s.ask?.id !== a.id) return s;
        return endPromptWaitIfIdle({ ...s, ask: undefined, pendingPrompt: Boolean(s.approval || s.mcpInteraction), resolvedPromptId: a.id });
      }
      if (s.mcpInteraction?.id !== a.id) return s;
      return endPromptWaitIfIdle({ ...s, mcpInteraction: undefined, pendingPrompt: Boolean(s.approval || s.ask), resolvedPromptId: a.id });
    }
    case "clearExtensionForm": return s.extensionForm ? { ...s, extensionForm: undefined } : s;
    case "extension_notifications_drained": return s.extensionNotifications.length > 0 ? { ...s, extensionNotifications: [] } : s;
    // A tool-approval posture switch auto-allowed exactly these prompt ids on
    // the backend. Hide + tombstone the visible approval only when it is one
    // of them; anything else (plan/memory/sandbox-escape, ask-rule approvals
    // under auto) is still genuinely pending there and must stay visible —
    // tombstoning it would filter every future replay and strand the turn. The
    // drain result must also belong to this controller's prompt-id epoch.
    case "approval_drained": {
      if (s.promptEpoch !== a.epoch || !s.approval || !a.ids.includes(s.approval.id)) return s;
      const next = { ...s, approval: undefined, pendingPrompt: Boolean(s.ask), resolvedPromptId: s.approval.id };
      return endPromptWaitIfIdle(next);
    }
    case "ask_submit_succeeded": {
      if (s.promptEpoch !== a.epoch || s.ask?.id !== a.id) return s;
      const next = { ...s, ask: undefined, pendingPrompt: Boolean(s.approval), resolvedPromptId: a.id };
      return endPromptWaitIfIdle(next);
    }
    // The optimistic clearApproval/clearAsk tombstone was wrong: the backend
    // call that was supposed to actually resolve this id failed, so the
    // prompt is still genuinely pending there. Undo the tombstone so the next
    // replay (proactively requested by the caller) can re-arm it instead of
    // being silently swallowed forever. Only for the epoch the RPC was issued
    // in: after a controller rebuild the same numeric id names a DIFFERENT
    // prompt, and a late failure from the old controller must not erase the
    // new controller's tombstone.
    case "submit_prompt_failed":
      return s.resolvedPromptId === a.id && s.promptEpoch === a.epoch ? { ...s, resolvedPromptId: undefined } : s;
    // A controller rebuild (model/effort/token-mode switch) replaces the
    // backend controller in place and its approval/ask ids restart from "1"
    // (per-controller counters, see sound.ts). Any id-anchored bookkeeping
    // from the OLD controller is meaningless for the new one and must be
    // dropped, or a genuinely new prompt reusing an old id would be misread
    // as a stale replay of an already-answered prompt and silently ignored.
    case "controller_rebuilt":
      // A rebuild restarts the runtime's extension sidecars too, so extension
      // surface state (and the per-surface generation fence) from the old
      // runtime is meaningless for the new one and is dropped with the rest of
      // the id-anchored bookkeeping.
      return {
        ...s,
        items: s.items.map((item) => item.kind === "user" && item.submissionId ? { ...item, submissionId: undefined } : item),
        promptEpoch: s.promptEpoch + 1,
        pendingSubmissionId: undefined,
        resolvedPromptId: undefined,
        promptArrivedId: undefined,
        // 任务1015：控制器重建后旧的投递回执不再可信，排队态归零待重评估。
        queuedFollowup: false,
        promptArrivedAt: undefined,
        // tl1739: 重建不再盲目归零水位线。同一 session 的重建（rebindTurnEvents
        // 重开同一账本文件）seq 连排，归零会把后续权威重放的已上屏前缀整段放行
        // （657 原假设「重建必从 1 重启」只对换会话形态成立——该形态伴随 surface
        // reset，水位线随 initialState 归零，无需此处代劳）。重启形态的放行移到
        // 第一发 epoch 变更快照的账本倒退判定上（backend_status 的
        // ledgerRestarted），投影器修复界（preVoidCursor floor + replayGap 重启
        // 重取）负责重放重达，缺口队列承载重建窗口内的在途事件。
        extensionStatuses: {},
        extensionForm: undefined,
        extensionNotifications: [],
        extensionGenerations: {},
      };
    case "reset": return { ...initialState, items: a.tools ?? initialState.items, meta: metaWithoutCanonicalTodos(s.meta), context: { used: 0, window: s.context.window, sessionTokens: 0, compactRatio: s.context.compactRatio }, balance: s.balance, effort: s.effort, jobs: s.jobs, hydrating: s.hydrating, hydrateReason: s.hydrateReason, hydrateError: s.hydrateError, hydrateHistoryLoaded: s.hydrateHistoryLoaded, hydratePlaceholderItems: s.hydratePlaceholderItems, backendActivationPending: s.backendActivationPending, sessionGen: s.sessionGen + 1, promptEpoch: s.promptEpoch + 1 };
    case "context_panel_refresh": return { ...s, contextPanelSeq: s.contextPanelSeq + 1 };
    case "event": {
      // 任务657: reducer-level seq idempotency. The projector gates live
      // events, but a ledger re-projection (cursor rewind after checkpoint
      // reset) and non-projector sources re-deliver envelopes with seqs this
      // state already folded in; re-applying them re-enqueues ghost segments.
      // A valid seq at or below the watermark is adjudicated here as a no-op.
      // tl1802: 判定收拢到 surfaceAdmission 单一入口（语义逐字节沿现状）。
      // tl1906 探针：事件到达但被 seq 水位线拒收——此前静默 return 零痕迹，
      // 是候选根因A（水位线卡死拒收一切增量）的直接证据点。重放拒收属常态，
      // info 级走 4MB 横滚通道不刷屏；复发时看「心跳在+此处拒」即可定位。
      if (!judgeEventSeq(s, a.e.seq).admit) {
        reportFrontendLog("event-seq", "event rejected by seq watermark", `kind=${a.e.kind} seq=${a.e.seq ?? "none"} watermark=${s.appliedEventSeq}`, "info");
        return s;
      }
      const seq = a.e.seq;
      const next = applyEvent(s, a.e, a.remote);
      const applied = typeof seq === "number" && seq > 0 ? { ...next, appliedEventSeq: seq } : next;
      return applied.items.length > s.items.length
        ? { ...applied, historyMutation: { seq: s.historyMutation.seq + 1, kind: "append" } }
        : applied;
    }
    case "stream_batch": {
      // 任务657: same idempotency for coalesced deltas — each segment carries
      // the seq of the wire event it was built from, and a replayed segment
      // (ledger re-projection while live deltas interleave in one rAF frame)
      // must not re-stream into the live bubble. Seq-less segments always
      // apply: they bypass the projector by design.
      // tl1802: 逐段判定收拢到 surfaceAdmission 单一入口（语义逐字节沿现状）。
      const fresh = judgeStreamSegments(s, a.segments);
      // tl1906 探针：同 case "event" 的水位线拒收证据（流式段侧）。
      if (fresh.length < a.segments.length) {
        reportFrontendLog("event-seq", "stream segments rejected by seq watermark", `rejected=${a.segments.length - fresh.length}/${a.segments.length} watermark=${s.appliedEventSeq}`, "info");
      }
      if (fresh.length === 0) return s;
      const next = applyStreamBatch(s, fresh);
      let appliedEventSeq = s.appliedEventSeq;
      for (const segment of fresh) {
        if (typeof segment.seq === "number" && segment.seq > appliedEventSeq) appliedEventSeq = segment.seq;
      }
      const applied = appliedEventSeq === s.appliedEventSeq ? next : { ...next, appliedEventSeq };
      return applied.items.length > s.items.length
        ? { ...applied, historyMutation: { seq: s.historyMutation.seq + 1, kind: "append" } }
        : applied;
    }
    default: return s;
  }
}

// ---- per-tab state map ----

type TabStates = Map<string, State>;

function getOrCreateState(states: TabStates, tabId: string): State {
  if (!states.has(tabId)) states.set(tabId, { ...initialState });
  return states.get(tabId)!;
}

// A delivery notice whose only gap was unfinished todos becomes stale the
// moment the list shows every item completed.
function todoOnlyMissing(missing: string[] | undefined): boolean {
  return Array.isArray(missing) && missing.length > 0 && missing.every((id) => id === "todo");
}

function latestTodosAllComplete(items: Item[]): boolean {
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i];
    if (item.kind === "tool" && item.name === "todo_write" && !item.parentId && item.status === "done" && !item.error) {
      const todos = parseTodos(item.args);
      return todos.length > 0 && todos.every((todo) => String(todo.status ?? "").trim() === "completed");
    }
  }
  return false;
}

function appendNoticeToState(s: State, level: "info" | "warn", text: string, detail?: string, code?: string, decisionReceipt?: WireDecisionReceipt, createdAt?: number, suggestion?: string): State {
  const next = appendNoticeItem(s.items, s.seq, `n${s.seq}`, level, text, detail, code, decisionReceipt, createdAt, suggestion);
  return { ...s, running: s.turnActive ? s.running : false, seq: next.seq, items: next.items };
}

// tl1645: insertion point for the header_wait_light notice — immediately
// before the turn's current assistant item (the streaming/placeholder bubble
// that owns reasoning + answer text), so the transcript reads wait notice →
// thinking → answer. Returns -1 when there is no assistant item to precede
// (caller appends, matching the legacy tail order).
export function headerWaitNoticeInsertIndex(items: readonly Item[]): number {
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].kind === "assistant") return i;
  }
  return -1;
}

// ── tl1588: 压缩回合状态收敛（episode sink）────────────────────────────────
// episodeSinkOpen：分流兼容窗 = 压缩会话打开（1021 记账，started→最终 ok done）
// 且卡还在 items（aborted 落卡路径会把卡摘掉）。窗口外一律返回 false——
// 973/1147/1559 等判例全部构造在窗口外，行为逐字不变。
function episodeSinkOpen(s: State): boolean {
  if (!s.compactionSessionOpen) return false;
  return s.items.some((it) => it.kind === "compaction");
}

// 把一条内部状态沉淀到最近一张压缩卡的详情区。无卡（防御态）返回 null，
// 调用方回落到既有 notice 行为——内容永不因收敛而丢失。
function appendEpisodeNoteToState(s: State, note: CompactionEpisodeNote): State | null {
  const idx = [...s.items].reverse().findIndex((it) => it.kind === "compaction");
  if (idx < 0) return null;
  const at = s.items.length - 1 - idx;
  const cur = s.items[at] as Extract<Item, { kind: "compaction" }>;
  const updated: Item = { ...cur, episodeNotes: appendEpisodeNote(cur.episodeNotes, note) };
  return { ...s, seq: s.seq + 1, items: s.items.map((it, i) => (i === at ? updated : it)) };
}

// tl1588: notice 事件分流入口。兼容窗内且码在闭式集合 → 沉淀详情区（返回
// 非 null）；否则返回 null 由调用方走既有 notice 落行。文案复用该 notice
// 本来的本地化串（双轨不隐藏——技术细节进详情区不删除）。
function divertNoticeToEpisode(s: State, text: string, detail?: string, code?: string): State | null {
  if (!episodeSinkOpen(s) || !isEpisodeNoticeCode(code)) return null;
  const rescue = rescueKindForCode(code);
  const trimmedDetail = detail?.trim();
  return appendEpisodeNoteToState(s, {
    at: Date.now(),
    label: localizedNoticeText(text, code, trimmedDetail),
    ...(trimmedDetail ? { detail: trimmedDetail } : {}),
    ...(rescue ? { rescue } : {}),
  });
}

// tl1588: items 级分流（turn_done 组装面用）——把调用方构造的 note 批次挂到
// 最近一张压缩卡。无卡返回 null，调用方回落到既有落行行为（内容不丢）。
function divertItemsToEpisodeCard(items: Item[], build: (existing: readonly CompactionEpisodeNote[]) => CompactionEpisodeNote[]): Item[] | null {
  const idx = [...items].reverse().findIndex((it) => it.kind === "compaction");
  if (idx < 0) return null;
  const at = items.length - 1 - idx;
  const cur = items[at] as Extract<Item, { kind: "compaction" }>;
  const notes = build(cur.episodeNotes ?? []);
  return items.map((it, i) => (i === at ? { ...cur, episodeNotes: notes } : it));
}

export { replayPendingPromptsForActiveTab } from "./promptReplay";

// tl2123: single source-of-truth integer millisecond normalizer at the frontend
// timing reporting boundary. Guards against sub-millisecond floats from
// performance.now() (as well as NaN/Inf/negative clock glitches) before they
// cross Wails IPC or enter the monitor table.
export function normalizeStageTimingMs(ms: number): number {
  return Number.isFinite(ms) && ms > 0 ? Math.round(ms) : 0;
}

// Breadcrumbs already measure the hydrate stages, but they only reach the in-memory crash
// context - so a switch the user experiences as slow left nothing in desktop.log to
// diagnose from. This publishes the same numbers to the backend log. Fire-and-forget on
// purpose: a diagnostic that can fail a tab switch is worse than no diagnostic. The
// backend drops anything under its threshold, so fast switches stay silent.
export function reportStageTiming(tabId: string, stage: string, ms: number): void {
  const roundedMs = normalizeStageTimingMs(ms);
  // Optional call: test doubles and any backend predating this method simply do not have
  // it, and a missing diagnostic must never be able to break a tab switch.
  void app.ReportTabSwitchTiming?.(tabId, stage, roundedMs)?.catch(() => {});
  // Task 123: keep the same numbers in memory too. The backend log drops fast
  // stages, while the monitor board has to show the slowest recent stage per tab
  // (and which branch produced a 3s switch) without a round trip.
  noteStageTiming(tabId, stage, roundedMs);
}

export function useController(secondaryTabId?: string | null | (() => string | null)) {
  const statesRef = useRef<TabStates>(new Map());
  const liveListenersByTabRef = useRef(new Map<string, Set<() => void>>());
  const balanceRefreshSeqByTab = useRef(new Map<string, number>());
  const modelSwitchSeqByTab = useRef(new Map<string, number>());
  const modelSwitchSuccessVersionByTab = useRef(new Map<string, number>());
  const modelSwitchQueueByTab = useRef(new Map<string, ModelSwitchQueueState>());
  const lastTurnActivityAtByTab = useRef(new Map<string, number>());
  // tl2056r1：turn_finalize_stall 每 episode 至多触发一次的闩（tab 集合）。
  // 工作面消失（tick 时判空）或新用户输入时解除——连续工作期=一个 episode。
  const finalizeStallFiredByTab = useRef(new Set<string>());
  // tl1403: tabId → move-start timestamp while a session-move follow hydration
  // (recovery fork/promote surface re-bind) is in flight. The stale-turn
  // watchdog consults this and exempts the tab — a quiet turn during the move
  // is the writer changing files, not a dead turn.
  const sessionMoveAtByTab = useRef(new Map<string, number>());
  // tl1303 ③: per-tab acceptance instant of a degraded steer that returned
  // steer_accepted — arms the pure-observation supervision window (see the
  // effect near useStaleTurnWatchdog). Cleared by the steer's own injection
  // event, any turn activity, or turn_done.
  const steerAcceptedAtByTab = useRef(new Map<string, number>());
  const runtimeEpochByTabRef = useRef(new Map<string, string>());
  const listedSessionIdentityByTabRef = useRef(new Map<string, TabMeta>());
  const appliedComposerProfileByTabRef = useRef(new Map<string, string>());
  const composerProfileInFlightByTabRef = useRef(new Map<string, { key: string; promise: Promise<boolean> }>());
  const composerProfileQueueByTabRef = useRef(new Map<string, Promise<void>>());
  const composerProfileLifecycleByTabRef = useRef(new Map<string, number>());
  const cancelReconcileTimers = useRef(new Map<string, number>());
  const stalePromptReconcileTimers = useRef(new Map<string, number>());
  // 任务469: per-tab debounce for the authoritative reconcile scheduled when a
  // prompt-kind wire event is dropped by a stale epoch/generation fence.
  // tl1444: every fenced event reconciles now, so the debounce serves all
  // kinds; fenceEpisodeReportedByTab rate-limits the CONTENT drop report to
  // one line per fence episode (cleared when an event admits again), while
  // prompt drops keep their per-event 469 report.
  const promptFenceReconcileTimers = useRef(new Map<string, number>());
  const fenceEpisodeReportedByTab = useRef(new Set<string>());
  // tl2003 验收②：fence episode 期间被丢的带 seq 内容事件的最早 seq（每
  // tab 取最小）。对账体（schedulePromptFenceReconcile）消费后清除——对账
  // 主动把它交给 projector.requestFenceBackfill 压游标请求权威重放，不再依
  // 赖「下一条放行事件暴露缺口」的被动假设（promote 重建/身份搬迁后后续事
  // 件可能全部 seq-less，缺口永不暴露）。prompt 卡片无 seq 不进本表。
  const fencedContentSeqByTab = useRef(new Map<string, number>());
  // Activation recency for the tab-state LRU.
  const tabLastActiveAt = useRef(new Map<string, number>());
  // Indirection so dispatchRuntimeStatusForTab (defined above reconcileTabRuntime)
  // can schedule an authoritative refetch after it rejects a stale snapshot.
  const scheduleStalePromptReconcileRef = useRef<(tabId: string) => void>(() => {});
  const [activeTabId, setActiveTabId] = useState<string | undefined>();
  const runtimeState = useRuntimeSession(activeTabId);
  const activeTabIdRef = useRef<string | undefined>(undefined);
  // tl2238 单一真相源化: the localStorage last-active mirror (task 126) is
  // retired together with its reader — activation state lives in exactly one
  // place (the backend's activeTabID); the frontend only mirrors it reactively.
  // Invalidates async navigation completions even for ABA switches where the
  // visible tab ID eventually returns to the original value.
  const activeNavigationSeqRef = useRef(0);
  const navigationSourcesRef = useRef(new Map<number, NavigationSourceSnapshot>());
  const { registerNavigationIntent, registeredNavigationIntent } = useNavigationIntentFence();
  // A render-triggering counter so that mutations to a non-active tab's state still
  // cause a re-render when that tab becomes active.
  const [, setVersion] = useState(0);
  // tl2100：settle-paced version bump。#185（Maximum update depth exceeded）的
  // 熔断机制：react-dom-client 在每次 commit 尾检查 root 是否仍有 pending lane
  // （:20021-20024，有则 nestedUpdateCount++，干净则清零），连续 50 轮后下一个
  // 任意 setState 在 enqueue 时抛出（:4915）——装机现场（build d36c416f6b）中
  // ChannelChatPanel onChange 的 setDraft 就是那个随机撞线者。
  //
  // 根因：tool 事件风暴（wire 泵逐事件 dispatchTo→bump，≈8/s）× 大会话慢渲染
  // （1461 条会话单次 load 457~900ms），渲染窗口内不断有新 bump 入队 → 每次
  // commit 收尾时 root 永不干净 → 计数只增不清。
  //
  // 修法（修模式不修形态，与 tl2029 同熔断点不同根因）：settle 节奏合流——
  // 一个 settle 周期的首个 bump 立即渲染（单次离散派发行为与从前逐字节一致，
  // 零回归）；渲染周期在途期间的 bump 只标脏，由下方 post-commit effect 排干，
  // 保证每次 commit 收尾 root 干净、计数清零，#185 从机制上不可达。风暴下
  // UI 以「每 settle 周期一渲」的最大可持续频率追平（空载时一个周期≈一帧）。
  // tl2029 扫描口径盲区（组件内死循环）不覆盖本形态：没有任何单组件在循环，
  // 是跨组件事件驱动的 commit 尾 pending 累积。
  const versionCycleOpenRef = useRef(false);
  const versionDirtyRef = useRef(false);
  const bump = useCallback(() => {
    if (!versionCycleOpenRef.current) {
      versionCycleOpenRef.current = true;
      setVersion((v) => v + 1);
      return;
    }
    versionDirtyRef.current = true;
  }, []);
  // 每个 commit 后运行：排干一个折叠周期。setVersion 只从事件任务与本 effect
  // （均在 commit 窗口外）发起，渲染在途期间绝不 enqueue。subagent live store
  // 的折叠 notify 同在此排干（tl2100 拍板 A）——置于 version 早退之前，纯 store
  // 风暴（不触发 bump 的形态）也能收周期。
  useEffect(() => {
    drainSubagentLiveStoreNotifications();
    if (!versionCycleOpenRef.current) return;
    if (versionDirtyRef.current) {
      versionDirtyRef.current = false;
      setVersion((v) => v + 1);
      return;
    }
    versionCycleOpenRef.current = false;
  });
  const notifyLiveListeners = useCallback((tabId: string) => {
    for (const listener of liveListenersByTabRef.current.get(tabId) ?? []) listener();
  }, [t]);
  const disposeComposerProfileState = useCallback((tabId: string) => {
    appliedComposerProfileByTabRef.current.delete(tabId);
    composerProfileInFlightByTabRef.current.delete(tabId);
    composerProfileQueueByTabRef.current.delete(tabId);
    composerProfileLifecycleByTabRef.current.set(
      tabId,
      (composerProfileLifecycleByTabRef.current.get(tabId) ?? 0) + 1,
    );
  }, []);
  const liveStore = useMemo<ControllerLiveStore>(() => ({
    subscribe(tabId, listener) {
      if (!tabId) return () => {};
      let listeners = liveListenersByTabRef.current.get(tabId);
      if (!listeners) {
        listeners = new Set();
        liveListenersByTabRef.current.set(tabId, listeners);
      }
      listeners.add(listener);
      return () => {
        listeners?.delete(listener);
        if (listeners?.size === 0) liveListenersByTabRef.current.delete(tabId);
      };
    },
    getSnapshot(tabId) {
      return tabId ? statesRef.current.get(tabId)?.live : undefined;
    },
    getModelActiveAt(tabId) {
      return tabId ? statesRef.current.get(tabId)?.turnModelActiveAt : undefined;
    },
  }), []);
  const beginActiveNavigation = useCallback(() => {
    activeNavigationSeqRef.current += 1;
    const seq = activeNavigationSeqRef.current;
    const sourceTabId = activeTabIdRef.current;
    const source: NavigationSourceSnapshot = {
      tabId: sourceTabId,
      state: sourceTabId ? statesRef.current.get(sourceTabId) : undefined,
      tab: sourceTabId ? listedSessionIdentityByTabRef.current.get(sourceTabId) : undefined,
    };
    navigationSourcesRef.current.clear();
    navigationSourcesRef.current.set(seq, source);
    registerNavigationIntent(seq);
    return seq;
  }, [registerNavigationIntent]);
  const snapshotNavigationSourceTab = useCallback((navigationSeq: number) => {
    const source = navigationSourcesRef.current.get(navigationSeq);
    if (!source?.tabId || source.tab || source.tabPromise) return;
    // Task 196: the switch-out half of a tab switch had no stage timing at all, so the
    // source tab's snapshot never showed up in desktop.log even when leaving a long
    // session was the slow part.
    const startedAt = performance.now();
    source.tabPromise = app.ListTabs()
      .then((tabs) => asArray(tabs).find((tab) => tab.id === source.tabId))
      .catch(() => undefined);
    void source.tabPromise.then((tab) => { source.tab = tab; });
    noteStageTiming(source.tabId, "switch-out:snapshot", performance.now() - startedAt);
  }, []);
  const isNavigationIntentCurrent = useCallback((seq: number): boolean => {
    return activeNavigationSeqRef.current === seq;
  }, []);
  const requireRegisteredNavigationIntent = useCallback(async (seq: number): Promise<void> => {
    const token = await registeredNavigationIntent(seq);
    if (!token) throw new Error("navigation intent registration failed");
    if (!isNavigationIntentCurrent(seq)) throw new Error("navigation intent was superseded");
  }, [isNavigationIntentCurrent, registeredNavigationIntent]);
  const navigationCompletionCurrent = useCallback((seq: number, kind: string, tabId: string): boolean => {
    if (activeNavigationSeqRef.current === seq) return true;
    addBreadcrumb(kind, `stale ${tabId} seq=${seq} current=${activeNavigationSeqRef.current}`);
    return false;
  }, []);

  // The active tab's current state, with a stable identity for cancel().
  const activeState = activeTabId ? getOrCreateState(statesRef.current, activeTabId) : initialState;
  const stateRef = useRef(activeState);
  const backendActiveTabIdRef = useRef<string | undefined>(undefined);
  const backendActivationPromises = useRef(new Map<string, Promise<boolean>>());
  // tl153候选（启动激活竞态根治）: true only when the most recent
  // activeTabFromBackend() result was the backend's own active=true tab (not
  // the provisional tabs[0] paint hint). The startup poll keeps going on
  // provisional results so a missed "tabs:restored" emit-before-subscribe race
  // cannot leave the frontend pinned to a non-authoritative fallback tab.
  const lastSyncAuthoritativeRef = useRef<boolean>(false);
  // The latest ticketed topic activation (StartTopicActivation). Registered
  // before the backend call returns so synchronously-emitted lifecycle events
  // always match; a terminal event arriving before the ticket is stashed and
  // replayed once the ticket lands.
  const pendingTopicActivationRef = useRef<PendingTopicActivation | undefined>(undefined);
  const topicActivationSeqRef = useRef(0);
  const readyMetaReconcileSeq = useRef(0);
  const readyMetaReconcileActive = useRef<{ tabId: string; seq: number } | undefined>(undefined);
  activeTabIdRef.current = activeTabId;
  stateRef.current = activeState;

  // Dispatch to a specific tab's state. If the tab doesn't have state yet, it's
  // created. Bumps the version so React re-renders when it becomes active.
  const dispatchTo = useCallback((tabId: string, action: Action) => {
    const states = statesRef.current;
    const prev = getOrCreateState(states, tabId);
    // Activity timestamps belong to one submitted turn. A new optimistic turn
    // must age from its own turnStartAt if turn_started is lost, not inherit an
    // old turn's already-stale wire timestamp and probe immediately.
    if (action.type === "user") {
      lastTurnActivityAtByTab.current.delete(tabId);
      // tl2056r1：新用户输入 = 新 episode，stall 闩与标记一并解除。
      finalizeStallFiredByTab.current.delete(tabId);
    }
    const next = reducer(prev, action);
    if (prev !== next) {
      // The store key is tab + path. A new generation must not join an old
      // read or pick up its page on retry if the replacement read fails.
      if ((action.type === "optimistic_meta" || action.type === "meta") && action.meta.sessionPath &&
          !sameGeneration(prev.meta?.sessionGeneration, action.meta.sessionGeneration)) {
        getTranscriptStore().evictTab(tabId, action.meta.sessionPath.trim());
      }
      states.set(tabId, next);
      // A tab with a live or in-flight turn is pinned out of transcript-store
      // eviction; its cached rows must survive until the turn settles.
      getTranscriptStore().setPinned(tabId, Boolean(next.running || next.turnActive || next.live));
      uiPerfTracker.onStateCommit();
      noteCommit(tabId, action); // tl1979: reducer-commit span（独立打点行）
      notifyLiveListeners(tabId);
      const streamDeltaOnly =
        (action.type === "stream_batch" ||
          (action.type === "event" && (action.e.kind === "text" || action.e.kind === "reasoning"))) &&
        prev.items === next.items &&
        prev.currentAssistant === next.currentAssistant &&
        prev.pendingUser === next.pendingUser &&
        prev.retry === next.retry &&
        prev.connecting === next.connecting;
      // Text/reasoning-only deltas only update the live stream — which the
      // frontend reads through its own subscription — so they must not bump the
      // full controller tree (the run-strip TPS estimate subscribes to the live
      // stream directly and updates itself).
      if (!streamDeltaOnly) bump();
    }
  }, [bump, notifyLiveListeners]);
  // tl1427：增强调用轨迹 sink——Composer 任意挂载点（App 主树 / decision
  // footer / channel 面板）经 draftRewriteTraceBridge 通报一次增强收尾，这里
  // 落成 trajectoryOnly notice。dispatchTo 稳定，effect 只挂一次；目标 tab 由
  // 调用方传入（split view 双 Composer 各自归属正确的 tab state）。
  useEffect(() => {
    setDraftRewriteTraceSink((tabId, outcome, elapsedMs) => {
      dispatchTo(tabId, {
        type: "draft_rewrite_trace",
        id: `drt-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        outcome,
        elapsedMs,
        createdAt: Date.now(),
      });
    });
    return () => setDraftRewriteTraceSink(undefined);
  }, [dispatchTo]);
  const clearBalanceForTab = useCallback((tabId: string): void => {
    invalidateSharedQuery("BalanceForTab", [tabId]);
    invalidateSharedQuery("MetaForTab", [tabId]);
    const seq = (balanceRefreshSeqByTab.current.get(tabId) ?? 0) + 1;
    balanceRefreshSeqByTab.current.set(tabId, seq);
    dispatchTo(tabId, { type: "balance", balance: { available: false, display: "" } });
  }, [dispatchTo]);

  const invalidateProviderStateForTab = useCallback((tabId: string): void => {
    balanceRefreshSeqByTab.current.set(
      tabId,
      (balanceRefreshSeqByTab.current.get(tabId) ?? 0) + 1,
    );
    modelSwitchSeqByTab.current.set(
      tabId,
      (modelSwitchSeqByTab.current.get(tabId) ?? 0) + 1,
    );
  }, []);

  const refreshBalanceForTab = useCallback(async (
    tabId: string,
    options: { apply?: () => boolean } = {},
  ): Promise<void> => {
    const seq = (balanceRefreshSeqByTab.current.get(tabId) ?? 0) + 1;
    balanceRefreshSeqByTab.current.set(tabId, seq);
    try {
      const balance = await app.BalanceForTab(tabId);
      if (balanceRefreshSeqByTab.current.get(tabId) !== seq) return;
      if (options.apply && !options.apply()) return;
      if (balance.err?.trim()) return;
      dispatchTo(tabId, { type: "balance", balance });
    } catch {
      // Balance is optional. Keep the last explicit cleared/unavailable state
      // instead of surfacing a provider-specific wallet failure in chat.
    }
  }, [dispatchTo]);

  const confirmBackendActiveTab = useCallback((tabId: string) => {
    backendActiveTabIdRef.current = tabId;
    dispatchTo(tabId, { type: "backend_activation_done" });
  }, [dispatchTo]);

  const reassertVisibleTabAfterStaleNavigation = useCallback(async (kind: string, staleTabId: string): Promise<void> => {
    // Backend navigation calls activate their result before returning. If a
    // newer tab click won in the frontend while that call was in flight, put
    // the backend back on the visible tab. Re-check after every await because
    // another click can supersede the target while SetActiveTab is running.
    for (;;) {
      const currentTabId = activeTabIdRef.current;
      if (!currentTabId) return;
      if (currentTabId === staleTabId) {
        confirmBackendActiveTab(currentTabId);
        return;
      }
      try {
        await app.SetActiveTab(currentTabId);
      } catch (err) {
        addBreadcrumb(kind, `stale reassert failed ${currentTabId}: ${errorMessage(err)}`);
        return;
      }
      if (activeTabIdRef.current === currentTabId) {
        confirmBackendActiveTab(currentTabId);
        addBreadcrumb(kind, `stale reasserted ${currentTabId}`);
        return;
      }
    }
  }, [confirmBackendActiveTab]);

  const trackBackendActivation = useCallback((tabId: string, promise: Promise<boolean>) => {
    backendActivationPromises.current.set(tabId, promise);
    void promise.finally(() => {
      if (backendActivationPromises.current.get(tabId) === promise) {
        backendActivationPromises.current.delete(tabId);
      }
    });
  }, []);

  const waitForBackendActiveTab = useCallback(async (tabId: string): Promise<boolean> => {
    const pending = backendActivationPromises.current.get(tabId);
    if (pending) {
      const activated = await pending.catch(() => false);
      if (!activated) return false;
    }
    return backendActiveTabIdRef.current === tabId && activeTabIdRef.current === tabId;
  }, []);

  const checkpointRefreshSeq = useRef(new Map<string, number>());
  const metaRefreshSeq = useRef(new Map<string, number>());
  const sessionLoadSeq = useRef(new Map<string, number>());
  const historyOlderSeq = useRef(new Map<string, number>());
  // Track when historyOlderLoading was armed and whether a store call is live.
  // A stuck loading flag with no in-flight promise is how the transcript
  // lock-out in task 101 happens; the guard self-heals from these.
  const historyOlderStartedAtByTab = useRef(new Map<string, number>());
  const historyOlderInFlightByTab = useRef(new Map<string, Promise<boolean>>());
  // tl2657: in-flight cross-page direct jump per tab, keyed by target turn —
  // same-target callers join, a different target never joins (never wrong-jump).
  const historyJumpInFlightByTab = useRef(new Map<string, { turn: number; run: Promise<boolean> }>());
  const cancelHydrateSeq = useRef(new Map<string, number>());
  const turnEventProjector = useRef(new TurnEventProjector()).current;
  // 任务469: a prompt stranded behind a stalled gap repair re-presents through
  // the authoritative backend replay (seq-less events bypass the projector)
  // instead of dying silently in the gap queue.
  turnEventProjector.onPromptsStranded((tabId) => replayPendingPromptsForActiveTab(tabId));
  const sessionLoadInFlight = useRef(new Map<string, { sessionPath: string; generation?: number; revision?: number; digest?: string; promise: Promise<void> }>());
  const transcriptSubscriptions = useRef(new Map<string, () => void>());
  const bumpMetaRefreshSeq = useCallback((tabId: string): number => {
    const seq = (metaRefreshSeq.current.get(tabId) ?? 0) + 1;
    metaRefreshSeq.current.set(tabId, seq);
    return seq;
  }, []);
  const metaRefreshCurrent = useCallback((tabId: string, seq: number): boolean => {
    return metaRefreshSeq.current.get(tabId) === seq;
  }, []);
  const invalidateOlderHistory = useCallback((tabId: string) => {
    historyOlderSeq.current.set(tabId, (historyOlderSeq.current.get(tabId) ?? 0) + 1);
    historyOlderStartedAtByTab.current.delete(tabId);
    if (historyOlderInFlightByTab.current.delete(tabId) && statesRef.current.get(tabId)?.historyOlderLoading) {
      dispatchTo(tabId, { type: "history_older_error" });
    }
  }, [dispatchTo]);
  const bumpSessionLoadSeq = useCallback((tabId: string, keepPaging = false): number => {
    bumpMetaRefreshSeq(tabId);
    invalidateSharedQuery("MetaForTab", [tabId]);
    if (!keepPaging) invalidateOlderHistory(tabId);
    const seq = (sessionLoadSeq.current.get(tabId) ?? 0) + 1;
    sessionLoadSeq.current.set(tabId, seq);
    return seq;
  }, [bumpMetaRefreshSeq, invalidateOlderHistory]);
  // Ref-resolved content updates flow from the transcript store into the tab's
  // state as id-keyed patches. Subscribed once per tab; released when the tab
  // state is dropped (close / single-surface prune).
  const ensureTranscriptSubscription = useCallback((tabId: string) => {
    if (transcriptSubscriptions.current.has(tabId)) return;
    const unsubscribe = getTranscriptStore().subscribe(tabId, (change) => {
      if (!statesRef.current.has(tabId)) return;
      dispatchTo(tabId, { type: "history_items_patch", patches: change.patches });
      const patchCount = Object.keys(change.patches).length;
      if (patchCount > 0) {
        recordFrontendDiagnostic("history", "history.items-patch", {
          patchCount,
          contentRevision: statesRef.current.get(tabId)?.historyLayoutRevision,
        });
      }
    });
    transcriptSubscriptions.current.set(tabId, unsubscribe);
  }, [dispatchTo]);
  const releaseTranscriptState = useCallback((tabId: string, opts?: { force?: boolean }) => {
    // Task 192: with the residency policy on, an active/running tab keeps its
    // whole live state across a switch-away — subscriptions, projector and
    // store stay, so switching back is a zero-reload return (the 1.34 feel).
    // Off falls through to the exact release below (zero regression).
    // 645b: 驻留是「切走保留」语义，关闭是终态——closeTab 在删 React state 之后
    // 调用本函数，此刻 active/live pin 尚未清（noteActiveTab/evictTab 都在其后），
    // 守卫若命中会留下「state 没了而订阅+投影器游标+store 还活着」的半释放：
    // keep_running 的后台事件经 getOrCreateState 重建无历史空壳，残留游标还会把
    // 复用同 id 新 tab 的小 seq 事件当重复丢弃（本文件 3290 行即注明 id 会复用）。
    // 关闭路径 force 全量释放，让「closing never reaches this guard」成为构造事实。
    if (!opts?.force && getTranscriptStore().shouldRetainOnSwitch(tabId)) {
      noteStageTiming(tabId, "switch-out:retained", performance.now());
      return;
    }
    // Reopening the same id must not join reads owned by the released tab.
    bumpSessionLoadSeq(tabId);
    sessionLoadInFlight.current.delete(tabId);
    // Task 196: releasing a tab is synchronous work (subscriptions, projector, store
    // eviction) and was invisible. Timed here so "switching out is slow" can be told
    // apart from "switching in is slow".
    const releaseStartedAt = performance.now();
    transcriptSubscriptions.current.get(tabId)?.();
    transcriptSubscriptions.current.delete(tabId);
    turnEventProjector.release(tabId);
    getTranscriptStore().evictTab(tabId);
    noteStageTiming(tabId, "switch-out:release", performance.now() - releaseStartedAt);
  }, [bumpSessionLoadSeq, turnEventProjector]);
  const sessionLoadCurrent = useCallback((tabId: string, seq: number): boolean => {
    return sessionLoadSeq.current.get(tabId) === seq;
  }, []);
  const bumpCancelHydrateSeq = useCallback((tabId: string): number => {
    const seq = (cancelHydrateSeq.current.get(tabId) ?? 0) + 1;
    cancelHydrateSeq.current.set(tabId, seq);
    return seq;
  }, []);
  const cancelHydrateCurrent = useCallback((tabId: string, seq: number): boolean => {
    return cancelHydrateSeq.current.get(tabId) === seq;
  }, []);
  // Meta reads also run inside hydration. Only a newer binding may start a replacement read.
  const followMoveRef = useRef<((id: string, meta: Meta) => Promise<boolean>) | undefined>(undefined);
  const loadMetaForTab = useCallback(async (tabId: string, pageApplied = false): Promise<Meta | undefined> => {
    const seq = bumpMetaRefreshSeq(tabId);
    const meta = await app.MetaForTab(tabId).catch(() => undefined);
    if (!metaRefreshCurrent(tabId, seq)) return undefined;
    const current = statesRef.current.get(tabId);
    const change = meta && sessionRefresh(current?.meta, meta, pageApplied);
    if (change === "ignore") return undefined;
    if (meta && change === "move" && !pageApplied) {
      if (current?.hydrateReason !== "resume-session") await followMoveRef.current?.(tabId, meta);
      return undefined;
    }
    if (meta?.runtime?.epoch) {
      runtimeEpochByTabRef.current.set(tabId, meta.runtime.epoch);
      // tl1653x: re-arm the projector's epoch in the same breath as the fence
      // anchor. Without this, the seq-gap back-fill that should restore
      // fence-dropped text/reasoning deltas dies at replayGap's epoch check
      // (projector still on the old epoch) and the thinking block only shows
      // up after a tab switch rebuilds the surface.
      turnEventProjector.reanchorEpoch(tabId, meta.runtime.epoch);
    }
    return meta;
  }, [bumpMetaRefreshSeq, metaRefreshCurrent]);
  const refreshMetaOnlyForTab = useCallback(async (tabId: string, pageApplied = false): Promise<Meta | undefined> => {
    const meta = await loadMetaForTab(tabId, pageApplied);
    if (meta !== undefined) dispatchTo(tabId, { type: "meta", meta });
    return meta;
  }, [dispatchTo, loadMetaForTab]);
  // tl1657: pending-card reconciliation for a compaction the webview never saw
  // start. A resume-triggered pressure compaction opens its pass during the Go
  // boot (autonomous-update resume), often BEFORE this window attached its
  // event subscription — CompactionStarted is lost (Wails events have no
  // replay), every later CompactionProgress lands on "no pending card
  // (dropped)", and the user watches the whole pass with zero readout. The tab
  // refresh batch polls the backend's in-flight snapshot and synthesizes the
  // compaction_started dispatch; the existing reducer reuses/creates the card
  // and every subsequent Progress/Done event attaches normally, so the card's
  // lifecycle stays aligned with started/failed (a pass that already sealed
  // reports running=false and builds nothing — no orphan card).
  //
  // tl2126 (Q2): the snapshot now carries the full live readout (done/total/
  // tokens/tps/segments), and the reconcile also serves the TAB-SWITCH-BACK
  // case the boot-race shape left open. When a pending card already survives
  // in the retained surface state, its progress is frozen at the pre-detach
  // readout (the detach window's Progress events are gone) — the reconcile
  // dispatches a compaction_progress with the live snapshot instead of
  // short-circuiting; without a card it synthesizes compaction_started
  // pre-loaded with the same readout. Either way the pending card (and the
  // 段进度悬浮卡) comes back in one dispatch and later Progress/Done events
  // attach normally.
  const reconcileCompactionStateForTab = useCallback(async (tabId: string): Promise<WireEvent | undefined> => {
    if (typeof app.CompactionStateForTab !== "function") return undefined;
    const state = await app.CompactionStateForTab(tabId).catch(() => undefined);
    if (!state?.running) return undefined;
    const current = statesRef.current.get(tabId);
    if (!current) return undefined;
    const compaction: WireCompaction = {
      trigger: state.trigger || "",
      done: state.done ?? 0,
      total: state.total ?? 0,
      tokens: state.tokens ?? 0,
      tokensPerSec: state.tokensPerSec ?? 0,
      ...(state.pass > 0 ? { pass: state.pass } : {}),
      ...(state.segments?.length ? { segments: state.segments } : {}),
      // tl2370: the reconcile snapshot carries the same 阶段/计数 rows —
      // 切标签回来恢复相同进度.
      ...(state.stage ? { stage: state.stage } : {}),
      ...(state.stats ? { stats: state.stats } : {}),
    };
    if (current.items.some((it) => it.kind === "compaction" && it.pending)) {
      return { kind: "compaction_progress", compaction } as WireEvent;
    }
    return { kind: "compaction_started", compaction } as WireEvent;
  }, []);

  const refreshMetaForTab = useCallback(async (tabId: string): Promise<void> => {
    const sessionSeq = sessionLoadSeq.current.get(tabId) ?? 0;
    const meta = await loadMetaForTab(tabId);
    if (meta === undefined || (sessionLoadSeq.current.get(tabId) ?? 0) !== sessionSeq) return;
    dispatchTo(tabId, { type: "meta", meta });
    const [context, effort, compaction] = await Promise.all([
      app.ContextUsageForTab(tabId).catch(() => undefined),
      app.EffortForTab(tabId).catch(() => undefined),
      reconcileCompactionStateForTab(tabId),
    ]);
    if ((sessionLoadSeq.current.get(tabId) ?? 0) !== sessionSeq) return;
    if (context !== undefined) dispatchTo(tabId, { type: "context", context });
    if (effort !== undefined) dispatchTo(tabId, { type: "effort", effort });
    if (compaction) dispatchTo(tabId, { type: "event", e: compaction });
  }, [dispatchTo, loadMetaForTab, reconcileCompactionStateForTab]);
  const bumpCheckpointRefreshSeq = useCallback((tabId: string): number => {
    const seq = (checkpointRefreshSeq.current.get(tabId) ?? 0) + 1;
    checkpointRefreshSeq.current.set(tabId, seq);
    return seq;
  }, []);
  const refreshCheckpoints = useCallback(async (tabId: string) => {
    const seq = bumpCheckpointRefreshSeq(tabId);
    const checkpoints = await app.CheckpointsForTab(tabId).catch(() => undefined);
    if (checkpointRefreshSeq.current.get(tabId) !== seq || checkpoints === undefined) return;
    dispatchTo(tabId, { type: "checkpoints", checkpoints: asArray(checkpoints) });
  }, [bumpCheckpointRefreshSeq, dispatchTo]);

  // P17: after every surface (re)build, re-render guidance that is still
  // durable in the session inbox. A degraded submit's optimistic row and ↪
  // bubble live only in tab state, so any replace drawing from a history page
  // or transcript-store snapshot taken before the inbox drain (reset on tab
  // switch, local-snapshot switch-back, session-changed reload) erases them
  // with no event ever restoring them. The reducer dedupes by inboxItemId and
  // the consume-time Steer event carries the same id, so this is idempotent.
  const reconcileQueuedGuidanceForTab = useCallback((tabId: string) => {
    if (typeof app.InboxSnapshot !== "function") return;
    void (async () => {
      const snapshot = await (app.InboxSnapshot as (id: string) => Promise<unknown>)(tabId).catch(() => undefined);
      const current = statesRef.current.get(tabId);
      if (!snapshot || !current) return;
      const previewBubbles = missingQueuedGuidanceBubbles(snapshot as import("./composerInboxQueue").InboxSnapshotLike, current.items);
      if (previewBubbles.length === 0) return;
      // 任务811: preview 气泡对跨会话消息只剩时间戳残片且无入口看全文——
      // queued 项正文在盘上，ReadInboxItem 换回全文再渲染（读失败保留 preview）。
      const bubbles = typeof app.ReadInboxItem === "function"
        ? await hydrateQueuedGuidanceBubbles(previewBubbles, (id) => app.ReadInboxItem(tabId, id))
        : previewBubbles;
      for (const bubble of bubbles) {
        dispatchTo(tabId, { type: "guidance_bubble", text: bubble.text, inboxItemId: bubble.inboxItemId, createdAt: bubble.createdAt });
      }
    })();
  }, [dispatchTo]);

  const loadSessionDataForTab = useCallback(async (
    tabId: string,
    reset = false,
    reason: HydrateReason = "startup",
    options: {
      skipHistory?: boolean;
      placeholderItems?: Item[];
      preserveCachedHistory?: boolean;
      sessionPath?: string;
      sessionRevision?: number;
      sessionDigest?: string;
      sessionGeneration?: number;
      cancelHydrateGeneration?: number;
      deferResetUntilHistory?: boolean; surfacePolicy?: HydrateSurfacePolicy;
    } = {},
  ) => {
    const surfacePolicy = options.surfacePolicy ?? "preserve-current"; const resetSurface = reset || surfacePolicy === "replace-surface";
    const stateMeta = statesRef.current.get(tabId)?.meta;
    const sessionPath = ("sessionPath" in options ? options.sessionPath ?? "" : stateMeta?.sessionPath ?? "").trim();
    const sessionRevision = "sessionRevision" in options ? options.sessionRevision : stateMeta?.sessionRevision;
    const sessionDigest = "sessionDigest" in options ? options.sessionDigest : stateMeta?.sessionDigest;
    const sessionGeneration = "sessionGeneration" in options ? options.sessionGeneration : stateMeta?.sessionGeneration;
    const canJoinInFlight = !resetSurface && !options.skipHistory;
    const shouldTrackInFlight = !options.skipHistory;
    if (canJoinInFlight) {
      const existing = sessionLoadInFlight.current.get(tabId);
      if (existing?.sessionPath === sessionPath && sameGeneration(existing.generation, sessionGeneration) &&
          existing.revision === sessionRevision && existing.digest === sessionDigest) return existing.promise;
    } else {
      sessionLoadInFlight.current.delete(tabId);
    }

    const promise = (async () => {
      const cancelHydrateGeneration = options.cancelHydrateGeneration;
      if (cancelHydrateGeneration !== undefined && !cancelHydrateCurrent(tabId, cancelHydrateGeneration)) return;
      // A cached switch keeps the store cursor. Its pending page must still
      // reach the model if the freshness check decides to reuse that window.
      const seq = bumpSessionLoadSeq(tabId, !resetSurface);
      const hydrateStartedAt = Date.now();
      let skipHistory = Boolean(
        options.skipHistory ||
        (options.preserveCachedHistory && !resetSurface && hasReusableCachedTranscript(statesRef.current.get(tabId), sessionPath, sessionRevision, sessionDigest)),
      );
      // 任务580 (switch-back freshness): the reuse branch above trusts the
      // resident surface without asking whether the session grew while the tab
      // was away — a background inbox turn consumed by the idle bridge, a
      // collab message, any other writer. The 2026-10-07 report: the consumed
      // message never showed up, and switching away and back kept serving the
      // stale resident transcript with zero fetches and zero reconciles. Before
      // committing to the fetch-free switch, compare the resident page
      // fingerprint against a fresh branch-meta read (sidecar file — no
      // history decode): a match keeps the fast path fast, a mismatch (or an
      // unreadable meta — freshness then unprovable) drops back to the bounded
      // latest-page fetch. Caller-contract skips keep that contract only while
      // the surface holds no rows (Task 232's reset-emptied local-snapshot
      // peek); over resident rows they reconcile too (tl1518).
      let freshMeta: Meta | undefined;
      let residentStale = false;
      // tl2310 实测数③：过期重载的证据在重载前抓取——旧驻留 items（id 序列
      // 供 append-only 前缀判定）与旧记录字节。只在真正走向重载的分支抓取。
      let staleReloadEvidence: { items: readonly { id: string }[]; bytes: number } | undefined;
      // tl1332 (tl1083 §5.1 最小档): when the freshness gate un-skips a
      // resident page heavy enough that the full reload re-filled thousands of
      // rows on the main thread (the 45MB switch-back stall), degrade to a
      // shallow tail-window first paint now + a chunked full-page fill in the
      // background — the switch-tab shape of the cold-open LoadSessionTail
      // (任务831③) first paint. Small pages keep the byte-identical legacy
      // path; an evicted (non-resident) target is a cold open, out of scope.
      let tailFirstFill = false;
      // tl1518: the gate above used to run only for skip decisions made HERE
      // (`!options.skipHistory`). switch-tab's caller-contract skip (the
      // local-snapshot fast path) bypassed it entirely, so a turn that had
      // already SETTLED behind the surface — reply in the jsonl, live rows
      // never applied — kept serving the pre-turn transcript with zero
      // fetches on every switch-back (任务726 re-routes only the
      // still-running case), and closing/reopening the tab was the only
      // recovery. The gate now also applies to a caller skip over resident
      // rows; the reset-emptied peek (zero rows) keeps its fetch-free
      // contract.
      const callerSkipRequested = Boolean(options.skipHistory);
      const gateApplies = !callerSkipRequested
        || callerSkipOwesFreshnessGate(callerSkipRequested, statesRef.current.get(tabId)?.items.length ?? 0);
      if (skipHistory && gateApplies) {
        const resident = statesRef.current.get(tabId);
        freshMeta = await loadMetaForTab(tabId);
        if (!sessionLoadCurrent(tabId, seq)) return;
        residentStale = !residentSurfaceFresh(resident, freshMeta);
        if (residentStale) {
          tailFirstFill = residentPageHeavy(getTranscriptStore().sessionStats(tabId, sessionPath));
          skipHistory = false;
          // tl2310 实测数③：重载前的旧驻留快照（items id 序列 + 记录字节）。
          // 字节从 store 取（residentSurfaceFresh 用的同一 resident state 的
          // 记录字节在 store 侧口径一致）。
          const residentItems = resident?.items;
          if (residentItems && residentItems.length > 0) {
            staleReloadEvidence = {
              items: residentItems,
              bytes: getTranscriptStore().sessionStats(tabId, sessionPath)?.bodyBytes ?? 0,
            };
          }
        }
      }
      // Task 123: record which branch decided, so the monitor board can answer
      // "did this switch reuse the cache" without guessing from timings.
      // Task 151 (B-level): when the resident cache was vetoed, log WHY —
      // empty items vs sessionPath spelling drift — with both paths, so the
      // 2026-09-17 "why is fork开发 reloading 6.8 s" investigation no longer
      // stalls at a bare reason label.
      // Task 232: a reset-surface reload empties the surface; when the
      // decision still reuses the cache, history comes from the local
      // transcript-store snapshot instead of a backend round trip.
      const surfaceEmptyAtHydrate = (statesRef.current.get(tabId)?.items.length ?? 0) === 0;
      // Task 228 audit m4: the fallthrough label used to be one flat
      // "no-reusable-cache" for two different decisions — a target that was
      // never resident (LRU-miss, the normal cold-open path) and a target
      // whose resident copy failed the reuse fingerprint (a veto). Name each
      // decision what it is: backend-fetch for the cold open, cache-vetoed
      // for the fingerprint rejection.
      const residentVeto = !options.skipHistory && !skipHistory && !resetSurface
        ? explainReusableCache(statesRef.current.get(tabId), sessionPath)
        : "";
      const hydrateDecisionReason = options.skipHistory && skipHistory
        ? "caller"
        : skipHistory
          ? surfaceEmptyAtHydrate
            ? "local-snapshot"
            : "preserveCachedHistory"
          : resetSurface
            // Task 268 (6.4): one word "reset" hid two different triggers with
            // opposite cost semantics — a caller-requested reset rebuilds the
            // surface by contract, while replace-surface comes from the policy
            // branch. Split at the judgement point so the 69% bucket becomes
            // attributable (which caller wants a rebuild vs which policy does).
            ? reset ? "reset" : "replace-surface"
            : residentStale
              // 任务580: the resident copy was reusable but provably stale —
              // the meta fingerprint moved while the tab was away.
              // tl1332: "-tail-first" marks the degraded two-phase shape
              // (shallow tail page now, chunked full-page fill behind) so the
              // monitor board can tell it from the plain full reload.
              ? (tailFirstFill ? "resident-stale-tail-first" : "resident-stale")
              : residentVeto
                ? "cache-vetoed"
                : "backend-fetch";
      noteHydrateDecision({
        tabId,
        sessionPath,
        skipHistory,
        reason: hydrateDecisionReason,
      });
      if (residentVeto) {
        reportFrontendLog("session-monitor", "hydrate cache veto", `tab=${tabId} ${residentVeto}`, "info");
      }
      const deferResetUntilHistory = Boolean(surfacePolicy === "preserve-current" && (options.deferResetUntilHistory ?? true) && resetSurface && !skipHistory);
      // Request seq alone cannot stop clear→mode-switch races: a load started
      // after clear with stale meta.sessionPath must also be rejected.
      const stillCurrent = () => {
        if (!sessionLoadCurrent(tabId, seq)) return false;
        if (cancelHydrateGeneration !== undefined && !cancelHydrateCurrent(tabId, cancelHydrateGeneration)) return false;
        const meta = statesRef.current.get(tabId)?.meta;
        return hydrateIdentityCurrent(sessionPath, sessionGeneration, meta?.sessionPath, meta?.sessionGeneration);
      };
      if (!stillCurrent()) return;
      addBreadcrumb("tab.hydrate", `start ${reason} ${tabId}`);
      // Task 268 (6.1): open a new stage group for THIS hydrate. Every stage
      // timed below joins this seq, so a summary can never assemble rows from
      // two switches even when this hydrate exits before writing its total.
      // tl2310: 同一 seq 也是分层关联计时的前端半边（Go 聚合行 tab#seq 的
      // seq 来源）；采集器在此开组，validity 段回填从 hydrate 起点的差值。
      const switchTraceSeq = noteBeginSwitch(tabId);
      const traceCollector = beginSwitchTrace(tabId, switchTraceSeq, isSessionMonitorEnabled());
      traceCollector.noteState(hydrateDecisionReason);
      traceCollector.noteValidity(Date.now() - hydrateStartedAt);
      ensureTranscriptSubscription(tabId);
      dispatchTo(tabId, { type: "hydrate_start", reason, placeholderItems: resolveHydratePlaceholders(options.placeholderItems) });
      // tl2103: the「加载中…」spinner has a hard upper bound. A hydrate whose
      // backend read never settles (lost bridge call, lock-queue starvation)
      // used to spin forever; the watchdog surfaces the failure banner after
      // HYDRATE_WATCHDOG_MS instead. The fired callback re-checks that this
      // run is still the current one and its spinner is still up, so a
      // completed/superseded hydrate turns the stale timer into a no-op.
      let hydrateWatchdog: ReturnType<typeof setTimeout> | undefined = setTimeout(() => {
        const state = statesRef.current.get(tabId);
        if (!sessionLoadCurrent(tabId, seq) || !hydrateWatchdogShouldFire(state, reason)) return;
        const timeoutText = t("history.hydrateTimeout", { seconds: Math.round(HYDRATE_WATCHDOG_MS / 1000) });
        addBreadcrumb("tab.hydrate", `watchdog timeout ${tabId} ms=${HYDRATE_WATCHDOG_MS}`);
        reportFrontendLog("session-monitor", "hydrate watchdog timeout", `tab=${tabId} reason=${reason} ms=${HYDRATE_WATCHDOG_MS}`, "warn");
        dispatchTo(tabId, { type: "hydrate_error", reason, error: timeoutText });
        dispatchTo(tabId, { type: "local_notice", level: "warn", text: timeoutText, preserveRuntime: true });
      }, HYDRATE_WATCHDOG_MS);
      const disarmHydrateWatchdog = () => {
        if (hydrateWatchdog !== undefined) {
          clearTimeout(hydrateWatchdog);
          hydrateWatchdog = undefined;
        }
      };
      if (resetSurface && !deferResetUntilHistory && stillCurrent()) {
        // 任务675: a surface reset invalidates the projector cursor with it —
        // a backend turn that is already live (session rebind, one-click
        // analysis) must be replayed from the ledger floor onto the fresh
        // surface, not continue appending to events the wipe just discarded.
        turnEventProjector.release(tabId);
        dispatchTo(tabId, { type: "reset" });
      }
      const requiresVisibleTab = reason === "startup" || reason === "switch-tab" || reason === "open-topic";
      const stillVisible = () => !requiresVisibleTab || activeTabIdRef.current === tabId;
      const foregroundTurnActive = (): boolean => {
        const state = statesRef.current.get(tabId);
        return Boolean(state?.running || state?.turnActive || state?.pendingPrompt);
      };
      const noteFailure = (label: string, err: unknown) => {
        addBreadcrumb("tab.hydrate", `${label} failed ${tabId}: ${errorMessage(err)}`);
      };

      // Task 400 (upstream #11282): the history failure paths threw away the
      // reader's own error, leaving the banner's Details to repeat the fixed
      // headline. `onError` captures the cause so the hydrate_error below can
      // surface it; every other label keeps discarding it as before.
      const loadTimed = async <T,>(label: string, load: () => Promise<T>, onError?: (err: unknown) => void): Promise<T | undefined> => {
        const startedAt = Date.now();
        addBreadcrumb("tab.hydrate", `${label} start ${reason} ${tabId}`);
        try {
          const value = await load();
          const elapsed = Date.now() - startedAt;
          addBreadcrumb("tab.hydrate", `${label} done ${reason} ${tabId} ms=${elapsed}`);
          reportStageTiming(tabId, `${reason}:${label}`, elapsed);
          return value;
        } catch (err) {
          noteFailure(label, err);
          onError?.(err);
          return undefined;
        }
      };

      const historyStartedAt = Date.now();
      const toolOwner = reason === "open-topic" ? toolPageOwner(statesRef.current.get(tabId)) : undefined;
      let historyLoadCause: unknown;
      let projection = skipHistory && surfaceEmptyAtHydrate
        ? // Task 232: local snapshot onto the emptied surface; fall back to
          // the real fetch when the LRU lost it (genuine eviction).
          getTranscriptStore().peek(tabId, sessionPath)
        : undefined;
      if (skipHistory && surfaceEmptyAtHydrate && projection === undefined) skipHistory = false;
      if (!skipHistory && projection === undefined) {
        if (!resetSurface) invalidateOlderHistory(tabId);
        // 任务676: the read landing while a writer holds the session files
        // (busy/lock contention — 671's root on the read side) is transient;
        // a manual retry always succeeded, so give the read a BOUNDED silent
        // auto-retry (500ms × 3) before giving up. Any successful attempt
        // heals without a banner; only a fully exhausted budget falls through
        // to the manual-retry banner below. Each retry re-checks stillCurrent
        // so a tab the user already left neither retries nor reports failure.
        const attemptHistoryLoad = () =>
          loadTimed("history", () =>
            // Resident LRU only when the caller keeps cache; reset/no-cache re-fetch.
            getTranscriptStore().loadLatest(tabId, sessionPath, {
              // tl1332: on the degraded resident-stale shape this first fetch is
              // the FIRST-PAINT tail window only (12 turns); the full-depth page
              // is re-fetched and applied in chunks by the background fill below.
              turns: tailFirstFill ? HISTORY_TAIL_FIRST_TURNS : HISTORY_PAGE_TURNS,
              preferResident: shouldPreferResidentHistory(resetSurface, options.preserveCachedHistory),
              // 任务580: when the switch-back freshness check un-skipped this
              // hydrate, expectedRevision/Digest carry the FRESH meta values —
              // the caller's snapshot predates the append that made the resident
              // stale, and binding the fetch to it would defeat the store's own
              // resident-shortcut veto.
              expectedRevision: freshMeta?.sessionRevision ?? sessionRevision,
              expectedDigest: freshMeta?.sessionDigest ?? sessionDigest,
              // 任务 451 分相打点：loadLatest 内部（bridge 往返 / 记录换转）逐段
              // 上报，`<reason>:history/<phase>` 进入 desktop.log（>=150ms）与
              // summary 行，回答"history 这 1.4s 花在后端还是前端"。
              onPhase: (phase, ms) => reportStageTiming(tabId, `${reason}:history/${phase}`, ms),
            }),
            (err) => { historyLoadCause = err; },
          );
        projection = await runBoundedAutoRetry(attemptHistoryLoad, {
          shouldContinue: stillCurrent,
          onRetry: (n) => {
            addBreadcrumb("tab.hydrate", `history auto-retry ${n}/${HISTORY_AUTO_RETRY_LIMIT} ${tabId}`);
            reportFrontendLog("history-paging", "history auto-retry", `tab=${tabId} attempt=${n} cause=${errorMessage(historyLoadCause)}`, "info");
          },
        });
        // Task 268 (6.2): the hot switch-tab path only had one `switch-tab:history`
        // blob — the 54 slow events could not tell bridge round trip from store
        // application. Same split Task 196 built for resume-session: read is the
        // load round trip (this point), apply is the controller dispatch below.
        noteStageTiming(tabId, "hydrate:read", Date.now() - historyStartedAt);
        // tl2310: 装配段前半（bridge 读）进采集器；append-only 判定在页到达
        // 后立即比对（projection 仍在本闭包作用域内）。
        traceCollector.noteRead(Date.now() - historyStartedAt);
        if (staleReloadEvidence && projection) {
          traceCollector.noteStaleReload(
            staleReloadEvidence.items,
            projection.items,
            staleReloadEvidence.bytes,
            getTranscriptStore().sessionStats(tabId, sessionPath)?.bodyBytes ?? 0,
          );
        }
      }

      if (!stillCurrent()) return;
      if (!skipHistory && projection === undefined) {
        // Task 400: the banner's Details now repeats hydrateError verbatim, so
        // it must carry the reader's own failure (permission/corruption/…)
        // instead of the fixed headline. The in-transcript notice keeps the
        // short summary — it is a status line, not a diagnosis panel.
        const errText = hydrateFailureDetail(
          t("history.failedLoadHistory"),
          historyLoadCause,
          (causeText) => t("history.failedLoadHistoryDetail", { reason: causeText }),
        );
        dispatchTo(tabId, { type: "hydrate_error", reason, error: errText });
        // Hydration failure is not turn completion; keep any raced Ask/approval blocked.
        dispatchTo(tabId, { type: "local_notice", level: "warn", text: t("history.failedLoadHistory"), preserveRuntime: true });
        disarmHydrateWatchdog();
        addBreadcrumb("tab.hydrate", `history failed ${tabId} ms=${Date.now() - historyStartedAt}`); return;
      }
      const applyProj = projection && {
        items: projection.items, revision: projection.revisionKnown ? projection.revision : undefined, digest: projection.digest || undefined,
      };
      const applyMode = hydratedHistoryApplyMode(skipHistory, projection !== undefined, foregroundTurnActive(), statesRef.current.get(tabId), applyProj);
      // tl1705: the fetched page landing (or not landing) on the surface used
      // to be observable only on the reuse branch — an apply-mode "skip" over
      // a FETCHED page (skipHistory already false) fell through both log
      // branches below with zero trace, so "fetched 671 ms, surface unchanged"
      // could not be attributed afterwards (the 20261119 collab-line report).
      // One line per fetched page states the verdict and its inputs.
      const residentRevisionBeforeApply = statesRef.current.get(tabId)?.historyRevision;
      const appliedRevision = applyProj?.revision;
      if (applyMode === "skip" && projection !== undefined && !skipHistory) {
        reportFrontendLog(
          "history-paging",
          "history apply skipped",
          `tab=${tabId} fetched=${projection.items.length} items revision=${appliedRevision ?? "-"} residentRevision=${residentRevisionBeforeApply ?? "-"} running=${foregroundTurnActive()} newer=${projectionNewerThanResident(statesRef.current.get(tabId), applyProj)} staleResident=${isStaleResidentProjection(statesRef.current.get(tabId), applyProj)} scope=${reason}`,
          "warn",
        );
      }
      if (projection !== undefined && applyMode !== "skip") {
        const historyApplyStartedAt = Date.now();
        const items = settledPageTools(projection.items, toolOwner, statesRef.current.get(tabId));
        if (deferResetUntilHistory && stillCurrent() && !foregroundTurnActive()) {
          // 任务675: same cursor/surface co-invalidation as the immediate reset
          // branch above — see the release note there.
          turnEventProjector.release(tabId);
          dispatchTo(tabId, { type: "reset" });
        }
        const page = {
          items,
          startTurn: projection.startTurn,
          totalTurns: projection.totalTurns,
          hasOlder: projection.hasOlder,
          revision: projection.revisionKnown ? projection.revision : undefined,
          digest: projection.digest || undefined,
        };
        if (applyMode === "prepend") {
          dispatchTo(tabId, { type: "history_prepend", ...page, removeIds: duplicateLiveItemIds(projection.items, statesRef.current.get(tabId)?.items ?? []) });
        } else if (applyMode === "rebase") {
          // 任务726: 活动轮上的过时驻留页被更新页换底，live 尾部由 reducer 的
          // 稳定 id 并集保留（task 316）。这条路径此前不存在——页被 "skip"
          // 丢弃，transcript 停在 turn 前的表面直到投影器自己追平。
          dispatchTo(tabId, { type: "history_rebase", ...page });
          reportFrontendLog(
            "history-paging",
            "history rebase applied",
            `tab=${tabId} seq=${currentSwitchSeq(tabId)} items=${projection.items.length} turns=${projection.startTurn}-${projection.endTurn}/${projection.totalTurns} revision=${projection.revisionKnown ? projection.revision : "-"} ms=${Date.now() - historyStartedAt}`,
            "info",
          );
        } else {
          // tl1705: a replace whose revision reads OLDER than the resident
          // page is silently dropped by the reducer — log the would-reject
          // verdict so a revision rollback (recovery fork / cross-lineage
          // rebind) is attributable from desktop.log alone.
          if (historyRevisionIsOlder(residentRevisionBeforeApply, appliedRevision)) {
            reportFrontendLog(
              "history-paging",
              "history replace would be rejected (resident revision ahead)",
              `tab=${tabId} residentRevision=${residentRevisionBeforeApply ?? "-"} incomingRevision=${appliedRevision ?? "-"} items=${projection.items.length} scope=${reason}`,
              "warn",
            );
          }
          dispatchTo(tabId, { type: "history_replace", ...page });
        }
        reportFrontendLog(
          "history-paging",
          "history page applied",
          `tab=${tabId} mode=${applyMode} items=${projection.items.length} turns=${projection.startTurn}-${projection.endTurn}/${projection.totalTurns} revision=${appliedRevision ?? "-"} residentRevision=${residentRevisionBeforeApply ?? "-"} scope=${reason}`,
          "info",
        );
        noteStageTiming(tabId, "hydrate:apply", Date.now() - historyApplyStartedAt);
        // tl2310: 装配段后半（store 应用 dispatch）。
        traceCollector.noteApply(Date.now() - historyApplyStartedAt);
        addBreadcrumb(
          "tab.hydrate",
          `history page ${tabId} items=${projection.items.length} turns=${projection.startTurn}-${projection.endTurn}/${projection.totalTurns} ms=${Date.now() - historyStartedAt}`,
        );
        if (reason === "switch-tab") {
          addBreadcrumb(
            "tab.switch",
            `history-done ${tabId} items=${projection.items.length} turns=${projection.startTurn}-${projection.endTurn}/${projection.totalTurns} ms=${Date.now() - historyStartedAt}`,
          );
        }
      } else if (skipHistory) {
        const skipReason = options.skipHistory ? "local-snapshot" : "cached-transcript";
        addBreadcrumb("tab.hydrate", `history skipped ${tabId} reason=${skipReason}`);
        // The fast path is the thing users notice as "fast", and the thing they notice as
        // "slow" when it stops applying. Recording which reason won makes both diagnosable.
        reportFrontendLog("history-paging", "history fetch skipped", `tab=${tabId} reason=${skipReason} scope=${reason}`);
        if (reason === "switch-tab") {
          addBreadcrumb("tab.switch", `history-done ${tabId} skipped ms=${Date.now() - historyStartedAt}`);
        }
      }

      if (!stillCurrent()) return;
      dispatchTo(tabId, { type: "hydrate_done", completed: true });
      disarmHydrateWatchdog();
      reconcileQueuedGuidanceForTab(tabId);
      // 任务178（重开重弹）: hydrate 是时序上最靠后的权威时刻——历史已落地、
      // 状态已存在。转后台期间挂起的 ask 若在本 tab 状态/meta 建立前就到达并
      // 被 fence 吞掉，此前各路对账未必补得上；这里若本地没有面板，就向后端
      // 再要一次重放（重放只重发当前 controller 真实挂起的 prompt，后端无挂起
      // 时是纯 no-op，无僵尸风险）。
      if (shouldReplayPendingPromptsAfterHydrate(statesRef.current.get(tabId))) {
        replayPendingPromptsForActiveTab(tabId);
      }
      const hydrateElapsed = Date.now() - hydrateStartedAt;
      addBreadcrumb("tab.hydrate", `done ${reason} ${tabId} ms=${hydrateElapsed}`);
      reportStageTiming(tabId, `${reason}:total`, hydrateElapsed);
      reportStageSummary(tabId, reason);
      // tl2310: 装配落定——启动视口/发送就绪观察（实测数①②；采样关闭时
      // 采集器内部零轮询零回传）。观察起点在 hydrate_done 之后，视口段从
      // transcript 首帧埋点取数（组件层零改动）。
      traceCollector.observeSendReady({
        getMeta: () => statesRef.current.get(tabId)?.meta,
        residency: getTranscriptStore().switchResidencySnapshot(),
      });
      if (reason === "startup") {
        // 任务 824 ③: 启动 hydrate 的到达时刻上报（每 tab 一次，fire-and-
        // forget）。只观测，不进入任何加载决策。
        reportBootHydrateArrival(tabId, hydrateElapsed);
      }

      // tl1332 (tl1083 §5.1 最小档): background history fill for the degraded
      // resident-stale switch. The shallow tail page above already painted and
      // hydrate_done fired; this pass re-fetches the full-depth page and
      // applies it in bounded chunks (history_prepend, newest-older chunk
      // first so the oldest chunk lands last and historyStartTurn ends at the
      // page start) with a yield between chunks — no single main-thread task
      // carries the multi-thousand-row refill that made 45MB switch-backs
      // stall. Stage readings `<reason>:fill:apply` per chunk and
      // `<reason>:fill:total` are the tl1083 §6.4 evidence.
      //
      // historyOlderLoading is armed for the fill's duration: it is the
      // existing loadOlder concurrency gate, so a user "load earlier" during
      // the fill queues through loadOlder's own retry instead of interleaving
      // prepends out of order.
      let backgroundHistoryFill: Promise<void> = Promise.resolve();
      if (tailFirstFill && projection !== undefined) {
        backgroundHistoryFill = (async () => {
          const fillStartedAt = Date.now();
          // Let the tail-page paint win a frame before the fill round trip.
          await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
          if (!stillCurrent()) return;
          dispatchTo(tabId, { type: "history_older_start" });
          let dispatchedAny = false;
          // Backstop: paths that exit before the first prepend must not leave
          // historyOlderLoading armed (same contract as the loadOlder finally).
          const clearOlderGateIfOrphaned = () => {
            if (dispatchedAny || !sessionLoadCurrent(tabId, seq)) return;
            const state = statesRef.current.get(tabId);
            if (state?.historyOlderLoading) dispatchTo(tabId, { type: "history_older_error" });
          };
          try {
            // tl2645: the fill reads the full page WITHOUT committing it to
            // the resident session. The store cursor must stay on the painted
            // tail page until every chunk has landed, so an interrupted fill
            // leaves manual paging on a cursor the user actually saw, and a
            // mid-fill eviction is never resurrected by the completion.
            const deferredPage = await loadTimed("history fill", () => getTranscriptStore().loadLatestDeferred(tabId, sessionPath, {
              turns: HISTORY_PAGE_TURNS,
            }));
            if (!stillCurrent()) return;
            if (deferredPage === undefined || deferredPage.projection.items.length === 0) {
              // The tail page stands; the store keeps its cursor, so manual
              // "load earlier" still pages the rest in.
              reportFrontendLog("session-monitor", "hydrate tail-first fill unavailable", `tab=${tabId} seq=${currentSwitchSeq(tabId)}`, "warn");
              return;
            }
            if (foregroundTurnActive()) {
              // A turn went live between paint and fill: the live tail owns the
              // surface (same rule as the reconcile path); paging and later
              // reconciles heal the prefix.
              reportFrontendLog("session-monitor", "hydrate tail-first fill skipped live turn", `tab=${tabId} seq=${currentSwitchSeq(tabId)}`, "info");
              return;
            }
            const pageItems = deferredPage.projection.items;
            const pageRevision = deferredPage.projection.revisionKnown ? deferredPage.projection.revision : undefined;
            const pageDigest = deferredPage.projection.digest || undefined;
            const chunks = planHistoryFillChunks(pageItems.length, HISTORY_FILL_CHUNK_ITEMS);
            for (let i = chunks.length - 1; i >= 0; i -= 1) {
              if (!stillCurrent()) return;
              if (!getTranscriptStore().isResident(tabId, sessionPath)) {
                // tl2645: the resident was evicted mid-fill (close, budget,
                // rebinding). Painting more chunks onto a surface the store no
                // longer backs would strand rows with no paging cursor, and
                // committing would resurrect the evicted session.
                reportFrontendLog("session-monitor", "hydrate tail-first fill aborted evicted resident", `tab=${tabId} seq=${currentSwitchSeq(tabId)} applied=${dispatchedAny ? "partial" : "none"}`, "info");
                return;
              }
              if (foregroundTurnActive()) {
                reportFrontendLog("session-monitor", "hydrate tail-first fill paused live turn", `tab=${tabId} seq=${currentSwitchSeq(tabId)} applied=${dispatchedAny ? "partial" : "none"}`, "info");
                return;
              }
              const [from, to] = chunks[i];
              const chunkStartedAt = Date.now();
              dispatchTo(tabId, {
                type: "history_prepend",
                items: pageItems.slice(from, to),
                removeIds: [],
                startTurn: fillChunkStartTurn(pageItems, from, to, deferredPage.projection.startTurn),
                totalTurns: deferredPage.projection.totalTurns,
                // tl2645: while older chunks of this same page are still
                // unpainted, the surface must keep offering "load earlier" —
                // the page-level hasOlder only describes the OLDEST chunk.
                hasOlder: i > 0 ? true : deferredPage.projection.hasOlder,
                revision: pageRevision,
                digest: pageDigest,
              });
              dispatchedAny = true;
              reportStageTiming(tabId, `${reason}:fill:apply`, Date.now() - chunkStartedAt);
              if (i > 0) await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
            }
            // Every chunk landed: the store cursor may now follow the page the
            // surface actually shows. A false return means the resident was
            // replaced/evicted while painting — its newer state owns the cursor.
            if (!deferredPage.commit()) {
              reportFrontendLog("session-monitor", "hydrate tail-first fill commit skipped", `tab=${tabId} seq=${currentSwitchSeq(tabId)}`, "warn");
            }
            reportStageTiming(tabId, `${reason}:fill:total`, Date.now() - fillStartedAt);
            addBreadcrumb("tab.hydrate", `tail-first fill ${tabId} chunks=${chunks.length} items=${pageItems.length} ms=${Date.now() - fillStartedAt}`);
            reportFrontendLog("session-monitor", "hydrate tail-first fill done", `tab=${tabId} seq=${currentSwitchSeq(tabId)} chunks=${chunks.length} items=${pageItems.length} ms=${Date.now() - fillStartedAt}`, "info");
          } finally {
            clearOlderGateIfOrphaned();
          }
        })();
      }

      // Phase 2: local ancillary data. It stays inside the same in-flight
      // promise so duplicate ready/startup hydrations coalesce, but it runs
      // after hydrate_done so slow Wails calls don't keep the visible transcript
      // in a loading state.
      await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
      if (!stillCurrent()) return;
      if (!stillVisible()) {
        addBreadcrumb("tab.hydrate", `ancillary skipped inactive ${reason} ${tabId}`);
        return;
      }
      // 任务580: on the fetch-free switch the freshness check already read the
      // meta this hydrate validated against — reuse it instead of a second
      // MetaForTab round trip. A fetched page reloads meta as before (the page
      // may have moved past the pre-fetch snapshot).
      let meta = skipHistory && freshMeta !== undefined ? freshMeta : await loadTimed("meta", () => loadMetaForTab(tabId));
      if (!stillCurrent()) return;
      if (!stillVisible()) {
        addBreadcrumb("tab.hydrate", `meta ignored inactive ${reason} ${tabId}`);
        return;
      }
      if (meta !== undefined) dispatchTo(tabId, { type: "meta", meta });
      // Task 123 phase 2: a fingerprint mismatch no longer blocks ancillary
      // loads. The first exact page is already painted; reconcile re-reads the
      // pair in the background and replaces history only when fingerprints agree.
      // tl1332: when the tail-first fill owns this switch it subsumes the
      // reconcile (same full-depth page fetch, fresher binding) — running both
      // would interleave two replace streams on one surface.
      let backgroundReconcile: Promise<void> = Promise.resolve();
      if (meta !== undefined && projection !== undefined && !skipHistory && !tailFirstFill &&
        !foregroundTurnActive() && !historyFingerprintMatchesMeta(projection, meta)) {
        const seedMeta = meta;
        backgroundReconcile = (async () => {
          // Task 268 (6.3): the 19 second-scale reconcile events had no inner
          // stages — read is already timed as `switch-tab:history reconcile`;
          // record the apply leg plus its cardinality so "what did reconcile do"
          // is answerable (items/turns/attempt per the research report 6.3).
          const reconcileStartedAt = Date.now();
          let currentMeta = seedMeta;
          let appliedItems = 0;
          let appliedTurns = "";
          let appliedAttempt = 0;
          for (let attempt = 0; attempt < 2; attempt += 1) {
            const reconciledProjection = await loadTimed("history reconcile", () => getTranscriptStore().loadLatest(tabId, sessionPath, {
              turns: HISTORY_PAGE_TURNS,
              preferResident: false,
              expectedRevision: currentMeta?.sessionRevision,
              expectedDigest: currentMeta?.sessionDigest,
            }));
            if (!stillCurrent() || !stillVisible() || reconciledProjection === undefined) return;
            const reconciledMeta = await loadTimed("meta reconcile", () => loadMetaForTab(tabId));
            if (!stillCurrent() || !stillVisible() || reconciledMeta === undefined) return;
            currentMeta = reconciledMeta;
            dispatchTo(tabId, { type: "meta", meta: reconciledMeta });
            if (!foregroundTurnActive() && historyFingerprintMatchesMeta(reconciledProjection, reconciledMeta)) {
              const applyStartedAt = Date.now();
              dispatchTo(tabId, {
                type: "history_replace",
                items: reconciledProjection.items,
                startTurn: reconciledProjection.startTurn,
                totalTurns: reconciledProjection.totalTurns,
                hasOlder: reconciledProjection.hasOlder,
                revision: reconciledProjection.revisionKnown ? reconciledProjection.revision : undefined,
                digest: reconciledProjection.digest || undefined,
              });
              noteStageTiming(tabId, `${reason}:reconcile:apply`, Date.now() - applyStartedAt);
              appliedItems = reconciledProjection.items.length;
              appliedTurns = `${reconciledProjection.startTurn}-${reconciledProjection.endTurn}/${reconciledProjection.totalTurns}`;
              appliedAttempt = attempt + 1;
              break;
            }
            if (foregroundTurnActive()) break;
          }
          if (appliedItems > 0 || appliedAttempt > 0) {
            reportFrontendLog(
              "tab-switch",
              "reconcile applied",
              `tab=${tabId} seq=${currentSwitchSeq(tabId)} attempt=${appliedAttempt} items=${appliedItems} turns=${appliedTurns} ms=${Date.now() - reconcileStartedAt}`,
            );
          }
        })();
      }
      const ancillaryStartedAt = Date.now();
      const loadAncillary = async <T,>(label: string, load: () => Promise<T>): Promise<T | undefined> => {
        return loadTimed(`ancillary ${label}`, load);
      };
      // Task 151 (B-level follow-up): checkpoints joined the same parallel
      // batch as effort/jobs/context. It used to run strictly after them,
      // which serialized the slowest backend call behind three already-parallel
      // ones on every switch. Visibility is still enforced before dispatching
      // results (below), not before fetching, so a background tab only skips
      // the dispatch, not the fetch it already paid for.
      // Task 363 ⑥: the effort leg is the can-send input of the composite —
      // time it on its own so the e2e line below can pair hydrate vs ancillary
      // attribution (the other three legs already report their own timings).
      let effortLegMs = 0;
      const [effort, jobs, context, checkpoints] = await Promise.all([
        loadAncillary("effort", async () => {
          const effortLegStartedAt = Date.now();
          try {
            return await app.EffortForTab(tabId);
          } finally {
            effortLegMs = Date.now() - effortLegStartedAt;
          }
        }),
        loadAncillary("jobs", () => app.JobsForTab(tabId)),
        loadAncillary("context", () => app.ContextUsageForTab(tabId)),
        loadAncillary("checkpoints", () => app.CheckpointsForTab(tabId)),
      ]);
      if (!stillCurrent()) return;
      if (effort !== undefined) dispatchTo(tabId, { type: "effort", effort });
      if (jobs !== undefined) dispatchTo(tabId, { type: "jobs", jobs: asArray(jobs) });
      if (context !== undefined) dispatchTo(tabId, { type: "context", context });
      // Task 363 ⑥ end-to-end caliber: one number for "open a history topic
      // until a message can be sent" — hydrate (history read+apply) plus the
      // ancillary batch whose effort leg feeds the composer control. The
      // acceptance line is <2s; the stage-table entry feeds the monitor board
      // and the dedicated log line is unconditional because topic opens are
      // user-rare (same reasoning as the hydrate summary). Other hydrate
      // reasons keep their existing per-stage reporting only.
      if (reason === "open-topic") {
        const e2eMs = Date.now() - hydrateStartedAt;
        reportStageTiming(tabId, "open-topic:e2e", e2eMs);
        reportFrontendLog(
          "tab-switch",
          "open-topic e2e",
          `tab=${tabId} seq=${currentSwitchSeq(tabId)} e2e=${Math.round(e2eMs)}ms hydrate=${Math.round(hydrateElapsed)}ms ancillary=${Math.round(Date.now() - ancillaryStartedAt)}ms effort=${Math.round(effortLegMs)}ms`,
        );
      }
      // Signal ContextPanel to re-fetch now that ancillary data (context,
      // effort, jobs) has landed. Without this, the right-side panel keeps
      // stale RequestCount / ElapsedMs / SessionCost from before a session
      // rebind because its refreshKey (dockRefreshKey) only bumps on turn_done.
      dispatchTo(tabId, { type: "context_panel_refresh" });
      await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
      if (!stillCurrent()) return;
      if (!stillVisible()) {
        addBreadcrumb("tab.hydrate", `checkpoints skipped inactive ${reason} ${tabId}`);
        return;
      }
      // Task 151: checkpoints already fetched in the parallel batch above; the
      // old strictly-serial fetch here was removed. Only the (cheap) dispatch
      // waits for visibility.
      if (checkpoints !== undefined) dispatchTo(tabId, { type: "checkpoints", checkpoints: asArray(checkpoints) });
      addBreadcrumb("tab.hydrate", `ancillary ${reason} ${tabId} ms=${Date.now() - ancillaryStartedAt}`);
      void refreshBalanceForTab(tabId, {
        apply: () => sessionLoadCurrent(tabId, seq) && stillVisible(),
      });
      // Join the background fingerprint reconcile so the in-flight marker covers
      // it, without having delayed ancillary or checkpoints.
      await Promise.all([backgroundReconcile, backgroundHistoryFill]);
    })();
    if (shouldTrackInFlight) {
      sessionLoadInFlight.current.set(tabId, { sessionPath, generation: sessionGeneration, revision: sessionRevision, digest: sessionDigest, promise });
    }
    try {
      await promise;
    } finally {
      if (sessionLoadInFlight.current.get(tabId)?.promise === promise) {
        sessionLoadInFlight.current.delete(tabId);
      }
    }
  }, [bumpSessionLoadSeq, cancelHydrateCurrent, dispatchTo, invalidateOlderHistory, loadMetaForTab, refreshBalanceForTab, reconcileQueuedGuidanceForTab, sessionLoadCurrent, turnEventProjector]);

  const resetTurnEventProjection = useCallback(async (tabId: string, replay: TurnEventReplayView): Promise<boolean> => {
    const state = statesRef.current.get(tabId);
    if (!state) return false;
    const sessionPath = state.meta?.sessionPath?.trim() ?? "";
    const expectedEpoch = replay.runtimeEpoch?.trim() ?? "";
    ensureTranscriptSubscription(tabId);
    const projection = await getTranscriptStore().loadLatest(tabId, sessionPath, {
      turns: HISTORY_PAGE_TURNS,
      preferResident: false,
      expectedRevision: replay.transcriptRevision,
      expectedDigest: replay.transcriptDigest,
    });
    if (!projection) return false;
    const current = statesRef.current.get(tabId);
    if (!current || (current.meta?.sessionPath?.trim() ?? "") !== sessionPath) return false;
    if (expectedEpoch && runtimeEpochByTabRef.current.get(tabId) !== expectedEpoch) return false;
    if (replay.transcriptRevision !== undefined && projection.revisionKnown) {
      if (projection.revision < replay.transcriptRevision) return false;
      if (
        projection.revision === replay.transcriptRevision &&
        replay.transcriptDigest &&
        projection.digest !== replay.transcriptDigest
      ) {
        return false;
      }
    }
    if (
      projection.revisionKnown &&
      typeof current.historyRevision === "number" &&
      current.historyRevision > projection.revision
    ) return false;
    if (
      projection.revisionKnown &&
      current.historyRevision === projection.revision &&
      current.historyDigest &&
      projection.digest !== current.historyDigest
    ) return false;
    // A replay whose projection is byte-identical to what the tab already holds has
    // nothing to apply, and rebasing anyway is not free: history_rebase clears
    // historyOlderLoading, which drops whatever older-history page is in flight and
    // surfaces it as "earlier conversation could not be loaded". Skipping the no-op
    // rebase keeps that page alive.
    if (
      projection.revisionKnown &&
      current.historyRevision === projection.revision &&
      current.historyDigest &&
      projection.digest === current.historyDigest
    ) return true;
    dispatchTo(tabId, {
      type: "history_rebase",
      items: projection.items,
      startTurn: projection.startTurn,
      totalTurns: projection.totalTurns,
      hasOlder: projection.hasOlder,
      revision: projection.revisionKnown ? projection.revision : undefined,
      digest: projection.digest || undefined,
    });
    // Task 316 observability: after the stable-id union merge, a surviving
    // same-id pair means BOTH keys missed (only id-less rows can collapse that
    // way) — the forensic scene the research asked to keep logging instead of
    // silently re-rendering. seq= ties the line to 268's switch grouping (one
    // probe, both consumers of the same hydrate chain). statesRef may lag one
    // tick behind the dispatch; a lag reads as a missed warning, never a false
    // one, which is the safe direction for a diagnostic.
    const mergedItems = statesRef.current.get(tabId)?.items ?? [];
    const dupsAfterMerge = countSameIdDuplicates(mergedItems);
    if (dupsAfterMerge > 0) {
      reportFrontendLog(
        "session-monitor",
        "merge-dedup-miss",
        `tab=${tabId} seq=${currentSwitchSeq(tabId)} where=history_rebase dups=${dupsAfterMerge}`,
        "warn",
      );
    }
    return true;
  }, [dispatchTo, ensureTranscriptSubscription]);

  useEffect(() => {
    turnEventProjector.bindReset(resetTurnEventProjection);
    return () => turnEventProjector.unbindReset(resetTurnEventProjection);
  }, [resetTurnEventProjection, turnEventProjector]);

  // tl2216 P0-1（投递活性对账/停滞看门狗，修模式不修形态）: the push channel has
  // zero liveness contract (no ack / probe / resubscribe — bridge.ts:2995). When
  // it dies the four defenses (fence/水位线/turnId-guard/孪生折叠) all sit
  // downstream of handleWireEvent and have no event to adjudicate — the exact
  // 「wire 在发、UI 不消费」 silence of the 20261214 tl2215 window. The five-station
  // model already reports the two ends (wire-arrive / subscription-deliver) and
  // the projector cursor is the surface's consumed high-water mark; the ledger's
  // `latest` is the发端's. Comparing them on a timer IS the delivery-liveness
  // reconcile: ledger advancing ∧ surface stalled (or a gap repair stuck) ⇒ the
  // push path is dead ⇒ pull self-heal (hydrate reload = the automated 「关 tab
  // 重开」, which the tl2215 evidence proved restores the surface). Idempotent &
  // bounded: the projector re-arms one episode per threshold (checkDeliveryStall),
  // and only the active tab is inspected (background webviews throttle timers —
  // task 341 / the finalize-stall watchdog's discipline).
  const deliveryStallHeal = useCallback((tabId: string, reason: string) => {
    reportFrontendLog(
      "delivery-watchdog",
      "render-delivery stalled; pulling authoritative surface",
      `tab=${tabId} reason=${reason}`,
      "warn",
    );
    void loadSessionDataForTab(tabId, true, "delivery-stall").catch(() => {});
  }, [loadSessionDataForTab]);
  useEffect(() => {
    turnEventProjector.onDeliveryStall(deliveryStallHeal);
    return () => turnEventProjector.onDeliveryStall(undefined);
  }, [deliveryStallHeal, turnEventProjector]);
  useEffect(() => {
    if (!activeTabId) return;
    const timer = window.setInterval(() => {
      turnEventProjector.checkDeliveryStall(activeTabId, Date.now());
    }, DELIVERY_STALL_TICK_MS);
    return () => { window.clearInterval(timer); };
  }, [activeTabId, turnEventProjector]);

  // On-demand full content for a ref-replaced history field (entries carrying
  // refs[] ship a ≤4KiB preview inline). Resolves through the transcript
  // store, which patches the projected items by stable id on completion. The
  // rendering layer calls this when a truncated entry scrolls into view.
  const requestHistoryFullContent = useCallback(async (entryId: string, field: string): Promise<string | undefined> => {
    const tabId = activeTabIdRef.current;
    if (!tabId) return undefined;
    ensureTranscriptSubscription(tabId);
    return getTranscriptStore().requestFullContent(tabId, entryId, field);
  }, [ensureTranscriptSubscription]);

  const loadOlderHistory = useCallback(async function loadOlder(tabId?: string, targetTurn?: number, trigger: HistoryLoadTrigger = "retry", isRetry = false): Promise<boolean> {
    const targetTabId = tabId || activeTabIdRef.current;
    if (!targetTabId) return false;
    // Reuse an in-flight page instead of failing closed (task 101 P1): a
    // second scroll / retry while the store is busy joins the same promise.
    // The identity-retry below must not join itself, so isRetry skips the map.
    if (!isRetry) {
      const inFlight = historyOlderInFlightByTab.current.get(targetTabId);
      if (inFlight) return inFlight;
    }

    // ── tl2657 跨页直达与回底 ──────────────────────────────────────────────
    // 两个分支复用 older 请求的 loading 闸与 in-flight 纪律：同一时刻仍只有
    // 一个历史页请求在飞，迟到响应由 store 代次防护与调用 seq 丢弃。
    const jumpState = statesRef.current.get(targetTabId);
    const jumpSessionPath = jumpState?.meta?.sessionPath ?? "";
    if (trigger === "question-jump-latest") {
      // 跳转后的「回到底部」：窗口停在中段页时，底部锚要的是 loadLatest
      // 整页替换 + 跟尾，而不是把当前窗口滚到它的底。失败静默保留在用正文
      // （草稿与分页入口不动），用户可再次点击。
      const runLatest = (async (): Promise<boolean> => {
        try {
          const projection = await getTranscriptStore().loadLatest(targetTabId, jumpSessionPath);
          if (!projection) return false;
          dispatchTo(targetTabId, {
            type: "history_replace",
            items: projection.items,
            startTurn: projection.startTurn,
            totalTurns: projection.totalTurns,
            hasOlder: projection.hasOlder,
            revision: projection.revisionKnown ? projection.revision : undefined,
            digest: projection.digest || undefined,
            retainPendingSubmission: true,
          });
          addBreadcrumb("tab.hydrate", `history jump-latest ${targetTabId} turns=${projection.startTurn}-${projection.endTurn}/${projection.totalTurns}`);
          return true;
        } catch (err) {
          reportFrontendLog("history-paging", "jump-latest unavailable", `tab=${targetTabId} err=${errorMessage(err)}`, "warn");
          return false;
        } finally {
          historyOlderInFlightByTab.current.delete(targetTabId);
        }
      })();
      historyOlderInFlightByTab.current.set(targetTabId, runLatest);
      return runLatest;
    }
    if (trigger === "question-jump" && targetTurn !== undefined && jumpState
      && shouldJumpDirectly(jumpState.historyStartTurn, targetTurn)) {
      // 目标问在当前窗口一次 prepend 预算（HISTORY_JUMP_MAX_TURNS）够不着：
      // 逐页线性补读按距离放大请求数与正文装载量——改走 BeforeTurn 直达页
      // 整窗替换。目标页与最新内容之间的空档按跨页语义保留（不拼接、不错
      // 跳）；失败路径不 publish，正文与分页入口原样保留。
      const inFlightJump = historyJumpInFlightByTab.current.get(targetTabId);
      // 同目标的在途直达可以 join；不同目标不 join——store 的代次单飞会让
      // 后到的直达快速失败，导航层 retry 再按新目标发一次（宁可不跳不错跳）。
      if (inFlightJump && inFlightJump.turn === targetTurn) return inFlightJump.run;
      const jumpTurn = targetTurn;
      let runJump: Promise<boolean>;
      runJump = (async (): Promise<boolean> => {
        dispatchTo(targetTabId, { type: "history_older_start" });
        try {
          const result = await getTranscriptStore().loadPageNearTurn(
            targetTabId, jumpSessionPath, jumpTurn + 1, historyDirectJumpBudget());
          if (!result || result.kind === "exhausted") {
            dispatchTo(targetTabId, { type: "history_older_error", error: "history page unavailable" });
            reportFrontendLog("history-paging", "direct jump page unavailable", `tab=${targetTabId} turn=${jumpTurn + 1}`, "warn");
            return false;
          }
          dispatchTo(targetTabId, {
            type: "history_replace",
            items: result.items,
            startTurn: result.startTurn,
            totalTurns: result.totalTurns,
            hasOlder: result.hasOlder,
            revision: result.revisionKnown ? result.revision : undefined,
            digest: result.digest || undefined,
            retainPendingSubmission: true,
          });
          addBreadcrumb("tab.hydrate", `history direct-jump ${targetTabId} turn=${jumpTurn + 1} page=${result.startTurn}-${result.endTurn}/${result.totalTurns}`);
          return true;
        } catch (err) {
          dispatchTo(targetTabId, { type: "history_older_error", error: errorMessage(err) });
          reportFrontendLog("history-paging", "direct jump failed", `tab=${targetTabId} turn=${jumpTurn + 1} err=${errorMessage(err)}`, "warn");
          return false;
        } finally {
          // 同 turn 的在途条目必然是本 run（同目标重复调用已在上面 join 返回），
          // 不需要引用 runJump 自身（TS2454：闭包早于赋值）。
          const entry = historyJumpInFlightByTab.current.get(targetTabId);
          if (entry && entry.turn === jumpTurn) historyJumpInFlightByTab.current.delete(targetTabId);
          const settled = statesRef.current.get(targetTabId);
          if (settled?.historyOlderLoading) dispatchTo(targetTabId, { type: "history_older_error" });
        }
      })();
      historyJumpInFlightByTab.current.set(targetTabId, { turn: targetTurn, run: runJump });
      return runJump;
    }

    let state = statesRef.current.get(targetTabId);
    // Task 384 (A′+C①): the self-heal runs BEFORE every gate — a stuck
    // loading flag must be resettable no matter which gate would otherwise
    // fire (the 0831 loading-leak lesson: an unreachable self-heal = a
    // permanently stuck "loading"). Running sessions reach it too.
    // Task 445: the identity-retry re-entry (`isRetry`) SKIPS this gate —
    // the outer call still owns the spinner when it re-asks after a
    // mid-flight generation change (model switch snapshot), so gating on
    // `historyOlderLoading` here used to short-circuit the retry into a
    // silent drop ("older page abandoned") and the user had to scroll again.
    // The retry is seq-guarded below like any other request, and the outer
    // finally still owns the stuck-loading backstop for both calls.
    if (!isRetry && state?.historyOlderLoading) {
      // Self-heal a stuck loading gate (task 101 P0): loading true with no
      // live store call is the lock-out that used to require closing the tab.
      const startedAt = historyOlderStartedAtByTab.current.get(targetTabId) ?? 0;
      const staleMs = Date.now() - startedAt;
      const thresholdMs = 15_000;
      if (startedAt <= 0 || staleMs >= thresholdMs) {
        dispatchTo(targetTabId, {
          type: "history_older_error",
          error: staleMs >= thresholdMs ? "stale loading gate reset" : "loading gate reset",
        });
        reportFrontendLog("history-paging", "older loading self-healed", `tab=${targetTabId} ageMs=${staleMs}`, "warn");
        state = statesRef.current.get(targetTabId);
      }
      if (state?.historyOlderLoading) {
        // Task 384 (C②): zero-silent skip paths — the gate is still loading
        // and not yet stale; the in-flight store call owns the spinner.
        reportFrontendLog("history-paging", "older skipped", `tab=${targetTabId} reason=loading-in-progress ageMs=${staleMs}`, "info");
        return false;
      }
    }
    // Task 384 (A′): `historyHasOlder` is the only remaining hard gate. The
    // old `state.running` refusal is removed — a live turn appends at the
    // TAIL while a history page prepends at the HEAD, and the existing
    // generation checks below (revision/digest fingerprints, request seq,
    // double dedupe, identity-retry) already cover the collision surface
    // (task-384 调研: three protections verified). If the turn later ends the
    // session (compact/rewind generation change), the fingerprint check
    // discards the in-flight page with a logged rejection.
    if (!state?.historyHasOlder) return false;
    const sessionPath = state.meta?.sessionPath ?? "";
    const sessionRevision = state.meta?.sessionRevision ?? state.historyRevision;
    // 任务 523: the session generation is the request-time identity token — a
    // rebase/rewind, session clear, or lease handoff bumps it while plain tail
    // growth leaves it alone, which is exactly the distinction the old
    // whole-session revision/digest equality could not make on a live turn.
    const sessionGeneration = state.meta?.sessionGeneration;
    const pageBudget = historyPageRequestBudget(state.historyStartTurn, state.historyTotalTurns, targetTurn);
    const requestSeq = (historyOlderSeq.current.get(targetTabId) ?? 0) + 1;
    historyOlderSeq.current.set(targetTabId, requestSeq);
    recordFrontendDiagnostic("history", "history.older-request", {
      trigger, intent: activeNavigationSeqRef.current, targeted: targetTurn !== undefined,
    });
    ensureTranscriptSubscription(targetTabId);
    dispatchTo(targetTabId, { type: "history_older_start" });
    historyOlderStartedAtByTab.current.set(targetTabId, Date.now());
    const startedAt = Date.now();
    const run = (async (): Promise<boolean> => {
    try {
      const result = await getTranscriptStore().loadOlder(targetTabId, sessionPath, pageBudget);
      if (historyOlderSeq.current.get(targetTabId) !== requestSeq) {
        // A newer request owns the spinner now. It set historyOlderLoading itself, so
        // leaving it alone is correct - but if it already finished and cleared the flag,
        // this page must not revive it. Nothing to do either way; the finally block is
        // what guarantees the flag cannot be left set by this call.
        return false;
      }
      const current = statesRef.current.get(targetTabId);
      if (!current) return false;
      const currentRevision = current?.meta?.sessionRevision ?? current?.historyRevision;
      // 任务 523: history is append-only at the tail, so "same revision/digest
      // as at request time" was a criterion a live turn always broke — every
      // tool call rewrites the transcript, the captured fingerprint never
      // matched on response, and the page died as "history identity changed"
      // (26× in desktop.log). The gate now reads the dimension that actually
      // distinguishes safe from unsafe: a monotonic ledger revision means tail
      // growth over an unchanged prefix (rewrites are rejected upstream — the
      // epoch-bound cursor comes back stale, or the store returns a fresh
      // reload page), and the session generation still rejects rebases and
      // transcript swaps. Digest equality is gone: any append changes it.
      const revisionCompat = (expected: number | undefined, actual: number | undefined) =>
        expected === undefined || expected <= 0 ? true : actual !== undefined && actual >= expected;
      // A replace-level hydrate while the page was in flight clears
      // historyOlderLoading; a metadata or canonical-identity change also
      // makes the page belong to a different transcript generation.
      const sameTranscript = (current.meta?.sessionPath ?? "") === sessionPath;
      const generationMatches = sameGeneration(sessionGeneration, current.meta?.sessionGeneration);
      const pageMatchesGeneration = result === undefined ||
        revisionCompat(sessionRevision, result.revisionKnown ? result.revision : undefined);
      if (!current.historyOlderLoading || !sameTranscript || !generationMatches ||
        !revisionCompat(sessionRevision, currentRevision) || !pageMatchesGeneration) {
        // A turn-event replay that rebased the transcript while this page was in flight
        // discards it by design; the same transcript then simply asks again, once, rather
        // than showing "earlier conversation could not be loaded" for a recoverable
        // scheduling collision. A different transcript is never retried. (Task 445:
        // the retry bypasses the loading gate above — the outer call owns the
        // spinner, so the gate used to bounce the re-ask into a silent drop.)
        if (sameTranscript && generationMatches && !isRetry) return await loadOlder(targetTabId, targetTurn, trigger, true);
        dispatchTo(targetTabId, { type: "history_older_error", error: "会话内容已变化，请重试" });
        reportFrontendLog("history-paging", "older page rejected", `tab=${targetTabId} reason=identity-changed`, "warn");
        return false;
      }
      if (result?.kind === "exhausted") {
        // Task 255: the store itself reports nothing older (single source of
        // truth). Syncing the UI flag here is what breaks the millis-retry
        // loop - the two layers used to disagree forever and every retry
        // re-entered the store's early-out as "history page unavailable".
        dispatchTo(targetTabId, { type: "history_older_exhausted" });
        reportFrontendLog("history-paging", "no older history left", `tab=${targetTabId} trigger=${trigger}`, "info");
        return false;
      }
      if (!result) {
        // Two different endings used to share one error string, so a transcript
        // that simply has nothing older showed up as a failure (task 101 P2).
        // A superseded page stays an error; an exhausted history is not one.
        if (!current.historyHasOlder) {
          dispatchTo(targetTabId, { type: "history_older_exhausted" });
          reportFrontendLog("history-paging", "no older history left", `tab=${targetTabId} trigger=${trigger}`, "info");
          return false;
        }
        dispatchTo(targetTabId, { type: "history_older_error", error: "history page unavailable" });
        reportFrontendLog("history-paging", "older page unavailable", `tab=${targetTabId} trigger=${trigger}`, "warn");
        return false;
      }
      if (result.kind === "reload") {
        // The cursor went stale (session rewritten): the store reloaded the
        // latest page; replace instead of prepend.
        dispatchTo(targetTabId, {
          type: "history_replace",
          items: result.items,
          startTurn: result.startTurn,
          totalTurns: result.totalTurns,
          hasOlder: result.hasOlder,
          revision: result.revisionKnown ? result.revision : undefined,
          digest: result.digest || undefined,
          // tl2645: same-transcript reload — the page was read while the
          // unconfirmed submission was still optimistic-only, so the pending
          // row survives the replace and the original receipt identifies it.
          retainPendingSubmission: true,
        });
      } else {
        dispatchTo(targetTabId, {
          type: "history_prepend",
          items: result.prependItems,
          removeIds: result.removeIds,
          startTurn: result.startTurn,
          totalTurns: result.totalTurns,
          hasOlder: result.hasOlder,
          revision: result.revisionKnown ? result.revision : undefined,
          digest: result.digest || undefined,
        });
      }
      addBreadcrumb(
        "tab.hydrate",
        `history older ${targetTabId} trigger=${trigger} kind=${result.kind} items=${result.kind === "prepend" ? result.prependItems.length : result.items.length} turns=${result.startTurn}-${result.endTurn}/${result.totalTurns} ms=${Date.now() - startedAt}`,
      );
      return true;
    } catch (err) {
      if (historyOlderSeq.current.get(targetTabId) !== requestSeq) return false;
      if (!statesRef.current.has(targetTabId)) return false;
      dispatchTo(targetTabId, { type: "history_older_error", error: errorMessage(err) });
      addBreadcrumb("tab.hydrate", `history older failed ${targetTabId}: ${errorMessage(err)}`);
      return false;
    } finally {
      // historyOlderLoading doubles as the gate for the next request, so any path that
      // returns without clearing it locks the transcript out of older history for the rest
      // of the session - the spinner stays up and every later attempt is rejected at the
      // guard. The successful paths already clear it via history_prepend/history_replace;
      // this is the backstop for the ones that return early.
      if (historyOlderSeq.current.get(targetTabId) === requestSeq) {
        historyOlderInFlightByTab.current.delete(targetTabId);
        historyOlderStartedAtByTab.current.delete(targetTabId);
        const settled = statesRef.current.get(targetTabId);
        if (settled?.historyOlderLoading) {
          dispatchTo(targetTabId, { type: "history_older_error" });
          addBreadcrumb("tab.hydrate", `history older abandoned ${targetTabId} trigger=${trigger}`);
          reportFrontendLog("history-paging", "older page abandoned", `tab=${targetTabId} trigger=${trigger}`, "warn");
        }
      }
    }
    })();
    historyOlderInFlightByTab.current.set(targetTabId, run);
    return run;
  }, [dispatchTo, ensureTranscriptSubscription]);

  const activeTabFromBackend = useCallback(async (): Promise<{ tab: TabMeta | undefined; authoritative: boolean }> => {
    const tabs = asArray(await app.ListTabs().catch(() => [] as TabMeta[]));
    for (const tab of tabs) {
      if (!olderSessionGeneration(statesRef.current.get(tab.id)?.meta, tab)) listedSessionIdentityByTabRef.current.set(tab.id, tab);
    }
    const backendActive = tabs.find((tab) => tab.active);
    if (backendActive) {
      return { tab: backendActive, authoritative: true };
    }
    // tl2238 单一真相源化: the localStorage remembered hint (task 126) is
    // RETIRED. The backend now seeds activeTabID from the persisted intent
    // BEFORE any restored skeleton publishes (app_tabs.go
    // seedRestoredActiveTabIntent), so a snapshot that shows tabs but no
    // active flag only occurs when the persisted intent itself failed
    // admission. Picking the remembered id here would resurrect the second
    // source of truth (and its write-back race, tl2193); tabs[0] stays a
    // provisional paint hint only — authoritative=false, so callers must NOT
    // confirmBackendActiveTab on it and the startup poll keeps going until an
    // authoritative snapshot or the "tabs:restored" settle event lands.
    return { tab: tabs[0], authoritative: false };
  }, []);

  // snapshotAt is the promptEventClock() reading taken after the backend call
  // produced `tab`. The reducer uses it to ignore snapshots that predate a
  // live approval/ask event (#6429).
  const dispatchRuntimeStatusForTab = useCallback((tabId: string, tab: RuntimeMetaSnapshot, snapshotAt?: number) => {
    const foregroundRunning = foregroundRunningFromRuntimeMeta(tab);
    const runtimeEpoch = tab.runtime?.epoch;
    const latestEventSeq = tab.turnEventSeq ?? 0;
    // 任务675: the Go meta marshals TurnReplayAfter with omitempty, so a live
    // FIRST turn (replayAfter = turnStartSeq-1 = 0) arrives as undefined and
    // used to seed the projector cursor at `latest` — every head event below
    // it (turn_started, the first settled segments) silently skipped, with the
    // back-fill self-sealed behind latest == projected. A turn id on the
    // snapshot means the floor is real: reconstruct the omitted zero.
    const replayAfterSeq = tab.turnId ? (tab.turnReplayAfterSeq ?? 0) : tab.turnReplayAfterSeq;
    turnEventProjector.observeRuntime(tabId, runtimeEpoch, latestEventSeq, replayAfterSeq, foregroundRunning && Boolean(tab.turnId));
    // Will the reducer reject this as a snapshot that predates the live prompt?
    // Computed on pre-dispatch state so we can schedule an authoritative
    // refetch when a stale idle snapshot is ignored.
    const rejectedStaleIdle = !tab.pendingPrompt && runtimeSnapshotPredatesPrompt(statesRef.current.get(tabId), snapshotAt);
    dispatchTo(tabId, {
      ...backendStatusFromRuntimeMeta(tab),
      snapshotAt,
    });
    // backend_status reconciliation can clear a live prompt from frontend state.
    // If the backend is still blocked, ask it to replay the approval/ask event.
    if (tab.pendingPrompt) replayPendingPromptsForActiveTab(tabId);
    // A stale idle snapshot the reducer ignored cannot be trusted to have kept a
    // GENUINE prompt: navigation can drop the prompt anchor, so a delayed replay
    // of an already-answered prompt looks like a fresh prompt and re-anchors,
    // making this authoritative idle look stale. Refetch backend truth once so a
    // resolved prompt is cleared instead of surviving as a zombie (#6432).
    if (rejectedStaleIdle) scheduleStalePromptReconcileRef.current(tabId);
    // A prompt that survived reconciliation (fresh pendingPrompt=true meta, or
    // a stale snapshot the reducer ignored) keeps the tab blocked on the user.
    // Report it as foreground-running so callers do not treat the snapshot as
    // a missed turn_done and reset the session out from under the prompt.
    const local = statesRef.current.get(tabId);
    if (local?.approval || local?.ask) return true;
    return foregroundRunning;
  }, [dispatchTo, turnEventProjector]);

  const waitForTabReady = useCallback(async (tabId: string): Promise<void> => {
    for (let attempt = 0; attempt < 60; attempt += 1) {
      const tabs = asArray(await app.ListTabs().catch(() => [] as TabMeta[]));
      const tab = tabs.find((candidate) => candidate.id === tabId);
      if (!tab || tab.ready || tab.startupErr) return;
      await new Promise((resolve) => window.setTimeout(resolve, 100));
    }
  }, []);

  const syncActiveTabFromBackend = useCallback(async (reset = false, guard = false, options: SyncActiveTabOptions = {}): Promise<string | undefined> => {
    const snapshotAt = promptEventClock();
    // The navigation generation fences same-tab session rebinds as well as tab-id changes.
    const expectedNavigationSeq = options.navigationIntentSeq ?? activeNavigationSeqRef.current;
    const { tab: active, authoritative } = await activeTabFromBackend();
    lastSyncAuthoritativeRef.current = authoritative;
    if (!active) return undefined;
    if (!isNavigationIntentCurrent(expectedNavigationSeq) || olderSessionGeneration(statesRef.current.get(active.id)?.meta, active)) return active.id;
    // When guard is true, skip if the frontend already settled on a
    // different tab while we were fetching — this prevents fire-and-forget
    // calls from mount/onReady from overwriting a user-initiated tab switch
    // (e.g. handleNewTab → ensureBlankSurface / switchTab).
    if (guard && activeTabIdRef.current && activeTabIdRef.current !== active.id) return active.id;
    if (activeTabIdRef.current !== active.id && options.navigationIntentSeq === undefined) beginActiveNavigation();
    const previousState = statesRef.current.get(active.id);
    const hydration = activeTabHydrationPlan(active, previousState?.meta, reset, options.surfacePolicy, options.preserveCachedHistory);
    setActiveTabId(active.id);
    activeTabIdRef.current = active.id;
    // tl153候选（启动激活竞态根治）: only mark the tab as backend-confirmed when
    // ListTabs actually reported it active. A provisional tabs[0] paint hint
    // (authoritative=false) must not be confirmed, or waitForBackendActiveTab
    // would lie about the backend's true active tab and downstream
    // activeWorkspaceRoot consumers would resolve against a tab the backend
    // never activated.
    if (authoritative) confirmBackendActiveTab(active.id);
    if (active.runtime?.epoch) runtimeEpochByTabRef.current.set(active.id, active.runtime.epoch);
    dispatchTo(active.id, { type: "optimistic_meta", meta: metaFromTab(active, previousState?.meta) });
    if (!reset && hydration.surfacePolicy === "preserve-current") dispatchRuntimeStatusForTab(active.id, active, snapshotAt);
    const load = loadSessionDataForTab(active.id, reset, "startup", hydration.loadOptions);
    if (reset || hydration.surfacePolicy === "replace-surface") dispatchRuntimeStatusForTab(active.id, active, snapshotAt);
    if (options.deferHydration) void load;
    else await load;
    return active.id;
  }, [activeTabFromBackend, beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, isNavigationIntentCurrent, loadSessionDataForTab]);

  // tl1403: a recovery fork or deferred promotion moves the controller onto a
  // different session file while the open surface keeps streaming against the
  // old one (the 监测面/写入面 split behind the 2026-11-05 early-stop loop).
  // followSessionMoveForTab re-binds the surface onto the authoritative path
  // through the regular replace-surface hydration, and marks the move window
  // so the stale-turn watchdog exempts the tab while the re-bind is in flight.
  const followSessionMoveForTab = useCallback(async (
    tabId: string,
    target: TabMeta | Meta,
  ): Promise<boolean> => {
    const path = (target.sessionPath ?? "").trim();
    if (!path) return false;
    const local = statesRef.current.get(tabId);
    const localPath = (local?.meta?.sessionPath ?? "").trim();
    if (!localPath || !local?.meta || sameSessionHydrateIdentity(target, local.meta)) return false;
    if (local.hydrateReason === "resume-session" || olderSessionGeneration(local.meta, target)) return false;
    reportFrontendLog("session-monitor", "session move follow", `tab=${tabId} from=${localPath} to=${path}`, "info");
    sessionMoveAtByTab.current.set(tabId, Date.now());
    try {
      // Install the authoritative identity before stillCurrent checks the replacement.
      dispatchTo(tabId, { type: "optimistic_meta", meta: "eventChannel" in target ? target : metaFromTab(target, local.meta) });
      await loadSessionDataForTab(tabId, true, "session-follow", {
        surfacePolicy: "replace-surface",
        sessionPath: path,
        sessionRevision: target.sessionRevision,
        sessionDigest: target.sessionDigest,
        sessionGeneration: target.sessionGeneration,
      });
    } finally {
      // Clear the exemption only when the surface actually landed on the
      // target; a failed/stale hydrate leaves the marker so the watchdog keeps
      // exempting while the split persists (the next reconcile retries).
      const settled = statesRef.current.get(tabId);
      if (!settled?.hydrateError && sameSessionHydrateIdentity(target, settled?.meta)) {
        sessionMoveAtByTab.current.delete(tabId);
      }
    }
    return true;
  }, [dispatchTo, loadSessionDataForTab]);
  followMoveRef.current = followSessionMoveForTab;

  const reconcileTabRuntime = useCallback(async (
    tabId: string,
    options: { hydrateSessionData?: boolean; refreshAncillary?: boolean } = {},
  ): Promise<TabMeta[] | undefined> => {
    const hydrateSessionData = options.hydrateSessionData ?? true;
    const refreshAncillary = options.refreshAncillary ?? true;
    const snapshotAt = promptEventClock();
    const tabs = asArray(await app.ListTabs().catch(() => [] as TabMeta[]));
    const tab = tabs.find((candidate) => candidate.id === tabId);
    const local = statesRef.current.get(tabId);
    if (!tab || olderSessionGeneration(local?.meta, tab)) return undefined;
    if (tab.runtime?.epoch) runtimeEpochByTabRef.current.set(tabId, tab.runtime.epoch);
    const needsInitialLoad = !local?.meta;
    // tl1403: the authoritative path differing from the surface identity is
    // the split itself — follow it BEFORE the missed-turn judgement, which
    // would otherwise read the split's silence as a dead turn and reset.
    const followed = await followSessionMoveForTab(tabId, tab);
    if (olderSessionGeneration(statesRef.current.get(tabId)?.meta, tab)) return undefined;
    // A landed follow already reset the per-tab state; the pre-follow `local`
    // snapshot must not feed the missed-turn judgement (it would double-reset).
    const localAfterFollow = followed ? statesRef.current.get(tabId) : local;
    const foregroundRunning = dispatchRuntimeStatusForTab(tabId, tab, snapshotAt);
    const missedTurnDone = Boolean(localAfterFollow?.running && !foregroundRunning);
    if (!followed && hydrateSessionData && (needsInitialLoad || missedTurnDone)) {
      if (missedTurnDone) {
        // 任务874: 这条分支是「无用户操作、transcript 自行 reset 重建」的主要
        // 入口（2026-10-13 19:10 实录：desktop.log 只留下 hydrate reason=reset
        // 一行，无法回答谁下的令）。本地仍认为轮次在跑、后端快照已空闲——判
        // 定漏接 turn_done 并全量重建表面。把触发源写进 desktop.log，再发生
        // 时可直接归因。
        reportFrontendLog("turn-watchdog", "missed turn-done reset", `tab=${tabId} local=running backend=idle`, "warn");
      }
      await loadSessionDataForTab(tabId, missedTurnDone, "startup", {
        sessionPath: tab.sessionPath,
        sessionGeneration: tab.sessionGeneration,
        sessionRevision: tab.sessionRevision,
        sessionDigest: tab.sessionDigest,
      });
      return tabs;
    }
    if (!refreshAncillary) return tabs;
    const [jobs, effort] = await Promise.all([
      app.JobsForTab(tabId).catch(() => undefined),
      app.EffortForTab(tabId).catch(() => undefined),
    ]);
    if (jobs) dispatchTo(tabId, { type: "jobs", jobs: asArray(jobs) });
    if (effort) dispatchTo(tabId, { type: "effort", effort });
    await refreshBalanceForTab(tabId);
    return tabs;
  }, [dispatchRuntimeStatusForTab, loadSessionDataForTab, refreshBalanceForTab]);

  // 任务469: an event dropped by a stale wire fence used to simply vanish —
  // the fences sit upstream of the 428 gate and the P16 receipt row, so a
  // swallowed popup left no trace and no recovery until the next navigation.
  // 469 reconciled prompt-kind drops; tl1444 extends the same debounced
  // reconcile to every fenced event (超限态身份翻动会整轮吞掉 turn 内容，
  // projector 的 seq-gap 权威重放负责回填漏接增量). One debounced
  // authoritative reconcile per tab. The replay rides the binding channel
  // (fenced by nothing) and only re-emits prompts the CURRENT controller
  // actually holds — no zombie risk — while the #6432 tombstone still filters
  // an already-answered one.
  // tl1739: 顺序与翻代补全。此前对账体只刷 meta（loadMetaForTab 重 arm 锚 +
  // reanchorEpoch 删投影器游标），而 reanchor 本意依赖的「下一发权威快照经
  // observeRuntime 以 durable floor 重播种」在 fence 路径上没有配对——游标
  // 作废后第一条放行直播增量在 acceptLive 暴露「从 0 起」的假缺口，
  // requestReplay(0) 全量账本重灌，重放穿过被 controller_rebuilt 归零的 657
  // 水位线（tl1739 已收紧为账本倒退判定），把已上屏内容重新 apply 一遍
  // （20261120 实测：转录中同一 turn 渲染两次，desktop.log reason=epoch-fence
  // session_changed）。现在对账体按序做四件事：① 先以权威运行时快照重播种
  // （dispatchRuntimeStatusForTab → observeRuntime，floor 语义同 675，先于锚
  // 重挂，两处 epoch 权威不分叉）；② 再刷 meta 重挂 fence 锚与新代（reanchor
  // 自此同代 no-op，游标保全）；③ 权威重放真实挂起的 prompt（469 语义：面板
  // 恢复不等重载）；④ 锚翻代时复用 accepted session_changed 同款指纹门
  // （sessionChangedReloadNeeded → loadSessionDataForTab(reset)）——被 fence
  // 吞掉的身份事件，其对账恢复与事件被放行走同一条 replace 语义
  // （epoch-fence 恢复走 replace 而非 append，指纹未动则维持轻量路径）。
  const schedulePromptFenceReconcile = useCallback((tabId: string) => {
    if (promptFenceReconcileTimers.current.has(tabId)) return;
    const timer = window.setTimeout(() => {
      promptFenceReconcileTimers.current.delete(tabId);
      void (async () => {
        const paintedEpoch = runtimeEpochByTabRef.current.get(tabId);
        await reconcileTabRuntime(tabId, { hydrateSessionData: false, refreshAncillary: false });
        const meta = await refreshMetaOnlyForTab(tabId);
        if (statesRef.current.has(tabId)) replayPendingPromptsForActiveTab(tabId);
        const freshEpoch = meta?.runtime?.epoch;
        let reloaded = false;
        if (
          statesRef.current.has(tabId) &&
          paintedEpoch &&
          freshEpoch &&
          paintedEpoch !== freshEpoch &&
          sessionChangedReloadNeeded(statesRef.current.get(tabId), meta)
        ) {
          await loadSessionDataForTab(tabId, true, "session-changed");
          reloaded = true;
        }
        // tl2003 验收②：内容 fence 吞掉的带 seq 增量，轻量对账路径（无 epoch
        // 翻代、无 session-changed 重载）在此主动回填——压回游标请求持久账本
        // 重放，被吞 turn 不再依赖「下一条放行事件暴露缺口」的被动假设（身份
        // 搬迁后事件可能全部 seq-less，缺口永不暴露=只能重开 tab）。整页重载
        // 路径跳过：历史 replace 本身就带全量内容，避免重放与 replace 竞速。
        const fencedSeq = fencedContentSeqByTab.current.get(tabId);
        fencedContentSeqByTab.current.delete(tabId);
        if (fencedSeq !== undefined && !reloaded && statesRef.current.has(tabId)) {
          turnEventProjector.requestFenceBackfill(tabId, fencedSeq);
        }
      })();
    }, PROMPT_FENCE_RECONCILE_MS);
    promptFenceReconcileTimers.current.set(tabId, timer);
  }, [loadSessionDataForTab, refreshMetaOnlyForTab, reconcileTabRuntime]);

  const reconcileRuntimeAfterRejectedMutation = useCallback(async (tabId: string): Promise<void> => {
    const result = await findTabAfterSubmitFailure(app, tabId, CANCEL_RECONCILE_DELAYS_MS, promptEventClock);
    if (!result) return;
    const [tab, snapshotAt] = result;
    if (tab?.runtime?.epoch) runtimeEpochByTabRef.current.set(tabId, tab.runtime.epoch);
    dispatchRuntimeStatusForTab(tabId, tab ?? { running: false }, snapshotAt);
  }, [dispatchRuntimeStatusForTab]);

  // Authoritative backstop for the prompt-freshness heuristic: after the reducer
  // rejects a stale idle snapshot, refetch backend state once. If the backend
  // resolved the prompt, the fresh snapshot (fetched after any in-flight replay)
  // is newer than the anchor and reconciles the zombie away; if the prompt is
  // genuinely pending, the fresh snapshot keeps it. Debounced per tab so a burst
  // of stale snapshots schedules at most one refetch (#6432).
  const scheduleStalePromptReconcile = useCallback((tabId: string) => {
    if (stalePromptReconcileTimers.current.has(tabId)) return;
    const timer = window.setTimeout(() => {
      stalePromptReconcileTimers.current.delete(tabId);
      void reconcileTabRuntime(tabId, RUNTIME_STATUS_ONLY).catch(() => {});
    }, STALE_PROMPT_RECONCILE_MS);
    stalePromptReconcileTimers.current.set(tabId, timer);
  }, [reconcileTabRuntime]);
  scheduleStalePromptReconcileRef.current = scheduleStalePromptReconcile;

  const clearCancelReconcileTimer = useCallback((tabId: string) => {
    const timer = cancelReconcileTimers.current.get(tabId);
    if (timer === undefined) return;
    window.clearTimeout(timer);
    cancelReconcileTimers.current.delete(tabId);
  }, []);

  const scheduleCancelReconcile = useCallback((tabId: string, attempt = 0) => {
    clearCancelReconcileTimer(tabId);
    const delay = CANCEL_RECONCILE_DELAYS_MS[Math.min(attempt, CANCEL_RECONCILE_DELAYS_MS.length - 1)];
    const timer = window.setTimeout(() => {
      cancelReconcileTimers.current.delete(tabId);
      const probeAt = promptEventClock();
      void reconcileTabRuntime(tabId, RUNTIME_STATUS_ONLY).then((tabs) => {
        const tab = tabs?.find((candidate) => candidate.id === tabId);
        if (!tab) return;
        const stillReconciling = foregroundRunningFromRuntimeMeta(tab) || Boolean(tab.cancelRequested);
        if (stillReconciling && attempt + 1 < CANCEL_RECONCILE_DELAYS_MS.length) {
          scheduleCancelReconcile(tabId, attempt + 1);
          return;
        }
        // TurnDone(interrupted) is the authoritative boundary; never replace
        // the whole transcript (a stale load could erase a newer prompt — the
        // terminal event patches only the active turn).
        if (!stillReconciling) {
          // tl2056r1：停止 no-op 回执的前端消费面（tl1304 ③ 后端只回 log-only
          // 回执；20261207 连点 12 次仍挂「工作中」）。在停止对账收敛点（fresh
          // ListTabs 已证 idle 且无 cancel 请求）检查本地残留工作面：有 → 走与
          // sweep 同一条翻态 reducer 并给「回合已结束」反馈；用户门在 reducer 再守。
          const local = statesRef.current.get(tabId);
          // Jobs/effort/balance may have completed after the next turn began.
          // Only an accepted idle read may settle leftover transcript rows.
          if (local && !local.running && !local.activeTurnId && !local.cancelRequested &&
              !local.pendingPrompt && !local.approval && !local.ask && !local.mcpInteraction &&
              !snapshotPredatesTurnLifecycle(local.turnLifecycleObservedAt, probeAt) && turnWorkingFacesPresent(local)) {
            dispatchTo(tabId, { type: "turn_finalize_stall", reason: "stop_receipt" });
            reportFrontendLog("turn-finalize-watchdog", "stop no-op receipt reconciled stale working faces",
              `tab=${tabId} running=${local.running} turnActive=${local.turnActive}`, "info");
            dispatchTo(tabId, { type: "local_notice", level: "info", text: t("notice.turnAlreadyEnded"), preserveRuntime: true });
          }
          void refreshCheckpoints(tabId);
        }
      }).catch(() => {});
    }, delay);
    cancelReconcileTimers.current.set(tabId, timer);
  }, [clearCancelReconcileTimer, dispatchTo, reconcileTabRuntime, refreshCheckpoints]);

  // Topic-activation lifecycle events drive the ticketed activation flow: the
  // visible surface already switched when StartTopicActivation returned; the
  // history hydrate waits for the terminal "ready" of the LATEST request.
  // Events for superseded requestIds (including their "cancelled") are
  // dropped; agent:ready/agent:event handling is untouched and still covers
  // every non-ticketed flow (rebind, recovery, restore, SetActiveTab).
  const restoreNavigationSource = useCallback(async (navigationSeq: number, targetTabId: string, error?: string): Promise<boolean> => {
    const source = navigationSourcesRef.current.get(navigationSeq);
    const sourceTabId = source?.tabId;
    const sourceState = source?.state;
    if (!sourceTabId || !sourceState || !isNavigationIntentCurrent(navigationSeq) || activeTabIdRef.current !== targetTabId) return false;
    // Keep the failed target masked while the backend source is rebound. If
    // restoration also fails, backend_activation_done lets App expose the
    // target's retry surface instead of leaving an infinite navigation mask.
    dispatchTo(targetTabId, { type: "backend_activation_start" });
    const sourceTab = source.tab ?? await source.tabPromise;
    const { restoreNavigationBackend } = await import("./controllerSwitchNotices");
    const restored = await restoreNavigationBackend(sourceTabId, targetTabId, sourceTab);
    if (!restored) {
      if (isNavigationIntentCurrent(navigationSeq) && activeTabIdRef.current === targetTabId) dispatchTo(targetTabId, { type: "backend_activation_done" });
      return false;
    }
    const { restoredTabId, restoredMeta } = restored;
    if (!isNavigationIntentCurrent(navigationSeq) || activeTabIdRef.current !== targetTabId) {
      await reassertVisibleTabAfterStaleNavigation("navigation.restore-source", restoredTabId);
      return false;
    }
    const reuseSource = restoredMeta && sameSessionHydrateIdentity(restoredMeta, sourceState.meta);
    if (restoredMeta && reuseSource) {
      ensureTranscriptSubscription(restoredTabId);
      statesRef.current.set(restoredTabId, {
        ...sourceState,
        meta: metaFromTab(restoredMeta, sourceState.meta),
        hydrating: false,
        hydrateReason: undefined,
        hydrateError: undefined,
        hydrateHistoryLoaded: true,
        hydratePlaceholderItems: undefined,
        backendActivationPending: false,
      });
      notifyLiveListeners(restoredTabId);
    }
    setActiveTabId(restoredTabId);
    activeTabIdRef.current = restoredTabId;
    confirmBackendActiveTab(restoredTabId);
    if (error) dispatchTo(restoredTabId, { type: "local_notice", level: "warn", text: error, preserveRuntime: true });
    if (restoredMeta && (!reuseSource || restoredTabId !== sourceTabId)) {
      if (!reuseSource) dispatchTo(restoredTabId, { type: "optimistic_meta", meta: metaFromTab(restoredMeta) });
      void loadSessionDataForTab(restoredTabId, !reuseSource, "open-topic", {
        placeholderItems: reuseSource ? sourceState.items : undefined,
        preserveCachedHistory: false,
        sessionPath: restoredMeta.sessionPath,
        sessionRevision: restoredMeta.sessionRevision,
        sessionDigest: restoredMeta.sessionDigest,
        sessionGeneration: restoredMeta.sessionGeneration,
        surfacePolicy: reuseSource ? "preserve-current" : "replace-surface",
      }).then(() => reconcileTabRuntime(restoredTabId, RUNTIME_STATUS_ONLY)).catch(() => {});
    }
    navigationSourcesRef.current.delete(navigationSeq);
    return true;
  }, [confirmBackendActiveTab, dispatchTo, ensureTranscriptSubscription, isNavigationIntentCurrent, loadSessionDataForTab, notifyLiveListeners, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime]);

  const monitorNavigationHydration = useCallback((
    navigationSeq: number,
    targetTabId: string,
    hydration: Promise<void>,
    onReady?: () => unknown | Promise<unknown>,
  ) => {
    void hydration.then(async () => {
      if (!isNavigationIntentCurrent(navigationSeq) || activeTabIdRef.current !== targetTabId) return;
      if (statesRef.current.get(targetTabId)?.hydrateError) {
        await restoreNavigationSource(navigationSeq, targetTabId, t("history.failedOpenSession"));
        return;
      }
      await onReady?.();
    }).catch(async () => {
      if (!isNavigationIntentCurrent(navigationSeq) || activeTabIdRef.current !== targetTabId) return;
      const safeError = t("history.failedOpenSession");
      dispatchTo(targetTabId, { type: "hydrate_error", reason: "open-topic", error: safeError });
      await restoreNavigationSource(navigationSeq, targetTabId, safeError);
    });
  }, [dispatchTo, isNavigationIntentCurrent, restoreNavigationSource]);

  const handleTopicActivationEvent = useCallback((event: TopicActivationEvent) => {
    const pending = pendingTopicActivationRef.current;
    if (!pending || event.requestId !== pending.requestId) return;
    if (event.phase === "starting") {
      noteActivationStarted(event.requestId, event.tabId);
      return;
    }
    if (!pending.tabId) {
      // The ticket has not resolved yet; replay once activateTopic applies it.
      pending.terminal = event;
      return;
    }
    if (event.phase === "cancelled") {
      noteActivationSettled(event.requestId, "cancelled");
      if (pendingTopicActivationRef.current === pending) pendingTopicActivationRef.current = undefined;
      if (pending.tabId && isNavigationIntentCurrent(pending.navigationSeq) && activeTabIdRef.current === pending.tabId) {
        void restoreNavigationSource(pending.navigationSeq, pending.tabId);
      }
      return;
    }
    pendingTopicActivationRef.current = undefined;
    if (!isNavigationIntentCurrent(pending.navigationSeq)) return;
    const tabId = pending.tabId;
    if (activeTabIdRef.current !== tabId) return;
    if (event.phase === "failed") {
      noteActivationSettled(event.requestId, "failed", event.error);
      const safeError = t("history.failedOpenSession");
      dispatchTo(tabId, {
        type: "hydrate_error",
        reason: "open-topic",
        error: safeError,
      });
      void restoreNavigationSource(pending.navigationSeq, tabId, safeError);
      return;
    }
    noteActivationSettled(event.requestId, "ready");
    ensureTranscriptSubscription(tabId);
    // The ticket already prepared the target. Preserve any Ask that raced
    // ready while reset=true supersedes the earlier agent-ready history read.
    void loadSessionDataForTab(tabId, true, "open-topic", { placeholderItems: pending.placeholderItems })
      .then(() => {
        if (!isNavigationIntentCurrent(pending.navigationSeq) || activeTabIdRef.current !== tabId) return;
        const hydrated = statesRef.current.get(tabId);
        if (hydrated?.hydrateError) {
          void restoreNavigationSource(pending.navigationSeq, tabId, t("history.failedOpenSession"));
          return;
        }
        return reconcileTabRuntime(tabId, RUNTIME_STATUS_ONLY);
      })
      .catch(() => {
        if (isNavigationIntentCurrent(pending.navigationSeq) && activeTabIdRef.current === tabId) {
          void restoreNavigationSource(pending.navigationSeq, tabId, t("history.failedOpenSession"));
        }
      });
  }, [dispatchTo, ensureTranscriptSubscription, isNavigationIntentCurrent, loadSessionDataForTab, reconcileTabRuntime, restoreNavigationSource]);

  useEffect(() => {
    const textBatch = createRafBatch<StreamDeltaEntry>((batch) => {
      uiPerfTracker.onStreamDispatch();
      for (const b of coalesceStreamDeltas(batch)) dispatchTo(b.tabId, { type: "stream_batch", segments: b.segments });
    });
    const handleWireEvent = (e: WireEvent) => {
      // Untagged compatibility events belong to the tab that the backend has
      // actually activated, not the frontend's optimistic selection. During a
      // slow SetActiveTab these can differ, and routing to the optimistic tab
      // leaks the previous session's approval/ask gate into the new composer.
      const targetTabId = e.tabId || backendActiveTabIdRef.current || activeTabIdRef.current;
      if (!targetTabId) return;
      noteWire(e, targetTabId); // tl1979: subscription-deliver span（独立打点行）
      // tl1906 探针：关键事件到达心跳——断流三分支一次定位：①心跳停=wire/
      // 订阅断；②心跳在+event-seq 拒收日志在=水位线问题；③心跳在+无拒收+
      // UI 不更新=渲染层问题。只打关键 kind（工具起/完成、turn_done 对照
      // watchdog、user_input 消息面、steer），stream text 海量不打。
      // tl2157: compaction_done 加入心跳集——20261210 两现场（07:52/08:39）
      // 的失败 Done 均未在 reducer 生效而进度卡冻结「压缩中」，此前压缩事
      // 件零到达痕迹无法做三态判读；下例现场「心跳在+卡未翻」即渲染/门层，
      // 「心跳停」即 wire/订阅层。
      if (e.kind === "tool_dispatch" || e.kind === "tool_result" || e.kind === "turn_done" || e.kind === "user_input" || e.kind === "steer" || e.kind === "compaction_done") {
        reportFrontendLog("event-heartbeat", "critical wire event arrived", `kind=${e.kind} seq=${e.seq ?? "none"} tab=${targetTabId}`, "info");
      }
      // tl2056r3：turnId 守卫丢弃不再静默——R1 复盘子路径 a（turn_done 被
      // turnId 守卫 return s 静默丢，UI 停留「工作中」到下一回合；20261208
      // 第 3 例现场 commit_deltas=4027 全到达零丢弃仍粘死的唯一活口）。四个
      // 带守卫的 case 在 activeTurnId 与事件 turnId 失配时被 reducer 静默
      // 丢弃；这里在 pump 层把丢弃事实与两侧 id 打进 desktop.log（grep 锚
      // `turnId guard drop`），下一例现场即可定谳 activeTurnId 陈旧来源
      // （backend_status 快照拉旧 / turn_started 无 turnId 透传 / replay
      // 重放），届时按数据修守卫判定。
      if (e.kind === "turn_done" || e.kind === "turn_phase" || e.kind === "turn_status" || e.kind === "prompt_answered") {
        const guardState = statesRef.current.get(targetTabId);
        const staleAnchor = guardState?.activeTurnId;
        if (e.turnId && staleAnchor && staleAnchor !== e.turnId) {
          reportFrontendLog("turnid-guard", "turn event dropped by turnId guard",
            `kind=${e.kind} event_turnId=${e.turnId} active_turnId=${staleAnchor} tab=${targetTabId}`, "warn");
        }
      }
      // 任务469: the epoch/generation fences sit upstream of the 428 gate and
      // the P16 receipt row, so a prompt event swallowed here left no trace
      // and no recovery — the exact "ask arrived at the webview but the panel
      // never mounted" shape. judgePromptFenceArrival keeps every fence rule
      // byte-for-byte (promptFenceReconcile report lines: Report 4.1) and adds
      // one consequence for drops: a logged verdict plus one debounced
      // authoritative reconcile (meta refresh; prompt replay for prompt kinds,
      // durable seq-gap back-fill for content kinds per tl1444).
      const acceptedEpoch = runtimeEpochByTabRef.current.get(targetTabId);
      const currentMeta = statesRef.current.get(targetTabId)?.meta;
      const isPromptEvent = e.kind === "ask_request" || e.kind === "approval_request" || e.kind === "mcp_interaction";
      const fence = judgePromptFenceArrival({
        promptEvent: isPromptEvent,
        acceptedEpoch,
        eventEpoch: e.runtimeEpoch,
        localGeneration: currentMeta?.sessionGeneration,
        eventGeneration: e.sessionGeneration,
      });
      if (fence.action === "drop") {
        noteFenceDrop(targetTabId, e.turnId); // tl1979: fence skip 计数（独立打点行）
        // tl2003 验收②：带 seq 的内容事件被吞 = 权威重放必须覆盖的洞，记下
        // 最早 seq 供对账体主动回填（prompt 卡片走 469 重放通道，不在此表）。
        if (!isPromptEvent && typeof e.seq === "number" && e.seq > 0) {
          const current = fencedContentSeqByTab.current.get(targetTabId);
          fencedContentSeqByTab.current.set(targetTabId, current === undefined ? e.seq : Math.min(current, e.seq));
        }
        // Pre-469 order preservation: the epoch adopt ran before the
        // generation check, so a generation-fenced event still re-armed the
        // epoch anchor when it carried one.
        if (fence.reason === "generation-fence" && e.runtimeEpoch && !acceptedEpoch) {
          runtimeEpochByTabRef.current.set(targetTabId, e.runtimeEpoch);
        }
        // tl1444: a fenced event reconciles regardless of kind. Prompt cards
        // keep the per-event 469 report; turn-content events (text/reasoning/
        // tool/turn lifecycle) report once per fence episode — the collab
        // scene had a whole turn swallowed in silence while the runtime
        // projection kept saying "running", and only a tab reopen recovered
        // it. The reconcile (refreshMetaOnlyForTab) re-arms the epoch anchor
        // and meta generation; the deltas dropped before it lands are
        // back-filled by the projector's durable seq-gap replay.
        if (fence.reconcile) {
          if (isPromptEvent) {
            reportFrontendLog(
              "ask-panel",
              "prompt dropped by stale fence",
              `reason=${fence.reason} tab=${targetTabId} kind=${e.kind} prompt=${e.promptId ?? e.ask?.id ?? e.approval?.id ?? e.mcpInteraction?.id ?? "-"} turn=${e.turnId ?? "-"} event_epoch=${e.runtimeEpoch ?? "-"} local_epoch=${acceptedEpoch ?? "-"} event_gen=${e.sessionGeneration ?? "-"} local_gen=${currentMeta?.sessionGeneration ?? "-"}`,
              "warn",
            );
          } else if (!fenceEpisodeReportedByTab.current.has(targetTabId)) {
            fenceEpisodeReportedByTab.current.add(targetTabId);
            reportFrontendLog(
              "stream-fence",
              "turn content dropped by stale fence; reconciling surface identity",
              `reason=${fence.reason} tab=${targetTabId} kind=${e.kind} turn=${e.turnId ?? "-"} event_epoch=${e.runtimeEpoch ?? "-"} local_epoch=${acceptedEpoch ?? "-"} event_gen=${e.sessionGeneration ?? "-"} local_gen=${currentMeta?.sessionGeneration ?? "-"}`,
              "warn",
            );
          }
          schedulePromptFenceReconcile(targetTabId);
        }
        return;
      }
      fenceEpisodeReportedByTab.current.delete(targetTabId);
      if (e.runtimeEpoch && !acceptedEpoch) runtimeEpochByTabRef.current.set(targetTabId, e.runtimeEpoch);
      if (e.sessionGeneration !== undefined && (!currentMeta || currentMeta.sessionGeneration === undefined || e.sessionGeneration !== currentMeta.sessionGeneration)) return;
      if (!turnEventProjector.acceptLive(targetTabId, e, acceptedEpoch)) return;
      // tl1739r2: 渲染入口按 turn id 去重——reconcile 重放不重复 append。重放
      // 通道上，非表面活跃 turn 且表面已有该 turn 渲染行（a:<turnId>:*）的事件
      // 是 display 层双写：seq 水位线通常裁决它，但账本重启判定（tl1739 收紧
      // 后的 ledgerRestarted → appliedEventSeq 归零）会把小 seq 重新放行，整段
      // 已结算 turn 重灌上屏（20261120 切2tab / 20261121 重启注入 / 20261123
      // 回合结束切tab 三例复发，数据层无重复）。活跃 turn 回填（fence 吞增量
      // 的权威重放）不受影响：activeTurnId 相等即放行。投影器游标照常推进，
      // 丢弃只发生在渲染入口（657 水位线同层裁决，数据位不动）。
      if (
        turnEventProjector.isProjectingReplay(targetTabId) &&
        replayDuplicatesRenderedTurn(statesRef.current.get(targetTabId), e.turnId, e.seq)
      ) {
        reportFrontendLog(
          "stream-fence",
          "replay skipped: turn already rendered",
          `tab=${targetTabId} kind=${e.kind} turn=${e.turnId ?? "-"}`,
          "info",
        );
        noteReplaySkip(targetTabId, e.turnId); // tl1979: replay skip 计数（独立打点行）
        return;
      }
      // tl1928 r5: 跨 tab live store 的镜像观察点——与 reducer 视野一致（epoch/
      // generation fence、投影器与重放 fence 全部放行之后才观察，被丢的事件
      // reducer 看不见它也不看）。per-tab State 语义零改动，消费侧经
      // mergeSubagentLiveProgressMaps 取并集。
      observeSubagentLiveStoreFromWire(e);
      uiPerfTracker.onWireEvent(targetTabId, e.kind);
      if (TURN_ACTIVITY_KINDS.has(e.kind)) lastTurnActivityAtByTab.current.set(targetTabId, Date.now());
      // tl1303 ③: the steer's own injection event or any turn activity after
      // an accepted steer answers the supervision — the turn is alive.
      if ((TURN_ACTIVITY_KINDS.has(e.kind) || e.kind === "steer") && steerAcceptedAtByTab.current.has(targetTabId)) {
        steerAcceptedAtByTab.current.delete(targetTabId);
      }
      if (e.kind === "text" || e.kind === "reasoning") {
        if (e.submissionId) dispatchTo(targetTabId, { type: "send_confirmed", submissionId: e.submissionId });
        if (turnEventProjector.isProjectingReplay(targetTabId)) {
          // tl1739: 重放投影的增量必须保住各自的 seq 判定——进共享 rAF 批会被
          // coalesce 成一段取 max seq，已折叠前缀（seq ≤ 水位线）搭上新增量
          // （seq > 水位线）的车整段放行，重新流进已上屏气泡（20261120 同一
          // turn 渲染两次事故）。逐条单段派发，水位线逐条裁决；重放有界且
          // 低频，直派的 reducer 开销可承受。先 drain 保证既有直播段先落。
          textBatch.drain();
          dispatchTo(targetTabId, { type: "stream_batch", segments: [{ kind: e.kind, delta: e.text ?? e.reasoning ?? "", seq: e.seq }] });
        } else {
          textBatch.push({ tabId: targetTabId, e });
        }
      } else {
        textBatch.drain();
        // A new turn or prompt can arrive during an idle read. A later sync
        // must not give that older in-flight list a post-event timestamp.
        if (e.kind === "turn_started" || isPromptEvent) invalidateSharedQuery("ListTabs", []);
        dispatchTo(targetTabId, { type: "event", e });
      }
      if (e.kind === "turn_done" || e.kind === "context_maintenance") {
        void app.ContextUsageForTab(targetTabId).then((context) => dispatchTo(targetTabId, { type: "context", context })).catch(() => {});
      }
      if (e.kind === "notice" && isGoalLifecycleNotice(e.code)) {
        // tl1459: a goal_* notice means the backend Goal FSM just changed
        // state. Refresh the tab meta so the Goal control reflects it in the
        // same frame — during the 2026-11-06 early-stop incident the FSM was
        // already stopped while the control kept showing the Goal as on.
        invalidateSharedQuery("MetaForTab", [targetTabId]);
        void refreshMetaForTab(targetTabId);
      }
      if (e.kind === "turn_done") {
        // tl1303 ③: the supervision window closes with the turn; a steer that
        // never injected is covered by the flush-side unapplied notice (②).
        steerAcceptedAtByTab.current.delete(targetTabId);
        // A post-completion reconcile must not inherit an in-flight pre-stop snapshot.
        invalidateSharedQuery("ListTabs", []);
        invalidateSharedQuery("BalanceForTab", [targetTabId]);
        void refreshBalanceForTab(targetTabId);
        app.EffortForTab(targetTabId).then((effort) => dispatchTo(targetTabId, { type: "effort", effort })).catch(() => {});
        void refreshCheckpoints(targetTabId);
        invalidateSharedQuery("MetaForTab", [targetTabId]);
        void refreshMetaForTab(targetTabId);
      }
      if (e.kind === "turn_done" || e.kind === "notice") {
        app.JobsForTab(targetTabId).then((jobs) => dispatchTo(targetTabId, { type: "jobs", jobs: asArray(jobs) })).catch(() => {});
      }
      if (e.kind === "session_changed" && e.sessionReset) {
        // Head switch (/switch, /branch, /rewind); reload rather than patch.
        // tl1653x: gate on the fingerprint first — a rewrite that did not move
        // this session file (same revision+digest) must not re-pour the batch
        // the resume hydrate already rendered (同内容渲染两次形态①)。
        void (async () => {
          const beforeRefresh = sessionLoadSeq.current.get(targetTabId);
          const fresh = await refreshMetaOnlyForTab(targetTabId);
          if (!statesRef.current.has(targetTabId) || beforeRefresh !== sessionLoadSeq.current.get(targetTabId)) return;
          if (!sessionChangedReloadNeeded(statesRef.current.get(targetTabId), fresh)) return;
          await loadSessionDataForTab(targetTabId, true, "session-changed");
        })().catch(() => {});
      }
    };
    turnEventProjector.bind(handleWireEvent);
    const off = onEvent(handleWireEvent);

    const offReady = onReady((readyTabId) => {
      const activeId = activeTabIdRef.current;
      if (readyTabId && activeId && readyTabId !== activeId) {
        addBreadcrumb("tab.hydrate", `ready ignored ${readyTabId}`);
        return;
      }
      // A ready event can race the initial hydrate. Refresh the tab metadata
      // first so a stale ready=false snapshot does not keep the composer locked.
      void syncActiveTabFromBackend(false, true, { preserveCachedHistory: true });
    });

    // A rebuilt controller reissues approval/ask ids from "1" (see sound.ts).
    // Drop this tab's id-anchored prompt bookkeeping so a genuinely new
    // prompt from the new controller is never misread as a stale replay of
    // one the old controller already resolved (#6432 round 3). A tab-less
    // rebuild (settings-wide) affects every known tab.
    const offRebuilt = onRuntimeRebuilt((rebuiltTabId, runtimeEpoch) => {
      if (rebuiltTabId) {
        invalidateSharedQuery("MetaForTab", [rebuiltTabId]);
        if (runtimeEpoch) runtimeEpochByTabRef.current.set(rebuiltTabId, runtimeEpoch);
        dispatchTo(rebuiltTabId, { type: "controller_rebuilt" });
        // tl1653: the invalidate above only drops the cached meta — nothing
        // refetched, so the tab's fingerprint (sessionPath/revision/digest)
        // stayed stale until an unrelated pull. A rebuild that moved the
        // session (recovery re-anchor, pre-snapshot conflict fork) or whose
        // follow-up rewrite bumped the revision then raced every freshness
        // gate against stale numbers — the 20261116 incident's blank
        // transcript after the effort switch. Pull the fresh meta now; the
        // backend's tab:meta push (tl1389 model parity) remains the primary.
        void refreshMetaForTab(rebuiltTabId);
        // Task 1301 backstop: the settle clear in setEffortForTab is the
        // primary off-switch for the applying transition; the rebuild fence
        // clears again in case that settle was missed. tl1389: the model
        // switch's applying hint gets the same fence backstop.
        clearEffortApplying(rebuiltTabId);
        clearModelApplying(rebuiltTabId);
      } else {
        if (runtimeEpoch) {
          for (const id of Array.from(statesRef.current.keys())) runtimeEpochByTabRef.current.set(id, runtimeEpoch);
        }
        for (const id of Array.from(statesRef.current.keys())) {
          invalidateSharedQuery("MetaForTab", [id]);
          dispatchTo(id, { type: "controller_rebuilt" });
          void refreshMetaForTab(id);
          clearEffortApplying(id);
          clearModelApplying(id);
        }
      }
    });
    // Task 1301: the backend emits effort:applying when an effort switch took
    // the fallback rebuild path; the composer shows the applying transition.
    // tl1388: that rebuild now runs in the background (the call returns at
    // once), so the transition stays up until the rebuild's runtime:rebuilt
    // fence or the effort:settled event below clears it. Both ingresses are
    // guarded by the in-flight registry (store), so a late event for a
    // settled switch cannot stick it.
    const offEffortApplying = onEffortApplying(handleEffortApplyingEvent);
    // tl1388: the background rebuild's settle — an exit that never swaps
    // (stale decline, failure) emits no runtime:rebuilt fence and would leave
    // the transition lit; this clears it unconditionally.
    const offEffortSettled = onEffortSettled(handleEffortSettledEvent);
    // tl1389: the model-side twin — the backend emits "model:applying" when a
    // model switch took the fallback rebuild; the composer shows the applying
    // transition until the call settles (guarded by the in-flight registry in
    // the store, so a late event for a settled switch cannot stick it).
    const offModelApplying = onModelApplying(handleModelApplyingEvent);
    const offTopicActivation = onTopicActivation(handleTopicActivationEvent);
    // tab:meta carries a full refreshed Meta after the backend's background
    // refresh of the expensive fields (git branch, image-input capability) —
    // those arrive empty in the first MetaForTab response now. Merge it like a
    // MetaForTab result, fenced to the session the tab is currently bound to.
    const offTabMeta = onTabMeta(({ tabId, meta }) => {
      if (!tabId || !meta) return;
      const current = statesRef.current.get(tabId);
      if (!current?.meta) return;
      const change = sessionRefresh(current.meta, meta);
      if (change === "move") void followSessionMoveForTab(tabId, meta);
      if (change === "merge") dispatchTo(tabId, { type: "meta", meta });
    });

    // 任务 619 ①: the mount probe races restoreOrBuildTabs — the backend may
    // still be inside its config migrations when ListTabs runs, returning an
    // empty list with no retry until the first agent:ready (a full controller
    // build: mcp/tool-discovery, measured 21-38s under contention). That race
    // loss is the whole "tab bar appears late" startup. Poll until the
    // skeleton is published (bounded; every tick is a cheap ListTabs), then
    // the "tabs:restored" event below trims the residual poll interval.
    void (async () => {
      for (let attempt = 0; attempt < STARTUP_TAB_POLL_MAX_ATTEMPTS; attempt += 1) {
        const activated = await syncActiveTabFromBackend(false, true);
        // tl153候选（启动激活竞态根治）: a provisional tabs[0] result
        // (not backend-confirmed) does not end the poll — keep polling until an
        // authoritative active tab appears, so a missed "tabs:restored" event
        // cannot leave the frontend pinned to a non-authoritative fallback tab.
        if (activated !== undefined && lastSyncAuthoritativeRef.current) return;
        await new Promise((resolve) => window.setTimeout(resolve, STARTUP_TAB_POLL_INTERVAL_MS));
      }
    })();
    // 任务 619 ①: the backend fires "tabs:restored" the moment the persisted
    // skeleton is published — earlier than any agent:ready (no controller
    // build involved). Same refresh the ready listener does; the
    // fire-before-subscribe race is covered by the poll above.
    // tl153候选（启动激活竞态根治）+ tl2238 单一真相源化: this is the
    // authoritative settle signal — force re-align (guard=false) so an
    // in-flight provisional tabs[0] paint hint is discarded in favor of the
    // backend's settled activeTabID. The settled value already respects any
    // user click that has LANDED in the backend's activeTabID
    // (settleRestoredTabSkeleton validates instead of re-executing the
    // persisted intent).
    // tl2238: a click whose SetActiveTab is still in flight is invisible to
    // the backend at this point, so the broadcast still carries the persisted
    // intent. Aligning to it right now would yank the view off the clicked
    // tab, and the click's own completion would then reassert that tab onto
    // the backend — the user's click undone on both sides. The frontend
    // already tracks in-flight user activations (backendActivationPromises):
    // let them settle first (bounded), then re-align; by then the click has
    // landed and ListTabs reports it.
    let tabsRestoredAlignAlive = true;
    const offTabsRestored = onTabsRestored(() => {
      const inflight = [...backendActivationPromises.current.values()];
      if (inflight.length === 0) {
        void syncActiveTabFromBackend(false, false, { preserveCachedHistory: true });
        return;
      }
      let capped = false;
      const cap = new Promise<"capped">((resolve) => {
        window.setTimeout(() => {
          capped = true;
          resolve("capped");
        }, TABS_RESTORED_INFLIGHT_CAP_MS);
      });
      void Promise.race([Promise.allSettled(inflight), cap]).then(() => {
        if (!tabsRestoredAlignAlive) return;
        reportFrontendLog(
          "tab-restore",
          "settle re-align deferred behind in-flight activation",
          `in-flight=${inflight.length} capped=${capped}`,
          capped ? "warn" : "info",
        );
        void syncActiveTabFromBackend(false, false, { preserveCachedHistory: true });
      });
    });
    // The event subscription is live now, so ask the backend to re-emit any
    // approval/ask prompt that was already blocking a tab before this load —
    // otherwise a session left mid-confirmation shows "waiting" with no modal
    // and no way to stop (#3844).
    void app.ReplayPendingPrompts().catch(() => {});
    return () => {
      turnEventProjector.unbind(handleWireEvent);
      textBatch.drain();
      for (const timer of cancelReconcileTimers.current.values()) {
        window.clearTimeout(timer);
      }
      cancelReconcileTimers.current.clear();
      for (const timer of stalePromptReconcileTimers.current.values()) {
        window.clearTimeout(timer);
      }
      stalePromptReconcileTimers.current.clear();
      for (const timer of promptFenceReconcileTimers.current.values()) {
        window.clearTimeout(timer);
      }
      promptFenceReconcileTimers.current.clear();
      off();
      offReady();
      offRebuilt();
      offEffortApplying();
      offEffortSettled();
      offModelApplying();
      offTopicActivation();
      offTabMeta();
      offTabsRestored();
      tabsRestoredAlignAlive = false;
    };
  }, [dispatchTo, followSessionMoveForTab, handleTopicActivationEvent, loadSessionDataForTab, refreshBalanceForTab, refreshCheckpoints, refreshMetaForTab, schedulePromptFenceReconcile, syncActiveTabFromBackend, turnEventProjector]);

  // Track the visible tab in the transcript store: the active tab is pinned
  // out of LRU eviction. (In-flight loads of background tabs still complete
  // into their own per-tab state; store generations move on session switch,
  // evict, and unload — not on visible-tab changes.)
  const previousStoreActiveTabRef = useRef<string | undefined>(undefined);
  useEffect(() => {
    getTranscriptStore().noteActiveTab(activeTabId, previousStoreActiveTabRef.current);
    previousStoreActiveTabRef.current = activeTabId;
  }, [activeTabId]);

  // Keep shared all-source telemetry live between turn boundaries. Delivery
  // mode can complete dozens of provider requests inside one UI turn, while
  // the status bar reads state.context and would otherwise stay pinned to the
  // previous turn_done snapshot. A usage event is emitted after the backend
  // has recorded that request, so refresh the authoritative tab aggregate here.
  // The usage sequence and active-tab checks make this latest-request-wins:
  // slower snapshots cannot overwrite a newer usage event or a tab switch.
  useEffect(() => {
    const tabId = activeTabId;
    const usageSeq = activeState.usageSeq;
    if (!tabId || usageSeq <= 0 || !activeState.turnActive) return;

    let cancelled = false;
    void app.ContextUsageForTab(tabId).then((context) => {
      if (cancelled || activeTabIdRef.current !== tabId) return;
      if (statesRef.current.get(tabId)?.usageSeq !== usageSeq) return;
      dispatchTo(tabId, { type: "context", context });
    }).catch(() => {});

    return () => {
      cancelled = true;
    };
  }, [activeTabId, activeState.turnActive, activeState.usageSeq, dispatchTo]);

  // tl1557: 同步刷新出口——会话费用重置（右栏指标卡）成功后由 App 注入给
  // ContextPanel 调用。拉一次最新 ContextUsageForTab 快照并 dispatch 两个既有
  // action（context = 信息栏费用芯片读的 reducer 快照；context_panel_refresh =
  // 右栏指标卡 refreshKey 序号），两条面一并归零上屏；不新增 reducer 分支，
  // 形态照上方 usageSeq effect 与 ancillary context leg（ContextUsageForTab →
  // dispatch "context"）。目标 tab 已不在 states（已关闭）时静默丢弃。
  const refreshContextForTab = useCallback((tabId: string) => {
    void app.ContextUsageForTab(tabId).then((context) => {
      if (!statesRef.current.get(tabId)) return;
      dispatchTo(tabId, { type: "context", context });
      dispatchTo(tabId, { type: "context_panel_refresh" });
    }).catch(() => {});
  }, [dispatchTo]);

  // If the startup ready event is missed, keep the composer lock in sync with
  // the active tab's backend metadata without kicking off tab activation work.
  // Remote tabs are exempt: their readiness flows through remote-tab state
  // events, and MetaForTab reports ready:false for them forever — reconciling
  // would just burn every attempt on a surface that never uses it.
  useEffect(() => {
    const tabId = activeTabId;
    const meta = activeState.meta;
    if (!tabId || !meta || meta.remote || meta.ready || meta.startupErr || activeState.backendActivationPending) {
      readyMetaReconcileSeq.current += 1;
      readyMetaReconcileActive.current = undefined;
      return;
    }

    let cancelled = false;
    let timer: number | undefined;
    const seq = readyMetaReconcileSeq.current + 1;
    readyMetaReconcileSeq.current = seq;
    readyMetaReconcileActive.current = { tabId, seq };

    const stillCurrent = () => {
      const active = readyMetaReconcileActive.current;
      return !cancelled && active?.tabId === tabId && active.seq === seq && activeTabIdRef.current === tabId;
    };

    const schedule = (attempt: number) => {
      timer = window.setTimeout(() => {
        void tick(attempt);
      }, STARTUP_READY_META_RECONCILE_MS);
    };

    const tick = async (attempt: number) => {
      if (!stillCurrent()) return;
      const current = statesRef.current.get(tabId);
      if (!current?.meta || current.meta.ready || current.meta.startupErr || current.backendActivationPending) return;
      const nextMeta = await refreshMetaOnlyForTab(tabId);
      if (!stillCurrent()) return;
      if (nextMeta?.ready || nextMeta?.startupErr || attempt + 1 >= STARTUP_READY_META_RECONCILE_ATTEMPTS) return;
      schedule(attempt + 1);
    };

    schedule(0);
    return () => {
      cancelled = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [activeTabId, activeState.meta?.ready, activeState.meta?.startupErr, activeState.backendActivationPending, refreshMetaOnlyForTab]);

  // Stale-turn watchdog: keep reconciling while the frontend thinks the agent
  // is running but the event stream is quiet. The optimistic submit timestamp
  // is evidence too: if Wails drops the entire turn stream (including
  // turn_started), waiting for a live event would leave the blank assistant
  // placeholder spinning forever. Re-arm after a still-running snapshot so a
  // later missed message + turn_done converges without a tab switch.
  const reconcileStaleTurn = useCallback(async (tabId: string) => {
    await reconcileTabRuntime(tabId, { refreshAncillary: false });
  }, [reconcileTabRuntime]);
  // tl1765: the runtime-projection channel (runtimeStateSync) only updates the
  // runtimeStateStore — it never dispatches backend_status into the per-tab
  // reducers, so "projection known" never actually takes over the local
  // running flip. When the two channels diverge (local reducer stuck
  // running=true after a lost turn_done while the projection reads engine
  // idle — the 2026-11-22 GC-specialist shape: a 20:45 rewrite-conflict
  // recovery fork moved the session identity and the terminal event never
  // landed), the watchdog MUST stay armed: its reconcile routes through
  // reconcileTabRuntime with hydrateSessionData on, so the task-874
  // missed-turn-done reset converges the fork. Aligned channels (both busy
  // or both idle) keep the legacy disable, preserving the no-double-reconcile
  // intent of the original condition.
  useStaleTurnWatchdog({
    tabId: runtimeState.known && !(activeState.running && runtimeState.running === false) ? undefined : activeTabId, visibleState: activeState, activeTabIdRef, statesRef,
    lastTurnActivityAtByTab, sessionMoveAtByTab, reconcile: reconcileStaleTurn,
  });

  // tl1303 ③: steer_accepted→生效监督（纯观测，零行为影响）。2026-10-31 事故：
  // steer 被一个已死的 run 接受后永远不会注入，用户侧「发了没反应」30 分钟无
  // 归因。acceptance 后 STEER_SUPERVISION_QUIET_MS 内既无 steer 注入事件也无
  // 任何 turn 活动（tool-round/输出——两类事件都会在到达时清掉 stamp），由
  // turn-watchdog 面报 desktop.log 一次；turn 结束/后台切换同样清 stamp
  // （未注入的收尾由 ② 的 unapplied notice 面），后台 tab 不巡检、零打扰。
  useEffect(() => {
    if (!activeTabId) return;
    if (!activeState.running) {
      steerAcceptedAtByTab.current.delete(activeTabId);
      return;
    }
    const timer = window.setInterval(() => {
      const acceptedAt = steerAcceptedAtByTab.current.get(activeTabId);
      if (acceptedAt === undefined) return;
      const quietForMs = Math.max(0, Date.now() - acceptedAt);
      if (quietForMs < STEER_SUPERVISION_QUIET_MS) return;
      // One report per acceptance: the stamp is consumed so a continuing
      // silence stays with the regular stale-turn watchdog, not this line.
      steerAcceptedAtByTab.current.delete(activeTabId);
      reportFrontendLog("turn-watchdog", "steer accepted without tool-round injection or output",
        `tab=${activeTabId} quietForMs=${quietForMs}`, "warn");
    }, STEER_SUPERVISION_TICK_MS);
    return () => { window.clearInterval(timer); };
  }, [activeTabId, activeState.running]);

  // tl2056r1（返修 R1·回合收尾状态不翻）：turn finalize 看门狗。修模式不修形态
  // ——同族第 3 形态（TTS toggle→工具结果→回合收尾）：回合内容（最终文本+结果
  // 统计）产出后，收尾确认链一断，「工作中」面无人推进。20261207 11:39 现场：
  // turn_done 已被前端处理（fence_drops=0）、后端 Controller 已 idle（sweep
  // running=false finishing=false 实证），但 segmentHasRunningWork 三层并集里
  // 的残留工作面让折叠头无限走表 18 分+；既有 useStaleTurnWatchdog（盯
  // State.running）与后端 303/796/tl1288（盯 c.running/c.finishing）全部哑火
  // ——收尾这一层既无看门狗、无打点、也无可见化。
  //
  // 判定（全部满足才触发，任务书「回合内容完成后 N 秒仍非 idle」）：
  // ① 仍渲染工作中 = turnWorkingFacesPresent（会话级卡 ∥ running 工具项 ∥
  //    live assistant——union 判定是现场两段子路径（turn_done 守卫静默丢弃 /
  //    残留 running 工具项）的公共超集）；
  // ② 内容完成代理：会话级卡（running/turnActive）必须有「本回合统计已到」
  //    （completionSummary.turnId === activeTurnId——长静默 bash 的统计未到=
  //    回合还在干活，不触发；纯残留工作面则要求回合已收 activeTurnId 已清）；
  // ③ 静默 ≥ TURN_FINALIZE_STALL_MS（45s，与工具侧 settle 看门狗同族同参）；
  // ④ 用户门豁免：approval/ask/mcp/pendingPrompt 是合法非 idle；cancelRequested
  //    交给停止流程自持（no-op 回执消费面在 scheduleCancelReconcile 收敛分支）。
  // 动作：slog ERROR 桌面日志 grep 锚 `turn_finalize_stall` + dispatch 翻态
  // （running 工具→unverified「结果待核验」+流式 assistant 结算+live 解除）。
  // 只巡检活跃 tab：后台 webview 的 setInterval 被深度节流（task 341 同因），
  // steer 监督同款纪律——用户看不见的面不巡检、零打扰。
  useEffect(() => {
    if (!activeTabId) return;
    const timer = window.setInterval(() => {
      const s = statesRef.current.get(activeTabId);
      if (!s) return;
      if (!turnWorkingFacesPresent(s)) {
        // 工作面消失 = episode 结束，闩解除（下一段连续工作期重新武装）。
        finalizeStallFiredByTab.current.delete(activeTabId);
        return;
      }
      const last = lastTurnActivityAtByTab.current.get(activeTabId) ?? 0;
      const verdict = turnFinalizeStallVerdict(s, last, Date.now());
      if (!verdict.fire) return;
      if (finalizeStallFiredByTab.current.has(activeTabId)) return;
      finalizeStallFiredByTab.current.add(activeTabId);
      const runningTools = s.items.filter((it) => it.kind === "tool" && it.status === "running").length;
      reportFrontendLog("turn-finalize-watchdog", "turn_finalize_stall",
        `tab=${activeTabId} quietForMs=${verdict.quietForMs} running=${s.running} turnActive=${s.turnActive}`
        + ` runningTools=${runningTools} live=${Boolean(s.live)}`
        + ` summaryTurn=${s.completionSummary?.turnId ?? "-" } activeTurn=${s.activeTurnId ?? "-"}`,
        "error");
      dispatchTo(activeTabId, { type: "turn_finalize_stall", reason: "sweep" });
    }, TURN_FINALIZE_STALL_TICK_MS);
    return () => { window.clearInterval(timer); };
  }, [activeTabId, dispatchTo]);

  const rejectTurnSubmission = useCallback((tabId: string, submissionId: string, error: unknown) => {
    if (statesRef.current.get(tabId)?.pendingSubmissionId !== submissionId) return;
    // tl1446-4: M1 folded form — the human line is the notice text, the raw
    // rejection lands in the expandable detail (mirror of retryExhausted).
    dispatchTo(tabId, { type: "turn_submit_rejected", submissionId, error: t("notice.submitRejected"), detail: errorMessage(error) });
    // Task 272 G5: a rejected send used to live only in reducer state —
    // nothing reached the log channel, so the incident's "cannot send" had
    // no frontend trace at all. Stale/runtime-switch rejections stay quiet.
    if (!isStalePromptError(error)) {
      reportFrontendLog("send", "turn submission rejected", `tab=${tabId} submission=${submissionId}: ${errorMessage(error)}`, "error");
    }
    void reconcileRuntimeAfterRejectedMutation(tabId);
  }, [dispatchTo, reconcileRuntimeAfterRejectedMutation]);

  // 任务461-P6: a foreground submit bounced with ErrTurnRunning ("turn already
  // running") no longer fails the message. The submission degrades into the
  // durable guidance queue — exact-turn steer when the running turn can be
  // fenced (ruling ①可注入→steer), session-level steer otherwise, and the
  // durable follow-up queue when even the steer channel refuses (ruling ④:
  // 排队持久化，消息不丢). Returns true when the degradation took over; false
  // hands the error back to the ordinary Send-failed face (P3's resend).
  // The destination notice (ruling ③) and the authoritative running facts
  // (ruling ②) land through the submit_degraded reducer.
  // tl1303: an exact-turn rejection ("turn is not the active turn") is the
  // "no injectable live turn" signal, not a transient failure — the refused
  // reason is never swallowed: the session-level steer channel is skipped (a
  // dead or wedged run would accept the steer and never consume it — the
  // 2026-10-31 incident), the durable follow-up queue keeps the text (the
  // turn-boundary pump dispatches it when the run exits), the composer shows
  // the queued fact text, and the refusal lands in desktop.log for 对账.
  const degradeRunningTurnSubmit = useCallback(async (
    tabId: string,
    submissionId: string,
    display: string,
    submit: string,
    error: unknown,
  ): Promise<boolean> => {
    if (statesRef.current.get(tabId)?.pendingSubmissionId !== submissionId) return false;
    // tl1393: both running-turn refusal forms degrade — "turn already
    // running" (admission raced a live turn) and "is not the active turn"
    // (a turn-id-fenced surface bounced the stale id the frontend held).
    // The not-active-turn form rides the tl1303 branch below: the stale
    // exact-turn steer attempt re-resolves a fresh id, and its rejection —
    // or the original one — lands the text in the durable follow-up queue
    // instead of the raw Send-failed face.
    if (!isTurnAlreadyRunningRejection(error) && !isNotActiveTurnRejection(error)) return false;
    type DegradedReceipt = { itemId?: string; disposition?: string; error?: string };
    let receipt: DegradedReceipt | undefined;
    let steerError: unknown;
    let turnId: string | undefined;
    try {
      const enqueueExactTurn = app.EnqueueInboxSteerForTurn;
      turnId = typeof enqueueExactTurn === "function"
        ? await resolveActiveTurnId(app, tabId, statesRef.current.get(tabId)?.activeTurnId)
        : undefined;
      receipt = turnId && enqueueExactTurn
        ? await enqueueExactTurn(tabId, turnId, display, submit, "")
        : await app.EnqueueInboxSteer(tabId, display, submit, "");
    } catch (err) {
      steerError = err;
    }
    if (!receipt || receipt.error) {
      // The steer channel refused (tl1303: incl. the exact-turn "not the
      // active turn" rejection — session-level steer stays skipped so the
      // text never joins an unconsumable run) — the durable follow-up queue
      // keeps the text for automatic delivery at the next turn/idle boundary.
      try {
        receipt = await app.EnqueueInboxFollowup(tabId, display, submit, "");
      } catch (followupError) {
        reportFrontendLog("send", "degraded enqueue failed",
          `tab=${tabId} submission=${submissionId}: steer=${errorMessage(steerError ?? receipt?.error)} followup=${errorMessage(followupError)}`, "error");
        return false;
      }
    }
    const disposition = receipt?.disposition ?? "";
    const steered = disposition === "steer_accepted";
    // tl1303 ③: arm the accepted→injection supervision window (pure
    // observation); a queued degradation is owned by the turn-boundary pump
    // and needs none.
    if (steered) steerAcceptedAtByTab.current.set(tabId, Date.now());
    dispatchTo(tabId, {
      type: "submit_degraded",
      submissionId,
      text: `${STEER_NOTICE_PREFIX}${steered ? t("composer.degradedSteer") : t("composer.degradedQueued")}`,
      inboxItemId: receipt?.itemId,
      turnId,
      // 任务1015：非 steer_accepted（降级 durable 队列）→ queued_followup 事实源。
      queued: !steered,
    });
    // tl1303: the steer channel's refusal reason rides the degrade line, so a
    // not-active-turn rejection is reconcilable against the eventual outcome
    // (steer injected / followup dispatched / unapplied) instead of vanishing.
    const steerRefusal = steerError
      ? errorMessage(steerError)
      : receipt?.error
        ? receipt.error
        : "";
    reportFrontendLog("send", "submit degraded to guidance queue",
      `tab=${tabId} submission=${submissionId} disposition=${disposition}${steerRefusal ? ` steer_refused=${steerRefusal}` : ""}`);
    return true;
  }, [dispatchTo, t]);

  // Replay any pending approval/ask prompts when switching tabs, so a
  // plan-mode session left awaiting confirmation rebuilds its modal (#4275).
  useEffect(() => {
    replayPendingPromptsForActiveTab(activeTabId);
  }, [activeTabId]);

  const { cancel, cancelForTab, trackAdmission } = useTurnCancel({
    activeTabId, activeState, statesRef, dispatchTo, bumpCancelHydrateSeq, cancelHydrateCurrent, scheduleCancelReconcile,
  });

  const sendToTab = useCallback(async (
    tabId: string,
    displayText: string,
    submitText = displayText,
    originalText?: string,
    structured?: import("./invocationDisplay").StructuredInvocationSubmit,
    initialGoal?: import("./goalSubmit").InitialGoal,
    // tl1342②: opting in moves the resolution from "dispatch issued" (the
    // historic fire-and-forget contract every existing awaiter relies on —
    // composer send, undo-resend, goal submit) to "admission receipt or
    // refusal settled", and the resolved value carries that outcome. Only the
    // resend surfaces (resendFailedToTab, commitThenSend's banner channel)
    // pass true: they must tell delivered from refused for the toast face.
    awaitReceipt?: boolean,
    // tl2413（批 B）R2/A24：气泡内即时摘要（Composer 发送现场一次产出），
    // 随乐观行挂载（tl2256 R4 身份链承载迁移）；内存字段，不进模型输入、
    // 不进历史持久化。
    refSummary?: string,
    composerStarted?: number,
  ) => {
    if (!tabId) throw new Error(t("composer.workspaceStarting"));
    const currentState = getOrCreateState(statesRef.current, tabId);
    const runtime = currentState.meta?.runtime;
    if (currentState.meta && !runtimeReadyForSubmit(currentState.meta)) {
      throw new Error(runtime?.issue?.message || currentState.meta.startupErr || t("composer.workspaceStarting"));
    }
    const seq = currentState.seq;
    const submissionId = createTurnSubmissionId(tabId, currentState.sessionGen, seq, runtimeEpochByTabRef.current.get(tabId) ?? runtime?.epoch);
    const promptEpoch = currentState.promptEpoch;
    const { display, submit } = normalizeTurnSubmit(displayText, submitText);
    const original = originalText?.trim() ?? "";
    bumpCancelHydrateSeq(tabId);
    if (currentState.hydrateReason === "rewind") dispatchTo(tabId, { type: "hydrate_done" });
    dispatchTo(tabId, { type: "user", text: displayText, submitText: display !== submit ? submit : undefined, seq, submissionId, ...(refSummary ? { refSummary } : {}) });
    invalidateCache();
    // tl1342②: settle() resolves the outcome the moment the receipt (or its
    // refusal) lands, so callers awaiting the return value can tell delivery
    // from refusal — the fire-and-forget callers below keep ignoring it.
    let settleOutcome!: (outcome: SendTurnOutcome) => void;
    const outcome = new Promise<SendTurnOutcome>((resolve) => { settleOutcome = resolve; });
    try {
      const submitPromise = initialGoal
        ? app.SubmitInitialGoalToTabWithID(
            tabId,
            initialGoal.goal,
            structured?.display.trim() || display,
            structured?.input.trim() || submit,
            structured?.invocations ?? [],
            initialGoal.collaborationMode,
            initialGoal.toolApprovalMode,
            submissionId,
          )
        : structured
        ? app.SubmitInvocationsToTabWithID(tabId, structured.display.trim(), structured.input.trim(), structured.invocations, submissionId)
        : original
        ? app.SubmitEditedDisplayToTabWithID(tabId, display, submit, original, submissionId)
        : display !== submit
        ? app.SubmitDisplayToTabWithID(tabId, display, submit, submissionId)
        : typeof app.StartTurnForTab === "function"
        ? app.StartTurnForTab(tabId, submit, submissionId)
        : app.SubmitToTabWithID(tabId, submit, submissionId);
      trackAdmission(submissionId, submitPromise);
      reportBootSubmission(submissionId, composerStarted);
      if (initialGoal) {
        const drained = await submitPromise;
        dispatchTo(tabId, { type: "send_confirmed", submissionId });
        const ids = Array.isArray(drained) ? drained : [];
        if (ids.length) dispatchTo(tabId, { type: "approval_drained", ids, epoch: promptEpoch });
        settleOutcome({ confirmed: true, degraded: false });
        return awaitReceipt ? outcome : undefined;
      }
      void submitPromise.then(
        (receipt) => {
          if (receipt && typeof receipt === "object" && "disposition" in receipt && receipt.disposition === "management_handled") {
            dispatchTo(tabId, { type: "management_confirmed", submissionId });
            settleOutcome({ confirmed: true, degraded: false });
            return;
          }
          if (receipt && typeof receipt === "object" && "turnId" in receipt && typeof receipt.turnId === "string") {
            // tl2256 R4 B1：受理回执回送 admission-time minted transcript id——
            // 乐观行补身份（更新不追加），切回合并按身份折叠。
            if (receipt.turnId) invalidateSharedQuery("ListTabs", []);
            dispatchTo(tabId, { type: "turn_admitted", turnId: receipt.turnId, submissionId, messageId: (receipt as { messageId?: string }).messageId });
          }
          dispatchTo(tabId, { type: "send_confirmed", submissionId });
          settleOutcome({ confirmed: true, degraded: false });
        },
        (error) => {
          // 任务461-P6: "turn already running" degrades to the guidance queue;
          // every other rejection keeps the Send-failed face (P3 resend).
          void degradeRunningTurnSubmit(tabId, submissionId, display, submit, error).then((degraded) => {
            if (!degraded) rejectTurnSubmission(tabId, submissionId, error);
            settleOutcome(degraded
              ? { confirmed: false, degraded: true }
              : { confirmed: false, degraded: false, error: errorMessage(error) });
          });
        },
      );
    } catch (error) {
      const degraded = await degradeRunningTurnSubmit(tabId, submissionId, display, submit, error);
      if (!degraded) {
        rejectTurnSubmission(tabId, submissionId, error);
        settleOutcome({ confirmed: false, degraded: false, error: errorMessage(error) });
        throw error;
      }
      settleOutcome({ confirmed: false, degraded: true });
    }
    // Without awaitReceipt the historic contract holds: resolved as soon as
    // the submission was issued — the receipt/refusal chain keeps running on
    // its own (the outcome promise is settled for nobody, which is fine).
    return awaitReceipt ? outcome : undefined;
  }, [bumpCancelHydrateSeq, degradeRunningTurnSubmit, dispatchTo, rejectTurnSubmission, trackAdmission]);

  // tl1342②: resend one failed submission and, when its admission receipt
  // confirms, drop the stale failed bubble from the transcript (the fresh
  // bubble the resend appended stays). App layer owns the toast feedback.
  const resendFailedToTab = useCallback(async (tabId: string, failedTurn: number, displayText: string, submitText = displayText): Promise<SendTurnOutcome> => {
    const outcome = await sendToTab(tabId, displayText, submitText, undefined, undefined, undefined, true);
    if (outcome?.confirmed) dispatchTo(tabId, { type: "resent_failed_turn", turn: failedTurn });
    return outcome ?? { confirmed: false, degraded: false };
  }, [dispatchTo, sendToTab]);

  const recoverDeliveryToTab = useCallback(async (tabId: string, displayText: string, submitText = displayText) => {
    if (!tabId) throw new Error(t("composer.workspaceStarting"));
    const currentState = getOrCreateState(statesRef.current, tabId);
    const runtime = currentState.meta?.runtime;
    if (currentState.meta && !runtimeReadyForSubmit(currentState.meta)) {
      throw new Error(runtime?.issue?.message || currentState.meta.startupErr || t("composer.workspaceStarting"));
    }
    const seq = currentState.seq;
    const submissionId = createTurnSubmissionId(tabId, currentState.sessionGen, seq, runtimeEpochByTabRef.current.get(tabId) ?? runtime?.epoch);
    const display = displayText.trim();
    const submit = submitText.trim();
    dispatchTo(tabId, { type: "user", text: displayText, submitText: display !== submit ? submit : undefined, seq, submissionId, deliveryRecovery: true });
    invalidateCache();
    try {
      const submitPromise = app.SubmitDeliveryRecoveryToTabWithID(tabId, display, submit, submissionId);
      trackAdmission(submissionId, submitPromise);
      void submitPromise.then(
        () => dispatchTo(tabId, { type: "send_confirmed", submissionId }),
        (error) => rejectTurnSubmission(tabId, submissionId, error),
      );
    } catch (error) {
      rejectTurnSubmission(tabId, submissionId, error);
      throw error;
    }
  }, [dispatchTo, rejectTurnSubmission, trackAdmission]);

  const send = useCallback((displayText: string, submitText = displayText) => {
    const tabId = activeTabIdRef.current ?? activeTabId;
    if (tabId) {
      return sendToTab(tabId, displayText, submitText);
    }
    const snapshotAt = promptEventClock();
    return activeTabFromBackend().then(({ tab: active, authoritative }) => {
      if (!active?.id) throw new Error(t("composer.workspaceStarting"));
      setActiveTabId(active.id);
      activeTabIdRef.current = active.id;
      if (authoritative) confirmBackendActiveTab(active.id);
      // tl2236: this activation branch must write the tab meta exactly like
      // syncActiveTabFromBackend does (optimistic_meta). It used to dispatch
      // only the runtime status, so state.meta.sessionPath stayed empty until
      // the next sync — and that empty current path made
      // activeTabHydrationPlan misread the open surface as a NEW session
      // (replace-surface), whose `reset` rebuilds the tab state from scratch
      // and drops a live pending Ask card; only the pending-prompt replay in
      // dispatchRuntimeStatusForTab can bring the card back. Meta first, so a
      // sync that races the turn already sees a same-session identity.
      dispatchTo(active.id, { type: "optimistic_meta", meta: metaFromTab(active, statesRef.current.get(active.id)?.meta) });
      dispatchRuntimeStatusForTab(active.id, active, snapshotAt);
      return sendToTab(active.id, displayText, submitText);
    });
  }, [activeTabFromBackend, activeTabId, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, sendToTab]);

  const runShellForTab = useCallback(async (tabId: string, command: string) => {
    if (!tabId) throw new Error(t("composer.workspaceStarting"));
    const currentState = getOrCreateState(statesRef.current, tabId);
    const submissionId = createTurnSubmissionId(tabId, currentState.sessionGen, currentState.seq, runtimeEpochByTabRef.current.get(tabId) ?? currentState.meta?.runtime?.epoch);
    dispatchTo(tabId, { type: "user", text: `!${command}`, seq: currentState.seq, submissionId });
    try {
      await app.RunShellForTab(tabId, command);
      dispatchTo(tabId, { type: "send_confirmed", submissionId });
    } catch (error) {
      // tl1446-4: M1 folded form — localized human line, raw error in detail.
      dispatchTo(tabId, { type: "send_failed", submissionId, error: t("notice.sendFailedCommand"), detail: error instanceof Error ? error.message : String(error) });
      throw error;
    }
  }, [dispatchTo]);

  const runShell = useCallback(async (command: string) => {
    if (!activeTabId) throw new Error(t("composer.workspaceStarting"));
    await runShellForTab(activeTabId, command);
  }, [activeTabId, runShellForTab]);

  const steerForTab = useCallback(async (tabId: string, text: string, structured?: import("./invocationDisplay").StructuredInvocationSubmit) => {
    if (!tabId) throw new Error(t("composer.workspaceStarting"));
    // tl2485 r2: structured steer 实体经同一 EnqueueInbox 注入点冻结；submit
    // 保持 text（斜杠形态=mid-turn 注入与 steer 面所见，与纯文本面逐字节同形）。
    const steerInvocations = structured?.invocations?.length ? structured.invocations : undefined;
    const steerDisplay = steerInvocations ? (structured!.display || text) : text;
    const turnId = typeof app.EnqueueInboxSteerForTurn === "function" ? await resolveActiveTurnId(app, tabId, statesRef.current.get(tabId)?.activeTurnId) : undefined;
    // Durable steer first: body is on disk before admission. Rejected steers
    // become follow-ups automatically (disposition queued_followup).
    let receipt;
    try {
      receipt = steerInvocations && typeof app.EnqueueInboxSteerForTurnWithInvocations === "function"
        ? turnId
          ? await app.EnqueueInboxSteerForTurnWithInvocations(tabId, turnId, steerDisplay, text, steerInvocations, "")
          : typeof app.EnqueueInboxSteerWithInvocations === "function"
            ? await app.EnqueueInboxSteerWithInvocations(tabId, steerDisplay, text, steerInvocations, "")
            : await app.EnqueueInboxSteer(tabId, text, text, "")
        : typeof app.EnqueueInboxSteerForTurn === "function"
          ? turnId
            ? await app.EnqueueInboxSteerForTurn(tabId, turnId, text, text, "")
            // Fork: the turn id can be unavailable when the running turn is owned
            // by another process (second writer / recovery fork / controller
            // rebuild). Degrade to the session-level durable steer queue instead
            // of rejecting the user's message; the host records it durably and a
            // rejected steer becomes a follow-up (disposition queued_followup).
            : await app.EnqueueInboxSteer(tabId, text, text, "")
          : await app.EnqueueInboxSteer(tabId, text, text, "");
    } catch (error) {
      // tl1393: a stale turn id (the turn ended or rolled over between the
      // ListTabs snapshot and this fence) bounces the exact-turn steer with
      // "is not the active turn" — this used to throw the raw Go error straight
      // at the composer and the text went nowhere. Per tl1303's design the
      // replacement turn must not be steered through the session-level channel
      // (a dead or wedged run would accept and never consume it): keep the
      // text in the durable follow-up queue and let the turn-boundary pump
      // dispatch it when the run exits. Other rejections stay honest failures.
      if (!isNotActiveTurnRejection(error)) throw error;
      reportFrontendLog("send", "exact-turn steer refused; text kept in the follow-up queue",
        `tab=${tabId} turn=${turnId ?? ""}: ${errorMessage(error)}`, "warn");
      receipt = steerInvocations && typeof app.EnqueueInboxFollowupWithInvocations === "function"
        ? await app.EnqueueInboxFollowupWithInvocations(tabId, steerDisplay, text, steerInvocations, "")
        : await app.EnqueueInboxFollowup(tabId, text, text, "");
    }
    if (receipt?.error) throw new Error(receipt.error);
    // Task 258: show the bubble at receipt time. The message is durable now;
    // waiting for the agent's consume event (which may not fire before the
    // turn ends, and never fires for a rejected steer) reads as "lost".
    // queued_followup is success: the instruction runs at the next
    // idle/tool-boundary kick, so it must not surface as a send failure.
    dispatchTo(tabId, { type: "guidance_bubble", text, inboxItemId: receipt?.itemId });
  }, [dispatchTo]);

  const steer = useCallback(async (text: string) => {
    if (!activeTabId) throw new Error(t("composer.workspaceStarting"));
    await steerForTab(activeTabId, text);
  }, [activeTabId, steerForTab]);

  const notice = useCallback((text: string, level: "info" | "warn" = "info") => {
    if (!activeTabId) return;
    dispatchTo(activeTabId, { type: "local_notice", level, text });
  }, [activeTabId, dispatchTo]);

  // Task 258: the guidance shelf records a receipt-time transcript bubble for
  // a queued steer/follow-up (Composer owns the durable call, this owns the
  // display). Same inboxItemId as the later steer event keeps one bubble.
  const queueGuidanceBubble = useCallback((text: string, inboxItemId?: string, createdAt?: number, tabId?: string) => {
    const target = tabId || activeTabId;
    if (!target || !text.trim()) return;
    dispatchTo(target, { type: "guidance_bubble", text: text.trim(), inboxItemId, createdAt });
  }, [activeTabId, dispatchTo]);

  // Extension form dismissed/submitted locally: hide the surface. The backend
  // round-trip (SubmitExtensionForm) lives in App.tsx, which owns the toast
  // context used for error reporting.
  const dismissExtensionForm = useCallback(() => {
    if (!activeTabId) return;
    dispatchTo(activeTabId, { type: "clearExtensionForm" });
  }, [activeTabId, dispatchTo]);

  // The App drained the queued extension notifications into the toast system.
  const drainExtensionNotifications = useCallback(() => {
    if (!activeTabId) return;
    dispatchTo(activeTabId, { type: "extension_notifications_drained" });
  }, [activeTabId, dispatchTo]);

  const isPromptCurrentForTab = useCallback((tabId: string, kind: "approval" | "ask" | "mcpInteraction", id: string) => (
    statesRef.current.get(tabId)?.[kind]?.id === id
  ), []);
  const approveForTab = useCallback((tabId: string, id: string, allow: boolean, session: boolean, persist: boolean, feedback = "") => {
    if (!tabId) return;
    const promptState = statesRef.current.get(tabId);
    // Pin the failure callback to the prompt-id epoch the RPC was issued in:
    // if a controller rebuild lands while the call is in flight, a late
    // failure must not undo bookkeeping the NEW controller wrote for the same
    // numeric id (#6432 round 4).
    const epoch = statesRef.current.get(tabId)?.promptEpoch ?? 0;
    dispatchTo(tabId, { type: "clearApproval" });
    // tl1480: deny feedback rides the same exact-identity resolve; empty
    // feedback keeps the wire object byte-identical to the pure deny.
    const answer = feedback ? { allow, session, persist, feedback } : { allow, session, persist };
    resolvePromptForTab(app, tabId, id, "approval", answer, promptState?.approval?.turnId ?? promptState?.activeTurnId, promptState?.approval?.runtimeEpoch ?? runtimeEpochByTabRef.current.get(tabId)).catch((error) => handlePromptFailure(dispatchTo, tabId, id, epoch, error, "approval"));
  }, [dispatchTo]);

  const approve = useCallback((id: string, allow: boolean, session: boolean, persist: boolean, feedback = "") => {
    if (activeTabId) approveForTab(activeTabId, id, allow, session, persist, feedback);
  }, [activeTabId, approveForTab]);

  const resolvePlanDecisionForTab = useCallback((tabId: string, id: string, action: "start_execution" | "revise_plan" | "exit_plan") => {
    if (!tabId) return;
    const promptState = statesRef.current.get(tabId);
    const epoch = statesRef.current.get(tabId)?.promptEpoch ?? 0;
    dispatchTo(tabId, { type: "clearApproval" });
    resolvePromptForTab(app, tabId, id, "plan", { action }, promptState?.approval?.turnId ?? promptState?.activeTurnId, promptState?.approval?.runtimeEpoch ?? runtimeEpochByTabRef.current.get(tabId)).catch((error) => handlePromptFailure(dispatchTo, tabId, id, epoch, error, "approval"));
  }, [dispatchTo]);

  const resolvePlanDecision = useCallback((id: string, action: "start_execution" | "revise_plan" | "exit_plan") => {
    if (activeTabId) resolvePlanDecisionForTab(activeTabId, id, action);
  }, [activeTabId, resolvePlanDecisionForTab]);

  const resolveRecoveryForTab = useCallback((tabId: string, id: string, action: "continue" | "continue_task" | "revise" | "stop", feedback = "") => {
    if (!tabId) return;
    const promptState = statesRef.current.get(tabId);
    const epoch = statesRef.current.get(tabId)?.promptEpoch ?? 0;
    dispatchTo(tabId, { type: "clearApproval" });
    resolvePromptForTab(app, tabId, id, "recovery", { action, feedback }, promptState?.approval?.turnId ?? promptState?.activeTurnId, promptState?.approval?.runtimeEpoch ?? runtimeEpochByTabRef.current.get(tabId)).catch((error) => handlePromptFailure(dispatchTo, tabId, id, epoch, error, "approval"));
  }, [dispatchTo]);

  const resolveRecovery = useCallback((id: string, action: "continue" | "continue_task" | "revise" | "stop", feedback = "") => {
    if (activeTabId) resolveRecoveryForTab(activeTabId, id, action, feedback);
  }, [activeTabId, resolveRecoveryForTab]);

  const answerQuestionForTab = useCallback((tabId: string, id: string, answers: QuestionAnswer[]): Promise<void> => {
    if (!tabId) return Promise.reject(new Error("source tab is unavailable"));
    const state = statesRef.current.get(tabId);
    const epoch = state?.promptEpoch ?? 0;
    return answerPromptForActiveTurn(app, tabId, id, answers, state?.ask?.turnId ?? state?.activeTurnId, state?.ask?.runtimeEpoch ?? runtimeEpochByTabRef.current.get(tabId)).then(
      () => dispatchTo(tabId, { type: "ask_submit_succeeded", id, epoch }),
      (error) => {
        // 任务536: a "prompt is not pending" / "already resolved" refusal means
        // the backend dropped the ask (timeout/cancel/refusal) while the panel
        // was still up. Close the panel like a stale error would — showing the
        // raw error only invited the user to refill a dead form. A log line at
        // info keeps the ask-panel trail; the reconcile below pulls the
        // authoritative prompt state so nothing else lingers.
        if (isStalePromptError(error) || judgePromptGoneError(errorMessage(error))) {
          if (judgePromptGoneError(errorMessage(error)) && !isStalePromptError(error)) {
            reportFrontendLog("ask-panel", "submit raced a closed prompt; panel expired", `tab=${tabId} kind=ask id=${id}: ${errorMessage(error)}`);
          }
          dispatchTo(tabId, { type: "expire_prompt", id, epoch, kind: "ask" });
        } else {
          dispatchTo(tabId, { type: "local_notice", level: "warn", text: t("notice.askSubmitFailed", { error: errorMessage(error) }), preserveRuntime: true });
        }
        void reconcileRuntimeAfterRejectedMutation(tabId);
        throw error;
      },
    );
  }, [dispatchTo, reconcileRuntimeAfterRejectedMutation]);

  const answerQuestion = useCallback((id: string, answers: QuestionAnswer[]): Promise<void> => {
    if (!activeTabId) return Promise.reject(new Error("active tab is unavailable"));
    return answerQuestionForTab(activeTabId, id, answers);
  }, [activeTabId, answerQuestionForTab]);

  // 任务806 要素①: the ask panel's first selection/typed edit hops here so the
  // backend stops the autopilot auto-decide timer. Fire-and-forget: a lost
  // signal only means the timer keeps the pre-806 behavior.
  const notifyAskInteractionForTab = useCallback((tabId: string, id: string): void => {
    if (!tabId || !id) return;
    try {
      app.NotifyAskInteractionForTab(tabId, id).catch(() => {});
    } catch {
      // best effort
    }
  }, []);

  const notifyAskInteraction = useCallback((id: string): void => {
    if (!activeTabId) return;
    notifyAskInteractionForTab(activeTabId, id);
  }, [activeTabId, notifyAskInteractionForTab]);

  // 任务844: panel hover (mousemove) hops here so the backend resets the
  // autopilot auto-decide window — "the user is reading" — bounded by the
  // backend's absolute hover budget. Fire-and-forget like the interaction hop
  // above: a lost signal only means the window keeps its plain countdown.
  const notifyAskActivityForTab = useCallback((tabId: string, id: string): void => {
    if (!tabId || !id) return;
    try {
      app.NotifyAskActivityForTab(tabId, id).catch(() => {});
    } catch {
      // best effort
    }
  }, []);

  const notifyAskActivity = useCallback((id: string): void => {
    if (!activeTabId) return;
    notifyAskActivityForTab(activeTabId, id);
  }, [activeTabId, notifyAskActivityForTab]);

  // 任务849: the ask panel's takeover toggle hops here. Unlike the two hops
  // above this one reports back — false means no timed ask consumed the
  // toggle (attended/high-risk ask, unknown/expired ID), so the panel can roll
  // its button state back instead of showing a takeover the backend is not
  // honoring. A bridge failure resolves false for the same reason.
  const notifyAskTakeoverForTab = useCallback(async (tabId: string, id: string, taking: boolean): Promise<boolean> => {
    if (!tabId || !id) return false;
    try {
      return await app.NotifyAskTakeoverForTab(tabId, id, taking);
    } catch {
      return false;
    }
  }, []);

  const notifyAskTakeover = useCallback(
    (id: string, taking: boolean): Promise<boolean> => notifyAskTakeoverForTab(activeTabId ?? "", id, taking),
    [activeTabId, notifyAskTakeoverForTab],
  );

  const answerMCPInteractionForTab = useCallback(
    (tabId: string, id: string, action: "accept" | "decline" | "cancel", content?: Record<string, unknown>) => {
      if (!tabId) return;
      const promptState = statesRef.current.get(tabId);
      const epoch = promptState?.promptEpoch ?? 0;
      dispatchTo(tabId, { type: "expire_prompt", id, epoch, kind: "mcp" });
      resolvePromptForTab(app, tabId, id, "mcp", { action, content: content ?? null }, promptState?.mcpInteraction?.turnId ?? promptState?.activeTurnId, promptState?.mcpInteraction?.runtimeEpoch ?? runtimeEpochByTabRef.current.get(tabId)).catch((error) => handlePromptFailure(dispatchTo, tabId, id, epoch, error, "mcp"));
    },
    [dispatchTo],
  );

  const answerMCPInteraction = useCallback(
    (id: string, action: "accept" | "decline" | "cancel", content?: Record<string, unknown>) => {
      if (activeTabId) answerMCPInteractionForTab(activeTabId, id, action, content);
    },
    [activeTabId, answerMCPInteractionForTab],
  );

  const setControllerModeForTab = useCallback((tabId: string, mode: Mode): Promise<void> => {
    if (!tabId) return Promise.resolve();
    const epoch = statesRef.current.get(tabId)?.promptEpoch ?? 0;
    return app.SetModeForTab(tabId, mode).then((drained) => {
      // Only dismiss the approvals the backend reports it actually
      // auto-allowed. Fresh prompts (plan/memory/sandbox escape) survive a
      // yolo switch backend-side and must stay visible (#6432 round 4).
      const ids = Array.isArray(drained) ? drained : [];
      if (ids.length) dispatchTo(tabId, { type: "approval_drained", ids, epoch });
    }).catch(() => {});
  }, [dispatchTo]);

  const setControllerMode = useCallback((mode: Mode): Promise<void> => {
    if (!activeTabId) return Promise.resolve();
    return setControllerModeForTab(activeTabId, mode);
  }, [activeTabId, setControllerModeForTab]);

  const setCollaborationModeForTab = useCallback(async (tabId: string, mode: CollaborationMode): Promise<void> => {
    if (!tabId) return;
    await app.SetCollaborationModeForTab(tabId, mode).catch(() => {});
    // 任务 465：切到 autopilot 档时后端自动满足 yolo 前置并即时排干普通工具
    // 审批；该 void 调用没有 drained ids 回传通道，这里按卡种对账——只有普通
    // 工具卡（kind 缺省/"tool"）会被 yolo 排干；plan/recovery/write_access 卡
    // 在 yolo 下从不排干（#6432），必须继续可见。与 SetToolApprovalModeForTab
    // 的 approval_drained 语义对齐。
    if (mode === "autopilot") {
      const state = statesRef.current.get(tabId);
      const visible = state?.approval;
      if (visible && (visible.kind ?? "tool") === "tool") {
        dispatchTo(tabId, { type: "approval_drained", ids: [visible.id], epoch: state.promptEpoch });
      }
    }
    await refreshMetaForTab(tabId);
  }, [dispatchTo, refreshMetaForTab]);

  const setCollaborationMode = useCallback(async (mode: CollaborationMode): Promise<void> => {
    if (!activeTabId) return;
    await setCollaborationModeForTab(activeTabId, mode);
  }, [activeTabId, setCollaborationModeForTab]);

  const setToolApprovalModeForTab = useCallback(async (tabId: string, mode: ToolApprovalMode): Promise<void> => {
    if (!tabId) return;
    const epoch = statesRef.current.get(tabId)?.promptEpoch ?? 0;
    // Backend reports auto-allowed pending approvals; the rest stay visible.
    const drained = await app.SetToolApprovalModeForTab(tabId, mode).catch(() => undefined);
    const ids = Array.isArray(drained) ? drained : [];
    if (ids.length) dispatchTo(tabId, { type: "approval_drained", ids, epoch });
    await refreshMetaForTab(tabId);
  }, [dispatchTo, refreshMetaForTab]);

  // Task 595: the four-tier single-select wire (ask|auto|yolo|autopilot).
  // Picking an attended tier while autopilot holds leaves autopilot in the
  // same backend call, so a mode-bar click always lands its tier in one hop.
  // tl1795 fail-fast: a tier switch the backend could not land must reach the
  // caller — the optimistic bare-flag drop in applyToolApprovalMode rolls
  // back on this rejection. A swallowed rejection used to pin the stale
  // profile against the persisted tab state across the restart window (UI
  // showed YOLO, backend stayed autopilot, ask still self-answered).
  const setApprovalTierForTab = useCallback(async (tabId: string, tier: ToolApprovalMode | "autopilot"): Promise<void> => {
    if (!tabId) return;
    const epoch = statesRef.current.get(tabId)?.promptEpoch ?? 0;
    try {
      const drained = await app.SetApprovalTierForTab(tabId, tier);
      const ids = Array.isArray(drained) ? drained : [];
      if (ids.length) dispatchTo(tabId, { type: "approval_drained", ids, epoch });
    } finally {
      await refreshMetaForTab(tabId);
    }
  }, [dispatchTo, refreshMetaForTab]);

  const setApprovalTier = useCallback(async (tier: ToolApprovalMode | "autopilot"): Promise<void> => {
    if (!activeTabId) return;
    await setApprovalTierForTab(activeTabId, tier);
  }, [activeTabId, setApprovalTierForTab]);

  const setToolApprovalMode = useCallback(async (mode: ToolApprovalMode): Promise<void> => {
    if (!activeTabId) return;
    await setToolApprovalModeForTab(activeTabId, mode);
  }, [activeTabId, setToolApprovalModeForTab]);

  const setQualityFloor = useCallback(async (floor: QualityFloor): Promise<void> => {
    if (!activeTabId) return;
    await app.SetQualityFloorForTab(activeTabId, floor).catch(() => undefined);
    await refreshMetaForTab(activeTabId);
  }, [activeTabId, refreshMetaForTab]);

  const setComposerProfileForTab = useCallback(async (
    tabId: string,
    collaborationMode: CollaborationMode,
    toolApprovalMode: ToolApprovalMode,
    goal: string,
    options?: { propagateError?: boolean },
  ): Promise<boolean> => {
    if (!tabId) return false;
    const state = statesRef.current.get(tabId);
    const promptEpoch = state?.promptEpoch ?? 0;
    const key = composerProfileApplicationKey(
      runtimeEpochByTabRef.current.get(tabId) ?? state?.meta?.runtime?.epoch,
      collaborationMode,
      toolApprovalMode,
      goal,
    );
    if (appliedComposerProfileByTabRef.current.get(tabId) === key) return true;
    const existing = composerProfileInFlightByTabRef.current.get(tabId);
    if (existing?.key === key) return existing.promise;

    const lifecycle = composerProfileLifecycleByTabRef.current.get(tabId) ?? 0;
    const previous = composerProfileQueueByTabRef.current.get(tabId) ?? Promise.resolve();
    const promise = previous.then(async () => {
      if ((composerProfileLifecycleByTabRef.current.get(tabId) ?? 0) !== lifecycle) return false;
      if (appliedComposerProfileByTabRef.current.get(tabId) === key) return true;
      let drained: string[] | void;
      try {
        drained = await app.SetComposerProfileForTab(
          tabId,
          collaborationMode,
          toolApprovalMode,
          goal,
        );
      } catch (error) {
        if ((composerProfileLifecycleByTabRef.current.get(tabId) ?? 0) === lifecycle) {
          await refreshMetaForTab(tabId);
        }
        if (options?.propagateError) throw error;
        return false;
      }
      if ((composerProfileLifecycleByTabRef.current.get(tabId) ?? 0) !== lifecycle) return false;
      appliedComposerProfileByTabRef.current.set(tabId, key);
      const ids = Array.isArray(drained) ? drained : [];
      if (ids.length) dispatchTo(tabId, { type: "approval_drained", ids, epoch: promptEpoch });
      await refreshMetaForTab(tabId);
      return true;
    });
    const tail = promise.then(() => {}, () => {});
    composerProfileQueueByTabRef.current.set(tabId, tail);
    composerProfileInFlightByTabRef.current.set(tabId, { key, promise });
    try {
      return await promise;
    } finally {
      const current = composerProfileInFlightByTabRef.current.get(tabId);
      if (current?.promise === promise) composerProfileInFlightByTabRef.current.delete(tabId);
      if (composerProfileQueueByTabRef.current.get(tabId) === tail) {
        composerProfileQueueByTabRef.current.delete(tabId);
      }
    }
  }, [dispatchTo, refreshMetaForTab]);

  const setGoalForTab = useCallback(async (tabId: string, goal: string): Promise<void> => {
    if (!tabId) return;
    // Propagate activation failures so the first Goal turn (especially structured
    // Skill submit) can abort instead of executing without an active Goal.
    try {
      await app.SetGoalForTab(tabId, goal);
    } finally {
      await refreshMetaForTab(tabId);
    }
  }, [refreshMetaForTab]);

  const setGoal = useCallback(async (goal: string): Promise<void> => {
    if (!activeTabId) return;
    await setGoalForTab(activeTabId, goal);
  }, [activeTabId, setGoalForTab]);

  const clearGoalForTab = useCallback(async (tabId: string): Promise<void> => {
    if (!tabId) return;
    try {
      await app.ClearGoalForTab(tabId);
    } finally {
      await refreshMetaForTab(tabId);
    }
  }, [refreshMetaForTab]);

  const clearGoal = useCallback(async (): Promise<void> => {
    if (!activeTabId) return;
    await clearGoalForTab(activeTabId);
  }, [activeTabId, clearGoalForTab]);

  const resumeGoalForTab = useCallback(async (tabId: string): Promise<boolean> => {
    if (!tabId) return false;
    try {
      const resumed = await app.ResumeGoalForTab(tabId);
      await refreshMetaForTab(tabId);
      return resumed;
    } catch {
      return false;
    }
  }, [refreshMetaForTab]);

  const resumeGoal = useCallback(async (): Promise<boolean> => {
    if (!activeTabId) return false;
    return resumeGoalForTab(activeTabId);
  }, [activeTabId, resumeGoalForTab]);

  const pauseGoalForTab = useCallback(async (tabId: string): Promise<boolean> => {
    if (!tabId) return false;
    try {
      const paused = await app.PauseGoalForTab(tabId);
      await refreshMetaForTab(tabId);
      return paused;
    } catch {
      return false;
    }
  }, [refreshMetaForTab]);

  const pauseGoal = useCallback(async (): Promise<boolean> => {
    if (!activeTabId) return false;
    return pauseGoalForTab(activeTabId);
  }, [activeTabId, pauseGoalForTab]);

  const newSession = useCallback(async () => {
    const tabId = activeTabId;
    if (tabId) await waitForTabReady(tabId);
    if (tabId) {
      addBreadcrumb("session.new", `click ${tabId}`);
      bumpCheckpointRefreshSeq(tabId);
      bumpSessionLoadSeq(tabId);
      dispatchTo(tabId, { type: "reset" });
      dispatchTo(tabId, { type: "hydrate_start", reason: "new-session" });
      addBreadcrumb("session.new", `visible-reset ${tabId}`);
    }
    try {
      if (tabId) await app.NewSessionForTab(tabId);
      else await app.NewSession();
      addBreadcrumb("session.new", `backend-done ${tabId ?? ""}`);
    } catch (err) {
      if (tabId) {
        dispatchTo(tabId, { type: "hydrate_error", reason: "new-session", error: errorMessage(err) });
        void loadSessionDataForTab(tabId, true, "new-session").then(() => {
          dispatchTo(tabId, { type: "local_notice", level: "warn", text: `New session failed: ${errorMessage(err)}` });
        });
      }
      return; // backend refused (workspace starting / failed) — keep the transcript
    }
    invalidateCache();
    if (tabId) {
      dispatchTo(tabId, { type: "history", messages: [] });
      dispatchTo(tabId, { type: "hydrate_done", completed: true });
      void refreshMetaForTab(tabId);
      app.ContextUsageForTab(tabId).then((context) => dispatchTo(tabId, { type: "context", context })).catch(() => {});
      void refreshCheckpoints(tabId);
    }
  }, [activeTabId, bumpCheckpointRefreshSeq, bumpSessionLoadSeq, dispatchTo, loadSessionDataForTab, refreshCheckpoints, refreshMetaForTab, waitForTabReady]);

  const clearSession = useCallback(async () => {
    const tabId = activeTabId;
    if (tabId) await waitForTabReady(tabId);
    if (tabId) {
      bumpCheckpointRefreshSeq(tabId);
      bumpSessionLoadSeq(tabId);
      sessionLoadInFlight.current.delete(tabId);
    }
    let cleared: { sessionPath: string; sessionRevision?: number; sessionDigest?: string; sessionGeneration: number };
    try {
      cleared = tabId ? await app.ClearSessionForTab(tabId) : await app.ClearSession();
    } catch {
      if (tabId) void loadSessionDataForTab(tabId, false, "startup", { preserveCachedHistory: true });
      return;
    }
    if (tabId) bumpSessionLoadSeq(tabId);
    invalidateCache();
    if (tabId) {
      // Retire every resident projection for this tab so a mode switch cannot
      // preferResident-serve the destroyed transcript.
      getTranscriptStore().evictTab(tabId);
      const existing = statesRef.current.get(tabId)?.meta;
      const nextMeta = {
        ...(existing ?? { label: "", ready: true, eventChannel: "agent:event", cwd: "" }),
        sessionPath: cleared.sessionPath || "",
        sessionRevision: cleared.sessionRevision,
        sessionDigest: cleared.sessionDigest,
        sessionGeneration: cleared.sessionGeneration,
      };
      // Meta first so reset preserves the replacement identity.
      dispatchTo(tabId, { type: "optimistic_meta", meta: nextMeta });
      dispatchTo(tabId, { type: "reset" });
      dispatchTo(tabId, { type: "history", messages: [] });
    }
  }, [activeTabId, bumpCheckpointRefreshSeq, bumpSessionLoadSeq, dispatchTo, loadSessionDataForTab, waitForTabReady]);

  const listSessions = useCallback(async (): Promise<SessionMeta[]> => {
    const page = await app.ListHistorySessions({ scope: "all", workspaceRoot: "", status: "all", timeFilter: "all", query: "", cursor: "", limit: 200 });
    if (!page) throw new Error(t("history.failedLoadHistory"));
    return asArray<SessionMeta>(page.items);
  }, []);
  const listTrashedSessions = useCallback(async (): Promise<SessionMeta[]> => asArray<SessionMeta>(await app.ListTrashedSessions()), []);
  const retrySessionHistory = useCallback(async (tabId?: string) => {
    const id = tabId || activeTabIdRef.current; if (!id) return;
    const m = statesRef.current.get(id)?.meta;
    await loadSessionDataForTab(id, false, "startup", { sessionPath: m?.sessionPath, sessionRevision: m?.sessionRevision, sessionDigest: m?.sessionDigest, preserveCachedHistory: false });
  }, [loadSessionDataForTab]);
  // tl1401: the backend emits session:consolidated after a recovery-copy merge
  // rewrites the main transcript on disk. A tab showing that session keeps its
  // in-memory snapshot and reads the stale pane as lost history, so the App
  // level listener funnels the event here: every tab whose sessionPath matches
  // the consolidated main reloads its transcript projection in place. The
  // reload is a full reset (reset=true → the surface rebuilds and history is
  // re-fetched; the old revision/digest would veto the cached copy anyway),
  // and the "synthesize-done" reason marks the decision in the session
  // monitor so "why did this tab reload" stays diagnosable.
  const reloadTranscriptsForConsolidatedSession = useCallback(async (mainPath: string) => {
    const target = (mainPath ?? "").trim();
    if (!target) return;
    const matched: string[] = [];
    for (const [tabId, tabState] of statesRef.current.entries()) {
      if ((tabState.meta?.sessionPath ?? "").trim() === target) matched.push(tabId);
    }
    for (const tabId of matched) {
      await loadSessionDataForTab(tabId, true, "synthesize-done");
    }
  }, [loadSessionDataForTab]);
  const reconcileSessionNavigationForTab = useCallback(async (
    tabId: string,
    navigationSeq: number,
    sessionSeq: number,
  ): Promise<boolean> => {
    // Resample and replay prompts cleared by post-Resume/Open hydration.
    // Resume/Open already applied the authoritative page. Bind its generation
    // without resetting it or superseding the navigation that delivered it.
    await refreshMetaOnlyForTab(tabId, true);
    if (!isNavigationIntentCurrent(navigationSeq) || !sessionLoadCurrent(tabId, sessionSeq)) return false;
    await reconcileTabRuntime(tabId, { hydrateSessionData: false, refreshAncillary: false });
    if (!isNavigationIntentCurrent(navigationSeq) || !sessionLoadCurrent(tabId, sessionSeq)) return false;
    replayPendingPromptsForActiveTab(tabId);
    return true;
  }, [isNavigationIntentCurrent, reconcileTabRuntime, refreshMetaOnlyForTab, sessionLoadCurrent]);
  // Task 400: `cause` is the caught read error; when present the hydrate_error
  // detail carries it so the banner's Details names the real failure.
  const failSessionNavigation = useCallback(async (navigationSeq: number, tabId: string, cause?: unknown): Promise<SurfaceDataCommit> => {
    if (!isNavigationIntentCurrent(navigationSeq)) return { intent: navigationSeq, outcome: "superseded", tabId };
    const error = hydrateFailureDetail(
      t("history.failedOpenSession"),
      cause,
      (causeText) => t("history.failedOpenSessionDetail", { reason: causeText }),
    );
    dispatchTo(tabId, { type: "hydrate_error", reason: "resume-session", error });
    await restoreNavigationSource(navigationSeq, tabId, error);
    return { intent: navigationSeq, outcome: "failed", tabId, error };
  }, [dispatchTo, isNavigationIntentCurrent, restoreNavigationSource]);
  const resumeSession = useCallback((path: string, tabId?: string, navigationIntentSeq?: number): NavigationResult<void> | undefined => {
    const targetTabId = tabId || activeTabId;
    if (!targetTabId) return;
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    snapshotNavigationSourceTab(navigationSeq);
    const terminal = (outcome: SurfaceDataOutcome, error?: string): SurfaceDataCommit => ({ intent: navigationSeq, outcome, tabId: targetTabId, error });
    const existingState = statesRef.current.get(targetTabId);
    const sameSession = sameSessionHydrateIdentity({ sessionPath: path }, existingState?.meta); const placeholderItems = sameSessionPlaceholderItems({ sessionPath: path }, existingState);
    if (existingState?.meta) dispatchTo(targetTabId, { type: "optimistic_meta", meta: { ...existingState.meta, sessionPath: path } });
    dispatchTo(targetTabId, { type: "hydrate_start", reason: "resume-session", placeholderItems });
    if (!sameSession) dispatchTo(targetTabId, { type: "reset" });
    const surfaceReady = (async (): Promise<SurfaceDataCommit> => {
      await requireRegisteredNavigationIntent(navigationSeq);
      if (tabId) await waitForTabReady(tabId);
      else if (!(await waitForBackendActiveTab(targetTabId))) {
        return failSessionNavigation(navigationSeq, targetTabId);
      }
      if (!navigationCompletionCurrent(navigationSeq, "session.resume", targetTabId)) return terminal("superseded");
      const seq = bumpSessionLoadSeq(targetTabId);
      dispatchTo(targetTabId, { type: "hydrate_start", reason: "resume-session", placeholderItems });
      // Task 196: the 13.7 s stall lived between "hydrate reloaded history" and
      // the next switch-tab timing, with nothing in between to say what it did.
      // Split it: read = bridge round trip (backend read + serialize + transfer),
      // apply = the dispatches that parse the page into store state.
      const hydrateReadStart = performance.now();
      let page: HistoryPage;
      try {
        page = tabId
          ? await app.ResumeSessionPageForTab(tabId, path, HISTORY_PAGE_TURNS)
          : await app.ResumeSessionPage(path, HISTORY_PAGE_TURNS);
      } catch (resumeErr) {
        noteStageTiming(targetTabId, "hydrate:read", performance.now() - hydrateReadStart);
        if (!isNavigationIntentCurrent(navigationSeq) || !sessionLoadCurrent(targetTabId, seq)) return terminal("superseded");
        return failSessionNavigation(navigationSeq, targetTabId, resumeErr);
      }
      noteStageTiming(targetTabId, "hydrate:read", performance.now() - hydrateReadStart);
      if (!navigationCompletionCurrent(navigationSeq, "session.resume", targetTabId) || !sessionLoadCurrent(targetTabId, seq)) return terminal("superseded");
      const hydrateApplyStart = performance.now();
      dispatchTo(targetTabId, { type: "reset" });
      dispatchTo(targetTabId, { type: "history_page", page, mode: "replace" });
      dispatchTo(targetTabId, { type: "hydrate_done", completed: true });
      noteStageTiming(targetTabId, "hydrate:apply", performance.now() - hydrateApplyStart);
      if (!(await reconcileSessionNavigationForTab(targetTabId, navigationSeq, seq))) return terminal("superseded");
      app.ContextUsageForTab(targetTabId).then((context) => dispatchTo(targetTabId, { type: "context", context })).catch(() => {});
      void refreshCheckpoints(targetTabId);
      return terminal("ready");
    })().catch((surfaceErr) => failSessionNavigation(navigationSeq, targetTabId, surfaceErr));
    return { value: undefined, surfaceReady };
  }, [activeTabId, beginActiveNavigation, bumpSessionLoadSeq, dispatchTo, failSessionNavigation, navigationCompletionCurrent, reconcileSessionNavigationForTab, refreshCheckpoints, requireRegisteredNavigationIntent, sessionLoadCurrent, snapshotNavigationSourceTab, waitForBackendActiveTab, waitForTabReady]);

  const openChannelSession = useCallback((path: string, tabId: string, navigationIntentSeq?: number): NavigationResult<void> | undefined => {
    if (!tabId) return;
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    snapshotNavigationSourceTab(navigationSeq);
    const existingState = statesRef.current.get(tabId); const sameSession = sameSessionHydrateIdentity({ sessionPath: path }, existingState?.meta);
    if (existingState?.meta) dispatchTo(tabId, { type: "optimistic_meta", meta: { ...existingState.meta, sessionPath: path } });
    dispatchTo(tabId, { type: "hydrate_start", reason: "resume-session", placeholderItems: sameSessionPlaceholderItems({ sessionPath: path }, existingState) });
    if (!sameSession) dispatchTo(tabId, { type: "reset" });
    const terminal = (outcome: SurfaceDataOutcome, error?: string): SurfaceDataCommit => ({ intent: navigationSeq, outcome, tabId, error });
    const surfaceReady = (async (): Promise<SurfaceDataCommit> => {
      await requireRegisteredNavigationIntent(navigationSeq);
      await waitForTabReady(tabId);
      if (!navigationCompletionCurrent(navigationSeq, "session.channel", tabId)) return terminal("superseded");
      const seq = bumpSessionLoadSeq(tabId);
      let page: HistoryPage;
      try {
        page = await app.OpenChannelSessionPageForTab(tabId, path, HISTORY_PAGE_TURNS);
      } catch (channelErr) {
        if (!isNavigationIntentCurrent(navigationSeq) || !sessionLoadCurrent(tabId, seq)) return terminal("superseded");
        return failSessionNavigation(navigationSeq, tabId, channelErr);
      }
      if (!navigationCompletionCurrent(navigationSeq, "session.channel", tabId) || !sessionLoadCurrent(tabId, seq)) return terminal("superseded");
      dispatchTo(tabId, { type: "reset" });
      dispatchTo(tabId, { type: "history_page", page, mode: "replace" });
      dispatchTo(tabId, { type: "hydrate_done", completed: true });
      if (!(await reconcileSessionNavigationForTab(tabId, navigationSeq, seq))) return terminal("superseded");
      app.ContextUsageForTab(tabId).then((context) => dispatchTo(tabId, { type: "context", context })).catch(() => {});
      void refreshCheckpoints(tabId);
      return terminal("ready");
    })().catch((surfaceErr) => failSessionNavigation(navigationSeq, tabId, surfaceErr));
    return { value: undefined, surfaceReady };
  }, [beginActiveNavigation, bumpSessionLoadSeq, dispatchTo, failSessionNavigation, isNavigationIntentCurrent, navigationCompletionCurrent, reconcileSessionNavigationForTab, refreshCheckpoints, requireRegisteredNavigationIntent, sessionLoadCurrent, snapshotNavigationSourceTab, waitForTabReady]);

  const previewSession = useCallback(async (path: string): Promise<HistoryMessage[]> => asArray<HistoryMessage>(await app.PreviewSession(path).catch(() => [])), []);
  const deleteSession = useCallback((path: string) => app.DeleteSession(path).finally(() => invalidateCache()), []);
  const restoreSession = useCallback((path: string) => app.RestoreSession(path).finally(() => invalidateCache()), []);
  const purgeTrashedSession = useCallback((path: string) => app.PurgeTrashedSession(path).finally(() => invalidateCache()), []);
  const renameSession = useCallback((path: string, title: string) => app.RenameSession(path, title).catch(() => {}).finally(() => invalidateCache()), []);
  const refreshMeta = useCallback(async () => {
    if (!activeTabId) return;
    invalidateSharedQuery("MetaForTab", [activeTabId]);
    await refreshMetaForTab(activeTabId);
  }, [activeTabId, refreshMetaForTab]);

  const refreshWorkspaceState = useCallback(async (path: string, navigationSeq: number): Promise<string> => {
    if (!path) return path;
    if (!isNavigationIntentCurrent(navigationSeq)) await reassertVisibleTabAfterStaleNavigation("workspace.switch", "");
    else {
      const activatedTabId = await syncActiveTabFromBackend(true, false, { navigationIntentSeq: navigationSeq, surfacePolicy: "replace-surface", deferHydration: true });
      if (!isNavigationIntentCurrent(navigationSeq)) await reassertVisibleTabAfterStaleNavigation("workspace.switch", activatedTabId ?? "");
    }
    return path;
  }, [isNavigationIntentCurrent, reassertVisibleTabAfterStaleNavigation, syncActiveTabFromBackend]);

  const pickWorkspace = useCallback(async (navigationIntentSeq?: number): Promise<string> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    const path = await app.PickWorkspace();
    return refreshWorkspaceState(path, navigationSeq);
  }, [beginActiveNavigation, refreshWorkspaceState, requireRegisteredNavigationIntent]);
  const switchWorkspace = useCallback(async (path: string, navigationIntentSeq?: number): Promise<string> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    const next = await app.SwitchWorkspace(path);
    return refreshWorkspaceState(next, navigationSeq);
  }, [beginActiveNavigation, refreshWorkspaceState, requireRegisteredNavigationIntent]);

  const compact = useCallback(() => {
    const tabId = activeTabIdRef.current;
    if (!tabId) return;
    void waitForTabReady(tabId).then(() => app.CompactForTab(tabId).catch(() => {}));
  }, [waitForTabReady]);

  const enqueueModelSwitch = useCallback((tabId: string, name: string, fallbackBalance?: BalanceInfo) => {
    let queue = modelSwitchQueueByTab.current.get(tabId);
    if (!queue) {
      queue = { running: false, fallbackBalance };
      modelSwitchQueueByTab.current.set(tabId, queue);
    }
    const queueState = queue;

    return new Promise<ModelSwitchQueueResult>((resolve, reject) => {
      const request: ModelSwitchQueueRequest = { name, resolve, reject };
      const run = (next: ModelSwitchQueueRequest) => {
        queueState.running = true;
        void Promise.resolve()
          .then(() => app.SetModelForTab(tabId, next.name))
          .then(
            () => next.resolve("applied"),
            (err) => next.reject(err),
          )
          .finally(() => {
            if (modelSwitchQueueByTab.current.get(tabId) !== queueState) return;
            const pending = queueState.pending;
            queueState.pending = undefined;
            if (pending) {
              run(pending);
              return;
            }
            queueState.running = false;
            modelSwitchQueueByTab.current.delete(tabId);
          });
      };

      if (queueState.running) {
        queueState.pending?.resolve("superseded");
        queueState.pending = request;
        return;
      }
      run(request);
    });
  }, []);

  const { setModelForTab, setEffortForTab } = useMemo(() => createControllerModelCommands({
    statesRef, modelSwitchSeqByTab, modelSwitchSuccessVersionByTab, modelSwitchQueueByTab,
    enqueueModelSwitch, clearBalanceForTab, dispatchTo, refreshBalanceForTab, refreshMetaForTab,
  }), [enqueueModelSwitch, clearBalanceForTab, dispatchTo, refreshBalanceForTab, refreshMetaForTab]);
  const setModel = useCallback((name: string) => activeTabId ? setModelForTab(activeTabId, name) : Promise.resolve(false), [activeTabId, setModelForTab]);
  const setEffort = useCallback((level: string) => activeTabId ? setEffortForTab(activeTabId, level) : Promise.resolve(), [activeTabId, setEffortForTab]);

  // refreshJobs re-pulls the active tab's background-job table (tl1912 / #9521)
  // while the status-bar jobs popover is open so elapsed time and ~N tok/s stay fresh.
  const refreshJobs = useCallback(async (): Promise<void> => {
    const tabId = activeTabId;
    if (!tabId) return;
    try {
      const jobs = asArray(await app.JobsForTab(tabId));
      dispatchTo(tabId, { type: "jobs", jobs });
    } catch {
      // Best-effort: the popover keeps showing the last snapshot.
    }
  }, [activeTabId, dispatchTo]);

  const cancelJob = useCallback(async (jobID: string): Promise<boolean> => {
    const tabId = activeTabId;
    if (!tabId || !jobID.trim()) return false;
    try {
      const cancelled = await app.CancelJobForTab(tabId, jobID);
      const jobs = asArray(await app.JobsForTab(tabId));
      dispatchTo(tabId, { type: "jobs", jobs });
      await refreshMetaForTab(tabId);
      return cancelled;
    } catch {
      dispatchTo(tabId, { type: "local_notice", level: "warn", text: t("status.jobStopFailed") });
      return false;
    }
  }, [activeTabId, dispatchTo, refreshMetaForTab]);

  const fetchMemory = useCallback((): Promise<MemoryView> =>
    app.Memory().catch(() => ({
      docs: [], facts: [], archives: [], scopes: [], instructionDiagnostics: [], conflicts: [],
      lastRecall: { query: "", hits: [], omitted: 0, charBudget: 0, usedChars: 0 },
      storeDir: "", available: false,
    })), []);
  const remember = useCallback(async (scope: string, note: string) => { await app.Remember(scope, note).catch(() => {}); }, []);
  const forget = useCallback(async (name: string) => { await app.Forget(name).catch(() => {}); }, []);
  const saveDoc = useCallback(async (path: string, body: string) => { await app.SaveDoc(path, body).catch(() => {}); }, []);

  const adoptReturnedTab = async (tab: TabMeta, sourceTabId: string, navigationSeq: number, reason: string): Promise<string | undefined> => {
    const snapshotAt = promptEventClock();
    const navigationUnchanged = activeNavigationSeqRef.current === navigationSeq;
    const activateFork = tab.active && navigationUnchanged && activeTabIdRef.current === sourceTabId;
    if (!activateFork) {
      dispatchTo(tab.id, { type: "optimistic_meta", meta: metaFromTab(tab, statesRef.current.get(tab.id)?.meta) });
      dispatchRuntimeStatusForTab(tab.id, tab, snapshotAt);
      const currentTabId = activeTabIdRef.current;
      if (tab.active) {
        await reassertVisibleTabAfterStaleNavigation(reason, tab.id);
      } else if (!tab.active && navigationUnchanged && currentTabId === sourceTabId) {
        await syncActiveTabFromBackend(false, true);
      }
      addBreadcrumb(reason, `stale completion ${tab.id} current=${currentTabId ?? ""}`);
      await waitForTabReady(tab.id);
      return tab.id;
    }
    beginActiveNavigation();
    setActiveTabId(tab.id);
    activeTabIdRef.current = tab.id;
    confirmBackendActiveTab(tab.id);
    dispatchRuntimeStatusForTab(tab.id, tab, snapshotAt);
    await waitForTabReady(tab.id);
    await loadSessionDataForTab(tab.id, true);
    await reconcileTabRuntime(tab.id, RUNTIME_STATUS_ONLY);
    return tab.id;
  };
  const rewindForTabDetailed = useCallback(async (sourceTabId: string, turn: number, scope: string): Promise<RewindResultView & { ok: boolean }> => {
    if (!sourceTabId) return { ok: false };
    const forkNavigationSeq = activeNavigationSeqRef.current;
    await waitForTabReady(sourceTabId);
    const actionScope = (["fork", "fork-worktree", "summ-from", "summ-upto", "conversation", "code", "both"].includes(scope) ? scope : "both") as MessageActionScope;
    const { messageActionBusyText } = await import("./controllerSwitchNotices");
    dispatchTo(sourceTabId, { type: "message_action_start", action: { turn, scope: actionScope } });
    dispatchTo(sourceTabId, { type: "local_notice", level: "info", text: messageActionBusyText(actionScope) });
    try {
      if (actionScope === "fork" || actionScope === "fork-worktree") {
        return settleForkConversationForTab(app, sourceTabId, turn, actionScope === "fork-worktree",
          (tabId, level, text) => dispatchTo(tabId, { type: "local_notice", level, text }),
          tab => adoptReturnedTab(tab, sourceTabId, forkNavigationSeq, "tab.fork"),
          () => syncActiveTabFromBackend(true));
      }

      let outcome: RewindResultView & { ok: boolean } = { ok: true };
      let partialNotice = "";
      if (actionScope === "summ-from") await app.SummarizeFromForTab(sourceTabId, turn);
      else if (actionScope === "summ-upto") await app.SummarizeUpToForTab(sourceTabId, turn);
      else {
        const { commitRewindWithPreview, partialRewindNotice, rewindFailureDetail, rewindOutcome, settleRewindTarget } = await import("./rewindCommit");
        const result = await commitRewindWithPreview(sourceTabId, turn, actionScope);
        if (!result?.ok) {
          dispatchTo(sourceTabId, { type: "local_notice", level: "warn", text: rewindFailureDetail(result) });
          return { ok: false, written: result?.written, deleted: result?.deleted };
        }
        outcome = rewindOutcome(result);
        outcome.tabId = await settleRewindTarget(result, tab => adoptReturnedTab(tab, sourceTabId, forkNavigationSeq, "tab.rewind"), waitForTabReady);
        partialNotice = partialRewindNotice(result);
      }

      await loadSessionDataForTab(sourceTabId, true, "rewind");
      if (partialNotice) await import("./rewindCommit").then(({ dispatchPartialRewindNotice }) =>
        dispatchPartialRewindNotice(partialNotice, sourceTabId, outcome.tabId, (tabId, text) => dispatchTo(tabId, { type: "local_notice", level: "warn", text })));
      return outcome;
    } catch {
      if (actionScope === "fork" || actionScope === "fork-worktree") {
        dispatchTo(sourceTabId, { type: "local_notice", level: "warn", text: t("rewind.forkFailed") });
      }
      return { ok: false };
    } finally {
      dispatchTo(sourceTabId, { type: "message_action_done" });
    }
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, loadSessionDataForTab, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime, syncActiveTabFromBackend, waitForTabReady]);

  const rewindForTab = useCallback(async (sourceTabId: string, turn: number, scope: string): Promise<boolean> => {
    return (await rewindForTabDetailed(sourceTabId, turn, scope)).ok;
  }, [rewindForTabDetailed]);

  // tl2595：editAndResendForTab（tl1544 运行中编辑重发的前端桥接面）随实验
  // 退役删除——运行中编辑入口恒为拒绝现状；回合后的 rewindForTabDetailed
  // （回溯+编辑重发）链零变化。

  const rewind = useCallback(async (turn: number, scope: string): Promise<boolean> => {
    if (!activeTabId) return false;
    return rewindForTab(activeTabId, turn, scope);
  }, [activeTabId, rewindForTab]);

  const undoRewindForTab = useCallback(async (sourceTabId: string, transactionId: string): Promise<boolean> => {
    if (!sourceTabId || !transactionId) return false;
    try {
      const { undoCommittedRewind } = await import("./rewindCommit");
      const result = await undoCommittedRewind(sourceTabId, transactionId);
      if (!result?.ok) {
        const detail = result?.error || "undo rewind failed";
        dispatchTo(sourceTabId, { type: "local_notice", level: "warn", text: detail });
        return false;
      }
      await loadSessionDataForTab(sourceTabId, true, "rewind");
      return true;
    } catch (err) {
      dispatchTo(sourceTabId, {
        type: "local_notice",
        level: "warn",
        text: err instanceof Error ? err.message : String(err),
      });
      return false;
    }
  }, [dispatchTo, loadSessionDataForTab]);

  // Tab management: switch preserves per-tab state; open creates it.
  const switchTab = useCallback(async (tabId: string, optimisticTab?: TabMeta, navigationIntentSeq?: number): Promise<TabMeta[] | undefined> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    if (!navigationCompletionCurrent(navigationSeq, "tab.switch", tabId)) return undefined;
    snapshotNavigationSourceTab(navigationSeq);
    const startedAt = Date.now();
    topicActivationSeqRef.current += 1;
    const switchRequestId = `fe-switch-${Date.now()}-${topicActivationSeqRef.current}`;
    noteActivationRequested(switchRequestId);
    const previousTabId = activeTabIdRef.current;
    const previousTarget = statesRef.current.get(tabId);
    // A listed tab alone does not bind a live tail. Only the surface metadata
    // can authorize persisted rows, placeholders or a resident snapshot.
    const currentTargetIdentity = previousTarget?.meta;
    if (optimisticTab && currentTargetIdentity && olderSessionGeneration(currentTargetIdentity, optimisticTab)) {
      optimisticTab = { ...optimisticTab, sessionPath: currentTargetIdentity.sessionPath, sessionGeneration: currentTargetIdentity.sessionGeneration,
        sessionRevision: currentTargetIdentity.sessionRevision, sessionDigest: currentTargetIdentity.sessionDigest };
    }
    const targetIdentity = optimisticTab ?? currentTargetIdentity;
    const targetSessionPath = targetIdentity?.sessionPath;
    const targetSessionRevision = targetIdentity?.sessionRevision;
    const targetSessionDigest = targetIdentity?.sessionDigest;
    const targetSessionGeneration = targetIdentity?.sessionGeneration;
    // Only a cold tab has no rows to misattribute. Matching the listed binding
    // there avoids a second reset wiping the running status just reconciled.
    const sameSession = sameSessionHydrateIdentity(targetIdentity, previousTarget ? currentTargetIdentity : listedSessionIdentityByTabRef.current.get(tabId));
    const targetState = sameSession ? previousTarget : undefined;
    const optimisticStatus = optimisticTab ? backendStatusFromRuntimeMeta(optimisticTab) : undefined;
    // 任务726：活动轮不走本地快照，交给共享 hydrate 做指纹对账、有界重试和 rebase。
    const targetTurnLive = Boolean(optimisticStatus?.running);
    const adoptUnboundLiveSurface = canAdoptUnboundLiveSurface(targetIdentity, currentTargetIdentity, previousTarget,
      targetTurnLive || Boolean(previousTarget?.pendingSubmissionId), optimisticTab?.runtime?.epoch, runtimeEpochByTabRef.current.get(tabId));
    // tl1518: within a session, keep instant switch-back (33b6c32ec).
    // The shared hydrate checks fresh metadata for missed turns.
    const hasLocalItems = Boolean(targetState?.items?.length);
    const preserveTargetSurface = hasLocalItems || sameSession || adoptUnboundLiveSurface;
    const placeholderItems = hasLocalItems ? targetState?.items : undefined;
    // Task 123 (S5): a prefetched page lives in the transcript store, not in the
    // tab's surface state, so `preserveCachedHistory` must consult the store too
    // — otherwise the resident page is ignored (preferResident stays false) and
    // the switch pays the backend read the prefetch just saved. `skipHistory`
    // remains keyed on surface items: without them the page still has to be
    // applied to the tab.
    const targetResidentInStore = Boolean(
      targetState?.meta?.sessionPath && getTranscriptStore().isResident(tabId, targetState.meta.sessionPath),
    );
    const preserveCachedHistory = hasLocalItems || targetResidentInStore;
    addBreadcrumb("tab.switch", `click ${tabId}`);
    setActiveTabId(tabId);
    activeTabIdRef.current = tabId;
    tabLastActiveAt.current.set(tabId, performance.now());
    // Task 123 (S5): warm the most-recently-used other tabs so returning to one
    // of them is served from the store. Fire-and-forget on purpose: a warm-up
    // must never delay the switch it rides on, and the budget guard inside
    // prefetchMruTabs drops the work when the store has no headroom.
    const prefetchCandidates: PrefetchCandidate[] = [];
    for (const [candidateTabId, candidateState] of statesRef.current) {
      if (candidateTabId === tabId) continue;
      const candidatePath = candidateState.meta?.sessionPath?.trim();
      if (!candidatePath) continue;
      prefetchCandidates.push({
        tabId: candidateTabId,
        sessionPath: candidatePath,
        revision: candidateState.meta?.sessionRevision,
        digest: candidateState.meta?.sessionDigest,
      });
    }
    prefetchCandidates.sort((a, b) => (tabLastActiveAt.current.get(b.tabId) ?? 0) - (tabLastActiveAt.current.get(a.tabId) ?? 0));
    prefetchMruTabs(prefetchCandidates);
    dispatchTo(tabId, { type: "backend_activation_start", backendPendingPrompt: Boolean(optimisticTab?.pendingPrompt) });
    noteActivationStarted(switchRequestId, tabId);
    if (optimisticTab) {
      dispatchTo(tabId, { type: "optimistic_meta", meta: metaFromTab(optimisticTab, statesRef.current.get(tabId)?.meta) });
    }
    // Remote tabs have no local controller/history slice. Their transcript is
    // hydrated by useRemoteSession via RemoteTabSnapshot after ready. Running
    // HistorySliceForTab here fails with "session path unavailable" and the
    // hydrateError path would bounce the user back to the previous local tab.
    if (optimisticTab?.remote) {
      if (!preserveTargetSurface) dispatchTo(tabId, { type: "reset" });
      dispatchTo(tabId, { type: "hydrate_done" });
      const backendActivation = app.SetActiveTab(tabId)
        .then(async () => {
          if (!isNavigationIntentCurrent(navigationSeq) || activeTabIdRef.current !== tabId) {
            noteActivationSettled(switchRequestId, "cancelled");
            await reassertVisibleTabAfterStaleNavigation("tab.switch", tabId);
            return false;
          }
          confirmBackendActiveTab(tabId);
          noteActivationSettled(switchRequestId, "ready");
          return true;
        })
        .catch((err) => {
          noteActivationSettled(switchRequestId, "failed", errorMessage(err));
          if (!isNavigationIntentCurrent(navigationSeq)) return false;
          dispatchTo(tabId, { type: "backend_activation_done" });
          if (previousTabId && activeTabIdRef.current === tabId) {
            setActiveTabId(previousTabId);
            activeTabIdRef.current = previousTabId;
          }
          return false;
        });
      trackBackendActivation(tabId, backendActivation);
      return backendActivation.then(async (activated) => {
        if (!activated || !isNavigationIntentCurrent(navigationSeq)) return undefined;
        return reconcileTabRuntime(tabId, RUNTIME_STATUS_ONLY);
      });
    }
    if (!preserveTargetSurface) dispatchTo(tabId, { type: "reset" });
    if (optimisticStatus?.running) dispatchTo(tabId, optimisticStatus);
    dispatchTo(tabId, { type: "hydrate_start", reason: "switch-tab", placeholderItems });
    addBreadcrumb("tab.switch", `active-rendered ${tabId} ms=${Date.now() - startedAt}`);
    const backendActivation = app.SetActiveTab(tabId)
      .then(async () => {
        const navigationCurrent = isNavigationIntentCurrent(navigationSeq);
        if (!navigationCurrent || activeTabIdRef.current !== tabId) {
          const currentTabId = activeTabIdRef.current;
          noteActivationSettled(switchRequestId, "cancelled");
          await reassertVisibleTabAfterStaleNavigation("tab.switch", tabId);
          addBreadcrumb("tab.switch", `set-active-stale ${tabId} seq=${navigationSeq} current=${currentTabId ?? ""} ms=${Date.now() - startedAt}`);
          return false;
        }
        confirmBackendActiveTab(tabId);
        // Re-run the scoped replay after backend activation. This closes the
        // window where the runtime is reattached while the optimistic switch
        // is in flight and the first replay still sees no controller on tabId.
        replayPendingPromptsForActiveTab(tabId);
        addBreadcrumb("tab.switch", `set-active-done ${tabId} ms=${Date.now() - startedAt}`);
        return true;
      })
      .catch((err) => {
        noteActivationSettled(switchRequestId, "failed", errorMessage(err));
        if (!isNavigationIntentCurrent(navigationSeq)) return false;
        dispatchTo(tabId, { type: "backend_activation_done" });
        dispatchTo(tabId, { type: "hydrate_error", reason: "switch-tab", error: errorMessage(err) });
        if (previousTabId && activeTabIdRef.current === tabId) {
          setActiveTabId(previousTabId);
          activeTabIdRef.current = previousTabId;
          addBreadcrumb("tab.switch", `set-active-failed-reverted ${tabId} -> ${previousTabId} ms=${Date.now() - startedAt}`);
        }
        return false;
      });
    trackBackendActivation(tabId, backendActivation);
    const backendSwitch = backendActivation
      .then(async (activated) => {
        if (!activated || !isNavigationIntentCurrent(navigationSeq)) {
          if (!activated) noteActivationSettled(switchRequestId, "failed", "backend activation did not complete");
          return undefined;
        }
        const tabs = await reconcileTabRuntime(tabId, { hydrateSessionData: false, refreshAncillary: false });
        if (!isNavigationIntentCurrent(navigationSeq)) return tabs;
        const bound = statesRef.current.get(tabId)?.meta;
        // A follow may have finished (even with hydrateError) or still be in flight.
        // Settle the click against that read, without restarting the superseded one.
        const hydration = !hydrateIdentityCurrent(targetSessionPath ?? "", targetSessionGeneration, bound?.sessionPath, bound?.sessionGeneration)
          ? sessionLoadInFlight.current.get(tabId)?.promise ?? Promise.resolve()
          : loadSessionDataForTab(tabId, false, "switch-tab", {
          // Local rows are not the same thing as a history page. A tab that is mid-stream has
          // items - the streaming turn's own rows - but nothing behind them, so treating any
          // local item as "history is already here" skips the fetch outright and leaves the live
          // turn floating over an empty transcript.
          //
          // The test is whether a row came from a page, not historyTotalTurns: a tab hydrated
          // under the old always-skip behaviour never had a page fetched, so its counter is
          // still 0 while its rows are real history. Requiring the counter made the skip
          // unreachable for exactly the tabs it exists for - every switch back refetched, which
          // measured 2.0s in desktop.log (switch-tab:history 2025ms of a 2026ms total).
          // History rows are the ones carrying historyTurn; live rows never do.
          skipHistory: (!targetTurnLive && hasLocalItems && (hasReusableCachedTranscript(targetState, targetSessionPath, targetSessionRevision, targetSessionDigest) ||
            Boolean(targetState?.items?.some((item) => item.kind === "user" && item.historyTurn != null && item.historyTurn > 0)))) ||
            // Task 232: the previous reset emptied this surface while the LRU
            // still holds its projection - serve the local snapshot.
            // 任务726: 活动轮目标同样不走这条 peek 快路径（理由同上）。
            (!targetTurnLive && hasResidentSnapshotForEmptySurface(targetState, targetSessionPath)),
          placeholderItems,
          surfacePolicy: preserveTargetSurface ? "preserve-current" : "replace-surface",
          preserveCachedHistory,
          sessionPath: targetSessionPath,
          sessionRevision: targetSessionRevision,
          sessionDigest: targetSessionDigest,
          sessionGeneration: targetSessionGeneration,
        });
        // Release the click queue as soon as activation has yielded its target.
        // Hydration continues independently; the App-level surface transaction
        // retains the source until this target commits data and paint.
        void hydration.then(async () => {
          if (!isNavigationIntentCurrent(navigationSeq)) return;
          const hydratedTargetState = statesRef.current.get(tabId);
          if (hydratedTargetState?.hydrateError) {
            noteActivationSettled(switchRequestId, "failed", hydratedTargetState.hydrateError);
            await restoreNavigationSource(navigationSeq, tabId, t("history.failedOpenSession"));
            return;
          }
          // tl2126 (Q2): a pass opened while this tab was detached never built
          // (or last froze) its pending card here — switchTab's fast path
          // (refreshAncillary:false) skips every reconcile the tl1657 batch
          // rides, so the switch-back polls the live meter once after the
          // surface settles: a card missing → synthesized with the full
          // readout; a card present but frozen → refreshed in place. Later
          // Progress/Done events attach normally (tl1657 semantics).
          void reconcileCompactionStateForTab(tabId).then((reconcile) => {
            if (reconcile && isNavigationIntentCurrent(navigationSeq)) dispatchTo(tabId, { type: "event", e: reconcile });
          });
          noteActivationSettled(switchRequestId, "ready");
        }).catch((err) => {
          noteActivationSettled(switchRequestId, "failed", errorMessage(err));
          if (isNavigationIntentCurrent(navigationSeq)) {
            dispatchTo(tabId, { type: "hydrate_error", reason: "switch-tab", error: t("history.failedOpenSession") });
            void restoreNavigationSource(navigationSeq, tabId, t("history.failedOpenSession"));
          }
        });
        return tabs;
      })
      .catch((err) => {
        noteActivationSettled(switchRequestId, "failed", errorMessage(err));
        if (isNavigationIntentCurrent(navigationSeq)) {
          dispatchTo(tabId, { type: "hydrate_error", reason: "switch-tab", error: t("history.failedOpenSession") });
          void restoreNavigationSource(navigationSeq, tabId, t("history.failedOpenSession"));
        }
        return undefined;
      });
    return backendSwitch;
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchTo, isNavigationIntentCurrent, loadSessionDataForTab, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, reconcileCompactionStateForTab, reconcileTabRuntime, requireRegisteredNavigationIntent, restoreNavigationSource, snapshotNavigationSourceTab, trackBackendActivation]);

  const switchRemoteTab = useRemoteTabSwitch({
    activeTabIdRef, setActiveTabId, beginNavigation: beginActiveNavigation,
    requireRegisteredNavigation: requireRegisteredNavigationIntent,
    navigationCanComplete: navigationCompletionCurrent,
    navigationIsCurrent: isNavigationIntentCurrent,
    confirmBackendActiveTab,
    reassertVisibleTab: reassertVisibleTabAfterStaleNavigation,
  });

  const openProjectTab = useCallback(async (workspaceRoot: string, topicId: string, navigationIntentSeq?: number): Promise<TabMeta> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    snapshotNavigationSourceTab(navigationSeq);
    const snapshotAt = promptEventClock();
    const meta = await app.OpenProjectTab(workspaceRoot, topicId);
    if (!navigationCompletionCurrent(navigationSeq, "tab.open-project", meta.id)) {
      await reassertVisibleTabAfterStaleNavigation("tab.open-project", meta.id);
      return meta;
    }
    const prevState = statesRef.current.get(meta.id);
    const isNewTab = !prevState;
    const { sameSession, preserveCachedHistory, residentSnapshot } = openTopicCache(meta, prevState, foregroundRunningFromRuntimeMeta(meta));
    setActiveTabId(meta.id);
    activeTabIdRef.current = meta.id;
    confirmBackendActiveTab(meta.id);
    dispatchTo(meta.id, { type: "optimistic_meta", meta: metaFromTab(meta, statesRef.current.get(meta.id)?.meta) });
    dispatchRuntimeStatusForTab(meta.id, meta, snapshotAt);
    const load = loadSessionDataForTab(meta.id, !sameSession, "open-topic", {
      placeholderItems: sameSessionPlaceholderItems(meta, prevState), surfacePolicy: sameSession ? "preserve-current" : "replace-surface", preserveCachedHistory, skipHistory: residentSnapshot,
      sessionPath: meta.sessionPath, sessionRevision: meta.sessionRevision, sessionDigest: meta.sessionDigest, sessionGeneration: meta.sessionGeneration,
    });
    monitorNavigationHydration(navigationSeq, meta.id, load, isNewTab ? () => reconcileTabRuntime(meta.id, RUNTIME_STATUS_ONLY) : undefined);
    return meta;
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, loadSessionDataForTab, monitorNavigationHydration, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime, requireRegisteredNavigationIntent, snapshotNavigationSourceTab]);

  const openGlobalTab = useCallback(async (topicId: string, navigationIntentSeq?: number): Promise<TabMeta> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    snapshotNavigationSourceTab(navigationSeq);
    const snapshotAt = promptEventClock();
    const meta = await app.OpenGlobalTab(topicId);
    if (!navigationCompletionCurrent(navigationSeq, "tab.open-global", meta.id)) {
      await reassertVisibleTabAfterStaleNavigation("tab.open-global", meta.id);
      return meta;
    }
    const prevState = statesRef.current.get(meta.id);
    const isNewTab = !prevState;
    const { sameSession, preserveCachedHistory, residentSnapshot } = openTopicCache(meta, prevState, foregroundRunningFromRuntimeMeta(meta));
    setActiveTabId(meta.id);
    activeTabIdRef.current = meta.id;
    confirmBackendActiveTab(meta.id);
    dispatchTo(meta.id, { type: "optimistic_meta", meta: metaFromTab(meta, statesRef.current.get(meta.id)?.meta) });
    dispatchRuntimeStatusForTab(meta.id, meta, snapshotAt);
    const load = loadSessionDataForTab(meta.id, !sameSession, "open-topic", {
      placeholderItems: sameSessionPlaceholderItems(meta, prevState), surfacePolicy: sameSession ? "preserve-current" : "replace-surface", preserveCachedHistory, skipHistory: residentSnapshot,
      sessionPath: meta.sessionPath, sessionRevision: meta.sessionRevision, sessionDigest: meta.sessionDigest, sessionGeneration: meta.sessionGeneration,
    });
    monitorNavigationHydration(navigationSeq, meta.id, load, isNewTab ? () => reconcileTabRuntime(meta.id, RUNTIME_STATUS_ONLY) : undefined);
    return meta;
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, loadSessionDataForTab, monitorNavigationHydration, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime, requireRegisteredNavigationIntent, snapshotNavigationSourceTab]);

  const openTopicSession = useCallback(async (scope: string, workspaceRoot: string, topicId: string, sessionPath: string, navigationIntentSeq?: number): Promise<TabMeta> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    snapshotNavigationSourceTab(navigationSeq);
    const snapshotAt = promptEventClock();
    const meta = await app.OpenTopicSession(scope, workspaceRoot, topicId, sessionPath);
    if (!navigationCompletionCurrent(navigationSeq, "tab.open-session", meta.id)) {
      await reassertVisibleTabAfterStaleNavigation("tab.open-session", meta.id);
      return meta;
    }
    const prevState = statesRef.current.get(meta.id);
    const isNewTab = !prevState;
    const { sameSession, preserveCachedHistory, residentSnapshot } = openTopicCache(meta, prevState, foregroundRunningFromRuntimeMeta(meta));
    setActiveTabId(meta.id);
    activeTabIdRef.current = meta.id;
    confirmBackendActiveTab(meta.id);
    dispatchTo(meta.id, { type: "optimistic_meta", meta: metaFromTab(meta, statesRef.current.get(meta.id)?.meta) });
    dispatchRuntimeStatusForTab(meta.id, meta, snapshotAt);
    const load = loadSessionDataForTab(meta.id, !sameSession, "open-topic", {
      placeholderItems: sameSessionPlaceholderItems(meta, prevState), surfacePolicy: sameSession ? "preserve-current" : "replace-surface", preserveCachedHistory, skipHistory: residentSnapshot,
      sessionPath: meta.sessionPath, sessionRevision: meta.sessionRevision, sessionDigest: meta.sessionDigest, sessionGeneration: meta.sessionGeneration,
    });
    monitorNavigationHydration(navigationSeq, meta.id, load, isNewTab ? () => reconcileTabRuntime(meta.id, RUNTIME_STATUS_ONLY) : undefined);
    return meta;
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, loadSessionDataForTab, monitorNavigationHydration, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime, requireRegisteredNavigationIntent, snapshotNavigationSourceTab]);

  const activateTopic = useCallback(async (scope: string, workspaceRoot: string, topicId: string, sessionPath = "", navigationIntentSeq?: number): Promise<TabMeta> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    snapshotNavigationSourceTab(navigationSeq);
    const snapshotAt = promptEventClock();
    // Ticketed two-phase activation: the backend switches the visible surface
    // before returning the ticket; the controller build and tab prune finish
    // in the background and report through "topic:activation". Register the
    // pending ticket before the call so synchronously-emitted events match.
    topicActivationSeqRef.current += 1;
    const pending: PendingTopicActivation = { requestId: `fe-act-${Date.now()}-${topicActivationSeqRef.current}`, navigationSeq };
    pendingTopicActivationRef.current = pending;
    noteActivationRequested(pending.requestId);
    const ticket = await app.StartTopicActivation({
      scope,
      workspaceRoot,
      topicId,
      sessionPath,
      requestId: pending.requestId,
    });
    const meta = ticket.meta;
    pending.tabId = ticket.tabId;
    if (pendingTopicActivationRef.current === pending && ticket.requestId) {
      if (ticket.requestId !== pending.requestId) aliasActivationRequest(pending.requestId, ticket.requestId);
      pending.requestId = ticket.requestId;
    }
    if (!navigationCompletionCurrent(navigationSeq, "topic.activate", meta.id)) {
      // A newer navigation started while the backend processed this
      // activation. Applying the stale result would flip the visible tab
      // away from the user's last click and — worse — the single-surface
      // prune below deletes every other tab's cached state, blanking the
      // surface the user is actually looking at. Last click wins: hand the
      // meta back for bookkeeping and leave the visible state to the newer
      // navigation. The backend supersedes this ticket (its terminal event
      // is ignored above: the pending slot belongs to the newer request).
      await reassertVisibleTabAfterStaleNavigation("topic.activate", meta.id);
      return meta;
    }
    const previousSurface = activeTabIdRef.current ? statesRef.current.get(activeTabIdRef.current) : undefined;
    const sameSession = sameSessionHydrateIdentity(meta, previousSurface?.meta);
    const prevItems = sameSessionPlaceholderItems(meta, previousSurface);
    const carry = sameSession ? undefined : returningTools(meta, statesRef.current.get(meta.id));
    pending.placeholderItems = prevItems;
    setActiveTabId(meta.id);
    activeTabIdRef.current = meta.id;
    confirmBackendActiveTab(meta.id);
    tabLastActiveAt.current.set(meta.id, performance.now());
    noteActivationStarted(pending.requestId, meta.id);
    dispatchTo(meta.id, { type: "optimistic_meta", meta: metaFromTab(meta, statesRef.current.get(meta.id)?.meta) });
    if (!sameSession) dispatchTo(meta.id, { type: "reset", tools: carry });
    // A new-surface reset clears volatile runtime flags. Publish the ticket's
    // authoritative running state afterwards so a reattached live session
    // cannot briefly become idle depending on React's reducer scheduling.
    dispatchRuntimeStatusForTab(meta.id, meta, snapshotAt);
    // Ready hydrates; only same-session items are a safe placeholder.
    dispatchTo(meta.id, { type: "hydrate_start", reason: "open-topic", placeholderItems: prevItems });
    if (pending.terminal && pendingTopicActivationRef.current === pending) {
      // The terminal event beat the ticket resolution; process it now.
      handleTopicActivationEvent(pending.terminal);
    }
    return meta;
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, handleTopicActivationEvent, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, requireRegisteredNavigationIntent, snapshotNavigationSourceTab]);

  // Ensure a blank tab exists for the given scope — reuses an existing one
  // or creates a new tab, then loads its session data.
  const ensureBlankTab = useCallback(async (scope: string, workspaceRoot: string, navigationIntentSeq?: number): Promise<TabMeta> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    snapshotNavigationSourceTab(navigationSeq);
    const snapshotAt = promptEventClock();
    const meta = await app.EnsureBlankTab(scope, workspaceRoot);
    if (!navigationCompletionCurrent(navigationSeq, "tab.ensure-blank", meta.id)) {
      await reassertVisibleTabAfterStaleNavigation("tab.ensure-blank", meta.id);
      return meta;
    }
    // EnsureBlankTab may return a tab id already present in local state.
    // Invalidate its old hydration and force a fresh history read, otherwise a
    // late request can restore orphaned tool cards from the prior session.
    bumpCheckpointRefreshSeq(meta.id);
    const isNewTab = !statesRef.current.has(meta.id);
    setActiveTabId(meta.id);
    activeTabIdRef.current = meta.id;
    confirmBackendActiveTab(meta.id);
    dispatchTo(meta.id, { type: "optimistic_meta", meta: metaFromTab(meta, statesRef.current.get(meta.id)?.meta) });
    dispatchRuntimeStatusForTab(meta.id, meta, snapshotAt);
    const load = loadSessionDataForTab(meta.id, true, "new-session", { surfacePolicy: "replace-surface", sessionPath: meta.sessionPath, sessionGeneration: meta.sessionGeneration });
    monitorNavigationHydration(navigationSeq, meta.id, load, isNewTab ? () => reconcileTabRuntime(meta.id, RUNTIME_STATUS_ONLY) : undefined);
    return meta;
  }, [beginActiveNavigation, bumpCheckpointRefreshSeq, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, loadSessionDataForTab, monitorNavigationHydration, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime, requireRegisteredNavigationIntent, snapshotNavigationSourceTab]);

  const ensureBlankSurface = useCallback(async (scope: string, workspaceRoot: string, navigationIntentSeq?: number): Promise<TabMeta> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    snapshotNavigationSourceTab(navigationSeq);
    const snapshotAt = promptEventClock();
    const meta = await app.EnsureBlankSurface(scope, workspaceRoot);
    if (!navigationCompletionCurrent(navigationSeq, "surface.ensure-blank", meta.id)) {
      await reassertVisibleTabAfterStaleNavigation("surface.ensure-blank", meta.id);
      return meta;
    }
    setActiveTabId(meta.id);
    activeTabIdRef.current = meta.id;
    confirmBackendActiveTab(meta.id);
    dispatchTo(meta.id, { type: "optimistic_meta", meta: metaFromTab(meta, statesRef.current.get(meta.id)?.meta) });
    dispatchRuntimeStatusForTab(meta.id, meta, snapshotAt);
    const load = loadSessionDataForTab(meta.id, true, "new-session", { surfacePolicy: "replace-surface", sessionPath: meta.sessionPath, sessionGeneration: meta.sessionGeneration });
    monitorNavigationHydration(navigationSeq, meta.id, load, () => reconcileTabRuntime(meta.id, RUNTIME_STATUS_ONLY));
    return meta;
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, loadSessionDataForTab, monitorNavigationHydration, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime, requireRegisteredNavigationIntent, snapshotNavigationSourceTab]);

  const createIsolatedWorktree = useCallback(async (workspaceRoot: string, navigationIntentSeq?: number): Promise<DeliveryWorktreeOpenResult> => {
    const navigationSeq = navigationIntentSeq ?? beginActiveNavigation();
    await requireRegisteredNavigationIntent(navigationSeq);
    snapshotNavigationSourceTab(navigationSeq);
    const snapshotAt = promptEventClock();
    const result = await app.CreateIsolatedWorktree(workspaceRoot);
    const meta = result.tab;
    if (!navigationCompletionCurrent(navigationSeq, "tab.isolated-worktree", meta.id)) {
      await reassertVisibleTabAfterStaleNavigation("tab.isolated-worktree", meta.id);
      return result;
    }
    const prevState = statesRef.current.get(meta.id);
    const isNewTab = !prevState;
    const sameSession = sameSessionHydrateIdentity(meta, prevState?.meta);
    setActiveTabId(meta.id);
    activeTabIdRef.current = meta.id;
    confirmBackendActiveTab(meta.id);
    dispatchTo(meta.id, { type: "optimistic_meta", meta: metaFromTab(meta, statesRef.current.get(meta.id)?.meta) });
    dispatchRuntimeStatusForTab(meta.id, meta, snapshotAt);
    const load = loadSessionDataForTab(meta.id, !sameSession, "open-topic", {
      placeholderItems: sameSessionPlaceholderItems(meta, prevState), surfacePolicy: sameSession ? "preserve-current" : "replace-surface",
      sessionPath: meta.sessionPath, sessionRevision: meta.sessionRevision, sessionDigest: meta.sessionDigest, sessionGeneration: meta.sessionGeneration,
    });
    monitorNavigationHydration(navigationSeq, meta.id, load, isNewTab ? () => reconcileTabRuntime(meta.id, RUNTIME_STATUS_ONLY) : undefined);
    return result;
  }, [beginActiveNavigation, confirmBackendActiveTab, dispatchRuntimeStatusForTab, dispatchTo, loadSessionDataForTab, monitorNavigationHydration, navigationCompletionCurrent, reassertVisibleTabAfterStaleNavigation, reconcileTabRuntime, requireRegisteredNavigationIntent, snapshotNavigationSourceTab]);

  // tl2557: the secondary split pane id may arrive as a live getter when the
  // caller's split state lives in a hook declared after this controller (App
  // needs this controller's activeTabId to feed useSplitView). A plain value
  // keeps the original rebind-per-change behavior; a getter is resolved at
  // eviction time so the veto always sees the current pane.
  const resolveSecondaryTabId = useCallback(
    () => (typeof secondaryTabId === "function" ? secondaryTabId() : secondaryTabId ?? null),
    [secondaryTabId],
  );
  const commitSingleSurfaceNavigation = useCallback((tabId: string) => {
    const target = statesRef.current.get(tabId);
    if (!tabId || activeTabIdRef.current !== tabId || backendActiveTabIdRef.current !== tabId ||
        !target?.bootHydrated || target.hydrating || target.hydrateError || target.backendActivationPending) return false;
    tabLastActiveAt.current.set(tabId, performance.now());
    const limit = effectiveMaxResidentSessions();
    if (limit <= 0 || statesRef.current.size <= limit) return true;
    const protectedTabs = protectedRuntimeTabs();
    for (const entry of selectTabStateLruEvictions(
      Array.from(statesRef.current.keys()).filter((id) => id !== tabId),
      (id) => tabLastActiveAt.current.get(id),
      limit,
      (id) => id === resolveSecondaryTabId() || protectedTabs.has(id) || getTranscriptStore().shouldRetainOnSwitch(id) ||
        listedSessionIdentityByTabRef.current.get(id)?.readOnly ||
        sessionLoadInFlight.current.has(id) || historyOlderInFlightByTab.current.has(id) ||
        composerProfileQueueByTabRef.current.has(id) || !canReleaseTabState(statesRef.current.get(id)),
    )) {
      noteEviction({
        tabId: entry.id,
        sessionPath: statesRef.current.get(entry.id)?.meta?.sessionPath ?? "",
        reason: "tab-state-lru", records: 0, bodyBytes: 0,
        residentSessions: statesRef.current.size,
      });
      bumpSessionLoadSeq(entry.id);
      tabLastActiveAt.current.delete(entry.id);
      invalidateProviderStateForTab(entry.id);
      disposeComposerProfileState(entry.id);
      statesRef.current.delete(entry.id);
      releaseTranscriptState(entry.id);
      notifyLiveListeners(entry.id);
    }
    return true;
  }, [bumpSessionLoadSeq, disposeComposerProfileState, invalidateProviderStateForTab, notifyLiveListeners, releaseTranscriptState, resolveSecondaryTabId]);
  useEffect(() => {
    if (activeTabId) commitSingleSurfaceNavigation(activeTabId);
  }, [activeTabId, activeState.bootHydrated, activeState.hydrating, activeState.hydrateError, activeState.backendActivationPending, commitSingleSurfaceNavigation]);

  const closeTab = useCallback(async (
    tabId: string,
    policy: "keep_running" | "stop_and_close" = "keep_running",
  ): Promise<boolean> => {
    const navigationSeq = tabId === activeTabIdRef.current ? beginActiveNavigation() : undefined;
    try {
      if (navigationSeq !== undefined) await requireRegisteredNavigationIntent(navigationSeq);
      await app.CloseTabWithPolicy(tabId, policy);
      invalidateProviderStateForTab(tabId);
      disposeComposerProfileState(tabId);
      statesRef.current.delete(tabId);
      // 645b: 关闭是终态，force 全量释放（见 releaseTranscriptState 注释）。
      releaseTranscriptState(tabId, { force: true });
      notifyLiveListeners(tabId);
      bump();
      if (tabId === activeTabId) await syncActiveTabFromBackend(false);
      return true;
    } catch {
      return false;
    }
  }, [activeTabId, beginActiveNavigation, bump, disposeComposerProfileState, invalidateProviderStateForTab, notifyLiveListeners, releaseTranscriptState, requireRegisteredNavigationIntent, syncActiveTabFromBackend]);

  const reorderTabs = useCallback(async (tabIds: string[]) => {
    try {
      await app.ReorderTabs(tabIds);
    } catch { /* ignore */ }
  }, []);

  // 任务1015 会话运行态 SSOT：唯一的五态 TurnRuntimeState 在这里派生——
  // 输入全部是后端事实（runtimeState 投影 + 本地事件流镜像 + 投递层降级回执），
  // 四信号（停止按钮/可复制/send steer 形态/排队提示）经 turnRuntimeSignals
  // 从它派生。state.running 由 signals.turnActive 替代本地 reducer 的原始值。
  const turnRuntime = useMemo(() => deriveTurnRuntime({
    known: runtimeState.known,
    freshnessSynced: !runtimeState.unknown,
    backendRunning: runtimeState.running,
    localRunning: Boolean(activeState.running),
    cancelRequested: Boolean(activeState.cancelRequested),
    stopLevel: activeState.stopLevel,
    queuedFollowup: Boolean(activeState.queuedFollowup),
  }), [runtimeState.known, runtimeState.unknown, runtimeState.running, activeState.running, activeState.cancelRequested, activeState.stopLevel, activeState.queuedFollowup]);
  // 981 同款引用纪律：signals 一并 memo，避免每渲染新引用打穿下游 projectedState memo。
  const runtimeSignals = useMemo(() => turnRuntimeSignals(turnRuntime), [turnRuntime]);

  // 迁移留痕（验收4）：from→to + 触发事实进环形缓冲 + desktop.log，事后可核对。
  const lastTurnRuntimeRef = useRef<TurnRuntimeDerivation | null>(null);
  useEffect(() => {
    const previous = lastTurnRuntimeRef.current;
    lastTurnRuntimeRef.current = turnRuntime;
    if (!previous || previous.state === turnRuntime.state) return;
    recordTurnRuntimeTransition({ at: Date.now(), from: previous.state, to: turnRuntime.state, reason: turnRuntime.reason });
    reportFrontendLog("turn-runtime", "turn runtime state transition",
      `from=${previous.state} to=${turnRuntime.state} reason=${turnRuntime.reason}`, "info");
  }, [turnRuntime]);

  const projectedState = useMemo(() => {
    const turnActive = runtimeSignals.turnActive;
    return turnActive === activeState.running ? activeState : { ...activeState, running: turnActive };
  }, [activeState, runtimeSignals]);

  // tl1541「已确认 / 知道了」：放弃该 tab 全部 pending prompt。后端走
  // cancelOwnedPrompt 漏斗（PromptClosed）+ 活回合前台取消配对，侧栏 pill、
  // tab 条琥珀标记与决策卡同源消除。失败时拉一次权威态（reconcile）再抛，
  // 由调用方决定 toast 文案。
  const acknowledgePendingPromptsForTab = useCallback(async (tabId: string): Promise<void> => {
    if (typeof app.AcknowledgePendingPromptsForTab !== "function") return;
    try {
      await app.AcknowledgePendingPromptsForTab(tabId);
    } catch (error) {
      void reconcileRuntimeAfterRejectedMutation(tabId);
      throw error;
    }
  }, [reconcileRuntimeAfterRejectedMutation]);
  const acknowledgePendingPrompts = useCallback((): Promise<void> => {
    const tabId = activeTabId;
    if (!tabId) return Promise.reject(new Error("source tab is unavailable"));
    return acknowledgePendingPromptsForTab(tabId);
  }, [activeTabId, acknowledgePendingPromptsForTab]);
  return {
    state: projectedState,
    // 任务1015：五态 TurnRuntimeState 与四信号谓词——消费端（Composer 等）
    // 从这里取，不得再用其它源推断。
    turnRuntimeState: turnRuntime.state,
    turnRuntimeSignals: runtimeSignals,
    // Read another tab's transcript without switching to it: the split view mounts
    // two transcripts at once, so the secondary pane cannot go through the active
    // tab's state (task 70).
    itemsForTab: (tabId: string) => statesRef.current.get(tabId)?.items,
    liveStore,
    activeTabId,
    send, sendToTab, resendFailedToTab, recoverDeliveryToTab, runShell, runShellForTab, steer, steerForTab, queueGuidanceBubble, notice,
    cancel, cancelForTab, approve, approveForTab, isPromptCurrentForTab, resolvePlanDecision, resolvePlanDecisionForTab,
    resolveRecovery, resolveRecoveryForTab, answerQuestion, answerQuestionForTab,
    acknowledgePendingPrompts, acknowledgePendingPromptsForTab,
    notifyAskInteraction, notifyAskInteractionForTab, notifyAskActivity, notifyAskActivityForTab,
    notifyAskTakeover, notifyAskTakeoverForTab,
    answerMCPInteraction, answerMCPInteractionForTab, setControllerMode, setControllerModeForTab,
    dismissExtensionForm, drainExtensionNotifications,
    setCollaborationMode, setCollaborationModeForTab, setToolApprovalMode, setToolApprovalModeForTab, setApprovalTier, setApprovalTierForTab, setQualityFloor, setComposerProfileForTab, setGoal, setGoalForTab, clearGoal, clearGoalForTab, resumeGoal, resumeGoalForTab, pauseGoal, pauseGoalForTab,
    newSession, clearSession, listSessions, listTrashedSessions, retrySessionHistory, resumeSession, openChannelSession, previewSession, deleteSession, restoreSession, purgeTrashedSession, renameSession,
    loadOlderHistory,
    requestHistoryFullContent,
    refreshMeta, pickWorkspace, switchWorkspace, compact, rewind, rewindForTab, rewindForTabDetailed, undoRewindForTab, setModel, setModelForTab, setEffort, setEffortForTab, cancelJob, refreshJobs,
    fetchMemory, remember, forget, saveDoc,
    switchTab, switchRemoteTab, openProjectTab, openGlobalTab, openTopicSession, ensureBlankTab, activateTopic, ensureBlankSurface, createIsolatedWorktree, commitSingleSurfaceNavigation, closeTab, reorderTabs,
    // Invalidate in-flight navigation completions (activateTopic's stale
    // guard) from outside the hook. The App-level navigation queue must call
    // this at ENQUEUE time: a queued click does not run — and so does not
    // advance this epoch — until the running request finishes, which would
    // let the running stale activation pass the guard and prune the state of
    // the surface the user just clicked.
    noteNavigationIntent: beginActiveNavigation,
    registeredNavigationIntent,
    isNavigationIntentCurrent,
    reassertVisibleTabAfterStaleNavigation,
    syncActiveTab: syncActiveTabFromBackend,
    reloadTranscriptsForConsolidatedSession,
    refreshContextForTab,
  };
}
