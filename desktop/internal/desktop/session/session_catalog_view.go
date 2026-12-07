package session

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
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/sessioncatalog"
)

// ApplyCatalogFiledIdentity is the 740 attribution authority gate: a runtime
// snapshot's (scope, workspaceRoot, topicID) is only the tab's opinion about
// where a conversation lives, while the catalog filing is where the ordinary
// tree actually renders the row. When the two disagree, the tab's copy used to
// be merged into the Global runtime-only rows while the catalog kept the
// canonical row under its project group — the same conversation painted twice
// (both with a live dot), and the Global copy flickering as runtime events and
// catalog page reloads alternated. The catalog filing wins; the tab keeps its
// opinion only while the catalog does not know the session yet (a tab is
// authoritative for its own existence, same rule as withLiveTopics). The
// lookup is one indexed GetSession per snapshot; this runs on every runtime
// event and page request, so no disk-IO fallback (desktop-projects.json) is
// consulted here — the metadata-fallback window is transient and its own page
// builder dedupes runtime rows by topic id.
//
// 983: a tab whose SessionPath has not landed yet still has a controller
// holding the bound path, and the render side (RuntimeProjectTopicNodes) has
// always treated ctrl.SessionPath() as the path authority. The gate aligns
// with that fallback: without it an empty tab path skipped correction forever
// and the tab's global opinion bubbled the project-filed conversation onto
// the Global top level with a live dot.
func ApplyCatalogFiledIdentity(host CatalogViewHost, snapshots []CatalogRuntimeSnapshot) {
	if len(snapshots) == 0 {
		return
	}
	catalog := host.Catalog()
	if catalog == nil {
		return
	}
	ctx, cancel := host.CatalogReadContext()
	defer cancel()
	for i := range snapshots {
		path := strings.TrimSpace(snapshots[i].SessionPath)
		if path == "" && snapshots[i].Ctrl != nil {
			path = strings.TrimSpace(snapshots[i].Ctrl.SessionPath())
		}
		if path == "" {
			continue
		}
		record, found, err := catalog.GetSession(ctx, path)
		if err != nil || !found {
			continue
		}
		filed := strings.TrimSpace(record.LogicalTopicID)
		if filed == "" {
			continue
		}
		scope, root := NormalizeDesktopTopicScope(record.Scope, record.WorkspaceRoot)
		if snapshots[i].Scope == scope && snapshots[i].WorkspaceRoot == root && snapshots[i].TopicID == filed {
			continue
		}
		snapshots[i].Scope, snapshots[i].WorkspaceRoot, snapshots[i].TopicID = scope, root, filed
	}
}

func CatalogRuntimeOverlays(host CatalogViewHost) (map[string]CatalogRuntimeOverlay, map[string]CatalogRuntimeOverlay) {
	topics := map[string]CatalogRuntimeOverlay{}
	sessions := map[string]CatalogRuntimeOverlay{}
	for _, snap := range host.CatalogRuntimeSnapshots() {
		path := strings.TrimSpace(snap.SessionPath)
		if snap.Ctrl != nil {
			if path == "" {
				path = snap.Ctrl.SessionPath()
			}
		}
		status, running := host.CatalogControllerStatus(snap.Ctrl, snap.Activity)
		overlay := CatalogRuntimeOverlay{Open: snap.Open, Running: running, Status: status}
		key := TopicSummaryKey(snap.Scope, snap.WorkspaceRoot, snap.TopicID)
		current := topics[key]
		current.Open = current.Open || overlay.Open
		current.Running = current.Running || overlay.Running
		if current.Status == "" {
			current.Status = overlay.Status
		}
		topics[key] = current
		if path != "" {
			sessions[host.SessionRuntimeKey(path)] = overlay
		}
	}
	return topics, sessions
}

// FillNodeModel (task 274 ①) stamps a tree row with the session's current
// model when this host can see its runtime — the same collabSessionInfo probe
// the directory rows use, so the sidebar and list_addressable_sessions can
// never disagree. Rows whose runtime is invisible stay unstamped on ModelRef
// (no guess about the live value), but tl1387 stamps MetaModel from the
// session sidecar (BranchMeta.Model — the creation-time model) so the row
// hover stays usable for sessions with no visible runtime (user ruling
// 20261104 13:1x/14:0x: hover fallback = last known live value > meta model
// 「创建时」; the live/creation distinction rides the two separate fields).
func FillNodeModel(host CatalogViewHost, node *tabcore.ProjectNode) {
	if node == nil || node.SessionPath == "" {
		return
	}
	contact := agent.SessionContactID(node.SessionPath)
	if contact != "" {
		// tl1547 (A2): the Provider stamp is gone with its last FE consumer —
		// the row renders no inline provider tag anymore and the hover resolves
		// display names from the ref itself. The provider half of the probe
		// keeps feeding the collab SessionInfo tool face.
		if ref, _, known := host.CollabSessionInfo(contact); known {
			node.ModelRef = ref
			return
		}
	}
	node.MetaModel = CachedSessionMetaModel(node.SessionPath)
}

// RuntimeOnlyProjectTopicsWithSessions also reports each runtime topic's known
// session paths so callers can resolve the topics those sessions project onto
// in the catalog (a restored tab may carry a legacy topic ID for a re-anchored
// recovery lineage).
func RuntimeOnlyProjectTopicsWithSessions(host CatalogViewHost, scope, workspaceRoot string) ([]tabcore.ProjectNode, map[string][]string) {
	snapshots := []CatalogRuntimeSnapshot{}
	for _, snapshot := range host.CatalogRuntimeSnapshots() {
		if scope == "project" {
			if snapshot.Scope != "project" || !SameProjectRoot(snapshot.WorkspaceRoot, workspaceRoot) {
				continue
			}
		} else if snapshot.Scope == "project" {
			continue
		}
		snapshots = append(snapshots, snapshot)
	}
	return RuntimeProjectTopicNodes(host, scope, workspaceRoot, snapshots)
}

func RuntimeProjectTopicNodes(host CatalogViewHost, scope, workspaceRoot string, snapshots []CatalogRuntimeSnapshot) ([]tabcore.ProjectNode, map[string][]string) {
	byTopic := map[string][]CatalogRuntimeSnapshot{}
	sessionsByTopic := map[string][]string{}
	for _, snapshot := range snapshots {
		if snapshot.SessionPath == "" && snapshot.Ctrl != nil {
			snapshot.SessionPath = snapshot.Ctrl.SessionPath()
		}
		byTopic[snapshot.TopicID] = append(byTopic[snapshot.TopicID], snapshot)
		if path := strings.TrimSpace(snapshot.SessionPath); path != "" {
			sessionsByTopic[snapshot.TopicID] = append(sessionsByTopic[snapshot.TopicID], path)
		}
	}
	topicIDs := make([]string, 0, len(byTopic))
	for topicID := range byTopic {
		topicIDs = append(topicIDs, topicID)
	}
	sort.Strings(topicIDs)
	out := []tabcore.ProjectNode{}
	for _, topicID := range topicIDs {
		sessions := byTopic[topicID]
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].SessionPath < sessions[j].SessionPath })
		kind := "topic"
		sessionKind := "session"
		if scope != "project" {
			kind = "global_topic"
			sessionKind = "global_session"
		}
		label := tabcore.DefaultTopicTitle
		if strings.TrimSpace(sessions[0].TopicTitle) != "" {
			label = sessions[0].TopicTitle
		}
		node := tabcore.ProjectNode{
			Key: kind + "_" + topicID, Kind: kind, Label: host.LocalizedTopicTitle(label, sessions[0].TopicTitleSource),
			Root: workspaceRoot, TopicID: topicID, TurnsState: string(sessioncatalog.TurnsUnknown),
			Health: string(sessioncatalog.HealthOK), Children: []tabcore.ProjectNode{},
		}
		// 757（用户拍板反转 04b8d02ef 的「测试过时」裁决，采审计线 94 报告方案 A）：
		// 352 聚合按控制器持有收窄。session.Ctrl 是唯一的所有权信号——持有控制
		// 器的记录是「活跃使用中」的会话（open tab 与 detached 运行时皆然）；state
		// 不作判据（无 ctrl 记录在 runtime 快照管线也会被填上合成 idle state）。
		// 同 topic 的多个活跃会话各自成 session 子行、各持自己的状态（2026-06
		// dc11dc67e 时代语义，TestProjectTreeSplitsMultipleRuntimeSessionsInSame-
		// Topic 恢复为现行合同）；无控制器副本（创建/恢复窗口期 pre-consolidation
		// copy，352 场景）仍折叠：存在活跃行时对父行零贡献——文件 stem 行是 352
		// 修掉的用户可见噪音，不回归；仅纯副本 topic（无任何活跃记录）沿用全量
		// 聚合自成一行。
		active := make([]CatalogRuntimeSnapshot, 0, len(sessions))
		for _, session := range sessions {
			if session.Ctrl != nil {
				active = append(active, session)
			}
		}
		if len(active) >= 2 {
			for _, session := range active {
				status, running := host.CatalogControllerStatus(session.Ctrl, session.Activity)
				if session.State != nil {
					status, running = host.CatalogStateStatus(*session.State, session.Activity)
				}
				path := strings.TrimSpace(session.SessionPath)
				// tl1330: the raw transcript id ("<stamp>-<provider>-<model>"
				// plus "-recovery-<hash>" on forked copies) is an internal name
				// that read as a leaked model string; child rows carry the
				// friendly display chain instead.
				sessionLabel := host.SessionDisplayLabelForPath(path, label)
				if session.Open {
					node.Open = true
					if node.SessionPath == "" {
						node.SessionPath = path
					}
				}
				node.Children = append(node.Children, tabcore.ProjectNode{
					Key: projectSessionNodeKey(host, scope, path), Kind: sessionKind, Label: sessionLabel,
					Root: workspaceRoot, TopicID: topicID, SessionPath: path,
					Open: session.Open, Running: running, Status: status,
					TurnsState: string(sessioncatalog.TurnsUnknown), Health: string(sessioncatalog.HealthOK),
					Children: []tabcore.ProjectNode{},
				})
			}
			if node.SessionPath == "" {
				node.SessionPath = strings.TrimSpace(active[0].SessionPath)
			}
			// 父行运行状态保持中性：多活跃时状态看子行，父行不合并（拆行合同）。
		} else {
			// 单活跃或纯副本：聚合进唯一逻辑行（352 语义收窄——恰一个活跃记录时
			// 副本零贡献，活跃权威，遗留 activity 不再覆盖活跃状态；纯副本 topic
			// 沿用全量聚合保持行可见）。
			contributors := sessions
			if len(active) == 1 {
				contributors = active
			}
			sessionPath := ""
			openPath := ""
			idleStatus := ""
			runningStatus := ""
			for _, session := range contributors {
				status, running := host.CatalogControllerStatus(session.Ctrl, session.Activity)
				if session.State != nil {
					status, running = host.CatalogStateStatus(*session.State, session.Activity)
				}
				if path := strings.TrimSpace(session.SessionPath); path != "" {
					if sessionPath == "" {
						sessionPath = path
					}
					if session.Open && openPath == "" {
						openPath = path
					}
				}
				if session.Open {
					node.Open = true
				}
				if running {
					node.Running = true
					if runningStatus == "" {
						runningStatus = status
					}
				} else if idleStatus == "" {
					idleStatus = status
				}
			}
			if runningStatus != "" {
				node.Status = runningStatus
			} else {
				node.Status = idleStatus
			}
			node.SessionPath = openPath
			if node.SessionPath == "" {
				node.SessionPath = sessionPath
			}
		}
		// Task 550 ③: one stable visibility rule for unnamed tabs. A
		// default-titled idle topic with no transcript content renders only in
		// the tab bar — in every snapshot, whatever the render timing and
		// whatever the catalog repair state. Emitting it only inside some
		// windows (fresh index, repair churn) was the "ghost new session"
		// flash; skipping it here keeps every downstream channel (runtime
		// events, page merge, metadata fallback) consistent from one rule.
		if RuntimeTopicRowIsBlank(node, sessions) {
			continue
		}
		out = append(out, node)
	}
	return out, sessionsByTopic
}

// projectSessionNodeKey keys a session child row (tl1330 display chain rides
// on the label, not the key).
func projectSessionNodeKey(host CatalogViewHost, scope, sessionPath string) string {
	sum := sha256.Sum256([]byte(host.SessionRuntimeKey(sessionPath)))
	return scope + "_session_" + hex.EncodeToString(sum[:8])
}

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

// RuntimeTopicRowIsBlank reports whether a runtime topic row is an unnamed
// tab: default-or-empty title, no runtime work, and no conversation content
// in any of its transcripts. The rule is a pure function of the snapshot and
// the transcript files, so the same data yields the same row set on every
// re-render (task 550 ③). Runtime-only rows never carry Pinned, but the
// check keeps the guard total.
func RuntimeTopicRowIsBlank(node tabcore.ProjectNode, sessions []CatalogRuntimeSnapshot) bool {
	if node.Pinned || node.Running || strings.TrimSpace(node.Status) != "" {
		return false
	}
	if !IsDefaultTopicTitle(node.Label) && strings.TrimSpace(node.Label) != "" {
		return false
	}
	for _, snap := range sessions {
		if path := strings.TrimSpace(snap.SessionPath); path != "" && !RuntimeSessionTranscriptBlank(path) {
			return false
		}
	}
	return true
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

// WithLiveTopics restores topics the catalog does not (yet) carry. A tab is
// authoritative for its own existence, while the catalog is a projection that
// can lag a fresh session, fall behind a stalled writer, or run degraded — and
// the sidebar must never hide a conversation this app is running. Only an
// uncursored page merges, so keyset pagination past it stays the catalog's.
func WithLiveTopics(host CatalogViewHost, catalog *sessioncatalog.Catalog, f tabcore.DesktopProjectFile, req ProjectTopicPageRequest, page ProjectTopicPage) ProjectTopicPage {
	if strings.TrimSpace(req.Cursor) != "" {
		return page
	}
	indexed := make(map[string]bool, len(page.Items))
	for _, item := range page.Items {
		indexed[item.TopicID] = true
	}
	query := strings.ToLower(strings.TrimSpace(req.Query))
	live := []tabcore.ProjectNode{}
	runtimeNodes, sessionsByTopic := RuntimeOnlyProjectTopicsWithSessions(host, req.Scope, req.WorkspaceRoot)
	ctx, cancel := host.CatalogReadContext()
	defer cancel()
	reqScope, reqRoot := NormalizeDesktopTopicScope(req.Scope, req.WorkspaceRoot)
	for _, node := range runtimeNodes {
		if indexed[node.TopicID] {
			continue
		}
		// 983: the gate above can still miss transiently (one GetSession error
		// per snapshot keeps the tab's opinion). Before any off-page rule may
		// keep the row, re-check the catalog filing: a conversation the catalog
		// files under another scope (or another project) belongs on that
		// page's ordinary row, never as a runtime row on this one — that
		// double-paint is the Global-top bubble. Catalog-unknown sessions
		// keep the tab's opinion (740 lag contract), so a fresh live session
		// is never hidden.
		if LiveTopicFiledElsewhere(ctx, catalog, sessionsByTopic[node.TopicID], reqScope, reqRoot) {
			continue
		}
		// A restored tab may still carry a legacy topic ID for a recovery
		// session the catalog re-anchored onto the root logical topic. That
		// logical row already represents the conversation, so a second
		// runtime-only row would break the one-row ordinary-list contract.
		if LiveTopicProjectedOnPage(ctx, catalog, sessionsByTopic[node.TopicID], indexed) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(node.Label), query) {
			continue
		}
		live = append(live, node)
	}
	if len(live) == 0 {
		return page
	}
	deleted := map[string]bool{}
	for _, topicID := range f.DeletedTopics {
		deleted[topicID] = true
	}
	created := host.LoadTopicCreatedAts(tabcore.TopicTitleRoot(req.Scope, req.WorkspaceRoot))
	kept := page.Items[:0:0]
	for _, node := range live {
		if deleted[node.TopicID] {
			continue
		}
		node.RuntimeOnly = true
		node.CreatedAt = tabcore.TopicCreatedAtForTree(created, node.TopicID)
		node.LastActivityAt = node.CreatedAt
		kept = append(kept, node)
	}
	page.Items = append(kept, page.Items...)
	return page
}

func CatalogTopicPage(host CatalogViewHost, catalog *sessioncatalog.Catalog, f tabcore.DesktopProjectFile, req ProjectTopicPageRequest) (ProjectTopicPage, error) {
	out := ProjectTopicPage{Items: []tabcore.ProjectNode{}}
	manualOrder := ManualTopicOrderFor(f, req.Scope, req.WorkspaceRoot)
	limit := req.Limit
	if limit <= 0 {
		limit = sessioncatalog.DefaultLimit
	}
	if limit > sessioncatalog.MaxLimit {
		limit = sessioncatalog.MaxLimit
	}
	topicOverlays, sessionOverlays := CatalogRuntimeOverlays(host)
	ctx, cancel := host.CatalogReadContext()
	defer cancel()
	// Workspace-wide preference collapses cross-topic recovery replicas that
	// share a lineage but were indexed as separate topic rows.
	preferred, prefErr := catalog.PreferredOrdinarySessionPaths(ctx, req.Scope, req.WorkspaceRoot)
	if prefErr != nil {
		preferred = nil
	}
	cursor := req.Cursor
	// Keep scanning past pages that are entirely idle recovery copies so the
	// sidebar never shows an empty "no sessions" state when later pages still
	// have ordinary topics.
	for {
		page, err := catalog.ListTopics(ctx, sessioncatalog.TopicPageRequest{
			Scope: req.Scope, WorkspaceRoot: req.WorkspaceRoot, Cursor: cursor,
			Limit: limit, Query: req.Query, TimeFilter: req.TimeFilter, SortMode: req.SortMode,
			ManualOrder: manualOrder,
		})
		if err != nil {
			return out, err
		}
		out.Revision = page.Revision
		for i, topic := range page.Items {
			node, ok := ProjectNodeFromCatalogTopic(host, topic, topicOverlays, sessionOverlays, preferred)
			if !ok {
				continue
			}
			out.Items = append(out.Items, node)
			if len(out.Items) == limit {
				if i+1 < len(page.Items) || page.NextCursor != "" {
					out.NextCursor = EncodeProjectTopicCursor(topic, req.SortMode, manualOrder)
				}
				return out, nil
			}
		}
		if page.NextCursor == "" {
			out.NextCursor = ""
			return out, nil
		}
		cursor = page.NextCursor
	}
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
