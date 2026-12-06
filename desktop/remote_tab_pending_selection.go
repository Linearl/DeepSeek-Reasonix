package main

import (
	"reasonix/desktop/internal/desktop/procutil"
	"strings"
)

func newRemoteTabPendingOpenSelection(opts RemoteTabOpenOptions) *remoteTabPendingOpenSelection {
	return &remoteTabPendingOpenSelection{
		Name: strings.TrimSpace(opts.SessionName), Path: strings.TrimSpace(opts.SessionPath),
		Title: strings.TrimSpace(opts.SessionTitle), NewSession: opts.NewSession,
	}
}

// consumeQueuedRemoteTabOpenSelectionLocked retires the ready-tab handoff once
// its resume goroutine passes the revision fence. selectionMu keeps newer
// registrations out until this request and any rollback finish. Caller holds
// remoteTabMu.
func consumeQueuedRemoteTabOpenSelectionLocked(tab *remoteTab, revision uint64) {
	if revision == 0 || tab.PendingSelection == nil || tab.PendingSelection.Deferred || tab.PendingSelection.Revision != revision {
		return
	}
	tab.PendingSelection = nil
}

func requeueRemoteTabOpenSelectionLocked(tab *remoteTab, selection *remoteTabPendingOpenSelection) {
	pending := tab.PendingSelection
	if pending != nil && (pending.Revision == 0 || pending.Revision > selection.Revision) {
		return
	}
	tab.PendingSelection = selection
}

// applyPendingRemoteTabOpenSelection commits only the newest deferred intent
// once the shell reaches ready, then uses the normal transition path.
func (a *App) applyPendingRemoteTabOpenSelection(tabID string) {
	a.tabSelectionMu.Lock()
	defer a.tabSelectionMu.Unlock()
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return
	}
	tab.RouteEventMu.Lock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.State != "ready" || current.PendingSelection == nil || !current.PendingSelection.Deferred {
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return
	}
	selection := current.PendingSelection
	current.PendingSelection = nil
	if selection.Revision == 0 {
		current.SelectionRevision++
		selection.Revision = current.SelectionRevision
	} else if current.SelectionRevision != selection.Revision {
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return
	}
	if selection.NewSession {
		// Recheck the authoritative state at application time. The tab may have
		// earned content while the shell was reconnecting, so reuseBlank from
		// registration is only a snapshot and cannot discard this newer intent.
		reuseCurrentBlank := current.Session.Reset
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		if reuseCurrentBlank {
			return
		}
		if err := a.resetRemoteTabSession(tabID); err != nil {
			a.registry.EmitRemoteTabState(tabID, "ready", err.Error())
		}
		return
	}
	previous := selection.Previous
	identityChanged := !selection.IdentityCommitted
	if previous == nil {
		previous = &remoteTabOpenSelection{
			Session: current.Session, TopicTitle: current.TopicTitle,
			CurrentPath: current.Routing.CurrentPath,
			Pending:     cloneRemotePendingEvents(current.PendingEvents), Runtime: current.Runtime,
			Revision: selection.Revision,
		}
	}
	if identityChanged {
		current.Session.NewSession = false
		current.Session.Name = selection.Name
		current.Session.Path = selection.Path
		if selection.Title != "" {
			current.TopicTitle = selection.Title
		}
		if selection.Path != "" {
			commitRemoteTabAttachRoute(current, selection.Path, false)
		}
	}
	selection.Deferred = false
	selection.IdentityCommitted = true
	selection.Previous = previous
	current.PendingSelection = selection
	current.Err = ""
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	tab.RouteEventMu.Unlock()

	if identityChanged {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
	a.resumeRemoteTabOpenAsync(tabID, selection.Name, selection.Path, selection.Title, previous)
}

func (a *App) resumeRemoteTabOpenAsync(tabID, name, sessionPath, sessionTitle string, selection *remoteTabOpenSelection) {
	revision := uint64(0)
	if selection != nil {
		if selection.Revision == 0 {
			a.registry.Mu.Lock()
			if current := a.registry.Tabs[tabID]; current != nil {
				selection.Revision = current.SelectionRevision
			}
			a.registry.Mu.Unlock()
		}
		revision = selection.Revision
	}
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabResume", func() {
		a.registry.Mu.Lock()
		tab := a.registry.Tabs[tabID]
		a.registry.Mu.Unlock()
		if tab == nil {
			return
		}
		func() {
			tab.SelectionMu.Lock()
			defer tab.SelectionMu.Unlock()
			a.resumeRemoteTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle, revision, selection)
		}()
		a.applyPendingRemoteTabOpenSelection(tabID)
	}, a.panicSink)
}

func restoreRemoteTabOpenSelectionLocked(current *remoteTab, previous *remoteTabOpenSelection) {
	current.Session = previous.Session
	current.TopicTitle = previous.TopicTitle
	current.Routing.CurrentPath = previous.CurrentPath
	current.Routing.PathRevision++
	current.Routing.Revision++
	current.Routing.RehydratingPath = ""
	current.Routing.RehydratingFrames = nil
	current.PendingEvents = cloneRemotePendingEvents(previous.Pending)
	restoredRuntime := previous.Runtime
	restoredRuntime.Revision = max(current.Runtime.Revision, previous.Runtime.Revision) + 1
	current.Runtime = restoredRuntime
}
