package agent

import (
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2255ValidityHarness builds an agent with a sealed valid projection over
// the first `covered` messages, mirroring the recallHarness shape.
func tl2255ValidityHarness(t *testing.T, covered int) (*Agent, []provider.Message) {
	t.Helper()
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "system stays"},
		{Role: provider.RoleUser, Content: "old request about the widget budget"},
		{Role: provider.RoleAssistant, Content: "planning the widget budget"},
		{Role: provider.RoleUser, Content: "live request the fold kept verbatim"},
	}}
	a := New(&fakeProvider{reply: "summarized"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{
		SchemaVersion: compactionStateSchemaCurrent,
		Generation:    3,
		Projection: ContextProjection{
			Messages:          []provider.Message{formatSummaryMessage(SummaryKindFull, "digest of the covered prefix")},
			ProjectionVersion: 7,
			CoveredCount:      covered,
			CoveredPrefixHash: coveredPrefixHash(canonical, covered),
			PinnedContextHash: pinnedContextCoverageHash(canonical, covered),
		},
	}
	a.sess.compactionMu.Unlock()
	return a, canonical
}

// TestTL2255ValidityMemoSameVersionServesMemoizedVerdict pins acceptance row 6:
// a second verdict read at the same key must come from the memo, not from a
// re-hash. The probe mutates the COVERED PREFIX HASH so a real recompute would
// return hash_mismatch — the memo returning the original valid verdict proves
// projectionInvalidReason never ran again.
func TestTL2255ValidityMemoSameVersionServesMemoizedVerdict(t *testing.T) {
	a, canonical := tl2255ValidityHarness(t, 2)
	msgs, version := a.sess.conversation.snapshotMessagesVersion()
	st := a.sess.compactionState

	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs, version); reason != projectionFailNone {
		t.Fatalf("first verdict = %q, want valid", reason)
	}

	// Poison the sealed hash: a fresh projectionInvalidReason run would fail.
	st.Projection.CoveredPrefixHash = "deadbeef-poisoned"
	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs, version); reason != projectionFailNone {
		t.Fatalf("same-key verdict = %q, want the memoized valid verdict (full re-hash ran again)", reason)
	}

	// Sanity: the poisoned state genuinely fails when the memo is bypassed.
	if reason := projectionInvalidReason(st, msgs); reason != projectionFailHashMismatch {
		t.Fatalf("sanity: bypass verdict = %q, want %q", reason, projectionFailHashMismatch)
	}
	_ = canonical
}

// TestTL2255ValidityMemoVersionBumpRecomputes is 破坏即红①: the transcript
// moved (a user message appended, version bumped), so the memo MUST NOT serve
// the old verdict. An implementation that drops the version from the key
// returns the stale valid verdict here and fails.
func TestTL2255ValidityMemoVersionBumpRecomputes(t *testing.T) {
	a, _ := tl2255ValidityHarness(t, 2)
	msgs, version := a.sess.conversation.snapshotMessagesVersion()
	st := a.sess.compactionState

	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs, version); reason != projectionFailNone {
		t.Fatalf("first verdict = %q, want valid", reason)
	}

	// Append a message: content changed ⇒ version changed; the covered prefix
	// (2 messages) is still intact, so the projection stays valid — but the
	// key moved and the memo must recompute (and re-store the valid verdict).
	a.sess.conversation.Add(provider.Message{Role: provider.RoleUser, Content: "new user turn after the seal"})
	msgs2, version2 := a.sess.conversation.snapshotMessagesVersion()
	if version2 == version {
		t.Fatalf("append did not move the transcript version: %d", version2)
	}
	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs2, version2); reason != projectionFailNone {
		t.Fatalf("verdict after append = %q, want valid (prefix unchanged); a stale/mis-keyed memo failed this", reason)
	}

	// Now rewind-style truncation: cut the transcript below the covered count.
	// Content moved again (version bump) and the verdict MUST flip to
	// covered_count_overflow — serving the memoized valid verdict here is the
	// exact "version 已变仍返回旧读数" red shape.
	truncated := msgs2[:1]
	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, truncated, version2+100); reason != projectionFailCoveredOverflow {
		t.Fatalf("verdict after truncation = %q, want %q (stale memo served old read)", reason, projectionFailCoveredOverflow)
	}
}

// TestTL2255ValidityMemoRecordsFailedVerdicts pins "通过/失败都记": a failing
// verdict is memoized too — the next same-key read serves the failure without
// re-hashing (the probe flips the transcript so a real recompute would pass).
func TestTL2255ValidityMemoRecordsFailedVerdicts(t *testing.T) {
	a, canonical := tl2255ValidityHarness(t, 2)
	msgs, version := a.sess.conversation.snapshotMessagesVersion()
	st := a.sess.compactionState
	st.Projection.CoveredPrefixHash = "deadbeef-poisoned" // fail

	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs, version); reason != projectionFailHashMismatch {
		t.Fatalf("first verdict = %q, want %q", reason, projectionFailHashMismatch)
	}

	// Restore the good hash: a fresh recompute would return valid — serving
	// the memoized failure proves failed verdicts are remembered too.
	st.Projection.CoveredPrefixHash = coveredPrefixHash(canonical, 2)
	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs, version); reason != projectionFailHashMismatch {
		t.Fatalf("same-key verdict = %q, want the memoized %q (failed verdict was not memoized)", reason, projectionFailHashMismatch)
	}
}

// TestTL2255ValidityMemoNotSharedAcrossLineages is 破坏即红② (agent shape):
// two lineage memos with equal keys share nothing — a verdict stored in one
// must never answer the other. A package-level single-slot memo fails this.
func TestTL2255ValidityMemoNotSharedAcrossLineages(t *testing.T) {
	a1, _ := tl2255ValidityHarness(t, 2)
	a2, canonical2 := tl2255ValidityHarness(t, 2)

	msgs1, version1 := a1.sess.conversation.snapshotMessagesVersion()
	st1 := a1.sess.compactionState
	if reason := projectionInvalidReasonMemoized(&a1.sess.projValidity, st1, msgs1, version1); reason != projectionFailNone {
		t.Fatalf("lineage 1 first verdict = %q, want valid", reason)
	}

	// Lineage 2: same key numbers (fresh session ⇒ same version counter, same
	// projection version), but a POISONED prefix — the honest verdict fails.
	// Inheriting lineage 1's memo would return valid here.
	st2 := a2.sess.compactionState
	st2.Projection.CoveredPrefixHash = "deadbeef-poisoned"
	if reason := projectionInvalidReasonMemoized(&a2.sess.projValidity, st2, canonical2, version1); reason != projectionFailHashMismatch {
		t.Fatalf("lineage 2 verdict = %q, want %q (cross-lineage memo sharing)", reason, projectionFailHashMismatch)
	}
}

// TestTL2255ValidityMemoClearedOnLineageReset pins the sessionRuntime.reset
// ownership: a SetSession rebind drops the memo, so the new conversation's
// first read recomputes instead of inheriting the replaced lineage's verdict.
func TestTL2255ValidityMemoClearedOnLineageReset(t *testing.T) {
	a, _ := tl2255ValidityHarness(t, 2)
	msgs, version := a.sess.conversation.snapshotMessagesVersion()
	st := a.sess.compactionState
	if reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs, version); reason != projectionFailNone {
		t.Fatalf("first verdict = %q, want valid", reason)
	}

	next := NewSession("fresh conversation")
	a.SetSession(next)
	// The memo slot must be disarmed: a same-shape key on the new lineage has
	// no stored verdict. We observe disarmability through lookup directly.
	if _, ok := a.sess.projValidity.lookup(version, st.Projection.ProjectionVersion, st.Generation, st.Projection.CoveredCount); ok {
		t.Fatal("validity memo survived a lineage reset; the new conversation inherited the old verdict")
	}
}

// TestTL2255ContextUsageMemoKeyMovesOnAppend pins the exported probe: the
// transcriptVersion counter must move on an append, so controller-side
// snapshot memos invalidate on every transcript change.
func TestTL2255ContextUsageMemoKeyMovesOnAppend(t *testing.T) {
	a, _ := tl2255ValidityHarness(t, 2)
	tv, pv, gen := a.ContextUsageMemoKey()
	a.sess.conversation.Add(provider.Message{Role: provider.RoleUser, Content: "one more"})
	tv2, pv2, gen2 := a.ContextUsageMemoKey()
	if tv2 == tv {
		t.Fatalf("transcript version did not move on append: %d → %d", tv, tv2)
	}
	if pv2 != pv || gen2 != gen {
		t.Fatalf("append must not move projection/generation: %d/%d → %d/%d", pv, gen, pv2, gen2)
	}
}
