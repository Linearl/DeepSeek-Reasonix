package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/event"
)

func TestVirtualGateWriteRejectsRebind(t *testing.T) {
	for _, change := range []string{"rebind", "generation", "replacement", "controller", "tab-path", "controller-path"} {
		t.Run(change, func(t *testing.T) {
			app, path, other := newVirtualSessionGateFixtureTL2531(t)
			owner := app.tabHoldingGatewaySession(path)
			tab := owner.tab
			if tab == nil {
				t.Fatal("fixture did not select the held session")
			}
			t.Cleanup(tab.Ctrl.Close)
			// Interleave at the exact boundary between selection and dispatch.
			switch change {
			case "rebind", "controller":
				if change == "rebind" {
					tab.SessionPath = other
				}
				tab.Ctrl = control.New(control.Options{SessionPath: tab.SessionPath, SessionDir: filepath.Dir(path), Sink: event.Discard})
				t.Cleanup(tab.Ctrl.Close)
			case "generation":
				tab.SessionGeneration++
			case "replacement":
				tab = &WorkspaceTab{ID: tab.ID, SessionPath: path, Ctrl: tab.Ctrl}
				app.tabs[tab.ID] = tab
			case "tab-path":
				tab.SessionPath = other
			case "controller-path":
				tab.Ctrl.(*control.Controller).SetSessionPath(other)
			}
			tab.Model = "prov-a/model-a1"
			before := tab.Ctrl.ToolApprovalMode()
			for _, tc := range []struct{ op, body string }{
				{"tool-approval-mode", `{"mode":"yolo"}`},
				{"composer-profile", `{"collaborationMode":"plan","toolApprovalMode":"auto"}`},
				{"model", `{"ref":"prov-a/model-a2"}`},
				{"submit", `{"input":"/model prov-a/model-a1"}`},
				{"submit", `{"input":"/effort high"}`},
			} {
				handled, status, _, body, _ := app.virtualGateSessionWrite(owner, true, tc.op, []byte(tc.body))
				if !handled || status != http.StatusConflict || !strings.Contains(string(body), "bind_conflict") {
					t.Fatalf("%s %s after %s = %v %d %s", tc.op, tc.body, change, handled, status, body)
				}
				if tab.Model != "prov-a/model-a1" || tab.Effort != nil || tab.ToolApprovalMode != "" ||
					tab.Ctrl.ToolApprovalMode() != before || tab.Ctrl.PlanMode() || app.effortSwitcher().RebuildInFlight(tab.ID) {
					t.Fatalf("%s %s changed the replacement session", tc.op, tc.body)
				}
			}
		})
	}
}

func TestVirtualGateWriteCurrentBinding(t *testing.T) {
	modelFastPathTestConfig(t)
	app, tab, ctrl, _, _ := activeTabApp(t, provAStubProvider{}, savedConfigResolver(t))
	path := filepath.Join(t.TempDir(), "held.jsonl")
	tab.SessionPath = path
	ctrl.SetSessionPath(path)
	call := func(op, body string, want int) string {
		t.Helper()
		handled, status, _, payload := gateCallTL2531(app, path, op, "", body)
		if !handled || status != want {
			t.Fatalf("%s %s = %v %d %s, want %d", op, body, handled, status, payload, want)
		}
		return string(payload)
	}
	call("tool-approval-mode", `{"mode":"yolo"}`, http.StatusNoContent)
	if tab.ToolApprovalMode != control.ToolApprovalYolo || ctrl.ToolApprovalMode() != control.ToolApprovalYolo {
		t.Fatal("approval mode did not reach the selected session")
	}
	body := call("composer-profile", `{"collaborationMode":"plan","toolApprovalMode":"ask"}`, http.StatusOK)
	if !strings.Contains(body, `"drainedApprovalIDs":[]`) || !ctrl.PlanMode() || ctrl.ToolApprovalMode() != control.ToolApprovalAsk {
		t.Fatalf("composer mode or receipt mismatch: %s", body)
	}
	call("model", `{"ref":"prov-a/model-a2"}`, http.StatusNoContent)
	if tabModelOf(app, tab) != "prov-a/model-a2" {
		t.Fatal("model did not reach the selected session")
	}
	call("submit", `{"input":"/model prov-a/model-a1"}`, http.StatusNoContent)
	if tabModelOf(app, tab) != "prov-a/model-a1" {
		t.Fatal("slash model did not reach the selected session")
	}
}

func TestVirtualGateEffortCurrentBinding(t *testing.T) {
	modelFastPathTestConfig(t)
	app, tab, ctrl, _, _ := activeTabApp(t, varyingStubProvider{}, nil)
	path := filepath.Join(t.TempDir(), "effort.jsonl")
	tab.SessionPath = path
	ctrl.SetSessionPath(path)
	handled, status, _, body := gateCallTL2531(app, path, "submit", "", `{"input":"/effort high"}`)
	if !handled || status != http.StatusNoContent || tab.Effort == nil || *tab.Effort != "high" || tab.Ctrl != ctrl {
		t.Fatalf("effort did not reach the selected controller: %v %d %s", handled, status, body)
	}
}
