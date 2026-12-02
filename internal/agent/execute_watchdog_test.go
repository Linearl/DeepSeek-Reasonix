package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl1931 档③（宿主工具挂起无 watchdog → 有界超时+隔离+告警）：
// 覆盖四条场景 + 破坏即红对偶用例：
//   1. 正常执行期间（未点停止），普通宿主工具挂起且忽略 ctx 取消 → 触发
//      hostToolWatchdogTimeout → 取消子 ctx → 宽限期满后隔离进 a.stragglers、
//      返回 watchdog-timeout 未知效果、发 NoticeCodeToolWatchdogTimeout 告警；
//   2. 无 WithStopForce 宿主（CLI / 子代理 / 直接调用）在 ctx 取消后工具忽略
//      取消 → 超过 serialCancelStragglerGrace 后自动放弃并隔离（不再无界等待）；
//   3. 有 WithStopForce 宿主但 forceDone 永不到达时 → 超过 forceCancelFallbackGrace
//      兜底放弃（防止坏宿主把轮体永久挂死）；
//   4. 豁免长阻塞工具（如 bash/wait/task/compress/use_capability/read_file）
//      不受 5min 普通宿主工具短超时误杀（不产生假红），只在取消/自身超时才停。

type watchdogSink struct {
	mu     sync.Mutex
	events []event.Event
}

func (s *watchdogSink) Emit(e event.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *watchdogSink) noticesByCode(code string) []event.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []event.Event
	for _, e := range s.events {
		if e.Kind == event.Notice && e.Code == code {
			out = append(out, e)
		}
	}
	return out
}

func shrinkHostToolWatchdogForTest(t *testing.T, watchdog, watchdogGrace, serialCancel, forceFallback time.Duration) {
	t.Helper()
	oldW, oldWG, oldSC, oldFF := hostToolWatchdogTimeout, hostToolWatchdogCancelGrace, serialCancelStragglerGrace, forceCancelFallbackGrace
	hostToolWatchdogTimeout = watchdog
	hostToolWatchdogCancelGrace = watchdogGrace
	serialCancelStragglerGrace = serialCancel
	forceCancelFallbackGrace = forceFallback
	t.Cleanup(func() {
		hostToolWatchdogTimeout = oldW
		hostToolWatchdogCancelGrace = oldWG
		serialCancelStragglerGrace = oldSC
		forceCancelFallbackGrace = oldFF
	})
}

type coopHungTool struct {
	name      string
	started   chan struct{}
	cancelled chan struct{}
}

func (t coopHungTool) Name() string            { return t.name }
func (t coopHungTool) Description() string     { return "" }
func (t coopHungTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t coopHungTool) ReadOnly() bool          { return false }
func (t coopHungTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	close(t.started)
	<-ctx.Done()
	close(t.cancelled)
	return "", ctx.Err()
}

// 1a. 挂起且忽略取消的普通宿主工具（无任何用户点击停止）→ watchdog 触发 →
// 取消子 ctx → 宽限期满放弃并隔离进 stragglers + 发射 NoticeCodeToolWatchdogTimeout。
// 破坏即红对偶：若 watchdog 路径被绕过，batchDone 在 2s 内永不返回 → t.Fatal。
func TestHostToolWatchdogAbandonsHungStubbornTool(t *testing.T) {
	shrinkHostToolWatchdogForTest(t, 60*time.Millisecond, 40*time.Millisecond, time.Hour, time.Hour)
	stubborn := newStubborn("ui_interact")
	reg := tool.NewRegistry()
	reg.Add(stubborn)
	sink := &watchdogSink{}
	a := New(nil, reg, NewSession(""), Options{}, sink)

	batchDone := make(chan batchExecution, 1)
	go func() {
		batchDone <- a.executeBatch(context.Background(), &a.turn, []provider.ToolCall{{ID: "c1", Name: "ui_interact"}})
	}()
	<-stubborn.started

	var batch batchExecution
	select {
	case batch = <-batchDone:
	case <-time.After(2 * time.Second):
		close(stubborn.release)
		t.Fatal("hung host tool wedged executeBatch without watchdog abandonment")
	}
	if len(batch.results) != 1 || !strings.Contains(batch.results[0], "watchdog-timeout") {
		t.Fatalf("expected watchdog-timeout result, got %q", batch.results)
	}
	if live := a.stragglers.live.Load(); live != 1 {
		t.Fatalf("abandoned hung tool must be quarantined in stragglers, got live=%d", live)
	}
	notices := sink.noticesByCode(event.NoticeCodeToolWatchdogTimeout)
	if len(notices) != 1 {
		t.Fatalf("expected 1 tool_watchdog_timeout notice, got %d (%+v)", len(notices), notices)
	}
	if !strings.Contains(notices[0].Detail, "tool=ui_interact") {
		t.Fatalf("notice detail must name the tool, got %q", notices[0].Detail)
	}

	close(stubborn.release)
	deadline := time.Now().Add(2 * time.Second)
	for a.stragglers.live.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if live := a.stragglers.live.Load(); live != 0 {
		t.Fatalf("straggler did not drain after release, got live=%d", live)
	}
}

// 1b. 响应 ctx 取消的挂起宿主工具 → watchdog 取消子 ctx 后优雅退出，不留 straggler，
// 且仍发出 NoticeCodeToolWatchdogTimeout 告警。
func TestHostToolWatchdogCancelsCooperativeHungTool(t *testing.T) {
	shrinkHostToolWatchdogForTest(t, 60*time.Millisecond, 500*time.Millisecond, time.Hour, time.Hour)
	hung := coopHungTool{name: "web_fetch", started: make(chan struct{}), cancelled: make(chan struct{})}
	reg := tool.NewRegistry()
	reg.Add(hung)
	sink := &watchdogSink{}
	a := New(nil, reg, NewSession(""), Options{}, sink)

	batchDone := make(chan batchExecution, 1)
	go func() {
		batchDone <- a.executeBatch(context.Background(), &a.turn, []provider.ToolCall{{ID: "c2", Name: "web_fetch"}})
	}()
	<-hung.started

	select {
	case <-hung.cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("watchdog did not cancel hung host tool context")
	}
	select {
	case batch := <-batchDone:
		if len(batch.outcomes) != 1 || batch.outcomes[0].errMsg == "" {
			t.Fatalf("expected error outcome after watchdog cancel, got %+v", batch.outcomes)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("batch did not return after cooperative tool exited")
	}
	if notices := sink.noticesByCode(event.NoticeCodeToolWatchdogTimeout); len(notices) != 1 {
		t.Fatalf("expected 1 watchdog notice on cooperative cancel, got %d", len(notices))
	}
	deadline := time.Now().Add(time.Second)
	for a.stragglers.live.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if live := a.stragglers.live.Load(); live != 0 {
		t.Fatalf("cooperative tool must leave zero stragglers, got %d", live)
	}
}

// 2. 无 WithStopForce 宿主在 ctx 取消后，忽略取消的串行工具不得无界挂起：
// 超过 serialCancelStragglerGrace 后放弃并隔离进 stragglers。
func TestSerialCancelWithoutForceSignalBoundedByStragglerGrace(t *testing.T) {
	shrinkHostToolWatchdogForTest(t, time.Hour, 40*time.Millisecond, 80*time.Millisecond, time.Hour)
	stubborn := newStubborn("stubborn_serial")
	reg := tool.NewRegistry()
	reg.Add(stubborn)
	sink := &watchdogSink{}
	a := New(nil, reg, NewSession(""), Options{}, sink)

	ctx, cancel := context.WithCancel(context.Background())
	batchDone := make(chan batchExecution, 1)
	go func() {
		batchDone <- a.executeBatch(ctx, &a.turn, []provider.ToolCall{{ID: "c3", Name: "stubborn_serial"}})
	}()
	<-stubborn.started

	cancel()
	var batch batchExecution
	select {
	case batch = <-batchDone:
	case <-time.After(2 * time.Second):
		close(stubborn.release)
		t.Fatal("cancelled serial tool without WithStopForce wedged past serialCancelStragglerGrace")
	}
	if len(batch.results) != 1 || batch.results[0] != abandonedToolOutput {
		t.Fatalf("expected abandonedToolOutput, got %q", batch.results)
	}
	if notices := sink.noticesByCode(event.NoticeCodeToolWatchdogTimeout); len(notices) != 1 {
		t.Fatalf("expected 1 watchdog notice after cancel grace expiry, got %d", len(notices))
	}
	close(stubborn.release)
}

// 3. 有 WithStopForce 但 forceDone 永不关闭时，仍受 forceCancelFallbackGrace 有界兜底。
func TestForceCancelFallbackBoundsUnclosedForceSignal(t *testing.T) {
	shrinkHostToolWatchdogForTest(t, time.Hour, 40*time.Millisecond, time.Hour, 80*time.Millisecond)
	stubborn := newStubborn("stubborn_with_unclosed_force")
	reg := tool.NewRegistry()
	reg.Add(stubborn)
	a := New(nil, reg, NewSession(""), Options{}, event.Discard)

	base, cancel := context.WithCancel(context.Background())
	unclosedForce := make(chan struct{})
	ctx := WithStopForce(base, unclosedForce)

	batchDone := make(chan batchExecution, 1)
	go func() {
		batchDone <- a.executeBatch(ctx, &a.turn, []provider.ToolCall{{ID: "c4", Name: "stubborn_with_unclosed_force"}})
	}()
	<-stubborn.started

	cancel()
	select {
	case batch := <-batchDone:
		if len(batch.results) != 1 || batch.results[0] != abandonedToolOutput {
			t.Fatalf("expected abandonedToolOutput on fallback ceiling, got %q", batch.results)
		}
	case <-time.After(2 * time.Second):
		close(stubborn.release)
		t.Fatal("cancelled tool with unclosed forceDone wedged past forceCancelFallbackGrace")
	}
	close(stubborn.release)
}

// 4. 豁免长阻塞工具（bash/wait/task/compress 等）不被普通 5m watchdog 误杀。
func TestHostToolWatchdogExemptsLongBlockingTools(t *testing.T) {
	shrinkHostToolWatchdogForTest(t, 50*time.Millisecond, 20*time.Millisecond, time.Hour, time.Hour)
	longTool := newStubborn("wait")
	reg := tool.NewRegistry()
	reg.Add(longTool)
	a := New(nil, reg, NewSession(""), Options{}, event.Discard)

	batchDone := make(chan batchExecution, 1)
	go func() {
		batchDone <- a.executeBatch(context.Background(), &a.turn, []provider.ToolCall{{ID: "c5", Name: "wait"}})
	}()
	<-longTool.started

	// Must NOT fire at 50ms + 20ms: wait is an explicitly exempt long-blocking tool.
	select {
	case b := <-batchDone:
		t.Fatalf("exempt long-blocking tool 'wait' must not be false-killed by hostToolWatchdogTimeout, got %+v", b)
	case <-time.After(140 * time.Millisecond):
	}
	close(longTool.release)
	select {
	case b := <-batchDone:
		if len(b.results) != 1 || !strings.Contains(b.results[0], "wait done") {
			t.Fatalf("expected normal completion after release, got %q", b.results)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("exempt tool did not finish after release")
	}
}
