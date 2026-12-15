package main

// tl2245 回归（fork issue #122：默认档 YOLO 会话重启后被恢复成 Autopilot）：
//
//  ① 复现路径：default_tool_approval_mode=yolo 时 createTabEntryWithID 按新
//     会话默认档构造期点亮 Autopilot（task 325 设计内，non-goal 不改）；恢复段
//     reconcile 只有「entry 假+sidecar 真→清」与「entry 真或 sidecar 真→过门」
//     两支，缺「entry 假+sidecar 假→复位」分支，构造期 true 直接存活到 UI，
//     settleRestoredTabSkeleton 启动即 saveTabsLocked 永久化。修复=恢复起点
//     清零 Autopilot* 六字段（已存条目即真值）。既有 fixture 全走 testTab 手工
//     构造（不经过 createTabEntryWithID），构造期不点亮，缺口被掩盖——本文件
//     fixture 用 yolo 默认档配置走真实 restorePersistedTabs 路径补上。
//  ② 同配置下 entry=true 的正路恢复必须照常重新过门点亮：清零是恢复起点，
//     过门支是唯一重燃路径，不得被清零误伤（tl1795 ③' 的 yolo 默认档变体）。

import (
	"context"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
)

// tl2245YoloDefaultConfig 写一份「新会话默认审批档=yolo」的用户配置（issue
// 报告者的设置形态；desktopAutopilotDefaults 护栏伴生默认 Default 已带）。
func tl2245YoloDefaultConfig(t *testing.T) {
	t.Helper()
	cfg := config.Default()
	cfg.Desktop.AutopilotMaxRuntime = "8h"
	cfg.Desktop.DefaultToolApprovalMode = "yolo"
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}
}

// tl2245RestoreApp 起一个隔离的恢复入口 App（与 tl1795 ③ 同构）。
func tl2245RestoreApp(t *testing.T) *App {
	t.Helper()
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	return app
}

// ① 核心：entry 假 + sidecar 假的已存会话，在默认档 yolo 下重启后必须保持
// attended——构造期点亮的 Autopilot 在恢复起点复位（issue 步骤 1-5 落盘形态：
// 用户默认档 yolo、手动切 YOLO、未开 autopilot 档、无 goal-state sidecar）。
func TestTl2245RestoreAttendedEntryStaysAttendedUnderYoloDefault(t *testing.T) {
	isolateDesktopUserDirs(t)
	tl2245YoloDefaultConfig(t)
	app := tl2245RestoreApp(t)

	f := desktopTabsFile{
		ActiveTab: "tl2245-attended",
		Tabs: []desktopTabEntry{{
			ID:               "tl2245-attended",
			Scope:            "global",
			TopicID:          "topic-tl2245-attended",
			ToolApprovalMode: control.ToolApprovalYolo,
			Mode:             tabModeFromAxes(false, true),
			Autopilot:        false,
		}},
	}
	app.restorePersistedTabs(context.Background(), f)
	app.mu.RLock()
	tab := app.tabs["tl2245-attended"]
	app.mu.RUnlock()
	if tab == nil {
		t.Fatal("restored tab missing")
	}

	// 前置自证：该配置形态下构造期确实点亮（缺口存在性；修复不触碰
	// createTabEntryWithID，故修复后此前置仍真）。
	if probe := app.createTabEntryWithID("global", globalTabWorkspaceRoot(), "probe", "tl2245-probe"); !probe.Autopilot {
		t.Fatal("fixture broken: yolo default must light the constructor posture for this regression to be meaningful")
	}

	if tab.Autopilot {
		t.Fatal("attended entry + no sidecar must not restore as unattended: the constructor-lit Autopilot survived restore (tl2245 / fork issue #122)")
	}
	if tab.AutopilotMaxRuntime != 0 || tab.AutopilotApprovalGrace != 0 ||
		tab.AutopilotAskTimeoutEnabled || tab.AutopilotAskWait != 0 ||
		tab.AutopilotAskAutoContinue {
		t.Fatalf("restore must zero all Autopilot* posture fields, got maxRuntime=%v grace=%v askEnabled=%v askWait=%v autoContinue=%v",
			tab.AutopilotMaxRuntime, tab.AutopilotApprovalGrace, tab.AutopilotAskTimeoutEnabled, tab.AutopilotAskWait, tab.AutopilotAskAutoContinue)
	}
	if tab.ToolApprovalMode != control.ToolApprovalYolo {
		t.Fatalf("restored approval = %q, want yolo (the YOLO tier itself must restore untouched)", tab.ToolApprovalMode)
	}

	// 永久化断言：启动路径 settleRestoredTabSkeleton 里的就是 saveTabsLocked
	// ——恢复后再落盘，desktop-tabs.json 不得出现 autopilot:true。
	app.mu.Lock()
	app.saveTabsLocked()
	app.mu.Unlock()
	saved := loadTabsFile()
	if len(saved.Tabs) != 1 {
		t.Fatalf("expected exactly one persisted tab, got %+v", saved.Tabs)
	}
	if saved.Tabs[0].Autopilot {
		t.Fatalf("desktop-tabs.json must not carry autopilot:true after restore, got %+v", saved.Tabs[0])
	}
}

// ② 正路重燃：同配置下 entry=true 的已存会话照常恢复 unattended（过门支用
// 恢复后的 ToolApprovalMode 重新过 gate，清零不得误伤）。
func TestTl2245RestoreEngagedEntryRearmsUnderYoloDefault(t *testing.T) {
	isolateDesktopUserDirs(t)
	tl2245YoloDefaultConfig(t)
	app := tl2245RestoreApp(t)

	f := desktopTabsFile{
		ActiveTab: "tl2245-engaged",
		Tabs: []desktopTabEntry{{
			ID:               "tl2245-engaged",
			Scope:            "global",
			TopicID:          "topic-tl2245-engaged",
			ToolApprovalMode: control.ToolApprovalYolo,
			Mode:             tabModeFromAxes(false, true),
			Autopilot:        true,
		}},
	}
	app.restorePersistedTabs(context.Background(), f)
	app.mu.RLock()
	tab := app.tabs["tl2245-engaged"]
	app.mu.RUnlock()
	if tab == nil {
		t.Fatal("restored tab missing")
	}
	if !tab.Autopilot {
		t.Fatal("a genuinely engaged entry must still restore unattended under the yolo default (zeroing must not over-suppress the re-gate branch)")
	}
	if tab.AutopilotMaxRuntime != 8*time.Hour {
		t.Fatalf("re-armed posture must come from the gated config defaults, got maxRuntime=%v want 8h", tab.AutopilotMaxRuntime)
	}
	if tab.ToolApprovalMode != control.ToolApprovalYolo {
		t.Fatalf("restored approval = %q, want yolo", tab.ToolApprovalMode)
	}
}
