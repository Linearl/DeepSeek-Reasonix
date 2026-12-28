package control

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestPendingAskTimerBudgetAndBinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const wait = 2 * time.Second
		c, sink := askTimeoutController(t, false, wait)
		defer c.Close()
		c.SetTurnEventRoutingMetadata("timer-budget", "")
		release := make(chan struct{})
		defer synctest.Wait()
		defer close(release)
		done := make(chan error, 1)
		c.runGuarded(func(ctx context.Context) error {
			_, err := c.Ask(ctx, askActivityQuestion())
			done <- err
			<-release
			return err
		})
		synctest.Wait()
		id := pendingIdentityFor(t, c, sink.lastAskID())
		initial, ok := c.PendingAskTimer(id)
		if !ok || initial.Revision != 1 || initial.RemainingMs != wait.Milliseconds() {
			t.Fatalf("initial timer = %+v, ok=%v", initial, ok)
		}
		changes := []func(*PromptIdentity){
			func(p *PromptIdentity) { p.PromptID += "-other" },
			func(p *PromptIdentity) { p.TurnID += "-other" },
			func(p *PromptIdentity) { p.RuntimeEpoch += "-other" },
			func(p *PromptIdentity) { p.Kind = PromptApproval },
		}
		for _, change := range changes {
			wrong := id
			change(&wrong)
			if got, ok := c.PendingAskTimer(wrong); ok {
				t.Fatalf("accepted %+v, got %+v", wrong, got)
			}
		}
		c.promptResolveMu.Lock()
		_, busy := c.PendingAskTimer(id)
		c.promptResolveMu.Unlock()
		if busy {
			t.Fatal("timer visible during decision")
		}
		if err := c.promptOwner.BeginResolve(id); err != nil {
			t.Fatal(err)
		}
		if _, ok := c.PendingAskTimer(id); ok {
			t.Fatal("resolving ask exposed a timer")
		}
		c.promptOwner.Restore(id)
		if again, ok := c.PendingAskTimer(id); !ok || again != initial {
			t.Fatalf("read changed the clock: %+v", again)
		}
		// Deliver a real hover every half-window right up to the absolute cap.
		for n := 1; n < askAutoDecideHoverFactor*2; n++ {
			time.Sleep(wait / 2)
			c.NotifyAskActivity(id.PromptID)
			synctest.Wait()
			got, ok := c.PendingAskTimer(id)
			want := min(wait, askAutoDecideHoverFactor*wait-time.Duration(n)*wait/2)
			if !ok || got.State != "running" || got.Revision != uint64(n+1) || got.RemainingMs != want.Milliseconds() {
				t.Fatalf("hover %d: %+v ok=%v, want %v", n, got, ok, want)
			}
		}
		time.Sleep(wait / 2)
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("sampling or hover extended the absolute deadline")
		}
		if _, ok := c.PendingAskTimer(id); ok {
			t.Fatal("timer after timeout")
		}
	})
}

func TestAskTimerSnapshotDoesNotOutliveWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w askTimerWatch
		if _, ok := w.sample(); ok {
			t.Fatal("not started")
		}
		timer := w.arm(nil, time.Second, time.Time{})
		defer timer.Stop()
		time.Sleep(time.Second)
		if _, ok := w.sample(); ok {
			t.Fatal("expired window while timer delivery pending")
		}
		w.arm(timer, time.Second, time.Time{})
		sample, ok := w.sample()
		if !ok || sample.Revision != 2 || sample.RemainingMs != 1000 {
			t.Fatalf("reset: %+v", sample)
		}
	})
}

// The original Ask loop is the sole writer; readers can only see a complete
// version or no clock while a window is being re-armed.
func TestAskTimerConcurrentReaders(t *testing.T) {
	var w askTimerWatch
	timer := w.arm(nil, time.Hour, time.Time{})
	defer timer.Stop()
	var readers sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		readers.Go(func() {
			<-start
			var last uint64
			for range 1000 {
				sample, ok := w.sample()
				if !ok {
					continue
				}
				running := sample.Revision%2 == 1
				if sample.Revision < last || (running && (sample.State != "running" || sample.RemainingMs <= 0)) ||
					(!running && (sample.State != "paused" || sample.RemainingMs != 0)) {
					t.Errorf("mixed timer state: %+v after %d", sample, last)
					return
				}
				last = sample.Revision
			}
		})
	}
	close(start)
	for range 300 {
		timer.Stop()
		w.pause()
		w.pause()
		w.arm(timer, time.Hour, time.Time{})
	}
	readers.Wait()
	if got, ok := w.sample(); !ok || got.Revision != 601 {
		t.Fatalf("reads or duplicate pauses advanced revision: %+v", got)
	}
}
