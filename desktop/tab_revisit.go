package main

import (
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/desktop/internal/desktop/history"
	"reasonix/internal/control"
)

type tabEvictionState struct {
	// tabEvictionLeaveSeq is guarded by App.Mu and makes older leave callbacks stale.
	tabEvictionLeaveSeq map[string]uint64
	// tabRevisitOccupied atomically reserves the one optional grace-period slot.
	tabRevisitOccupied atomic.Bool
}

type tabRevisitPolicy struct {
	duration, check time.Duration
	headroom        func() bool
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
	return p.duration > 0 && p.check > 0 && !a.tabRevisitOccupied.Load() && p.headroom() && a.tabRevisitOccupied.CompareAndSwap(false, true)
}

// Only the callback which acquired the slot releases it. A second leave for
// the same tab has its own sequence number and cannot inherit the old timer.
func (p tabRevisitPolicy) wait(a *App, tab *WorkspaceTab, id string, seq uint64) bool {
	defer a.tabRevisitOccupied.Store(false)
	deadline := time.Now().Add(p.duration)
	slog.Debug("desktop: delayed idle runtime eviction", "tab", id, "grace", p.duration)
	for {
		timer := time.NewTimer(min(p.check, time.Until(deadline)))
		select {
		case <-a.ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
		a.mu.RLock()
		same := a.tabs[id] == tab && tab != nil && !tab.Removed && !tab.Closing && a.tabEvictionLeaveSeq[id] == seq && a.activeTabID != id
		a.mu.RUnlock()
		if !same {
			return false
		}
		if !time.Now().Before(deadline) || !p.headroom() {
			return true
		}
	}
}

// runIdleTabEviction carries the identity and sequence from one leave.
// Direct callers use the zero policy to skip the optional revisit window.
func runIdleTabEviction(a *App, tabID string, armedTab *WorkspaceTab, armedSeq uint64, policy tabRevisitPolicy) {
	retained := false
	a.evictIdleTabRuntimeUnderBarrier(tabID, armedTab, armedSeq, func() bool {
		retained = policy.reserve(a)
		return retained
	})
	if retained {
		// Wait without holding either runtime barrier. Re-enter the exact same
		// guards once, without permission to extend the deadline again.
		if !policy.wait(a, armedTab, tabID, armedSeq) {
			return
		}
		a.evictIdleTabRuntimeUnderBarrier(tabID, armedTab, armedSeq, nil)
	}
	// 切回时 Ctrl 可能还在，SetActiveTab 会跳过构建。
	// 释放屏障后复查骨架态，只补建仍活跃且未重建的 tab。
	a.mu.RLock()
	tab := a.tabs[tabID]
	needsBuild := tab != nil && a.activeTabID == tabID && lazyTabNeedsBuildLocked(tab)
	a.mu.RUnlock()
	if needsBuild {
		slog.Info("desktop: rebuilding tab evicted mid-switch", "tab", tabID)
		a.startTabControllerBuild(tab)
	}
}

func (a *App) evictIdleTabRuntimeUnderBarrier(tabID string, armedTab *WorkspaceTab, armedSeq uint64, retain func() bool) {
	defer a.lockRuntimeMutation("evict-tab")()
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()

	tab, ctrl, sessionPath, ok := idleTabEvictionCandidate(a, tabID, armedTab, armedSeq)
	if !ok {
		return
	}

	// 屏障已挡住新轮/新构建。此刻再核活路径状态：轮可能刚结束、自动保存可能
	// 未落——有未保存变更就放弃（下轮重试），已落盘才继续。
	if ctrl.SessionHasUnsavedChanges() {
		slog.Debug("desktop: idle tab eviction skipped (unsaved changes)", "tab", tabID)
		return
	}
	if status := ctrl.RuntimeStatus(); status.Running || status.PendingPrompt || status.BackgroundJobs > 0 {
		slog.Debug("desktop: idle tab eviction skipped (runtime work)", "tab", tabID)
		return
	}

	a.mu.RLock()
	// 驱逐执行期间 tab 可能被关掉/换绑：指针与绑定以锁内最新为准。
	tab = a.tabs[tabID]
	if tab == nil || tab.Removed || tab.Ctrl != ctrl {
		a.mu.RUnlock()
		return
	}
	closeSink := tab.Sink
	a.mu.RUnlock()

	if retain != nil && retain() {
		return
	}
	slog.Info("desktop: evicting idle background tab runtime (tl1281)",
		"tab", tabID, "path", sessionPath)
	// tl2127 屏障第一步：先清路径阻断新快照进入释放区（在途保存经 snapshotMu
	// 串行自然落定，新保存从此刻起 no-op）。
	ctrl.SetSessionPath("")
	restore := func(reason string) {
		// tl2309 中止时用非空路径撤销 persistenceDetached，否则后续快照会丢失。
		// 重绑通过 snapshotMu 与保存互斥，保存方不依赖外层两个屏障。
		slog.Debug("desktop: idle tab eviction aborted, persistence restored", "tab", tabID, "reason", reason)
		ctrl.SetSessionPath(sessionPath)
	}
	if !a.awaitIdleTabAutosave(tab) {
		// 快照迟迟不落：放弃本轮，别让 Close 跟一次在飞的保存竞写。
		// tl2309：放弃前恢复绑定（改前直接 return，留下脱离态的存活控制器）。
		restore("snapshot still saving")
		return
	}
	// tl2309 等待自动保存时用户可以切回再离开。关闭前复核绑定、活跃状态和离开序号。
	// SetActiveTab 不持 sessionRemovalMu，序号变化时也要恢复绑定。
	a.mu.RLock()
	tab = a.tabs[tabID]
	rebound := tab == nil || tab.Removed || tab.Ctrl != ctrl ||
		a.activeTabID == tabID || a.tabEvictionLeaveSeq[tabID] != armedSeq
	a.mu.RUnlock()
	if rebound {
		restore("tab rebound during save wait")
		return
	}
	cancelCtrlWithSource(ctrl, control.CancelSourceTabEvict)
	ctrl.Close()
	a.releaseTabSharedHost(tab)
	if closeSink != nil {
		closeSink.ClearContext()
	}
	tab.ReleaseSessionLease()
	a.mu.Lock()
	if cur := a.tabs[tabID]; cur == tab {
		// 回到任务 619② 骨架态：无控制器、冷读可读、点击懒构建。
		tab.Ctrl = nil
		tab.Ready = false
	}
	a.releaseSessionRuntimeLocked(tab)
	a.mu.Unlock()
}

func idleTabBuildBusy(tab *WorkspaceTab) bool {
	return tab.Ctrl == nil || tab.BuildCancel != nil || strings.TrimSpace(tab.StartupErr) != ""
}

func isDetachedTab(a *App, tab *WorkspaceTab) bool {
	for _, detached := range a.detachedSessions {
		if detached == tab {
			return true
		}
	}
	return false
}

func idleTabEvictionCandidate(a *App, tabID string, armedTab *WorkspaceTab, armedSeq uint64) (*WorkspaceTab, control.SessionAPI, string, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[tabID]
	if tab == nil || tab.Removed || tab.Closing || tab.Autopilot || tab.ReadOnly {
		return nil, nil, "", false
	}
	// tl2309：过期回调废弃——武装序号已不是最新（有更新的离开）或绑定身份
	// 已变（tab 被关闭后同 ID 重建），本轮弃权；最新离开自有自己的回调。
	if tab != armedTab || a.tabEvictionLeaveSeq[tabID] != armedSeq {
		slog.Debug("desktop: idle tab eviction dropped (stale leave callback)", "tab", tabID)
		return nil, nil, "", false
	}
	if a.activeTabID == tabID {
		// 用户在防抖窗内切回来了：不驱逐。
		return nil, nil, "", false
	}
	if idleTabBuildBusy(tab) || tab.HasActiveRuntimeWork() {
		return nil, nil, "", false
	}
	ctrl := tab.Ctrl
	sessionPath := tabCurrentSessionPath(tab)
	if strings.TrimSpace(sessionPath) == "" || !historyColdDecodeOversize(sessionPath) {
		// 小会话不值得驱逐（解码态本身可忽略）。
		return nil, nil, "", false
	}
	if isDetachedTab(a, tab) {
		return nil, nil, "", false
	}
	return tab, ctrl, sessionPath, true
}
