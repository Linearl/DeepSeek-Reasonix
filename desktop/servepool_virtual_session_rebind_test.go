package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
				{"composer-profile", `{"collaborationMode":"plan"}`},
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

type composerApprovalProbe struct {
	*control.Controller
	writes int
}

func (p *composerApprovalProbe) ApplyToolApprovalMode(mode string) []string {
	p.writes++
	return p.Controller.ApplyToolApprovalMode(mode)
}

func TestVirtualComposerKeepsLiveApproval(t *testing.T) {
	app, path, _ := newVirtualSessionGateFixtureTL2531(t)
	tab := app.tabHoldingGatewaySession(path).tab
	probe := &composerApprovalProbe{Controller: tab.Ctrl.(*control.Controller)}
	t.Cleanup(probe.Close)
	tab.Ctrl = probe
	post := func(op, body string, want int) {
		t.Helper()
		handled, status, _, payload := gateCallTL2531(app, path, op, "", body)
		if !handled || status != want || (op == "composer-profile" && !strings.Contains(string(payload), `"drainedApprovalIDs":[]`)) {
			t.Fatalf("%s %s = %v %d %s", op, body, handled, status, payload)
		}
	}
	post("composer-profile", `{"collaborationMode":"normal","toolApprovalMode":"yolo"}`, http.StatusOK)
	if probe.writes != 1 || probe.ToolApprovalMode() != control.ToolApprovalYolo {
		t.Fatal("explicit approval did not apply")
	}
	delayed := `{"collaborationMode":"plan","goal":""}`
	for _, mode := range []string{control.ToolApprovalAsk, control.ToolApprovalAuto, control.ToolApprovalYolo} {
		post("tool-approval-mode", `{"mode":"`+mode+`"}`, http.StatusNoContent)
		// Simulate a stale tab snapshot as well as a delayed client request.
		tab.ToolApprovalMode = control.ToolApprovalYolo
		if mode == control.ToolApprovalYolo {
			tab.ToolApprovalMode = control.ToolApprovalAsk
		}
		before := probe.writes
		post("composer-profile", delayed, http.StatusOK)
		if !probe.PlanMode() || tab.Mode != tabModeFromAxes(true, mode == control.ToolApprovalYolo) || tab.ToolApprovalMode != mode || probe.ToolApprovalMode() != mode || probe.writes != before {
			t.Errorf("plan: desired %s, tab=%s live=%s extra writes=%d", mode, tab.ToolApprovalMode, probe.ToolApprovalMode(), probe.writes-before)
		}
		post("composer-profile", `{"collaborationMode":"goal","goal":"fixture"}`, http.StatusOK)
		if probe.PlanMode() || probe.Goal() != "fixture" || probe.ToolApprovalMode() != mode || probe.writes != before {
			t.Errorf("goal: desired %s, live=%s extra writes=%d", mode, probe.ToolApprovalMode(), probe.writes-before)
		}
		post("composer-profile", `{"collaborationMode":"normal"}`, http.StatusOK)
		if probe.PlanMode() || probe.Goal() != "" || probe.ToolApprovalMode() != mode || probe.writes != before {
			t.Errorf("normal: desired %s, live=%s extra writes=%d", mode, probe.ToolApprovalMode(), probe.writes-before)
		}
	}
	// The virtual desktop profile only syncs the axes. Explicit tier entry
	// remains the job of the desktop's SetCollaborationModeForTab gate.
	post("tool-approval-mode", `{"mode":"ask"}`, http.StatusNoContent)
	post("composer-profile", `{"collaborationMode":"autopilot"}`, http.StatusOK)
	if probe.AutopilotActive() || tab.Autopilot || probe.ToolApprovalMode() != control.ToolApprovalAsk {
		t.Fatal("desktop profile implicitly armed autopilot or changed approval")
	}
	post("composer-profile", `{"collaborationMode":"autopilot","toolApprovalMode":"yolo"}`, http.StatusOK)
	if probe.AutopilotActive() || tab.Autopilot || probe.ToolApprovalMode() != control.ToolApprovalYolo {
		t.Fatal("explicit desktop profile changed tier semantics")
	}
	tab.Autopilot, tab.AutopilotMaxRuntime = true, time.Hour
	if !probe.ArmAutopilotPosture(0, 0, false, false, tab.AutopilotMaxRuntime) {
		t.Fatal("unable to seed the existing unattended posture")
	}
	post("composer-profile", delayed, http.StatusOK)
	if !probe.AutopilotActive() || !tab.Autopilot || !probe.PlanMode() || probe.ToolApprovalMode() != control.ToolApprovalYolo {
		t.Fatal("a desktop plan switch cleared the existing unattended posture")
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
