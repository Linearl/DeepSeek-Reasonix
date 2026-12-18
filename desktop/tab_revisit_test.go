package main

import (
	"context"
	"testing"
	"time"
)

func TestTL2314Revisit(t *testing.T) {
	path := tl1281SavedSession(t)
	tl1281OverwriteCheckpointGrows(t, path, 33)
	a, tab := tl1281EvictableTab(t, path)
	a.activeTabID = "other"
	_, seq, _ := a.armTabEviction(tab.ID)
	available := true
	checks := 0
	policy := tabRevisitPolicy{duration: time.Minute, check: time.Millisecond, headroom: func() bool {
		checks++
		return available
	}}
	a.ctx = context.Background()
	var first bool
	a.evictIdleTabRuntimeUnderBarrier(tab.ID, tab, seq, func() bool {
		first = policy.reserve(a)
		return first
	})
	if !first || tab.Ctrl == nil || policy.reserve(a) {
		t.Fatal("exactly one warm slot must be held")
	}
	a.activeTabID = tab.ID
	policy.wait(a, tab, tab.ID, seq)
	if a.tabRevisitOccupied.Load() {
		t.Fatal("slot leaked on revisit")
	}
	runIdleTabEviction(a, tab.ID, tab, seq, tabRevisitPolicy{})
	if tab.Ctrl == nil {
		t.Fatal("active tab was released")
	}
	a.activeTabID = "other"
	_, newer, _ := a.armTabEviction(tab.ID)
	runIdleTabEviction(a, tab.ID, tab, seq, policy)
	if a.tabRevisitOccupied.Load() || tab.Ctrl == nil {
		t.Fatal("stale leave captured slot or evicted tab")
	}
	checks = 0
	policy.headroom = func() bool { checks++; return checks == 1 }
	runIdleTabEviction(a, tab.ID, tab, newer, policy)
	if checks < 2 || a.tabRevisitOccupied.Load() || tab.Ctrl != nil {
		t.Fatalf("pressure must end grace and release runtime: %d", checks)
	}
}
func TestTL2314RevisitExpiry(t *testing.T) {
	path := tl1281SavedSession(t)
	tl1281OverwriteCheckpointGrows(t, path, 33)
	a, tab := tl1281EvictableTab(t, path)
	a.activeTabID = "other"
	a.ctx = context.Background()
	_, seq, _ := a.armTabEviction(tab.ID)
	policy := tabRevisitPolicy{duration: 15 * time.Millisecond, check: time.Millisecond, headroom: func() bool { return true }}
	start := time.Now()
	runIdleTabEviction(a, tab.ID, tab, seq, policy)
	if time.Since(start) < policy.duration || a.tabRevisitOccupied.Load() || tab.Ctrl != nil {
		t.Fatal("must evict after one bounded grace period")
	}
}
func TestTL2314RevisitPressureAndCancellation(t *testing.T) {
	a := &App{}
	policy := tabRevisitPolicy{duration: time.Minute, check: time.Minute, headroom: func() bool { return false }}
	if policy.reserve(a) {
		t.Fatal("pressure must not reserve")
	}
	policy.headroom = func() bool { return true }
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	if !policy.reserve(a) {
		t.Fatal("slot unavailable")
	}
	cancel()
	if policy.wait(a, nil, "", 0) || a.tabRevisitOccupied.Load() {
		t.Fatal("shutdown left a pending eviction or retained slot")
	}
}
