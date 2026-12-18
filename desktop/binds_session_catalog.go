package main

// binds_session_catalog.go — session 域绑定卷·目录重建与清理面（tl2011 D 批纯移动拆分，源 binds_session.go）。
// RebuildSessionCatalog、Clear/Cost、trash 后 topic 收敛、实体准入、events 清点/压缩、tabMetaAfterHeadSwitch。
// 方法体逐字节搬运零变更。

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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/sessioncatalog"
)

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
