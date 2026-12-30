package control

import (
	"context"
	"log/slog"
	"time"

	"reasonix/internal/event"
)

// cancelTurnOutcome tells the caller what a cancel actually did (tl1304 ③
// 后端诚实化). A stop pressed against a controller whose turn context is
// already gone (finishGuardedTurn cleared c.cancel at body return) used to be
// a silent no-op — no event, no receipt, no state change — so neither the
// desktop bridge nor the escalation ladder could tell "cancel delivered" from
// "nothing to cancel", and N presses were N unacknowledged writes. The
// receipt names the shape; every no-turn path now also refreshes the runtime
// mirror so a stale projection reconciles instead of echoing a dead turn.
type cancelTurnOutcome int

const (
	// cancelTurnLive: a live turn context existed and the cancel signal fired.
	cancelTurnLive cancelTurnOutcome = iota
	// cancelTurnIdle: no context and this controller never produced turn
	// activity (fresh runtime / session-level stop on an idle tab).
	cancelTurnIdle
	// cancelTurnFinished: no context because the turn already ended — the
	// context was torn down at finish (or by a stall self-heal). This is the
	// wedge-adjacent shape the 诊断报告 called out: RuntimeStatus still reports
	// busy (finishing merge) while the stop finds nothing to cancel.
	cancelTurnFinished
)

func (o cancelTurnOutcome) String() string {
	switch o {
	case cancelTurnLive:
		return "live"
	case cancelTurnIdle:
		return "idle"
	default:
		return "finished"
	}
}

// noTurnOutcome classifies why a stop found no live turn context: a ledger
// with any recorded activity means a turn existed and ended (finished); no
// activity at all means this controller never admitted a turn (idle). Same
// liveness source tl1288's heal reads. Call without holding c.mu (the c.mu →
// ledger.mu order is fine too; this helper simply never takes c.mu).
func (c *Controller) noTurnOutcome() cancelTurnOutcome {
	if ledger := c.turnEventLedger(); ledger != nil && ledger.LastActivityAt() > 0 {
		return cancelTurnFinished
	}
	return cancelTurnIdle
}

// Cancel aborts the in-flight turn. A goroutine blocked awaiting approval
// unblocks via the cancelled context. Re-entry is idempotent — tl1304 ① keeps
// the stop button enabled through the cancelling window, so presses may land
// while an earlier cancel is still unwinding: each re-run takes the same
// fast path (context cancel is a no-op the second time) and, at worst, emits
// one redundant TurnCancelling status.
func (c *Controller) Cancel() {
	c.CancelFrom(CancelSourceUnspecified)
}

// CancelFrom is Cancel with the caller's origin attached to the cancel log
// line (tl2602 D1): the summary line used to read "cancel requested" with no
// way to tell a stop press from a remote stop, a new submission interrupting
// the running turn, or a self-heal. source is a stable snake_case token, never
// free-form text. Behavior is byte-identical to Cancel.
func (c *Controller) CancelFrom(source string) {
	c.promptResolveMu.Lock()
	turnID, cancelled, outcome := c.cancelTurnFromLocked(source)
	c.promptResolveMu.Unlock()
	c.finishCancel(turnID, cancelled, outcome)
}

// cancelLocked is Cancel for callers that already hold promptResolveMu.
func (c *Controller) cancelLocked() {
	c.cancelLockedFrom(CancelSourceUnspecified)
}

func (c *Controller) cancelLockedFrom(source string) {
	turnID, cancelled, outcome := c.cancelTurnFromLocked(source)
	c.finishCancel(turnID, cancelled, outcome)
}

// cancelTurnLocked signals the turn before any observable work: the status
// emit that follows is a synchronous event barrier, and a stalled event lane
// must never keep the provider stream or a tool process alive after Stop.
// A torn-down context returns the coded no-turn receipt (tl1304 ③) instead
// of silently pretending a cancel happened.
func (c *Controller) cancelTurnLocked() (string, bool, cancelTurnOutcome) {
	return c.cancelTurnFromLocked(CancelSourceUnspecified)
}

func (c *Controller) cancelTurnFromLocked(source string) (string, bool, cancelTurnOutcome) {
	c.mu.Lock()
	if c.cancel == nil {
		c.mu.Unlock()
		return "", false, c.noTurnOutcome()
	}
	target := c.captureCancelLocked(source)
	c.mu.Unlock()
	c.signalCancel(target)
	return target.turnID, true, cancelTurnLive
}

type turnCancel struct {
	cancel            context.CancelFunc
	turnID            string
	epoch, generation uint64
	// source names who requested the cancel (tl2602 D1); see CancelFrom.
	source string
}

func (c *Controller) captureCancelLocked(source string) turnCancel {
	if c.stopLevel == StopLevelNone {
		c.armStopEscalationLocked()
	}
	c.canceling = true
	c.cancelingSince = time.Now()
	return turnCancel{c.cancel, c.stopTurn.id, c.stopTurn.epoch, c.turnGeneration, source}
}

// CancelSource* name every origin that can end a turn's context (tl2602 D1).
// The desktop and control callers pass these to CancelFrom so the summary
// "cancel requested" line answers "who cancelled" without log archaeology.
const (
	CancelSourceUnspecified         = "unspecified"
	CancelSourceStopButton          = "stop_button"
	CancelSourceRemoteSession       = "remote_session_stop"
	CancelSourceRemoteDevice        = "remote_device_takeover"
	CancelSourceNewSubmission       = "new_submission_interrupt"
	CancelSourceStallHeal           = "stall_self_heal"
	CancelSourceRestartUpdate       = "restart_update_gate"
	CancelSourceSessionClear        = "session_clear"
	CancelSourceSessionDelete       = "session_delete"
	CancelSourceArchiveTopic        = "archive_topic"
	CancelSourceCloseTab            = "close_tab"
	CancelSourceAcknowledge         = "acknowledge_prompts"
	CancelSourceDetachRelease       = "detached_idle_release"
	CancelSourceDetachWall          = "detached_heartbeat_wall_clock"
	CancelSourceTabEvict            = "tab_evict"
	CancelSourceInboxDiscard        = "inbox_discard"
	CancelSourcePreflightStallAbort = "preflight_stall_abort"
)

// logCancelSource names the origin for the cancel paths that cancel the turn
// context directly instead of through signalCancel (tl2602 D1).
func logCancelSource(source string) {
	slog.Info("control: cancel requested (direct turn context cancel)", "source", source)
}

// cancelTurnForNewSubmission is the Claude Code-style interrupt of a running
// turn by a new submission (tl2602 D1): cancels the turn context under c.mu
// and names the origin, which this path never used to log at all.
func (c *Controller) cancelTurnForNewSubmission() {
	if c.cancel == nil {
		return
	}
	logCancelSource(CancelSourceNewSubmission)
	c.cancel()
}

// Caller holds promptResolveMu only. No host lock spans inbox IO or callbacks.
func (c *Controller) signalCancel(target turnCancel) {
	slog.Info("control: cancel requested (canceling armed)", "generation", target.generation, "source", target.source)
	// tl1357 形态②（cancel 不丢引导）：在 cancel() 信号发出【之前】快照本回合
	// 已受理（steer_accepted）的持久 steer 行。取消后的 unwind 会跑 agent 的
	// flushSteerQueue，把未消费行的 loader 再拉一遍（把行翻成 steer_consumed）
	// 并发 unapplied 通知——若在快照之后再读状态，窗口内翻动的行会被漏掉。
	// 快照集合由 TurnDone 的 tl-1213 requeue 通道消费（SetState queued +
	// ConvertIntent follow-up），这些消息回到重放队列，按 FIFO 作为下一轮
	// 输入被派发，不再依赖 desktop 侧任何内存队列存活。用户 Stop / 停止升级 /
	// 跨会话 stop 钩子都汇入本入口，语义自动对齐；watchdog abort 路径
	// （maybeAbortPreflightStalledTurn）也走本入口，canceling 位避免双写。
	// 正常完成不经过本入口，「steer 迟到」既有语义
	// （Uncertain 人工检视，防 #7045 过期指令重放）保持不变。
	c.armTurnSteerRequeue(target.generation, target.epoch)
	target.cancel()
	c.mu.Lock()
	if target.epoch != c.stopTurn.epoch {
		c.mu.Unlock()
		return
	}
	cancels := c.promptOwner.takeCancels()
	c.approval.clearAll()
	c.mu.Unlock()
	for _, cancel := range cancels {
		_ = cancel()
	}
}

// logNoTurnStopReceipt is the tl1304 ③ coded receipt for a stop that found no
// live turn context: one log line naming the shape (idle vs finished). Call
// without holding any controller lock; the runtime mirror refresh is the
// caller's job (every no-turn site refreshes right after).
func (c *Controller) logNoTurnStopReceipt(site string, outcome cancelTurnOutcome) {
	slog.Info("control: stop found no live turn context (tl1304 ③ coded receipt)",
		"site", site, "outcome", outcome.String(),
		"action", "no_op_receipt_and_runtime_mirror_refresh")
}

func (c *Controller) finishCancel(turnID string, cancelled bool, outcome cancelTurnOutcome) {
	defer c.refreshRuntimeState(event.Event{})
	if cancelled {
		c.emitTurnStatus(event.TurnCancelling, turnID)
		return
	}
	// tl1304 ③: the no-turn stop is an honest, coded receipt + mirror refresh
	// (the defer above) instead of the old silent return. Still deliberately
	// NO TurnCancelling event — faking turn traffic for a turn that is not
	// there would be its own dishonesty and could wedge the next turn's UI.
	c.logNoTurnStopReceipt("cancel", outcome)
	if c.goals.active() {
		c.stopGoal(GoalStatusStopped, goalCauseStopRequested, "stop requested while no turn was running")
	}
}
