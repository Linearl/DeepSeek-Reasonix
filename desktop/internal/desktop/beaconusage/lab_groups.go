package beaconusage

import (
	"strings"

	"reasonix/internal/config"
)

func normEventsRotation(raw string) string {
	norm, _ := config.NormalizeEventsAutoRotation(raw)
	if norm == "" {
		return "manual"
	}
	return norm
}

func normSessionStorage(raw string) string {
	norm, _ := config.NormalizeSessionStorageMode(raw)
	if norm == "" {
		return "v3_only"
	}
	return norm
}

func countTrue(flags ...bool) int {
	n := 0
	for _, f := range flags {
		if f {
			n++
		}
	}
	return n
}

// CountLabNonDefaultByGroup compares every active lab switch in cfg against
// config.Default(), grouped by the 7 active lab groups in lab-layout.yaml.
// Only groups with count > 0 appear in the returned map.
//
// Authoritative config source (tl2064 precedent): never reads UI state and
// never records any switch value, path, or content — only (groupID -> count).
// ExperimentalBeaconUsageSignals itself is intentionally excluded so enabling
// usage telemetry does not fabricate a synthetic non-default lab group.
func CountLabNonDefaultByGroup(cfg *config.Config) map[string]int {
	if cfg == nil {
		return nil
	}
	def := config.Default()
	counts := map[string]int{
		"automation": countTrue(
			cfg.Agent.ExperimentalFullAccess != def.Agent.ExperimentalFullAccess,
			cfg.Desktop.ExperimentalParallelFullAccess != def.Desktop.ExperimentalParallelFullAccess,
			cfg.Agent.ExperimentalCascadeApproval != def.Agent.ExperimentalCascadeApproval,
			cfg.Desktop.ExperimentalSessionCollabAutoFold != def.Desktop.ExperimentalSessionCollabAutoFold,
			cfg.Agent.ExperimentalDecisionPatterns != def.Agent.ExperimentalDecisionPatterns,
			cfg.Desktop.ExperimentalHeartbeatBackground != def.Desktop.ExperimentalHeartbeatBackground,
			// tl2462：stalled_intent_nudge / standard_continuation 常开收口，
			// 非默认探测项摘除（键已退役，恒开不再参与 lab 分组计数）。
			cfg.Agent.InterruptedAutoResume != def.Agent.InterruptedAutoResume,
			cfg.Agent.ExperimentalPreapproveManagedPaths != def.Agent.ExperimentalPreapproveManagedPaths,
			cfg.Desktop.ExperimentalAutopilotAskTimeout != def.Desktop.ExperimentalAutopilotAskTimeout,
			cfg.Desktop.ExperimentalAutopilotAskAutoContinue != def.Desktop.ExperimentalAutopilotAskAutoContinue,
			cfg.Desktop.ExperimentalAskRoundLimit != def.Desktop.ExperimentalAskRoundLimit,
		),
		"efficiency": countTrue(
			cfg.CompactionParallelEnabled() != def.CompactionParallelEnabled(),
			cfg.ContextBudgetEnabled() != def.ContextBudgetEnabled(),
			cfg.ResearchBudgetEnabled() != def.ResearchBudgetEnabled(),
			cfg.Agent.ExperimentalProactiveCompact != def.Agent.ExperimentalProactiveCompact,
			cfg.Agent.ExperimentalRangesCompact != def.Agent.ExperimentalRangesCompact,
			cfg.Agent.ExperimentalModelRangesCompact != def.Agent.ExperimentalModelRangesCompact,
			cfg.Agent.ExperimentalZeroSummaryCompact != def.Agent.ExperimentalZeroSummaryCompact,
			cfg.Agent.ExperimentalRecallTool != def.Agent.ExperimentalRecallTool,
			cfg.Agent.ExperimentalColdCacheCompact != def.Agent.ExperimentalColdCacheCompact,
			cfg.Agent.ExperimentalCurateContext != def.Agent.ExperimentalCurateContext,
			cfg.Agent.ExperimentalReviewHint != def.Agent.ExperimentalReviewHint,
			cfg.Desktop.ExperimentalCacheTuning != def.Desktop.ExperimentalCacheTuning,
			cfg.Agent.ExperimentalActiveTabResident != def.Agent.ExperimentalActiveTabResident,
			cfg.Sandbox.OptimisticWrite != def.Sandbox.OptimisticWrite,
			cfg.Sandbox.ExperimentalBashHeavyGuard != def.Sandbox.ExperimentalBashHeavyGuard,
			cfg.ReasoningOnlyContinuationEnabled() != def.ReasoningOnlyContinuationEnabled(),
			cfg.Agent.ExperimentalAutonomousIdleTerminate != def.Agent.ExperimentalAutonomousIdleTerminate,
			cfg.Agent.ExperimentalLoopStreakNote != def.Agent.ExperimentalLoopStreakNote,
			cfg.Agent.ExperimentalEventWaitRecheck != def.Agent.ExperimentalEventWaitRecheck,
			config.NormalizeCollabInboxMerge(cfg.Agent.CollabInboxMerge) != config.NormalizeCollabInboxMerge(def.Agent.CollabInboxMerge),
			cfg.Agent.CollabGuidanceMerge != def.Agent.CollabGuidanceMerge,
			cfg.Agent.ExperimentalMemoryIndexSlim != def.Agent.ExperimentalMemoryIndexSlim,
			cfg.Agent.ExperimentalDecisionPatternsLayered != def.Agent.ExperimentalDecisionPatternsLayered,
			cfg.Agent.ExperimentalPinnedIndex != def.Agent.ExperimentalPinnedIndex,
			cfg.Agent.GoalBudgetConfirm != def.Agent.GoalBudgetConfirm,
			cfg.Agent.GoalTokenBudget != def.Agent.GoalTokenBudget && cfg.Agent.GoalTokenBudget > 0,
			cfg.Agent.ExperimentalHighSpeedModel != def.Agent.ExperimentalHighSpeedModel,
			cfg.Agent.ExperimentalFallbackModel != def.Agent.ExperimentalFallbackModel,
			cfg.Desktop.ExperimentalQuickCommands != def.Desktop.ExperimentalQuickCommands,
			cfg.Agent.TraceAsState != def.Agent.TraceAsState,
			cfg.Desktop.ExperimentalMimoTts != def.Desktop.ExperimentalMimoTts,
			cfg.Desktop.ExperimentalImageGen != def.Desktop.ExperimentalImageGen,
			cfg.Desktop.ExperimentalOutputStyleUI != def.Desktop.ExperimentalOutputStyleUI,
			strings.TrimSpace(cfg.Agent.OutputStyle) != strings.TrimSpace(def.Agent.OutputStyle),
		),
		"ui": countTrue(
			cfg.Desktop.ExperimentalTabCompress != def.Desktop.ExperimentalTabCompress,
			cfg.TabPermissionIndicatorResolved() != def.TabPermissionIndicatorResolved(),
			cfg.Desktop.ExperimentalTodoSidebar != def.Desktop.ExperimentalTodoSidebar,
			cfg.Desktop.ExperimentalSplitView != def.Desktop.ExperimentalSplitView,
			cfg.Desktop.ExperimentalSidebarHoverLeft != def.Desktop.ExperimentalSidebarHoverLeft,
			cfg.Desktop.ExperimentalSidebarHoverRight != def.Desktop.ExperimentalSidebarHoverRight,
			cfg.Desktop.ExperimentalApprovalSelect != def.Desktop.ExperimentalApprovalSelect,
			// tl2594：tableWrap 计数行随「表格按栏宽换行」开关退役（键消亡，恒开不计非默认）。
			cfg.Desktop.ExperimentalSendTargetSelect != def.Desktop.ExperimentalSendTargetSelect,
			cfg.Desktop.ExperimentalSmoothScrollFollow != def.Desktop.ExperimentalSmoothScrollFollow,
			cfg.Agent.ExperimentalDraftRewrite != def.Agent.ExperimentalDraftRewrite,
			// tl2596：改写风格旋钮非默认计入（outputStyle 风格键同款口径——
			// 只计「非默认」布尔，不记任何值）。
			strings.TrimSpace(cfg.Agent.ExperimentalDraftRewriteStyle) != strings.TrimSpace(def.Agent.ExperimentalDraftRewriteStyle),
			// tl2595：editResend 计数行随实验退役（键消亡，恒拒绝不计）。
			cfg.Desktop.ExperimentalComposerToolsFold != def.Desktop.ExperimentalComposerToolsFold,
			cfg.DesktopCompletionSummaryEnabled() != def.DesktopCompletionSummaryEnabled(),
			cfg.Desktop.ExperimentalPromptHistoryPicker != def.Desktop.ExperimentalPromptHistoryPicker,
			cfg.DesktopQuestionSearchEnabled() != def.DesktopQuestionSearchEnabled(),
			cfg.Agent.ExperimentalAutoLoadOlder != def.Agent.ExperimentalAutoLoadOlder,
			cfg.Desktop.ExperimentalFeedback != def.Desktop.ExperimentalFeedback,
			cfg.FeedbackNudgeEnabled() != def.FeedbackNudgeEnabled(),
			cfg.DesktopForkNoticeEnabled() != def.DesktopForkNoticeEnabled(),
			cfg.Desktop.ExperimentalRestartUpdate != def.Desktop.ExperimentalRestartUpdate,
			cfg.Desktop.ExperimentalAutonomousUpdate != def.Desktop.ExperimentalAutonomousUpdate,
		),
		"observability": countTrue(
			cfg.Desktop.ExperimentalSessionMonitor != def.Desktop.ExperimentalSessionMonitor,
			cfg.Agent.ExperimentalPerfMonitor != def.Agent.ExperimentalPerfMonitor,
			cfg.Agent.ExperimentalHeapHighProfile != def.Agent.ExperimentalHeapHighProfile,
			normEventsRotation(cfg.EventsAutoRotation) != normEventsRotation(def.EventsAutoRotation),
			cfg.ExperimentalEventsSlimOversize != def.ExperimentalEventsSlimOversize,
			// tl2279：ExperimentalEventsAgingScan/Archive 两计数行随开关转正删
			// 键移除（键消亡后不再参与非默认组计数；deprecated 键不回读）。
			cfg.Desktop.ExperimentalTrajectoryView != def.Desktop.ExperimentalTrajectoryView,
			cfg.Agent.ExperimentalPrepairAutosplice != def.Agent.ExperimentalPrepairAutosplice,
			cfg.Desktop.DesktopAlertLogRetentionDays != def.Desktop.DesktopAlertLogRetentionDays,
			cfg.Desktop.DesktopAlertLogMaxTotalMB != def.Desktop.DesktopAlertLogMaxTotalMB,
			strings.TrimSpace(cfg.Desktop.TasklistDBPath) != "",
		),
		"dev-debug": countTrue(
			cfg.Desktop.ExperimentalCDPDebugPort != def.Desktop.ExperimentalCDPDebugPort,
			cfg.Desktop.CDPDebugPort != def.Desktop.CDPDebugPort,
		),
		"storage": countTrue(
			normSessionStorage(cfg.SessionStorage) != normSessionStorage(def.SessionStorage),
			cfg.Desktop.ExperimentalHomePointer != def.Desktop.ExperimentalHomePointer,
			cfg.Desktop.ExperimentalJsonlZstd != def.Desktop.ExperimentalJsonlZstd,
			cfg.Agent.ExperimentalCheckpointDrift != def.Agent.ExperimentalCheckpointDrift,
		),
		"infra": countTrue(
			cfg.Agent.ExperimentalOrphanHandling != def.Agent.ExperimentalOrphanHandling,
			cfg.Agent.DetachedIdleReleaseMinutes != def.Agent.DetachedIdleReleaseMinutes,
			cfg.Agent.GCPercent != def.Agent.GCPercent,
			// tl2493：localServer 计数行随入口常显退役（键消亡）。
			cfg.Desktop.ExperimentalACPListen != def.Desktop.ExperimentalACPListen,
			cfg.Desktop.ACPListenPort != def.Desktop.ACPListenPort,
			cfg.Agent.ExperimentalSessionCwdFollow != def.Agent.ExperimentalSessionCwdFollow,
			cfg.ToolOptimizationsEnabled() != def.ToolOptimizationsEnabled(),
			cfg.MultiEditInjectionEnabled() != def.MultiEditInjectionEnabled(),
			cfg.EditEvidenceRelaxedEnabled() != def.EditEvidenceRelaxedEnabled(),
			cfg.MultiEditErrorDetailEnabled() != def.MultiEditErrorDetailEnabled(),
			cfg.MultiEditEvidenceNarrowEnabled() != def.MultiEditEvidenceNarrowEnabled(),
			cfg.MultiEditSkipFailedEnabled() != def.MultiEditSkipFailedEnabled(),
		),
	}

	out := make(map[string]int, len(counts))
	for group, n := range counts {
		if n > 0 {
			out[group] = n
		}
	}
	return out
}
