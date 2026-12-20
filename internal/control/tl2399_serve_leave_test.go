package control

// tl2399: the controller half of the serve HTTP leave paths (the probe proved
// all three wire paths red on the mainline tip). Wire-level tests live in
// internal/serve.

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tl2399JoinAutopilot arms the live posture through the tier entry; the
// fixture build must fail loudly, never skip (no silent red-to-green drift).
func tl2399JoinAutopilot(t *testing.T, c *Controller) {
	t.Helper()
	on := AutopilotPosture{MaxRuntime: 8 * time.Hour, ApprovalGrace: 30 * time.Second, AskWait: 20 * time.Second, AskTimeoutEnabled: true, AskAutoContinue: true}
	if _, err := c.ApplyComposerProfileAutopilot(ToolApprovalAsk, "", on); err != nil {
		t.Fatal(err)
	}
	if !c.AutopilotActive() {
		t.Fatal("join failed: posture not armed")
	}
}

func tl2399NewController(t *testing.T) *Controller {
	t.Helper()
	dir := t.TempDir()
	return New(Options{SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"), Label: "test"})
}

// Red-proof converted (probe scenario 2+3): an attended composer-profile
// write leaves autopilot under every approval mode — yolo included (task-595:
// on the tier bar a yolo pick is plain yolo, not an autopilot alias).
func TestTL2399ApplyComposerProfileAttendedLeavesAutopilot(t *testing.T) {
	cases := []struct {
		name     string
		plan     bool
		approval string
	}{
		{"normal+ask", false, ToolApprovalAsk},
		{"normal+auto", false, ToolApprovalAuto},
		{"normal+yolo", false, ToolApprovalYolo},
		{"plan+ask", true, ToolApprovalAsk},
		{"plan+auto", true, ToolApprovalAuto},
		{"plan+yolo", true, ToolApprovalYolo},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := tl2399NewController(t)
			tl2399JoinAutopilot(t, c)
			drained, err := c.ApplyComposerProfile(tc.plan, tc.approval, "")
			if err != nil {
				t.Fatal(err)
			}
			if c.AutopilotActive() {
				t.Errorf("autopilot posture still active after an attended %s write", tc.name)
			}
			if got := c.ToolApprovalMode(); got != tc.approval {
				t.Fatalf("tool approval mode = %q, want %q", got, tc.approval)
			}
			if drained == nil {
				t.Fatal("drained list must stay a non-nil slice for the wire shape")
			}
		})
	}
}

// The shared leave primitive: drops an armed posture, inherits
// ClearAutopilotPosture's ordering contract by delegation.
func TestTL2399LeaveAutopilotIfActiveDropsArmedPosture(t *testing.T) {
	c := tl2399NewController(t)
	tl2399JoinAutopilot(t, c)
	c.LeaveAutopilotIfActive()
	if c.AutopilotActive() {
		t.Fatal("posture survived LeaveAutopilotIfActive")
	}
}

// Argument-shape coverage: nil controller and an attended controller are both
// no-ops (zero new side effects), so callers need no pre-check.
func TestTL2399LeaveAutopilotIfActiveNoopShapes(t *testing.T) {
	// nil receiver must not panic and has nothing to report.
	var nilCtrl *Controller
	nilCtrl.LeaveAutopilotIfActive()
	// Attended controller: the call changes nothing observable.
	c := tl2399NewController(t)
	c.SetToolApprovalMode(ToolApprovalAuto)
	c.SetPlanMode(true)
	c.LeaveAutopilotIfActive()
	if c.AutopilotActive() {
		t.Fatal("attended controller reported an active posture")
	}
	if got := c.ToolApprovalMode(); got != ToolApprovalAuto {
		t.Fatalf("tool approval mode = %q, want untouched auto", got)
	}
	if !c.PlanMode() {
		t.Fatal("noop leave cleared the plan axis")
	}
}

// Guard dual (breaks red if the yolo carve-out is deleted at the controller
// boundary): SetToolApprovalMode is the programmatic-writer primitive — it
// must never drop the posture itself. Heartbeat tasks legitimately pin yolo
// mid-run (keep posture), and the ask half of the HTTP leave lives in the
// serve handler, not here. If a future change wires the leave into this
// body, this test must go red and the change must re-justify the programmatic
// writers instead of silently flipping them.
func TestTL2399SetToolApprovalModeKeepsProgrammaticPosture(t *testing.T) {
	for _, mode := range []string{ToolApprovalYolo, ToolApprovalAsk, ToolApprovalAuto} {
		t.Run(mode, func(t *testing.T) {
			c := tl2399NewController(t)
			tl2399JoinAutopilot(t, c)
			c.SetToolApprovalMode(mode)
			if !c.AutopilotActive() {
				t.Fatalf("posture dropped by the bare programmatic SetToolApprovalMode(%s)", mode)
			}
		})
	}
}

// Transactional discipline: the fallible durable Goal write commits before the
// leave, so a persistence failure leaves the posture AND the approval mode
// untouched (same shape as the tl2382 autopilot-branch test).
func TestTL2399ApplyComposerProfileGoalFailureLeavesPostureAndApproval(t *testing.T) {
	c := tl2399NewController(t)
	if err := c.SetGoalDurable("keep the old goal"); err != nil {
		t.Fatal(err)
	}
	tl2399JoinAutopilot(t, c)
	notDirectory := filepath.Join(c.SessionDir(), "not-a-directory")
	if err := os.WriteFile(notDirectory, []byte("block nested writes"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.goals.setStatePath(filepath.Join(notDirectory, "goal.json"))
	if _, err := c.ApplyComposerProfile(false, ToolApprovalAsk, "replace the goal"); err == nil {
		t.Fatal("ApplyComposerProfile succeeded despite an invalid Goal sidecar parent")
	}
	if !c.AutopilotActive() {
		t.Fatal("failed attended transaction dropped the live posture")
	}
	if got := c.ToolApprovalMode(); got != ToolApprovalYolo {
		t.Fatalf("tool approval mode = %q, want untouched implied yolo", got)
	}
	if got := c.Goal(); got != "keep the old goal" {
		t.Fatalf("goal = %q, want prior value", got)
	}
}

// Argument-shape coverage: on a controller that never joined autopilot, the
// attended-tier profile write behaves exactly as before the fix — plan,
// approval, and goal land, and no posture appears.
func TestTL2399ApplyComposerProfileNoAutopilotUnchanged(t *testing.T) {
	cases := []struct {
		name     string
		plan     bool
		approval string
		goal     string
		wantPlan bool
		wantGoal string
	}{
		{"normal+ask+empty", false, ToolApprovalAsk, "", false, ""},
		{"plan+yolo+goal", true, ToolApprovalYolo, "ship it", false, "ship it"},
		{"goal drops plan", true, ToolApprovalAuto, "with a goal", false, "with a goal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := tl2399NewController(t)
			drained, err := c.ApplyComposerProfile(tc.plan, tc.approval, tc.goal)
			if err != nil {
				t.Fatal(err)
			}
			if c.AutopilotActive() {
				t.Fatalf("posture armed by an attended write on a never-autopilot controller (%s)", tc.name)
			}
			if c.PlanMode() != tc.wantPlan {
				t.Fatalf("plan mode = %v, want %v", c.PlanMode(), tc.wantPlan)
			}
			if got := c.ToolApprovalMode(); got != tc.approval {
				t.Fatalf("tool approval mode = %q, want %q", got, tc.approval)
			}
			if got := c.Goal(); got != tc.wantGoal {
				t.Fatalf("goal = %q, want %q", got, tc.wantGoal)
			}
			if drained == nil {
				t.Fatal("drained list must stay a non-nil slice for the wire shape")
			}
		})
	}
}
