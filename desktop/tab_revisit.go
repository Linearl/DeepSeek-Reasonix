package main

import (
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/desktop/internal/desktop/history"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/control"
)

type tabEvictionState struct {
	// tabEvictionLeaveSeq is guarded by App.Mu and makes older leave callbacks stale.
	tabEvictionLeaveSeq map[string]uint64
	// tabRevisitOccupied atomically reserves the one optional grace-period slot.
	tabRevisitOccupied atomic.Bool
}

type idleTabLeave struct {
	id, runtimeID   string
	tabPath, path   string
	tab             *WorkspaceTab
	ctrl            control.SessionAPI
	sink            *tabEventSink
	seq, generation uint64
}

func captureIdleTabLeave(id string, tab *WorkspaceTab, seq uint64) idleTabLeave {
	path := tab.SessionPath
	if path == "" && tab.Ctrl != nil {
		path = tab.Ctrl.SessionPath()
	}
	return idleTabLeave{id: id, runtimeID: tab.RuntimeID, tabPath: tab.SessionPath, path: path, tab: tab, ctrl: tab.Ctrl,
		sink: tab.Sink, seq: seq, generation: tab.SessionGeneration}
}

func (l idleTabLeave) currentLocked(a *App) bool {
	t := l.tab
	return a.tabs[l.id] == t && t != nil && !t.Removed && !t.ReadOnly && !t.Autopilot &&
		a.activeTabID != l.id && a.tabEvictionLeaveSeq[l.id] == l.seq &&
		t.Ctrl == l.ctrl && t.Sink == l.sink && t.SessionGeneration == l.generation &&
		t.RuntimeID == l.runtimeID && t.SessionPath == l.tabPath && !idleTabBuildBusy(t) && !a.shuttingDown.Load()
}

func (l idleTabLeave) retryOnCompletion(a *App, revision uint64, policy tabRevisitPolicy) {
	if a.ctx == nil || l.seq == 0 {
		return
	}
	l.sink.DeferIdleEviction(revision, func() {
		procutil.GoSafe("tabEvictionRetry", func() {
			runIdleTabEviction(a, l, policy)
		}, a.panicSink)
	})
}

type tabRevisitPolicy struct {
	duration, check time.Duration
	headroom        func() bool
	deadline        time.Time
}

func defaultTabRevisitPolicy() tabRevisitPolicy {
	return tabRevisitPolicy{
		duration: historyTabEvictionRetention, check: 2 * time.Second,
		headroom: func() bool {
			mem := readSystemMemory()
			return history.RevisitHeadroom(mem.Available, mem.TotalBytes, mem.AvailableBytes)
		},
	}
}

func (p tabRevisitPolicy) reserve(a *App) bool {
	if !p.deadline.IsZero() && !time.Now().Before(p.deadline) {
		return false
	}
	return p.duration > 0 && p.check > 0 && !a.tabRevisitOccupied.Load() && p.headroom() && a.tabRevisitOccupied.CompareAndSwap(false, true)
}

// Only the callback which acquired the slot releases it. A second leave for
// the same tab has its own sequence number and cannot inherit the old timer.
func (p tabRevisitPolicy) wait(a *App, leave idleTabLeave) bool {
	defer a.tabRevisitOccupied.Store(false)
	deadline := p.deadline
	if deadline.IsZero() {
		deadline = time.Now().Add(p.duration)
	}
	slog.Debug("desktop: delayed idle runtime eviction", "tab", leave.id, "grace", time.Until(deadline))
	for {
		timer := time.NewTimer(min(p.check, time.Until(deadline)))
		select {
		case <-a.ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
		a.mu.RLock()
		same := leave.currentLocked(a)
		a.mu.RUnlock()
		if !same || leave.tab.IsClosingForEviction() {
			return false
		}
		if !time.Now().Before(deadline) || !p.headroom() {
			return true
		}
	}
}

// runIdleTabEviction carries the identity and sequence from one leave.
// Direct callers use the zero policy to skip the optional revisit window.
func runIdleTabEviction(a *App, leave idleTabLeave, policy tabRevisitPolicy) {
	if a.ctx != nil && a.ctx.Err() != nil {
		return
	}
	// A late completion must not reset the grace period, even behind a busy barrier.
	if policy.duration > 0 && policy.deadline.IsZero() {
		policy.deadline = time.Now().Add(policy.duration)
	}
	tabID := leave.id
	if a.evictIdleTabRuntimeUnderBarrier(leave, policy) {
		// Wait without holding either runtime barrier. Re-enter the exact same
		// guards once, without permission to extend the deadline again.
		if !policy.wait(a, leave) {
			return
		}
		a.evictIdleTabRuntimeUnderBarrier(leave, tabRevisitPolicy{})
	}
	// A click can race the transition back to a skeleton. The claim inside
	// startTabBuild rechecks the active tab, leave and generation atomically.
	a.mu.RLock()
	tab := a.tabs[tabID]
	needsBuild := tab == leave.tab && tab != nil && a.activeTabID == tabID && lazyTabNeedsBuildLocked(tab)
	a.mu.RUnlock()
	if needsBuild {
		a.startTabBuild(tab, &lazyTabBuild{generation: leave.generation, leave: &leave})
	}
}

func (a *App) evictIdleTabRuntimeUnderBarrier(leave idleTabLeave, policy tabRevisitPolicy) bool {
	defer a.lockRuntimeMutation("evict-tab")()
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()

	tabID, tab, ctrl, closeSink := leave.id, leave.tab, leave.ctrl, leave.sink
	sessionPath, ok := idleTabEvictionCandidate(a, leave)
	if !ok || tab.IsClosingForEviction() {
		return false
	}
	revision := closeSink.IdleEvictionRevision()
	if reason := tab.IdleEvictionBlocker(ctrl); reason != "" {
		slog.Debug("desktop: idle tab eviction deferred", "tab", tabID, "seq", leave.seq, "reason", reason)
		leave.retryOnCompletion(a, revision, policy)
		return false
	}

	a.mu.RLock()
	// 驱逐执行期间 tab 可能被关掉/换绑：指针与绑定以锁内最新为准。
	current := leave.currentLocked(a)
	a.mu.RUnlock()
	if !current || strings.TrimSpace(ctrl.SessionPath()) != sessionPath {
		return false
	}

	if policy.reserve(a) {
		return true
	}
	slog.Info("desktop: evicting idle background tab runtime (tl1281)",
		"tab", tabID, "path", sessionPath)
	// tl2127 屏障第一步：先清路径阻断新快照进入释放区（在途保存经 snapshotMu
	// 串行自然落定，新保存从此刻起 no-op）。
	ctrl.SetSessionPath("")
	restore := func(reason string) {
		// tl2309 中止时用非空路径撤销 persistenceDetached，否则后续快照会丢失。
		// 重绑通过 snapshotMu 与保存互斥，保存方不依赖外层两个屏障。
		if ctrl.SessionPath() == "" {
			ctrl.SetSessionPath(sessionPath)
			slog.Debug("desktop: idle tab eviction aborted, persistence restored", "tab", tabID, "reason", reason)
		}
	}
	if !a.awaitIdleTabAutosave(tab) {
		// 快照迟迟不落：放弃本轮，别让 Close 跟一次在飞的保存竞写。
		// tl2309：放弃前恢复绑定（改前直接 return，留下脱离态的存活控制器）。
		restore("snapshot still saving")
		leave.retryOnCompletion(a, revision, tabRevisitPolicy{})
		return false
	}
	// tl2309 等待自动保存时用户可以切回再离开。关闭前复核绑定、活跃状态和离开序号。
	// SetActiveTab 不持 sessionRemovalMu，序号变化时也要恢复绑定。
	a.mu.RLock()
	rebound := !leave.currentLocked(a) || isDetachedTab(a, tab)
	a.mu.RUnlock()
	if rebound || ctrl.SessionPath() != "" {
		restore("tab rebound during save wait")
		return false
	}
	if tab.EvictionSaveBlocked() {
		restore("save pending or failed")
		if !tab.IsClosingForEviction() {
			leave.retryOnCompletion(a, revision, tabRevisitPolicy{})
		}
		return false
	}
	cancelCtrlWithSource(ctrl, control.CancelSourceTabEvict)
	ctrl.Close()
	a.releaseTabSharedHost(tab)
	if closeSink != nil {
		closeSink.ClearContext()
	}
	tab.ReleaseSessionLease()
	a.mu.Lock()
	if cur := a.tabs[tabID]; cur == tab && tab.Ctrl == ctrl {
		// 回到任务 619② 骨架态：无控制器、冷读可读、点击懒构建。
		tab.Ctrl = nil
		tab.Ready = false
		a.releaseSessionRuntimeLocked(tab)
	}
	a.mu.Unlock()
	return false
}

func idleTabBuildBusy(tab *WorkspaceTab) bool {
	return !tab.Ready || tab.Ctrl == nil || tab.BuildCancel != nil || strings.TrimSpace(tab.StartupErr) != ""
}

func isDetachedTab(a *App, tab *WorkspaceTab) bool {
	for _, detached := range a.detachedSessions {
		if detached == tab {
			return true
		}
	}
	return false
}

func idleTabEvictionCandidate(a *App, leave idleTabLeave) (string, bool) {
	a.mu.RLock()
	if !leave.currentLocked(a) || isDetachedTab(a, leave.tab) {
		a.mu.RUnlock()
		return "", false
	}
	a.mu.RUnlock()
	// Never let the tab's fallback path mask a detached or retargeted controller.
	path := strings.TrimSpace(leave.ctrl.SessionPath())
	if path == "" || path != leave.path && sessionRuntimeKey(path) != sessionRuntimeKey(leave.path) {
		return "", false
	}
	return path, historyColdDecodeOversize(path)
}
