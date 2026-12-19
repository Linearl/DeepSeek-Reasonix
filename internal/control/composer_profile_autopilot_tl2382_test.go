package control

// tl2382: ApplyComposerProfileAutopilot controller-level semantics. The
// transactional discipline mirrors TestApplyComposerProfileIsTransactional…
// (the only fallible mutation — durable Goal state — commits first, so a
// persistence failure leaves the posture and approval axes unchanged).

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTL2382ApplyComposerProfileAutopilotTransactionalGoal(t *testing.T) {
	dir := t.TempDir()
	c := New(Options{SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"), Label: "test"})
	if err := c.SetGoalDurable("keep the old goal"); err != nil {
		t.Fatal(err)
	}
	c.SetPlanMode(true)
	c.SetToolApprovalMode(ToolApprovalAuto)
	notDirectory := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(notDirectory, []byte("block nested writes"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.goals.setStatePath(filepath.Join(notDirectory, "goal.json"))
	posture := AutopilotPosture{MaxRuntime: 8 * time.Hour}
	if _, err := c.ApplyComposerProfileAutopilot(ToolApprovalYolo, "replace the goal", posture); err == nil {
		t.Fatal("ApplyComposerProfileAutopilot succeeded despite an invalid Goal sidecar parent")
	}
	if got := c.Goal(); got != "keep the old goal" {
		t.Fatalf("goal = %q, want prior value", got)
	}
	if !c.PlanMode() {
		t.Fatal("failed autopilot transaction changed plan mode")
	}
	if got := c.ToolApprovalMode(); got != ToolApprovalAuto {
		t.Fatalf("tool approval mode = %q, want untouched auto", got)
	}
	if c.AutopilotActive() {
		t.Fatal("failed autopilot transaction armed the posture")
	}
}

func TestTL2382ApplyComposerProfileAutopilotPostureJoinLeave(t *testing.T) {
	dir := t.TempDir()
	c := New(Options{SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"), Label: "test"})
	c.SetToolApprovalMode(ToolApprovalAsk)
	// Join: preference on → posture armed, approval pinned yolo.
	on := AutopilotPosture{MaxRuntime: 8 * time.Hour, ApprovalGrace: 30 * time.Second, AskWait: 20 * time.Second, AskTimeoutEnabled: true, AskAutoContinue: true}
	drained, err := c.ApplyComposerProfileAutopilot(ToolApprovalAsk, "", on)
	if err != nil {
		t.Fatal(err)
	}
	if !c.AutopilotActive() {
		t.Fatal("posture not armed with a bounded preference")
	}
	if got := c.ToolApprovalMode(); got != ToolApprovalYolo {
		t.Fatalf("tool approval mode = %q, want implied yolo", got)
	}
	if drained == nil {
		t.Fatal("drained list must stay a non-nil empty slice for the wire shape")
	}
	if len(drained) != 0 {
		t.Fatalf("drained = %v, want empty with no pending approvals", drained)
	}
	// Leave: preference off → live posture dropped, approval untouched.
	off := AutopilotPosture{}
	drained, err = c.ApplyComposerProfileAutopilot(ToolApprovalYolo, "", off)
	if err != nil {
		t.Fatal(err)
	}
	if c.AutopilotActive() {
		t.Fatal("posture survived the preference-off fallback")
	}
	if got := c.ToolApprovalMode(); got != ToolApprovalYolo {
		t.Fatalf("tool approval mode = %q, want untouched yolo", got)
	}
	if len(drained) != 0 {
		t.Fatalf("drained = %v, want empty on the fallback leg", drained)
	}
}

func TestTL2382ApplyComposerProfileAutopilotAlreadyYoloNoDrain(t *testing.T) {
	dir := t.TempDir()
	c := New(Options{SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"), Label: "test"})
	c.SetToolApprovalMode(ToolApprovalYolo)
	on := AutopilotPosture{MaxRuntime: 8 * time.Hour}
	drained, err := c.ApplyComposerProfileAutopilot(ToolApprovalYolo, "", on)
	if err != nil {
		t.Fatal(err)
	}
	if !c.AutopilotActive() {
		t.Fatal("posture not armed")
	}
	if drained == nil || len(drained) != 0 {
		t.Fatalf("drained = %v, want empty non-nil (already-yolo never re-drains)", drained)
	}
}
