package main

// binds_session_transition.go — session 域绑定卷·tab 会话状态迁移面（tl2011 D 批纯移动拆分，源 binds_session.go）。
// tab session transition/recovered/promoted 三回调、takeover 决议、remote 写权威钩子、租约释放。
// 方法体逐字节搬运零变更。

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/serve"
)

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
			// tl2530: a transition target held by THIS desktop's spawned
			// project serve adopts the same way tab builds do — ask the serve
			// to release, then hand off once more. A busy refusal keeps its
			// own wait-for-turn copy instead of the foreign-window wording.
			root := ""
			if tab != nil {
				root = tab.WorkspaceRoot
			}
			if adoptErr := a.withOwnServeLeaseAdoption(root, info.TargetPath, func() error {
				oldLease, err = tabHandoffSessionLease(tab, info.TargetPath)
				return err
			}); adoptErr != nil {
				var busy *ownServeLeaseBusyError
				if errors.As(adoptErr, &busy) {
					return busy
				}
				return fmt.Errorf("acquire target session lease: %w", userFacingSessionLeaseError("", err))
			}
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

// ResolveTakeoverDecision is the frontend's answer to an app:takeover-request
// prompt (task 36 Phase 1). A stale or duplicate answer returns false and
// changes nothing.
func (a *App) ResolveTakeoverDecision(marker string, accept bool) bool {
	return SubmitTakeoverDecision(strings.TrimSpace(marker), accept)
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
			cancelCtrlWithSource(tab.Ctrl, control.CancelSourceRemoteDevice)
			notifyTakeoverYield("forced", session, "远程设备已接管该会话，本地回合被中断")
		}
		tab.ReleaseSessionLeaseQuietly()
	}
}

func (a *App) handleTabSessionRecovered(tab *WorkspaceTab) func(control.SessionRecoveryInfo) error {
	return func(info control.SessionRecoveryInfo) error {
		if strings.TrimSpace(info.RecoveryPath) == "" {
			return nil
		}
		if err := copyPinnedContextState(info.OriginalPath, info.RecoveryPath); err != nil {
			return fmt.Errorf("copy pinned context to recovery session: %w", err)
		}
		pinnedState, err := loadPinnedContextState(info.RecoveryPath)
		if err != nil {
			return fmt.Errorf("load recovery pinned context: %w", err)
		}
		if err := a.handoffTabRecoveryLease(tab, info.RecoveryPath); err != nil {
			return err
		}
		meta := info.Meta
		scope := strings.TrimSpace(meta.Scope)
		if scope != "project" {
			scope = "global"
		}
		workspaceRoot := strings.TrimSpace(meta.WorkspaceRoot)
		if scope == "global" {
			workspaceRoot = ""
		}
		invalidateTopicSessionIndexForPath(info.RecoveryPath)
		a.mu.Lock()
		sinkGeneration := uint64(0)
		sink := (*tabEventSink)(nil)
		if tab != nil && !tab.Removed {
			oldKey := sessionRuntimeKey(info.OriginalPath)
			newKey := sessionRuntimeKey(info.RecoveryPath)
			if oldKey != "" && newKey != "" && a.detachedSessions[oldKey] == tab {
				delete(a.detachedSessions, oldKey)
				a.ensureDetachedSessionsLocked()
				a.detachedSessions[newKey] = tab
			}
			tab.SessionPath = canonicalTabSessionPath(info.RecoveryPath)
			// tl1403: the fork moves the controller onto a new session file while
			// the open tab keeps streaming against the old surface identity.
			// Bump the tab-local generation (same semantics as the rotation path
			// in handleTabSessionTransition) so the hydrate identity changes and
			// the "tab:meta" push below carries a strictly-advancing marker the
			// frontend can trust as a deliberate surface move. The sink is
			// rebound off-lock right after this block: wire events stamped with
			// the old generation would be dropped by the frontend generation
			// fence and the moved-to surface would go permanently quiet.
			tab.SessionGeneration++
			sinkGeneration = tab.SessionGeneration
			sink = tab.Sink
			if a.tabs[tab.ID] == tab {
				a.saveTabsLocked()
			}
		}
		a.mu.Unlock()
		if sink != nil {
			sink.SetSessionGeneration(sinkGeneration)
		}
		info.OnCommit(func() {
			if tab != nil {
				tab.SetPinnedFiles(pinnedState.Files)
				// tl1403: the open tab's surface follows the fork. The frontend
				// only re-hydrates onto the recovery path when the authoritative
				// meta reaches it — the "tab:meta" push is that channel (the
				// session:recovered event feeds the version catalog, not the
				// open tab). Runs at commit.publish(), i.e. after the controller
				// has installed the recovery path, so MetaForTab reports the
				// moved path.
				a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
			}
		})
		// The fork continues the same conversation, so its cost history moves
		// with it: re-key the in-memory telemetry from the original session to
		// the recovery path and persist the sidecar right away.
		if tab != nil && !tab.Removed {
			origKey := sessionRuntimeKey(info.OriginalPath)
			newKey := sessionRuntimeKey(info.RecoveryPath)
			carried := false
			if newKey != "" {
				tab.TelemMu.Lock()
				if tab.TelemetrySessionKey == origKey || tab.TelemetrySessionKey == "" {
					tab.TelemetrySessionKey = newKey
					carried = true
				}
				tab.TelemMu.Unlock()
			}
			if carried {
				_ = saveTelemetry(info.RecoveryPath+".telemetry.json", tabTelemetrySnapshotFor(tab))
			}
		}
		a.emitSessionRecoveredAndRefresh(sessionDirectoryForPath(info.RecoveryPath), sessionRecoveryEvent{
			ConversationID:    meta.TopicID,
			ActiveVersionID:   agent.BranchID(info.RecoveryPath),
			RecoveryVersionID: agent.BranchID(info.RecoveryPath),
			OriginalPath:      info.OriginalPath,
			RecoveryPath:      info.RecoveryPath,
			Scope:             scope,
			WorkspaceRoot:     workspaceRoot,
			TopicID:           meta.TopicID,
			TopicTitle:        meta.TopicTitle,
			RecoveryReason:    meta.RecoveryReason,
			RecoveryDigest:    meta.RecoveryDigest,
			RecoveryParentID:  string(meta.ParentID),
			Existing:          info.Existing,
			BaseRevision:      info.BaseRevision,
			DiskRevision:      info.DiskRevision,
			CanContinue:       true,
			RequiresChoice:    false,
		})
		a.invalidatePromptHistoryCache()
		return nil
	}
}

// tl1403: handleTabSessionPromoted is the promotion-side mirror of
// handleTabSessionRecovered. The fork moved the tab onto the recovery copy
// (lease, SessionPath, write authority, generation, frontend identity); the
// deferred promotion then moved the controller back onto the main file once
// the main file stayed quiet (tl1352). Without this handler the display face
// stays on the copy while every save lands on the main file — the
// 监测面/写入面 split behind the watchdog early-stop loop (fork→promote→fork,
// desktop.log 2026-11-05 13:55/13:59/14:10).
//
// The controller callback fires on the promotion's save-cycle goroutine; the
// lease handoff below takes the same locks as the fork-time handoff, which is
// proven safe from the same context (handleTabSessionRecovered).
func (a *App) handleTabSessionPromoted(tab *WorkspaceTab) func(control.SessionPromotionInfo) error {
	return func(info control.SessionPromotionInfo) error {
		mainPath := strings.TrimSpace(info.MainPath)
		copyPath := strings.TrimSpace(info.CopyPath)
		if mainPath == "" || copyPath == "" || tab == nil || tab.Removed {
			return nil
		}
		a.mu.RLock()
		current := a.tabs[tab.ID]
		ctrlPath := ""
		if tab.Ctrl != nil {
			ctrlPath = strings.TrimSpace(tab.Ctrl.SessionPath())
		}
		a.mu.RUnlock()
		if current != tab {
			return nil
		}
		if ctrlPath != "" && sessionRuntimeKey(ctrlPath) != sessionRuntimeKey(mainPath) {
			// The controller no longer lives on the promoted main path (another
			// conflict forked again before this notification ran). Keep the tab
			// where the writer actually is; the next fork/promotion round
			// notifies again.
			slog.Info("desktop: recovery promotion notification skipped; controller moved on",
				"tab", tab.ID, "main", mainPath, "ctrl", ctrlPath)
			return nil
		}
		if tab.SessionPath != "" && sessionRuntimeKey(tab.SessionPath) == sessionRuntimeKey(mainPath) {
			return nil // already following the main path; nothing to move
		}
		// Lease/write-authority handoff to the main path first — same order as
		// the fork handler, so the controller never saves with an authority that
		// does not cover its live path (the bind acquires the main lease and
		// re-issues the write generation from it).
		if err := a.handoffTabRecoveryLease(tab, mainPath); err != nil {
			// Fail-open for the surface move: the lease error is already logged
			// and surfaced as a recovery-failed event by the handoff itself.
			// Keeping the tab on the copy would leave the write-face split in
			// place, but blocking the notification entirely would hide the
			// promotion from the user forever.
			slog.Warn("desktop: recovery promotion lease handoff failed; moving the surface anyway",
				"tab", tab.ID, "main", mainPath, "err", err)
		}
		invalidateTopicSessionIndexForPath(mainPath)
		a.mu.Lock()
		generation := uint64(0)
		sink := (*tabEventSink)(nil)
		if tab != nil && !tab.Removed && a.tabs[tab.ID] == tab {
			oldKey := sessionRuntimeKey(copyPath)
			newKey := sessionRuntimeKey(mainPath)
			if oldKey != "" && newKey != "" && a.detachedSessions[oldKey] == tab {
				delete(a.detachedSessions, oldKey)
				a.ensureDetachedSessionsLocked()
				a.detachedSessions[newKey] = tab
			}
			tab.SessionPath = canonicalTabSessionPath(mainPath)
			// tl1403: same surface-move marker as the fork handler — the
			// hydrate identity changes and the pushed meta carries a strictly
			// advancing generation the frontend can trust. The sink rebind keeps
			// wire events inside the frontend's generation fence.
			tab.SessionGeneration++
			generation = tab.SessionGeneration
			sink = tab.Sink
			a.saveTabsLocked()
		}
		a.mu.Unlock()
		if sink != nil {
			sink.SetSessionGeneration(generation)
		}
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
		a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(mainPath))
		a.invalidatePromptHistoryCache()
		slog.Info("desktop: tab surface followed the recovery promotion back to the main session",
			"tab", tab.ID, "main", mainPath, "copy", copyPath)
		return nil
	}
}
