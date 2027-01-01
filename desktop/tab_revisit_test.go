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
	// tl2557 ported to the reserve API: the branch's snapshot+claim pair
	// becomes a single reservation under the checking lock, but the same
	// semantics must hold — the first reader to reserve wins, the late
	// reserve is rejected by the pending build (BuildCancel) and must not
	// displace the winner's completion channel or generation.
	reserveActivation := func() bool { return reserveLazyTabBuildLocked(a, tab, true) != nil }
	reserveRecovery := func() bool { return reserveIdleEvictionWakeLocked(a, tab, &leave) != nil }
	for _, requests := range [][2]func() bool{{reserveActivation, reserveRecovery}, {reserveRecovery, reserveActivation}} {
		if !requests[0]() {
			t.Fatal("first lazy claim failed")
		}
		generation, wait := tab.BuildGeneration, tab.BuildDone
		if wait == nil {
			t.Fatal("first lazy claim failed")
		}
		if requests[1]() ||
			wait != tab.BuildDone || generation != tab.BuildGeneration || generation != tab.BuildDoneGen {
			t.Fatal("late claim displaced a pending build")
		}
		select {
		case <-wait:
			t.Fatal("late claim woke an unrelated waiter")
		default:
		}
		tab.BuildCancel = nil
		a.closeTabBuildDone(tab, generation)
	}
	a.tabEvictionLeaveSeq[tab.ID]++
	if reserveRecovery() {
		t.Fatal("old leave was reused")
	}
	tab.SessionGeneration++
	// The leave carries the snapshot incarnation; a rebound tab must not be
	// rebuilt from a stale wake.
	if reserveRecovery() {
		t.Fatal("old activation built the rebound tab")
	}
}
