package main

import (
	"errors"
	"net/http"

	"reasonix/internal/control"
	"reasonix/internal/servepool"
)

// The bridge captures these fields together under App.mu. A reopened tab
// can reuse both the ID and the wire generation of the original.
type gatewayTabActionTarget struct {
	tab         *WorkspaceTab
	generation  uint64
	ctrl        control.SessionAPI
	path        string
	topicID     string
	remoteOwner string
}

var (
	errGatewayCloseBinding = errors.New("tab binding changed while closing")
	errGatewayCloseOwner   = errors.New("tab is no longer remotely owned")
	errGatewayCloseBusy    = errors.New("a turn is running in this tab; cancel it first")
)

func (target *gatewayTabActionTarget) checkBeforeSave(a *App, tabID string) error {
	if controllerHasActiveRuntimeWork(target.ctrl) {
		return errGatewayCloseBusy
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return target.checkLocked(a.tabs[tabID])
}

// The desktop runtime lock excludes host submissions, but a controller can
// also start a turn itself. Hold its gate until teardown or a binding conflict.
func (target *gatewayTabActionTarget) holdIdleForClose() (func(), error) {
	if target.ctrl == nil {
		return nil, nil
	}
	if controllerHasActiveRuntimeWork(target.ctrl) {
		return nil, errGatewayCloseBusy
	}
	gate, ok := target.ctrl.(interface{ TryHoldIdleForClose() (func(), bool) })
	if !ok {
		return nil, errors.New("controller cannot safely close the requested tab")
	}
	release, held := gate.TryHoldIdleForClose()
	if !held || release == nil {
		return nil, errGatewayCloseBusy
	}
	return release, nil
}

func (target *gatewayTabActionTarget) close(a *App, tabID string) servepool.TabBridgeResponse {
	err := a.closeTabAtTarget(tabID, false, target)
	if err == nil {
		return servepool.TabBridgeResponse{}
	}
	resp := servepool.TabBridgeResponse{Status: http.StatusConflict, Code: "close_failed", Message: err.Error()}
	switch err {
	case errGatewayCloseBinding:
		resp.Code = "bind_conflict"
	case errGatewayCloseOwner:
		resp.Status, resp.Code = http.StatusForbidden, "not_remote_opened"
	case errGatewayCloseBusy:
		resp.Code = "turn_running"
	}
	return resp
}

// Caller holds App.mu. RuntimeStatus must be read separately outside App.mu
// while the runtime mutation barrier prevents new turn admissions.
func (target *gatewayTabActionTarget) sameBindingLocked(current *WorkspaceTab) bool {
	return current != nil && current == target.tab && !current.Removed &&
		current.SessionGeneration == target.generation && current.Ctrl == target.ctrl && current.SessionPath == target.path
}

func (target *gatewayTabActionTarget) checkLocked(current *WorkspaceTab) error {
	if !target.sameBindingLocked(current) {
		return errGatewayCloseBinding
	}
	if current.RemoteOpenedBy == "" {
		return errGatewayCloseOwner
	}
	if current.RemoteOpenedBy != target.remoteOwner {
		return errGatewayCloseBinding
	}
	return nil
}
