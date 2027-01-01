package main

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/plannedexit"
	"reasonix/internal/skill"
	"reasonix/internal/stats"
)

// Give each independent queue the full exit budget.
func flushDesktopWrites(saveTabs func(time.Duration) bool) {
	const budget = 250 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	dir := config.StatsDir()
	var drains sync.WaitGroup
	drains.Go(func() {
		if !saveTabs(budget) {
			slog.Warn("desktop: tab snapshot flush timed out")
		}
	})
	drains.Go(func() {
		if err := skill.FlushUsage(ctx, dir); err != nil {
			slog.Warn("desktop: skill usage flush incomplete", "err", err)
		}
	})
	_ = stats.Flush(ctx, dir)
	_ = flushDesktopDerivedCatalogs(ctx)
	drains.Wait()
}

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
// after, so the leak dies with it), its lease stays with the writer, and the
// remaining tabs get their normal teardown. The global
// shutdownWatchdogTimeout stays as the backstop for wedges outside this loop
// (runtime locks, shared hosts) and for many wedged tabs whose combined
// budgets still exceed it.
var shutdownTabCloseTimeout = 5 * time.Second

type shutdownItem struct {
	tab        *WorkspaceTab
	ctrl       control.SessionAPI
	readOnly   bool
	lease      *agent.SessionLease
	generation uint64
}

func (it shutdownItem) snapshotAndClose(a *App) bool {
	if it.ctrl == nil {
		it.tab.SaveMu.Lock()
		defer it.tab.SaveMu.Unlock()
		return !it.tab.Saving && !it.tab.SaveAgain && it.tab.SaveFailures == 0
	}
	a.quiesceTabAutosave(it.tab)
	var err error
	if !it.readOnly {
		err = it.ctrl.SnapshotForShutdown()
		if err != nil {
			slog.Warn("desktop: shutdown snapshot failed", "tab", it.tab.ID, "err", err)
		}
	}
	it.ctrl.Close()
	// Close cancels a running turn but need not wait for the writer to exit.
	return err == nil && (it.tab.SessionLeaseRuntimeKey() == "" ||
		(!controllerHasActiveRuntimeWork(it.ctrl) && !it.ctrl.SessionHasUnsavedChanges()))
}

func (it shutdownItem) releaseLease(a *App) bool {
	tab := it.tab
	key := tab.SessionLeaseRuntimeKey()
	if key == "" {
		return true
	}
	if !agent.SessionLeaseHeldByCurrentRuntime(key) || sessionYieldActiveForTab(tab) {
		return false
	}
	// A committed recovery branch moves the same controller to a new path.
	// Never follow a successor generation acquired on the original path.
	recovered := it.lease == nil || sessionRuntimeKey(it.lease.Path()) != key
	if recovered {
		if it.ctrl == nil || sessionRuntimeKey(it.ctrl.SessionPath()) != key {
			return false
		}
		entry, _ := trackedSessionLeaseEntry(key)
		it.lease = entry.Lease
	}
	a.mu.RLock()
	valid := tab.Ctrl == it.ctrl && tab.BuildDone == nil && (tab.SessionGeneration != it.generation) == recovered
	if it.ctrl == nil {
		valid = valid && !tab.Ready && a.zombieLeaseHolderLocked(tab, key)
	}
	if !valid || !tab.SessionLeaseMu.TryLock() {
		a.mu.RUnlock()
		return false
	}
	lease := tab.SessionLease
	if lease != nil && lease == it.lease {
		tab.SessionLease = nil
		tab.StoreSessionLeaseRuntimeKey("")
	}
	tab.SessionLeaseMu.Unlock()
	a.mu.RUnlock()
	if lease == nil || lease != it.lease {
		return false
	}
	if !a.returnTakeoverLeaseForShutdown(lease) {
		lease.Release()
	}
	return true
}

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
//
// tl2259: a COMPLETED teardown registers the planned exit (reason quit) right
// before tracker.clean(). The registration covers the clean()/exit race
// (C-20260920-02): when the record removal loses its sharing-violation race on
// Windows, the residue vouches as a planned exit instead of being excused by a
// phase-shape guess (the old task-377 benign list, retired here). The two
// unregistered paths keep reporting by design: the watchdog's forced exit
// (wedged — a real abnormal termination, task 1027 evidence) and a teardown
// panic both happen BEFORE this line, so their residue finds no registration
// and the next boot diagnoses it — the panic record's stated purpose.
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
	// tl2259: registration MUST stay after the watchdog window closes and
	// before clean() — a wedged body never reaches it (no registration, the
	// wedged residue keeps reporting), a panic never reaches it either, and
	// the clean()/exit race residue does (planned exit, no false banner).
	if err := plannedexit.Register(plannedexit.ReasonQuit, tracker.phase()); err != nil {
		slog.Warn("desktop: register planned quit exit", "err", err)
	}
	tracker.clean()
}

// shutdownRetireSuperseded is a seam for tests (task 763): shutdownBody's
// retire-superseded call, indirected like restartQuit/versionSwitchQuit.
var shutdownRetireSuperseded = archiveSupersededPendingUpdateAfterReady
