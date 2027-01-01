package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// A tab restored in the background is visible in /tabs before a controller
// exists. Opening the same conversation again must not keep reporting a
// binding change when the echoed path and generation are both current.
func TestGatewayInboxColdTabTL2631(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	path := filepath.Join(t.TempDir(), "cold.jsonl")
	cold := &WorkspaceTab{ID: "cold", Scope: "global", SessionPath: path, SessionGeneration: 7}
	a.tabs[cold.ID] = cold
	_, other := newTL2515Tab(t, a, "focus", t.TempDir(), "global", "")
	a.activeTabID = "focus"
	entry, ok := a.gatewayTabEntry(cold.ID)
	if !ok || entry.Phase != "starting" || entry.BindVersion != tabBindVersion(7) {
		t.Fatalf("cold tab not published with binding: %+v", entry)
	}
	if resp := a.gatewayTabPrompts(cold.ID); resp.Status != http.StatusConflict || resp.Code != "workspace_starting" {
		t.Fatalf("prompt read: %+v", resp)
	}
	submit := func(t *testing.T, session, bind, intent string) string {
		t.Helper()
		body, err := json.Marshal(map[string]string{
			"session": session, "bindVersion": bind, "turnId": "turn",
			"idempotencyKey": "test-cold", "input": "hello", "intent": intent,
		})
		if err != nil {
			t.Fatal(err)
		}
		resp := tl2515SubmitBody(t, a, cold.ID, body)
		if resp.Status != http.StatusConflict {
			t.Fatalf("want conflict, got %+v", resp)
		}
		return resp.Code
	}
	for _, c := range []struct{ name, session, bind, intent, want string }{
		{"same", path, entry.BindVersion, "followup", "workspace_starting"},
		{"reenter", path, entry.BindVersion, "followup", "workspace_starting"},
		{"switched", path + ".other", entry.BindVersion, "followup", "inbox_target_changed"},
		{"stale", path, tabBindVersion(6), "followup", "inbox_target_changed"},
		{"unbound", path, "", "followup", "inbox_target_changed"},
		{"steer", path, entry.BindVersion, "steer", "steer_target_changed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := submit(t, c.session, c.bind, c.intent); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
	cold.ReadOnly = true
	if code := submit(t, path, entry.BindVersion, "followup"); code != "channel_read_only" {
		t.Errorf("cold read-only tab = %s", code)
	}
	cold.ReadOnly = false
	cold.StartupErr = "synthetic failure"
	if code := submit(t, path, entry.BindVersion, "followup"); code != "workspace_start_failed" {
		t.Errorf("startup failure = %s", code)
	}
	cold.Closing = true
	if code := submit(t, path, entry.BindVersion, "followup"); code != "inbox_target_changed" {
		t.Errorf("closing = %s", code)
	}
	if cold.Ctrl != nil || a.activeTabID != "focus" || len(other.InboxSnapshot().Items) != 0 {
		t.Fatal("a refusal must neither activate the cold tab nor send elsewhere")
	}
}

func postTabOpenTL2631(t *testing.T, a *App, body any) (int, string, servepool.TabListEntry) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Error(err)
		return 0, "", servepool.TabListEntry{}
	}
	g := servepool.NewGateway(nil, "test")
	g.SetTabBridge(gatewayTabBridge{a})
	req := httptest.NewRequest(http.MethodPost, "/tabs/open", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, req)
	var resp struct {
		servepool.TabListEntry
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Error(err)
		return rec.Code, "", servepool.TabListEntry{}
	}
	return rec.Code, resp.Code, resp.TabListEntry
}

func coldGatewayTabTL2631(t *testing.T) (*App, *WorkspaceTab) {
	t.Helper()
	a, _ := newTabsBridgeFixtureTL2222(t)
	root := globalTabWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cold.jsonl")
	writeHistoryTestSession(t, path, "cold prompt")
	tab := &WorkspaceTab{
		ID: "cold", Scope: "global", WorkspaceRoot: root, SessionPath: path,
		Sink: newTabSink("cold", a, nil), DisabledMCP: map[string]ServerView{},
	}
	a.tabs[tab.ID] = tab
	a.tabOrder = append(a.tabOrder, tab.ID)
	installNoopRuntimeEvents(a, tab.Sink)
	t.Cleanup(func() {
		if ctrl := a.controllerForTab(tab); ctrl != nil {
			ctrl.Close()
		}
		tab.ReleaseSessionLease()
		a.closeAllSharedHosts()
	})
	return a, tab
}

func TestGatewayOpenRefusalTL2631(t *testing.T) {
	for _, name := range []string{
		"readOnly", "spectator", "legacyReadOnly", "legacyTopic", "legacyRebind",
		"replaced", "stale", "closing", "removed", "remote", "scope", "project", "root", "topic", "path",
		"noID", "noVersion", "noPath", "blankID", "blankVersion", "emptyPair", "nullVersion",
		"otherOwner", "detachedOwner",
	} {
		t.Run(name, func(t *testing.T) {
			a, tab := coldGatewayTabTL2631(t)
			body := map[string]any{
				"scope": tab.Scope, "sessionPath": tab.SessionPath,
				"expectedTabId": tab.ID, "expectedBindVersion": tabBindVersion(tab.SessionGeneration),
			}
			wantStatus, wantCode := http.StatusConflict, "bind_conflict"
			switch name {
			case "readOnly":
				tab.ReadOnly = true
				wantCode = "channel_read_only"
			case "spectator":
				tab.Takeover.Spectator = true
				wantCode = "channel_read_only"
			case "legacyReadOnly", "legacyTopic", "legacyRebind":
				tab.ReadOnly = true
				delete(body, "expectedTabId")
				delete(body, "expectedBindVersion")
				wantStatus, wantCode = http.StatusOK, ""
				if name != "legacyReadOnly" {
					tab.TopicID, body["topicId"] = "cold-topic", "cold-topic"
					delete(body, "sessionPath")
				}
				if name == "legacyRebind" {
					// A topic-only skeleton has no live path for preferLiveSessionPath
					// to reuse. This exercises the actual rebind branch.
					body["sessionPath"], tab.SessionPath = tab.SessionPath, ""
					wantStatus, wantCode = http.StatusServiceUnavailable, "open_failed"
				}
			case "replaced":
				body["expectedTabId"] = "gone"
			case "otherOwner":
				a.tabs["tl2222-tab"].SessionPath = tab.SessionPath
			case "detachedOwner":
				a.detachedSessions[sessionRuntimeKey(tab.SessionPath)] = &WorkspaceTab{ID: "detached", SessionPath: tab.SessionPath}
			case "stale":
				tab.SessionGeneration++
			case "closing":
				tab.Closing = true
			case "removed":
				tab.Removed = true
			case "remote":
				a.registry.Tabs[tab.ID] = &remoteTab{Id: tab.ID}
			case "scope":
				body["scope"], body["workspaceRoot"] = "project", t.TempDir()
			case "project":
				body["projectId"] = "other"
			case "root":
				tab.Scope, body["scope"], body["workspaceRoot"] = "project", "project", t.TempDir()
			case "topic":
				body["topicId"] = "other"
			case "path":
				body["sessionPath"] = tab.SessionPath + ".wrong"
			case "emptyPair":
				body["expectedTabId"], body["expectedBindVersion"] = "", ""
				wantStatus, wantCode = http.StatusBadRequest, "missing_target_identity"
			case "nullVersion":
				delete(body, "expectedTabId")
				body["expectedBindVersion"] = nil
				wantStatus, wantCode = http.StatusBadRequest, "missing_target_identity"
			case "blankID", "blankVersion":
				body[map[string]string{"blankID": "expectedTabId", "blankVersion": "expectedBindVersion"}[name]] = " "
				wantStatus, wantCode = http.StatusBadRequest, "missing_target_identity"
			case "noID", "noVersion", "noPath":
				delete(body, map[string]string{"noID": "expectedTabId", "noVersion": "expectedBindVersion", "noPath": "sessionPath"}[name])
				wantStatus, wantCode = http.StatusBadRequest, "missing_target_identity"
			}
			builds := 0
			a.tabBuildStartHook = func(string) { builds++ }
			status, code, entry := postTabOpenTL2631(t, a, body)
			if status != wantStatus || code != wantCode || (status != http.StatusOK && entry.TabID != "") || (status == http.StatusOK && entry.TabID != tab.ID) {
				t.Errorf("open = %d %q tab=%q, want %d %q", status, code, entry.TabID, wantStatus, wantCode)
			}
			if builds != 0 || tab.BuildGeneration != 0 || tab.RuntimeID != "" || tab.Ctrl != nil || len(a.tabs) != 2 ||
				tab.RemoteOpenedBy != "" || a.activeTabID != "tl2222-tab" || (wantStatus != http.StatusOK && tab.OpenedAtUnix != 0) {
				t.Fatalf("unexpected side effect: builds=%d generation=%d tabs=%d opened=%d", builds, tab.BuildGeneration, len(a.tabs), tab.OpenedAtUnix)
			}
		})
	}
}

func TestGatewayOpenReplacementDuringLookupTL2631(t *testing.T) {
	a, original := coldGatewayTabTL2631(t)
	replacement := &WorkspaceTab{
		ID: original.ID, Scope: original.Scope, WorkspaceRoot: original.WorkspaceRoot, SessionPath: original.SessionPath,
	}
	a.bindingResolve.walkHook = func() {
		a.mu.Lock()
		a.tabs[original.ID] = replacement
		a.mu.Unlock()
	}
	status, code, _ := postTabOpenTL2631(t, a, map[string]string{
		"scope": original.Scope, "sessionPath": original.SessionPath,
		"expectedTabId": original.ID, "expectedBindVersion": tabBindVersion(original.SessionGeneration),
	})
	if a.tabs[original.ID] != replacement || status != http.StatusConflict || code != "bind_conflict" ||
		original.BuildGeneration != 0 || replacement.BuildGeneration != 0 {
		t.Fatalf("replacement during lookup: %d %q, builds=%d/%d", status, code, original.BuildGeneration, replacement.BuildGeneration)
	}
}

func TestGatewayColdOpenTL2631(t *testing.T) {
	a, tab := coldGatewayTabTL2631(t)
	_, saved, fallback := configureSameNameModelProviders(t)
	path, root := tab.SessionPath, tab.WorkspaceRoot
	if err := agent.SetBranchModelPreserveUpdated(path, saved); err != nil {
		t.Fatal(err)
	}
	tab.Model = fallback
	a.ctx = context.Background()
	a.readyHook = func() {}
	release := make(chan struct{})
	a.tabBuildStartHook = func(string) { <-release }
	binding := tabsRowWireTL2514(t, a, tab.ID)
	body := map[string]string{
		"scope": "global", "projectId": "global", "sessionPath": path,
		"expectedTabId": tab.ID, "expectedBindVersion": binding,
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			status, code, entry := postTabOpenTL2631(t, a, body)
			if status != http.StatusOK || code != "" || entry.TabID != tab.ID || entry.BindVersion != binding ||
				entry.SessionPath != path || entry.Phase != "starting" || entry.Scope != "global" || entry.RemoteOpened {
				t.Errorf("cold open = %d %q %+v", status, code, entry)
			}
		})
	}
	wg.Wait()
	done := a.tabBuildDone(tab.ID)
	close(release)
	if done == nil {
		t.Fatal("open did not start the cold controller")
	}
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("controller did not finish starting")
	}
	status, code, entry := postTabOpenTL2631(t, a, body)
	if status != http.StatusOK || code != "" || entry.TabID != tab.ID || entry.Phase != "ready" || entry.BindVersion != binding ||
		entry.Scope != "global" || entry.ProjectID != "global" || entry.SessionPath != path || tab.BuildGeneration != 1 ||
		a.activeTabID != "tl2222-tab" || tab.RemoteOpenedBy != "" || tab.Ctrl == nil {
		t.Fatalf("reopen = %d %q %+v, builds=%d startup=%s", status, code, entry, tab.BuildGeneration, tab.StartupErr)
	}
	if tab.Ctrl.SessionPath() != path || tab.Ctrl.ModelRef() != saved || !sameProjectRoot(tab.Ctrl.WorkspaceRoot(), root) {
		t.Fatalf("restored path=%s model=%s root=%s", tab.Ctrl.SessionPath(), tab.Ctrl.ModelRef(), tab.Ctrl.WorkspaceRoot())
	}
	if row := settingsRowTL2644(t, a, tab.ID); row["settingsBound"] != true || row["modelRef"] != saved {
		t.Fatalf("woken tab settings unavailable: %+v", row)
	}
	if err := tab.Ctrl.SetInboxPaused(true); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"first", "first", "second"} {
		raw, err := json.Marshal(map[string]string{
			"session": path, "bindVersion": binding, "idempotencyKey": key, "input": key,
			"expectedApprovalMode": entry.ApprovalMode, "expectedModelRef": saved,
		})
		if err != nil {
			t.Fatal(err)
		}
		tl2515ReceiptPayload(t, tl2515SubmitBody(t, a, tab.ID, raw), key)
	}
	if items := tab.Ctrl.InboxSnapshot().Items; len(items) != 2 || items[0].Idempotency != "first" || items[1].Idempotency != "second" {
		t.Fatalf("unexpected order or duplicate: %+v", items)
	}
	query := settingsQueryTL2644(entry.SessionPath, entry.TabID, entry.BindVersion) + "&expectedApprovalRevision=" + entry.ApprovalRevision
	handled, status, _, payload := gateCallTL2531(a, path, "tool-approval-mode", query, `{"mode":"auto"}`)
	if !handled || status != http.StatusNoContent || tab.Ctrl.ToolApprovalMode() != control.ToolApprovalAuto {
		t.Fatalf("write after targeted wake: %v %d %s", handled, status, payload)
	}
}

func TestGatewayRebindABATL2631(t *testing.T) {
	a, tab, _, pathA, pathB, _ := newAtomicRebindTestApp(t)
	installNoopRuntimeEvents(a, tab.Sink)
	original := tabsRowWireTL2514(t, a, tab.ID)
	var draftMode string
	for i, path := range []string{pathB, pathA, pathA} {
		if _, err := a.ResumeSessionForTab(tab.ID, path); err != nil {
			t.Fatal(err)
		}
		want := uint64(min(i+1, 2))
		if path == pathB {
			draftMode = tab.Ctrl.ToolApprovalMode()
			if draftMode != control.ToolApprovalAsk {
				t.Fatalf("draft approval = %q, want ask", draftMode)
			}
		}
		if got := tabsRowWireTL2514(t, a, tab.ID); got != tabBindVersion(want) || tab.Ctrl.SessionPath() != path {
			t.Errorf("resume %d: version=%q path=%q, want generation %d path %q", i, got, tab.Ctrl.SessionPath(), want, path)
		}
		events := make(chan wireEventTab, 1)
		tab.Sink.RuntimeEvents.Mu.Lock()
		tab.Sink.RuntimeEvents.EmitFn = func(_ context.Context, name string, payload ...any) {
			if name == eventChannel && len(payload) == 1 {
				if wire, ok := payload[0].(wireEventTab); ok && wire.Text == "after resume" {
					events <- wire
				}
			}
		}
		tab.Sink.RuntimeEvents.Mu.Unlock()
		tab.Sink.Emit(event.Event{Kind: event.Notice, Text: "after resume"})
		select {
		case wire := <-events:
			if wire.TabID != tab.ID || wire.SessionGeneration != want {
				t.Errorf("resume %d: sink emitted tab=%q generation=%d, want %q/%d", i, wire.TabID, wire.SessionGeneration, tab.ID, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing event after resume")
		}
	}
	if err := tab.Ctrl.SetInboxPaused(true); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]string{
		"session": pathA, "bindVersion": original, "idempotencyKey": "old-A", "input": "stale",
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := tl2515SubmitBody(t, a, tab.ID, body)
	if n := len(tab.Ctrl.InboxSnapshot().Items); resp.Status != http.StatusConflict || resp.Code != "inbox_target_changed" || n != 0 {
		t.Fatalf("old A after A-B-A: status=%d code=%q items=%d", resp.Status, resp.Code, n)
	}
	if tab.Ctrl.ToolApprovalMode() != control.ToolApprovalYolo {
		t.Fatalf("resumed A approval = %q, want yolo", tab.Ctrl.ToolApprovalMode())
	}
	body, err = json.Marshal(map[string]string{
		"session": pathA, "bindVersion": tabsRowWireTL2514(t, a, tab.ID), "idempotencyKey": "new-A",
		"input": "draft from B", "expectedApprovalMode": draftMode,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp = tl2515SubmitBody(t, a, tab.ID, body)
	if n := len(tab.Ctrl.InboxSnapshot().Items); resp.Status != http.StatusConflict || resp.Code != "inbox_settings_changed" || n != 0 {
		t.Fatalf("ask draft on rebound yolo target: status=%d code=%q items=%d", resp.Status, resp.Code, n)
	}
	a.SetToolApprovalModeForTab(tab.ID, control.ToolApprovalAsk)
	query := settingsQueryTL2644(pathA, tab.ID, original)
	handled, status, _, payload := gateCallTL2531(a, pathA, "tool-approval-mode", query, `{"mode":"yolo"}`)
	if !handled || status != http.StatusConflict || tab.Ctrl.ToolApprovalMode() != control.ToolApprovalAsk {
		t.Fatalf("old A approval after A-B-A: %v %d %s mode=%s", handled, status, payload, tab.Ctrl.ToolApprovalMode())
	}
}
