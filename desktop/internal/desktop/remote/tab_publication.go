package desktopremote

import (
	"fmt"
)

// Route events, terminal state, explicit close and generation replacement
// share one publication order. Never wait for this fence while holding
// remoteTabMu; callers recheck the captured tab after acquiring both locks.
func (r *Registry) LockRemoteTabPublication(tabID string) *Tab {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	r.Mu.Unlock()
	if tab != nil {
		tab.RouteEventMu.Lock()
	}
	return tab
}

func (r *Registry) RetireRemoteTabGeneration(tabID string, gen uint64) {
	tab := r.LockRemoteTabPublication(tabID)
	if tab == nil {
		return
	}
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	if r.Tabs[tabID] != tab || tab.Gen != gen {
		r.Mu.Unlock()
		return
	}
	cancel := tab.Cancel
	tab.Gen++
	tab.AttachedGen = 0
	tab.Cancel = nil
	tab.Client = nil
	tab.Base = ""
	tab.Token = ""
	r.Mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// ReconnectRemoteTabGeneration retires a dead pump and atomically parks its
// tab in reconnecting. The bool reports whether this pump should start the
// retry loop; a pump opened by an existing retry loop leaves retries to its
// caller so two loops cannot race each other.
func (r *Registry) ReconnectRemoteTabGeneration(tabID string, gen uint64) bool {
	tab := r.LockRemoteTabPublication(tabID)
	if tab == nil {
		return false
	}
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	if r.Tabs[tabID] != tab || tab.Gen != gen {
		r.Mu.Unlock()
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
	r.Mu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "reconnecting"})
	return startRetry
}

func (r *Registry) EmitRemoteTabStateForGeneration(tabID string, gen uint64, state, errMsg string) bool {
	tab := r.LockRemoteTabPublication(tabID)
	if tab == nil {
		return false
	}
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	if r.Tabs[tabID] != tab || tab.Gen != gen {
		r.Mu.Unlock()
		return false
	}
	tab.State = state
	tab.Err = errMsg
	r.Mu.Unlock()
	r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: state, Error: errMsg})
	return true
}

func (r *Registry) TransitionRemoteTabState(tabID string, gen uint64, from, state, errMsg string) bool {
	tab := r.LockRemoteTabPublication(tabID)
	if tab == nil {
		return false
	}
	defer tab.RouteEventMu.Unlock()
	return r.TransitionRemoteTabStateLocked(tab, gen, from, state, errMsg)
}

func (r *Registry) TransitionRemoteTabStateLocked(tab *Tab, gen uint64, from, state, errMsg string) bool {
	tabID := tab.Id
	r.Mu.Lock()
	if r.Tabs[tabID] != tab || tab.Gen != gen || tab.State != from {
		r.Mu.Unlock()
		return false
	}
	tab.State = state
	tab.Err = errMsg
	r.Mu.Unlock()
	r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: state, Error: errMsg})
	return true
}

func (r *Registry) EmitRemoteTabState(tabID, state, errMsg string) {
	tab := r.LockRemoteTabPublication(tabID)
	if tab == nil {
		return
	}
	defer tab.RouteEventMu.Unlock()
	r.EmitRemoteTabStateLocked(tab, state, errMsg)
}

func (r *Registry) EmitRemoteTabStateLocked(tab *Tab, state, errMsg string) {
	tabID := tab.Id
	r.Mu.Lock()
	if r.Tabs[tabID] != tab {
		r.Mu.Unlock()
		return
	}
	tab.State = state
	tab.Err = errMsg
	r.Mu.Unlock()
	r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: state, Error: errMsg})
}
