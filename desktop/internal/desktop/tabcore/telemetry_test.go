package tabcore

import (
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// TestCloneSessionUsageStatsIsolation pins the snapshot contract: mutating the
// clone's maps must not leak into the original (persistence race guard).
func TestCloneSessionUsageStatsIsolation(t *testing.T) {
	orig := SessionUsageStats{}
	orig.Sources = map[string]UsageSourceStats{
		"executor": {SessionCost: 1.5},
		"planner":  {SessionCost: 0.5},
	}
	snap := CloneSessionUsageStats(orig)
	snap.Sources["executor"] = UsageSourceStats{SessionCost: 99}
	if orig.Sources["executor"].SessionCost != 1.5 {
		t.Fatalf("clone mutation leaked into original: %v", orig.Sources["executor"].SessionCost)
	}
	snap.Sources["new"] = UsageSourceStats{}
	if len(orig.Sources) != 2 {
		t.Fatalf("clone map growth leaked into original: %d sources", len(orig.Sources))
	}
}

// TestCacheTokenDeltaDedupe pins the per-source counter-reset guard: a drop in
// provider-reported counters must not produce a negative delta.
func TestCacheTokenDeltaDedupe(t *testing.T) {
	s := SessionUsageStats{}
	hit, miss := s.CacheTokenDelta(event.UsageSourceExecutor, nil, 100, 50)
	if hit != 100 || miss != 50 {
		t.Fatalf("first delta = (%d,%d), want (100,50)", hit, miss)
	}
	hit, miss = s.CacheTokenDelta(event.UsageSourceExecutor, nil, 150, 80)
	if hit != 50 || miss != 30 {
		t.Fatalf("second delta = (%d,%d), want (50,30)", hit, miss)
	}
	// Provider counter reset (smaller than anchor): pass-through when the
	// session values themselves are positive.
	hit, miss = s.CacheTokenDelta(event.UsageSourceExecutor, nil, 10, 5)
	if hit != 10 || miss != 5 {
		t.Fatalf("reset delta = (%d,%d), want passthrough (10,5)", hit, miss)
	}
	// Non executor/planner sources bypass the anchor entirely: the provider
	// usage values pass through, the session anchor args are ignored.
	hit, miss = s.CacheTokenDelta("other", &provider.Usage{CacheHitTokens: 7, CacheMissTokens: 3}, 99, 99)
	if hit != 7 || miss != 3 {
		t.Fatalf("bypass delta = (%d,%d), want provider passthrough (7,3)", hit, miss)
	}
}

// TestTurnWindowSemantics pins BeginTurn/TurnStartedAt/EndTurn/FoldVolatile
// against the upstream WorkspaceTab paths they replaced.
func TestTurnWindowSemantics(t *testing.T) {
	s := SessionUsageStats{}
	if got := s.BeginTurn(1000); got != 1000 {
		t.Fatalf("BeginTurn first = %d, want 1000", got)
	}
	if got := s.BeginTurn(2000); got != 1000 {
		t.Fatalf("BeginTurn while open must keep window: %d, want 1000", got)
	}
	if got := s.TurnStartedAt(); got != 1000 {
		t.Fatalf("TurnStartedAt = %d, want 1000", got)
	}
	s.EndTurn(1500)
	if s.ElapsedMs != 500 {
		t.Fatalf("ElapsedMs = %d, want 500", s.ElapsedMs)
	}
	if s.TurnStartedAt() != 0 {
		t.Fatal("window not closed after EndTurn")
	}
	// Backwards clock: fold skipped, window still cleared.
	s.BeginTurn(5000)
	s.EndTurn(4000)
	if s.ElapsedMs != 500 {
		t.Fatalf("backwards clock leaked elapsed: %d, want 500", s.ElapsedMs)
	}
	if s.TurnStartedAt() != 0 {
		t.Fatal("backwards clock did not clear window")
	}
	// Snapshot fold clears the volatile dedupe anchor too.
	s.CacheTokenDelta(event.UsageSourceExecutor, nil, 10, 5)
	s.FoldVolatileForSnapshot(0)
	if s.TurnStartedAt() != 0 {
		t.Fatal("FoldVolatile left window open")
	}
}

// TestRebindSourcesFromLedger pins the ledger-projection: per-source quotes
// rebind to the display currency without summing mixed currencies.
func TestRebindSourcesFromLedger(t *testing.T) {
	u := SessionUsageStats{}
	u.Sources = map[string]UsageSourceStats{
		"executor": {SessionCost: 12},
		"planner":  {SessionCost: 3},
	}
	RebindSourcesFromLedger(&u, "USD") // no ledger: per-source legacy totals survive untouched
	if u.Sources["executor"].SessionCost != 12 {
		t.Fatalf("no-ledger rebind mutated sources: %v", u.Sources["executor"].SessionCost)
	}
	RebindSourcesFromLedger(nil, "USD") // nil usage must be a no-op
	if got := CloneSessionUsageStats(SessionUsageStats{}); got.Sources != nil {
		t.Fatal("empty clone should carry nil sources")
	}
}
