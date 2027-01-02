package control

import (
	"log/slog"
	"sync"
	"time"

	"reasonix/internal/agent"
)

// controllerSnapshotMemoKey names everything that can change a
// ContextMaintenanceSnapshot answer:
//   - executor pointer identity: a replaced executor is a different harness —
//     its version counters restart from zero, so pointer equality (not just
//     the counters) separates the lineages (破坏即红② cross-session shape);
//   - sessionPath: the persistence identity the recovery ladder rebinds;
//   - the tl1670 invalidation triple from Agent.ContextUsageMemoKey —
//     transcriptVersion (every Messages mutation), projectionVersion and
//     compactionGen (every maintenance outcome, even when transcript and
//     projection stay put).
//
// Equal key ⇒ the executor would rebuild the exact same snapshot, because
// ContextMaintenanceSnapshot reads the same locked state the key was captured
// under. Fork/rewind/compaction/rewrite all move at least one counter, so the
// memo can never serve across a lineage change.
type controllerSnapshotMemoKey struct {
	executor          *agent.Agent
	sessionPath       string
	transcriptVersion uint64
	projectionVersion uint64
	compactionGen     uint64
}

// contextSnapshotMemo (tl2255) memoizes whole ContextMaintenanceSnapshot
// results on the controller, keyed on controllerSnapshotMemoKey, and
// singleflights concurrent same-key computes — an unchanged transcript answers
// in lock time and the executor's compute only runs when the key moved.
//
// tl2672 SWR: on a live session the key moves between EVERY pair of reads, so
// each miss paid a synchronous full compute that a real machine turns into
// 2s-cap timeouts (compaction replay / provider streaming / save contention,
// 20270102 现场). Once the last synchronous compute is known-slow
// (lastComputeTook ≥ contextSnapshotSWRThreshold), a key-moved read returns
// the armed snapshot immediately (last-known value) and refreshes on a
// throttled background singleflight; small sessions keep the synchronous
// shape. Failure semantics unchanged: only COMPLETED computes land, and the
// desktop 2s cap / notice fallback stay untouched (task 882).
type contextSnapshotMemo struct {
	mu    sync.Mutex
	armed bool
	key   controllerSnapshotMemoKey
	snap  agent.ContextMaintenanceSnapshot
	// tl2672 SWR bookkeeping: last synchronous compute duration (the
	// do-not-block-again signal) and last refresh finish time (the throttle).
	lastComputeTook time.Duration
	lastRefreshAt   time.Time

	// singleflight: one owner computes per key; concurrent same-key callers
	// wait for done and re-read the memo (验收 5 — 并发同 version 读数单飞).
	computing   bool
	inflightKey controllerSnapshotMemoKey
	done        chan struct{}
}

// contextSnapshotSWRThreshold is the known-slow compute line: at or above it,
// key-moved reads switch to last-known + background refresh. 300ms is well
// under the desktop 2s cap and far above small-session computes.
const contextSnapshotSWRThreshold = 300 * time.Millisecond

// contextSnapshotSWRRefreshMinInterval throttles background refreshes on a
// live session: at most one refresh per interval, so the singleflight never
// spins hot while the key moves every few milliseconds.
const contextSnapshotSWRRefreshMinInterval = 500 * time.Millisecond

// lookup returns the memoized snapshot when the key matches.
func (m *contextSnapshotMemo) lookup(key controllerSnapshotMemoKey) (agent.ContextMaintenanceSnapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.armed && m.key == key {
		return m.snap, true
	}
	return agent.ContextMaintenanceSnapshot{}, false
}

// contextMaintenanceSnapshotMemoized is the memoizing/singleflight body behind
// Controller.ContextMaintenanceSnapshot.
func (c *Controller) contextMaintenanceSnapshotMemoized() agent.ContextMaintenanceSnapshot {
	if c.executor == nil {
		return agent.ContextMaintenanceSnapshot{}
	}
	return c.ctxSnapshotMemo.get(c.contextSnapshotMemoKey, c.executor.ContextMaintenanceSnapshot)
}

func (m *contextSnapshotMemo) get(currentKey func() controllerSnapshotMemoKey, compute func() agent.ContextMaintenanceSnapshot) agent.ContextMaintenanceSnapshot {
	key := currentKey()
	if snap, ok := m.lookup(key); ok {
		return snap
	}
	// tl2672 SWR: a known-slow compute behind a moved key answers from the
	// armed last-known snapshot and refreshes in the background instead of
	// blocking the read (semantics contract on the type comment).
	if snap, ok := m.staleWhileRevalidate(key, compute); ok {
		return snap
	}
	for {
		m.mu.Lock()
		if snap, ok := m.lookupLocked(key); ok {
			m.mu.Unlock()
			return snap
		}
		if m.computing && m.inflightKey == key {
			// Someone is already computing THIS key: wait for the broadcast,
			// then re-read (the owner stores the result before closing done).
			done := m.done
			m.mu.Unlock()
			<-done
			key = currentKey()
			continue
		}
		// Become the owner.
		m.computing = true
		m.inflightKey = key
		done := make(chan struct{})
		m.done = done
		m.mu.Unlock()

		started := time.Now()
		snap := compute()
		took := time.Since(started)
		// tl2672: remember how expensive the synchronous compute was — the
		// SWR gate keys on this, so a session whose reads are cheap keeps the
		// synchronous tl2255 shape forever.
		m.mu.Lock()
		m.lastComputeTook = took
		m.mu.Unlock()

		// Re-read the key AFTER the compute: if the transcript moved under us
		// the snapshot describes the older moment, so it must NOT enter the
		// memo under the newer key (正确性优先：宁可下次重算，不可错键存真).
		landed := false
		nowKey := currentKey()
		m.mu.Lock()
		if m.done == done {
			if nowKey == key {
				m.armed = true
				m.key = key
				m.snap = snap
				landed = true
			}
			m.computing = false
		}
		close(done)
		m.mu.Unlock()
		// tl2255 观测口: one Debug line per real compute (miss), keyed and
		// timed. Debug level on purpose — the healthy path hits the memo and
		// must stay log-silent, while装机开 debug 即可读出每次真算的耗时
		// (改前/改后打点读数口).
		slog.Debug("control: context snapshot memo compute",
			"took_ms", took.Round(time.Millisecond).Milliseconds(),
			"memo_landed", landed,
			"transcript_version", key.transcriptVersion,
			"projection_version", key.projectionVersion,
			"compaction_gen", key.compactionGen,
			"session", key.sessionPath)
		return snap
	}
}

// staleWhileRevalidate serves a key-moved read from the armed last-known
// snapshot when the last synchronous compute is known-slow, launching (or
// riding) the throttled background refresh. ok=false = gate did not fire.
func (m *contextSnapshotMemo) staleWhileRevalidate(key controllerSnapshotMemoKey, compute func() agent.ContextMaintenanceSnapshot) (agent.ContextMaintenanceSnapshot, bool) {
	m.mu.Lock()
	if !m.armed || m.lastComputeTook < contextSnapshotSWRThreshold {
		m.mu.Unlock()
		return agent.ContextMaintenanceSnapshot{}, false
	}
	if m.computing {
		// A refresh is already in flight — serve the armed value, never spin
		// a second owner.
		snap := m.snap
		m.mu.Unlock()
		return snap, true
	}
	if time.Since(m.lastRefreshAt) < contextSnapshotSWRRefreshMinInterval {
		// Throttled: serve the armed value without refreshing. The staleness
		// window is bounded by (min interval + one compute); the desktop 2s
		// fallback stays the outer net.
		snap := m.snap
		m.mu.Unlock()
		return snap, true
	}
	// Launch the background refresh. The compute runs OUTSIDE m.mu; the
	// landing records armed.key = the key the snapshot was computed under, so
	// the strict-equality hot path never serves a mismatched value.
	snap := m.snap
	m.computing = true
	m.inflightKey = key
	done := make(chan struct{})
	m.done = done
	m.mu.Unlock()
	go func() {
		started := time.Now()
		fresh := compute()
		took := time.Since(started)
		// The snapshot describes the transcript as of `key` (captured before
		// the compute), regardless of how far the key moved during it.
		m.mu.Lock()
		if m.done == done {
			m.lastComputeTook = took
			m.lastRefreshAt = time.Now()
			m.armed = true
			m.key = key
			m.snap = fresh
			m.computing = false
			close(done)
		}
		m.mu.Unlock()
		slog.Debug("control: context snapshot memo swr refresh",
			"took_ms", took.Round(time.Millisecond).Milliseconds(),
			"transcript_version", key.transcriptVersion,
			"projection_version", key.projectionVersion,
			"compaction_gen", key.compactionGen,
			"session", key.sessionPath)
	}()
	return snap, true
}

// lookupLocked is lookup without locking; the caller holds m.mu.
func (m *contextSnapshotMemo) lookupLocked(key controllerSnapshotMemoKey) (agent.ContextMaintenanceSnapshot, bool) {
	if m.armed && m.key == key {
		return m.snap, true
	}
	return agent.ContextMaintenanceSnapshot{}, false
}

// contextSnapshotMemoKey captures the current invalidation key.
func (c *Controller) contextSnapshotMemoKey() controllerSnapshotMemoKey {
	tv, pv, gen := c.executor.ContextUsageMemoKey()
	return controllerSnapshotMemoKey{
		executor:          c.executor,
		sessionPath:       c.SessionPath(),
		transcriptVersion: tv,
		projectionVersion: pv,
		compactionGen:     gen,
	}
}
