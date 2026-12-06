package session

// session_catalog_metadata.go — 包143 ①catalog 簇 C2：目录元数据投影与同步迁包
// （迁自根 session_catalog.go；分层归属=域服务）。
//
// CatalogMetadataProjection 把 projects 文件 + topic 标题分册投影成引擎的
// ProjectRecord/TopicMetadata 全量（纯函数，可直测）；SyncSessionCatalogMetadata
// 把投影喂给引擎 SyncMetadata；Bounded 形态是长驻 catalog 协程唯一允许的形态
// （SyncMetadata 走引擎单写锁，一次永不返回的同步会卡死后续所有索引——见原注）。
//
// 宿主端口 CatalogMetadataHost 只声明 topic 标题分册的三个读数与 workspace 名
// 兜底（topic 域不可被本包 import——成环；session 包禁 import topic）。projects
// 文件经参数注入；projects 域的五个纯帮手（颜色规整/顺序/置顶/创建时间）直用
// tabcore 已导出面，零垫片。

import (
	"context"
	"slices"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/sessioncatalog"
)

// CatalogMetadataHost is the topic-title book surface the metadata projection
// needs (the topic package cannot be imported from here — it imports session).
type CatalogMetadataHost interface {
	LoadTopicTitles(workspaceRoot string) map[string]string
	LoadTopicTitleSources(workspaceRoot string) map[string]string
	LoadTopicCreatedAts(workspaceRoot string) map[string]int64
	// WorkspaceName is the display fallback for projects saved without a title.
	WorkspaceName(root string) string
}

// CatalogMetadataProjection projects the projects file plus the topic title
// books onto the engine's metadata records. The registry face of each scope is
// Topics ∪ PinnedTopics (tl1283: PinnedTopics is a registration list too —
// pinned-only topics are fed as well; the title lookup never widens the set,
// tl1331 G10).
func CatalogMetadataProjection(f tabcore.DesktopProjectFile, host CatalogMetadataHost) ([]sessioncatalog.ProjectRecord, []sessioncatalog.TopicMetadata) {
	deleted := map[string]bool{}
	for _, topicID := range f.DeletedTopics {
		deleted[topicID] = true
	}
	projects := []sessioncatalog.ProjectRecord{{
		Scope: "global", Title: strings.TrimSpace(f.GlobalTitle), Color: tabcore.NormalizeProjectColor(f.GlobalColor),
	}}
	if projects[0].Title == "" {
		projects[0].Title = "Global"
	}
	topics := []sessioncatalog.TopicMetadata{}
	appendTopics := func(scope, root string, ids, pinnedIDs []string, manualOrder bool) {
		titles := host.LoadTopicTitles(root)
		sources := host.LoadTopicTitleSources(root)
		created := host.LoadTopicCreatedAts(root)
		// 注册面 = Topics ∪ PinnedTopics（tl1283 归属面同款：PinnedTopics 是
		// 注册清单之一）。仅置顶（不在 Topics）的 topic 照常喂入；标题表只查
		// title 不扩集合（tl1331 G10）。
		ordered := tabcore.PinnedTopicIDs(tabcore.OrderedTopicIDs(slices.Concat(ids, pinnedIDs)), pinnedIDs)
		for index, topicID := range ordered {
			if deleted[topicID] {
				continue
			}
			title := strings.TrimSpace(titles[topicID])
			if title == "" {
				title = tabcore.DefaultTopicTitle
			}
			sortOrder := -1
			if manualOrder {
				sortOrder = index
			}
			topics = append(topics, sessioncatalog.TopicMetadata{
				Scope: scope, WorkspaceRoot: root, TopicID: topicID, Title: title,
				TitleSource: sources[topicID], Pinned: tabcore.ContainsDesktopString(pinnedIDs, topicID),
				SortOrder: sortOrder, CreatedAt: tabcore.TopicCreatedAtForTree(created, topicID),
			})
		}
	}
	appendTopics("global", "", f.GlobalTopics, f.GlobalPinnedTopics, f.GlobalManualTopicOrder)
	for index, project := range f.Projects {
		title := strings.TrimSpace(project.Title)
		if title == "" {
			title = host.WorkspaceName(project.Root)
		}
		projects = append(projects, sessioncatalog.ProjectRecord{
			Scope: "project", WorkspaceRoot: project.Root, Title: title, Color: project.Color,
			Pinned: tabcore.ContainsDesktopString(f.PinnedProjects, project.Root), SortOrder: index,
		})
		appendTopics("project", project.Root, project.Topics, project.PinnedTopics, project.ManualTopicOrder)
	}
	return projects, topics
}

// SyncSessionCatalogMetadata replaces the engine's metadata projection with
// the current registry face.
func SyncSessionCatalogMetadata(ctx context.Context, catalog *sessioncatalog.Catalog, f tabcore.DesktopProjectFile, host CatalogMetadataHost) error {
	projects, topics := CatalogMetadataProjection(f, host)
	return catalog.SyncMetadata(ctx, projects, topics)
}

// SyncSessionCatalogMetadataBounded is the only form the long-lived catalog
// goroutine may use. SyncMetadata runs under the catalog's single-writer mutex,
// so one transaction that never returns silently wedges every later index,
// reconcile, and revision bump — and the sidebar then stops updating for the
// rest of the process lifetime instead of failing loudly.
func SyncSessionCatalogMetadataBounded(ctx context.Context, catalog *sessioncatalog.Catalog, f tabcore.DesktopProjectFile, host CatalogMetadataHost) error {
	ctx, cancel := context.WithTimeout(ctx, SessionCatalogMetadataSyncTimeout)
	defer cancel()
	return SyncSessionCatalogMetadata(ctx, catalog, f, host)
}
