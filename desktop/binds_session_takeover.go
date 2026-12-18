package main

// binds_session_takeover.go — session 域绑定卷·接管与存储模式面（tl2011 D 批纯移动拆分，源 binds_session.go）。
// storage boot mode/读侧切换、local serve 收养、takeover fence、tab 接管状态、观众升降级。
// 方法体逐字节搬运零变更。

// binds_session.go — tl2065 binds 收拢卷2（session 域）。
// 28 根文件 153 方法物理收拢：字节级 cut&paste，零行为变更（session_shims.go 垫片件随件跳过）。
// 守卫核对：tl1208 豁免表 (文件,函数) 双键与本卷零交集；根 *.go glob 扫描面自动含新卷文件。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 153 方法，字节级搬运（cut&paste）。

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
)

// sessionStorageBootMode returns the conversation-store mode this process
// started with. It is captured on first use — the first settings read after
// startup — and never changes afterwards, so the settings view can tell a
// configured mode apart from the mode the running process actually uses.
func (a *App) sessionStorageBootMode(current string) string {
	if a == nil {
		return current
	}
	a.SessionStorageModeMu.Lock()
	defer a.SessionStorageModeMu.Unlock()
	if !a.SessionStorageBootSet {
		a.SessionStorageBootValue = current
		a.SessionStorageBootSet = true
	}
	return a.SessionStorageBootValue
}

// setSessionStorageMode validates and persists a mode change, then records it in
// the audit log. It returns the mode that was configured before the call and the
// normalized mode now stored. Validation refuses an upgrade that would skip the
// dual-write stages (task 155: every session must be mirrored at least once
// before the read side trusts v4).
func (a *App) setSessionStorageMode(mode string) (string, string, error) {
	normalized, ok := config.NormalizeSessionStorageMode(mode)
	if !ok {
		return "", "", fmt.Errorf("session storage: %q is not a mode (use %s)",
			mode, strings.Join(config.SessionStorageModes, ", "))
	}
	unlock := config.LockUserConfigEdits()
	defer unlock()
	cfg, path, err := a.loadDesktopUserConfigForEdit()
	if err != nil {
		return "", "", err
	}
	previous := config.SessionStorageMode(cfg)
	if err := config.ValidateSessionStorageTransition(previous, normalized, config.SessionStorageHistoryModes()); err != nil {
		return previous, normalized, err
	}
	if err := cfg.SetSessionStorage(normalized); err != nil {
		return previous, normalized, err
	}
	if err := cfg.SaveTo(path); err != nil {
		return previous, normalized, err
	}
	if previous == normalized {
		return previous, normalized, nil
	}
	// Audit every switch (time/from/to/restart) together with the pre-switch
	// inventory of both stores, so a rollback can be checked against what the
	// switch started from. Telemetry never fails the settings write.
	snapshot := config.SessionStorageSnapshot()
	if err := config.AppendSessionStorageChange(config.SessionStorageChange{
		From:    previous,
		To:      normalized,
		Source:  "settings-ui",
		Restart: config.SessionStorageNeedsRestart(previous, normalized),
		V3Count: snapshot.V3Count,
		V3Bytes: snapshot.V3Bytes,
		V4Count: snapshot.V4Count,
		V4Bytes: snapshot.V4Bytes,
	}); err != nil {
		slog.Warn("desktop: session storage audit write failed", "err", err)
	}
	return previous, normalized, nil
}

// applySessionStorageReadSide points every live controller's v4 bridge at the
// configured read side. Only the read dimension can move under a running
// process: modes 2 and 3 write the same pair and differ in which copy history
// prefers, and each read consults the flag.
func (a *App) applySessionStorageReadSide(mode string) {
	if a == nil {
		return
	}
	readsV4 := config.SessionV4ReadsEnabledForMode(mode)
	a.mu.Lock()
	tabs := make([]*WorkspaceTab, 0, len(a.tabs)+len(a.detachedSessions))
	for _, tab := range a.tabs {
		tabs = append(tabs, tab)
	}
	for _, tab := range a.detachedSessions {
		tabs = append(tabs, tab)
	}
	a.mu.Unlock()
	for _, tab := range tabs {
		if tab == nil {
			continue
		}
		ctrl, ok := a.controllerForTab(tab).(*control.Controller)
		if !ok || ctrl == nil {
			continue
		}
		if bridge := ctrl.SessionV4(); bridge != nil {
			bridge.SetReadsV4(readsV4)
		}
	}
}

func (a *App) adoptSessionFromLocalServe(tabID, sessionPath string) {
	if a.adoptSessionFromLocalServeOnce(tabID, sessionPath) {
		return
	}
	// The announce can race a restart, token rotation, or transient discovery.
	// Retry once after backoff while the tab still shows the session; otherwise
	// the remote side can see the foreign lease but cannot reclaim it cleanly.
	time.AfterFunc(serveProbeBackoffWindow, func() {
		if tab := a.tabByID(tabID); tab != nil && !tab.ReadOnly &&
			strings.TrimSpace(tabCurrentSessionPath(tab)) == strings.TrimSpace(sessionPath) {
			a.adoptSessionFromLocalServeOnce(tabID, sessionPath)
		}
	})
}

// adoptSessionFromLocalServeOnce 委托包内协议体（原 App 方法体整迁
// session.AdoptSessionFromLocalServeOnce；栅栏 begin/commit 经 host 回调回壳）。
func (a *App) adoptSessionFromLocalServeOnce(tabID, sessionPath string) bool {
	return session.AdoptSessionFromLocalServeOnce(a.takeoverHost(), a.takeover, tabID, sessionPath)
}

func (a *App) beginTakeoverAdopt(tabID, sessionPath, key string) (takeoverAdoptFence, bool) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	fence := takeoverAdoptFence{Tab: tab}
	valid := tab != nil && !tab.ReadOnly && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key && tab.Sink != nil
	if valid {
		fence.Sink = tab.Sink
		fence.Epoch = a.runtimeEpochForTabLocked(tab)
	}
	a.mu.RUnlock()
	if !valid {
		return takeoverAdoptFence{}, false
	}
	return a.takeover.BeginAdoptReservation(key, fence)
}

// commitTakeoverAdopt publishes an adoption only while the initiating tab,
// runtime epoch, session path, sink, and adoption revision are all current.
// runtimeRebuildMu closes the final validation-to-attach gap against session
// switches; an older overlapping /adopt response loses to the latest revision.
// （原注释随走；注册表半段=session.CommitAdoptPublish）
func (a *App) commitTakeoverAdopt(fence takeoverAdoptFence, key, tabID, sessionPath string, record takeoverServeRecord, client *http.Client, grant takeoverGrant) bool {
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	valid := tab != nil && tab == fence.Tab && !tab.ReadOnly && tab.Sink == fence.Sink &&
		a.runtimeEpochForTabLocked(tab) == fence.Epoch && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key
	a.mu.RUnlock()
	if !valid {
		return false
	}
	return session.CommitAdoptPublish(a.takeover, a.takeoverHost(), fence, key, tabID, sessionPath, record, client, grant)
}

func (a *App) takeoverTabState(tab *WorkspaceTab) takeoverTabState {
	if a == nil || tab == nil {
		return takeoverTabUnavailable
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.takeoverTabStateLocked(tab)
}

func (a *App) takeoverTabStateAt(tab *WorkspaceTab, epoch, path string) takeoverTabState {
	if a == nil || tab == nil {
		return takeoverTabUnavailable
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.runtimeEpochForTabLocked(tab) != epoch || sessionRuntimeKey(tabCurrentSessionPath(tab)) != sessionRuntimeKey(path) {
		return takeoverTabUnavailable
	}
	return a.takeoverTabStateLocked(tab)
}

// takeoverTabStateLocked 三态谓词：registered=「tab 仍在注册表」在本壳锁契约内
// 装配（调用方须已持 a.mu——原 Locked 契约随符号走），判定本体迁包。
func (a *App) takeoverTabStateLocked(tab *WorkspaceTab) takeoverTabState {
	return session.TakeoverTabStateOf(tab, a.tabs[tab.ID] == tab)
}

func (a *App) markLocalTakeoverSpectator(tab *WorkspaceTab) {
	if a == nil || tab == nil {
		return
	}
	marked := false
	a.mu.Lock()
	if a.tabs[tab.ID] == tab && !tab.Removed {
		tab.ReadOnly = true
		tab.Takeover.Spectator = true
		a.saveTabsLocked()
		marked = true
	}
	a.mu.Unlock()
	if marked {
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
	}
}

func (a *App) failLocalSpectatorTakeover(
	key string,
	lease *agent.SessionLease,
	record takeoverServeRecord,
	client *http.Client,
	grant takeoverGrant,
	cause error,
) error {
	if lease == nil {
		return cause
	}
	if mirror := a.takeoverMirrorForKey(key); mirror != nil {
		mirror.ReturnLeaseAfterFailedTakeover(lease)
		return cause
	}
	if err := lease.ReleaseForHandoff(grant.SourceWriterID, grant.ReturnHandoffID); err != nil {
		lease.Release()
		return fmt.Errorf("%w (return reclaimed lease: %w)", cause, err)
	}
	a.endFailedTakeover(record, client, grant)
	return cause
}

// promoteLocalTakeoverSpectator completes the A -> B -> A handoff. The old
// read-only controller stays published until a freshly loaded replacement is
// fully built and authorized, so any failure leaves a usable spectator rather
// than a half-promoted writer.
//
// The caller holds runtimeRebuildMu and has already received grant from Serve.
// （原注释随走；体留 main=runtime 重建事务编排，takeover 域触点经壳）
func (a *App) promoteLocalTakeoverSpectator(
	tab *WorkspaceTab,
	path, sourceEpoch string,
	record takeoverServeRecord,
	client *http.Client,
	grant takeoverGrant,
) error {
	a.runtimeAdmissionMu.Lock()
	defer a.runtimeAdmissionMu.Unlock()
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()

	a.mu.RLock()
	valid := a.tabs[tab.ID] == tab && !tab.Removed && tab.Ctrl != nil && tab.ReadOnly && tab.Takeover.Spectator &&
		a.runtimeEpochForTabLocked(tab) == sourceEpoch &&
		sessionRuntimeKey(tabCurrentSessionPath(tab)) == sessionRuntimeKey(path)
	source := snapshotTabRuntimeLocked(tab)
	a.mu.RUnlock()
	if !valid || tab.SessionLeaseRuntimeKey() != "" || controllerHasActiveRuntimeWork(source.Ctrl) {
		a.endFailedTakeover(record, client, grant)
		return fmt.Errorf("tab changed while reclaiming the session; retry")
	}

	lease, err := agent.TryAcquireSessionLeaseWithHandoff(path, grant.SourceWriterID, grant.HandoffID)
	if err != nil {
		a.endFailedTakeover(record, client, grant)
		return userFacingSessionLeaseError("", err)
	}
	key := sessionRuntimeKey(path)
	a.registerTakeoverMirror(key, tab.ID, path, record, client, grant)

	// Reload only after targeted acquisition: Serve may have appended the last
	// remote turn immediately before publishing the handoff reservation.
	loaded, err := loadResumableSession(path)
	if err != nil {
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("reload reclaimed session: %w", err))
	}
	var candidate *sessionRebindCandidate
	if build := takeoverBuildLocalSpectatorCandidateForTest; build != nil {
		candidate, err = build(a, tab, source, path, loaded)
	} else {
		candidate, err = a.buildSessionRebindCandidate(tab, source, path, loaded, loadTabSessionProfile(path), false)
	}
	if err != nil {
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("rebuild reclaimed session: %w", err))
	}
	committed := false
	defer func() {
		if !committed {
			candidate.close()
		}
	}()
	desiredRuntime := source.NormalizedRuntime()
	configureControllerRuntime(candidate.ctrl, source.Ctrl, desiredRuntime)
	restoredRuntime, err := normalizeRestoredControllerRuntime(candidate.ctrl, desiredRuntime)
	if err != nil {
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("restore reclaimed runtime: %w", err))
	}
	candidate.runtime = restoredRuntime

	a.mu.Lock()
	valid = a.tabs[tab.ID] == tab && !tab.Removed && tab.Ctrl == source.Ctrl && tab.ReadOnly && tab.Takeover.Spectator &&
		a.runtimeEpochForTabLocked(tab) == sourceEpoch &&
		sessionRuntimeKey(tabCurrentSessionPath(tab)) == key
	if !valid || tab.SessionLeaseRuntimeKey() != "" {
		a.mu.Unlock()
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("tab changed while reclaiming the session; retry"))
	}
	if err := bindCandidateWriteAuthority(candidate.ctrl, lease); err != nil {
		a.mu.Unlock()
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("bind reclaimed session authority: %w", err))
	}
	oldCtrl, oldSink := tab.Ctrl, tab.Sink
	tabAdoptSessionLease(tab, lease)
	tab.Ctrl = candidate.ctrl
	tab.Sink = candidate.sink
	tab.SessionPath = path
	tab.Model = candidate.model
	tab.Label = candidate.ctrl.Label()
	applyNormalizedRuntimeToTabLocked(tab, candidate.runtime)
	tab.Takeover.Spectator = false
	tab.Ready = true
	clearTabStartupError(tab)
	tab.ActivityStatus = ""
	tab.ReplaceTelemetry(candidate.telemetry, key)
	if tab.Sink != nil {
		sinkRebind(tab.Sink, tab.ID, newHostApp(a), tab.SessionGeneration)
		tab.Sink.SetContext(a.ctx)
	}
	a.supersedeTabBuildLocked(tab)
	newEpoch := a.advanceSessionRuntimeEpochLocked(tab)
	a.saveTabsLocked()
	candidate.ctrl = nil
	candidate.sink = nil
	committed = true
	a.mu.Unlock()

	// Reopen the terminal/input capability gate only after the replacement and
	// its write authority are visible as one committed runtime.
	a.setTabReadOnly(tab.ID, false)
	a.attachTakeoverMirror(tab.ID, path)
	if oldSink != nil {
		sinkRebind(oldSink, "", nil)
		oldSink.ClearContext()
	}
	if oldCtrl != nil {
		oldCtrl.Close()
	}
	a.persistTabSessionPath(tab, path)
	a.notifyTabRuntimeRebuiltAtEpoch(tab, newEpoch)
	a.emitReady(a.ctx, tab.ID)
	return nil
}
