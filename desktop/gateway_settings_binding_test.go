package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/servepool"
)

func settingsQueryTL2644(path, id, version string) string {
	return url.Values{"session": {path}, "expectedTabId": {id}, "expectedBindVersion": {version}}.Encode()
}

func TestGatewayProjectSettingsTL2644(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := t.TempDir()
	mgr, err := servepool.NewManager(servepool.Config{
		ProjectRoots: []string{root}, ReasonixBin: filepath.Join(root, "no-serve.exe"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	a := NewApp()
	a.servePool = mgr
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path, ctrl := newTL2515Tab(t, a, "selected", dir, "project", root)
	_, focus := newTL2515Tab(t, a, "focus", t.TempDir(), "global", "")
	a.activeTabID = "focus"
	a.tabs["cold"] = &WorkspaceTab{ID: "cold", SessionPath: path, SessionGeneration: 1, Scope: "project", WorkspaceRoot: root}
	g := servepool.NewGateway(mgr, "test")
	a.installServePoolVirtualSessionGate(g)
	for _, id := range []string{"cold", "selected"} {
		entry, ok := a.gatewayTabEntry(id)
		if !ok || entry.ProjectID == "" || entry.SettingsBound != (id == "selected") {
			t.Fatalf("project %s has no accurate binding", id)
		}
		query := settingsQueryTL2644(entry.SessionPath, entry.TabID, entry.BindVersion) + "&expectedApprovalRevision=" + entry.ApprovalRevision
		req := httptest.NewRequest(http.MethodPost, "/p/"+entry.ProjectID+"/composer-profile?"+query,
			strings.NewReader(`{"collaborationMode":"plan","toolApprovalMode":"auto"}`))
		req.Header.Set("Authorization", "Bearer test")
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		if id == "cold" {
			if rec.Code != http.StatusConflict || ctrl.PlanMode() || ctrl.ToolApprovalMode() != control.ToolApprovalAsk {
				t.Fatalf("cold target fell through to same-path controller: %d %s", rec.Code, rec.Body)
			}
		} else if rec.Code != http.StatusOK || !ctrl.PlanMode() || ctrl.ToolApprovalMode() != control.ToolApprovalAuto {
			t.Fatalf("project controller missed: %d %s", rec.Code, rec.Body)
		}
		if mgr.Port(entry.ProjectID) != 0 || a.activeTabID != "focus" || focus.PlanMode() || focus.ToolApprovalMode() != control.ToolApprovalAsk {
			t.Fatal("settings escaped the selected project tab")
		}
	}
}

func TestGatewayDelayedApprovalTL2644(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	f := newTl2387Tab(t, a, "selected")
	tab := f.tab
	path := f.ctrl.SessionPath()
	tab.Ready, tab.SessionPath = true, path
	delayed := settingsQueryTL2644(path, tab.ID, tabsRowWireTL2514(t, a, tab.ID)) + "&expectedApprovalRevision=" + settingsRowTL2644(t, a, tab.ID)["approvalRevision"].(string)
	for _, next := range []string{filepath.Join(filepath.Dir(path), "b.jsonl"), path} {
		tab.SessionPath = next
		tab.SessionGeneration++
		f.ctrl.SetSessionPath(next)
	}
	f.ctrl.SubmitUserTurn("test", "test")
	card := f.awaitCard(t)
	handled, status, _, payload := gateCallTL2531(a, path, "tool-approval-mode", delayed, `{"mode":"yolo"}`)
	if !handled || status != http.StatusConflict || !strings.Contains(string(payload), "bind_conflict") ||
		f.ctrl.ToolApprovalMode() != control.ToolApprovalAsk || len(f.ctrl.PendingPromptIdentities()) != 1 {
		t.Errorf("late approval after A-B-A: %v %d %s mode=%q pending=%d", handled, status, payload,
			f.ctrl.ToolApprovalMode(), len(f.ctrl.PendingPromptIdentities()))
	}
	f.ctrl.Approve(card.Approval.ID, false, false, false)
	f.awaitTurnDone(t)
	if got := f.writer.count(); got != 0 {
		t.Errorf("stale request released %d simulated writes", got)
	}
}

func TestGatewaySettingsBindingTL2644(t *testing.T) {
	modelFastPathTestConfig(t)
	a, tab, ctrl, _, _ := activeTabApp(t, varyingStubProvider{}, savedConfigResolver(t))
	path := filepath.Join(t.TempDir(), "settings.jsonl")
	tab.SessionPath = path
	ctrl.SetSessionPath(path)
	ctrl.SetModelIdentity("prov-a/model-a1", "model-a1", "", "", nil, nil, nil)
	tab.SessionGeneration = 3
	query := settingsQueryTL2644(path, tab.ID, tabBindVersion(3))
	for _, tc := range []struct{ op, body string }{
		{"tool-approval-mode", `{"mode":"yolo"}`},
		{"composer-profile", `{"collaborationMode":"plan","toolApprovalMode":"yolo"}`},
		{"model", `{"ref":"prov-a/model-a1"}`},
		{"submit", `{"input":"/effort high"}`},
	} {
		for _, bad := range []string{settingsQueryTL2644(path, tab.ID, tabBindVersion(1)), settingsQueryTL2644(path, "other", tabBindVersion(3))} {
			handled, status, _, payload := gateCallTL2531(a, path, tc.op, bad, tc.body)
			if !handled || status != http.StatusConflict || !strings.Contains(string(payload), "bind_conflict") {
				t.Errorf("%s stale/wrong tab: %v %d %s", tc.op, handled, status, payload)
			}
		}
	}
	if ctrl.ToolApprovalMode() != control.ToolApprovalAsk || ctrl.PlanMode() || tab.Effort != nil {
		t.Error("stale settings mutated the target")
	}
	for _, level := range []string{"high", "auto"} {
		handled, status, _, payload := gateCallTL2531(a, path, "submit", query+"&expectedModelRef=prov-a%2Fmodel-a1", `{"input":"/effort `+level+`"}`)
		if !handled || status != http.StatusNoContent {
			t.Fatalf("effort %s: %v %d %s", level, handled, status, payload)
		}
		row := settingsRowTL2644(t, a, tab.ID)
		if row["settingsBound"] != true || row["effort"] != level || row["modelRef"] != "prov-a/model-a1" {
			t.Errorf("after %s: settingsBound=%v effort=%v model=%v", level, row["settingsBound"], row["effort"], row["modelRef"])
		}
	}
	handled, status, _, payload := gateCallTL2531(a, path, "model", query, `{"ref":"prov-a/model-a2"}`)
	row := settingsRowTL2644(t, a, tab.ID)
	if !handled || status != http.StatusNoContent || ctrl.ModelRef() != "prov-a/model-a2" ||
		row["modelRef"] != ctrl.ModelRef() || row["effort"] != "auto" || row["settingsBound"] != true {
		t.Fatalf("bound model switch: %v %d %s live=%s row=%+v", handled, status, payload, ctrl.ModelRef(), row)
	}
}

func settingsRowTL2644(t *testing.T, a *App, id string) map[string]any {
	t.Helper()
	entry, ok := a.gatewayTabEntry(id)
	if !ok {
		t.Fatal("settings row missing")
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(data, &row); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestGatewaySettingsUnavailableTL2644(t *testing.T) {
	for _, state := range []string{"cold", "starting", "read-only", "spectator", "closing", "wrong-controller"} {
		t.Run(state, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			a := NewApp()
			path, ctrl := newTL2515Tab(t, a, "selected", t.TempDir(), "global", "")
			tab := a.tabs["selected"]
			query := settingsQueryTL2644(path, tab.ID, tabBindVersion(1))
			switch state {
			case "cold":
				tab.Ctrl, tab.Ready = nil, false
			case "starting":
				tab.Ready = false
			case "read-only":
				tab.ReadOnly = true
				tab.Effort = new(string)
			case "spectator":
				tab.Takeover.Spectator = true
			case "closing":
				tab.Closing = true
			case "wrong-controller":
				ctrl.SetSessionPath(filepath.Join(filepath.Dir(path), "other.jsonl"))
			}
			row := settingsRowTL2644(t, a, tab.ID)
			if row["settingsBound"] != false {
				t.Fatal("unavailable tab advertised as writable")
			}
			if state == "read-only" && row["effort"] != "auto" {
				t.Fatalf("missing confirmed effort on read-only controller: %v", row["effort"])
			}
			handled, status, _, payload := gateCallTL2531(a, path, "tool-approval-mode", query, `{"mode":"yolo"}`)
			if !handled || status != http.StatusConflict || ctrl.ToolApprovalMode() != control.ToolApprovalAsk || tab.ToolApprovalMode != "" {
				t.Errorf("unavailable settings: %v %d %s mode=%s", handled, status, payload, ctrl.ToolApprovalMode())
			}
			if state == "cold" && (!strings.Contains(string(payload), "workspace_starting") || tab.Ctrl != nil || tab.BuildGeneration != 0) {
				t.Errorf("expected cold refusal without wake: %s", payload)
			}
		})
	}
}
