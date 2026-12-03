package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/planmode"
	"reasonix/internal/provider"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
)

type wakeInspectProvider struct {
	name      string
	requests  []provider.Request
	responses []string
}

func (p *wakeInspectProvider) Name() string { return p.name }

func (p *wakeInspectProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.requests = append(p.requests, req)
	idx := len(p.requests) - 1
	answer := "ok"
	if idx < len(p.responses) {
		answer = p.responses[idx]
	}
	ch := make(chan provider.Chunk, 2)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: answer}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

// TestTL1950EndToEndTerminalWakeThroughSendMessage verifies Acceptance Criterion 1:
// spawn subagent -> reaches terminal -> send_message(to=sa_x) returns
// resumed_background -> round 2 receives full round-1 conversation history ->
// completion fires jobs.Manager completion observer & queues <background-jobs> note.
func TestTL1950EndToEndTerminalWakeThroughSendMessage(t *testing.T) {
	root := t.TempDir()
	sessionDir := t.TempDir()
	subagentsDir := filepath.Join(sessionDir, "subagents")

	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	reg.Add(fakeTool{name: "write_file", readOnly: false})

	prov := &wakeInspectProvider{
		name: "wake-prov",
		responses: []string{
			"Round 1 found token=CLUE-991 in auth.go",
			"Round 2 remembers token=CLUE-991 from round 1",
		},
	}

	store := NewSubagentStore(subagentsDir)
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	task := NewTaskTool(prov, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(store, root, "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(NewSubagentScheduler(4, 4))

	sender := NewSendMessageTool(hub).WithTaskTool(task)
	if !sender.PlanModeSafe() {
		t.Fatal("SendMessageTool.PlanModeSafe() = false, want true")
	}

	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	var observerFired atomic.Int32
	removeObs := jm.AddCompletionObserver(func(sessionID, jobID string, st jobs.Status) {
		if sessionID == "parent-e2e" && st == jobs.Done {
			observerFired.Add(1)
		}
	})
	defer removeObs()

	ctx := withCallContext(context.Background(), "call-task-1", event.Discard, nil, false)
	ctx = WithParentSession(ctx, "parent-e2e")
	ctx = jobs.WithManager(ctx, jm)
	ctx = jobs.WithSession(ctx, "parent-e2e")

	// Round 1: dispatch subagent and let it reach terminal completed state.
	firstOut, err := task.Execute(ctx, []byte(`{"prompt":"Inspect auth.go for CLUE-991","description":"auth audit"}`))
	if err != nil {
		t.Fatalf("round 1 task.Execute: %v", err)
	}
	ref := subagentRefFromOutput(t, firstOut)

	// Send message to the now-terminal subagent via SendMessageTool.
	sendCtx := withCallContext(ctx, "call-send-2", event.Discard, nil, false)
	sendArgs, _ := json.Marshal(map[string]string{
		"to":      ref,
		"summary": "follow up on clue",
		"message": "What token did you find in round 1?",
	})
	sendOut, err := sender.Execute(sendCtx, sendArgs)
	if err != nil {
		t.Fatalf("send_message wake: %v", err)
	}
	if !strings.Contains(sendOut, "resumed_background") {
		t.Fatalf("send_message output = %q, want resumed_background", sendOut)
	}
	jobID := extractJobID(sendOut)
	if jobID == "" {
		t.Fatalf("send_message output missing job id: %q", sendOut)
	}

	// Wait for the woken background job to finish.
	results := jm.WaitForSession(context.Background(), "parent-e2e", []string{jobID}, 10)
	if len(results) != 1 || results[0].Status != jobs.Done {
		t.Fatalf("woken job result = %+v, want Done", results)
	}
	if !strings.Contains(results[0].Output, "Round 2 remembers token=CLUE-991") {
		t.Fatalf("woken job output = %q, want round 2 answer", results[0].Output)
	}

	// Verify round 2 provider request received full round 1 history.
	if len(prov.requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(prov.requests))
	}
	sawRound1User := false
	sawRound1Assistant := false
	sawRound2Prompt := false
	for _, m := range prov.requests[1].Messages {
		if m.Role == provider.RoleUser && strings.Contains(m.Content, "CLUE-991") {
			sawRound1User = true
		}
		if m.Role == provider.RoleAssistant && strings.Contains(m.Content, "Round 1 found token=CLUE-991") {
			sawRound1Assistant = true
		}
		if m.Role == provider.RoleUser && strings.Contains(m.Content, "What token did you find in round 1?") {
			sawRound2Prompt = true
		}
	}
	if !sawRound1User || !sawRound1Assistant || !sawRound2Prompt {
		t.Fatalf("round 2 history missing expected messages: r1User=%v r1Assistant=%v r2Prompt=%v msgs=%+v",
			sawRound1User, sawRound1Assistant, sawRound2Prompt, prov.requests[1].Messages)
	}

	// Verify parent completion notification channel fired and queued note.
	if got := observerFired.Load(); got != 1 {
		t.Fatalf("completion observer count = %d, want 1", got)
	}
	if note := jm.DrainCompletedNoteForSession("parent-e2e"); !strings.Contains(note, jobID) {
		t.Fatalf("DrainCompletedNoteForSession = %q, want job %s", note, jobID)
	}

	// Original description must be preserved (not clobbered by send summary) and round incremented to 2.
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if meta.Description != "auth audit" || meta.Round != 2 || meta.Status != SubagentCompleted {
		t.Fatalf("post-wake meta = %+v, want description='auth audit' round=2 completed", meta)
	}
}

// TestTL1950PermissionRecomputationOnPlanModeWake verifies Acceptance Criterion 3:
// waking a former writer subagent after the parent switched to Plan mode MUST
// strip all write tools (and reject write-only children), never inheriting stale
// disk write permissions.
func TestTL1950PermissionRecomputationOnPlanModeWake(t *testing.T) {
	root := t.TempDir()
	sessionDir := t.TempDir()
	subagentsDir := filepath.Join(sessionDir, "subagents")

	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	reg.Add(fakeTool{name: "write_file", readOnly: false})

	prov := &wakeInspectProvider{
		name:      "plan-perm-prov",
		responses: []string{"writer round 1 done", "plan-mode read-only round 2 done"},
	}

	store := NewSubagentStore(subagentsDir)
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	task := NewTaskTool(prov, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(store, root, "base-model", "high").
		WithSubagentMailbox(hub).
		WithScheduler(NewSubagentScheduler(4, 4))

	jm := jobs.NewManager(event.Discard)
	defer jm.Close()

	// Round 1: normal (non-Plan) writer subagent — sees write_file.
	normalCtx := withCallContext(context.Background(), "call-writer-1", event.Discard, nil, false)
	normalCtx = WithParentSession(normalCtx, "parent-plan-test")
	normalCtx = jobs.WithManager(normalCtx, jm)
	normalCtx = jobs.WithSession(normalCtx, "parent-plan-test")

	out1, err := task.Execute(normalCtx, []byte(`{"prompt":"edit config"}`))
	if err != nil {
		t.Fatalf("round 1 writer Execute: %v", err)
	}
	ref := subagentRefFromOutput(t, out1)

	sawWriteInRound1 := false
	for _, td := range prov.requests[0].Tools {
		if td.Name == "write_file" {
			sawWriteInRound1 = true
		}
	}
	if !sawWriteInRound1 {
		t.Fatalf("round 1 writer expected write_file in tools: %v", toolSchemaNames(prov.requests[0].Tools))
	}

	// Parent switches to Plan mode and wakes the same former writer via SendMessageTool.
	sender := NewSendMessageTool(hub).WithTaskTool(task)
	planCtx := withCallContext(normalCtx, "call-send-plan", event.Discard, nil, true)
	planCtx = planmode.WithActive(planCtx, true)

	sendArgs, _ := json.Marshal(map[string]string{
		"to":      ref,
		"message": "summarize your earlier findings without editing anything",
	})
	sendOut, err := sender.Execute(planCtx, sendArgs)
	if err != nil {
		t.Fatalf("send_message in Plan mode: %v", err)
	}
	jobID := extractJobID(sendOut)
	res := jm.WaitForSession(context.Background(), "parent-plan-test", []string{jobID}, 10)
	if len(res) != 1 || res[0].Status != jobs.Done {
		t.Fatalf("plan-mode woken job = %+v, want Done", res)
	}

	// Round 2 MUST NOT expose write_file (strictly narrowed to read-only).
	if len(prov.requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(prov.requests))
	}
	for _, td := range prov.requests[1].Tools {
		if td.Name == "write_file" {
			t.Fatalf("SECURITY VIOLATION: former writer woken in Plan mode still exposed write_file: %v", toolSchemaNames(prov.requests[1].Tools))
		}
	}
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if !meta.ReadOnly {
		t.Fatalf("recomputed meta.ReadOnly = false after Plan-mode wake, want true")
	}

	// Dual check: a former write-only subagent (CallTools=["write_file"]) woken
	// in Plan mode must be rejected cleanly with zero write tools available.
	woOut, err := task.Execute(normalCtx, []byte(`{"prompt":"write only","tools":["write_file"]}`))
	if err != nil {
		t.Fatalf("write-only round 1: %v", err)
	}
	woRef := subagentRefFromOutput(t, woOut)
	woSendArgs, _ := json.Marshal(map[string]string{
		"to":      woRef,
		"message": "try to continue in plan mode",
	})
	if _, err := sender.Execute(planCtx, woSendArgs); err == nil || !strings.Contains(err.Error(), "no read-only tools") {
		t.Fatalf("write-only subagent wake in Plan mode err = %v, want no read-only tools rejection", err)
	}
}

// TestTL1950StoppingSubagentReturnsRetryableErrorNotSilentPark verifies that
// when a subagent's old turn has unpublished its steer handle but still holds
// the per-ref store lock (finishing cleanup), DeliverOrWake returns explicit
// ErrSubagentStopping instead of silently parking the message.
func TestTL1950StoppingSubagentReturnsRetryableErrorNotSilentPark(t *testing.T) {
	root := t.TempDir()
	subagentsDir := filepath.Join(t.TempDir(), "subagents")
	store := NewSubagentStore(subagentsDir)
	hub := &subagentmailbox.Hub{Dir: subagentsDir}

	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	task := NewTaskTool(&wakeInspectProvider{name: "p"}, nil, reg, 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(store, root, "base-model", "high").
		WithSubagentMailbox(hub)

	run, err := store.PrepareFresh(SubagentSpec{
		Kind:          "task",
		Name:          "task",
		WorkspaceRoot: root,
		ParentSession: "parent-stop",
		SystemPrompt:  "sys",
		Registry:      reg,
	})
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	// Hold run's lock (no GlobalRegistry steer handle published) → stopping window.
	defer run.Release()

	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	ctx := WithParentSession(context.Background(), "parent-stop")
	ctx = jobs.WithManager(ctx, jm)

	_, err = task.DeliverOrWake(ctx, SubagentWakeRequest{
		Ref:     run.Ref,
		From:    subagentmailbox.FromParent,
		Message: "please retry me",
	})
	if !errors.Is(err, ErrSubagentStopping) {
		t.Fatalf("DeliverOrWake during stopping window err = %v, want ErrSubagentStopping", err)
	}
	if pending := hub.PendingCount(run.Ref); pending != 0 {
		t.Fatalf("pending mailbox count = %d after stopping refusal, want 0 (no silent park)", pending)
	}
}

// TestTL1950DeliverOrWakeSteersRunningSubagent verifies zero regression on
// mid-turn steering of an actively running subagent.
func TestTL1950DeliverOrWakeSteersRunningSubagent(t *testing.T) {
	subagentsDir := filepath.Join(t.TempDir(), "subagents")
	hub := &subagentmailbox.Hub{Dir: subagentsDir}
	store := NewSubagentStore(subagentsDir)
	task := (&TaskTool{}).WithTranscripts(store, t.TempDir(), "m", "h").WithSubagentMailbox(hub)

	ref := "sa_20261203_000000_000000000_000000009999"
	gotText := ""
	un := subagentmailbox.GlobalRegistry.Publish(ref, func(itemID string, load func() (string, error)) bool {
		text, err := load()
		if err != nil {
			t.Fatalf("load steered message: %v", err)
		}
		gotText = text
		return true
	})
	defer un()

	receipt, err := task.DeliverOrWake(context.Background(), SubagentWakeRequest{
		Ref:     ref,
		From:    subagentmailbox.FromParent,
		Message: "focus on error paths",
	})
	if err != nil {
		t.Fatalf("DeliverOrWake running: %v", err)
	}
	if receipt.Disposition != subagentmailbox.DispositionSteered || gotText != "focus on error paths" {
		t.Fatalf("receipt=%+v gotText=%q, want steered", receipt, gotText)
	}
}
