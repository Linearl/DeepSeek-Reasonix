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
