package jobs

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/event"
)

func TestStartForSessionWithMetaStampsSubagentRefAndExecutionID(t *testing.T) {
	m := NewManager(event.Discard)
	defer m.Close()

	gate := make(chan struct{})
	j := m.StartForSessionWithMeta("sess-1", "task", "resumed worker", StartMeta{
		ParentToolCallID: "call-wake-1",
		SubagentRef:      "sa_20261203_000000_000000000_001122334455",
		ExecutionID:      "exec_gen_2",
	}, func(ctx context.Context, _ io.Writer) (string, error) {
		<-gate
		return "done", nil
	})

	views := m.RunningForSession("sess-1")
	if len(views) != 1 {
		close(gate)
		t.Fatalf("running views = %d, want 1", len(views))
	}
	if views[0].SubagentRef != "sa_20261203_000000_000000000_001122334455" || views[0].ExecutionID != "exec_gen_2" || views[0].ParentToolCallID != "call-wake-1" {
		close(gate)
		t.Fatalf("view = %+v, want stamped subagentRef/executionId/parentToolCallId", views[0])
	}
	raw, err := json.Marshal(views[0])
	if err != nil {
		close(gate)
		t.Fatalf("marshal view: %v", err)
	}
	if !strings.Contains(string(raw), `"subagentRef":"sa_20261203_000000_000000000_001122334455"`) || !strings.Contains(string(raw), `"executionId":"exec_gen_2"`) {
		close(gate)
		t.Fatalf("json = %s, missing subagentRef or executionId", raw)
	}
	close(gate)
	m.WaitForSession(context.Background(), "sess-1", []string{j.ID}, 5)
}

func TestStartForSessionWithMetaSuppressParentWakeSkipsObservers(t *testing.T) {
	m := NewManager(event.Discard)
	defer m.Close()

	var observed atomic.Int32
	remove := m.AddCompletionObserver(func(sessionID, jobID string, st Status) {
		observed.Add(1)
	})
	defer remove()

	userJob := m.StartForSessionWithMeta("sess-1", "task", "user chat", StartMeta{
		SubagentRef:        "sa_20261203_000000_000000000_aabbccddeeff",
		ExecutionID:        "exec_u1",
		SuppressParentWake: true,
	}, func(ctx context.Context, _ io.Writer) (string, error) {
		return "user reply", nil
	})
	m.WaitForSession(context.Background(), "sess-1", []string{userJob.ID}, 5)
	if got := observed.Load(); got != 0 {
		t.Fatalf("completion observers fired %d times for SuppressParentWake=true, want 0", got)
	}

	parentJob := m.StartForSessionWithMeta("sess-1", "task", "parent wake", StartMeta{
		SubagentRef:        "sa_20261203_000000_000000000_aabbccddeeff",
		ExecutionID:        "exec_p2",
		SuppressParentWake: false,
	}, func(ctx context.Context, _ io.Writer) (string, error) {
		return "parent reply", nil
	})
	m.WaitForSession(context.Background(), "sess-1", []string{parentJob.ID}, 5)
	if got := observed.Load(); got != 1 {
		t.Fatalf("completion observers fired %d times for parent wake, want 1", got)
	}
}
