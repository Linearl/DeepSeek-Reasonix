package main

import (
	"errors"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/sessioninbox"
)

// tl2566: the request itself arrives late. Capture A's button before B
// starts on the same controller, then count every unconditional stop path.
type desktopStopProbeTL2566 struct {
	cancelCommitControllerTL2514
	path        string
	withdrawals int
}

func (c *desktopStopProbeTL2566) SessionPath() string { return c.path }

func (c *desktopStopProbeTL2566) CancelWithInboxItemsResult(ids []string, _ string) (control.InboxCancelResult, error) {
	c.withdrawals++
	return control.InboxCancelResult{DiscardedItemIDs: ids}, nil
}

func (c *desktopStopProbeTL2566) CancelWithInboxItemsIfTurn(turnID, path string, ids []string, source string, lockBinding func() func()) (control.InboxCancelResult, error) {
	unlock := lockBinding()
	if unlock == nil {
		return control.InboxCancelResult{}, control.ErrInboxSessionChanged
	}
	defer unlock()
	if turnID != c.turnID || path != c.path {
		return control.InboxCancelResult{}, control.ErrInboxSessionChanged
	}
	c.Cancel()
	return c.CancelWithInboxItemsResult(ids, source)
}

func TestDesktopStaleStopZeroCallsTL2566(t *testing.T) {
	for _, action := range []string{"stop", "stop_with_inbox"} {
		t.Run(action, func(t *testing.T) {
			app, tab := newTabsBridgeFixtureTL2222(t)
			ctrl := &desktopStopProbeTL2566{path: "a.jsonl"}
			ctrl.turnID = "turn_A"
			app.mu.Lock()
			tab.Ctrl, tab.SessionPath = ctrl, ctrl.path
			app.mu.Unlock()
			old := ctrl.RuntimeStatus().TurnID
			ctrl.turnID = "turn_B"

			var err error
			var receipt InboxCancelResultView
			if action == "stop" {
				err = app.InterruptTurnForTab(tab.ID, old)
			} else {
				receipt, err = app.InterruptTurnWithInboxItemsForTab(tab.ID, old, []string{"queued"})
			}
			if code, _ := inboxErrorCodeFor(err); code != "turn_changed" || len(receipt.DiscardedItemIDs) != 0 || ctrl.stops != 0 || ctrl.plain != 0 || ctrl.withdrawals != 0 {
				t.Fatalf("A stop on B: err=%v receipt=%+v escalation=%d cancel=%d withdrawals=%d",
					err, receipt, ctrl.stops, ctrl.plain, ctrl.withdrawals)
			}
		})
	}
}

// RuntimeStatus returns A's preflight snapshot. The transition itself
// finishes synchronously before either desktop command can execute.
func TestDesktopStopAfterSnapshotTL2566(t *testing.T) {
	for _, change := range []string{"turn", "generation", "controller", "tab", "path", "unchanged"} {
		for _, action := range []string{"stop", "stop_with_inbox"} {
			t.Run(change+"/"+action, func(t *testing.T) {
				app, tab := newTabsBridgeFixtureTL2222(t)
				old, next := &desktopStopProbeTL2566{path: "a.jsonl"}, &desktopStopProbeTL2566{path: "a.jsonl"}
				old.turnID, next.turnID = "turn_A", "turn_A"
				app.mu.Lock()
				tab.Ctrl, tab.SessionPath, tab.SessionGeneration = old, old.path, 7
				app.mu.Unlock()
				old.afterSnapshot = func() {
					if !app.mu.TryLock() {
						t.Fatal("App.mu held during RuntimeStatus")
					}
					defer app.mu.Unlock()
					switch change {
					case "turn":
						old.turnID = "turn_B"
					case "generation":
						tab.SessionGeneration++
					case "controller":
						tab.Ctrl = next
					case "tab":
						app.tabs[tab.ID] = &WorkspaceTab{ID: tab.ID, Scope: tab.Scope, Ctrl: old, SessionPath: old.path, SessionGeneration: 7}
					case "path":
						tab.SessionPath = "b.jsonl"
					}
				}
				var receipt InboxCancelResultView
				var err error
				if action == "stop" {
					err = app.InterruptTurnForTab(tab.ID, "turn_A")
				} else {
					receipt, err = app.InterruptTurnWithInboxItemsForTab(tab.ID, "turn_A", []string{"queued"})
				}
				if old.afterSnapshot != nil {
					t.Fatal("transition never ran")
				}
				if change == "unchanged" {
					if err != nil || old.stops+old.plain != 1 {
						t.Fatalf("current stop: err=%v escalation=%d cancel=%d", err, old.stops, old.plain)
					}
					if action == "stop_with_inbox" && (old.withdrawals != 1 || len(receipt.DiscardedItemIDs) != 1 || receipt.DiscardedItemIDs[0] != "queued") {
						t.Fatalf("current withdrawal: calls=%d receipt=%+v", old.withdrawals, receipt)
					}
					return
				}
				if code, _ := inboxErrorCodeFor(err); code != "turn_changed" || len(receipt.DiscardedItemIDs) != 0 || old.stops+old.plain+old.withdrawals+next.stops+next.plain+next.withdrawals != 0 {
					t.Fatalf("stale stop: err=%v receipt=%+v old=%d/%d/%d next=%d/%d/%d", err, receipt,
						old.stops, old.plain, old.withdrawals, next.stops, next.plain, next.withdrawals)
				}
			})
		}
	}
}

// Simulate a legacy controller with no ability to capture the original turn.
type sessionOnlyStopTL2566 struct {
	stubSessionAPI
	calls int
}

func (*sessionOnlyStopTL2566) RuntimeStatus() control.RuntimeStatus {
	return control.RuntimeStatus{Running: true, Cancellable: true, TurnID: "A"}
}
func (c *sessionOnlyStopTL2566) CancelStop() { c.calls++ }
func (c *sessionOnlyStopTL2566) Cancel()     { c.calls++ }
func (c *sessionOnlyStopTL2566) CancelWithInboxItemsResult([]string, string) (control.InboxCancelResult, error) {
	c.calls++
	return control.InboxCancelResult{}, nil
}

func TestDesktopStopRequiresTurnGuardTL2566(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	ctrl := &sessionOnlyStopTL2566{}
	app.mu.Lock()
	tab.Ctrl = ctrl
	app.mu.Unlock()
	if err := app.InterruptTurnForTab(tab.ID, "A"); !errors.Is(err, errStopTurnChanged) {
		t.Fatalf("unguarded stop: %v", err)
	}
	res, err := app.InterruptTurnWithInboxItemsForTab(tab.ID, "A", []string{"queued"})
	if !errors.Is(err, errStopTurnChanged) || len(res.DiscardedItemIDs) != 0 || ctrl.calls != 0 {
		t.Fatalf("unguarded withdrawal: %v %+v calls=%d", err, res, ctrl.calls)
	}
}

func TestDesktopIdleStopTL2566(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	ctrl := &tl2222StopController{}
	app.mu.Lock()
	tab.Ctrl = ctrl
	app.mu.Unlock()
	if err := app.InterruptTurnForTab(tab.ID, "turn_A"); !errors.Is(err, errTurnNotRunning) {
		t.Fatalf("idle stop: %v", err)
	}
	receipt, err := app.InterruptTurnWithInboxItemsForTab(tab.ID, "turn_A", []string{"queued"})
	if !errors.Is(err, errTurnNotRunning) || len(receipt.DiscardedItemIDs) != 0 || ctrl.presses() != 0 {
		t.Fatalf("idle stop: err=%v receipt=%+v presses=%d", err, receipt, ctrl.presses())
	}
}

// A real held provider keeps B observable until cleanup. A stale request
// must leave B and its durable item intact. Both the current turn and the
// explicit session-level APIs must still reach the provider.
func TestDesktopStopTurnIdentityTL2566(t *testing.T) {
	for _, tc := range []struct {
		name    string
		inbox   bool
		session bool
	}{
		{"current", false, false},
		{"current_with_inbox", true, false},
		{"session", false, true},
		{"session_with_inbox", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tab := newTabsBridgeFixtureTL2222(t)
			p := &tl2514HeldProvider{started: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{})}
			ctrl := newTl2514HeldController(t, "turn B", p)
			path, live := ctrl.SessionPath(), ctrl.RuntimeStatus()
			if live.TurnID == "" || !live.Running || live.CancelRequested || live.StopLevel != control.StopLevelNone {
				t.Fatalf("expected live B before stop, got %+v", live)
			}
			app.mu.Lock()
			tab.Ctrl, tab.SessionPath, tab.Ready = ctrl, path, true
			app.mu.Unlock()

			var ids []string
			if tc.inbox {
				// Keep a surviving item from auto-starting on provider release.
				if err := ctrl.SetInboxPaused(true); err != nil {
					t.Fatal(err)
				}
				rec, err := ctrl.EnqueueInbox(control.InboxRequest{Submit: "pending B", Source: "desktop"})
				if err != nil || rec.ItemID == "" {
					t.Fatalf("enqueue B: %+v, %v", rec, err)
				}
				ids = []string{rec.ItemID}
			}
			var receipt InboxCancelResultView
			var err error
			if !tc.session {
				if tc.inbox {
					receipt, err = app.InterruptTurnWithInboxItemsForTab(tab.ID, "turn_A", ids)
					meta, env, readErr := ctrl.ReadInboxItem(ids[0])
					if readErr != nil || meta.State != sessioninbox.StateQueued || env.SubmitText != "pending B" || len(receipt.DiscardedItemIDs) != 0 {
						t.Errorf("stale stop changed B item: receipt=%+v item=%+v text=%q err=%v", receipt, meta, env.SubmitText, readErr)
					}
				} else {
					err = app.InterruptTurnForTab(tab.ID, "turn_A")
				}
				if st := ctrl.RuntimeStatus(); err == nil || st.TurnID != live.TurnID || !st.Running || st.CancelRequested || st.StopLevel != control.StopLevelNone {
					t.Fatalf("stale stop on B: err=%v status=%+v", err, st)
				}
				select {
				case <-p.cancelled:
					t.Fatal("stale stop reached provider B")
				default:
				}
			}

			switch {
			case tc.session && tc.inbox:
				receipt, err = app.CancelTabWithInboxItemsResult(tab.ID, ids)
			case tc.session:
				err = app.CancelStopForTab(tab.ID)
			case tc.inbox:
				receipt, err = app.InterruptTurnWithInboxItemsForTab(tab.ID, live.TurnID, ids)
			default:
				err = app.InterruptTurnForTab(tab.ID, live.TurnID)
			}
			if st := ctrl.RuntimeStatus(); err != nil || !st.CancelRequested || st.StopLevel != control.StopLevelNormal {
				t.Fatalf("valid stop on B: err=%v status=%+v, want L1", err, st)
			}
			if tc.inbox && (len(receipt.DiscardedItemIDs) != 1 || receipt.DiscardedItemIDs[0] != ids[0] || len(ctrl.InboxSnapshot().Items) != 0) {
				t.Fatalf("valid stop did not withdraw exactly %v: %+v", ids, receipt)
			}
			select {
			case <-p.cancelled:
			case <-time.After(5 * time.Second):
				t.Fatal("valid stop did not reach provider B")
			}
		})
	}
}
