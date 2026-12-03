package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
)

// tl1952 helpers -------------------------------------------------------------

// writeCrashLeftoverRunning creates the on-disk shape an app crash leaves
// behind: a running meta plus a transcript with at least one history message,
// both written "now" (i.e. by the dead previous process).
func writeCrashLeftoverRunning(t *testing.T, store *SubagentStore, spec SubagentSpec) *SubagentRun {
	t.Helper()
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "half-finished investigation"})
	run.Session.Add(provider.Message{Role: provider.RoleAssistant, Content: "partial findings before the crash"})
	if err := run.Session.Save(store.sessionPath(run.Ref)); err != nil {
		t.Fatalf("persist crash-leftover transcript: %v", err)
	}
	// Keep meta.Status == running (no SaveOutcome): the terminal write is
	// exactly what the crash prevented. Release only the process-local lock.
	meta := run.Meta
	if err := store.saveMeta(meta); err != nil {
		t.Fatalf("persist running meta: %v", err)
	}
	run.Release()
	return run
}

func futureStart() time.Time { return time.Now().Add(time.Hour) }
func pastStart() time.Time   { return time.Now().Add(-time.Hour) }

// Acceptance 1 ---------------------------------------------------------------

// TestTL1952ColdResumeCompletedSubagentAfterRestart verifies Acceptance 1:
// after a simulated restart (fresh store instance whose process start postdates
// the child's last update), send_message wake of a COMPLETED subagent resumes
// it in the background with its full prior history.
func TestTL1952ColdResumeCompletedSubagentAfterRestart(t *testing.T) {
	root := t.TempDir()
	subagentsDir := filepath.Join(t.TempDir(), "subagents")

	prov := &wakeInspectProvider{
		name:      "tl1952-prov",
		responses: []string{"round 1 found CLUE-77", "round 2 still remembers CLUE-77"},
	}
	reg := tl1952WakeRegistry()
	store := NewSubagentStore(subagentsDir)
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	task := NewTaskTool(prov, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(store, root, "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(NewSubagentScheduler(4, 4))

	jm := jobs.NewManager(event.Discard)
	defer jm.Close()

	ctx := withCallContext(context.Background(), "call-tl1952-r1", event.Discard, nil, false)
	ctx = WithParentSession(ctx, "parent-tl1952")
	ctx = jobs.WithManager(ctx, jm)
	ctx = jobs.WithSession(ctx, "parent-tl1952")

	out1, err := task.Execute(ctx, []byte(`{"prompt":"inspect for CLUE-77"}`))
	if err != nil {
		t.Fatalf("round 1: %v", err)
	}
	ref := subagentRefFromOutput(t, out1)

	// Simulate the restart: a brand-new store instance (empty locks/registry)
	// whose process started after the child's last on-disk update.
	restarted := NewSubagentStore(subagentsDir).WithProcessStart(futureStart())
	task2 := NewTaskTool(prov, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(restarted, root, "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(NewSubagentScheduler(4, 4))
	sender := NewSendMessageTool(hub).WithTaskTool(task2)

	sendArgs, _ := json.Marshal(map[string]string{
		"to":      ref,
		"summary": "cold follow-up",
		"message": "What did round 1 find?",
	})
	wakeCtx := withCallContext(context.Background(), "call-tl1952-send", event.Discard, nil, false)
	wakeCtx = WithParentSession(wakeCtx, "parent-tl1952")
	wakeCtx = jobs.WithManager(wakeCtx, jm)
	wakeCtx = jobs.WithSession(wakeCtx, "parent-tl1952")
	sendOut, err := sender.Execute(wakeCtx, sendArgs)
	if err != nil {
		t.Fatalf("cold send_message wake: %v", err)
	}
	if !strings.Contains(sendOut, "resumed_background") {
		t.Fatalf("cold wake output = %q, want resumed_background", sendOut)
	}
	jobID := extractJobID(sendOut)
	results := jm.WaitForSession(context.Background(), "parent-tl1952", []string{jobID}, 10)
	if len(results) != 1 || results[0].Status != jobs.Done {
		t.Fatalf("cold woken job = %+v, want Done", results)
	}
	if !strings.Contains(results[0].Output, "round 2 still remembers CLUE-77") {
		t.Fatalf("cold woken output = %q, want continued answer with prior history", results[0].Output)
	}

	meta, err := restarted.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta after cold wake: %v", err)
	}
	if meta.Status != SubagentCompleted || meta.Round != 2 {
		t.Fatalf("post-cold-wake meta = %+v, want completed round=2", meta)
	}
}

// TestTL1952ColdResumeCrashLeftoverRunning verifies the crash-leftover leg of
// Acceptance 1: metadata still saying running, but the sub-session's last
// update predates this process's start → judged failed-equivalent and the
// send_message wake resumes it instead of refusing forever.
func TestTL1952ColdResumeCrashLeftoverRunning(t *testing.T) {
	root := t.TempDir()
	subagentsDir := filepath.Join(t.TempDir(), "subagents")
	reg := tl1952WakeRegistry()

	oldStore := NewSubagentStore(subagentsDir)
	spec := testSubagentSpec(t, "review")
	spec.ParentSession = "parent-crash"
	spec.WorkspaceRoot = root // same workspace the restarted wake will recompute against
	run := writeCrashLeftoverRunning(t, oldStore, spec)
	ref := run.Ref

	meta, err := oldStore.LoadMeta(ref)
	if err != nil || meta.Status != SubagentRunning {
		t.Fatalf("leftover meta = %+v/%v, want running", meta, err)
	}

	// Fresh process: start predates nothing else — the leftover files were
	// written by the dead previous process, i.e. before this process started.
	restarted := NewSubagentStore(subagentsDir).WithProcessStart(futureStart())
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	task := NewTaskTool(&wakeInspectProvider{name: "tl1952-crash", responses: []string{"resumed after crash"}}, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(restarted, root, "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(NewSubagentScheduler(4, 4))

	receipt, err := task.DeliverOrWake(WithParentSession(jobs.WithManager(context.Background(), jm), "parent-crash"), SubagentWakeRequest{
		Ref:           ref,
		From:          subagentmailbox.FromParent,
		ParentSession: "parent-crash",
		Message:       "pick up where you crashed",
	})
	if err != nil {
		t.Fatalf("crash-leftover wake: %v", err)
	}
	if receipt.Disposition != subagentmailbox.DispositionResumedBackground {
		t.Fatalf("disposition = %q, want resumed_background", receipt.Disposition)
	}
	results := jm.WaitForSession(context.Background(), "parent-crash", []string{receipt.JobID}, 10)
	if len(results) != 1 || results[0].Status != jobs.Done {
		t.Fatalf("crash-leftover resumed job = %+v, want Done", results)
	}
}

// Acceptance 2 ---------------------------------------------------------------

// TestTL1952RunningRecentUpdateRejectedAfterRestart verifies Acceptance 2's
// reject direction: metadata still running with a sub-session last update AFTER
// this process's start is refused (a run of this process may still be winding
// down, or another process may own it) — at both the store and the wake layer.
func TestTL1952RunningRecentUpdateRejectedAfterRestart(t *testing.T) {
	subagentsDir := filepath.Join(t.TempDir(), "subagents")
	spec := testSubagentSpec(t, "review")
	spec.ParentSession = "parent-live"

	oldStore := NewSubagentStore(subagentsDir)
	run := writeCrashLeftoverRunning(t, oldStore, spec)
	ref := run.Ref

	// "Restarted" process whose start predates the leftover files: the files
	// look freshly written relative to this process, so recovery is refused.
	restarted := NewSubagentStore(subagentsDir).WithProcessStart(pastStart())

	if _, err := restarted.PrepareContinue(ref, spec); err == nil || !strings.Contains(err.Error(), "still in progress") {
		t.Fatalf("PrepareContinue on fresh running record err = %v, want still-in-progress rejection", err)
	}

	// Same verdict through the wake primitive (jobs/hub must be wired so the
	// path reaches the status validation inside PrepareContinue).
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	task := NewTaskTool(&wakeInspectProvider{name: "tl1952-reject"}, nil, tl1952WakeRegistry(), 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(restarted, t.TempDir(), "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(NewSubagentScheduler(4, 4))
	_, err := task.DeliverOrWake(WithParentSession(jobs.WithManager(context.Background(), jm), "parent-live"), SubagentWakeRequest{
		Ref:           ref,
		From:          subagentmailbox.FromParent,
		ParentSession: "parent-live",
		Message:       "try to wake a freshly-touched running record",
	})
	if err == nil || !strings.Contains(err.Error(), "still in progress") {
		t.Fatalf("DeliverOrWake on fresh running record err = %v, want still-in-progress rejection", err)
	}

	// Dual check (破坏即红对偶): the SAME record flips to recoverable when the
	// freshness premise is satisfied (last update before process start).
	permissive := NewSubagentStore(subagentsDir).WithProcessStart(futureStart())
	resumed, err := permissive.PrepareContinue(ref, spec)
	if err != nil {
		t.Fatalf("PrepareContinue with stale leftover = %v, want accepted", err)
	}
	resumed.Release()
}

// TestTL1952TranscriptMtimeCountsAsLastUpdate verifies the mtime leg of the
// freshness rule: a crash between the last meta save and the terminal write can
// leave the transcript NEWER than meta.UpdatedAt; the newest of the three
// timestamps must win, so a fresh transcript keeps recovery frozen even when
// every in-meta timestamp predates the process start.
func TestTL1952TranscriptMtimeCountsAsLastUpdate(t *testing.T) {
	subagentsDir := filepath.Join(t.TempDir(), "subagents")
	spec := testSubagentSpec(t, "review")
	spec.ParentSession = "parent-mtime"

	store := NewSubagentStore(subagentsDir)
	run := writeCrashLeftoverRunning(t, store, spec)

	// Deterministic anchors: meta timestamps land 3h before the (simulated)
	// process start (1h ago); the transcript's fresh mtime is the only
	// "recent" signal left.
	old := pastStart().Add(-2 * time.Hour)
	meta, err := store.LoadMeta(run.Ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	meta.UpdatedAt = old
	if err := store.saveMeta(meta); err != nil {
		t.Fatalf("backdate UpdatedAt: %v", err)
	}
	metaPath := filepath.Join(subagentsDir, run.Ref+".meta.json")
	if err := os.Chtimes(metaPath, old, old); err != nil {
		t.Fatalf("backdate meta mtime: %v", err)
	}

	mid := NewSubagentStore(subagentsDir).WithProcessStart(pastStart())
	if _, err := mid.PrepareContinue(run.Ref, spec); err == nil || !strings.Contains(err.Error(), "still in progress") {
		t.Fatalf("PrepareContinue with transcript newer than process start err = %v, want rejection", err)
	}

	// Backdate the transcript mtime below the process start → every timestamp
	// now predates the process start → recoverable.
	if err := os.Chtimes(store.sessionPath(run.Ref), old, old); err != nil {
		t.Fatalf("backdate transcript mtime: %v", err)
	}
	resumed, err := mid.PrepareContinue(run.Ref, spec)
	if err != nil {
		t.Fatalf("PrepareContinue after backdating all mtimes = %v, want accepted", err)
	}
	resumed.Release()
}

// Acceptance 3 ---------------------------------------------------------------

// TestTL1952WakeRejectsCrossParentSession verifies Acceptance 3: send_message
// wake with a parent session different from the record's owner is rejected
// outright — never silently forked into the requester's lineage — and leaves no
// copied transcript behind.
func TestTL1952WakeRejectsCrossParentSession(t *testing.T) {
	sessionDir := t.TempDir()
	subagentsDir := filepath.Join(sessionDir, "subagents")
	spec := testSubagentSpec(t, "review")
	spec.ParentSession = "parent-owner"

	store := NewSubagentStore(subagentsDir)
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "owner session work"})
	if err := store.SaveCompleted(run); err != nil {
		t.Fatalf("SaveCompleted: %v", err)
	}
	run.Release()

	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	task := NewTaskTool(&wakeInspectProvider{name: "tl1952-cross"}, nil, tl1952WakeRegistry(), 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(NewSubagentStore(subagentsDir).WithProcessStart(futureStart()), t.TempDir(), "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(NewSubagentScheduler(4, 4))

	_, err = task.DeliverOrWake(jobs.WithManager(context.Background(), jm), SubagentWakeRequest{
		Ref:           run.Ref,
		From:          subagentmailbox.FromParent,
		ParentSession: "parent-attacker",
		Message:       "try to reuse another session's subagent",
	})
	if err == nil {
		t.Fatal("cross-parent wake accepted, want rejection")
	}
	if !strings.Contains(err.Error(), "same parent session") {
		t.Fatalf("cross-parent wake err = %v, want explicit same-parent rejection", err)
	}

	// No fork side effect: the attacker session must not gain a copied artifact.
	artifacts, err := ListSubagentsByParent(sessionDir, "parent-attacker")
	if err != nil {
		t.Fatalf("ListSubagentsByParent: %v", err)
	}
	if len(artifacts) != 0 {
		t.Fatalf("cross-parent wake forked %d artifacts into the requester session, want 0", len(artifacts))
	}
}

// Regression guard -----------------------------------------------------------

// TestTL1952WakeSteerUnaffectedBySameParentCheck pins that the live-steer path
// (running sub-agent of the SAME parent) still steers — the tl1952 same-parent
// gate sits behind the terminal branch and must not disturb task-616 steering.
func TestTL1952WakeSteerUnaffectedBySameParentCheck(t *testing.T) {
	subagentsDir := filepath.Join(t.TempDir(), "subagents")
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	store := NewSubagentStore(subagentsDir)
	task := (&TaskTool{}).WithTranscripts(store, t.TempDir(), "m", "h").WithSubagentMailbox(hub)

	ref := "sa_20261203_000000_000000000_000000009998"
	got := ""
	un := subagentmailbox.GlobalRegistry.Publish(ref, func(itemID string, load func() (string, error)) bool {
		text, err := load()
		if err != nil {
			t.Fatalf("load steered message: %v", err)
		}
		got = text
		return true
	})
	defer un()

	receipt, err := task.DeliverOrWake(context.Background(), SubagentWakeRequest{
		Ref:           ref,
		From:          subagentmailbox.FromParent,
		ParentSession: "parent-steer",
		Message:       "steer within the same parent",
	})
	if err != nil {
		t.Fatalf("same-parent steer: %v", err)
	}
	if receipt.Disposition != subagentmailbox.DispositionSteered || got != "steer within the same parent" {
		t.Fatalf("receipt=%+v got=%q, want steered", receipt, got)
	}
}

// tl1952WakeRegistry mirrors the wake-test registry used by the tl1950 suite:
// one read-only tool so buildTaskSpec has a non-empty tool table.
func tl1952WakeRegistry() *tool.Registry {
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	return reg
}
