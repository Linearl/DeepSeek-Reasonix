package agent

import (
	"os"
	"reflect"
	"testing"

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
