package main

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/control"
)

// A soft cancellation on the phone cannot recall a request already in
// transit. Repeating ASK must fence it even when the binding stays the same.
func TestPolicyRevisionRejectsLateWideningTL2644(t *testing.T) {
	for _, kind := range []string{"session-only", "duplicate", "same-mode", "composer", "desktop"} {
		t.Run(kind, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			a := NewApp()
			f := newTl2387Tab(t, a, "selected")
			tab := f.tab
			path := f.ctrl.SessionPath()
			tab.Ready, tab.SessionPath = true, path
			entry, _ := a.gatewayTabEntry(tab.ID)
			rev, _ := settingsRowTL2644(t, a, tab.ID)["approvalRevision"].(string)
			query := settingsQueryTL2644(path, tab.ID, entry.BindVersion) + "&expectedApprovalRevision=" + url.QueryEscape(rev)
			op, body := "tool-approval-mode", `{"mode":"yolo"}`
			switch kind {
			case "session-only":
				query = "session=" + url.QueryEscape(path)
				for _, next := range []string{filepath.Join(filepath.Dir(path), "b.jsonl"), path} {
					tab.SessionGeneration++
					tab.SessionPath = next
					f.ctrl.SetSessionPath(next)
				}
			case "duplicate":
				query += "&expectedApprovalRevision=" + url.QueryEscape(rev)
			case "desktop":
				a.SetToolApprovalModeForTab(tab.ID, control.ToolApprovalAsk)
			default:
				handled, status, _, payload := gateCallTL2531(a, path, "tool-approval-mode", query, `{"mode":"ask"}`)
				if !handled || status != http.StatusNoContent {
					t.Fatalf("fresh revocation refused: %v %d %s", handled, status, payload)
				}
				if kind == "composer" {
					op, body = "composer-profile", `{"collaborationMode":"normal","toolApprovalMode":"yolo"}`
				}
			}

			f.ctrl.SubmitUserTurn("test", "test")
			card := f.awaitCard(t)
			handled, status, _, payload := gateCallTL2531(a, path, op, query, body)
			if !handled || status != http.StatusConflict || len(f.ctrl.PendingPromptIdentities()) != 1 ||
				f.ctrl.ToolApprovalMode() != control.ToolApprovalAsk {
				t.Errorf("stale %s: %v %d %s, mode=%s", op, handled, status, payload, f.ctrl.ToolApprovalMode())
			}
			f.ctrl.Approve(card.Approval.ID, false, false, false)
			f.awaitTurnDone(t)
			if n := f.writer.count(); n != 0 {
				t.Errorf("stale approval released %d simulated writes", n)
			}
		})
	}
}

func TestEffortRequiresOriginalModelTL2646(t *testing.T) {
	modelFastPathTestConfig(t)
	a, tab, ctrl, _, _ := activeTabApp(t, varyingStubProvider{}, savedConfigResolver(t))
	path := filepath.Join(t.TempDir(), "settings.jsonl")
	tab.SessionPath, tab.SessionGeneration = path, 3
	ctrl.SetSessionPath(path)
	ctrl.SetModelIdentity("prov-a/model-a2", "model-a2", "", "", nil, nil, nil)
	q := settingsQueryTL2644(path, tab.ID, tabBindVersion(3))
	for _, model := range []string{"", "&expectedModelRef=prov-a%2Fmodel-a1", "&expectedModelRef=prov-a%2Fmodel-a2&expectedModelRef=x"} {
		handled, status, _, payload := gateCallTL2531(a, path, "submit", q+model, `{"input":"/effort high"}`)
		if !handled || status != http.StatusConflict || tab.Effort != nil {
			t.Errorf("stale model=%q: %v %d %s, effort mutated=%v", model, handled, status, payload, tab.Effort != nil)
		}
	}
	row := settingsRowTL2644(t, a, tab.ID)
	if row["settingsProtocol"] != float64(2) || row["effortState"] != "inherit" ||
		row["approvalRevision"] == nil || strings.TrimSpace(row["approvalRevision"].(string)) == "" {
		t.Error("missing exact settings contract")
	}
}

func TestGatewayAutopilotReadbackTL2644(t *testing.T) {
	a, _, _ := autopilotGateTestApp(t, control.ToolApprovalAsk)
	path, ctrl := newTL2515Tab(t, a, "remote", t.TempDir(), "global", "")
	tab := a.tabs["remote"]
	installNoopRuntimeEvents(a, tab.Sink)
	for _, mode := range []string{"autopilot", "normal"} {
		entry, ok := a.gatewayTabEntry(tab.ID)
		if !ok || !entry.SettingsBound || entry.ApprovalRevision == "" {
			t.Fatal("no original settings token")
		}
		q := settingsQueryTL2644(path, tab.ID, entry.BindVersion) + "&expectedApprovalRevision=" + entry.ApprovalRevision
		handled, status, _, payload := gateCallTL2531(a, path, "composer-profile", q, `{"collaborationMode":"`+mode+`"}`)
		after, _ := a.gatewayTabEntry(tab.ID)
		if !handled || status != http.StatusOK || after.Autopilot != (mode == "autopilot") ||
			after.CollaborationMode != mode || entry.ApprovalRevision == after.ApprovalRevision ||
			ctrl.ToolApprovalMode() != control.ToolApprovalYolo || after.ApprovalMode != ctrl.ToolApprovalMode() {
			t.Fatalf("%s refused or misreported: %v %d %s mode=%s autopilot=%v approval=%s", mode,
				handled, status, payload, after.CollaborationMode, after.Autopilot, after.ApprovalMode)
		}
		_, code, _, _ := gateCallTL2531(a, path, "composer-profile", q, `{"collaborationMode":"autopilot"}`)
		if code != http.StatusConflict {
			t.Fatalf("reused stale token: %d", code)
		}
	}
}

type staleArmProbeTL2644 struct {
	*control.Controller
	afterArm func()
}

func (p *staleArmProbeTL2644) ArmAutopilotPosture(grace, wait time.Duration, enabled, auto bool, max time.Duration) bool {
	if !p.Controller.ArmAutopilotPosture(grace, wait, enabled, auto, max) {
		return false
	}
	p.afterArm()
	return true
}

func TestGatewayAutopilotReadbackRefusesRebindingDuringArmTL2644(t *testing.T) {
	a, _, _ := autopilotGateTestApp(t, control.ToolApprovalAsk)
	path, ctrl := newTL2515Tab(t, a, "remote", t.TempDir(), "global", "")
	tab := a.tabs["remote"]
	installNoopRuntimeEvents(a, tab.Sink)
	changed := false
	p := &staleArmProbeTL2644{Controller: ctrl, afterArm: func() {
		changed = true
		a.mu.Lock()
		tab.SessionGeneration++
		a.mu.Unlock()
	}}
	tab.Ctrl = p
	entry, ok := a.gatewayTabEntry(tab.ID)
	if !ok || !entry.SettingsBound || entry.ApprovalRevision == "" {
		t.Fatal("no initial target")
	}
	q := settingsQueryTL2644(path, tab.ID, entry.BindVersion) + "&expectedApprovalRevision=" + entry.ApprovalRevision
	handled, status, _, _ := gateCallTL2531(a, path, "composer-profile", q, `{"collaborationMode":"autopilot"}`)
	if !changed || !handled || status != http.StatusConflict || tab.Autopilot || ctrl.ToolApprovalMode() != control.ToolApprovalAsk {
		t.Fatalf("changed=%t, status=%d, autopilot=%t, mode=%s", changed, status, tab.Autopilot, ctrl.ToolApprovalMode())
	}
}
