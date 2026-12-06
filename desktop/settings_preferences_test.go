package main

import (
	"testing"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

// Task 262 install-fix: the intake batch landed its config layer while the
// Wails App-method layer was missed — the frontend called into a method that
// did not exist, every call failed at runtime, and the switch clicked without
// ever saving (the installed user's "cannot turn quick commands on" report).
// These interface assertions are compile-time pins: deleting any wrapper below
// fails the build instead of resurfacing as a silently-dead switch. The value
// round trip itself is pinned in internal/config (render tests cover the
// nil-means-on defaults and the explicit off/on saves).
type labIntakeSwitches interface {
	SetExperimentalQuickCommands(bool) error
	SetExperimentalCompactionParallel(bool) error
	SetExperimentalContextBudget(bool) error
	SetExperimentalResearchBudget(bool) error
	SetExperimentalQuestionSearch(bool) error
	SetExperimentalCompletionSummary(bool) error
	// 任务 506: tab-strip adaptive compression (tiered tab width once >8 tabs).
	SetExperimentalTabCompress(bool) error
	// tl2053 B1：SetExperimentalSubagentPanel/Detail/Tps 绑定随「子代理」页
	// 移除退役（恒开，无 setter 可调——interface 行与用例一并撤除）。
	// 任务 651: tab permission indicator three-mode setting (badge | off | background).
	SetTabPermissionIndicator(mode string) error
}

var _ labIntakeSwitches = (*App)(nil)

// 任务 506（铁律 2 第 4/5 段）：App 层 setter 落盘、启动视图与设置视图都
// 必须把保存后的开关值读回来——配置层往返由 internal/config 的 render 测试
// 钉住，这里钉 Wails 暴露面与两个视图映射面。
func TestSetExperimentalTabCompressPersistsAndReadsBack(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{registry: desktopremote.NewRegistry()}

	if err := app.SetExperimentalTabCompress(true); err != nil {
		t.Fatalf("SetExperimentalTabCompress(true): %v", err)
	}
	cfg, err := config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("load saved user config: %v", err)
	}
	if !cfg.Desktop.ExperimentalTabCompress {
		t.Fatal("saved user config must carry experimental_tab_compress = true")
	}
	if boot := app.DesktopStartupSettings(); !boot.ExperimentalTabCompress {
		t.Fatal("DesktopStartupSettings view must read back the saved switch")
	}
	if view := app.Settings(); !view.ExperimentalTabCompress {
		t.Fatal("Settings view must read back the saved switch")
	}

	if err := app.SetExperimentalTabCompress(false); err != nil {
		t.Fatalf("SetExperimentalTabCompress(false): %v", err)
	}
	cfg, err = config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("reload user config after flip off: %v", err)
	}
	if cfg.Desktop.ExperimentalTabCompress {
		t.Fatal("flipping the switch back off must persist (never spring back on)")
	}
}

// 任务 651（铁律 2 三档设置，同 506 形状）：App 层 setter 落盘、启动视图
// 与设置视图都必须把保存后的档位读回来——配置层往返与 legacy 别名由
// internal/config 的 render 测试钉住，这里钉 Wails 暴露面与两个视图映射面。
func TestSetTabPermissionIndicatorPersistsAndReadsBack(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{registry: desktopremote.NewRegistry()}

	if err := app.SetTabPermissionIndicator("background"); err != nil {
		t.Fatalf("SetTabPermissionIndicator(background): %v", err)
	}
	cfg, err := config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("load saved user config: %v", err)
	}
	if cfg.Desktop.TabPermissionIndicator != "background" {
		t.Fatal("saved user config must carry tab_permission_indicator = background")
	}
	if boot := app.DesktopStartupSettings(); boot.TabPermissionIndicator != "background" {
		t.Fatal("DesktopStartupSettings view must read back the saved mode")
	}
	if view := app.Settings(); view.TabPermissionIndicator != "background" {
		t.Fatal("Settings view must read back the saved mode")
	}

	if err := app.SetTabPermissionIndicator("off"); err != nil {
		t.Fatalf("SetTabPermissionIndicator(off): %v", err)
	}
	cfg, err = config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("reload user config after flip off: %v", err)
	}
	if cfg.Desktop.TabPermissionIndicator != "off" {
		t.Fatal("switching to off must persist (never spring back)")
	}
	if boot := app.DesktopStartupSettings(); boot.TabPermissionIndicator != "off" {
		t.Fatal("DesktopStartupSettings view must read back off")
	}

	if err := app.SetTabPermissionIndicator("badge"); err != nil {
		t.Fatalf("SetTabPermissionIndicator(badge): %v", err)
	}
	if view := app.Settings(); view.TabPermissionIndicator != "badge" {
		t.Fatal("Settings view must read back badge (the default tier)")
	}

	if err := app.SetTabPermissionIndicator("hue"); err == nil {
		t.Fatal("an unknown mode must be rejected by the setter")
	}
}

// 任务 705（铁律 2 双态开关，759 补钉）：App 层 setter 落盘、启动视图与设置
// 视图都必须把保存后的开关值读回来。705 落地时只映射了启动视图——设置面板
// 读 Settings() 拿到 Go 零值，开关在 config=true、折叠功能已生效的情况下仍
// 永远显示「关」（81/123 两视图教训重演，用户可感知缺陷 task 759）。
func TestSetExperimentalSessionCollabAutoFoldPersistsAndReadsBack(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{registry: desktopremote.NewRegistry()}

	if err := app.SetExperimentalSessionCollabAutoFold(true); err != nil {
		t.Fatalf("SetExperimentalSessionCollabAutoFold(true): %v", err)
	}
	cfg, err := config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("load saved user config: %v", err)
	}
	if !cfg.Desktop.ExperimentalSessionCollabAutoFold {
		t.Fatal("saved user config must carry experimental_session_collab_auto_fold = true")
	}
	if boot := app.DesktopStartupSettings(); !boot.ExperimentalSessionCollabAutoFold {
		t.Fatal("DesktopStartupSettings view must read back the saved switch")
	}
	if view := app.Settings(); !view.ExperimentalSessionCollabAutoFold {
		t.Fatal("Settings view must read back the saved switch (panel value source)")
	}

	if err := app.SetExperimentalSessionCollabAutoFold(false); err != nil {
		t.Fatalf("SetExperimentalSessionCollabAutoFold(false): %v", err)
	}
	cfg, err = config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("reload user config after flip off: %v", err)
	}
	if cfg.Desktop.ExperimentalSessionCollabAutoFold {
		t.Fatal("flipping the switch back off must persist (never spring back on)")
	}
}

// tl2053 B1（用户图4「相当于常开」）：App 层 SetExperimentalSubagentDetail/
// Panel/Tps 绑定随页移除退役——labIntakeSwitches interface 行撤除即编译面
// 退役证据（重加绑定而无 App 方法即红）；配置层掉行由 internal/config 的
// retired 测试钉住（Undecoded + 保存掉行）。
