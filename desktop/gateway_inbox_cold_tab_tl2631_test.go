package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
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
