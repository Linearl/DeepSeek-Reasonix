package agent

import (
	"context"
	"errors"
	"testing"

	"reasonix/internal/provider"
)

// TestTL1950ExecutionIDIsolatesStaleTerminalWrite verifies Acceptance Criterion 4
// (store side): a delayed terminal callback or MarkRunning from round 1 cannot
// overwrite round 2's running state or transcript on disk.
func TestTL1950ExecutionIDIsolatesStaleTerminalWrite(t *testing.T) {
	store := NewSubagentStore(t.TempDir())
	spec := testSubagentSpec(t, "explore")

	run1, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	if run1.ExecutionID == "" || run1.Meta.ExecutionID != run1.ExecutionID {
		t.Fatalf("round 1 missing executionID: run=%q meta=%q", run1.ExecutionID, run1.Meta.ExecutionID)
	}
	run1.Session.Add(provider.Message{Role: provider.RoleUser, Content: "round 1 prompt"})
	run1.Session.Add(provider.Message{Role: provider.RoleAssistant, Content: "round 1 answer"})
	if err := store.SaveCompleted(run1); err != nil {
		t.Fatalf("SaveCompleted round 1: %v", err)
	}
	run1.Release()

	// Round 2 wakes the same ref and receives a distinct ExecutionID.
	run2, err := store.PrepareContinue(run1.Ref, spec)
	if err != nil {
		t.Fatalf("PrepareContinue round 2: %v", err)
	}
	defer run2.Release()
	if run2.ExecutionID == "" || run2.ExecutionID == run1.ExecutionID {
		t.Fatalf("round 2 executionID = %q, want distinct from round 1 %q", run2.ExecutionID, run1.ExecutionID)
	}

	// Simulate a delayed terminal write from round 1 (resetting local flag as a
	// late goroutine that hadn't finished SaveOutcome before round 2 began).
	staleRun1 := &SubagentRun{
		Ref:         run1.Ref,
		ExecutionID: run1.ExecutionID,
		Session:     NewSession("stale"),
		Meta:        run1.Meta,
		store:       store,
	}
	staleRun1.Meta.Outcome = ""
	staleRun1.Meta.Status = SubagentRunning

	err = store.SaveOutcome(staleRun1, SubagentOutcome{
		Ref:       run1.Ref,
		Status:    SubagentOutcomeFailed,
		ErrorCode: "stale_timeout",
	})
	if !errors.Is(err, ErrStaleSubagentExecution) {
		t.Fatalf("stale SaveOutcome err = %v, want ErrStaleSubagentExecution", err)
	}

	if err := store.MarkRunning(staleRun1); !errors.Is(err, ErrStaleSubagentExecution) {
		t.Fatalf("stale MarkRunning err = %v, want ErrStaleSubagentExecution", err)
	}

	// Round 2's on-disk running status, executionID, and transcript must remain intact.
	meta, err := store.LoadMeta(run1.Ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if meta.Status != SubagentRunning || meta.ExecutionID != run2.ExecutionID {
		t.Fatalf("meta after stale write = status:%q exec:%q, want running/%q", meta.Status, meta.ExecutionID, run2.ExecutionID)
	}
	loaded, err := LoadSession(store.sessionPath(run1.Ref))
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if msgs := loaded.Snapshot(); len(msgs) != 3 || msgs[2].Content != "round 1 answer" {
		t.Fatalf("transcript was polluted by stale SaveOutcome: %+v", msgs)
	}
}

// TestTL1950ExecutionIDIsolatesStaleCancel verifies Acceptance Criterion 4
// (cancel side): a stale cancel or unregister carrying round 1's executionId
// must not kill or disarm round 2.
func TestTL1950ExecutionIDIsolatesStaleCancel(t *testing.T) {
	task := &TaskTool{}
	ref := "sa_20261203_000000_000000000_abcdef012345"

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	task.registerForegroundRun(ref, "exec_round_1", cancel1)

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	task.registerForegroundRun(ref, "exec_round_2", cancel2)

	// Stale cancel for round 1 must NOT cancel round 2.
	if task.CancelSubagentRunExecution(ref, "exec_round_1") {
		t.Fatal("stale CancelSubagentRunExecution(exec_round_1) = true, want false")
	}
	if ctx2.Err() != nil {
		t.Fatal("round 2 context was cancelled by round 1's stale cancel request")
	}

	// Stale unregister for round 1 must NOT disarm round 2.
	task.unregisterForegroundRun(ref, "exec_round_1")
	if ctx2.Err() != nil {
		t.Fatal("round 2 context was cancelled by round 1's stale unregister")
	}
	_ = ctx1

	// Matching cancel for round 2 DOES cancel round 2.
	if !task.CancelSubagentRunExecution(ref, "exec_round_2") {
		t.Fatal("matching CancelSubagentRunExecution(exec_round_2) = false, want true")
	}
	if ctx2.Err() == nil {
		t.Fatal("round 2 context was not cancelled by its own executionId")
	}
}
