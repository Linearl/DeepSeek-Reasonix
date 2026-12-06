package main

import (
	"fmt"
	"net/http"
)

// A rejection is one publication transaction: observers of its error must
// already see the restored identity. The route fence also prevents a newer
// selection or authoritative frame from being overwritten by the old failure.
func (a *App) completeRemoteTabResumeFailure(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume, message string) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.SelectionRevision != route.selectionRevision || current.Routing.CurrentPath != route.targetPath ||
		route.active && (current.Routing.RehydratingPath != route.targetPath || current.Routing.PathRevision != route.pathRevision+1) ||
		!route.active && current.Routing.PathRevision != route.pathRevision ||
		route.previousSelection != nil && current.SelectionRevision != route.previousSelection.Revision {
		a.registry.Mu.Unlock()
		return true
	}
	if route.previousSelection != nil {
		restoreRemoteTabOpenSelectionLocked(current, route.previousSelection)
	} else if route.active {
		restoreRemoteTabProvisionalRouteLocked(current, route)
	}
	current.Err = message
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	if route.previousSelection != nil {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "ready", Error: message})
	return false
}
