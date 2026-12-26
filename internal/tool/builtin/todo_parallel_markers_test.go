package builtin

import (
	"strings"
	"testing"

	"reasonix/internal/evidence"
)

// Task 68 option B: owner/running are coordination markers that travel with an
// item. Task 68 + tl2444 split: owner stays metadata only; running=true is the
// claim marker (claimed parallel work exempts the single-slot rule).
func TestTodoOpsCarryOwnerAndRunningMarkers(t *testing.T) {
	baseline := []evidence.TodoItem{
		{Content: "phase", Status: "in_progress", StepID: "p1", Owner: "main", Level: 0},
		{Content: "sub", Status: "pending", StepID: "s1", Owner: "subagent:api", Level: 1},
	}
	ops := []todoOp{{
		Op:     "replace",
		StepID: "s1",
		Item:   &todoOpItem{Content: "sub", Status: "pending", StepID: "s1", Owner: "subagent:api", Running: true},
	}}
	list, err := applyTodoOps(baseline, ops)
	if err != nil {
		t.Fatalf("applyTodoOps: %v", err)
	}
	if len(list) != 2 || !list[1].Running || list[1].Owner != "subagent:api" {
		t.Fatalf("markers lost: %+v", list)
	}
	round := toEvidenceTodo(list[1])
	if !round.Running || round.Owner != "subagent:api" {
		t.Fatalf("toEvidenceTodo dropped markers: %+v", round)
	}
}

// tl2444 upgraded the markers' semantics: owner stays metadata only — it must
// never relax the serial state machine — while running=true is now the claim
// marker that legitimately exempts one parallel item from the single slot.
func TestParallelMarkersDoNotRelaxSerialValidation(t *testing.T) {
	ownerOnly := []evidence.TodoItem{
		{Content: "a", Status: "in_progress", StepID: "a", Owner: "main"},
		{Content: "b", Status: "in_progress", StepID: "b", Owner: "subagent:api"},
	}
	if err := evidence.ValidateSerialTodos(ownerOnly); err == nil {
		t.Fatal("two in_progress items must still be rejected when only owners differ")
	}
	claimed := []evidence.TodoItem{
		{Content: "a", Status: "in_progress", StepID: "a", Owner: "main"},
		{Content: "b", Status: "in_progress", StepID: "b", Owner: "subagent:api", Running: true},
	}
	if err := evidence.ValidateSerialTodos(claimed); err != nil {
		t.Fatalf("a claimed parallel item (running=true) must sit alongside the unclaimed current (tl2444 C): %v", err)
	}
}

// The model can only use the markers if the tool schema documents them.
func TestTodoWriteSchemaDocumentsParallelMarkers(t *testing.T) {
	schema := string(todoWrite{}.Schema())
	for _, want := range []string{`"owner"`, `"running"`} {
		if !strings.Contains(schema, want) {
			t.Fatalf("todo_write schema is missing %s: %s", want, schema)
		}
	}
}
