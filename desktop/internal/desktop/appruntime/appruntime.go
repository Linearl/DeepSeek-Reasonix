// Package appruntime hosts the desktop process lifecycle handles that were
// previously loose package-main symbols (tl1942 batch C / tl2010c 拍板③:
// interface injection, same Host shape as tabcore).
//
// Scope note (honest boundary, 评估报告 §3.3 生命周期句柄族): only the two
// symbols with genuine cross-package potential are sunk here — the wails
// event channel name (shared truth for every emitter) and the boot-context
// accessor logic. quitApp stays in package main: its body is the shutdown
// orchestration touching the whole App state graph, and all four of its
// callers are main-internal, so an interface injection has no cross-package
// consumer until batch G collapses the shells.
package appruntime

import "context"

// EventChannel is the wails runtime event name the frontend subscribes to
// for every tab/app wire event (upstream: package-main eventChannel const).
// Single source of truth moved here so domain packages can emit without
// importing package main; main keeps an alias const for its call sites.
const EventChannel = "agent:event"

// BootContext returns the given wails context, or context.Background when
// the app has not been started yet (upstream: App.bootContext — the nil-safe
// accessor every background goroutine uses for timeouts and cancellation).
// Pure function: no locks, no App state.
func BootContext(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	return context.Background()
}
