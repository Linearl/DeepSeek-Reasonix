package builtin

// tl2444 tool boundary: same-batch insert+completed (A1), running=true claim
// semantics with the unclaimed second in_progress red pair (C), and the
// authoritative full table on every rejection (D).

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/evidence"
)

func tl2444Ctx(t *testing.T) context.Context {
	t.Helper()
	ctx := evidence.WithLedger(context.Background(), evidence.NewLedger())
	ctx = evidence.WithTodoState(ctx, []evidence.TodoItem{
		{Content: "step one", Status: "completed", StepID: "s1"},
		{Content: "step two", Status: "in_progress", StepID: "s2"},
		{Content: "step three", Status: "pending", StepID: "s3"},
	})
	return ctx
}

func mustExec(t *testing.T, ctx context.Context, args string) (string, error) {
	t.Helper()
	return todoWrite{}.Execute(ctx, json.RawMessage(args))
}

// A1 positive: one command inserts and completes in the same batch.
func TestTodoWriteOpsInsertCompletedSameBatchAccepted(t *testing.T) {
	ctx := tl2444Ctx(t)
	ops := `{"ops":[
		{"op":"insert","item":{"content":"Hotfix applied","status":"completed","step_id":"s_hot"}},
		{"op":"insert","item":{"content":"Backfill note","status":"completed","step_id":"s_note"}}
	]}`
	out, err := mustExec(t, ctx, ops)
	if err != nil {
		t.Fatalf("same-batch insert+completed must be accepted (tl2444 A1): %v", err)
	}
	if !strings.Contains(out, "5 total") || !strings.Contains(out, "3 completed") {
		t.Fatalf("ack must reflect the batch result, got: %q", out)
	}
}

// A1 positive, id-less insert: the host mints the id, so the batch allowance
// must also resolve the completed item by content.
func TestTodoWriteOpsInsertCompletedWithoutStepIDAccepted(t *testing.T) {
	ctx := tl2444Ctx(t)
	ops := `{"ops":[{"op":"insert","item":{"content":"Hotfix applied off-list","status":"completed"}}]}`
	if _, err := mustExec(t, ctx, ops); err != nil {
		t.Fatalf("id-less same-batch insert+completed must be accepted: %v", err)
	}
}

// Red pair (A1): a completed item that is neither in the baseline nor in this
// batch stays a fabricated completion — wholesale rewrite face.
func TestTodoWriteInventedCompletedStillRejected(t *testing.T) {
	ctx := tl2444Ctx(t)
	invented := `{"todos":[
		{"content":"step one","status":"completed","step_id":"s1"},
		{"content":"step two","status":"in_progress","step_id":"s2"},
		{"content":"step three","status":"pending","step_id":"s3"},
		{"content":"Fabricated from thin air","status":"completed","step_id":"s_fake"}
	]}`
	_, err := mustExec(t, ctx, invented)
	if err == nil || !strings.Contains(err.Error(), "not a step from the current plan") {
		t.Fatalf("an invented completed step must stay rejected (tl2444 red pair A1), got: %v", err)
	}
}

// Red pair (A1), ops face: a fresh "archived" entry is not covered by the
// completed relaxation — only "completed" is; and a batch insert whose
// content duplicates an existing completed step is still a duplication.
func TestTodoWriteOpsArchivedInsertAndCompletedDupStillRejected(t *testing.T) {
	ctx := tl2444Ctx(t)
	archived := `{"ops":[{"op":"insert","item":{"content":"Laundered work","status":"archived","step_id":"s_launder"}}]}`
	if _, err := mustExec(t, ctx, archived); err == nil || !strings.Contains(err.Error(), "not a step from the current plan") {
		t.Fatalf("a fresh archived insert must stay rejected, got: %v", err)
	}
	dup := `{"ops":[{"op":"insert","item":{"content":"step one","status":"completed","step_id":"s_dup"}}]}`
	if _, err := mustExec(t, ctx, dup); err == nil || !strings.Contains(err.Error(), "appears more than once") {
		t.Fatalf("a completed insert duplicating an existing completed step must stay rejected, got: %v", err)
	}
}

// C positive: a parallel item may be inserted straight as in_progress when it
// carries the running=true claim.
func TestTodoWriteOpsInsertRunningInProgressAccepted(t *testing.T) {
	ctx := tl2444Ctx(t)
	ops := `{"ops":[{"op":"insert","item":{"content":"Parallel scrape","status":"in_progress","running":true,"step_id":"s_par"}}]}`
	if _, err := mustExec(t, ctx, ops); err != nil {
		t.Fatalf("claimed parallel in_progress insert must be accepted (tl2444 C): %v", err)
	}
}

// Red pair (C): the same insert WITHOUT running=true is a second unclaimed
// in_progress and stays rejected.
func TestTodoWriteOpsInsertUnclaimedInProgressRejected(t *testing.T) {
	ctx := tl2444Ctx(t)
	ops := `{"ops":[{"op":"insert","item":{"content":"Parallel scrape","status":"in_progress","step_id":"s_par"}}]}`
	_, err := mustExec(t, ctx, ops)
	if err == nil || !strings.Contains(err.Error(), "second in_progress") {
		t.Fatalf("an unclaimed second in_progress must stay rejected (tl2444 red pair C), got: %v", err)
	}
}

// C wholesale face: [completed, in_progress, in_progress+running] is legal;
// dropping the claim marker makes it illegal again.
func TestTodoWriteWholesaleRunningInProgress(t *testing.T) {
	base := `{"todos":[
		{"content":"step one","status":"completed","step_id":"s1"},
		{"content":"step two","status":"in_progress","step_id":"s2"},
		{"content":"parallel scrape","status":"in_progress","running":true,"step_id":"s4"}
	]}`
	if _, err := mustExec(t, tl2444Ctx(t), base); err != nil {
		t.Fatalf("claimed parallel wholesale list must be accepted, got: %v", err)
	}
	unclaimed := strings.Replace(base, `"running":true,`, ``, 1)
	_, err := mustExec(t, tl2444Ctx(t), unclaimed)
	if err == nil || !strings.Contains(err.Error(), "second in_progress") {
		t.Fatalf("the same list without running=true must stay rejected, got: %v", err)
	}
}

// D: a rejected write carries the authoritative full table — every baseline
// step_id + status + the rebuild guidance — so the client self-heals without
// a separate todo_read round trip.
func TestTodoWriteRejectionCarriesAuthoritativeTable(t *testing.T) {
	ctx := tl2444Ctx(t)
	_, err := mustExec(t, ctx, `{"todos":[
		{"content":"step one","status":"completed","step_id":"s1"},
		{"content":"step two","status":"in_progress","step_id":"s2"},
		{"content":"step three","status":"pending","step_id":"s3"},
		{"content":"Fabricated from thin air","status":"completed","step_id":"s_fake"}
	]}`)
	if err == nil {
		t.Fatal("expected the invented-completed rejection")
	}
	for _, want := range []string{
		"Authoritative current plan",
		`step_id="s1"`, "status=completed",
		`step_id="s2"`, "status=in_progress",
		`step_id="s3"`, "status=pending",
		"copy verbatim", "wholesale todos rewrite",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("rejection must carry %q (tl2444 D), got: %v", want, err)
		}
	}
}

// D, ops face: an ops batch rejected inside ApplyTodoOps carries the same
// authoritative table.
func TestTodoWriteOpsRejectionCarriesAuthoritativeTable(t *testing.T) {
	ctx := tl2444Ctx(t)
	_, err := mustExec(t, ctx, `{"ops":[{"op":"replace","step_id":"nope","item":{"content":"x","status":"pending"}}]}`)
	if err == nil {
		t.Fatal("expected the unknown-target ops rejection")
	}
	for _, want := range []string{"Authoritative current plan", `step_id="s1"`, `step_id="s3"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ops rejection must carry %q (tl2444 D), got: %v", want, err)
		}
	}
}
