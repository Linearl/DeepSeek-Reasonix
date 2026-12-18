package session

// session_catalog_metadata_topics.go — catalog 元数据驱动的 topic 视图族（tl2011 D 批纯移动拆分，源 session_catalog_view.go）。
// MetadataProjectTopics/MetadataTopicPage/ProjectNodeFromCatalogTopic/ListProjectTopics/GetTopicSummary/CatalogSessionShellForTopic/TopicSummaryKey/TopicHiddenAsRecoveryOnly。
// 逐字节搬运零变更；分层归属=域服务。

// session_catalog_view.go — 包144 tl2077 ①catalog 簇 C3：话题分页装配与运行时投影
// （迁自根 session_catalog_runtime.go；分层归属=域服务）。
//
// 迁入件全部经 CatalogViewHost 取宿主能力；projects 文件经参数注入（根侧包装现读，
// C2 syncSessionCatalogMetadata 同款）；runtime 快照/遮罩类型在
// session_catalog_view_types.go。留根（宿主面本性，勿硬迁）：catalogRuntimeSnapshots
// 采样器、status 链（controllerRuntimeState/runtimeDisplayStatus/catalogRuntimeStatus/
// catalogControllerStatus/catalogStateStatus）、catalogReadContext、事件发射、
// ListProjectTopics 的 wire 守卫（remote 根短路 + topic-state 可读性）。

import (
	"slices"
	"sort"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/sessioncatalog"
)

func MetadataProjectTopics(host CatalogViewHost, f tabcore.DesktopProjectFile, scope, workspaceRoot string) []tabcore.ProjectNode {
	deleted := map[string]bool{}
	for _, topicID := range f.DeletedTopics {
		deleted[topicID] = true
	}
	ids := f.GlobalTopics
	pinnedIDs := f.GlobalPinnedTopics
	manualOrder := f.GlobalManualTopicOrder
	titleRoot := ""
	projectColor := tabcore.NormalizeProjectColor(f.GlobalColor)
	if scope == "project" {
		ids = nil
		pinnedIDs = nil
		manualOrder = false
		titleRoot = workspaceRoot
		for _, project := range f.Projects {
			if SameProjectRoot(project.Root, workspaceRoot) {
				ids = project.Topics
				pinnedIDs = project.PinnedTopics
				manualOrder = project.ManualTopicOrder
				projectColor = project.Color
				break
			}
		}
	}
	titles := host.LoadTopicTitles(titleRoot)
	sources := host.LoadTopicTitleSources(titleRoot)
	created := host.LoadTopicCreatedAts(titleRoot)
	topicOverlays, _ := CatalogRuntimeOverlays(host)
	runtimeNodes, _ := RuntimeOnlyProjectTopicsWithSessions(host, scope, workspaceRoot)
	runtimeByTopic := map[string]tabcore.ProjectNode{}
	for _, node := range runtimeNodes {
		runtimeByTopic[node.TopicID] = node
	}
	out := []tabcore.ProjectNode{}
	seen := map[string]bool{}
	// 注册面 = Topics ∪ PinnedTopics（tl1283 归属面同款）：仅置顶的 topic
	// 照常出投影；标题表只查 title 不扩集合（tl1331 G10）。
	for sortOrder, topicID := range tabcore.PinnedTopicIDs(tabcore.OrderedTopicIDs(slices.Concat(ids, pinnedIDs)), pinnedIDs) {
		if !manualOrder {
			sortOrder = -1
		}
		if deleted[topicID] {
			continue
		}
		seen[topicID] = true
		title := strings.TrimSpace(titles[topicID])
		if title == "" {
			title = tabcore.DefaultTopicTitle
		}
		kind := "topic"
		if scope != "project" {
			kind = "global_topic"
		}
		overlay := topicOverlays[TopicSummaryKey(scope, workspaceRoot, topicID)]
		shellPath, shellActivity := CatalogSessionShellForTopic(host, scope, workspaceRoot, topicID)
		node := tabcore.ProjectNode{
			Key: kind + "_" + topicID, Kind: kind,
			Label: host.LocalizedTopicTitle(title, sources[topicID]), Root: workspaceRoot,
			TopicID: topicID, ProjectColor: projectColor,
			SessionPath: shellPath,
			CreatedAt:   tabcore.TopicCreatedAtForTree(created, topicID), Pinned: tabcore.ContainsDesktopString(pinnedIDs, topicID), SortOrder: sortOrder,
			// tl1485e: without this the FE lastActivityAt||createdAt fallback
			// displayed the topic's creation age forever (the "1 个月" form)
			// while the catalog row was fresh.
			LastActivityAt: shellActivity,
			Open:           overlay.Open, Running: overlay.Running, Status: overlay.Status,
			TurnsState: string(sessioncatalog.TurnsUnknown), Health: string(sessioncatalog.HealthOK),
			Children: []tabcore.ProjectNode{},
		}
		if runtimeNode, ok := runtimeByTopic[topicID]; ok {
			node.Open = runtimeNode.Open
			node.Running = runtimeNode.Running
			node.Status = runtimeNode.Status
			node.Children = runtimeNode.Children
		}
		FillNodeModel(host, &node)
		out = append(out, node)
	}
	for _, runtimeNode := range runtimeNodes {
		if seen[runtimeNode.TopicID] || deleted[runtimeNode.TopicID] {
			continue
		}
		runtimeNode.RuntimeOnly = true
		FillNodeModel(host, &runtimeNode)
		out = append(out, runtimeNode)
	}
	return out
}

func MetadataTopicPage(host CatalogViewHost, f tabcore.DesktopProjectFile, req ProjectTopicPageRequest) ProjectTopicPage {
	items := MetadataProjectTopics(host, f, req.Scope, req.WorkspaceRoot)
	manualOrder := ManualTopicOrderFor(f, req.Scope, req.WorkspaceRoot)
	query := strings.ToLower(strings.TrimSpace(req.Query))
	if query != "" {
		filtered := items[:0]
		for _, item := range items {
			if strings.Contains(strings.ToLower(item.Label), query) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	sort.SliceStable(items, func(i, j int) bool {
		return ProjectTopicLess(items[i], items[j], req.SortMode, manualOrder)
	})
	start := 0
	if lastID, ok := strings.CutPrefix(req.Cursor, "meta:"); ok {
		for index, item := range items {
			if item.TopicID == lastID {
				start = index + 1
				break
			}
		}
	} else if strings.TrimSpace(req.Cursor) != "" {
		start = len(items)
		for index, item := range items {
			var after bool
			var err error
			if manualOrder {
				after, err = sessioncatalog.TopicSortKeyAfterOrderedCursor(
					req.Cursor, item.Pinned, item.SortOrder,
					ProjectTopicSortValue(item.CreatedAt, item.LastActivityAt, req.SortMode), item.TopicID,
				)
			} else {
				after, err = sessioncatalog.TopicSortKeyAfterCursor(
					req.Cursor, item.Pinned,
					ProjectTopicSortValue(item.CreatedAt, item.LastActivityAt, req.SortMode), item.TopicID,
				)
			}
			if err != nil {
				start = 0
				break
			}
			if after {
				start = index
				break
			}
		}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = sessioncatalog.DefaultLimit
	}
	if limit > sessioncatalog.MaxLimit {
		limit = sessioncatalog.MaxLimit
	}
	end := min(start+limit, len(items))
	page := ProjectTopicPage{Items: append([]tabcore.ProjectNode(nil), items[start:end]...)}
	if end < len(items) && end > start {
		page.NextCursor = "meta:" + items[end-1].TopicID
	}
	return page
}

func ProjectNodeFromCatalogTopic(host CatalogViewHost, topic sessioncatalog.TopicRecord, topicOverlays, sessionOverlays map[string]CatalogRuntimeOverlay, preferred map[string]struct{}) (tabcore.ProjectNode, bool) {
	kind := "topic"
	if topic.Scope == "global" {
		kind = "global_topic"
	}
	recoveryOnly := topic.RecoveryState == "recovery_only" && RecoveryOnlyHasContent(topic.Sessions)
	canonicalRecovery := topic.RecoveryState == "adopted" || topic.RecoveryState == "preferred"
	recoveryState := ""
	recoveryBranchCount := 0
	recoveryUnresolvedCount := 0
	recoveryCleanupEligibleCount := 0
	if recoveryOnly {
		recoveryState = topic.RecoveryState
		recoveryBranchCount = topic.RecoveryBranchCount
		recoveryUnresolvedCount = topic.RecoveryUnresolvedCount
		recoveryCleanupEligibleCount = topic.RecoveryCleanupEligibleCount
	} else if canonicalRecovery {
		recoveryState = topic.RecoveryState
	}
	overlay := topicOverlays[TopicSummaryKey(topic.Scope, topic.WorkspaceRoot, topic.TopicID)]
	node := tabcore.ProjectNode{
		Key: kind + "_" + topic.TopicID, Kind: kind, Label: host.LocalizedTopicTitle(topic.Title, topic.TitleSource),
		Root: topic.WorkspaceRoot, TopicID: topic.TopicID, Turns: topic.Turns,
		// RepresentativePath is the topic's automatic open target (the
		// canonical main transcript). Surfacing it here lets session-scoped
		// context-menu actions — e.g. "merge recovery copies" — work on
		// topics that were never opened in this window.
		SessionPath: topic.RepresentativePath,
		Preview:     TopicSessionPreview(topic.Sessions, topic.RepresentativePath),
		TurnsState:  string(topic.TurnsState), Health: string(topic.Health),
		CreatedAt: topic.CreatedAt, LastActivityAt: topic.LastActivityAt,
		Pinned: topic.Pinned, SortOrder: topic.SortOrder,
		Recovered: recoveryOnly || canonicalRecovery, RecoveryState: recoveryState,
		RecoveryBranchCount: recoveryBranchCount, RecoveryUnresolvedCount: recoveryUnresolvedCount,
		RecoveryCleanupEligibleCount: recoveryCleanupEligibleCount,
		Open:                         overlay.Open, Running: overlay.Running, Status: overlay.Status,
		// Ordinary tree is zero-config: never surface recovery counts, badges,
		// or forced-handling status. History "other saved versions" owns that.
		Children: []tabcore.ProjectNode{},
	}
	// Fall back to topic-local preference when the workspace map is unavailable
	// so multi-fork topics still collapse instead of listing every replica.
	localPreferred := preferred
	if localPreferred == nil {
		localPreferred = sessioncatalog.PreferredOrdinarySessionPaths(topic.Sessions)
	}
	visible := make([]sessioncatalog.SessionRecord, 0, len(topic.Sessions))
	runtimeSessions := make([]tabcore.RuntimeSessionStatus, 0, len(topic.Sessions))
	for _, session := range topic.Sessions {
		sessionOverlay := sessionOverlays[host.SessionRuntimeKey(session.Path)]
		// Aggregate open/running state from every physical member onto the
		// single logical row — never expand recovery runtimes as children.
		if sessionOverlay.Open {
			node.Open = true
		}
		if sessionOverlay.Running {
			node.Running = true
			if node.Status == "" {
				node.Status = sessionOverlay.Status
			}
		}
		// 1.23 ordinary-list contract: hide idle covered copies and non-
		// preferred conflict forks. Open/running recovery is still not a
		// second row — status is already aggregated above.
		if !sessioncatalog.OrdinaryTreeSession(session, false, false, localPreferred) {
			continue
		}
		visible = append(visible, session)
		runtimeSessions = append(runtimeSessions, tabcore.RuntimeSessionStatus{
			Open: sessionOverlay.Open, Running: sessionOverlay.Running,
		})
	}
	summary := TopicSummaryFromCatalogTopic(topic, visible)
	if !recoveryOnly && TopicHiddenAsRecoveryOnly(summary, topic.Pinned, append(runtimeSessions, tabcore.RuntimeSessionStatus{
		Open: overlay.Open || node.Open, Running: overlay.Running || node.Running,
	})) {
		return tabcore.ProjectNode{Children: []tabcore.ProjectNode{}}, false
	}
	if OrdinaryTreeHidesBlankShell(topic, overlay.Running || node.Running) {
		return tabcore.ProjectNode{Children: []tabcore.ProjectNode{}}, false
	}
	// After filtering non-preferred recovery forks, a topic may have nothing
	// left. A recovery-only topic still gets one logical row so the user can
	// reach its saved content; the physical copies remain history-only.
	if len(visible) == 0 {
		if recoveryOnly {
			representative := RecoveryOnlyRepresentative(topic.Sessions)
			node.Recovered = true
			node.Turns = representative.Turns
			node.Preview = strings.TrimSpace(representative.Preview)
			node.SessionPath = representative.Path
			return node, true
		}
		if topic.Pinned || overlay.Open || overlay.Running || node.Open || node.Running {
			return node, true
		}
		return tabcore.ProjectNode{Children: []tabcore.ProjectNode{}}, false
	}
	// Ordinary list is always one logical row. Multiple normal non-recovery
	// sessions under one topic also collapse: open/running already aggregated.
	// History "other saved versions" is the only place physical forks appear.
	if live := host.LiveSessionPathForTopic(topic.Scope, topic.WorkspaceRoot, topic.TopicID); live != "" {
		node.SessionPath = live
	} else if rep := strings.TrimSpace(topic.RepresentativePath); rep != "" {
		node.SessionPath = rep
	} else if path := sessioncatalog.CanonicalSessionPathForTopic(visible, ""); path != "" {
		node.SessionPath = path
	} else if len(visible) == 1 {
		node.SessionPath = visible[0].Path
	}
	return node, true
}

func ListProjectTopics(host CatalogViewHost, f tabcore.DesktopProjectFile, req ProjectTopicPageRequest) (ProjectTopicPage, error) {
	catalog := host.Catalog()
	if catalog == nil {
		return MetadataTopicPage(host, f, req), nil
	}
	availability := CatalogWorkspaceAvailabilityFor(host, catalog, req.Scope, req.WorkspaceRoot)
	if !availability.usable {
		// A freshly opened catalog cache is live but empty until the first directory
		// scan. Treat that the same as "catalog unavailable" so upgrade does
		// not blank the sidebar that desktop-projects.json still knows about.
		page := MetadataTopicPage(host, f, req)
		page = availability.decorate(page, catalog.Status().Revision)
		return WithLiveTopics(host, catalog, f, req, page), nil
	}
	page, err := CatalogTopicPage(host, catalog, f, req)
	if err != nil {
		return page, err
	}
	// Metadata is a continuity source while some directories are pending or
	// degraded. Once every target has completed, the catalog is authoritative:
	// retaining metadata-only shells would resurrect recovery copies or deleted
	// sessions that the completed scan deliberately folded/removed.
	if !availability.complete {
		page = MergeMetadataTopics(host, f, req, page)
	}
	page = availability.decorate(page, max(page.Revision, catalog.Status().Revision))
	return ApplyManualOrderFallback(req, WithLiveTopics(host, catalog, f, req, page), f), nil
}

func GetTopicSummary(host CatalogViewHost, key ProjectTopicKey) (tabcore.ProjectNode, error) {
	if catalog := host.Catalog(); catalog != nil {
		ctx, cancel := host.CatalogReadContext()
		defer cancel()
		topic, ok, err := catalog.GetTopic(ctx, sessioncatalog.TopicKey{
			Scope: key.Scope, WorkspaceRoot: key.WorkspaceRoot, TopicID: key.TopicID,
		})
		if err != nil {
			return tabcore.ProjectNode{Children: []tabcore.ProjectNode{}}, err
		}
		if ok {
			topicOverlays, sessionOverlays := CatalogRuntimeOverlays(host)
			preferred, _ := catalog.PreferredOrdinarySessionPaths(ctx, key.Scope, key.WorkspaceRoot)
			if node, visible := ProjectNodeFromCatalogTopic(host, topic, topicOverlays, sessionOverlays, preferred); visible {
				return node, nil
			}
			return tabcore.ProjectNode{Children: []tabcore.ProjectNode{}}, nil
		}
	}
	page, err := host.ListProjectTopics(ProjectTopicPageRequest{
		Scope: key.Scope, WorkspaceRoot: key.WorkspaceRoot, Limit: sessioncatalog.MaxLimit,
	})
	if err != nil {
		return tabcore.ProjectNode{Children: []tabcore.ProjectNode{}}, err
	}
	for _, node := range page.Items {
		if node.TopicID == key.TopicID {
			return node, nil
		}
	}
	return tabcore.ProjectNode{Children: []tabcore.ProjectNode{}}, nil
}

// CatalogSessionShellForTopic resolves a registry shell row's open target and
// the catalog topic's last activity in one GetTopic. Registry rows only know
// the topic id; whenever the catalog has the topic its last_activity_at is the
// activity authority (tl1485e), and the shell falls back to zero so the FE
// keeps its createdAt fallback for topics the catalog has never indexed.
func CatalogSessionShellForTopic(host CatalogViewHost, scope, workspaceRoot, topicID string) (string, int64) {
	if strings.TrimSpace(topicID) == "" {
		return "", 0
	}
	catalog := host.Catalog()
	if catalog == nil {
		return "", 0
	}
	topic, ok, err := catalog.GetTopic(host.BootContext(), sessioncatalog.TopicKey{Scope: scope, WorkspaceRoot: workspaceRoot, TopicID: topicID})
	if err != nil || !ok || len(topic.Sessions) == 0 {
		return "", 0
	}
	if representative := strings.TrimSpace(topic.RepresentativePath); representative != "" {
		return representative, topic.LastActivityAt
	}
	if canonical := sessioncatalog.CanonicalSessionPathForTopic(topic.Sessions, ""); canonical != "" {
		return canonical, topic.LastActivityAt
	}
	preferred := sessioncatalog.PreferredOrdinarySessionPaths(topic.Sessions)
	sort.SliceStable(topic.Sessions, func(i, j int) bool {
		// Prefer ordinary-tree survivors, then real conversations over copies.
		iPref := sessioncatalog.OrdinaryTreeSession(topic.Sessions[i], false, false, preferred)
		jPref := sessioncatalog.OrdinaryTreeSession(topic.Sessions[j], false, false, preferred)
		if iPref != jPref {
			return iPref
		}
		if topic.Sessions[i].RecoveryCopy != topic.Sessions[j].RecoveryCopy {
			return !topic.Sessions[i].RecoveryCopy
		}
		return topic.Sessions[i].LastActivityAt > topic.Sessions[j].LastActivityAt
	})
	return topic.Sessions[0].Path, topic.LastActivityAt
}

// TopicSummaryKey keys runtime overlays by logical topic identity.
func TopicSummaryKey(scope, workspaceRoot, topicID string) string {
	if scope == "global" {
		return "global::" + topicID
	}
	// Producers key by the live tab's root spelling while the sidebar keys by
	// the registry's canonical spelling; fold both so runtime status never
	// splits across equivalent roots.
	return "project:" + tabcore.ProjectRootKey(workspaceRoot) + ":" + topicID
}

// TopicHiddenAsRecoveryOnly keeps the legacy runtime fallback from creating a
// duplicate row for an idle recovery-only topic. The catalog-backed tree now
// supplies one logical row for recovery-only topics, and physical branches
// remain available from History.
func TopicHiddenAsRecoveryOnly(summary tabcore.TopicSummary, pinned bool, runtimeSessions []tabcore.RuntimeSessionStatus) bool {
	if !summary.HasRecoveryOnly || summary.HasNormalSession || summary.HasAdoptedRecovery || pinned {
		return false
	}
	for _, session := range runtimeSessions {
		if session.Open || session.Running {
			return false
		}
	}
	return true
}
