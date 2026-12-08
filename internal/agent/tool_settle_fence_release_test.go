package agent

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// tl2056r2 — recovery fence 超时释放（返修 R2·三层结构）测试面。现场形态
// （20261208 装机观察期复发，desktop.log 实锤）：settle watchdog fired 3 次
// 生效（45s 标记+黄牌）但 fence 无超时释放——fence_wait_ms=342140 等 settle
// 确认 5.7 分钟，直到用户新回合 dismissed_by_new_turn 才放。权威源=tl2056
// body「R2 返修」章节，三层验收：
//
//	R2-1 ① fence 超时兜底：fence 等待超过阈值（默认 60s，可配置）强制
//	     release（resolution=settle_watchdog_timeout + 打点）——破坏即红
//	     对偶：去掉 arm/sweep 该用例必红；
//	R2-1 ② 对照回归：正常 settle 确认路径 fence 行为不变（先到先结算，
//	     释放翼 no-op）；
//	R2-3 ③ 配对路径三态锚（回应到达+翻转 / 回应丢失）+ fence 五态 call_id
//	     关联（等待开始/确认到达/超时释放/新回合释放/正常释放逐项 grep）。
//
// fixture/sink/shrink 复用 tool_settle_watchdog_test.go（同一现场形态）。

func captureInfoLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func shrinkFenceRelease(t *testing.T, d time.Duration) {
	t.Helper()
	orig := toolSettleFenceReleaseBound
	toolSettleFenceReleaseBound = d
	t.Cleanup(func() { toolSettleFenceReleaseBound = orig })
}

func waitForFenceRelease(t *testing.T, a *Agent, callID string) provider.ToolCallRecord {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		r := a.Session().toolRecoveryRecord(callID)
		if r != nil && r.Resolution == settleFenceReleaseResolution {
			return *r
		}
		if time.Now().After(deadline) {
			t.Fatalf("fence never released within 3s (release bound=%v): 破坏即红 anchor — if this fails after removing the fence-release arm in finishToolRecovery, that is the intended red", toolSettleFenceReleaseBound)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// stampFenceState 直接把 record 落成指定形态（免真实 timer 竞态——sweep 用例
// 必须钉 sweep 本体，不能让 finish 的 timer 翼抢先释放而掩盖）。
func stampFenceState(t *testing.T, a *Agent, callID string, finishedAt int64) bool {
	t.Helper()
	r := a.Session().toolRecoveryRecord(callID)
	if r == nil {
		return false
	}
	stamped := *r
	stamped.State = provider.ToolRunUnknown
	stamped.FinishedAt = finishedAt
	stamped.ResultDigest = "digest-sweep"
	return a.Session().setToolRecoveryRecord(callID, stamped)
}

// R2-1① 现场形态复现 + 释放半：finish(unknown) 起 fence → 阈值到（默认
// 60s，测试缩小）仍 unresolved → 强制释放。事实字段全保留，fence 消费面
// （PendingToolRecovery）清空，INFO 日志带与手工释放同族的 grep 锚
// （fence_wait_ms + call 关联），notice 发出（前端共面依赖该 code）。
func TestToolSettleFenceReleasesAtAgeDeadline(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	shrinkFenceRelease(t, 60*time.Millisecond)
	logBuf := captureInfoLog(t)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, cancelledOutcome())
	markSeen := waitForWatchdogMark(t, a, call.ID)
	if markSeen.Resolution != resolutionSettleWatchdogFired {
		t.Fatalf("precondition: watchdog mark missing, got %q", markSeen.Resolution)
	}

	released := waitForFenceRelease(t, a, call.ID)
	if released.State != provider.ToolRunNotStarted {
		t.Fatalf("released record must move to not_started, got %s", released.State)
	}
	if released.Resolution != settleFenceReleaseResolution || released.ResolutionSource != "host" {
		t.Fatalf("release label wrong: resolution=%q source=%q", released.Resolution, released.ResolutionSource)
	}
	if released.ResultDigest != markSeen.ResultDigest || released.FinishedAt != markSeen.FinishedAt {
		t.Fatal("release must keep the record's facts (digest/finished_at)")
	}
	if got := len(a.PendingToolRecovery()); got != 0 {
		t.Fatalf("fence consumer face must empty after release, got %d pending", got)
	}
	if !strings.Contains(logBuf.String(), "msg=\"agent: recovery fence released\"") ||
		!strings.Contains(logBuf.String(), "resolution=settle_watchdog_timeout") ||
		!strings.Contains(logBuf.String(), "fence_wait_ms=") ||
		!strings.Contains(logBuf.String(), "call=call-20d518c998384bad9a8e1625") {
		t.Fatalf("release grep anchor missing from log:\n%s", logBuf.String())
	}
	found := false
	for _, n := range sink.noticesByCode(noticeCodeToolSettleFenceReleased) {
		if n.Level == event.LevelInfo && strings.Contains(n.Text, "bash") && n.RecoveryCheckpoint {
			found = true
		}
	}
	if !found {
		t.Fatal("fence release notice not emitted (frontend flip depends on this code)")
	}
	// 释放后的翻态 notice 不应复用 fired 通道：两码并存，前端各取所需。
	if got := len(sink.noticesByCode(noticeCodeToolSettleWatchdog)); got != 1 {
		t.Fatalf("watchdog notice must stay exactly one, got %d", got)
	}
	// R2-2 wire 契约：fired notice 的 Detail 携带 call 关联字段（前端翻卡
	// 的 join key）。
	for _, n := range sink.noticesByCode(noticeCodeToolSettleWatchdog) {
		if !strings.Contains(n.Detail, "call=call-20d518c998384bad9a8e1625") {
			t.Fatalf("fired notice must carry call=<id> in Detail for the frontend card flip, got %q", n.Detail)
		}
	}
}

// R2-1② 对照回归：settle 确认在阈值内到达（下一回合 paired-transcript
// settle 的形态）→ 释放翼 no-op：record 照常结算、零释放 notice、零释放日志。
func TestToolSettleFenceNoOpOnceConfirmationArrives(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	shrinkFenceRelease(t, 60*time.Millisecond)
	logBuf := captureInfoLog(t)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, cancelledOutcome())
	marked := waitForWatchdogMark(t, a, call.ID)
	resolved := marked
	resolved.State = provider.ToolRunCompleted
	resolved.Resolution = pairedTranscriptResultResolution
	if !a.Session().setToolRecoveryRecord(call.ID, resolved) {
		t.Fatal("could not settle the record like the next turn would")
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if r := a.Session().toolRecoveryRecord(call.ID); r != nil && r.State == provider.ToolRunCompleted && r.Resolution == pairedTranscriptResultResolution {
			break // release timer had its chance; record untouched
		}
		time.Sleep(5 * time.Millisecond)
	}
	final := a.Session().toolRecoveryRecord(call.ID)
	if final == nil || final.State != provider.ToolRunCompleted || final.Resolution != pairedTranscriptResultResolution {
		t.Fatalf("confirmed record must be untouched by the release half, got %+v", final)
	}
	if got := len(sink.noticesByCode(noticeCodeToolSettleFenceReleased)); got != 0 {
		t.Fatalf("release must stay silent once confirmed, got %d notices", got)
	}
	if strings.Contains(logBuf.String(), "recovery fence released") {
		t.Fatalf("release must not log once confirmed:\n%s", logBuf.String())
	}
}

// R2-1① sweep 翼：重启丢 timer 的记录按 fence 龄（FinishedAt→now）补放，
// 未到期的不动——龄判定与 fire 标记无关（规格 age 条款）。
func TestToolSettleFenceSweepReleasesExpiredMarkOnly(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	shrinkFenceRelease(t, 20*time.Millisecond)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, cancelledOutcome())
	// 过期形态：finish 发生在 2×bound 之前（重启丢 timer 的等价事实），直造免竞态。
	expired := time.Now().Add(-2 * toolSettleFenceReleaseBound).UnixMilli()
	if !stampFenceState(t, a, call.ID, expired) {
		t.Fatal("could not stamp the expired fence")
	}
	a.releaseSettleTimeoutFences()
	final := a.Session().toolRecoveryRecord(call.ID)
	if final == nil || final.Resolution != settleFenceReleaseResolution {
		t.Fatalf("expired fence must be swept to release, got %+v", final)
	}
	if final.State != provider.ToolRunNotStarted {
		t.Fatalf("swept record must move to not_started, got %s", final.State)
	}

	// 未到期形态：新 fence，sweep 不动。
	a2, call2 := watchdogFixture(t, sink)
	a2.finishToolRecovery(context.Background(), call2, cancelledOutcome())
	if !stampFenceState(t, a2, call2.ID, time.Now().UnixMilli()) {
		t.Fatal("could not stamp the fresh fence")
	}
	a2.releaseSettleTimeoutFences()
	still := a2.Session().toolRecoveryRecord(call2.ID)
	if still == nil || still.Resolution != settleFenceReleaseResolution {
		if still == nil || still.Resolution != resolutionSettleWatchdogFired && still.Resolution != "" {
			t.Fatalf("fresh fence must survive the sweep, got %+v", still)
		}
	}
}

// R2-3③ fence 生命周期·等待开始锚：finish 落 unresolved record 时 INFO 带
// call + confirm_source（预期确认源），五态在 call_id 上可串联。
func TestToolSettleFenceWaitStartAnchorCarriesCallAndSource(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	shrinkFenceRelease(t, 60*time.Millisecond)
	logBuf := captureInfoLog(t)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, cancelledOutcome())
	waitForWatchdogMark(t, a, call.ID)
	if !strings.Contains(logBuf.String(), "msg=\"agent: recovery record created\"") ||
		!strings.Contains(logBuf.String(), "confirm_source=next_turn_pair_scan") ||
		!strings.Contains(logBuf.String(), "call=call-20d518c998384bad9a8e1625") {
		t.Fatalf("fence wait-start anchor missing call/confirm_source:\n%s", logBuf.String())
	}
}

// R2-3③ settle 配对路径锚：回应到达+state 翻转（INFO，正常路径也打）与
// 回应丢失（WARN，breakpoint anchor）逐项 grep 可得。
func TestSettlePairAnchors(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	shrinkFenceRelease(t, 60*time.Millisecond)

	// 回应到达+翻转：配对结果 completed → INFO settle pair settled record。
	{
		logBuf := captureInfoLog(t)
		sink := &watchdogSink{}
		a, call := watchdogFixture(t, sink)
		a.finishToolRecovery(context.Background(), call, cancelledOutcome())
		a.Session().Add(provider.Message{Role: provider.RoleTool, ToolCallID: call.ID, Name: "bash", Content: "all assertions passed", ToolRunState: provider.ToolRunCompleted})
		a.settlePairedTranscriptResults()
		r := a.Session().toolRecoveryRecord(call.ID)
		if r == nil || r.State != provider.ToolRunCompleted || r.Resolution != pairedTranscriptResultResolution {
			t.Fatalf("paired settle must flip the record, got %+v", r)
		}
		if !strings.Contains(logBuf.String(), "msg=\"agent: settle pair settled record\"") ||
			!strings.Contains(logBuf.String(), "state_from=unknown") ||
			!strings.Contains(logBuf.String(), "state_to=completed") ||
			!strings.Contains(logBuf.String(), "call=call-20d518c998384bad9a8e1625") {
			t.Fatalf("pair answered/flip anchor missing:\n%s", logBuf.String())
		}
	}
	// 回应丢失：配对结果本身 unknown → WARN 丢失锚（现场断裂点形态）。
	{
		logBuf := captureInfoLog(t)
		sink := &watchdogSink{}
		a, call := watchdogFixture(t, sink)
		a.finishToolRecovery(context.Background(), call, cancelledOutcome())
		a.Session().Add(provider.Message{Role: provider.RoleTool, ToolCallID: call.ID, Name: "bash", Content: "partial", ToolRunState: provider.ToolRunUnknown})
		a.settlePairedTranscriptResults()
		r := a.Session().toolRecoveryRecord(call.ID)
		if r == nil || !unresolvedToolRecord(*r) {
			t.Fatalf("unknown paired result must leave the record unresolved, got %+v", r)
		}
		if !strings.Contains(logBuf.String(), "msg=\"agent: settle pair confirmation missing at turn begin\"") ||
			!strings.Contains(logBuf.String(), "reason=paired_result_state_unknown") {
			t.Fatalf("pair missing anchor (unknown variant) missing:\n%s", logBuf.String())
		}
	}
	// 回应丢失：无配对结果 → WARN 丢失锚（no_paired_result 形态）。
	{
		logBuf := captureInfoLog(t)
		sink := &watchdogSink{}
		a, call := watchdogFixture(t, sink)
		a.finishToolRecovery(context.Background(), call, cancelledOutcome())
		a.settlePairedTranscriptResults()
		if !strings.Contains(logBuf.String(), "msg=\"agent: settle pair confirmation missing at turn begin\"") ||
			!strings.Contains(logBuf.String(), "reason=no_paired_result") {
			t.Fatalf("pair missing anchor (absent variant) missing:\n%s", logBuf.String())
		}
	}
}

// R2-1① ④ notice 持久化失败 → 释放回滚（与 confirm/dismiss 同一规则：未落账
// 的释放不得抬 barrier）。fence 仍站着（record 保持 unknown）。
type fenceNoticeFailingSink struct {
	inner *watchdogSink
}

func (s *fenceNoticeFailingSink) Emit(e event.Event) { s.inner.Emit(e) }

func (s *fenceNoticeFailingSink) EmitChecked(e event.Event) error {
	s.inner.Emit(e)
	if e.Kind == event.Notice && e.Code == noticeCodeToolSettleFenceReleased {
		return errors.New("journal closed")
	}
	return nil
}

func TestToolSettleFenceReleaseRollsBackOnNoticeFailure(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	shrinkFenceRelease(t, 60*time.Millisecond)
	inner := &watchdogSink{}
	sink := &fenceNoticeFailingSink{inner: inner}
	a, call := watchdogFixture(t, sink)

	a.finishToolRecovery(context.Background(), call, cancelledOutcome())
	waitForWatchdogMark(t, a, call.ID)

	// 直接走释放体（timer 翼/sweep 翼共用），notice 必失败。
	r := a.Session().toolRecoveryRecord(call.ID)
	if a.releaseSettleTimeoutFence(*r, call.ID) {
		t.Fatal("release must report failure when its checkpoint cannot persist")
	}
	final := a.Session().toolRecoveryRecord(call.ID)
	if final == nil || !unresolvedToolRecord(*final) {
		t.Fatalf("unpersisted release must roll the record back (fence stays), got %+v", final)
	}
	if got := len(a.PendingToolRecovery()); got != 1 {
		t.Fatalf("fence must stay standing after a rolled-back release, got %d pending", got)
	}
}

// R2-1① persist 失败翼：setToolRecoveryRecord 拒绝（release 持有的副本
// attempt 与存储态不一致——并发改写的等价事实）→ 释放不落地、fence 不动、
// 零 notice。
func TestToolSettleFenceReleasePersistRefusalKeepsFence(t *testing.T) {
	shrinkWatchdog(t, 20*time.Millisecond)
	shrinkFenceRelease(t, 60*time.Millisecond)
	sink := &watchdogSink{}
	a, call := watchdogFixture(t, sink)
	a.finishToolRecovery(context.Background(), call, cancelledOutcome())
	waitForWatchdogMark(t, a, call.ID)

	// release 持有的副本 attempt 已被并发改写（存储态仍是 attempt-watchdog），
	// persist 按 attempt 契约拒绝（同 TestSetToolRecoveryRecordAttemptMismatchFails）。
	stale := *a.Session().toolRecoveryRecord(call.ID)
	stale.Identity.AttemptID = "attempt-rotated-underneath"
	if a.releaseSettleTimeoutFence(stale, call.ID) {
		t.Fatal("release must report failure when persist is refused")
	}
	final := a.Session().toolRecoveryRecord(call.ID)
	if final == nil || final.Identity.AttemptID != "attempt-watchdog" || !unresolvedToolRecord(*final) {
		t.Fatalf("refused release must leave the stored record untouched, got %+v", final)
	}
	if got := len(a.PendingToolRecovery()); got != 1 {
		t.Fatalf("fence must stay standing after a refused release, got %d pending", got)
	}
	if got := len(sink.noticesByCode(noticeCodeToolSettleFenceReleased)); got != 0 {
		t.Fatalf("refused release must not notify, got %d", got)
	}
}
