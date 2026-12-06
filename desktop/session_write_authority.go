package main

import (
	"context"
	"fmt"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// authorizeTabReplacementLocked validates and binds a replacement before it
// is published. App.Mu must be held by the caller.
func (a *App) authorizeTabReplacementLocked(tab *WorkspaceTab, ctrl control.SessionAPI, action, authority string) error {
	if !a.ownsRuntimeTabLocked(tab) {
		return fmt.Errorf("tab %q changed while %s; retry", tab.ID, action)
	}
	if err := bindTabWriteAuthority(tab, ctrl); err != nil {
		return fmt.Errorf("bind %s session authority: %w", authority, err)
	}
	return nil
}

// restoreTabWriteAuthorityAfterStale is the tl 1201 self-heal: when a save
// fails because the bound write authority went stale, re-bind a fresh
// generation instead of retrying the same dead authority (the 2026-10-27
// 17:01-17:03 storm: autosave five rounds all stale, submit dropped, close
// refused — nothing ever re-acquired the lease). Two paths, tried in order:
//
//  1. The tab's lease object is still alive (released=false, lock held) —
//     re-issue a fresh generation from it. IssueAndBindWriteAuthority fails
//     closed when the object is a rotation leftover, so this can never mint
//     against a dead lease.
//  2. Acquire the lease fresh. A live holder anywhere — another tab, a
//     detached runtime, a foreign window — keeps the OS lock and fails the
//     acquire, so real cross-process mutual exclusion is never stolen (tl
//     1201 acceptance 4). A FREE lock (crashed holder's leftover, damaged
//     identity) is taken over, which is exactly the zombie-recovery path.
//
// Reports whether the authority is usable again; the caller retries the save
// either way and every remaining failure stays visible through the existing
// warn/report paths.
func (a *App) restoreTabWriteAuthorityAfterStale(tab *WorkspaceTab) bool {
	if tab == nil || tab.ReadOnly {
		return false
	}
	a.mu.RLock()
	ctrl := tab.Ctrl
	resident := !tab.Removed && a.tabs[tab.ID] == tab
	a.mu.RUnlock()
	if !resident || ctrl == nil {
		return false
	}
	concrete, ok := ctrl.(*control.Controller)
	if !ok || concrete == nil {
		return false
	}
	return a.repairTabWriteAuthority(tab, concrete)
}

// healCollabTargetWriteAuthority is the tl1311 delivery-pump reopen seam: a
// collab target reported no-longer-writable, so the same resource remount a
// manual tab reopen performs is driven here on the pump's behalf — across
// BOTH surfaces a live collab target can live in (the visible tab registry
// and the detached runtime registry, unlike the save-path heal above which
// only sees a.tabs). Read-only tabs and tabs without a live controller are
// declined; the caller (idle-turn bridge) then keeps the 579 three-strike
// classification for that failure.
func (a *App) healCollabTargetWriteAuthority(tabID string) bool {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return false
	}
	a.mu.RLock()
	tab := a.tabs[tabID]
	resident := tab != nil && !tab.Removed
	if tab == nil {
		for _, detached := range a.detachedSessions {
			if detached != nil && detached.ID == tabID {
				tab = detached
				resident = true
				break
			}
		}
	}
	var concrete *control.Controller
	if tab != nil && resident {
		concrete, _ = tab.Ctrl.(*control.Controller)
	}
	a.mu.RUnlock()
	if tab == nil || !resident || tab.ReadOnly || concrete == nil {
		return false
	}
	return a.repairTabWriteAuthority(tab, concrete)
}

// validateAndBindSessionRebindLocked performs the final identity check and
// authority bind as one publication admission. App.Mu must be held.
func (a *App) validateAndBindSessionRebindLocked(tab *WorkspaceTab, source tabRuntimeSnapshot, transition sessionRuntimePathTransition, candidate *sessionRebindCandidate, lease *agent.SessionLease) error {
	if tab.Removed ||
		a.tabs[tab.ID] != tab ||
		tab.Ctrl != source.Ctrl ||
		a.runtimeForTabLocked(tab) != transition.runtime ||
		!a.sessionRuntimePathTransitionValidLocked(transition) {
		return fmt.Errorf("tab runtime changed while switching sessions; retry")
	}
	if err := bindCandidateWriteAuthority(candidate.ctrl, lease); err != nil {
		return fmt.Errorf("resume session: bind write authority: %w", err)
	}
	return nil
}

// commitStartupWriteAuthorityLocked commits extension registration and write
// authority under the final publication lock. App.Mu must be held on entry;
// failure paths release it and retire the unpublished controller.
func (a *App) commitStartupWriteAuthorityLocked(tab *WorkspaceTab, ctrl control.SessionAPI, registration *sharedHostMCPRegistration, rootKey, acquiredLeaseKey string, wailsCtx context.Context) bool {
	if !registration.commit() {
		a.mu.Unlock()
		a.abandonSupersededBuild(tab, ctrl, rootKey, acquiredLeaseKey)
		a.scheduleDeferredStartupBuild(tab.ID)
		return false
	}
	if err := bindTabWriteAuthority(tab, ctrl); err != nil {
		_, save := a.markTabStartupFailureLocked(tab, err, suppressStartupRestore)
		a.mu.Unlock()
		a.writeTabsSaveRequest(save)
		a.abandonSupersededBuild(tab, ctrl, rootKey, acquiredLeaseKey)
		a.emitReady(wailsCtx, tab.ID)
		return false
	}
	return true
}
