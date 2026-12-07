package session

// session_catalog_view_types.go — 包144 tl2077 ①catalog 簇 C3：视图装配层的运行时
// 快照/遮罩类型与宿主端口（迁自根 session_catalog_runtime.go；分层归属=域服务）。
//
// 两个类型原为未导出字段形态；根侧 runtime_state.go / binds_topic.go 以字面量构造，
// 随迁导出全字段（运行时内部投影，非 wire 类型，无 json tag；根侧经 catalog_shims.go
// 的 `type catalogRuntimeSnapshot = session.CatalogRuntimeSnapshot` 别名续用，构造点
// 字段名随件改写）。
//
// CatalogViewHost 是 C3/C4 视图装配的宿主端口：域函数调用时逐次传入 catalogHost
// 适配器（catalog_hooks_wiring.go，与 CatalogMetadataHost 同一适配器）。
// 接力书估 ~12 方法，实读定版见包144 交付报告（估单 5 项零依赖、新增项均有实读
// 调用点）。topic 域不可被本包 import（成环）——标题分册三读数走端口方法。

import (
	"context"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/sessioncatalog"
)

// CatalogRuntimeSnapshot is one live conversation's runtime identity as the
// tab layer sees it (one record per open tab and per detached runtime).
type CatalogRuntimeSnapshot struct {
	Scope            string
	WorkspaceRoot    string
	TopicID          string
	SessionPath      string
	Activity         string
	TopicTitle       string
	TopicTitleSource string
	Ctrl             control.SessionAPI
	State            *event.RuntimeStateSnapshot
	Open             bool
}

// CatalogRuntimeOverlay is the open/running/status state stamped onto tree
// rows after aggregating every live snapshot of one topic or session.
type CatalogRuntimeOverlay struct {
	Open    bool
	Running bool
	Status  string
}

// CatalogViewHost is the view-assembly surface the sidebar projection needs.
type CatalogViewHost interface {
	// BootContext is the app-wide base context (catalog reads without a deadline).
	BootContext() context.Context
	// CatalogReadContext bounds sidebar reads so a starved connection pool or a
	// slow projection degrades into a stale page the next revision repairs,
	// instead of a Wails call that never returns (the read-timeout constant
	// stays at the root with the lifecycle编排).
	CatalogReadContext() (context.Context, context.CancelFunc)
	// Catalog is the loaded session catalog, or nil while unavailable.
	Catalog() *sessioncatalog.Catalog
	// CatalogRuntimeSnapshots copies runtime identity under App.Mu (the sampler
	// stays at the root: it walks tabs and detached sessions and runs the 740
	// attribution gate).
	CatalogRuntimeSnapshots() []CatalogRuntimeSnapshot
	// LocalizedTopicTitle resolves a topic title against the app locale state.
	LocalizedTopicTitle(title, source string) string
	// CollabSessionInfo probes the live collaboration session model stamp.
	CollabSessionInfo(contactID string) (modelRef, provider string, known bool)
	// LiveSessionPathForTopic resolves the live open target of a topic.
	LiveSessionPathForTopic(scope, workspaceRoot, topicID string) string
	// SessionDisplayLabelForPath resolves the friendly display chain for child
	// session rows (tl1330).
	SessionDisplayLabelForPath(sessionPath, topicLabel string) string
	// SessionRuntimeKey folds a session path to its canonical identity key.
	SessionRuntimeKey(path string) string
	// CatalogControllerStatus / CatalogStateStatus project a controller or a
	// runtime state snapshot onto (rowStatus, running) — the status chain
	// stays at the root: the runtime projection builder consumes it too.
	CatalogControllerStatus(ctrl control.SessionAPI, activity string) (string, bool)
	CatalogStateStatus(state event.RuntimeStateSnapshot, activity string) (string, bool)
	// Topic-title book reads (the topic package cannot be imported from here —
	// it imports session).
	LoadTopicTitles(workspaceRoot string) map[string]string
	LoadTopicTitleSources(workspaceRoot string) map[string]string
	LoadTopicCreatedAts(workspaceRoot string) map[string]int64
	// WorkspaceName is the display fallback for projects saved without a title.
	WorkspaceName(root string) string
	// RemoteProjectNodes are the connection-wizard pinned remote project groups.
	RemoteProjectNodes() ([]tabcore.ProjectNode, error)
	// SessionCatalogTargets enumerates the catalog directories (the lock-held
	// tab collection stays at the root — 锁获取点留根铁律).
	SessionCatalogTargets() []sessioncatalog.DirectoryTarget
	// CurrentSessionCatalogStatus is the user-facing catalog status.
	CurrentSessionCatalogStatus() SessionCatalogStatus
	// CatalogIndexingDone reports whether every target's first directory scan
	// has completed.
	CatalogIndexingDone(status SessionCatalogStatus) bool
	// GlobalWorkspaceRoot is the builtin global workspace directory.
	GlobalWorkspaceRoot() string
	// ListProjectTopics routes a topic page through the wire binding's guards
	// (remote-root short circuit, topic-state readability).
	ListProjectTopics(req ProjectTopicPageRequest) (ProjectTopicPage, error)
}
