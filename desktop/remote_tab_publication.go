package main

import (
	"context"
	"fmt"
	"net/http"
)

// Route events, terminal state, explicit close and generation replacement
// share one publication order. Never wait for this fence while holding
// remoteTabMu; callers recheck the captured tab after acquiring both locks.
func (a *App) lockRemoteTabPublication(tabID string) *remoteTab {
	a.remoteTabMu.Lock()
	tab := a.remoteTabs[tabID]
	a.remoteTabMu.Unlock()
	if tab != nil {
		tab.RouteEventMu.Lock()
	}
	return tab
}

func (a *App) retireRemoteTabGeneration(tabID string, gen uint64) {
	tab := a.lockRemoteTabPublication(tabID)
	if tab == nil {
		return
	}
	defer tab.RouteEventMu.Unlock()
	a.remoteTabMu.Lock()
	if a.remoteTabs[tabID] != tab || tab.Gen != gen {
		a.remoteTabMu.Unlock()
		return
	}
	cancel := tab.Cancel
	tab.Gen++
	tab.AttachedGen = 0
	tab.Cancel = nil
	tab.Client = nil
	tab.Base = ""
	tab.Token = ""
	a.remoteTabMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// reconnectRemoteTabGeneration retires a dead pump and atomically parks its
// tab in reconnecting. The bool reports whether this pump should start the
// retry loop; a pump opened by an existing retry loop leaves retries to its
// caller so two loops cannot race each other.
func (a *App) reconnectRemoteTabGeneration(tabID string, gen uint64) bool {
	tab := a.lockRemoteTabPublication(tabID)
	if tab == nil {
		return false
	}
	defer tab.RouteEventMu.Unlock()
	a.remoteTabMu.Lock()
	if a.remoteTabs[tabID] != tab || tab.Gen != gen {
		a.remoteTabMu.Unlock()
		return false
	}
	startRetry := tab.State != "reconnecting"
	cancel := tab.Cancel
	tab.Gen++
	tab.AttachedGen = 0
	tab.Cancel = nil
	tab.Client = nil
	tab.Base = ""
	tab.Token = ""
	tab.State = "reconnecting"
	tab.Err = ""
	a.remoteTabMu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "reconnecting"})
	return startRetry
}

func (a *App) emitRemoteTabStateForGeneration(tabID string, gen uint64, state, errMsg string) bool {
	tab := a.lockRemoteTabPublication(tabID)
	if tab == nil {
		return false
	}
	defer tab.RouteEventMu.Unlock()
	a.remoteTabMu.Lock()
	if a.remoteTabs[tabID] != tab || tab.Gen != gen {
		a.remoteTabMu.Unlock()
		return false
	}
	tab.State = state
	tab.Err = errMsg
	a.remoteTabMu.Unlock()
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: state, Error: errMsg})
	return true
}

func (a *App) transitionRemoteTabState(tabID string, gen uint64, from, state, errMsg string) bool {
	tab := a.lockRemoteTabPublication(tabID)
	if tab == nil {
		return false
	}
	defer tab.RouteEventMu.Unlock()
	return a.transitionRemoteTabStateLocked(tab, gen, from, state, errMsg)
}

func (a *App) transitionRemoteTabStateLocked(tab *remoteTab, gen uint64, from, state, errMsg string) bool {
	tabID := tab.Id
	a.remoteTabMu.Lock()
	if a.remoteTabs[tabID] != tab || tab.Gen != gen || tab.State != from {
		a.remoteTabMu.Unlock()
		return false
	}
	tab.State = state
	tab.Err = errMsg
	a.remoteTabMu.Unlock()
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: state, Error: errMsg})
	return true
}

func (a *App) emitRemoteTabState(tabID, state, errMsg string) {
	tab := a.lockRemoteTabPublication(tabID)
	if tab == nil {
		return
	}
	defer tab.RouteEventMu.Unlock()
	a.emitRemoteTabStateLocked(tab, state, errMsg)
}

func (a *App) emitRemoteTabStateLocked(tab *remoteTab, state, errMsg string) {
	tabID := tab.Id
	a.remoteTabMu.Lock()
	if a.remoteTabs[tabID] != tab {
		a.remoteTabMu.Unlock()
		return
	}
	tab.State = state
	tab.Err = errMsg
	a.remoteTabMu.Unlock()
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: state, Error: errMsg})
}

func (a *App) installRemoteTabAttachPump(ctx context.Context, tabID string, tab *remoteTab, client *http.Client, base, token, targetPath string, installRoute bool) (context.Context, uint64, uint64, error) {
	tab.RouteEventMu.Lock()
	a.remoteTabMu.Lock()
	if a.remoteTabs[tabID] != tab {
		a.remoteTabMu.Unlock()
		tab.RouteEventMu.Unlock()
		return nil, 0, 0, fmt.Errorf("remote tab %q closed during bootstrap", tabID)
	}
	// Retire any pump installed by a concurrent reconnect so exactly one
	// generation owns the event stream.
	tab.Gen++
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Client = client
	tab.Base = base
	tab.Token = token
	if installRoute {
		commitRemoteTabAttachRoute(tab, targetPath, false)
	}
	attachPathRevision := tab.Routing.PathRevision
	gen := tab.Gen
	pumpCtx, cancelPump := context.WithCancel(ctx)
	tab.Cancel = cancelPump
	a.remoteTabMu.Unlock()
	tab.RouteEventMu.Unlock()

	return pumpCtx, gen, attachPathRevision, nil
}
