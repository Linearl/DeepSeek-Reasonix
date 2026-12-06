package session

// session_catalog_types.go — 包143 ①catalog 簇 C1a：会话目录（catalog）的线类型与超时常量
// （迁自根 session_catalog.go；分层归属=域服务）。字段与 json tag 逐字搬运；wire 类型经根侧
// catalog_shims.go 的 `type X = session.X` 别名保类型同一性（tl2011 波2 / 包143 ⑤ 簇先例）。
//
// 注：wails 生成器会把别名解析到本包，生成物的 TS 类型命名空间由 main 变 session——方法集、
// 参数与运行时 App.js 恒等（见 ⑤ 簇交付报告 §6 记录更正）。

import (
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
)

// SessionCatalogMetadataSyncTimeout bounds the synchronous metadata sync the
// long-lived catalog goroutine may wait (the bounded form is the only one that
// goroutine may use: a wedged writer must not block every later index).
const SessionCatalogMetadataSyncTimeout = 30 * time.Second

// tl1413: rename-scoped bound for the synchronous metadata push in
// finishTopicRename. Deliberately far shorter than SessionCatalogMetadataSyncTimeout:
// this wait happens inside the RenameTopic IPC call, so a wedged catalog
// writer must not stall the user's rename — past the timeout the async
// convergence path (requestSessionCatalogMetadataSync + changed-v2 events)
// still lands the title.
const TopicRenameCatalogSyncTimeout = 2 * time.Second

// DesktopSessionCatalogPersistObserverKey names the catalog's observer entry
// in the session-persist observer registry.
const DesktopSessionCatalogPersistObserverKey = "desktop-session-catalog"

type SessionCatalogStatus struct {
	State           string `json:"state"`
	Mode            string `json:"mode"`
	Revision        uint64 `json:"revision"`
	Indexed         int64  `json:"indexed"`
	Total           int64  `json:"total"`
	RepairPending   int64  `json:"repairPending"`
	RepairActive    int64  `json:"repairActive"`
	RepairDeferred  int64  `json:"repairDeferred"`
	RepairBlocked   int64  `json:"repairBlocked"`
	NextRepairAt    int64  `json:"nextRepairAt,omitempty"`
	CanRebuild      bool   `json:"canRebuild"`
	LastError       string `json:"lastError,omitempty"`
	QuarantinedPath string `json:"quarantinedPath,omitempty"`
}

type ProjectTreeSnapshot struct {
	Revision     uint64                `json:"revision"`
	Projects     []tabcore.ProjectNode `json:"projects"`
	Catalog      SessionCatalogStatus  `json:"catalog"`
	Indexed      int64                 `json:"indexed"`
	Total        int64                 `json:"total"`
	IndexingDone bool                  `json:"indexingDone"`
}

type ProjectTopicPageRequest struct {
	Scope         string `json:"scope"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
	Cursor        string `json:"cursor,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	Query         string `json:"query,omitempty"`
	TimeFilter    string `json:"timeFilter,omitempty"`
	SortMode      string `json:"sortMode,omitempty"`
}

type ProjectTopicKey struct {
	Scope         string `json:"scope"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
	TopicID       string `json:"topicId"`
	// Path optionally binds topic-wide recovery actions to one physical lineage.
	// Older frontends omit it and remain compatible when the topic has one group.
	Path string `json:"path,omitempty"`
	// RecordClassification is set only by the recovery-event coordinator after
	// a catalog revision. Ordinary History reads remain diagnostic-free.
	RecordClassification bool `json:"recordClassification,omitempty"`
}

type ProjectTopicPage struct {
	Items              []tabcore.ProjectNode `json:"items"`
	NextCursor         string                `json:"nextCursor,omitempty"`
	Revision           uint64                `json:"revision"`
	Complete           bool                  `json:"complete"`
	ReadyDirectories   int                   `json:"readyDirectories"`
	PendingDirectories int                   `json:"pendingDirectories"`
	FailedDirectories  int                   `json:"failedDirectories"`
}

type ProjectTreeChangedV2 struct {
	Revision uint64   `json:"revision"`
	Roots    []string `json:"roots"`
	Reason   string   `json:"reason"`
}

// ProjectRuntimeTopic is one process-local runtime projected onto its stable
// logical topic identity. The catalog remains the authority for persisted
// history; this projection is the authority for what this process is running.
type ProjectRuntimeTopic struct {
	Scope         string              `json:"scope"`
	WorkspaceRoot string              `json:"workspaceRoot,omitempty"`
	Node          tabcore.ProjectNode `json:"node"`
}

// ProjectTreeRuntimeSnapshot is a replace-all, idempotent runtime projection.
// Its revision is independent from the session catalog revision so clients can
// order ownership/status changes without reloading any catalog page.
type ProjectTreeRuntimeSnapshot struct {
	Revision uint64                `json:"revision"`
	Topics   []ProjectRuntimeTopic `json:"topics"`
}
