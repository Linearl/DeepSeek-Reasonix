package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

func TestTodoSidecarRoundTripWinsOverTranscriptSnapshot(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	want := []evidence.TodoItem{{Content: "new", Status: "in_progress", StepID: "s-1", ParentID: "p-1"}}
	writer := &Agent{sess: sessionRuntime{}}
	writer.SetSessionPath(path)
	writer.setTodoState(want)

	reader := &Agent{sess: sessionRuntime{}}
	reader.SetSessionPath(path)
	reader.SetSession(&Session{Messages: []provider.Message{
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "old", Name: "todo_write", Arguments: `{"todos":[{"content":"old","status":"in_progress"}]}`}}},
		{Role: provider.RoleTool, ToolCallID: "old", Name: "todo_write", Content: "Todos updated"},
	}})
	if got := reader.CanonicalTodoState(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored todos = %#v, want sidecar %#v", got, want)
	}
}

// A runner-only controller has no Agent or todo baseline to roll back.
func TestCancelledTodoWriteWithoutExecutor(t *testing.T) {
	if (*Agent)(nil).RollbackCancelledTodoWrite() {
		t.Fatal("runner-only stop reported a todo change")
	}
}

func TestCancelledTodoWriteRestoresFirstWriteBaseline(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	baseline := []evidence.TodoItem{{Content: "existing", Status: "in_progress", StepID: "keep"}}
	a := &Agent{sess: sessionRuntime{}}
	a.SetSessionPath(path)
	a.setTodoState(baseline)
	a.resetTodoCancelBaseline()
	a.captureTodoCancelBaseline()
	a.setTodoState([]evidence.TodoItem{{Content: "cancelled", Status: "in_progress", StepID: "discard"}})

	if !a.RollbackCancelledTodoWrite() {
		t.Fatal("rollback did not find the first-write baseline")
	}
	if got := a.CanonicalTodoState(); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("rolled back todos = %#v, want %#v", got, baseline)
	}
	reader := &Agent{sess: sessionRuntime{}}
	reader.SetSessionPath(path)
	reader.SetSession(NewSession("system"))
	if got := reader.CanonicalTodoState(); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("persisted rollback = %#v, want %#v", got, baseline)
	}
}

func TestCancelledRealTodoWriteRestoresBaselineAfterReload(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	baseline := []evidence.TodoItem{{Content: "existing", Status: "in_progress", StepID: "keep"}}
	a := &Agent{svc: agentServices{sink: event.Discard}, task: taskRuntime{ledger: evidence.NewLedger()}, sess: sessionRuntime{}}
	a.SetSessionPath(path)
	a.setTodoState(baseline)
	a.resetTodoCancelBaseline()

	write := `{"todos":[{"content":"cancelled work","status":"in_progress","step_id":"discard"}]}`
	a.recordToolReceipts(todoWritePlan("cancelled-write", write), "Todos updated", nil, nil)
	if got := a.CanonicalTodoState(); len(got) != 1 || got[0].Content != "cancelled work" {
		t.Fatalf("successful todo_write state = %#v, want the newly written item", got)
	}
	if !a.RollbackCancelledTodoWrite() {
		t.Fatal("cancel rollback did not find the actual todo_write baseline")
	}
	if got := a.CanonicalTodoState(); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("rolled back todos = %#v, want %#v", got, baseline)
	}

	reloaded := &Agent{sess: sessionRuntime{}}
	reloaded.SetSessionPath(path)
	reloaded.SetSession(NewSession("system"))
	if got := reloaded.CanonicalTodoState(); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("reloaded rollback = %#v, want %#v", got, baseline)
	}
}

func TestTodoStateRestoredFromSidecarIncludesExplicitEmptyList(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	a := &Agent{sess: sessionRuntime{}}
	a.SetSessionPath(path)
	a.SetSession(NewSession("system"))
	if a.TodoStateRestoredFromSidecar() {
		t.Fatal("missing todo sidecar reported as valid")
	}
	sidecar := store.SessionTodoState(path)
	if err := os.MkdirAll(filepath.Dir(sidecar), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecar, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.SetSession(NewSession("system"))
	if !a.TodoStateRestoredFromSidecar() {
		t.Fatal("explicit empty todo sidecar reported as invalid")
	}
	if err := os.WriteFile(sidecar, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.SetSession(NewSession("system"))
	if a.TodoStateRestoredFromSidecar() {
		t.Fatal("corrupt todo sidecar reported as valid")
	}
}

func TestTodoSidecarWriteFailureDoesNotBlockCanonicalState(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	a := &Agent{sess: sessionRuntime{}}
	a.SetSessionPath(path)
	if err := os.Mkdir(store.SessionTodoState(path), 0o700); err != nil {
		t.Fatal(err)
	}
	want := []evidence.TodoItem{{Content: "kept in memory", Status: "in_progress"}}
	a.setTodoState(want)
	if got := a.CanonicalTodoState(); !reflect.DeepEqual(got, want) {
		t.Fatalf("canonical todos = %#v, want %#v", got, want)
	}
}
