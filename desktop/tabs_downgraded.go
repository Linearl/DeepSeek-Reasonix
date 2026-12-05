package main

// tabs_downgraded.go — tl2010e 降级函数收容（拍板① 纯类型包形态）。

// 原 WorkspaceTab/tabEventSink 域方法降级为普通函数（receiver 显式参数化），

// 域调用保持 main 直调；方法收口延 G 批。tabcore 类型经 tabcore.* 引用。

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/billing"
	"reasonix/internal/control"
	"reasonix/internal/event"
)

// ---- session_lease_handoff.go recv methods ----

// handoffSessionLease acquires path and publishes it on the tab without

// releasing the previous lease. Recovery callbacks use the returned lease to

// retire the old path only after the current authority-guarded save returns.

func tabHandoffSessionLease(t *tabcore.WorkspaceTab, path string) (*agent.SessionLease, error) {

	if t == nil || t.ReadOnly {

		return nil, nil

	}

	key := sessionRuntimeKey(path)

	if key == "" {

		return nil, nil

	}

	t.SessionLeaseMu.Lock()

	if t.SessionLease != nil && sessionRuntimeKey(t.SessionLease.Path()) == key {

		t.StoreSessionLeaseRuntimeKey(key)

		t.SessionLeaseMu.Unlock()

		return nil, nil

	}

	lease, err := agent.TryAcquireSessionLease(key)

	if err != nil {

		t.SessionLeaseMu.Unlock()

		return nil, err

	}

	if hook := tabcore.SessionLeaseAcquireHookForTest; hook != nil {

		hook()

	}

	old := t.SessionLease

	t.SessionLease = lease

	t.StoreSessionLeaseRuntimeKey(key)

	t.SessionLeaseMu.Unlock()

	tabStartTakeoverRequestWatcher(t, key)

	return old, nil

}

func tabSwapSessionLease(t *tabcore.WorkspaceTab, lease *agent.SessionLease) *agent.SessionLease {

	if t == nil {

		return lease

	}

	t.SessionLeaseMu.Lock()

	old := t.SessionLease

	t.SessionLease = lease

	key := ""

	if lease != nil {

		key = sessionRuntimeKey(lease.Path())

	}

	t.StoreSessionLeaseRuntimeKey(key)

	t.SessionLeaseMu.Unlock()

	if lease != nil {

		tabStartTakeoverRequestWatcher(t, key)

	} else {

		tabStopTakeoverRequestWatcher(t)

	}

	return old

}

// startTakeoverRequestWatcher polls for a remote takeover request marker

// (<session>.takeover-request, written by the serve takeover endpoint) while

// this tab holds the session lease. When a request arrives the tab prompts;

// on accept (or headless) the tab ENTERS THE YIELDING STATE (539 route A):

// the lease is kept, the running turn finishes, then the lease is released

// with a handoff reservation and the marker flips to the yielded ack. The

// tab never cancels the turn here — only a forced request does (T3).

func tabStartTakeoverRequestWatcher(t *tabcore.WorkspaceTab, path string) {

	if t == nil || t.TakeoverWatchStopCh != nil {

		return

	}

	stop := make(chan struct{})

	t.TakeoverWatchStopCh = stop

	go func() {

		marker := path[:len(path)-len(".jsonl")] + ".takeover-request"

		slog.Info("desktop: takeover watcher started", "path", path, "marker", marker)

		ticker := time.NewTicker(3 * time.Second)

		defer ticker.Stop()

		for {

			select {

			case <-stop:

				return

			case <-ticker.C:

				if _, err := os.Stat(marker); err != nil {

					continue

				}

				raw, rerr := os.ReadFile(marker)

				if rerr != nil {

					continue

				}

				state := agent.ParseTakeoverMarker(string(raw))

				switch state.Kind {

				case agent.TakeoverMarkerKindForced:

					// Remote forced takeover (GC's double-gated button) in the

					// direct-serve topology: no desktop prompt — cancel and

					// yield (T3). The machine cancels the running turn.

					slog.Info("desktop: forced takeover request detected, yielding without prompt", "marker", marker)

					beginSessionYieldToTakeover(t, path, marker, true)

					return

				case agent.TakeoverMarkerKindPending, agent.TakeoverMarkerKindYielded:

					// A takeover already in flight (the gateway gate accepted

					// it, or this very tab's yield machine published the ack):

					// never double-prompt.

					continue

				case agent.TakeoverMarkerKindRequest:

					if sessionYieldActiveForTab(t) {

						// Our own yield machine is about to rewrite this

						// marker to pending; don't race it with a prompt.

						continue

					}

				default:

					continue

				}

				from := state.TargetWriterID

				takeoverBridgeMu.Lock()

				sink := takeoverPromptSink

				takeoverBridgeMu.Unlock()

				if sink == nil {

					// Headless: no prompt, but the yield still honors the

					// running turn (539: headless skips the dialog, not the

					// wait).

					slog.Info("desktop: takeover request detected, yielding (no prompt sink)", "marker", marker)

					beginSessionYieldToTakeover(t, path, marker, false)

					return

				}

				slog.Info("desktop: takeover request detected, prompting user", "marker", marker, "from", from)

				reply := registerTakeoverPending(marker)

				sink(takeoverDecisionReq{Marker: marker, Path: path, From: from, Reply: reply})

				promptTimeout := takeoverPromptTimeoutForTest

				select {

				case accept := <-reply:

					unregisterTakeoverPending(marker)

					if !accept {

						slog.Info("desktop: takeover request rejected by user", "marker", marker)

						_ = os.Remove(marker)

						continue // tab keeps its lease; keep watching

					}

					beginSessionYieldToTakeover(t, path, marker, false)

					return

				case <-time.After(promptTimeout):

					// Serve's takeover poll waits T2 for a PENDING yield; a

					// never-answered prompt must resolve as a refusal so the

					// remote side is not strung along.

					unregisterTakeoverPending(marker)

					slog.Info("desktop: takeover prompt timed out, refusing", "marker", marker)

					_ = os.Remove(marker)

				case <-stop:

					unregisterTakeoverPending(marker)

					return

				}

			}

		}

	}()

}

func tabStopTakeoverRequestWatcher(t *tabcore.WorkspaceTab) {

	if t == nil || t.TakeoverWatchStopCh == nil {

		return

	}

	select {

	case <-t.TakeoverWatchStopCh:

	default:

		close(t.TakeoverWatchStopCh)

	}

	t.TakeoverWatchStopCh = nil

}

// releaseSessionLeaseQuietly drops this tab's lease without touching

// persisted ReadOnly and without detaching the tab's terminal.

func tabRetainLegacyPinnedFiles(t *tabcore.WorkspaceTab, files []string) {

	normalized, err := normalizePinnedContextFiles(files)

	if err != nil {

		normalized = []string{}

	}

	t.SetPinnedFilesState(normalized, files)

}

// PinFile updates the tab-local cache. Durable desktop mutations go through

// PinFileForTab so the session sidecar and controller change atomically.

func tabPinFile(t *tabcore.WorkspaceTab, relPath string) (PinnedFileInfo, error) {

	if t == nil {

		return PinnedFileInfo{}, errors.New("tab is nil")

	}

	clean, err := normalizePinnedRelPath(relPath)

	if err != nil {

		return PinnedFileInfo{}, err

	}

	files := t.GetPinnedFiles()

	if slices.Contains(files, clean) {

		build := buildPinnedContext(t.WorkspaceRoot, files)

		info, _ := pinnedInfoForPath(build.Infos, clean)

		return info, nil

	}

	if len(files) >= maxPinnedFileCount {

		return PinnedFileInfo{}, fmt.Errorf("at most %d files can be pinned", maxPinnedFileCount)

	}

	candidate := append(files, clean)

	candidate, err = normalizePinnedContextFiles(candidate)

	if err != nil {

		return PinnedFileInfo{}, err

	}

	build := buildPinnedContext(t.WorkspaceRoot, candidate)

	info, ok := pinnedInfoForPath(build.Infos, clean)

	if !ok {

		return PinnedFileInfo{}, errors.New("pinned file could not be inspected")

	}

	if info.Error != "" {

		return PinnedFileInfo{}, errors.New(info.Error)

	}

	t.SetPinnedFiles(candidate)

	return info, nil

}

func tabUnpinFile(t *tabcore.WorkspaceTab, relPath string) error {

	if t == nil {

		return errors.New("tab is nil")

	}

	clean, err := normalizePinnedRelPath(relPath)

	if err != nil {

		return err

	}

	files := t.GetPinnedFiles()

	next := make([]string, 0, len(files))

	for _, path := range files {

		if path != clean {

			next = append(next, path)

		}

	}

	t.SetPinnedFiles(next)

	return nil

}

func tabGetPinnedFilesInfo(t *tabcore.WorkspaceTab) []PinnedFileInfo {

	if t == nil {

		return []PinnedFileInfo{}

	}

	return buildPinnedContext(t.WorkspaceRoot, t.GetPinnedFiles()).Infos

}

func tabRecordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent string, messages []HistoryMessage) error {

	if strings.TrimSpace(sessionPath) == "" || strings.TrimSpace(userContent) == "" || len(messages) == 0 {

		return nil

	}

	key := filepath.Base(sessionPath)

	turn := plannerDisplayTurn{

		TurnID: strings.TrimSpace(turnID),

		UserHash: messageDisplayKey(userContent),

		Messages: cloneHistoryMessages(messages),
	}

	return updateSessionPlannerDisplays(dir, false, func(m sessionPlannerDisplayMap) bool {

		if turn.TurnID != "" {

			for i := range m[key] {

				if m[key][i].TurnID == turn.TurnID {

					m[key][i] = turn

					return true

				}

			}

		}

		m[key] = append(m[key], turn)

		return true

	})

}

// turnTraceSession 是一个会话的累计面：按 turnId 归并、按到达序成环

// （bounded window），快照幂等（不 drain——额外一次快照不丢记录）。

// workspaceGitBranchForMeta is the cached variant used by high-frequency UI

// metadata refreshes. It never waits for git on the caller path: stale branch

// metadata is less harmful than blocking tab activation or hydration. Workflows

// that need an immediate git read, such as WorkspaceChanges, should call

// workspaceGitBranch directly.

func tabWorkspaceGitBranchForMeta(base string) string {

	key := filepath.Clean(base)

	now := time.Now()

	workspaceGitBranchCache.Lock()

	if cached, ok := workspaceGitBranchCache.entries[key]; ok {

		branch := cached.branch

		if now.Before(cached.expires) || cached.refreshing {

			workspaceGitBranchCache.Unlock()

			return branch

		}

		cached.refreshing = true

		workspaceGitBranchCache.entries[key] = cached

		workspaceGitBranchCache.Unlock()

		go refreshWorkspaceGitBranchForMeta(key, base)

		return branch

	}

	workspaceGitBranchCache.entries[key] = workspaceGitBranchCacheEntry{

		expires: now.Add(workspaceGitBranchCacheTTL),

		refreshing: true,
	}

	workspaceGitBranchCache.Unlock()

	go refreshWorkspaceGitBranchForMeta(key, base)

	return ""

}

// ---- tl2010e 降级：TabMeta enrich（依赖 main git branch 缓存域）----

func enrichTabMeta(meta TabMeta) TabMeta {

	if meta.Active {

		meta.GitBranch = tabWorkspaceGitBranchForMeta(meta.WorkspaceRoot)

	}

	return meta

}

func enrichTabMetas(metas []TabMeta) []TabMeta {

	for i := range metas {

		if metas[i].Active {

			metas[i].GitBranch = tabWorkspaceGitBranchForMeta(metas[i].WorkspaceRoot)

		}

	}

	return metas

}

// ---- tl2010e B批：tabs.go 域方法降级（telemetry/lease/display 域函数直调）----

// ---- reverted (tl2010e converge) ----

func tabSinkFlushDisplay(s *tabcore.TabEventSink, turnID string, cancelRequested bool) bool {

	tab, ctrl := s.EventTabAndController()

	if tab == nil || ctrl == nil {

		return false

	}

	history := ctrl.History()

	keepExecutorDisplay := cancelRequested && (lastHistoryMessageIsUser(history) || hasPendingInterruptedRecovery(history))

	messages := tab.TakeDisplayTurn(keepExecutorDisplay)

	if len(messages) == 0 {

		acknowledgeProjectionForController(ctrl, turnID)

		return true

	}

	sessionPath := ctrl.SessionPath()

	if sessionPath == "" {

		return false

	}

	userContent := lastUserMessageContent(history)

	if strings.TrimSpace(userContent) == "" {

		return false

	}

	return persistOrEnqueueDisplayWrite(tab.DisplayBufferState(), &pendingDisplayWrite{

		Dir: controllerSessionDir(ctrl),

		SessionPath: sessionPath,

		UserContent: userContent,

		Messages: messages,

		Persist: func(dir, sessionPath, userContent string, messages []HistoryMessage) error {

			return tabRecordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent, messages)

		},

		OnPersisted: func() { acknowledgeProjectionForController(ctrl, turnID) },

		OnRetry: func() { observeProjectionRetryForController(ctrl) },
	})

}

func tabSinkRecordReadTelemetry(s *tabcore.TabEventSink, e event.Event) {

	tabID, app := s.Binding()

	if app == nil {

		return

	}

	tab := app.TabByEventSinkID(tabID)

	var ctrl control.SessionAPI

	if tab != nil {

		ctrl = tab.Ctrl

	}

	if tab == nil {

		return

	}

	turn := 0

	if ctrl != nil {

		turn = ctrl.Turn()

	}

	// Parse read_file args: {"path": "...", "offset": N, "limit": N}

	var args struct {
		Path string `json:"path"`

		Offset int `json:"offset"`

		Limit int `json:"limit"`
	}

	path := e.Tool.Args

	offset := 0

	limit := 0

	if err := json.Unmarshal([]byte(e.Tool.Args), &args); err == nil && args.Path != "" {

		path = args.Path

		offset = args.Offset

		limit = args.Limit

	}

	truncated := e.Tool.Truncated || strings.Contains(e.Tool.Output, "truncated") ||

		strings.Contains(e.Tool.Output, "File truncated")

	sp := ""

	if ctrl != nil {

		sp = ctrl.SessionPath()

	}

	if sp != "" {

		tabSyncTelemetryToSession(tab, sp)

	}

	tab.RecordReadFile(ReadFileRecord{

		Path: path,

		Turn: turn,

		Time: time.Now().UnixMilli(),

		Offset: offset,

		Limit: limit,

		Truncated: truncated,
	})

	if sp != "" {

		_ = saveTelemetry(sp+".telemetry.json", tabTelemetrySnapshotFor(tab))

	}

}

func tabSinkRecordTurnStarted(s *tabcore.TabEventSink) int64 {

	tab, sp := s.TelemetryTab()

	if tab == nil {

		return 0

	}

	if sp != "" {

		tabSyncTelemetryToSession(tab, sp)

	}

	startedAt := tab.RecordTurnStarted(time.Now().UnixMilli())

	if sp != "" {

		_ = saveTelemetry(sp+".telemetry.json", tabTelemetrySnapshotFor(tab))

	}

	return startedAt

}

func tabSinkRecordTurnDone(s *tabcore.TabEventSink) {

	tab, sp := s.TelemetryTab()

	if tab == nil {

		return

	}

	if sp != "" {

		tabSyncTelemetryToSession(tab, sp)

	}

	tab.RecordTurnDone(time.Now().UnixMilli())

	if sp != "" {

		_ = saveTelemetry(sp+".telemetry.json", tabTelemetrySnapshotFor(tab))

	}

}

func tabSinkRecordUsageTelemetry(s *tabcore.TabEventSink, e event.Event) {

	tab, sp := s.TelemetryTab()

	if tab == nil {

		return

	}

	if sp != "" {

		tabSyncTelemetryToSession(tab, sp)

	}

	tab.RecordUsage(e)

	if sp != "" {

		_ = saveTelemetry(sp+".telemetry.json", tabTelemetrySnapshotFor(tab))

	}

}

// ---- reverted (tl2010e converge) ----

// syncTelemetryToSession keys the in-memory telemetry to the runtime's current

// session. When the runtime rotated to a different session underneath the tab

// (typed /new routes through Controller.Submit and never reaches App.NewSession),

// the previous session's totals must not bleed into the new one: swap in the

// new session's persisted sidecar, or start from zero when none exists. The

// sidecar is rewritten on every recorded event, so a reload never loses more

// than the sub-second in-memory delta of an in-flight record.

func tabSyncTelemetryToSession(t *tabcore.WorkspaceTab, sessionPath string) {

	key := sessionRuntimeKey(sessionPath)

	if key == "" {

		return

	}

	t.TelemMu.Lock()

	same := t.TelemetrySessionKey == key

	t.TelemMu.Unlock()

	if same {

		return

	}

	// File I/O stays outside telemMu; re-check the key after reacquiring in

	// case a concurrent sync or reset re-keyed the tab first.

	snapshot := loadTelemetry(sessionPath + ".telemetry.json")

	t.TelemMu.Lock()

	if t.TelemetrySessionKey != key {

		t.ReadTelemetry = snapshot.ReadFiles

		t.UsageTelemetry = snapshot.Usage

		t.RuntimeCostDisplayCurrency = ""

		t.RuntimeCostQuote = nil

		t.RuntimeCostGeneration++

		t.TelemetrySessionKey = key

	}

	t.TelemMu.Unlock()

}

// ---- reverted (tl2010e converge) ----

func tabResetTelemetry(t *tabcore.WorkspaceTab, sessionPath string) {

	t.TelemMu.Lock()

	t.ReadTelemetry = nil

	t.UsageTelemetry = SessionUsageStats{}

	t.RuntimeCostDisplayCurrency = ""

	t.RuntimeCostQuote = nil

	t.RuntimeCostGeneration++

	t.TelemetrySessionKey = sessionRuntimeKey(sessionPath)

	t.TelemMu.Unlock()

}

// ---- reverted (tl2010e converge) ----

// releaseSessionLeaseForKey releases the tab's lease only when it is bound to

// key. Superseded builds clean up with this instead of releaseSessionLease:

// on a removed tab the keys match and the lease is released as before, but

// when a session rebind superseded the build, the rebind's replacement build

// holds a lease for a *different* session key (rebind early-returns on equal

// keys), and releasing that here would strip the live session's protection.

func tabReleaseSessionLeaseForKey(t *tabcore.WorkspaceTab, key string) {

	if t == nil || key == "" {

		return

	}

	t.SessionLeaseMu.Lock()

	lease := t.SessionLease

	if lease == nil || sessionRuntimeKey(lease.Path()) != key {

		t.SessionLeaseMu.Unlock()

		return

	}

	t.SessionLease = nil

	t.StoreSessionLeaseRuntimeKey("")

	t.SessionLeaseMu.Unlock()

	lease.Release()

}

// ---- reverted (tl2010e converge) ----

// adoptSessionLease installs lease as the tab's session lease, releasing any

// previously held lease unless it is the very same lease. A nil tab releases

// the lease immediately so ownership is never dropped on the floor.

func tabAdoptSessionLease(t *tabcore.WorkspaceTab, lease *agent.SessionLease) {

	if t == nil {

		if lease != nil {

			lease.Release()

		}

		return

	}

	t.SessionLeaseMu.Lock()

	old := t.SessionLease

	t.SessionLease = lease

	key := ""

	if lease != nil {

		key = sessionRuntimeKey(lease.Path())

	}

	t.StoreSessionLeaseRuntimeKey(key)

	t.SessionLeaseMu.Unlock()

	if lease != nil {

		tabStartTakeoverRequestWatcher(t, key)

	} else {

		tabStopTakeoverRequestWatcher(t)

	}

	if old != nil && old != lease {

		old.Release()

	}

}

// ---- reverted (tl2010e converge) ----

func tabEnsureSessionLease(t *tabcore.WorkspaceTab, path string) error {

	if t == nil || t.ReadOnly {

		return nil

	}

	key := sessionRuntimeKey(path)

	if key == "" {

		return nil

	}

	t.SessionLeaseMu.Lock()

	if t.SessionLease != nil && sessionRuntimeKey(t.SessionLease.Path()) == key {

		t.StoreSessionLeaseRuntimeKey(key)

		t.SessionLeaseMu.Unlock()

		return nil

	}

	lease, err := agent.TryAcquireSessionLease(key)

	if err != nil {

		t.SessionLeaseMu.Unlock()

		return err

	}

	// tl1392 boot re-acquire diagnosis: a REAL acquire here means this tab

	// just took the cross-process lock (a fresh bind — restore after restart,

	// session switch, failed-lease rebuild). Leases reconfirmed on the same

	// key never reach the acquire, so the line stays rare and greppable; it

	// pairs with the acp session/load line to answer "who re-locked this

	// session after the restart" from desktop.log alone.

	slog.Info("desktop: session lease acquired on tab bind",

		"session_base", filepath.Base(key))

	if hook := tabcore.SessionLeaseAcquireHookForTest; hook != nil {

		hook()

	}

	old := t.SessionLease

	t.SessionLease = lease

	t.StoreSessionLeaseRuntimeKey(key)

	t.SessionLeaseMu.Unlock()

	if old != nil {

		old.Release()

	}

	return nil

}

// ---- reverted (tl2010e converge) ----

func tabCurrentSessionPath(t *tabcore.WorkspaceTab) string {

	if t == nil {

		return ""

	}

	tabPath := strings.TrimSpace(t.SessionPath)

	// Recovery handoff is two-phase: the desktop callback acquires the new

	// lease and updates SessionPath before Controller commits its own path. The

	// lease-backed tab path is authoritative during that window; otherwise a

	// concurrent, newer tab-layout save can overwrite the recovery anchor with

	// the controller's old path. Outside a handoff, keep the controller-first

	// behavior so an unleased/stale tab field cannot mask the live runtime.

	if tabPath != "" && sessionRuntimeKey(tabPath) == t.SessionLeaseRuntimeKey() {

		return tabPath

	}

	if t.Ctrl != nil {

		if path := strings.TrimSpace(t.Ctrl.SessionPath()); path != "" {

			return path

		}

	}

	return tabPath

}

func tabTelemetrySnapshotFor(t *tabcore.WorkspaceTab) tabTelemetrySnapshot {

	t.TelemMu.Lock()

	defer t.TelemMu.Unlock()

	records := make([]ReadFileRecord, len(t.ReadTelemetry))

	copy(records, t.ReadTelemetry)

	usage := t.UsageTelemetry

	now := time.Now().UnixMilli()

	if len(t.UsageTelemetry.Sources) > 0 {

		usage.Sources = make(map[string]UsageSourceStats, len(t.UsageTelemetry.Sources))

		maps.Copy(usage.Sources, t.UsageTelemetry.Sources)

	}

	usage.FoldVolatileForSnapshot(now)

	// tl1979: turn 观测块（幂等快照，不消耗 hub 记录）。

	return tabTelemetrySnapshot{Version: 3, ReadFiles: records, Usage: usage, Trace: tabcore.AppTurnTraceHub.SnapshotForSession(tabCurrentSessionPath(t))}

}

// displayTelemetrySnapshot overlays the live wallet hint onto a copy used by

// UI reads. The persisted snapshot remains the occurrence-time/original view.

func tabDisplayTelemetrySnapshot(t *tabcore.WorkspaceTab) tabTelemetrySnapshot {

	snapshot := tabTelemetrySnapshotFor(t)

	t.TelemMu.Lock()

	quote := t.RuntimeCostQuote

	runtimeDisplay := t.RuntimeCostDisplayCurrency

	t.TelemMu.Unlock()

	if quote == nil {

		return snapshot

	}

	snapshot.Usage.SessionCostQuote = quote

	snapshot.Usage.SessionCostComplete = quote.Complete

	if quote.Selected != nil {

		snapshot.Usage.SessionCost = quote.Selected.Float64()

		snapshot.Usage.SessionCurrency = quote.LegacyCurrencyCode()

		snapshot.Usage.SessionCostUsd = snapshot.Usage.SessionCost

	} else {

		// tl1379: true anomalies keep the last-known amounts instead of wiping

		// them; SessionCostComplete=false drives the「不可估算」rendering.

		snapshot.Usage.SessionCostComplete = false

	}

	// tl1922 (Cost-B): rebind per-source stats on the display copy so wallet

	// hints keep Sources strictly consistent with the top-line session total

	// without mutating persisted telemetry.

	RebindSourcesFromLedger(&snapshot.Usage, runtimeDisplay)

	return snapshot

}

// ---- tl2010e B批续：sink/lease/startup 域方法降级 ----

// RecordSubagentLifecycle consumes content-free child lifecycle telemetry.

// ToolResult already carries the live card metadata; this side channel

// maintains the running foreground sub-agent registry (task 557 — the capsule

// badge counts foreground children from here) and contributes scrubbed

// status/error buckets to anonymous desktop diagnostics.

func tabSinkRecordSubagentLifecycle(app *App, tabID string, info event.SubagentLifecycleInfo) {
	if app == nil {
		return
	}
	app.noteSubagentLifecycle(tabID, info)
	if metrics := app.metrics.Load(); metrics != nil {
		metrics.observeSubagentLifecycle(info)
		metrics.persist()
	}
}

// RecordWorkspaceMutation bypasses ToolResult's provider-ordered presentation

// stream so a later long-running tool cannot delay the host refresh signal.

func tabSinkRecordWorkspaceMutation(app *App, tabID string, mutation event.WorkspaceMutation) {

	if app != nil && app.workspaceHub != nil {

		app.workspaceHub.observeAgentMutation(tabID, mutation)

	}

}

// ---- reverted (tl2010e converge) ----

func tabLoadedTabSessionMatches(l tabcore.LoadedTabSession, path string) bool {

	return l.Session != nil && sessionRuntimeKey(l.Path) != "" && sessionRuntimeKey(l.Path) == sessionRuntimeKey(path)

}

// resetSessionCost zeroes the cost bookkeeping under the telemetry lock and

// bumps the runtime generation so in-flight display hints cannot rebind a

// stale quote onto the reset state. Returns the pre-reset cost trace for the

// caller's log line (nil = already zero).

func tabClearSessionCost(t *tabcore.WorkspaceTab) *resetCostSnapshot {

	if t == nil {

		return nil

	}

	t.TelemMu.Lock()

	defer t.TelemMu.Unlock()

	var prev *resetCostSnapshot

	if t.UsageTelemetry.SessionCost != 0 || t.UsageTelemetry.SessionCostUsd != 0 || t.UsageTelemetry.SessionCurrency != "" {

		prev = &resetCostSnapshot{

			cost: t.UsageTelemetry.SessionCost,

			currency: t.UsageTelemetry.SessionCurrency,

			usd: t.UsageTelemetry.SessionCostUsd,
		}

	}

	activeCurrency := billing.NormalizeCurrency(t.RuntimeCostDisplayCurrency)

	if activeCurrency == "" {

		activeCurrency = billing.NormalizeCurrency(t.UsageTelemetry.SessionCurrency)

	}

	if activeCurrency == "" && t.UsageTelemetry.SessionCostQuote != nil {

		if t.UsageTelemetry.SessionCostQuote.Selected != nil {

			activeCurrency = billing.NormalizeCurrency(t.UsageTelemetry.SessionCostQuote.Selected.Currency)

		}

		if activeCurrency == "" {

			activeCurrency = billing.NormalizeCurrency(t.UsageTelemetry.SessionCostQuote.Original.Currency)

		}

	}

	t.UsageTelemetry.SessionCost = 0

	t.UsageTelemetry.SessionCurrency = ""

	t.UsageTelemetry.SessionCostUsd = 0

	t.UsageTelemetry.SessionCostComplete = true

	t.UsageTelemetry.CostLedger = billing.NewLedger()

	quote := resetZeroCostQuote(activeCurrency)

	t.UsageTelemetry.SessionCostQuote = &quote

	for name, src := range t.UsageTelemetry.Sources {

		src.SessionCost = 0

		src.SessionCostUsd = 0

		src.SessionCurrency = ""

		src.CostQuote = nil

		t.UsageTelemetry.Sources[name] = src

	}

	t.RuntimeCostQuote = nil

	t.RuntimeCostGeneration++

	return prev

}

func tabGetStartupState(t *tabcore.WorkspaceTab) tabStartupState {

	return tabStartupState{t.StartupErr, t.StartupErrLeaseHeld, t.Ready, t.ModelApplication}

}

func tabRestoreStartupState(t *tabcore.WorkspaceTab, state tabStartupState) {

	t.StartupErr = state.err

	t.StartupErrLeaseHeld = state.leaseHeld

	t.Ready = state.ready

	t.ModelApplication = state.modelApplication

}

// setSinkApp 测试辅助：构造后重绑 host（tl2010e：app 字段已 Host 化）。
func setSinkApp(s *tabcore.TabEventSink, a *App) {
	if s == nil || a == nil {
		return
	}
	tabID, _ := s.Binding()
	s.SetBinding(tabID, newHostApp(a))
}
