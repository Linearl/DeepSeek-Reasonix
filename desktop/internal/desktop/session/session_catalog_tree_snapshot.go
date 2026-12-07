package session

// session_catalog_tree_snapshot.go — 包144 tl2077 ①catalog 簇 C4：轻量项目树快照族
// （迁自根 session_catalog.go 的 GetProjectTreeSnapshot/globalFolderNode/
// pinnedTopicShells 与 ListProjectTree 兼容包装；分层归属=域服务）。
// 根侧导出 wire 方法留薄壳（GetProjectTreeSnapshot/ListProjectTree 单委托；
// ListProjectTopics 的 remote 根短路与 topic-state 可读性守卫留根——前置检查
// 留 main 判例）。projects 文件经参数注入（根侧包装现读，C2 同款）。

import (
	"slices"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/sessioncatalog"
)

func GetProjectTreeSnapshot(host CatalogViewHost, f tabcore.DesktopProjectFile) ProjectTreeSnapshot {
	deleted := make(map[string]bool, len(f.DeletedTopics))
	for _, topicID := range f.DeletedTopics {
		deleted[topicID] = true
	}
	projects := []tabcore.ProjectNode{GlobalFolderNode(host, f, deleted)}
	for _, project := range f.Projects {
		label := strings.TrimSpace(project.Title)
		if label == "" {
			label = host.WorkspaceName(project.Root)
		}
		projects = append(projects, tabcore.ProjectNode{
			Key: "project_" + project.Root, Kind: "project", Label: label,
			Root: project.Root, ProjectColor: project.Color,
			Pinned:   tabcore.ContainsDesktopString(f.PinnedProjects, project.Root),
			Children: PinnedTopicShells(host, "project", project.Root, project.Topics, project.PinnedTopics, project.Color, deleted),
		})
	}
	// Remote projects (pinned via the connection wizard) render as project
	// groups too; the Remote ref swaps the folder icon for a cloud icon.
	if remoteNodes, err := host.RemoteProjectNodes(); err == nil {
		projects = append(projects, remoteNodes...)
	}
	projects = ApplyPinnedProjectOrder(ApplyProjectTreeOrder(projects, f.SidebarOrder), f.PinnedProjects)
	status := host.CurrentSessionCatalogStatus()
	return ProjectTreeSnapshot{
		Revision: status.Revision, Projects: projects, Catalog: status,
		Indexed: status.Indexed, Total: status.Total,
		IndexingDone: host.CatalogIndexingDone(status),
	}
}

// GlobalFolderNode builds the Global folder node. Since tl1655 the caller
// includes it unconditionally: the task-186 design makes Global the only node
// that legitimately carries the host's own directories (builtin_roots.go
// normalizeWorkspaceScope, heartbeat heartbeatRunScope, stripBuiltinProjects
// on every save), and the frontend backstop
// projectTreeWithoutBuiltinWorkspaceNodes reads the builtin root off this very
// node. The pre-tl1655 three-way condition (GlobalTitle set, or GlobalTopics
// populated, or no projects at all) dropped the node exactly when a fresh
// machine gained its first real project — the sidebar lost the Global entry
// point and every conversation living there became unreachable, which is the
// tl1655 first-run breakage.
func GlobalFolderNode(host CatalogViewHost, f tabcore.DesktopProjectFile, deleted map[string]bool) tabcore.ProjectNode {
	label := strings.TrimSpace(f.GlobalTitle)
	if label == "" {
		label = "Global"
	}
	return tabcore.ProjectNode{
		Key: "global_folder", Kind: "global_folder", Label: label,
		Root: host.GlobalWorkspaceRoot(), ProjectColor: tabcore.NormalizeProjectColor(f.GlobalColor),
		Children: PinnedTopicShells(host, "global", "", f.GlobalTopics, f.GlobalPinnedTopics, f.GlobalColor, deleted),
	}
}

// PinnedTopicShells keeps pinned conversations available in the metadata-only
// project snapshot. Ordinary topic pages remain lazy, but a collapsed folder
// must not hide its pinned conversations until the user expands it.
func PinnedTopicShells(host CatalogViewHost, scope, workspaceRoot string, topicIDs, pinnedIDs []string, projectColor string, deleted map[string]bool) []tabcore.ProjectNode {
	if len(pinnedIDs) == 0 {
		return []tabcore.ProjectNode{}
	}
	titles := host.LoadTopicTitles(workspaceRoot)
	sources := host.LoadTopicTitleSources(workspaceRoot)
	created := host.LoadTopicCreatedAts(workspaceRoot)
	available := make(map[string]bool, len(topicIDs)+len(titles))
	sortIndex := map[string]int{}
	// 注册面 = Topics ∪ PinnedTopics：仅置顶的 topic 也要能出壳（tl1331 G10
	// 收口后标题表不再兜底扩集，置顶清单本身就是注册面）。
	for index, topicID := range tabcore.OrderedTopicIDs(slices.Concat(topicIDs, pinnedIDs)) {
		available[topicID] = true
		sortIndex[topicID] = index
	}
	kind := "topic"
	if scope != "project" {
		kind = "global_topic"
	}
	out := make([]tabcore.ProjectNode, 0, len(pinnedIDs))
	for _, topicID := range tabcore.UniqueStrings(pinnedIDs) {
		if !available[topicID] || deleted[topicID] {
			continue
		}
		title := strings.TrimSpace(titles[topicID])
		if title == "" {
			title = tabcore.DefaultTopicTitle
		}
		// Shells must carry the manual-order index: the frontend merge
		// spreads the shell over the resident row, and a zero-valued
		// sortOrder there would flatten manual ordering back to activity
		// sort (user-visible as "dragged order snaps back").
		shellSortOrder := -1
		if index, ok := sortIndex[topicID]; ok {
			shellSortOrder = index
		}
		shellPath, shellActivity := CatalogSessionShellForTopic(host, scope, workspaceRoot, topicID)
		out = append(out, tabcore.ProjectNode{
			Key: kind + "_" + topicID, Kind: kind,
			Label: host.LocalizedTopicTitle(title, sources[topicID]), Root: workspaceRoot,
			TopicID: topicID, ProjectColor: tabcore.NormalizeProjectColor(projectColor),
			// Keep pinned shells actionable for session-scoped context-menu
			// entries (e.g. "merge recovery copies") even while collapsed.
			SessionPath: shellPath,
			CreatedAt:   tabcore.TopicCreatedAtForTree(created, topicID), Pinned: true,
			// tl1485e: same shell defect as metadataProjectTopics — without an
			// activity value the FE createdAt fallback ages pinned rows by their
			// creation time while the catalog row is fresh.
			LastActivityAt: shellActivity,
			SortOrder:      shellSortOrder,
			TurnsState:     string(sessioncatalog.TurnsUnknown), Health: string(sessioncatalog.HealthOK),
			Children: []tabcore.ProjectNode{},
		})
	}
	return out
}

// ListProjectTree is the one-release compatibility wrapper. It composes only
// catalog pages and project shells; it never migrates, scans, or decodes a
// session synchronously.
//
// tl1655: the pre-tl1655 metadata fallback that re-appended a bare Global
// folder when the snapshot lacked one is gone — globalFolderNode now builds
// the node unconditionally in GetProjectTreeSnapshot, so this wrapper can no
// longer observe a snapshot without it (one generation point, no drift).
func ListProjectTree(host CatalogViewHost, f tabcore.DesktopProjectFile) []tabcore.ProjectNode {
	snapshot := GetProjectTreeSnapshot(host, f)
	for index := range snapshot.Projects {
		project := &snapshot.Projects[index]
		// The lightweight snapshot carries pinned topic shells for collapsed
		// folders. This compatibility wrapper rebuilds the complete child list,
		// so start clean to avoid duplicating those shells with catalog rows.
		project.Children = []tabcore.ProjectNode{}
		if project.Remote != nil {
			continue
		}
		scope := "project"
		root := project.Root
		if project.Kind == "global_folder" {
			scope = "global"
			root = ""
		}
		cursor := ""
		for {
			page, err := host.ListProjectTopics(ProjectTopicPageRequest{Scope: scope, WorkspaceRoot: root, Cursor: cursor, Limit: sessioncatalog.MaxLimit})
			if err != nil {
				break
			}
			project.Children = append(project.Children, page.Items...)
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
		if len(project.Children) == 0 {
			project.Children = MetadataProjectTopics(host, f, scope, root)
		}
	}
	return snapshot.Projects
}
