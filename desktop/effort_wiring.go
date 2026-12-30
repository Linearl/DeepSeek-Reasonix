package main

// effort_wiring.go — tl2087 effort 域服务的宿主面适配器（分层归属=装配，D14
// 允许的两类之一；与 catalogHost/manageHost 同款形态、独立文件并存不撞名）。
//
// 两个端口按调用逐次传入域函数（init 时拿不到 App 实例）：本文件只做转发、
// 取数与锁纪律（ManageSessionsHost 先例「锁纪律在实现内」），不含域逻辑——
// 切换算法/读机器本体在 internal/desktop/effort。

import (
	"context"
	"log/slog"
	"time"

	"reasonix/desktop/internal/desktop/collab"
	"reasonix/desktop/internal/desktop/effort"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
)

// 编译期断言：适配器满足域端口（端口增删方法时此处先红）。
var (
	_ effort.FetchHost  = effortFetchHost{}
	_ effort.SwitchHost = effortSwitchHost{}
)

// effortFetchHost adapts *App to the effort read machine's port.
type effortFetchHost struct{ a *App }

// effortSwitchHost adapts *App to the effort switch machine's port; the fetch
// face is shared (both ports' Notice/entry reads resolve to the same host).
type effortSwitchHost struct{ effortFetchHost }

// ── FetchHost：读机器的宿主面 ────────────────────────────────────────────────

// Compute is the unbounded direct read; the capability mapping lives in the
// domain (effort.InfoForEntry), the entry resolution stays root-side (the
// task-609 snapshot machinery).
func (h effortFetchHost) Compute(tabID string) effort.EffortInfo {
	return h.a.effortForTabDirect(tabID)
}

// FingerprintOf snapshots the tab-state inputs behind one effort read
// (cut&paste from the root effortServeFingerprintOf App method, tl2087).
func (h effortFetchHost) FingerprintOf(tabID string) effort.Fingerprint {
	a := h.a
	a.mu.RLock()
	defer a.mu.RUnlock()
	fp := effort.Fingerprint{}
	if tab := a.tabByIDLocked(tabID); tab != nil {
		fp.ModelRef = tab.Model
		if tab.Effort != nil {
			fp.EffortOvr = *tab.Effort
		}
		fp.BuildGen = tab.BuildGeneration
	}
	return fp
}

func (h effortFetchHost) CompactionRunning(tabID string) bool {
	return h.a.compactionRunningForTab(tabID)
}

func (h effortFetchHost) Notice(tabID, msg string) {
	h.a.noticeForTab(tabID, msg)
}

// ── task-889 phase trail hooks（trail 状态留宿主；observability only）──

func (h effortFetchHost) BeginReadPhase(tabID string) uint64 {
	return h.a.beginEffortReadPhase(tabID)
}

func (h effortFetchHost) FinishReadPhase(tabID string, gen uint64) {
	h.a.finishEffortReadPhase(tabID, gen)
}

func (h effortFetchHost) PhaseTrailString(tabID string, gen uint64) string {
	return h.a.effortPhaseTrailString(tabID, gen)
}

func (h effortFetchHost) MarkReadTimedOut(tabID string, gen uint64) {
	h.a.markEffortReadTimedOut(tabID, gen)
}

func (h effortFetchHost) ReadAfterTimeout(tabID string) bool {
	return h.a.effortReadAfterTimeout(tabID)
}

// ── SwitchHost：切换状态机的宿主面 ───────────────────────────────────────────

func (h effortSwitchHost) TabByID(tabID string) *tabcore.WorkspaceTab {
	return h.a.tabByID(tabID)
}

func (h effortSwitchHost) CurrentEntryForTab(tabID string) (*config.ProviderEntry, error) {
	return h.a.currentProviderEntryForTab(tabID)
}

func (h effortSwitchHost) ControllerForTab(tab *tabcore.WorkspaceTab) control.SessionAPI {
	return h.a.controllerForTab(tab)
}

func (h effortSwitchHost) ReconciledSessionPath(tab *tabcore.WorkspaceTab) string {
	return h.a.reconciledSessionPathForTab(tab)
}

func (h effortSwitchHost) CurrentSessionPath(tab *tabcore.WorkspaceTab) string {
	return h.a.currentSessionPathFor(tab)
}

func (h effortSwitchHost) TabRuntimeSnapshot(tab *tabcore.WorkspaceTab) tabcore.TabRuntimeSnapshot {
	return h.a.tabRuntimeSnapshot(tab)
}

func (h effortSwitchHost) TabGone(tab *tabcore.WorkspaceTab) bool {
	a := h.a
	a.mu.RLock()
	gone := tab.Removed || a.tabs[tab.ID] != tab
	a.mu.RUnlock()
	return gone
}

func (h effortSwitchHost) DeferredRebuildSequence(tabID string) uint64 {
	return h.a.deferredRebuildSequence(tabID)
}

// SerializeWithSwitchLocks runs fn under runtimeRebuildMu + tab.TurnStartMu —
// the fast-path probe window (锁纪律在实现内).
func (h effortSwitchHost) SerializeWithSwitchLocks(tab *tabcore.WorkspaceTab, fn func() (bool, error)) (bool, error) {
	a := h.a
	a.runtimeRebuildMu.Lock()
	tab.TurnStartMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	defer tab.TurnStartMu.Unlock()
	return fn()
}

// AcquireRebuildLocks acquires the rebuild locks for the background fallback;
// the release func unlocks both.
func (h effortSwitchHost) AcquireRebuildLocks(tab *tabcore.WorkspaceTab) func() {
	a := h.a
	a.runtimeRebuildMu.Lock()
	tab.TurnStartMu.Lock()
	return func() {
		a.runtimeRebuildMu.Unlock()
		tab.TurnStartMu.Unlock()
	}
}

func (h effortSwitchHost) ActiveWorkError(tab *tabcore.WorkspaceTab) error {
	return rebuildControllerActiveWorkErrorFor(h.a.controllerForTab(tab), "effort")
}

// SetTabEffort writes tab.Effort under the App lock (fast per-request hit;
// same lock pairing as the pre-tl2087 inline write).
func (h effortSwitchHost) SetTabEffort(tab *tabcore.WorkspaceTab, effortLevel string) {
	a := h.a
	a.mu.Lock()
	tab.Effort = &effortLevel
	a.mu.Unlock()
}

func (h effortSwitchHost) AttachExistingSession(tab *tabcore.WorkspaceTab, path string) bool {
	return h.a.attachExistingSessionRuntime(tab, path, h.a.ctx)
}

func (h effortSwitchHost) EnsureTabWorkspace(tab *tabcore.WorkspaceTab) error {
	return h.a.ensureTabControllerWorkspace(tab)
}

func (h effortSwitchHost) EnsureTabSessionLeaseForRebuild(tab *tabcore.WorkspaceTab, path, reason string) error {
	return h.a.ensureTabSessionLeaseForRebuild(tab, path, reason)
}

func (h effortSwitchHost) SnapshotTabForAction(tab *tabcore.WorkspaceTab, reason string) error {
	return h.a.snapshotTabForAction(tab, reason)
}

func (h effortSwitchHost) SessionPathAfterSnapshot(ctrl control.SessionAPI, fallback string) string {
	return sessionPathAfterSnapshot(ctrl, fallback)
}

func (h effortSwitchHost) LookupSharedHost(key string) *plugin.Host {
	return h.a.lookupSharedHost(key)
}

func (h effortSwitchHost) AcquireRuntimeAssemblyForRoot(workspaceRoot string) *boot.ReusedAssembly {
	return h.a.acquireRuntimeAssembly(runtimeAssemblyKeyForTab(workspaceRoot))
}

func (h effortSwitchHost) StoreRuntimeAssemblyForRoot(workspaceRoot string, assembly *boot.ReusedAssembly) {
	h.a.storeRuntimeAssembly(runtimeAssemblyKeyForTab(workspaceRoot), assembly)
}

func (h effortSwitchHost) BindControllerDisplayRecorder(ctrl *control.Controller) {
	h.a.bindControllerDisplayRecorder(ctrl)
}

func (h effortSwitchHost) ConfigureControllerRuntime(ctrl, oldCtrl control.SessionAPI, runtime tabcore.NormalizedTabRuntime) {
	configureControllerRuntime(ctrl, oldCtrl, runtime)
}

func (h effortSwitchHost) ResumeControllerRuntimeWithMessages(ctrl control.SessionAPI, messages []provider.Message, path string, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error) {
	return resumeControllerRuntimeWithMessages(ctrl, messages, path, requested)
}

// InstallSwappedController authorizes and installs the replacement under the
// App lock (cut&paste from the root swapEffortController locked block,
// tl2087; authorize fail keeps the close + lease release pairing).
func (h effortSwitchHost) InstallSwappedController(tab *tabcore.WorkspaceTab, newCtrl *control.Controller, modelRef, effortLevel, path string, restored tabcore.NormalizedTabRuntime) error {
	a := h.a
	a.mu.Lock()
	if err := a.authorizeTabReplacementLocked(tab, newCtrl, "switching effort", "effort-switch"); err != nil {
		a.mu.Unlock()
		newCtrl.Close()
		tab.ReleaseSessionLease()
		return err
	}
	tab.Ctrl = newCtrl
	tab.Model = modelRef
	tab.Effort = &effortLevel
	tab.Label = newCtrl.Label()
	tabcore.ApplyNormalizedRuntimeToTabLocked(tab, restored)
	clearTabStartupError(tab)
	tab.Ready = true
	a.supersedeTabBuildLocked(tab)
	a.saveTabsLocked()
	a.mu.Unlock()
	// The replacement is already visible. Returning an error here would
	// skip the mandatory handoff and leave the old controller running.
	persistEffort := config.EffortDisplay(&config.ProviderEntry{Effort: effortLevel})
	if err := newCtrl.PersistSessionMetadata(modelRef, persistEffort, ""); err != nil {
		slog.Warn("effort changed but session metadata was not persisted", "err", err)
	}
	return nil
}

func (h effortSwitchHost) CloseReplacedControllerAfterHandoff(newCtrl, oldCtrl control.SessionAPI) {
	closeReplacedControllerAfterHandoff(newCtrl, oldCtrl)
}

func (h effortSwitchHost) ClearDeferredRebuildVersion(tabID string, seq uint64) {
	h.a.clearDeferredRebuildVersion(tabID, seq)
}

func (h effortSwitchHost) PersistTabSessionPath(tab *tabcore.WorkspaceTab, path string) {
	h.a.persistTabSessionPath(tab, path)
}

func (h effortSwitchHost) ApplyConfigChange(mutator func(*config.Config) error) error {
	return h.a.applyConfigChange(mutator)
}

// NewEffortBootOptions assembles the boot options for the effort rebuild
// (装配面留宿主：task-974 handoff、#7575 session temp、task-128 opener、
// collab/registry 回调接线——tl1660 reuse pair 由域侧经 RuntimeReload 注入)。
func (h effortSwitchHost) NewEffortBootOptions(tab *tabcore.WorkspaceTab, snap tabcore.TabRuntimeSnapshot, modelRef, effortLevel string, oldCtrl control.SessionAPI, sharedHost *plugin.Host) boot.Options {
	a := h.a
	// Task 974: hand the outgoing controller's background-job manager and
	// write lease to the replacement (same handoff as the task-890 model
	// swap) so background jobs survive the rebuild; nil/nil falls back to a
	// fresh pair — pre-974 behavior.
	handoffJobs, handoffLease := jobsHandoffFrom(oldCtrl)
	return boot.Options{
		AutonomousUpdateController: newAutonomousUpdateController(a),
		WorktreeProjectOpener:      appWorktreeProjectOpener{app: a}, // 任务128：会话自主建项目——注册为项目并开后台 tab
		Model:                      modelRef,
		Autopilot:                  tab.Autopilot,
		MaxRuntime:                 tab.AutopilotMaxRuntime,
		AutopilotApprovalGrace:     tab.AutopilotApprovalGrace,
		AutopilotAskTimeoutEnabled: tab.AutopilotAskTimeoutEnabled,
		AutopilotAskWait:           tab.AutopilotAskWait,
		AutopilotAskAutoContinue:   tab.AutopilotAskAutoContinue,
		RequireKey:                 false,
		StatsSource:                "desktop",
		TaskStore:                  a.taskStore(),
		OnConfigLoadWarnings:       a.configLoadWarningsHandler(),
		Sink:                       snap.Sink,
		WorkspaceRoot:              snap.WorkspaceRoot,
		SessionDir:                 sessionDirForSnapshot(snap),
		EffortOverride:             &effortLevel,
		SharedHost:                 sharedHost,
		MCPHostProfile:             plugin.HostProfileDesktopApps,
		CleanupPendingReconciler:   a.reconcileDesktopCleanupPending,
		SubagentParentLive:         a.subagentParentProbeForBuild(tab),
		SessionRecoveryMeta:        a.tabSessionRecoveryMeta(tab),
		PinnedContextLoader:        pinnedContextLoader(snap.WorkspaceRoot),
		OnSessionRecovered:         a.handleTabSessionRecovered(tab),
		OnSessionTransition:        a.handleTabSessionTransition(tab),
		OnSessionPromoted:          a.handleTabSessionPromoted(tab),
		BeforeInboxDispatch:        a.beforeInboxDispatch,
		OnInboxDispatchExhausted:   a.inboxDispatchExhausted,
		OnSessionTitleChanged:      a.onSessionTitleChanged,
		OnCreateCollabSession:      a.createCollabSession,
		OnSessionStatus:            a.collabSessionStatus,
		OnSessionWorkDetail:        a.collabSessionWorkDetail,
		OnSessionInfo:              a.collabSessionInfo,
		OnSessionMetadata:          a.collabSessionMetadata,
		OnSessionGroup:             a.collabSessionGroup,
		OnSessionGroupMatch:        a.collabSessionGroupMatch,
		OnSessionVersions:          a.collabSessionVersions,
		OnAdoptSessionVersion:      a.collabAdoptSessionVersion,
		OnSessionStop:              a.collabSessionStop,
		OnSessionSetModel:          a.collabSessionSetModel,
		OnSessionReopen:            a.collabSessionReopen,
		OnSessionRelease:           a.collabSessionRelease,
		OnSessionTurnStatus:        a.collabSessionTurnStatus,
		OnCascadeDelegate:          cascadeDelegateFor,
		AskApprovalRecorder:        collab.AskApprovalMailRecorder(),
		OnCascadeSourceCapability:  cascadeSourceCapabilityFor,
		OnFallbackSwitch:           a.fallbackSwitch,
		OnDeleteSession:            a.deleteCollabSession,
		OnTrashList:                a.agentTrashList,
		OnTrashRestore:             a.agentTrashRestore,
		OnRegistryShellProbe:       a.resolveRegistryShell,
		OnRegistryShellTrash:       a.trashRegistryShell,
		OnRenameSession:            a.renameCollabSession,
		OnMoveTopicToGroup:         a.moveCollabTopicToGroup,
		OnManageSessions:           a.AgentManageSessions,
		// Keep the private temporary directory across effort switches (#7575).
		SessionTemp: sessionTempFromController(oldCtrl),
		// Task 974: the shared pair keeps background jobs alive across the swap.
		Jobs:           handoffJobs,
		WorkspaceLease: handoffLease,
	}
}

func (h effortSwitchHost) BootContext() context.Context {
	return h.a.bootContext()
}

func (h effortSwitchHost) NotifyApplying(tab *tabcore.WorkspaceTab) {
	h.a.notifyTabEffortApplying(tab)
}

func (h effortSwitchHost) NotifySettled(tab *tabcore.WorkspaceTab) {
	h.a.notifyTabEffortSettled(tab)
}

func (h effortSwitchHost) NotifyRuntimeRebuilt(tab *tabcore.WorkspaceTab) {
	h.a.notifyTabRuntimeRebuilt(tab)
}

func (h effortSwitchHost) NotifyMetaRefresh(tab *tabcore.WorkspaceTab) {
	h.a.notifyTabMetaRefresh(tab)
}

func (h effortSwitchHost) WarnTab(tabID, msg string) {
	h.a.warnForTab(tabID, msg)
}

func (h effortSwitchHost) GoSafe(name string, fn func()) {
	procutil.GoSafe(name, fn, h.a.panicSink)
}

func (h effortSwitchHost) LogRuntimeBuildEnd(trigger string, buildStart time.Time, sharedHostReused bool, extra ...any) {
	logRuntimeBuildEnd(trigger, buildStart, sharedHostReused, extra...)
}
