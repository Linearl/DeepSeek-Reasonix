package main

import (
	"context"

	"time"

	"reasonix/internal/control"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/sessioncatalog"
)

// Sidebar reads are bound so a starved connection pool or a slow projection

// degrades into a stale page the next revision repairs, instead of a Wails call

// that never returns and a tree that never moves again.

const sessionCatalogReadTimeout = 10 * time.Second

func (a *App) catalogReadContext() (context.Context, context.CancelFunc) {

	return context.WithTimeout(a.bootContext(), sessionCatalogReadTimeout)

}

func catalogRuntimeStatus(activity string, runtimeStatus control.RuntimeStatus) string {

	status := normalizeTopicStatus(activity)

	if runtimeStatus.PendingPrompt {

		return topicStatusWaitingConfirmation

	}

	if runtimeStatus.Running {

		if status == "" || status == topicStatusError || status == topicStatusPaused || status == topicStatusAwaitingDelivery {

			return topicStatusThinking

		}

		return status

	}

	if runtimeStatus.BackgroundJobs > 0 {

		return topicStatusBackgroundJob

	}

	if status == topicStatusError || status == topicStatusPaused || status == topicStatusAwaitingDelivery {

		return status

	}

	return status

}

// ── 包144 tl2077 C3：话题分页装配与运行时投影迁 internal/desktop/session（包144 交付
// 报告 §逐函数去向）。原未导出 App 方法按 D14「未导出不留壳」转根侧包级函数（C2
// syncSessionCatalogMetadata 先例）：既有消费点（binds_history/binds_session/binds_topic/
// runtime_state/留根测试）经包级形态续用，调用点随件补 a 实参。导出 wire 绑定
// （GetTopicSummary/ListProjectTree）留壳单委托；runtime 快照/遮罩类型经
// catalog_shims.go 别名续用（字段随包化导出，构造点随件改写）。──

func applyCatalogFiledIdentity(a *App, snapshots []catalogRuntimeSnapshot) {
	session.ApplyCatalogFiledIdentity(catalogHost{a}, snapshots)
}

func catalogRuntimeOverlays(a *App) (map[string]catalogRuntimeOverlay, map[string]catalogRuntimeOverlay) {
	return session.CatalogRuntimeOverlays(catalogHost{a})
}

func metadataProjectTopics(a *App, scope, workspaceRoot string) []ProjectNode {
	return session.MetadataProjectTopics(catalogHost{a}, loadProjectsFile(), scope, workspaceRoot)
}

func fillNodeModel(a *App, node *ProjectNode) {
	session.FillNodeModel(catalogHost{a}, node)
}

func runtimeOnlyProjectTopics(a *App, scope, workspaceRoot string) []ProjectNode {
	nodes, _ := session.RuntimeOnlyProjectTopicsWithSessions(catalogHost{a}, scope, workspaceRoot)
	return nodes
}

func runtimeProjectTopicNodes(a *App, scope, workspaceRoot string, snapshots []catalogRuntimeSnapshot) ([]ProjectNode, map[string][]string) {
	return session.RuntimeProjectTopicNodes(catalogHost{a}, scope, workspaceRoot, snapshots)
}

func metadataTopicPage(a *App, req ProjectTopicPageRequest) ProjectTopicPage {
	return session.MetadataTopicPage(catalogHost{a}, loadProjectsFile(), req)
}

func projectNodeFromCatalogTopic(a *App, topic sessioncatalog.TopicRecord, topicOverlays, sessionOverlays map[string]catalogRuntimeOverlay, preferred map[string]struct{}) (ProjectNode, bool) {
	return session.ProjectNodeFromCatalogTopic(catalogHost{a}, topic, topicOverlays, sessionOverlays, preferred)
}

func listProjectTopics(a *App, req ProjectTopicPageRequest) (ProjectTopicPage, error) {
	return session.ListProjectTopics(catalogHost{a}, loadProjectsFile(), req)
}

func catalogTopicPage(a *App, catalog *sessioncatalog.Catalog, req ProjectTopicPageRequest) (ProjectTopicPage, error) {
	return session.CatalogTopicPage(catalogHost{a}, catalog, loadProjectsFile(), req)
}

func catalogSessionShellForTopic(a *App, scope, workspaceRoot, topicID string) (string, int64) {
	return session.CatalogSessionShellForTopic(catalogHost{a}, scope, workspaceRoot, topicID)
}

func (a *App) GetTopicSummary(key ProjectTopicKey) (ProjectNode, error) {
	return session.GetTopicSummary(catalogHost{a}, key)
}

func (a *App) GetSessionCatalogStatus() SessionCatalogStatus {

	return a.currentSessionCatalogStatus()

}

// ListProjectTree is the one-release compatibility wrapper. It composes only
// catalog pages and project shells; it never migrates, scans, or decodes a
// session synchronously.
//
// tl1655: the pre-tl1655 metadata fallback that re-appended a bare Global
// folder when the snapshot lacked one is gone — globalFolderNode now builds
// the node unconditionally in GetProjectTreeSnapshot, so this wrapper can no
// longer observe a snapshot without it (one generation point, no drift).
func (a *App) ListProjectTree() []ProjectNode {
	return session.ListProjectTree(catalogHost{a}, loadProjectsFile())
}

func (a *App) catalogSessionPathForTopic(scope, workspaceRoot, topicID string) string {
	path, _ := catalogSessionShellForTopic(a, scope, workspaceRoot, topicID)
	return path
}
