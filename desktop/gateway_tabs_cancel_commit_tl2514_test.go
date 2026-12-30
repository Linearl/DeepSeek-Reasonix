package main

import (
	"net/http"
	"testing"

	"reasonix/internal/control"
)

// Run the transition synchronously after capturing the old turn, before the
// gateway can act on it. Disarm first so subsequent status reads see live state.
type cancelCommitControllerTL2514 struct {
	stubSessionAPI
	turnID        string
	afterSnapshot func()
	stops, plain  int
}

func (c *cancelCommitControllerTL2514) RuntimeStatus() control.RuntimeStatus {
	st := control.RuntimeStatus{Running: true, TurnID: c.turnID}
	if c.stops > 0 {
		st.StopLevel = control.StopLevelNormal
	}
	if change := c.afterSnapshot; change != nil {
		c.afterSnapshot = nil
		change()
	}
	return st
}

func (c *cancelCommitControllerTL2514) CancelStop() { c.stops++ }
func (c *cancelCommitControllerTL2514) Cancel()     { c.plain++ }

// CancelStopIfTurn models the tl2567 controller contract: the first targeted
// press signals the one cancel and answers StopLevelNormal; every repeat for
// the same turn is idempotent — same handling level, no re-signal.
func (c *cancelCommitControllerTL2514) CancelStopIfTurn(turn, _ string, lockBinding func() func()) (int, bool) {
	unlock := lockBinding()
	if unlock == nil {
		return 0, false
	}
	defer unlock()
	if turn == "" || turn != c.turnID {
		return 0, false
	}
	if c.stops == 0 {
		c.CancelStop()
	}
	return control.StopLevelNormal, true
}

func TestTabCancelCommitTargetTL2514(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
	}{
		{"rebind", "bind_conflict"},
		{"same_path_new_generation", "bind_conflict"},
		{"same_tab_new_controller", "bind_conflict"},
		{"changed_path", "bind_conflict"},
		{"marked_removed", "bind_conflict"},
		{"same_id_new_tab", "bind_conflict"},
		{"same_controller_new_turn", "turn_changed"},
		{"unchanged", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tab := newTabsBridgeFixtureTL2222(t)
			old := &cancelCommitControllerTL2514{turnID: "turn-9"}
			next := &cancelCommitControllerTL2514{turnID: "turn-9"}
			app.mu.Lock()
			tab.Ctrl, tab.SessionPath, tab.SessionGeneration = old, "a.jsonl", 7
			app.mu.Unlock()
			body := []byte(`{"expectedBindVersion":"` + tabBindVersion(7) + `","expectedTurnId":"turn-9"}`)
			old.afterSnapshot = func() {
				if tc.name == "same_controller_new_turn" {
					old.turnID = "turn-10"
					return
				}
				if tc.name == "unchanged" {
					return
				}
				// Never block on a lock held by the caller of RuntimeStatus.
				if !app.mu.TryLock() {
					t.Fatal("cannot simulate rebind: App.mu held during controller status read")
				}
				defer app.mu.Unlock()
				switch tc.name {
				case "rebind":
					tab.SessionPath = "b.jsonl"
					tab.SessionGeneration++
					tab.Ctrl = next
				case "same_path_new_generation":
					tab.SessionGeneration++
				case "changed_path":
					tab.SessionPath = "changed.jsonl"
				case "marked_removed":
					tab.Removed = true
				case "same_tab_new_controller":
					tab.Ctrl = next
				case "same_id_new_tab":
					tab.Removed = true
					app.tabs[tab.ID] = &WorkspaceTab{
						ID: tab.ID, Scope: tab.Scope, SessionPath: tab.SessionPath,
						SessionGeneration: tab.SessionGeneration, Ctrl: next,
					}
				}
			}

			resp := app.gatewayTabAction(tab.ID, "cancel", "", body)
			if old.afterSnapshot != nil {
				t.Fatal("gateway never sampled the original controller")
			}
			if tc.code != "" {
				if resp.Status != http.StatusConflict || resp.Code != tc.code {
					t.Errorf("cancel = %+v, want 409 %s", resp, tc.code)
				}
				if old.stops+old.plain+next.stops+next.plain != 0 {
					t.Errorf("unexpected escalation/plain presses: original %d/%d, replacement %d/%d",
						old.stops, old.plain, next.stops, next.plain)
				}
				return
			}
			// tl2567: three targeted presses ride the same idempotent stop —
			// every payload reports the same handling level and the fake
			// signals exactly one cancel (a click ladder would push the
			// level/press counts up and go red here).
			for press := 1; press <= 3; press++ {
				if press > 1 {
					resp = app.gatewayTabAction(tab.ID, "cancel", "", body)
				}
				payload, ok := resp.Payload.(map[string]any)
				if resp.Code != "" || !ok || payload["status"] != "stop_requested" || payload["stopLevel"] != control.StopLevelNormal ||
					old.stops != 1 || old.plain != 0 {
					t.Fatalf("press %d: cancel = %+v, escalation/plain presses = %d/%d", press, resp, old.stops, old.plain)
				}
			}
		})
	}
}

// A controller without a conditional stop can still drive the desktop button,
// but a targeted request must never drop its conditions to use that button.
type legacyStopControllerTL2514 struct {
	tl2222StopController
}

func (c *legacyStopControllerTL2514) RuntimeStatus() control.RuntimeStatus {
	return control.RuntimeStatus{Running: true, TurnID: "turn-9"}
}

func TestTabCancelCannotDowngradeTargetTL2514(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	ctrl := &legacyStopControllerTL2514{}
	app.mu.Lock()
	tab.Ctrl, tab.SessionGeneration = ctrl, 7
	app.mu.Unlock()
	for _, body := range []string{
		`{"expectedTurnId":"turn-9"}`,
		`{"expectedBindVersion":"` + tabBindVersion(7) + `"}`,
	} {
		res := app.gatewayTabAction(tab.ID, "cancel", "", []byte(body))
		if res.Status != http.StatusConflict || res.Code != "cancel_failed" || ctrl.presses() != 0 {
			t.Fatalf("unconditional fallback on targeted cancellation: %+v, presses %d", res, ctrl.presses())
		}
	}
	res := app.gatewayTabAction(tab.ID, "cancel", "", nil)
	if res.Code != "" || ctrl.presses() != 1 {
		t.Fatalf("legacy stop: %+v, presses %d", res, ctrl.presses())
	}
}
