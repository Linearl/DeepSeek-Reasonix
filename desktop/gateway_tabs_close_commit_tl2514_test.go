package main

import (
	"net/http"
	"path/filepath"
	"testing"

	"reasonix/internal/control"
)

type closeProbeTL2514 struct {
	backgroundRuntimeController
	snapshots      int
	closeCalls     int
	onSnapshot     func()
	onPath         func()
	onHold         func()
	startAfterRead bool
	held           bool
	heldAtClose    bool
	holdAttempts   int
	releases       int
}

func (c *closeProbeTL2514) RuntimeStatus() control.RuntimeStatus {
	status := c.status
	if c.startAfterRead && !c.held {
		// An autonomous turn enters after the idle snapshot was copied.
		c.startAfterRead = false
		c.status.Running = true
	}
	return status
}

func (c *closeProbeTL2514) TryHoldIdleForClose() (func(), bool) {
	c.holdAttempts++
	if c.held || c.status.Running || c.status.PendingPrompt || c.status.BackgroundJobs > 0 {
		return nil, false
	}
	c.held = true
	if c.onHold != nil {
		c.onHold()
	}
	return func() {
		c.releases++
		c.held = false
	}, true
}

func (c *closeProbeTL2514) GoalStatus() string { return "" }

func (c *closeProbeTL2514) Close() {
	c.closeCalls++
	c.heldAtClose = c.held
	c.backgroundRuntimeController.Close()
}

func (c *closeProbeTL2514) Snapshot() error {
	c.snapshots++
	if c.onSnapshot != nil {
		c.onSnapshot()
	}
	return nil
}

func (c *closeProbeTL2514) SessionPath() string {
	if c.onPath != nil {
		c.onPath()
	}
	return ""
}

// The initial gateway check sees an idle remote tab. Inject the change just
// before close takes the runtime barrier, without racing a second goroutine.
func TestGatewayCloseCommitTL2514(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"samePathRebind", http.StatusConflict, "bind_conflict"},
		{"sameIDReplacement", http.StatusConflict, "bind_conflict"},
		{"differentController", http.StatusConflict, "bind_conflict"},
		{"differentPath", http.StatusConflict, "bind_conflict"},
		{"differentRemoteOwner", http.StatusConflict, "bind_conflict"},
		{"alreadyRemoved", http.StatusConflict, "bind_conflict"},
		{"desktopReclaims", http.StatusForbidden, "not_remote_opened"},
		{"reclaimDuringSnapshot", http.StatusForbidden, "not_remote_opened"},
		{"reclaimBeforeTerminalDetach", http.StatusForbidden, "not_remote_opened"},
		{"turnStarts", http.StatusConflict, "turn_running"},
		{"turnAfterLastIdleRead", http.StatusConflict, "turn_running"},
		{"rebindWhileHeld", http.StatusConflict, "bind_conflict"},
		{"idleRemote", 0, ""},
		{"writableIdleRemote", 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tab := newTabsBridgeFixtureTL2222(t)
			ctrl := &closeProbeTL2514{}
			other := &closeProbeTL2514{}
			app.terminals = newTerminalManager(app)
			neighbor := &WorkspaceTab{ID: "neighbor", Scope: "global", Ready: true, DisabledMCP: map[string]ServerView{}}
			path := filepath.Join(t.TempDir(), "same.jsonl")
			app.mu.Lock()
			tab.ReadOnly = true
			tab.RemoteOpenedBy = "gateway:dev-1"
			tab.SessionGeneration = 3
			tab.SessionPath = path
			if tc.name != "idleRemote" {
				tab.Ctrl = ctrl
				tab.ReadOnly = tc.name == "reclaimBeforeTerminalDetach" || tc.name == "turnAfterLastIdleRead"
			}
			app.tabs[neighbor.ID] = neighbor
			app.tabOrder = append(app.tabOrder, neighbor.ID)
			app.activeTabID = neighbor.ID
			app.mu.Unlock()

			body := []byte(`{"expectedBindVersion":"` + tabBindVersion(3) + `"}`)
			target := tab
			reached := false
			app.runtimeMutationBeforeLockHook = func(operation string) {
				if operation != "close-tab" || reached {
					return
				}
				reached = true
				if tc.name == "desktopReclaims" {
					app.clearRemoteOpenedMarker(tab.ID, false)
					return
				}
				app.mu.Lock()
				defer app.mu.Unlock()
				switch tc.name {
				case "samePathRebind":
					tab.SessionGeneration++
				case "sameIDReplacement":
					// Even the wire version and path match the original tab.
					target = &WorkspaceTab{
						ID: tab.ID, Scope: tab.Scope, ReadOnly: true,
						SessionGeneration: tab.SessionGeneration, SessionPath: path,
						RemoteOpenedBy: tab.RemoteOpenedBy, DisabledMCP: map[string]ServerView{}, Ctrl: tab.Ctrl,
					}
					app.tabs[tab.ID] = target
				case "differentController":
					tab.Ctrl = other
				case "differentPath":
					tab.SessionPath = path + ".new"
				case "differentRemoteOwner":
					tab.RemoteOpenedBy = "gateway:dev-2"
				case "alreadyRemoved":
					tab.Removed = true
				case "reclaimDuringSnapshot":
					ctrl.onSnapshot = func() { app.clearRemoteOpenedMarker(tab.ID, false) }
				case "reclaimBeforeTerminalDetach":
					ctrl.onPath = func() { app.clearRemoteOpenedMarker(tab.ID, false) }
				case "turnStarts":
					ctrl.status.Running = true
				case "turnAfterLastIdleRead":
					// Read-only skips the metadata path lookup. The closing path
					// lookup arms exactly the last pre-commit RuntimeStatus call.
					ctrl.onPath = func() { ctrl.startAfterRead = true }
				case "rebindWhileHeld":
					ctrl.onHold = func() {
						app.mu.Lock()
						tab.SessionGeneration++
						app.mu.Unlock()
					}
				}
			}

			resp := app.gatewayTabAction(tab.ID, "close", "", body)
			if !reached {
				t.Fatalf("close never reached the runtime barrier: %+v", resp)
			}
			app.mu.RLock()
			current := app.tabs[tab.ID]
			neighborAlive := app.tabs[neighbor.ID] == neighbor
			app.mu.RUnlock()
			if resp.Status != tc.status || resp.Code != tc.code {
				t.Errorf("close = %+v, want status %d code %q", resp, tc.status, tc.code)
			}
			if tc.code == "" {
				target = nil
			}
			if current != target || !neighborAlive {
				t.Errorf("visible tab = %p, want %p; neighbor alive = %v", current, target, neighborAlive)
			}
			wantSnapshots, wantTeardown := 0, 0
			switch tc.name {
			case "reclaimDuringSnapshot", "rebindWhileHeld":
				wantSnapshots = 1
			case "writableIdleRemote":
				wantSnapshots, wantTeardown = 1, 1
				if !ctrl.heldAtClose {
					t.Error("idle hold missing at controller Close")
				}
			case "turnAfterLastIdleRead":
				if !ctrl.status.Running || ctrl.holdAttempts != 1 || ctrl.releases != 0 {
					t.Errorf("autonomous turn running = %v, hold attempts/releases = %d/%d, want true and 1/0", ctrl.status.Running, ctrl.holdAttempts, ctrl.releases)
				}
			}
			if ctrl.held || other.held {
				t.Error("idle hold leaked after close returned")
			}
			if (tc.name == "rebindWhileHeld" || tc.name == "writableIdleRemote") && (ctrl.holdAttempts != 1 || ctrl.releases != 1) {
				t.Errorf("hold attempts/releases = %d/%d, want 1/1", ctrl.holdAttempts, ctrl.releases)
			}
			if ctrl.snapshots != wantSnapshots || ctrl.turnCancel != wantTeardown || ctrl.closeCalls != wantTeardown {
				t.Errorf("snapshot/cancel/close = %d/%d/%d, want %d/%d/%d", ctrl.snapshots, ctrl.turnCancel, ctrl.closeCalls, wantSnapshots, wantTeardown, wantTeardown)
			}
			if other.snapshots != 0 || other.turnCancel != 0 || other.closeCalls != 0 {
				t.Errorf("replacement snapshot/cancel/close = %d/%d/%d, want 0/0/0", other.snapshots, other.turnCancel, other.closeCalls)
			}
			app.terminals.mu.Lock()
			_, terminalClosed := app.terminals.closedTabIDs[tab.ID]
			app.terminals.mu.Unlock()
			if terminalClosed != (tc.code == "") {
				t.Errorf("terminal gate closed = %v for %s", terminalClosed, tc.name)
			}
		})
	}
}
