package main

import (
	"context"
	"log/slog"
	"net/http"
	"reasonix/desktop/internal/desktop/appruntime"
	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/desktop/internal/desktop/boot"
	"reasonix/desktop/internal/desktop/botapp"
	"reasonix/desktop/internal/desktop/collab"
	"reasonix/desktop/internal/desktop/devtools"
	"reasonix/desktop/internal/desktop/effort"
	"reasonix/desktop/internal/desktop/gctune"
	"reasonix/desktop/internal/desktop/heartbeat"
	"reasonix/desktop/internal/desktop/iconrepair"
	"reasonix/desktop/internal/desktop/remote"
	"reasonix/desktop/internal/desktop/sysquit"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/desktop/internal/desktop/window"
	goruntime "runtime"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
	"reasonix/internal/worktree"
)

// eventChannel is the Wails runtime event name the frontend subscribes to for the
// agent's typed event stream. One channel carries every event kind; the payload's
// `kind` field discriminates — the desktop analogue of the serve transport's SSE
// `data:` frames.
// eventChannel truth moved to internal/desktop/appruntime (tl2010c 拍板③);
// main keeps the alias for its call sites.
const eventChannel = appruntime.EventChannel

type desktopShellRuntimeState struct {
	coordinator   *desktopShellCoordinator
	linuxRecovery *linuxWebKitRecoveryCoordinator
	trayState     string
	trayReason    string
}

// jsProfilingMiddleware opts every asset response into the JS Self-Profiling
// document policy so the frontend performance monitor can attach sampled stacks
// to long-task reports. Chromium WebViews (WebView2) honor it; WebKit ignores
// both the header and the API, so the frontend degrades to unattributed reports.
func (a *App) jsProfilingMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Document-Policy", "js-profiling")
			next.ServeHTTP(w, r)
		})
	}
}

// NewApp constructs the bound object. Tabs are restored in startup from the
// last session's desktop-tabs.json.
func NewApp() *App {
	a := &App{
		panicSink:            writePendingCrash,
		effortFetch:          effort.NewFetcher(),
		effortSwitch:         effort.NewSwitcher(),
		tabs:                 map[string]*WorkspaceTab{},
		runtimeByID:          map[string]*desktopSessionRuntime{},
		runtimeBySessionKey:  map[string]*desktopSessionRuntime{},
		catalogReconcileJobs: map[string]*appstate.DesktopCatalogReconcileJob{},
		detachedSessions:     map[string]*WorkspaceTab{},
		mediaTokens:          newMediaTokenStore(),
		botInstalls:          map[string]*botInstallSession{},
		botRuntime:           botapp.NewDesktopBotRuntime(),
		remoteWindows:        newRemoteWindowRegistry(),
		topicState:           desktopTopicState,
		worktreeReservations: appstate.WorktreeRuntimeReservations{
			Cleanup: map[string]struct{}{},
			Merge:   map[string]struct{}{},
		},
		takeover: session.NewTakeoverRegistry(),
	}
	a.registry = desktopremote.NewRegistry()
	a.registry.SetHooks(desktopremote.Hooks{
		OnRemoteEvent:              a.emitRemoteEvent,
		SaveTabsFromRemote:         a.saveTabsFromRemote,
		LocalizedDefaultTopicTitle: a.localizedDefaultTopicTitle,
		RefreshRemoteTabTitle:      a.refreshRemoteTabTitle,
		PanicSink:                  a.panicSink,
		// tl2083 批4 编排段回壳面（漏装=行为红，双点纪律另一头在测试 helper）。
		RemoteTabStatusProbe:      a.RemoteTabStatus,
		AcceptRemoteRuntimeFrame:  a.acceptRemoteRuntimeFrame,
		ProbeSpectatorOwnership:   a.probeSpectatorAfterNotice,
		ReattachTab:               a.reattachRemoteTab,
		BootContext:               a.bootContext,
		EnsureRemoteModelSettings: a.ensureRemoteModelSettings,
		TabSelectionAcquire:       func() { a.tabSelectionMu.Lock() },
		TabSelectionRelease:       func() { a.tabSelectionMu.Unlock() },
	})
	// Task 36: remote takeover requests prompt the user instead of yielding
	// silently, and serve's device lease is observed for runtime read-only.
	// Task 539: yield lifecycle notices reach the frontend as runtime events.
	a.registerRemoteWriteAuthorityHook()
	RegisterTakeoverPromptSink(func(req takeoverDecisionReq) {
		tabcore.RuntimeEventsEmitFallback(a.ctx, "app:takeover-request", map[string]string{
			"marker":         req.Marker,
			"path":           req.Path,
			"from":           req.From,
			"veto_window_ms": strconv.Itoa(req.VetoWindowMs),
		})
	})
	RegisterTakeoverYieldNotifier(func(kind, path, detail string) {
		tabcore.RuntimeEventsEmitFallback(a.ctx, "app:takeover-yield", map[string]string{
			"kind":   kind,
			"path":   path,
			"detail": detail,
		})
	})
	// tl2670: 组织投影版本不识别 fail-open 的一次性用户告知。探测点在存盘
	// 路径（无 App），经包级钩子转 runtime 事件；a.ctx 为空（headless/测试）
	// 时静默——降级本身不依赖本通知。
	SetProjectOrganizationVersionDegradedNotifier(func() {
		if a.ctx == nil {
			return
		}
		tabcore.RuntimeEventsEmitFallback(a.ctx, projectOrgVersionDegradedEvent, nil)
	})
	a.RemoteWindowOwnerID = newRemoteWindowOwnerID()
	a.desktopShell.trayState = "probing"
	a.webView2Recovery = newWebView2RecoveryCoordinator(a)
	a.desktopShell.linuxRecovery = newLinuxWebKitRecoveryCoordinator(a)
	a.desktopShell.coordinator = newDesktopShellCoordinator(a)
	a.servePool = nil
	a.GatewayAddr = ""
	a.gatewaySrv = nil
	a.workspaceHub = newWorkspaceChangeHub(a)
	a.terminals = newTerminalManager(a)
	a.botBridge = a.newBotBridge()
	// tl1727 归一化#6: the runtime-occupancy gate lives inside worktree.MergeBack
	// so the desktop bridge AND the merge_worktree_back tool face share one
	// check+reservation. Every App re-registers its own gate; the reservation
	// refuses overlapping merges, so at most one merge runs per process anyway.
	worktree.SetMergeRuntimeAcquire(a.reserveWorktreeMergeRuntime)
	return a
}

func (a *App) bootContext() context.Context {
	return appruntime.BootContext(a.ctx)
}

// logRuntimeBuildEnd pairs with the "runtime build begin" lines (task 334).
// The elapsed covers begin → function exit — the bench's "build begin → can
// send a message" window (lease/resume/swap included) — and carries whether
// this build reused the shared plugin host, so a reuse miss shows up here
// instead of being inferred from a slow mcp stage.
func logRuntimeBuildEnd(trigger string, buildStart time.Time, sharedHostReused bool, extra ...any) {
	args := []any{"trigger", trigger, "ms", time.Since(buildStart).Milliseconds(), "shared_host_reused", sharedHostReused}
	args = append(args, extra...)
	slog.Info("desktop: runtime build end", args...)
}

// Platform exposes the native OS to the frontend so chrome/layout affordances can
// stay platform-scoped instead of relying on browser user-agent guesses.
func (a *App) Platform() string {
	return goruntime.GOOS
}

// startup runs once the webview process is up, before the frontend can issue any
// bound call. It captures the Wails context (needed for EventsEmit), then kicks
// off the initialization in a background goroutine so the webview loads immediately.
func (a *App) startup(ctx context.Context) {
	// tl 1163: first line of the OnStartup callback — the pre_wails_done →
	// startup_cb gap is the WebView2 cold-start segment. Pure计时，零行为。
	boot.BootTimelineNoteMark("startup_cb")
	a.ctx = ctx
	a.shuttingDown.Store(false)
	// tl1226 遗留①（新信到达角标即涨）：注册投递→Wails 事件（CollabMailChanged）
	// 观察者。放在远程窗口早退之前——远程窗口的侧栏同样挂未读角标，本进程内
	// 的投递同样要通知到。
	a.watchCollabMailArrivals()
	a.startupRegisterProcessHelpers()
	a.startWindowsWebView2StartupFallback(ctx)
	// tl1901：条件武装——仅开关开时才有 endpoint 可发布；关时 pending 文件
	// 已被 devtools.PrepareCDPDebugEndpoint 清除，publish 内部读不到 DevToolsActivePort
	// 的真实端口（浏览器没带调试参数），20 秒轮询空转不可接受，按开关跳过。
	if devtools.CDPDebugEnabledForBoot() {
		devtools.PublishCDPDebugEndpoint()
	}
	a.webView2Recovery.startGuidance(ctx)
	a.desktopShell.coordinator.start(ctx)
	a.lifecycle.tracker.markAsync("ready")
	if a.RemoteWindowTicket != "" {
		// Remote web window child: no local tabs, tray, heartbeat, providers,
		// or remote manager. domReady consumes the ticket and navigates; the
		// owner watcher closes the window if the primary Desktop disappears.
		a.watchRemoteWindowOwner(ctx)
		return
	}
	a.startupStartLocalServices(ctx)
	// tl2543: tighten the sensitive-object ACLs off the startup path; failures
	// only WARN and count in secperm, never blocking startup.
	go hardenSensitiveObjectsAtStartup()
	a.startupPushAgentSettings()
	a.startupStartMonitors()
	a.startupStartBackgroundLoops()
	a.startupKickTabRestore()
}

// startupRegisterProcessHelpers wires the process-wide hooks that assume one
// desktop App per process, and claims the pre-Wails diagnostics lock.
func (a *App) startupRegisterProcessHelpers() {
	// Task 225: the cascade-approval resolver needs the live App to find the
	// task source's controller. One desktop App per process.
	cascadeApp = a
	// Task 254: capability-routed tool calls never cross the agent's
	// context-binding point, so register the process-wide restart fallback
	// next to cascadeApp (idempotent; nil in CLI/serve hosts).
	tool.SetFallbackAutonomousUpdateController(newAutonomousUpdateController(a))
	// Task 203: the head-divergence notice needs a tab-registry fact to tell a
	// real second tab from an in-process race; register the probe once per
	// process (nil in CLI/serve -- the local class then only logs).
	control.SetConcurrentDualTabProbe(a.isConversationDualOpen)
	// 任务 1011: the built-in session self-heal switch is read live on every
	// heal decision, so the settings flip applies without a restart; the gate
	// returning false (or the key absent-off posture) leaves the 1010
	// read-only notices untouched. CLI/serve hosts keep the gate unset —
	// detection only, exactly as 1010 shipped it.
	control.SetSessionSelfHealGate(a.sessionSelfHealEnabled)
	// Only the process that claimed the pre-Wails diagnostics lock consumes
	// lifecycle evidence. This remains correct on Linux where Wails invokes
	// OnStartup before its DBus single-instance handoff.
	initializeLifecycleDiagnostics(a)
}

// startupStartLocalServices starts everything this process now owns as the
// local-desktop host: quit hook, tab persistence, serve pool, task bus, tray.
func (a *App) startupStartLocalServices(ctx context.Context) {
	sysquit.InstallSystemQuitHook()
	// Task 653: from here on this process owns local tabs -- start the
	// desktop-tabs.json flusher so saveTabsLocked enqueues instead of writing
	// under App.Mu (the remote web-window child kept the sync fallback).
	a.startTabsSaveFlusher()
	// Task 211 P2: clear shadow project roots (registry entries pointing into the
	// app's own session storage) before anything reads the project tree.
	pruneShadowProjectRoots()
	// Serve pool gateway is opt-in via the Settings -> integration panel; only
	// start it on launch if the user previously enabled the toggle.
	if servepoolEnabled() {
		a.startServePool(ctx)
	}
	if cfg, err := config.Load(); err == nil {
		// Task 790: resident ACP listener, opt-in via the lab switch (default
		// off): external ACP clients connect over loopback TCP instead of
		// spawning `reasonix acp`.
		a.startACPListener(cfg)
	}
	a.startTray()
	a.enableDeferredRebuildRetry()
	a.startHistoryIndexMigration()
	a.startHistoryIdlePrefetch()
	// tl1827: consume the update-apply-failure marker before anything reads or
	// prunes install state — a recorded installer failure rolls back first;
	// the repair layer keeps the marker on error, so the next launch retries.
	a.startupRecoverFailedInstall()
	// 任务835: the versions retention pass runs from the fresh process's own
	// startup — reaching this point proves the new version booted, which is the
	// update-confirmed precondition the rollback-source rule needs. Background
	// and idempotent: every launch converges versions/ to active + 3 histories.
	procutil.GoSafe("installRetention", a.enforceInstallRetention, a.panicSink)
}

// startupPushAgentSettings forwards the config values the agent layer cannot
// read itself (layering): once at boot, again on every settings change.
func (a *App) startupPushAgentSettings() {
	// Task 333: forward the event-log rotation gate into the agent's save
	// path. Before any push the agent-side value equals the default config,
	// so CLI/serve hosts and tests keep today's behavior.
	if cfg, err := config.Load(); err == nil {
		agent.SetEventsAutoRotation(
			config.EventsAutoRotationMode(cfg),
			config.EventsRotationFactor(cfg),
			config.EventsRotationCapMB(cfg),
		)
		// Task 196fix2/499: the same load pushes the tunable graph-cache LRU
		// capacity and byte ceilings so the save-path cache is bounded from
		// boot (0/unset reads as the built-in defaults).
		agent.SetSessionGraphCacheCapacity(config.SessionGraphCacheCapacity(cfg))
		agent.SetSessionGraphCacheMaxBytes(config.SessionGraphCacheMaxMB(cfg) << 20)
		agent.SetSessionGraphCacheEntryMaxBytes(config.SessionGraphCacheEntryMaxMB(cfg) << 20)
	} else {
		// Without the push the gate stays on the pre-push default (manual):
		// a config that says "off" would keep rotating until a successful
		// push. Log the divergence instead of hiding it (review, 2026-09-28).
		slog.Warn("desktop: events rotation gate not pushed at boot (config load failed)", "err", err)
	}
}

// startupStartMonitors starts the opt-in perf/heap monitors, repairs native
// integration, and arms the run diagnostics and main-thread watchdog.
func (a *App) startupStartMonitors() {
	// Task 184: the performance monitor is opt-in and restart-scoped (its interval
	// and file table come from the config read here). When the switch is off this
	// block does nothing at all.
	if cfg, err := config.Load(); err == nil &&
		cfg.Agent.ExperimentalPerfMonitor {
		interval, retention, heapInterval, heapKept, paths := perfMonitorSettings(cfg)
		monitor := newPerfMonitor(a, perfMonitorDir(), interval, retention, heapInterval, heapKept, paths)
		// 任务 501: 高峰快照挂在同一采样循环上，随 monitor 的启停启停。开关
		// 关着时这两个字段是零值，循环行为逐字节不变。
		monitor.heapHighEnabled, monitor.heapHighThresholdMB = perfMonitorHeapHighSettings(cfg)
		a.perfMonitor = monitor
		monitor.Start()
		slog.Info("desktop: perf monitor started",
			"intervalSeconds", interval.Seconds(), "retentionHours", retention.Hours(),
			"heapIntervalSeconds", heapInterval.Seconds(), "heapKept", heapKept,
			"patterns", len(paths),
			"heapHighEnabled", monitor.heapHighEnabled,
			"heapHighThresholdMB", int64(monitor.heapHighThresholdMB))
	} else if err == nil &&
		cfg.Agent.ExperimentalHeapHighProfile {
		// 任务 501: 高峰开关开着但主监控关着——触发器骑在采样循环上，主监控
		// 不跑它永远不会命中；把「下一步」直接写进日志（设置面板可开主监控）。
		slog.Info("desktop: perf monitor heap-high armed but perf monitor off — the trigger rides the perf monitor's sampling loop; enable experimental_perf_monitor to activate it")
	}
	procutil.GoSafe("iconrepair.RepairDesktopIconIntegration", func() {
		if err := iconrepair.RepairDesktopIconIntegration(); err != nil {
			slog.Debug("desktop: repair native icon integration", "err", err)
		}
	}, a.panicSink)
	procutil.GoSafe("applyWindowIconsFromExecutable", func() {
		applyWindowIconsFromExecutable()
	}, a.panicSink)

	if cfg, err := config.Load(); err == nil && cfg.DesktopMetrics() && version != "dev" {
		a.metrics.Store(appstats.NewAggregator(config.MemoryUserDir(), version))
		recordSettingsMetricsSnapshot(a, cfg)
	}
	a.recordPreviousRunDiagnostics()
	a.observeIncompleteWindowRestore()
	a.startMainThreadWatchdog()
}

// startupStartBackgroundLoops arms the long-lived background loops: cold-cache
// compaction, idle release, lease sweeping, heartbeat, session collab.
func (a *App) startupStartBackgroundLoops() {
	// Task 297: the cold-cache compact pass ticks unconditioned; the lab
	// switch is read live inside the loop, so OFF is one config read per
	// tick and ON applies without a restart.
	a.startColdCacheCompactLoop()
	// 任务 921:存量超限 events 的空闲期兜底清（auto+cap 门每 tick 现读;OFF
	// 零行为）。884 修复后 fold-no-shrink WARN 与死会话（无 save 无旋转）的
	// 自动出口。
	a.startEventsIdleSweepLoop()
	// tl-1174：冷会话主转录 zstd 归档的空闲 sweep（开关每 tick 现读；OFF
	// 零行为——不压、不建归档，会话文件与引入前逐字节一致）。
	a.startTranscriptZstdSweepLoop()
	// Task 308-O4: release detached/idle runtimes (gate: env minutes, default off).
	a.startDetachedIdleReleaseLoop()
	// Task 485 P1: release self-held orphan session leases (leaked-handle
	// backstop -- the lock itself cannot arbitrate a handle this process lost).
	a.startSessionLeaseLeakSweeper()
	// tl1830: TTL watchdog for orphaned spinner statuses (thinking/streaming
	// whose TurnDone was lost) — reapStaleTopicActivityStatus existed with
	// only test callers; this tick is its production wiring.
	a.startTopicActivityReapLoop()
	// tl1286: apply the GC-strategy dial from config (live-capable via
	// SetGCPercent in settings; startup applies the stored value once). The
	// retired 308-O3 soft memory limit is only parsed for the migration hint.
	if cfg, _, err := a.loadDesktopUserConfigForView(); err == nil {
		gctune.ApplyGCPercent(cfg)
	}
	a.heartbeat = newHeartbeatEngine(a)
	// tl 1059: the create-only explicit topicId binding checks candidates
	// against the live session directory (same roster the panel's session
	// picker lists), so a binding accepted on save always names a real
	// conversation.
	a.heartbeat.TopicExists = a.heartbeatTopicExists
	// 任务 1011 检测路 2: the delayed startup sweep replays recent sessions
	// read-only and badges the flagged ones; repairs stay on the open path
	// and the panel button, never in this sweep.
	a.startupStartSessionHealthScan()

	// Task 244 B1: call-time evaluation (S4) -- the burn guard reads the
	// saved switch on every run, so toggling it in settings applies without a
	// restart. Missing config = off.
	a.heartbeat.IdleTerminate = func() bool {
		cfg, err := config.Load()
		if err != nil {
			return false
		}
		// Task 517: the B1 gate rides the merged safety/cost switch.
		// Task 722: fine-grained sub-switch override (nil = inherit the master).
		return cfg.SafetyIdleTerminateEnabled()
	}
	// Task 742: same call-time contract -- the background gate reads the saved
	// switch on every run, so toggling it in settings applies to the next
	// scheduled run without a restart. Missing config = off.
	a.heartbeat.HeartbeatBackground = func() bool {
		cfg, err := config.Load()
		if err != nil {
			return false
		}
		return cfg.Desktop.ExperimentalHeartbeatBackground
	}
	a.heartbeat.Start()
	// Expose the scheduler's admin surface to agent tools (task 201): the
	// adapter keeps the engine as the single source of truth; CLI/serve
	// sessions keep the tools failing with a "no engine attached" error.
	builtin.SetHeartbeatManager(heartbeat.NewManagerAdapter(a.heartbeat))
	// 任务960: quick-command edits go through the same App.SetQuickCommands
	// validation chain the settings UI uses; CLI/serve sessions keep the tool
	// failing with a "no store attached" error.
	builtin.SetQuickCommandsStore(newQuickCommandsStoreAdapter(a))
	// 任务 1016：意见箱并入信件中心——submit_feedback 的双写通知半边在此接线。
	// md 已由工具自身落盘（权威源），这里投递一条引用 md 文件名的通知消息到
	// 固定名「意见箱」会话（mint-once，地址注册表持久化）；通知失败不影响
	// 提交结果（工具返回体标注），兜底由意见箱的定期扫描按 md 补齐。
	feedbackNotifier := collab.NewFeedbackMailNotifier(globalWorkspaceRoot(), a.createCollabSession)
	builtin.SetFeedbackNotify(func(note builtin.FeedbackNote) error {
		return feedbackNotifier.NotifyFeedbackNote(a.bootContext(), note)
	})

	a.sessionCollab = newSessionCollabPump(a)
	a.sessionCollab.Start()
	// 任务 1016 兜底：周期性补投缺失的通知（md 缺 notified 标记 ⇒ 补投 + 打标）。
	// 与泵无关（投递发生在 submit_feedback 调用内），这里只保证「消息丢失也能
	// 最终一致」。
	a.startFeedbackBackfillLoop(a.bootContext())
	// 任务 934：686 面板真数据泵——workflow 服务状态变化合并后推
	// "workflow:runs" 快照（节点事件本体走 agent:event 既有通道）。
	a.startWorkflowRunsPump(a.bootContext())
	// 任务731: the abnormal-stop auto-resume watchdog is purely event-driven
	// (no ticker): the S1 tap lives in tabEventSink.Emit, the S2 escalation
	// in the 579 bridge's exhaustion hook.
	a.autopilotResume = newAutopilotResumeWatchdog(a)
}

// startupKickTabRestore launches tab restoration and the first-shot services
// that must run only after the restore goroutine is on its way.
func (a *App) startupKickTabRestore() {
	a.mu.Lock()
	a.tabsRestored = make(chan struct{})
	a.mu.Unlock()
	go a.restoreOrBuildTabs()
	a.registerHistoryIndexEvents()
	a.startSessionCatalog()
	procutil.GoSafe("refreshBotRuntime", a.refreshBotRuntime, a.panicSink)
	// tl1998: the fork's own install beacon (boot/daily/counters) replaces the
	// retired upstream launch ping. Asynchronous and jittered inside
	// sendBeacons — the startup path never waits on it.
	procutil.GoSafe("sendBeacons", a.sendBeacons, a.panicSink)
	// tl2116: NAS developer notifications + polls randomized poller (default-off
	// via [desktop].experimental_dev_notifications; 0..1h initial jitter, 3h
	// randomized interval thereafter; never fetches synchronously at startup).
	procutil.GoSafe("startDevNotifyPoller", a.startDevNotifyPoller, a.panicSink)
	procutil.GoSafe("flushMetrics", a.flushMetrics, a.panicSink)
	// Task 663 gap (4): capture the pending-crash queue BEFORE the flush ships
	// or drops it, so startup's one-click analysis can offer the previous
	// run's Go panic. Synchronous on purpose.
	a.snapshotPendingCrashForAnalysis()
	procutil.GoSafe("flushPendingCrash", a.flushPendingCrash, a.panicSink)
	// After restoreOrBuildTabs is launched: the GC's first sweep waits on
	// tabsRestored so it never observes the pre-restore empty tab map.
	a.startRecoveryGC()
	// 任务 824 ⑤: boot:summary 的兜底触发——webview 迟迟不 healthy（白屏/
	// 崩溃边缘）时也能在 45s 后拿到一份汇总快照（覆盖 0930 基线最坏 38.2s
	// 的单路 boot）。先到先得，幂等；零行为变更。
	procutil.GoSafe("bootSummaryFallback", func() {
		timer := time.NewTimer(45 * time.Second)
		defer timer.Stop()
		<-timer.C
		boot.BootTimelineEmitSummary("tabs-restored+45s")
	}, a.panicSink)
}

func (a *App) beforeClose(ctx context.Context) bool {
	if a.RemoteWindowTicket != "" {
		// A remote web window closes immediately — nothing to snapshot, lease,
		// or hide. Closing it must not stop the remote Serve or the main
		// process's SSH connection.
		return false
	}
	if a.ForceQuit.Swap(false) || sysquit.ConsumeSystemQuitRequested() {
		return false
	}
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		cfg = config.LoadForEdit(config.UserConfigPath())
	}
	if cfg.DesktopCloseBehavior() == "background" {
		if !a.backgroundCloseHasRestorePath() {
			return false
		}
		// Never query native maximise state here: during close the Win32 DPI
		// path can report 0 and panic inside Wails ScaleToDefaultDPI. Use the
		// last frontend-reported geometry instead.
		a.BackgroundMaximised.Store(window.LastKnownMaximised())
		window.SaveWindowStateSync()
		a.snapshotAllTabs()
		if a.desktopShell.coordinator != nil {
			return a.desktopShell.coordinator.hideToBackground(ctx, func() bool {
				return backgroundCloseUsesApplicationHide(goruntime.GOOS) || a.isTrayReady()
			})
		}
		hideForBackground(ctx)
		return true
	}
	return false
}

const backgroundCloseTrayReadyTimeout = 500 * time.Millisecond

func (a *App) backgroundCloseHasRestorePath() bool {
	if backgroundCloseUsesApplicationHide(goruntime.GOOS) {
		return backgroundCloseHasRestorePathFor(goruntime.GOOS, false, false)
	}
	if !a.startTray() {
		return false
	}
	return backgroundCloseHasRestorePathFor(goruntime.GOOS, true, a.waitForTrayReady(backgroundCloseTrayReadyTimeout))
}

func (a *App) waitForTrayReady(timeout time.Duration) bool {
	if a.isTrayReady() {
		return true
	}
	ready := a.trayReadySignal()
	if ready == nil {
		return false
	}
	if timeout <= 0 {
		select {
		case <-ready:
			return a.isTrayReady()
		default:
			return false
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ready:
		return a.isTrayReady()
	case <-timer.C:
		return a.isTrayReady()
	}
}

func (a *App) isTrayReady() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.TrayReady
}

func (a *App) trayReadySignal() <-chan struct{} {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.tray == nil {
		return nil
	}
	return a.tray.ready
}

// markTabsRestored closes the tabsRestored gate exactly once. Safe when the
// channel was never created (tests that drive App without startup).
func (a *App) markTabsRestored() {
	// tl 1163: restore path endpoint milestone (before the lock — the mark
	// only touches the boot.BootTimeline collector, never a.Mu).
	boot.BootTimelineNoteMark("tabs_restored")
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tabsRestored == nil {
		return
	}
	select {
	case <-a.tabsRestored:
	default:
		close(a.tabsRestored)
	}
}

// tabsRestoredSignal returns a channel closed once tab restore has completed.
// When startup never armed the gate (tests), it reports already-restored.
func (a *App) tabsRestoredSignal() <-chan struct{} {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.tabsRestored == nil {
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	return a.tabsRestored
}

func (a *App) showMainWindow() {
	a.showMainWindowFrom("menu")
}

func (a *App) secondInstanceLaunch() {
	// Task 272 G3: this exact path ran silently in the incident — the
	// launcher timed out, booted a fresh instance, lost the single-instance
	// lock to the wedged old process, and exited without one log line.
	slog.Info("desktop: second instance launched while a previous desktop is still running; yielding to the existing process")
	a.showMainWindowFrom("second_instance")
}

func (a *App) quitApp() {
	if a.ctx == nil {
		return
	}
	a.ForceQuit.Store(true)
	runtime.Quit(a.ctx)
}

func hideForBackground(ctx context.Context) {
	if backgroundCloseUsesApplicationHide(goruntime.GOOS) {
		runtime.Hide(ctx)
		return
	}
	runtime.WindowHide(ctx)
}

func backgroundCloseUsesApplicationHide(goos string) bool {
	return goos == "darwin"
}

func backgroundCloseHasRestorePathFor(goos string, trayStarted, trayReady bool) bool {
	return backgroundCloseUsesApplicationHide(goos) || (trayStarted && trayReady)
}

type backgroundRestorePlan struct {
	maximiseBeforeShow  bool
	unminimiseAfterShow bool
}

func backgroundRestorePlanFor(goos string, wasMaximised bool) backgroundRestorePlan {
	if backgroundRestoreShouldMaximise(goos, wasMaximised) {
		return backgroundRestorePlan{maximiseBeforeShow: true}
	}
	return backgroundRestorePlan{unminimiseAfterShow: true}
}

func backgroundRestoreShouldMaximise(goos string, wasMaximised bool) bool {
	return wasMaximised && !backgroundCloseUsesApplicationHide(goos)
}

// tabsRestoredEvent tells the frontend the persisted tab list (desktop-tabs.json)
// has been published and ListTabs now carries every restored tab's title, long
// before any controller build finishes (任务 619: render from this skeleton).
// tl153候选（启动激活竞态根治）: the payload additionally carries the authoritative
// activeTabID so the frontend discards any in-flight remembered-tab provisional
// choice and re-aligns to the backend's settled value (single source of truth).
const tabsRestoredEvent = "tabs:restored"

// TabsRestoredEvent is the payload of tabsRestoredEvent.
type TabsRestoredEvent struct {
	ActiveTabID string `json:"activeTabId"`
}

// tabBackendActivatedEvent tells the frontend the backend opened AND activated
// a tab outside any frontend navigation (today: the one-click analysis family,
// task 688); the payload mirrors TopicActivationEvent's shape: {tabId, reason}.
const tabBackendActivatedEvent = "tab:backend-activated"

// BackendTabActivatedEvent is the payload of tabBackendActivatedEvent.
type BackendTabActivatedEvent struct {
	TabID  string `json:"tabId"`
	Reason string `json:"reason"`
}
