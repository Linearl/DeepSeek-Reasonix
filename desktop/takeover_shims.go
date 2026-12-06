package main

// takeover_shims.go — tl2011 D 批 takeover 簇迁移垫片（包142 T1：adopt/promote
// 先行段随件）。分层归属=绑定壳/过渡垫片。
//
// 权威名在 internal/desktop/session（takeover_registry/mirror/adopt 三件）；本件
// 承载：①类型/常量别名（波2 wire 别名判例——wails 绑定签名与根测试消费面零
// 漂移）②test seam var（原语义：测试替换即时生效）③App 方法壳（注册表族+
// endFailed+probe 族，消费面 app_session_files/app_session_rebind/
// model_settings_startup/tabs/shutdown/remote_tab 系零改动）④包级函数壳
// （takeoverOwnership，remote_tab/remote_tab_reclaim 消费保形）。
// 破坏即红对偶=TestTakeoverShellDelegatesToDomainRegistry（壳读数直指包内注册表）。

import (
	"context"
	"net/http"

	"reasonix/desktop/internal/desktop/session"
)

// ── 类型/常量别名（权威名在 session 包；别名保 wailsjs 零漂移）──

type takeoverMirror = session.TakeoverMirror
type takeoverServeRecord = session.TakeoverServeRecord
type takeoverGrant = session.TakeoverGrant
type takeoverAdoptFence = session.TakeoverAdoptFence
type SessionTakeoverView = session.SessionTakeoverView
type takeoverTabState = session.TakeoverTabState

const (
	takeoverTabUnavailable    = session.TakeoverTabUnavailable
	takeoverTabStartupBlocked = session.TakeoverTabStartupBlocked
	takeoverTabLocalSpectator = session.TakeoverTabLocalSpectator
)

// takeoverHandoffTimeout 原 const（wait 模式让渡窗，5m，值语义原样）。
const takeoverHandoffTimeout = session.TakeoverHandoffTimeout

// takeoverMirrorMaxQueue 原 const（根测试消费）。
const takeoverMirrorMaxQueue = session.TakeoverMirrorMaxQueue

// serveProbeBackoffWindow 原 const（adopt 重试退避窗，60s，值语义原样）。
const serveProbeBackoffWindow = session.ServeProbeBackoffWindow

// ── test seam var（原语义原位：根测试替换面）──

var takeoverAfterAdoptGrantHookForTest func()

var discoverLocalTakeoverServesForAdopt = session.DiscoverLocalTakeoverServes

var discoverLocalTakeoverServesForMirror = session.DiscoverLocalTakeoverServes

var takeoverAfterGrantHookForTest func()

var takeoverFindTargetForTest func(context.Context, *App, string) (takeoverServeRecord, *http.Client, SessionTakeoverView, error)

// ── 包级函数壳 ──

// takeoverOwnership 壳（remote_tab.go / remote_tab_reclaim.go 消费保形；URL 拼接
// 经内联 host 直连 main 原语，无需 App）。
func takeoverOwnership(ctx context.Context, client *http.Client, base, sessionPath string) (SessionTakeoverView, error) {
	return session.TakeoverOwnership(ctx, client, base, sessionPath, &session.TakeoverHost{ServeURL: serveURL})
}

// ── App 方法壳（注册表族+失败上报+probe 族；消费面签名保形零改动）──

// endFailedTakeover 原 App 方法：上报镜像作废（体迁 session.EndFailedTakeover）。
func (a *App) endFailedTakeover(record takeoverServeRecord, client *http.Client, grant takeoverGrant) {
	session.EndFailedTakeover(a.takeoverHost(), record, client, grant)
}

// serveProbesFresh 原 App 方法（probe 退避状态随注册表换代）。
func (a *App) serveProbesFresh(records []takeoverServeRecord) []takeoverServeRecord {
	return a.takeover.ServeProbes.Fresh(records)
}

// noteServeProbeFailure 原 App 方法。
func (a *App) noteServeProbeFailure(base string) {
	a.takeover.ServeProbes.NoteFailure(base)
}

// registerTakeoverMirror 原 App 方法（体迁 session.RegisterTakeoverMirror）。
func (a *App) registerTakeoverMirror(key, tabID, sessionPath string, record takeoverServeRecord, client *http.Client, grant takeoverGrant) {
	session.RegisterTakeoverMirror(a.takeover, a.takeoverHost(), key, tabID, sessionPath, record, client, grant)
}

// attachTakeoverMirror points the tab's current sink at its mirror, if one is
// registered for the session. Called after every successful (re)bind so a
// deferred rebuild or a later session switch keeps the wiring true.
//（原注释随走；sink 快照在本壳 a.mu.RLock 内装配——锁获取点留 main）
func (a *App) attachTakeoverMirror(tabID, sessionPath string) {
	key := sessionRuntimeKey(sessionPath)
	if key == "" {
		return
	}
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var sink *tabEventSink
	if tab != nil {
		sink = tab.Sink
	}
	a.mu.RUnlock()
	if tab == nil || sink == nil {
		return
	}
	session.AttachTakeoverMirror(a.takeover, key, tabID, sink)
}

// takeoverMirrorForKey 原 App 方法（壳→域委托链由 pin 测试钉住）。
func (a *App) takeoverMirrorForKey(key string) *takeoverMirror {
	return a.takeover.MirrorForKey(key)
}

// stopTakeoverMirrors 原 App 方法（shutdown.go 消费）。
func (a *App) stopTakeoverMirrors() {
	a.takeover.StopAllMirrors()
}

// endTakeoverMirrors 原 App 方法（shutdown.go 消费）。
func (a *App) endTakeoverMirrors() {
	a.takeover.EndAllMirrors()
}

// snapshotTakeoverMirrors 原 App 方法。
func (a *App) snapshotTakeoverMirrors() []*takeoverMirror {
	return a.takeover.SnapshotMirrors()
}
