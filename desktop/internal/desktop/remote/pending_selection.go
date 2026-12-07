package desktopremote

// pending_selection.go — tl2070 波1：开 tab 选区的提交/回滚状态机自 main
// （remote_tab_pending_selection.go）迁入。操作的是 W1 已入包的
// TabPendingOpenSelection / TabOpenSelection。

import (
	"strings"
)

func NewTabPendingOpenSelection(opts RemoteTabOpenOptions) *TabPendingOpenSelection {
	return &TabPendingOpenSelection{
		Name: strings.TrimSpace(opts.SessionName), Path: strings.TrimSpace(opts.SessionPath),
		Title: strings.TrimSpace(opts.SessionTitle), NewSession: opts.NewSession,
	}
}

// ConsumeQueuedTabOpenSelectionLocked retires the ready-tab handoff once
// its resume goroutine passes the revision fence. selectionMu keeps newer
// registrations out until this request and any rollback finish. Caller holds
// remoteTabMu.
func ConsumeQueuedTabOpenSelectionLocked(tab *Tab, revision uint64) {
	if revision == 0 || tab.PendingSelection == nil || tab.PendingSelection.Deferred || tab.PendingSelection.Revision != revision {
		return
	}
	tab.PendingSelection = nil
}

func RequeueTabOpenSelectionLocked(tab *Tab, selection *TabPendingOpenSelection) {
	pending := tab.PendingSelection
	if pending != nil && (pending.Revision == 0 || pending.Revision > selection.Revision) {
		return
	}
	tab.PendingSelection = selection
}

func RestoreTabOpenSelectionLocked(current *Tab, previous *TabOpenSelection) {
	current.Session = previous.Session
	current.TopicTitle = previous.TopicTitle
	current.Routing.CurrentPath = previous.CurrentPath
	current.Routing.PathRevision++
	current.Routing.Revision++
	current.Routing.RehydratingPath = ""
	current.Routing.RehydratingFrames = nil
	current.PendingEvents = CloneRemotePendingEvents(previous.Pending)
	restoredRuntime := previous.Runtime
	restoredRuntime.Revision = max(current.Runtime.Revision, previous.Runtime.Revision) + 1
	current.Runtime = restoredRuntime
}
