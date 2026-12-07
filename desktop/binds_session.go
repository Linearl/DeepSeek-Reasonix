package main

// binds_session.go — tl2065 binds 收拢卷2（session 域）。
// 28 根文件 153 方法物理收拢：字节级 cut&paste，零行为变更（session_shims.go 垫片件随件跳过）。
// 守卫核对：tl1208 豁免表 (文件,函数) 双键与本卷零交集；根 *.go glob 扫描面自动含新卷文件。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 153 方法，字节级搬运（cut&paste）。

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/collab"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/serve"
	"reasonix/internal/sessioncatalog"
	"reasonix/internal/store"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Fork forks the requested source tab into a new tab, keeping code intact,
// preserving the current tab, and switching to the new tab.
func (a *App) Fork(turn int) (TabMeta, error) {
	return a.ForkForTab("", turn)
}

// ForkForTab forks the requested source tab even if focus changes before the
// backend begins processing the request. The fork becomes active only while the
// source tab still owns focus, so a later tab selection remains authoritative.
func (a *App) ForkForTab(tabID string, turn int) (TabMeta, error) {
	result, err := a.forkForTabWithOptions(tabID, turn, false)
	return result.Tab, err
}

// ForkWorktreeForTab forks the requested source tab into an isolated Git worktree.
func (a *App) ForkWorktreeForTab(tabID string, turn int) (ForkWorktreeResultView, error) {
	return a.forkForTabWithOptions(tabID, turn, true)
}

// SummarizeFrom / SummarizeUpTo compress model context after / before the start
// of a selected turn. Visible history and checkpoints remain unchanged.
func (a *App) SummarizeFrom(turn int) error {
	return a.SummarizeFromForTab("", turn)
}

func (a *App) SummarizeFromForTab(tabID string, turn int) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	if ctrl == nil {
		return nil
	}
	return ctrl.SummarizeFrom(a.ctx, turn)
}

func (a *App) SummarizeUpTo(turn int) error {
	return a.SummarizeUpToForTab("", turn)
}

func (a *App) SummarizeUpToForTab(tabID string, turn int) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	if ctrl == nil {
		return nil
	}
	return ctrl.SummarizeUpTo(a.ctx, turn)
}

func (a *App) activeSessionDir() string {
	tab := a.activeTab()
	if path, ok := a.reconcileTabWithPinnedSessionMeta(tab); ok && strings.TrimSpace(path) != "" {
		return filepath.Dir(path)
	}
	if tab != nil && tab.Ctrl != nil {
		return tabRuntimeSessionDir(tab)
	}
	return tabSessionDir(tab)
}

// ListSessions returns the saved sessions newest-first for the history panel,
// marking the one the current conversation is writing to and attaching any
// user-chosen titles.
func (a *App) ListSessions() []SessionMeta {
	dir := a.activeSessionDir()
	return a.listSessionsFromDir(dir, a.activeSessionPath(dir))
}

// SessionTailExcerpts returns the newest noise-filtered user messages of one
// session, computed on demand from the tail of its transcript (tl-1177b 方案
// B). The session wall's hover overlay calls this per card, so sessions saved
// before any excerpts sidecar existed still answer on the first hover instead
// of falling back to the conversation name. Read-only: an unreadable or
// non-transcript path just yields no excerpts.
func (a *App) SessionTailExcerpts(sessionPath string) []string {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" || !store.IsSessionTranscriptName(filepath.Base(sessionPath)) {
		return nil
	}
	return agent.SessionTailUserExcerpts(sessionPath, agent.RecentExcerptCount)
}

// SessionTailAgentReply returns the closing assistant reply of one session for
// the wall card's hover overlay (tl-1188 返修: excerpts alone showed only the
// user's questions). Same read-only tail scan contract as SessionTailExcerpts;
// "" means no displayable reply in the tail.
func (a *App) SessionTailAgentReply(sessionPath string) string {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" || !store.IsSessionTranscriptName(filepath.Base(sessionPath)) {
		return ""
	}
	return agent.SessionTailAgentReply(sessionPath)
}

// ListSessionsForTab returns sessions from the directory owned by tabID. Task
// Monitor uses this stable target after asynchronous control lookups so a tab
// switch cannot redirect the eventual session lookup to another workspace.
func (a *App) ListSessionsForTab(tabID string) []SessionMeta {
	target, err := a.taskMonitorTargetForTab(tabID)
	if err != nil {
		return []SessionMeta{}
	}
	return a.listSessionsFromDir(target.sessionDir, target.sessionPath)
}

func (a *App) listSessionsFromDir(dir, active string) []SessionMeta {
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return []SessionMeta{}
	}
	target := sessioncatalog.DirectoryTarget{Path: dir, Scope: "global"}
	for _, candidate := range a.sessionCatalogTargets() {
		if sameProjectRoot(candidate.Path, dir) {
			target = candidate
			break
		}
	}
	records, err := listCatalogSessionsForDirectory(a.bootContext(), catalog, target, dir)
	if err != nil {
		return []SessionMeta{}
	}
	open := a.openSessionPaths(dir)
	channelRoutes := channelSessionRoutesForDir(dir)
	out := make([]SessionMeta, 0, len(records))
	for _, record := range records {
		_, isOpen := open[record.Path]
		// tl1352 D：侧栏过滤 recovery 副本条目。副本以主会话的文件名前缀+继承
		// title 出现在侧栏，与 tab 标题错位（现场被用户判为对话泄露）。排除
		// 非 open 的副本条目——已打开的 tab（正写在副本上）必须保留自己的条目；
		// 副本管理走既有的 recovery-copy groups 面板。fork 副本转正（tl1352 A）
		// 落地后副本通常很快消失，这里的过滤只是侧栏的兜底净化。
		if !isOpen && record.Path != active && agent.LooksLikeRecoveryFilename(record.Path) {
			continue
		}
		meta := sessionMetaFromCatalog(record, record.Path == active, isOpen)
		if route, ok := channelRoutes[sessionRuntimeKey(record.Path)]; ok {
			applyChannelSessionRoute(&meta, route)
		}
		out = append(out, meta)
	}
	return out
}

// ListTrashedSessions returns sessions that were moved to the local trash,
// newest-deleted first. These can be previewed, restored, or permanently purged.
//
// tl1474 load chain: the old shape walked the listing sequentially and paid
// per bucket a full agent.ListSessions (whose recovery-preference proof can
// replay a transcript) plus a duplicate trash-meta read, and the
// RecoveryCopy classification re-proved coverage per record with zero caching
// — measured 14.0s of coverage proofs alone across 25 recovery buckets on the
// 2026-11-07 reporting machine. The observable semantics (record per bucket,
// empty-shell synthesis, family grouping fields, RecoveryCopy contract) are
// pinned by the tl1429b/1429d2/1449 suites and the tl1474 equivalence pin;
// what changed is how each bucket is read: metadata-only listing reads, one
// trash-meta read per bucket, coverage proofs memoized per content identity
// (internal/agent), and the per-bucket assembly running on a bounded worker
// pool.
func (a *App) ListTrashedSessions() []SessionMeta {
	type trashBucketWork struct {
		dir    string
		titles map[string]string
		bucket trashedBucketRecord
	}
	var work []trashBucketWork
	// tl1710r2: 同一物理桶可能以两个仅大小写不同的目录拼写到达这里——磁盘上
	// 遗留旧版本创建的大写 slug 目录（allProjectsSessionDirs 读磁盘真实大小写），
	// 当前二进制又经 WorkspaceSlug 折叠派生小写拼写（projects 文件链），NTFS
	// 视两者为同一目录。knownSessionDirs 的 seen 表按字节比较挡不住这种形态，
	// 两个拼写各扫一遍 .trash，同一会话就被装配两条记录（包104 装机实测：
	// trash_list 列出 `d--…` 与 `D--…` 双条目）。这里按桶转录路径 ToLower 归一
	// 去重，首个拼写胜出——两条候选记录的标题/时间戳都读自同一物理文件，先到
	// 先得无损。归一仅 Windows 生效：大小写敏感文件系统上路径不同字母即不同
	// 文件，ToLower 会错并真会话（与 WorkspaceSlug 的折叠口径一致）。
	seenBucketPaths := map[string]bool{}
	foldBucketPath := func(p string) string {
		if runtime.GOOS == "windows" {
			return strings.ToLower(p)
		}
		return p
	}
	for _, dir := range a.knownSessionDirs() {
		buckets, err := listTrashedSessionBuckets(dir)
		if err != nil {
			continue
		}
		titles := loadSessionTitles(dir)
		for _, bucket := range buckets {
			key := foldBucketPath(bucket.Path)
			if seenBucketPaths[key] {
				continue
			}
			seenBucketPaths[key] = true
			work = append(work, trashBucketWork{dir: dir, titles: titles, bucket: bucket})
		}
	}

	out := make([]SessionMeta, len(work))
	ok := make([]bool, len(work))
	var wg sync.WaitGroup
	sem := make(chan struct{}, tl1474TrashListWorkers)
	for i, item := range work {
		wg.Add(1)
		go func(i int, item trashBucketWork) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			meta, assembled := a.assembleTrashedSessionMeta(item.dir, item.titles, item.bucket)
			out[i] = meta
			ok[i] = assembled
		}(i, item)
	}
	wg.Wait()

	assembled := make([]SessionMeta, 0, len(work))
	for i := range work {
		if ok[i] {
			assembled = append(assembled, out[i])
		}
	}
	sort.Slice(assembled, func(i, j int) bool {
		if assembled[i].DeletedAt == assembled[j].DeletedAt {
			return assembled[i].LastActivityAt > assembled[j].LastActivityAt
		}
		return assembled[i].DeletedAt > assembled[j].DeletedAt
	})
	return assembled
}

// assembleTrashedSessionMeta builds one trash record from one bucket. This is
// the per-bucket logic from the pre-tl1474 sequential loop, kept verbatim —
// including the tl1449 empty-shell synthesis and the tl1429d2 family grouping
// fields — with two read-mode swaps: agent.ListSessionsMetadataOnly instead of
// agent.ListSessions (display fields identical, no transcript replay), and
// deletedAt folded into the bucket record (no second trash-meta read).
func (a *App) assembleTrashedSessionMeta(dir string, titles map[string]string, bucket trashedBucketRecord) (SessionMeta, bool) {
	path := bucket.Path
	infos, err := agent.ListSessionsMetadataOnly(filepath.Dir(path))
	if err != nil {
		return SessionMeta{}, false
	}
	deletedAt := bucket.DeletedAt
	if len(infos) == 0 {
		// tl1449: 空壳桶(结构性记录在、transcript 已消失)不再静默漏——
		// 漏掉的桶不可见也不可清,清空后永远躺在磁盘上(症状②③)。合成
		// 一条最小记录让清空够得到它;标题留空,前端 emptySession 兜底。
		// tl1429d2: 空壳同样带同族归组字段——副本桶的空壳仍归到主线的
		// 族里,不因合成路径漏掉归组线索。
		key, isCopy := trashedFamilyKey(filepath.Base(path))
		return SessionMeta{
			Path:            path,
			TurnsState:      "unknown",
			DeletedAt:       deletedAt,
			LastActivityAt:  deletedAt,
			ModTime:         deletedAt,
			TrashFamilyKey:  key,
			TrashFamilyCopy: isCopy,
		}, true
	}
	title := strings.TrimSpace(infos[0].CustomTitle)
	if title == "" {
		title = titles[filepath.Base(path)]
	}
	meta := sessionMetaFromInfo(infos[0], title, false, false, deletedAt, dir)
	// tl1429d2: 同族归组改走只读字段(tl1429d 的标题后缀标识被用户打回——
	// 打错靶:同族副本桶不该在列表占独立多行,渲染层合并才是修法,标题
	// 污染不是)。桶仍逐条出记录(桶=还原/清除的单桶语义),归组键/副本
	// 形状落在 TrashFamilyKey/TrashFamilyCopy,由前端合并渲染。刻意不动
	// RecoveryCopy——契约是「已证明未被续写且被母本覆盖,可安全清理」
	// (22b334f22,TestTrashMarksLegacyRecoverySessionsAsRecovered 钉死);
	// 副本桶内没有母本,coverage 证明必败,形状推断不够格。
	meta.TrashFamilyKey, meta.TrashFamilyCopy = trashedFamilyKey(filepath.Base(path))
	return meta, true
}

func (a *App) trashedSessionDir(path string) (string, error) {
	var lastErr error
	for _, dir := range a.knownSessionDirs() {
		if _, _, _, err := validateTrashedSessionPath(dir, path); err == nil {
			return dir, nil
		} else {
			lastErr = err
		}
	}
	if lastErr != nil {
		// tl1429b-2: carry the strict-validation reason so a stuck record is
		// attributable from desktop.log alone (the package-79 "outside known
		// session dirs" toast carried no WHY).
		slog.Warn("desktop: trashed session path rejected by every known session dir",
			"reason", lastErr.Error())
	}
	return "", fmt.Errorf("trashed session path outside known session dirs: %s", path)
}

func (a *App) sessionDirForPath(path string) (string, string, error) {
	for _, dir := range a.knownSessionDirs() {
		sessionPath, _, err := validateSessionPath(dir, path)
		if err == nil {
			return dir, sessionPath, nil
		}
	}
	return "", "", fmt.Errorf("session path outside known session dirs: %s", path)
}

// RestoreSession moves a trashed session back into the saved-session list.
func (a *App) RestoreSession(path string) error {
	return friendlySessionFileError(a.restoreSession(path))
}

func (a *App) restoreSession(path string) error {
	dir, err := a.trashedSessionDir(path)
	if err != nil {
		return err
	}
	_, key, _, err := validateTrashedSessionPath(dir, path)
	if err != nil {
		return err
	}
	// The destroying/open checks and the trash-entry move must not interleave
	// with DeleteSession/TrashTopic trashing the same entry.
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	target := filepath.Join(dir, key)
	if a.sessionDestroying(dir, target) {
		return fmt.Errorf("session cleanup is still in progress: %s", key)
	}
	// A committed archive may have moved the transcript into trash while a
	// Windows handle kept a sidecar at the live path; the durable cleanup
	// marker makes that recoverable — finish it before restore preflights.
	if agent.IsCleanupPending(target) {
		_ = session.ReconcileDesktopCleanupPendingLocked(dir)
		if agent.IsCleanupPending(target) {
			return fmt.Errorf("session cleanup is still in progress: %s", key)
		}
	}
	if a.sessionOpen(dir, target) {
		return fmt.Errorf("session is open: %s", key)
	}
	if err := restoreTrashedSessionFile(dir, path); err != nil {
		return err
	}
	healed, err := restoreSessionTopicIndex(dir, target)
	if err != nil {
		return err
	}
	if healed != target {
		// tl1331 (G11): the empty shell now lives in its owning scope's
		// session dir — retire the global-side catalog rows immediately
		// (RemoveSession deletes the session row; recomputeTopic then drops
		// the shielded topic row) instead of waiting for a missing-grace
		// reconcile of the global directory.
		a.removeSessionCatalogPath(target, "tl1331: empty shell moved to owning scope")
	}
	a.requestSessionCatalogPath("", "", healed)
	a.emitProjectTreeChangedForSessionDirs(dir)
	a.invalidatePromptHistoryCache()
	return nil
}

func (a *App) sessionDestroying(dir, sessionPath string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab.Ctrl == nil || tabRuntimeSessionDir(tab) != dir {
			continue
		}
		if tab.Ctrl.IsDestroyingSession(sessionPath) {
			return true
		}
	}
	return false
}

func (a *App) sessionOpen(dir, sessionPath string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.runtimeTabsLocked() {
		if tabMatchesSession(tab, dir, sessionPath) {
			return true
		}
	}
	return false
}

// PurgeTrashedSession permanently removes a trashed session and its title/display
// sidecars.
func (a *App) PurgeTrashedSession(path string) error {
	return friendlySessionFileError(a.purgeTrashedSession(path, false))
}

// PurgeRecoveryCopy is the guarded permanent-cleanup path. A trashed branch is
// rechecked against its live parent; missing, stale, or divergent data is kept.
func (a *App) PurgeRecoveryCopy(path string) error {
	return friendlySessionFileError(a.purgeTrashedSession(path, true))
}

func (a *App) purgeTrashedSession(path string, requireRedundantRecovery bool) error {
	dir, err := a.trashedSessionDir(path)
	if err != nil {
		return err
	}
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	var parentGuard *agent.SessionRemovalGuard
	if requireRedundantRecovery {
		parentGuard, err = agent.TryAcquireRecoveryParentGuard(path, dir)
		if err != nil {
			switch {
			case errors.Is(err, agent.ErrRecoveryBranchNotCovered):
				return errRecoveryCopyNotRedundant
			case errors.Is(err, agent.ErrSessionLeaseHeld):
				return errSessionBusyElsewhere
			default:
				return err
			}
		}
		defer parentGuard.Release()
	}
	if err := purgeTrashedSessionFile(dir, path); err != nil {
		return err
	}
	a.invalidatePromptHistoryCache()
	return nil
}

// RenameSession sets a custom display name for a session (empty clears it back to
// the preview). The transcript file is unchanged; the canonical name lives in
// the branch meta sidecar, with the legacy .titles.json map kept as a
// compatibility write-through for older desktop data paths.
func (a *App) RenameSession(path, title string) error {
	dir := a.activeSessionDir()
	if _, _, err := validateSessionPath(dir, path); err != nil {
		resolvedDir, _, resolveErr := a.sessionDirForPath(path)
		if resolveErr != nil {
			return errors.New("session version is unavailable")
		}
		dir = resolvedDir
	}
	return friendlySessionFileError(a.renameSessionInDir(dir, path, title))
}

func (a *App) renameSessionInDir(dir, path, title string) error {
	sessionPath, _, err := validateSessionPath(dir, path)
	if err != nil {
		return err
	}
	if err := agent.RenameSession(sessionPath, title); err != nil {
		return err
	}
	return a.onSessionTitleChanged(dir, sessionPath, title)
}

func (a *App) renameSessionInDirIfTitleUnchanged(dir, path, expectedTitle, title string) error {
	sessionPath, _, err := validateSessionPath(dir, path)
	if err != nil {
		return err
	}
	if err := agent.RenameSessionIfTitleUnchanged(sessionPath, expectedTitle, title); err != nil {
		return err
	}
	return a.onSessionTitleChanged(dir, sessionPath, title)
}

// onSessionTitleChanged projects the canonical BranchMeta custom title into
// the legacy desktop map and live catalog/UI indexes. The session directory is
// supplied by the owning boot so background tabs never route through whichever
// tab happens to be active when the tool finishes.
func (a *App) onSessionTitleChanged(dir, sessionPath, title string) error {
	validated, _, err := validateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	if err := syncSessionTitleFromBranchMeta(dir, validated); err != nil {
		return err
	}
	// Fork (#8280 residual): the project tree's authoritative label comes from
	// the Topic-level titles store, which RenameSession never updated (the
	// "rename flash-back"); project the manual title, best-effort on miss.
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		if topicID, workspaceRoot, ok := topicIDForSessionPath(dir, validated); ok {
			_ = setTopicTitleWithSource(workspaceRoot, topicID, trimmed, topicTitleSourceManual)
			a.updateOpenTopicTitle(topicID, trimmed, topicTitleSourceManual)
		}
	} else if topicID, workspaceRoot, ok := topicIDForSessionPath(dir, validated); ok {
		// tl1799: an empty title clears the custom name (RenameSession's
		// documented contract), so the directory falls back to the shared
		// derivation over the sidecar (TopicTitle, else stem). Project that
		// exact value into the topic-level titles store too — the sidebar
		// otherwise kept the stale manual name while the directory had already
		// moved on. Source stays auto: the name is derived again, so the
		// auto-title lifecycle keeps working on it.
		if meta, found, metaErr := agent.LoadBranchMeta(validated); metaErr == nil {
			derived := agent.DisplayTitleFromMeta(meta, found, agent.SessionPathStem(validated))
			_ = setTopicTitleWithSource(workspaceRoot, topicID, derived, topicTitleSourceAuto)
			a.updateOpenTopicTitle(topicID, derived, topicTitleSourceAuto)
		}
	}
	a.requestSessionCatalogPath("", "", validated)
	a.invalidatePromptHistoryCache()
	a.emitProjectTreeChangedForSessionDirs(dir)
	return nil
}

// ResumeSession snapshots the current conversation, then loads the session at
// path and continues it on the active tab. The model and working folder are
// unchanged; only the transcript is swapped. Returns the resumed messages for
// the frontend to render.
func (a *App) ResumeSession(path string) ([]HistoryMessage, error) {
	return a.ResumeSessionForTab("", path)
}

func (a *App) ResumeSessionPage(path string, limit int) (HistoryPage, error) {
	return a.ResumeSessionPageForTab("", path, limit)
}

func (a *App) ResumeSessionPageForTab(tabID, path string, limit int) (HistoryPage, error) {
	return a.resumeSessionPageForTab(tabID, path, limit)
}

// ResumeSessionForTab is the tab-scoped form of ResumeSession. A saved session
// path is a runtime identity, so changing to a different path must replace the
// tab's controller binding rather than mutating the current controller in place.
// ResumeSessionForTab resumes a tab onto a session path, following the
// ordinary-list continuation (an open of the parent follows its unique linear
// leaf — open/restore semantics).
func (a *App) ResumeSessionForTab(tabID, path string) ([]HistoryMessage, error) {
	return a.resumeSessionForTab(tabID, path, true)
}

// resumeSessionForTab with followContinuation=false is the exact form (tl1415c):
// an explicit version switch names the exact transcript the user clicked. The
// heuristic redirected a switch BACK to the main file onto the unique linear
// leaf, so with the tab sitting on a recovery copy the "switch to main"
// hot-switch silently kept the tab on the copy while the preference and
// head_switch marker landed on the main file — a silent wrong switch, exactly
// the shape tl1430 forbids. Ordinary open/restore keeps the heuristic through
// ResumeSessionForTab. Unexported on purpose: only the switch path needs it, and
// an exported App method becomes a Wails binding that bridge.ts must declare.
func (a *App) resumeSessionForTab(tabID, path string, followContinuation bool) ([]HistoryMessage, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil || ctrl == nil {
		return []HistoryMessage{}, fmt.Errorf("tab is not ready")
	}
	if followContinuation {
		if continued := a.continuePathForOpen(path); continued != "" {
			path = continued
		}
	}
	sessionPath, _, err := validateSessionPath(controllerSessionDir(ctrl), path)
	if err != nil {
		return nil, err
	}
	if sessionRuntimeKey(tabCurrentSessionPath(tab)) == sessionRuntimeKey(sessionPath) {
		a.mu.RLock()
		takeoverSpectator := a.tabs[tab.ID] == tab && tab.Takeover.Spectator
		a.mu.RUnlock()
		if takeoverSpectator {
			return nil, fmt.Errorf("session is held by the remote side; use TakeoverSession to reclaim it")
		}
		a.setTabReadOnly(tab.ID, false)
		// A read-only transcript explicitly reopened for writing re-announces
		// itself so a resident Serve can mirror and later reclaim it.
		a.attachTakeoverMirror(tab.ID, sessionPath)
		go a.adoptSessionFromLocalServe(tab.ID, sessionPath)
		return a.HistoryForTab(tabID), nil
	}
	// Task 196 second round: switching tabs also resumes through here, and the
	// user reports slow switching *out of* a long session - so both directions
	// need the same decomposition as resumeSessionPageForTab.
	resumeStart := time.Now()
	loaded, err := loadResumableSession(sessionPath)
	loadMs := time.Since(resumeStart).Milliseconds()
	if err != nil {
		slog.Info("desktop: resume session stages", "tab", tabID, "path", sessionPath,
			"load_ms", loadMs, "rebind_ms", int64(0), "history_ms", int64(0),
			"total_ms", time.Since(resumeStart).Milliseconds(), "error", err.Error())
		return nil, err
	}

	rebindStart := time.Now()
	if err := a.rebindTabToLoadedSessionPath(tab, sessionPath, loaded); err != nil {
		slog.Info("desktop: resume session stages", "tab", tabID, "path", sessionPath,
			"load_ms", loadMs, "rebind_ms", time.Since(rebindStart).Milliseconds(), "history_ms", int64(0),
			"total_ms", time.Since(resumeStart).Milliseconds(), "error", err.Error())
		return nil, err
	}
	rebindMs := time.Since(rebindStart).Milliseconds()
	a.setTabReadOnly(tab.ID, false)
	a.attachTakeoverMirror(tab.ID, sessionPath)
	go a.adoptSessionFromLocalServe(tab.ID, sessionPath)
	historyStart := time.Now()
	messages := a.HistoryForTab(tabID)
	slog.Info("desktop: resume session stages", "tab", tabID, "path", sessionPath,
		"load_ms", loadMs, "rebind_ms", rebindMs, "history_ms", time.Since(historyStart).Milliseconds(),
		"total_ms", time.Since(resumeStart).Milliseconds())
	return messages, nil
}

func (a *App) OpenChannelSessionForTab(tabID, path string) ([]HistoryMessage, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil || ctrl == nil {
		return []HistoryMessage{}, fmt.Errorf("tab is not ready")
	}
	sessionPath, _, err := validateChannelSessionPath(controllerSessionDir(ctrl), path)
	if err != nil {
		return nil, err
	}
	loaded, err := loadResumableSession(sessionPath)
	if err != nil {
		return nil, err
	}
	if sessionRuntimeKey(tabCurrentSessionPath(tab)) != sessionRuntimeKey(sessionPath) {
		if err := a.rebindTabToLoadedSessionPath(tab, sessionPath, loaded); err != nil {
			return nil, err
		}
	}
	a.setTabReadOnly(tab.ID, true)
	return a.HistoryForTab(tab.ID), nil
}

func (a *App) OpenChannelSessionPageForTab(tabID, path string, limit int) (HistoryPage, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil || ctrl == nil {
		return HistoryPage{}, fmt.Errorf("tab is not ready")
	}
	sessionPath, _, err := validateChannelSessionPath(controllerSessionDir(ctrl), path)
	if err != nil {
		return HistoryPage{}, err
	}
	loaded, err := loadResumableSession(sessionPath)
	if err != nil {
		return HistoryPage{}, err
	}
	if sessionRuntimeKey(tabCurrentSessionPath(tab)) != sessionRuntimeKey(sessionPath) {
		if err := a.rebindTabToLoadedSessionPath(tab, sessionPath, loaded); err != nil {
			return HistoryPage{}, err
		}
	}
	a.setTabReadOnly(tab.ID, true)
	return a.HistoryPageForTab(tab.ID, 0, limit), nil
}

// PreviewSession reads a saved session for display only. It does not snapshot or
// swap the active controller, so the history drawer can call it while a turn runs.
func (a *App) PreviewSession(path string) ([]HistoryMessage, error) {
	sessionDir, sessionPath, err := a.sessionDirForPath(path)
	if err != nil {
		return nil, err
	}
	return previewSessionMessages(sessionDir, sessionPath)
}

// AIRenameSession generates a title from an open topic's own conversation and
// applies it as an explicit title on that physical session. Binding generation
// and persistence to the same controller/path prevents a tab switch from
// routing a delayed provider response into the newly active conversation.
func (a *App) AIRenameSession(topicID string) (string, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return "", fmt.Errorf("empty topic id")
	}
	ctrl := a.controllerForTopic(topicID)
	if ctrl == nil {
		return "", fmt.Errorf("session is not open; open it before using AI rename")
	}
	sessionDir := ctrl.SessionDir()
	sessionPath := strings.TrimSpace(ctrl.SessionPath())
	if sessionPath == "" {
		if scope, workspaceRoot, ok := a.findTopicLocation(topicID); ok {
			sessionPath = a.catalogSessionPathForTopic(scope, workspaceRoot, topicID)
		}
	}
	validated, _, err := validateSessionPath(sessionDir, sessionPath)
	if err != nil {
		return "", fmt.Errorf("AI rename session: %w", err)
	}
	expectedTitle := ""
	if meta, ok, loadErr := agent.LoadBranchMeta(validated); loadErr != nil {
		return "", fmt.Errorf("AI rename session: read current title: %w", loadErr)
	} else if ok {
		expectedTitle = meta.CustomTitle
	}
	users := topicTitleUserTurnsFromSession(validated)
	if len(users) == 0 {
		return "", fmt.Errorf("session has no user messages to analyze")
	}
	title, err := ctrl.GenerateSessionTitle(a.bootContext(), sessionTitleTranscript(users))
	if err != nil {
		return "", err
	}
	if !a.topicControllerOwnsSession(topicID, ctrl, validated) {
		return "", fmt.Errorf("session changed while AI rename was running; try again")
	}
	if err := a.renameSessionInDirIfTitleUnchanged(sessionDir, validated, expectedTitle, title); err != nil {
		if errors.Is(err, agent.ErrSessionTitleChanged) {
			return "", fmt.Errorf("session title changed while AI rename was running; try again")
		}
		return "", err
	}
	return title, nil
}

func (a *App) controllerForTopic(topicID string) *control.Controller {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var found *control.Controller
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || strings.TrimSpace(tab.TopicID) != topicID || tab.Ctrl == nil {
			continue
		}
		if ctrl, ok := tab.Ctrl.(*control.Controller); ok {
			if tab.ID == a.activeTabID {
				return ctrl
			}
			if found != nil && found != ctrl {
				return nil
			}
			found = ctrl
		}
	}
	return found
}

func (a *App) topicControllerOwnsSession(topicID string, ctrl *control.Controller, sessionPath string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab.TopicID != topicID || tab.Ctrl != ctrl {
			continue
		}
		return sessionRuntimeKey(tabCurrentSessionPath(tab)) == sessionRuntimeKey(sessionPath)
	}
	return false
}

// RunSelectionSideQuery (task 369) answers a selection quick-action
// (translate/explain) for the ACTIVE tab's session with a one-shot no-turn
// no-tools request. The result goes back to the floating card — never into
// the conversation. uiLanguageEmpty means "resolve from config".
func (a *App) RunSelectionSideQuery(action, text, contextText string) (string, error) {
	action = strings.TrimSpace(action)
	if action != "translate" && action != "explain" {
		return "", fmt.Errorf("unknown quick action %q (want translate or explain)", action)
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("empty selection")
	}
	ctrl := a.controllerForActiveSession()
	if ctrl == nil {
		return "", fmt.Errorf("no active session runtime — open the session before using quick actions")
	}
	return ctrl.SideQuery(a.bootContext(), control.SideQueryKind(action), text, contextText)
}

// controllerForActiveSession returns the active tab's controller (task 369).
func (a *App) controllerForActiveSession() *control.Controller {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[a.activeTabID]
	if tab == nil || tab.Ctrl == nil {
		return nil
	}
	if ctrl, ok := tab.Ctrl.(*control.Controller); ok {
		return ctrl
	}
	return nil
}

// lockSessionRemovalMuBounded takes a.sessionRemovalMu, waiting up to
// sessionRemovalMuWaitBudget. It reports false when the mutex stayed busy for
// the whole budget — callers skip their pass instead of racing the in-flight
// removal flow. Lock order note: callers may already hold runtimeRebuildMu
// (controller boot reconciles run under it), which matches the documented
// runtimeRebuildMu → sessionRemovalMu order; nothing takes runtimeRebuildMu
// while holding sessionRemovalMu.
func (a *App) lockSessionRemovalMuBounded() bool {
	deadline := time.Now().Add(sessionRemovalMuWaitBudget)
	for {
		if a.sessionRemovalMu.TryLock() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(sessionRemovalMuPollInterval)
	}
}

// reconcileDesktopCleanupPending is the controller-boot reconciler entry
// (CleanupPendingReconciler). tl1429b-2: the reconcile takes the session's
// removal guard per pending session, so it MUST serialize with the archive /
// restore / delayed-trash flows on a.sessionRemovalMu — an unserialized
// reconcile raced an in-flight removal guard, got refused, healed past it by
// evicting the LIVE guard's handles (the sweep treated an in-flight removal
// guard as an orphan), and trashed the same session concurrently — the
// 2026-11-06 08:26 refuse→heal(cleared=1)→refuse loop with double trash
// records. Busy for the whole budget: skip this pass; the markers persist and
// the next reconcile point retries.
func (a *App) reconcileDesktopCleanupPending(dir string) error {
	if !a.lockSessionRemovalMuBounded() {
		slog.Warn("desktop: cleanup-pending reconcile skipped this pass; a removal flow holds the session mutex",
			"dir_base", filepath.Base(dir))
		return nil
	}
	defer a.sessionRemovalMu.Unlock()
	return session.ReconcileDesktopCleanupPendingLocked(dir)
}

// maybeKickAutoAITopicTitle is the fire-and-forget entry the autosave title
// path calls after the heuristic pass. Every gate runs on the caller's
// goroutine (cheap, lock-free sidecar reads); only the actual generation runs
// in parallel, so the autosave loop's pacing is untouched.
func (a *App) maybeKickAutoAITopicTitle(tab *WorkspaceTab, topicID, workspaceRoot, sessionPath string) {
	if tab == nil || strings.TrimSpace(topicID) == "" || strings.TrimSpace(sessionPath) == "" {
		return
	}
	if !session.TitleModelConfigured() {
		return
	}
	if source := loadTopicTitleSource(workspaceRoot, topicID); source != topicTitleSourceAuto {
		return
	}
	if sessionHasManualDisplayTitle(sessionPath) {
		return
	}
	if autoAITitleAlreadyDone(sessionPath) {
		return
	}
	ctrl, ok := tab.Ctrl.(*control.Controller)
	if !ok || ctrl == nil {
		return
	}
	users := topicTitleUserTurnsFromSession(sessionPath)
	if len(users) == 0 {
		return
	}
	transcript := sessionTitleTranscript(users)
	rememberAutoAITitleDone(sessionPath)

	go func() {
		// The bounded title face carries its own 30s deadline; the boot
		// context just scopes the app lifetime.
		title, err := session.AutoAITitleGenerate(a.bootContext(), ctrl, transcript)
		if err != nil {
			// Silent: a failed or empty title is an expected environment
			// condition, never a UI error (the check-face lesson, same shape).
			slog.Info("title: automatic AI naming skipped", "err", err)
			return
		}
		title = strings.TrimSpace(title)
		if title == "" {
			return
		}
		a.commitAutoAITopicTitle(topicID, workspaceRoot, sessionPath, title, transcript, len(users))
	}()
}

// commitAutoAITopicTitle lands the generated name through the auto-title
// registry channel (source=auto, stage 9) and republishes the sidebar exactly
// the way the heuristic commit does. Re-reads the manual guard first: the
// generation ran in parallel, and a rename that landed meanwhile wins.
func (a *App) commitAutoAITopicTitle(topicID, workspaceRoot, sessionPath, title, transcript string, userTurns int) {
	if sessionHasManualDisplayTitle(sessionPath) {
		return
	}
	if meta, ok, err := agent.LoadBranchMeta(sessionPath); err == nil && ok && strings.TrimSpace(meta.CustomTitle) != "" {
		return
	}
	proposal := autoTopicTitleProposal{
		Title:     title,
		Stage:     autoAITitleStage,
		UserTurns: userTurns,
		BasisHash: fmt.Sprintf("ai-%x", titleBasisDigest(transcript)),
	}
	applied, err := applyAutoTopicTitle(workspaceRoot, topicID, title, proposal)
	if err != nil || !applied {
		return
	}
	if topicAutoTitleCommittedHookForTest != nil {
		topicAutoTitleCommittedHookForTest()
	}
	a.updateOpenTopicTitle(topicID, title, topicTitleSourceAuto)
	changedDirs := a.updateTopicSessionTitles(topicID, title)
	if len(changedDirs) > 0 {
		a.emitProjectTreeChangedForSessionDirs(changedDirs...)
	} else {
		a.emitProjectTreeMetadataChanged()
	}
}

func (a *App) resolveOpenTopicSessionPath(scope, workspaceRoot, sessionPath string) (string, string) {
	actualRoot := workspaceRoot
	if scope == "global" {
		actualRoot = globalWorkspaceRoot()
	}
	// tl1415h 刀①：打开漏斗的裁决日志行。取证报告（tl1415四轮取证-20261108）
	// 定案「打开漏斗正常路径零日志」是首开错切当场实例无法百分百归因的唯一
	// 缺口（open_session_trace 只记入参 sessionPath，不记闸后裁决；正常路径
	// 零日志）。本行只在打开动作（树行点击）落一次：选了哪个权威/组员几条/
	// 窗口未就绪标记/最终裁决全在字段里。resume 翻页与启动 retarget 仍走
	// continuePathForOpen 的无日志包装，日志量不随热路径增长。
	continued, verdict := a.continuePathForOpenVerdict(sessionPath)
	verdict.LiveController = continued != "" && a.sessionHasLiveController(sessionPath)
	slog.Info("desktop: open session authority verdict", verdict.logFields(scope, workspaceRoot)...)
	// Keep a live controller on this path (including paused). Opening a
	// different ordinary session of the same topic must still switch.
	if continued != "" {
		if verdict.LiveController {
			return actualRoot, sessionPath
		}
		sessionPath = continued
	}
	return actualRoot, sessionPath
}

// findTopicSessionAcrossScopes resolves a topic id to its best session file
// across EVERY known session directory, regardless of scope (tl1197, third
// shape of the 1074 family). Two entry shapes:
//   - sessionPath empty (openGlobalTab / findTopicSessionForTarget missed):
//     any existing session of the topic wins — the open follows its binding
//     instead of minting a same-topic shell under the global directory.
//   - sessionPath present but content-free (a leftover global shell that the
//     scope-filtered resolver itself picked, because the project-bound owner
//     was filtered out): a content-bearing owner outranks the shell — the
//     #7305 rule that an empty session must not hijack the conversation the
//     user actually had, applied across scopes.
//
// A concrete content-bearing currentPath is always respected (the caller
// already resolved the owner; task 754 corrections stay authoritative).
func (a *App) findTopicSessionAcrossScopes(topicID, currentPath string) (string, string, string, bool) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return "", "", "", false
	}
	currentPath = strings.TrimSpace(currentPath)
	if currentPath != "" && sessionFileHasConversationContent(currentPath) {
		// Fast path: the caller already holds a content-bearing session of
		// this topic — always respected. Skips the cross-directory scan on
		// the common open path.
		return "", "", "", false
	}
	var best topicSessionMatch
	var bestContent bool
	found := false
	// tl1208: 注册表唯一归属直查——候选同为内容承载/同为空壳时，落在归属
	// scope 的会话文件优先于 UpdatedAt 启发式；注册表无条目（headless 冷机
	// /索引未建）时保持 1197 启发式不变。
	owner, ownerOK := topicRegistryOwnerOf(topicID)
	matchBetter := func(match topicSessionMatch, content bool) bool {
		if !found {
			return true
		}
		if content != bestContent {
			return content // 内容承载者优先（1197 规则不变）
		}
		if ownerOK {
			mo := topicMatchOwnedByOwner(match, owner)
			bo := topicMatchOwnedByOwner(best, owner)
			if mo != bo {
				return mo
			}
		}
		return match.updatedAt.After(best.updatedAt)
	}
	for _, dir := range a.knownSessionDirs() {
		for _, match := range topicSessionMatches(dir, topicID) {
			content := sessionFileHasConversationContent(match.path)
			if matchBetter(match, content) {
				best = match
				bestContent = content
				found = true
			}
		}
	}
	if !found || best.path == currentPath {
		return "", "", "", false
	}
	if currentPath != "" && !bestContent {
		// The caller pinned a content-free session and no owner exists
		// anywhere — keep the caller's pick rather than churning bindings.
		return "", "", "", false
	}
	binding, ok := a.resolveSessionBinding(best.path)
	if !ok {
		return "", "", "", false
	}
	scope := strings.TrimSpace(binding.Scope)
	if scope != "project" {
		return best.path, "global", "", true
	}
	root := normalizeProjectRoot(binding.WorkspaceRoot)
	if root == "" {
		return "", "", "", false
	}
	return best.path, "project", root, true
}

func (a *App) sessionHasLiveController(path string) bool {
	key := sessionRuntimeKey(path)
	if a == nil || key == "" {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tabs := range []map[string]*WorkspaceTab{a.tabs, a.detachedSessions} {
		for _, tab := range tabs {
			if tab != nil && tab.Ctrl != nil && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
				return true
			}
		}
	}
	return false
}

func (a *App) skipContinuationRebind(tab *WorkspaceTab, target string) bool {
	if tab == nil || tab.Ctrl == nil {
		return false
	}
	next := a.continuePathForOpen(tabCurrentSessionPath(tab))
	return next != "" && sessionRuntimeKey(next) == sessionRuntimeKey(target)
}

func (a *App) continuePathForOpen(path string) string {
	continued, _ := a.continuePathForOpenVerdict(path)
	return continued
}

// continuePathForOpenVerdict 是 continuePathForOpen 的裁决读数版（tl1415h 刀①）：
// 打开动作（resolveOpenTopicSessionPath）经它落裁决日志；resume/retarget 走
// 无日志包装，行为与日志面都保持原样。
func (a *App) continuePathForOpenVerdict(path string) (string, openSessionAuthorityVerdict) {
	path = strings.TrimSpace(path)
	verdict := openSessionAuthorityVerdict{Requested: path, WindowReady: true}
	if path == "" {
		return "", verdict
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		verdict.WindowReady = false
		return "", verdict
	}
	ctx := context.Background()
	rec, ok, err := catalog.GetSession(ctx, path)
	if err != nil || !ok {
		// tl1415h 刀②：投影行不在册——冷机窗口的第一形态（目录 reconcile
		// 未跑）。与启动恢复路径的排序语义对齐：判权威前先对该目录做一次有
		// 界 reconcile，再重试一次入册读；超时/失败按既有降级路径走（落
		// reconcileOpenWindow 的 Warn）。
		verdict.WindowReady = false
		if a.reconcileOpenWindow(catalog, filepath.Dir(path), &verdict) {
			if rec, ok, err = catalog.GetSession(ctx, path); err == nil && ok {
				verdict.WindowReady = true
			} else {
				return a.continuePathForMissingParent(ctx, catalog, path), verdict
			}
		} else {
			return a.continuePathForMissingParent(ctx, catalog, path), verdict
		}
	}
	verdict.Filed = true
	if rec.TopicID == "" {
		return "", verdict
	}
	topic, ok, err := catalog.GetTopic(ctx, sessioncatalog.TopicKey{Scope: rec.Scope, WorkspaceRoot: rec.WorkspaceRoot, TopicID: rec.TopicID})
	if err != nil || !ok {
		return "", verdict
	}
	continued := sessioncatalog.OrdinaryContinuePath(topic.Sessions, path)
	verdict.Continued = continued
	// tl1415e: open/restore reconciles against the panel's main-line authority
	// (recoveryAuthorityMainPath — the same resolver Selected and the
	// already-main gate read). tl1415c unified the panel verdict but left the
	// ordinary open on the linear-leaf heuristic, so the tab landed on a copy
	// file while the panel marked the adopted recovery line as Selected (the
	// user's retest: panel marks recovery-7fa1f7e5, tab renders the 10-18
	// collab copy). Reconciliation rules:
	//   ① only a catalog-filed NON-recovered request redirects — explicitly
	//     opening a recovery member stays inspection (OrdinaryContinuePath
	//     already keeps those put, and so does this guard);
	//   ② an absent authority (unfiled path, no preference, no tab) keeps the
	//     heuristic untouched — conversations without recovery groups keep
	//     their exact open/restore semantics (the resolver returns "" for
	//     unfiled paths, so the no-op is structural, not incidental);
	//   ③ an authority that names a different member wins — the open target
	//     and the panel's Selected row now read one resolver and cannot split
	//     by construction.
	if !rec.Recovered {
		authority, kind, detail, resolved := a.recoveryAuthorityForOpenVerdict(catalog, rec)
		if resolved && !detail.GroupReady {
			// tl1415h 刀②：有行但组未界定——冷机窗口的第二形态（副本行未被
			// 组分类，recoveryTopicHasGroup 落空，权威#1/#2/#3 全空）。同窗口
			// 第一形态：有界 reconcile 后重判一次权威；仍落空才按既有降级走。
			verdict.WindowReady = false
			if a.reconcileOpenWindow(catalog, filepath.Dir(path), &verdict) {
				if authority2, kind2, detail2, resolved2 := a.recoveryAuthorityForOpenVerdict(catalog, rec); resolved2 {
					authority, kind, detail = authority2, kind2, detail2
					if detail2.GroupReady {
						verdict.WindowReady = true
					}
				}
			}
		}
		verdict.TopicID = detail.TopicID
		verdict.GroupID = detail.GroupID
		verdict.GroupMembers = detail.GroupMembers
		verdict.GroupReady = detail.GroupReady
		verdict.Authority = authority
		verdict.AuthorityKind = kind
		if authority != "" && !sameRecoveryLineagePath(authority, rec.Path) {
			verdict.Redirected = true
			return authority, verdict
		}
	}
	return continued, verdict
}

// recoveryAuthorityMainPathForOpen is the open/restore funnel's view of the
// panel's main-line authority (tl1415f package-82 field reversal). It differs
// from recoveryAuthorityMainPath — the resolver the switch gate and the panel
// Selected read — in exactly two ways, both dictated by what an open request
// is:
//
//   - The open tab's current transcript (recoveryAuthorityMainPath authority
//     #1) is skipped here. That authority answers "which line is the user on
//     right now" for an already-main refusal; consulted from the open funnel
//     it self-answers: a restored or scan-handed tab sitting on a demoted copy
//     names that copy as its own authority and the reconciliation can never
//     fire (the restart-restore half of the user's field scene).
//   - A third authority is appended: the single recovery group member whose
//     file meta carries RecoveryPreferred. The catalog's filed preference
//     (authority #2) is digest-validated at reconcile time
//     (agent.RecoveryPreferenceCurrent), so a system rewrite of the adopted
//     file — repair, tolerant replay, damaged-tail re-save — voids the filing
//     while the panel (recovery_chains.go preferredRows, tl1430b) keeps
//     rendering the same flag as Selected. When the two disagree, the panel is
//     the product truth the open must follow: the user's field scene had the
//     panel on recovery-7fa1f7e5 and the first open on the 10-18 collab copy,
//     with the linear-leaf heuristic dead too (turns regression). Multiple
//     flagged members fail closed, mirroring promoteCanonicalLeaves.
//
// Authority #2 keeps one shared predicate with recoveryAuthorityMainPath
// (preferredGroupMemberPathOfGroup) so the two resolvers cannot drift apart
// again.
func (a *App) recoveryAuthorityMainPathForOpen(catalog *sessioncatalog.Catalog, rec sessioncatalog.SessionRecord) string {
	authority, _, _, _ := a.recoveryAuthorityForOpenVerdict(catalog, rec)
	return authority
}

// recoveryAuthorityForOpenVerdict 是 recoveryAuthorityMainPathForOpen 的裁决
// 读数版（tl1415h 刀①）：返回值在权威路径与命中类别（catalog_preferred=权威
// #2 / meta_flag=权威 #3）之外，带出组界定读数（组 ID/组员数/组是否已建立）
// 供打开裁决日志与窗口判定使用。逐门语义与原函数逐字节一致——纯观测改造，
// 权威裁决行为零变化。
func (a *App) recoveryAuthorityForOpenVerdict(catalog *sessioncatalog.Catalog, rec sessioncatalog.SessionRecord) (string, string, openSessionAuthorityVerdict, bool) {
	detail := openSessionAuthorityVerdict{Requested: rec.Path, WindowReady: true}
	resolveCtx, cancel := a.catalogReadContext()
	record, found, err := catalog.GetSession(resolveCtx, rec.Path)
	cancel()
	if err != nil || !found || strings.TrimSpace(record.LogicalTopicID) == "" {
		detail.WindowReady = false
		return "", "", detail, false
	}
	detail.Filed = true
	detail.TopicID = strings.TrimSpace(record.LogicalTopicID)
	scope, workspaceRoot := normalizeDesktopTopicScope(record.Scope, record.WorkspaceRoot)
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{Scope: scope, WorkspaceRoot: workspaceRoot, TopicID: detail.TopicID})
	if err != nil || !ok {
		return "", "", detail, false
	}
	groupID, _, ok := recoveryLineageSelection(topic, record.Path)
	if !ok || groupID == "" {
		detail.WindowReady = false
		return "", "", detail, true
	}
	detail.GroupID = groupID
	detail.GroupReady = true
	for _, member := range topic.Sessions {
		if recoveryRecordBelongsToGroup(member, groupID) {
			detail.GroupMembers++
		}
	}
	if path := preferredGroupMemberPathOfGroup(topic, groupID); path != "" {
		detail.Authority, detail.AuthorityKind = path, "catalog_preferred"
		return path, detail.AuthorityKind, detail, true
	}
	path := a.preferredMetaFlagPathOfGroup(topic, groupID)
	if path != "" {
		detail.Authority, detail.AuthorityKind = path, "meta_flag"
	}
	return path, detail.AuthorityKind, detail, true
}

// preferredMetaFlagPathOfGroup resolves authority #3: the one member of the
// recovery group whose file meta still carries the explicit RecoveryPreferred
// flag — the same undigested source the panel's Selected fallback reads
// (recovery_chains.go preferredRows). Exactly one flag wins; zero or several
// return "" (ambiguous authority must not invent a verdict).
func (a *App) preferredMetaFlagPathOfGroup(topic sessioncatalog.TopicRecord, groupID string) string {
	flagged := ""
	for _, member := range topic.Sessions {
		if !recoveryRecordBelongsToGroup(member, groupID) {
			continue
		}
		meta, ok, err := agent.LoadBranchMeta(member.Path)
		if err != nil || !ok || !meta.RecoveryPreferred {
			continue
		}
		if flagged != "" {
			return ""
		}
		flagged = member.Path
	}
	return flagged
}

// reconcileDirectoryForOpenWindow 在冷机窗口（路径未入册/组未建）时对该目录
// 做一次有界目录 reconcile。启动路径（session_catalog_lifecycle.go）把
// retargetOpenTabsToContinuations 显式排在目录 reconcile 之后，而用户点击打
// 开路径没有这个排序保证——树行来自 topic 注册表，先于 reconcile 可见可点，
// 窗口内首开会因组未建落错主线（取证报告 Q3 定案）。本函数把同一条排序语义
// 补到点击路径上：只做目录级对账（ReconcileDirectory 自带 directorySignature
// 未变跳过与目录锁），不做全量重扫。
//
// target 取自 sessionCatalogTargets（目录归属的 scope/root 与启动 reconcile
// 同源）；不在已知目录集里的路径不碰（与 sessionDirForPath 的 known-dirs 门
// 同一保守边界）。返回 attempted=是否发起了 reconcile；超时/失败按既有降级
// 路径走（attempted 仍为 true，错误由调用方落日志）。
func (a *App) reconcileDirectoryForOpenWindow(catalog *sessioncatalog.Catalog, dir string) (bool, error) {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if dir == "" || catalog == nil {
		return false, nil
	}
	target := sessioncatalog.DirectoryTarget{}
	known := false
	for _, candidate := range a.sessionCatalogTargets() {
		if sameOpenWindowDir(candidate.Path, dir) {
			target = candidate
			known = true
			break
		}
	}
	if !known {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), openSessionWindowReconcileBudget)
	defer cancel()
	err := catalog.ReconcileDirectory(ctx, target)
	return true, err
}

// reconcileOpenWindow 执行窗口 reconcile 并把读数写进裁决（tl1415h 刀②）。
// 返回是否真的发起了 reconcile；失败落一行 Warn（超时兜底可见），随后调用方
// 按既有降级路径走。
func (a *App) reconcileOpenWindow(catalog *sessioncatalog.Catalog, dir string, verdict *openSessionAuthorityVerdict) bool {
	attempted, err := a.reconcileDirectoryForOpenWindow(catalog, dir)
	verdict.WindowReconciled = verdict.WindowReconciled || attempted
	if err != nil {
		verdict.WindowReconcileErr = err.Error()
		slog.Warn("desktop: open session window reconcile", "dir", dir, "err", err.Error())
	}
	return attempted
}

func (a *App) continuePathForMissingParent(ctx context.Context, catalog *sessioncatalog.Catalog, path string) string {
	parentID := agent.BranchID(path)
	if parentID == "" {
		return ""
	}
	// desktop-tabs.json may still name a parent that lineage folded off the
	// ordinary row. Look up the topic by the filename id.
	for _, target := range a.sessionCatalogTargets() {
		page, err := catalog.ListTopics(ctx, sessioncatalog.TopicPageRequest{
			Scope: target.Scope, WorkspaceRoot: target.WorkspaceRoot, Limit: sessioncatalog.MaxLimit,
		})
		if err != nil {
			continue
		}
		for _, topic := range page.Items {
			for _, session := range topic.Sessions {
				if session.ParentID == parentID || strings.TrimSpace(session.RecoveryGroupID) == parentID {
					if next := sessioncatalog.OrdinaryContinuePath(topic.Sessions, path); next != "" {
						return next
					}
				}
			}
		}
	}
	return ""
}

func (a *App) resumeSessionPageForTab(tabID, path string, limit int) (HistoryPage, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil || ctrl == nil {
		return HistoryPage{}, fmt.Errorf("tab is not ready")
	}
	if continued := a.continuePathForOpen(path); continued != "" {
		current := tabCurrentSessionPath(tab)
		if !tab.HasActiveRuntimeWork() || sessionRuntimeKey(current) != sessionRuntimeKey(path) {
			path = continued
		}
	}
	sessionPath, _, err := validateSessionPath(controllerSessionDir(ctrl), path)
	if err != nil {
		return HistoryPage{}, err
	}
	// Task 196 second round: the stall sits between "takeover watcher started"
	// and "resume cache state", and neither end is itself slow (one starts a
	// 3s poller, the other reads a sidecar). The cost is this chain, which had no
	// timing at all. Split it into load (agent.LoadSessionTail: lock + tail
	// replay), rebind (controller swap + projection bind + cold/warm prune) and
	// page (history assembly), so the next capture names the culprit directly.
	resumeStart := time.Now()
	loaded, err := loadResumableSession(sessionPath)
	loadMs := time.Since(resumeStart).Milliseconds()
	if err != nil {
		slog.Info("desktop: resume session page stages", "tab", tabID, "path", sessionPath,
			"load_ms", loadMs, "rebind_ms", int64(0), "page_ms", int64(0),
			"total_ms", time.Since(resumeStart).Milliseconds(), "error", err.Error())
		return HistoryPage{}, err
	}
	rebindMs := int64(0)
	if sessionRuntimeKey(tabCurrentSessionPath(tab)) != sessionRuntimeKey(sessionPath) {
		rebindStart := time.Now()
		if err := a.rebindTabToLoadedSessionPath(tab, sessionPath, loaded); err != nil {
			slog.Info("desktop: resume session page stages", "tab", tabID, "path", sessionPath,
				"load_ms", loadMs, "rebind_ms", time.Since(rebindStart).Milliseconds(), "page_ms", int64(0),
				"total_ms", time.Since(resumeStart).Milliseconds(), "error", err.Error())
			return HistoryPage{}, err
		}
		rebindMs = time.Since(rebindStart).Milliseconds()
	}
	a.setTabReadOnly(tab.ID, false)
	pageStart := time.Now()
	page := a.HistoryPageForTab(tab.ID, 0, limit)
	slog.Info("desktop: resume session page stages", "tab", tabID, "path", sessionPath,
		"load_ms", loadMs, "rebind_ms", rebindMs, "page_ms", time.Since(pageStart).Milliseconds(),
		"total_ms", time.Since(resumeStart).Milliseconds())
	return page, nil
}

func (a *App) retargetOpenTabsToContinuations() {
	if a == nil {
		return
	}
	type candidate struct {
		tab     *WorkspaceTab
		current string
	}
	a.mu.RLock()
	items := make([]candidate, 0, len(a.tabs)+len(a.detachedSessions))
	collect := func(tab *WorkspaceTab) {
		if tab == nil || tab.HasActiveRuntimeWork() {
			return
		}
		items = append(items, candidate{tab: tab, current: tabCurrentSessionPath(tab)})
	}
	for _, tab := range a.tabs {
		collect(tab)
	}
	for _, tab := range a.detachedSessions {
		collect(tab)
	}
	a.mu.RUnlock()
	type pending struct {
		tab  *WorkspaceTab
		next string
	}
	ready := make([]pending, 0, len(items))
	for _, item := range items {
		next := a.continuePathForOpen(item.current)
		if next == "" || sessionRuntimeKey(next) == sessionRuntimeKey(item.current) {
			continue
		}
		ready = append(ready, pending{tab: item.tab, next: next})
	}
	for _, item := range ready {
		if item.tab.HasActiveRuntimeWork() {
			continue
		}
		if item.tab.Ctrl == nil {
			a.mu.Lock()
			if !item.tab.HasActiveRuntimeWork() && (a.tabs[item.tab.ID] == item.tab || a.detachedSessions[sessionRuntimeKey(tabCurrentSessionPath(item.tab))] == item.tab) {
				item.tab.SessionPath = item.next
				a.saveTabsLocked()
			}
			a.mu.Unlock()
			continue
		}
		if err := a.rebindTabToSessionPath(item.tab, item.next); err != nil {
			continue
		}
	}
}

// catalogWorkspaceAvailability / mergeMetadataTopics 已迁 internal/desktop/session
// （session_catalog_availability.go，包144 tl2077 C4）；listProjectTopics 链在域内
// 直调，根侧零消费点留壳。

// RebuildSessionCatalog owns the bounded, one-shot rebuild transaction. The
// replacement watcher is always an ordinary watcher and never owns rebuilding.
func (a *App) RebuildSessionCatalog() error {
	return a.rebuildSessionCatalog(5 * time.Second)
}

func (a *App) rebuildSessionCatalog(stopTimeout time.Duration) (err error) {
	if a == nil || a.shuttingDown.Load() {
		return errors.New("application is shutting down")
	}
	a.catalogRebuildMu.Lock()
	if flight := a.catalogRebuild; flight != nil {
		a.catalogRebuildMu.Unlock()
		if a.catalogRebuildJoinHook != nil {
			a.catalogRebuildJoinHook()
		}
		<-flight.Done
		return flight.Err
	}
	flight := &appstate.SessionCatalogRebuildFlight{Done: make(chan struct{})}
	a.catalogRebuild = flight
	a.catalogRebuilding.Store(true)
	a.catalogRebuildMu.Unlock()

	defer func() {
		panicValue := recover()
		if panicValue != nil {
			flight.Err = errSessionCatalogPanic
		} else {
			flight.Err = err
		}
		a.catalogRebuildMu.Lock()
		a.catalogRebuild = nil
		close(flight.Done)
		a.catalogRebuildMu.Unlock()
		if panicValue != nil {
			panic(panicValue)
		}
	}()
	err = a.runSessionCatalogRebuild(stopTimeout)
	return err
}

func (a *App) runSessionCatalogRebuild(stopTimeout time.Duration) error {
	status := a.currentSessionCatalogStatus()
	finishedRevision := status.Revision
	defer func() {
		if !a.shuttingDown.Load() {
			// Arm the ordinary watcher before releasing the single-flight gate so
			// another Wails rebuild cannot enter the stop/start handoff gap.
			a.startSessionCatalog()
		}
		a.catalogRebuilding.Store(false)
		if !a.shuttingDown.Load() {
			a.emitProjectTreeChangedV2(finishedRevision, nil, "catalog_rebuild_finished")
		}
	}()
	a.emitProjectTreeChangedV2(status.Revision, nil, "catalog_rebuild_started")

	// Rebuild must not race the old SQLite handle on Windows, where publishing
	// the atomic replacement can fail while that handle is still closing.
	if !a.stopSessionCatalog(stopTimeout) {
		return errSessionCatalogStopTimeout
	}
	replacement, err := sessioncatalog.RebuildWithRevisionFloor(
		a.bootContext(), sessioncatalog.DefaultPath(), a.sessionCatalogTargets(), status.Revision,
	)
	if err == nil {
		finishedRevision = max(finishedRevision, replacement.Revision)
	}
	return err
}

func (a *App) sessionCatalogTargets() []sessioncatalog.DirectoryTarget {
	f := loadProjectsFile()
	out := []sessioncatalog.DirectoryTarget{}
	// Dedup is left to sessioncatalog.UniqueDirectoryTargets at the end of this
	// function: it folds case only where the filesystem reports itself
	// case-insensitive (#9511), so a blanket ToLower here would wrongly merge
	// genuinely distinct directories on case-sensitive volumes.
	add := func(target sessioncatalog.DirectoryTarget) {
		out = append(out, target)
	}
	add(sessioncatalog.DirectoryTarget{Path: config.SessionDir(), Scope: "global"})
	add(sessioncatalog.DirectoryTarget{Path: desktopSessionDir(globalWorkspaceRoot()), Scope: "global"})
	for _, project := range f.Projects {
		add(sessioncatalog.DirectoryTarget{Path: desktopSessionDir(project.Root), Scope: "project", WorkspaceRoot: project.Root})
	}
	if a != nil {
		a.mu.RLock()
		collectTab := func(tab *WorkspaceTab) {
			if tab == nil {
				return
			}
			path := strings.TrimSpace(tabCurrentSessionPath(tab))
			if path == "" {
				return
			}
			add(sessioncatalog.DirectoryTarget{
				Path: filepath.Dir(path), Scope: tab.Scope, WorkspaceRoot: tab.WorkspaceRoot,
			})
		}
		for _, tab := range a.tabs {
			collectTab(tab)
		}
		for _, tab := range a.detachedSessions {
			collectTab(tab)
		}
		a.mu.RUnlock()
	}
	return sessioncatalog.UniqueDirectoryTargets(out)
}

func (a *App) indexRestoredSessionPaths(ctx context.Context, catalog *sessioncatalog.Catalog) {
	type restored struct {
		target sessioncatalog.DirectoryTarget
		path   string
	}
	a.mu.RLock()
	items := make([]restored, 0, len(a.tabs)+len(a.detachedSessions))
	collect := func(tab *WorkspaceTab) {
		if tab == nil {
			return
		}
		path := strings.TrimSpace(tabCurrentSessionPath(tab))
		if path == "" {
			return
		}
		items = append(items, restored{
			target: sessioncatalog.DirectoryTarget{Path: filepath.Dir(path), Scope: tab.Scope, WorkspaceRoot: tab.WorkspaceRoot},
			path:   path,
		})
	}
	for _, tab := range a.tabs {
		collect(tab)
	}
	for _, tab := range a.detachedSessions {
		collect(tab)
	}
	a.mu.RUnlock()
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		_ = catalog.IndexSessionPath(ctx, item.target, item.path)
	}
}

// ClearSession discards the current conversation and rotates to a fresh unsaved one.
func (a *App) ClearSession() (SessionClearResult, error) {
	return a.ClearSessionForTab("")
}

// ClearSessionForTab clears the requested tab regardless of later focus changes.
// On success it returns the replacement session identity (path/revision/digest
// and a tab-local generation) so the frontend can retire the old transcript
// without waiting for a later MetaForTab round trip.
func (a *App) ClearSessionForTab(tabID string) (SessionClearResult, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return SessionClearResult{}, readOnlyChannelErr()
	}
	if ctrl == nil {
		return SessionClearResult{}, a.workspaceNotReadyErr(tab)
	}
	if err := a.ensureTabControllerWorkspace(tab); err != nil {
		return SessionClearResult{}, err
	}
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return SessionClearResult{}, a.workspaceNotReadyErr(tab)
	}
	if controllerHasActiveRuntimeWork(ctrl) {
		return a.clearActiveSessionRuntime(tab, ctrl)
	}
	if err := ctrl.ClearSession(); err != nil {
		return SessionClearResult{}, err
	}
	if path := ctrl.SessionPath(); path != "" {
		if err := savePinnedContextState(path, []string{}); err != nil {
			return SessionClearResult{}, fmt.Errorf("initialize empty pinned context for cleared session: %w", err)
		}
	}
	tab.SetPinnedFiles(nil)
	if err := a.ensureTabSessionLeaseForRebuild(tab, ctrl.SessionPath(), ""); err != nil {
		// Wails bridge return: a raw lease error would carry the session path
		// and holder id across to the frontend.
		return SessionClearResult{}, userFacingSessionLeaseError("", err)
	}
	tabResetTelemetry(tab, ctrl.SessionPath())
	// Mirror the controller: ClearSession cleared the active goal.
	a.clearTabGoal(tab)
	a.persistTabSessionPath(tab, ctrl.SessionPath())
	a.invalidatePromptHistoryCache()
	return a.bumpAndSnapshotSessionClear(tab), nil
}

func (a *App) bumpAndSnapshotSessionClear(tab *WorkspaceTab) SessionClearResult {
	if tab == nil {
		return SessionClearResult{}
	}
	a.mu.Lock()
	tab.SessionGeneration++
	gen := tab.SessionGeneration
	if tab.Sink != nil {
		tab.Sink.SetSessionGeneration(gen)
	}
	path := tabCurrentSessionPath(tab)
	if path == "" && tab.Ctrl != nil {
		path = tab.Ctrl.SessionPath()
	}
	a.mu.Unlock()
	var revision int64
	var digest string
	if meta, ok, err := agent.LoadBranchMeta(path); err == nil && ok {
		revision = meta.Revision
		digest = meta.ContentDigest
	}
	return SessionClearResult{
		SessionPath: path, SessionRevision: revision, SessionDigest: digest, SessionGeneration: gen,
	}
}

// clearTabGoal drops the tab's persisted goal copy so rebuilds and restarts
// cannot re-seed a goal the controller has already cleared on session rotation.
func (a *App) clearTabGoal(tab *WorkspaceTab) {
	if tab == nil {
		return
	}
	a.mu.Lock()
	tab.Goal = ""
	if current := a.tabs[tab.ID]; current == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
}

// GetSessionContextBaseline answers the sidebar hover card for ONE session
// path — a per-path read like GetSessionPurpose.
func (a *App) GetSessionContextBaseline(sessionPath string) (*SessionContextBaselineView, error) {
	return session.GetSessionContextBaseline(sessionPath)
}

// ResetSessionCost resets the active tab's accrued session cost.
func (a *App) ClearSessionCost() error {
	return a.ClearSessionCostForTab("")
}

// ClearSessionCostForTab resets the requested tab's accrued session cost
// regardless of later focus changes. Idempotent: resetting an already-zero
// session rewrites the same zero state and reports no error.
//
// tl1557: a reset is destructive, so the pre-reset value lands in the desktop
// log (slog) for traceability — a deliberate reset of a non-zero cost writes
// one line with the tab, the session path, and the previous amount; resetting
// an already-zero session stays silent (idempotent rewrites do not spam the
// log).
func (a *App) ClearSessionCostForTab(tabID string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		return a.workspaceNotReadyErr(nil)
	}
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	prev := tabClearSessionCost(tab)
	if prev != nil {
		slog.Info("desktop: session cost reset",
			"tab", tab.ID,
			"session", tabCurrentSessionPath(tab),
			"prev_cost", prev.cost,
			"prev_currency", prev.currency,
			"prev_usd", prev.usd,
		)
	}
	if path := tabCurrentSessionPath(tab); path != "" {
		_ = saveTelemetry(path+".telemetry.json", tabTelemetrySnapshotFor(tab))
	}
	return nil
}

// convergeTopicsAfterSessionTrash converges every registry topic in the set
// whose last session file just left (see the file header). The set shape
// mirrors the deleted-session topic witnesses so callers can pass the map
// straight through, including into the delayed-trash goroutine (after the map
// has stopped changing — reads only from there on).
func (a *App) convergeTopicsAfterSessionTrash(topics map[string]bool) {
	for topicID := range topics {
		a.convergeTopicAfterLastSessionTrash(topicID)
	}
}

// convergeTopicAfterLastSessionTrash removes topicID from the desktop registry
// when its last session file is gone and nothing still holds it. Every guard
// is a no-op return — convergence must never be observable for a topic that is
// still alive, still referenced, or was never registered.
func (a *App) convergeTopicAfterLastSessionTrash(topicID string) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return
	}
	if a.tabReferencedTopicIDs()[topicID] {
		slog.Debug("desktop: skip topic registry convergence", "topic", topicID,
			"reason", "a tab references the topic (possibly being used right now)")
		return
	}
	if topicHasAnySessionFileOnApp(a, topicID) {
		return // the topic still holds a real session — a normal partial delete
	}
	if !topicRegisteredInRegistry(topicID) {
		return // nothing registered to converge
	}
	slog.Info("desktop: converging topic registry after its last session was trashed", "topic", topicID,
		"path", "deleteTopic (tombstone + registry/pins/groups + title tables + tree refresh)")
	if err := a.deleteTopic(topicID); err != nil {
		slog.Warn("desktop: topic registry cleanup after session delete remains pending", "topic", topicID, "err", err)
	}
}

// sessionEntityAdmissionErrForTab 是受理链的前置实体校验（方向③）：tab 处于
// 断开态时返回断开哨兵错误。调用方已把 tab 解析出来；本检查排在其它前置检查
// 之前，保证查无提交先拿到断开文案而不是静默降级。
func (a *App) sessionEntityAdmissionErrForTab(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	disconnected := session.TabSessionDisconnected(tab)
	a.mu.RUnlock()
	if disconnected {
		return errSessionDisconnected
	}
	return nil
}

// TabSessionEventsSize (task 997) is the current-conversation half of the
// overview events card: the byte size of THIS tab session's own event log.
// It is one os.Stat on the resolved log path — no walk, no sampler dependency
// — so the panel can refresh it on every save without a disk scan (the total
// half keeps riding the perf sampler's cached eventsMb walk, task 932).
// Missing tab / booting controller / no session yet / stat failure all report
// 0, which the frontend renders as a dash, never as a fake zero-size claim.
func (a *App) TabSessionEventsSize(tabID string) int64 {
	a.mu.RLock()
	tab, ok := a.tabs[tabID]
	var ctrl control.SessionAPI
	if ok && tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return 0
	}
	sp := strings.TrimSpace(ctrl.SessionPath())
	if sp == "" {
		return 0
	}
	// tl 1172 L2: 归档态按归档字节数计（明文优先，缺失回落 .zst）。
	return agent.SessionEventLogZstSize(sp)
}

// SessionEventsInventory lists every session across every known session
// directory with their event-log sizes (largest first) and the over-limit
// marks (task 333). Task 1073: the enumeration used to be a.ListSessions(),
// which only covers the ACTIVE tab's directory — the user's >50MiB count was
// 9 disk-wide but the panel only showed 3 because the other 6 sat in
// project/session directories the active tab does not own. The idle sweep
// already walks knownSessionDirs(); this now matches so the panel's count can
// reconcile with a disk-wide scan. Busy/open marks come from the same
// runtime+lease facts the sweep uses (cross-directory), not just the active
// tab's "open" flag.
func (a *App) SessionEventsInventory() SessionEventsInventoryView {
	cfg, loadErr := config.Load()
	// 任务 1073 面板值一致性：loadErr 时三个字段全部落回默认/manual，与
	// eventsRotationJudgmentFrom(nil) 同一取值口径——此前 mode 默认 manual
	// 而 factor 落回 DefaultFactor(4.0)、cap 落回 0，与 config 生效值
	// (auto,3.0,50) 出现过用户看到的「4/0 vs 3/50」错位。
	mode := config.EventsAutoRotationManual
	factor := config.EventsRotationFactorDefault
	var capMB int64
	if loadErr == nil {
		mode = config.EventsAutoRotationMode(cfg)
		factor, capMB = eventsRotationJudgmentFrom(cfg)
	}
	view := SessionEventsInventoryView{Entries: []SessionEventsEntry{}, Mode: mode, Factor: factor, CapMB: capMB}
	// Task 1073: cap=0 in auto mode means the idle sweep is off; say so instead
	// of silently disabling the maintenance rewrite.
	view.IdleSweepOff = mode == config.EventsAutoRotationAuto && capMB == 0
	for _, meta := range a.allSessionMetasAcrossDirs() {
		if meta.DeletedAt != 0 {
			continue
		}
		eventsBytes := agent.SessionEventLogZstSize(meta.Path)
		liveBytes := int64(0)
		if info, err := os.Stat(meta.Path); err == nil {
			liveBytes = info.Size()
		}
		name := sessionEventsDisplayTitle(a.localizedTopicTitle(meta.TopicTitle, topicTitleSourceAuto), meta.Title, meta.Preview, meta.Path)
		// Task 345: an open tab keeps this process's lease on the session and
		// any live lease record (foreign writer, serve, or stale holder)
		// blocks CompactSessionFile - surface it before the click.
		busy := meta.Open
		if !busy {
			if _, ctrl := a.controllerForSessionPath(meta.Path); ctrl != nil {
				busy = true
			} else if info, leaseErr := agent.LoadSessionLeaseInfo(meta.Path); leaseErr == nil && info != nil {
				busy = true
			}
		}
		ratio := float64(0)
		if liveBytes > 0 {
			ratio = float64(eventsBytes) / float64(liveBytes)
		}
		entry := SessionEventsEntry{
			Path:        meta.Path,
			Name:        name,
			EventsBytes: eventsBytes,
			LiveBytes:   liveBytes,
			Ratio:       ratio,
			OverLimit:   agent.EventsLogAboveThreshold(eventsBytes, liveBytes, factor, capMB),
			Open:        meta.Open,
			Busy:        busy,
		}
		sessionEventsEntryJudgment(&entry, mode, capMB)
		if entry.OverLimit {
			view.OverCount++
		}
		view.Entries = append(view.Entries, entry)
	}
	// Over-limit first (largest), then the rest by size — the card shows the
	// top three names directly off this order.
	sort.SliceStable(view.Entries, func(i, j int) bool {
		a, b := view.Entries[i], view.Entries[j]
		if a.OverLimit != b.OverLimit {
			return a.OverLimit
		}
		return a.EventsBytes > b.EventsBytes
	})
	return view
}

// allSessionMetasAcrossDirs enumerates every session across every known
// session directory (task 1073 panel enumeration), deduplicating by cleaned
// path so a session reachable from two directories is only counted once.
// Sessions whose listSessionsFromDir probe errors (a damaged sidecar, a
// directory mid-reconcile) are skipped with their error surfaced by the
// caller's own logging; a directory error is skipped the same way the sweep
// skips it.
func (a *App) allSessionMetasAcrossDirs() []SessionMeta {
	seen := make(map[string]bool)
	out := []SessionMeta{}
	for _, dir := range a.knownSessionDirs() {
		for _, meta := range a.listSessionsFromDir(dir, "") {
			key := strings.ToLower(filepath.Clean(meta.Path))
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, meta)
		}
	}
	return out
}

// sessionEventsName resolves a display name for a path from the current list.
// tl 1076: the panel and the per-row repair result share this single chain, so
// a compact result row names the same topic the inventory card just showed
// (pre-1076 the two disagreed whenever the session carried no custom title).
func (a *App) sessionEventsName(path string) string {
	for _, meta := range a.ListSessions() {
		if meta.Path != path {
			continue
		}
		return sessionEventsDisplayTitle(a.localizedTopicTitle(meta.TopicTitle, topicTitleSourceAuto),
			meta.Title, meta.Preview, meta.Path)
	}
	return ""
}

// CompactSessionEvents runs the task-333 "repair this session" action on one
// session. Lease acquisition inside agent.CompactSessionFile is the idleness
// check: a busy session lands in Error+Skipped and — unlike a Go-style error
// return — the result still reaches the UI, because Wails discards a (res,
// err) pair whenever err is non-nil (review finding). before/after are the
// exact file sizes the rewrite saw; the error return stays reserved for
// failures that produce no result at all.
func (a *App) CompactSessionEvents(path string) (SessionEventsCompactResult, error) {
	res := SessionEventsCompactResult{Path: path, Name: a.sessionEventsName(path), Round: 1}
	start := time.Now()
	before, after, err := agent.CompactSessionFile(path)
	res.ElapsedMs = time.Since(start).Milliseconds()
	res.Before, res.After = before, after
	res.Freed = before - after
	if err != nil {
		res.Error = err.Error()
		res.Skipped = isSessionNotIdle(err)
	}
	return res, nil
}

// CompactAllSessionEvents re-runs the scan→compact loop until no session is
// over the judgment threshold or the round budget is spent (task 333's
// multi-round slimmer). Busy sessions are listed as skipped, a failing session
// never stops the rest, and a round that frees nothing ends the loop early —
// the budget exists so a pathological case can never spin.
func (a *App) CompactAllSessionEvents(maxRounds int) []SessionEventsCompactResult {
	return runEventsRepairRounds(maxRounds, a.SessionEventsInventory, agent.CompactSessionFile)
}

// tabMetaAfterHeadSwitch publishes a tab whose controller replaced the
// transcript under the same session path. The generation bump makes the
// frontend rehydrate instead of patching the surface it showed before.
func (a *App) tabMetaAfterHeadSwitch(tab *WorkspaceTab) TabMeta {
	if tab == nil {
		return TabMeta{}
	}
	a.mu.Lock()
	tab.SessionGeneration++
	if tab.Sink != nil {
		tab.Sink.SetSessionGeneration(tab.SessionGeneration)
	}
	meta := a.tabMeta(tab, a.activeTabID == tab.ID)
	a.mu.Unlock()
	a.invalidatePromptHistoryCache()
	if meta.SessionPath != "" {
		a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(meta.SessionPath))
	}
	return meta
}

func (a *App) tabForSessionPath(path string) (*WorkspaceTab, control.SessionAPI) {
	key := sessionRuntimeKey(path)
	if key == "" {
		return nil, nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.runtimeTabsLocked() {
		if sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
			return tab, tab.Ctrl
		}
	}
	return nil, nil
}

// sessionHeadLineage answers the versions view from the log itself when the
// selected session is schema 2; a schema-1 session reports no heads.
func (a *App) sessionHeadLineage(topic sessioncatalog.TopicRecord, selectedPath string) (RecoveryLineageView, bool) {
	record, ok := topicRecordForLineage(topic, selectedPath)
	if !ok {
		return RecoveryLineageView{}, false
	}
	// 任务 1019：版本面板是只读视图，走面板级限流缓存入口——文件身份没变
	// 就不再整链重放（写路径 cleanup 不走这里，保持全量直连保新鲜）。
	heads, _, err := panelSessionHeads(record.Path)
	if err != nil || len(heads) == 0 {
		return RecoveryLineageView{}, false
	}
	return a.headLineageView(record, heads), true
}

func (a *App) headLineageView(record sessioncatalog.SessionRecord, heads []agent.SessionHead) RecoveryLineageView {
	out := RecoveryLineageView{GroupID: agent.BranchID(record.Path), State: sessionHeadLineageState, Members: []RecoveryLineageMember{}}
	_, overlays := catalogRuntimeOverlays(a)
	overlay := overlays[sessionRuntimeKey(record.Path)]
	title := record.CustomTitle
	if meta, ok, err := agent.LoadBranchMeta(record.Path); err == nil && ok {
		title = meta.CustomTitle
	}
	for _, head := range heads {
		if head.Retired {
			continue
		}
		note := head.Name
		if head.ID == agent.SessionMainHead && note == "" {
			note = title
		}
		out.Members = append(out.Members, RecoveryLineageMember{
			Path: record.Path, HeadID: head.ID, HeadKind: head.Kind, HeadName: head.Name, Selected: head.Selected,
			VersionKind: "head", VersionState: string(agent.VersionActive), ParentVersionID: head.ParentHead,
			Role: sessioncatalog.RecoveryRoleNormal, Canonical: head.Selected, Turns: head.Turns,
			Open: head.Selected && overlay.Open, Running: head.Selected && overlay.Running,
			VersionNote: note, Preview: head.Preview,
			CreatedAt: unixMilliOrZero(head.CreatedAt), LastActivityAt: unixMilliOrZero(head.LastActivity),
		})
		out.BranchCount++
		if head.Covered {
			out.CleanupEligible++
		}
	}
	return out
}

// chooseSessionHead refuses in-log head switching. tl1280 retired the
// write-path slow lane that owned it; the leftover implementation dropped the
// head id, reconciled a catalog that held nothing to switch, and reported
// success - the silent no-op tl1430 forbids. Every caller must either switch
// by transcript file (the adoption path) or surface this error.
func (a *App) chooseSessionHead(req RecoveryPreferenceRequest) error {
	_ = req
	return errors.New("in-log head switching was retired; switch versions by transcript file")
}

// cleanTopicHeads routes cleanup to the heads of a schema-2 log when the
// topic's representative session is one; ok is false for file lineages.
func (a *App) cleanTopicHeads(req RecoveryCleanupRequest, topic sessioncatalog.TopicRecord) (RecoveryCleanupResult, bool) {
	// tl1280: ListSessionHeads is a shim that always returns nil now (the
	// schema-2 head family left with the write-path slow lane), so a topic
	// never routes into the head cleanup path.
	_ = req
	_ = topic
	return RecoveryCleanupResult{}, false
}

// cleanSessionHeads retires covered heads: versions whose whole chain is
// already part of the current one. Diverged heads are never touched, and a
// head active within the quiet period is reported busy rather than retired.
func (a *App) cleanSessionHeads(req RecoveryCleanupRequest, path string, heads []agent.SessionHead) RecoveryCleanupResult {
	result := RecoveryCleanupResult{DryRun: !req.Apply, Items: []RecoveryCleanupItem{}}
	if req.Apply {
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()
	}
	for _, head := range heads {
		if head.Retired || head.Selected || !head.Covered {
			continue
		}
		result.Eligible++
		item := RecoveryCleanupItem{Path: path, HeadID: head.ID, Status: "eligible"}
		if req.Apply {
			item.Status, item.Error = retireCoveredHead(path, head, &result)
		}
		result.Items = append(result.Items, item)
	}
	if result.Moved > 0 {
		a.emitProjectTreeChangedForSessionDirs(filepath.Dir(path))
	}
	return result
}

// RenameSessionHead names one head of a schema-2 session. The main head has
// no name of its own: its note is the session title, so it renames the session.
func (a *App) RenameSessionHead(path, headID, name string) error {
	headID = strings.TrimSpace(headID)
	if headID == "" || headID == agent.SessionMainHead {
		return a.RenameSession(path, name)
	}
	if _, _, err := a.sessionDirForPath(path); err != nil {
		return errors.New("session version is unavailable")
	}
	// tl1280: the schema-2 head rename (agent.RenameSessionHead) left with the
	// write-path slow lane; the main head already renames the session above,
	// and a non-main head row is a leftover.
	a.emitProjectTreeChangedForSessionDirs(filepath.Dir(path))
	return nil
}

// startupStartSessionHealthScan arms the startup sweep (检测路 2): one
// delayed, capped, strictly read-only pass over the recent sessions. Findings
// never mutate session data — the repair happens on open (control layer) or
// from the panel button.
func (a *App) startupStartSessionHealthScan() {
	go func() {
		time.Sleep(sessionHealthScanStartupDelay)
		if !a.sessionSelfHealEnabled() {
			return
		}
		findings := a.scanRecentSessionHealth()
		sessionHealthFindings.Lock()
		sessionHealthFindings.byPath = findings
		sessionHealthFindings.round++
		sessionHealthFindings.Unlock()
		if len(findings) > 0 {
			a.emitRuntimeEvent("session-health:findings-v1", map[string]any{
				"count": len(findings), "round": sessionHealthFindings.round,
			})
			slog.Info("session health: startup scan finished", "findings", len(findings))
		}
	}()
}

// scanRecentSessionHealth replays the recent sessions' logs read-only and
// flags the five-criteria failures. Replay cost is capped; a session that
// fails to replay simply doesn't appear (the open path will report it).
func (a *App) scanRecentSessionHealth() map[string]SessionHealthFindingView {
	type recent struct {
		path      string
		updatedAt time.Time
	}
	var candidates []recent
	seen := map[string]struct{}{}
	for _, dir := range recoveryScanDirectories() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), store.SessionTranscriptSuffix) || strings.HasSuffix(e.Name(), store.SessionEventLogSuffix) || strings.HasSuffix(e.Name(), store.SessionRepairLogSuffix) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if _, dup := seen[path]; dup {
				continue
			}
			seen[path] = struct{}{}
			// meta 先行：UpdatedAt 在窗口外的不值得一次重放。
			if meta, ok, err := agent.LoadBranchMeta(path); err == nil && ok {
				if time.Since(meta.UpdatedAt) > sessionHealthScanFreshWindow {
					continue
				}
			}
			info, err := e.Info()
			if err != nil || time.Since(info.ModTime()) > sessionHealthScanFreshWindow {
				continue
			}
			candidates = append(candidates, recent{path: path, updatedAt: info.ModTime()})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].updatedAt.After(candidates[j].updatedAt) })
	if len(candidates) > sessionHealthScanMaxSessions {
		candidates = candidates[:sessionHealthScanMaxSessions]
	}
	findings := map[string]SessionHealthFindingView{}
	for _, c := range candidates {
		report := agent.InspectSessionHealth(c.path, agent.HealthInspectOptions{})
		if report.Healthy {
			continue
		}
		view := SessionHealthFindingView{
			Path:  c.path,
			Label: recoveryDisplayName(c.path),
		}
		for _, issue := range report.Issues {
			view.Codes = append(view.Codes, issue.Code)
			view.Detail += issue.Code + "{" + issue.Detail + "} "
		}
		// tl1280: the head_lag suggest-head reading left with the slow lane.
		findings[c.path] = view
	}
	return findings
}

// ListSessionHealthFindings returns the latest startup-scan findings.
func (a *App) ListSessionHealthFindings() []SessionHealthFindingView {
	sessionHealthFindings.Lock()
	defer sessionHealthFindings.Unlock()
	out := make([]SessionHealthFindingView, 0, len(sessionHealthFindings.byPath))
	for _, v := range sessionHealthFindings.byPath {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// InspectSessionHealthFor is the GUI's read-only check entry: the repair
// panel runs it first and shows the readings before any repair button lights
// up (误检防线：先读数，后动作，全程零写入).
func (a *App) InspectSessionHealthFor(path string) (agent.SessionHealthReport, error) {
	path, err := a.resolveSessionPathForHeal(path)
	if err != nil {
		return agent.SessionHealthReport{}, err
	}
	return agent.InspectSessionHealth(path, agent.HealthInspectOptions{WindowTokens: a.selfHealWindowTokens()}), nil
}

// RepairSessionFor is the GUI's manual repair entry (修复面板的执行按钮 and
// the doctor-style debugging helper both land here). With the switch off it
// runs the check only and reports selfheal_disabled without touching data —
// the acceptance's off posture (只提示不改数据).
func (a *App) RepairSessionFor(path string, promoteHead, hydrate, diet bool) (agent.SelfHealReport, error) {
	path, err := a.resolveSessionPathForHeal(path)
	if err != nil {
		return agent.SelfHealReport{}, err
	}
	if !a.sessionSelfHealEnabled() {
		report := agent.InspectSessionHealth(path, agent.HealthInspectOptions{WindowTokens: a.selfHealWindowTokens()})
		return agent.SelfHealReport{Path: path, BeforeAfter: report.Issues, Healthy: report.Healthy}, nil
	}
	report, err := agent.SelfHealSession(path, agent.SelfHealOptions{
		PromoteHead: promoteHead, Hydrate: hydrate, Diet: diet,
		WindowTokens: a.selfHealWindowTokens(),
	})
	if err == nil && report.Repaired {
		a.emitProjectTreeChangedForSessionDirs(filepath.Dir(path))
	}
	// 任务 1116 件 1：hydrate=done 而 diet 未跑、复检仍超窗 ⇒ 显式 GUI 告警。
	// 不允许「修复完了」的假象：用户跑修复反而拿到 33.7MB 超窗会话且毫不知情
	// （新9 现场）。告警同时落 repairlog（agent 层已写），这里补 GUI 侧。
	if err == nil && report.Warning != nil {
		notice := event.Event{
			Kind:     event.Notice,
			Level:    event.LevelWarn,
			Audience: event.NoticeAudienceOperator,
			Code:     event.NoticeCodeSessionRepairStillOverWindow,
			Text:     agent.SelfHealStillOverWindowNoticeText,
			Detail:   report.Warning.Detail,
		}
		if a != nil && a.ctx != nil {
			a.runtimeEvents.Emit(a.ctx, "agent:event", notice)
		}
	}
	return report, err
}

// ListSessionRepairRecordsFor exposes the repair log to the health panel.
func (a *App) ListSessionRepairRecordsFor(path string) ([]agent.RepairRecord, error) {
	path, err := a.resolveSessionPathForHeal(path)
	if err != nil {
		return nil, err
	}
	records, err := agent.ListSessionRepairRecordsFor(path)
	if err != nil {
		return nil, err
	}
	// 任务 1039r2：无修复日志是常态（agent 层返回 nil, nil），nil 切片会序列
	// 化成 JSON null，前端展开区的 .length 读数渲染期崩溃（实测分区横幅报
	// "Cannot read properties of null (reading 'length')"）。空日志一律回空数组。
	if records == nil {
		records = []agent.RepairRecord{}
	}
	return records, nil
}

// ListSessionVersionGroups lists conversations whose v3 events log holds more
// than one live head, with the "更长且更新" suggestion marked. The listing
// itself stays cheap: meta sidecars carry HeadCount, so a full replay happens
// only for the groups the user actually expands (ListRecoveryChains does the
// per-conversation replay and the preview dialog rides the existing chain
// preview).
func (a *App) ListSessionVersionGroups() ([]SessionVersionGroupView, error) {
	groups := []SessionVersionGroupView{}
	for _, dir := range recoveryScanDirectories() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), store.SessionTranscriptSuffix) || strings.HasSuffix(e.Name(), store.SessionEventLogSuffix) || strings.HasSuffix(e.Name(), store.SessionRepairLogSuffix) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			// tl1415 点9: 版本面板只列「活的会话本体」。recovery 副本文件
			// (分支,不是本体)与已归档/已决议的版本(本体已归档)不再出现——
			// 前者是另一条主线在本文面板里的幻影行,后者的本体已进回收站,
			// 留着只会让用户对着一个不可恢复的入口点「切换/删除」。
			if agent.LooksLikeRecoveryFilename(path) {
				continue
			}
			meta, ok, err := agent.LoadBranchMeta(path)
			if err != nil || !ok || meta.HeadCount <= 1 {
				continue
			}
			if state := meta.EffectiveVersionState(); state == agent.VersionTrashed || state == agent.VersionResolved {
				continue
			}
			groups = append(groups, SessionVersionGroupView{
				MainPath:  path,
				MainLabel: recoveryDisplayName(path),
				Directory: dir,
				HeadCount: meta.HeadCount,
				Selected:  meta.HeadID,
			})
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].MainLabel < groups[j].MainLabel })
	return groups, nil
}

// ClearSessionMergeHistory resets a conversation's merge-era head mirror in the
// meta sidecar (head_id/head_count) back to the single-chain defaults.
//
// tl1415 点9: this mirror is what the version panel's listing reads
// (ListSessionVersionGroups), and since tl1280 retired the schema-2 replay
// nothing maintains it — a conversation whose branches were all merged away
// kept showing a stale "N 版本" badge with nothing behind it. Clearing is a
// bookkeeping reset only: the transcript, its event log and every copy on disk
// are untouched, and the panel's live readings (ListRecoveryChains) come from a
// content scan that never looked at this field in the first place.
func (a *App) ClearSessionMergeHistory(mainPath string) error {
	mainPath = strings.TrimSpace(mainPath)
	if mainPath == "" {
		return fmt.Errorf("no session path given")
	}
	if _, _, err := a.sessionDirForPath(mainPath); err != nil {
		return friendlySessionFileError(err)
	}
	if resolved, ok := resolveTranscriptSibling(mainPath); ok {
		mainPath = resolved
	}
	if err := agent.UpdateBranchMeta(mainPath, true, func(meta *agent.BranchMeta) error {
		meta.HeadID = ""
		meta.HeadCount = 1
		return nil
	}); err != nil {
		return friendlySessionFileError(err)
	}
	a.invalidatePromptHistoryCache()
	return nil
}

// sessionSelfHealEnabled reads the experimental switch live (nil = on).
func (a *App) sessionSelfHealEnabled() bool {
	cfg, err := config.LoadForRootReadOnly(a.activeWorkspaceRoot())
	if err != nil {
		return true
	}
	return cfg.SessionSelfHealEnabled()
}

// selfHealWindowTokens returns the window the overflow judgement runs
// against. The agent default (1M) matches the field incident; a per-model
// window rides the provider config and stays a follow-up.
func (a *App) selfHealWindowTokens() int {
	return 0
}

// resolveSessionPathForHeal validates the path the GUI handed over against
// the known session directories — the heal must never write outside them.
func (a *App) resolveSessionPathForHeal(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errSelfHealPathInvalid
	}
	if _, _, err := a.sessionDirForPath(path); err == nil {
		return path, nil
	}
	if resolved, ok := resolveTranscriptSibling(path); ok {
		if _, _, err := a.sessionDirForPath(resolved); err == nil {
			return resolved, nil
		}
	}
	return "", errSelfHealPathInvalid
}

func (a *App) handoffTabRecoveryLease(tab *WorkspaceTab, recoveryPath string) error {
	if tab == nil || tab.ReadOnly {
		return nil
	}
	transition, err := a.reserveSessionRuntimePath(tab, recoveryPath)
	if err != nil {
		return fmt.Errorf("acquire recovery session lease: %w", userFacingSessionLeaseError("", err))
	}
	oldLease, err := tabHandoffSessionLease(tab, recoveryPath)
	if err != nil {
		a.rollbackSessionRuntimePath(transition)
		slog.Warn("desktop: acquire recovery session lease", "path", recoveryPath, "err", err)
		reason := "lease_unavailable"
		if errors.Is(err, agent.ErrSessionLeaseHeld) {
			reason = "lease_held"
		}
		_ = agent.UpdateBranchMeta(recoveryPath, false, func(meta *agent.BranchMeta) error {
			meta.VersionKind = agent.VersionRecovery
			meta.VersionState = agent.VersionPending
			return nil
		})
		a.emitRuntimeEvent("session:recovery-failed", sessionRecoveryFailedEvent{
			Reason: reason, ConversationID: tab.TopicID, TopicID: tab.TopicID,
			RecoveryPath:  recoveryPath,
			WorkspaceRoot: tab.WorkspaceRoot,
			CanContinue:   false, RecoveryPending: true,
		})
		return fmt.Errorf("acquire recovery session lease: %w", userFacingSessionLeaseError("", err))
	}
	if err := bindTabWriteAuthority(tab, tab.Ctrl); err != nil {
		newLease := tabSwapSessionLease(tab, oldLease)
		_ = bindTabWriteAuthority(tab, tab.Ctrl)
		a.rollbackSessionRuntimePath(transition)
		if newLease != nil {
			newLease.Release()
		}
		return fmt.Errorf("bind recovery session authority: %w", err)
	}
	a.commitSessionRuntimePath(transition)
	if oldLease != nil {
		go oldLease.Release()
	}
	return nil
}

// handleTabSessionTransition moves a tab's lease and binds the unpublished
// target Session before its controller switches paths. The source controller
// remains fully usable when any acquisition or bind step fails.
func (a *App) handleTabSessionTransition(tab *WorkspaceTab) func(control.SessionTransitionInfo) error {
	return func(info control.SessionTransitionInfo) error {
		if tab == nil || tab.ReadOnly {
			return nil
		}
		if info.Reason == "fork" || info.Reason == "branch" {
			if err := copyPinnedContextState(info.OriginalPath, info.TargetPath); err != nil {
				return fmt.Errorf("copy pinned context to %s: %w", info.Reason, err)
			}
		}
		pinnedState, err := loadPinnedContextState(info.TargetPath)
		if err != nil {
			return fmt.Errorf("load target pinned context: %w", err)
		}
		transition, err := a.reserveSessionRuntimePath(tab, info.TargetPath)
		if err != nil {
			return fmt.Errorf("acquire target session lease: %w", userFacingSessionLeaseError("", err))
		}
		oldLease, err := tabHandoffSessionLease(tab, info.TargetPath)
		if err != nil {
			a.rollbackSessionRuntimePath(transition)
			return fmt.Errorf("acquire target session lease: %w", userFacingSessionLeaseError("", err))
		}
		tab.SessionLeaseMu.Lock()
		lease := tab.SessionLease
		tab.SessionLeaseMu.Unlock()
		if err := info.BindWriteAuthority(lease); err != nil {
			newLease := tabSwapSessionLease(tab, oldLease)
			a.rollbackSessionRuntimePath(transition)
			if newLease != nil {
				newLease.Release()
			}
			return fmt.Errorf("bind target session authority: %w", err)
		}
		a.mu.Lock()
		if tab.Removed || !a.runtimeOwnerLiveLocked(transition.runtime) || !a.commitSessionRuntimePathLocked(transition) {
			a.mu.Unlock()
			newLease := tabSwapSessionLease(tab, oldLease)
			a.rollbackSessionRuntimePath(transition)
			if newLease != nil {
				newLease.Release()
			}
			return fmt.Errorf("bind target session: tab runtime changed; retry")
		}
		tab.SessionPath = canonicalTabSessionPath(info.TargetPath)
		// Rotations initiated inside the controller (e.g. /extract's NewSession)
		// bypass the desktop ClearSession wrapper, so the tab-local generation
		// must bump here: the frontend watches it to re-hydrate the transcript
		// onto the rotated session instead of keeping the stale one.
		tab.SessionGeneration++
		if a.tabs[tab.ID] == tab {
			a.saveTabsLocked()
		}
		a.mu.Unlock()
		if oldLease != nil {
			go oldLease.Release()
		}
		info.OnCommit(func() {
			tab.SetPinnedFiles(pinnedState.Files)
			a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
		})
		a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(info.TargetPath))
		return nil
	}
}

// ResolveTakeoverDecision is the frontend's answer to an app:takeover-request
// prompt (task 36 Phase 1). A stale or duplicate answer returns false and
// changes nothing.
func (a *App) ResolveTakeoverDecision(marker string, accept bool) bool {
	return SubmitTakeoverDecision(strings.TrimSpace(marker), accept)
}

// registerRemoteWriteAuthorityHook observes serve's session-scope device
// lease (same process). held=true marks the session held and releases ONLY
// the tabs on that session so no local writer races the device; held=false
// clears the session (or, for a legacy device-wide release with an empty
// session, the whole set) and the next local message reacquires leases
// normally.
func (a *App) registerRemoteWriteAuthorityHook() {
	serve.SetRemoteWriteAuthorityHook(a.handleRemoteWriteAuthority)
}

// handleRemoteWriteAuthority is the hook body (its own method so tests can
// drive the exact production wiring without re-registering the seam).
func (a *App) handleRemoteWriteAuthority(deviceID string, held bool, session string) {
	remoteHeldSessionsMu.Lock()
	if held {
		if session != "" {
			remoteHeldSessions[agent.CanonicalSessionPath(session)] = true
		}
	} else if session == "" {
		// Legacy device-wide release: clear everything the device could
		// have held (conservative; matches the pre-tl1854 global flag).
		remoteHeldSessions = map[string]bool{}
	} else {
		delete(remoteHeldSessions, agent.CanonicalSessionPath(session))
	}
	remoteHeldSessionsMu.Unlock()
	slog.Info("desktop: remote write authority", "device", deviceID, "held", held, "session", session)
	if held {
		if session == "" {
			// No known session: with the global effect gone there is
			// nothing safe to release app-wide — a takeover that matters
			// always names its session (S5 non-goal: never resurrect the
			// all-tabs release).
			slog.Warn("desktop: remote write authority held without a session; no tab leases released", "device", deviceID)
		} else {
			a.releaseTabSessionLeasesForSession(session)
		}
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, "app:remote-write-authority", map[string]any{
		"device":  deviceID,
		"held":    held,
		"session": session,
	})
}

// releaseTabSessionLeasesForSession walks ONLY the tabs currently on the
// taken-over session (scope identical to yieldTabsToGatewayTakeover) and
// drops their session lease — tl1854 R5/S5 narrows releaseAllTabSessionLeases
// (which released every tab across all projects and cancelled any running
// turn app-wide). Leases on unaffected tabs stay; nothing persisted changes.
// Task 539 fuse (W3 same-disease path): this hook fires after the serve
// acquired — the turn is normally long gone — but if a tab still has live
// runtime work (residual T3 window, future callers), cancel it explicitly
// and tell the user instead of releasing under a running turn (its queued
// saves would Stale-reject as lost writes).
func (a *App) releaseTabSessionLeasesForSession(session string) {
	key := sessionRuntimeKey(session)
	if key == "" {
		return
	}
	a.mu.Lock()
	tabs := make([]*WorkspaceTab, 0, 2)
	for _, tab := range a.tabs {
		if tab != nil && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
			tabs = append(tabs, tab)
		}
	}
	a.mu.Unlock()
	for _, tab := range tabs {
		if tab.HasActiveRuntimeWork() && tab.Ctrl != nil {
			slog.Info("desktop: remote device holds write authority, cancelling active turn before lease release", "tab", tab.ID, "session", session)
			tab.Ctrl.Cancel()
			notifyTakeoverYield("forced", session, "远程设备已接管该会话，本地回合被中断")
		}
		tab.ReleaseSessionLeaseQuietly()
	}
}

// NewSession snapshots the current conversation and rotates to a fresh one.
func (a *App) NewSession() error {
	return a.NewSessionForTab("")
}

// NewSessionForTab snapshots and rotates the requested tab regardless of which
// tab becomes active while the Wails call is in flight.
func (a *App) NewSessionForTab(tabID string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	if err := a.ensureTabControllerWorkspace(tab); err != nil {
		return err
	}
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	// Serialize the session rotation with rebuilds, foreground admission, and
	// Pin/Unpin. The default-model rebuild starts only after these locks release.
	unlockRuntime := a.lockRuntimeMutation("new session")
	tab.TurnStartMu.Lock()
	released := false
	releaseAdmission := func() {
		if released {
			return
		}
		released = true
		tab.TurnStartMu.Unlock()
		unlockRuntime()
	}
	defer releaseAdmission()
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	// Tab is already blank — skip rotation, but still apply the configured
	// default. A reused empty tab otherwise keeps the previous session's
	// provider after a default-model change (#9080).
	if !controllerHasActiveRuntimeWork(ctrl) && !messagesHaveConversationContent(ctrl.History()) {
		if err := clearBlankSessionPinnedContext(tab, ctrl); err != nil {
			return err
		}
		a.persistTabSessionPath(tab, ctrl.SessionPath())
		releaseAdmission()
		return a.applyNewSessionDefaultModel(tab)
	}

	if err := ctrl.NewSession(); err != nil {
		return err
	}
	if path := ctrl.SessionPath(); path != "" {
		if err := savePinnedContextState(path, []string{}); err != nil {
			return fmt.Errorf("initialize empty pinned context for new session: %w", err)
		}
	}
	tab.SetPinnedFiles(nil)
	// The rotated session starts with zero spend: without this reset the tab
	// telemetry keeps the previous session's totals and the status bar 会话费用
	// silently turns into an all-sessions running total (#5850).
	tabResetTelemetry(tab, ctrl.SessionPath())
	// Mirror the controller: NewSession cleared the active goal, and the tab's
	// persisted copy must follow — otherwise the next rebuild/restart would
	// re-seed the old goal into the fresh session via SetGoal(tab.goal).
	a.clearTabGoal(tab)
	a.assignFreshSessionTopic(tab)
	a.persistTabSessionPath(tab, ctrl.SessionPath())
	a.invalidatePromptHistoryCache()
	a.emitProjectTreeChangedForSessionDirs(ctrl.SessionDir())
	releaseAdmission()
	return a.applyNewSessionDefaultModel(tab)
}

// ProbeSessionOccupancy reports whether sessionPath's lease would refuse a
// destructive operation right now, and the holder identity when it would.
// Unknown/empty paths answer not-busy: there is nothing to warn about.
func (a *App) ProbeSessionOccupancy(sessionPath string) SessionOccupancyInfo {
	return session.ProbeSessionOccupancy(sessionPath)
}

// GetSessionPurpose answers the sidebar hover and the edit dialog's initial
// value: the sidecar-registered duty for ONE session path.
func (a *App) GetSessionPurpose(sessionPath string) (string, error) {
	return session.GetSessionPurpose(sessionPath)
}

// SetSessionPurpose is the desktop half of the sidebar「编辑职责」dialog.
func (a *App) SetSessionPurpose(sessionPath, purpose string) error {
	return session.SetSessionPurpose(sessionPath, purpose)
}

func (a *App) handleTabSessionRecovered(tab *WorkspaceTab) func(control.SessionRecoveryInfo) error {
	return func(info control.SessionRecoveryInfo) error {
		if strings.TrimSpace(info.RecoveryPath) == "" {
			return nil
		}
		if err := copyPinnedContextState(info.OriginalPath, info.RecoveryPath); err != nil {
			return fmt.Errorf("copy pinned context to recovery session: %w", err)
		}
		pinnedState, err := loadPinnedContextState(info.RecoveryPath)
		if err != nil {
			return fmt.Errorf("load recovery pinned context: %w", err)
		}
		if err := a.handoffTabRecoveryLease(tab, info.RecoveryPath); err != nil {
			return err
		}
		meta := info.Meta
		scope := strings.TrimSpace(meta.Scope)
		if scope != "project" {
			scope = "global"
		}
		workspaceRoot := strings.TrimSpace(meta.WorkspaceRoot)
		if scope == "global" {
			workspaceRoot = ""
		}
		invalidateTopicSessionIndexForPath(info.RecoveryPath)
		a.mu.Lock()
		sinkGeneration := uint64(0)
		sink := (*tabEventSink)(nil)
		if tab != nil && !tab.Removed {
			oldKey := sessionRuntimeKey(info.OriginalPath)
			newKey := sessionRuntimeKey(info.RecoveryPath)
			if oldKey != "" && newKey != "" && a.detachedSessions[oldKey] == tab {
				delete(a.detachedSessions, oldKey)
				a.ensureDetachedSessionsLocked()
				a.detachedSessions[newKey] = tab
			}
			tab.SessionPath = canonicalTabSessionPath(info.RecoveryPath)
			// tl1403: the fork moves the controller onto a new session file while
			// the open tab keeps streaming against the old surface identity.
			// Bump the tab-local generation (same semantics as the rotation path
			// in handleTabSessionTransition) so the hydrate identity changes and
			// the "tab:meta" push below carries a strictly-advancing marker the
			// frontend can trust as a deliberate surface move. The sink is
			// rebound off-lock right after this block: wire events stamped with
			// the old generation would be dropped by the frontend generation
			// fence and the moved-to surface would go permanently quiet.
			tab.SessionGeneration++
			sinkGeneration = tab.SessionGeneration
			sink = tab.Sink
			if a.tabs[tab.ID] == tab {
				a.saveTabsLocked()
			}
		}
		a.mu.Unlock()
		if sink != nil {
			sink.SetSessionGeneration(sinkGeneration)
		}
		info.OnCommit(func() {
			if tab != nil {
				tab.SetPinnedFiles(pinnedState.Files)
				// tl1403: the open tab's surface follows the fork. The frontend
				// only re-hydrates onto the recovery path when the authoritative
				// meta reaches it — the "tab:meta" push is that channel (the
				// session:recovered event feeds the version catalog, not the
				// open tab). Runs at commit.publish(), i.e. after the controller
				// has installed the recovery path, so MetaForTab reports the
				// moved path.
				a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
			}
		})
		// The fork continues the same conversation, so its cost history moves
		// with it: re-key the in-memory telemetry from the original session to
		// the recovery path and persist the sidecar right away.
		if tab != nil && !tab.Removed {
			origKey := sessionRuntimeKey(info.OriginalPath)
			newKey := sessionRuntimeKey(info.RecoveryPath)
			carried := false
			if newKey != "" {
				tab.TelemMu.Lock()
				if tab.TelemetrySessionKey == origKey || tab.TelemetrySessionKey == "" {
					tab.TelemetrySessionKey = newKey
					carried = true
				}
				tab.TelemMu.Unlock()
			}
			if carried {
				_ = saveTelemetry(info.RecoveryPath+".telemetry.json", tabTelemetrySnapshotFor(tab))
			}
		}
		a.emitSessionRecoveredAndRefresh(sessionDirectoryForPath(info.RecoveryPath), sessionRecoveryEvent{
			ConversationID:    meta.TopicID,
			ActiveVersionID:   agent.BranchID(info.RecoveryPath),
			RecoveryVersionID: agent.BranchID(info.RecoveryPath),
			OriginalPath:      info.OriginalPath,
			RecoveryPath:      info.RecoveryPath,
			Scope:             scope,
			WorkspaceRoot:     workspaceRoot,
			TopicID:           meta.TopicID,
			TopicTitle:        meta.TopicTitle,
			RecoveryReason:    meta.RecoveryReason,
			RecoveryDigest:    meta.RecoveryDigest,
			RecoveryParentID:  string(meta.ParentID),
			Existing:          info.Existing,
			BaseRevision:      info.BaseRevision,
			DiskRevision:      info.DiskRevision,
			CanContinue:       true,
			RequiresChoice:    false,
		})
		a.invalidatePromptHistoryCache()
		return nil
	}
}

// tl1403: handleTabSessionPromoted is the promotion-side mirror of
// handleTabSessionRecovered. The fork moved the tab onto the recovery copy
// (lease, SessionPath, write authority, generation, frontend identity); the
// deferred promotion then moved the controller back onto the main file once
// the main file stayed quiet (tl1352). Without this handler the display face
// stays on the copy while every save lands on the main file — the
// 监测面/写入面 split behind the watchdog early-stop loop (fork→promote→fork,
// desktop.log 2026-11-05 13:55/13:59/14:10).
//
// The controller callback fires on the promotion's save-cycle goroutine; the
// lease handoff below takes the same locks as the fork-time handoff, which is
// proven safe from the same context (handleTabSessionRecovered).
func (a *App) handleTabSessionPromoted(tab *WorkspaceTab) func(control.SessionPromotionInfo) error {
	return func(info control.SessionPromotionInfo) error {
		mainPath := strings.TrimSpace(info.MainPath)
		copyPath := strings.TrimSpace(info.CopyPath)
		if mainPath == "" || copyPath == "" || tab == nil || tab.Removed {
			return nil
		}
		a.mu.RLock()
		current := a.tabs[tab.ID]
		ctrlPath := ""
		if tab.Ctrl != nil {
			ctrlPath = strings.TrimSpace(tab.Ctrl.SessionPath())
		}
		a.mu.RUnlock()
		if current != tab {
			return nil
		}
		if ctrlPath != "" && sessionRuntimeKey(ctrlPath) != sessionRuntimeKey(mainPath) {
			// The controller no longer lives on the promoted main path (another
			// conflict forked again before this notification ran). Keep the tab
			// where the writer actually is; the next fork/promotion round
			// notifies again.
			slog.Info("desktop: recovery promotion notification skipped; controller moved on",
				"tab", tab.ID, "main", mainPath, "ctrl", ctrlPath)
			return nil
		}
		if tab.SessionPath != "" && sessionRuntimeKey(tab.SessionPath) == sessionRuntimeKey(mainPath) {
			return nil // already following the main path; nothing to move
		}
		// Lease/write-authority handoff to the main path first — same order as
		// the fork handler, so the controller never saves with an authority that
		// does not cover its live path (the bind acquires the main lease and
		// re-issues the write generation from it).
		if err := a.handoffTabRecoveryLease(tab, mainPath); err != nil {
			// Fail-open for the surface move: the lease error is already logged
			// and surfaced as a recovery-failed event by the handoff itself.
			// Keeping the tab on the copy would leave the write-face split in
			// place, but blocking the notification entirely would hide the
			// promotion from the user forever.
			slog.Warn("desktop: recovery promotion lease handoff failed; moving the surface anyway",
				"tab", tab.ID, "main", mainPath, "err", err)
		}
		invalidateTopicSessionIndexForPath(mainPath)
		a.mu.Lock()
		generation := uint64(0)
		sink := (*tabEventSink)(nil)
		if tab != nil && !tab.Removed && a.tabs[tab.ID] == tab {
			oldKey := sessionRuntimeKey(copyPath)
			newKey := sessionRuntimeKey(mainPath)
			if oldKey != "" && newKey != "" && a.detachedSessions[oldKey] == tab {
				delete(a.detachedSessions, oldKey)
				a.ensureDetachedSessionsLocked()
				a.detachedSessions[newKey] = tab
			}
			tab.SessionPath = canonicalTabSessionPath(mainPath)
			// tl1403: same surface-move marker as the fork handler — the
			// hydrate identity changes and the pushed meta carries a strictly
			// advancing generation the frontend can trust. The sink rebind keeps
			// wire events inside the frontend's generation fence.
			tab.SessionGeneration++
			generation = tab.SessionGeneration
			sink = tab.Sink
			a.saveTabsLocked()
		}
		a.mu.Unlock()
		if sink != nil {
			sink.SetSessionGeneration(generation)
		}
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
		a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(mainPath))
		a.invalidatePromptHistoryCache()
		slog.Info("desktop: tab surface followed the recovery promotion back to the main session",
			"tab", tab.ID, "main", mainPath, "copy", copyPath)
		return nil
	}
}

func (a *App) newSessionRuntimeLocked(tab *WorkspaceTab, key string) *desktopSessionRuntime {
	if existing := a.runtimeBySessionKey[key]; key != "" && existing != nil && existing.Owner != tab {
		// A second tab may begin restoring the same persisted path before it
		// reaches claimSessionRuntime. Do not overwrite the first starting
		// placeholder; the later build will wait for and attach to it.
		key = ""
	}
	rt := &desktopSessionRuntime{
		ID:      newSessionRuntimeID("runtime"),
		Key:     key,
		Epoch:   newSessionRuntimeID("epoch"),
		Phase:   sessionRuntimeStarting,
		Owner:   tab,
		ReadyCh: make(chan struct{}),
	}
	if tab != nil && tab.Ctrl != nil && tab.Ready {
		rt.Phase = sessionRuntimeReady
		closeRuntimeReadyChannelLocked(rt)
	}
	if a.runtimeByID == nil {
		a.runtimeByID = map[string]*desktopSessionRuntime{}
	}
	if a.runtimeBySessionKey == nil {
		a.runtimeBySessionKey = map[string]*desktopSessionRuntime{}
	}
	a.runtimeByID[rt.ID] = rt
	if key != "" {
		a.runtimeBySessionKey[key] = rt
	}
	if tab != nil {
		tab.RuntimeID = rt.ID
		if tab.Sink != nil {
			tab.Sink.SetRuntimeEpoch(rt.Epoch)
		}
	}
	return rt
}

func (a *App) runtimeForTabLocked(tab *WorkspaceTab) *desktopSessionRuntime {
	if tab == nil || strings.TrimSpace(tab.RuntimeID) == "" {
		return nil
	}
	rt := a.runtimeByID[tab.RuntimeID]
	if rt == nil || rt.Owner != tab {
		return nil
	}
	return rt
}

// runtimeEpochForTabLocked returns the generation already transferred to tab.
// Callers use it when reattaching an existing runtime: the generation must be
// announced before that runtime replays any pending prompt.
func (a *App) runtimeEpochForTabLocked(tab *WorkspaceTab) string {
	if rt := a.runtimeForTabLocked(tab); rt != nil {
		return rt.Epoch
	}
	if tab != nil && tab.Sink != nil {
		return tab.Sink.RuntimeEpochSnapshot()
	}
	return ""
}

func (a *App) runtimeOwnerLiveLocked(rt *desktopSessionRuntime) bool {
	if rt == nil || rt.Owner == nil {
		return false
	}
	if a.tabs[rt.Owner.ID] == rt.Owner {
		return true
	}
	for _, detached := range a.detachedSessions {
		if detached == rt.Owner {
			return true
		}
	}
	return false
}

func (a *App) removeSessionRuntimeMappingsLocked(rt *desktopSessionRuntime) {
	if rt == nil {
		return
	}
	for key, candidate := range a.runtimeBySessionKey {
		if candidate == rt {
			delete(a.runtimeBySessionKey, key)
		}
	}
	delete(a.runtimeByID, rt.ID)
}

func (a *App) setSessionRuntimePhaseLocked(tab *WorkspaceTab, phase SessionRuntimePhase, err error) {
	if tab == nil {
		return
	}
	rt := a.runtimeForTabLocked(tab)
	if rt == nil {
		key := sessionRuntimeKey(tab.SessionPath)
		if existing := a.runtimeBySessionKey[key]; key != "" && existing != nil && existing.Owner != tab {
			return
		}
		rt = a.newSessionRuntimeLocked(tab, key)
	}
	rt.Phase = phase
	rt.Issue = sessionRuntimeIssueForError(err)
	rt.SuppressStartupRestore = false
	if phase == sessionRuntimeStarting {
		rt.Issue = nil
		if rt.ReadyCh == nil {
			rt.ReadyCh = make(chan struct{})
		}
	} else {
		closeRuntimeReadyChannelLocked(rt)
	}
	if tab.Sink != nil {
		tab.Sink.SetRuntimeEpoch(rt.Epoch)
	}
}

func (a *App) advanceSessionRuntimeEpochLocked(tab *WorkspaceTab) string {
	if tab == nil {
		return ""
	}
	rt := a.runtimeForTabLocked(tab)
	if rt == nil {
		rt = a.newSessionRuntimeLocked(tab, sessionRuntimeKey(tab.SessionPath))
	}
	rt.Epoch = newSessionRuntimeID("epoch")
	rt.Phase = sessionRuntimeReady
	rt.Issue = nil
	rt.SuppressStartupRestore = false
	closeRuntimeReadyChannelLocked(rt)
	if tab.Sink != nil {
		tab.Sink.SetRuntimeEpoch(rt.Epoch)
	}
	return rt.Epoch
}

func (a *App) sessionRuntimeViewLocked(tab *WorkspaceTab) SessionRuntimeView {
	if tab == nil {
		return SessionRuntimeView{Phase: sessionRuntimeStarting}
	}
	if rt := a.runtimeForTabLocked(tab); rt != nil {
		return SessionRuntimeView{
			Phase: rt.Phase,
			Epoch: rt.Epoch,
			Issue: cloneSessionRuntimeIssue(rt.Issue),
		}
	}
	view := SessionRuntimeView{Phase: sessionRuntimeStarting}
	switch {
	case tab.Ctrl != nil && tab.Ready:
		view.Phase = sessionRuntimeReady
	case tab.StartupErrLeaseHeld:
		view.Phase = sessionRuntimeLeaseBlocked
		view.Issue = sessionRuntimeIssueForError(&agent.SessionLeaseError{})
	case strings.TrimSpace(tab.StartupErr) != "":
		view.Phase = sessionRuntimeFailed
		view.Issue = &SessionRuntimeIssue{Code: "startup_failed", Message: tab.StartupErr}
	}
	return view
}

func (a *App) bindSessionRuntimeKeyLocked(tab *WorkspaceTab, path string) bool {
	if tab == nil {
		return false
	}
	key := sessionRuntimeKey(path)
	if key == "" {
		return true
	}
	if existing := a.runtimeBySessionKey[key]; existing != nil && existing.Owner != tab {
		return false
	}
	rt := a.runtimeForTabLocked(tab)
	if rt == nil {
		a.newSessionRuntimeLocked(tab, key)
		return true
	}
	if rt.Key != "" && rt.Key != key && a.runtimeBySessionKey[rt.Key] == rt {
		delete(a.runtimeBySessionKey, rt.Key)
	}
	rt.Key = key
	a.runtimeBySessionKey[key] = rt
	return true
}

func (a *App) reserveSessionRuntimePath(tab *WorkspaceTab, path string) (sessionRuntimePathTransition, error) {
	targetKey := sessionRuntimeKey(path)
	if tab == nil || targetKey == "" {
		return sessionRuntimePathTransition{}, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if existing := a.runtimeBySessionKey[targetKey]; existing != nil && existing.Owner != tab {
		return sessionRuntimePathTransition{}, fmt.Errorf("%w: local runtime already owns session", agent.ErrSessionLeaseHeld)
	}
	rt := a.runtimeForTabLocked(tab)
	if rt == nil {
		// A path transition must retain the source identity until commit. Using
		// targetKey here would make a failed first rebind forget the still-live
		// source controller and its lease.
		rt = a.newSessionRuntimeLocked(tab, sessionRuntimeKey(tabCurrentSessionPath(tab)))
	}
	transition := sessionRuntimePathTransition{
		runtime:       rt,
		owner:         tab,
		oldKey:        rt.Key,
		targetKey:     targetKey,
		expectedEpoch: rt.Epoch,
	}
	// Keep the old key mapped until the lease rebind succeeds. The target alias
	// prevents another local startup from claiming it during the off-lock file
	// operation.
	a.runtimeBySessionKey[targetKey] = rt
	return transition, nil
}

func (a *App) commitSessionRuntimePath(transition sessionRuntimePathTransition) {
	if transition.runtime == nil || transition.targetKey == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rt := transition.runtime
	if transition.oldKey != "" && transition.oldKey != transition.targetKey && a.runtimeBySessionKey[transition.oldKey] == rt {
		delete(a.runtimeBySessionKey, transition.oldKey)
	}
	rt.Key = transition.targetKey
	a.runtimeBySessionKey[transition.targetKey] = rt
}

// commitSessionRuntimePathLocked commits a previously reserved path only when
// the same runtime generation still owns both aliases. It lets controller
// swaps make the registry update part of their single App.Mu commit.
func (a *App) commitSessionRuntimePathLocked(transition sessionRuntimePathTransition) bool {
	if transition.runtime == nil || transition.targetKey == "" {
		return false
	}
	if !a.sessionRuntimePathTransitionValidLocked(transition) {
		return false
	}
	rt := transition.runtime
	if transition.oldKey != "" && transition.oldKey != transition.targetKey && a.runtimeBySessionKey[transition.oldKey] == rt {
		delete(a.runtimeBySessionKey, transition.oldKey)
	}
	rt.Key = transition.targetKey
	a.runtimeBySessionKey[transition.targetKey] = rt
	return true
}

func (a *App) sessionRuntimePathTransitionValidLocked(transition sessionRuntimePathTransition) bool {
	if transition.runtime == nil || transition.targetKey == "" {
		return false
	}
	rt := transition.runtime
	if a.runtimeByID[rt.ID] != rt ||
		rt.Owner != transition.owner ||
		rt.Epoch != transition.expectedEpoch ||
		(rt.Key != transition.oldKey && rt.Key != transition.targetKey) ||
		a.runtimeBySessionKey[transition.targetKey] != rt {
		return false
	}
	return true
}

func (a *App) rollbackSessionRuntimePath(transition sessionRuntimePathTransition) {
	if transition.runtime == nil || transition.targetKey == "" || transition.targetKey == transition.oldKey {
		return
	}
	a.mu.Lock()
	if a.runtimeBySessionKey[transition.targetKey] == transition.runtime {
		delete(a.runtimeBySessionKey, transition.targetKey)
	}
	a.mu.Unlock()
}

// claimSessionRuntime reserves path for tab, or waits for/attaches the existing
// local runtime. The caller owns its not-yet-published candidate controller; a
// true return means that candidate must be closed because tab now uses the
// already registered runtime.
func (a *App) claimSessionRuntime(tab *WorkspaceTab, path string, ctx context.Context) bool {
	key := sessionRuntimeKey(path)
	if tab == nil || key == "" {
		return false
	}
	for {
		a.mu.Lock()
		if tab.Removed || a.tabs[tab.ID] != tab {
			a.mu.Unlock()
			return false
		}
		rt := a.runtimeBySessionKey[key]
		if rt != nil && !a.runtimeOwnerLiveLocked(rt) {
			a.removeSessionRuntimeMappingsLocked(rt)
			rt = nil
		}
		switch {
		case rt == nil:
			// Detached runtimes created before the admission registry was
			// populated are a compatibility edge. Attach them before claiming
			// the key so applyRuntimeTab can publish one authoritative runtime
			// instead of leaving behind an unused placeholder.
			if detached := a.detachedSessions[key]; detached != nil && detached.Ctrl != nil {
				a.mu.Unlock()
				return a.attachExistingSessionRuntime(tab, path, a.ctx)
			}
			a.bindSessionRuntimeKeyLocked(tab, path)
			a.mu.Unlock()
			return false
		case rt.Owner == tab:
			a.mu.Unlock()
			// The target may own the starting placeholder while a legacy
			// visible/detached runtime for the same session predates the
			// registry. Let attachExistingSessionRuntime adopt that usable
			// controller; otherwise this remains the owner build.
			return a.attachExistingSessionRuntime(tab, path, a.ctx)
		case rt.Phase == sessionRuntimeStarting && rt.ReadyCh != nil:
			wait := rt.ReadyCh
			a.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return false
			case <-time.After(250 * time.Millisecond):
				// Re-check owner liveness even when a superseded build exited
				// before publishing a terminal phase.
				continue
			}
		default:
			a.mu.Unlock()
			return a.attachExistingSessionRuntime(tab, path, a.ctx)
		}
	}
}

func (a *App) releaseSessionRuntimeLocked(tab *WorkspaceTab) {
	rt := a.runtimeForTabLocked(tab)
	if rt == nil {
		if tab != nil {
			tab.RuntimeID = ""
		}
		return
	}
	rt.Phase = sessionRuntimeClosing
	closeRuntimeReadyChannelLocked(rt)
	a.removeSessionRuntimeMappingsLocked(rt)
	if tab != nil {
		tab.RuntimeID = ""
	}
}

// sessionParentLive reports whether a desktop tab or detached runtime in this
// process currently owns, or is still building, the requested session. It is
// intentionally checked before stale-subagent cleanup probes the durable lease:
// a starting tab has published SessionPath but may not have bound that lease yet.
func (a *App) sessionParentLive(sessionPath string) bool {
	return a.sessionParentLiveForBuild(sessionPath, nil)
}

// subagentParentProbeForBuild excludes an initial build's own unbound tab: that
// build can safely repair its crash leftovers before it binds the session lease.
// Other live tabs remain protected from the sweep.
func (a *App) subagentParentProbeForBuild(building *WorkspaceTab) func(string) bool {
	return func(sessionPath string) bool {
		return a.sessionParentLiveForBuild(sessionPath, building)
	}
}

func (a *App) sessionParentLiveForBuild(sessionPath string, building *WorkspaceTab) bool {
	key := sessionRuntimeKey(sessionPath)
	if a == nil || key == "" {
		return false
	}

	a.mu.RLock()
	defer a.mu.RUnlock()
	if rt := a.runtimeBySessionKey[key]; rt != nil && a.runtimeOwnerLiveLocked(rt) &&
		!(rt.Owner == building && building.Ctrl == nil) {
		return true
	}
	liveTab := func(tab *WorkspaceTab) bool {
		if tab == nil {
			return false
		}
		if tab == building && tab.Ctrl == nil {
			return false
		}
		if sessionRuntimeKey(tab.SessionPath) == key {
			return true
		}
		return tab.Ctrl != nil && sessionRuntimeKey(tab.Ctrl.SessionPath()) == key
	}
	for _, tab := range a.tabs {
		if liveTab(tab) {
			return true
		}
	}
	for _, tab := range a.detachedSessions {
		if liveTab(tab) {
			return true
		}
	}
	return false
}

// sessionStorageBootMode returns the conversation-store mode this process
// started with. It is captured on first use — the first settings read after
// startup — and never changes afterwards, so the settings view can tell a
// configured mode apart from the mode the running process actually uses.
func (a *App) sessionStorageBootMode(current string) string {
	if a == nil {
		return current
	}
	a.SessionStorageModeMu.Lock()
	defer a.SessionStorageModeMu.Unlock()
	if !a.SessionStorageBootSet {
		a.SessionStorageBootValue = current
		a.SessionStorageBootSet = true
	}
	return a.SessionStorageBootValue
}

// setSessionStorageMode validates and persists a mode change, then records it in
// the audit log. It returns the mode that was configured before the call and the
// normalized mode now stored. Validation refuses an upgrade that would skip the
// dual-write stages (task 155: every session must be mirrored at least once
// before the read side trusts v4).
func (a *App) setSessionStorageMode(mode string) (string, string, error) {
	normalized, ok := config.NormalizeSessionStorageMode(mode)
	if !ok {
		return "", "", fmt.Errorf("session storage: %q is not a mode (use %s)",
			mode, strings.Join(config.SessionStorageModes, ", "))
	}
	unlock := config.LockUserConfigEdits()
	defer unlock()
	cfg, path, err := a.loadDesktopUserConfigForEdit()
	if err != nil {
		return "", "", err
	}
	previous := config.SessionStorageMode(cfg)
	if err := config.ValidateSessionStorageTransition(previous, normalized, config.SessionStorageHistoryModes()); err != nil {
		return previous, normalized, err
	}
	if err := cfg.SetSessionStorage(normalized); err != nil {
		return previous, normalized, err
	}
	if err := cfg.SaveTo(path); err != nil {
		return previous, normalized, err
	}
	if previous == normalized {
		return previous, normalized, nil
	}
	// Audit every switch (time/from/to/restart) together with the pre-switch
	// inventory of both stores, so a rollback can be checked against what the
	// switch started from. Telemetry never fails the settings write.
	snapshot := config.SessionStorageSnapshot()
	if err := config.AppendSessionStorageChange(config.SessionStorageChange{
		From:    previous,
		To:      normalized,
		Source:  "settings-ui",
		Restart: config.SessionStorageNeedsRestart(previous, normalized),
		V3Count: snapshot.V3Count,
		V3Bytes: snapshot.V3Bytes,
		V4Count: snapshot.V4Count,
		V4Bytes: snapshot.V4Bytes,
	}); err != nil {
		slog.Warn("desktop: session storage audit write failed", "err", err)
	}
	return previous, normalized, nil
}

// applySessionStorageReadSide points every live controller's v4 bridge at the
// configured read side. Only the read dimension can move under a running
// process: modes 2 and 3 write the same pair and differ in which copy history
// prefers, and each read consults the flag.
func (a *App) applySessionStorageReadSide(mode string) {
	if a == nil {
		return
	}
	readsV4 := config.SessionV4ReadsEnabledForMode(mode)
	a.mu.Lock()
	tabs := make([]*WorkspaceTab, 0, len(a.tabs)+len(a.detachedSessions))
	for _, tab := range a.tabs {
		tabs = append(tabs, tab)
	}
	for _, tab := range a.detachedSessions {
		tabs = append(tabs, tab)
	}
	a.mu.Unlock()
	for _, tab := range tabs {
		if tab == nil {
			continue
		}
		ctrl, ok := a.controllerForTab(tab).(*control.Controller)
		if !ok || ctrl == nil {
			continue
		}
		if bridge := ctrl.SessionV4(); bridge != nil {
			bridge.SetReadsV4(readsV4)
		}
	}
}

func (a *App) adoptSessionFromLocalServe(tabID, sessionPath string) {
	if a.adoptSessionFromLocalServeOnce(tabID, sessionPath) {
		return
	}
	// The announce can race a restart, token rotation, or transient discovery.
	// Retry once after backoff while the tab still shows the session; otherwise
	// the remote side can see the foreign lease but cannot reclaim it cleanly.
	time.AfterFunc(serveProbeBackoffWindow, func() {
		if tab := a.tabByID(tabID); tab != nil && !tab.ReadOnly &&
			strings.TrimSpace(tabCurrentSessionPath(tab)) == strings.TrimSpace(sessionPath) {
			a.adoptSessionFromLocalServeOnce(tabID, sessionPath)
		}
	})
}

// adoptSessionFromLocalServeOnce 委托包内协议体（原 App 方法体整迁
// session.AdoptSessionFromLocalServeOnce；栅栏 begin/commit 经 host 回调回壳）。
func (a *App) adoptSessionFromLocalServeOnce(tabID, sessionPath string) bool {
	return session.AdoptSessionFromLocalServeOnce(a.takeoverHost(), a.takeover, tabID, sessionPath)
}

func (a *App) beginTakeoverAdopt(tabID, sessionPath, key string) (takeoverAdoptFence, bool) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	fence := takeoverAdoptFence{Tab: tab}
	valid := tab != nil && !tab.ReadOnly && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key && tab.Sink != nil
	if valid {
		fence.Sink = tab.Sink
		fence.Epoch = a.runtimeEpochForTabLocked(tab)
	}
	a.mu.RUnlock()
	if !valid {
		return takeoverAdoptFence{}, false
	}
	return a.takeover.BeginAdoptReservation(key, fence)
}

// commitTakeoverAdopt publishes an adoption only while the initiating tab,
// runtime epoch, session path, sink, and adoption revision are all current.
// runtimeRebuildMu closes the final validation-to-attach gap against session
// switches; an older overlapping /adopt response loses to the latest revision.
// （原注释随走；注册表半段=session.CommitAdoptPublish）
func (a *App) commitTakeoverAdopt(fence takeoverAdoptFence, key, tabID, sessionPath string, record takeoverServeRecord, client *http.Client, grant takeoverGrant) bool {
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	valid := tab != nil && tab == fence.Tab && !tab.ReadOnly && tab.Sink == fence.Sink &&
		a.runtimeEpochForTabLocked(tab) == fence.Epoch && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key
	a.mu.RUnlock()
	if !valid {
		return false
	}
	return session.CommitAdoptPublish(a.takeover, a.takeoverHost(), fence, key, tabID, sessionPath, record, client, grant)
}

func (a *App) takeoverTabState(tab *WorkspaceTab) takeoverTabState {
	if a == nil || tab == nil {
		return takeoverTabUnavailable
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.takeoverTabStateLocked(tab)
}

func (a *App) takeoverTabStateAt(tab *WorkspaceTab, epoch, path string) takeoverTabState {
	if a == nil || tab == nil {
		return takeoverTabUnavailable
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.runtimeEpochForTabLocked(tab) != epoch || sessionRuntimeKey(tabCurrentSessionPath(tab)) != sessionRuntimeKey(path) {
		return takeoverTabUnavailable
	}
	return a.takeoverTabStateLocked(tab)
}

// takeoverTabStateLocked 三态谓词：registered=「tab 仍在注册表」在本壳锁契约内
// 装配（调用方须已持 a.mu——原 Locked 契约随符号走），判定本体迁包。
func (a *App) takeoverTabStateLocked(tab *WorkspaceTab) takeoverTabState {
	return session.TakeoverTabStateOf(tab, a.tabs[tab.ID] == tab)
}

func (a *App) markLocalTakeoverSpectator(tab *WorkspaceTab) {
	if a == nil || tab == nil {
		return
	}
	marked := false
	a.mu.Lock()
	if a.tabs[tab.ID] == tab && !tab.Removed {
		tab.ReadOnly = true
		tab.Takeover.Spectator = true
		a.saveTabsLocked()
		marked = true
	}
	a.mu.Unlock()
	if marked {
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: a.MetaForTab(tab.ID)})
	}
}

func (a *App) failLocalSpectatorTakeover(
	key string,
	lease *agent.SessionLease,
	record takeoverServeRecord,
	client *http.Client,
	grant takeoverGrant,
	cause error,
) error {
	if lease == nil {
		return cause
	}
	if mirror := a.takeoverMirrorForKey(key); mirror != nil {
		mirror.ReturnLeaseAfterFailedTakeover(lease)
		return cause
	}
	if err := lease.ReleaseForHandoff(grant.SourceWriterID, grant.ReturnHandoffID); err != nil {
		lease.Release()
		return fmt.Errorf("%w (return reclaimed lease: %w)", cause, err)
	}
	a.endFailedTakeover(record, client, grant)
	return cause
}

// promoteLocalTakeoverSpectator completes the A -> B -> A handoff. The old
// read-only controller stays published until a freshly loaded replacement is
// fully built and authorized, so any failure leaves a usable spectator rather
// than a half-promoted writer.
//
// The caller holds runtimeRebuildMu and has already received grant from Serve.
// （原注释随走；体留 main=runtime 重建事务编排，takeover 域触点经壳）
func (a *App) promoteLocalTakeoverSpectator(
	tab *WorkspaceTab,
	path, sourceEpoch string,
	record takeoverServeRecord,
	client *http.Client,
	grant takeoverGrant,
) error {
	a.runtimeAdmissionMu.Lock()
	defer a.runtimeAdmissionMu.Unlock()
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()

	a.mu.RLock()
	valid := a.tabs[tab.ID] == tab && !tab.Removed && tab.Ctrl != nil && tab.ReadOnly && tab.Takeover.Spectator &&
		a.runtimeEpochForTabLocked(tab) == sourceEpoch &&
		sessionRuntimeKey(tabCurrentSessionPath(tab)) == sessionRuntimeKey(path)
	source := snapshotTabRuntimeLocked(tab)
	a.mu.RUnlock()
	if !valid || tab.SessionLeaseRuntimeKey() != "" || controllerHasActiveRuntimeWork(source.Ctrl) {
		a.endFailedTakeover(record, client, grant)
		return fmt.Errorf("tab changed while reclaiming the session; retry")
	}

	lease, err := agent.TryAcquireSessionLeaseWithHandoff(path, grant.SourceWriterID, grant.HandoffID)
	if err != nil {
		a.endFailedTakeover(record, client, grant)
		return userFacingSessionLeaseError("", err)
	}
	key := sessionRuntimeKey(path)
	a.registerTakeoverMirror(key, tab.ID, path, record, client, grant)

	// Reload only after targeted acquisition: Serve may have appended the last
	// remote turn immediately before publishing the handoff reservation.
	loaded, err := loadResumableSession(path)
	if err != nil {
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("reload reclaimed session: %w", err))
	}
	var candidate *sessionRebindCandidate
	if build := takeoverBuildLocalSpectatorCandidateForTest; build != nil {
		candidate, err = build(a, tab, source, path, loaded)
	} else {
		candidate, err = a.buildSessionRebindCandidate(tab, source, path, loaded, loadTabSessionProfile(path), false)
	}
	if err != nil {
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("rebuild reclaimed session: %w", err))
	}
	committed := false
	defer func() {
		if !committed {
			candidate.close()
		}
	}()
	desiredRuntime := source.NormalizedRuntime()
	configureControllerRuntime(candidate.ctrl, source.Ctrl, desiredRuntime)
	restoredRuntime, err := normalizeRestoredControllerRuntime(candidate.ctrl, desiredRuntime)
	if err != nil {
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("restore reclaimed runtime: %w", err))
	}
	candidate.runtime = restoredRuntime

	a.mu.Lock()
	valid = a.tabs[tab.ID] == tab && !tab.Removed && tab.Ctrl == source.Ctrl && tab.ReadOnly && tab.Takeover.Spectator &&
		a.runtimeEpochForTabLocked(tab) == sourceEpoch &&
		sessionRuntimeKey(tabCurrentSessionPath(tab)) == key
	if !valid || tab.SessionLeaseRuntimeKey() != "" {
		a.mu.Unlock()
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("tab changed while reclaiming the session; retry"))
	}
	if err := bindCandidateWriteAuthority(candidate.ctrl, lease); err != nil {
		a.mu.Unlock()
		return a.failLocalSpectatorTakeover(key, lease, record, client, grant, fmt.Errorf("bind reclaimed session authority: %w", err))
	}
	oldCtrl, oldSink := tab.Ctrl, tab.Sink
	tabAdoptSessionLease(tab, lease)
	tab.Ctrl = candidate.ctrl
	tab.Sink = candidate.sink
	tab.SessionPath = path
	tab.Model = candidate.model
	tab.Label = candidate.ctrl.Label()
	applyNormalizedRuntimeToTabLocked(tab, candidate.runtime)
	tab.Takeover.Spectator = false
	tab.Ready = true
	clearTabStartupError(tab)
	tab.ActivityStatus = ""
	tab.ReplaceTelemetry(candidate.telemetry, key)
	if tab.Sink != nil {
		sinkRebind(tab.Sink, tab.ID, newHostApp(a), tab.SessionGeneration)
		tab.Sink.SetContext(a.ctx)
	}
	a.supersedeTabBuildLocked(tab)
	newEpoch := a.advanceSessionRuntimeEpochLocked(tab)
	a.saveTabsLocked()
	candidate.ctrl = nil
	candidate.sink = nil
	committed = true
	a.mu.Unlock()

	// Reopen the terminal/input capability gate only after the replacement and
	// its write authority are visible as one committed runtime.
	a.setTabReadOnly(tab.ID, false)
	a.attachTakeoverMirror(tab.ID, path)
	if oldSink != nil {
		sinkRebind(oldSink, "", nil)
		oldSink.ClearContext()
	}
	if oldCtrl != nil {
		oldCtrl.Close()
	}
	a.persistTabSessionPath(tab, path)
	a.notifyTabRuntimeRebuiltAtEpoch(tab, newEpoch)
	a.emitReady(a.ctx, tab.ID)
	return nil
}

// agentTrashList assembles the trash entries the trash_list tool reports.
// It rides the SAME listing chain the Trash page renders (ListTrashedSessions
// → listTrashedSessionBuckets), so the agent's view of the trash cannot drift
// from the user's; hasTurn is probed from the bucket transcript itself with
// the same probe delete_session's impact uses.
func (a *App) agentTrashList() ([]agent.TrashEntry, error) {
	return session.AgentTrashEntriesFromMetas(a.ListTrashedSessions())
}

// agentTrashRestore restores one trashed session through the Trash page's own
// channel (RestoreSession → restoreSession): the destroy/open/cleanup-pending
// guards, the artifact conflict preflight, the topic-index/grouping heal and
// the tree-change broadcast all run — nothing about the restore is re-implemented
// here (task tl1710 件2; non-goal: no file-level bypass of the host).
func (a *App) agentTrashRestore(path string) error {
	return a.RestoreSession(path)
}

// authorizeTabReplacementLocked validates and binds a replacement before it
// is published. App.Mu must be held by the caller.
func (a *App) authorizeTabReplacementLocked(tab *WorkspaceTab, ctrl control.SessionAPI, action, authority string) error {
	if !a.ownsRuntimeTabLocked(tab) {
		return fmt.Errorf("tab %q changed while %s; retry", tab.ID, action)
	}
	if err := bindTabWriteAuthority(tab, ctrl); err != nil {
		return fmt.Errorf("bind %s session authority: %w", authority, err)
	}
	return nil
}

// restoreTabWriteAuthorityAfterStale is the tl 1201 self-heal: when a save
// fails because the bound write authority went stale, re-bind a fresh
// generation instead of retrying the same dead authority (the 2026-10-27
// 17:01-17:03 storm: autosave five rounds all stale, submit dropped, close
// refused — nothing ever re-acquired the lease). Two paths, tried in order:
//
//  1. The tab's lease object is still alive (released=false, lock held) —
//     re-issue a fresh generation from it. IssueAndBindWriteAuthority fails
//     closed when the object is a rotation leftover, so this can never mint
//     against a dead lease.
//  2. Acquire the lease fresh. A live holder anywhere — another tab, a
//     detached runtime, a foreign window — keeps the OS lock and fails the
//     acquire, so real cross-process mutual exclusion is never stolen (tl
//     1201 acceptance 4). A FREE lock (crashed holder's leftover, damaged
//     identity) is taken over, which is exactly the zombie-recovery path.
//
// Reports whether the authority is usable again; the caller retries the save
// either way and every remaining failure stays visible through the existing
// warn/report paths.
func (a *App) restoreTabWriteAuthorityAfterStale(tab *WorkspaceTab) bool {
	if tab == nil || tab.ReadOnly {
		return false
	}
	a.mu.RLock()
	ctrl := tab.Ctrl
	resident := !tab.Removed && a.tabs[tab.ID] == tab
	a.mu.RUnlock()
	if !resident || ctrl == nil {
		return false
	}
	concrete, ok := ctrl.(*control.Controller)
	if !ok || concrete == nil {
		return false
	}
	return a.repairTabWriteAuthority(tab, concrete)
}

// healCollabTargetWriteAuthority is the tl1311 delivery-pump reopen seam: a
// collab target reported no-longer-writable, so the same resource remount a
// manual tab reopen performs is driven here on the pump's behalf — across
// BOTH surfaces a live collab target can live in (the visible tab registry
// and the detached runtime registry, unlike the save-path heal above which
// only sees a.tabs). Read-only tabs and tabs without a live controller are
// declined; the caller (idle-turn bridge) then keeps the 579 three-strike
// classification for that failure.
func (a *App) healCollabTargetWriteAuthority(tabID string) bool {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return false
	}
	a.mu.RLock()
	tab := a.tabs[tabID]
	resident := tab != nil && !tab.Removed
	if tab == nil {
		for _, detached := range a.detachedSessions {
			if detached != nil && detached.ID == tabID {
				tab = detached
				resident = true
				break
			}
		}
	}
	var concrete *control.Controller
	if tab != nil && resident {
		concrete, _ = tab.Ctrl.(*control.Controller)
	}
	a.mu.RUnlock()
	if tab == nil || !resident || tab.ReadOnly || concrete == nil {
		return false
	}
	return a.repairTabWriteAuthority(tab, concrete)
}

// validateAndBindSessionRebindLocked performs the final identity check and
// authority bind as one publication admission. App.Mu must be held.
func (a *App) validateAndBindSessionRebindLocked(tab *WorkspaceTab, source tabRuntimeSnapshot, transition sessionRuntimePathTransition, candidate *sessionRebindCandidate, lease *agent.SessionLease) error {
	if tab.Removed ||
		a.tabs[tab.ID] != tab ||
		tab.Ctrl != source.Ctrl ||
		a.runtimeForTabLocked(tab) != transition.runtime ||
		!a.sessionRuntimePathTransitionValidLocked(transition) {
		return fmt.Errorf("tab runtime changed while switching sessions; retry")
	}
	if err := bindCandidateWriteAuthority(candidate.ctrl, lease); err != nil {
		return fmt.Errorf("resume session: bind write authority: %w", err)
	}
	return nil
}

// commitStartupWriteAuthorityLocked commits extension registration and write
// authority under the final publication lock. App.Mu must be held on entry;
// failure paths release it and retire the unpublished controller.
func (a *App) commitStartupWriteAuthorityLocked(tab *WorkspaceTab, ctrl control.SessionAPI, registration *sharedHostMCPRegistration, rootKey, acquiredLeaseKey string, wailsCtx context.Context) bool {
	if !registration.commit() {
		a.mu.Unlock()
		a.abandonSupersededBuild(tab, ctrl, rootKey, acquiredLeaseKey)
		a.scheduleDeferredStartupBuild(tab.ID)
		return false
	}
	if err := bindTabWriteAuthority(tab, ctrl); err != nil {
		_, save := a.markTabStartupFailureLocked(tab, err, suppressStartupRestore)
		a.mu.Unlock()
		a.writeTabsSaveRequest(save)
		a.abandonSupersededBuild(tab, ctrl, rootKey, acquiredLeaseKey)
		a.emitReady(wailsCtx, tab.ID)
		return false
	}
	return true
}

// publishBindingSnapshotLocked copies the current binding into a fresh
// snapshot and publishes it. Caller must hold a.Mu (read or write).
func (a *App) publishBindingSnapshotLocked() *appBindingSnapshot {
	snap := &appBindingSnapshot{at: time.Now()}
	if tab := a.activeTabLocked(); tab != nil {
		snap.activeTabID = tab.ID
		snap.tab = tab
		snap.ctrl = tab.Ctrl
		snap.root = strings.TrimSpace(tab.WorkspaceRoot)
		snap.present = true
	}
	a.bindingSnap.Store(snap)
	return snap
}

// bindingSnapshotNow returns the newest binding state without waiting on a.Mu.
// fresh=true: the TryRLock succeeded and the snapshot was refreshed from live
// state — byte-identical to the old RLock read. fresh=false: a writer holds or
// is queued on a.Mu (Go RWMutex writer priority); the last published snapshot
// answers instead and every stale answer is logged (tl1307 precondition ②).
func (a *App) bindingSnapshotNow() (*appBindingSnapshot, bool) {
	if a.mu.TryRLock() {
		snap := a.publishBindingSnapshotLocked()
		a.mu.RUnlock()
		return snap, true
	}
	snap := a.bindingSnap.Load()
	if snap == nil {
		// Bootstrap: a writer holds the lock and no reader ever published.
		// Publish the empty binding (no active tab) so callers get a stable
		// stale answer; the next uncontended read refreshes it.
		snap = &appBindingSnapshot{at: time.Now()}
		a.bindingSnap.CompareAndSwap(nil, snap)
	}
	slog.Warn("desktop: binding snapshot stale fallback (writer holds a.Mu; tl1500 刀①)",
		"age_ms", time.Since(snap.at).Milliseconds(),
		"active_tab", snap.activeTabID,
		"has_tab", snap.present)
	return snap, false
}

func (a *App) noticeForTab(tabID, text string) {
	tab := a.tabByID(tabID)
	if tab != nil && tab.Sink != nil {
		tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: text})
	}
}

func (a *App) warnForTab(tabID, text string) {
	tab := a.tabByID(tabID)
	if tab != nil && tab.Sink != nil {
		tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: text})
	}
}

// SaveChannelAttachment stores one pasted/screenshot image data URL under the
// global workspace .reasonix/attachments and returns the ABSOLUTE path — the
// channel message body references files by absolute path so receivers in any
// workspace can resolve them (the relative form only resolves against its
// owning workspace root, which channel members do not share).
func (a *App) SaveChannelAttachment(dataURL string) (string, error) {
	rel, err := control.SaveImageDataURLIn(globalWorkspaceRoot(), dataURL)
	if err != nil {
		return "", err
	}
	return filepath.Join(globalWorkspaceRoot(), filepath.FromSlash(rel)), nil
}

// SaveChannelClipboardImage reads the native OS clipboard image and stores it
// under the global workspace .reasonix/attachments (tl1465 D: the group-chat
// paste fallback chain — clipboard hints without file payload — previously
// anchored at the ACTIVE session workspace, so the chip previewed but the
// group message referenced a file outside the channel home). Same contract as
// SaveChannelAttachment: the ABSOLUTE path, ready to embed as @<path>.
func (a *App) SaveChannelClipboardImage() (string, error) {
	rel, err := control.SaveClipboardImageIn(globalWorkspaceRoot())
	if err != nil {
		return "", err
	}
	return filepath.Join(globalWorkspaceRoot(), filepath.FromSlash(rel)), nil
}

// ChannelAttachmentDataURL reads a channel attachment image back as a preview
// data URL. tl1421 probe discipline: the path must resolve INSIDE the channel
// attachment root (global workspace .reasonix/attachments); absolute paths are
// canonical (what the send chain embeds), the relative form is accepted as the
// storage primitive's native shape. Escapes are rejected, not widened.
// tl1465: message bodies reference attachments with the @-token grammar, and
// the renderer passes the token verbatim — normalize the leading @ away HERE,
// before any validation, so the containment check sees the bare path. The @
// strip is a prefix trim only; everything after it still has to clear the
// relative/containment/symlink gauntlet, so an "@.." escape gains nothing.
func (a *App) ChannelAttachmentDataURL(path string) (string, error) {
	root := globalWorkspaceRoot()
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", errChannelAttachmentEmpty
	}
	trimmed = strings.TrimPrefix(trimmed, "@")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return "", errChannelAttachmentEmpty
	}
	rel := trimmed
	if filepath.IsAbs(trimmed) {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			return "", err
		}
		absPath, err := filepath.Abs(trimmed)
		if err != nil {
			return "", err
		}
		if absPath != absRoot && !strings.HasPrefix(absPath, absRoot+string(filepath.Separator)) {
			return "", errChannelAttachmentOutside
		}
		rel, err = filepath.Rel(absRoot, absPath)
		if err != nil {
			return "", err
		}
	}
	return control.ImageDataURLIn(root, filepath.ToSlash(rel))
}

// startFeedbackBackfillLoop arms the periodic 兜底扫描 (task 1016 可靠性兜底②):
// notes whose md lacks the notified marker get their notification delivered and
// the marker stamped. Runs in the background, never blocks startup.
func (a *App) startFeedbackBackfillLoop(ctx context.Context) {
	procutil.GoSafe("feedbackBackfill", func() {
		ticker := time.NewTicker(feedbackBackfillInterval)
		defer ticker.Stop()
		mail := collab.NewFeedbackMailNotifier(globalWorkspaceRoot(), a.createCollabSession)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				res, err := mail.BackfillFeedbackNotifications(ctx)
				if err != nil {
					slog.Warn("feedback: backfill pass failed", "err", err)
				} else if res.Delivered > 0 || res.Errors > 0 {
					slog.Info("feedback: backfill pass", "delivered", res.Delivered, "errors", res.Errors)
				}
			}
		}
	}, a.panicSink)
}

// DismissTodoBatchForTab records a closed completed todo list on the session
// sidecar (and its parent/covering leaf) so the shelf stays hidden after an
// upgrade remounts the same conversation on a different path.
func (a *App) DismissTodoBatchForTab(tabID, batchKey string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		return a.workspaceNotReadyErr(nil)
	}
	sessionPath := strings.TrimSpace(tabCurrentSessionPath(tab))
	batchKey = strings.TrimSpace(batchKey)
	if sessionPath == "" || batchKey == "" {
		return nil
	}
	var firstErr error
	for _, path := range a.todoDismissalPersistPaths(sessionPath) {
		if err := agent.RecordDismissedTodoBatch(path, batchKey); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (a *App) todoDismissalReadPaths(sessionPath string) []string {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return nil
	}
	paths := []string{sessionPath}
	if parent := parentSessionPathForTodoDismissal(sessionPath); parent != "" {
		paths = append(paths, parent)
	}
	return uniqueExistingSessionPaths(paths)
}

func (a *App) todoDismissalPersistPaths(sessionPath string) []string {
	paths := a.todoDismissalReadPaths(sessionPath)
	if a != nil {
		if leaf := strings.TrimSpace(a.continuePathForOpen(sessionPath)); leaf != "" {
			paths = append(paths, leaf)
		}
	}
	return uniqueExistingSessionPaths(paths)
}

func (a *App) dismissedTodoBatchesForSession(sessionPath string) []string {
	var sets [][]string
	for _, path := range a.todoDismissalReadPaths(sessionPath) {
		sets = append(sets, agent.DismissedTodoBatches(path))
	}
	out := agent.MergeDismissedTodoBatches(sets...)
	if out == nil {
		return []string{}
	}
	return out
}
