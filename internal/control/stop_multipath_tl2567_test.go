package control

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl2567 多路径用例（验收第一条的破坏即红钉子）：同一回合一次/连续多次/桌面
// 与 GC 同时点击都只触发一次取消且不提前强杀；无活动回合给诚实回执；切标签
// （绑定错位）拒绝；到点自动收尾对定向入口同样成立。
//
// 破坏即红对偶：还原点击升级后，并发/重复调用会推进档位或重复发取消——
// 本文件与 stop_escalation_test.go 的幂等断言同时变红。

// 桌面与 GC 同时点击（并发投递 + 两次重试）：四个并发调用方全部拿到同一
// 处理状态，取消信号恰好发出一次，没有任何提前强杀。
func TestStopConcurrentSurfacesDeliverOneCancel(t *testing.T) {
	shrinkStopFinalizeForTest(t, time.Hour)
	sink := &stopCancellingSink{}
	c, bodyCtx, _ := stopEscalationFixture(t, sink)
	turnID := c.RuntimeStatus().TurnID

	const surfaces = 4 // desktop button + GC + two cross-end retries
	levels := make([]int, surfaces)
	matched := make([]bool, surfaces)
	var wg sync.WaitGroup
	for i := 0; i < surfaces; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			levels[i], matched[i] = c.CancelStopIfTurn(turnID, c.SessionPath(), noopStopBinding)
		}(i)
	}
	wg.Wait()
	for i := range levels {
		if !matched[i] || levels[i] != StopLevelNormal {
			t.Fatalf("surface %d = (level %d, matched %v), want the same handling state (%d, true)", i, levels[i], matched[i], StopLevelNormal)
		}
	}
	if got := sink.cancellingCount(); got != 1 {
		t.Fatalf("%d concurrent stop surfaces emitted %d TurnCancelling events, want exactly 1", surfaces, got)
	}
	select {
	case <-bodyCtx.Done():
	default:
		t.Fatal("the concurrent stop must cancel the turn context exactly via the one signal")
	}
	select {
	case <-agent.StopForceDone(bodyCtx):
		t.Fatal("concurrent stops must never fire the force signal early")
	default:
	}
	c.mu.Lock()
	timers := len(c.stopTimers)
	c.mu.Unlock()
	if timers != 1 {
		t.Fatalf("%d concurrent surfaces armed %d finalization timers, want exactly 1", surfaces, timers)
	}
}

// 无活动回合：定向入口拿不到匹配的活回合（matched=false，零状态扰动）；
// 无编号入口走诚实的 coded 回执（不伪造 TurnCancelling，不改目标）。
func TestStopWithoutActiveTurnIsAnHonestNoOp(t *testing.T) {
	sink := &stopCancellingSink{}
	c := New(Options{Sink: sink, SessionDir: t.TempDir(), SessionPath: filepath.Join(t.TempDir(), "s.jsonl")})
	t.Cleanup(c.Close)

	if _, matched := c.CancelStopIfTurn("no-such-turn", c.SessionPath(), noopStopBinding); matched {
		t.Fatal("a stop matched a turn that does not exist")
	}
	if st := c.RuntimeStatus(); st.StopLevel != StopLevelNone || st.CancelRequested {
		t.Fatalf("a rejected stop mutated the fresh controller: %+v", st)
	}
	c.CancelStop() // the unnumbered receipt leg
	if st := c.RuntimeStatus(); st.StopLevel != StopLevelNone || st.CancelRequested {
		t.Fatalf("the no-turn receipt leg armed anything: %+v", st)
	}
	if got := sink.cancellingCount(); got != 0 {
		t.Fatalf("no-turn stops emitted %d fake TurnCancelling events, want 0", got)
	}
}

// 切标签 / 绑定错位：会话路径与点下时不一致（另一标签接管了该会话）时，
// 停止一律拒绝，绝不追停绑定外的回合。
func TestStopRejectsForeignBindingTL2567(t *testing.T) {
	shrinkStopFinalizeForTest(t, time.Hour)
	sink := &stopCancellingSink{}
	c, bodyCtx, _ := stopEscalationFixture(t, sink)
	turnID := c.RuntimeStatus().TurnID

	if _, matched := c.CancelStopIfTurn(turnID, filepath.Join(t.TempDir(), "other-session.jsonl"), noopStopBinding); matched {
		t.Fatal("a stop matched through a foreign session binding")
	}
	if st := c.RuntimeStatus(); st.StopLevel != StopLevelNone || st.CancelRequested || st.TurnID != turnID {
		t.Fatalf("a rejected binding changed the live turn: %+v", st)
	}
	select {
	case <-bodyCtx.Done():
		t.Fatal("a foreign-binding stop reached the live turn")
	default:
	}
	if got := sink.cancellingCount(); got != 0 {
		t.Fatalf("rejected stop emitted %d TurnCancelling events, want 0", got)
	}
}

// 定向入口的收尾期限：CancelStopIfTurn 武装的单一期限同样在到点自动触发
// 执行器 force（桌面/GC 与无编号入口同语义）。
func TestTargetedStopAutoFinalizesAtDeadline(t *testing.T) {
	shrinkStopFinalizeForTest(t, 60*time.Millisecond)
	sink := &stopCancellingSink{}
	c, bodyCtx, _ := stopEscalationFixture(t, sink)
	turnID := c.RuntimeStatus().TurnID

	if _, matched := c.CancelStopIfTurn(turnID, c.SessionPath(), noopStopBinding); !matched {
		t.Fatal("the targeted stop did not match the live turn")
	}
	waitStopLevel(t, c, StopLevelNormal, time.Second)
	waitStopLevel(t, c, StopLevelForce, 2*time.Second)
	select {
	case <-agent.StopForceDone(bodyCtx):
	default:
		t.Fatal("the targeted stop's deadline must fire the executor force signal")
	}
	if got := sink.cancellingCount(); got > 2 {
		t.Fatalf("one targeted stop emitted %d TurnCancelling events, want ≤2 (stop + auto finalization)", got)
	}
}

// 迟到的旧定时器在换轮后到达（断线重连/事件回放形态）：既不拒绝失败报错，
// 也绝不动新回合——静默丢弃（timer 的唯一合法转场只属于它武装的那个 epoch）。
func TestLateStopTimerAfterRotationIsDropped(t *testing.T) {
	shrinkStopFinalizeForTest(t, time.Hour)
	done := make(chan event.Event, 2)
	c := New(Options{Sink: event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			done <- e
		}
	})})
	t.Cleanup(c.Close)

	start := func() (context.Context, func()) {
		started := make(chan context.Context, 1)
		release := make(chan struct{})
		if c.runGuarded(func(ctx context.Context) error {
			started <- ctx
			<-release
			return ctx.Err()
		}) != turnStarted {
			t.Fatal("turn admission failed")
		}
		finish := sync.OnceFunc(func() {
			close(release)
			waitTurnDoneEvent(t, done)
			if boundary, ok := c.TurnFinishingDone(); ok {
				waitForSignal(t, "TurnDone fan-out did not finish", boundary)
			}
		})
		ctx := waitForValue(t, "turn did not start", started)
		return ctx, finish
	}

	aCtx, finishA := start()
	if c.CancelStop(); c.RuntimeStatus().StopLevel != StopLevelNormal {
		t.Fatal("the stop did not arm")
	}
	c.mu.Lock()
	stale := stopRequest{automatic: true, epoch: c.stopTurn.epoch}
	c.mu.Unlock()
	finishA()

	bCtx, finishB := start() // the replacement turn (rotation while the timer was pending)
	t.Cleanup(finishB)
	if _, ok := c.requestStop(stale); ok {
		t.Fatal("the stale timer transition fired across the rotation")
	}
	select {
	case <-bCtx.Done():
		t.Fatal("the stale timer cancelled the replacement turn")
	default:
	}
	select {
	case <-agent.StopForceDone(bCtx):
		t.Fatal("the stale timer force-finalized the replacement turn")
	default:
	}
	if st := c.RuntimeStatus(); st.StopLevel != StopLevelNone || st.CancelRequested {
		t.Fatalf("the stale timer left state on the replacement: %+v", st)
	}
}
