package main

// catalog_hooks_wiring.go — 包143 ①catalog 簇随件：session 域服务的宿主面适配器
// （分层归属=装配，D14 允许的两类之一；G 批壳收拢时并入 app.go 装配段）。
//
// catalogHost 把 App 实例能力接到域包端口上：域函数在调用时逐次传入
// （init 时拿不到 App 实例）；本文件只做转发与取数，不含域逻辑。
// 与 ⑤manage 簇的 manageHost（manage 分支）互为独立文件、并存不撞名。
import (
	"reasonix/desktop/internal/desktop/session"
)

// 编译期断言：适配器满足域端口（端口增删方法时此处先红）。
var _ session.CatalogMetadataHost = catalogHost{}

// catalogHost adapts *App to the session package's CatalogMetadataHost port.
type catalogHost struct{ a *App }

// ── topic 标题分册（topic 域不可被 session 包 import——成环）──────────────────

func (h catalogHost) LoadTopicTitles(workspaceRoot string) map[string]string {
	return loadTopicTitles(workspaceRoot)
}

func (h catalogHost) LoadTopicTitleSources(workspaceRoot string) map[string]string {
	return loadTopicTitleSources(workspaceRoot)
}

func (h catalogHost) LoadTopicCreatedAts(workspaceRoot string) map[string]int64 {
	return loadTopicCreatedAts(workspaceRoot)
}

// WorkspaceName is the display fallback for projects saved without a title.
func (h catalogHost) WorkspaceName(root string) string {
	return workspaceName(root)
}
