package main

import (
	"log/slog"
	"os"
	"time"

)

// shutdownWatchdogTimeout bounds teardown so a wedged body() can never keep
// the old process alive (task 272 incident ①): the launcher waits
// relaunchWaitTimeout=90s for the old PID, and while the old one lingered the
// freshly booted instance hit the single-instance lock and killed itself —
// "background process never stopped AND nothing restarted". MUST stay well
// below that 90s: 20s leaves the launcher a full minute of margin.
var shutdownWatchdogTimeout = 20 * time.Second

// shutdownTabCloseTimeout bounds ONE tab's teardown (final snapshot + close)
// during shutdown (task 928 ⑤). Before it existed, a single tab wedged in
// SnapshotForShutdown — the 2026-10-16 incidents were session saves stalling
// under the canonical-walk/disk-pressure storm — held the whole teardown
// chain until the global watchdog fired and force-killed the process: every
// other tab lost its shutdown snapshot, the exit logged as abnormal, and the
// launcher restarted the app under the user mid-send ("发信无反应"). Now the
// per-tab step is bounded: past this budget the tab is abandoned (its
// snapshot goroutine keeps running detached — the process exits shortly
// after, so the leak dies with it), the lease is still released, and the
// remaining tabs get their normal teardown. The global
// shutdownWatchdogTimeout stays as the backstop for wedges outside this loop
// (runtime locks, shared hosts) and for many wedged tabs whose combined
// budgets still exceed it.
var shutdownTabCloseTimeout = 5 * time.Second

// shutdownStepBounded runs step on its own goroutine and reports whether it
// finished within budget. On timeout the step keeps running detached — used
// only on the shutdown path, where the process exits shortly after.
func shutdownStepBounded(budget time.Duration, step func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		step()
	}()
	select {
	case <-done:
		return true
	case <-time.After(budget):
		return false
	}
}

// shutdownExit lets the watchdog's force-exit be observed in tests without
// killing the test binary.
var shutdownExit = os.Exit

// completeDesktopShutdown removes the lifecycle record only after every
// shutdown defer has returned normally. A panic in teardown deliberately leaves
// the shutting_down record behind for the next launch to diagnose — body runs
// on THIS goroutine so panics keep that original propagation semantics; only
// a body that silently wedges (locks, slow snapshots) is force-exited.
func completeDesktopShutdown(tracker *desktopLifecycleTracker, body func()) {
	tracker.stopWriter()
	tracker.mark("shutting_down")
	done := make(chan struct{})
	go func() {
		select {
		case <-done:
		case <-time.After(shutdownWatchdogTimeout):
			// The phase is whatever shutdownBody last marked — each stage
			// below stamps its own, so the log names the wedge point.
			// Task 1027: markWedge persists that stage as the record's
			// wedgePoint BEFORE the phase flips to "wedged" (one locked
			// write) and returns it, so the log line and the on-disk
			// record name the same stage by construction — remote
			// attribution no longer depends on this local-only line.
			wedgePoint := tracker.markWedge()
			slog.Error("desktop: shutdown watchdog fired; forcing exit",
				"phase", wedgePoint, "timeout", shutdownWatchdogTimeout)
			shutdownExit(1)
		}
	}()
	// The watchdog guards a body that silently WEDGES — it must be released
	// when the body PANICS too (task 854): the panic keeps its original
	// propagation semantics (same goroutine, the shutting_down record stays
	// behind for the next launch to diagnose), but a RECOVERED panic — the
	// test binary, a framework-level recover — would otherwise leave the
	// watchdog armed on a leaked goroutine, and it force-exits the process a
	// full timeout after the panic was already survived. A deferred release
	// keeps the normal path byte-for-byte: body returns, the watchdog stands
	// down, the teardown-complete line and the record clean follow.
	func() {
		defer close(done)
		body()
	}()
	// Task 272 G2: an exit with no terminal log line left "when did the old
	// process die" undecidable — the incident log just stopped. Name the
	// normal completion before the lifecycle record is removed.
	slog.Info("desktop: shutdown teardown complete", "phase", tracker.phase())
	tracker.clean()
}



// shutdownRetireSuperseded is a seam for tests (task 763): shutdownBody's
// retire-superseded call, indirected like restartQuit/versionSwitchQuit.
var shutdownRetireSuperseded = archiveSupersededPendingUpdateAfterReady


