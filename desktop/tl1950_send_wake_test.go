package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/subagentmailbox"
)

type stubDeliverController struct {
	control.SessionAPI
	sessionPath string
	gotRef      string
	gotFrom     string
	gotSummary  string
	gotText     string
	receipt     agent.SubagentDeliveryReceipt
	err         error
}

func (s *stubDeliverController) SessionPath() string { return s.sessionPath }
func (s *stubDeliverController) SessionDir() string  { return filepath.Dir(s.sessionPath) }
func (s *stubDeliverController) Close()              {}

func (s *stubDeliverController) DeliverSubagentMessage(_ context.Context, ref, from, summary, text string) (agent.SubagentDeliveryReceipt, bool, error) {
	s.gotRef = ref
	s.gotFrom = from
	s.gotSummary = summary
	s.gotText = text
	return s.receipt, true, s.err
}

// TestSendSubagentMessageRoutesThroughLiveControllerWake verifies that desktop
// App.SendSubagentMessage (and tl1953 main-area composer) delegates to the live
// controller's unified DeliverSubagentMessage primitive and returns
// resumed_background with jobId + executionId when waking a terminal subagent.
func TestSendSubagentMessageRoutesThroughLiveControllerWake(t *testing.T) {
	app, dir, sessionPath := newCapsuleTestSession(t)
	// Ensure messaging switch is explicitly enabled in this test's isolated config.
	if err := os.MkdirAll(filepath.Dir(config.UserConfigPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.UserConfigPath(), []byte("[agent]\nexperimental_subagent_messaging = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := "sa_20261203_120000_000000000_00000000cafe"
	writeRunningSubagentMeta(t, dir, ref, agent.BranchID(sessionPath), agent.SubagentCompleted)

	stub := &stubDeliverController{
		sessionPath: sessionPath,
		receipt: agent.SubagentDeliveryReceipt{
			Ref:         ref,
			MessageID:   "msg_wake_1",
			Disposition: subagentmailbox.DispositionResumedBackground,
			JobID:       "task-7",
			ExecutionID: "exec_round_2",
		},
	}
	app.mu.Lock()
	app.tabs["tab-wake"] = &WorkspaceTab{ID: "tab-wake", Ctrl: stub}
	app.mu.Unlock()

	view, err := app.SendSubagentMessage(sessionPath, ref, "check edge case", "Please also check nil input.")
	if err != nil {
		t.Fatalf("SendSubagentMessage: %v", err)
	}
	if view.Disposition != "resumed_background" || view.JobID != "task-7" || view.ExecutionID != "exec_round_2" || view.MessageID != "msg_wake_1" {
		t.Fatalf("receipt view = %+v, want resumed_background with jobId/executionId/messageId", view)
	}
	if stub.gotRef != ref || stub.gotFrom != subagentmailbox.FromUser || stub.gotSummary != "check edge case" || stub.gotText != "Please also check nil input." {
		t.Fatalf("delegated args = (%q,%q,%q,%q)", stub.gotRef, stub.gotFrom, stub.gotSummary, stub.gotText)
	}
}
