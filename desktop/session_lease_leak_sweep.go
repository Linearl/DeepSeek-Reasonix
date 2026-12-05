package main


func trackedSessionLeaseEntry(key string) (trackedSessionLease, bool) {
	sessionLeaseTrackerMu.Lock()
	defer sessionLeaseTrackerMu.Unlock()
	entry, ok := sessionLeaseTracker[key]
	return entry, ok
}

func removeSessionLeaseTrackerEntry(key string, entry trackedSessionLease) {
	sessionLeaseTrackerMu.Lock()
	defer sessionLeaseTrackerMu.Unlock()
	if current, ok := sessionLeaseTracker[key]; ok && current == entry {
		delete(sessionLeaseTracker, key)
	}
}

// sessionLeaseLeakDecision is the pure half of the sweeper (same family as
// leaseReclaimDecision): given the published holder info, is this old enough
// and free of live-turn markers to be treated as a leak? Liveness and holder
// identity checks stay with the caller because they need desktop state.
func sessionLeaseLeakDecision(info *agent.SessionLeaseInfo, now time.Time, minAge time.Duration) bool {
	if info == nil {
		return false
	}
	// A registered turn means a writer claims to be working; the sweeper never
	// second-guesses that, however stale the registration looks.
	if info.Turn != nil {
		return false
	}
	return now.Sub(info.AcquiredAt) >= minAge
}

// sessionLeaseHasLiveInProcessOwner reports whether any visible tab or
// detached runtime is bound to key — the desktop-state check the lock cannot
// make. Mirrors the owner scan of canReclaimCurrentProcessSessionLease so
// "live" means the same thing in both decisions.
func (a *App) sessionLeaseHasLiveInProcessOwner(key string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, candidate := range a.runtimeTabsLocked() {
		if candidate == nil {
			continue
		}
		if candidate.sessionLeaseRuntimeKey() == key {
			return true
		}
		if candidate.Ctrl != nil && sessionRuntimeKey(candidate.currentSessionPath()) == key {
			return true
		}
	}
	return a.detachedSessions[key] != nil
}

// sweepOrphanedSessionLeases is one sweeper pass: release every tracked lease
// that is provably a self-held orphan. Each condition is checked in
// cheapest-first order and the whole pass is read-only for anything that does
// not match all of them.
func (a *App) sweepOrphanedSessionLeases(now time.Time) {
	for _, key := range agent.SessionLeaseActiveOwnerKeys() {
		entry, ok := trackedSessionLeaseEntry(key)
		if !ok {
			continue
		}
		if entry.lease.Released() {
			// Properly retired elsewhere; drop the stale tracker entry.
			removeSessionLeaseTrackerEntry(key, entry)
			continue
		}
		if a.sessionLeaseHasLiveInProcessOwner(key) {
			continue
		}
		info, err := agent.LoadSessionLeaseInfo(key)
		if err != nil || info == nil {
			continue
		}
		if classifyLeaseHolder(info, os.Getpid(), agent.SessionWriterID(), leaseReconcileProcessAlive) != leaseHolderSelf {
			continue
		}
		if !sessionLeaseLeakDecision(info, now, sessionLeaseLeakMinAge) {
			continue
		}
		// The lock guarantees nobody re-acquired under the orphan: while the
		// orphan's handle holds the OS lock, TryAcquire/Reclaim cannot succeed,
		// so the active registration still names this lease's generation.
		if !agent.SessionLeaseHeldByCurrentRuntime(key) {
			continue
		}
		removeSessionLeaseTrackerEntry(key, entry)
		idle := now.Sub(info.AcquiredAt)
		slog.Warn("desktop: orphan in-process session lease released",
			"path", key,
			"acquired_at", info.AcquiredAt.UTC().Format(time.RFC3339Nano),
			"idleMinutes", int(idle.Minutes()))
		entry.lease.Release()
	}
}

// startSessionLeaseLeakSweeper boots the backstop loop. No gate: it only ever
// fires on a state that is a bug by definition (a lease nothing in this
// process owns anymore), so an untouched install pays one map check per
// active key per 5 minutes and changes nothing else.
func (a *App) startSessionLeaseLeakSweeper() {
	procutil.GoSafe("sessionLeaseLeakSweeper", func() {
		ticker := time.NewTicker(sessionLeaseLeakSweepInterval)
		defer ticker.Stop()
		for now := range ticker.C {
			a.sweepOrphanedSessionLeases(now)
		}
	}, a.panicSink)
}
