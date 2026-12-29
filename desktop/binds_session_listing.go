package main

// binds_session_listing.go — session 域绑定卷·清单与回收站面（tl2011 D 批纯移动拆分，源 binds_session.go）。
// fork/summarize、ListSessions 系、trash 桶装配、restore/purge/rename、标题变更回调。
// 方法体逐字节搬运零变更；行数与归属见 tl2011 交付回执。

// binds_session.go — tl2065 binds 收拢卷2（session 域）。
// 28 根文件 153 方法物理收拢：字节级 cut&paste，零行为变更（session_shims.go 垫片件随件跳过）。
// 守卫核对：tl1208 豁免表 (文件,函数) 双键与本卷零交集；根 *.go glob 扫描面自动含新卷文件。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 153 方法，字节级搬运（cut&paste）。

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/sessioncatalog"
	"reasonix/internal/store"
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
			target.Scope, target.WorkspaceRoot = candidate.Scope, candidate.WorkspaceRoot
			break
		}
	}
	metas, err := a.listSessionsFromCatalog(catalog, target, active)
	if err != nil {
		return []SessionMeta{}
	}
	return metas
}

// The gateway supplies the exact catalog and scope it checked. Desktop
// callers keep their best-effort list and directory lookup above.
func (a *App) listSessionsFromCatalog(catalog *sessioncatalog.Catalog, target sessioncatalog.DirectoryTarget, active string) ([]SessionMeta, error) {
	dir := target.Path
	records, err := listCatalogSessionsForDirectory(a.bootContext(), catalog, target, dir)
	if err != nil {
		return nil, err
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
	return out, nil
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
