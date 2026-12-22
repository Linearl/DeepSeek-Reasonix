package main

// tl2362 E1 六项运行设置传播对照：六项固定顺序 Autopilot / AutopilotMaxRuntime /
// AutopilotApprovalGrace / AutopilotAskTimeoutEnabled / AutopilotAskWait /
// AutopilotAskAutoContinue（task-544：提问已有答复、随后回合异常停止时额外续跑
// 一次；不决定超时选哪个答案、不授予高危权限）。先证明哪些状态丢失，再做受限
// 修复（E2）——不按「发现漏字段一律补 true」执行。
//  各用例的预期值与实际读取面分开写死（测试自己的六元组），预期和实际不共用
//  同一复制函数。时长取互不相同值以便肉眼与断言都能区分来源。

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/store"
)

// tl2362Six is the test-owned expectation tuple for the six runtime settings.
type tl2362Six struct {
	On                 bool
	MaxRuntime         time.Duration
	Grace              time.Duration
	AskTimeoutEnabled  bool
	AskWait            time.Duration
	AskAutoContinue    bool
}

// tl2362DistinctSix is the fixture payload: values chosen pairwise distinct so
// a copied-from-the-wrong-source field cannot masquerade as the right one.
var tl2362DistinctSix = tl2362Six{
	On:                true,
	MaxRuntime:        7*time.Hour + 31*time.Minute,
	Grace:             3*time.Minute + 21*time.Second,
	AskTimeoutEnabled: true,
	AskWait:           23 * time.Second,
	AskAutoContinue:   true,
}

// tl2362SixFieldConfig saves the [desktop] preferences the six-field fixture
// reads back through desktopAutopilotDefaults: a positive bound plus both ask
// sub-options on (wait 23s, auto-continue on).
func tl2362SixFieldConfig(t *testing.T) {
	t.Helper()
	cfg := config.Default()
	cfg.Desktop.AutopilotMaxRuntime = "7h31m"
	cfg.Desktop.AutopilotApprovalGrace = "3m21s"
	cfg.Desktop.ExperimentalAutopilotAskTimeout = true
	cfg.Desktop.AutopilotAskWaitSeconds = 23
	cfg.Desktop.ExperimentalAutopilotAskAutoContinue = true
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if on, maxRuntime, grace, askEnabled, askWait, askAutoContinue := desktopAutopilotDefaults(); !on || maxRuntime != tl2362DistinctSix.MaxRuntime || grace != tl2362DistinctSix.Grace || !askEnabled || askWait != tl2362DistinctSix.AskWait || !askAutoContinue {
		t.Fatalf("precondition failed: six-field preferences did not read back: on=%v max=%v grace=%v askEnabled=%v wait=%v autoContinue=%v", on, maxRuntime, grace, askEnabled, askWait, askAutoContinue)
	}
}

// tl2362SixValueTab builds a live tab whose six runtime settings carry the
// pairwise-distinct fixture values (unattended controller per tl1795PostureTab).
func tl2362SixValueTab(t *testing.T, app *App, id string) (*WorkspaceTab, *control.Controller) {
	t.Helper()
	ag := control.New(control.Options{
		Label:                      id,
		Autopilot:                  tl2362DistinctSix.On,
		AutopilotMaxRuntime:        tl2362DistinctSix.MaxRuntime,
		AutopilotApprovalGrace:     tl2362DistinctSix.Grace,
		AutopilotAskTimeoutEnabled: tl2362DistinctSix.AskTimeoutEnabled,
		AutopilotAskWait:           tl2362DistinctSix.AskWait,
		AutopilotAskAutoContinue:   tl2362DistinctSix.AskAutoContinue,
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
		Autopilot:                  tl2362DistinctSix.On,
		AutopilotMaxRuntime:        tl2362DistinctSix.MaxRuntime,
		AutopilotApprovalGrace:     tl2362DistinctSix.Grace,
		AutopilotAskTimeoutEnabled: tl2362DistinctSix.AskTimeoutEnabled,
		AutopilotAskWait:           tl2362DistinctSix.AskWait,
		AutopilotAskAutoContinue:   tl2362DistinctSix.AskAutoContinue,
	}
	tab.Sink = newTabSink(tab.ID, app, context.Background())
	app.tabs = map[string]*WorkspaceTab{tab.ID: tab}
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID
	t.Cleanup(func() { ag.Close() })
	return tab, ag
}

// tl2362AssertTabSix compares a tab's six runtime settings field-by-field.
func tl2362AssertTabSix(t *testing.T, tab *WorkspaceTab, want tl2362Six, what string) {
	t.Helper()
	got := tl2362Six{tab.Autopilot, tab.AutopilotMaxRuntime, tab.AutopilotApprovalGrace, tab.AutopilotAskTimeoutEnabled, tab.AutopilotAskWait, tab.AutopilotAskAutoContinue}
	if got != want {
		t.Fatalf("%s: six runtime settings drifted — got %+v, want %+v", what, got, want)
	}
}

// ── 快照往返 ─────────────────────────────────────────────────────────────────

// ① snapshotTabRuntimeLocked 声明 TabRuntimeSnapshot 有第六项，构造漏传：
// 快照往返后 AskAutoContinue 恒为 false，其余五项照常（对照证明坏点只有一处）。
func TestRuntimeSettings2362SnapshotRoundTripCarriesSixFields(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, _ := tl2362SixValueTab(t, app, "tl2362-snap")

	snap := snapshotTabRuntimeLocked(tab)
	got := tl2362Six{snap.Autopilot, snap.AutopilotMaxRuntime, snap.AutopilotApprovalGrace, snap.AutopilotAskTimeoutEnabled, snap.AutopilotAskWait, snap.AutopilotAskAutoContinue}
	if got != tl2362DistinctSix {
		t.Fatalf("snapshot round trip dropped runtime settings — got %+v, want %+v (the ask auto-continue switch must travel with the snapshot like the five fields before it)", got, tl2362DistinctSix)
	}
}

// ── 协作模式切换（dim-2 不动第一轴）─────────────────────────────────────────

// ② plan/goal/normal 切换在相同自动驾驶与审批状态下必须原样保持六项：前五项
// 从 tab 播种（task-465 两轴矩阵），第六项局部变量零值声明导致非 autopilot 分支
// 把已开启的续跑开关写回 false。退出类动作（tier leave 清零）不属本路径，
// 已由 tl1804 roundtrip 单独看守。
func TestRuntimeSettings2362CollabModeSwitchKeepsSixFields(t *testing.T) {
	isolateDesktopUserDirs(t)
	tl2362SixFieldConfig(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, _ := tl2362SixValueTab(t, app, "tl2362-modes")
	if !tab.Autopilot {
		t.Fatal("precondition failed: fixture tab must start engaged")
	}

	for _, mode := range []string{"plan", "goal", "normal"} {
		app.SetCollaborationModeForTab(tab.ID, mode)
		tl2362AssertTabSix(t, tab, tl2362DistinctSix, "SetCollaborationModeForTab("+mode+") on an engaged tab")
	}
}

// ── effort 回退重建（装配面）────────────────────────────────────────────────

// ③ NewEffortBootOptions 只装配了前五项：同强度热切换不重建（原控制器不变），
// 但强制回退重建走这份 Options，第六项缺失使替换控制器把续跑开关落回 false。
func TestRuntimeSettings2362EffortBootOptionsCarrySixFields(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, _ := tl2362SixValueTab(t, app, "tl2362-effort")
	snap := snapshotTabRuntimeLocked(tab)

	h := effortSwitchHost{effortFetchHost{app}}
	opts := h.NewEffortBootOptions(tab, snap, "official-ds/deepseek-v4-pro", "low", nil, nil)
	got := tl2362Six{opts.Autopilot, opts.MaxRuntime, opts.AutopilotApprovalGrace, opts.AutopilotAskTimeoutEnabled, opts.AutopilotAskWait, opts.AutopilotAskAutoContinue}
	if got != tl2362DistinctSix {
		t.Fatalf("effort rebuild boot options dropped runtime settings — got %+v, want %+v (the rebuild must reassemble the six settings from the tab, not from zero)", got, tl2362DistinctSix)
	}
}

// ── 清空会话重建（装配面）───────────────────────────────────────────────────

// ④ clearSessionBuildOptions 从运行快照装配：接收端写了第六项，但快照源头
// （①）漏传使其恒为 false——同一根因经清空重建路径落到替换控制器。
func TestRuntimeSettings2362ClearSessionOptionsCarrySixFields(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, _ := tl2362SixValueTab(t, app, "tl2362-clear")
	snap := snapshotTabRuntimeLocked(tab)

	opts := app.clearSessionBuildOptions(tab, snap, newTabSink(tab.ID, app, context.Background()), nil)
	got := tl2362Six{opts.Autopilot, opts.MaxRuntime, opts.AutopilotApprovalGrace, opts.AutopilotAskTimeoutEnabled, opts.AutopilotAskWait, opts.AutopilotAskAutoContinue}
	if got != tl2362DistinctSix {
		t.Fatalf("clear-session rebuild boot options dropped runtime settings — got %+v, want %+v (receiver writes the sixth field; the loss comes from the snapshot source)", got, tl2362DistinctSix)
	}
}

// ── 重绑装配（接收端正对照）─────────────────────────────────────────────────

// ⑤ rebindCandidateBuildOptions 的接收端已把第六项随前五项从 source 装配：
// 用测试手工构造的六项快照证明接收面无缺口——①修好后重绑/接管路径随之全绿。
// 跨审批（源开启而目标审批不满足）的策略面由 gateRestoredAutopilotDefaults
// 把守，本用例只钉装配语义。
func TestRuntimeSettings2362RebindOptionsCarrySixFieldsFromSource(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, _ := tl2362SixValueTab(t, app, "tl2362-rebind")
	root := t.TempDir()
	dir := filepath.Join(root, "session")

	source := tabRuntimeSnapshot{
		Ctrl:                       tab.Ctrl,
		Sink:                       tab.Sink,
		Label:                      tab.Label,
		Ready:                      tab.Ready,
		Scope:                      tab.Scope,
		WorkspaceRoot:              root,
		Model:                      tab.Model,
		Mode:                       tab.Mode,
		ToolApprovalMode:           tab.ToolApprovalMode,
		Autopilot:                  tl2362DistinctSix.On,
		AutopilotMaxRuntime:        tl2362DistinctSix.MaxRuntime,
		AutopilotApprovalGrace:     tl2362DistinctSix.Grace,
		AutopilotAskTimeoutEnabled: tl2362DistinctSix.AskTimeoutEnabled,
		AutopilotAskWait:           tl2362DistinctSix.AskWait,
		AutopilotAskAutoContinue:   tl2362DistinctSix.AskAutoContinue,
	}
	opts := app.rebindCandidateBuildOptions(tab, source, tab.Model, root, dir, tab.Sink, config.Default(), nil, normalizedTabRuntime{}, "")
	got := tl2362Six{opts.Autopilot, opts.MaxRuntime, opts.AutopilotApprovalGrace, opts.AutopilotAskTimeoutEnabled, opts.AutopilotAskWait, opts.AutopilotAskAutoContinue}
	if got != tl2362DistinctSix {
		t.Fatalf("rebind boot options must assemble all six runtime settings from the source snapshot — got %+v, want %+v", got, tl2362DistinctSix)
	}
}

// ── 重启恢复（偏好重燃正对照 + 关闭对照）───────────────────────────────────

// ⑥ 恢复起点清零六项（tl2245）后，只有原已启用且偏好满足时按当前偏好重燃：
// entry=true+sidecar=true 且六项偏好开 → 恢复后六项=偏好值（含 AskAutoContinue）；
// 偏好 bound=0s 的关闭对照 → 六项全零不复活（防止默认 false 掩盖错误）。
func TestRuntimeSettings2362RestoreReappliesPreferenceSixFields(t *testing.T) {
	isolateDesktopUserDirs(t)
	tl2362SixFieldConfig(t)

	sessionPath := filepath.Join(t.TempDir(), "session-tl2362.jsonl")
	_ = tabSessionGoalStateFixture(t, sessionPath, true)
	t.Cleanup(func() { _ = os.Remove(store.SessionGoalState(sessionPath)) })

	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	f := desktopTabsFile{
		ActiveTab: "tl2362-restore",
		Tabs: []desktopTabEntry{{
			ID:               "tl2362-restore",
			Scope:            "global",
			TopicID:          "topic-tl2362-restore",
			ToolApprovalMode: control.ToolApprovalYolo,
			Mode:             tabModeFromAxes(false, true),
			SessionPath:      sessionPath,
			Autopilot:        true,
		}},
	}
	app.restorePersistedTabs(context.Background(), f)
	app.mu.RLock()
	tab := app.tabs["tl2362-restore"]
	app.mu.RUnlock()
	if tab == nil {
		t.Fatal("restored tab missing")
	}
	tl2362AssertTabSix(t, tab, tl2362DistinctSix, "restore with engaged entry+sidecar and six-field preferences")
}

func TestRuntimeSettings2362RestoreClosedPreferenceStaysCleared(t *testing.T) {
	isolateDesktopUserDirs(t)
	cfg := config.Default()
	cfg.Desktop.AutopilotMaxRuntime = "0s"
	cfg.Desktop.ExperimentalAutopilotAskTimeout = true
	cfg.Desktop.AutopilotAskWaitSeconds = 23
	cfg.Desktop.ExperimentalAutopilotAskAutoContinue = true
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if on, _, _, _, _, _ := desktopAutopilotDefaults(); on {
		t.Fatal("precondition failed: a 0s bound must degrade the preference to off")
	}

	sessionPath := filepath.Join(t.TempDir(), "session-tl2362-closed.jsonl")
	_ = tabSessionGoalStateFixture(t, sessionPath, true)
	t.Cleanup(func() { _ = os.Remove(store.SessionGoalState(sessionPath)) })

	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	f := desktopTabsFile{
		ActiveTab: "tl2362-closed",
		Tabs: []desktopTabEntry{{
			ID:               "tl2362-closed",
			Scope:            "global",
			TopicID:          "topic-tl2362-closed",
			ToolApprovalMode: control.ToolApprovalYolo,
			Mode:             tabModeFromAxes(false, true),
			SessionPath:      sessionPath,
			Autopilot:        true,
		}},
	}
	app.restorePersistedTabs(context.Background(), f)
	app.mu.RLock()
	tab := app.tabs["tl2362-closed"]
	app.mu.RUnlock()
	if tab == nil {
		t.Fatal("restored tab missing")
	}
	tl2362AssertTabSix(t, tab, tl2362Six{}, "restore with a closed preference must not resurrect any of the six settings")
}

// ── 关闭对照（E2.3：开关关闭仍须全部通过）───────────────────────────────────

// ⑦ 续跑开关关闭时，快照与两条重建装配面都不得意外开启其余设置——修复是把
// tab 的真值随前五项传播，不是「一律补 true」：关态输入必须原样传播为关。
func TestRuntimeSettings2362ClosedSwitchStaysClosedAcrossAssembly(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab, _ := tl2362SixValueTab(t, app, "tl2362-closed-assembly")
	tab.AutopilotAskAutoContinue = false
	want := tl2362DistinctSix
	want.AskAutoContinue = false

	snap := snapshotTabRuntimeLocked(tab)
	if snap.AutopilotAskAutoContinue {
		t.Fatal("closed auto-continue must not be re-enabled by the runtime snapshot")
	}
	h := effortSwitchHost{effortFetchHost{app}}
	effortOpts := h.NewEffortBootOptions(tab, snap, "official-ds/deepseek-v4-pro", "low", nil, nil)
	gotEffort := tl2362Six{effortOpts.Autopilot, effortOpts.MaxRuntime, effortOpts.AutopilotApprovalGrace, effortOpts.AutopilotAskTimeoutEnabled, effortOpts.AutopilotAskWait, effortOpts.AutopilotAskAutoContinue}
	if gotEffort != want {
		t.Fatalf("closed-switch effort assembly drifted — got %+v, want %+v", gotEffort, want)
	}
	clearOpts := app.clearSessionBuildOptions(tab, snap, newTabSink(tab.ID, app, context.Background()), nil)
	gotClear := tl2362Six{clearOpts.Autopilot, clearOpts.MaxRuntime, clearOpts.AutopilotApprovalGrace, clearOpts.AutopilotAskTimeoutEnabled, clearOpts.AutopilotAskWait, clearOpts.AutopilotAskAutoContinue}
	if gotClear != want {
		t.Fatalf("closed-switch clear-session assembly drifted — got %+v, want %+v", gotClear, want)
	}
}

// ── effort 回退重建整链（E2：等待真实控制器替换）────────────────────────────

// ⑧ 快路径 decline 的 effort 切换走后台回退重建（tl1388）：等待真实控制器
// 替换完成后，六项设置保持、替换控制器仍带 unattended 姿态。参照
// async_effort_rebuild_test.go 的 settle 轮询，不用固定睡眠冒充完成。
func TestRuntimeSettings2362EffortFallbackRebuildKeepsSixFieldsAndPosture(t *testing.T) {
	asyncEffortTestConfig(t)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	dir := config.SessionDir()
	tab, oldCtrl := asyncEffortTab(t, app, dir, func(string) {})
	tab.Autopilot = tl2362DistinctSix.On
	tab.AutopilotMaxRuntime = tl2362DistinctSix.MaxRuntime
	tab.AutopilotApprovalGrace = tl2362DistinctSix.Grace
	tab.AutopilotAskTimeoutEnabled = tl2362DistinctSix.AskTimeoutEnabled
	tab.AutopilotAskWait = tl2362DistinctSix.AskWait
	tab.AutopilotAskAutoContinue = tl2362DistinctSix.AskAutoContinue

	if err := app.SetEffortForTab(tab.ID, "low"); err != nil {
		t.Fatalf("declined effort switch returned an error: %v", err)
	}
	waitForEffortSettled(t, app, tab.ID)

	if tab.Ctrl == oldCtrl {
		t.Fatal("the fallback rebuild must replace the controller for the six settings to travel at all")
	}
	tl2362AssertTabSix(t, tab, tl2362DistinctSix, "after the effort fallback rebuild")
	live, ok := tab.Ctrl.(*control.Controller)
	if !ok || !live.AutopilotActive() {
		t.Fatal("the replacement controller must carry the unattended posture the tab reassembled (options.Autopilot + positive bound)")
	}
}
