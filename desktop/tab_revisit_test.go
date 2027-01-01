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
	leave, _ := a.armTabEviction(tab.ID)
	available := true
	checks := 0
	policy := tabRevisitPolicy{duration: time.Minute, check: time.Millisecond, headroom: func() bool {
		checks++
		return available
	}}
	a.ctx = context.Background()
	first := a.evictIdleTabRuntimeUnderBarrier(leave, policy)
	if !first || tab.Ctrl == nil || policy.reserve(a) {
		t.Fatal("exactly one warm slot must be held")
	}
	a.activeTabID = tab.ID
	policy.wait(a, leave)
	if a.tabRevisitOccupied.Load() {
		t.Fatal("slot leaked on revisit")
	}
	runIdleTabEviction(a, leave, tabRevisitPolicy{})
	if tab.Ctrl == nil {
		t.Fatal("active tab was released")
	}
	a.activeTabID = "other"
	newer, _ := a.armTabEviction(tab.ID)
	runIdleTabEviction(a, leave, policy)
	if a.tabRevisitOccupied.Load() || tab.Ctrl == nil {
		t.Fatal("stale leave captured slot or evicted tab")
	}
	checks = 0
	policy.headroom = func() bool { checks++; return checks == 1 }
	runIdleTabEviction(a, newer, policy)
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
	leave, _ := a.armTabEviction(tab.ID)
	policy := tabRevisitPolicy{duration: 15 * time.Millisecond, check: time.Millisecond, headroom: func() bool { return true }}
	start := time.Now()
	runIdleTabEviction(a, leave, policy)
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
	if policy.wait(a, idleTabLeave{}) || a.tabRevisitOccupied.Load() {
		t.Fatal("shutdown left a pending eviction or retained slot")
	}
}

func TestTL2557SingleLazyBuildClaim(t *testing.T) {
	a := NewApp()
	tab := &WorkspaceTab{ID: "lazy", SessionGeneration: 4}
	a.tabs[tab.ID] = tab
	a.activeTabID = tab.ID
	a.tabEvictionLeaveSeq = map[string]uint64{tab.ID: 5}
	leave := idleTabLeave{id: tab.ID, tab: tab, seq: 5, generation: 4}
	activation := pendingLazyBuildLocked(tab)
	recovery := &lazyTabBuild{generation: leave.generation, leave: &leave}
	if activation == nil {
		t.Fatal("missing cold activation")
	}
	// Two readers both observed the same skeleton before either could build.
	for _, requests := range [][2]*lazyTabBuild{{activation, recovery}, {recovery, activation}} {
		_, cancel := context.WithCancel(context.Background())
		generation, ok := a.claimTabBuild(tab, cancel, requests[0])
		wait := tab.BuildDone
		if !ok || wait == nil {
			cancel()
			t.Fatal("first lazy claim failed")
		}
		if _, duplicate := a.claimTabBuild(tab, func() {}, requests[1]); duplicate ||
			wait != tab.BuildDone || generation != tab.BuildGeneration || generation != tab.BuildDoneGen {
			cancel()
			t.Fatal("late claim displaced a pending build")
		}
		select {
		case <-wait:
			cancel()
			t.Fatal("late claim woke an unrelated waiter")
		default:
		}
		cancel()
		tab.BuildCancel = nil
		a.closeTabBuildDone(tab, generation)
	}
	a.tabEvictionLeaveSeq[tab.ID]++
	if _, ok := a.claimTabBuild(tab, func() {}, recovery); ok {
		t.Fatal("old leave was reused")
	}
	tab.SessionGeneration++
	if _, ok := a.claimTabBuild(tab, func() {}, activation); ok {
		t.Fatal("old activation built the rebound tab")
	}
}
