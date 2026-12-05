package main

import (
	"context"

	"os"

	"path/filepath"

	"slices"

	"sort"

	"strings"

	"sync"

	"time"

	"reasonix/internal/agent"

	"reasonix/internal/control"

	"reasonix/internal/event"

	"reasonix/internal/sessioncatalog"
)

// Sidebar reads are bound so a starved connection pool or a slow projection

// degrades into a stale page the next revision repairs, instead of a Wails call

// that never returns and a tree that never moves again.

const sessionCatalogReadTimeout = 10 * time.Second

func (a *App) catalogReadContext() (context.Context, context.CancelFunc) {

	return context.WithTimeout(a.bootContext(), sessionCatalogReadTimeout)

}

type catalogRuntimeSnapshot struct {
	scope string

	workspaceRoot string

	topicID string

	sessionPath string

	activity string

	topicTitle string

	topicTitleSource string

	ctrl control.SessionAPI

	state *event.RuntimeStateSnapshot

	open bool
}

type catalogRuntimeOverlay struct {
	open bool

	running bool

	status string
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

// applyCatalogFiledIdentity is the 740 attribution authority gate: a runtime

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

// holding the bound path, and the render side (runtimeProjectTopicNodes) has

// always treated ctrl.SessionPath() as the path authority. The gate aligns

// with that fallback: without it an empty tab path skipped correction forever

// and the tab's global opinion bubbled the project-filed conversation onto

// the Global top level with a live dot.

func (a *App) applyCatalogFiledIdentity(snapshots []catalogRuntimeSnapshot) {

	if len(snapshots) == 0 {

		return

	}

	catalog := a.sessionCatalog.Load()

	if catalog == nil {

		return

	}

	ctx, cancel := a.catalogReadContext()

	defer cancel()

	for i := range snapshots {

		path := strings.TrimSpace(snapshots[i].sessionPath)

		if path == "" && snapshots[i].ctrl != nil {

			path = strings.TrimSpace(snapshots[i].ctrl.SessionPath())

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

		scope, root := normalizeDesktopTopicScope(record.Scope, record.WorkspaceRoot)

		if snapshots[i].scope == scope && snapshots[i].workspaceRoot == root && snapshots[i].topicID == filed {

			continue

		}

		snapshots[i].scope, snapshots[i].workspaceRoot, snapshots[i].topicID = scope, root, filed

	}

}

func (a *App) catalogRuntimeOverlays() (map[string]catalogRuntimeOverlay, map[string]catalogRuntimeOverlay) {

	topics := map[string]catalogRuntimeOverlay{}

	sessions := map[string]catalogRuntimeOverlay{}

	for _, snap := range a.catalogRuntimeSnapshots() {

		path := strings.TrimSpace(snap.sessionPath)

		if snap.ctrl != nil {

			if path == "" {

				path = snap.ctrl.SessionPath()

			}

		}

		status, running := catalogControllerStatus(snap.ctrl, snap.activity)

		overlay := catalogRuntimeOverlay{open: snap.open, running: running, status: status}

		key := topicSummaryKey(snap.scope, snap.workspaceRoot, snap.topicID)

		current := topics[key]

		current.open = current.open || overlay.open

		current.running = current.running || overlay.running

		if current.status == "" {

			current.status = overlay.status

		}

		topics[key] = current

		if path != "" {

			sessions[sessionRuntimeKey(path)] = overlay

		}

	}

	return topics, sessions

}

func (a *App) metadataProjectTopics(scope, workspaceRoot string) []ProjectNode {

	f := loadProjectsFile()

	deleted := map[string]bool{}

	for _, topicID := range f.DeletedTopics {

		deleted[topicID] = true

	}

	ids := f.GlobalTopics

	pinnedIDs := f.GlobalPinnedTopics

	manualOrder := f.GlobalManualTopicOrder

	titleRoot := ""

	projectColor := normalizeProjectColor(f.GlobalColor)

	if scope == "project" {

		ids = nil

		pinnedIDs = nil

		manualOrder = false

		titleRoot = workspaceRoot

		for _, project := range f.Projects {

			if sameProjectRoot(project.Root, workspaceRoot) {

				ids = project.Topics

				pinnedIDs = project.PinnedTopics

				manualOrder = project.ManualTopicOrder

				projectColor = project.Color

				break

			}

		}

	}

	titles := loadTopicTitles(titleRoot)

	sources := loadTopicTitleSources(titleRoot)

	created := loadTopicCreatedAts(titleRoot)

	topicOverlays, _ := a.catalogRuntimeOverlays()

	runtimeNodes := a.runtimeOnlyProjectTopics(scope, workspaceRoot)

	runtimeByTopic := map[string]ProjectNode{}

	for _, node := range runtimeNodes {

		runtimeByTopic[node.TopicID] = node

	}

	out := []ProjectNode{}

	seen := map[string]bool{}

	// 注册面 = Topics ∪ PinnedTopics（tl1283 归属面同款）：仅置顶的 topic

	// 照常出投影；标题表只查 title 不扩集合（tl1331 G10）。

	for sortOrder, topicID := range pinnedTopicIDs(orderedTopicIDs(slices.Concat(ids, pinnedIDs)), pinnedIDs) {

		if !manualOrder {

			sortOrder = -1

		}

		if deleted[topicID] {

			continue

		}

		seen[topicID] = true

		title := strings.TrimSpace(titles[topicID])

		if title == "" {

			title = defaultTopicTitle

		}

		kind := "topic"

		if scope != "project" {

			kind = "global_topic"

		}

		overlay := topicOverlays[topicSummaryKey(scope, workspaceRoot, topicID)]

		shellPath, shellActivity := a.catalogSessionShellForTopic(scope, workspaceRoot, topicID)

		node := ProjectNode{

			Key: kind + "_" + topicID, Kind: kind,

			Label: a.localizedTopicTitle(title, sources[topicID]), Root: workspaceRoot,

			TopicID: topicID, ProjectColor: projectColor,

			SessionPath: shellPath,

			CreatedAt: topicCreatedAtForTree(created, topicID), Pinned: containsDesktopString(pinnedIDs, topicID), SortOrder: sortOrder,

			// tl1485e: without this the FE lastActivityAt||createdAt fallback

			// displayed the topic's creation age forever (the "1 个月" form)

			// while the catalog row was fresh.

			LastActivityAt: shellActivity,

			Open: overlay.open, Running: overlay.running, Status: overlay.status,

			TurnsState: string(sessioncatalog.TurnsUnknown), Health: string(sessioncatalog.HealthOK),

			Children: []ProjectNode{},
		}

		if runtimeNode, ok := runtimeByTopic[topicID]; ok {

			node.Open = runtimeNode.Open

			node.Running = runtimeNode.Running

			node.Status = runtimeNode.Status

			node.Children = runtimeNode.Children

		}

		a.fillNodeModel(&node)

		out = append(out, node)

	}

	for _, runtimeNode := range runtimeNodes {

		if seen[runtimeNode.TopicID] || deleted[runtimeNode.TopicID] {

			continue

		}

		runtimeNode.RuntimeOnly = true

		a.fillNodeModel(&runtimeNode)

		out = append(out, runtimeNode)

	}

	return out

}

// fillNodeModel (task 274 ①) stamps a tree row with the session's current

// model when this host can see its runtime — the same collabSessionInfo probe

// the directory rows use, so the sidebar and list_addressable_sessions can

// never disagree. Rows whose runtime is invisible stay unstamped on ModelRef

// (no guess about the live value), but tl1387 stamps MetaModel from the

// session sidecar (BranchMeta.Model — the creation-time model) so the row

// hover stays usable for sessions with no visible runtime (user ruling

// 20261104 13:1x/14:0x: hover fallback = last known live value > meta model

// 「创建时」; the live/creation distinction rides the two separate fields).

func (a *App) fillNodeModel(node *ProjectNode) {

	if node == nil || node.SessionPath == "" {

		return

	}

	contact := agent.SessionContactID(node.SessionPath)

	if contact != "" {

		// tl1547 (A2): the Provider stamp is gone with its last FE consumer —

		// the row renders no inline provider tag anymore and the hover resolves

		// display names from the ref itself. The provider half of the probe

		// keeps feeding the collab SessionInfo tool face.

		if ref, _, known := a.collabSessionInfo(contact); known {

			node.ModelRef = ref

			return

		}

	}

	node.MetaModel = cachedSessionMetaModel(node.SessionPath)

}

// metaModelCache memoizes the creation-time model per session path. The value

// is BranchMeta.Model — stamped at session creation (fork/new) and never the

// live selector value, so a stable path-keyed cache is semantically exact:

// a continued/forked session gets a NEW path and reads fresh. Bounded: past

// the cap the whole map resets (sidebar-sized workloads never approach it).

var metaModelCacheMu sync.Mutex

var metaModelCache = map[string]string{}

const metaModelCacheCap = 4096

func cachedSessionMetaModel(sessionPath string) string {

	metaModelCacheMu.Lock()

	if model, ok := metaModelCache[sessionPath]; ok {

		metaModelCacheMu.Unlock()

		return model

	}

	metaModelCacheMu.Unlock()

	meta, _, err := agent.LoadBranchMeta(sessionPath)

	if err != nil {

		return ""

	}

	model := strings.TrimSpace(meta.Model)

	if model == "" {

		return ""

	}

	metaModelCacheMu.Lock()

	if len(metaModelCache) >= metaModelCacheCap {

		metaModelCache = map[string]string{}

	}

	metaModelCache[sessionPath] = model

	metaModelCacheMu.Unlock()

	return model

}

func (a *App) runtimeOnlyProjectTopics(scope, workspaceRoot string) []ProjectNode {

	nodes, _ := a.runtimeOnlyProjectTopicsWithSessions(scope, workspaceRoot)

	return nodes

}

// runtimeOnlyProjectTopicsWithSessions also reports each runtime topic's known

// session paths so callers can resolve the topics those sessions project onto

// in the catalog (a restored tab may carry a legacy topic ID for a re-anchored

// recovery lineage).

func (a *App) runtimeOnlyProjectTopicsWithSessions(scope, workspaceRoot string) ([]ProjectNode, map[string][]string) {

	snapshots := []catalogRuntimeSnapshot{}

	for _, snapshot := range a.catalogRuntimeSnapshots() {

		if scope == "project" {

			if snapshot.scope != "project" || !sameProjectRoot(snapshot.workspaceRoot, workspaceRoot) {

				continue

			}

		} else if snapshot.scope == "project" {

			continue

		}

		snapshots = append(snapshots, snapshot)

	}

	return a.runtimeProjectTopicNodes(scope, workspaceRoot, snapshots)

}

func (a *App) runtimeProjectTopicNodes(scope, workspaceRoot string, snapshots []catalogRuntimeSnapshot) ([]ProjectNode, map[string][]string) {

	byTopic := map[string][]catalogRuntimeSnapshot{}

	sessionsByTopic := map[string][]string{}

	for _, snapshot := range snapshots {

		if snapshot.sessionPath == "" && snapshot.ctrl != nil {

			snapshot.sessionPath = snapshot.ctrl.SessionPath()

		}

		byTopic[snapshot.topicID] = append(byTopic[snapshot.topicID], snapshot)

		if path := strings.TrimSpace(snapshot.sessionPath); path != "" {

			sessionsByTopic[snapshot.topicID] = append(sessionsByTopic[snapshot.topicID], path)

		}

	}

	topicIDs := make([]string, 0, len(byTopic))

	for topicID := range byTopic {

		topicIDs = append(topicIDs, topicID)

	}

	sort.Strings(topicIDs)

	out := []ProjectNode{}

	for _, topicID := range topicIDs {

		sessions := byTopic[topicID]

		sort.Slice(sessions, func(i, j int) bool { return sessions[i].sessionPath < sessions[j].sessionPath })

		kind := "topic"

		sessionKind := "session"

		if scope != "project" {

			kind = "global_topic"

			sessionKind = "global_session"

		}

		label := defaultTopicTitle

		if strings.TrimSpace(sessions[0].topicTitle) != "" {

			label = sessions[0].topicTitle

		}

		node := ProjectNode{

			Key: kind + "_" + topicID, Kind: kind, Label: a.localizedTopicTitle(label, sessions[0].topicTitleSource),

			Root: workspaceRoot, TopicID: topicID, TurnsState: string(sessioncatalog.TurnsUnknown),

			Health: string(sessioncatalog.HealthOK), Children: []ProjectNode{},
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

		active := make([]catalogRuntimeSnapshot, 0, len(sessions))

		for _, session := range sessions {

			if session.ctrl != nil {

				active = append(active, session)

			}

		}

		if len(active) >= 2 {

			for _, session := range active {

				status, running := catalogControllerStatus(session.ctrl, session.activity)

				if session.state != nil {

					status, running = catalogStateStatus(*session.state, session.activity)

				}

				path := strings.TrimSpace(session.sessionPath)

				// tl1330: the raw transcript id ("<stamp>-<provider>-<model>"

				// plus "-recovery-<hash>" on forked copies) is an internal name

				// that read as a leaked model string; child rows carry the

				// friendly display chain instead.

				sessionLabel := a.sessionDisplayLabelForPath(path, label)

				if session.open {

					node.Open = true

					if node.SessionPath == "" {

						node.SessionPath = path

					}

				}

				node.Children = append(node.Children, ProjectNode{

					Key: projectSessionNodeKey(scope, path), Kind: sessionKind, Label: sessionLabel,

					Root: workspaceRoot, TopicID: topicID, SessionPath: path,

					Open: session.open, Running: running, Status: status,

					TurnsState: string(sessioncatalog.TurnsUnknown), Health: string(sessioncatalog.HealthOK),

					Children: []ProjectNode{},
				})

			}

			if node.SessionPath == "" {

				node.SessionPath = strings.TrimSpace(active[0].sessionPath)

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

				status, running := catalogControllerStatus(session.ctrl, session.activity)

				if session.state != nil {

					status, running = catalogStateStatus(*session.state, session.activity)

				}

				if path := strings.TrimSpace(session.sessionPath); path != "" {

					if sessionPath == "" {

						sessionPath = path

					}

					if session.open && openPath == "" {

						openPath = path

					}

				}

				if session.open {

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

		if runtimeTopicRowIsBlank(node, sessions) {

			continue

		}

		out = append(out, node)

	}

	return out, sessionsByTopic

}

func (a *App) metadataTopicPage(req ProjectTopicPageRequest) ProjectTopicPage {

	items := a.metadataProjectTopics(req.Scope, req.WorkspaceRoot)

	manualOrder := manualTopicOrderFor(req.Scope, req.WorkspaceRoot)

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

		return projectTopicLess(items[i], items[j], req.SortMode, manualOrder)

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

					projectTopicSortValue(item.CreatedAt, item.LastActivityAt, req.SortMode), item.TopicID,
				)

			} else {

				after, err = sessioncatalog.TopicSortKeyAfterCursor(

					req.Cursor, item.Pinned,

					projectTopicSortValue(item.CreatedAt, item.LastActivityAt, req.SortMode), item.TopicID,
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

	page := ProjectTopicPage{Items: append([]ProjectNode(nil), items[start:end]...)}

	if end < len(items) && end > start {

		page.NextCursor = "meta:" + items[end-1].TopicID

	}

	return page

}

func (a *App) projectNodeFromCatalogTopic(topic sessioncatalog.TopicRecord, topicOverlays, sessionOverlays map[string]catalogRuntimeOverlay, preferred map[string]struct{}) (ProjectNode, bool) {

	kind := "topic"

	if topic.Scope == "global" {

		kind = "global_topic"

	}

	recoveryOnly := topic.RecoveryState == "recovery_only" && recoveryOnlyHasContent(topic.Sessions)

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

	overlay := topicOverlays[topicSummaryKey(topic.Scope, topic.WorkspaceRoot, topic.TopicID)]

	node := ProjectNode{

		Key: kind + "_" + topic.TopicID, Kind: kind, Label: a.localizedTopicTitle(topic.Title, topic.TitleSource),

		Root: topic.WorkspaceRoot, TopicID: topic.TopicID, Turns: topic.Turns,

		// RepresentativePath is the topic's automatic open target (the

		// canonical main transcript). Surfacing it here lets session-scoped

		// context-menu actions — e.g. "merge recovery copies" — work on

		// topics that were never opened in this window.

		SessionPath: topic.RepresentativePath,

		Preview: topicSessionPreview(topic.Sessions, topic.RepresentativePath),

		TurnsState: string(topic.TurnsState), Health: string(topic.Health),

		CreatedAt: topic.CreatedAt, LastActivityAt: topic.LastActivityAt,

		Pinned: topic.Pinned, SortOrder: topic.SortOrder,

		Recovered: recoveryOnly || canonicalRecovery, RecoveryState: recoveryState,

		RecoveryBranchCount: recoveryBranchCount, RecoveryUnresolvedCount: recoveryUnresolvedCount,

		RecoveryCleanupEligibleCount: recoveryCleanupEligibleCount,

		Open: overlay.open, Running: overlay.running, Status: overlay.status,

		// Ordinary tree is zero-config: never surface recovery counts, badges,

		// or forced-handling status. History "other saved versions" owns that.

		Children: []ProjectNode{},
	}

	// Fall back to topic-local preference when the workspace map is unavailable

	// so multi-fork topics still collapse instead of listing every replica.

	localPreferred := preferred

	if localPreferred == nil {

		localPreferred = sessioncatalog.PreferredOrdinarySessionPaths(topic.Sessions)

	}

	visible := make([]sessioncatalog.SessionRecord, 0, len(topic.Sessions))

	runtimeSessions := make([]runtimeSessionStatus, 0, len(topic.Sessions))

	for _, session := range topic.Sessions {

		sessionOverlay := sessionOverlays[sessionRuntimeKey(session.Path)]

		// Aggregate open/running state from every physical member onto the

		// single logical row — never expand recovery runtimes as children.

		if sessionOverlay.open {

			node.Open = true

		}

		if sessionOverlay.running {

			node.Running = true

			if node.Status == "" {

				node.Status = sessionOverlay.status

			}

		}

		// 1.23 ordinary-list contract: hide idle covered copies and non-

		// preferred conflict forks. Open/running recovery is still not a

		// second row — status is already aggregated above.

		if !sessioncatalog.OrdinaryTreeSession(session, false, false, localPreferred) {

			continue

		}

		visible = append(visible, session)

		runtimeSessions = append(runtimeSessions, runtimeSessionStatus{

			Open: sessionOverlay.open, Running: sessionOverlay.running,
		})

	}

	summary := topicSummaryFromCatalogTopic(topic, visible)

	if !recoveryOnly && topicHiddenAsRecoveryOnly(summary, topic.Pinned, append(runtimeSessions, runtimeSessionStatus{

		Open: overlay.open || node.Open, Running: overlay.running || node.Running,
	})) {

		return ProjectNode{Children: []ProjectNode{}}, false

	}

	if a.ordinaryTreeHidesBlankShell(topic, overlay.running || node.Running) {

		return ProjectNode{Children: []ProjectNode{}}, false

	}

	// After filtering non-preferred recovery forks, a topic may have nothing

	// left. A recovery-only topic still gets one logical row so the user can

	// reach its saved content; the physical copies remain history-only.

	if len(visible) == 0 {

		if recoveryOnly {

			representative := recoveryOnlyRepresentative(topic.Sessions)

			node.Recovered = true

			node.Turns = representative.Turns

			node.Preview = strings.TrimSpace(representative.Preview)

			node.SessionPath = representative.Path

			return node, true

		}

		if topic.Pinned || overlay.open || overlay.running || node.Open || node.Running {

			return node, true

		}

		return ProjectNode{Children: []ProjectNode{}}, false

	}

	// Ordinary list is always one logical row. Multiple normal non-recovery

	// sessions under one topic also collapse: open/running already aggregated.

	// History "other saved versions" is the only place physical forks appear.

	if live := a.liveSessionPathForTopic(topic.Scope, topic.WorkspaceRoot, topic.TopicID); live != "" {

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

// runtimeTopicRowIsBlank reports whether a runtime topic row is an unnamed

// tab: default-or-empty title, no runtime work, and no conversation content

// in any of its transcripts. The rule is a pure function of the snapshot and

// the transcript files, so the same data yields the same row set on every

// re-render (task 550 ③). Runtime-only rows never carry Pinned, but the

// check keeps the guard total.

func runtimeTopicRowIsBlank(node ProjectNode, sessions []catalogRuntimeSnapshot) bool {

	if node.Pinned || node.Running || strings.TrimSpace(node.Status) != "" {

		return false

	}

	if !isDefaultTopicTitle(node.Label) && strings.TrimSpace(node.Label) != "" {

		return false

	}

	for _, session := range sessions {

		if path := strings.TrimSpace(session.sessionPath); path != "" && !runtimeSessionTranscriptBlank(path) {

			return false

		}

	}

	return true

}

// runtimeSessionTranscriptBlank reports whether one transcript holds no

// conversation. Missing and zero-byte files are blank — a freshly rotated

// session has no file yet and a never-used tab persists a zero-byte stub —

// so both read as blank no matter when the snapshot runs. An existing file

// that cannot be decoded keeps the row: render filtering stays conservative,

// and only the discard path owns the strict sessionPathHasNoContent

// semantics.

//

// tl1228: the content answer comes from agent's bounded probe (same verdict

// as the LoadSession+HasContent it replaces, none of the payload

// materialization — this check runs per transcript row on tree renders). The

// Err variant preserves this caller's own error direction: undecodable input

// keeps the row, exactly what the replaced LoadSession error branch did.

func runtimeSessionTranscriptBlank(path string) bool {

	path = strings.TrimSpace(path)

	if path == "" {

		return true

	}

	resolved, ok := pinnedTabSessionPath(filepath.Dir(path), path)

	if !ok {

		return false

	}

	info, err := os.Stat(resolved)

	if err != nil {

		return true

	}

	if info.IsDir() {

		return false

	}

	if info.Size() == 0 {

		return true

	}

	has, err := agent.ProbeSessionConversationContent(resolved)

	if err != nil {

		return false

	}

	return !has

}

// ordinaryTreeHidesBlankShell is the one stable visibility rule for unnamed

// catalog topics (task 550 ③). A default-titled topic holding no conversation

// content — no turns and no preview in any of its sessions — is a blank tab:

// it renders only in the tab bar, regardless of render timing, catalog

// repair state, or whether a tab currently holds it open. Renaming (the

// auto title after the first turn) is the single visible transition, and a

// pinned topic stays an explicit user row.

func (a *App) ordinaryTreeHidesBlankShell(topic sessioncatalog.TopicRecord, running bool) bool {

	if topic.Pinned || topic.Turns > 0 || running {

		return false

	}

	if !isDefaultTopicTitle(topic.Title) && strings.TrimSpace(topic.Title) != "" {

		return false

	}

	for _, session := range topic.Sessions {

		if session.Turns > 0 || strings.TrimSpace(session.Preview) != "" {

			return false

		}

	}

	return true

}

func topicSummaryFromCatalogTopic(topic sessioncatalog.TopicRecord, visible []sessioncatalog.SessionRecord) topicSummary {

	summary := topicSummary{Turns: topic.Turns, LastActivityAt: topic.LastActivityAt}

	if len(visible) == 0 {

		// Catalog still has only covered recovery copies for this topic.

		if topic.RecoveryState == "recovery_only" {

			summary.HasRecoveryOnly = true

		}

		return summary

	}

	for _, session := range visible {

		if session.RecoveryCopy {

			summary.HasRecoveryOnly = true

			continue

		}

		if session.Recovered || strings.TrimSpace(session.RecoveryDigest) != "" {

			summary.HasAdoptedRecovery = true

			if session.Turns > summary.AdoptedRecoveryTurns {

				summary.AdoptedRecoveryTurns = session.Turns

			}

			continue

		}

		summary.HasNormalSession = true

	}

	if topic.RecoveryState == "recovery_only" && !summary.HasNormalSession && !summary.HasAdoptedRecovery {

		summary.HasRecoveryOnly = true

	}

	return summary

}

func (a *App) listProjectTopics(req ProjectTopicPageRequest) (ProjectTopicPage, error) {

	catalog := a.sessionCatalog.Load()

	if catalog == nil {

		return a.metadataTopicPage(req), nil

	}

	availability := a.catalogWorkspaceAvailability(catalog, req.Scope, req.WorkspaceRoot)

	if !availability.usable {

		// A freshly opened catalog cache is live but empty until the first directory

		// scan. Treat that the same as "catalog unavailable" so upgrade does

		// not blank the sidebar that desktop-projects.json still knows about.

		page := a.metadataTopicPage(req)

		page = availability.decorate(page, catalog.Status().Revision)

		return a.withLiveTopics(catalog, req, page), nil

	}

	page, err := a.catalogTopicPage(catalog, req)

	if err != nil {

		return page, err

	}

	// Metadata is a continuity source while some directories are pending or

	// degraded. Once every target has completed, the catalog is authoritative:

	// retaining metadata-only shells would resurrect recovery copies or deleted

	// sessions that the completed scan deliberately folded/removed.

	if !availability.complete {

		page = a.mergeMetadataTopics(req, page)

	}

	page = availability.decorate(page, max(page.Revision, catalog.Status().Revision))

	return a.applyManualOrderFallback(req, a.withLiveTopics(catalog, req, page)), nil

}

// applyManualOrderFallback reorders a manual-sorted first page by the

// desktop-projects.json manual order. The SQLite catalog is synced from that

// json by an async goroutine (#9466), so inside the sync window any re-pull

// rendered the stale catalog order — the root cause of drag-reorder

// "auto-reset" and startup misorder that self-healed a moment later

// (2026-09-01 定判). json is the authoritative order source; the catalog only

// supplies item data. Cursored pages keep the catalog's keyset split.

//

// 698: sortMode no longer opts out. The SQL path already treats the manual

// flag as primary (sort_order ASC with activity only breaking ties), but the

// old mode gate ("manual" or empty only) made this fallback dead code in

// production — the frontend always sends "created", "updated", or "color",

// never "manual". Inside every sync window (drag refresh, activity-event

// re-pull, startup before the first metadata sync) the stale catalog order

// won again and dragged order appeared to snap back.

func (a *App) applyManualOrderFallback(req ProjectTopicPageRequest, page ProjectTopicPage) ProjectTopicPage {

	if strings.TrimSpace(req.Cursor) != "" || len(page.Items) < 2 {

		return page

	}

	f := loadProjectsFile()

	var order []string

	manual := false

	if scope, _ := normalizeDesktopTopicScope(req.Scope, req.WorkspaceRoot); scope == "global" {

		order, manual = f.GlobalTopics, f.GlobalManualTopicOrder

	} else {

		root := strings.TrimSpace(req.WorkspaceRoot)

		for i := range f.Projects {

			if strings.EqualFold(strings.TrimSpace(f.Projects[i].Root), root) {

				order, manual = f.Projects[i].Topics, f.Projects[i].ManualTopicOrder

				break

			}

		}

	}

	if !manual || len(order) == 0 {

		return page

	}

	rank := make(map[string]int, len(order))

	for i, id := range order {

		if _, dup := rank[id]; !dup {

			rank[id] = i

		}

	}

	if len(rank) == 0 {

		return page

	}

	items := page.Items

	sort.SliceStable(items, func(i, j int) bool {

		ri, oki := rank[items[i].TopicID]

		rj, okj := rank[items[j].TopicID]

		if oki != okj {

			return oki // rows missing from the manual list sink to the tail

		}

		if oki && okj {

			return ri < rj

		}

		return false

	})

	page.Items = items

	return page

}

func normalizeDesktopTopicScope(scope, workspaceRoot string) (string, string) {

	if strings.TrimSpace(scope) != "project" {

		return "global", ""

	}

	return "project", strings.TrimSpace(workspaceRoot)

}

// withLiveTopics restores topics the catalog does not (yet) carry. A tab is

// authoritative for its own existence, while the catalog is a projection that

// can lag a fresh session, fall behind a stalled writer, or run degraded — and

// the sidebar must never hide a conversation this app is running. Only an

// uncursored page merges, so keyset pagination past it stays the catalog's.

func (a *App) withLiveTopics(catalog *sessioncatalog.Catalog, req ProjectTopicPageRequest, page ProjectTopicPage) ProjectTopicPage {

	if strings.TrimSpace(req.Cursor) != "" {

		return page

	}

	indexed := make(map[string]bool, len(page.Items))

	for _, item := range page.Items {

		indexed[item.TopicID] = true

	}

	query := strings.ToLower(strings.TrimSpace(req.Query))

	live := []ProjectNode{}

	runtimeNodes, sessionsByTopic := a.runtimeOnlyProjectTopicsWithSessions(req.Scope, req.WorkspaceRoot)

	ctx, cancel := a.catalogReadContext()

	defer cancel()

	reqScope, reqRoot := normalizeDesktopTopicScope(req.Scope, req.WorkspaceRoot)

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

		if liveTopicFiledElsewhere(ctx, catalog, sessionsByTopic[node.TopicID], reqScope, reqRoot) {

			continue

		}

		// A restored tab may still carry a legacy topic ID for a recovery

		// session the catalog re-anchored onto the root logical topic. That

		// logical row already represents the conversation, so a second

		// runtime-only row would break the one-row ordinary-list contract.

		if liveTopicProjectedOnPage(ctx, catalog, sessionsByTopic[node.TopicID], indexed) {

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

	f := loadProjectsFile()

	deleted := map[string]bool{}

	for _, topicID := range f.DeletedTopics {

		deleted[topicID] = true

	}

	created := loadTopicCreatedAts(topicTitleRoot(req.Scope, req.WorkspaceRoot))

	kept := page.Items[:0:0]

	for _, node := range live {

		if deleted[node.TopicID] {

			continue

		}

		node.RuntimeOnly = true

		node.CreatedAt = topicCreatedAtForTree(created, node.TopicID)

		node.LastActivityAt = node.CreatedAt

		kept = append(kept, node)

	}

	page.Items = append(kept, page.Items...)

	return page

}

// liveTopicFiledElsewhere reports whether the catalog files every known

// session of a runtime-only topic outside the requested page's scope/root

// (983). One found-and-differently-filed session is enough to answer yes: the

// catalog filing wins (740), so the row belongs to the other page and must

// not paint here. A session the catalog does not know, a lookup error, or a

// record without a logical topic answers no — the 740 lag contract keeps the

// tab's opinion and the row stays visible rather than hiding a live

// conversation.

func liveTopicFiledElsewhere(ctx context.Context, catalog *sessioncatalog.Catalog, paths []string, reqScope, reqRoot string) bool {

	if catalog == nil || len(paths) == 0 {

		return false

	}

	known := 0

	for _, path := range paths {

		record, found, err := catalog.GetSession(ctx, strings.TrimSpace(path))

		if err != nil || !found {

			continue

		}

		// A record without a logical topic paints no ordinary row on any page

		// (the catalog only draws topic rows), so it can never be evidence

		// that the conversation "belongs elsewhere" — dropping the runtime

		// row on its filing alone would hide the conversation from the

		// sidebar entirely (740: never hide a conversation this app runs).

		if strings.TrimSpace(record.LogicalTopicID) == "" {

			continue

		}

		known++

		scope, root := normalizeDesktopTopicScope(record.Scope, record.WorkspaceRoot)

		if scope == reqScope && (scope != "project" || sameProjectRoot(root, reqRoot)) {

			return false

		}

	}

	return known > 0

}

// liveTopicProjectedOnPage reports whether every catalog-known session of a

// runtime-only topic already projects onto a topic on this page. Any session

// the catalog has not indexed yet keeps the live row (that is the lag case

// withLiveTopics exists for), and an off-page projection also keeps it so an

// open conversation never disappears from the first page.

func liveTopicProjectedOnPage(ctx context.Context, catalog *sessioncatalog.Catalog, paths []string, indexed map[string]bool) bool {

	if catalog == nil || len(paths) == 0 {

		return false

	}

	for _, path := range paths {

		record, ok, err := catalog.GetSession(ctx, path)

		if err != nil || !ok {

			return false

		}

		if !indexed[record.TopicID] {

			return false

		}

	}

	return true

}

func (a *App) catalogTopicPage(catalog *sessioncatalog.Catalog, req ProjectTopicPageRequest) (ProjectTopicPage, error) {

	out := ProjectTopicPage{Items: []ProjectNode{}}

	manualOrder := manualTopicOrderFor(req.Scope, req.WorkspaceRoot)

	limit := req.Limit

	if limit <= 0 {

		limit = sessioncatalog.DefaultLimit

	}

	if limit > sessioncatalog.MaxLimit {

		limit = sessioncatalog.MaxLimit

	}

	topicOverlays, sessionOverlays := a.catalogRuntimeOverlays()

	ctx, cancel := a.catalogReadContext()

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

			node, ok := a.projectNodeFromCatalogTopic(topic, topicOverlays, sessionOverlays, preferred)

			if !ok {

				continue

			}

			out.Items = append(out.Items, node)

			if len(out.Items) == limit {

				if i+1 < len(page.Items) || page.NextCursor != "" {

					out.NextCursor = encodeProjectTopicCursor(topic, req.SortMode, manualOrder)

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

func projectTopicSortValue(createdAt, lastActivityAt int64, sortMode string) int64 {

	if strings.TrimSpace(sortMode) == "created" {

		if createdAt > 0 {

			return createdAt

		}

		return lastActivityAt

	}

	if lastActivityAt > 0 {

		return lastActivityAt

	}

	return createdAt

}

func (a *App) GetTopicSummary(key ProjectTopicKey) (ProjectNode, error) {

	if catalog := a.sessionCatalog.Load(); catalog != nil {

		ctx, cancel := a.catalogReadContext()

		defer cancel()

		topic, ok, err := catalog.GetTopic(ctx, sessioncatalog.TopicKey{

			Scope: key.Scope, WorkspaceRoot: key.WorkspaceRoot, TopicID: key.TopicID,
		})

		if err != nil {

			return ProjectNode{Children: []ProjectNode{}}, err

		}

		if ok {

			topicOverlays, sessionOverlays := a.catalogRuntimeOverlays()

			preferred, _ := catalog.PreferredOrdinarySessionPaths(ctx, key.Scope, key.WorkspaceRoot)

			if node, visible := a.projectNodeFromCatalogTopic(topic, topicOverlays, sessionOverlays, preferred); visible {

				return node, nil

			}

			return ProjectNode{Children: []ProjectNode{}}, nil

		}

	}

	page, err := a.ListProjectTopics(ProjectTopicPageRequest{

		Scope: key.Scope, WorkspaceRoot: key.WorkspaceRoot, Limit: sessioncatalog.MaxLimit,
	})

	if err != nil {

		return ProjectNode{Children: []ProjectNode{}}, err

	}

	for _, node := range page.Items {

		if node.TopicID == key.TopicID {

			return node, nil

		}

	}

	return ProjectNode{Children: []ProjectNode{}}, nil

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

	snapshot := a.GetProjectTreeSnapshot()

	for index := range snapshot.Projects {

		project := &snapshot.Projects[index]

		// The lightweight snapshot carries pinned topic shells for collapsed

		// folders. This compatibility wrapper rebuilds the complete child list,

		// so start clean to avoid duplicating those shells with catalog rows.

		project.Children = []ProjectNode{}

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

			page, err := a.ListProjectTopics(ProjectTopicPageRequest{Scope: scope, WorkspaceRoot: root, Cursor: cursor, Limit: sessioncatalog.MaxLimit})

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

			project.Children = a.metadataProjectTopics(scope, root)

		}

	}

	return snapshot.Projects

}

func (a *App) catalogSessionPathForTopic(scope, workspaceRoot, topicID string) string {

	path, _ := a.catalogSessionShellForTopic(scope, workspaceRoot, topicID)

	return path

}

// catalogSessionShellForTopic resolves a registry shell row's open target and

// the catalog topic's last activity in one GetTopic. Registry rows only know

// the topic id; whenever the catalog has the topic its last_activity_at is the

// activity authority (tl1485e), and the shell falls back to zero so the FE

// keeps its createdAt fallback for topics the catalog has never indexed.

func (a *App) catalogSessionShellForTopic(scope, workspaceRoot, topicID string) (string, int64) {

	if strings.TrimSpace(topicID) == "" {

		return "", 0

	}

	catalog := a.sessionCatalog.Load()

	if catalog == nil {

		return "", 0

	}

	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: scope, WorkspaceRoot: workspaceRoot, TopicID: topicID})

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
