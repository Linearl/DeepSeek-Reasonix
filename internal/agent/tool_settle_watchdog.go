package agent

// tl2056 — 工具结果 settle 看门狗（修模式不修形态：同族第 2 例，TTS speaking
// toggle settle 卡死判例 mem-84a9a16b；本件只立工具调用面）。
//
// 现场形态（20261206 装机，会话 20261203-071644-collab）：回合内 stop 取消 →
// recoveryFailureState（tool_recovery_barrier.go）对 context.Canceled 判
// unknown → finishToolRecovery 把 recovery record 落成 unresolved（state=
// unknown + finished_at + result_digest，desktop.log 实锤"recovery record
// created"）。唯一能翻掉该 record 的 settlePairedTranscriptResults 只在下一
// 回合 beginToolRecovery 时跑（tool_recovery_records.go），回合结束（stop 的
// force grace 强杀收尾）后无人推进——record 无限挂起、UI 工具卡与进行中态无
// 法区分、全程零 ERROR，48 分钟后用户只能重启。
//
// 本件补「推进机制与可见化」，不改 unknown/returned_unverified 中间态语义本
// 身（任务书 non-goal）：结果产出后确认链 N 秒内仍未决时，看门狗显式报错——
// ① level=ERROR 日志（grep 可得）；② record 落 host resolution 标记（state
// 不动，下游可区分「刚发生、待下一回合核验」与「确认链已断、已报错」）；
// ③ notice 事件（host 可见层，RecoveryCheckpoint 面）。
//
// 正常路径零影响：completed/failed/not_started/cancelled 形态
// unresolvedToolRecord=false，看门狗根本不 arm。

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"reasonix/internal/event"
)

// noticeCodeToolSettleWatchdog marks the watchdog notice so frontends can
// localize or filter it. Text carries only the tool name, the unverified
// duration and the state — never arguments or output.
const noticeCodeToolSettleWatchdog = "tool_settle_watchdog"

// resolutionSettleWatchdogFired is the host-sourced resolution stamped on a
// record the watchdog had to report. The State stays untouched (the unknown /
// returned_unverified semantics are design, not a bug), so the review panel
// and the interruption collector keep their input; the resolution only tells
// downstream readers that the settle confirmation chain demonstrably broke.
const resolutionSettleWatchdogFired = "settle_watchdog_fired"

// toolSettleWatchdogBound bounds how long a finished-but-unresolved record may
// sit without a settle. Normal persistence is seconds-scale; 45s (mid of the
// task-book 30-60s band) leaves headroom for slow disks without reading as a
// hang. REASONIX_TOOL_SETTLE_WATCHDOG_MS overrides it in milliseconds
// (floored at 1s — the watchdog has no off switch: a default with a silent
// window is exactly the defect this file exists to close). Var so tests can
// shrink it.
var toolSettleWatchdogBound = func() time.Duration {
	if ms := envWatchdogMillis(); ms > 0 {
		return max(ms, time.Second)
	}
	return 45 * time.Second
}()

func envWatchdogMillis() time.Duration {
	raw := strings.TrimSpace(os.Getenv("REASONIX_TOOL_SETTLE_WATCHDOG_MS"))
	if raw == "" {
		return 0
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// armToolSettleWatchdog schedules the one-shot settle check for a record that
// finishToolRecovery just wrote in an unresolved shape. Firing is best effort
// by the same convention as the other recovery metadata settles: a torn-down
// agent or an already-resolved record makes the watchdog a no-op.
func (a *Agent) armToolSettleWatchdog(callID string) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	time.AfterFunc(toolSettleWatchdogBound, func() {
		a.fireToolSettleWatchdog(callID)
	})
}

// fireToolSettleWatchdog re-reads the record at deadline. Still unresolved →
// the settle confirmation chain broke: log ERROR (the 48-minute silent window
// of the incident gets a greppable anchor), stamp the host resolution and emit
// a notice. Already resolved (paired-transcript settle, user panel, supersede)
// → silent return, the normal path never hears from the watchdog.
func (a *Agent) fireToolSettleWatchdog(callID string) {
	defer func() { recover() }() // a torn-down agent must not turn the timer into a panic
	if a == nil || a.sess.conversation == nil {
		return
	}
	r := a.sess.conversation.toolRecoveryRecord(callID)
	if r == nil || !unresolvedToolRecord(*r) || r.Resolution == resolutionSettleWatchdogFired {
		return
	}
	finished := r.FinishedAt
	if finished <= 0 {
		finished = r.StartedAt
	}
	age := time.Since(time.UnixMilli(finished))
	slog.Error("agent: tool result settle watchdog fired",
		"session", a.recoveryLogSessionName(),
		"call", callID,
		"tool", r.Identity.CanonicalTool,
		"state", string(r.State),
		"finished_at", finished,
		"unverified_ms", age.Milliseconds(),
		"result_digest_present", r.ResultDigest != "",
		"hint", "tool result was produced but its settle confirmation never arrived; record marked host-side (settle_watchdog_fired)")
	resolved := *r
	resolved.Resolution = resolutionSettleWatchdogFired
	resolved.ResolutionSource = "host"
	resolved.ResolvedAt = time.Now().UnixMilli()
	if !a.sess.conversation.setToolRecoveryRecord(callID, resolved) {
		slog.Error("agent: tool settle watchdog could not persist its resolution mark",
			"session", a.recoveryLogSessionName(), "call", callID)
	}
	name := strings.TrimSpace(r.Identity.CanonicalTool)
	if name == "" {
		name = "tool"
	}
	if err := event.EmitChecked(a.svc.sink, event.Event{
		Kind:               event.Notice,
		Level:              event.LevelWarn,
		Code:               noticeCodeToolSettleWatchdog,
		Text:               fmt.Sprintf("tool %s result still unverified after %s (state=%s); inspect the workspace before relying on this call", name, age.Round(time.Second), string(r.State)),
		Detail:             resolutionSettleWatchdogFired,
		RecoveryCheckpoint: true,
	}); err != nil {
		slog.Warn("agent: tool settle watchdog notice not persisted", "call", callID, "err", err)
	}
}
