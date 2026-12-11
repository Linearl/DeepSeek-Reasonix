package control

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

// TestRouteSuggestsGroupAlwaysOn (task 955; tl2179 开关退役常开钉)：the route
// catalog always carries the group directory rows — a trigger hit renders a
// group suggestion in the transient block without any switch wiring (the
// former SetCapabilityGroups(true) call is gone with the switch).
func TestRouteSuggestsGroupAlwaysOn(t *testing.T) {
	runner := &capabilityRecordingRunner{}
	reg := tool.NewRegistry()
	// rename_session is a session-group member (951 appendix A); registered
	// so the group row counts it as a live member.
	reg.Add(capabilityTestTool{name: "rename_session"})

	c := New(Options{Runner: runner, Registry: reg})
	if err := c.Run(context.Background(), "帮我建个任务卡记录这次派单"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(runner.input, "tool:group/session") {
		t.Fatalf("route block must suggest the session group for a trigger hit:\n%s", runner.input)
	}
	if !strings.Contains(runner.input, "inspect") {
		t.Fatalf("group suggestion must point at the group card inspect path:\n%s", runner.input)
	}
}
