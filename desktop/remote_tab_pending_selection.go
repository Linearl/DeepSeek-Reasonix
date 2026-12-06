package main

import (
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
