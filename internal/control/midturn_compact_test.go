package control

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/tool"
)

func TestParseCompactCommand(t *testing.T) {
	cases := []struct {
		text  string
		focus string
		ok    bool
	}{
		{text: "/compact", ok: true},
		{text: "  /compact  ", ok: true},
		{text: "/compact keep the auth section", focus: "keep the auth section", ok: true},
		{text: "/compactly", ok: false},
		{text: "please /compact", ok: false},
		{text: "/COMPACT", ok: false},
		{text: "", ok: false},
	}
	for _, tc := range cases {
		focus, ok := parseCompactCommand(tc.text)
		if ok != tc.ok || focus != tc.focus {
			t.Fatalf("parseCompactCommand(%q) = (%q, %v), want (%q, %v)", tc.text, focus, ok, tc.focus, tc.ok)
		}
	}
}

// TestMidTurnCompactSteerParksInsteadOfInjecting pins the steer admission
// branch: a /compact submitted while a turn is running is accepted (the same
// steer_accepted receipt the frontend already understands) but is parked as a
// control-owned compaction request instead of being handed to the agent as
// mid-turn guidance.
func TestMidTurnCompactSteerParksInsteadOfInjecting(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(sessionPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prov := &scriptedTurns{turns: [][]provider.Chunk{textTurn("ok")}}
	exec := agent.New(prov, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
	c := New(Options{Executor: exec, SessionPath: sessionPath, SessionDir: dir, Sink: event.Discard})
	c.mu.Lock()
	c.running = true
	c.mu.Unlock()

	rec, err := c.EnqueueInbox(InboxRequest{Intent: sessioninbox.IntentSteer, Submit: "/compact keep the auth section"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.TrySteerInboxItem(rec.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Disposition != sessioninbox.DispositionSteerAccepted {
		t.Fatalf("disposition = %s, want steer_accepted", got.Disposition)
	}
	c.mu.Lock()
	pending, focus := c.midTurnCompact, c.midTurnCompactFocus
	c.mu.Unlock()
	if !pending || focus != "keep the auth section" {
		t.Fatalf("midTurnCompact pending=%v focus=%q", pending, focus)
	}
	meta, _, err := c.ReadInboxItem(rec.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if meta.State != sessioninbox.StateSteerConsumed {
		t.Fatalf("item state = %s, want steer_consumed", meta.State)
	}
	focus, ok := c.takeMidTurnCompact()
	if !ok || focus != "keep the auth section" {
		t.Fatalf("takeMidTurnCompact = (%q, %v)", focus, ok)
	}
	if _, ok := c.takeMidTurnCompact(); ok {
		t.Fatal("second takeMidTurnCompact must be empty (take-and-clear)")
	}
}

// TestToolGapLeavesPendingCompactWhenGateClosed pins that the gap hook does
// not consume a parked request while the run gate is closed (no agent run
// active here) — the request must survive for the next real gap.
func TestToolGapLeavesPendingCompactWhenGateClosed(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(sessionPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prov := &scriptedTurns{turns: [][]provider.Chunk{textTurn("ok")}}
	exec := agent.New(prov, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
	c := New(Options{Executor: exec, SessionPath: sessionPath, SessionDir: dir, Sink: event.Discard})
	c.mu.Lock()
	c.midTurnCompact = true
	c.midTurnCompactFocus = "keep me"
	c.mu.Unlock()

	c.dispatchQueuedAtToolGap()

	c.mu.Lock()
	pending, focus := c.midTurnCompact, c.midTurnCompactFocus
	c.mu.Unlock()
	if !pending || focus != "keep me" {
		t.Fatalf("pending=%v focus=%q, want the parked request untouched", pending, focus)
	}
}

// TestRunMidTurnCompactFoldsAndPersists pins the execution tail: the manual
// pass runs through the same core the idle slash surface uses (a real fold on
// a history big enough to arm it) and closes with the tl1723 SnapshotRewrite
// persistence — transcript + projection sidecar land on disk.
func TestRunMidTurnCompactFoldsAndPersists(t *testing.T) {
	dir := t.TempDir()
	sessionPath := agent.NewSessionPath(dir, "tl-midturn")
	prov := &scriptedTurns{turns: [][]provider.Chunk{textTurn("mid-turn digest")}}
	exec := agent.New(prov, tool.NewRegistry(), bulkHistorySession("sys"), agent.Options{
		SessionPath: sessionPath, ContextWindow: 10_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	c := New(Options{Executor: exec, SessionPath: sessionPath, SessionDir: dir, Label: "tl-midturn"})
	c.runMidTurnCompact("keep the auth section")
	if _, err := os.Stat(sessionPath); err != nil {
		t.Fatalf("post-compact transcript missing: %v", err)
	}
	if _, err := os.Stat(agent.ContextStatePath(sessionPath)); err != nil {
		t.Fatalf("post-compact projection sidecar missing: %v", err)
	}
}
