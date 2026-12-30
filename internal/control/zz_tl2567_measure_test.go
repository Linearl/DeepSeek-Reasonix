package control

// tl2567 临时测量（不入库）：生产默认阈值下的停止耗时读数，供单一自动收尾
// 时限选值用。跑完记录读数后删除本文件。
//
// 用法：go test -p 1 -count=1 -run TestTL2567MeasureStopLatency ./internal/control/

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

func tl2567WaitIdle(t *testing.T, c *Controller, t0 time.Time, budget time.Duration) time.Duration {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if !c.RuntimeStatus().Running {
			return time.Since(t0)
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("turn did not release within %v (still %+v)", budget, c.RuntimeStatus())
	return 0
}

func TestTL2567MeasureStopLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("measurement only")
	}

	// Case A：协作回合（正常路径）——回合体在 ctx 取消后立即返回。
	// 读数 = 点击 → 真实可发送（Running=false，含 TurnDone fan-out 收尾）。
	{
		c := New(Options{Sink: event.Discard})
		t.Cleanup(c.Close)
		started := make(chan struct{})
		c.runGuarded(func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
		<-started
		t0 := time.Now()
		c.CancelStop()
		elapsed := tl2567WaitIdle(t, c, t0, 30*time.Second)
		t.Logf("CASE-A normal-path click->sendable: %v (clock %v)", elapsed, time.Since(t0))
	}

	// Case B：无响应回合体（忽略 ctx 直到 force）——单击后走自动保底链。
	// 读数 = 点击 → ctx 感知（优雅半段）、点击 → force 信号（自动收尾）、
	// 点击 → 回合释放。
	{
		c := New(Options{Sink: event.Discard})
		t.Cleanup(c.Close)
		fixtureDead := make(chan struct{})
		var deadOnce sync.Once
		killFixture := func() { deadOnce.Do(func() { close(fixtureDead) }) }
		t.Cleanup(killFixture)
		var bodyCtx context.Context
		started := make(chan struct{})
		ctxSeen := make(chan struct{})
		c.runGuarded(func(ctx context.Context) error {
			bodyCtx = ctx
			close(started)
			<-ctx.Done()
			close(ctxSeen)
			<-fixtureDead
			return ctx.Err()
		})
		<-started
		forceDone := agent.StopForceDone(bodyCtx)
		t0 := time.Now()
		c.CancelStop()
		select {
		case <-ctxSeen:
			t.Logf("CASE-B wedged click->ctx-observed: %v", time.Since(t0))
		case <-time.After(10 * time.Second):
			t.Fatalf("ctx never observed within 10s (elapsed %v)", time.Since(t0))
		}
		select {
		case <-forceDone:
			t.Logf("CASE-B wedged click->force-signal: %v", time.Since(t0))
		case <-time.After(90 * time.Second):
			t.Fatalf("force never fired within 90s (elapsed %v)", time.Since(t0))
		}
		killFixture()
		elapsed := tl2567WaitIdle(t, c, t0, 30*time.Second)
		t.Logf("CASE-B wedged click->sendable: %v (clock %v)", elapsed, time.Since(t0))
	}

	// Case C：真实 shell（进程树取消路径）——sleep 30 中途点击。
	// 读数 = 点击 → 回合释放（含 shellWaitDelay 的进程树收尾窗口）。
	{
		sink, done, _ := collectSink()
		c := &Controller{sink: sink}
		c.RunShell("sleep 30")
		time.Sleep(300 * time.Millisecond)
		t0 := time.Now()
		c.Cancel()
		select {
		case <-done:
			t.Logf("CASE-C real-shell click->turn-done: %v", time.Since(t0))
		case <-time.After(30 * time.Second):
			t.Fatalf("shell turn did not end within 30s (elapsed %v)", time.Since(t0))
		}
	}

	// Case D：无响应回合 + 真实 shell 对照口径下的镜像复位时间（新增，校准
	// TurnDone 之后镜像归零的延迟，供前端「已终止→输入恢复」窗口参考）。
	{
		dir := t.TempDir()
		c := New(Options{Sink: event.Discard, SessionDir: dir, SessionPath: filepath.Join(dir, "s.jsonl")})
		t.Cleanup(c.Close)
		started := make(chan struct{})
		release := make(chan struct{})
		c.runGuarded(func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			<-release
			return ctx.Err()
		})
		<-started
		t0 := time.Now()
		c.CancelStop()
		close(release)
		elapsed := tl2567WaitIdle(t, c, t0, 30*time.Second)
		t.Logf("CASE-D cancel->release with instant body exit: %v (clock %v)", elapsed, time.Since(t0))
	}
}
