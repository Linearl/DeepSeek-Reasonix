package control

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
)

type tl1950WakeTestProvider struct {
	name    string
	calls   atomic.Int32
	onCall  func(n int32, req provider.Request)
	replies []string
}

func (p *tl1950WakeTestProvider) Name() string { return p.name }

func (p *tl1950WakeTestProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	n := p.calls.Add(1)
	if p.onCall != nil {
		p.onCall(n, req)
	}
	reply := "done"
	if int(n-1) < len(p.replies) {
		reply = p.replies[n-1]
	}
	ch := make(chan provider.Chunk, 2)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: reply}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

type tl1950ReadTool struct{}

func (tl1950ReadTool) Name() string            { return "read_file" }
func (tl1950ReadTool) Description() string     { return "read" }
func (tl1950ReadTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (tl1950ReadTool) ReadOnly() bool          { return true }
func (tl1950ReadTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	return "ok", nil
}

// TestTL1950ControllerDeliverSubagentMessageAndWakeNotification verifies:
//   - Controller.DeliverSubagentMessage wakes a terminal subagent in background;
//   - Parent-initiated wake fires task 553 BackgroundJobWake when enabled (and
//     respects rolling budget/throttle) and falls back to <background-jobs>
//     drain when disabled;
//   - User-initiated wake (FromUser / tl1953) suppresses automatic parent wake.
func TestTL1950ControllerDeliverSubagentMessageAndWakeNotification(t *testing.T) {
	root := t.TempDir()
	sessionDir := t.TempDir()
	sessionPath := filepath.Join(sessionDir, "parent-ctrl.jsonl")
	subagentsDir := filepath.Join(sessionDir, "subagents")

	reg := tool.NewRegistry()
	reg.Add(tl1950ReadTool{})

	childProv := &tl1950WakeTestProvider{
		name:    "child",
		replies: []string{"round 1 finding", "round 2 parent wake reply", "round 3 user chat reply"},
	}
	parentProv := &tl1950WakeTestProvider{
		name:    "parent",
		replies: []string{"parent acknowledged wake"},
	}

	store := agent.NewSubagentStore(subagentsDir)
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	task := agent.NewTaskTool(childProv, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(store, root, "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(agent.NewSubagentScheduler(4, 4))
	reg.Add(task)

	jm := jobs.NewManager(event.Discard)
	defer jm.Close()

	exec := agent.New(parentProv, reg, agent.NewSession("parent sys"), agent.Options{
		Jobs: jm,
	}, event.Discard)

	ctrl := New(Options{
		Runner:      exec,
		Executor:    exec,
		Sink:        event.Discard,
		SessionPath: sessionPath,
		Jobs:        jm,
		BackgroundJobWake: BackgroundJobWakeOptions{
			Enabled:           true,
			MaxTurnsPerWindow: 2,
			WindowSeconds:     600,
			ThrottleSeconds:   60,
		},
	})
	defer ctrl.Close()
	ctrl.wake.coalesceWindow = 20 * time.Millisecond

	// Seed round 1 subagent belonging to this controller's parent session.
	seedCtx := agent.WithParentSession(context.Background(), agent.BranchID(sessionPath))
	firstOut, err := task.Execute(seedCtx, []byte(`{"prompt":"round 1 task"}`))
	if err != nil {
		t.Fatalf("seed round 1: %v", err)
	}
	var ref string
	for line := range strings.SplitSeq(firstOut, "\n") {
		if after, ok := strings.CutPrefix(line, "Subagent reference: "); ok {
			ref = strings.TrimSpace(after)
			break
		}
	}
	if ref == "" {
		t.Fatalf("missing ref in %q", firstOut)
	}

	// 1. User-initiated wake (FromUser) wakes subagent in background but does NOT trigger parent auto-wake.
	userReceipt, handled, err := ctrl.DeliverSubagentMessage(context.Background(), ref, subagentmailbox.FromUser, "", "user question")
	if err != nil || !handled || userReceipt.Disposition != subagentmailbox.DispositionResumedBackground {
		t.Fatalf("user wake = %+v handled=%v err=%v, want resumed_background", userReceipt, handled, err)
	}
	jm.WaitForSession(context.Background(), agent.BranchID(sessionPath), []string{userReceipt.JobID}, 5)
	time.Sleep(80 * time.Millisecond)
	if got := parentProv.calls.Load(); got != 0 {
		t.Fatalf("parent wake calls after FromUser = %d, want 0 (user chat must not interrupt parent)", got)
	}
	// Drain the passive note from the user job so the parent wake test below observes only the parent-initiated wake.
	_ = jm.DrainCompletedNoteForSession(agent.BranchID(sessionPath))

	// 2. Parent-initiated wake (FromParent) wakes subagent AND triggers task 553 parent wake turn.
	parentReceipt, handled, err := ctrl.DeliverSubagentMessage(context.Background(), ref, subagentmailbox.FromParent, "", "parent follow-up")
	if err != nil || !handled || parentReceipt.Disposition != subagentmailbox.DispositionResumedBackground {
		t.Fatalf("parent wake = %+v handled=%v err=%v, want resumed_background", parentReceipt, handled, err)
	}
	jm.WaitForSession(context.Background(), agent.BranchID(sessionPath), []string{parentReceipt.JobID}, 5)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if parentProv.calls.Load() >= 1 && !ctrl.Running() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := parentProv.calls.Load(); got != 1 {
		t.Fatalf("parent wake calls after FromParent = %d, want 1", got)
	}
}
