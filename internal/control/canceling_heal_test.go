package control

import (
	"testing"
	"time"
)

// tl2094 tests: the canceling-held leak (the 20261208 field scene — a stop's
// completion loop never cleared the flag, the projection kept
// CancelRequested=true, and the frontend five-state machine held the tab on
// 「运行中」 for 17.8 minutes) is the fourth 579-family shape. The existing
// heals cover finishing-only (796) and wedged-running (1288) bodies; this
// shape has NO live turn at all — running=false + finishing=false +
// canceling=true — so the heal is a pure flag drop plus a projection refresh.
//
// 破坏即红对偶 anchor: removing the sweep-side routing (desktop
// session_collab_foreground_heal_test.go third-shape pin) or gutting
// HealStuckCanceling turns TestHealStuckCancelingReleasesWedgedFlag and the
// desktop routing pin red — the field scene's badge would stick forever.

// wedgeCancelingFlag parks a controller in the field shape: the stop press
// armed the flag, the completion loop never ran its clear, and nothing is
// live. Direct field writes, exactly how the incident's memory looked.
func wedgeCancelingFlag(t *testing.T, heldFor time.Duration) *Controller {
	t.Helper()
	c := New(Options{})
	c.mu.Lock()
	c.canceling = true
	c.cancelingSince = time.Now().Add(-heldFor)
	c.mu.Unlock()
	return c
}

func TestHealStuckCancelingReleasesWedgedFlag(t *testing.T) {
	c := wedgeCancelingFlag(t, 17*time.Minute+50*time.Second)
	defer c.Close()

	if st := c.RuntimeStatus(); !st.CancelRequested || st.CancelRequestedSinceUnix == 0 {
		t.Fatalf("precondition: the wedged shape must project canceling (requested=%v since=%d)", st.CancelRequested, st.CancelRequestedSinceUnix)
	}

	healed, stuck := c.HealStuckCanceling(90 * time.Second)
	if !healed {
		t.Fatal("the field scene's shape must heal")
	}
	if stuck < 90*time.Second {
		t.Fatalf("stuck = %v, want ≥ threshold", stuck)
	}
	st := c.RuntimeStatus()
	if st.CancelRequested || st.CancelRequestedSinceUnix != 0 {
		t.Fatalf("post-heal status = canceling:%v since:%d, want both clear", st.CancelRequested, st.CancelRequestedSinceUnix)
	}
	if snap := c.RuntimeStateSnapshot(); snap.CancelRequested {
		t.Fatalf("projection snapshot still carries CancelRequested=true — the badge would stick")
	}
	// Idempotent: a second heal on a clear flag is a no-op.
	if healed2, _ := c.HealStuckCanceling(90 * time.Second); healed2 {
		t.Fatal("second heal on a released flag must be a no-op")
	}
}

func TestHealStuckCancelingRefusesFreshAnchor(t *testing.T) {
	c := wedgeCancelingFlag(t, 5*time.Second)
	defer c.Close()

	healed, stalled := c.HealStuckCanceling(90 * time.Second)
	if healed || stalled != 0 {
		t.Fatalf("fresh anchor healed (healed=%v stalled=%v) — heal must respect the threshold", healed, stalled)
	}
	if st := c.RuntimeStatus(); !st.CancelRequested {
		t.Fatal("fresh canceling must survive the heal")
	}
}

func TestHealStuckCancelingPreconditions(t *testing.T) {
	t.Run("live running turn refuses", func(t *testing.T) {
		c := wedgeCancelingFlag(t, 10*time.Minute)
		defer c.Close()
		c.mu.Lock()
		c.running = true // the NORMAL canceling face: a stop in progress
		c.mu.Unlock()
		if healed, _ := c.HealStuckCanceling(90 * time.Second); healed {
			t.Fatal("a live running turn must never be healed away")
		}
	})
	t.Run("finishing window refuses", func(t *testing.T) {
		c := wedgeCancelingFlag(t, 10*time.Minute)
		defer c.Close()
		c.mu.Lock()
		c.finishing = true // 796's own shape — HealStuckFinishing owns it
		c.mu.Unlock()
		if healed, _ := c.HealStuckCanceling(90 * time.Second); healed {
			t.Fatal("a finishing window must route to HealStuckFinishing, not here")
		}
	})
	t.Run("live stop escalation refuses", func(t *testing.T) {
		c := wedgeCancelingFlag(t, 10*time.Minute)
		defer c.Close()
		c.mu.Lock()
		c.stopLevel = 1 // 461-P7: the escalation ladder owns its own deadline
		c.mu.Unlock()
		if healed, _ := c.HealStuckCanceling(90 * time.Second); healed {
			t.Fatal("a live stop escalation must never be touched by this heal")
		}
	})
	t.Run("pending approval refuses", func(t *testing.T) {
		c := wedgeCancelingFlag(t, 10*time.Minute)
		defer c.Close()
		c.approval.register("bash", "write output", "test") // approval flow owns its own exits
		if healed, _ := c.HealStuckCanceling(90 * time.Second); healed {
			t.Fatal("a pending approval gate must never be healed away")
		}
	})
	t.Run("parked turns refuse", func(t *testing.T) {
		c := wedgeCancelingFlag(t, 10*time.Minute)
		defer c.Close()
		c.mu.Lock()
		c.parkedTurns = append(c.parkedTurns, parkedTurnEntry{}) // queued work must drain through its own path
		c.mu.Unlock()
		if healed, _ := c.HealStuckCanceling(90 * time.Second); healed {
			t.Fatal("parked turns must never be dropped by this heal")
		}
	})
	t.Run("closed controller refuses", func(t *testing.T) {
		c := wedgeCancelingFlag(t, 10*time.Minute)
		c.Close()
		if healed, _ := c.HealStuckCanceling(90 * time.Second); healed {
			t.Fatal("a closed controller must not heal")
		}
	})
	t.Run("zero threshold refuses", func(t *testing.T) {
		c := wedgeCancelingFlag(t, 10*time.Minute)
		defer c.Close()
		if healed, _ := c.HealStuckCanceling(0); healed {
			t.Fatal("maxAge<=0 must refuse")
		}
	})
}

func TestCancelingSinceAnchorsFollowTheLifecycle(t *testing.T) {
	// The stop press arms the anchor and the completion loop clears it —
	// both ends of the diagnosis chain (fence 生命周期 等待开始/正常清除的
	// canceling 对应面), pinned together so a lifecycle change that drops
	// either end turns this red.
	c := New(Options{})
	defer c.Close()
	c.Submit("work")
	waitControllerRunning(t, c)
	c.Cancel()
	waitIdleAdmission(t, c)

	c.mu.Lock()
	held := c.canceling
	anchored := !c.cancelingSince.IsZero()
	c.mu.Unlock()
	if held {
		t.Fatal("a completed stop loop must clear canceling")
	}
	if anchored {
		t.Fatal("clearing canceling must clear its anchor (a stale anchor reads as a phantom age)")
	}
	st := c.RuntimeStatus()
	if st.CancelRequested || st.CancelRequestedSinceUnix != 0 {
		t.Fatalf("post-completion status = canceling:%v since:%d, want both clear", st.CancelRequested, st.CancelRequestedSinceUnix)
	}
}

// waitControllerRunning polls RuntimeStatus until the turn reports running
// (the Submit path is asynchronous through the admission gate).
func waitControllerRunning(t *testing.T, c *Controller) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c.RuntimeStatus().Running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("submit never reached the running state within 5s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
