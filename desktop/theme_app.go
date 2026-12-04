package main

import (
	"net/http"

	"reasonix/desktop/internal/desktop/theme"
)

// theme_app.go 是主题域绑定面薄壳（tl1942 批次A）。主题库/导入导出/激活的
// 实现在 internal/desktop/theme；SetDesktopAppearance（App 绑定方法）以
// applyAppearance 回调注入，文件对话框以 ctx 注入。类型别名保 wails 模型名。

// 绑定面类型别名：主题域类型已下沉 internal/desktop/theme，别名保持
// main 侧签名与 wails 绑定模型名零漂移（tl1942 批次A）。
type (
	ThemePackView       = theme.ThemePackView
	ThemeActiveView     = theme.ThemeActiveView
	ThemeExperienceView = theme.ThemeExperienceView
	ThemeDesktopState   = theme.ThemeDesktopState
	ThemeSaveInput      = theme.ThemeSaveInput
	ThemeImportResult   = theme.ThemeImportResult
)

func (a *App) ListThemePacks() ([]ThemePackView, error) {
	return theme.ListThemePacks(a.SetDesktopAppearance)
}

// GetActiveThemePack returns the currently enabled pack (nil pack when none).
func (a *App) GetActiveThemePack() (ThemeActiveView, error) {
	return theme.GetActiveThemePack(a.SetDesktopAppearance)
}

// GetThemeExperience returns the unified appearance state for overview + gallery.
func (a *App) GetThemeExperience() (ThemeExperienceView, error) {
	return theme.GetThemeExperience(a.SetDesktopAppearance)
}

// ActivateThemePack enables an official, user or plugin theme. Empty id clears
// the pack (same as DisableThemePack). Base style ids are rejected — use
// ActivateBaseStyle. Plugin theme ids (plugin:<plugin>:<theme>) persist in
// full so a later plugin reinstall can restore the theme.
func (a *App) ActivateThemePack(id string) error {
	return theme.ActivateThemePack(a.SetDesktopAppearance, id)
}

// ActivateBaseStyle writes the base color direction and clears any active pack.
// Theme mode (auto/light/dark), fonts and zoom are preserved.
func (a *App) ActivateBaseStyle(style string) error {
	return theme.ActivateBaseStyle(a.SetDesktopAppearance, style)
}

// DisableThemePack clears the active pack and restores the configured base style.
// Theme mode, fonts and zoom are preserved.
func (a *App) DisableThemePack() error {
	return theme.DisableThemePack(a.SetDesktopAppearance)
}

// RestoreGraphiteAppearance disables any pack and sets base style to Graphite.
// Theme mode, fonts and zoom are preserved.
func (a *App) RestoreGraphiteAppearance() error {
	return theme.RestoreGraphiteAppearance(a.SetDesktopAppearance)
}

// ResetThemePack is a compatibility wrapper for older frontends.
// Prefer DisableThemePack or RestoreGraphiteAppearance.
func (a *App) ResetThemePack() error {
	return a.DisableThemePack()
}

// SaveThemePack creates or updates a user theme from the editor payload.
func (a *App) SaveThemePack(input ThemeSaveInput) (ThemePackView, error) {
	return theme.SaveThemePack(a.SetDesktopAppearance, input)
}

// DeleteThemePack removes a user theme. Active theme falls back to none (Graphite path).
func (a *App) DeleteThemePack(id string) error {
	return theme.DeleteThemePack(id)
}

// CopyThemePack duplicates a base, official or user theme into a new user theme id.
func (a *App) CopyThemePack(sourceID, newID, newName string) (ThemePackView, error) {
	return theme.CopyThemePack(sourceID, newID, newName)
}

// ImportThemePack opens a file dialog (or uses sourcePath in tests) and imports a ZIP.
// When replace is false and the id exists, the extract is kept as a pending import
// (NeedsReplace=true) so a subsequent ImportThemePack("", true) publishes without
// re-opening the file dialog. Host paths never leave the Go side.
func (a *App) ImportThemePack(sourcePath string, replace bool) (ThemeImportResult, error) {
	return theme.ImportThemePack(a.ctx, a.SetDesktopAppearance, sourcePath, replace)
}

// ExportThemePack writes the theme to a user-selected destination.
func (a *App) ExportThemePack(id, destPath string) (string, error) {
	return theme.ExportThemePack(a.ctx, id, destPath)
}

// PickThemeBackground opens a native file dialog for a local background image.
// Returns a data URL for the editor preview — never exposes the absolute path.
func (a *App) PickThemeBackground() (string, error) {
	return theme.PickThemeBackground(a.ctx)
}

// themeAssetMiddleware 喂 wails Middleware 选项——**刻意不做成 App 导出方法**
// （tl2009 合并随件）：Wails 会为每个导出 App 方法生成前端绑定，而
// func(http.Handler) http.Handler 不是 JSON 可序列化形态，生成出来的
// ThemeAssetMiddleware():Promise<any> 是前端永远不该调的死绑定，还会触发
// bridge.ts 的 _CheckGenToApp 断言（生成面多出未接线 key 即红）。装配点在
// main.go 直接取包级函数；路由与校验逻辑在 internal/desktop/theme 的
// AssetMiddleware。
func themeAssetMiddleware() func(http.Handler) http.Handler {
	return theme.AssetMiddleware()
}
