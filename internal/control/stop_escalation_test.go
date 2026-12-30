package control

import (
	"context"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl2567 停止简化验收：一次点击只停止当前回合——一次取消 + 单一有界自动
// 收尾期限；重复/重复投递/超时重试幂等；期限到点自动 force。破坏即红：
// 还原点击阶梯或撤掉收尾定时器，下面的幂等/期限断言立即变红。

func shrinkStopFinalizeForTest(t *testing.T, finalize time.Duration) {
	t.Helper()
	old := stopFinalizeAfter
	stopFinalizeAfter = finalize
	t.Cleanup(func() { stopFinalizeAfter = old })
}

// stopCancellingSink counts TurnCancelling emits and collects
// NoticeCodeStopEscalated notices — the "one cancel only" observables.
type stopCancellingSink struct {
	mu      sync.Mutex
	cancels int
	notices []event.Event
}

func (s *stopCancellingSink) Emit(e event.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Kind == event.TurnStatusChanged && e.Status == event.TurnCancelling {
		s.cancels++
	}
	if e.Kind == event.Notice && e.Code == event.NoticeCodeStopEscalated {
		s.notices = append(s.notices, e)
	}
}

func (s *stopCancellingSink) cancellingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancels
}

func (s *stopCancellingSink) stopNotices() []event.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]event.Event(nil), s.notices...)
}

// stopEscalationFixture starts one turn whose body ignores cancellation (the
// wedged-tool scenario) and returns the controller, the body context and the
// release func. The body never returns on its own — the auto finalization
// must cut it loose — but it unwinds at release (or test cleanup) so goleak
// sees no leaked goroutine.
func stopEscalationFixture(t *testing.T, sink event.Sink) (*Controller, context.Context, func()) {
	t.Helper()
	c := New(Options{Sink: sink})
	t.Cleanup(c.Close)
	fixtureDead := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(fixtureDead) }) }
	t.Cleanup(release)
	var bodyCtx context.Context
	started := make(chan struct{})
	c.runGuarded(func(ctx context.Context) error {
		bodyCtx = ctx
		close(started)
		// The wedged-tool shape: the turn ctx fires at the stop but the body
		// keeps holding the turn open (a hung tool call ignoring cancellation).
		<-ctx.Done()
		<-fixtureDead
		return ctx.Err()
	})
	<-started
	return c, bodyCtx, release
}

func waitStopLevel(t *testing.T, c *Controller, want int, timeout time.Duration) RuntimeStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if st := c.RuntimeStatus(); st.StopLevel == want {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := c.RuntimeStatus()
	t.Fatalf("stop level = %d (deadline %d), want %d within %v", st.StopLevel, st.StopDeadlineUnix, want, timeout)
	return st
}

func noopStopBinding() func() { return func() {} }

// The core acceptance choreography: click → ONE cancel (ctx fires, force
// untouched) → two more presses ride the same handling state: same level,
// same deadline, no extra TurnCancelling, no premature force. A targeted
// repeat (CancelStopIfTurn, the desktop/GC entry) reads the same state.
func TestSingleStopFiresOnceAndRepeatsAreIdempotent(t *testing.T) {
	shrinkStopFinalizeForTest(t, time.Hour) // no auto finalization; repeats must never force
	sink := &stopCancellingSink{}
	c, bodyCtx, _ := stopEscalationFixture(t, sink)
	turnID := c.RuntimeStatus().TurnID

	if level, matched := c.CancelStopIfTurn(turnID, c.SessionPath(), noopStopBinding); !matched || level != StopLevelNormal {
		t.Fatalf("first press = (level %d, matched %v), want (%d, true)", level, matched, StopLevelNormal)
	}
	st := waitStopLevel(t, c, StopLevelNormal, time.Second)
	if st.StopDeadlineUnix <= time.Now().Unix() {
		t.Fatalf("the stop must arm a future auto-finalization deadline, got %d", st.StopDeadlineUnix)
	}
	select {
	case <-bodyCtx.Done():
	default:
		t.Fatal("the stop must cancel the turn context (the graceful half)")
	}
	select {
	case <-agent.StopForceDone(bodyCtx):
		t.Fatal("the stop must not fire the executor force signal")
	default:
	}
	if got := sink.cancellingCount(); got != 1 {
		t.Fatalf("first press emitted %d TurnCancelling events, want exactly 1", got)
	}
	armedDeadline := st.StopDeadlineUnix

	for press := 2; press <= 3; press++ {
		level, matched := c.CancelStopIfTurn(turnID, c.SessionPath(), noopStopBinding)
		if !matched || level != StopLevelNormal {
			t.Fatalf("repeat press %d = (level %d, matched %v), want the same handling state (%d, true)", press, level, matched, StopLevelNormal)
		}
		if now := c.RuntimeStatus(); now.StopLevel != StopLevelNormal || now.StopDeadlineUnix != armedDeadline {
			t.Fatalf("repeat press %d escalated or re-armed: level=%d deadline=%d, want level=%d deadline=%d",
				press, now.StopLevel, now.StopDeadlineUnix, StopLevelNormal, armedDeadline)
		}
		select {
		case <-agent.StopForceDone(bodyCtx):
			t.Fatalf("repeat press %d fired the force signal early", press)
		default:
		}
	}
	if got := sink.cancellingCount(); got != 1 {
		t.Fatalf("three presses emitted %d TurnCancelling events, want exactly 1 (一次取消)", got)
	}
}

// The bounded window: with no further input from anyone, the single deadline
// fires the executor force-abandon on its own, clears the countdown and
// announces the auto finalization once with the force-level notice.
func TestStopAutoFinalizationFiresAtDeadline(t *testing.T) {
	shrinkStopFinalizeForTest(t, 80*time.Millisecond)
	sink := &stopCancellingSink{}
	c, bodyCtx, _ := stopEscalationFixture(t, sink)

	c.CancelStop()
	waitStopLevel(t, c, StopLevelNormal, time.Second)
	waitStopLevel(t, c, StopLevelForce, 2*time.Second)
	// The level flips under c.mu a few instructions before the force signal is
	// delivered — wait for the signal instead of racing it.
	select {
	case <-agent.StopForceDone(bodyCtx):
	case <-time.After(2 * time.Second):
		t.Fatal("the automatic finalization must end in the executor force signal")
	}
	if st := c.RuntimeStatus(); st.StopDeadlineUnix != 0 {
		t.Fatalf("force state retains a countdown deadline %d, want cleared", st.StopDeadlineUnix)
	}
	notices := sink.stopNotices()
	if len(notices) != 1 {
		t.Fatalf("expected exactly one stop_escalated notice for the auto finalization, got %d", len(notices))
	}
	if notices[0].Detail != "level=force" {
		t.Fatalf("auto-finalization notice detail = %q, want level=force", notices[0].Detail)
	}
}

// The escalation state dies with the turn: after a normal completion the next
// stop starts fresh (level 0 → a fresh stop + deadline), never armed.
func TestCancelStopResetsWhenTurnCompletes(t *testing.T) {
	shrinkStopFinalizeForTest(t, time.Hour)
	c := New(Options{Sink: event.Discard})
	t.Cleanup(c.Close)
	started := make(chan struct{})
	c.runGuarded(func(ctx context.Context) error {
		close(started)
		return nil
	})
	<-started
	deadline := time.Now().Add(2 * time.Second)
	for c.RuntimeStatus().Running && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	c.CancelStop() // nothing live: behaves like the ordinary no-op cancel
	if st := c.RuntimeStatus(); st.StopLevel != StopLevelNone || st.StopDeadlineUnix != 0 {
		t.Fatalf("a completed turn must reset the stop state, got level %d deadline %d", st.StopLevel, st.StopDeadlineUnix)
	}
}

// A stop whose turn ended after the auto-finalization fired (the executor
// finished the unwind on its own) leaves no residue.
func TestStopStateClearedAfterForceUnwind(t *testing.T) {
	shrinkStopFinalizeForTest(t, 60*time.Millisecond)
	sink := &stopCancellingSink{}
	c, _, release := stopEscalationFixture(t, sink)

	c.CancelStop()
	waitStopLevel(t, c, StopLevelForce, 2*time.Second)
	release()
	deadline := time.Now().Add(2 * time.Second)
	for c.RuntimeStatus().StopLevel != StopLevelNone && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if st := c.RuntimeStatus(); st.StopLevel != StopLevelNone || st.StopDeadlineUnix != 0 {
		t.Fatalf("stop state %d/%d after the force-unwound turn settled, want cleared", st.StopLevel, st.StopDeadlineUnix)
	}
}

// tl1514 面一 → tl2567: a plain Cancel() must arm the same single bounded
// auto-finalization — every stop entry (cli/acp/bot/serve transports ride the
// bare Cancel) gets the one cancel + one deadline, not only CancelStopIfTurn.
func TestPlainCancelAutoFinalizesWithoutFurtherEntries(t *testing.T) {
	shrinkStopFinalizeForTest(t, 80*time.Millisecond)
	sink := &stopCancellingSink{}
	c, bodyCtx, _ := stopEscalationFixture(t, sink)

	c.Cancel() // the bare entry: no CancelStopIfTurn anywhere in the test
	waitStopLevel(t, c, StopLevelNormal, time.Second)
	waitStopLevel(t, c, StopLevelForce, 2*time.Second)
	select {
	case <-agent.StopForceDone(bodyCtx):
	case <-time.After(2 * time.Second):
		t.Fatal("the plain-cancel deadline must end in the executor force signal")
	}
}

// tl2567: the single-arm guard — a stop arms exactly ONE auto-finalization
// timer, and a repeat does not append another (an extra timer is
// harmless-but-noisy; the pin keeps the timer list at one entry per stop).
func TestStopArmsExactlyOneFinalizationTimer(t *testing.T) {
	shrinkStopFinalizeForTest(t, time.Hour)
	sink := &stopCancellingSink{}
	c, _, _ := stopEscalationFixture(t, sink)
	turnID := c.RuntimeStatus().TurnID

	c.CancelStop()
	waitStopLevel(t, c, StopLevelNormal, time.Second)
	_, _ = c.CancelStopIfTurn(turnID, c.SessionPath(), noopStopBinding)
	c.mu.Lock()
	timers := len(c.stopTimers)
	c.mu.Unlock()
	if timers != 1 {
		t.Fatalf("one stop with a repeat armed %d finalization timers, want exactly 1", timers)
	}
}

// A repeat that lands after the deadline already fired is still idempotent:
// it reads the Force handling state, never re-fires the force signal, and the
// TurnCancelling count stops at two (the stop + the auto finalization).
func TestRepeatAfterDeadlineIsStillIdempotent(t *testing.T) {
	shrinkStopFinalizeForTest(t, 60*time.Millisecond)
	sink := &stopCancellingSink{}
	c, bodyCtx, _ := stopEscalationFixture(t, sink)
	turnID := c.RuntimeStatus().TurnID

	if _, matched := c.CancelStopIfTurn(turnID, c.SessionPath(), noopStopBinding); !matched {
		t.Fatal("the stop did not match the live turn")
	}
	waitStopLevel(t, c, StopLevelForce, 2*time.Second)
	select {
	case <-agent.StopForceDone(bodyCtx):
	case <-time.After(2 * time.Second):
		t.Fatal("the deadline must have fired the force signal")
	}
	level, matched := c.CancelStopIfTurn(turnID, c.SessionPath(), noopStopBinding)
	if !matched || level != StopLevelForce {
		t.Fatalf("late repeat = (level %d, matched %v), want the same handling state (%d, true)", level, matched, StopLevelForce)
	}
	// The signal is a closed channel: a second read proving no re-fire.
	select {
	case <-agent.StopForceDone(bodyCtx):
	default:
		t.Fatal("the force signal must fire exactly once")
	}
}
