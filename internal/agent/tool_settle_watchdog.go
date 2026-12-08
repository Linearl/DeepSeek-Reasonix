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
// tl2056r2（返修 R2·fence 无超时释放，20261208 装机观察期复发回流）：上面的
// 看门狗只落了「标记」，record 本身仍 unresolved——recovery fence（复核面板
// 输入 + 下一回合 recovery_required 标记 + autonomous resume 挡板）没有超时
// 释放，装机现场 fence_wait_ms=342140（5.7 分钟）直到用户新回合才被
// dismissed_by_new_turn 放掉。本件补「释放半」：看门狗标记落定后再等 N 秒
// （与 45s 族同参，fence 总龄上界=2×45s=90s）仍 unresolved → 强制释放
// （State=not_started + host 源 resolution 标签，事实字段全保留，与
// restart-resume/dismiss 同构）；两翼挂现有机制——①标记时的 timer 兜底
// （活会话现场），②Run 开始的 sweep（重启丢 timer 的记录按 ResolvedAt 戳
// 补放）。已被任何路径翻掉的 record 对释放翼全是 no-op。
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
	"reasonix/internal/provider"
)

// noticeCodeToolSettleWatchdog marks the watchdog notice so frontends can
// localize or filter it. Text carries only the tool name, the unverified
// duration and the state — never arguments or output.
const noticeCodeToolSettleWatchdog = "tool_settle_watchdog"

// noticeCodeToolSettleFenceReleased marks the R2 release notice. The desktop
// frontend keys this code to run the turn-finalize flip face (the tl2056r1
// 「已工作」past-state landing), so a fence released while residual working
// faces are stuck still falls to 已结束 without waiting for the next turn.
const noticeCodeToolSettleFenceReleased = "tool_settle_fence_released"

// resolutionSettleWatchdogFired is the host-sourced resolution stamped on a
// record the watchdog had to report. The State stays untouched (the unknown /
// returned_unverified semantics are design, not a bug), so the review panel
// and the interruption collector keep their input; the resolution only tells
// downstream readers that the settle confirmation chain demonstrably broke.
const resolutionSettleWatchdogFired = "settle_watchdog_fired"

// settleFenceReleaseResolution is the host-sourced resolution of the R2
// release half: the effect's outcome is still unknown, but the confirmation
// chain has now demonstrably failed twice (fire mark + release deadline), so
// the pending record stops standing as a fence. Like every other automatic
// resolution the record keeps its facts (tool, digest, arguments, timestamps)
// and only the state moves to not_started — the shape the restart-resume and
// dismissed_by_new_turn paths already produce. Distinct label so session data
// can tell "auto-released by the settle-timeout backstop" from the manual and
// new-turn gestures.
const settleFenceReleaseResolution = "settle_watchdog_timeout"

// toolSettleWatchdogBound bounds how long a finished-but-unresolved record may
// sit without a settle. Normal persistence is seconds-scale; 45s (mid of the
// task-book 30-60s band) leaves headroom for slow disks without reading as a
// hang. REASONIX_TOOL_SETTLE_WATCHDOG_MS overrides it in milliseconds
// (floored at 1s — the watchdog has no off switch: a default with a silent
// window is exactly the defect this file exists to close). Var so tests can
// shrink it.
var toolSettleWatchdogBound = func() time.Duration {
	if ms := envMillis("REASONIX_TOOL_SETTLE_WATCHDOG_MS"); ms > 0 {
		return max(ms, time.Second)
	}
	return 45 * time.Second
}()

// toolSettleFenceReleaseBound is the R2 fence-age deadline: a finished-but-
// unresolved record older than this stops standing as a fence regardless of
// whether its fire mark landed (the 45s watchdog always precedes it at
// defaults, so the mark is present in practice; the age clause covers
// env-tuned watchdog bounds and restart-lost timers). tl2056 R2 spec:
// fence_wait_ms=342140 field scene → target ≤60s. REASONIX_TOOL_SETTLE_FENCE_RELEASE_MS
// overrides it in milliseconds (floored at 1s). Var so tests can shrink it.
var toolSettleFenceReleaseBound = func() time.Duration {
	if ms := envMillis("REASONIX_TOOL_SETTLE_FENCE_RELEASE_MS"); ms > 0 {
		return max(ms, time.Second)
	}
	return 60 * time.Second
}()

func envMillis(name string) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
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
	// R2-2 wire contract: the frontend consumes THIS notice to flip the stuck
	// unknown tool card out of its running face — the call id in Detail is the
	// join key onto the transcript tool item (reducer item id == call id).
	if err := event.EmitChecked(a.svc.sink, event.Event{
		Kind:               event.Notice,
		Level:              event.LevelWarn,
		Code:               noticeCodeToolSettleWatchdog,
		Text:               fmt.Sprintf("tool %s result still unverified after %s (state=%s); inspect the workspace before relying on this call", name, age.Round(time.Second), string(r.State)),
		Detail:             fmt.Sprintf("%s call=%s", resolutionSettleWatchdogFired, callID),
		RecoveryCheckpoint: true,
	}); err != nil {
		slog.Warn("agent: tool settle watchdog notice not persisted", "call", callID, "err", err)
	}
}

// armToolSettleFenceRelease schedules the R2 fence-age deadline for a record
// that finishToolRecovery just wrote in an unresolved shape: one bound after
// the finish, the fence comes down regardless of whether the 45s fire mark
// landed (at defaults the mark always precedes — the timer is the live-session
// face of the release half; the Run-begin sweep covers restart-lost timers).
func (a *Agent) armToolSettleFenceRelease(callID string) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	time.AfterFunc(toolSettleFenceReleaseBound, func() {
		a.fireToolSettleFenceRelease(callID)
	})
}

// fireToolSettleFenceRelease is the R2 release half's timer face: at the
// fence-age deadline a record that is STILL unresolved loses its fence,
// regardless of whether the fire mark landed (the spec's "watchdog fired OR
// fence wait past the threshold"). Anything that settled the record meanwhile
// — paired-transcript settle, manual panel action, new-turn dismissal,
// restart resume — makes this a silent no-op, exactly like the late second
// watchdog check.
func (a *Agent) fireToolSettleFenceRelease(callID string) {
	defer func() { recover() }() // a torn-down agent must not turn the timer into a panic
	if a == nil || a.sess.conversation == nil {
		return
	}
	r := a.sess.conversation.toolRecoveryRecord(callID)
	if r == nil || !unresolvedToolRecord(*r) {
		return
	}
	a.releaseSettleTimeoutFence(*r, callID)
}

// releaseSettleTimeoutFences is the R2 release half's sweep face, called at
// Run begin next to the paired-transcript settle (task 1143 ordering: settle
// before the prior snapshot, so the task-717 dismissal snapshot and the
// controller's recovery_required stamp read the corrected state). It catches
// records whose release timer died with a process restart: the fence AGE
// (FinishedAt→now, the same anchor the fire mark uses) judges, mark or no
// mark — the spec's age clause is the deadline, the mark is not required.
func (a *Agent) releaseSettleTimeoutFences() {
	if a == nil || a.sess.conversation == nil {
		return
	}
	for _, r := range a.PendingToolRecovery() {
		finished := r.FinishedAt
		if finished <= 0 {
			finished = r.StartedAt
		}
		if finished <= 0 || time.Since(time.UnixMilli(finished)) < toolSettleFenceReleaseBound {
			continue
		}
		a.releaseSettleTimeoutFence(r, r.Identity.CallID)
	}
}

// releaseSettleTimeoutFence force-releases one watchdog-flagged record and
// returns whether the fence actually came down. Same conventions as the
// manual release paths (tool_recovery_actions.go): a persist that cannot land
// keeps the barrier standing (an unpersisted release must not lift it), and
// the ReleaseCheckpoint event is the record that it did — a failed notice
// emit rolls the record back so the fence state and the audit chain agree.
func (a *Agent) releaseSettleTimeoutFence(r provider.ToolCallRecord, callID string) bool {
	resolved := r
	resolved.State = provider.ToolRunNotStarted
	resolved.Resolution = settleFenceReleaseResolution
	resolved.ResolutionSource = "host"
	resolved.ResolvedAt = time.Now().UnixMilli()
	if !a.sess.conversation.setToolRecoveryRecord(callID, resolved) {
		slog.Error("agent: settle-timeout fence release could not persist",
			"session", a.recoveryLogSessionName(), "call", callID)
		return false
	}
	finished := resolved.FinishedAt
	if finished <= 0 {
		finished = resolved.StartedAt
	}
	// Grep anchor shared with the manual release paths (rx reads
	// fence_wait_ms off exactly this line family).
	slog.Info("agent: recovery fence released",
		"session", a.recoveryLogSessionName(),
		"source", "auto",
		"resolution", settleFenceReleaseResolution,
		"call", callID,
		"tool", resolved.Identity.CanonicalTool,
		"wait_ms", resolved.ResolvedAt-resolved.StartedAt,
		"fence_wait_ms", resolved.ResolvedAt-finished)
	name := strings.TrimSpace(resolved.Identity.CanonicalTool)
	if name == "" {
		name = "tool"
	}
	if err := event.EmitChecked(a.svc.sink, event.Event{
		Kind:               event.Notice,
		Level:              event.LevelInfo,
		Code:               noticeCodeToolSettleFenceReleased,
		Text:               fmt.Sprintf("tool %s result stayed unverified; its pending review record was released automatically after the settle timeout — inspect the workspace before relying on this call", name),
		Detail:             settleFenceReleaseResolution,
		RecoveryCheckpoint: true,
	}); err != nil {
		a.sess.conversation.setToolRecoveryRecord(callID, r)
		slog.Warn("agent: settle-timeout fence release notice not persisted; release rolled back",
			"session", a.recoveryLogSessionName(), "call", callID, "err", err)
		return false
	}
	return true
}
