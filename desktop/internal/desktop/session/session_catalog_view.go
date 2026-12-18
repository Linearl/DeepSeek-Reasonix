// session_catalog_view.go — catalog 运行时视图族（tl2011 D 批纯移动拆分后余卷；元数据 topic 视图拆出同包文件）。
// ApplyCatalogFiledIdentity/CatalogRuntimeOverlays/FillNodeModel/RuntimeOnly/RuntimeProjectTopicNodes/RuntimeTopicRowIsBlank/WithLiveTopics/CatalogTopicPage。
// 分层归属=域服务。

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
