// Package procutil holds the desktop goroutine-discipline helpers shared by
// every domain package (tl1942 batch C: sunk from package main's
// crash_pending.go so domain packages stop importing the crash hub for their
// goroutine launches).
//
// Semantics are preserved verbatim from the App methods they replace:
//
//	goSafe(site, fn)        → GoSafe(site, fn, onPanic)
//	goRemoteTabSafe(site, fn) → GoRemoteTabSafe(wg, site, fn, onPanic)
//
// A panic inside fn is recorded through onPanic and then re-raised: the
// goroutine (and therefore the process) still dies, exactly as before. The
// upstream sink (main's writePendingCrash) persists the pending-crash report;
// procutil itself never swallows or logs a panic. onPanic runs while the
// panic is still recoverable and receives the live stack.
package procutil

import (
	"runtime/debug"
	"sync"
)

// PanicSink observes a recovered panic from a GoSafe/GoRemoteTabSafe
// goroutine. It runs in the panicking goroutine before the panic is re-raised,
// so it must not itself panic (the re-raise below would be masked by the new
// panic value).
type PanicSink func(site string, r any, stack []byte)

// GoSafe runs fn in a new goroutine named by site. If fn panics, onPanic
// (when non-nil) records the panic with the live stack, then the panic is
// re-raised so process crash semantics are unchanged.
func GoSafe(site string, fn func(), onPanic PanicSink) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if onPanic != nil {
					onPanic(site, r, debug.Stack())
				}
				panic(r)
			}
		}()
		fn()
	}()
}

// GoRemoteTabSafe is GoSafe tracked on wg (upstream: App.remoteTabTasks), so
// shutdown can wait for in-flight remote-tab goroutines. The Done is deferred
// inside the tracked goroutine so a panicking fn still releases the count
// before the process dies.
func GoRemoteTabSafe(wg *sync.WaitGroup, site string, fn func(), onPanic PanicSink) {
	wg.Add(1)
	GoSafe(site, func() {
		defer wg.Done()
		fn()
	}, onPanic)
}
