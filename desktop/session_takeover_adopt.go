package main

// session_takeover_adopt.go — 直开本地会话向常驻 serve 的收养（adopt）链路。
// tl2011 D批 takeover 簇迁移（包142 T1）：协议体（发现/握手/所有权查询//adopt
// 请求/栅栏注册表半段）已迁 internal/desktop/session/session_takeover_adopt.go；
// 本件留锁纪律半段——begin 的 App.mu 快照装配与 commit 的 runtimeRebuildMu
// 事务（锁获取点留 main，§6-2）。seam（takeoverAfterAdoptGrantHookForTest/
// discoverLocalTakeoverServesForAdopt）随 takeover_shims.go 原位。

import (
	"net/http"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/session"
)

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
//（原注释随走；注册表半段=session.CommitAdoptPublish）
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
