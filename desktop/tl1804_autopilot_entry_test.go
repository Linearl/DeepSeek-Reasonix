package main

// tl1804 回归（1795 镜像的「建」向）：会话内新参与 autopilot——composer 切上
// autopilot 档——必须把 unattended 姿态立到活控制器上。1795 之前的真实起点
// 是「构建期带 unattended 姿态的控制器」（tl1795PostureTab）；本件的起点是它
// 的镜像：「构建期 attended 的控制器 + 用户切上 autopilot 档」——tab 裸旗
// 已立、活控制器仍是 attended，ask 链走有人值守等待直到下次 rebuild。
//  ① join 落活控制器：SetCollaborationModeForTab("autopilot") 后
//     AutopilotActive()==true（armAutopilotLivePosture 接线生效）；
//  ② 建→清端到端：join 后再切走（595 tier leave），1795 的 drop 在 armed
//     控制器上照常回落——清向语义零回退。

import (
	"context"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
)

// tl1804AttendedTab mirrors the pre-join start state (tl1795PostureTab's
// built-unattended start, mirrored attended), YOLO per the tl1741 default;
// field names follow the current exported WorkspaceTab shape (tl2362 E0).
func tl1804AttendedTab(t *testing.T, app *App, id string) (*WorkspaceTab, *control.Controller) {
	t.Helper()
	ag := control.New(control.Options{
		Label: id,
	})
	tab := &WorkspaceTab{
		ID:                         id,
		Scope:                      "global",
		WorkspaceRoot:              globalTabWorkspaceRoot(),
		Ready:                      true,
		Ctrl:                       ag,
		Mode:                       tabModeFromAxes(false, true),
		DisabledMCP:                map[string]ServerView{},
		ToolApprovalMode:           control.ToolApprovalYolo,
		Autopilot:                  false,
		AutopilotMaxRuntime:        0,
		AutopilotAskTimeoutEnabled: false,
		AutopilotAskWait:           0,
	}
	tab.Sink = newTabSink(tab.ID, app, context.Background())
	app.tabs = map[string]*WorkspaceTab{tab.ID: tab}
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID
	t.Cleanup(func() { ag.Close() })
	return tab, ag
}

// ① 会话内新参与：切上 autopilot 档后活控制器姿态 unattended。
func TestTl1804TierJoinArmsLiveAutopilotPosture(t *testing.T) {
	isolateDesktopUserDirs(t)
	tl1795AutopilotConfig(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, ag := tl1804AttendedTab(t, app, "tl1804-join")
	defer tab.Ctrl.Close()

	// 前置：构建期 attended（真实复现起点，1795PostureTab 的镜像）。
	if ag.AutopilotActive() {
		t.Fatal("precondition failed: the built controller must start attended")
	}
	if tab.Autopilot {
		t.Fatal("precondition failed: tab flag must start disengaged")
	}

	app.SetCollaborationModeForTab(tab.ID, "autopilot")

	if !tab.Autopilot {
		t.Fatal("autopilot tier pick must engage tab.Autopilot")
	}
	if tab.AutopilotMaxRuntime != 8*time.Hour {
		t.Fatalf("tab.maxRuntime after join = %v, want the configured 8h bound", tab.AutopilotMaxRuntime)
	}
	if !ag.AutopilotActive() {
		t.Fatal("autopilot tier join must arm the live controller posture; a stale false leaves the ask chain waiting attended in an unattended session (tl1804)")
	}
}

// ② 建→清端到端：join 后再切走，1795 drop 语义在 armed 控制器上零回退。
func TestTl1804JoinThenLeaveRoundTrip(t *testing.T) {
	isolateDesktopUserDirs(t)
	tl1795AutopilotConfig(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, ag := tl1804AttendedTab(t, app, "tl1804-roundtrip")
	defer tab.Ctrl.Close()

	app.SetCollaborationModeForTab(tab.ID, "autopilot")
	if !ag.AutopilotActive() {
		t.Fatal("precondition failed: the join must arm the live posture first")
	}

	app.SetApprovalTierForTab(tab.ID, control.ToolApprovalYolo)
	if tab.Autopilot {
		t.Fatal("yolo tier pick must clear tab.Autopilot (595)")
	}
	if ag.AutopilotActive() {
		t.Fatal("yolo tier pick must drop the armed live posture (tl1795 drop semantics intact)")
	}
}

// config pref 灰度：preference off 时切 autopilot 档不立姿态（join 向不得
// 绕过 tl1741 无界拒绝——缺 bound 降级为关）。
func TestTl1804TierJoinWithoutBoundStaysAttended(t *testing.T) {
	isolateDesktopUserDirs(t)
	cfg := config.Default()
	// tl2362 E0: Default() already ships the 8h companion bound — only an
	// explicit 0s is a real no-bound input; re-read desktopAutopilotDefaults
	// to prove the degrade-to-off contract (fixture-level, no product change).
	cfg.Desktop.AutopilotMaxRuntime = "0s"
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if on, maxRuntime, _, _, _, _ := desktopAutopilotDefaults(); on || maxRuntime > 0 {
		t.Fatalf("precondition failed: a 0s bound must degrade to off with no effective runtime, got on=%v maxRuntime=%v", on, maxRuntime)
	}
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, ag := tl1804AttendedTab(t, app, "tl1804-nobound")
	defer tab.Ctrl.Close()

	app.SetCollaborationModeForTab(tab.ID, "autopilot")
	if tab.Autopilot {
		t.Fatal("no runtime bound must keep the tier off (unbounded unattended is never implicit)")
	}
	if ag.AutopilotActive() {
		t.Fatal("no runtime bound must never arm the live posture")
	}
}
