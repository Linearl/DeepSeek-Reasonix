package main

import (
	"errors"
	"fmt"
	"log/slog"
	"reasonix/desktop/internal/desktop/tabcore"
	"strings"
	"sync"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/serve"
)

func (a *App) handoffTabRecoveryLease(tab *WorkspaceTab, recoveryPath string) error {
	if tab == nil || tab.ReadOnly {
		return nil
	}
	transition, err := a.reserveSessionRuntimePath(tab, recoveryPath)
	if err != nil {
		return fmt.Errorf("acquire recovery session lease: %w", userFacingSessionLeaseError("", err))
	}
	oldLease, err := tabHandoffSessionLease(tab, recoveryPath)
	if err != nil {
		a.rollbackSessionRuntimePath(transition)
		slog.Warn("desktop: acquire recovery session lease", "path", recoveryPath, "err", err)
		reason := "lease_unavailable"
		if errors.Is(err, agent.ErrSessionLeaseHeld) {
			reason = "lease_held"
		}
		_ = agent.UpdateBranchMeta(recoveryPath, false, func(meta *agent.BranchMeta) error {
			meta.VersionKind = agent.VersionRecovery
			meta.VersionState = agent.VersionPending
			return nil
		})
		a.emitRuntimeEvent("session:recovery-failed", sessionRecoveryFailedEvent{
			Reason: reason, ConversationID: tab.TopicID, TopicID: tab.TopicID,
			RecoveryPath:  recoveryPath,
			WorkspaceRoot: tab.WorkspaceRoot,
			CanContinue:   false, RecoveryPending: true,
		})
		return fmt.Errorf("acquire recovery session lease: %w", userFacingSessionLeaseError("", err))
	}
	if err := bindTabWriteAuthority(tab, tab.Ctrl); err != nil {
		newLease := tabSwapSessionLease(tab, oldLease)
		_ = bindTabWriteAuthority(tab, tab.Ctrl)
		a.rollbackSessionRuntimePath(transition)
		if newLease != nil {
			newLease.Release()
		}
		return fmt.Errorf("bind recovery session authority: %w", err)
	}
	a.commitSessionRuntimePath(transition)
	if oldLease != nil {
		go oldLease.Release()
	}
	return nil
}

// handleTabSessionTransition moves a tab's lease and binds the unpublished
// target Session before its controller switches paths. The source controller
// remains fully usable when any acquisition or bind step fails.
func (a *App) handleTabSessionTransition(tab *WorkspaceTab) func(control.SessionTransitionInfo) error {
	return func(info control.SessionTransitionInfo) error {
		if tab == nil || tab.ReadOnly {
			return nil
		}
		if info.Reason == "fork" || info.Reason == "branch" {
			if err := copyPinnedContextState(info.OriginalPath, info.TargetPath); err != nil {
				return fmt.Errorf("copy pinned context to %s: %w", info.Reason, err)
			}
		}
		pinnedState, err := loadPinnedContextState(info.TargetPath)
		if err != nil {
			return fmt.Errorf("load target pinned context: %w", err)
		}
		transition, err := a.reserveSessionRuntimePath(tab, info.TargetPath)
		if err != nil {
			return fmt.Errorf("acquire target session lease: %w", userFacingSessionLeaseError("", err))
		}
		oldLease, err := tabHandoffSessionLease(tab, info.TargetPath)
		if err != nil {
			a.rollbackSessionRuntimePath(transition)
			return fmt.Errorf("acquire target session lease: %w", userFacingSessionLeaseError("", err))
		}
		tab.SessionLeaseMu.Lock()
		lease := tab.SessionLease
		tab.SessionLeaseMu.Unlock()
		if err := info.BindWriteAuthority(lease); err != nil {
			newLease := tabSwapSessionLease(tab, oldLease)
			a.rollbackSessionRuntimePath(transition)
			if newLease != nil {
				newLease.Release()
			}
			return fmt.Errorf("bind target session authority: %w", err)
		}
		a.mu.Lock()
		if tab.Removed || !a.runtimeOwnerLiveLocked(transition.runtime) || !a.commitSessionRuntimePathLocked(transition) {
			a.mu.Unlock()
			newLease := tabSwapSessionLease(tab, oldLease)
			a.rollbackSessionRuntimePath(transition)
			if newLease != nil {
				newLease.Release()
			}
			return fmt.Errorf("bind target session: tab runtime changed; retry")
		}
		tab.SessionPath = canonicalTabSessionPath(info.TargetPath)
		// Rotations initiated inside the controller (e.g. /extract's NewSession)
		// bypass the desktop ClearSession wrapper, so the tab-local generation
		// must bump here: the frontend watches it to re-hydrate the transcript
		// onto the rotated session instead of keeping the stale one.
		tab.SessionGeneration++
		if a.tabs[tab.ID] == tab {
			a.saveTabsLocked()
		}
		a.mu.Unlock()
		if oldLease != nil {
			go oldLease.Release()
		}
		info.OnCommit(func() {
			tab.SetPinnedFiles(pinnedState.Files)
			a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
		})
		a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(info.TargetPath))
		return nil
	}
}

// takeoverPromptTimeout bounds one desktop prompt. It aligns with the 539
// T2 window (SessionTakeoverYieldWindow): the user can watch the notice at
// leisure because accepting no longer interrupts the running turn. Serve's
// takeover poll waits the same window for the yield.
var takeoverPromptTimeout = agent.SessionTakeoverYieldWindow

// takeoverPromptTimeoutForTest lets tests shrink the blocking window.
var takeoverPromptTimeoutForTest = takeoverPromptTimeout

// takeoverDecisionReq is one pending remote-takeover prompt handed to the
// App-owned sink (task 36 Phase 1). Reply receives the user's verdict.
// VetoWindowMs (tl1854 R3) carries the gate's veto window so the frontend
// countdown matches the Go deadline exactly — the deadline means ALLOW now,
// so the dialog's auto-resolution must never race the gate as a rejection.
type takeoverDecisionReq struct {
	Marker       string
	Path         string
	From         string
	VetoWindowMs int
	Reply        chan bool
}

var (
	takeoverBridgeMu   sync.Mutex
	takeoverPromptSink func(req takeoverDecisionReq)
	takeoverPending    = map[string]chan bool{}
)

// RegisterTakeoverPromptSink installs the App-owned emitter. Call once at
// startup; a nil sink keeps the historical immediate-yield fallback for
// headless/test processes.
func RegisterTakeoverPromptSink(fn func(req takeoverDecisionReq)) {
	takeoverBridgeMu.Lock()
	takeoverPromptSink = fn
	takeoverBridgeMu.Unlock()
}

// SubmitTakeoverDecision answers a pending request from the frontend. It
// returns false when no request is waiting (stale dialog, double click).
func SubmitTakeoverDecision(marker string, accept bool) bool {
	takeoverBridgeMu.Lock()
	reply, ok := takeoverPending[marker]
	delete(takeoverPending, marker)
	takeoverBridgeMu.Unlock()
	if !ok {
		return false
	}
	select {
	case reply <- accept:
	default:
	}
	return true
}

func registerTakeoverPending(marker string) chan bool {
	takeoverBridgeMu.Lock()
	defer takeoverBridgeMu.Unlock()
	reply := make(chan bool, 1)
	takeoverPending[marker] = reply
	return reply
}

func unregisterTakeoverPending(marker string) {
	takeoverBridgeMu.Lock()
	delete(takeoverPending, marker)
	takeoverBridgeMu.Unlock()
}

// yieldSessionLeaseToTakeover was the interrupt-style handoff (cancel the
// turn, wait ≤3s, release immediately). Task 539 replaced it with the
// yielding state machine in session_yielding.go: the lease is kept until the
// turn finishes, then released with a handoff reservation — see
// beginSessionYieldToTakeover.

// ResolveTakeoverDecision is the frontend's answer to an app:takeover-request
// prompt (task 36 Phase 1). A stale or duplicate answer returns false and
// changes nothing.
func (a *App) ResolveTakeoverDecision(marker string, accept bool) bool {
	return SubmitTakeoverDecision(strings.TrimSpace(marker), accept)
}

// remoteHeldSessions mirrors serve's SESSION-scope device lease into this
// process (tl1854 R5/S5, narrowing task 36's device-level flag): each entry
// is a canonical session path a remote device currently holds write
// authority for. Runtime-only state — never persisted; enforcement itself is
// serve's session-scoped submit rejection, this map only drives UI state.
// The old global remoteDeviceReadOnly flag (and its RemoteDeviceReadOnly
// accessor) died here: it had no consumer left and its all-app read-only
// effect contradicts the session-level semantics (a takeover must leave the
// desktop's other sessions untouched).
var (
	remoteHeldSessionsMu sync.Mutex
	remoteHeldSessions   = map[string]bool{}
)

// RemoteDeviceHoldsSession reports whether a remote device currently holds
// the named session's write authority (runtime-only UI state).
func RemoteDeviceHoldsSession(session string) bool {
	session = strings.TrimSpace(session)
	if session == "" {
		return false
	}
	remoteHeldSessionsMu.Lock()
	defer remoteHeldSessionsMu.Unlock()
	return remoteHeldSessions[agent.CanonicalSessionPath(session)]
}

// registerRemoteWriteAuthorityHook observes serve's session-scope device
// lease (same process). held=true marks the session held and releases ONLY
// the tabs on that session so no local writer races the device; held=false
// clears the session (or, for a legacy device-wide release with an empty
// session, the whole set) and the next local message reacquires leases
// normally.
func (a *App) registerRemoteWriteAuthorityHook() {
	serve.SetRemoteWriteAuthorityHook(a.handleRemoteWriteAuthority)
}

// handleRemoteWriteAuthority is the hook body (its own method so tests can
// drive the exact production wiring without re-registering the seam).
func (a *App) handleRemoteWriteAuthority(deviceID string, held bool, session string) {
	remoteHeldSessionsMu.Lock()
	if held {
		if session != "" {
			remoteHeldSessions[agent.CanonicalSessionPath(session)] = true
		}
	} else if session == "" {
		// Legacy device-wide release: clear everything the device could
		// have held (conservative; matches the pre-tl1854 global flag).
		remoteHeldSessions = map[string]bool{}
	} else {
		delete(remoteHeldSessions, agent.CanonicalSessionPath(session))
	}
	remoteHeldSessionsMu.Unlock()
	slog.Info("desktop: remote write authority", "device", deviceID, "held", held, "session", session)
	if held {
		if session == "" {
			// No known session: with the global effect gone there is
			// nothing safe to release app-wide — a takeover that matters
			// always names its session (S5 non-goal: never resurrect the
			// all-tabs release).
			slog.Warn("desktop: remote write authority held without a session; no tab leases released", "device", deviceID)
		} else {
			a.releaseTabSessionLeasesForSession(session)
		}
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, "app:remote-write-authority", map[string]any{
		"device":  deviceID,
		"held":    held,
		"session": session,
	})
}

// releaseTabSessionLeasesForSession walks ONLY the tabs currently on the
// taken-over session (scope identical to yieldTabsToGatewayTakeover) and
// drops their session lease — tl1854 R5/S5 narrows releaseAllTabSessionLeases
// (which released every tab across all projects and cancelled any running
// turn app-wide). Leases on unaffected tabs stay; nothing persisted changes.
// Task 539 fuse (W3 same-disease path): this hook fires after the serve
// acquired — the turn is normally long gone — but if a tab still has live
// runtime work (residual T3 window, future callers), cancel it explicitly
// and tell the user instead of releasing under a running turn (its queued
// saves would Stale-reject as lost writes).
func (a *App) releaseTabSessionLeasesForSession(session string) {
	key := sessionRuntimeKey(session)
	if key == "" {
		return
	}
	a.mu.Lock()
	tabs := make([]*WorkspaceTab, 0, 2)
	for _, tab := range a.tabs {
		if tab != nil && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
			tabs = append(tabs, tab)
		}
	}
	a.mu.Unlock()
	for _, tab := range tabs {
		if tab.HasActiveRuntimeWork() && tab.Ctrl != nil {
			slog.Info("desktop: remote device holds write authority, cancelling active turn before lease release", "tab", tab.ID, "session", session)
			tab.Ctrl.Cancel()
			notifyTakeoverYield("forced", session, "远程设备已接管该会话，本地回合被中断")
		}
		tab.ReleaseSessionLeaseQuietly()
	}
}
