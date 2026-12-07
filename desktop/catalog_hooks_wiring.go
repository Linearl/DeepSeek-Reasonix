package main

// catalog_hooks_wiring.go — 包143 ①catalog 簇随件 + 包144 tl2077 扩展：session 域
// 服务的宿主面适配器（分层归属=装配，D14 允许的两类之一；G 批壳收拢时并入 app.go
// 装配段）。
//
// catalogHost 把 App 实例能力接到域包端口上：域函数在调用时逐次传入
// （init 时拿不到 App 实例）；本文件只做转发与取数，不含域逻辑。
// 与 ⑤manage 簇的 manageHost（manage 分支）互为独立文件、并存不撞名。
//
// 包144 端口实读定版：CatalogMetadataHost 4 方法（C2）+ CatalogViewHost 21 方法
// （tl2077；接力书估 ~12 的偏差逐条见包144 交付报告）。
import (
	"context"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/sessioncatalog"
)

// 编译期断言：适配器满足域端口（端口增删方法时此处先红）。
var (
	_ session.CatalogMetadataHost = catalogHost{}
	_ session.CatalogViewHost     = catalogHost{}
)

// catalogHost adapts *App to the session package's catalog host ports.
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

// ── 包144 tl2077：CatalogViewHost 视图装配面（实读定版 17+4，逐方法实读出处见
// 交付报告；锁内取数留根——适配器只转发，不在装配层取锁）───────────────────

func (h catalogHost) BootContext() context.Context {
	return h.a.bootContext()
}

func (h catalogHost) CatalogReadContext() (context.Context, context.CancelFunc) {
	return h.a.catalogReadContext()
}

func (h catalogHost) Catalog() *sessioncatalog.Catalog {
	if h.a == nil {
		return nil
	}
	return h.a.sessionCatalog.Load()
}

func (h catalogHost) CatalogRuntimeSnapshots() []session.CatalogRuntimeSnapshot {
	return h.a.catalogRuntimeSnapshots()
}

func (h catalogHost) LocalizedTopicTitle(title, source string) string {
	return h.a.localizedTopicTitle(title, source)
}

func (h catalogHost) CollabSessionInfo(contactID string) (string, string, bool) {
	return h.a.collabSessionInfo(contactID)
}

func (h catalogHost) LiveSessionPathForTopic(scope, workspaceRoot, topicID string) string {
	return h.a.liveSessionPathForTopic(scope, workspaceRoot, topicID)
}

func (h catalogHost) SessionDisplayLabelForPath(sessionPath, topicLabel string) string {
	return sessionDisplayLabelForPath(h.a, sessionPath, topicLabel)
}

func (h catalogHost) SessionRuntimeKey(path string) string {
	return sessionRuntimeKey(path)
}

func (h catalogHost) CatalogControllerStatus(ctrl control.SessionAPI, activity string) (string, bool) {
	return catalogControllerStatus(ctrl, activity)
}

func (h catalogHost) CatalogStateStatus(state event.RuntimeStateSnapshot, activity string) (string, bool) {
	return catalogStateStatus(state, activity)
}

func (h catalogHost) RemoteProjectNodes() ([]tabcore.ProjectNode, error) {
	return h.a.remoteProjectNodes()
}

func (h catalogHost) SessionCatalogTargets() []sessioncatalog.DirectoryTarget {
	return h.a.sessionCatalogTargets()
}

func (h catalogHost) CurrentSessionCatalogStatus() session.SessionCatalogStatus {
	return h.a.currentSessionCatalogStatus()
}

func (h catalogHost) CatalogIndexingDone(status session.SessionCatalogStatus) bool {
	return h.a.catalogIndexingDone(status)
}

func (h catalogHost) GlobalWorkspaceRoot() string {
	return globalWorkspaceRoot()
}

func (h catalogHost) ListProjectTopics(req session.ProjectTopicPageRequest) (session.ProjectTopicPage, error) {
	return h.a.ListProjectTopics(req)
}
