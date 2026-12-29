package control

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

func TestTryHoldIdleForCloseTL2514(t *testing.T) {
	c, done := newSyncTurnProbeController(t)
	assertBusy := func(phase string) {
		t.Helper()
		if release, held := c.TryHoldIdleForClose(); held {
			if release != nil {
				release()
			}
			t.Fatalf("close acquired during %s", phase)
		}
	}

	release, held := c.TryHoldIdleForClose()
	if !held || release == nil {
		t.Fatal("idle controller did not grant a close hold")
	}
	defer release()
	assertBusy("another close hold")

	var entered atomic.Bool
	unexpected := func(context.Context) error {
		entered.Store(true)
		return nil
	}
	err := c.runSynchronousTurn(context.Background(), func() error {
		entered.Store(true)
		return nil
	}, unexpected)
	if err == nil || entered.Load() {
		t.Fatal("synchronous admission crossed the close hold")
	}
	if got := c.runGuarded(unexpected); got == turnStarted || got == turnParked {
		t.Fatalf("guarded turn accepted during close: %v", got)
	}
	if got := c.runGuardedOrPark(unexpected); got == turnStarted || got == turnParked {
		t.Fatalf("parkable turn accepted during close: %v", got)
	}
	release()
	if second, ok := c.TryHoldIdleForClose(); !ok {
		t.Fatal("close hold not released")
	} else {
		// A duplicate release from the first attempt cannot clear another
		// caller's reservation.
		release()
		assertBusy("another owner's close hold")
		second()
	}

	// A rejected competing hold must not strand the gate after release.
	ran := false
	err = c.runSynchronousTurn(context.Background(), nil, func(context.Context) error {
		ran = true
		assertBusy("synchronous turn")
		return nil
	})
	if err != nil || !ran {
		t.Fatalf("synchronous turn after release: ran=%v err=%v", ran, err)
	}

	started := make(chan struct{})
	resume := make(chan struct{})
	finish := sync.OnceFunc(func() { close(resume) })
	defer finish()
	if got := c.runGuarded(func(context.Context) error {
		close(started)
		<-resume
		return nil
	}); got != turnStarted {
		t.Fatalf("guarded admission after release = %v, want turnStarted", got)
	}
	waitForSignal(t, "guarded turn did not start", started)
	assertBusy("guarded turn")
	finish()
	waitTurnDoneEvent(t, done)
	if boundary, ok := c.TurnFinishingDone(); ok {
		waitForSignal(t, "TurnDone fan-out did not finish", boundary)
	}
	if entered.Load() {
		t.Fatal("rejected body replayed after close hold was released")
	}
	again, held := c.TryHoldIdleForClose()
	if !held || again == nil {
		t.Fatal("close hold unavailable after both turns finished")
	}
	again()
}
