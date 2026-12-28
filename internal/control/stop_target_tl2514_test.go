package control

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

func TestCancelStopIfTurnTL2514(t *testing.T) {
	dir := t.TempDir()
	done := make(chan struct{}, 2)
	var binding sync.Mutex
	var notices atomic.Int32
	var c *Controller
	c = New(Options{
		SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"),
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.TurnDone {
				done <- struct{}{}
			}
			if e.Kind != event.TurnStatusChanged || e.Status != event.TurnCancelling {
				return
			}
			// A synchronous desktop subscriber must be able to take the binding
			// lock and read the controller again. Bound the probe even on failure.
			notices.Add(1)
			if !binding.TryLock() {
				t.Error("binding still locked during cancellation notification")
				return
			}
			defer binding.Unlock()
			read := make(chan struct{})
			go func() {
				c.RuntimeStatus()
				close(read)
			}()
			select {
			case <-read:
			case <-time.After(controlTestReceiveWindow):
				t.Error("RuntimeStatus blocked in cancellation notification")
			}
		}),
	})
	t.Cleanup(c.Close)
	var acquired atomic.Int32
	lockBinding := func() func() {
		if !binding.TryLock() {
			t.Error("previous binding lock not released")
			return nil
		}
		acquired.Add(1)
		return binding.Unlock
	}
	start := func() (string, context.Context, func()) {
		t.Helper()
		started := make(chan context.Context, 1)
		release := make(chan struct{})
		if c.runGuarded(func(ctx context.Context) error {
			started <- ctx
			<-release // Simulate a tool that ignores graceful cancellation.
			return ctx.Err()
		}) != turnStarted {
			t.Fatal("turn admission failed")
		}
		finish := sync.OnceFunc(func() {
			close(release)
			waitForSignal(t, "turn did not finish", done)
			if boundary, ok := c.TurnFinishingDone(); ok {
				waitForSignal(t, "TurnDone fan-out did not finish", boundary)
			}
		})
		t.Cleanup(finish)
		ctx := waitForValue(t, "turn did not start", started)
		id := c.RuntimeStatus().TurnID
		if id == "" || agent.StopForceDone(ctx) == nil {
			t.Fatal("missing active ledger ID or independent force signal")
		}
		return id, ctx, finish
	}
	reject := func(id string, lock func() func()) {
		t.Helper()
		before, count := c.RuntimeStatus(), notices.Load()
		if level, matched := c.CancelStopIfTurn(id, c.SessionPath(), lock); matched {
			t.Fatalf("unexpected match for %q at level %d", id, level)
		}
		after := c.RuntimeStatus()
		if before.TurnID != after.TurnID || before.StopLevel != after.StopLevel ||
			before.StopDeadlineUnix != after.StopDeadlineUnix || before.CancelRequested != after.CancelRequested ||
			before.PendingPrompt != after.PendingPrompt || notices.Load() != count {
			t.Fatalf("rejected stop for %q changed state: before %+v, after %+v", id, before, after)
		}
	}
	press := func(id string, ctx context.Context, want int) {
		t.Helper()
		count, locks := notices.Load(), acquired.Load()
		level, matched := c.CancelStopIfTurn(id, c.SessionPath(), lockBinding)
		if acquired.Load() == locks || !binding.TryLock() {
			t.Fatalf("L%d did not acquire and release the binding", want)
		}
		binding.Unlock()
		st := c.RuntimeStatus()
		if !matched || level != want || st.StopLevel != want || ctx.Err() != context.Canceled ||
			(st.StopDeadlineUnix > 0) != (want == StopLevelGrace) || notices.Load() == count {
			t.Fatalf("want L%d, got level=%d matched=%v ctx=%v status=%+v", want, level, matched, ctx.Err(), st)
		}
		select {
		case <-agent.StopForceDone(ctx):
			if want != StopLevelForce {
				t.Fatalf("premature force at L%d", want)
			}
		default:
			if want == StopLevelForce {
				t.Fatal("L3 did not signal force")
			}
		}
	}

	old, first, finish := start()
	press(old, first, StopLevelNormal)
	press(old, first, StopLevelGrace)
	c.mu.Lock()
	oldTimer := stopRequest{level: StopLevelForce, automatic: true, epoch: c.stopTurn.epoch}
	c.mu.Unlock()
	finish()
	reject(old, lockBinding)

	current, second, _ := start()
	if current == old {
		t.Fatal("ledger reused the previous turn ID")
	}
	invalid := func() func() { return nil }
	approval, reply := c.approval.register("bash", "new turn", "tl2514")
	reject("", lockBinding)
	reject(old, lockBinding)
	reject(current, invalid)
	if second.Err() != nil || c.approval.peek(approval).reply != reply {
		t.Fatal("stale stop cancelled the new turn or removed its approval")
	}
	select {
	case <-reply:
		t.Fatal("stale stop answered the new approval")
	default:
	}
	press(current, second, StopLevelNormal)
	if c.approval.peek(approval).reply != nil {
		t.Fatal("matched stop did not clear the current approval")
	}
	reject(current, invalid)
	press(current, second, StopLevelGrace)
	// Both turns reached L2. A delayed third press for the first turn
	// must not fire the second turn's independent executor force signal.
	if _, ok := c.advanceStop(oldTimer); ok {
		t.Fatal("the old timer advanced the replacement at the same level")
	}
	reject(old, lockBinding)
	reject(current, invalid)
	select {
	case <-agent.StopForceDone(second):
		t.Fatal("stale or unbound L3 forced the replacement turn")
	default:
	}
	press(current, second, StopLevelForce)
}

func startGraceTurnTL2514(t *testing.T, c *Controller, done <-chan event.Event) (string, <-chan struct{}) {
	t.Helper()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	if c.runGuarded(func(ctx context.Context) error {
		started <- ctx
		<-release
		return ctx.Err()
	}) != turnStarted {
		t.Fatal("replacement turn was not admitted")
	}
	t.Cleanup(func() {
		close(release)
		waitTurnDoneEvent(t, done)
		if boundary, ok := c.TurnFinishingDone(); ok {
			waitForSignal(t, "TurnDone fan-out did not finish", boundary)
		}
	})
	ctx := waitForValue(t, "guarded turn did not start", started)
	id, force := c.RuntimeStatus().TurnID, agent.StopForceDone(ctx)
	if id == "" || force == nil {
		t.Fatal("missing turn ID or force signal")
	}
	for _, want := range []int{StopLevelNormal, StopLevelGrace} {
		if level, ok := c.CancelStopIfTurn(id, c.SessionPath(), func() func() { return func() {} }); !ok || level != want {
			t.Fatalf("expected L%d, got level=%d matched=%v", want, level, ok)
		}
	}
	select {
	case <-force:
		t.Fatal("force fired before third press")
	default:
	}
	return id, force
}

func TestCancelStopIfTurnAfterAbandonedSyncFinishTL2514(t *testing.T) {
	c, done := newSyncTurnProbeController(t)
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	returned := make(chan error, 1)
	go func() {
		returned <- c.runSynchronousTurn(context.Background(), nil, func(ctx context.Context) error {
			started <- ctx
			<-release
			return ctx.Err()
		})
	}()
	finishA := sync.OnceFunc(func() {
		close(release)
		waitForValue(t, "abandoned synchronous turn did not return", returned)
	})
	t.Cleanup(finishA)
	a := waitForValue(t, "synchronous turn did not start", started)
	// The synchronous path never begins a ledger turn. Backdate its quiet
	// anchor while the body is parked instead of waiting for a real stall.
	c.liveness.reset(time.Now().Add(-time.Hour))
	if healed, _ := c.HealStalledRunning(time.Minute); !healed || a.Err() != context.Canceled {
		t.Fatal("synchronous turn A was not abandoned")
	}
	id, force := startGraceTurnTL2514(t, c, done)
	finishA()
	if st := c.RuntimeStatus(); !st.Running || st.TurnID != id || st.StopLevel != StopLevelGrace {
		t.Errorf("A's late cleanup changed B at L2: %+v", st)
	}
	if level, ok := c.CancelStopIfTurn(id, c.SessionPath(), func() func() { return func() {} }); !ok || level != StopLevelForce {
		t.Fatalf("B lost its third press after A returned: level=%d matched=%v", level, ok)
	}
	waitForSignal(t, "B did not receive force", force)
}

func TestCancelStopIfTurnForceBeforePromptUnlockTL2514(t *testing.T) {
	c, done := newSyncTurnProbeController(t)
	id, force := startGraceTurnTL2514(t, c, done)
	c.promptResolveMu.Lock()
	result := make(chan bool, 1)
	go func() {
		level, ok := c.CancelStopIfTurn(id, c.SessionPath(), func() func() { return func() {} })
		result <- ok && level == StopLevelForce
	}()
	// Stay inside the automatic grace deadline so its timer cannot supply
	// the signal that must come from this explicit third press.
	select {
	case <-force:
	case <-time.After(stopForceGrace / 2):
		t.Error("L3 force waited for the approval lock")
	}
	c.promptResolveMu.Unlock()
	if !waitForValue(t, "third press did not return after approval unlock", result) {
		t.Fatal("third press did not match L3")
	}
}
