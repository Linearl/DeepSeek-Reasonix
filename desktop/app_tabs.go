package main

import (
	"context"
	"log/slog"
	"reasonix/desktop/internal/desktop/boot"
	"reasonix/desktop/internal/desktop/playbooks"
	"reasonix/desktop/internal/desktop/webview"
	"reasonix/desktop/internal/desktop/window"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/i18n"
	"reasonix/internal/repair"
)

// restoreOrBuildTabs restores the tabs from the last session, or creates a
// default Global tab on first launch.
func (a *App) restoreOrBuildTabs() {
	restoreStartedAt := time.Now()
	defer a.recoverToPending("restoreOrBuildTabs")
	// 任务 824: P1 串行段结束后立即收一行分段日志（任何 return 路径都执行，
	// 崩溃取证不丢段），分段值同时进 boot:summary 汇总。
	defer boot.LogBootP1Stages()
	// Unblock startup work gated on the restore (recovery GC) no matter how
	// this returns — including the recover path above.
	defer a.markTabsRestored()
	// Reap any orphaned codegraph processes from a previous crash or older
	// version that leaked them, so they don't accumulate across restarts.
	a.reapOrphanCodeGraph()
	ctx := a.ctx
	ensureWorkspace()

	// Run legacy config migration before the first config load so the
	// freshly written config (including the user's default_model) is
	// picked up by Load instead of falling back to built-in defaults.
	_, _ = config.MigrateLegacyIfNeeded()
	// 任务 824 ①: P1 串行段逐段计时。只包住既有调用，不改变任何顺序。
	topicReconcileStart := time.Now()
	if err := a.reconcileTopicArchiveMetadataPending(); err != nil {
		slog.Warn("desktop: topic archive metadata reconciliation remains pending")
	}
	boot.BootTimelineNoteP1("topic_reconcile", time.Since(topicReconcileStart))
	tabsFileStart := time.Now()
	f := loadTabsFile()
	boot.BootTimelineNoteP1("load_tabs_file", time.Since(tabsFileStart))
	migrationsStart := time.Now()
	_, _ = recoverLegacyProjectSidebarRoots(f)
	_, _ = config.ApplyUserConfigUpgradesOnStartup(config.UserConfigPath())
	_, _ = config.MigrateMCPToUserConfigOnUpgrade(desktopMCPMigrationRoots(f))
	// Task 116: materialize the three shipped playbooks under the user skills
	// dir so they are editable. Existing files are never overwritten.
	playbooks.InstallShippedPlaybooksToUserDir()
	boot.BootTimelineNoteP1("startup_migrations", time.Since(migrationsStart))

	// Load i18n from the first available config.
	// Prefer DesktopLanguage (desktop UI setting) over Language (CLI setting),
	// so the user's language choice in desktop settings takes effect.
	configLoadStart := time.Now()
	startupCfg, cfgErr := config.Load()
	boot.BootTimelineNoteP1("config_load", time.Since(configLoadStart))
	if cfgErr == nil {
		cfg := startupCfg
		lang := cfg.DesktopLanguage()
		if lang == "" {
			lang = cfg.Language
		}
		a.setDesktopLocale(i18n.DetectLanguage(lang))
	}
	if cfgErr != nil || singleSurfaceLayoutStyle(startupCfg.DesktopLayoutStyle()) {
		f = singleSurfaceTabsFile(f)
	}
	// Restore remote tabs as disconnected shells; activation performs the
	// first network work so desktop startup remains offline-safe.
	remoteShellsStart := time.Now()
	a.restoreRemoteTabShells(f)
	boot.BootTimelineNoteP1("restore_remote_tab_shells", time.Since(remoteShellsStart))
	// Task 456 ①: reconcile persisted leftover records BEFORE any runtime
	// launches: collapse duplicates, retire records whose holder process is
	// dead (live foreign holders and handoff reservations stay untouched).
	dedupeStart := time.Now()
	f.Tabs = dedupeRestoredTabEntries(f.Tabs)
	boot.BootTimelineNoteP1("dedupe_tabs", time.Since(dedupeStart))
	leaseStart := time.Now()
	a.reconcileRestoredSessionKeys(f.Tabs)
	boot.BootTimelineNoteP1("session_lease_reconcile", time.Since(leaseStart))
	// 任务 824 ⑤: 汇总行的 tab 数 = 本次恢复发现的持久化 tab 总数。
	boot.BootTimelineNoteTabs(len(f.Tabs))
	if len(f.Tabs) > 0 {
		// tl2238 单一真相源化: seed the persisted active-tab intent BEFORE any
		// skeleton publishes, so every ListTabs snapshot that can already see a
		// tab also reports the active flag. The frontend's localStorage
		// remembered fallback (the second source of truth, tl2193) only ever
		// fired in this publish→settle window; with the seed in place the
		// window no longer exists and the fallback branch is retired. settle
		// below then only VALIDATES the seed instead of re-executing it over a
		// live user click.
		seedStart := time.Now()
		a.seedRestoredActiveTabIntent(f)
		boot.BootTimelineNoteP1("seed_active_tab", time.Since(seedStart))
		restoreStart := time.Now()
		toBuild := a.restorePersistedTabs(ctx, f)
		boot.BootTimelineNoteP1("restore_persisted_tabs", time.Since(restoreStart))
		a.settleRestoredTabSkeleton(f, toBuild, restoreStartedAt)
		return
	}
	if len(f.RemoteTabs) > 0 {
		// A remote-only single-surface layout is restored above as disconnected
		// shells. It is not a first launch and must not grow a fallback Global tab.
		return
	}

	// First launch: create a default Global tab.
	tab := a.createTabEntry("global", globalTabWorkspaceRoot(), "")
	tab.Sink = newTabSink(tab.ID, a, ctx)
	tab.TopicTitle = "Global"
	a.mu.Lock()
	a.tabs[tab.ID] = tab
	a.tabOrder = append(a.tabOrder, tab.ID)
	a.activeTabID = tab.ID
	a.mu.Unlock()
	// tl2502: same warmup as the restore path — the first-launch tab pays
	// the snapshot first load too.
	a.warmupEffortForTabs([]*WorkspaceTab{tab})
	a.startTabControllerBuild(tab)
}

// restorePersistedTabs materializes every persisted tab entry into a published
// WorkspaceTab skeleton and returns the tabs whose controller must be built.
func (a *App) restorePersistedTabs(ctx context.Context, f desktopTabsFile) []*WorkspaceTab {
	var admission, create, state, publish time.Duration
	toBuild := make([]*WorkspaceTab, 0, len(f.Tabs))
	for _, entry := range f.Tabs {
		// Task 186: a persisted tab sitting on one of the host's own
		// directories restores as a Global tab; otherwise its first turn would
		// index the topic under a project entry the next save strips.
		start := time.Now()
		scope, workspaceRoot := normalizeWorkspaceScope(entry.Scope, entry.WorkspaceRoot)
		releaseAdmission, admissionErr := a.beginProjectRuntimeAdmission(scope, workspaceRoot)
		admission += time.Since(start)
		if admissionErr != nil {
			continue
		}
		start = time.Now()
		a.mu.Lock()
		id := a.restoredTabIDLocked(entry.ID)
		a.mu.Unlock()
		admission += time.Since(start)

		start = time.Now()
		var tab *WorkspaceTab
		if scope == "project" {
			tab = a.createTabEntryWithID(scope, workspaceRoot, entry.TopicID, id)
		} else {
			tab = a.createTabEntryWithID("global", globalTabWorkspaceRoot(), entry.TopicID, id)
		}
		create += time.Since(start)
		start = time.Now()
		tab.Model = entry.Model
		tab.Effort = cloneStringPtr(entry.Effort)
		// The role entry seeds the quality floor: delivery (and legacy
		// delivery labels) raise it; light folds to standard.
		if entry.QualityFloor == control.QualityFloorDelivery {
			tab.QualityFloor = control.QualityFloorDelivery
		} else {
			tab.QualityFloor = ""
		}
		tab.Mode = persistedTabMode(entry.Mode)
		// Validate the persisted goal against the session's goal-state sidecar:
		// a typed /new or /clear rotates the session without passing
		// App.NewSession/ClearSession, so entry.Goal can be stale.
		tab.Goal = runningTabSessionGoal(strings.TrimSpace(entry.SessionPath), strings.TrimSpace(entry.Goal))
		tab.ToolApprovalMode = normalizeToolApprovalMode(entry.ToolApprovalMode)
		if tab.ToolApprovalMode == control.ToolApprovalAsk && tabModeHasAutoApproveTools(entry.Mode) {
			tab.ToolApprovalMode = control.ToolApprovalYolo
		}
		// tl2245 (fork issue #122): the constructor above already lit the
		// Autopilot posture from the new-session default — when
		// default_tool_approval_mode=yolo a fresh tab starts unattended
		// (task 325, by design). A persisted tab must not inherit that
		// construction-time posture: the user's last intent lives in the tab
		// entry (and the goal-state sidecar), so the restore starts from zero
		// and the reconcile below is the only path that re-arms the fields.
		// Without this, an attended entry with no sidecar marker keeps the
		// constructor's true alive to the UI — and settleRestoredTabSkeleton
		// immediately saves it back into desktop-tabs.json, making the false
		// engage permanent.
		tab.Autopilot = false
		tab.AutopilotMaxRuntime = 0
		tab.AutopilotApprovalGrace = 0
		tab.AutopilotAskTimeoutEnabled = false
		tab.AutopilotAskWait = 0
		tab.AutopilotAskAutoContinue = false
		// Task 49 A2 + 465 (X4 断点 C): the tab entry column and goal-state
		// sidecar feed the unattended flag, then the task-325 gate has the
		// final say: a persisted unattended run returns only under yolo.
		// tl1795 restore reconcile: the persisted tab entry is the user's last
		// tier intent — the task-595 switch wrote it when the leave landed. A
		// goal-state sidecar that still says "unattended" is the earlier run's
		// marker; resurrecting autopilot from it re-arms the 15s ask
		// self-answer behind a YOLO composer. The entry (attended) wins; the
		// stale marker is logged and noticed, not silently obeyed.
		sidecarAutopilot := tabSessionAutopilot(strings.TrimSpace(entry.SessionPath))
		restoreReconciledAttended := !entry.Autopilot && sidecarAutopilot
		if restoreReconciledAttended {
			slog.Info("[autopilot-restore] reconcile: persisted tab posture is attended; stale unattended sidecar not re-armed",
				"tab", tab.ID, "session", tab.SessionPath)
		} else if entry.Autopilot || sidecarAutopilot {
			if on, maxRuntime, grace, askEnabled, askWait, askAutoContinue := desktopAutopilotDefaults(); on {
				tab.Autopilot, tab.AutopilotMaxRuntime, tab.AutopilotApprovalGrace, tab.AutopilotAskTimeoutEnabled, tab.AutopilotAskWait, tab.AutopilotAskAutoContinue = gateRestoredAutopilotDefaults(on, maxRuntime, grace, askEnabled, askWait, askAutoContinue, tab.ToolApprovalMode)
			}
		}
		tab.SessionPath = strings.TrimSpace(entry.SessionPath)
		// tl 1266 方向①：恢复时点实体存在性判定——此刻是唯一知道「这条路径
		// 来自上一进程，文件该在而不在」的时刻。查无则把那条路径本身记为标记
		// （只对同一路径生效，轮换自动失活）：该 tab 由 tabMeta/Meta 投影为
		// 「已断开」可见态，受理链（方向③）据此拒绝提交。本进程新建的 tab
		// 不经过这里，不带标记，首发消息不受断开守卫影响。
		if tabSessionDisconnectedForPath(tab.SessionPath, true) {
			tab.RestoredMissingPath = tab.SessionPath
		}
		tab.ReadOnly = entry.ReadOnly
		restoreTabPinnedContext(tab, entry.PinnedFiles)
		tab.Takeover.Spectator = entry.TakeoverSpectator
		tab.Sink = newTabSink(tab.ID, a, ctx)
		if restoreReconciledAttended {
			// tl1795: tell the user why a formerly unattended session came
			// back attended (best effort — a missing sink drops it).
			event.EmitEvent(tab.Sink, event.Event{Kind: event.Notice, Level: event.LevelInfo, Code: NoticeCodeAutopilotRestoreReconciled, Text: autopilotRestoreReconciledText})
		}
		state += time.Since(start)
		start = time.Now()
		a.publishRestoredTab(tab, releaseAdmission)
		publish += time.Since(start)
		toBuild = append(toBuild, tab)
	}
	slog.Info("desktop: startup tab entries restored", "tabs", len(toBuild),
		"admission_ms", admission.Milliseconds(), "create_ms", create.Milliseconds(),
		"state_ms", state.Milliseconds(), "publish_ms", publish.Milliseconds())
	return toBuild
}

// seedRestoredActiveTabIntent publishes the persisted active-tab intent into
// a.activeTabID before any restored skeleton becomes visible (tl2238: the
// restore window's activation is seeded once, up front, instead of being
// re-executed by settle over a concurrent user click).
func (a *App) seedRestoredActiveTabIntent(f desktopTabsFile) {
	if f.ActiveTab == "" {
		return
	}
	a.mu.Lock()
	a.activeTabID = f.ActiveTab
	a.mu.Unlock()
}

// settleRestoredTabSkeleton settles the active tab, publishes the restored
// skeleton event, and throttles the foreground-first controller builds.
//
// tl2238 单一真相源化: the persisted intent (f.ActiveTab) was already seeded
// into activeTabID before the skeletons published, so by the time settle runs
// the current activeTabID is either that seed or a live user click that landed
// inside the restore window. The live choice WINS — re-executing the persisted
// intent here (the old unconditional `a.activeTabID = f.ActiveTab`) was the
// second writer of the dual-source race: it reverted both the in-memory
// activeTabID and the desktop-tabs.json file over a concurrent SetActiveTab
// (tl2193 事故形态). Settle therefore only validates: keep a resolvable
// current value; fall back to the persisted intent / first ordered tab only
// when the current value points at no published tab.
func (a *App) settleRestoredTabSkeleton(f desktopTabsFile, toBuild []*WorkspaceTab, restoreStartedAt time.Time) {
	lockStart := time.Now()
	a.mu.Lock()
	lockedAt := time.Now()
	if _, ok := a.tabs[a.activeTabID]; !ok {
		if _, ok := a.tabs[f.ActiveTab]; ok {
			a.activeTabID = f.ActiveTab
		} else {
			ordered := a.orderedTabIDsLocked()
			if len(ordered) > 0 {
				a.activeTabID = ordered[0]
			}
		}
	}
	a.saveTabsLocked()
	activeTabID := a.activeTabID
	a.mu.Unlock()
	emitStart := time.Now()
	// 任务 619 ①: the skeleton is fully published — tell the frontend NOW so
	// the tab bar renders from ListTabs; the frontend also polls as a backstop
	// for the emit-before-subscribe race.
	// tl153候选（启动激活竞态根治）: the event now carries the authoritative
	// activeTabID so the frontend's in-flight remembered-tab provisional choice
	// (pre-skeleton ListTabs race) is discarded and re-aligned to this value —
	// backend activeTabID is the single source of truth for activation.
	if a.ctx != nil {
		a.runtimeEvents.Emit(a.ctx, tabsRestoredEvent, TabsRestoredEvent{ActiveTabID: activeTabID})
	}
	slog.Info("desktop: startup tab skeleton published",
		"tabs", len(toBuild),
		"active", activeTabID,
		"lock_wait_ms", lockedAt.Sub(lockStart).Milliseconds(),
		"layout_ms", emitStart.Sub(lockedAt).Milliseconds(),
		"emit_ms", time.Since(emitStart).Milliseconds(),
		"elapsed_ms", time.Since(restoreStartedAt).Milliseconds())
	// 任务 619 ②: foreground-first, lazy background (task 405 Q2 throttled
	// the storm): only the visible tab plus unattended-resume tabs build at
	// startup; the rest stay skeletons built on demand from SetActiveTab.
	restored := orderTabsActiveFirst(toBuild, activeTabID)
	// tl2502: warm the effort machine in the background (memo + snapshot +
	// fetch cache) so the first ancillary effort read skips the cold walk.
	a.warmupEffortForTabs(restored)
	sem := make(chan struct{}, startupBootConcurrency)
	for _, tab := range startupBuildSet(restored) {
		a.startTabControllerBuildThrottled(tab, sem)
	}
}

func (a *App) createTabEntry(scope, workspaceRoot, topicID string) *WorkspaceTab {
	return a.createTabEntryWithID(scope, workspaceRoot, topicID, newTabID())
}

// desktopAutopilotDefaults returns the unattended-run settings a newly-created
// desktop session starts with, read from the [desktop] preferences. tl1741：
// autopilot 实验室开关撤除，新会话一律默认 unattended；唯一保留的拒绝条件是
// 无有效 wall-clock bound（CLI 对无界 autopilot 直接拒绝，桌面同步护栏）——
// 缺失/畸形 bound 仍降级为关。The task-477 pair rides along: the ask-timeout
// sub-option switch and its wait (0 = the controller's built-in default — 15s
// under the sub-option, 10m without it). The task-544 ask auto-continue switch
// rides along too, independent of the 477 pair.
func desktopAutopilotDefaults() (bool, time.Duration, time.Duration, bool, time.Duration, bool) {
	cfg := config.LoadForEdit(config.UserConfigPath())
	maxRuntime, err := time.ParseDuration(strings.TrimSpace(cfg.Desktop.AutopilotMaxRuntime))
	if err != nil || maxRuntime <= 0 {
		return false, 0, 0, false, 0, false
	}
	var grace time.Duration
	if raw := strings.TrimSpace(cfg.Desktop.AutopilotApprovalGrace); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			grace = d
		}
	}
	askEnabled := cfg.Desktop.ExperimentalAutopilotAskTimeout
	var askWait time.Duration
	if askEnabled {
		// The config reader already clamps into 1..3600 and defaults to 15;
		// a malformed value degrades to 0 (= the controller's built-in
		// default) instead of arming an out-of-policy timeout.
		if seconds := cfg.AutopilotAskWaitSecondsEffective(); seconds > 0 {
			askWait = time.Duration(seconds) * time.Second
		}
	}
	return true, maxRuntime, grace, askEnabled, askWait, cfg.Desktop.ExperimentalAutopilotAskAutoContinue
}

func desktopNewSessionDefaults(scope, workspaceRoot string) (string, string) {
	userCfg := config.LoadForEdit(config.UserConfigPath())
	modelCfg := userCfg
	if strings.TrimSpace(scope) == "project" && strings.TrimSpace(workspaceRoot) != "" {
		if cfg, err := config.LoadForRootReadOnly(workspaceRoot); err == nil {
			modelCfg = cfg
		}
	}
	return resolveNewSessionModel(modelCfg), normalizeToolApprovalMode(userCfg.DesktopDefaultToolApprovalMode())
}

// resolveNewSessionModel picks the model a fresh session starts on. A
// default_model that resolves but has no API key in the current environment
// would boot every new tab straight into the missing-key notice, so fall
// through to the first provider that is actually configured, mirroring the
// Configured() gate in Config.ResolveModelWithFallback's fallback chain. An
// allowed chat default is preserved when every eligible provider is keyless so
// the existing missing-key notice still tells the user what to fix. When no
// desktop-accessible chat model exists, the empty result lets tab startup show
// an actionable setup error instead of re-admitting an ineligible default.
func resolveNewSessionModel(cfg *config.Config) string {
	// tl1654 (round 3): a default_model naming a deleted provider no longer
	// resurrects that connection; ResolveDesktopNewSessionModel falls through
	// to the first configured chat model instead.
	if resolved, _, ok := cfg.ResolveDesktopNewSessionModel(); ok {
		// Keep provider identity explicit at the new-session boundary: a bare
		// model id is ambiguous when two gateways expose the same model, and a
		// provider-only ref compares unequal to the canonical ref on a tab.
		if entry, found := cfg.ResolveModel(resolved); found {
			return entry.Name + "/" + entry.Model
		}
		return resolved
	}
	return ""
}

func (a *App) createTabEntryWithID(scope, workspaceRoot, topicID, id string) *WorkspaceTab {
	model, toolApprovalMode := desktopNewSessionDefaults(scope, workspaceRoot)
	// Task 325: a fresh tab may only start unattended when its approval default
	// is yolo — otherwise desktopAutopilotDefaults is refused here too.
	autopilot, maxRuntime, approvalGrace, askEnabled, askWait, askAutoContinue := desktopAutopilotDefaults()
	autopilot, maxRuntime, approvalGrace, askEnabled, askWait, askAutoContinue = gateRestoredAutopilotDefaults(autopilot, maxRuntime, approvalGrace, askEnabled, askWait, askAutoContinue, toolApprovalMode)
	tab := &WorkspaceTab{
		ID:                         id,
		Scope:                      scope,
		WorkspaceRoot:              workspaceRoot,
		TopicID:                    topicID,
		TopicTitle:                 topicTitleForTab(scope, workspaceRoot, topicID),
		TopicTitleSource:           loadTopicTitleSource(topicTitleRoot(scope, workspaceRoot), topicID),
		Model:                      model,
		QualityFloor:               "",
		Mode:                       tabModeFromAxes(false, toolApprovalMode == control.ToolApprovalYolo),
		ToolApprovalMode:           toolApprovalMode,
		Autopilot:                  autopilot,
		AutopilotMaxRuntime:        maxRuntime,
		AutopilotApprovalGrace:     approvalGrace,
		AutopilotAskTimeoutEnabled: askEnabled,
		AutopilotAskWait:           askWait,
		AutopilotAskAutoContinue:   askAutoContinue,
		DisabledMCP:                map[string]ServerView{},
	}
	wireTabHooks(tab)
	return tab
}

func (a *App) snapshotAllTabs() {
	a.mu.RLock()
	tabs := a.runtimeTabsLocked()
	a.mu.RUnlock()
	for _, t := range tabs {
		if err := a.snapshotTabDurable(t); err != nil {
			slog.Warn("desktop: snapshot all tabs failed", "tab", t.ID, "err", err)
		}
	}
}

// shutdown snapshots all tabs, saves the final window geometry, and closes tabs.
func (a *App) shutdown(context.Context) {
	if a.RemoteWindowTicket != "" {
		// Remote web window child has no local state to stop.
		return
	}
	// An updater can call shutdown concurrently with Wails and exit as soon as
	// it returns. Both callers must wait for the same final snapshot and release.
	a.lifecycle.shutdownOnce.Do(func() {
		a.shuttingDown.Store(true)
		a.cancelAllTabBuilds()
		a.stopSessionCatalog(250 * time.Millisecond)
		completeDesktopShutdown(a.lifecycle.tracker, a.shutdownBody)
	})
}

// domReady is called (via OnDomReady) after the webview finishes loading its DOM
// but before the StartHidden window is presented. It restores saved geometry,
// then delegates presentation to the platform-aware shell coordinator.
func (a *App) domReady(_ context.Context) {
	// tl 1163: the WebView2 navigation reached DOM-ready — the startup_cb →
	// dom_ready gap is the frontend page load on the process timeline.
	// Pure计时，零行为。
	boot.BootTimelineNoteMark("dom_ready")
	// JSC has installed its lazy signal handlers by this point. Restore the
	// SA_ONSTACK flags required by Go; this is a no-op outside Linux.
	webview.RepairWebKitSignalHandlers()

	if a.RemoteWindowTicket != "" {
		a.domReadyRemoteWindow()
		return
	}
	if a.desktopShell.coordinator != nil {
		a.desktopShell.coordinator.markDOMReady()
	}

	state, ok := window.LoadWindowState()
	if ok {
		// Validate saved position against current screens (Wails v2 exposes no
		// per-screen origin, so only a basic sanity check): Windows border
		// insets are legal; large off-screen positions re-center.
		maxW, maxH := 0, 0
		screens, err := runtime.ScreenGetAll(a.ctx)
		if err == nil {
			for _, sc := range screens {
				if sc.Size.Width > maxW {
					maxW = sc.Size.Width
				}
				if sc.Size.Height > maxH {
					maxH = sc.Size.Height
				}
			}
		}
		if window.WindowPositionRestorable(state, maxW, maxH) {
			runtime.WindowSetPosition(a.ctx, state.X, state.Y)
		} else {
			runtime.WindowCenter(a.ctx)
		}
	} else {
		runtime.WindowCenter(a.ctx)
	}

	if ok && state.Maximised {
		if goruntime.GOOS == "windows" {
			// Preserve the established Windows maximise -> show ordering through
			// the unified presentation plan without appending SW_RESTORE.
			a.BackgroundMaximised.Store(true)
		} else {
			runtime.WindowMaximise(a.ctx)
		}
	}

	a.showMainWindowFrom("startup_dom_ready")
	// tl 1163: the window is presented — this mark is the user-visible endpoint
	// the 941ms baseline measured (dom_ready → window_shown = geometry restore
	// + presentation). Pure计时，零行为。
	boot.BootTimelineNoteMark("window_shown")
}

func (a *App) completeFrontendStartup() {
	// tl 1163: frontend heartbeat declared the webview healthy — the
	// dom_ready → frontend_ready gap is the frontend hydrate/attach tail on
	// the process timeline. Pure计时，零行为。
	boot.BootTimelineNoteMark("frontend_ready")
	a.markDesktopHealthy()
	// 任务 824 ⑤: webview 就绪是启动链用户体感的终点；再等 10s 让各 tab 的
	// hydrate 到达（P5）与 UI apply（P6）落进收集窗，然后发 boot:summary
	// （幂等，兜底触发见 startupKickTabRestore）。纯延迟日志，零行为变更。
	procutil.GoSafe("bootSummaryAtFrontendReady", func() {
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		<-timer.C
		boot.BootTimelineEmitSummary("frontend-ready+10s")
	}, a.panicSink)
	ctx := a.ctx
	procutil.GoSafe("recordHealthyConfig", func() {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}
		if err := a.commitPendingUpdateHealth(); err != nil {
			slog.Warn("desktop: commit healthy update", "err", err)
		}
		if err := repair.RecordHealthyConfig(version); err != nil {
			slog.Debug("desktop: record last-known-good config", "err", err)
		}
		if archived, err := archiveSupersededPendingUpdateAfterReady(); err != nil {
			slog.Warn("desktop: retire superseded update", "err", err)
		} else if archived {
			slog.Info("desktop: archived superseded update transaction")
		}
	}, a.panicSink)
}

// ReportDesktopWebViewReady is the content-process heartbeat. OnDomReady proves
// native navigation completed; this bound call additionally proves that React
// and the Wails bridge are responsive after a renderer reload.
func (a *App) ReportDesktopWebViewReady() {
	if a == nil || a.shuttingDown.Load() || a.ForceQuit.Load() {
		return
	}
	if a.webView2Recovery != nil {
		a.webView2Recovery.reportReady()
	}
	a.reportLinuxWebKitFrontendReady()
	if a.desktopShell.coordinator != nil {
		first, healthy := a.desktopShell.coordinator.markFrontendHeartbeat(time.Now())
		if first {
			// tl 1181：首次心跳 ≈ 前端挂载完成点（heartbeat chunk 加载 + 首帧
			// rAF）。与 frontend_ready 区分口径——后者要等 healthy 判定（距首跳
			// ≥2s，心跳间隔 3s，实际落在首跳后 3s 的下一个 tick），所以
			// dom_ready→frontend_ready 的大头是这条健康规则的等待，不是挂载耗时。
			// 纯计时，零行为；新增 mark 不改变 frontend_ready 既有语义。
			boot.BootTimelineNoteMark("frontend_mounted")
			procutil.GoSafe("startDesktopTrayAfterFrontendReady", func() { a.startTray() }, a.panicSink)
		}
		if healthy {
			if a.desktopShell.linuxRecovery != nil {
				a.desktopShell.linuxRecovery.frontendHealthy()
			}
			a.completeFrontendStartup()
		}
	}
}

func (a *App) commitPendingUpdateHealth() error {
	if a == nil || strings.TrimSpace(a.HealthyUpdateCreatedAt) == "" ||
		strings.TrimSpace(a.HealthyUpdateTransactionID) == "" {
		return nil
	}
	return markPendingUpdateHealthyAfterReady(
		version,
		a.HealthyUpdateCreatedAt,
		a.HealthyUpdateTransactionID,
	)
}
