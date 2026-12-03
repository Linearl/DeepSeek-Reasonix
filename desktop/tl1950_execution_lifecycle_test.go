package main

import (
	"testing"

	"reasonix/internal/event"
)

func TestForegroundSubagentLifecycleIgnoresStaleExecutionTerminal(t *testing.T) {
	app := &App{}
	ref := "sa_20261203_000000_000000000_112233445566"

	app.noteSubagentLifecycle("tab-1", event.SubagentLifecycleInfo{
		Phase:       "child_running",
		Ref:         ref,
		ExecutionID: "exec_round_2",
		Skill:       "explore",
	})

	// A delayed terminal lifecycle event from round 1 must NOT evict round 2.
	app.noteSubagentLifecycle("tab-1", event.SubagentLifecycleInfo{
		Phase:       "child_completed",
		Ref:         ref,
		ExecutionID: "exec_round_1",
	})
	running := app.RunningSubagents()
	if len(running) != 1 || running[0].ExecutionID != "exec_round_2" {
		t.Fatalf("RunningSubagents after stale terminal = %+v, want round 2 still running", running)
	}

	// Matching terminal lifecycle event for round 2 removes it cleanly.
	app.noteSubagentLifecycle("tab-1", event.SubagentLifecycleInfo{
		Phase:       "child_completed",
		Ref:         ref,
		ExecutionID: "exec_round_2",
	})
	if running := app.RunningSubagents(); len(running) != 0 {
		t.Fatalf("RunningSubagents after matching terminal = %+v, want empty", running)
	}
}
