package main

import (
	"testing"

	"reasonix/internal/config"
)

// tl2596 — 改写风格的桌面绑定面：
//  ① 启动快照与全量设置双视图 readback（81/123 两视图纪律——缺任一侧，
//     设置面单选显示就会读到零值）；
//  ② 改写路径请求时现读已保存配置（resolveDraftRewriteStyle），缺省/非法
//     值/读不到一律折回默认（不因偏好读取失败把改写变成错误）；
//  ③ App.SetExperimentalDraftRewriteStyle 走 config-only 保存，非法值拒绝
//     且不改已存值。

func writeDraftRewriteStyleForTest(t *testing.T, style string) {
	t.Helper()
	userCfg := config.LoadForEdit(config.UserConfigPath())
	userCfg.Agent.ExperimentalDraftRewriteStyle = style
	if err := userCfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save user config: %v", err)
	}
}

func TestDesktopStartupSettingsCarriesDraftRewriteStyle(t *testing.T) {
	isolateDesktopUserDirs(t)
	writeDraftRewriteStyleForTest(t, config.DraftRewriteStylePeterSteinberger)

	got := NewApp().DesktopStartupSettings()
	if got.ExperimentalDraftRewriteStyle != config.DraftRewriteStylePeterSteinberger {
		t.Fatalf("DesktopStartupSettings.ExperimentalDraftRewriteStyle = %q, want %q (boot snapshot must carry the tl2596 radio readback)", got.ExperimentalDraftRewriteStyle, config.DraftRewriteStylePeterSteinberger)
	}
}

// 全量设置视图同字段（双视图第二侧）：单选行从这份快照取显示值。
func TestSettingsViewCarriesDraftRewriteStyle(t *testing.T) {
	isolateDesktopUserDirs(t)
	writeDraftRewriteStyleForTest(t, config.DraftRewriteStyleMattPocock)

	got := NewApp().Settings()
	if got.ExperimentalDraftRewriteStyle != config.DraftRewriteStyleMattPocock {
		t.Fatalf("Settings().ExperimentalDraftRewriteStyle = %q, want %q (full settings view must carry the tl2596 radio readback)", got.ExperimentalDraftRewriteStyle, config.DraftRewriteStyleMattPocock)
	}
}

// 默认配置双视图读回空串（新装/缺省=默认行为，不误报非默认风格）。
func TestDesktopSettingsDefaultDraftRewriteStyleEmpty(t *testing.T) {
	isolateDesktopUserDirs(t)
	writeDraftRewriteStyleForTest(t, "")

	app := NewApp()
	if got := app.DesktopStartupSettings().ExperimentalDraftRewriteStyle; got != "" {
		t.Fatalf("startup snapshot default style = %q, want empty", got)
	}
	if got := app.Settings().ExperimentalDraftRewriteStyle; got != "" {
		t.Fatalf("settings view default style = %q, want empty", got)
	}
}

// 改写路径现读面：合法值原样返回；手写非法值（绕过 setter 直写配置文件）
// 归一回空串（默认行为）；字段缺省同样空串。
func TestResolveDraftRewriteStyleNormalizesAtReadTime(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()

	writeDraftRewriteStyleForTest(t, config.DraftRewriteStyleLaurenTan)
	if got := app.resolveDraftRewriteStyle(); got != config.DraftRewriteStyleLaurenTan {
		t.Fatalf("resolveDraftRewriteStyle = %q, want lauren_tan", got)
	}

	// 手写垃圾值：读侧归一回默认（任务书：非法值回退默认）。
	writeDraftRewriteStyleForTest(t, "garry_tan")
	if got := app.resolveDraftRewriteStyle(); got != "" {
		t.Fatalf("resolveDraftRewriteStyle on a hand-edited unknown value = %q, want empty default", got)
	}
}

// App 绑定面：合法值保存成功并落盘；非法值报错且已存值不变。
func TestSetExperimentalDraftRewriteStyleBinding(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()

	if err := app.SetExperimentalDraftRewriteStyle(config.DraftRewriteStyleMattPocock); err != nil {
		t.Fatalf("SetExperimentalDraftRewriteStyle(matt_pocock): %v", err)
	}
	reloaded := config.LoadForEdit(config.UserConfigPath())
	if reloaded.Agent.ExperimentalDraftRewriteStyle != config.DraftRewriteStyleMattPocock {
		t.Fatalf("saved style = %q, want matt_pocock", reloaded.Agent.ExperimentalDraftRewriteStyle)
	}

	if err := app.SetExperimentalDraftRewriteStyle("garry_tan"); err == nil {
		t.Fatal("unknown style must be rejected at the binding")
	}
	reloaded = config.LoadForEdit(config.UserConfigPath())
	if reloaded.Agent.ExperimentalDraftRewriteStyle != config.DraftRewriteStyleMattPocock {
		t.Fatalf("a rejected style must not overwrite the saved value, got %q", reloaded.Agent.ExperimentalDraftRewriteStyle)
	}
}
