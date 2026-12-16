package agent

import (
	"sync"

	"reasonix/internal/provider"
)

// projectionValidityMemo (tl2255) memoizes projectionInvalidReason — the
// covered-prefix verdict — per invalidation key, so UI read paths stop
// re-hashing the entire covered prefix on every redraw. The full-prefix
// coveredPrefixHash (JSON marshal + sha256 over msgs[:covered]) is the
// 7-15s-class leg of a mature-session context read (issue #51, 任务书
// tl2255 evidence #2), and the panel reads it many times per turn against an
// unchanged transcript.
//
// Key correctness argument (same caliber the tl1670 contextUsage memo already
// relies on):
//   - transcriptVersion moves on every in-process Messages mutation (append,
//     rewrite, ReplaceSystemMessage — every Session write path bumps it under
//     s.mu), so equal version ⇒ equal msgs content;
//   - projectionVersion / compactionGen move whenever the compaction state the
//     verdict reads changes (fold install, rebuild, blocked/failed outcome —
//     tl1670: a maintenance outcome advances the generation even when the
//     transcript and the projection version stay put);
//   - projectionInvalidReason is a pure function of (st, msgs) — every helper
//     it calls (coveredPrefixHash, foreignTranscriptPairing,
//     projectionMatchesAfterSystemRefresh, pinnedContextCoverageHash) reads
//     only its arguments.
//   - coveredCount rides the key as a cheap belt-and-suspenders anchor on the
//     st side (it only changes together with the projection).
//
// Through AND failed verdicts are both memoized: a failing sidecar (hash
// mismatch) redraws far more often than a healthy one, and re-hashing a
// known-bad prefix on every gauge redraw buys nothing.
//
// The memo lives on sessionRuntime, so sessionstate.reset clears it on every
// lineage rebind — a new conversation can never inherit the old lineage's
// verdict (the 破坏即红② cross-session shape).
type projectionValidityMemo struct {
	mu      sync.Mutex
	armed   bool
	version uint64 // transcriptVersion
	proj    uint64 // projectionVersion
	gen     uint64 // compaction generation
	covered int    // st.Projection.CoveredCount
	reason  string // "" = valid
}

// lookup returns the memoized verdict when the key matches.
func (m *projectionValidityMemo) lookup(transcriptVersion, projectionVersion, gen uint64, covered int) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.armed && m.version == transcriptVersion && m.proj == projectionVersion && m.gen == gen && m.covered == covered {
		return m.reason, true
	}
	return "", false
}

// store records the verdict for the key. Both pass ("" reason) and failure
// verdicts are recorded.
func (m *projectionValidityMemo) store(transcriptVersion, projectionVersion, gen uint64, covered int, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.armed = true
	m.version = transcriptVersion
	m.proj = projectionVersion
	m.gen = gen
	m.covered = covered
	m.reason = reason
}

// projectionInvalidReasonMemoized is the memoizing read-path twin of
// projectionInvalidReason (tl2255). UI read paths must call THIS; write paths
// and recovery paths (Prepare/preflight/commit/sidecar recovery) keep calling
// projectionInvalidReason directly — there the answer must be freshly computed
// against the exact transcript being written or recovered.
//
// msgsVersion is the transcript version the msgs snapshot was captured under
// (snapshotMessagesVersion); it is the caller's proof that the msgs slice and
// the memo key describe the same transcript moment.
func projectionInvalidReasonMemoized(m *projectionValidityMemo, st CompactionState, msgs []provider.Message, msgsVersion uint64) string {
	// The empty-body branch is O(1) on the st side and version-independent —
	// serve it directly, memo or not.
	if len(st.Projection.Messages) == 0 {
		return projectionFailBodyEmpty
	}
	if m == nil {
		return projectionInvalidReason(st, msgs)
	}
	covered := st.Projection.CoveredCount
	if reason, ok := m.lookup(msgsVersion, st.Projection.ProjectionVersion, st.Generation, covered); ok {
		return reason
	}
	reason := projectionInvalidReason(st, msgs)
	m.store(msgsVersion, st.Projection.ProjectionVersion, st.Generation, covered, reason)
	return reason
}

// ContextUsageMemoKey (tl2255) returns the O(1) invalidation triple for
// controller-side context-read memoization: (transcriptVersion,
// projectionVersion, compactionGeneration). It is the same key the in-agent
// contextUsage token memo (tl1670) uses, exposed so the Controller can cache
// whole ContextMaintenanceSnapshot results without re-reading the transcript.
// All three counters move exactly when a cached snapshot could go stale.
func (a *Agent) ContextUsageMemoKey() (transcriptVersion, projectionVersion, compactionGen uint64) {
	if a == nil {
		return 0, 0, 0
	}
	session := a.Session()
	if session == nil {
		return 0, 0, 0
	}
	tv := session.TranscriptVersion()
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	return tv, a.sess.compactionState.Projection.ProjectionVersion, a.sess.compactionState.Generation
}
