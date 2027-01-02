package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReviewerRejectBudgetIsEpisodeCumulative(t *testing.T) {
	g := NewGate(Options{Reviewer: staticReviewer{ReviewVerdict{
		Outcome: ReviewConfirm, ChangeKind: ChangeUncertain, Rationale: "not proven",
	}}})
	argsA := json.RawMessage(`{"path":"a.go"}`)
	g.ObserveResult(context.Background(), Observation{
		TaskScopeID: "turn:1", Tool: "write_file", Subject: "a.go", Mutates: true,
		Args: argsA, ErrSummary: "fail",
	})
	proposalA := Proposal{TaskScopeID: "turn:1", Tool: "write_file", Subject: "a.go", Mutates: true, Args: argsA}
	for i := range 3 {
		dec, err := g.BeforeMutation(context.Background(), proposalA)
		if err != nil || dec.Allow || !dec.Blocked {
			t.Fatalf("proposal A attempt %d = %+v, %v", i+1, dec, err)
		}
	}
	// Different candidates share the Episode reviewer budget — no fresh allowance.
	proposalB := Proposal{TaskScopeID: "turn:1", Tool: "write_file", Subject: "b.go", Mutates: true, Args: json.RawMessage(`{"path":"b.go"}`)}
	dec, err := g.BeforeMutation(context.Background(), proposalB)
	if err != nil || dec.Allow || !dec.Blocked || !dec.StopTurn {
		t.Fatalf("proposal B = %+v, %v; want Episode stop after cumulative rejects", dec, err)
	}
	// A new user turn (Episode) restores the budget.
	g.BeginEpisode()
	dec, err = g.BeforeMutation(context.Background(), proposalA)
	if err != nil || !dec.Allow || dec.Blocked {
		// After BeginEpisode and no active failure, mutation without failure allows.
		// With no lastFailure after clear, HasActiveFailure is false → Allow.
		if err != nil || !dec.Allow {
			t.Fatalf("proposal A in a new episode = %+v, %v; want fresh Episode", dec, err)
		}
	}
}

func TestReviewerRejectBudgetResetsAcrossPlanTurns(t *testing.T) {
	g := NewGate(Options{Reviewer: staticReviewer{ReviewVerdict{
		Outcome: ReviewConfirm, ChangeKind: ChangeUncertain, Rationale: "plan relationship not proven",
	}}})
	proposal := Proposal{
		TaskScopeID: "turn:1", Tool: "todo_write", ReadOnly: true, PlanTransition: true,
		PlanBefore: "1. Existing [in_progress]", PlanAfter: "1. Replacement [in_progress]",
	}
	for attempt := 1; attempt <= 2; attempt++ {
		dec, err := g.BeforeMutation(context.Background(), proposal)
		if err != nil || dec.Allow || !dec.Blocked || !strings.Contains(dec.Message, fmt.Sprintf("attempt %d/3", attempt)) {
			t.Fatalf("turn 1 attempt %d = %+v, %v", attempt, dec, err)
		}
	}
	// Plan start-execution rotates Episode before the approved run.
	g.BeginEpisode()
	proposal.TaskScopeID = "turn:2"
	dec, err := g.BeforeMutation(context.Background(), proposal)
	if err != nil || dec.Allow || !dec.Blocked || !strings.Contains(dec.Message, "attempt 1/3") {
		t.Fatalf("turn 2 decision = %+v, %v; want a fresh reviewer budget", dec, err)
	}
}

func TestSuccessfulCallsDoNotAccumulateEmptyTaskSlots(t *testing.T) {
	g := NewGate(Options{})
	for _, taskID := range []string{"root", "subagent:a", "subagent:b"} {
		g.ObserveResult(context.Background(), Observation{
			TaskID: taskID, Tool: "read_file", ReadOnly: true, Success: true,
		})
		dec, err := g.BeforeMutation(context.Background(), Proposal{
			TaskID: taskID, Tool: "write_file", Mutates: true,
			Args: json.RawMessage(`{"path":"a.go"}`),
		})
		if err != nil || !dec.Allow {
			t.Fatalf("task %q mutation = %+v, %v", taskID, dec, err)
		}
	}
	if got := g.Snapshot().Tasks; len(got) != 0 {
		t.Fatalf("normal calls accumulated empty recovery states: %+v", got)
	}
}

func TestRestoreDropsStalePendingAuthorization(t *testing.T) {
	g := NewGate(Options{})
	g.Restore(Snapshot{Tasks: map[string]*TaskState{
		"root": {
			Phase:   PhaseAwaitingDecision,
			Failure: &FailureEvent{Tool: "bash", ErrSummary: "tests failed"},
			Pending: &PendingProposal{Tool: "write_file", Fingerprint: "fingerprint"},
		},
	}})
	st := g.Snapshot().Tasks["root"]
	if st == nil || st.Failure == nil || st.Phase != PhaseDiagnosing {
		t.Fatalf("restored failure = %+v", st)
	}
	if st.Pending != nil || st.ApprovalID != "" {
		t.Fatalf("stale authorization survived restore: %+v", st)
	}
}

func TestRestoreNeverRearmsActiveLocks(t *testing.T) {
	args := json.RawMessage(`{"path":"a.go","content":"x"}`)
	goal := NewGate(Options{})
	for range 3 {
		goal.ObserveResult(context.Background(), Observation{
			TaskScopeID: "goal:ship", Tool: "write_file", Subject: "a.go",
			Mutates: true, Args: args, ErrSummary: "fail",
		})
	}
	// Live Snapshot keeps goal scope on evidence for diagnostics.
	goalSnap := goal.Snapshot()
	if got := goalSnap.Tasks["root"].Failure.TaskScopeID; got != "goal:ship" {
		t.Fatalf("live goal scope = %q", got)
	}
	// Disk projection is evidence-only.
	persistSnap := goal.PersistenceSnapshot()
	if st := persistSnap.Tasks["root"]; st == nil || st.LastFailure == nil || st.ConsecutiveFails != 0 {
		t.Fatalf("persistence projection = %+v, want last_failure only", st)
	}
	restoredGoal := NewGate(Options{})
	restoredGoal.Restore(goalSnap)
	dec, err := restoredGoal.BeforeMutation(context.Background(), Proposal{
		TaskScopeID: "goal:ship", Tool: "write_file", Subject: "a.go", Mutates: true, Args: args,
	})
	// Restart must not re-arm the three-strike lock.
	if err != nil || !dec.Allow || dec.Blocked {
		t.Fatalf("restored goal decision = %+v, %v; want no active lock after restore", dec, err)
	}

	turn := NewGate(Options{})
	for range 3 {
		turn.ObserveResult(context.Background(), Observation{
			TaskScopeID: "turn:1", Tool: "write_file", Subject: "a.go",
			Mutates: true, Args: args, ErrSummary: "fail",
		})
	}
	turnSnap := turn.PersistenceSnapshot()
	if got := turnSnap.Tasks["root"].LastFailure.TaskScopeID; got != "" {
		t.Fatalf("ordinary turn scope must not persist, got %q", got)
	}
	restoredTurn := NewGate(Options{})
	restoredTurn.Restore(turnSnap)
	dec, err = restoredTurn.BeforeMutation(context.Background(), Proposal{
		TaskScopeID: "turn:2", Tool: "write_file", Subject: "a.go", Mutates: true, Args: args,
	})
	if err != nil || !dec.Allow || dec.Blocked {
		t.Fatalf("restored ordinary turn = %+v, %v; want stale latch retired", dec, err)
	}
}

func TestEpisodeTotalFailuresHardStopAcrossFingerprints(t *testing.T) {
	g := NewGate(Options{Reviewer: staticReviewer{ReviewVerdict{
		Outcome: ReviewContinue, ChangeKind: ChangeSameStrategy,
	}}})
	for i := range MaxEpisodeFailures {
		cmd := fmt.Sprintf("go test ./pkg%d", i)
		g.ObserveResult(context.Background(), Observation{
			Tool: "bash", Subject: cmd, Verification: true,
			Args: json.RawMessage(fmt.Sprintf(`{"command":%q}`, cmd)), ErrSummary: "fail",
		})
	}
	dec, err := g.BeforeMutation(context.Background(), Proposal{
		Tool: "write_file", Subject: "fresh.go", Mutates: true,
		Args: json.RawMessage(`{"path":"fresh.go","content":"x"}`),
	})
	if err != nil || dec.Allow || !dec.Blocked || !dec.StopTurn {
		t.Fatalf("episode hard stop = %+v, %v", dec, err)
	}
	// A hard stop quarantines further execution but keeps diagnosis available,
	// so Auto can explain the failure without asking the user to restart or
	// switch permission modes.
	ro, err := g.BeforeMutation(context.Background(), Proposal{
		Tool: "read_file", Subject: "fresh.go", ReadOnly: true,
	})
	if err != nil || !ro.Allow || ro.Blocked || ro.StopTurn {
		t.Fatalf("read-only diagnosis after stop = %+v, %v", ro, err)
	}
}

func TestEpisodeBudgetIsSharedAcrossSubagentTaskIDs(t *testing.T) {
	g := NewGate(Options{Reviewer: staticReviewer{ReviewVerdict{
		Outcome: ReviewContinue, ChangeKind: ChangeSameStrategy,
	}}})
	// Split the Episode failure budget across root and two sub-agents.
	for i := range 3 {
		g.ObserveResult(context.Background(), Observation{
			TaskID: "root", Tool: "bash", Subject: fmt.Sprintf("root-%d", i), Verification: true,
			Args: json.RawMessage(fmt.Sprintf(`{"command":"root %d"}`, i)), ErrSummary: "fail",
		})
	}
	for i := range 3 {
		g.ObserveResult(context.Background(), Observation{
			TaskID: "subagent:a", Tool: "bash", Subject: fmt.Sprintf("a-%d", i), Verification: true,
			Args: json.RawMessage(fmt.Sprintf(`{"command":"a %d"}`, i)), ErrSummary: "fail",
		})
	}
	for i := range 3 {
		g.ObserveResult(context.Background(), Observation{
			TaskID: "subagent:b", Tool: "bash", Subject: fmt.Sprintf("b-%d", i), Verification: true,
			Args: json.RawMessage(fmt.Sprintf(`{"command":"b %d"}`, i)), ErrSummary: "fail",
		})
	}
	// The shared Episode budget is exhausted. A brand-new sub-agent must not
	// receive a fresh ceiling (3+3+3 failures vs MaxEpisodeFailures).
	dec, err := g.BeforeMutation(context.Background(), Proposal{
		TaskID: "subagent:fresh", Tool: "write_file", Subject: "x.go", Mutates: true,
		Args: json.RawMessage(`{"path":"x.go","content":"x"}`),
	})
	if err != nil || dec.Allow || !dec.Blocked || !dec.StopTurn {
		t.Fatalf("fresh subagent after shared budget = %+v, %v; want Episode stop", dec, err)
	}
	if !g.EpisodeStopped("subagent:fresh") || !g.EpisodeStopped("root") {
		t.Fatal("EpisodeStopped must be true for every TaskID once exhausted")
	}
}

func TestReviewerContinueDoesNotResetCumulativeRejects(t *testing.T) {
	// reject → reject → continue → reject must still count as attempt 3/3 and stop.
	var reviews atomic.Int32
	g := NewGate(Options{
		Reviewer: reviewerFunc(func(_ context.Context, _ *FailureEvent, _ []string, _ Proposal, _ string) (ReviewVerdict, error) {
			n := reviews.Add(1)
			if n == 3 {
				return ReviewVerdict{Outcome: ReviewContinue, ChangeKind: ChangeSameStrategy}, nil
			}
			return ReviewVerdict{Outcome: ReviewConfirm, ChangeKind: ChangeUncertain, Rationale: "not proven"}, nil
		}),
	})
	args := json.RawMessage(`{"path":"a.go"}`)
	g.ObserveResult(context.Background(), Observation{
		Tool: "write_file", Subject: "a.go", Mutates: true, Args: args, ErrSummary: "fail",
	})
	prop := Proposal{Tool: "write_file", Subject: "a.go", Mutates: true, Args: args}
	// Two rejects.
	for i := 1; i <= 2; i++ {
		dec, err := g.BeforeMutation(context.Background(), prop)
		if err != nil || dec.Allow || !dec.Blocked || !strings.Contains(dec.Message, fmt.Sprintf("attempt %d/3", i)) {
			t.Fatalf("reject %d = %+v, %v", i, dec, err)
		}
	}
	// Reviewer continue (allow once) must not wipe the cumulative count.
	dec, err := g.BeforeMutation(context.Background(), prop)
	if err != nil || !dec.Allow || dec.Blocked {
		t.Fatalf("continue = %+v, %v; want allow without clearing reject budget", dec, err)
	}
	// Next reject is attempt 3 and hard-stops the Episode.
	dec, err = g.BeforeMutation(context.Background(), prop)
	if err != nil || dec.Allow || !dec.Blocked || !dec.StopTurn {
		t.Fatalf("third cumulative reject = %+v, %v; want Episode stop", dec, err)
	}
	if reviews.Load() < 4 {
		t.Fatalf("reviews = %d, want at least 4 (2 reject + continue + reject)", reviews.Load())
	}
}

func TestStoppedOperationRetriesEscalateToEpisodeStop(t *testing.T) {
	g := NewGate(Options{Reviewer: staticReviewer{ReviewVerdict{
		Outcome: ReviewContinue, ChangeKind: ChangeSameStrategy,
	}}})
	args := json.RawMessage(`{"command":"mvn test"}`)
	for range MaxOperationFailures {
		g.ObserveResult(context.Background(), Observation{
			Tool: "bash", Subject: "mvn test", Verification: true, Args: args, ErrSummary: "fail",
		})
	}
	retry := Proposal{Tool: "bash", Subject: "mvn test", Verification: true, Args: args}
	// Re-proposing an already-stopped op burns the stopped-op retry budget.
	for i := 1; i < MaxStoppedOperationRetries; i++ {
		dec, err := g.BeforeMutation(context.Background(), retry)
		if err != nil || dec.Allow || !dec.Blocked || dec.StopTurn {
			t.Fatalf("stopped retry %d = %+v, %v; want op-only block", i, dec, err)
		}
	}
	dec, err := g.BeforeMutation(context.Background(), retry)
	if err != nil || dec.Allow || !dec.Blocked || !dec.StopTurn {
		t.Fatalf("escalated stop = %+v, %v; want Episode stop", dec, err)
	}
}

func TestSuccessfulMutationResetsEpisodeBudgets(t *testing.T) {
	g := NewGate(Options{Reviewer: staticReviewer{ReviewVerdict{
		Outcome: ReviewContinue, ChangeKind: ChangeSameStrategy,
	}}})
	for range 4 {
		g.ObserveResult(context.Background(), Observation{
			Tool: "bash", Subject: "go test", Verification: true,
			Args: json.RawMessage(`{"command":"go test"}`), ErrSummary: "fail",
		})
	}
	g.ObserveResult(context.Background(), Observation{
		Tool: "write_file", Subject: "a.go", Mutates: true, Success: true,
		Args: json.RawMessage(`{"path":"a.go"}`),
	})
	if st := g.Snapshot().Tasks["root"]; st != nil && st.Failure != nil {
		t.Fatalf("success retained failure budget: %+v", st)
	}
	dec, err := g.BeforeMutation(context.Background(), Proposal{
		Tool: "write_file", Subject: "b.go", Mutates: true,
		Args: json.RawMessage(`{"path":"b.go"}`),
	})
	if err != nil || !dec.Allow || dec.Blocked {
		t.Fatalf("after progress = %+v, %v", dec, err)
	}
}

func TestDiagnosticReadDoesNotResetBudgets(t *testing.T) {
	g := NewGate(Options{})
	args := json.RawMessage(`{"command":"go test"}`)
	g.ObserveResult(context.Background(), Observation{
		Tool: "bash", Subject: "go test", Verification: true, Args: args, ErrSummary: "fail",
	})
	g.ObserveResult(context.Background(), Observation{
		Tool: "read_file", Subject: "a.go", ReadOnly: true, Success: true,
		Args: json.RawMessage(`{"path":"a.go"}`), Output: "package a",
	})
	st := g.Snapshot().Tasks["root"]
	if st == nil || st.Failure == nil || st.ConsecutiveFails != 1 {
		t.Fatalf("diagnostic read cleared failure: %+v", st)
	}
}

func TestSameValueModeReplayDoesNotRotateEpisode(t *testing.T) {
	g := NewGate(Options{Mode: func() string { return "auto" }})
	g.ObserveResult(context.Background(), Observation{
		Tool: "bash", Subject: "go test", Verification: true,
		Args: json.RawMessage(`{"command":"go test"}`), ErrSummary: "fail",
	})
	before := g.EpisodeID()
	gen := g.Generation()
	if ids := g.OnModeChange("auto"); len(ids) != 0 {
		t.Fatalf("same-value mode dismissed waiters: %v", ids)
	}
	if g.EpisodeID() != before || g.Generation() != gen {
		t.Fatalf("same-value mode rotated episode/gen: %s/%d -> %s/%d", before, gen, g.EpisodeID(), g.Generation())
	}
	if st := g.Snapshot().Tasks["root"]; st == nil || st.Failure == nil {
		t.Fatal("same-value mode cleared in-flight failure")
	}
}

func TestModeChangeClearsBudgetsAndGeneration(t *testing.T) {
	mode := "auto"
	g := NewGate(Options{Mode: func() string { return mode }})
	g.OnModeChange("auto") // pin baseline without rotating
	g.ObserveResult(context.Background(), Observation{
		Tool: "bash", Subject: "go test", Verification: true,
		Args: json.RawMessage(`{"command":"go test"}`), ErrSummary: "fail",
	})
	beforeGen := g.Generation()
	mode = "yolo"
	g.OnModeChange("yolo")
	if g.Generation() <= beforeGen {
		t.Fatalf("mode change did not bump generation: %d -> %d", beforeGen, g.Generation())
	}
	mode = "auto"
	g.OnModeChange("auto")
	dec, err := g.BeforeMutation(context.Background(), Proposal{
		Tool: "write_file", Subject: "a.go", Mutates: true,
		Args: json.RawMessage(`{"path":"a.go"}`),
	})
	if err != nil || !dec.Allow || dec.Blocked {
		t.Fatalf("Auto after Yolo = %+v, %v; want clean Episode", dec, err)
	}
}

func TestStaleObservationGenerationIsIgnored(t *testing.T) {
	g := NewGate(Options{})
	gen := g.Generation()
	g.BeginEpisode() // bump generation so gen is stale
	g.ObserveResult(context.Background(), Observation{
		Generation: gen, // stale
		Tool:       "bash", Subject: "go test", Verification: true,
		Args: json.RawMessage(`{"command":"go test"}`), ErrSummary: "fail",
	})
	if st := g.Snapshot().Tasks["root"]; st != nil && st.Failure != nil {
		t.Fatalf("stale observation armed failure: %+v", st)
	}
	if g.Metrics().StaleObservationsIgnored < 1 {
		t.Fatalf("stale observation metric = %d", g.Metrics().StaleObservationsIgnored)
	}
}

func TestModeChangeDismissesWaiterWithoutApproving(t *testing.T) {
	g := NewGate(Options{
		Reviewer: staticReviewer{ReviewVerdict{
			Outcome: ReviewConfirm, ChangeKind: ChangeStrategy, Rationale: "choose direction",
		}},
	})
	g.OnModeChange("auto") // pin baseline so yolo is a real change
	done := make(chan Decision, 1)
	g.opts.EmitPrompt = func(_ context.Context, taskID string, _ PendingProposal, _ *FailureEvent) (string, error) {
		g.BindApprovalID(taskID, "wait-1")
		return "wait-1", nil
	}
	go func() {
		dec, err := g.BeforeMutation(context.Background(), Proposal{
			Tool: "todo_write", ReadOnly: true, PlanTransition: true,
			PlanBefore: "1. Keep current [in_progress]",
			PlanAfter:  "1. Replace current [in_progress]",
		})
		if err != nil {
			t.Errorf("BeforeMutation err: %v", err)
		}
		done <- dec
	}()
	// Wait until the waiter is parked.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if g.HasApproval("wait-1") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !g.HasApproval("wait-1") {
		t.Fatal("waiter never parked")
	}
	ids := g.OnModeChange("yolo")
	if len(ids) != 1 || ids[0] != "wait-1" {
		t.Fatalf("dismissed ids = %v", ids)
	}
	select {
	case dec := <-done:
		if dec.Allow {
			t.Fatalf("mode switch auto-approved mutation: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter was not released on mode change")
	}
}

