package main

// catalog_shims.go — 包143 ①catalog 簇根侧薄壳垫片（独立文件：与 tl2011 线专属的
// session_shims.go 隔离，避免合并撞车；形态同 ⑤ 簇的 manage_shims.go）。
//
// 簇内实现迁 internal/desktop/session 后，main 侧既有消费点（含留根测试）经同名
// 别名/垫片零改动续用；G 批壳收拢时随消费点迁走后删除。
// wire 类型的别名使 wails 生成物的 TS 类型命名空间由 main 变 session——方法集、参数与
// 运行时 App.js 恒等（包143 ⑤ 簇交付报告 §6 记录更正）。
import (
	"context"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/sessioncatalog"
)

// ── C1a：线类型别名（迁自根 session_catalog.go；字段与 json tag 逐字搬运）──

type SessionCatalogStatus = session.SessionCatalogStatus
type ProjectTreeSnapshot = session.ProjectTreeSnapshot
type ProjectTopicPageRequest = session.ProjectTopicPageRequest
type ProjectTopicKey = session.ProjectTopicKey
type ProjectTopicPage = session.ProjectTopicPage
type ProjectTreeChangedV2 = session.ProjectTreeChangedV2
type ProjectRuntimeTopic = session.ProjectRuntimeTopic
type ProjectTreeRuntimeSnapshot = session.ProjectTreeRuntimeSnapshot

// ── C1a：常量与纯函数垫片（消费：session_catalog.go / lifecycle / rebuild /
// app_session_files.go / tabs.go / topic_archive.go / shutdown.go /
// project_tree_reload.go / app_modes.go / fork_tab.go / session_collab.go /
// session_heads.go / session_lease_handoff.go / recovery 两件 / 留根测试）──

const (
	sessionCatalogMetadataSyncTimeout       = session.SessionCatalogMetadataSyncTimeout
	topicRenameCatalogSyncTimeout           = session.TopicRenameCatalogSyncTimeout
	desktopSessionCatalogPersistObserverKey = session.DesktopSessionCatalogPersistObserverKey
)

func sessionCatalogStatus(status sessioncatalog.Status) SessionCatalogStatus {
	return session.SessionCatalogStatusView(status)
}

func waitChannelBefore(done <-chan struct{}, deadline time.Time) bool {
	return session.WaitChannelBefore(done, deadline)
}

func listCatalogSessionsForDirectory(ctx context.Context, catalog *sessioncatalog.Catalog,
	target sessioncatalog.DirectoryTarget, directory string) ([]sessioncatalog.SessionRecord, error) {
	return session.ListCatalogSessionsForDirectory(ctx, catalog, target, directory)
}

func sessionDirectoryForPath(path string) string { return session.SessionDirectoryForPath(path) }

func flushDesktopDerivedCatalogs(ctx context.Context) error {
	return session.FlushDesktopDerivedCatalogs(ctx)
}

func discardTransientBlankSessionArtifacts(path string) bool {
	return session.DiscardTransientBlankSessionArtifacts(path)
}

// -- C1b：runtime 纯函数族随件——消费面宽的两名经垫片续用（其余迁入件按 D14
// 「未导出不留壳」直接改写调用点；实现体在 internal/desktop/session/
// session_catalog_topic_rows.go，四个路径/标题纯叶子在 project_tree_paths.go，
// tabs.go 原位改单行委托）--

func normalizeDesktopTopicScope(scope, workspaceRoot string) (string, string) {
	return session.NormalizeDesktopTopicScope(scope, workspaceRoot)
}

func projectTopicSortValue(createdAt, lastActivityAt int64, sortMode string) int64 {
	return session.ProjectTopicSortValue(createdAt, lastActivityAt, sortMode)
}

// -- C2：元数据同步——未导出 App 方法按 D14 转根侧包级函数（25+ 消费点零改动续用；
// projects 文件在包装处现读，语义与原函数体内加载一致）--

func syncSessionCatalogMetadata(a *App, ctx context.Context, catalog *sessioncatalog.Catalog) error {
	return session.SyncSessionCatalogMetadata(ctx, catalog, loadProjectsFile(), catalogHost{a})
}

func syncSessionCatalogMetadataBounded(a *App, ctx context.Context, catalog *sessioncatalog.Catalog) error {
	return session.SyncSessionCatalogMetadataBounded(ctx, catalog, loadProjectsFile(), catalogHost{a})
}

// ── 包144 tl2077 C3/C4：视图装配类型别名（运行时内部投影非 wire 类型，字段随包化
// 导出——根侧 runtime_state.go / binds_topic.go 构造点与读取点字段名随本簇改写）。
// 排序 token 真源迁 session.DesktopGlobalOrderToken，tabs.go 原声明改单行别名续用
//（normalizeSidebarOrder / ReorderProjects 等留根消费点零改动）──

type catalogRuntimeSnapshot = session.CatalogRuntimeSnapshot

type catalogRuntimeOverlay = session.CatalogRuntimeOverlay
