package main

import (
	"fmt"
	"log/slog"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/remote"
	"time"
)

// SetActiveTab switches the frontend's active tab. Restored remote shells
// reconnect only when activated.
func (a *App) SetActiveTab(tabID string) error {
	start := time.Now()
	var path string
	var snapshotMs, saveMs int64
	// Task 692 (issue #37): the backend half of a tab switch had no timing at
	// all — the frontend stage probes (ReportTabSwitchTiming) only cover the
	// WebView side, so a 1050ms SetActiveTab left zero trace in desktop.log.
	// Registered before the lock so the slow log fires after the unlock defer.
	defer func() { logSlowSetActiveTab(start, tabID, path, snapshotMs, saveMs) }()
	a.tabSelectionMu.Lock()
	defer a.tabSelectionMu.Unlock()

	if a.registry == nil { // 写路径惰性兜底装配（E2-W1 测试兼容）：零值 Registry 即 bare Registry 可驱动（Registry 设计自证）
		a.registry = &desktopremote.Registry{}
	}
	a.registry.Mu.Lock()
	if _, isRemote := a.registry.Tabs[tabID]; isRemote {
		path = "remote"
		switchingFromLocal := a.registry.Layout.ActiveID == ""
		a.registry.Mu.Unlock()
		if switchingFromLocal {
			if err := a.snapshotActiveLocalBeforeRemote(); err != nil {
				return err
			}
		}

		a.registry.Mu.Lock()
		tab, isRemote := a.registry.Tabs[tabID]
		if !isRemote {
			a.registry.Mu.Unlock()
			return fmt.Errorf("tab %q not found", tabID)
		}
		a.registry.Layout.ActiveID = tabID
		revive := tab.State == "disconnected"
		terminalState, terminalErr := "", ""
		if revive {
			tab.State = "connecting"
		} else if tab.State == "error" || tab.State == "serve_down" {
			terminalState, terminalErr = tab.State, tab.Err
		}
		hostID, workspace := tab.Ref.HostID, tab.Ref.Workspace
		a.registry.Mu.Unlock()
		if revive {
			a.registry.EmitRemoteTabState(tabID, "connecting", "")
			procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabServe", func() { a.bootstrapRemoteTab(tabID, hostID, workspace) }, a.panicSink)
		} else if terminalState != "" {
			// A restored shell can fail before its React surface subscribes. Re-publish
			// the authoritative terminal state on activation so the recovery UI does
			// not remain on an inferred connecting placeholder.
			a.registry.EmitRemoteTabState(tabID, terminalState, terminalErr)
		}
		segStart := time.Now()
		a.saveTabsFromRemote()
		saveMs = time.Since(segStart).Milliseconds()
		return nil
	}
	a.registry.Mu.Unlock()
	a.mu.RLock()
	_, ok := a.tabs[tabID]
	alreadyActive := a.activeTabID == tabID
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("tab %q not found", tabID)
	}
	if alreadyActive {
		path = "same-active"
		a.registry.Mu.Lock()
		a.registry.Layout.ActiveID = ""
		a.registry.Mu.Unlock()
		segStart := time.Now()
		a.saveTabsFromRemote()
		saveMs = time.Since(segStart).Milliseconds()
		return nil
	}
	a.mu.RLock()
	active := a.tabs[a.activeTabID]
	a.mu.RUnlock()
	path = "local"
	segStart := time.Now()
	if err := a.snapshotTabForSwitch(active); err != nil {
		return err
	}
	snapshotMs = time.Since(segStart).Milliseconds()

	a.mu.Lock()
	if _, ok := a.tabs[tabID]; !ok {
		a.mu.Unlock()
		return fmt.Errorf("tab %q not found", tabID)
	}
	if a.activeTabID == tabID {
		a.mu.Unlock()
		a.registry.Mu.Lock()
		a.registry.Layout.ActiveID = ""
		a.registry.Mu.Unlock()
		a.saveTabsFromRemote()
		return nil
	}
	a.activeTabID = tabID
	next := a.tabs[tabID]
	// 任务 619 ②: activating a lazy restored tab kicks its controller build.
	// Startup only builds the previously-active (and autopilot) tabs; the rest
	// stay published skeletons. A click is the load trigger.
	kickLazyBuild := lazyTabNeedsBuildLocked(next)
	// A direct click supersedes pending publication without cancelling its
	// build: the tab stays open, and selecting that same tab keeps it alive.
	supersededReq, supersededTab := a.supersedePendingTopicActivationLocked(tabID, false)
	dir, entries, activeID, version := a.saveTabsCollectLocked()
	a.mu.Unlock()
	a.registry.Mu.Lock()
	a.registry.Layout.ActiveID = ""
	a.registry.Mu.Unlock()

	// I/O outside the lock — disk writes can block for hundreds of ms on
	// Windows when antivirus or the search indexer briefly locks the file.
	segStart = time.Now()
	a.saveTabsWrite(dir, entries, activeID, version)
	saveMs = time.Since(segStart).Milliseconds()
	if active != nil {
		active.ClearRuntimeDisplayCurrency()
	}
	if next != nil {
		next.ClearRuntimeDisplayCurrency()
	}
	if supersededReq != "" {
		a.emitTopicActivation(TopicActivationEvent{RequestID: supersededReq, TabID: supersededTab, Phase: topicActivationPhaseCancelled})
	}
	if kickLazyBuild {
		a.startTabControllerBuild(next)
	}
	// tl1281 切换驱逐：旧活跃 tab 防抖后空闲即释放解码态（oversize 会话才
	// 驱逐；守卫在 evictIdleTabRuntime 内全量重查）。async——切换路径零延迟。
	if active != nil && active.ID != tabID {
		a.kickTabEviction(active.ID)
	}
	a.kickDeferredRebuildRetry()
	// 任务 451 方案 B：切换是预取候选变化的事件（新活跃 tab 让位出候选、
	// 旧活跃 tab 若无 runtime 则成为冷候选），kick 一轮防抖预取。
	a.kickHistoryIdlePrefetch()
	return nil
}

// logSlowSetActiveTab is the backend half of the tab-switch timing family
// (tab_timing.go): the frontend stage probes only cover the WebView side, so
// the 1050ms SetActiveTab behind issue #37 had no desktop.log trace to answer
// with. Threshold matches slowTabSwitchLogMs — switches happen constantly and
// only the ones the user experiences as slow are worth a line — and the
// snapshot/save segments name the two known-expensive I/O points (session
// snapshot, tabs write) so the log attributes the latency instead of just
// counting it.
func logSlowSetActiveTab(start time.Time, tabID, path string, snapshotMs, saveMs int64) {
	total := time.Since(start)
	if total.Milliseconds() < slowTabSwitchLogMs {
		return
	}
	slog.Info("desktop: SetActiveTab slow",
		"tab", tabID, "path", path,
		"total_ms", total.Milliseconds(),
		"snapshot_ms", snapshotMs, "save_ms", saveMs)
}

// snapshotTabForSwitch is the SetActiveTab form of snapshotTabForAction. A tab
// click must not queue on the session save-path mutex: behind a large
// session's full-decode load that wait measured p50 28s / max 69s (schema-2
// replay research 2026-10-04) and is the whole "tab switch takes >10s" report.
//
// 任务 831①: the uncontended inline snapshot is gone too. The P14 try-lock
// still serialized a full marshal+digest+append pass into the click whenever
// the save path happened to be free — on a 728MB session that measured
// SetActiveTab slow total_ms=1003 snapshot_ms=1000. Now every state hands the
// flush to the tab's background snapshot loop (scheduleTabSnapshot): it is
// single-flight per tab and refuses work once the tab closes, so it cannot
// race DeleteSession (#4384); append-only semantics make a slightly-late flush
// lossless; and TurnDone autosave has already persisted every completed turn,
// so the switch-time snapshot is a durability net rather than the only copy.
// The former legacy blocking fallback (controllers without the try-lock
// capability) degrades to the same loop — no synchronous snapshot remains on
// this path. Close, shutdown, and remote-takeover paths keep their
// synchronous snapshots.
func (a *App) snapshotTabForSwitch(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	readOnly := tab.ReadOnly
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if readOnly || ctrl == nil {
		return nil
	}
	a.scheduleTabSnapshot(tab.ID)
	return nil
}
