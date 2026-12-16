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
// singleflights concurrent same-key computes. This is the biggest leg of the
// 7-15s tab-switch gauge read (issue #51): the desktop polls this binding from
// the switch-tab ancillary batch AND the 60s usage poll, and every poll used
// to re-walk the full transcript (snapshot copy, token estimates, and — before
// the tl2255 agent-side validity memo — the full covered-prefix hash). With
// the memo, an unchanged transcript answers in lock time and the executor's
// ContextMaintenanceSnapshot only runs when the key actually moved.
//
// Failure semantics: the memo only ever stores a COMPLETED compute. A compute
// that is slow simply delays the store; callers time out above (the desktop
// 2s cap) and fall back to their own last-good read, and the finished compute
// still lands in the memo for the next caller — a slow-but-true read is never
// lost, and a failed/abandoned read never poisons the cache (验收 4).
type contextSnapshotMemo struct {
	mu    sync.Mutex
	armed bool
	key   controllerSnapshotMemoKey
	snap  agent.ContextMaintenanceSnapshot

	// singleflight: one owner computes per key; concurrent same-key callers
	// wait for done and re-read the memo (验收 5 — 并发同 version 读数单飞).
	computing   bool
	inflightKey controllerSnapshotMemoKey
	done        chan struct{}
}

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
	key := c.contextSnapshotMemoKey()
	if snap, ok := c.ctxSnapshotMemo.lookup(key); ok {
		return snap
	}
	for {
		c.ctxSnapshotMemo.mu.Lock()
		if snap, ok := c.ctxSnapshotMemo.lookupLocked(key); ok {
			c.ctxSnapshotMemo.mu.Unlock()
			return snap
		}
		if c.ctxSnapshotMemo.computing && c.ctxSnapshotMemo.inflightKey == key {
			// Someone is already computing THIS key: wait for the broadcast,
			// then re-read (the owner stores the result before closing done).
			done := c.ctxSnapshotMemo.done
			c.ctxSnapshotMemo.mu.Unlock()
			<-done
			continue
		}
		// Become the owner.
		c.ctxSnapshotMemo.computing = true
		c.ctxSnapshotMemo.inflightKey = key
		c.ctxSnapshotMemo.done = make(chan struct{})
		c.ctxSnapshotMemo.mu.Unlock()

		started := time.Now()
		snap := c.executor.ContextMaintenanceSnapshot()
		took := time.Since(started)

		// Re-read the key AFTER the compute: if the transcript moved under us
		// the snapshot describes the older moment, so it must NOT enter the
		// memo under the newer key (正确性优先：宁可下次重算，不可错键存真).
		landed := false
		nowKey := c.contextSnapshotMemoKey()
		c.ctxSnapshotMemo.mu.Lock()
		if nowKey == key {
			c.ctxSnapshotMemo.armed = true
			c.ctxSnapshotMemo.key = key
			c.ctxSnapshotMemo.snap = snap
			landed = true
		}
		c.ctxSnapshotMemo.computing = false
		close(c.ctxSnapshotMemo.done)
		c.ctxSnapshotMemo.mu.Unlock()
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
