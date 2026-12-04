package heartbeat

// tl 1059: the create-time explicit topicId binding. Covers the agent upsert
// adapter (create accepts a binding that resolves, rejects an unknown topic and
// the newConversationEachRun contradiction; update rejects the field outright —
// the agent surface has no re-bind), the panel save gate (ReplaceConfig
// validates bindings on NEW rows and, since tl1851, CHANGED bindings on
// existing rows — the panel's re-bind), and the first-run injection (a task
// created with a binding resolves to that conversation instead of spawning a
// fresh one).

import (
	"strings"
	"testing"

	"reasonix/internal/tool/builtin"
)

func newBindingTestAdapter(t *testing.T) (managerAdapter, *HeartbeatEngine) {
	t.Helper()
	isolateDesktopUserDirs(t)
	engine := NewEngine(nil)
	return managerAdapter{engine: engine}, engine
}

func mustCreateWithBinding(t *testing.T, a managerAdapter, binding string, newEachRun bool) (builtin.HeartbeatUpsertResult, error) {
	t.Helper()
	view, err := a.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	patch := builtin.HeartbeatTaskPatch{
		Provided: map[string]bool{"title": true, "prompt": true, "interval": true},
		Title:    "bound task", Prompt: "p", Interval: "30m",
	}
	if binding != "" {
		patch.Provided["topicId"] = true
		patch.TopicID = binding
	}
	if newEachRun {
		patch.Provided["newConversationEachRun"] = true
		fresh := true
		patch.NewConversationEachRun = &fresh
	}
	return a.UpsertTask(builtin.HeartbeatUpsertRequest{Patch: patch, ExpectedRevision: view.Revision})
}

// Create with an explicit binding that resolves: the binding lands on disk.
func TestHeartbeatUpsertCreateWithTopicBindingPersists(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(topicID string) bool { return topicID == "topic_live" }
	res, err := mustCreateWithBinding(t, a, "topic_live", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created {
		t.Fatalf("create receipt wrong: %+v", res)
	}
	fresh := mustList(t, a)
	if len(fresh.Tasks) != 1 || fresh.Tasks[0].TopicID != "topic_live" {
		t.Fatalf("explicit binding not persisted: %+v", fresh.Tasks)
	}
}

// Create without a binding keeps today's behaviour: TopicID stays empty and
// the first run self-binds (covered end-to-end by the reuse-session tests).
func TestHeartbeatUpsertCreateWithoutTopicBindingUnchanged(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(string) bool { return false }
	if _, err := mustCreateWithBinding(t, a, "", false); err != nil {
		t.Fatal(err)
	}
	fresh := mustList(t, a)
	if len(fresh.Tasks) != 1 || fresh.Tasks[0].TopicID != "" {
		t.Fatalf("no-binding create must leave topicId empty, got %+v", fresh.Tasks)
	}
}

// A binding that names no known conversation is refused at creation.
func TestHeartbeatUpsertCreateRejectsUnknownTopic(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(string) bool { return false }
	_, err := mustCreateWithBinding(t, a, "topic_ghost", false)
	if err == nil || !strings.Contains(err.Error(), "topicId") || !strings.Contains(err.Error(), "topic_ghost") {
		t.Fatalf("unknown topic binding must be refused with the id named, got %v", err)
	}
	// Nothing was written.
	if fresh := mustList(t, a); len(fresh.Tasks) != 0 {
		t.Fatalf("refused create must not persist a task: %+v", fresh.Tasks)
	}
}

// A fixed binding contradicts per-run-fresh conversations: refused.
func TestHeartbeatUpsertCreateRejectsBindingPlusFreshPerRun(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(string) bool { return true }
	_, err := mustCreateWithBinding(t, a, "topic_live", true)
	if err == nil || !strings.Contains(err.Error(), "newConversationEachRun") {
		t.Fatalf("binding + newConversationEachRun must be refused, got %v", err)
	}
	if fresh := mustList(t, a); len(fresh.Tasks) != 0 {
		t.Fatalf("refused create must not persist a task: %+v", fresh.Tasks)
	}
}

// Update path: topicId stays engine-owned. Even a no-op rewrite of the current
// value is refused, so the model gets one unambiguous rule.
func TestHeartbeatUpsertUpdateRejectsTopicBinding(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(string) bool { return true }
	created, err := mustCreateWithBinding(t, a, "topic_live", false)
	if err != nil {
		t.Fatal(err)
	}
	view, err := a.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.UpsertTask(builtin.HeartbeatUpsertRequest{
		Patch: builtin.HeartbeatTaskPatch{
			Provided: map[string]bool{"id": true, "title": true, "topicId": true},
			ID:       created.TaskID, Title: "renamed", TopicID: "topic_other",
		},
		ExpectedRevision: view.Revision,
	})
	if err == nil || !strings.Contains(err.Error(), "topicId") || !strings.Contains(err.Error(), "cannot be changed") {
		t.Fatalf("agent update must refuse topicId outright, got %v", err)
	}
	fresh := mustList(t, a)
	if len(fresh.Tasks) != 1 || fresh.Tasks[0].Title != "bound task" || fresh.Tasks[0].TopicID != "topic_live" {
		t.Fatalf("refused update must not change the task: %+v", fresh.Tasks)
	}
}

// Panel save (ReplaceConfig): a NEW row with a binding that resolves is
// accepted and persisted (the panel picker's write path).
func TestHeartbeatReplaceConfigAcceptsNewTaskBinding(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(topicID string) bool { return topicID == "topic_live" }
	view := mustList(t, a)
	tasks := []HeartbeatTask{{ID: "panelnew", Title: "panel", Prompt: "p", Interval: "30m", Enabled: true, TopicID: "topic_live"}}
	updated, err := engine.ReplaceConfig(HeartbeatConfigUpdate{Revision: view.Revision, ETag: view.ETag, Tasks: tasks})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Tasks) != 1 || updated.Tasks[0].TopicID != "topic_live" {
		t.Fatalf("panel binding not persisted: %+v", updated.Tasks)
	}
}

// Panel save: an unknown binding on a NEW row is refused before any write.
func TestHeartbeatReplaceConfigRejectsUnknownBinding(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(string) bool { return false }
	view := mustList(t, a)
	tasks := []HeartbeatTask{{ID: "panelnew", Title: "panel", Prompt: "p", Interval: "30m", Enabled: true, TopicID: "topic_ghost"}}
	if _, err := engine.ReplaceConfig(HeartbeatConfigUpdate{Revision: view.Revision, ETag: view.ETag, Tasks: tasks}); err == nil {
		t.Fatal("unknown binding on a new row must be refused")
	}
	if fresh := mustList(t, a); len(fresh.Tasks) != 0 {
		t.Fatalf("refused panel save must not persist: %+v", fresh.Tasks)
	}
}

func TestHeartbeatReplaceConfigRebindsExistingTask(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(topicID string) bool { return topicID == "topic_live" || topicID == "topic_other" }
	created, err := mustCreateWithBinding(t, a, "topic_live", false)
	if err != nil {
		t.Fatal(err)
	}
	view := mustList(t, a)
	if view.Tasks[0].TopicID != "topic_live" {
		t.Fatalf("seed binding missing: %+v", view.Tasks[0])
	}
	rebound := []HeartbeatTask{{
		ID: created.TaskID, Title: "bound task", Prompt: "p", Interval: "30m",
		Enabled: true, TopicID: "topic_other", LastRunAt: view.Tasks[0].LastRunAt,
	}}
	updated, err := engine.ReplaceConfig(HeartbeatConfigUpdate{Revision: view.Revision, ETag: view.ETag, Tasks: rebound})
	if err != nil {
		t.Fatalf("panel re-bind refused: %v", err)
	}
	if updated.Tasks[0].TopicID != "topic_other" {
		t.Fatalf("re-bind not persisted: topic=%q, want topic_other", updated.Tasks[0].TopicID)
	}
	if fresh := mustList(t, a); fresh.Tasks[0].TopicID != "topic_other" {
		t.Fatalf("re-bind not on disk: %+v", fresh.Tasks[0])
	}
}

// Panel re-bind to an id that resolves nowhere is refused before any write —
// same gate a create faces.
func TestHeartbeatReplaceConfigRejectsUnknownRebind(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(topicID string) bool { return topicID == "topic_live" }
	created, err := mustCreateWithBinding(t, a, "topic_live", false)
	if err != nil {
		t.Fatal(err)
	}
	view := mustList(t, a)
	rebound := []HeartbeatTask{{
		ID: created.TaskID, Title: "bound task", Prompt: "p", Interval: "30m",
		Enabled: true, TopicID: "topic_ghost",
	}}
	if _, err := engine.ReplaceConfig(HeartbeatConfigUpdate{Revision: view.Revision, ETag: view.ETag, Tasks: rebound}); err == nil {
		t.Fatal("re-bind to an unknown conversation must be refused")
	}
	if fresh := mustList(t, a); fresh.Tasks[0].TopicID != "topic_live" {
		t.Fatalf("refused re-bind must not persist: %+v", fresh.Tasks[0])
	}
}

// A re-bind combined with per-run-fresh mode is refused, matching the create
// gate (the frontend clears the binding on the mode switch; a crafted payload
// must not sneak both through).
func TestHeartbeatReplaceConfigRejectsRebindPlusFreshPerRun(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(string) bool { return true }
	created, err := mustCreateWithBinding(t, a, "topic_live", false)
	if err != nil {
		t.Fatal(err)
	}
	view := mustList(t, a)
	rebound := []HeartbeatTask{{
		ID: created.TaskID, Title: "bound task", Prompt: "p", Interval: "30m",
		Enabled: true, TopicID: "topic_other", NewConversationEachRun: true,
	}}
	if _, err := engine.ReplaceConfig(HeartbeatConfigUpdate{Revision: view.Revision, ETag: view.ETag, Tasks: rebound}); err == nil {
		t.Fatal("re-bind + newConversationEachRun must be refused")
	}
	if fresh := mustList(t, a); fresh.Tasks[0].TopicID != "topic_live" || fresh.Tasks[0].NewConversationEachRun {
		t.Fatalf("refused re-bind must not persist: %+v", fresh.Tasks[0])
	}
}

// Un-binding (clear) on an existing row is a legitimate re-bind to "none": the
// first run after the clear creates and binds one, unchanged semantics.
func TestHeartbeatReplaceConfigAcceptsUnbind(t *testing.T) {
	a, engine := newBindingTestAdapter(t)
	engine.TopicExists = func(string) bool { return true }
	created, err := mustCreateWithBinding(t, a, "topic_live", false)
	if err != nil {
		t.Fatal(err)
	}
	view := mustList(t, a)
	unbound := []HeartbeatTask{{
		ID: created.TaskID, Title: "bound task", Prompt: "p", Interval: "30m", Enabled: true,
	}}
	updated, err := engine.ReplaceConfig(HeartbeatConfigUpdate{Revision: view.Revision, ETag: view.ETag, Tasks: unbound})
	if err != nil {
		t.Fatalf("unbind refused: %v", err)
	}
	if updated.Tasks[0].TopicID != "" {
		t.Fatalf("unbind not persisted: topic=%q", updated.Tasks[0].TopicID)
	}
}

// The run write-back must not roll back a mid-run panel re-bind: the run
// captured the OLD binding at start; on a non-fresh task with a live disk
// binding the disk value wins. Fresh-conversation tasks keep today's
// always-advance behaviour, and a tombstoned dead binding lets the run's
// recreation through (tl1363b self-heal).
