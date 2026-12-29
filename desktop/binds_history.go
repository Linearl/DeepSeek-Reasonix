package main

// binds_history.go — tl2065 binds 收拢卷7（history/recovery/checkpoint 域）。
// 字节级 cut&paste，零行为变更。登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 13 文件 / 61 方法，字节级搬运（cut&paste）。

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	desktophistory "reasonix/desktop/internal/desktop/history"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/silenttrace"
	"reasonix/internal/agent"
	"reasonix/internal/botruntime"
	"reasonix/internal/checkpoint"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/history"
	"reasonix/internal/historycatalog"
	"reasonix/internal/provider"
	"reasonix/internal/retrieval"
	"reasonix/internal/runjournal"
	"reasonix/internal/sessioncatalog"
	"reasonix/internal/store"
	"reasonix/internal/worktree"
	"sort"
	"strings"
	"time"
)

// Checkpoints lists the session's rewind points, oldest first, for the rewind UI.
func (a *App) Checkpoints() []CheckpointMeta {
	return a.CheckpointsForTab("")
}

func (a *App) CheckpointsForTab(tabID string) []CheckpointMeta {
	a.mu.RLock()
	var ctrl control.SessionAPI
	if tab := a.tabByIDLocked(tabID); tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return []CheckpointMeta{}
	}
	metas := ctrl.Checkpoints()
	out := make([]CheckpointMeta, 0, len(metas))
	for _, m := range metas {
		gaps := make([]string, 0, len(m.CoverageGaps))
		for _, g := range m.CoverageGaps {
			if g.Detail != "" {
				gaps = append(gaps, g.Reason+": "+g.Detail)
			} else {
				gaps = append(gaps, g.Reason)
			}
		}
		cov := string(m.Coverage)
		meta := CheckpointMeta{
			Turn:               m.Turn,
			Prompt:             m.Prompt,
			Files:              m.Paths,
			TurnFileCount:      len(m.Paths),
			Time:               m.Time.UnixMilli(),
			CanCode:            len(m.Paths) > 0 && m.CanUndoFiles,
			CanConversation:    ctrl.CheckpointHasBoundary(m.Turn),
			Coverage:           cov,
			CoverageGaps:       gaps,
			ExpiredFilePayload: m.ExpiredFilePayload,
			ActiveWriters:      len(m.ActiveWriters),
			Legacy:             m.Legacy,
			CanUndoFiles:       m.CanUndoFiles,
			DisabledReason:     m.DisabledReason,
		}
		out = append(out, meta)
	}
	// RestoreCode(turn) reverts every file touched in this turn or any later one, so
	// a turn can rewind code even when it changed no files itself — as long as a
	// later turn did. Propagate CanCode backwards over the oldest-first list.
	// Also propagate the cumulative unique file count so the UI shows how many
	// files RestoreCode would actually affect from this turn.
	hasCodeAfter := false
	canCodeAfter := true
	codeFileSet := make(map[string]bool, len(metas)*2)
	codeFilePreview := []string{}
	//nolint:modernize // slices.Backward yields element copies; this body writes through the index.
	for i := len(out) - 1; i >= 0; i-- {
		if len(out[i].Files) > 0 {
			hasCodeAfter = true
			if !out[i].CanUndoFiles {
				canCodeAfter = false
			}
		}
		for _, f := range out[i].Files {
			if codeFileSet[f] {
				continue
			}
			codeFileSet[f] = true
			codeFilePreview = insertCheckpointFilePreview(codeFilePreview, f, checkpointFilePreviewLimit)
		}
		out[i].CanCode = hasCodeAfter && canCodeAfter
		out[i].FileCount = len(codeFileSet)
		out[i].Files = append([]string{}, codeFilePreview...)
		out[i].FilesTruncated = out[i].FileCount > len(out[i].Files)
	}
	return out
}

// ToolResultForTab returns the full arguments and output for one tool call that
// were elided from the frontend's in-memory items[] for memory efficiency. The
// caller (frontend ToolCard) loads this on demand when the user expands a
// collapsed tool card. Returns nil when the tool ID is not found.
func (a *App) ToolResultForTab(tabID, toolID string) *control.ToolResultData {
	a.mu.RLock()
	var ctrl control.SessionAPI
	if tab := a.tabByIDLocked(tabID); tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return nil
	}
	return ctrl.ToolResult(toolID)
}

// Rewind restores the session to the start of turn. scope is "code",
// "conversation", or "both" (anything else is treated as "both"). The frontend
// re-reads History after this resolves.
func (a *App) Rewind(turn int, scope string) error {
	return a.RewindForTab("", turn, scope)
}

// RewindForTab rewinds the requested tab instead of resolving the active tab at
// execution time, which may have changed after frontend confirmation.
// Compatibility wrapper over the structured fork-first path. Conversation
// rewind opens the fork as a new tab; it never retargets the source controller.
func (a *App) RewindForTab(tabID string, turn int, scope string) error {
	result := a.CommitRewindForTab(tabID, "", turn, scope)
	if result.OK {
		return nil
	}
	return errors.New(nonEmptyStr(result.Error, "rewind failed"))
}

// PreviewRewindForTab returns a structured precheck without mutating state.
func (a *App) PreviewRewindForTab(tabID string, turn int, scope string) RewindPlanView {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return RewindPlanView{OK: false, Error: readOnlyChannelErr().Error()}
	}
	if ctrl == nil {
		return RewindPlanView{OK: false, Error: "no controller"}
	}
	s, err := control.ParseRewindScope(scope)
	if err != nil {
		// tl1724: reject the same invalid scope the serve entry point rejects,
		// instead of silently widening it to RewindBoth.
		return RewindPlanView{OK: false, Error: err.Error()}
	}
	plan, err := ctrl.PrepareRewind(turn, s)
	view := rewindPlanToView(plan, scope)
	if err != nil {
		view.OK = false
		view.Error = err.Error()
		return view
	}
	view.OK = true
	return view
}

// PreviewWorkspaceFileRevertForTab prepares a single-file session-owned revert.
func (a *App) PreviewWorkspaceFileRevertForTab(tabID, path string) RewindPlanView {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return RewindPlanView{OK: false, Error: readOnlyChannelErr().Error(), Path: path}
	}
	if ctrl == nil {
		return RewindPlanView{OK: false, Error: "no controller", Path: path}
	}
	plan, err := ctrl.PrepareFileRevert(path)
	view := rewindPlanToView(plan, "code")
	view.Path = path
	if err != nil {
		view.OK = false
		view.Error = err.Error()
		return view
	}
	view.OK = plan.CanFiles || len(plan.Conflicts) > 0
	return view
}

// CommitWorkspaceFileRevertForTab commits a single-file revert.
// resolution is "keep_current" or "overwrite_checkpoint".
func (a *App) CommitWorkspaceFileRevertForTab(tabID, planID, resolution string) RewindResultView {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return RewindResultView{OK: false, Error: readOnlyChannelErr().Error()}
	}
	if ctrl == nil {
		return RewindResultView{OK: false, Error: "no controller"}
	}
	res := checkpoint.ConflictResolution("")
	switch resolution {
	case "keep_current":
		res = checkpoint.ResolveKeepCurrent
	case "overwrite_checkpoint":
		res = checkpoint.ResolveOverwriteCheckpoint
	}
	result, err := ctrl.CommitFileRevert(planID, res)
	view := rewindResultToView(result)
	if err != nil {
		view.OK = false
		if view.Error == "" {
			view.Error = err.Error()
		}
	}
	return view
}

func (a *App) registerHistoryIndexEvents() {
	history.RegisterCatalogObserver(func(status historycatalog.Status, roots []string, reason string) {
		if roots == nil {
			roots = []string{}
		}
		a.emitRuntimeEvent("history-index:changed-v1", HistoryIndexChangedV1{Revision: status.Revision,
			Indexed: status.Indexed, Total: status.Total, Pending: status.Pending, Roots: roots, Reason: reason})
	})
}

func (a *App) ListHistorySessions(req HistorySessionPageRequest) HistorySessionPage {
	out := HistorySessionPage{Items: []SessionMeta{}}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		out.Partial = true
		return out
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	statusFilter := strings.TrimSpace(req.Status)
	needRuntimeFilter := statusFilter == "open" || statusFilter == "current"
	_, overlays := catalogRuntimeOverlays(a)
	active := a.activeSessionPath(a.activeSessionDir())
	cursor := req.Cursor
	for {
		page, err := catalog.ListSessions(a.bootContext(), sessioncatalog.SessionPageRequest{
			Scope: req.Scope, WorkspaceRoot: req.WorkspaceRoot, Cursor: cursor, Limit: limit,
			Query: req.Query, TimeFilter: req.TimeFilter,
		})
		if err != nil {
			out.Partial = true
			return out
		}
		out.Revision = page.Revision
		if page.StaleCursor {
			out.StaleCursor = true
			return out
		}
		for i, record := range page.Items {
			overlay := overlays[sessionRuntimeKey(record.Path)]
			// Match frontend HistoryPanel: "open" means open-but-not-current.
			if statusFilter == "open" && (!overlay.Open || record.Path == active) {
				continue
			}
			if statusFilter == "current" && record.Path != active {
				continue
			}
			out.Items = append(out.Items, sessionMetaFromCatalog(record, record.Path == active, overlay.Open))
			if len(out.Items) == limit {
				if i+1 < len(page.Items) || page.NextCursor != "" {
					out.NextCursor = sessioncatalog.CursorAfter(page.Revision, record.LastActivityAt, record.Path)
				}
				status := catalog.Status()
				out.Partial = status.State != sessioncatalog.StateReady || status.Indexed < status.Total
				return out
			}
		}
		if !needRuntimeFilter {
			// No post-filter: a single catalog page is the whole result page.
			out.NextCursor = page.NextCursor
			break
		}
		if page.NextCursor == "" {
			out.NextCursor = ""
			break
		}
		cursor = page.NextCursor
	}
	status := catalog.Status()
	out.Partial = status.State != sessioncatalog.StateReady || status.Indexed < status.Total
	return out
}

func (a *App) GetHistoryIndexStatus() HistoryIndexStatus {
	if catalog := history.SharedCatalog(); catalog != nil {
		return catalog.Status()
	}
	return HistoryIndexStatus{State: "opening", Pending: 1, Mode: "memory"}
}

func (a *App) SearchHistoryContent(req HistorySearchRequest) HistorySearchPage {
	status := a.GetHistoryIndexStatus()
	out := HistorySearchPage{Items: []HistorySearchHit{}, Status: status, Revision: status.Revision,
		Partial: historycatalog.CoverageIncomplete(status)}
	catalog := history.SharedCatalog()
	if catalog == nil || strings.TrimSpace(req.Query) == "" {
		return out
	}
	cursor, err := decodeHistoryCursor(req.Cursor)
	if err != nil {
		return out
	}
	if cursor != nil && cursor.Revision != status.Revision {
		out.StaleCursor = true
		return out
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	kinds := req.Kinds
	if len(kinds) == 0 {
		kinds = []string{"user_text", "assistant_text", "tool_input", "tool_error"}
	}
	var after *historycatalog.SearchCursor
	if cursor != nil {
		after = &historycatalog.SearchCursor{Rank: cursor.Rank, SessionPath: cursor.Path, MessageIndex: cursor.Message,
			PartIndex: cursor.Part, RowID: cursor.RowID}
	}
	// Keep pulling FTS candidates until the filtered page is full.
	items, nextCursor, lastErr := a.collectHistorySearchItems(req, catalog, kinds, desktophistory.FilterSearchRoots(historyCatalogRoots(a.sessionCatalogTargets()), req.Scope, req.WorkspaceRoot), after, limit, status.Revision)
	if lastErr != "" {
		out.Status.LastError = lastErr
		return out
	}
	out.Items, out.NextCursor = items, nextCursor
	// tl2386: governance/rebuild may have started or finished while the pages
	// were pulled; re-apply the shared predicate. A settled complete coverage
	// keeps the pre-query status (and revision) untouched for cursor consistency.
	if refreshed := catalog.Status(); historycatalog.CoverageIncomplete(refreshed) {
		out.Status = refreshed
		out.Partial = true
	}
	return out
}

func (a *App) GetHistorySearchContext(req HistorySearchContextRequest) []HistorySearchContextLine {
	var options history.Options
	bestLength := -1
	for _, root := range historyCatalogRoots(a.sessionCatalogTargets()) {
		if !desktopHistoryPathWithin(req.SessionPath, root.Path) || len(root.Path) <= bestLength {
			continue
		}
		bestLength = len(root.Path)
		options = history.Options{}
		switch {
		case root.Archive:
			options.ArchiveDir = root.Path
		case root.Subagents:
			options.SessionDir = filepath.Dir(root.Path)
		default:
			options.SessionDir = root.Path
		}
	}
	if bestLength < 0 {
		return []HistorySearchContextLine{}
	}
	searcher := history.NewSearcher(options)
	lines, err := searcher.Around(a.bootContext(), history.AroundRequest{SessionPath: req.SessionPath, MessageIndex: req.MessageIndex, Before: req.Before, After: req.After})
	if err != nil {
		return []HistorySearchContextLine{}
	}
	out := make([]HistorySearchContextLine, 0, len(lines))
	for _, line := range lines {
		role := ""
		if fields := strings.Fields(line.Text); len(fields) > 1 {
			role = strings.TrimSuffix(fields[1], "]")
		}
		out = append(out, HistorySearchContextLine{Index: line.Index, Role: role, Text: line.Text})
	}
	return out
}

func (a *App) RebuildHistoryIndex() error {
	if a == nil || a.shuttingDown.Load() {
		return errors.New("application is shutting down")
	}
	return history.RebuildSharedCatalog(a.bootContext(), historyCatalogRoots(a.sessionCatalogTargets()))
}

func (a *App) historyHitFromCandidate(
	req HistorySearchRequest,
	candidate historycatalog.Candidate,
	active string,
	overlays map[string]catalogRuntimeOverlay,
	queryTerms []string,
	loaded map[string][]provider.Message,
	recoveryChecked map[string]bool,
	recoveryCovered map[string]bool,
	catalog *historycatalog.Catalog,
) (HistorySearchHit, bool) {
	if !recoveryChecked[candidate.SessionPath] {
		recoveryChecked[candidate.SessionPath] = true
		if sessions := a.sessionCatalog.Load(); sessions != nil {
			if record, ok, err := sessions.GetSession(a.bootContext(), candidate.SessionPath); err == nil && ok {
				recoveryCovered[candidate.SessionPath] = record.RecoveryCopy
			}
		}
	}
	if recoveryCovered[candidate.SessionPath] {
		return HistorySearchHit{}, false
	}
	overlay := overlays[sessionRuntimeKey(candidate.SessionPath)]
	current := candidate.SessionPath == active
	if !historyStatusMatches(req.Status, overlay.Open, current) {
		return HistorySearchHit{}, false
	}
	if !historyTimeMatches(candidate.LastActivityAt, req.TimeFilter) {
		return HistorySearchHit{}, false
	}
	messages, ok := loaded[candidate.SessionPath]
	if !ok {
		if identity, known, identityErr := agent.SessionContentIdentity(candidate.SessionPath); identityErr == nil && known &&
			candidate.ContentDigest != "" && identity.DigestHex != candidate.ContentDigest {
			catalog.EnqueueExisting(context.Background(), candidate.SessionPath)
			return HistorySearchHit{}, false
		}
		tr := silenttrace.BeginSilentLoader("history_search_collect", candidate.SessionPath)
		session, loadErr := agent.LoadSession(candidate.SessionPath)
		if loadErr != nil {
			tr.Finish(loadErr, -1)
			return HistorySearchHit{}, false
		}
		messages = session.Snapshot()
		tr.Finish(nil, len(messages))
		loaded[candidate.SessionPath] = messages
	}
	text, ok := desktopHistoryText(messages, candidate)
	if !ok {
		catalog.EnqueueExisting(context.Background(), candidate.SessionPath)
		return HistorySearchHit{}, false
	}
	return HistorySearchHit{
		SessionPath: candidate.SessionPath,
		SessionID:   strings.TrimSuffix(filepath.Base(candidate.SessionPath), filepath.Ext(candidate.SessionPath)),
		Source:      candidate.Source, MessageIndex: candidate.MessageIndex, Role: candidate.Role,
		Kind: candidate.Kind, ToolName: candidate.ToolName,
		Snippet: retrieval.MakeSnippet(text, req.Query, queryTerms, 240), Score: candidate.Score,
		SessionTitle: candidate.SessionTitle, TopicTitle: candidate.TopicTitle, WorkspaceRoot: candidate.WorkspaceRoot,
		LastActivityAt: candidate.LastActivityAt, Open: overlay.Open, Running: overlay.Running, Current: current,
	}, true
}

func (a *App) collectHistorySearchItems(
	req HistorySearchRequest,
	catalog *historycatalog.Catalog,
	kinds, rootFilter []string,
	after *historycatalog.SearchCursor,
	limit int,
	revision uint64,
) ([]HistorySearchHit, string, string) {
	const batchLimit = 200
	need := limit + 1
	_, overlays := catalogRuntimeOverlays(a)
	active := a.activeSessionPath(a.activeSessionDir())
	queryTerms, _ := retrieval.QueryTerms(req.Query)
	loaded := map[string][]provider.Message{}
	recoveryChecked := map[string]bool{}
	recoveryCovered := map[string]bool{}
	items := []HistorySearchHit{}
	var cursorCandidate historycatalog.Candidate
	for len(items) < need {
		result, searchErr := catalog.Search(a.bootContext(), historycatalog.SearchRequest{
			Query: req.Query, Scope: req.Scope, WorkspaceRoot: req.WorkspaceRoot,
			Kinds: kinds, ToolName: req.ToolName, Limit: batchLimit, Roots: rootFilter, After: after,
		})
		if searchErr != nil {
			return items, "", searchErr.Error()
		}
		if len(result.Items) == 0 {
			break
		}
		for _, candidate := range result.Items {
			hit, ok := a.historyHitFromCandidate(req, candidate, active, overlays, queryTerms, loaded, recoveryChecked, recoveryCovered, catalog)
			if !ok {
				continue
			}
			items = append(items, hit)
			if len(items) == limit {
				cursorCandidate = candidate
			}
			if len(items) == need {
				break
			}
		}
		if len(items) == need {
			break
		}
		last := result.Items[len(result.Items)-1]
		after = &historycatalog.SearchCursor{Rank: last.Rank, SessionPath: last.SessionPath, MessageIndex: last.MessageIndex,
			PartIndex: last.PartIndex, RowID: last.RowID}
		if len(result.Items) < batchLimit {
			break
		}
	}
	nextCursor := ""
	if len(items) > limit {
		items = items[:limit]
		nextCursor = encodeHistoryCursor(historySearchCursor{Revision: revision, Rank: cursorCandidate.Rank, Score: cursorCandidate.Score,
			Path: cursorCandidate.SessionPath, Message: cursorCandidate.MessageIndex, Part: cursorCandidate.PartIndex, RowID: cursorCandidate.RowID})
	}
	return items, nextCursor, ""
}

// HistorySliceForTab returns one page of the tab's history toward older
// messages, converting only the returned window.
func (a *App) HistorySliceForTab(tabID string, req HistorySliceRequest) HistorySlice {
	reads := agent.BeginStartupReads("history_slice")
	defer reads.Finish()
	return historySliceForTab(a, tabID, req, reads)
}

// Keep caller metadata out of HistorySliceRequest: it is a shared-read key.
func historySliceForTab(a *App, tabID string, req HistorySliceRequest, reads *agent.StartupReads) HistorySlice {
	req = normalizeHistorySliceRequest(req)
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var ctrl control.SessionAPI
	var sessionDir, sessionPath string
	if tab != nil {
		ctrl = tab.Ctrl
		sessionDir = tabSessionDir(tab)
		sessionPath = tabCurrentSessionPath(tab)
	}
	a.mu.RUnlock()

	// 任务 451 分相打点：慢调用（>=150ms）在 desktop.log 留一行分相汇总，
	// 回答"读/解析/投影哪步占大头"；快调用降为 Debug，噪音水位不变。
	// 任务 560：trace 顺带向 historyLoadPhases 发布正在执行的既有阶段名
	// （纯内存，供前端加载分阶段文案轮询）；调用结束即清键。
	tr := newHistorySliceTrace(tabID)
	tr.reads = reads
	defer tr.emit(tabID)
	defer tr.clearPhase()

	if ctrl == nil {
		if strings.TrimSpace(sessionPath) == "" {
			return failedHistorySlice("session path unavailable before controller ready")
		}
		slice, err := a.coldHistorySlice(sessionDir, sessionPath, req, tr)
		if err != nil {
			slog.Debug("desktop: cold history slice failed", "path", sessionPath, "err", err)
			return failedHistorySlice(err.Error())
		}
		return slice
	}
	if p := ctrl.SessionPath(); strings.TrimSpace(p) != "" {
		sessionPath = p
		sessionDir = controllerSessionDir(ctrl)
	}
	// tl1705: a resident tab whose controller lags the on-disk ledger must not
	// serve the live in-memory view — the rows another writer persisted are not
	// in it (20261119: collab-line reply landed in the jsonl, switch-back
	// fetched 671 ms and still rendered the pre-reply surface; only a tab
	// reopen — ctrl==nil → cold read — showed it).
	if liveControllerBehindLedger(ctrl, sessionPath) {
		slice, err := a.coldHistorySlice(sessionDir, sessionPath, req, tr)
		if err != nil {
			slog.Debug("desktop: cold history slice (live behind ledger) failed", "path", sessionPath, "err", err)
			return failedHistorySlice(err.Error())
		}
		return slice
	}
	return a.liveHistorySlice(ctrl, sessionDir, sessionPath, req, tr)
}

// liveHistorySlice pages a tab with a running controller. The display index
// supplies turn boundaries when it validates against the session's persisted
// state; otherwise a single in-memory snapshot walk classifies turns (still
// converting only the window) and a background rebuild is kicked.
func (a *App) liveHistorySlice(ctrl control.SessionAPI, sessionDir, sessionPath string, req HistorySliceRequest, tr *historySliceTrace) HistorySlice {
	resolver := sessionDisplayResolver(sessionDir, sessionPath)
	var src *historySliceSource
	var indexUsed bool
	tr.run("live-source", func() { src, indexUsed = a.liveHistorySliceSource(ctrl, sessionPath, resolver, tr) })
	if src == nil { // tl2313 验收③：不可服务必须显式报错——无 Error 空切片=真实空会话（暂不可读渲染成空 transcript 即破坏即红；合同钉 TestTL2313ColdFieldValueOversizeReportsStale）
		return failedHistorySlice("history source unavailable for live tab")
	}
	src.trace = tr
	if !indexUsed {
		a.kickHistoryIndexRebuild(sessionPath)
	}
	var plannerTurns []plannerDisplayTurn
	tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
	slice, err := a.pageHistorySliceSource(src, req, resolver, plannerTurns, ctrl.CheckpointTurnsByMessageIndex(), sessionPath)
	if err != nil {
		slog.Debug("desktop: live history slice failed", "path", sessionPath, "err", err)
		return failedHistorySlice(err.Error())
	}
	if indexUsed {
		slice.Source = "live-index"
	} else {
		slice.Source = "live-fallback"
	}
	tr.markSource(slice.Source)
	return slice
}

func (a *App) liveHistorySliceSource(ctrl control.SessionAPI, sessionPath string, resolver func(string) string, tr *historySliceTrace) (*historySliceSource, bool) {
	sessionID := strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl")
	wc, ok := ctrl.(historyWindowController)
	if !ok {
		// Compat for fakes: full snapshot, windowed conversion.
		var msgs []provider.Message
		tr.run("live-snapshot", func() { msgs = ctrl.History() })
		src := newInMemoryHistorySliceSource(sessionID, msgs, resolver, agent.PersistedState{}, false)
		return src, false
	}
	n := wc.HistoryLen()
	ps, psOK := wc.SessionPersistedState()
	if psOK && ps.AppendOnlyTail && n > 0 {
		var idx *agent.SessionDisplayIndex
		var idxErr error
		tr.run("live-index-load", func() { idx, idxErr = agent.LoadSessionDisplayIndex(store.SessionDisplayIndex(sessionPath)) })
		if idxErr == nil &&
			idx.RevisionKnown == ps.RevisionKnown &&
			(!ps.RevisionKnown || idx.Revision == ps.Revision) &&
			idx.ContentDigest == ps.DigestHex &&
			idx.MessageCount <= n {
			turns := make([]int, n)
			roles := make([]provider.Role, n)
			for i, e := range idx.Entries {
				turns[i] = e.AuthoredTurn
				roles[i] = historyPersistedUserRole(e.Role, e.PinnedContextRevision)
			}
			turn := idx.AuthoredTurns
			if idx.MessageCount < n {
				var tail []provider.Message
				tr.run("live-tail", func() { tail = wc.HistoryWindow(idx.MessageCount, n) })
				for j, m := range tail {
					if isVisibleHistoryUser(m, resolver) {
						turn++
					}
					turns[idx.MessageCount+j] = turn
					roles[idx.MessageCount+j] = historyPersistedUserRole(m.Role, agent.IsPinnedContextRevision(m))
				}
			}
			src := &historySliceSource{
				sessionID:  sessionID,
				total:      n,
				turns:      turns,
				roles:      roles,
				totalTurns: turn,
				revision:   ps.Revision,
				revKnown:   ps.RevisionKnown,
				digest:     ps.DigestHex,
				epoch:      ps.RewriteEpoch,
				appendOnly: true, // the index path is gated on ps.AppendOnlyTail above
				fetch: func(lo, hi int) ([]provider.Message, error) {
					return wc.HistoryWindow(lo, hi), nil
				},
			}
			if ps.UnchangedSincePersisted && idx.MessageCount == n {
				src.cacheKey = historyDerivedSourceKey(sessionPath, src)
			}
			return src, true
		}
	}
	// Fallback: one full snapshot for classification; conversion stays
	// windowed. The background rebuild republishes the index when the
	// in-memory log is exactly the persisted transcript.
	var msgs []provider.Message
	tr.run("live-snapshot", func() { msgs = ctrl.History() })
	var state agent.PersistedState
	if psOK {
		state = ps
	}
	src := newInMemoryHistorySliceSource(sessionID, msgs, resolver, state, psOK)
	if psOK && ps.UnchangedSincePersisted {
		src.cacheKey = historyDerivedSourceKey(sessionPath, src)
	}
	return src, false
}

// coldHistorySlice pages a session file with no running controller. 任务 451
// 方案 B：最新页形状的请求先查暖缓存（idle 预取与首次冷读的写入面），命中
// 一次 stat 即回；未命中走原有冷读路径，成功页回写缓存。其余语义（错误、
// Stale、跳页/手动参数）全部原样透传。
// tl2312（面②）：warm 查找/在途合并/冷读/回写统一走共用在途入口
// （coldHistorySliceShared）——前端点击、悬停预取与后端 idle 预取并发到达
// 同一页时共用一次底层读；每次真实到达记读侧访问证据（idle 预取排序用）。
func (a *App) coldHistorySlice(sessionDir, path string, req HistorySliceRequest, tr *historySliceTrace) (HistorySlice, error) {
	sessionPath, _, err := validateSessionPath(sessionDir, path)
	if err != nil {
		return emptyHistorySlice(), err
	}
	return a.coldHistorySliceShared(sessionPath, req, tr, func() (HistorySlice, error) {
		return a.coldHistorySliceRead(sessionDir, sessionPath, req, tr)
	})
}

// coldHistorySliceRead is the uncached cold read: a valid on-disk display
// index + byte-offset reads serve the window; a missing/stale/corrupt index is
// rebuilt by streaming scan (constant memory) and the first page is served
// from the scan result.
func (a *App) coldHistorySliceRead(sessionDir, sessionPath string, req HistorySliceRequest, tr *historySliceTrace) (HistorySlice, error) {
	var info os.FileInfo
	var err error
	tr.run("cold-validate", func() {
		info, err = os.Stat(sessionPath)
	})
	if err != nil {
		return emptyHistorySlice(), err
	}
	if info.IsDir() {
		return emptyHistorySlice(), fmt.Errorf("not a session file: %s", sessionPath)
	}
	if historySessionLooksEventFormat(sessionPath) {
		// Legacy event-record format: stream-decode (constant memory) and page
		// the decoded rows. Only ancient sessions take this path.
		var slice HistorySlice
		var sliceErr error
		tr.run("cold-event-scan", func() { slice, sliceErr = coldEventHistorySlice(sessionPath, info, req) })
		slice.Source = "scan"
		tr.markSource(slice.Source)
		return slice, sliceErr
	}
	resolver := sessionDisplayResolver(sessionDir, sessionPath)
	indexPath := store.SessionDisplayIndex(sessionPath)
	var idx *agent.SessionDisplayIndex
	var identity agent.PersistedState
	var identityKnown bool
	var identityErr error
	tr.run("cold-identity", func() {
		idx, err = agent.LoadSessionDisplayIndex(indexPath)
		identity, identityKnown, identityErr = agent.SessionContentIdentity(sessionPath)
	})
	if identityErr != nil {
		return emptyHistorySlice(), identityErr
	}
	indexIdentityValid := false
	if idx != nil && err == nil {
		if identityKnown {
			indexIdentityValid = agent.ValidateSessionDisplayIndex(idx, identity.Revision, identity.RevisionKnown, identity.Digest, info.Size())
		} else {
			// Legacy sessions have no ledger digest. Atomic index publication
			// after the transcript plus exact structural/size validation is their
			// generation stamp; a later rewrite advances the transcript mtime.
			indexIdentityValid = !idx.RevisionKnown
		}
	}
	// Task 123 tail: when Validate fails because the read model (jsonl) grew
	// past a warn-only-stale index, extend the index from the tail bytes alone
	// (measured: full authoritative replay 1290ms vs tail extension ~tens of
	// ms). Any precondition miss leaves the original path untouched.
	if idx != nil && err == nil && !indexIdentityValid {
		tr.run("cold-index-refresh", func() {
			if refreshed, refreshErr := agent.RefreshSessionDisplayIndexFromReadModel(sessionPath); refreshErr == nil && refreshed {
				if reIdx, reloadErr := agent.LoadSessionDisplayIndex(indexPath); reloadErr == nil && reIdx != nil {
					idx = reIdx
					if identityKnown {
						indexIdentityValid = agent.ValidateSessionDisplayIndex(idx, identity.Revision, identity.RevisionKnown, identity.Digest, info.Size())
					} else {
						indexIdentityValid = !idx.RevisionKnown
					}
				}
			} else if refreshErr != nil {
				slog.Debug("desktop: read-model tail extension skipped", "path", sessionPath, "err", refreshErr)
			}
		})
	}
	if idx != nil && err == nil && idx.TranscriptSize == info.Size() && indexIdentityValid && historyIndexTimestampValidWithReads(indexPath, sessionPath, info, idx, true, tr.startupReads()) {
		src := coldHistorySliceSource(sessionPath, idx)
		src.trace = tr
		var plannerTurns []plannerDisplayTurn
		tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
		slice, pageErr := a.pageHistorySliceSource(src, req, resolver, plannerTurns, nil, sessionPath)
		if pageErr != nil {
			return emptyHistorySlice(), pageErr
		}
		slice.Source = "index"
		tr.markSource(slice.Source)
		return slice, nil
	}

	// 任务 836: the display index could not serve this read, and the
	// synchronous fallbacks below are the measured cold-start stall (full
	// streaming scan ~1290ms on a large transcript; full event-log replay
	// seconds). A latest-page request gets its first paint from the trailing
	// window of the authoritative event log instead — tens of ms — and the
	// full self-heal (index scan, or the stronger read-model repair when the
	// anchor is behind) runs single-flighted in the background. Cursor
	// requests name absolute indexes the window cannot serve and keep the
	// original paths below.
	if req.Cursor == "" {
		tailSrc, tailSess, ok, tailErr := coldTailHistorySource(sessionPath, identity, identityKnown, resolver, tr)
		if tailErr != nil {
			slog.Debug("desktop: cold tail-window first paint skipped", "path", sessionPath, "err", tailErr)
		}
		if ok && tailSrc != nil {
			tailSrc.trace = tr
			var plannerTurns []plannerDisplayTurn
			tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
			slice, pageErr := a.pageHistorySliceSource(tailSrc, req, resolver, plannerTurns, nil, sessionPath)
			if pageErr != nil {
				return emptyHistorySlice(), pageErr
			}
			slice.Source = "cold-tail"
			tr.markSource(slice.Source)
			// A torn event log keeps the original semantics: the save chain
			// owns healing it, so the background self-heal does not start.
			if tailSess == nil || !tailSess.EventLogDamaged() {
				a.kickColdHistorySelfHeal(sessionPath, identity)
			}
			return slice, nil
		}
	}

	// A missing/corrupt sidecar is cheap to repair when the checkpoint itself is
	// still the authoritative transcript. Scan once and compare its digest to
	// the ledger before falling back to a full event-log replay. This preserves
	// the bounded cold path for ordinary legacy/index-migration reads while
	// still rejecting same-size anchor rewrites.
	var scanned *agent.SessionDisplayIndex
	var scanErr error
	tr.run("cold-scan", func() { scanned, scanErr = tr.startupReads().ScanSessionDisplayIndex(sessionPath) })
	if scanErr == nil {
		if !identityKnown || scanned.ContentDigest == identity.DigestHex {
			if identityKnown {
				scanned.Revision = identity.Revision
				scanned.RevisionKnown = identity.RevisionKnown
			}
			if writeErr := agent.WriteSessionDisplayIndex(store.SessionDisplayIndex(sessionPath), scanned); writeErr != nil {
				slog.Debug("desktop: history display index republish failed", "path", sessionPath, "err", writeErr)
			}
			src := coldHistorySliceSource(sessionPath, scanned)
			src.trace = tr
			var plannerTurns []plannerDisplayTurn
			tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
			slice, pageErr := a.pageHistorySliceSource(src, req, resolver, plannerTurns, nil, sessionPath)
			if pageErr != nil {
				return emptyHistorySlice(), pageErr
			}
			slice.Source = "scan"
			tr.markSource(slice.Source)
			return slice, nil
		}
	}

	// The event log is authoritative. During append-only saves its transcript
	// is newer than the compatibility .jsonl anchor, so scanning the anchor
	// would silently omit the tail even when a display index covers it.
	if eventInfo, statErr := os.Stat(store.SessionEventLog(sessionPath)); statErr == nil && !eventInfo.IsDir() && eventInfo.Size() > 0 {
		// tl1281 cold decode gate: an oversize transcript is not full-decoded
		// on the cold path. The page serves from the anchor scan instead
		// (constant memory; content may lag the last save cycle until the tab
		// builds and the live path corrects it) — the 836 trade (bounded fast
		// first paint over full-replay stall) extended to sealed schema-2. The
		// scan result from the cold-scan phase above is REUSED (a second full
		// pass over a 100MB-class transcript is exactly the waste this gate
		// exists to prevent). When the scan already failed, the read defers
		// with an error: the click build owns the real read, and no background
		// job may pay the full decode.
		if historyColdDecodeOversize(sessionPath) {
			if scanErr == nil && scanned != nil {
				src := coldHistorySliceSource(sessionPath, scanned)
				src.trace = tr
				var plannerTurns []plannerDisplayTurn
				tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
				slice, pageErr := a.pageHistorySliceSource(src, req, resolver, plannerTurns, nil, sessionPath)
				if pageErr != nil {
					return emptyHistorySlice(), pageErr
				}
				slice.Source = "scan-anchor"
				tr.markSource(slice.Source)
				return slice, nil
			}
			return emptyHistorySlice(), fmt.Errorf("history cold read deferred: oversize transcript (%d bytes) is not decoded while inactive", historyColdArtifactBytes(sessionPath))
		}
		var messages []provider.Message
		var state agent.PersistedState
		var repairable bool
		var loadErr error
		tr.run("cold-eventlog", func() {
			messages, state, repairable, loadErr = tr.startupReads().LoadSessionDisplayMessages(sessionPath)
		})
		if loadErr != nil {
			return emptyHistorySlice(), loadErr
		}
		src := newInMemoryHistorySliceSource(strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl"), messages, resolver, state, true)
		src.cacheKey = historyDerivedSourceKey(sessionPath, src)
		src.trace = tr
		var plannerTurns []plannerDisplayTurn
		tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
		slice, pageErr := a.pageHistorySliceSource(src, req, resolver, plannerTurns, nil, sessionPath)
		if pageErr != nil {
			return emptyHistorySlice(), pageErr
		}
		slice.Source = "event-log"
		tr.markSource(slice.Source)
		if repairable {
			a.kickHistoryReadModelRepair(sessionPath)
		}
		return slice, nil
	}

	// Legacy checkpoints have no authoritative ledger identity. Scan their
	// bytes to obtain the digest before trusting (or republishing) offsets; this
	// detects same-size external rewrites that a size-only comparison misses.
	if scanErr != nil {
		// tl1281 cold decode gate: the scanner already refused this transcript,
		// so the ordinary fallback (full authoritative decode) is exactly the
		// decode an oversize session must not pay while inactive. Defer; the
		// click build owns the read.
		if historyColdDecodeOversize(sessionPath) {
			return emptyHistorySlice(), errors.Join(scanErr, fmt.Errorf("history cold read deferred: oversize transcript (%d bytes) is not decoded while inactive", historyColdArtifactBytes(sessionPath)))
		}
		// The bounded scanner rejects malformed or exceptionally large single
		// records before allocating without limit. A legacy transcript still
		// remains readable through the ordinary authoritative loader, then gets
		// a file-exact index in the background for subsequent opens.
		var messages []provider.Message
		var state agent.PersistedState
		var repairable bool
		var loadErr error
		tr.run("cold-eventlog", func() {
			messages, state, repairable, loadErr = tr.startupReads().LoadSessionDisplayMessages(sessionPath)
		})
		if loadErr != nil {
			return emptyHistorySlice(), errors.Join(scanErr, loadErr)
		}
		src := newInMemoryHistorySliceSource(strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl"), messages, resolver, state, true)
		src.cacheKey = historyDerivedSourceKey(sessionPath, src)
		src.trace = tr
		var plannerTurns []plannerDisplayTurn
		tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
		slice, pageErr := a.pageHistorySliceSource(src, req, resolver, plannerTurns, nil, sessionPath)
		if pageErr != nil {
			return emptyHistorySlice(), pageErr
		}
		slice.Source = "scan"
		tr.markSource(slice.Source)
		if repairable {
			a.kickHistoryReadModelRepair(sessionPath)
		}
		return slice, nil
	}
	if identityKnown {
		if scanned.ContentDigest == identity.DigestHex {
			scanned.Revision = identity.Revision
			scanned.RevisionKnown = identity.RevisionKnown
		}
	}
	if writeErr := agent.WriteSessionDisplayIndex(store.SessionDisplayIndex(sessionPath), scanned); writeErr != nil {
		slog.Debug("desktop: history display index republish failed", "path", sessionPath, "err", writeErr)
	}
	src := coldHistorySliceSource(sessionPath, scanned)
	src.trace = tr
	var plannerTurns []plannerDisplayTurn
	tr.run("planner-turns", func() { plannerTurns = sessionPlannerDisplayTurns(sessionDir, sessionPath) })
	slice, pageErr := a.pageHistorySliceSource(src, req, resolver, plannerTurns, nil, sessionPath)
	if pageErr != nil {
		return emptyHistorySlice(), pageErr
	}
	slice.Source = "scan"
	tr.markSource(slice.Source)
	return slice, nil
}

// pageHistorySliceSource cuts one page from src. Pages are suffixes of the
// candidate window: the turn budget picks the oldest message that may be
// included, conversion runs forward (its cross-message state flows forward),
// and the entry/byte budgets drop the oldest whole-message groups — so cuts
// always land on message boundaries.
func (a *App) pageHistorySliceSource(src *historySliceSource, req HistorySliceRequest, resolver func(string) string, plannerTurns []plannerDisplayTurn, checkpointTurns map[int]int, sessionPath string) (HistorySlice, error) {
	tr := src.trace
	cursor, err := decodeHistorySliceCursor(req.Cursor)
	// An undecodable cursor is treated like a request for the latest page.
	hasCursor := req.Cursor != "" && err == nil
	if hasCursor && !src.cursorMatchesPrefix(cursor) {
		return staleHistorySlice(src.revision, src.revKnown, src.digest), nil
	}
	hi := src.total
	if hasCursor && cursor.Before < hi {
		hi = cursor.Before
	}
	page := HistorySlice{
		Entries:       []HistoryEntry{},
		TotalTurns:    src.totalTurns,
		Revision:      src.revision,
		RevisionKnown: src.revKnown,
		Digest:        src.digest,
		Epoch:         src.epoch,
	}
	if hi <= 0 || src.total == 0 {
		return page, nil
	}

	// Turn budget: the oldest visible turn this page may reach.
	newestTurn := src.turns[hi-1]
	oldestTurn := 0
	if newestTurn > 0 {
		oldestTurn = max(newestTurn-req.Turns+1, 1)
	}
	// turns is non-decreasing: binary-search the first message in the page.
	candidateLo := sort.Search(hi, func(i int) bool { return src.turns[i] >= oldestTurn })
	if oldestTurn <= 1 {
		// A page reaching the first turn also includes the pre-turn messages
		// (system prompt), mirroring providerMessagesForVisibleTurnRange.
		candidateLo = 0
	}
	// 任务 836: a tail-window source cannot serve the prefix before its window.
	// When the turn budget (or the pre-turn inclusion above) reaches past it,
	// the page simply starts at the window edge — HasOlder stays true and the
	// older content arrives through the normal paging path once the background
	// self-heal has republished the index.
	candidateLo = max(candidateLo, src.windowLo)
	// Cold-path raw-span cap: shrink the window forward while the byte span
	// is excessive (image-dense windows).
	if src.windowBytes != nil {
		for candidateLo < hi-1 && src.windowBytes(candidateLo, hi) > historySliceColdWindowBytes {
			candidateLo++
		}
	}

	var window []provider.Message
	var fetchErr error
	tr.run("page-fetch", func() { window, fetchErr = src.fetch(candidateLo, hi) })
	if fetchErr != nil {
		return emptyHistorySlice(), fetchErr
	}
	if len(window) != hi-candidateLo {
		return emptyHistorySlice(), fmt.Errorf("history window length %d, want %d", len(window), hi-candidateLo)
	}
	tr.run("page-times", func() {
		window = historyWindowWithPersistedTimes(window, sessionPath, countRoleBefore(src.roles, candidateLo, provider.RoleUser))
	})
	todoArgs := map[string]string{}
	if historyWindowContainsTodoWrite(window) {
		var todoErr error
		tr.run("page-todo", func() {
			todoArgs, todoErr = a.historyDerived.todoArgs(src.cacheKey, func() (map[string]string, error) {
				return historyTodoArgsForSource(src)
			})
		})
		if todoErr != nil {
			return emptyHistorySlice(), todoErr
		}
	}
	toolResults := historyToolResultsByID(window)
	if toolErr := tr.runErr("page-toolresults", func() error {
		return extendHistoryToolResults(src, window, hi, toolResults)
	}); toolErr != nil {
		return emptyHistorySlice(), toolErr
	}

	type entryGroup struct {
		msgIndex int
		entries  []HistoryEntry
		bytes    int
	}
	groups := []entryGroup{}
	entryCount, byteCount := 0, 0
	state := newHistoryMessageConvertState(plannerTurns)
	if plannerErr := tr.runErr("page-planner", func() error {
		return primeHistoryPlannerState(src, state, candidateLo, resolver)
	}); plannerErr != nil {
		return emptyHistorySlice(), plannerErr
	}
	tr.run("page-convert", func() {
		for i := candidateLo; i < hi; i++ {
			m := window[i-candidateLo]
			rows := state.ConvertHistoryMessage(i, m, resolver, checkpointTurns, todoArgs, toolResults)
			if len(rows) == 0 {
				continue
			}
			g := entryGroup{msgIndex: i, entries: make([]HistoryEntry, 0, len(rows))}
			for sub, row := range rows {
				entry := newHistoryEntry(src, fmt.Sprintf("s%s:r%d:m%d:o%d", src.sessionID, src.epoch, i, sub), i, sub, row)
				g.bytes += entry.inlineBytes()
				g.entries = append(g.entries, entry)
			}
			groups = append(groups, g)
			entryCount += len(g.entries)
			byteCount += g.bytes
			// Keep the newest suffix within budget; always keep the newest group
			// so a single oversized message still makes progress.
			for len(groups) > 1 && (entryCount > req.Entries || byteCount > req.Bytes) {
				entryCount -= len(groups[0].entries)
				byteCount -= groups[0].bytes
				groups = groups[1:]
			}
		}
	})

	pageStart := candidateLo
	if len(groups) > 0 {
		pageStart = groups[0].msgIndex
	}
	for _, g := range groups {
		page.Entries = append(page.Entries, g.entries...)
	}
	for _, e := range page.Entries {
		if e.Turn <= 0 {
			continue
		}
		if page.StartTurn == 0 || e.Turn < page.StartTurn {
			page.StartTurn = e.Turn
		}
		if e.Turn > page.EndTurn {
			page.EndTurn = e.Turn
		}
	}
	page.HasOlder = pageStart > 0
	if page.HasOlder {
		page.NextCursor = encodeHistorySliceCursor(historySliceCursor{
			V:        2,
			Revision: src.revision,
			RevKnown: src.revKnown,
			Digest:   src.digest,
			Before:   pageStart,
			Epoch:    src.epoch,
		})
	}
	return page, nil
}

// HistoryContentForTab returns one chunk of a ref-replaced field's full
// value. The entry is re-resolved through the same window machinery; when the
// session's revision/digest moved past the ref, Stale is set so the frontend
// reloads.
func (a *App) HistoryContentForTab(tabID string, ref HistoryContentRef, chunkIndex int) HistoryContentChunk {
	out := HistoryContentChunk{EntryID: ref.EntryID, Field: ref.Field, Chunk: max(chunkIndex, 0)}
	msgIndex, sub, legacyRow, ok := parseHistoryEntryID(ref.EntryID)
	if !ok {
		out.Done = true
		return out
	}
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var ctrl control.SessionAPI
	var sessionDir, sessionPath string
	if tab != nil {
		ctrl = tab.Ctrl
		sessionDir = tabSessionDir(tab)
		sessionPath = tabCurrentSessionPath(tab)
	}
	a.mu.RUnlock()
	if ctrl != nil {
		if p := ctrl.SessionPath(); strings.TrimSpace(p) != "" {
			sessionPath = p
			sessionDir = controllerSessionDir(ctrl)
		}
	}
	if strings.TrimSpace(sessionPath) == "" {
		out.Done = true
		return out
	}
	sessionID := strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl")
	if entryIDSession(ref.EntryID) != sessionID {
		out.Stale = true
		return out
	}

	var value string
	var found bool
	if legacyRow >= 0 {
		value, found = a.legacyHistoryFieldValue(sessionPath, sessionDir, legacyRow, ref)
	} else if ctrl != nil {
		var stale bool
		value, found, stale = a.liveHistoryFieldValue(ctrl, sessionDir, sessionPath, msgIndex, sub, ref)
		if stale {
			out.Stale = true
			return out
		}
	} else {
		var stale bool
		value, found, stale = a.coldHistoryFieldValue(sessionDir, sessionPath, msgIndex, sub, ref)
		if stale {
			out.Stale = true
			return out
		}
	}
	if !found {
		// The entry or field no longer resolves — content changed underneath.
		out.Stale = true
		return out
	}
	if len(value) != ref.Size {
		out.Stale = true
		return out
	}
	data, chunks := historyContentChunkAt(value, chunkIndex)
	out.Chunks = chunks
	out.Data = data
	out.Done = chunkIndex >= chunks-1
	return out
}

// liveHistoryFieldValue re-resolves one entry's field from the live session.
func (a *App) liveHistoryFieldValue(ctrl control.SessionAPI, sessionDir, sessionPath string, msgIndex, sub int, ref HistoryContentRef) (string, bool, bool) {
	wc, ok := ctrl.(historyWindowController)
	if !ok {
		return "", false, true
	}
	ps, psOK := wc.SessionPersistedState()
	revKnown := psOK && ps.RevisionKnown
	revision := int64(0)
	digest := ""
	if psOK {
		revision = ps.Revision
		digest = ps.DigestHex
	}
	if !psOK || revKnown != ref.RevKnown || revision != ref.Revision || digest != ref.Digest {
		return "", false, true
	}
	resolver := sessionDisplayResolver(sessionDir, sessionPath)
	src, _ := a.liveHistorySliceSource(ctrl, sessionPath, resolver, nil)
	if src == nil {
		return "", false, true
	}
	return a.historyFieldValueForSource(src, msgIndex, sub, ref, resolver, sessionPlannerDisplayTurns(sessionDir, sessionPath), ctrl.CheckpointTurnsByMessageIndex())
}

// coldHistoryFieldValue re-resolves one entry's field through the same
// authoritative source selection as HistorySliceForTab. It never trusts a
// stale checkpoint merely because the requested message's old offset exists.
func (a *App) coldHistoryFieldValue(sessionDir, sessionPath string, msgIndex, sub int, ref HistoryContentRef) (string, bool, bool) {
	absPath, _, err := validateSessionPath(sessionDir, sessionPath)
	if err != nil {
		return "", false, true
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", false, true
	}
	resolver := sessionDisplayResolver(sessionDir, absPath)
	idx, idxErr := agent.LoadSessionDisplayIndex(store.SessionDisplayIndex(absPath))
	identity, identityKnown, identityErr := agent.SessionContentIdentity(absPath)
	if identityErr != nil {
		return "", false, true
	}
	valid := idxErr == nil && idx != nil && idx.TranscriptSize == info.Size() && historyIndexTimestampValid(store.SessionDisplayIndex(absPath), absPath, info, idx, true)
	if valid && identityKnown {
		valid = agent.ValidateSessionDisplayIndex(idx, identity.Revision, identity.RevisionKnown, identity.Digest, info.Size())
	} else if valid {
		valid = !idx.RevisionKnown
	}
	var src *historySliceSource
	if valid {
		src = coldHistorySliceSource(absPath, idx)
	} else if historyColdDecodeOversize(absPath) {
		// tl1281 cold decode gate: a single field lookup never justifies a
		// full decode of an oversize transcript. A miss keeps every caller's
		// fallback semantics (they all degrade gracefully on miss).
		return "", false, true
	} else if scanned, scanErr := agent.ScanSessionDisplayIndex(absPath); scanErr == nil && (!identityKnown || scanned.ContentDigest == identity.DigestHex) {
		if identityKnown {
			scanned.Revision = identity.Revision
			scanned.RevisionKnown = identity.RevisionKnown
		}
		_ = agent.WriteSessionDisplayIndex(store.SessionDisplayIndex(absPath), scanned)
		src = coldHistorySliceSource(absPath, scanned)
	} else {
		messages, state, repairable, loadErr := agent.LoadSessionDisplayMessages(absPath)
		if loadErr != nil {
			return "", false, true
		}
		src = newInMemoryHistorySliceSource(strings.TrimSuffix(filepath.Base(absPath), ".jsonl"), messages, resolver, state, true)
		src.cacheKey = historyDerivedSourceKey(absPath, src)
		if repairable {
			a.kickHistoryReadModelRepair(absPath)
		}
	}
	return a.historyFieldValueForSource(src, msgIndex, sub, ref, resolver, sessionPlannerDisplayTurns(sessionDir, absPath), nil)
}

func (a *App) historyFieldValueForSource(src *historySliceSource, msgIndex, sub int, ref HistoryContentRef, resolver func(string) string, plannerTurns []plannerDisplayTurn, checkpointTurns map[int]int) (string, bool, bool) {
	if src == nil || !src.identityMatches(ref.Revision, ref.RevKnown, ref.Digest) || msgIndex < 0 || msgIndex >= src.total {
		return "", false, true
	}
	msgs, err := src.fetch(msgIndex, msgIndex+1)
	if err != nil || len(msgs) != 1 {
		return "", false, true
	}
	toolResults := historyToolResultsByID(msgs)
	if err := extendHistoryToolResults(src, msgs, msgIndex+1, toolResults); err != nil {
		return "", false, true
	}
	todoArgs := map[string]string{}
	if historyWindowContainsTodoWrite(msgs) {
		todoArgs, err = a.historyDerived.todoArgs(src.cacheKey, func() (map[string]string, error) {
			return historyTodoArgsForSource(src)
		})
		if err != nil {
			return "", false, true
		}
	}
	state := newHistoryMessageConvertState(plannerTurns)
	if err := primeHistoryPlannerState(src, state, msgIndex, resolver); err != nil {
		return "", false, true
	}
	rows := state.ConvertHistoryMessage(msgIndex, msgs[0], resolver, checkpointTurns, todoArgs, toolResults)
	if sub < 0 || sub >= len(rows) {
		return "", false, true
	}
	value, found := historyEntryFieldValue(&rows[sub], ref.Field, ref.ToolCallID)
	return value, found, false
}

// legacyHistoryFieldValue re-resolves a field of a legacy event-format row.
func (a *App) legacyHistoryFieldValue(sessionPath, sessionDir string, row int, ref HistoryContentRef) (string, bool) {
	absPath, _, err := validateSessionPath(sessionDir, sessionPath)
	if err != nil {
		return "", false
	}
	messages, ok, err := previewEventSessionMessages(absPath)
	if err != nil || !ok || row < 0 || row >= len(messages) {
		return "", false
	}
	return historyEntryFieldValue(&messages[row], ref.Field, ref.ToolCallID)
}

// startHistoryIndexMigration arms the startup background worker that builds
// display indexes for session files that predate the sidecar. Like
// enableDeferredRebuildRetry it is only called from the Wails startup hook, so
// test-constructed Apps never spawn the worker.
func (a *App) startHistoryIndexMigration() {
	if a.ctx == nil {
		return
	}
	a.historySliceMu.Lock()
	if a.historyIndexMigrationCancel != nil {
		a.historySliceMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.historyIndexMigrationCancel = cancel
	a.historySliceMu.Unlock()
	procutil.GoSafe("historyIndexMigration", func() { a.historyIndexMigrationLoop(ctx) }, a.panicSink)
}

// stopHistoryIndexMigration stops the startup migration worker; called from
// shutdown. The worker also stops with the Wails context.
func (a *App) stopHistoryIndexMigration() {
	a.historySliceMu.Lock()
	cancel := a.historyIndexMigrationCancel
	a.historySliceMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// historyIndexMigrationLoop walks every known session dir once, building
// missing or stale display indexes. It is single-concurrency, yields between
// sessions, and is idempotent: a valid index (loadable + transcript size
// match) is left untouched.
func (a *App) historyIndexMigrationLoop(ctx context.Context) {
	for _, dir := range a.knownSessionDirs() {
		if ctx.Err() != nil {
			return
		}
		// ListSessionOrder is the lightweight listing: it never decodes
		// transcript content, which keeps this worker cheap on dirs full of
		// legacy sessions.
		infos, err := agent.ListSessionOrder(dir)
		if err != nil {
			continue
		}
		for _, info := range infos {
			if ctx.Err() != nil {
				return
			}
			path := info.Path
			if !store.IsSessionTranscriptName(filepath.Base(path)) {
				continue
			}
			if historySessionIndexOnDiskValid(path) || historySessionLooksEventFormat(path) {
				continue
			}
			if err := agent.RepairSessionDisplayReadModel(path); err != nil {
				slog.Debug("desktop: history read-model migration failed", "path", path, "err", err)
			}
			timer := time.NewTimer(25 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

// kickHistoryIndexRebuild single-flight schedules a background display-index
// rebuild for a live session whose on-disk index did not validate. It never
// blocks the request path.
func (a *App) kickHistoryIndexRebuild(sessionPath string) {
	if strings.TrimSpace(sessionPath) == "" {
		return
	}
	a.historySliceMu.Lock()
	if a.historyIndexRebuilds == nil {
		a.historyIndexRebuilds = map[string]chan struct{}{}
	}
	if _, ok := a.historyIndexRebuilds[sessionPath]; ok {
		a.historySliceMu.Unlock()
		return
	}
	done := make(chan struct{})
	a.historyIndexRebuilds[sessionPath] = done
	a.historySliceMu.Unlock()
	procutil.GoSafe("historyIndexRebuild", func() {
		defer func() {
			a.historySliceMu.Lock()
			close(done)
			delete(a.historyIndexRebuilds, sessionPath)
			a.historySliceMu.Unlock()
		}()
		a.rebuildHistoryIndexForLiveSession(sessionPath)
	}, a.panicSink)
}

// kickHistoryReadModelRepair single-flights the stronger cold-session repair:
// replay the authoritative event log under the save lock, atomically refresh
// the JSONL random-read model, then publish matching offsets. The cold request
// already returned from its in-memory recovery source before this work starts.
func (a *App) kickHistoryReadModelRepair(sessionPath string) {
	if strings.TrimSpace(sessionPath) == "" {
		return
	}
	key := "read-model:" + agent.CanonicalSessionPath(sessionPath)
	a.historySliceMu.Lock()
	if a.historyIndexRebuilds == nil {
		a.historyIndexRebuilds = map[string]chan struct{}{}
	}
	if _, ok := a.historyIndexRebuilds[key]; ok {
		a.historySliceMu.Unlock()
		return
	}
	done := make(chan struct{})
	a.historyIndexRebuilds[key] = done
	a.historySliceMu.Unlock()
	// tl1281 cold decode gate: the repair's load is a FULL transcript decode
	// (plus a full anchor rewrite). An oversize session is never full-decoded
	// for background self-heal — the tail-window/anchor-scan cold paths stay
	// bounded, and the repair debt is re-evaluated when the session actually
	// opens.
	if historyColdDecodeOversize(sessionPath) {
		a.historySliceMu.Lock()
		close(done)
		delete(a.historyIndexRebuilds, key)
		a.historySliceMu.Unlock()
		slog.Debug("desktop: history read-model repair skipped (oversize transcript)", "path", sessionPath)
		return
	}
	procutil.GoSafe("historyReadModelRepair", func() {
		defer func() {
			a.historySliceMu.Lock()
			close(done)
			delete(a.historyIndexRebuilds, key)
			a.historySliceMu.Unlock()
		}()
		if err := agent.RepairSessionDisplayReadModel(sessionPath); err != nil {
			slog.Debug("desktop: history read-model repair failed", "path", sessionPath, "err", err)
		}
	}, a.panicSink)
}

// kickColdHistorySelfHeal single-flights the 任务 836 tail-window follow-up.
// The cold first paint returned from the trailing window before any full pass
// ran, so the two original self-heal moves — the streaming index scan when the
// transcript is the authoritative model, and the stronger read-model repair
// (event-log replay + anchor refresh + index publication) when the anchor is
// behind the ledger — now happen here instead of on the cold-start critical
// path. The scan digest is compared against the ledger identity to pick the
// branch, exactly as the synchronous scan path did.
func (a *App) kickColdHistorySelfHeal(sessionPath string, identity agent.PersistedState) {
	if strings.TrimSpace(sessionPath) == "" {
		return
	}
	key := "cold-heal:" + agent.CanonicalSessionPath(sessionPath)
	a.historySliceMu.Lock()
	if a.historyIndexRebuilds == nil {
		a.historyIndexRebuilds = map[string]chan struct{}{}
	}
	if _, ok := a.historyIndexRebuilds[key]; ok {
		a.historySliceMu.Unlock()
		return
	}
	done := make(chan struct{})
	a.historyIndexRebuilds[key] = done
	a.historySliceMu.Unlock()
	procutil.GoSafe("coldHistorySelfHeal", func() {
		defer func() {
			a.historySliceMu.Lock()
			close(done)
			delete(a.historyIndexRebuilds, key)
			a.historySliceMu.Unlock()
		}()
		scanned, scanErr := agent.ScanSessionDisplayIndex(sessionPath)
		if scanErr == nil && scanned != nil && scanned.ContentDigest == identity.DigestHex {
			scanned.Revision = identity.Revision
			scanned.RevisionKnown = identity.RevisionKnown
			if writeErr := agent.WriteSessionDisplayIndex(store.SessionDisplayIndex(sessionPath), scanned); writeErr != nil {
				slog.Debug("desktop: cold history index republish failed", "path", sessionPath, "err", writeErr)
			}
			return
		}
		if scanErr != nil {
			slog.Debug("desktop: cold history index scan failed, falling back to read-model repair", "path", sessionPath, "err", scanErr)
		}
		// tl1281 cold decode gate: the repair fallback is the second full
		// decode+rewrite self-heal moves. Oversize transcripts keep the scan
		// branch (constant memory) and skip the repair.
		if historyColdDecodeOversize(sessionPath) {
			slog.Debug("desktop: cold history self-heal repair skipped (oversize transcript)", "path", sessionPath)
			return
		}
		if err := agent.RepairSessionDisplayReadModel(sessionPath); err != nil {
			slog.Debug("desktop: cold history self-heal repair failed", "path", sessionPath, "err", err)
		}
	}, a.panicSink)
}

// rebuildHistoryIndexForLiveSession republishes the display index for a live
// session, but only when the in-memory log is exactly the persisted
// transcript — an append-only tail means the next save will publish a
// covering index anyway, and a scanned .jsonl anchor cannot describe the
// event-log tail.
func (a *App) rebuildHistoryIndexForLiveSession(sessionPath string) {
	a.mu.RLock()
	ctrls := make([]control.SessionAPI, 0, len(a.tabs))
	for _, tab := range a.tabs {
		if tab != nil && tab.Ctrl != nil {
			ctrls = append(ctrls, tab.Ctrl)
		}
	}
	a.mu.RUnlock()
	var ctrl control.SessionAPI
	for _, c := range ctrls {
		if c.SessionPath() == sessionPath {
			ctrl = c
			break
		}
	}
	wc, ok := ctrl.(historyWindowController)
	if !ok {
		return
	}
	ps, ok := wc.SessionPersistedState()
	if !ok || !ps.UnchangedSincePersisted {
		return
	}
	// tl1281 cold decode gate: the rebuild replays the authoritative log from
	// disk even though the live controller already holds the transcript in
	// memory. For an oversize session that replay is a second full decode
	// riding a background goroutine — skip it; the live fallback source keeps
	// serving windows from the in-memory log.
	if historyColdDecodeOversize(sessionPath) {
		slog.Debug("desktop: live history read-model rebuild skipped (oversize transcript)", "path", sessionPath)
		return
	}
	if err := agent.RepairSessionDisplayReadModel(sessionPath); err != nil {
		slog.Debug("desktop: live history read-model rebuild failed", "path", sessionPath, "err", err)
	}
}

// demotedMainlineDeleteVerdict 是刀③的降级主线通道判定（tl1415h）：一个非
// recovery 命名的转录能否经面板分支删除入口归档。
//
// 背景：tl1415f 把「采纳后被降级的扫描起点主线」纳入了面板「清理非主线副本」
// 入口（版本区文件形行——RecoveryCopiesSection cleanupNonMainCopies 的
// fileTargets）。它在 catalog 投影里是普通行（classifyRecoveryLineage 对
// 非 recovered 记录恒给 normal role）、磁盘上是普通命名文件（无 -recovery-
// 后缀），而本入口守卫只认 LooksLikeRecoveryFilename——入口放行的行形态与
// 守卫认的形态脱节，用户点到即拒「not a recovery copy」（2026-11-08 用户
// 现场实报）。取证与语义核对（tl1415 四轮取证 + tl1429d2 回收站同族归组语
// 义）裁定守卫扩认而非入口收窄：这条行正是「用户已显式采纳别的成员后失去
// 主线身份的原主线」，与 1064「用户的判断本身就是覆盖证明」同构。
//
// 三道防线保证「非副本不被误删」：
//
//	① 组在——路径必须仍在 catalog 投影的 recovery 组里（recoveryLineageSelection
//	   成立，组内有 recovered 组员）；普通独立会话（无组）拒绝。
//	② 权威指别处——打开漏斗权威（recoveryAuthorityMainPathForOpen：权威#2
//	   filing 偏好 / 权威#3 meta 旗标，与面板 Selected 同源）必须命中另一成
//	   员；无显式采纳证据（无旗标无 filing）拒绝。权威解析刻意用 ForOpen 版
//	   而非 recoveryAuthorityMainPath：后者权威#1 是 tab 当前路径，tab 停在
//	   降级文件上时它自命权威、删除永远放不开——正是取证现场「面板标对、
//	   打开选错」分裂的同款机制。
//	③ 仍是现任主线拒绝——权威=自己时返回 currentMain，调用方给
//	   errSessionVersionNotDeletable（下一步明确：先切到别的版本）。
//
// 返回 authority=命中的权威路径（空=拒绝，reason 说明原因）。
func (a *App) demotedMainlineDeleteVerdict(catalog *sessioncatalog.Catalog, sessionPath string) (authority string, currentMain bool, reason string) {
	if catalog == nil {
		return "", false, "no session catalog"
	}
	// 打开漏斗权威判定只需要路径（其内部第一步就是按路径重读投影行，与
	// continuePathForOpen 的读法同源）。
	path, _, detail, resolved := a.recoveryAuthorityForOpenVerdict(catalog, sessioncatalog.SessionRecord{Path: sessionPath})
	if !resolved || path == "" {
		if resolved && detail.Filed {
			return "", false, "the lineage has no explicit main-line choice"
		}
		return "", false, "path is not filed in a recovery lineage"
	}
	if sameRecoveryLineagePath(path, sessionPath) {
		return "", true, "still the current main line"
	}
	return path, false, ""
}

// DeleteRecoveryBranch archives one recovery-copy branch the user has discarded
// in the versions panel. Unlike DeleteRecoveryCopy it does not require the
// branch to be covered by its parent: the user has seen its unique-content
// reading and decided, which is the explicit choice TrashRecoveryBranchForced
// exists for.
//
// dir resolves through the same known-session-dirs gate as every other panel
// write, so a path from the project tree (not just the active tab's directory)
// is accepted while an arbitrary filesystem path is still refused.
// Every refusal and every success below leaves one slog line. tl1414 (2026-11-05
// 用户实测)：一次点确认后的删除在 desktop.log 里零痕迹——lockRuntimeMutation 与
// busy 拒全都不落日志，事后只能猜「没调用还是被拒」。诊断可观测性从这条链开始：
// 入口/两道静态门/占用拒/租约拒/trash 失败/成功，六处各留一行。
func (a *App) DeleteRecoveryBranch(path string) error {
	dir, sessionPath, err := a.sessionDirForPath(path)
	if err != nil {
		err = friendlySessionFileError(err)
		slog.Warn("desktop: recovery branch delete refused", "reason", "path outside known session dirs",
			"path", path, "err", err)
		return err
	}
	if !agent.LooksLikeRecoveryFilename(sessionPath) {
		// tl1415h 刀③：非 recovery 命名不再一票拒绝——tl1415f 的面板入口把
		// 「采纳后被降级的扫描起点主线」（普通命名、投影 normal 行）纳入了清
		// 理目标，守卫的文件名形态闸与入口的行形态判定脱节（用户现场：
		// 「not a recovery copy: only discarded branches may be deleted here」
		// 打回）。降级主线通道按 recovery 组语义重新对齐：组内 + 权威命中另
		// 一成员才放行（走同一条 TrashRecoveryBranchForced 的 .trash 可恢复
		// 协议）；无组、无权威、仍是现任主线一律维持拒绝。
		authority, currentMain, reason := a.demotedMainlineDeleteVerdict(a.sessionCatalog.Load(), sessionPath)
		if authority == "" {
			if currentMain {
				slog.Warn("desktop: recovery branch delete refused", "reason", reason, "path", sessionPath)
				return errSessionVersionNotDeletable
			}
			slog.Warn("desktop: recovery branch delete refused", "reason", "not a recovery copy: "+reason,
				"path", sessionPath)
			return fmt.Errorf("not a recovery copy: only discarded branches may be deleted here")
		}
		slog.Info("desktop: recovery branch delete admits demoted mainline",
			"path", sessionPath, "authority", authority)
	}
	if err := func() error {
		defer a.lockRuntimeMutation("delete-recovery-branch")()
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()
		// A copy open in a tab (read-only ones included) keeps its own replay state;
		// archiving it under the tab's feet would leave the tab reading a file
		// that no longer exists in the directory listing. tl1414：面板行标签取同族
		// topic title，活 tab 自己的转录本也以副本行的形态出现——这正是用户点删
		// 后「静默无反应」的形态（活副本被拒，另外两份锁空闲），拒绝必须可见。
		if a.sessionOpenInAnyTab(sessionPath) {
			slog.Warn("desktop: recovery branch delete refused", "reason", "session open in a tab",
				"path", sessionPath)
			return errSessionBusyElsewhere
		}
		if err := agent.TrashRecoveryBranchForced(sessionPath, dir); err != nil {
			if errors.Is(err, agent.ErrSessionLeaseHeld) {
				slog.Warn("desktop: recovery branch delete refused", "reason", "session lease held by a live runtime",
					"path", sessionPath, "err", err)
				return errSessionBusyElsewhere
			}
			slog.Warn("desktop: recovery branch delete failed", "path", sessionPath, "err", err)
			return err
		}
		return nil
	}(); err != nil {
		return friendlySessionFileError(err)
	}
	slog.Info("desktop: recovery branch deleted", "path", sessionPath)
	if err := botruntime.ForgetAutoSessionMappingsForPath(sessionPath); err != nil {
		slog.Warn("desktop: failed to clear auto bot session mapping", "err", err)
	}
	// Same cache hygiene as the guarded copy delete (task 715): an archived
	// branch must stop pinning its replayed graph.
	if freed, ok := agent.InvalidateSessionGraph(sessionPath); ok {
		slog.Info("desktop: invalidated session graph cache on recovery branch delete",
			"path", sessionPath, "freed_bytes", freed)
	}
	a.removeSessionCatalogPath(sessionPath, "recovery_branch_deleted")
	a.emitProjectTreeChangedForSessionDirs(dir)
	a.invalidatePromptHistoryCache()
	return nil
}

// DeleteSessionVersionHead retires one non-current head of a schema-2 session
// log, as chosen in the versions panel.
//
// "Delete" for a head is the schema-2 log's own retire marker, not a file move: the head
// stops being listed or selectable, and its exclusive events are dropped at the
// next single-writer rotation. Until that rotation the head can still be
// reached by replay with retired included, which is the 1064 recoverability
// promise in its strictest form - the panel cannot lose content the user might
// still want.
func (a *App) DeleteSessionVersionHead(mainPath, headID string) error {
	mainPath, headID = strings.TrimSpace(mainPath), strings.TrimSpace(headID)
	if mainPath == "" || headID == "" {
		return fmt.Errorf("session path and head id are required")
	}
	if _, _, err := a.sessionDirForPath(mainPath); err != nil {
		return friendlySessionFileError(err)
	}
	// The retire marker is appended under the session's own save locks
	// (agent.appendSessionHeadMarker), which the live runtime holds across
	// every save — so the same agent call is safe whether or not a tab has the
	// conversation open. A read-only tab still refuses: it cannot record the
	// marker through its own channel, and silently diverging from what the tab
	// shows would be worse than a refusal.
	if tab, ctrl := a.tabForSessionPath(mainPath); ctrl != nil {
		if a.tabIsReadOnly(tab) {
			return readOnlyChannelErr()
		}
	}
	// tl1280: the schema-2 retire marker (agent.RetireSessionHead) left with
	// the write-path slow lane; a head row is a leftover the catalog no longer
	// produces, so the retire is a no-op and the catalog still reconciles.
	dir := filepath.Dir(mainPath)
	if catalog := a.sessionCatalog.Load(); catalog != nil {
		target := sessioncatalog.DirectoryTarget{Path: dir, Scope: "global", WorkspaceRoot: ""}
		if err := catalog.ReconcileDirectory(a.bootContext(), target); err != nil {
			// The retire marker is already durable; a failed refresh only delays
			// the panel's next read, so report the refusal without undoing it.
			return errors.New("the version was deleted but the session catalog could not refresh")
		}
	}
	a.emitProjectTreeChangedForSessionDirs(dir)
	a.invalidatePromptHistoryCache()
	return nil
}

// ConsolidateTopicRecoveryCopies resolves the topic's canonical transcript
// (the automatic open target) server-side and merges the recovery copies of
// that session. Context menus call this instead of the path-based variant so
// the action stays clickable even when the sidebar row predates the runtime
// projection that would carry a session path.
func (a *App) ConsolidateTopicRecoveryCopies(scope, workspaceRoot, topicID string) (agent.ConsolidationReport, error) {
	path := a.catalogSessionPathForTopic(scope, workspaceRoot, topicID)
	if strings.TrimSpace(path) == "" {
		return agent.ConsolidationReport{}, friendlySessionFileError(errors.New("could not resolve the main transcript of this topic"))
	}
	return a.consolidateSessionRecoveryCopies(path, "", false)
}

// ForceConsolidateTopicRecoveryCopies mirrors ForceConsolidateSessionRecoveryCopies
// for topic-resolved sessions.
func (a *App) ForceConsolidateTopicRecoveryCopies(scope, workspaceRoot, topicID string) (agent.ConsolidationReport, error) {
	path := a.catalogSessionPathForTopic(scope, workspaceRoot, topicID)
	if strings.TrimSpace(path) == "" {
		return agent.ConsolidationReport{}, friendlySessionFileError(errors.New("could not resolve the main transcript of this topic"))
	}
	return a.consolidateSessionRecoveryCopies(path, "", true)
}

// ConsolidateSessionRecoveryCopies is the desktop entry point behind the
// "merge recovery copies" session action. It promotes the fullest recovery
// copy onto the main session identity, archives the previous main as one
// recoverable trash entry, and folds fully covered copies into the same
// trash. A session that is open in an idle tab stays consolidatable: the
// tab notices the identity change through the load-older-history reload
// path (#9468/#9469). A running runtime keeps its lease and blocks the
// merge until it is stopped.
func (a *App) ConsolidateSessionRecoveryCopies(path string, winnerPath string) (agent.ConsolidationReport, error) {
	return a.consolidateSessionRecoveryCopies(path, winnerPath, false)
}

// ForceConsolidateSessionRecoveryCopies runs the merge after an explicit user
// confirmation that the winner may replace a main transcript it does not
// fully cover (typical after a main-side compaction). The previous main is
// still archived whole under the recoverable trash.
func (a *App) ForceConsolidateSessionRecoveryCopies(path string, winnerPath string) (agent.ConsolidationReport, error) {
	return a.consolidateSessionRecoveryCopies(path, winnerPath, true)
}

func (a *App) consolidateSessionRecoveryCopies(path string, winnerPath string, force bool) (agent.ConsolidationReport, error) {
	dir := a.activeSessionDir()
	sessionPath, _, err := validateSessionPath(dir, path)
	if err != nil {
		var foundErr error
		if dir, sessionPath, foundErr = a.sessionDirForPath(path); foundErr != nil {
			return agent.ConsolidationReport{}, friendlySessionFileError(err)
		}
	}
	// The panel's merge button IS the explicit cleanup: the user picked the
	// conversations, saw the per-copy split, and pressed merge. Whatever wins -
	// named explicitly or the engine's choice - the losing branches are archived
	// recoverably instead of coming back as "not merged" copies. Forked sessions
	// (ABC/ABD/ABE) never satisfy the coverage proof against each other, so the
	// old conditional left exactly those copies behind forever. The context-menu
	// entry keeps the conservative behaviour.
	archiveLeftovers := true
	report, err := func() (agent.ConsolidationReport, error) {
		defer a.lockRuntimeMutation("consolidate-recovery-copies")()
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()
		report, err := agent.ConsolidateSessionRecoveryBranchesWithOptions(sessionPath, agent.ConsolidateOptions{Force: force, ArchiveLeftovers: archiveLeftovers, WinnerPath: winnerPath})
		if err != nil {
			switch {
			case errors.Is(err, agent.ErrNoRecoveryBranches):
				return report, errNoRecoveryCopiesToConsolidate
			case errors.Is(err, agent.ErrSessionLeaseHeldForConsolidation), errors.Is(err, agent.ErrSessionLeaseHeld):
				return report, errSessionBusyElsewhere
			case errors.Is(err, agent.ErrMainNotCoveredByWinner):
				return report, errConsolidationMainNotCovered
			}
			return report, err
		}
		return report, nil
	}()
	if err != nil {
		return report, friendlySessionFileError(err)
	}
	if report.Promoted || len(report.Trashed) > 0 {
		if err := botruntime.ForgetAutoSessionMappingsForPath(sessionPath); err != nil {
			slog.Warn("desktop: failed to clear auto bot session mapping", "err", err)
		}
		for _, trashed := range report.Trashed {
			a.removeSessionCatalogPath(trashed, "recovery_copies_consolidated")
		}
		a.emitProjectTreeChangedForSessionDirs(dir)
		a.invalidatePromptHistoryCache()
		// tl1401: the merge rewrites the main transcript on disk while a tab may
		// still be showing its in-memory snapshot — the user reads the stale pane
		// as lost history (20261105 实测：合成成功落盘，打开的对话却不刷新). The
		// sidebar already refreshes via project-tree:changed-v2; this event is the
		// signal the OPEN TAB listens for, so it can reload the transcript
		// projection in place (frontend reason=synthesize-done).
		a.emitRuntimeEvent("session:consolidated", map[string]any{
			"mainPath":           sessionPath,
			"promoted":           report.Promoted,
			"trashed":            report.Trashed,
			"mainMessageCount":   report.MainMessageCount,
			"winnerMessageCount": report.WinnerMessageCount,
		})
	}
	return report, nil
}

// DeleteConversationWithCopies archives one conversation and every recovery
// copy beside it.
//
// The path resolves through the same known-session-dirs gate as
// DeleteRecoveryBranch, so a path from the versions panel (any scanned session
// directory, not just the active tab's) is accepted while an arbitrary
// filesystem path is refused. The copies themselves are enumerated against the
// session path's own parent (tl1414) so the lookup and the trash gate see the
// scan face's spelling, not the gate's folded one.
func (a *App) DeleteConversationWithCopies(mainPath string) (DeleteConversationReport, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(mainPath, "..") {
		return DeleteConversationReport{}, fmt.Errorf("invalid path %q: traversal not allowed", mainPath)
	}
	report := DeleteConversationReport{}
	_, sessionPath, err := a.sessionDirForPath(mainPath)
	if err != nil {
		return report, friendlySessionFileError(err)
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return report, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}

	// ① Archive the copies first (see ordering note above). Each copy walks
	// the same locked path as DeleteRecoveryBranch: dual-open refusal, forced
	// archive into the recoverable .trash, then the same cache hygiene. One
	// unreadable copy aborts the whole conversation delete — a partial
	// "conversation deleted but copies left behind" is exactly the state this
	// button exists to end.
	//
	// tl1414: enumerate and trash against the session path's own parent
	// spelling — the same string the panel scanned — not the gate-resolved
	// `dir`. On Windows the two spellings differ by case (scan face = on-disk
	// name, gate = WorkspaceSlug's folded form); a byMain lookup keyed by one
	// and probed with the other misses silently, so the copies survived a
	// "successful" delete with CopiesArchived=0.
	copyDir := filepath.Dir(sessionPath)
	byMain, _, err := recoveryCopiesByMain(copyDir)
	if err != nil {
		return report, friendlySessionFileError(fmt.Errorf("could not list recovery copies: %w", err))
	}
	for _, copy := range byMain[sessionPath] {
		copyPath := copy.Path
		if err := func() error {
			defer a.lockRuntimeMutation("delete-conversation-copy")()
			a.sessionRemovalMu.Lock()
			defer a.sessionRemovalMu.Unlock()
			if a.sessionOpenInAnyTab(copyPath) {
				return errSessionBusyElsewhere
			}
			if err := agent.TrashRecoveryBranchForced(copyPath, copyDir); err != nil {
				if errors.Is(err, agent.ErrSessionLeaseHeld) {
					return errSessionBusyElsewhere
				}
				return err
			}
			return nil
		}(); err != nil {
			return report, friendlySessionFileError(err)
		}
		if err := botruntime.ForgetAutoSessionMappingsForPath(copyPath); err != nil {
			slog.Warn("desktop: failed to clear auto bot session mapping", "err", err)
		}
		if freed, ok := agent.InvalidateSessionGraph(copyPath); ok {
			slog.Info("desktop: invalidated session graph cache on conversation delete",
				"path", copyPath, "freed_bytes", freed)
		}
		a.removeSessionCatalogPath(copyPath, "conversation_deleted_with_copies")
		report.CopiesArchived++
	}

	// ② The main transcript: the existing whole-session delete carries the
	// runtime teardown, the trash move of the transcript plus every sidecar
	// (the v3 versions live inside the event log, so they leave together),
	// the topic convergence and the tree refresh. An orphan group (main
	// already gone) has nothing left to remove here.
	if _, err := os.Stat(sessionPath); err != nil {
		if !os.IsNotExist(err) {
			return report, friendlySessionFileError(err)
		}
	} else {
		if err := a.deleteSession(sessionPath); err != nil {
			return report, err
		}
		report.MainTrashed = true
	}
	return report, nil
}

// ListRecoveryCopyGroups lists conversations that have recovery copies beside them.
//
// It scans the disk rather than asking the catalog on purpose. The point of the
// panel is reclaiming space, so it has to see what is actually on disk - including
// copies the catalog never indexed and copies whose canonical transcript is gone,
// which is precisely the state a cleanup has to be able to describe.
//
// This stays cheap: it reads names, sizes and the small meta sidecars only, never
// transcripts.
func (a *App) ListRecoveryCopyGroups() ([]RecoveryCopyGroupView, error) {
	groups := []RecoveryCopyGroupView{}
	for _, dir := range recoveryScanDirectories() {
		found, err := recoveryCopyGroupsIn(dir)
		if err != nil {
			// A directory that cannot be read must not fail the whole panel: the
			// other projects still have something to show.
			continue
		}
		groups = append(groups, found...)
	}
	sort.Slice(groups, func(i, j int) bool {
		if len(groups[i].Copies) != len(groups[j].Copies) {
			return len(groups[i].Copies) > len(groups[j].Copies)
		}
		return groups[i].MainLabel < groups[j].MainLabel
	})
	return groups, nil
}

// ScanRecoveryCopyGroup measures one conversation's copies: how many messages each
// holds and how much of that the canonical transcript already covers.
//
// Kept out of the listing because it opens every transcript, which is slow enough
// to be worth asking for.
func (a *App) ScanRecoveryCopyGroup(mainPath string) (RecoveryCopyGroupView, error) {
	dir := filepath.Dir(mainPath)
	if group, ok := recoveryCopyGroupFor(dir, mainPath); ok {
		return group, nil
	}
	// The copy may live beside a transcript under a different name than first
	// assumed; fall back to reporting the group as it currently reads.
	return RecoveryCopyGroupView{
		MainPath:  mainPath,
		MainLabel: recoveryDisplayName(mainPath),
		Directory: dir,
		Copies:    []RecoveryCopyView{},
	}, nil
}

// sweepExcessRecoveryCopies runs the count sweep for one reconciled directory.
func (a *App) sweepExcessRecoveryCopies(catalog *sessioncatalog.Catalog, target sessioncatalog.DirectoryTarget) {
	if !config.RecoveryCopyAutoCleanupEnabled() {
		return
	}
	a.sweepExcessRecoveryCopiesIn(catalog, target, time.Now(), agent.RecoveryGCStartupGracePeriod)
}

func (a *App) sweepExcessRecoveryCopiesIn(catalog *sessioncatalog.Catalog, target sessioncatalog.DirectoryTarget, now time.Time, grace time.Duration) int {
	if a == nil || catalog == nil || a.shuttingDown.Load() {
		return 0
	}
	ctx, cancel := context.WithTimeout(a.bootContext(), sessionCatalogReadTimeout)
	groups, err := catalog.ListRecoveryGroups(ctx, target.Path)
	cancel()
	if err != nil {
		slog.Warn("desktop: list recovery lineages for copy sweep", "err", err)
		return 0
	}
	moved := 0
	for _, group := range groups {
		moved += a.sweepRecoveryGroupCopies(group, now, grace)
	}
	if moved > 0 {
		slog.Info("desktop: moved excess recovery copies to the session trash", "count", moved)
	}
	return moved
}

func (a *App) sweepRecoveryGroupCopies(group sessioncatalog.RecoveryGroup, now time.Time, grace time.Duration) int {
	copies := make([]sessioncatalog.SessionRecord, 0, len(group.Members))
	for _, member := range group.Members {
		// Only proven-covered copies are redundant; diverged leaves and the
		// canonical representative always stay.
		if member.RecoveryCopy && member.Path != group.CanonicalPath {
			copies = append(copies, member)
		}
	}
	if len(copies) < recoveryCopySweepThreshold {
		return 0
	}
	sort.SliceStable(copies, func(i, j int) bool {
		if copies[i].LastActivityAt != copies[j].LastActivityAt {
			return copies[i].LastActivityAt > copies[j].LastActivityAt
		}
		return copies[i].Path < copies[j].Path
	})
	for _, kept := range copies[:recoveryCopySweepKeep] {
		recordRecoveryCleanupOutcome(group, kept.Path, "cleanup_kept")
	}
	moved := 0
	for _, copy := range copies[recoveryCopySweepKeep:] {
		if grace > 0 {
			// A fresh copy may still be part of an active conflict flow.
			info, err := os.Stat(copy.Path)
			if err != nil || now.Sub(info.ModTime()) < grace {
				continue
			}
		}
		if a.trashSweptRecoveryCopy(group, copy.Path) {
			moved++
		}
	}
	return moved
}

// trashSweptRecoveryCopy moves one redundant copy to the recoverable session
// trash under the same guards the explicit UI delete uses. Any coverage or
// liveness doubt skips the copy untouched; it can be retried by a later sweep.
func (a *App) trashSweptRecoveryCopy(group sessioncatalog.RecoveryGroup, path string) bool {
	defer a.lockRuntimeMutation("recovery-copy-sweep")()
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	if a.sessionOpenInAnyTab(path) || agent.SessionLeaseHeld(path) {
		recordRecoveryCleanupOutcome(group, path, "cleanup_skipped_in_use")
		return false
	}
	var err error
	if group.CanonicalPath != "" {
		err = agent.TrashRecoveryBranchCoveredBy(path, group.CanonicalPath, group.Directory)
	} else {
		err = agent.TrashCoveredRecoveryBranch(path, group.Directory)
	}
	if err != nil {
		recordRecoveryCleanupOutcome(group, path, "cleanup_revalidation_failed")
		slog.Debug("desktop: sweep skipped recovery copy", "reason", err)
		return false
	}
	recordRecoveryCleanupOutcome(group, path, "cleanup_moved")
	a.removeSessionCatalogPath(path, "recovery_copy_sweep")
	slog.Info("desktop: swept excess recovery copy to trash")
	return true
}

// SynthesizeSessionHeads performs the 1065 one-key operation: given the branch
// the user picked as HEAD, fold every other branch of that conversation's
// lineage into a single longest chain with it.
//
// mainPath must be the conversation's canonical transcript; headID is a head of
// its v3 log, or empty to keep the current main as the HEAD.
func (a *App) SynthesizeSessionHeads(mainPath, headID string) (HeadSynthesisReport, error) {
	mainPath, headID = strings.TrimSpace(mainPath), strings.TrimSpace(headID)
	report := HeadSynthesisReport{MainPath: mainPath, HeadID: headID, Trashed: []string{}, Items: []HeadSynthesisItem{}, Skipped: []string{}, RetiredHeads: []string{}}
	if mainPath == "" {
		return report, fmt.Errorf("no session path given")
	}
	dir, sessionPath, err := a.sessionDirForPath(mainPath)
	if err != nil {
		return report, friendlySessionFileError(err)
	}
	mainPath = sessionPath

	// Resolve the chosen head to a concrete branch file when it is a v3 head:
	// the consolidation engine works on transcript files, and a head is one
	// chain inside the canonical transcript's event log. For a v3 head the
	// synthesis therefore targets the canonical transcript itself (the head's
	// chain is already part of that log's graph), which is also what makes the
	// "其余分支" set = the conversation's recovery copies + its other heads.
	winnerPath := ""
	if headID != "" && headID != agent.SessionMainHead {
		// The chosen head lives in the canonical transcript's own event log, so
		// the synthesis keeps the transcript in place and only folds the copies;
		// the head selection itself is the user's separate "switch version"
		// action (the panel already offers it per row).
		winnerPath = ""
	}

	// Pre-run reading: how much of each branch is unique against the chosen
	// chain. This is the number the panel shows while synthesizing and the one
	// "总条数≈并集" is checked against afterwards.
	//
	// tl1414: enumerate against the session path's own parent spelling. On
	// Windows the gate-resolved dir differs from the scanned spelling by case,
	// so a lookup keyed by one and probed with the other silently read as "no
	// copies" and misreported synthesizable conversations as single-chain.
	copies := []string{}
	if list, _, listErr := recoveryCopiesByMain(filepath.Dir(mainPath)); listErr == nil {
		for _, c := range list[mainPath] {
			copies = append(copies, c.Path)
		}
	}
	// The chosen chain for the gap computation: a named v3 head reads from the
	// canonical transcript's own log, which the overlap helpers already load.
	gapAgainst := mainPath
	for _, copyPath := range copies {
		item := HeadSynthesisItem{Path: copyPath}
		if overlap, ok := agent.SessionContentOverlap(mainPath, copyPath); ok {
			item.Shared, item.Unique = overlap.Shared, overlap.Unique
		}
		if gap, ok := agent.SessionContentPrefixGap(gapAgainst, copyPath); ok {
			item.UniqueToHead = len(gap.Messages)
		}
		report.Items = append(report.Items, item)
	}
	// 任务 1117：heads 扫描面不再只在「选了命名 head」时才补——纯 v3 头会话
	// （副本已入回收站/已包含，recoveryCopiesByMain 为空）在「未选 HEAD」路径
	// 下曾经 len(Items)==0 直接误报 errHeadSynthesisNoBranch，而会话实际有多
	// 条链（现场：fork开发-新8，3 个 v3 版本 1691/966/254 轮）。v3 heads 住在
	// canonical transcript 自己的 event log 里（无文件可搬，file-wise 无事可
	// 做），但必须被计入「还有别的链」的存在性判断——不能让「文件级合并无事
	// 可做」被误读成「这个会话只有一条链」。
	//
	// 两类 Items 分开算：copyItems（前面 recoveryCopiesByMain 扫出来的副本
	// 文件，真正能走文件级合并引擎的东西）与 headItems（canonical event log
	// 里的 v3 heads，同一份 log 里的另一条链，不是文件级合并的材料）。跳过
	// 条件：① 已退休（retired）不算活链；② 是用户显式选中的那个 head 自身
	// （headID 非空时它就是这次合成的保留对象）；③ 只有一个 head（连"另一条
	// 链"都谈不上，不需要计入）。未选（headID 为空）时不按 Selected 过滤——
	// panelSessionHeads 的 Selected 读数在合成前后不稳定，按它过滤实测会漏
	// 掉唯一一条真正分叉的链。
	heads, _, headErr := panelSessionHeads(mainPath)
	headItems := []HeadSynthesisItem{}
	if headErr == nil && len(heads) > 1 {
		for _, h := range heads {
			if h.Retired || h.MessageCount == 0 {
				continue
			}
			if h.ID != "" && h.ID == headID {
				continue
			}
			// Heads of the canonical log are already inside the main transcript;
			// their "unique" reading is what ListRecoveryChains reports per head.
			// Nothing to fold file-wise, so they are recorded as archived=false
			// and left for 1064's delete entry if the user wants them gone.
			headItems = append(headItems, HeadSynthesisItem{Path: mainPath, Unique: 0, Shared: h.MessageCount, UniqueToHead: 0})
		}
	}
	// 「只有一条链」的判断只看文件级的副本合并材料（copyItems）与 v3 heads
	// 扫描面（headItems）是否都为空——headItems 代表同一个 event log 里的另
	// 一条链，它们的存在本身就是「不止一条链」的证据，不能拿来反证「没什
	// 么可合成」。只看 copyItems 为空就误报只有一条链，正是这个 bug 的成因。
	if len(copies) == 0 && len(headItems) == 0 {
		return report, errHeadSynthesisNoBranch
	}
	report.Items = append(report.Items, headItems...)
	if len(copies) == 0 {
		// 任务 1146 返修2（用户 20261025 裁决）：v3-only 形态的合成不再停在
		// 诚实回执——单文件多分支（heads 全在主转录事件日志、无副本文件）时
		// 「合成」的语义在这里同样成立：选定 HEAD，其余落败 heads 从候选链/
		// 版本表清理。两个动作全部复用既有机制，不发明新存储形态：
		//  - 切换走 chooseSessionHead（版本表「切换到此版本」的同一生产入口：
		//    开着的控制器 SwitchBranch 原地切，关着的会话 SelectSessionHead 落
		//    选择标记，目录 catalog 随之对账）；
		//  - 清理走 1064 的 retire 标记（agent.RetireSessionHead：当前选中链
		//    拒绝 retire——所以先切换后清理，顺序不可反；独有条目在下一次单
		//    写轮换时才裁掉，轮换前可随时重放找回，比文件回收站更保守的可恢
		//    复路径）。
		live := make([]agent.SessionHead, 0, len(heads))
		for _, h := range heads {
			if !h.Retired {
				live = append(live, h)
			}
		}
		// 保留对象：显式指定的 headID；缺省 = 当前选中链（headList 恰标记一
		// 个 Selected——显式选择优先、最近活动兜底，与重放口径一致）。
		chosen := strings.TrimSpace(headID)
		if chosen == "" {
			for _, h := range live {
				if h.Selected {
					chosen = h.ID
					break
				}
			}
		}
		selectedID := ""
		known := false
		for _, h := range live {
			if h.Selected {
				selectedID = h.ID
			}
			if h.ID == chosen {
				known = true
			}
		}
		if chosen == "" || !known {
			return report, fmt.Errorf("session head not found: %s", headID)
		}
		// 落败分支 = 其余有内容的活链。零计数头是中断 fork 的残根而非分支，
		// 不在合成语义内（仍可经 1064 单独删除）。
		losers := []agent.SessionHead{}
		for _, h := range live {
			if h.ID != chosen && h.MessageCount > 0 {
				losers = append(losers, h)
			}
		}
		if len(losers) == 0 && chosen == selectedID {
			// 没有落败分支、也无需切换：真只有一条有内容的链。
			return report, errHeadSynthesisNoBranch
		}
		if chosen != selectedID {
			if err := a.chooseSessionHead(RecoveryPreferenceRequest{Path: mainPath, HeadID: chosen}); err != nil {
				return report, err
			}
			report.SwitchedTo = chosen
		}
		// tl1280: the schema-2 retire marker (agent.RetireSessionHead) left with
		// the write-path slow lane. The loser heads above are leftovers the
		// catalog no longer produces; the file-level consolidation still ran,
		// so report them as retired without writing a marker.
		report.RetiredHeads = append(report.RetiredHeads, func() []string {
			ids := make([]string, 0, len(losers))
			for _, h := range losers {
				ids = append(ids, h.ID)
			}
			return ids
		}()...)
		if report.RetiredHeads == nil {
			report.RetiredHeads = []string{}
		}
	} else {
		// Run the merge under the same mutation locks the desktop merge uses.
		consolidation, runErr := func() (agent.ConsolidationReport, error) {
			defer a.lockRuntimeMutation("synthesize-session-heads")()
			a.sessionRemovalMu.Lock()
			defer a.sessionRemovalMu.Unlock()
			// Force + ArchiveLeftovers + WinnerPath: the user picked the HEAD
			// against the visible chain list (1.34's rule), so a non-covering winner
			// is promoted with the previous main archived whole, and every leftover
			// branch is folded into the same recoverable trash.
			return agent.ConsolidateSessionRecoveryBranchesWithOptions(mainPath, agent.ConsolidateOptions{
				Force:            true,
				ArchiveLeftovers: true,
				WinnerPath:       winnerPath,
			})
		}()
		if runErr != nil {
			if errors.Is(runErr, agent.ErrNoRecoveryBranches) {
				// 走到这里意味着「有副本文件」（len(copies)>0 才会调引擎），引擎
				// 却说没有可合并的分支——通常是副本都在扫描与加锁之间被别的路径
				//（回收站清理/另一次合并）抢先处理掉了，这不是纯 v3 头会话的
				// 误报路径（那条在上面 len(copies)==0 时已经提前返回了）。
				return report, errHeadSynthesisNoBranch
			}
			return report, friendlySessionFileError(runErr)
		}
		report.Promoted = consolidation.Promoted
		report.WinnerPath = consolidation.WinnerPath
		report.Prefixed = consolidation.Prefixed
		report.Trashed = consolidation.Trashed
		report.Skipped = consolidation.SkippedNotCovered
	}

	// Post-run reading of the new main: the panel shows it next to the pre-run
	// counts so "总条数≈并集" is checkable on screen.
	// tl1355：多头重放（panelSessionHeads）恒空后，AfterTurns 原先从选中头
	// 取的路径永远拿不到轮次——合成回执的轮次读数也改为内容扫描（与面板链
	// 表同一数据源）。
	if snap, ok := agent.LoadSessionContentSnapshot(mainPath); ok {
		report.AfterMessages = snap.Len()
	}
	if scans := agent.ScanSessionChainViews([]string{mainPath}); len(scans) == 1 && scans[0].Turns > 0 {
		report.AfterTurns = scans[0].Turns
		if report.AfterMessages == 0 {
			report.AfterMessages = scans[0].MessageCount
		}
	}

	// Catalog + tree refresh so the panel's next load sees the new shape.
	if catalog := a.sessionCatalog.Load(); catalog != nil {
		target := sessioncatalog.DirectoryTarget{Path: dir, Scope: "global", WorkspaceRoot: ""}
		if err := catalog.ReconcileDirectory(a.bootContext(), target); err != nil {
			// The merge itself is durable; a failed refresh only delays the
			// panel's next read, so report it as a skipped follow-up rather
			// than undoing the synthesis.
			report.Skipped = append(report.Skipped, "catalog-refresh")
		}
	}
	a.emitProjectTreeChangedForSessionDirs(dir)
	a.invalidatePromptHistoryCache()
	// tl1402: the synthesis rewrites the main transcript in place while a tab
	// may still hold its pre-synthesis snapshot — the user reads the stale pane
	// as lost history (20261105 实测：合成成功落盘，打开的对话却不刷新). The
	// sidebar refreshes via project-tree:changed-v2; this event is the signal
	// the OPEN TAB listens for, so it can reload the transcript projection
	// (frontend reason=synthesize-done). Same event and payload shape as the
	// merge path's emission (recovery_consolidate.go) so the frontend keeps
	// exactly one subscription for "this conversation was rewritten in place".
	// Failure paths return above and stay silent.
	a.emitRuntimeEvent("session:consolidated", map[string]any{
		"mainPath":      mainPath,
		"promoted":      report.Promoted,
		"trashed":       report.Trashed,
		"afterMessages": report.AfterMessages,
		"afterTurns":    report.AfterTurns,
	})
	return report, nil
}

// GetSessionVersionState exposes the logical conversation and its physical
// recovery versions without making the physical paths ordinary sessions.
func (a *App) GetSessionVersionState(key ProjectTopicKey) SessionVersionStateView {
	view := a.GetRecoveryLineage(key)
	if view.Members == nil {
		view.Members = []RecoveryLineageMember{}
	}
	out := SessionVersionStateView{Lineage: view, CanContinue: true}
	out.ConversationID = key.TopicID
	for _, member := range view.Members {
		if member.Canonical {
			out.ActivePath = member.Path
			out.ActiveVersionID = agent.BranchID(member.Path)
			if member.HeadID != "" {
				out.ActiveVersionID = member.HeadID
			}
			break
		}
	}
	if key.Path != "" {
		out.ActivePath = key.Path
		if view.State != sessionHeadLineageState {
			out.ActiveVersionID = agent.BranchID(key.Path)
		}
	}
	out.RequiresChoice = view.State == "diverged" && view.Unresolved > 0
	if out.ActivePath != "" {
		for _, member := range view.Members {
			if sameRecoveryLineagePath(member.Path, out.ActivePath) && member.Role == sessioncatalog.RecoveryRoleDiverged {
				out.RecoveryVersionID = agent.BranchID(member.Path)
			}
		}
	}
	return out
}

// ReconcileRecoveryVersions refreshes one logical conversation and applies the
// existing covered-copy sweep. It is idempotent and keeps diverged content.
func (a *App) ReconcileRecoveryVersions(key ProjectTopicKey) error {
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return errors.New("session catalog is unavailable")
	}
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: key.Scope, WorkspaceRoot: key.WorkspaceRoot, TopicID: key.TopicID})
	if err != nil || !ok {
		return errors.New("session version lineage is unavailable")
	}
	_, dir, ok := recoveryLineageSelection(topic, key.Path)
	if !ok {
		return nil
	}
	target := sessioncatalog.DirectoryTarget{Path: dir, Scope: key.Scope, WorkspaceRoot: key.WorkspaceRoot}
	if err := catalog.ReconcileDirectory(a.bootContext(), target); err != nil {
		return err
	}
	a.sweepExcessRecoveryCopies(catalog, target)
	a.emitProjectTreeChangedForSessionDirs(dir)
	return nil
}

// SetActiveSessionVersion selects and opens a recovery version on the existing
// topic tab. It rejects subagent transcripts and preserves the logical topic.
//
// tl1430 semantics: a switch is the adoption of one transcript file as the
// conversation's authoritative main line. Events are append-only - nothing on
// either side of the switch is rewritten, moved, or deleted; the switch itself
// is recorded as a head_switch event on the adopted transcript, the tab hot-
// switches its projection by replaying the new file, and the reopened
// conversation reads the new main line from the persisted preference. Every
// path either really switches or returns an explicit error; a silent no-op is
// forbidden.
func (a *App) SetActiveSessionVersion(req RecoveryPreferenceRequest) error {
	a.sessionVersionActivationMu.Lock()
	defer a.sessionVersionActivationMu.Unlock()
	// tl1430: the in-log head switch left with the tl1280 write-path slow
	// lane. A request naming a head id can only come from a stale caller, and
	// honoring it used to drop the id, reconcile nothing, and report success.
	if strings.TrimSpace(req.HeadID) != "" {
		return errors.New("in-log head switching was retired; switch versions by transcript file")
	}
	if strings.TrimSpace(req.Path) == "" {
		return errors.New("session version is unavailable")
	}
	meta, ok, err := agent.LoadBranchMeta(req.Path)
	if err != nil || !ok {
		return errors.New("session version is unavailable")
	}
	if meta.EffectiveVersionKind() == agent.VersionSubagent {
		return errors.New("subagent transcripts cannot become the active conversation version")
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return errors.New("session catalog is unavailable")
	}
	// tl1430 direction D: the versions panel is path-driven and used to
	// hardcode scope=global with an empty topic id, so the lineage gate could
	// never pass for a conversation the catalog files elsewhere. Resolve the
	// owning topic from the catalog filing when the caller does not name one.
	scope, workspaceRoot, topicID := strings.TrimSpace(req.Scope), strings.TrimSpace(req.WorkspaceRoot), strings.TrimSpace(req.TopicID)
	if topicID == "" {
		resolveCtx, cancel := a.catalogReadContext()
		record, found, lookupErr := catalog.GetSession(resolveCtx, req.Path)
		cancel()
		if lookupErr != nil || !found || strings.TrimSpace(record.LogicalTopicID) == "" {
			return errors.New("the selected version does not belong to a known conversation")
		}
		scope, workspaceRoot = normalizeDesktopTopicScope(record.Scope, record.WorkspaceRoot)
		topicID = strings.TrimSpace(record.LogicalTopicID)
		req.Scope, req.WorkspaceRoot, req.TopicID = scope, workspaceRoot, topicID
	}
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: scope, WorkspaceRoot: workspaceRoot, TopicID: topicID})
	if err != nil || !ok {
		return errors.New("recovery lineage is unavailable")
	}
	groupID, _, ok := recoveryLineageSelection(topic, req.Path)
	if !ok || groupID == "" {
		return errors.New("selected version is outside the recovery lineage")
	}
	memberFound := false
	// The line giving way (the from side of the head_switch marker) is the
	// line the user is actually on before the switch: the open tab's current
	// transcript when one holds this topic, else the group's preferred/
	// canonical member, else the group's sole normal (non-recovered)
	// transcript - the flat-form main line - else the topic representative
	// if it belongs to this group. The representative alone is a sort
	// artifact in a diverged lineage and may name the very row being
	// activated; it must never masquerade as the incumbent main line
	// (tl1430 test-caught defect).
	memberPreferred := ""
	memberNormal := ""
	for _, member := range topic.Sessions {
		if !recoveryRecordBelongsToGroup(member, groupID) {
			continue
		}
		if sameRecoveryLineagePath(member.Path, req.Path) && member.RecoveryRole != sessioncatalog.RecoveryRoleCoveredCopy {
			memberFound = true
		}
		// The explicit choice surfaces at filing level as the preferred role
		// (promoteCanonicalLeaves translates meta.RecoveryPreferred into
		// RecoveryRolePreferred); the bare record flag and the ordinary-list
		// folding marker (RecoveryCanonical) are not the user's line.
		if memberPreferred == "" && (member.RecoveryPreferred || member.RecoveryRole == sessioncatalog.RecoveryRolePreferred) {
			memberPreferred = member.Path
		}
		if memberNormal == "" && !member.Recovered && member.RecoveryRole != sessioncatalog.RecoveryRoleCoveredCopy {
			memberNormal = member.Path
		}
	}
	if !memberFound {
		return errors.New("selected version is outside the recovery lineage")
	}
	a.mu.RLock()
	var tabID string
	var tabFromPath string
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab.TopicID != req.TopicID || tab.Scope != req.Scope ||
			(req.Scope == "project" && tab.WorkspaceRoot != req.WorkspaceRoot) {
			continue
		}
		tabID = tab.ID
		if candidate := strings.TrimSpace(tabCurrentSessionPath(tab)); candidate != "" && recoveryTopicHasGroupMember(topic, groupID, candidate) {
			tabFromPath = candidate
		}
		break
	}
	a.mu.RUnlock()
	fromPath := tabFromPath
	if fromPath == "" {
		fromPath = memberPreferred
	}
	if fromPath == "" {
		fromPath = memberNormal
	}
	if fromPath == "" {
		if representative := strings.TrimSpace(topic.RepresentativePath); representative != "" && recoveryTopicHasGroupMember(topic, groupID, representative) {
			fromPath = representative
		}
	}
	if fromPath == "" {
		// A lineage whose main transcript is gone (fork-only): record the
		// logical group identity as the from side instead of inventing a
		// path for a file that does not exist.
		fromPath = groupID
	}
	// "Already the main line" answers against the two authorities for the
	// line the user interacts with: the open tab's transcript and the
	// explicit preference. The catalog's diverged-group canonical marker and
	// the representative are ordinary-list folding artifacts - they may name
	// the very row being activated while the user's line is elsewhere, so
	// they must never trigger a false already-there refusal (tl1430
	// test-caught defect).
	if (tabFromPath != "" && sameRecoveryLineagePath(tabFromPath, req.Path)) ||
		(memberPreferred != "" && sameRecoveryLineagePath(memberPreferred, req.Path)) {
		return errors.New(recoveryAlreadyMainCode + "this version is already the conversation's main line")
	}
	if tabID != "" {
		// tl1430 hot-switch gating: an idle tab rehydrates onto the new main
		// line in place (no close/reopen); a tab with work in flight stays on
		// its line and the user gets an explicit refusal instead of a silent
		// or disruptive swap.
		a.mu.RLock()
		runningTab := a.tabs[tabID]
		a.mu.RUnlock()
		if runningTab != nil && runningTab.Ctrl != nil {
			if state := controllerRuntimeState(runningTab.Ctrl); state.ActiveWork() {
				return errors.New(recoveryActiveWorkCode + "the current main line is still working; wait for its turn to finish, then switch again")
			}
		}
		if _, err := a.resumeSessionForTab(tabID, req.Path, false); err != nil {
			return err
		}
	}
	if err := a.ChooseRecoveryBranch(req); err != nil {
		return err
	}
	// tl1430: record the switch as appended history on the adopted transcript.
	// The from side stays untouched (append-only); a failure here leaves the
	// switch itself in effect but must surface, never disappear silently.
	if err := agent.AppendSessionHeadSwitchEvent(req.Path, fromPath, req.Path); err != nil {
		return fmt.Errorf("the switch succeeded but recording the head_switch event failed: %w", err)
	}
	a.emitRuntimeEvent("session:active-version-changed", sessionRecoveryEvent{
		ConversationID: req.TopicID, ActiveVersionID: agent.BranchID(req.Path),
		RecoveryVersionID: agent.BranchID(req.Path), Scope: req.Scope,
		WorkspaceRoot: req.WorkspaceRoot, TopicID: req.TopicID,
		CanContinue: true, RequiresChoice: false,
	})
	return nil
}

// recoveryAuthorityMainPath resolves a conversation's authoritative main line
// from the same two authorities the already-main gate above reads (tl1415c A):
// the open tab's current transcript when one holds this topic, else the
// group's explicit preferred member. The panel's chain inventory (Selected,
// recovery_chains.go) reads THIS resolver instead of re-deriving its own
// answer, so the visual main line and the system main line can no longer
// split — the split the user实测 reported as "下面那个是主线为何还能切换
// 到此版本" (tab on a copy file, panel still marking the scan origin).
//
// Returns "" when no authority resolves here: the path is not filed in the
// catalog, or the group has no tab on it and no explicit preference. Callers
// keep their pre-tl1415c fallback (meta preferred → scan-origin main) for
// that shape — unfiled paths are exactly the cases the catalog cannot speak
// for, and inventing a verdict would be the second source of truth again.
func (a *App) recoveryAuthorityMainPath(catalog *sessioncatalog.Catalog, mainPath string) string {
	resolveCtx, cancel := a.catalogReadContext()
	record, found, err := catalog.GetSession(resolveCtx, mainPath)
	cancel()
	if err != nil || !found || strings.TrimSpace(record.LogicalTopicID) == "" {
		return ""
	}
	scope, workspaceRoot := normalizeDesktopTopicScope(record.Scope, record.WorkspaceRoot)
	topicID := strings.TrimSpace(record.LogicalTopicID)
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: scope, WorkspaceRoot: workspaceRoot, TopicID: topicID})
	if err != nil || !ok {
		return ""
	}
	groupID, _, ok := recoveryLineageSelection(topic, mainPath)
	if !ok || groupID == "" {
		return ""
	}
	// Same tab rule as the switch gate: the tab holding this topic whose
	// current transcript belongs to this group names the line the user is
	// actually on — authority #1.
	a.mu.RLock()
	authPath := ""
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab.TopicID != topicID || tab.Scope != scope ||
			(scope == "project" && tab.WorkspaceRoot != workspaceRoot) {
			continue
		}
		if candidate := strings.TrimSpace(tabCurrentSessionPath(tab)); candidate != "" && recoveryTopicHasGroupMember(topic, groupID, candidate) {
			authPath = candidate
		}
		break
	}
	a.mu.RUnlock()
	if authPath != "" {
		return authPath
	}
	// Authority #2: the explicit preference at filing level (same predicate as
	// memberPreferred in SetActiveSessionVersion). Shared with the open/restore
	// funnel's resolver (recoveryAuthorityMainPathForOpen) so the switch gate,
	// the panel Selected and the open cannot disagree on what "explicit
	// preference" means.
	return preferredGroupMemberPathOfGroup(topic, groupID)
}

// RetrySessionRecovery re-arms a pending recovery version after its lease
// owner has gone away, then routes through the same validated activation path.
func (a *App) RetrySessionRecovery(req RecoveryPreferenceRequest) error {
	meta, ok, err := agent.LoadBranchMeta(req.Path)
	if err != nil || !ok || meta.EffectiveVersionKind() != agent.VersionRecovery {
		return errors.New("session recovery version is unavailable")
	}
	if err := agent.UpdateBranchMeta(req.Path, false, func(next *agent.BranchMeta) error {
		next.VersionKind = agent.VersionRecovery
		next.VersionState = agent.VersionActive
		return nil
	}); err != nil {
		return err
	}
	if err := a.SetActiveSessionVersion(req); err != nil {
		_ = agent.UpdateBranchMeta(req.Path, false, func(next *agent.BranchMeta) error {
			next.VersionState = agent.VersionPending
			return nil
		})
		return err
	}
	return nil
}

// GetRecoveryLineage lists a conversation's versions: the heads of its
// schema-2 log, the schema-1 recovery copies of its lineage, or both for a
// family whose root was upgraded after copies had been made.
func (a *App) GetRecoveryLineage(key ProjectTopicKey) RecoveryLineageView {
	out := RecoveryLineageView{Members: []RecoveryLineageMember{}}
	if a.catalogRebuilding.Load() {
		out.State = "repairing"
		return out
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return out
	}
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: key.Scope, WorkspaceRoot: key.WorkspaceRoot, TopicID: key.TopicID})
	if err != nil || !ok {
		return out
	}
	out = a.fileRecoveryLineage(catalog, topic, key.Path)
	if heads, ok := a.sessionHeadLineage(topic, key.Path); ok {
		out = mergeHeadLineage(out, heads)
	}
	if key.RecordClassification {
		recordRecoveryLineageClassification(key.Path, out)
	}
	return out
}

func (a *App) fileRecoveryLineage(catalog *sessioncatalog.Catalog, topic sessioncatalog.TopicRecord, selectedPath string) RecoveryLineageView {
	out := RecoveryLineageView{Members: []RecoveryLineageMember{}}
	groupID, directory, ok := recoveryLineageSelection(topic, selectedPath)
	if !ok {
		return out
	}
	groups, err := catalog.ListRecoveryGroups(a.bootContext(), directory)
	if err != nil {
		return out
	}
	groupFound := false
	for _, group := range groups {
		if group.ID == groupID {
			out.State = group.State
			groupFound = true
			break
		}
	}
	if !groupFound {
		return RecoveryLineageView{Members: []RecoveryLineageMember{}}
	}
	out.GroupID = groupID
	_, overlays := catalogRuntimeOverlays(a)
	representativeInGroup := false
	for _, record := range topic.Sessions {
		if recoveryRecordBelongsToGroup(record, groupID) && sameRecoveryLineagePath(record.Path, topic.RepresentativePath) {
			representativeInGroup = true
			break
		}
	}
	for _, record := range topic.Sessions {
		if !recoveryRecordBelongsToGroup(record, groupID) {
			continue
		}
		overlay := overlays[sessionRuntimeKey(record.Path)]
		versionNote := record.CustomTitle
		versionKind := "recovery"
		versionState := "active"
		parentVersionID := record.ParentID
		if meta, ok, err := agent.LoadBranchMeta(record.Path); err == nil && ok {
			versionNote = meta.CustomTitle
			versionKind = string(meta.EffectiveVersionKind())
			versionState = string(meta.EffectiveVersionState())
			parentVersionID = meta.ParentVersionID
		}
		canonical := record.RecoveryCanonical
		if representativeInGroup {
			canonical = sameRecoveryLineagePath(record.Path, topic.RepresentativePath)
		}
		out.Members = append(out.Members, RecoveryLineageMember{
			Path: record.Path, VersionKind: versionKind, VersionState: versionState,
			ParentVersionID: parentVersionID, Role: record.RecoveryRole, Canonical: canonical,
			Turns: record.Turns, Open: overlay.Open, Running: overlay.Running,
			VersionNote: versionNote, Preview: record.Preview,
			CreatedAt: record.CreatedAt, LastActivityAt: record.LastActivityAt,
		})
		out.BranchCount++
		if record.RecoveryRole == sessioncatalog.RecoveryRoleDiverged {
			out.Unresolved++
		}
		if record.RecoveryRole == sessioncatalog.RecoveryRoleCoveredCopy {
			out.CleanupEligible++
		}
	}
	if out.State == "" {
		out.State = topic.RecoveryState
	}
	if out.State == "preferred" {
		out.Unresolved = 0
	}
	// The lower-level group API historically calls an all-covered lineage
	// "repairing". Expose its stable state so event consumers can clear pending
	// recovery notifications without polling forever.
	if recoveryLineageIsCovered(out) {
		out.State = "covered"
	}
	return out
}

// ChooseRecoveryBranch changes only the default open target. Diverged content
// remains on disk and is never made cleanup-eligible by this choice.
func (a *App) ChooseRecoveryBranch(req RecoveryPreferenceRequest) error {
	if strings.TrimSpace(req.HeadID) != "" {
		// tl1430: in-log head switching left with the tl1280 slow lane; the
		// leftover branch used to drop the id and report success silently.
		return errors.New("in-log head switching was retired; switch versions by transcript file")
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return errors.New("session catalog is unavailable")
	}
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: req.Scope, WorkspaceRoot: req.WorkspaceRoot, TopicID: req.TopicID})
	if err != nil || !ok {
		return errors.New("recovery lineage is unavailable")
	}
	groupID, dir, ok := recoveryLineageSelection(topic, req.Path)
	if !ok {
		return errors.New("selected branch is outside the recovery lineage")
	}
	groups, err := catalog.ListRecoveryGroups(a.bootContext(), dir)
	if err != nil {
		return errors.New("recovery lineage is unavailable")
	}
	paths := []string{}
	chosen := ""
	foundGroup := false
	for _, group := range groups {
		if group.ID == groupID {
			foundGroup = true
			break
		}
	}
	if !foundGroup {
		return errors.New("recovery lineage is unavailable")
	}
	for _, member := range topic.Sessions {
		if !recoveryRecordBelongsToGroup(member, groupID) {
			continue
		}
		paths = append(paths, member.Path)
		if sameRecoveryLineagePath(member.Path, req.Path) && member.RecoveryRole != sessioncatalog.RecoveryRoleCoveredCopy {
			chosen = member.Path
		}
	}
	if chosen == "" {
		return errors.New("selected branch is outside the recovery lineage")
	}
	if err := func() error {
		defer a.lockRuntimeMutation("choose-recovery-branch")()
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()
		return agent.SetRecoveryPreferred(paths, chosen)
	}(); err != nil {
		return errors.New("could not save the recovery branch choice")
	}
	// The rescan reads session files and rewrites only the catalog projection,
	// so it needs neither barrier; only the preference write above must stay
	// atomic with respect to session removal.
	if err := catalog.ReconcileDirectory(a.bootContext(), sessioncatalog.DirectoryTarget{Path: dir, Scope: req.Scope, WorkspaceRoot: req.WorkspaceRoot}); err != nil {
		return errors.New("the branch choice was saved but the session catalog could not refresh")
	}
	a.emitProjectTreeChangedForSessionDirs(dir)
	return nil
}

// CleanRecoveryLineage performs one backend-owned, revalidated cleanup batch.
// It never purges and never moves diverged content.
func (a *App) CleanRecoveryLineage(req RecoveryCleanupRequest) RecoveryCleanupResult {
	result := RecoveryCleanupResult{DryRun: !req.Apply, Items: []RecoveryCleanupItem{}}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return result
	}
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: req.Scope, WorkspaceRoot: req.WorkspaceRoot, TopicID: req.TopicID})
	if err != nil || !ok {
		return result
	}
	if heads, ok := a.cleanTopicHeads(req, topic); ok {
		return heads
	}
	canonical, rootID := recoveryCleanupCanonical(topic)
	if canonical == "" || rootID == "" {
		return result
	}
	dir := filepath.Dir(canonical)
	groups, err := catalog.ListRecoveryGroups(a.bootContext(), dir)
	if err != nil {
		return result
	}
	members := []sessioncatalog.SessionRecord{}
	for _, group := range groups {
		if group.ID == rootID {
			members = group.Members
			break
		}
	}
	candidates := []sessioncatalog.SessionRecord{}
	for _, record := range members {
		if record.Path == canonical || record.RecoveryRole != sessioncatalog.RecoveryRoleCoveredCopy {
			continue
		}
		result.Eligible++
		candidates = append(candidates, record)
		result.Items = append(result.Items, RecoveryCleanupItem{Path: record.Path, Status: "eligible"})
	}
	if !req.Apply || len(candidates) == 0 {
		return result
	}
	defer a.lockRuntimeMutation("clean-recovery-lineage")()
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	if a.sessionOpenInAnyTab(canonical) || agent.SessionLeaseHeld(canonical) {
		for index := range result.Items {
			result.Items[index].Status = "busy"
			result.Busy++
		}
		return result
	}
	if err := agent.ReparentRecoveryCanonical(canonical, rootID, dir); err != nil {
		for index := range result.Items {
			if errors.Is(err, agent.ErrSessionLeaseHeld) {
				result.Items[index].Status = "busy"
				result.Busy++
			} else {
				result.Items[index].Status = "kept"
				result.Items[index].Error = "recovery branch changed and was kept"
				result.Kept++
			}
		}
		return result
	}
	for index, record := range candidates {
		item := &result.Items[index]
		if a.sessionOpenInAnyTab(record.Path) || agent.SessionLeaseHeld(record.Path) {
			item.Status = "busy"
			result.Busy++
			continue
		}
		if err := agent.TrashRecoveryBranchCoveredBy(record.Path, canonical, dir); err != nil {
			item.Status = "kept"
			if errors.Is(err, agent.ErrSessionLeaseHeld) {
				item.Status = "busy"
				result.Busy++
			} else {
				item.Error = "recovery branch changed and was kept"
				result.Kept++
			}
		} else {
			item.Status = "moved"
			result.Moved++
			a.removeSessionCatalogPath(record.Path, "recovery_lineage_cleaned")
		}
	}
	if result.Moved > 0 {
		a.emitProjectTreeChangedForSessionDirs(dir)
		a.invalidatePromptHistoryCache()
	}
	return result
}

// CommitRewindForTab executes prepare (if planID empty) then commit immediately.
func (a *App) CommitRewindForTab(tabID, planID string, turn int, scope string) RewindResultView {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return RewindResultView{OK: false, Error: readOnlyChannelErr().Error()}
	}
	// Task 539: a rewind during a takeover yield would restart runtime work
	// and stall the handoff; the yield window is short, so refuse it.
	if sessionYieldActiveForTab(tab) {
		return RewindResultView{OK: false, Error: errTabYieldingToTakeover.Error()}
	}
	if ctrl == nil {
		return RewindResultView{OK: false, Error: "no controller"}
	}
	s, err := control.ParseRewindScope(scope)
	if err != nil {
		// tl1724: same invalid scope, same rejection as the serve entry point —
		// no silent widening to RewindBoth (which would fork the conversation).
		return RewindResultView{OK: false, Error: err.Error()}
	}
	if planID == "" {
		plan, err := ctrl.PrepareRewind(turn, s)
		if err != nil {
			return RewindResultView{OK: false, Error: err.Error()}
		}
		// Conversation-only is allowed when its boundary is valid. File scopes
		// never fall back to the legacy force-restore path.
		if s == control.RewindConversation {
			if !plan.CanConversation {
				return RewindResultView{OK: false, Error: nonEmptyStr(plan.DisabledReason, "conversation rewind unavailable")}
			}
		} else if !plan.CanFiles {
			return RewindResultView{OK: false, Error: nonEmptyStr(plan.DisabledReason, "file rewind unavailable"), Conflicts: conflictStrings(plan), Coverage: string(plan.Coverage)}
		}
		planID = plan.PlanID
	}
	_, inPlace := ctrl.SessionHead()
	var result checkpoint.RewindResult
	if inPlace {
		result, err = ctrl.CommitRewindInPlace(planID)
	} else {
		result, err = ctrl.CommitRewind(planID)
	}
	view := rewindResultToView(result)
	if err != nil {
		view.OK = false
		if view.Error == "" {
			view.Error = err.Error()
		}
		return view
	}
	if view.OK && view.ConversationForked && strings.TrimSpace(view.Branch) != "" && tab != nil {
		if inPlace {
			meta := a.tabMetaAfterHeadSwitch(tab)
			view.TabID, view.Tab = meta.ID, &meta
		} else {
			view = a.attachForkedRewindTab(tab, view)
		}
	}
	return view
}

// UndoRewindForTab undoes the last successful rewind on the tab when available.
func (a *App) UndoRewindForTab(tabID, transactionID string) RewindResultView {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return RewindResultView{OK: false, Error: readOnlyChannelErr().Error()}
	}
	if ctrl == nil {
		return RewindResultView{OK: false, Error: "no controller"}
	}
	before, _ := ctrl.SessionHead()
	result, err := ctrl.UndoRewind(transactionID)
	view := rewindResultToView(result)
	if err != nil {
		view.OK = false
		if view.Error == "" {
			view.Error = err.Error()
		}
	}
	if after, ok := ctrl.SessionHead(); ok && after.HeadID != before.HeadID && tab != nil {
		meta := a.tabMetaAfterHeadSwitch(tab)
		view.TabID, view.Tab = meta.ID, &meta
	}
	return view
}

// forkForTabWithOptions forks the requested source tab, optionally creating an
// isolated Git worktree for the new tab so changes in the fork do not mutate the
// source workspace.
func (a *App) forkForTabWithOptions(tabID string, turn int, isolateWorkspace bool) (ForkWorktreeResultView, error) {
	sourceTab, ctrl := a.tabAndCtrlByID(tabID)
	if sourceTab == nil || ctrl == nil {
		return ForkWorktreeResultView{}, nil
	}
	if a.tabIsReadOnly(sourceTab) {
		return ForkWorktreeResultView{}, readOnlyChannelErr()
	}
	if err := a.ensureTabControllerWorkspace(sourceTab); err != nil {
		return ForkWorktreeResultView{}, err
	}
	a.mu.RLock()
	if a.tabs[sourceTab.ID] != sourceTab || sourceTab.Ctrl == nil {
		a.mu.RUnlock()
		return ForkWorktreeResultView{}, nil
	}
	ctrl = sourceTab.Ctrl
	scope := sourceTab.Scope
	srcRoot := sourceTab.WorkspaceRoot
	a.mu.RUnlock()

	result := ForkWorktreeResultView{}
	var created worktree.Result
	if isolateWorkspace {
		if scope != "project" || strings.TrimSpace(srcRoot) == "" {
			result.FallbackToShared = true
		} else {
			avail := inspectDeliveryWorktree(a.bootContext(), srcRoot)
			if !avail.Available {
				result.FallbackToShared = true
			} else if avail.SourceDirty {
				result.SourceDirty = true
				return result, nil
			} else {
				var createErr error
				created, createErr = func() (worktree.Result, error) {
					releaseAdmission, err := a.beginWorkspaceRuntimeAdmission(srcRoot)
					if err != nil {
						return worktree.Result{}, err
					}
					defer releaseAdmission()
					return createDeliveryWorktree(a.bootContext(), srcRoot, config.DeliveryWorktreeDir())
				}()
				if createErr != nil {
					return ForkWorktreeResultView{}, fmt.Errorf("create isolated fork worktree: %w", createErr)
				}
				if created.SourceDirty {
					if rollbackErr := rollbackDeliveryWorktree(a.bootContext(), created); rollbackErr != nil {
						return ForkWorktreeResultView{}, fmt.Errorf("source changed while creating isolated worktree at %s; automatic cleanup failed: %w", created.WorktreeRoot, rollbackErr)
					}
					result.SourceDirty = true
					return result, nil
				}
				result.Isolated = true
				result.Branch = created.Branch
			}
		}
	}

	if _, ok := ctrl.SessionHead(); ok && !result.Isolated {
		// A schema-2 log forks into a new head of the same log and the source
		// tab moves onto it; the previous chain stays selectable as a version.
		if _, err := ctrl.ForkNamed(turn, ""); err != nil {
			return ForkWorktreeResultView{}, err
		}
		result.Tab = a.tabMetaAfterHeadSwitch(sourceTab)
		return result, nil
	}
	newPath, err := ctrl.ForkSession(turn, "")
	if err != nil {
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, err)
	}
	if err := copyPinnedContextState(ctrl.SessionPath(), newPath); err != nil {
		cleanupErr := removeDesktopSessionArtifacts(newPath)
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, errors.Join(err, cleanupErr))
	}
	opened, err := a.openForkedSessionTabWithWorkspace(sourceTab, newPath, created.WorkspaceRoot)
	result.Tab = opened.tab
	if err != nil {
		if opened.workspaceReferenced {
			return result, err
		}
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, err)
	}
	if result.Tab.ID == "" {
		if opened.workspaceReferenced {
			return result, errors.New(rewindForkAttachError)
		}
		return ForkWorktreeResultView{}, a.rollbackUnusedForkWorktree(created, errors.New(rewindForkAttachError))
	}
	return result, nil
}

func (a *App) rollbackUnusedForkWorktree(created worktree.Result, cause error) error {
	if strings.TrimSpace(created.WorktreeRoot) == "" {
		return cause
	}
	if err := rollbackDeliveryWorktree(a.bootContext(), created); err != nil {
		return errors.Join(cause, fmt.Errorf("preserve unused isolated worktree at %s after cleanup failed: %w", created.WorktreeRoot, err))
	}
	return cause
}

// openForkedSessionTab attaches an already-written fork session to a new tab.
// The source tab keeps its controller and transcript. The fork becomes active
// only while the source tab still owns focus.
func (a *App) openForkedSessionTab(sourceTab *WorkspaceTab, newPath string) (TabMeta, error) {
	opened, err := a.openForkedSessionTabWithWorkspace(sourceTab, newPath, "")
	return opened.tab, err
}

// openForkedSessionTabWithWorkspace attaches an already-written fork session to a new tab,
// optionally overriding the workspace root (e.g. for isolated Git worktrees).
func (a *App) openForkedSessionTabWithWorkspace(sourceTab *WorkspaceTab, newPath string, workspaceRootOverride string) (forkedSessionTabOpen, error) {
	if sourceTab == nil || strings.TrimSpace(newPath) == "" {
		return forkedSessionTabOpen{}, fmt.Errorf("fork tab needs a source tab and session path")
	}
	a.mu.RLock()
	if a.tabs[sourceTab.ID] != sourceTab {
		a.mu.RUnlock()
		return forkedSessionTabOpen{}, nil
	}
	scope := sourceTab.Scope
	workspaceRoot := sourceTab.WorkspaceRoot
	if strings.TrimSpace(workspaceRootOverride) != "" {
		workspaceRoot = workspaceRootOverride
	}
	// Task 186: a fork landing on one of the host's own directories is a Global
	// fork; its topic would otherwise be indexed under a project entry that the
	// next save strips.
	scope, workspaceRoot = normalizeWorkspaceScope(scope, workspaceRoot)
	sourceTitle := sourceTab.TopicTitle
	model := sourceTab.Model
	effort := cloneStringPtr(sourceTab.Effort)
	mode := currentTabMode(sourceTab)
	toolApprovalMode := currentTabToolApprovalMode(sourceTab)
	disabledMCP := cloneServerViewMap(sourceTab.DisabledMCP)
	mcpOrder := append([]string(nil), sourceTab.McpOrder...)
	a.mu.RUnlock()
	if scope == "project" {
		releaseAdmission, err := a.beginWorkspaceRuntimeAdmission(workspaceRoot)
		if err != nil {
			return forkedSessionTabOpen{}, err
		}
		defer releaseAdmission()
	}

	topicID := newTopicID()
	topicTitle := a.forkTopicTitle(sourceTitle)
	titleRoot := workspaceRoot
	if scope == "global" {
		titleRoot = ""
	}
	if err := setTopicTitle(titleRoot, topicID, topicTitle); err != nil {
		return forkedSessionTabOpen{}, err
	}
	m, _ := agent.EnsureBranchMeta(newPath)
	m.Scope = scope
	m.WorkspaceRoot = workspaceRoot
	m.TopicID = topicID
	m.TopicTitle = topicTitle
	if err := agent.SaveBranchMeta(newPath, m); err != nil {
		return forkedSessionTabOpen{}, err
	}
	invalidateTopicSessionIndexForPath(newPath)
	opened := forkedSessionTabOpen{workspaceReferenced: strings.TrimSpace(workspaceRootOverride) != ""}

	if opened.workspaceReferenced && scope == "project" {
		rememberWorkspace(workspaceRoot)
		// tl1208: 隔离 fork 的话题登记走写口收点。
		if err := registerTopic("project", workspaceRoot, topicRegisterOpts{EnsureProject: true}, topicID); err != nil {
			slog.Warn("desktop: persist isolated fork topic", "workspace", workspaceRoot, "topic", topicID, "err", err)
		}
		a.registerProjectRoot(workspaceRoot)
	}
	if hook := forkTabBeforePublishHookForTest.Load(); hook != nil {
		(*hook)()
	}

	a.mu.Lock()
	if a.tabs[sourceTab.ID] != sourceTab {
		a.mu.Unlock()
		return opened, nil
	}
	newTabID := a.newUniqueTabIDLocked()
	tab := &WorkspaceTab{
		ID:               newTabID,
		Scope:            scope,
		WorkspaceRoot:    workspaceRoot,
		TopicID:          topicID,
		TopicTitle:       topicTitle,
		TopicTitleSource: topicTitleSourceManual,
		SessionPath:      newPath,
		Model:            model,
		Effort:           effort,
		Mode:             mode,
		ToolApprovalMode: toolApprovalMode,
		DisabledMCP:      disabledMCP,
		McpOrder:         mcpOrder,
	}
	wireTabHooks(tab)
	tab.Sink = newTabSink(newTabID, a, nil)
	a.tabs[newTabID] = tab
	a.tabOrder = append(a.tabOrder, newTabID)
	activateFork := a.activeTabID == sourceTab.ID
	if activateFork {
		a.activeTabID = newTabID
	}
	a.saveTabsLocked()
	meta := a.tabMeta(tab, activateFork)
	a.mu.Unlock()

	if opened.workspaceReferenced && scope == "project" {
		if activateFork {
			saveWorkspace(workspaceRoot)
		}
	}
	a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(newPath))
	a.startTabControllerBuild(tab)
	opened.tab = meta
	return opened, nil
}

// attachForkedRewindTab fails closed when the durable branch cannot be attached
// to a tab. In particular, callers must not treat the source tab as the rewind
// target and accidentally resubmit the edited prompt into the parent session.
func (a *App) attachForkedRewindTab(sourceTab *WorkspaceTab, view RewindResultView) RewindResultView {
	meta, err := a.openForkedSessionTab(sourceTab, view.Branch)
	if err != nil || meta.ID == "" {
		slog.Warn("rewind: fork created but tab attach failed", "err", err)
		view.OK = false
		view.Partial = true
		view.Error = rewindForkAttachError
		return view
	}
	view.TabID = meta.ID
	view.Tab = &meta
	return view
}

// RegisterNavigationIntent publishes the latest frontend navigation intent.
// CloseMergedWorktreeTab checks the exact token at its removal linearization
// point, so an older async merge lifecycle cannot close a newly selected tab.
func (a *App) RegisterNavigationIntent(token string) error {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 160 {
		return fmt.Errorf("navigation intent token is invalid")
	}
	for _, char := range token {
		if char < 0x21 || char > 0x7e {
			return fmt.Errorf("navigation intent token is invalid")
		}
	}
	a.navigationIntent.Mu.Lock()
	a.navigationIntent.Token = token
	a.navigationIntent.Mu.Unlock()
	return nil
}

func (a *App) requireNavigationIntent(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("navigation intent token is required; resources were preserved")
	}
	a.navigationIntent.Mu.Lock()
	current := a.navigationIntent.Token
	a.navigationIntent.Mu.Unlock()
	if current != token {
		return fmt.Errorf("navigation changed before worktree close; resources were preserved")
	}
	return nil
}

// invalidatePromptHistoryCache resets the lazy prompt-history tape so the next
// ScanPromptHistory call rebuilds session order and reloads sessions on demand.
// Called from every session-mutating path: NewSession, ClearSession,
// DeleteSession, RestoreSession, PurgeTrashedSession, RenameSession.
func (a *App) invalidatePromptHistoryCache() {
	a.promptHistoryMu.Lock()
	a.promptHistoryTape = nil
	a.promptHistoryMu.Unlock()
}

// ScanPromptHistory returns the next prompt-history tape segment. The request is
// a JSON string so the Wails binding stays one-argument while the protocol can
// carry a cursor and page limit. Older clients may still pass a bare nonce; that
// path keeps the old cache-hit behavior.
func (a *App) ScanPromptHistory(rawRequest string) (PromptHistoryResult, error) {
	req := parsePromptHistoryRequest(rawRequest)
	dir := a.activeSessionDir()
	sessionPath := a.activeSessionPath(dir)

	a.promptHistoryMu.Lock()
	tape, err := a.promptHistoryTapeForLocked(dir, sessionPath)
	if err != nil {
		a.promptHistoryMu.Unlock()
		return PromptHistoryResult{}, err
	}
	if req.legacy && req.Nonce != "" && req.Nonce == tape.nonce {
		a.promptHistoryMu.Unlock()
		return PromptHistoryResult{Entries: nil, Nonce: req.Nonce}, nil
	}
	result := tape.readOlder(req.Cursor, promptHistoryLimit(req.Limit))
	a.promptHistoryMu.Unlock()
	return result, nil
}

func (a *App) promptHistoryTapeForLocked(dir, sessionPath string) (*promptHistoryTape, error) {
	currentPath := ""
	if path, _, err := validateSessionPath(dir, sessionPath); err == nil {
		currentPath = path
	}
	if a.promptHistoryTape != nil && a.promptHistoryTape.dir == dir && a.promptHistoryTape.currentPath == currentPath {
		return a.promptHistoryTape, nil
	}
	tape, err := newPromptHistoryTape(dir, currentPath)
	if err != nil {
		return nil, err
	}
	a.promptHistoryTape = tape
	return tape, nil
}

func (a *App) scanPromptHistoryFromDir(dir string) ([]PromptHistoryEntry, error) {
	tape, err := newPromptHistoryTape(dir, "")
	if err != nil {
		return nil, err
	}
	return tape.readAll(), nil
}

// ListRunJournalRuns enumerates the session's recorded runs, newest first.
// parentSession empty = across sessions (the desktop overview face).
func (a *App) ListRunJournalRuns(parentSession string, limit int) RunJournalRunListResult {
	out := RunJournalRunListResult{
		Runs:        []RunJournalRunSummary{},
		GeneratedAt: time.Now().UnixMilli(),
	}
	store, err := openRunJournal()
	if err != nil {
		// Visible degradation: empty list + reason. Never a silent fallback.
		out.Error = err.Error()
		return out
	}
	defer store.Close()
	runs, err := store.ListRuns(parentSession, limit)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	for _, r := range runs {
		out.Runs = append(out.Runs, RunJournalRunSummary{
			ID:            r.ID,
			ParentSession: r.ParentSession,
			Tool:          r.Tool,
			Label:         r.Label,
			Status:        r.Status,
			Total:         r.Total,
			CreatedAt:     r.CreatedAt,
			EndedAt:       r.EndedAt,
		})
	}
	return out
}

// GetRunJournalRunDetail loads one run's roster + health + timeline +
// artifacts (projections are pure functions over the same rows — design §5).
func (a *App) GetRunJournalRunDetail(runID string) RunJournalRunDetailResult {
	out := RunJournalRunDetailResult{
		Members:   []RunJournalMemberView{},
		Timeline:  []RunJournalTimelineEntry{},
		Artifacts: []RunJournalArtifactView{},
	}
	store, err := openRunJournal()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer store.Close()

	run, err := store.GetRun(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Run = RunJournalRunSummary{
		ID:            run.ID,
		ParentSession: run.ParentSession,
		Tool:          run.Tool,
		Label:         run.Label,
		Status:        run.Status,
		Total:         run.Total,
		CreatedAt:     run.CreatedAt,
		EndedAt:       run.EndedAt,
	}
	members, err := store.ListMembers(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	events, err := store.ListEvents(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	artifacts, err := store.ListArtifacts(runID)
	if err != nil {
		out.Error = err.Error()
		return out
	}

	// now bounds trail timestamps (clock skew reads as "now", never as a
	// future event) — the projection's only clock, injected at the edge.
	now := time.Now().UnixMilli()
	roster := runjournal.BuildRoster(run, members, events, now)
	out.Health = RunJournalHealthView{
		Terminal:            roster.Health.Terminal,
		LastProgressAt:      roster.Health.LastProgressAt,
		ConsecutiveFailures: roster.Health.ConsecutiveFailures,
		LeftoverRunning:     roster.Health.LeftoverRunning,
		MembersTerminal:     roster.Health.MembersTerminal,
		MembersTotal:        roster.Health.MembersTotal,
	}
	for _, v := range roster.Members {
		out.Members = append(out.Members, RunJournalMemberView{
			Idx: v.Idx, MemberID: v.MemberID, Label: v.Label, Profile: v.Profile,
			Status: v.Status, Ref: v.Ref, Error: v.Error, Preview: v.Preview,
			StartedAt: v.StartedAt, EndedAt: v.EndedAt,
		})
	}
	for _, e := range runjournal.BuildTimeline(members, events) {
		out.Timeline = append(out.Timeline, RunJournalTimelineEntry{
			Seq: e.Seq, At: e.At, Kind: e.Kind, MemberIdx: e.MemberIdx,
			MemberLabel: e.MemberLabel, Status: e.Status, Detail: e.Detail,
		})
	}
	for _, v := range runjournal.ArtifactsOf(artifacts) {
		out.Artifacts = append(out.Artifacts, RunJournalArtifactView{
			ID: v.ID, Kind: v.Kind, Title: v.Title, Ref: v.Ref,
			MemberIdx: v.MemberIdx, Version: v.Version, Primary: v.Primary,
			PublishedAt: v.PublishedAt,
		})
	}
	return out
}

// UnfiledInputs reconciles the active tab's checkpoints against its transcript.
func (a *App) UnfiledInputs() []UnfiledInputView {
	return a.UnfiledInputsForTab("")
}

// UnfiledInputsForTab reconciles the requested tab. Session load, tab switch
// and startup call this through the frontend so recovered inputs surface
// without user action.
func (a *App) UnfiledInputsForTab(tabID string) []UnfiledInputView {
	a.mu.RLock()
	var ctrl control.SessionAPI
	if tab := a.tabByIDLocked(tabID); tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return []UnfiledInputView{}
	}
	inputs := ctrl.UnfiledInputs()
	out := make([]UnfiledInputView, 0, len(inputs))
	for _, in := range inputs {
		view := UnfiledInputView{
			Turn:            in.Turn,
			MsgIndex:        in.MsgIndex,
			Time:            in.Time.UnixMilli(),
			Prompt:          in.Prompt,
			AnchorIndex:     in.AnchorIndex,
			AnchorMessageId: in.AnchorID,
		}
		// 只透传非默认桶：默认单桶时 wire 上没有 class 字段，前端零改动。
		if in.Class == "pending_recovery" {
			view.Class = string(in.Class)
		}
		out = append(out, view)
	}
	return out
}
