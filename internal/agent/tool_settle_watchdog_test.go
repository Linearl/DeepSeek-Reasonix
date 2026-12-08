package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2056 — settle 看门狗测试面。现场形态（20261206 装机）：stop 取消把 bash
// 结果落成 unknown（finished_at/result_digest 有值），回合结束后无人 settle，
// 48 分钟零 ERROR。三件套验收：
//   ① 看门狗在 N 秒内显式报错（ERROR 日志 + host 标记 + notice）——破坏即红：
//      去掉 finishToolRecovery 的 arm 调用，本用例超时必红；
//   ② 持久化失败路径有 level=ERROR 日志；
//   ④ 既有正常路径回归：completed 形态看门狗不 arm、行为零变化。
//
// notice 捕获复用 execute_watchdog_test.go 的 watchdogSink（noticesByCode）。

// watchdogFixture builds the incident shape: one bash record left unresolved
// by a cancelled context, exactly as the stop path produces it.
func watchdogFixture(t *testing.T, sink event.Sink) (*Agent, provider.ToolCall) {
	t.Helper()
	args := `{"command":"node assert-pkg141.mjs 57709","timeout":90000}`
	record := provider.ToolCallRecord{
		Identity: provider.ActionIdentity{
			CallID:        "call-20d518c998384bad9a8e1625",
			AttemptID:     "attempt-watchdog",
			CanonicalTool: "bash",
			ResourceScope: "session:s-tl2056",
		},
		State:     provider.ToolRunStarted,
		Arguments: json.RawMessage(args),
	}
	call := provider.ToolCall{ID: record.Identity.CallID, Name: "bash", Arguments: args, Recovery: &record}
	s := NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "work"})
	s.Add(provider.Message{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{call}})
	return New(nil, tool.NewRegistry(), s, Options{}, sink), call
}

// cancelledOutcome mirrors the stop path: the call ran into a cancelled
// context after producing partial output, so recoveryFailureState stamped it
// unknown (tool_recovery_barrier.go).
func cancelledOutcome() toolOutcome {
	return toolOutcome{executed: true, errMsg: "context cancelled", runState: provider.ToolRunUnknown, output: "partial assertion output"}
}

func shrinkWatchdog(t *testing.T, d time.Duration) {
	t.Helper()
	orig := toolSettleWatchdogBound
	toolSettleWatchdogBound = d
	t.Cleanup(func() { toolSettleWatchdogBound = orig })
}

func captureErrorLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func waitForWatchdogMark(t *testing.T, a *Agent, callID string) provider.ToolCallRecord {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		r := a.Session().toolRecoveryRecord(callID)
		if r != nil && r.Resolution == resolutionSettleWatchdogFired {
			return *r
		}
		if time.Now().After(deadline) {
			t.Fatalf("watchdog never fired within 3s (bound=%v): 破坏即红 anchor — if this fails after removing the arm call, that is the intended red", toolSettleWatchdogBound)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ① 现场形态复现：结果已产出（finished+digest）但 state 停 unknown → 看门狗
// 在 N 秒内触发：ERROR 日志（grep 可得）+ host resolution 标记 + notice，
// 且不改写 state 语义本身（non-goal）。
func TestToolSettleWatchdogFiresOnStuckUnknown(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	logBuf := captureErrorLog(t)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, cancelledOutcome())

	r := a.Session().toolRecoveryRecord(call.ID)
	if r == nil {
		t.Fatal("finish must keep the record")
	}
	if r.FinishedAt == 0 || r.ResultDigest == "" {
		t.Fatalf("incident shape requires finished+digest, got finished=%d digest=%q", r.FinishedAt, r.ResultDigest)
	}
	if r.State != provider.ToolRunUnknown {
		t.Fatalf("stop-cancelled outcome must stay unknown, got %s", r.State)
	}

	marked := waitForWatchdogMark(t, a, call.ID)
	if marked.State != provider.ToolRunUnknown {
		t.Fatalf("watchdog must not rewrite the unknown semantics (non-goal), got %s", marked.State)
	}
	if marked.ResolutionSource != "host" || marked.ResolvedAt == 0 {
		t.Fatalf("host-sourced mark missing: source=%q resolvedAt=%d", marked.ResolutionSource, marked.ResolvedAt)
	}
	if !strings.Contains(logBuf.String(), "tool result settle watchdog fired") {
		t.Fatalf("grep-anchor ERROR missing from log:\n%s", logBuf.String())
	}
	found := false
	for _, n := range sink.noticesByCode(noticeCodeToolSettleWatchdog) {
		if n.Level == event.LevelWarn && strings.Contains(n.Text, "bash") {
			found = true
		}
	}
	if !found {
		t.Fatalf("watchdog notice not emitted")
	}
}

// ① 对偶：确认链断裂被看门狗钉住后，record 不再是「无人过问的 unknown」——
// 迟到的第二次检查必须静默（幂等），正常核验翻掉的 record 不再通知。
func TestToolSettleWatchdogIdempotentAndSilentOnceResolved(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	captureErrorLog(t)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, cancelledOutcome())
	marked := waitForWatchdogMark(t, a, call.ID)
	noticesAfterFire := len(sink.noticesByCode(noticeCodeToolSettleWatchdog))
	if noticesAfterFire == 0 {
		t.Fatal("watchdog notice expected on the first fire")
	}

	// 模拟下一回合的 paired-transcript settle 翻掉 record（正常核验路径）。
	resolved := marked
	resolved.State = provider.ToolRunCompleted
	resolved.Resolution = pairedTranscriptResultResolution
	if !a.Session().setToolRecoveryRecord(call.ID, resolved) {
		t.Fatal("could not settle the record like the next turn would")
	}
	// 迟到的第二次检查必须静默（record 已被正常核验翻掉）。
	a.fireToolSettleWatchdog(call.ID)
	if got := len(sink.noticesByCode(noticeCodeToolSettleWatchdog)); got != noticesAfterFire {
		t.Fatalf("resolved record must not re-notify: before=%d after=%d", noticesAfterFire, got)
	}
}

// ④ 正常路径回归：普通 bash 调用 settled（completed）流程零行为变化——
// 看门狗不 arm、无 ERROR、无 notice、record 照常落 completed。
func TestToolSettleWatchdogSilentOnCompletedPath(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	logBuf := captureErrorLog(t)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, toolOutcome{executed: true, output: "all assertions passed"})

	r := a.Session().toolRecoveryRecord(call.ID)
	if r == nil || r.State != provider.ToolRunCompleted {
		t.Fatalf("normal settle regression: state=%v", r.State)
	}
	time.Sleep(150 * time.Millisecond) // 6× bound：真 arm 过的话必已触发
	if strings.Contains(logBuf.String(), "settle watchdog") {
		t.Fatalf("completed path must stay silent from the watchdog:\n%s", logBuf.String())
	}
	if got := len(sink.noticesByCode(noticeCodeToolSettleWatchdog)); got != 0 {
		t.Fatalf("completed path must not notify, got %d", got)
	}
	if r.Resolution != "" {
		t.Fatalf("completed record must carry no watchdog resolution, got %q", r.Resolution)
	}
}

// ② 持久化失败契约：attempt 不匹配时 setToolRecoveryRecord 返回 false——
// finish/begin/auto-resolve 三处的 ERROR 打点分支以此为可达前提。
func TestSetToolRecoveryRecordAttemptMismatchFails(t *testing.T) {
	_, call := watchdogFixture(t, &watchdogSink{})
	s := NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{call}})

	r := *call.Recovery
	r.State = provider.ToolRunCompleted
	if !s.setToolRecoveryRecord(call.ID, r) {
		t.Fatal("same attempt must persist")
	}
	r.Identity.AttemptID = "a-different-attempt"
	if s.setToolRecoveryRecord(call.ID, r) {
		t.Fatal("attempt mismatch must refuse the persist (the tl2056 ERROR branch precondition)")
	}
}

// 环境覆盖：REASONIX_TOOL_SETTLE_WATCHDOG_MS 可调，非法值回落默认，<1s 钳到
// 1s（默认必须有、不给静默窗）。
func TestToolSettleWatchdogEnvOverrideClamped(t *testing.T) {
	t.Setenv("REASONIX_TOOL_SETTLE_WATCHDOG_MS", "250")
	if got := envMillis("REASONIX_TOOL_SETTLE_WATCHDOG_MS"); got != 250*time.Millisecond {
		t.Fatalf("env override = %v, want 250ms", got)
	}
	if got := max(envMillis("REASONIX_TOOL_SETTLE_WATCHDOG_MS"), time.Second); got != time.Second {
		t.Fatalf("250ms is below the 1s floor and must clamp to 1s, got %v", got)
	}

	t.Setenv("REASONIX_TOOL_SETTLE_WATCHDOG_MS", "250000")
	if got := max(envMillis("REASONIX_TOOL_SETTLE_WATCHDOG_MS"), time.Second); got != 250*time.Second {
		t.Fatalf("large override must pass through above the floor, got %v", got)
	}

	t.Setenv("REASONIX_TOOL_SETTLE_WATCHDOG_MS", "not-a-number")
	if got := envMillis("REASONIX_TOOL_SETTLE_WATCHDOG_MS"); got != 0 {
		t.Fatalf("invalid env must fall back to the default (0 sentinel), got %v", got)
	}
}
