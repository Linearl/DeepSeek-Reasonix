package main

// takeover_hooks_wiring.go — tl2011 D 批 takeover 簇随件（包142 T1）：
// TakeoverHost 装配点。分层归属=装配（D14 允许两类之一）。
//
// 形态注记：session_hooks_wiring.go 是包级单例 hook（SetXxxFn）；本件是 per-App
// 闭包装配（TakeoverRegistry/Host 随 App 生命周期，测试多 App 隔离）——R1
// WakeHost 快照形态同族。seam var（takeoverAfterGrantHookForTest 等）在闭包内
// 调用时读取，测试替换即时生效；App.mu 锁获取点全部在被回调的 main 壳内
// （§6-2 铁律），本装配只做绑定。

import (
	"context"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/tabcore"
)

// takeoverHost 装配镜像子系统的宿主回调面（每次调用新装，闭包持 a）。
func (a *App) takeoverHost() *session.TakeoverHost {
	return &session.TakeoverHost{
		// serve HTTP 管道（remote_listing.go 原语）。
		ServeURL:       serveURL,
		ServeDo:        serveDo,
		NewServeClient: newServeHTTPClient,
		ServeHandshake: serveHandshake,
		// serve 发现场（seam var 调用时读取）。
		DiscoverServesForAdopt:  func() []session.TakeoverServeRecord { return discoverLocalTakeoverServesForAdopt() },
		DiscoverServesForMirror: func() []session.TakeoverServeRecord { return discoverLocalTakeoverServesForMirror() },
		// test seam 钩子（生产 nil=跳过）。
		AfterGrantHook: func() {
			if hook := takeoverAfterGrantHookForTest; hook != nil {
				hook()
			}
		},
		AfterAdoptGrantHook: func() {
			if hook := takeoverAfterAdoptGrantHookForTest; hook != nil {
				hook()
			}
		},
		// adopt 栅栏缝（App.mu/runtimeRebuildMu 锁纪律留 begin/commit 壳）。
		BeginAdopt:  a.beginTakeoverAdopt,
		CommitAdopt: a.commitTakeoverAdopt,
		// tab 表面（App.mu 锁纪律留各 main 壳）。
		TabLive:           a.sessionParentLive,
		TabByID:           a.tabByID,
		TabHoldingSession: a.tabHoldingSession,
		TabSink: func(tab *tabcore.WorkspaceTab) *tabcore.TabEventSink {
			a.mu.RLock()
			defer a.mu.RUnlock()
			if tab == nil {
				return nil
			}
			return tab.Sink
		},
		SetTabReadOnly:                 a.setTabReadOnly,
		TabAdoptSessionLease:           tabAdoptSessionLease,
		ControllerHasActiveRuntimeWork: controllerHasActiveRuntimeWork,
		MarkLocalTakeoverSpectator:     a.markLocalTakeoverSpectator,
		AttachTakeoverMirror:           a.attachTakeoverMirror,
		// app 生命周期面。
		Context:      func() context.Context { return a.ctx },
		EventChannel: eventChannel,
	}
}
