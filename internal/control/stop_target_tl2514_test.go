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

// tl2514 目标保护 × tl2567 单次停止：停止只命中点下时锁定的那个活回合。
// 命中 → 恰好一次取消 + 单一收尾期限；重复 → 同一处理状态（幂等，不再发
// 信号）；目标过期/换轮/绑定错位/迟到定时器 → 一律拒绝，绝不追停新回合。
// （到点自动 force 的时效行为由 stop_escalation_test.go 与 tl2567 多路径
// 文件覆盖；本文件把收尾期限拉满，专测目标身份与幂等。）

func TestCancelStopIfTurnTL2514(t *testing.T) {
	shrinkStopFinalizeForTest(t, time.Hour) // no auto finalization; identity and idempotence only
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
	press := func(id string, ctx context.Context) int64 {
		t.Helper()
		count, locks := notices.Load(), acquired.Load()
		level, matched := c.CancelStopIfTurn(id, c.SessionPath(), lockBinding)
		if acquired.Load() == locks || !binding.TryLock() {
			t.Fatal("the stop did not acquire and release the binding")
		}
		binding.Unlock()
		st := c.RuntimeStatus()
		if !matched || level != StopLevelNormal || st.StopLevel != StopLevelNormal || ctx.Err() != context.Canceled ||
			st.StopDeadlineUnix <= time.Now().Unix() || notices.Load() == count {
			t.Fatalf("want the single stop, got level=%d matched=%v ctx=%v status=%+v", level, matched, ctx.Err(), st)
		}
		select {
		case <-agent.StopForceDone(ctx):
			t.Fatal("the stop must never fire the force signal early (tl2567: 无点击阶梯)")
		default:
		}
		return st.StopDeadlineUnix
	}
	repeat := func(id string, wantDeadline int64) {
		t.Helper()
		count, before := notices.Load(), c.RuntimeStatus()
		level, matched := c.CancelStopIfTurn(id, c.SessionPath(), lockBinding)
		if !matched || level != StopLevelNormal {
			t.Fatalf("repeat = (level %d, matched %v), want the same handling state (%d, true)", level, matched, StopLevelNormal)
		}
		after := c.RuntimeStatus()
		if after.StopLevel != StopLevelNormal || after.StopDeadlineUnix != wantDeadline ||
			notices.Load() != count || before.StopDeadlineUnix != wantDeadline {
			t.Fatalf("repeat mutated the handling state: before %+v, after %+v, notices %d→%d", before, after, count, notices.Load())
		}
	}

	old, first, finish := start()
	deadline := press(old, first)
	repeat(old, deadline)
	c.mu.Lock()
	staleTimer := stopRequest{automatic: true, epoch: c.stopTurn.epoch}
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
	currentDeadline := press(current, second)
	if c.approval.peek(approval).reply != nil {
		t.Fatal("matched stop did not clear the current approval")
	}
	repeat(current, currentDeadline)
	reject(current, invalid)
	// The first turn's auto-finalization timer is stale (its epoch died with
	// the turn). A late automatic request must not transition the replacement
	// turn, let alone fire its independent executor force signal.
	if _, ok := c.requestStop(staleTimer); ok {
		t.Fatal("the stale timer transitioned the replacement turn")
	}
	reject(old, lockBinding)
	select {
	case <-agent.StopForceDone(second):
		t.Fatal("stale or unbound force reached the replacement turn")
	default:
	}
}

// startStopTurnTL2514 starts a plain guarded turn, presses the single stop
// against it and hands back the identity + force channel for deadline tests.
func startStopTurnTL2514(t *testing.T, c *Controller, done <-chan event.Event) (string, context.Context) {
	t.Helper()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	if c.runGuarded(func(ctx context.Context) error {
		started <- ctx
		<-release
		return ctx.Err()
	}) != turnStarted {
		t.Fatal("turn was not admitted")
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
	if level, ok := c.CancelStopIfTurn(id, c.SessionPath(), func() func() { return func() {} }); !ok || level != StopLevelNormal {
		t.Fatalf("expected the single stop, got level=%d matched=%v", level, ok)
	}
	select {
	case <-force:
		t.Fatal("force fired before the deadline")
	default:
	}
	return id, ctx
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
	id, bctx := startStopTurnTL2514(t, c, done)
	finishA()
	if st := c.RuntimeStatus(); !st.Running || st.TurnID != id || st.StopLevel != StopLevelNormal {
		t.Errorf("A's late cleanup changed B's single stop: %+v", st)
	}
	select {
	case <-agent.StopForceDone(bctx):
		t.Fatal("A's late cleanup fired B's force signal")
	default:
	}
	if st := c.RuntimeStatus(); st.StopLevel != StopLevelNormal {
		t.Fatalf("B lost its stop state after A returned: %+v", st)
	}
}

// The force transition (the auto-finalization timer) must not wait for the
// approval lock: a synchronous subscriber parked inside promptResolveMu cannot
// delay the executor force-abandon (the old L3 press contract, now carried by
// the deadline).
func TestStopDeadlineFiresBeforePromptUnlockTL2514(t *testing.T) {
	shrinkStopFinalizeForTest(t, 40*time.Millisecond)
	c, done := newSyncTurnProbeController(t)
	_, ctx := startStopTurnTL2514(t, c, done)
	force := agent.StopForceDone(ctx)
	c.promptResolveMu.Lock()
	defer c.promptResolveMu.Unlock()
	select {
	case <-force:
	case <-time.After(5 * time.Second):
		t.Error("the auto-finalization force waited for the approval lock")
	}
}
