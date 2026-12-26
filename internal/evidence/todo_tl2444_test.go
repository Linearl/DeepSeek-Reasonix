package evidence

// tl2444: running=true is the claim marker — claimed items occupy no serial
// slot but stay unfinished work; unclaimed second in_progress stays rejected.

import (
	"strings"
	"testing"
)

func base3() []TodoItem {
	return []TodoItem{
		{Content: "step one", Status: "completed", StepID: "s1"},
		{Content: "step two", Status: "in_progress", StepID: "s2"},
		{Content: "step three", Status: "pending", StepID: "s3"},
	}
}

// Positive: a claimed parallel item may sit alongside the unclaimed current
// item and after pending work.
func TestValidateSerialTodosClaimedParallelAllowed(t *testing.T) {
	cases := map[string][]TodoItem{
		"claimed_after_pending": {
			{Content: "s1", Status: "completed", StepID: "s1"},
			{Content: "s2", Status: "in_progress", StepID: "s2"},
			{Content: "s3", Status: "pending", StepID: "s3"},
			{Content: "parallel scrape", Status: "in_progress", Running: true, StepID: "s4"},
		},
		"two_claimed_no_unclaimed_no_pending": {
			{Content: "s1", Status: "completed", StepID: "s1"},
			{Content: "sub a", Status: "in_progress", Running: true, StepID: "a"},
			{Content: "sub b", Status: "in_progress", Running: true, StepID: "b"},
		},
		"claimed_only_with_pending": {
			{Content: "s3", Status: "pending", StepID: "s3"},
			{Content: "parallel scrape", Status: "in_progress", Running: true, StepID: "s4"},
		},
	}
	for name, todos := range cases {
		if err := ValidateSerialTodos(todos); err != nil {
			t.Fatalf("%s: claimed parallel shape must pass, got: %v", name, err)
		}
	}
}

// Red pair: a second UNCLAIMED in_progress is still rejected (tl2444 C keeps
// the single-focus UX; only the running=true claim exempts an item).
func TestValidateSerialTodosSecondUnclaimedInProgressStillRejected(t *testing.T) {
	todos := append(base3(), TodoItem{Content: "sneaky", Status: "in_progress", StepID: "s4"})
	err := ValidateSerialTodos(todos)
	if err == nil {
		t.Fatal("a second unclaimed in_progress must stay rejected (tl2444 red pair)")
	}
	if !strings.Contains(err.Error(), "second in_progress") {
		t.Fatalf("rejection must name the rule, got: %v", err)
	}
	// Task 23 P0-a: the fix must be actionable — the escape hatch is the
	// claim marker, and the message says so.
	if !strings.Contains(err.Error(), "running=true") {
		t.Fatalf("rejection must name the running=true escape hatch, got: %v", err)
	}
}

// A claimed item is still unfinished work: it blocks a phase sign-off.
func TestClaimedSubStepBlocksPhaseSignOff(t *testing.T) {
	todos := []TodoItem{
		{Content: "phase", Status: "completed", Level: 0, StepID: "p1"},
		{Content: "sub", Status: "in_progress", Running: true, Level: 1, StepID: "sub1"},
	}
	err := ValidateSerialTodos(todos)
	if err == nil || !strings.Contains(err.Error(), "sub-step") {
		t.Fatalf("a claimed sub-step must still block the phase sign-off, got: %v", err)
	}
}

// The legacy normalizer must not demote a claimed item in a later segment —
// the claim is out-of-band state a status rewrite would silently drop.
func TestNormalizeSerialTodosPreservesClaimedItems(t *testing.T) {
	todos := []TodoItem{
		{Content: "s1", Status: "completed", StepID: "s1"},
		{Content: "s2", Status: "in_progress", StepID: "s2"},
		{Content: "parallel scrape", Status: "in_progress", Running: true, StepID: "s4"},
	}
	out := NormalizeSerialTodos(todos)
	last := out[len(out)-1]
	if todoStatus(last.Status) != "in_progress" || !last.Running {
		t.Fatalf("claimed item must survive normalization with its claim intact, got: %+v", out)
	}
}

// The ordering repair only ever moves the UNCLAIMED current; a claimed item
// keeps its position relative to pending work.
func TestRepairCurrentOrderWithClaimedParallelItem(t *testing.T) {
	todos := []TodoItem{
		{Content: "s1", Status: "completed", StepID: "s1"},
		{Content: "s3", Status: "pending", StepID: "s3"},
		{Content: "parallel scrape", Status: "in_progress", Running: true, StepID: "s4"},
		{Content: "s2", Status: "in_progress", StepID: "s2"},
	}
	repaired, ok := RepairSerialTodoCurrentOrder(todos)
	if !ok {
		t.Fatalf("ordering repair must still work when a claimed item is present, todos=%+v", todos)
	}
	if err := ValidateSerialTodos(repaired); err != nil {
		t.Fatalf("repaired list must validate: %v (list=%+v)", err, repaired)
	}
	if repaired[1].StepID != "s2" || todoStatus(repaired[1].Status) != "in_progress" {
		t.Fatalf("the unclaimed current must move in front of the pending work, got: %+v", repaired)
	}
	if repaired[3].StepID != "s4" || !repaired[3].Running || todoStatus(repaired[3].Status) != "in_progress" {
		t.Fatalf("the claimed item must keep its claim through the repair, got: %+v", repaired)
	}
}

// Tree machine: a claimed child may be in_progress alongside the unclaimed
// current; an unclaimed second current stays rejected.
func TestTreeClaimedParallelSemantics(t *testing.T) {
	ok := []TodoItem{
		{Content: "root", Status: "in_progress", StepID: "root"},
		{Content: "main child", Status: "pending", StepID: "c1", ParentID: "root"},
		{Content: "parallel child", Status: "in_progress", Running: true, StepID: "c2", ParentID: "root"},
	}
	if err := ValidateSerialTodos(ok); err != nil {
		t.Fatalf("tree claimed child must pass, got: %v", err)
	}
	bad := []TodoItem{
		{Content: "root", Status: "in_progress", StepID: "root"},
		{Content: "main child", Status: "pending", StepID: "c1", ParentID: "root"},
		{Content: "sneaky child", Status: "in_progress", StepID: "c2", ParentID: "root"},
	}
	if err := ValidateSerialTodos(bad); err == nil || !strings.Contains(err.Error(), "second in_progress") {
		t.Fatalf("tree unclaimed second current must stay rejected, got: %v", err)
	}
}

// tl2444 (D): the authoritative table names every item's step_id+status plus
// the rebuild guidance.
func TestTodoAuthoritativeTableCarriesIdentities(t *testing.T) {
	todos := []TodoItem{
		{Content: "step one", Status: "completed", StepID: "s1"},
		{Content: "sub", Status: "pending", Level: 1, StepID: "sub1", ParentID: "p1"},
		{Content: "parallel scrape", Status: "in_progress", Running: true, StepID: "s4"},
	}
	table := TodoAuthoritativeTable(todos)
	for _, want := range []string{
		"Authoritative current plan",
		`step_id="s1"`, "status=completed", `content="step one"`,
		`step_id="sub1"`, "level=1", `parent_id="p1"`,
		`step_id="s4"`, "running=true", "status=in_progress",
		"copy verbatim", "wholesale todos rewrite",
	} {
		if !strings.Contains(table, want) {
			t.Fatalf("authoritative table must carry %q, got: %s", want, table)
		}
	}
	if TodoAuthoritativeTable(nil) != "" {
		t.Fatal("empty list must render no table")
	}
}
