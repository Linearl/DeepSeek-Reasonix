package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/gctune"
	"reasonix/desktop/internal/desktop/settingscredentials"
	"reasonix/desktop/internal/desktop/settingsview"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/bot"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/netclient"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
)

// settings_app.go is the desktop Settings panel's command surface: it reads the
// resolved config and applies edits through internal/config/edit.go (the
// purpose-built mutation API), then rebuilds the controller so the change takes
// effect live — the same snapshot→reload→resume pattern as SetModel. Secrets are
// the exception: they go to Reasonix's global .env (upsertDotEnv), since config
// stores only the env-var name, not the key.

// read

// DesktopStartupSettings returns startup chrome preferences without provider/key state.
func (a *App) DesktopStartupSettings() (view DesktopStartupSettingsView) {
	revision := a.nextConfigLoadWarningsRevision()
	defer func() { view.ConfigWarningsRevision = revision }()
	// Prefer the resilient workspace load so config warnings surface on first paint.
	if cfg, err := config.LoadForRootReadOnly(a.activeWorkspaceRoot()); err == nil {
		view = desktopStartupSettingsFromConfig(cfg)
		// Layout style is a user preference (fork: classic persistence fix):
		// an explicit user-config value overrides the root/project default,
		// otherwise switching to classic in Settings would not survive restart.
		if userCfg, uerr := config.LoadForEditReadOnlyStrict(config.UserConfigPath()); uerr == nil {
			if us := userCfg.DesktopLayoutStyle(); strings.TrimSpace(us) != "" {
				view.DesktopLayoutStyle = us
			}
		}
		view.ConfigWarnings = cfg.LoadWarnings()
		view.ConfigPath = config.UserConfigPath()
		view.ExperimentalRestartUpdate = cfg.Desktop.ExperimentalRestartUpdate
		view.ForkNotice = cfg.DesktopForkNoticeEnabled()
		view.ExperimentalAutonomousUpdate = cfg.Desktop.ExperimentalAutonomousUpdate
		view.AutonomousUpdateResume = cfg.AutonomousUpdateResumeMode()
		view.UpdateChime = cfg.Desktop.UpdateChime
		view.UpdateChimeTune = cfg.UpdateChimeTuneMode()
		view.ExperimentalSessionMonitor = cfg.Desktop.ExperimentalSessionMonitor
		view.ExperimentalSplitView = cfg.Desktop.ExperimentalSplitView
		// tl1817: the speak-path gate rides the boot snapshot (task 514 rule).
		view.ExperimentalMimoTts = cfg.Desktop.ExperimentalMimoTts
		view.TasklistDBPath = cfg.Desktop.TasklistDBPath
		// Task 705: cross-session message auto-fold readback.
		view.ExperimentalSessionCollabAutoFold = cfg.Desktop.ExperimentalSessionCollabAutoFold
		// Task 704: trajectory view switch readback (boot snapshot).
		view.ExperimentalTrajectoryView = cfg.Desktop.ExperimentalTrajectoryView
		view.SessionStorage = config.SessionStorageMode(cfg)
		view.SessionStorageEffective = a.sessionStorageBootMode(view.SessionStorage)
		view.SessionStorageRestartPending = view.SessionStorageEffective != view.SessionStorage
		view.ExperimentalFeedback = cfg.Desktop.ExperimentalFeedback
		view.ExperimentalFeedbackNudge = cfg.Desktop.ExperimentalFeedbackNudge
		view.ExperimentalTodoSidebar = cfg.Desktop.ExperimentalTodoSidebar
		// Task 826: hover-to-expand readback (both sides, two-view lesson).
		view.ExperimentalSidebarHoverLeft = cfg.Desktop.ExperimentalSidebarHoverLeft
		view.ExperimentalSidebarHoverRight = cfg.Desktop.ExperimentalSidebarHoverRight
		// 任务 940: composer permission-tier picker form readback (two-view lesson).
		view.ExperimentalApprovalSelect = cfg.Desktop.ExperimentalApprovalSelect
		// 任务 959 ①: transcript table re-flow readback (two-view lesson).
		view.ExperimentalTableWrap = cfg.Desktop.ExperimentalTableWrap
		// 任务 959 ②: send-target picker form readback (two-view lesson).
		view.ExperimentalSendTargetSelect = cfg.Desktop.ExperimentalSendTargetSelect
		// tl 1165: smooth streaming scroll follow readback (two-view lesson) —
		// the boot snapshot gates the streaming tail-write path itself.
		view.ExperimentalSmoothScrollFollow = cfg.Desktop.ExperimentalSmoothScrollFollow
		// tl1855：startup splash readback 随撤开关退役（遮罩恒显，件①）。
		// 任务 1024: composer 草稿优化 readback（双视图教训，tl 1067 根因——
		// 缺此行时启动快照恒为 false，前端 applyDesktopPreferences 用
		// `?? false` 把已开的 flag 覆盖成 false，按钮消失）。
		view.ExperimentalDraftRewrite = cfg.Agent.ExperimentalDraftRewrite
		// tl1544: 运行中编辑回溯重发 readback（双视图同款）。
		view.ExperimentalEditResend = cfg.Agent.ExperimentalEditResend
		// tl1718: composer tools fold readback（双视图同款——启动快照喂
		// applyLabFlags，缺此行折叠开关永远读 false）。
		view.ExperimentalComposerToolsFold = cfg.Desktop.ExperimentalComposerToolsFold
		// 任务 686: workflow visualization panel readback (two-view lesson).
		// tl2053 B1：视图填充随字段退役删除（面板恒开）。
		// tl2053 B3：视图填充随字段退役删除（图墙恒开）。
		view.ExperimentalPromptHistoryPicker = cfg.Desktop.ExperimentalPromptHistoryPicker
		// Task 506: tab-strip adaptive compression readback.
		view.ExperimentalTabCompress = cfg.Desktop.ExperimentalTabCompress
		// Task 742: heartbeat background mode readback.
		view.ExperimentalHeartbeatBackground = cfg.Desktop.ExperimentalHeartbeatBackground
		// Task 507: subagent detail view readback.
		// tl2053 B1：视图填充随字段退役删除（恒走增强形态）。
		// Task 651: tab permission indicator readback (resolved — legacy
		// experimental_tab_mode_tint folds in server-side).
		view.TabPermissionIndicator = cfg.TabPermissionIndicatorResolved()
		// Task 265 lab intake: nil-means-on switches resolved here.
		view.ExperimentalCompactionParallel = cfg.CompactionParallelEnabled()
		view.ExperimentalContextBudget = cfg.ContextBudgetEnabled()
		view.ExperimentalResearchBudget = cfg.ResearchBudgetEnabled()
		view.ExperimentalQuestionSearch = cfg.DesktopQuestionSearchEnabled()
		// tl2053 B1：视图填充随字段退役删除（读数恒显）。
		view.ExperimentalCompletionSummary = cfg.DesktopCompletionSummaryEnabled()
		view.ExperimentalQuickCommands = cfg.Desktop.ExperimentalQuickCommands
		// tl1787 件⑤/A: ranges 主动局部压缩族读数（tl1397 迭代一开关 +
		// tl1419 模型驱动开关 + 滑动窗口两家族子键；0=内置默认）。
		view.ExperimentalRangesCompact = cfg.Agent.ExperimentalRangesCompact
		view.ExperimentalPrepairAutosplice = cfg.Agent.ExperimentalPrepairAutosplice
		view.ExperimentalCheckpointDrift = cfg.Agent.ExperimentalCheckpointDrift
		view.ExperimentalModelRangesCompact = cfg.Agent.ExperimentalModelRangesCompact
		view.ModelRangesFoldWindowMinutes = cfg.Agent.ModelRangesFoldWindowMinutes
		view.ModelRangesFoldWindowMax = cfg.Agent.ModelRangesFoldWindowMax
		// tl1957/tl1992: 阈值 + 拒绝冷却轮数读数（组卡两控件的②③；veto 开关
		// 退役——模型始终有选择权，合并式征询常开）。
		view.RangesFoldThresholdTokens = cfg.Agent.RangesFoldThresholdTokens
		view.RangesVetoCooldownTurns = cfg.Agent.RangesVetoCooldownTurns
		// Task 385a: lab 回答风格 gate + persisted output_style readback.
		// tl1901: CDP debug-port switch readback (two-view lesson — omitting
		// this line pins the Local-server row at 关 even when the endpoint is
		// armed).
		view.ExperimentalCDPDebugPort = cfg.Desktop.ExperimentalCDPDebugPort
		view.ExperimentalOutputStyleUI = cfg.Desktop.ExperimentalOutputStyleUI
		view.OutputStyle = cfg.Agent.OutputStyle
		// Task 231: managed-path pre-approval readback (five default-false flags).
		view.ExperimentalPreapproveManagedPaths = cfg.Agent.ExperimentalPreapproveManagedPaths
		view.PreapproveSkills = cfg.Agent.PreapproveManagedSkills
		view.PreapproveHooks = cfg.Agent.PreapproveManagedHooks
		view.PreapproveSessionStores = cfg.Agent.PreapproveManagedStores
		view.PreapproveBashEscape = cfg.Agent.PreapproveManagedBashEscape
		// Task 192: residency policy readback.
		view.ExperimentalActiveTabResident = cfg.Agent.ExperimentalActiveTabResident
		// Task 575: heavy-bash write guard readback (task 815 lab entry).
		view.ExperimentalBashHeavyGuard = cfg.Sandbox.ExperimentalBashHeavyGuard
		// tl-1166: resolved readback (nil config key reads as on).
		view.ReasoningOnlyContinuation = cfg.ReasoningOnlyContinuationEnabled()
		// Task 163: usage card switch readback.
		view.ExperimentalFullAccess = cfg.Agent.ExperimentalFullAccess
		// Task 603: 工具优化 family readback. 任务 943：族拆两键（readBack 面
		// + multi_edit 直注独立键，后者缺省回落族键由 Go 侧解析）。
		view.ExperimentalToolOptimizations = cfg.Agent.ExperimentalToolOptimizations
		view.ExperimentalMultiEditInjection = cfg.Agent.ExperimentalMultiEditInjection
		// Task 789: relaxed edit evidence gate readback (task 815 registration window).
		view.ExperimentalEditEvidenceRelaxed = cfg.Agent.ExperimentalEditEvidenceRelaxed
		// tl-1218: three multi_edit enhancement switch readbacks.
		view.ExperimentalMultiEditErrorDetail = cfg.Agent.ExperimentalMultiEditErrorDetail
		view.ExperimentalMultiEditEvidenceNarrow = cfg.Agent.ExperimentalMultiEditEvidenceNarrow
		view.ExperimentalMultiEditSkipFailed = cfg.Agent.ExperimentalMultiEditSkipFailed
		view.ExperimentalTraceAsState = cfg.Agent.TraceAsState
		// 任务 1069：模型提前结束判定器续轮提醒 readback（stalled_intent_nudge）。
		view.StalledIntentNudge = cfg.Agent.StalledIntentNudge
		// tl1835：goalMode 激活确认弹窗开关 + 默认预算 readback。
		view.GoalBudgetConfirm = cfg.Agent.GoalBudgetConfirm
		view.GoalTokenBudget = cfg.Agent.GoalTokenBudget
		// tl1816: master-switch readback retired — the three sub-switch readbacks
		// below are the only surface (load materializes every nil).
		// Task 722: sub-switch override readback (nil stays nil = inherit).
		view.SafetyIdleTerminate = cfg.Agent.SafetyIdleTerminate
		view.SafetyLoopStreakNote = cfg.Agent.SafetyLoopStreakNote
		view.SafetyEventWaitRecheck = cfg.Agent.SafetyEventWaitRecheck
		// 任务 895: 穿透封堵开关生效值（缺省跟随 sentinel.PenetrationGuardDefault）。
		view.SentinelPenetrationGuard = settingsview.SentinelPenetrationGuardForView(cfg)
		// tl1923: sentinel 禁用硬规则集合只读回读——设置页常驻指示的数据源
		// （tl896「静默关底线最危险」的知情诉求移设置页被动可见；本视图不改
		// 配置语义，集合增删仍走 user-global config.toml）。
		view.SentinelDisabledRules = append([]string(nil), cfg.Sentinel.DisabledRules...)
		view.ExperimentalOrphanHandling = cfg.Agent.ExperimentalOrphanHandling

		view.ExperimentalPerfMonitor = cfg.Desktop.ExperimentalPerfMonitor || cfg.Agent.ExperimentalPerfMonitor
		view.ExperimentalHeapHighProfile = cfg.Desktop.ExperimentalHeapHighProfile || cfg.Agent.ExperimentalHeapHighProfile
		view.PerfMonitorIntervalSeconds = cfg.Desktop.PerfMonitorIntervalSeconds
		// Task 528: read the settings-view mirror, falling back to the
		// hand-edited [agent] value so a manual config.toml edit still shows
		// the threshold the monitor will actually arm with.
		view.PerfMonitorHeapHighThresholdMB = settingsview.PerfMonitorHeapHighThresholdForView(cfg)
		view.SessionCollabHopLimit = cfg.Desktop.SessionCollabHopLimit
		view.DetachedIdleReleaseMinutes = cfg.Desktop.DetachedIdleReleaseMinutes
		view.GCPercent = gctune.GCPercentForView(cfg)
		// tl 1097: 告警日志时间/大小档位 readback（读到的是原始配置值；
		// 0 = 内置默认，前端据此渲染「7 天 / 100 MB」选中态）。
		view.DesktopAlertLogRetentionDays = cfg.Desktop.DesktopAlertLogRetentionDays
		view.DesktopAlertLogMaxTotalMB = cfg.Desktop.DesktopAlertLogMaxTotalMB
		view.ExperimentalAutoLoadOlder = cfg.Agent.ExperimentalAutoLoadOlder
		view.CollabInboxMerge = config.NormalizeCollabInboxMerge(cfg.Agent.CollabInboxMerge)
		view.CollabGuidanceMerge = cfg.Agent.CollabGuidanceMerge
		view.ExperimentalLocalServer = cfg.Desktop.ExperimentalLocalServer
		return view
	}
	cfg, path, err := a.loadDesktopUserConfigForView()
	if err != nil {
		view = desktopStartupSettingsFromConfig(nil)
		view.ConfigWarnings = []string{
			"user configuration could not be loaded; using built-in defaults. Run: reasonix doctor repair",
		}
		view.ConfigPath = config.UserConfigPath()
		return view
	}
	view = desktopStartupSettingsFromConfig(cfg)
	view.ConfigPath = path
	return view
}

// OpenUserConfigPath reveals the user config file in the system file manager.
func (a *App) OpenUserConfigPath() error {
	path := config.UserConfigPath()
	if path == "" {
		return fmt.Errorf("user config path is unavailable")
	}
	// Reveal the parent directory when the file does not exist yet so the user
	// can still find where config.toml should live.
	if _, err := os.Stat(path); err != nil {
		return a.RevealPath(filepath.Dir(path))
	}
	return a.RevealPath(path)
}

// ReloadUserConfig reloads configuration for the active workspace after the
// user fixes a broken file. Non-fatal load warnings remain visible when present.
func (a *App) ReloadUserConfig() (DesktopStartupSettingsView, error) {
	return a.DesktopStartupSettings(), nil
}

// BuildTime reports when this binary was built (build-script injected).
func (a *App) BuildTime() string {
	if buildTime == "" {
		return "unknown"
	}
	return buildTime
}

// mergedSandboxWriteRoots computes the Settings panel's project write-directory
// list and the effective write roots the same way boot does (task 634): the
// merged config (project reasonix.toml shadows the user config for
// [sandbox] allow_write) plus the user-global allow dirs injected into the
// baseline. userCfg is the read-only user config already loaded for the view
// and doubles as the fallback when the merged load fails.
//
// Task 693: the merged load must be the credential-free variant. This is a
// display-only path (sandbox write roots); loading credentials here would
// force-repin global credentials into the process environment via the
// Credentials-source dotenv loader, overwriting the workspace .env values the
// runtime already pinned, and would break the ForView "Credentials are not
// loaded" contract.
func (a *App) mergedSandboxWriteRoots(userCfg *config.Config, root string) (allowWrite, effectiveRoots []string) {
	cfg := userCfg
	if root != "" {
		if merged, err := config.LoadForRootWithoutCredentialsReadOnly(root); err == nil && merged != nil {
			cfg = merged
		}
	}
	allowWrite = nonNilSlice(cfg.AllowWriteRoots())
	effectiveRoots = appendUniq(cfg.WriteRootsForRoot(root), cfg.GlobalAllowRoots())
	return allowWrite, effectiveRoots
}

// Settings returns the current configuration for the Settings panel.
//
// tl 1307 治本向前置记录（本 wt 只做了前端自动退避重试，未动本链路）：
// 「锁压力下优先返回缓存视图」评估为暂不落地——失效面 = 本文件 40 个 Set*
// 加磁盘侧外部变更（手改 config/credential .env），漏一处即设置页显示旧值，
// 用户基于错值保存比「慢一点」更糟；且实测锁窗口单段 ≤336ms，前端
// （frontend/src/lib/settingsLoadRetry.ts）400/1200ms 退避重试已覆盖该量级。
// 若未来锁窗口量级变化（单段秒级）要重启此方案，前置：①全部 Set* 与外部
// 变更路径的失效审计（逐项配测试，验收矩阵式）；②缓存命中路径必须可观测
// （hit/stale 标记，不得吞掉本函数与 stage 打点）；③staleness 设 TTL 上限，
// 超限宁可慢读。
func (a *App) Settings() SettingsView {
	// 任务 739：设置面板此前在这条链路上零日志——「点了设置但一直加载中」时
	// 无法从 desktop.log 区分「前端没发请求」还是「后端慢」。现在每次读取都
	// 落一条耗时记录（含 err 提前返回），配合前端「点击即发」预取，下一例
	// 可直接判读：点击后 <1s 有本行=请求已到后端且健康，问题在前端渲染侧。
	started := time.Now()
	defer func() {
		slog.Info("desktop: settings view loaded", "ms", time.Since(started).Milliseconds())
	}()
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
	defaultEffortLevels, defaultEffortFold := desktopDefaultModelEffortDomain(cfg)
	subEffortLevels, subEffortFold, subEffortApplies := desktopSubagentEffortDomain(cfg, "", cfg.Agent.SubagentEffort)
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
		// 任务 959 ①: transcript table re-flow readback (two-view lesson).
		ExperimentalTableWrap: cfg.Desktop.ExperimentalTableWrap,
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
		// Task 385a: lab 回答风格 gate + persisted output_style readback.
		// tl1901: CDP debug-port switch readback rides the same block (ships
		// off; the Local-server section renders the stored value verbatim).
		ExperimentalCDPDebugPort:  cfg.Desktop.ExperimentalCDPDebugPort,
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
		// 任务 1069：模型提前结束判定器续轮提醒 readback。
		StalledIntentNudge: cfg.Agent.StalledIntentNudge,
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
		// tl1544: 运行中编辑回溯重发 lab switch readback.
		ExperimentalEditResend: cfg.Agent.ExperimentalEditResend,
		// tl1718: composer tools fold lab switch readback.
		ExperimentalComposerToolsFold: cfg.Desktop.ExperimentalComposerToolsFold,
		// 任务 1070: Standard 流续跑总闸 readback.
		StandardContinuation: cfg.Agent.StandardContinuation,
		// tl 1105: 中断自动续轮 readback.
		InterruptedAutoResume: cfg.Agent.InterruptedAutoResume,
		// Task 979: capability-group disclosure lab switch readback (953/954/955 shared).
		ExperimentalCapabilityGroups: cfg.Agent.ExperimentalCapabilityGroups,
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
		SessionCollabHopLimit:          cfg.Desktop.SessionCollabHopLimit,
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
		ExperimentalMimoTts:       cfg.Desktop.ExperimentalMimoTts,
		ExperimentalLocalServer:   cfg.Desktop.ExperimentalLocalServer,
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

// applyConfigChange mutates the user-global config and rebuilds the controller so
// the change takes effect this session. Desktop settings such as providers and
// keys are account-level, not per-project: writing them to the global config
// rather than the cwd's reasonix.toml is what lets them survive a workspace switch.
func (a *App) applyConfigChange(mutate func(*config.Config) error) error {
	_, err := a.applyConfigChangeWithWarning("settings", mutate)
	return err
}

// applySkillConfigChange edits the config file that owns the selected [skills]
// field. Project skill settings shadow the global setting at runtime, so
// writing only the user config would make the UI appear to save while the
// active project continued using its old value.
func (a *App) applySkillConfigChange(field, setting string, mutate func(*config.Config) error) error {
	return a.applySkillConfigChangeForFields([]string{field}, setting, mutate)
}

func (a *App) applySkillConfigChangeForFields(fields []string, setting string, mutate func(*config.Config) error) error {
	workspaceRoot := a.activeWorkspaceRoot()
	projectPath := config.SourcePathForRoot(workspaceRoot)
	projectOwned := strings.TrimSpace(projectPath) != "" && !config.IsUserConfigPath(projectPath)
	if projectOwned {
		projectOwned = slices.ContainsFunc(fields, func(field string) bool {
			return config.ConfigFileDefinesSkillKey(projectPath, field)
		})
	}
	if !projectOwned {
		return a.applyConfigChange(mutate)
	}
	if err := a.ensureActiveTabRebuildAllowed(setting); err != nil {
		return err
	}
	if err := func() error {
		unlock, err := config.LockConfigFileEdits(projectPath)
		if err != nil {
			return err
		}
		defer unlock()
		cfg, err := config.LoadForEditWithoutCredentialsReadOnlyStrict(projectPath)
		if err != nil {
			return err
		}
		if err := mutate(cfg); err != nil {
			return err
		}
		for _, field := range fields {
			if err := cfg.KeepProjectSkillKey(field); err != nil {
				return err
			}
		}
		return cfg.SaveTo(projectPath)
	}(); err != nil {
		return err
	}
	if err := a.rebuildSetting(setting); err != nil {
		// Same post-save downgrade as applyConfigChangeWithSave (task 382):
		// the project-side save already landed, so a refresh failure warns
		// instead of bouncing the form back.
		if _, ok := a.downgradePostSaveRebuildFailure(setting, err); ok {
			return nil
		}
		return err
	}
	return nil
}

func (a *App) applyConfigChangeWithWarning(setting string, mutate func(*config.Config) error) (string, error) {
	return a.applyConfigChangeWithSave(setting, mutate, func(c *config.Config, path string) error { return c.SaveTo(path) })
}

func (a *App) applyConfigChangeWithSave(setting string, mutate func(*config.Config) error, save func(*config.Config, string) error) (string, error) {
	if err := a.ensureActiveTabRebuildAllowed(setting); err != nil {
		return "", err
	}
	if err := func() error {
		// Serialize the load-modify-save against other in-process config editors
		// (bot auto-session persistence, applyConfigOnly) so neither drops the
		// other's fields. rebuild() runs after unlocking — it does slow work and
		// must not hold the config edit lock.
		unlock := config.LockUserConfigEdits()
		defer unlock()
		cfg, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		if err := mutate(cfg); err != nil {
			return err
		}
		return save(cfg, path)
	}(); err != nil {
		return "", err
	}
	if err := a.rebuildSetting(setting); err != nil {
		if warning, ok := a.downgradePostSaveRebuildFailure(setting, err); ok {
			a.refreshActiveTabMetaExtras()
			return warning, nil
		}
		a.refreshActiveTabMetaExtras()
		return "", err
	}
	a.refreshActiveTabMetaExtras()
	return "", nil
}

// downgradePostSaveRebuildFailure classifies a rebuild failure that happened
// AFTER the config already landed on disk (task 382, 374fix 方案 B泛化). The
// save stands in every case, so the UI must not bounce back as if the write
// failed — that is the 「保存成功但 UI 假失败」 pattern. Three recovery paths:
//
//   - session lease held elsewhere → the deferred-rebuild loop replays the
//     refresh once the holder releases it (existing behavior, unchanged);
//   - the active turn started mid-save (rebuildBusyError) → queue the same
//     loop, which keeps waiting while the turn runs — never kill a turn;
//   - any other build failure → the old runtime keeps running; say so and
//     hand the user the restart path (the save is already durable).
//
// Every branch surfaces the warning as a tab notice (warnForTab), so the
// message is visible even for setters whose wails signature returns only
// error. Returns downgraded=false only for err==nil.
func (a *App) downgradePostSaveRebuildFailure(setting string, err error) (string, bool) {
	if err == nil {
		return "", false
	}
	if warning, ok := a.deferredRebuildWarning(setting, err); ok {
		return warning, true
	}
	if tab := a.activeTab(); tab != nil {
		var busy *rebuildBusyError
		if errors.As(err, &busy) {
			a.scheduleDeferredRebuild(tab.ID, setting)
			warning := fmt.Sprintf("%s saved; it will apply when the current turn finishes", setting)
			a.warnForTab(tab.ID, warning)
			return warning, true
		}
	}
	// err 链可引入 provider 回显文本，日志与 UI 文案边界统一脱敏（418 同一纪律；
	// codeql[go/clear-text-logging]）。
	slog.Warn("desktop: settings rebuild failed after save", "setting", setting, "err", secrets.RedactError(err))
	warning := fmt.Sprintf("%s saved, but the current session could not refresh: %s — restart the desktop to apply", setting, secrets.RedactError(err))
	if tab := a.activeTab(); tab != nil {
		a.warnForTab(tab.ID, warning)
	}
	return warning, true
}

// refreshActiveTabMetaExtras invalidates the cached model capability snapshot
// after a settings rebuild. In particular, changing Agent.VisionModel should
// immediately suppress the text-only image warning in the composer instead of
// waiting for the normal metadata cache TTL.
func (a *App) refreshActiveTabMetaExtras() {
	if tab := a.activeTab(); tab != nil {
		a.scheduleTabMetaExtrasRefresh(tab.ID)
	}
}

func (a *App) applyConfigOnly(mutate func(*config.Config) error) error {
	unlock := config.LockUserConfigEdits()
	defer unlock()
	cfg, path, err := a.loadDesktopUserConfigForEdit()
	if err != nil {
		return err
	}
	if err := mutate(cfg); err != nil {
		return err
	}
	return cfg.SaveTo(path)
}

func (a *App) ensureActiveTabRebuildAllowed(setting string) error {
	tab := a.activeTab()
	if tab == nil {
		if a.ctx == nil {
			return nil
		}
		return fmt.Errorf("no active tab")
	}
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), setting); err != nil {
		return err
	}
	return nil
}

func (a *App) ensureLiveControllersRuntimeMutationAllowed(setting string) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.tabs {
		if tab == nil {
			continue
		}
		if err := rebuildControllerActiveWorkErrorFor(tab.Ctrl, setting); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) deferredRebuildWarning(setting string, err error) (string, bool) {
	return a.deferredRebuildWarningForTab(setting, err, a.activeTab())
}

func (a *App) deferredRebuildWarningForTab(setting string, err error, tab *WorkspaceTab) (string, bool) {
	if err == nil || !errors.Is(err, agent.ErrSessionLeaseHeld) {
		return "", false
	}
	setting = strings.TrimSpace(setting)
	if setting == "" {
		setting = "settings"
	}
	userErr := userFacingSessionLeaseError(setting, err)
	warning := fmt.Sprintf("%s saved, but the current session could not refresh yet: %s", setting, userErr.Error())
	// codeql[go/clear-text-logging] the flagged chain only carries the provider
	// env-var NAME from config validation errors, never the key value;
	// RedactError also strips any provider-echoed key text.
	slog.Warn("desktop: deferred settings rebuild", "setting", setting, "err", secrets.RedactError(err))
	// Bind both the warning and the retry to the tab whose refresh failed, so a
	// tab switch or a multi-tab mutation cannot misroute either one.
	if tab != nil {
		a.warnForTab(tab.ID, warning)
		a.scheduleDeferredRebuild(tab.ID, setting)
	}
	return warning, true
}

// loadDesktopUserConfigForEdit loads the user config for a write path. Pending
// legacy migrations are assembled in memory and reach disk through the locked
// user-config save, never by rewriting a project file as a side effect.
//
// Contract: the caller must already hold config.LockUserConfigEdits() across
// its whole load→mutate→SaveTo cycle, so the migration write-back cannot race
// other in-process config editors. This helper must never acquire that lock
// itself: applyConfigChange/applyConfigOnly (and every other caller) invoke it
// with the lock held, so an inner acquire would self-deadlock. Read-only
// callers must use loadDesktopUserConfigForView (or its WithCredentials
// variant), which never writes to disk.
func (a *App) loadDesktopUserConfigForEdit() (*config.Config, string, error) {
	return a.loadDesktopUserConfigForEditForRoot(a.activeWorkspaceRoot())
}

func (a *App) loadDesktopUserConfigForEditForRoot(root string) (*config.Config, string, error) {
	userPath := config.UserConfigPath()
	if userPath == "" {
		return nil, "", fmt.Errorf("cannot resolve user config directory")
	}
	if _, err := os.Stat(userPath); err == nil {
		cfg, err := config.LoadForEditReadOnlyStrict(userPath)
		if err != nil {
			return nil, "", err
		}
		if err := settingsview.NormalizeLegacyDesktopProviderAccessForSettings(cfg, userPath); err != nil {
			return nil, "", err
		}
		if err := a.migrateLegacyBotConfigToUserForRoot(root, cfg, userPath); err != nil {
			return nil, "", err
		}
		return cfg, userPath, nil
	}
	cfg, err := config.LoadForEditReadOnlyStrict(userPath)
	if err != nil {
		return nil, "", err
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || settingsview.SameConfigPath(legacyPath, userPath) {
		if err := settingsview.NormalizeLegacyDesktopProviderAccessForSettings(cfg, userPath); err != nil {
			return nil, "", err
		}
		return cfg, userPath, nil
	}
	legacyCfg, err := config.LoadForEditReadOnlyStrict(legacyPath)
	if err != nil {
		return nil, "", err
	}
	settingsview.NormalizeLegacyDesktopProviderAccessInMemory(legacyCfg, legacyPath)
	legacyCfg.ConfigVersion = config.Default().ConfigVersion
	if err := settingsview.MigrateLegacyBotConfigToUser(cfg, legacyCfg, userPath); err != nil {
		return nil, "", err
	}
	return legacyCfg, userPath, nil
}

// loadDesktopUserConfigForView loads the user config for read-only callers.
// Contract: it never writes to disk, so it is safe without
// config.LockUserConfigEdits(). Legacy migrations (provider-access normalize,
// legacy bot-config merge) are applied to the returned copy in memory only;
// the on-disk file migrates the first time a locked write path runs
// loadDesktopUserConfigForEdit. Credentials (Reasonix global .env) are not
// loaded; callers that hand the config to a runtime resolving secrets from the
// process env must use loadDesktopUserConfigForViewWithCredentials.
func (a *App) loadDesktopUserConfigForView() (*config.Config, string, error) {
	return a.loadDesktopUserConfigForViewForRoot(a.activeWorkspaceRoot())
}

func (a *App) loadDesktopUserConfigForViewForRoot(root string) (*config.Config, string, error) {
	return a.loadDesktopUserConfigReadOnlyForRoot(root, config.LoadForEditWithoutCredentialsReadOnlyStrict)
}

// loadDesktopUserConfigForViewWithCredentials is loadDesktopUserConfigForView
// plus credential resolution: like config.LoadForEdit it loads Reasonix's
// global .env into the process env. Use it for read-only loads whose result
// feeds a runtime that resolves env-based secrets — the bot runtime
// (app-secret/control-token envs) and MCP server connects. It still never
// writes to disk.
func (a *App) loadDesktopUserConfigForViewWithCredentials() (*config.Config, string, error) {
	return a.loadDesktopUserConfigForViewWithCredentialsForRoot(a.activeWorkspaceRoot())
}

func (a *App) loadDesktopUserConfigForViewWithCredentialsForRoot(root string) (*config.Config, string, error) {
	return a.loadDesktopUserConfigReadOnlyForRoot(root, config.LoadForEditReadOnlyStrict)
}

// loadDesktopUserConfigReadOnlyForRoot is the shared pure-read loader behind
// the View variants: same shape as loadDesktopUserConfigForEdit, but every
// legacy migration stays in memory (zero SaveTo) and resolves from root.
func (a *App) loadDesktopUserConfigReadOnlyForRoot(root string, load func(string) (*config.Config, error)) (*config.Config, string, error) {
	userPath := config.UserConfigPath()
	if userPath == "" {
		return nil, "", fmt.Errorf("cannot resolve user config directory")
	}
	if _, err := os.Stat(userPath); err == nil {
		cfg, err := load(userPath)
		if err != nil {
			return nil, "", err
		}
		settingsview.NormalizeLegacyDesktopProviderAccessInMemory(cfg, userPath)
		legacyPath := config.SourcePathForRoot(root)
		if legacyPath != "" && !settingsview.SameConfigPath(legacyPath, userPath) {
			legacyCfg, err := load(legacyPath)
			if err != nil {
				return nil, "", err
			}
			settingsview.MergeLegacyBotConfigInMemory(cfg, legacyCfg)
		}
		return cfg, userPath, nil
	}
	cfg, err := load(userPath)
	if err != nil {
		return nil, "", err
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || settingsview.SameConfigPath(legacyPath, userPath) {
		settingsview.NormalizeLegacyDesktopProviderAccessInMemory(cfg, userPath)
		return cfg, userPath, nil
	}
	// The user config does not exist yet: serve the legacy config as the view.
	// It already carries any legacy bot config, so no merge is needed; the
	// write path creates the migrated user file later.
	legacyCfg, err := load(legacyPath)
	if err != nil {
		return nil, "", err
	}
	settingsview.NormalizeLegacyDesktopProviderAccessInMemory(legacyCfg, legacyPath)
	legacyCfg.ConfigVersion = config.Default().ConfigVersion
	return legacyCfg, userPath, nil
}

// migrateLegacyBotConfigToUserForRoot is the write-path legacy bot-config
// migration against an explicit workspace's legacy config file. Callers must
// hold config.LockUserConfigEdits() (see loadDesktopUserConfigForEdit).
func (a *App) migrateLegacyBotConfigToUserForRoot(root string, userCfg *config.Config, userPath string) error {
	if userCfg == nil {
		return nil
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || settingsview.SameConfigPath(legacyPath, userPath) {
		return nil
	}
	legacyCfg, err := config.LoadForEditReadOnlyStrict(legacyPath)
	if err != nil {
		return err
	}
	return settingsview.MigrateLegacyBotConfigToUser(userCfg, legacyCfg, userPath)
}

// tl1500 刀①: snapshot read. This is the root step of loadDesktopUserConfigForView
// — the lock taken HERE sits before config parsing on every settings/usage
// read (诊断报告 §2.1 的车队点), so under a write-lock holder it must answer
// from the binding snapshot instead of queueing: fresh (uncontended) keeps the
// old semantics verbatim — activeTab + reconcile + live-field read; stale
// serves the snapshot root without the reconcile (which would take a.Mu again).
func (a *App) activeWorkspaceRoot() string {
	snap, fresh := a.bindingSnapshotNow()
	if snap != nil && snap.present && snap.tab != nil {
		if fresh {
			a.reconcileTabWithPinnedSessionMeta(snap.tab)
			// Lock-free field read: the uncontended pattern this function always
			// had (reconcile publishes binding updates under a.Mu, the read here
			// mirrors the pre-existing post-reconcile read).
			if root := strings.TrimSpace(snap.tab.WorkspaceRoot); root != "" {
				return root
			}
			return "."
		}
		if snap.root != "" {
			return snap.root
		}
	}
	return "."
}

// rebuild builds a replacement controller from the (just-changed) config and
// swaps it in only after the target session lease is available. The old
// controller stays usable if the rebuild fails.
func (a *App) rebuild() error {
	return a.rebuildSetting("settings")
}

func (a *App) rebuildSetting(setting string) error {
	if a.ctx == nil {
		return nil
	}
	// Serialize with SetModelForTab and the deferred-rebuild retry loop: two
	// concurrent build+swap sequences on the same tab leak the first-swapped
	// controller and double-close the old one.
	a.runtimeRebuildMu.Lock()
	err := a.rebuildSettingLocked(setting)
	a.runtimeRebuildMu.Unlock()
	return err
}

// rebuildSettingLocked is rebuildSetting's body; callers must already hold
// runtimeRebuildMu. The deferred-rebuild retry loop calls this directly because
// it takes the lock across its lease probe.
func (a *App) rebuildSettingLocked(setting string) error {
	if a.ctx == nil {
		return nil
	}
	tab := a.activeTab()
	if tab == nil {
		return fmt.Errorf("no active tab")
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	return a.rebuildSettingTurnLocked(setting, tab, false, false)
}

// rebuildSettingTurnLocked is rebuildSettingLocked's body; callers must hold
// runtimeRebuildMu and the passed tab's turnStartMu. admissionHeld is true for
// MCP lifecycle callers that also hold runtimeAdmissionMu's write side.
// reload selects the stage-3b runtime-reload build path (boot.Rebuild migrates
// the session) instead of the legacy boot.Build + manual migration; everything
// else — active-work guards, workspace prep, lease moves, swap, close-after-
// swap, fence — is shared.
func (a *App) rebuildSettingTurnLocked(setting string, tab *WorkspaceTab, admissionHeld bool, reload bool) error {
	return a.rebuildSettingTurnLockedWithModel(setting, tab, "", admissionHeld, reload)
}

// rebuildSettingTurnLockedWithModel optionally builds the replacement for a
// target model without changing tab.Model before the swap. Provider removal
// uses this to remain failure-atomic: a failed fallback build leaves both the
// old controller and its visible model identity untouched.
func (a *App) rebuildSettingTurnLockedWithModel(setting string, tab *WorkspaceTab, modelOverride string, admissionHeld bool, reload bool) error {
	if a.ctx == nil {
		return nil
	}
	pendingSequence := a.deferredRebuildSequence(tab.ID)
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), setting); err != nil {
		return err
	}
	if !admissionHeld {
		if err := a.ensureTabControllerWorkspace(tab); err != nil {
			return err
		}
	}
	prevPath := a.reconciledSessionPathForTab(tab)
	if prevPath == "" {
		prevPath = a.currentSessionPathFor(tab)
	}
	if a.controllerForTab(tab) == nil && prevPath != "" && a.attachExistingSessionRuntime(tab, prevPath, a.ctx) {
		prevPath = a.reconciledSessionPathForTab(tab)
		if prevPath == "" {
			prevPath = a.currentSessionPathFor(tab)
		}
	}
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), setting); err != nil {
		return err
	}

	var carried []provider.Message
	oldCtrl := a.controllerForTab(tab)
	if oldCtrl != nil {
		if prevPath == "" {
			prevPath = oldCtrl.SessionPath()
		}
		if err := a.snapshotSettingsRebuildSource(tab, oldCtrl, prevPath, setting); err != nil {
			return err
		}
		prevPath = sessionPathAfterSnapshot(oldCtrl, prevPath)
		carried = oldCtrl.History()
	}
	snap := a.tabRuntimeSnapshot(tab)
	runtime := snap.NormalizedRuntime()
	model := snap.Model
	if override := strings.TrimSpace(modelOverride); override != "" {
		model = override
	}
	if cfg, err := config.LoadForRoot(snap.WorkspaceRoot); err == nil {
		if setting == "saved model settings" {
			model, err = resolveModelSettingsRuntime(cfg, model)
			if err != nil {
				return err
			}
		} else {
			if resolved, fallback, ok := cfg.ResolveModelWithFallback(model); ok {
				if fallback && strings.TrimSpace(model) != "" {
					a.noticeForTab(tab.ID, fmt.Sprintf("model %q is no longer available; switched to %s", model, resolved))
				}
				model = resolved
			}
		}
	}
	ctrl, restoredRuntime, path, err := a.buildSettingReplacementController(tab, snap, runtime, model, prevPath, setting, oldCtrl, carried, reload)
	if err != nil {
		if oldCtrl == nil {
			a.mu.Lock()
			leaseHeld, save := a.markTabStartupFailureLocked(tab, err, keepStartupRestore)
			a.mu.Unlock()
			a.writeTabsSaveRequest(save)
			if leaseHeld {
				a.scheduleDeferredStartupBuild(tab.ID)
			}
			a.emitReady(a.ctx)
		}
		return err
	}
	if err := validateModelSettingsReplacement(ctrl, oldCtrl); err != nil {
		return err
	}
	if err := a.runRebindCandidateHook("settings_before_authority"); err != nil {
		ctrl.Close()
		return err
	}
	a.mu.Lock()
	if err := a.authorizeTabReplacementLocked(tab, ctrl, "rebuilding settings", "rebuilt"); err != nil {
		a.mu.Unlock()
		ctrl.Close()
		tab.ReleaseSessionLease()
		return err
	}
	tab.Ctrl = ctrl
	tab.ModelApplication.Failure = nil
	tab.Model = model
	tab.Label = ctrl.Label()
	applyNormalizedRuntimeToTabLocked(tab, restoredRuntime)
	clearTabStartupError(tab)
	tab.Ready = true
	// Supersede any in-flight startup build: it would otherwise finish later,
	// pass its generation check, and overwrite the controller just installed.
	a.supersedeTabBuildLocked(tab)
	a.saveTabsLocked()
	a.mu.Unlock()
	// True subgraph rebuilds reuse the same controller pointer — never Close it.
	// Task 890: a handoff-built replacement adopts the outgoing job manager
	// first, then the outgoing close keeps its background jobs running.
	if oldCtrl != nil && oldCtrl != ctrl {
		closeReplacedControllerAfterHandoff(ctrl, oldCtrl)
	}
	a.persistTabSessionPath(tab, path)
	a.clearDeferredRebuildVersion(tab.ID, pendingSequence)
	a.notifyTabRuntimeRebuilt(tab)
	a.emitReady(a.ctx)
	return nil
}

// buildSettingReplacementController builds and migrates the replacement for rebuildSettingTurnLocked, returning the controller, restored runtime, and session path it
// bound. reload=false is the legacy settings path (boot.Build plus the
// desktop's manual migration); reload=true is the stage-3b runtime reload,
// routing build and migration through boot.Rebuild so history, approval mode
// and grants, plan/goal state, and lifecycle move inside the boot layer. The
// caller owns the swap, closing the old controller after the swap, and the
// post-swap persistence.
func (a *App) buildSettingReplacementController(tab *WorkspaceTab, snap tabRuntimeSnapshot, runtime normalizedTabRuntime, model, prevPath, setting string, oldCtrl control.SessionAPI, carried []provider.Message, reload bool) (control.SessionAPI, normalizedTabRuntime, string, error) {
	opts := boot.Options{
		Model: model, RequireKey: false,
		RuntimeReload:             boot.RuntimeReload{ForceFullRebuild: reload},
		StatsSource:               "desktop",
		TaskStore:                 a.taskStore(),
		WorktreeProjectOpener:     appWorktreeProjectOpener{app: a}, // 任务128：注册为项目并开后台 tab
		OnConfigLoadWarnings:      a.configLoadWarningsHandler(),
		Sink:                      snap.Sink,
		WorkspaceRoot:             snap.WorkspaceRoot,
		SessionDir:                sessionDirForSnapshot(snap),
		EffortOverride:            cloneStringPtr(snap.Effort),
		SharedHost:                a.lookupSharedHost(snap.SharedHostKey),
		CleanupPendingReconciler:  a.reconcileDesktopCleanupPending,
		SubagentParentLive:        a.subagentParentProbeForBuild(tab),
		SessionRecoveryMeta:       a.tabSessionRecoveryMeta(tab),
		PinnedContextLoader:       pinnedContextLoader(snap.WorkspaceRoot),
		OnSessionRecovered:        a.handleTabSessionRecovered(tab),
		OnSessionTransition:       a.handleTabSessionTransition(tab),
		OnSessionPromoted:         a.handleTabSessionPromoted(tab),
		BeforeInboxDispatch:       a.beforeInboxDispatch,
		OnInboxDispatchExhausted:  a.inboxDispatchExhausted,
		OnSessionTitleChanged:     a.onSessionTitleChanged,
		OnCreateCollabSession:     a.createCollabSession,
		OnSessionStatus:           a.collabSessionStatus,
		OnSessionWorkDetail:       a.collabSessionWorkDetail,
		OnSessionInfo:             a.collabSessionInfo,
		OnSessionGroup:            a.collabSessionGroup,
		OnSessionGroupMatch:       a.collabSessionGroupMatch,
		OnSessionVersions:         a.collabSessionVersions,
		OnAdoptSessionVersion:     a.collabAdoptSessionVersion,
		OnSessionStop:             a.collabSessionStop,
		OnSessionSetModel:         a.collabSessionSetModel,
		OnSessionReopen:           a.collabSessionReopen,
		OnSessionRelease:          a.collabSessionRelease,
		OnSessionTurnStatus:       a.collabSessionTurnStatus,
		OnCascadeDelegate:         cascadeDelegateFor,
		OnCascadeSourceCapability: cascadeSourceCapabilityFor,
		OnDeleteSession:           a.deleteCollabSession,
		OnTrashList:               a.agentTrashList,
		OnTrashRestore:            a.agentTrashRestore,
		OnRegistryShellProbe:      a.resolveRegistryShell,
		OnRegistryShellTrash:      a.trashRegistryShell,
		OnRenameSession:           a.renameCollabSession,
		OnMoveTopicToGroup:        a.moveCollabTopicToGroup,
		OnManageSessions:          a.AgentManageSessions,
	}
	// Task 890: hand the outgoing controller's background-job manager and
	// write lease to the replacement — both branches below (boot.Rebuild
	// reload and legacy boot.Build) consume the same opts, and nil/nil falls
	// back to a fresh pair (pre-890 behavior).
	handoffJobs, handoffLease := jobsHandoffFrom(oldCtrl)
	opts.Jobs = handoffJobs
	opts.WorkspaceLease = handoffLease
	if reload && oldCtrl != nil {
		old, ok := oldCtrl.(*control.Controller)
		if !ok {
			return nil, normalizedTabRuntime{}, "", fmt.Errorf("reload runtime: controller does not support model snapshots")
		}
		res, err := rebuildTabRuntime(a, tab, old, opts)
		if err != nil {
			return nil, normalizedTabRuntime{}, "", err
		}
		ctrl := res.Controller
		a.bindControllerDisplayRecorder(ctrl)
		// boot.Rebuild migrated history (same session file, fresh system
		// prompt spliced), approval mode and grants, plan/goal state, and
		// lifecycle. The interactive approval gate and the plan/yolo tab
		// mode are desktop wiring Rebuild deliberately leaves out — the
		// mode re-apply also restores yolo, which Rebuild does not carry.
		ctrl.EnableInteractiveApproval()
		applyTabModeToController(ctrl, runtime.TabMode())
		// Same path Rebuild pinned internally (identical inputs), recomputed
		// for the lease move and the post-swap persistence.
		path := agent.ContinueSessionPath(prevPath, ctrl.SessionDir(), ctrl.Label())
		if err := a.ensureTabSessionLeaseForRebuild(tab, path, setting); err != nil {
			ctrl.Close()
			return nil, normalizedTabRuntime{}, "", err
		}
		restoredRuntime, err := normalizeRestoredControllerRuntime(ctrl, runtime)
		if err != nil {
			ctrl.Close()
			return nil, normalizedTabRuntime{}, "", err
		}
		return ctrl, restoredRuntime, path, nil
	}
	// Same-session rebuild without the full boot.Rebuild path still must keep
	// the private temporary directory (Issue #7575).
	if old, ok := oldCtrl.(*control.Controller); ok && old != nil && opts.SessionTemp == nil {
		opts.SessionTemp = old.SessionTemp()
	}
	ctrl, err := boot.Build(a.bootContext(), opts)
	if err != nil {
		return nil, normalizedTabRuntime{}, "", err
	}
	a.bindControllerDisplayRecorder(ctrl)
	configureControllerRuntime(ctrl, oldCtrl, runtime)
	path := agent.ContinueSessionPath(prevPath, ctrl.SessionDir(), ctrl.Label())
	if err := a.ensureTabSessionLeaseForRebuild(tab, path, setting); err != nil {
		ctrl.Close()
		return nil, normalizedTabRuntime{}, "", err
	}
	restoredRuntime, err := resumeControllerRuntimeWithMessages(ctrl, carried, path, runtime)
	if err != nil {
		ctrl.Close()
		return nil, normalizedTabRuntime{}, "", err
	}
	return ctrl, restoredRuntime, path, nil
}

// runtimeReloadSettingLabel is the settings-style label used in busy/lease
// error text and notices for an explicit runtime reload.
const runtimeReloadSettingLabel = "runtime reload"

// ReloadRuntime rebuilds the tab's agent runtime in place — tools, skills,
// commands, hooks, providers, and MCP servers are re-discovered from the
// current config — while the session carries over (transcript, approval
// grants, goal/recovery state, shared plugin Host) via boot.Rebuild. Active
// work or a held lease queues exactly one reload on the deferred-rebuild
// loop, which runs it once the tab is idle; a failure keeps the old
// controller fully usable.
func (a *App) ReloadRuntime(tabID string) error {
	if a.ctx == nil {
		return nil
	}
	tab := a.tabByID(tabID)
	if tab == nil || tab.ID != tabID {
		return fmt.Errorf("unknown tab %q", tabID)
	}
	// Same serialization as rebuildSetting: two build+swap sequences on the
	// same tab must not interleave.
	a.runtimeRebuildMu.Lock()
	err := a.reloadRuntimeTurnLocked(tab)
	a.runtimeRebuildMu.Unlock()
	if err == nil {
		return nil
	}
	var busy *rebuildBusyError
	if errors.As(err, &busy) || errors.Is(err, agent.ErrSessionLeaseHeld) {
		// Queue exactly one reload per tab (the pending map coalesces
		// duplicates); the loop retries once the work finishes or the lease
		// clears.
		a.scheduleDeferredRebuild(tab.ID, deferredRuntimeReloadLabel)
		a.noticeForTab(tab.ID, "runtime reload queued: will run when the current work finishes")
		return nil
	}
	return err
}

// reloadRuntimeTurnLocked runs the in-place runtime reload for tab; callers
// hold runtimeRebuildMu (the deferred-rebuild retry loop also drives it).
func (a *App) reloadRuntimeTurnLocked(tab *WorkspaceTab) error {
	if a.ctx == nil {
		return nil
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	return a.rebuildSettingTurnLocked(runtimeReloadSettingLabel, tab, false, true)
}

// SetDefaultModel changes the default for NEW sessions only.
func (a *App) SetDefaultModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setDefaultModelConfig(c, ref) })
}

// SetPlannerModel sets (or, with "", clears) the two-model planner.
func (a *App) SetPlannerModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setPlannerModelConfig(c, ref) })
}

// SetGuardianModel sets (or clears) the reviewer model used to guard an autopilot
// run: it answers approval prompts nobody is there for, and screens risky actions
// before they reach a human. Empty falls back to the conversation model.
func (a *App) SetGuardianModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setGuardianModelConfig(c, ref) })
}

// SetVisionModel sets (or clears) the optional image-understanding fallback.
func (a *App) SetVisionModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setVisionModelConfig(c, ref) })
}

// SetSubagentModel sets (or clears) the default model used by subagent entry points.
func (a *App) SetSubagentModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentModelConfig(c, ref) })
}

// SetSubagentEffort sets (or clears) the default effort used by subagent entry points.
func (a *App) SetSubagentEffort(level string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentEffortConfig(c, level) })
}

// SetSubagentProfileModel sets (or clears) a per-name model override for a
// subagent — the only way to influence a built-in subagent's model in the
// Subagents settings page, since built-ins have no editable frontmatter file
// to carry a `model:` line. Writes into the same cfg.Agent.SubagentModels map
// internal/boot's subagentModelRef already reads at dispatch time. Set and
// clear both sweep the underscore/hyphen alias keys so a legacy alias entry
// can neither shadow the new value nor survive a clear.
func (a *App) SetSubagentProfileModel(name, ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentProfileModelConfig(c, name, ref) })
}

// SetSubagentProfileEffort sets (or clears) a per-name effort override. See
// SetSubagentProfileModel.
func (a *App) SetSubagentProfileEffort(name, level string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentProfileEffortConfig(c, name, level) })
}

// SetMaxSubagentDepth controls whether first-layer subagents may delegate once more.
func (a *App) SetMaxSubagentDepth(depth int) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setMaxSubagentDepthConfig(c, depth) })
}

// SetMaxSubagentConcurrency sets the session-wide sub-agent concurrency cap (1–32).
func (a *App) SetMaxSubagentConcurrency(n int) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setMaxSubagentConcurrencyConfig(c, n) })
}

// SetMaxParallelWriters sets the concurrent writer cap (1–32, ≤ total concurrency).
func (a *App) SetMaxParallelWriters(n int) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setMaxParallelWritersConfig(c, n) })
}

// SetAutoPlan is retained for older frontend bundles. Automatic plan mode is
// retired, so "off" is an idempotent compatibility call and enabling it is
// rejected without mutating user configuration or live controllers.
func (a *App) SetAutoPlan(mode string) error {
	return config.Default().SetAutoPlan(mode)
}

// SetDefaultToolApprovalMode updates the global Ask/Auto/YOLO default used only
// for newly-created desktop sessions. Existing tabs keep their persisted mode.
func (a *App) SetDefaultToolApprovalMode(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetDesktopDefaultToolApprovalMode(mode)
	})
}

// tl1741：SetDesktopAutopilot（新会话 autopilot 偏好三键 setter）随撤开关
// 退役——新会话恒默认 unattended（护栏：无有效 max_runtime 仍拒绝降级为关）；
// AutopilotMaxRuntime / AutopilotApprovalGrace 护栏键保留，config 手写可调。

// SetDesktopAutopilotAskTimeout configures the task-477 ask-timeout
// sub-option for newly-created desktop sessions. Off (the default) keeps the
// task-109 B4 terminal stop on the built-in 10-minute wait; on answers a
// timed-out high-risk ask with a refusal after `seconds` (1..3600, 0 = the
// built-in 15s) and lets the run continue. Existing tabs keep their persisted
// mode, exactly like the rest of the autopilot dials.
func (a *App) SetDesktopAutopilotAskTimeout(enabled bool, seconds int) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		if err := c.SetExperimentalAutopilotAskTimeout(enabled); err != nil {
			return err
		}
		if enabled && seconds != 0 {
			return c.SetAutopilotAskWaitSeconds(seconds)
		}
		return nil
	})
}

// SetDesktopAutopilotAskAutoContinue configures the task-544 ask
// auto-continue sub-option for newly-created desktop sessions. Off (the
// default) keeps the idle stop after an answered ask byte-for-byte; on resumes
// a turn that stopped right after the answer with exactly one host
// continuation turn carrying the recorded decision. It is independent of the
// task-477 timeout pair, and existing tabs keep their persisted mode, exactly
// like the rest of the autopilot dials.
func (a *App) SetDesktopAutopilotAskAutoContinue(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalAutopilotAskAutoContinue(enabled)
	})
}

// 任务 1084：高风险操作授权清单（5 checkbox）+ ask 轮次上限。授权两级由硬
// 到软：①实验室勾选（最硬）②决策模式条目（次硬）；记忆不算授权源。默认
// 全不勾 = 出厂五类全要问（保守）；勾选 = 该类高风险动作免 ask 直接执行。

// SetAuthorizeOutboundSend 勾选/取消「对外发送」授权。
func (a *App) SetAuthorizeOutboundSend(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeOutboundSend(enabled)
	})
}

// SetAuthorizeDataMigrationDelete 勾选/取消「数据迁移与删除」授权。
func (a *App) SetAuthorizeDataMigrationDelete(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeDataMigrationDelete(enabled)
	})
}

// SetAuthorizeDestructiveChange 勾选/取消「破坏性变更」授权。
func (a *App) SetAuthorizeDestructiveChange(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeDestructiveChange(enabled)
	})
}

// SetAuthorizeNewTechRoute 勾选/取消「新技术路线选择」授权。
func (a *App) SetAuthorizeNewTechRoute(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeNewTechRoute(enabled)
	})
}

// SetAuthorizePaidQuotaAlloc 勾选/取消「付费额度分配」授权。
func (a *App) SetAuthorizePaidQuotaAlloc(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizePaidQuotaAlloc(enabled)
	})
}

// SetExperimentalAskRoundLimit 开关 ask 轮次上限实验功能。
func (a *App) SetExperimentalAskRoundLimit(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalAskRoundLimit(enabled)
	})
}

// SetAskRoundLimit 设置 ask 轮次上限数值（0=无限制，有效值 0 或 2..100；1 非法）。
func (a *App) SetAskRoundLimit(limit int) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAskRoundLimit(limit)
	})
}

// SetDefaultAutoRecoveryCheckpoint is retained as a no-op Wails surface for
// older generated frontends. Auto Guard is always built into Auto.
func (a *App) SetDefaultAutoRecoveryCheckpoint(_ bool) error { return nil }

// RenameProviderConnections updates display metadata only; route identities and
// other settings are read from the latest configuration under the edit lock.
func (a *App) RenameProviderConnections(names []string, displayName string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return settingsview.RenameProviderConnections(c, names, displayName) })
}

// SaveProvider adds or updates a provider. Enabled models are persisted through
// `models` even when only one model is selected, while `model` remains populated
// in-memory for validation/back-compat. The shared key/endpoint live on the entry.
func (a *App) SaveProvider(p ProviderView) error {
	return a.applyModelConfigChange(func(c *config.Config) error {
		return settingsview.SaveProviderConfig(c, p)
	})
}

// SetProviderWebSearch updates every provider represented by one Settings
// access card in a single config transaction. Legacy DeepSeek aliases can
// remain separate when their custom transport fields differ, so changing only
// the first profile would leave the grouped control in a contradictory state.
func (a *App) SetProviderWebSearch(names []string, enabled bool) error {
	return a.applyModelConfigChange(func(c *config.Config) error {
		return settingsview.SetProviderWebSearchConfig(c, names, enabled)
	})
}

// SaveProviderModelCatalogs applies only model-catalog fields. Each update is
// compared against the provider snapshot that launched discovery while the
// config edit lock is held, so an older async completion cannot overwrite newer
// provider edits. Stale updates are skipped rather than treated as failures.
func (a *App) SaveProviderModelCatalogs(updates []ProviderModelCatalogUpdate) ([]string, error) {
	if len(updates) == 0 {
		return []string{}, nil
	}
	applied := make([]string, 0, len(updates))
	if err := func() error {
		unlock := config.LockUserConfigEdits()
		defer unlock()
		cfg, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		observedCredentialsRevision := settingsview.ProviderCredentialsRevision()
		if a.providerCatalogBeforeCredentialLockHook != nil {
			a.providerCatalogBeforeCredentialLockHook(observedCredentialsRevision)
		}
		unlockCredentials, err := config.LockUserCredentialEdits()
		if err != nil {
			return err
		}
		defer unlockCredentials()
		// Re-read while holding the same lock as every Reasonix credential
		// writer, then keep that lock through the config commit. A rotation that
		// won the race therefore invalidates the request fingerprint.
		credentialsRevision := settingsview.ProviderCredentialsRevision()
		baseline := cfg.ModelSettingsBaseline()
		for _, update := range updates {
			changed, err := settingsview.ApplyProviderModelCatalogUpdate(cfg, update, credentialsRevision)
			if err != nil {
				return err
			}
			if changed {
				applied = append(applied, strings.TrimSpace(update.Name))
			}
		}
		if len(applied) == 0 {
			return nil
		}
		return cfg.SaveModelSettingsTo(path, baseline)
	}(); err != nil {
		return []string{}, err
	}
	if len(applied) == 0 {
		return applied, nil
	}
	a.modelSettingsSaved("provider model catalogs")
	return applied, nil
}

// SaveProviderWithKey saves a custom provider and its credential as one settings
// transaction, then rebuilds once after both are visible to the runtime.
func (a *App) SaveProviderWithKey(p ProviderView, key string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider", func(c *config.Config) error {
		if err := settingsview.SaveProviderConfig(c, p); err != nil {
			return err
		}
		env, err := c.StageModelCredentialLocked(key)
		if err != nil {
			return err
		}
		for i := range c.Providers {
			if c.Providers[i].Name == p.Name {
				c.Providers[i].APIKeyEnv = env
			}
		}
		return nil
	})
}

// UpgradeDeepSeekProviderAccess applies the explicit Settings action for an
// official legacy OpenAI entry. The config package performs a narrow raw-TOML
// edit so unrelated and future fields are not lost to a full config render.
func (a *App) UpgradeDeepSeekProviderAccess(name string) (string, error) {
	changed, err := config.UpgradeDeepSeekProviderProtocolUserConfig(name)
	if err != nil {
		return "", err
	}
	if !changed {
		return "", fmt.Errorf("DeepSeek provider %q is not eligible for the recommended protocol upgrade", name)
	}
	a.modelSettingsSaved("DeepSeek provider protocol")
	return "", nil
}

// AddProviderPresetAccess installs one editable custom-provider preset. Unlike
// official built-ins, these entries are saved as normal providers so users can
// tweak endpoints, model lists, and capability overrides after the one-click
// setup path.
func (a *App) AddProviderPresetAccess(id, key string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider access", func(c *config.Config) error { return settingsview.AddProviderPresetConfig(c, id, key) })
}

// ResetProviderPresetAccess intentionally overwrites same-name provider entries
// with the curated preset template. It only mutates config; provider secrets stay
// in Reasonix home .env under whichever api_key_env the resulting preset uses.
func (a *App) ResetProviderPresetAccess(id string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return settingsview.ResetProviderPresetConfig(c, id) })
}

// FetchProviderModels probes the provider's OpenAI-compatible model-list
// endpoint and returns the available model IDs. This is a settings-only helper:
// it never touches chat request serialization or provider-visible prompt data.
// The probe rides the configured network proxy so a broken proxy path fails
// here, at setup time, instead of succeeding and stalling chat later (#9560).
func (a *App) FetchProviderModelCatalog(p ProviderView) ([]ProviderModelCapabilityView, error) {
	return a.FetchProviderModelCatalogDraft(p, "")
}

// FetchProviderModels is the legacy ID-only wrapper retained for older
// frontends and callers.
func (a *App) FetchProviderModels(p ProviderView) ([]string, error) {
	catalog, err := a.FetchProviderModelCatalog(p)
	if err != nil {
		return []string{}, err
	}
	models := make([]string, 0, len(catalog))
	for _, model := range catalog {
		models = append(models, model.Model)
	}
	return settingsview.NonNil(settingsview.ChatProviderModels(models)), nil
}

// networkProxySpecForRoot resolves the effective proxy policy chat requests use
// for this workspace. The load includes project reasonix.toml and project .env
// expansion but never pins provider credentials into the process environment.
// A missing or unreadable config falls back to the default policy rather than
// blocking model discovery.
func (a *App) networkProxySpecForRoot(root string) netclient.ProxySpec {
	cfg, err := config.LoadForRootWithoutCredentialsReadOnly(root)
	if err != nil || cfg == nil {
		return netclient.ProxySpec{}
	}
	return cfg.NetworkProxySpec()
}

// FetchAllProviderModels fetches model lists for all providers in a single
// batch. Models are fetched concurrently (up to 4 parallel requests) and
// returned as a map keyed by provider name. Errors for individual providers
// are recorded as nil entries; callers should handle missing keys.
func (a *App) FetchAllProviderModels(providers []ProviderView) map[string][]string {
	results := make(map[string][]string, len(providers))
	var mu sync.Mutex
	g, ctx := errgroup.WithContext(a.reqCtx())
	g.SetLimit(4)
	root := a.activeWorkspaceRoot()
	proxy := a.networkProxySpecForRoot(root)
	for i := range providers {
		p := providers[i]
		g.Go(func() error {
			e := config.ProviderEntry{
				Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, ChatURL: p.ChatURL, RequestURL: p.RequestURL,
				ModelsURL:  strings.TrimSpace(p.ModelsURL),
				APIKeyEnv:  p.APIKeyEnv,
				Headers:    p.Headers,
				AuthHeader: p.AuthHeader, NoProxy: p.NoProxy,
			}
			e.ResolveAPIKeyForRoot(root)
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			models, err := e.FetchModelsWithProxy(ctx, settingsview.WithProbeDirectHost(proxy, e.BaseURL, e.NoProxy))
			if err != nil {
				// Omit failed providers so the frontend can retry them through
				// the cached single-provider path without emitting JSON null.
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			results[p.Name] = settingsview.NonNil(settingsview.ChatProviderModels(models))
			return nil
		})
	}
	_ = g.Wait()
	return results
}

// FetchAllProviderModelCatalogs is the metadata-preserving batch companion to
// FetchAllProviderModels. Individual provider failures are omitted so callers
// can retry them through the single-provider path.
func (a *App) FetchAllProviderModelCatalogs(providers []ProviderView) map[string][]ProviderModelCapabilityView {
	results := make(map[string][]ProviderModelCapabilityView, len(providers))
	var mu sync.Mutex
	g, ctx := errgroup.WithContext(a.reqCtx())
	sem := make(chan struct{}, 4)
	for _, p := range providers {
		g.Go(func() error {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
			defer func() { <-sem }()
			catalog, err := a.FetchProviderModelCatalog(p)
			if err != nil {
				return nil
			}
			mu.Lock()
			if catalog == nil {
				catalog = []ProviderModelCapabilityView{}
			}
			results[p.Name] = catalog
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return results
}

// SetProviderKey writes a secret to Reasonix's global .env under the given
// env-var name (the one a provider's api_key_env points at) and rebuilds so it
// resolves immediately.
func (a *App) SetProviderKey(apiKeyEnv, value string) (string, error) {
	apiKeyEnv = strings.TrimSpace(apiKeyEnv)
	if apiKeyEnv == "" {
		return "", fmt.Errorf("this provider has no api_key_env set")
	}
	return a.applyModelConfigChangeWithWarning("provider key", func(c *config.Config) error {
		return settingscredentials.SetProviderCredential(c, apiKeyEnv, value, func(name string) {
			settingsview.AddProviderAccess(c, name)
		})
	})
}

// SaveProviderKey writes a provider secret without rebuilding the chat runtime.
// It is used by settings probes that need credentials only for a model-list
// request; explicit "save key" actions still call SetProviderKey.
func (a *App) SaveProviderKey(apiKeyEnv, value string) (string, error) {
	if strings.TrimSpace(apiKeyEnv) == "" {
		return "", fmt.Errorf("this provider has no api_key_env set")
	}
	return a.SetProviderKey(apiKeyEnv, value)
}

// ClearProviderKey removes a provider secret from Reasonix's global .env
// and rebuilds so the provider immediately becomes unauthenticated.
func (a *App) ClearProviderKey(apiKeyEnv string) error {
	_, err := a.SetProviderKey(apiKeyEnv, "")
	return err
}

// SetPermissionMode sets the writer-fallback mode (ask|allow|deny).
func (a *App) SetPermissionMode(mode string) error {
	return a.applyConfigChange(func(c *config.Config) error { return c.SetPermissionMode(mode) })
}

// AddPermissionRule appends a rule to the allow/ask/deny list.
func (a *App) AddPermissionRule(list, rule string) error {
	return a.applyConfigChange(func(c *config.Config) error { return c.AddPermissionRule(list, rule) })
}

// RemovePermissionRule drops a rule from the allow/ask/deny list.
func (a *App) RemovePermissionRule(list, rule string) error {
	return a.applyConfigChange(func(c *config.Config) error {
		_, err := c.RemovePermissionRule(list, rule)
		return err
	})
}

// ReloadSettings rebuilds the active controller from the current config without
// changing any config file. It lets manual config.toml edits take effect.
func (a *App) ReloadSettings() error {
	if err := a.ensureActiveTabRebuildAllowed("settings"); err != nil {
		return err
	}
	// A manual Git Bash/Bash repair changes the host filesystem without a
	// config write. The explicit reload action is the user's request to re-check
	// that environment now rather than wait for the discovery TTL.
	sandbox.InvalidateShellInventory()
	if err := a.rebuild(); err != nil {
		// The on-disk config already diverged from the runtime; retry the
		// refresh once the other window releases the session lease.
		if _, ok := a.deferredRebuildWarning("settings", err); ok {
			return nil
		}
		return err
	}
	return nil
}

// SetSandbox updates the bash sandbox mode, network egress, and workspace root.
//
// 任务 634：allowWrite 参数保留（Wails 桥签名不变）但不再持久化。此前它把
// 面板传入的列表写进用户级 config.toml 的 [sandbox] allow_write，而运行时
// 读的是 merged 配置——项目 reasonix.toml 定义该键时整表遮蔽用户级，面板
// 改动既到不了运行时，也会把项目条目静默提升进用户级（其他工作区被放大授权）。
// 项目写目录列已改走 AddAuthorizedWriteDirForTab / RemoveAuthorizedWriteDirForTab
// （scope 0）：写它声明的层级（项目文件）并热更 live 基线，会话忙时也可用。
func (a *App) SetSandbox(bash string, network bool, workspaceRoot string, allowWrite []string, shell string) error {
	_ = allowWrite
	return a.applyConfigChange(func(c *config.Config) error {
		c.Sandbox.Bash = bash
		c.Sandbox.Network = network
		c.Sandbox.WorkspaceRoot = strings.TrimSpace(workspaceRoot)
		c.Tools.Shell.Prefer = strings.TrimSpace(shell)
		return nil
	})
}

// SetOptimisticWrite toggles the optimistic-concurrency write mode (#9213).
// When enabled, path-bound file writers skip the whole-path serialization wait
// and rely on write-if-unchanged ("expected") stale-content detection instead.
//
// Task 374fix: the flag takes effect after a restart (its own hint says so),
// so persistence must not be held hostage by the active-tab rebuild — a fresh
// machine with no sessions ("no active tab") or a busy runtime used to turn a
// successful save into a bounced checkbox. The value is saved through the
// light path first; the live rebuild is then attempted once, and any failure
// degrades to a warning string (returned to the frontend, which shows it
// instead of bouncing the checkbox) — the save has already landed.
func (a *App) SetOptimisticWrite(enabled bool) (string, error) {
	if err := a.applyConfigOnly(func(c *config.Config) error {
		c.Sandbox.OptimisticWrite = enabled
		return nil
	}); err != nil {
		return "", err
	}
	if err := a.rebuildSetting("optimistic parallel writes"); err != nil {
		if warning, ok := a.deferredRebuildWarning("optimistic parallel writes", err); ok {
			return warning, nil
		}
		slog.Warn("desktop: optimistic-write rebuild deferred; the saved change takes effect after a restart",
			"enabled", enabled, "err", secrets.RedactError(err))
		return "Optimistic parallel writes saved — the change takes effect after a restart.", nil
	}
	return "", nil
}

// SetNetwork updates ordinary outbound proxy settings.
func (a *App) SetNetwork(n NetworkView) error {
	return a.applyConfigChange(func(c *config.Config) error {
		return c.SetNetwork(config.NetworkConfig{
			ProxyMode: n.ProxyMode,
			ProxyURL:  n.ProxyURL,
			NoProxy:   n.NoProxy,
			Proxy: config.NetworkProxyConfig{
				Type:     n.Proxy.Type,
				Server:   n.Proxy.Server,
				Port:     n.Proxy.Port,
				Username: n.Proxy.Username,
				Password: n.Proxy.Password,
			},
		})
	})
}

func (a *App) SetBotSettings(b BotSettingsView) error {
	err := a.applyConfigOnly(func(c *config.Config) error {
		c.Bot.Enabled = b.Enabled
		c.Bot.Model = strings.TrimSpace(b.Model)
		c.Bot.ToolApprovalMode = settingsview.NormalizeBotConnectionToolApprovalMode(b.ToolApprovalMode)
		c.Bot.MaxSteps = b.MaxSteps
		c.Bot.DebounceMs = b.DebounceMs
		c.Bot.QueueMode = strings.TrimSpace(b.QueueMode)
		c.Bot.QueueCap = b.QueueCap
		c.Bot.QueueDrop = strings.TrimSpace(b.QueueDrop)
		c.Bot.IgnoreSelfMessages = b.IgnoreSelfMessages
		c.Bot.SelfUserIDs = config.BotSelfUserIDs{
			QQ:       settingsview.TrimList(b.SelfUserIDs.QQ),
			Feishu:   settingsview.TrimList(b.SelfUserIDs.Feishu),
			Weixin:   settingsview.TrimList(b.SelfUserIDs.Weixin),
			Dingtalk: settingsview.TrimList(b.SelfUserIDs.Dingtalk),
		}
		c.Bot.Control = config.BotControlConfig{
			Enabled:  b.Control.Enabled,
			Addr:     strings.TrimSpace(b.Control.Addr),
			TokenEnv: strings.TrimSpace(b.Control.TokenEnv),
		}
		c.Bot.Pairing = config.BotPairingConfig{
			Enabled:               b.Pairing.Enabled,
			RequestTTLMinutes:     b.Pairing.RequestTTLMinutes,
			MaxPendingPerPlatform: b.Pairing.MaxPendingPerPlatform,
		}
		c.Bot.Routes = settingsview.BotRouteConfigs(b.Routes)
		c.Bot.Allowlist = config.BotAllowlist{
			Enabled:           b.Allowlist.Enabled,
			AllowAll:          b.Allowlist.AllowAll,
			QQUsers:           settingsview.TrimList(b.Allowlist.QQUsers),
			FeishuUsers:       settingsview.TrimList(b.Allowlist.FeishuUsers),
			WeixinUsers:       settingsview.TrimList(b.Allowlist.WeixinUsers),
			QQApprovers:       settingsview.TrimList(b.Allowlist.QQApprovers),
			FeishuApprovers:   settingsview.TrimList(b.Allowlist.FeishuApprovers),
			WeixinApprovers:   settingsview.TrimList(b.Allowlist.WeixinApprovers),
			QQAdmins:          settingsview.TrimList(b.Allowlist.QQAdmins),
			FeishuAdmins:      settingsview.TrimList(b.Allowlist.FeishuAdmins),
			WeixinAdmins:      settingsview.TrimList(b.Allowlist.WeixinAdmins),
			QQGroups:          settingsview.TrimList(b.Allowlist.QQGroups),
			FeishuGroups:      settingsview.TrimList(b.Allowlist.FeishuGroups),
			WeixinGroups:      settingsview.TrimList(b.Allowlist.WeixinGroups),
			DingtalkUsers:     settingsview.TrimList(b.Allowlist.DingtalkUsers),
			DingtalkApprovers: settingsview.TrimList(b.Allowlist.DingtalkApprovers),
			DingtalkAdmins:    settingsview.TrimList(b.Allowlist.DingtalkAdmins),
			DingtalkGroups:    settingsview.TrimList(b.Allowlist.DingtalkGroups),
		}
		c.Bot.QQ = config.QQBotConfig{
			Enabled:          b.QQ.Enabled,
			AppID:            strings.TrimSpace(b.QQ.AppID),
			AppSecretEnv:     strings.TrimSpace(b.QQ.AppSecretEnv),
			Sandbox:          b.QQ.Sandbox,
			Model:            strings.TrimSpace(b.QQ.Model),
			ToolApprovalMode: settingsview.NormalizeBotConnectionToolApprovalMode(b.QQ.ToolApprovalMode),
			WorkspaceRoot:    strings.TrimSpace(b.QQ.WorkspaceRoot),
			Access:           settingsview.BotAccessConfigFromView(b.QQ.Access),
		}
		c.Bot.Feishu = config.FeishuBotConfig{
			Enabled:            b.Feishu.Enabled,
			Domain:             settingsview.BotDomainOrDefault(b.Feishu.Domain),
			AppID:              strings.TrimSpace(b.Feishu.AppID),
			AppSecretEnv:       strings.TrimSpace(b.Feishu.AppSecretEnv),
			VerificationToken:  strings.TrimSpace(b.Feishu.VerificationToken),
			Mode:               strings.TrimSpace(b.Feishu.Mode),
			WebhookPort:        b.Feishu.WebhookPort,
			RequireMention:     b.Feishu.RequireMention,
			OutboundMediaRoots: append([]string(nil), c.Bot.Feishu.OutboundMediaRoots...),
		}
		c.Bot.Weixin = config.WeixinBotConfig{
			Enabled:   b.Weixin.Enabled,
			AccountID: strings.TrimSpace(b.Weixin.AccountID),
			TokenEnv:  strings.TrimSpace(b.Weixin.TokenEnv),
			APIBase:   strings.TrimRight(strings.TrimSpace(b.Weixin.APIBase), "/"),
		}
		c.Bot.Dingtalk = dingtalkConfigFromView(b.Dingtalk, c.Bot.Dingtalk)
		c.Bot.Connections = botConnectionConfigs(b.Connections)
		return nil
	})
	if err == nil {
		a.refreshBotRuntimeAsync()
	}
	return err
}

// SetBotConnectionToolApprovalMode updates a single connection's tool approval
// mode without restarting the bot gateway. Only the connection's mode field is
// persisted; existing sessions on the running gateway are updated in-place.
func (a *App) SetBotConnectionToolApprovalMode(connID, mode string) error {
	connID = strings.TrimSpace(connID)
	mode = settingsview.NormalizeBotConnectionToolApprovalMode(mode)
	runtimeConnID := connID
	err := a.applyConfigOnly(func(c *config.Config) error {
		for i := range c.Bot.Connections {
			candidateRuntimeID := botruntime.ConnectionRuntimeID(c.Bot.Connections[i])
			if candidateRuntimeID == "" {
				candidateRuntimeID = strings.TrimSpace(c.Bot.Connections[i].ID)
			}
			if c.Bot.Connections[i].ID == connID || candidateRuntimeID == connID {
				c.Bot.Connections[i].ToolApprovalMode = mode
				c.Bot.Connections[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				runtimeConnID = candidateRuntimeID
				return nil
			}
		}
		return fmt.Errorf("connection %q not found", connID)
	})
	if err != nil {
		return err
	}
	if a.botRuntime != nil {
		a.botRuntime.UpdateConnectionToolApprovalMode(runtimeConnID, mode)
	}
	return nil
}

// SetBotDingtalkToolApprovalMode 更新 legacy [bot.dingtalk] 的工具审批模式，
// 不重启 bot runtime：写入配置并热更新运行中 gateway 的
// ConnectionChannels["dingtalk"]（由 desktopBotChannelsWithLegacyDingtalk 注入），
// 已建会话同步生效。用于设置面板的权限选择（避免全量 SetBotSettings 的重启跳变）。
func (a *App) SetBotDingtalkToolApprovalMode(mode string) error {
	mode = settingsview.NormalizeBotConnectionToolApprovalMode(mode)
	err := a.applyConfigOnly(func(c *config.Config) error {
		c.Bot.Dingtalk.ToolApprovalMode = mode
		return nil
	})
	if err != nil {
		return err
	}
	if a.botRuntime != nil {
		a.botRuntime.UpdateConnectionToolApprovalMode(string(bot.PlatformDingtalk), mode)
	}
	return nil
}

func (a *App) SetBotSecret(envName, value string) error {
	envName = strings.TrimSpace(envName)
	if envName == "" {
		return fmt.Errorf("bot secret env name is empty")
	}
	if err := upsertDotEnv(envName, value); err != nil {
		return err
	}
	a.refreshBotRuntimeAsync()
	return nil
}

func (a *App) ClearBotSecret(envName string) error {
	envName = strings.TrimSpace(envName)
	if envName == "" {
		return fmt.Errorf("bot secret env name is empty")
	}
	if err := removeDotEnv(envName); err != nil {
		return err
	}
	a.refreshBotRuntimeAsync()
	return nil
}

// SetAgentParams updates sampling temperature and the base system prompt. The
// step arguments remain in the Wails contract for older frontends, but are
// retired and deliberately normalized to automatic execution.
func (a *App) SetAgentParams(temperature float64, maxSteps int, plannerMaxSteps int, systemPrompt string) error {
	return a.applyConfigChange(func(c *config.Config) error {
		c.Agent.Temperature = temperature
		c.Agent.MaxSteps = 0
		c.Agent.PlannerMaxSteps = 0
		c.Agent.SystemPrompt = systemPrompt
		return nil
	})
}

func (a *App) SetCompactRatio(ratio float64) error {
	_, err := a.applyConfigChangeWithWarning("context compaction threshold", func(c *config.Config) error {
		return c.SetCompactRatio(ratio)
	})
	return err
}

func (a *App) SetReasoningLanguage(lang string) error {
	if err := a.ensureLiveControllersRuntimeMutationAllowed("reasoning language"); err != nil {
		return err
	}
	var cfg *config.Config
	// Lock only the load-modify-save cycle; the live-controller fan-out below
	// must not hold the config edit lock.
	if err := func() error {
		unlock := config.LockUserConfigEdits()
		defer unlock()
		loaded, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		if err := loaded.SetReasoningLanguage(lang); err != nil {
			return err
		}
		if err := loaded.SaveTo(path); err != nil {
			return err
		}
		cfg = loaded
		return nil
	}(); err != nil {
		return err
	}
	a.applyReasoningLanguageToLiveControllers(cfg.ReasoningLanguage())
	return nil
}

func (a *App) applyReasoningLanguageToLiveControllers(fallback string) {
	type liveTab struct {
		root string
		ctrl control.SessionAPI
	}
	var tabs []liveTab
	a.mu.RLock()
	for _, tab := range a.tabs {
		if tab != nil && tab.Ctrl != nil {
			tabs = append(tabs, liveTab{root: tab.WorkspaceRoot, ctrl: tab.Ctrl})
		}
	}
	a.mu.RUnlock()
	for _, tab := range tabs {
		mode := fallback
		if cfg, err := config.LoadForRoot(tab.root); err == nil {
			mode = cfg.ReasoningLanguage()
		}
		tab.ctrl.SetReasoningLanguage(mode)
	}
}

func (a *App) applyResponseLanguageToLiveControllers(fallback string) {
	type liveTab struct {
		root string
		ctrl control.SessionAPI
	}
	var tabs []liveTab
	a.mu.RLock()
	for _, tab := range a.tabs {
		if tab != nil && tab.Ctrl != nil {
			tabs = append(tabs, liveTab{root: tab.WorkspaceRoot, ctrl: tab.Ctrl})
		}
	}
	a.mu.RUnlock()
	for _, tab := range tabs {
		mode := fallback
		if cfg, err := config.LoadForRoot(tab.root); err == nil {
			mode = cfg.ResponseLanguage()
		}
		tab.ctrl.SetResponseLanguage(mode)
	}
}

// SetConnectionKey detaches a legacy shared credential before updating this connection.
// Empty values disable authentication for this connection without deleting another key.
func (a *App) SetConnectionKey(name, value string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider key", func(c *config.Config) error {
		return settingscredentials.SetConnectionsCredential(c, []string{name}, value)
	})
}

// AddProviderConnection copies a preset or existing connection without sharing its credential.
func (a *App) AddProviderConnection(presetID, sourceName, key string) (string, error) {
	return a.addProviderConnection(presetID, sourceName, key, "", "")
}

// AddProviderConnectionWithURL overrides only the new connection, never the preset.
func (a *App) AddProviderConnectionWithURL(presetID, sourceName, key, baseURL string) (string, error) {
	baseURL = strings.TrimSpace(baseURL)
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return "", fmt.Errorf("invalid provider base URL")
	}
	return a.addProviderConnection(presetID, sourceName, key, baseURL, "")
}

// AddProviderConnectionWithOptions applies overrides to the new connection only.
func (a *App) AddProviderConnectionWithOptions(presetID, sourceName, key, baseURL, kind string) (string, error) {
	if kind != "" && kind != "openai" && kind != "responses" && kind != "anthropic" {
		return "", fmt.Errorf("invalid provider protocol")
	}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return "", fmt.Errorf("invalid provider base URL")
		}
	}
	return a.addProviderConnection(presetID, sourceName, key, baseURL, kind)
}

func (a *App) addProviderConnection(presetID, sourceName, key, baseURL, kind string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider access", func(c *config.Config) error {
		return settingsview.AddProviderConnectionConfig(c, presetID, sourceName, key, baseURL, kind)
	})
}
