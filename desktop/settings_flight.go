package main

// tl2502: Settings() 并发单飞 + task-739 计时日志（settings_app.go 的
// settings 视图构建体随迁此处，壳-域分离惯例同 tl2087）。

import (
	"log/slog"
	"math"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/effort"
	"reasonix/desktop/internal/desktop/gctune"
	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/internal/config"
	"reasonix/internal/provider"
)

// settingsBuildFlight is one in-flight Settings() build (tl2502). Two mount
// effects (task-277 chime, task-849 ask snapshot) fired one full build each
// on every cold start — 3.0-5.7s completion pairs across three field boots —
// doubling disk loads in the boot window. Concurrent callers join the single
// in-flight build; callers arriving after completion build fresh (no cache,
// no staleness window). The view reads app state (active root, ctrl): the
// observed concurrent callers are same-instant mount effects with equal
// state; any later divergent call leads its own fresh build.
type settingsBuildFlight struct {
	done chan struct{}
	view SettingsView
}

func (f *settingsBuildFlight) wait() SettingsView {
	<-f.done
	return f.view
}

// beginSettingsFlight returns (flight, led). led=false: another build is in
// flight — wait on done, then read view.
func (a *App) beginSettingsFlight() (*settingsBuildFlight, bool) {
	a.settingsFlightMu.Lock()
	defer a.settingsFlightMu.Unlock()
	if a.settingsFlight != nil {
		return a.settingsFlight, false
	}
	f := &settingsBuildFlight{done: make(chan struct{})}
	a.settingsFlight = f
	return f, true
}

// completeSettingsFlight publishes the built view and clears the flight (also
// on panic — the zero view publishes; joiners never hang).
func (a *App) completeSettingsFlight(f *settingsBuildFlight, v SettingsView) {
	a.settingsFlightMu.Lock()
	if a.settingsFlight == f {
		a.settingsFlight = nil
	}
	f.view = v
	a.settingsFlightMu.Unlock()
	close(f.done)
}

// Settings wraps the task-739 timing log around the tl2502 single-flight
// build; joiners log ~0ms (visible proof the join fired).
func (a *App) Settings() SettingsView {
	started := time.Now()
	defer func() {
		slog.Info("desktop: settings view loaded", "ms", time.Since(started).Milliseconds())
	}()
	f, led := a.beginSettingsFlight()
	if !led {
		return f.wait()
	}
	var v SettingsView
	defer func() { a.completeSettingsFlight(f, v) }()
	v = a.settingsViewBuild()
	return v
}

func (a *App) settingsViewBuild() SettingsView {
	// 任务 1090：分段计时——此前这条链只有总耗时，3-5s 的慢例无法区分
	// 「用户配置解码慢」「项目合并慢」还是「provider 视图逐 key 读 .env
	// 慢」。每次读取落四段耗时，desktop.log 直接回答慢在哪一步；快路径
	// （各段 <50ms）静默。
	cfgStarted := time.Now()
	// 任务 1098（阶段 1 补打点）：实验室页「一直加载中」此前查不出原因——这条
	// 链路上只有上面一条总数，分不清「哪一块慢」。下面对各数据块单独计时落
	// 一条 slog（块名恒定，可 grep：desktop: settings step），并把「等锁」与
	// 「纯计算」分开记（lock_wait_ms 表示阻塞等待，ms 表示拿到后本块自身的
	// 执行时长）。计时只是 time.Now/Since + 每块一条日志，开销可忽略，不做
	// 采样开关（打点本身不能成为新的性能负担）。
	settingsBlock := func(name string, lockWait, since time.Duration, detail string) {
		slog.Info("desktop: settings step",
			"block", name,
			"lock_wait_ms", lockWait.Milliseconds(),
			"ms", since.Milliseconds(),
			"detail", detail)
	}
	cfg, cfgPath, err := a.loadDesktopUserConfigForView()
	if err != nil {
		settingsBlock("config_load", 0, time.Since(cfgStarted), "err="+err.Error())
		return a.defaultSettingsView()
	}
	settingsBlock("config_load", 0, time.Since(cfgStarted), "path="+cfgPath)
	settingsview.LogSettingsStage("user-config", cfgStarted)
	root := a.activeWorkspaceRoot()
	// 任务 634：写目录面板的项目列与「实际可写根」必须显示运行时真正生效的
	// 列表。此前两处都从用户级配置计算——项目 reasonix.toml 定义
	// [sandbox] allow_write 时整表遮蔽用户级，且 boot 还会把全局 allow 目录
	// 注入基线（boot.go appendUniquePaths(cfg.GlobalAllowRoots())），面板
	// 因此显示失真（用户加了全局允许目录也看不见）。这里按 boot 同源读
	// merged 配置；读不到时退回用户级（无项目配置时两者本就一致）。
	mergedStarted := time.Now()
	allowWrite, writeRoots := a.mergedSandboxWriteRoots(cfg, root)
	settingsview.LogSettingsStage("merged-write-roots", mergedStarted)
	// ② merged 写目录加载（项目遮蔽配置的第二次磁盘加载 + .env 合并）。
	settingsBlock("write_roots_load", 0, time.Since(mergedStarted), "roots="+settingsview.ItoaCount(len(writeRoots)))
	effectiveWorkspaceRoot := ""
	if len(writeRoots) > 0 {
		effectiveWorkspaceRoot = writeRoots[0]
	}
	// ③ activeCtrl（a.Mu.RLock；session 保存族长时持锁会在此排队）。
	activeCtrlStart := time.Now()
	ctrl := a.activeCtrl()
	settingsBlock("active_ctrl_lock", time.Since(activeCtrlStart), 0, "ctrl_present="+settingsview.BoolLabel(ctrl != nil))
	storageMode := config.SessionStorageMode(cfg)
	storageEffective := a.sessionStorageBootMode(storageMode)
	// Task 1151: the subagent effort row renders the wire-legal menu of the
	// model the setting applies to (explicit subagent model, else the main
	// model), computed from the same capability mapping dispatch validates
	// against — never from a static preset list.
	defaultEffortLevels, defaultEffortFold := effort.DefaultModelDomain(cfg) // tl2087: 域迁 internal/desktop/effort
	subEffortLevels, subEffortFold, subEffortApplies := effort.SubagentDomain(cfg, "", cfg.Agent.SubagentEffort)
	v := SettingsView{
		ModelSettingsFingerprint:             modelSettingsEditFingerprint(cfg),
		DefaultModel:                         cfg.DefaultModel,
		DefaultEffort:                        settingsview.DesktopDefaultModelEffort(cfg),
		DefaultEffortLevels:                  defaultEffortLevels,
		DefaultEffortAliasFold:               defaultEffortFold,
		ModelEfforts:                         settingsview.DesktopModelEfforts(cfg),
		PlannerModel:                         cfg.Agent.PlannerModel,
		GuardianModel:                        cfg.Agent.GuardianModel,
		AutopilotMaxRuntime:                  cfg.Desktop.AutopilotMaxRuntime,
		AutopilotApprovalGrace:               cfg.Desktop.AutopilotApprovalGrace,
		ExperimentalAutopilotAskTimeout:      cfg.Desktop.ExperimentalAutopilotAskTimeout,
		AutopilotAskWaitSeconds:              cfg.AutopilotAskWaitSecondsEffective(),
		ExperimentalAutopilotAskAutoContinue: cfg.Desktop.ExperimentalAutopilotAskAutoContinue,
		// 任务 1084：高风险操作授权清单 + ask 轮次上限。
		AuthorizeOutboundSend:      cfg.Desktop.AuthorizeOutboundSend,
		AuthorizeDataMigrationDel:  cfg.Desktop.AuthorizeDataMigrationDelete,
		AuthorizeDestructiveChange: cfg.Desktop.AuthorizeDestructiveChange,
		AuthorizeNewTechRoute:      cfg.Desktop.AuthorizeNewTechRoute,
		AuthorizePaidQuotaAlloc:    cfg.Desktop.AuthorizePaidQuotaAlloc,
		ExperimentalAskRoundLimit:  cfg.Desktop.ExperimentalAskRoundLimit,
		AskRoundLimit:              cfg.AskRoundLimitEffective(),
		// The Settings panel reads these switches from this view (see the struct note).
		ExperimentalRestartUpdate: cfg.Desktop.ExperimentalRestartUpdate,
		ForkNotice:                cfg.DesktopForkNoticeEnabled(),
		StagingDir:                strings.TrimSpace(cfg.Desktop.StagingDir),

		ExperimentalAutonomousUpdate: cfg.Desktop.ExperimentalAutonomousUpdate,
		AutonomousUpdateResume:       cfg.AutonomousUpdateResumeMode(),
		UpdateChime:                  cfg.Desktop.UpdateChime,
		UpdateChimeTune:              cfg.UpdateChimeTuneMode(),
		ExperimentalSessionMonitor:   cfg.Desktop.ExperimentalSessionMonitor,
		ExperimentalSplitView:        cfg.Desktop.ExperimentalSplitView,
		TasklistDBPath:               cfg.Desktop.TasklistDBPath,             // tl1746 db-path family key
		ExperimentalTrajectoryView:   cfg.Desktop.ExperimentalTrajectoryView, // task 704 trajectory view switch
		// Task 705, readback fixed by 759: the field was mapped only in
		// DesktopStartupSettings, so the panel read the Go zero value and the
		// switch rendered "off" even with the feature running (the 81/123
		// two-view lesson, again).
		ExperimentalSessionCollabAutoFold: cfg.Desktop.ExperimentalSessionCollabAutoFold,
		SessionStorage:                    storageMode,
		SessionStorageEffective:           storageEffective,
		SessionStorageRestartPending:      storageEffective != storageMode,
		EventsAutoRotation:                config.EventsAutoRotationMode(cfg),
		EventsRotationFactor:              config.EventsRotationFactor(cfg),
		EventsRotationCapMB:               config.EventsRotationCapMB(cfg),
		ExperimentalFeedback:              cfg.Desktop.ExperimentalFeedback,
		ExperimentalFeedbackNudge:         cfg.Desktop.ExperimentalFeedbackNudge,
		ExperimentalTodoSidebar:           cfg.Desktop.ExperimentalTodoSidebar,
		// Task 826: hover-to-expand readback (both views, two-view lesson).
		ExperimentalSidebarHoverLeft:  cfg.Desktop.ExperimentalSidebarHoverLeft,
		ExperimentalSidebarHoverRight: cfg.Desktop.ExperimentalSidebarHoverRight,
		// 任务 940: composer permission-tier picker form readback (two-view lesson).
		ExperimentalApprovalSelect: cfg.Desktop.ExperimentalApprovalSelect,
		// 任务 959 ①（transcript table re-flow）：tl2594 随开关退役，Settings()
		// 视图不再携带该字段（换行恒开）。
		// 任务 959 ②: send-target picker form readback (two-view lesson).
		ExperimentalSendTargetSelect: cfg.Desktop.ExperimentalSendTargetSelect,
		// tl 1165: smooth streaming scroll follow readback (two-view lesson).
		ExperimentalSmoothScrollFollow: cfg.Desktop.ExperimentalSmoothScrollFollow,
		// tl1855：startup splash 快照 readback 随撤开关退役（遮罩恒显，件①）。
		// tl2053 B1：视图装配随字段退役删除（面板恒开）。
		// tl2053 B3：视图装配随字段退役删除（图墙恒开）。
		ExperimentalPromptHistoryPicker: cfg.Desktop.ExperimentalPromptHistoryPicker,
		// Task 506: tab-strip adaptive compression readback.
		ExperimentalTabCompress: cfg.Desktop.ExperimentalTabCompress,
		// Task 742: heartbeat background mode readback.
		ExperimentalHeartbeatBackground: cfg.Desktop.ExperimentalHeartbeatBackground,
		// Task 507: subagent detail view readback.
		// tl2053 B1：视图装配随字段退役删除（恒走增强形态）。
		// Task 651: tab permission indicator readback (resolved).
		TabPermissionIndicator: cfg.TabPermissionIndicatorResolved(),
		// Task 265 lab intake: nil-means-on switches resolved here.
		ExperimentalCompactionParallel: cfg.CompactionParallelEnabled(),
		ExperimentalContextBudget:      cfg.ContextBudgetEnabled(),
		ExperimentalResearchBudget:     cfg.ResearchBudgetEnabled(),
		ExperimentalQuestionSearch:     cfg.DesktopQuestionSearchEnabled(),
		// tl2053 B1：视图装配随字段退役删除（读数恒显）。
		ExperimentalCompletionSummary: cfg.DesktopCompletionSummaryEnabled(),
		ExperimentalQuickCommands:     cfg.Desktop.ExperimentalQuickCommands,
		// tl1787 件⑤/A: ranges 主动局部压缩族读数（与 view 装配点同字段集）。
		ExperimentalRangesCompact:      cfg.Agent.ExperimentalRangesCompact,
		ExperimentalPrepairAutosplice:  cfg.Agent.ExperimentalPrepairAutosplice,
		ExperimentalCheckpointDrift:    cfg.Agent.ExperimentalCheckpointDrift,
		ExperimentalModelRangesCompact: cfg.Agent.ExperimentalModelRangesCompact,
		ModelRangesFoldWindowMinutes:   cfg.Agent.ModelRangesFoldWindowMinutes,
		ModelRangesFoldWindowMax:       cfg.Agent.ModelRangesFoldWindowMax,
		// tl1957/tl1992: 阈值 + 拒绝冷却轮数读数（与 view 装配点同字段集）。
		RangesFoldThresholdTokens: cfg.Agent.RangesFoldThresholdTokens,
		RangesVetoCooldownTurns:   cfg.Agent.RangesVetoCooldownTurns,
		// tl1901/tl2061：本地服务页回显保存的 CDP 开关和端口。
		ExperimentalCDPDebugPort: cfg.Desktop.ExperimentalCDPDebugPort,
		CDPDebugPort:             cfg.Desktop.CDPDebugPort,
		// tl2493：ACP 回显已保存的配置，实际监听状态由 ACPListenStatus 提供。
		ExperimentalACPListen: cfg.Desktop.ExperimentalACPListen,
		ACPListenPort:         cfg.Desktop.ACPListenPort,
		// Task 385a: lab 回答风格 gate + persisted output_style readback.
		ExperimentalOutputStyleUI: cfg.Desktop.ExperimentalOutputStyleUI,
		OutputStyle:               cfg.Agent.OutputStyle,
		// Task 231: managed-path pre-approval readback (five default-false flags).
		ExperimentalPreapproveManagedPaths: cfg.Agent.ExperimentalPreapproveManagedPaths,
		PreapproveSkills:                   cfg.Agent.PreapproveManagedSkills,
		PreapproveHooks:                    cfg.Agent.PreapproveManagedHooks,
		PreapproveSessionStores:            cfg.Agent.PreapproveManagedStores,
		PreapproveBashEscape:               cfg.Agent.PreapproveManagedBashEscape,
		// Task 192: residency policy readback.
		ExperimentalActiveTabResident: cfg.Agent.ExperimentalActiveTabResident,
		// Task 575: heavy-bash write guard readback (task 815 lab entry).
		ExperimentalBashHeavyGuard: cfg.Sandbox.ExperimentalBashHeavyGuard,
		// tl-1166: resolved readback (nil config key reads as on).
		ReasoningOnlyContinuation:      cfg.ReasoningOnlyContinuationEnabled(),
		ExperimentalFullAccess:         cfg.Agent.ExperimentalFullAccess,
		ExperimentalToolOptimizations:  cfg.Agent.ExperimentalToolOptimizations,
		ExperimentalMultiEditInjection: cfg.Agent.ExperimentalMultiEditInjection,
		// Task 789: relaxed edit evidence gate readback (task 815 registration window).
		ExperimentalEditEvidenceRelaxed: cfg.Agent.ExperimentalEditEvidenceRelaxed,
		// tl-1218: three multi_edit enhancement switch readbacks.
		ExperimentalMultiEditErrorDetail:    cfg.Agent.ExperimentalMultiEditErrorDetail,
		ExperimentalMultiEditEvidenceNarrow: cfg.Agent.ExperimentalMultiEditEvidenceNarrow,
		ExperimentalMultiEditSkipFailed:     cfg.Agent.ExperimentalMultiEditSkipFailed,
		ExperimentalTraceAsState:            cfg.Agent.TraceAsState,
		// tl1835：goalMode 激活确认弹窗开关 + 默认预算 readback。
		GoalBudgetConfirm: cfg.Agent.GoalBudgetConfirm,
		GoalTokenBudget:   cfg.Agent.GoalTokenBudget,
		// Task 801: decision-pattern readback (empty path resolves to default).
		ExperimentalDecisionPatterns: cfg.Agent.ExperimentalDecisionPatterns,
		DecisionPatternFilePath:      settingsview.DecisionPatternPathForView(cfg),
		BackgroundJobWakeIdleSession: cfg.BackgroundJobWakeIdleSession(),
		DecisionPatternThreshold:     cfg.Agent.DecisionPatternThreshold,
		DecisionPatternAutoApprove:   cfg.Agent.DecisionPatternAutoApprove,
		// tl1772: injection-layering lab switch readback (live-read, no snapshot).
		ExperimentalDecisionPatternsLayered: cfg.Agent.ExperimentalDecisionPatternsLayered,
		// tl1193b: plan-E pinned index mode readback.
		ExperimentalPinnedIndex: cfg.Agent.ExperimentalPinnedIndex,
		// tl1733: 记忆注入瘦身 lab switch readback.
		ExperimentalMemoryIndexSlim: cfg.Agent.ExperimentalMemoryIndexSlim,
		// 任务 1024: composer 草稿优化（改写按钮）lab switch readback.
		ExperimentalDraftRewrite: cfg.Agent.ExperimentalDraftRewrite,
		// tl2596: draft rewrite style radio readback（改写路径请求时现读配置，
		// 本行喂设置面单选显示）.归一化后出视图：非法值折回空串.
		ExperimentalDraftRewriteStyle: config.NormalizeDraftRewriteStyle(cfg.Agent.ExperimentalDraftRewriteStyle),
		// tl2595：ExperimentalEditResend readback 随「运行中编辑重发」实验退役删除。
		// tl1718: composer tools fold lab switch readback.
		ExperimentalComposerToolsFold: cfg.Desktop.ExperimentalComposerToolsFold,
		// tl 1105: 中断自动续轮 readback.
		InterruptedAutoResume: cfg.Agent.InterruptedAutoResume,
		// tl1816: master-switch readback retired — the three sub-switch readbacks
		// below are the only surface (load materializes every nil).
		// Task 722: sub-switch override readback (nil stays nil = absent).
		SafetyIdleTerminate:    cfg.Agent.SafetyIdleTerminate,
		SafetyLoopStreakNote:   cfg.Agent.SafetyLoopStreakNote,
		SafetyEventWaitRecheck: cfg.Agent.SafetyEventWaitRecheck,
		// 任务 895: 穿透封堵开关生效值（缺省跟随 sentinel.PenetrationGuardDefault）。
		SentinelPenetrationGuard: settingsview.SentinelPenetrationGuardForView(cfg),
		// tl1923: sentinel 禁用硬规则集合只读回读（both-views 纪律：启动快照
		// 与设置快照同字段，与 SentinelPenetrationGuard 同款）。
		SentinelDisabledRules: append([]string(nil), cfg.Sentinel.DisabledRules...),
		// Task 449: merged orphan switch readback (folds task 244 B5 + B4).
		ExperimentalOrphanHandling:     cfg.Desktop.ExperimentalOrphanHandling || cfg.Agent.ExperimentalOrphanHandling,
		ExperimentalPerfMonitor:        cfg.Desktop.ExperimentalPerfMonitor || cfg.Agent.ExperimentalPerfMonitor,
		ExperimentalHeapHighProfile:    cfg.Desktop.ExperimentalHeapHighProfile || cfg.Agent.ExperimentalHeapHighProfile,
		PerfMonitorIntervalSeconds:     cfg.Desktop.PerfMonitorIntervalSeconds,
		PerfMonitorHeapHighThresholdMB: settingsview.PerfMonitorHeapHighThresholdForView(cfg),
		PerfMonitorHeapKept:            settingsview.PerfMonitorHeapKeptForView(cfg),
		DetachedIdleReleaseMinutes:     cfg.Desktop.DetachedIdleReleaseMinutes,
		GCPercent:                      gctune.GCPercentForView(cfg),
		// tl 1097: 告警日志时间/大小档位 readback（启动快照）。
		DesktopAlertLogRetentionDays: cfg.Desktop.DesktopAlertLogRetentionDays,
		DesktopAlertLogMaxTotalMB:    cfg.Desktop.DesktopAlertLogMaxTotalMB,
		ExperimentalAutoLoadOlder:    cfg.Desktop.ExperimentalAutoLoadOlder || cfg.Agent.ExperimentalAutoLoadOlder,
		CollabInboxMerge:             config.NormalizeCollabInboxMerge(cfg.Agent.CollabInboxMerge),
		CollabGuidanceMerge:          cfg.Desktop.CollabGuidanceMerge || cfg.Agent.CollabGuidanceMerge,
		// Task 173: the collaboration panel gates (single source = [agent]).
		SessionCollabAllowDelete:       cfg.Agent.SessionCollabAllowDelete,
		SessionCollabAllowRequireReply: cfg.Agent.SessionCollabAllowRequireReply,
		SessionCollabAllowReadTail:     cfg.Agent.SessionCollabAllowReadTail,
		SessionCollabAllowCreate:       cfg.Agent.SessionCollabAllowCreate,
		SessionCollabAllowSteer:        cfg.Agent.SessionCollabAllowSteer,
		SessionCollabBackground:        cfg.Agent.SessionCollabBackground,
		SessionCollabDailySendLimit:    cfg.Agent.SessionCollabDailySendLimit,
		// Task 530: the turn-closure reply reminder dial (single source = [agent]).
		SessionCollabReplyNudge: cfg.Agent.SessionCollabReplyNudge,
		// Task 309: mailbox defaults for talk_to_session.
		SessionCollabMailIdempotentDefault: cfg.Agent.SessionCollabMailIdempotentDefault,
		SessionCollabMailReceiptDefault:    cfg.Agent.SessionCollabMailReceiptDefault,
		SessionCollabDefaultDelivery:       cfg.Agent.SessionCollabDefaultDelivery,
		// Task 225: cascade approval to the autopilot parent.
		ExperimentalCascadeApproval: cfg.Agent.ExperimentalCascadeApproval,
		// Task 242: fallback model switch + provider/model target.
		ExperimentalFallbackModel: cfg.Agent.ExperimentalFallbackModel,
		FallbackModel:             cfg.Agent.FallbackModel,
		// 任务 707/tl2002: compact model target (retired switch 常驻化,不装配).
		CompactModel: cfg.Agent.CompactModel,
		// tl2001: cold-batch thresholds shown as the effective values (the
		// settings field never shows a bare 0 — same convention as task 297).
		ColdBatchCompactIdleHours: config.ColdBatchCompactEffectiveIdleHours(cfg),
		ColdBatchCompactMinBytes:  config.ColdBatchCompactEffectiveMinBytes(cfg),
		// Task 318: lab internal optimizations (three switches default off).
		ExperimentalHighSpeedModel:      cfg.Agent.ExperimentalHighSpeedModel,
		ExperimentalProactiveCompact:    cfg.Agent.ExperimentalProactiveCompact,
		ExperimentalColdCacheCompact:    cfg.Agent.ExperimentalColdCacheCompact,
		ColdCacheCompactMinBytes:        config.ColdCacheCompactEffectiveMinBytes(cfg),
		ColdCacheCompactIdleMinutes:     config.ColdCacheCompactEffectiveIdleMinutes(cfg),
		ExperimentalCurateContext:       cfg.Agent.ExperimentalCurateContext,
		ExperimentalReviewHint:          cfg.Agent.ExperimentalReviewHint,
		ProactiveCompactCooldownMinutes: cfg.Agent.ProactiveCompactCooldownMinutes,
		// tl2053 B2：视图装配随字段退役删除（两能力恒开）。
		// tl1817: MiMo TTS transport gate readback (click-time live read).
		ExperimentalMimoTts: cfg.Desktop.ExperimentalMimoTts,
		// tl2473: generate_image registration gate readback (boot snapshot).
		ExperimentalImageGen: cfg.Desktop.ExperimentalImageGen,
		// tl2528: generate_speech registration gate readback (boot snapshot).
		ExperimentalTTS:           cfg.Desktop.ExperimentalTTS,
		ExperimentalHomePointer:   cfg.Desktop.ExperimentalHomePointer,
		ExperimentalJsonlZstd:     cfg.Desktop.ExperimentalJsonlZstd,
		MaxCachedTabs:             cfg.Desktop.MaxCachedTabs,
		SessionGraphCacheCapacity: config.SessionGraphCacheCapacity(cfg),
		HistoryBodyBudgetMb:       cfg.Desktop.HistoryBodyBudgetMb,
		MarkdownBudgetMb:          cfg.Desktop.MarkdownBudgetMb,
		ExperimentalCacheTuning:   cfg.Desktop.ExperimentalCacheTuning,
		VisionModel:               cfg.Agent.VisionModel,
		WebSearchModel:            cfg.Agent.WebSearchModel,
		WebSearchModels:           []string{},
		SubagentModel:             cfg.Agent.SubagentModel,
		SubagentEffort:            cfg.Agent.SubagentEffort,
		SubagentEffortLevels:      subEffortLevels,
		SubagentEffortAliasFold:   subEffortFold,
		SubagentEffortApplies:     subEffortApplies,
		AutoPlan:                  "off", // deprecated JSON compatibility for older frontends
		Providers:                 []ProviderView{},
		OfficialProviders:         []ProviderView{},
		ProviderPresets:           []ProviderPresetView{},
		Permissions: PermissionsView{
			Mode:  settingsview.OrDefault(cfg.Permissions.Mode, "ask"),
			Allow: settingsview.NonNil(cfg.Permissions.Allow),
			Ask:   settingsview.NonNil(cfg.Permissions.Ask),
			Deny:  settingsview.NonNil(cfg.Permissions.Deny),
		},
		Sandbox: a.sandboxViewFor(cfg, ctrl, writeRoots, effectiveWorkspaceRoot, allowWrite),
		Network: NetworkView{
			ProxyMode: cfg.NetworkProxyMode(),
			ProxyURL:  cfg.Network.ProxyURL,
			NoProxy:   cfg.Network.NoProxy,
			Proxy: NetworkProxyView{
				Type:     settingsview.OrDefault(cfg.Network.Proxy.Type, "socks5"),
				Server:   cfg.Network.Proxy.Server,
				Port:     cfg.Network.Proxy.Port,
				Username: cfg.Network.Proxy.Username,
				Password: cfg.Network.Proxy.Password,
			},
		},
		Agent: AgentView{
			Temperature:            cfg.Agent.Temperature,
			MaxSteps:               cfg.Agent.MaxSteps,
			PlannerMaxSteps:        cfg.Agent.PlannerMaxSteps,
			MaxSubagentDepth:       settingsview.DesktopMaxSubagentDepth(cfg.Agent.MaxSubagentDepth),
			MaxSubagentConcurrency: settingsview.DesktopSubagentConcurrency(cfg.Agent.MaxSubagentConcurrency),
			MaxParallelWriters:     settingsview.DesktopParallelWriters(cfg.Agent.MaxParallelWriters, cfg.Agent.MaxSubagentConcurrency),
			SystemPrompt:           cfg.Agent.SystemPrompt,
			ReasoningLanguage:      cfg.ReasoningLanguage(),
			CompactRatio:           cfg.Agent.CompactRatio,
			EffectiveCompactRatio:  cfg.Agent.CompactRatio,
		},
		Bot:                          settingsview.BotSettingsViewFromConfig(cfg.Bot),
		DesktopLanguage:              cfg.DesktopLanguage(),
		QuickCommands:                cfg.DesktopQuickCommands(),
		DesktopCurrency:              cfg.DesktopCurrency(),
		DesktopLayoutStyle:           cfg.DesktopLayoutStyle(),
		DesktopTheme:                 cfg.DesktopTheme(),
		DesktopThemeStyle:            cfg.DesktopThemeStyle(),
		DesktopTerminalTheme:         cfg.DesktopTerminalTheme(),
		CloseBehavior:                cfg.DesktopCloseBehavior(),
		DisplayMode:                  cfg.DesktopDisplayMode(),
		SessionExperience:            cfg.DesktopSessionExperience(),
		ReasoningDisplayMode:         cfg.DesktopReasoningDisplayMode(),
		ReasoningDisplayModeExplicit: cfg.DesktopReasoningDisplayModeExplicit(),
		StatusBarStyle:               cfg.DesktopStatusBarStyle(),
		StatusBarItems:               cfg.DesktopStatusBarItems(),
		DefaultToolApprovalMode:      cfg.DesktopDefaultToolApprovalMode(),
		CheckUpdates:                 cfg.DesktopCheckUpdates(),
		UpdateChannel:                cfg.DesktopUpdateChannel(),
		BeaconTelemetry:              cfg.DesktopBeaconTelemetry(),
		ExpandThinking:               cfg.Desktop.ExpandThinking,
		ConversationWidth:            cfg.DesktopConversationWidth(),
		ConfigPath:                   cfgPath,
		ShadowedByPath:               settingsview.ShadowingConfigPath(cfgPath, root),
		ProviderKinds:                settingsview.NonNil(provider.Kinds()),
		AutoApproveTools:             ctrl != nil && ctrl.AutoApproveTools(),
		Bypass:                       ctrl != nil && ctrl.AutoApproveTools(),
	}
	// view_build 计时从 activeCtrl 结束起算（与 ②③④⑤⑥⑦同为单调递增分段），
	// 覆盖上面这整段结构体字面量赋值（纯内存读取 + 求值，无 IO）。
	settingsBlock("view_build", 0, time.Since(activeCtrlStart), "")
	if ctrl != nil {
		if effective := ctrl.CompactRatio(); effective > 0 {
			v.Agent.EffectiveCompactRatio = effective
			v.Agent.CompactRatioOverridden = math.Abs(effective-v.Agent.CompactRatio) > 0.0001
		}
	}
	// ④ web-search 模型设置填充（模型能力缓存/发现）。
	webSearchStart := time.Now()
	a.populateWebSearchSettings(&v, cfg, root)
	providersStarted := time.Now()
	settingsBlock("web_search", 0, time.Since(webSearchStart), "")

	// ⑤ 凭据仓库 revision（读取凭据文件并做 sha256；文件大或慢盘时可观）。
	credentialsStart := time.Now()
	added := settingsview.ProviderAccessSet(cfg.Desktop.ProviderAccess)
	resolver := config.NewCredentialResolverForRoot(root)
	credentialsRevision := settingsview.ProviderCredentialsRevision()
	settingsBlock("credentials_revision", 0, time.Since(credentialsStart), "len="+settingsview.ItoaCount(len(credentialsRevision)))

	// ⑥ 三段 provider 视图（官方 + 预设 + 已配置；含模型能力解析）。
	providersStart := time.Now()
	v.OfficialProviders = settingsview.OfficialProviderViewsForRootWithResolver(settingsview.OfficialProviderAddedSet(cfg), a.desktopOfficialPricingLanguage(cfg), root, resolver)
	v.ProviderPresets = settingsview.ProviderPresetViewsForRootWithResolver(cfg, root, resolver)
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		providerView := settingsview.ProviderViewFromEntryForRootWithResolverAndCredentials(*p, settingsview.IsOfficialBuiltInProvider(*p), added[p.Name], root, resolver, credentialsRevision)
		providerView.RecommendedUpgradeAvailable = providerView.RecommendedUpgradeAvailable && config.CanUpgradeDeepSeekProviderProtocolUserConfig(p.Name)
		v.Providers = append(v.Providers, providerView)
	}
	settingsview.LogSettingsStage("provider-views", providersStarted)
	settingsBlock("providers", 0, time.Since(providersStart), "official="+settingsview.ItoaCount(len(v.OfficialProviders))+" presets="+settingsview.ItoaCount(len(v.ProviderPresets))+" configured="+settingsview.ItoaCount(len(v.Providers)))

	// ⑦ sandbox shell 能力探测（首次走 exec.LookPath/注册表/安装根扫描，之后
	// 进程内缓存；冷缓存时是本链路已知的少数真·磁盘/进程探测步骤之一）。
	sandboxStart := time.Now()
	v.Sandbox = a.sandboxViewFor(cfg, ctrl, writeRoots, effectiveWorkspaceRoot, allowWrite)
	settingsBlock("sandbox_shell_scan", 0, time.Since(sandboxStart), "shells="+settingsview.ItoaCount(len(v.Sandbox.ShellCapabilities)))
	return v
}
