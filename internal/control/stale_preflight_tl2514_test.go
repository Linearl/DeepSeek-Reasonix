package control

import (
	"context"
	"sync"
	"testing"
	"time"

	"reasonix/internal/event"
)

// An ordinary completion and readmission do not change turnGeneration.
// Pause the watchdog after the notice has drained, outside the coalescer,
// so the old TurnDone and the replacement's admission can both run.
func TestPreflightWatchdogCannotCancelReplacementTL2514(t *testing.T) {
	done := make(chan struct{}, 2)
	c := New(Options{Sink: event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			done <- struct{}{}
		}
	})})
	t.Cleanup(c.Close)

	start := func(failPreflight bool) (context.Context, func()) {
		t.Helper()
		started := make(chan context.Context, 1)
		release := make(chan struct{})
		if c.runGuarded(func(ctx context.Context) error {
			if failPreflight {
				c.sink.Emit(preflightFailureEvent())
			}
			started <- ctx
			<-release
			return ctx.Err()
		}) != turnStarted {
			t.Fatal("turn admission failed")
		}
		finish := sync.OnceFunc(func() {
			close(release)
			waitForSignal(t, "turn completion", done)
			if boundary, ok := c.TurnFinishingDone(); ok {
				waitForSignal(t, "turn completion fan-out", boundary)
			}
		})
		t.Cleanup(finish)
		return waitForValue(t, "turn body", started), finish
	}

	var finishOld func()
	var replacement context.Context
	inner := c.sink
	c.sink = event.FuncSink(func(e event.Event) {
		inner.Emit(e)
		if e.Kind == event.Notice && e.Code == event.NoticeCodeTurnPreflightStallAbort {
			finishOld()
			replacement, _ = start(false)
		}
	})
	_, finishOld = start(true)
	threshold := time.Duration(turnPreflightStallAbortThreshold.Load())
	c.maybeAbortPreflightStalledTurn(time.Now().Add(threshold + time.Second))
	if replacement == nil {
		t.Fatal("watchdog did not reach the abort notice")
	}
	c.mu.Lock()
	marked := c.preflightStallAbort != nil
	c.mu.Unlock()
	status := c.RuntimeStatus()
	if replacement.Err() != nil || marked || status.CancelRequested || status.StopLevel != StopLevelNone {
		t.Fatalf("old watchdog affected replacement: err=%v marked=%v status=%+v", replacement.Err(), marked, status)
	}
}
