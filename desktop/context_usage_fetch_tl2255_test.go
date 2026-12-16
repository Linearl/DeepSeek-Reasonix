package main

import (
	"testing"
	"time"

	"reasonix/internal/control"
)

// tl2255IdentityHarness builds the context-usage fixture with the tab's
// session-path mirror synced to the controller's real persistence path — the
// same sync tabSyncTelemetryToSession performs in production — so cache
// identity semantics are exercisable. Returns the identity the controller
// (and therefore the cache entries) will carry.
func tl2255IdentityHarness(t *testing.T) (*contextUsageFixture, string) {
	t.Helper()
	f := newContextUsageFixture(t)
	path := f.tab.Ctrl.SessionPath()
	f.tab.SessionPath = path
	return f, path
}

// TestTL2255ContextUsageCacheIdentityMismatchMisses is 破坏即红② (desktop
// shape): a cache entry computed against session A must NOT serve session B
// on the same tab — a controller rotation / recovery fork must never inherit
// the replaced session's gauge. An implementation that keys on tabID alone
// serves A's numbers here and fails.
func TestTL2255ContextUsageCacheIdentityMismatchMisses(t *testing.T) {
	f, pathA := tl2255IdentityHarness(t)
	pathB := pathA + ".rotated"
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute { return contextComputeFor(1234) }
	if got := f.app.ContextUsageForTab(f.tab.ID); got.Used != 1234 {
		t.Fatalf("priming read used = %d, want 1234", got.Used)
	}

	// Same tab, DIFFERENT session (rotation/rebind): the fallback lookup (the
	// ctrl==nil window an evicted tab sits in) must miss — no numbers cross
	// the session boundary.
	f.tab.SessionPath = pathB
	if _, _, ok := f.app.cachedContextUsageForTab(f.tab.ID, pathB); ok {
		t.Fatal("cache served session A's entry to session B (cross-session leak)")
	}
	// The old session's entry is still there for ITS identity.
	if _, _, ok := f.app.cachedContextUsageForTab(f.tab.ID, pathA); !ok {
		t.Fatal("session A's own entry vanished after an unrelated identity lookup")
	}
}

// TestTL2255ContextUsageCacheEmptyIdentityNeverMatches pins the conservative
// leg: an unidentified session (empty persistence path) never inherits any
// cached numbers.
func TestTL2255ContextUsageCacheEmptyIdentityNeverMatches(t *testing.T) {
	f, pathA := tl2255IdentityHarness(t)
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute { return contextComputeFor(1234) }
	if got := f.app.ContextUsageForTab(f.tab.ID); got.Used != 1234 {
		t.Fatalf("priming read used = %d, want 1234", got.Used)
	}
	if _, _, ok := f.app.cachedContextUsageForTab(f.tab.ID, ""); ok {
		t.Fatal("empty identity matched a cached entry; unidentified sessions must not inherit gauges")
	}
	_ = pathA
}

// TestTL2255TimeoutReadDoesNotPolluteCache pins acceptance row 4: while the
// read is still running past the cap, the fallback serves the cached value
// and the cache still holds that OLD value (the timed-out read has not
// landed); when the late read finally completes, it lands (as fresh as the
// source allows) under its session identity.
func TestTL2255TimeoutReadDoesNotPolluteCache(t *testing.T) {
	f, pathA := tl2255IdentityHarness(t)
	release := make(chan struct{})
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute { return contextComputeFor(1234) }
	if got := f.app.ContextUsageForTab(f.tab.ID); got.Used != 1234 {
		t.Fatalf("priming read used = %d, want 1234", got.Used)
	}

	// A hung read: the timeout must serve the cache and NOT overwrite it.
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute {
		<-release
		return contextComputeFor(999)
	}
	t.Cleanup(func() { close(release) })
	if got := f.app.ContextUsageForTab(f.tab.ID); got.Used != 1234 {
		t.Fatalf("timeout fallback used = %d, want cached 1234", got.Used)
	}
	if cached, _, ok := f.app.cachedContextUsageForTab(f.tab.ID, pathA); !ok || cached.used != 1234 {
		t.Fatalf("cache after timeout = %d (ok=%t), want untouched 1234 — a timed-out read must not pollute the cache", cached.used, ok)
	}
}

// TestTL2255LateReadLandsUnderItsIdentity pins the completion semantics: the
// abandoned (timed-out) read still lands in the cache when it finishes, and
// it lands under the session identity it was computed against.
func TestTL2255LateReadLandsUnderItsIdentity(t *testing.T) {
	f, pathA := tl2255IdentityHarness(t)
	release := make(chan struct{})
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute { return contextComputeFor(1234) }
	if got := f.app.ContextUsageForTab(f.tab.ID); got.Used != 1234 {
		t.Fatalf("priming read used = %d, want 1234", got.Used)
	}

	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute {
		<-release
		return contextComputeFor(999)
	}
	got := f.app.ContextUsageForTab(f.tab.ID) // times out, serves 1234
	if got.Used != 1234 {
		t.Fatalf("timeout fallback used = %d, want cached 1234", got.Used)
	}
	close(release)
	// Wait for the late read to land (the bounded goroutine stores it).
	deadline := time.Now().Add(2 * time.Second)
	for {
		if cached, _, ok := f.app.cachedContextUsageForTab(f.tab.ID, pathA); ok && cached.used == 999 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("late read never landed in the cache under its session identity")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
