package main

import (
	"fmt"
	"net/http"

	"reasonix/internal/agent"
)

var takeoverBuildLocalSpectatorCandidateForTest func(*App, *WorkspaceTab, tabRuntimeSnapshot, string, *agent.Session) (*sessionRebindCandidate, error)

type takeoverTabState uint8

const (
	takeoverTabUnavailable takeoverTabState = iota
	takeoverTabStartupBlocked
	takeoverTabLocalSpectator
)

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

func (a *App) takeoverTabStateLocked(tab *WorkspaceTab) takeoverTabState {
	if a.tabs[tab.ID] != tab || tab.Removed {
		return takeoverTabUnavailable
	}
	if tab.Ctrl == nil && tab.StartupErrLeaseHeld {
		return takeoverTabStartupBlocked
	}
	if tab.Ctrl != nil && tab.ReadOnly && tab.Takeover.Spectator {
		return takeoverTabLocalSpectator
	}
	return takeoverTabUnavailable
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
		mirror.returnLeaseAfterFailedTakeover(lease)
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
