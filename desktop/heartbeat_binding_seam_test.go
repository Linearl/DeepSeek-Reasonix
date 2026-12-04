package main

import (
	"testing"

	"reasonix/desktop/internal/desktop/heartbeat"
)

// First-run injection: a task created with a binding resolves to that
// conversation (resume mode), and the pre-existing conversation keeps its own
// origin stamp (it is the user's session, not a scheduler-created one).
func TestHeartbeatCreatedWithBindingFirstRunInjectsBoundTopic(t *testing.T) {
	app := NewApp()
	engine := heartbeat.NewEngine(newHeartbeatHost(app))
	engine.TopicExists = func(string) bool { return true }

	external, err := app.CreateTopic("global", "", "User working session")
	if err != nil {
		t.Fatal(err)
	}
	created := HeartbeatTask{ID: "bound", Title: "Bound", Prompt: "p", Interval: "30m", Enabled: true, ReuseSession: true, TopicID: external.ID}
	updated, topicID, _, ok := engine.ResolveHeartbeatTopic(created, "global", "", "Heartbeat: Bound")
	if !ok || topicID != external.ID || updated.TopicID != external.ID {
		t.Fatalf("first run must inject the bound topic %q, got ok=%v topic=%q", external.ID, ok, topicID)
	}
	// The legacy (no-mode-flags) path honours the binding the same way:
	// "explicit binding beats first-run binding".
	legacy := created
	legacy.ReuseSession = false
	legacy.TopicID = external.ID
	if _, topicID, _, ok := engine.ResolveHeartbeatTopic(legacy, "global", "", "Heartbeat: Bound"); !ok || topicID != external.ID {
		t.Fatalf("legacy first run must inject the bound topic %q, got %q", external.ID, topicID)
	}
}

// ── tl1851: the panel's re-bind (更换绑定会话) ──────────────────────────────

// Panel re-bind on an EXISTING row: a binding that resolves is accepted and
// persisted (the MergeDiskRunHistory change stops forcing the disk
// TopicID back; the revision gate guarantees the snapshot is fresh, so a
// differing TopicID is the user's deliberate re-bind).
