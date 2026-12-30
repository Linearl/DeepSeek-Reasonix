package control

import (
	"context"
	"log/slog"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl2567 停止简化（取代任务461-P7 三级终止的点击阶梯）: the single-stop
// state machine.
//
// The user presses stop once; the controller cancels the pinned turn exactly
// once and arms ONE bounded auto-finalization deadline. There is no
// click-driven escalation: a repeat press, a duplicate cross-surface delivery
// and a timeout retry are all idempotent — they return the same handling
// status (level + deadline unchanged), never re-signal the cancel and never
// fire the force early. When the deadline passes without the turn having
// settled, the controller fires the executor's force-abandon on its own
// (the same machinery the old L3 drove: process-tree cancel, unresponsive-tool
// quarantine, unknown-side-effect recording and recovery confirmation are all
// reused unchanged — only the click ladder is gone).
//
// The thresholds are vars so tests can shrink them; production runs on the
// defaults. 阈值口径（tl2567 实测后定值）：stopFinalizeAfter 覆盖正常路径
// （协作工具 ≲1s；进程树取消 ≲ shellWaitDelay 5s）与执行器自身的无响应
// 隔离窗（serialCancelStragglerGrace 15s），同时不得越过旧三级终止的自动
// 收尾上限（30s 保底 + 15s 倒计时 = 45s）——回归边界。

var (
	// stopFinalizeAfter is the single bounded auto-finalization deadline: how
	// long a stop may wait for the turn to settle before the executor
	// force-abandon fires automatically. Regression boundary = the retired
	// 任务461-P7 auto envelope (30s + 15s = 45s).
	stopFinalizeAfter = 30 * time.Second
)

// Stop levels (mirrored to the frontend via RuntimeStatus /
// RuntimeStateSnapshot.StopLevel). StopLevelGrace is retired by tl2567 — the
// constant stays for old-client wire compatibility (a legacy mirror value
// renders as plain stopping), but production never produces it.
const (
	StopLevelNone   = 0 // no stop in flight
	StopLevelNormal = 1 // stop acknowledged; the auto-finalization deadline is armed
	StopLevelGrace  = 2 // retired (461-P7 L2): legacy mirrors only, never produced
	StopLevelForce  = 3 // the auto-finalization fired; the executor is unwinding
)

// CancelStop is the unnumbered stop entry (edit-resend's runtime unwind, the
// no-turn receipt leg). It targets whatever turn is live at the call and is
// idempotent exactly like CancelStopIfTurn.
func (c *Controller) CancelStop() {
	_, _ = c.requestStop(stopRequest{})
}

// CancelStopIfTurn stops only the named active turn. lockBinding pins the
// host binding for the decision and returns its unlock function, or nil on
// mismatch. The host lock never spans event delivery, cancellation or IO.
// Repeat calls for the same (already stopping) turn return the same handling
// status without signaling again.
func (c *Controller) CancelStopIfTurn(expectedTurnID, expectedPath string, lockBinding func() func()) (level int, matched bool) {
	if c == nil || expectedTurnID == "" || lockBinding == nil {
		return StopLevelNone, false
	}
	return c.requestStop(stopRequest{turnID: expectedTurnID, path: expectedPath, lockBinding: lockBinding})
}

type stopTurnIdentity struct {
	id    string // bound only after ledger.Begin succeeds
	epoch uint64 // changes on every reset, even without a ledger
}

type stopRequest struct {
	turnID      string
	path        string
	lockBinding func() func()
	epoch       uint64
	automatic   bool // the auto-finalization timer requesting its one transition
}

type stopAction struct {
	level  int
	turnID string
	target turnCancel
	force  context.CancelFunc
	// repeat marks an idempotent read of an already-armed stop: the caller
	// gets the current handling status and nothing else happens — no cancel
	// signal, no event, no timer churn (tl2567 一次取消).
	repeat bool
}

func (c *Controller) requestStop(req stopRequest) (int, bool) {
	action, ok := c.prepareStop(req)
	if !ok {
		return StopLevelNone, false
	}
	if action.repeat {
		return action.level, true
	}
	if action.level == StopLevelNone {
		// The turn context is gone: the coded no-turn receipt (tl1304 ③) —
		// including the active-goal stop half the plain cancel carries — and
		// the runtime mirror refresh; never fabricated turn traffic.
		c.finishCancel("", false, c.noTurnOutcome())
		return StopLevelNone, false
	}
	// Force has an independent signal. An approval can be blocked in a
	// synchronous subscriber while holding promptResolveMu.
	if action.force != nil {
		action.force()
		slog.Warn("control: stop auto-finalization fired (tl2567); the executor will abandon tools that ignore termination")
	}
	if action.target.cancel != nil {
		c.promptResolveMu.Lock()
		c.signalCancel(action.target)
		c.promptResolveMu.Unlock()
	}
	if action.turnID != "" || action.target.cancel != nil {
		c.emitTurnStatus(event.TurnCancelling, action.turnID)
	}
	c.refreshRuntimeState(event.Event{})
	return action.level, true
}

// Lock order: host binding → c.mu → ledger. Capture both
// cancellation handles before releasing the binding; never look them up again.
func (c *Controller) prepareStop(req stopRequest) (stopAction, bool) {
	if req.lockBinding != nil {
		release := req.lockBinding()
		if release == nil {
			return stopAction{}, false
		}
		defer release()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if req.turnID != "" && !c.matchesStopTurnLocked(req.turnID, req.path) {
		return stopAction{}, false
	}
	if req.automatic {
		// The auto-finalization timer: one exact transition (Normal → Force)
		// on the turn it was armed for, and nothing else.
		if !c.stopTimerCurrentLocked(req) {
			return stopAction{}, false
		}
		return c.applyStopForceLocked(), true
	}
	if c.cancel == nil {
		// No live turn context (finished, failed, or never admitted): drop
		// any stale armed state and report the coded receipt. A late request
		// never chases a successor turn.
		c.resetStopEscalationLocked()
		return stopAction{level: StopLevelNone}, true
	}
	if c.stopLevel != StopLevelNone {
		// tl2567: a repeat press / duplicate delivery / timeout retry on the
		// already-stopped turn — same handling status, one cancel, no
		// escalation. Reading the state never mutates it.
		return stopAction{level: c.stopLevel, turnID: c.stopTurn.id, repeat: true}, true
	}
	return c.armStopLocked(), true
}

func (c *Controller) matchesStopTurnLocked(turnID, path string) bool {
	// A new tab may not have a path yet. Once published, it must still
	// agree with the controller, including during session promotion.
	if path != "" && c.sessionPath != path {
		return false
	}
	if !c.running || c.closed || c.rotating || c.finishing || c.cancel == nil || c.stopTurn.id != turnID {
		return false
	}
	ledger := c.turnEventLedger()
	return ledger != nil && ledger.ActiveTurnID() == turnID
}

// armStopLocked arms the single bounded auto-finalization window and captures
// both cancellation handles in the same critical section. Callers hold c.mu.
func (c *Controller) armStopLocked() stopAction {
	c.armStopEscalationLocked()
	return stopAction{level: StopLevelNormal, turnID: c.stopTurn.id, target: c.captureCancelLocked(CancelSourceStopButton)}
}

// armStopEscalationLocked arms the one deadline. A plain Cancel also lands
// here (via captureCancelLocked), so every stop entry gets the same bounded
// auto-finalization. Callers hold c.mu.
func (c *Controller) armStopEscalationLocked() {
	c.stopLevel = StopLevelNormal
	c.stopDeadline = time.Now().Add(stopFinalizeAfter)
	c.scheduleStopLocked(stopFinalizeAfter)
}

func (c *Controller) stopTimerCurrentLocked(req stopRequest) bool {
	return c.stopTurn.epoch == req.epoch && c.stopLevel == StopLevelNormal && c.cancel != nil
}

func (c *Controller) scheduleStopLocked(delay time.Duration) {
	req := stopRequest{automatic: true, epoch: c.stopTurn.epoch}
	c.stopTimers = append(c.stopTimers, time.AfterFunc(delay, func() {
		c.mu.Lock()
		current, turnID := c.stopTimerCurrentLocked(req), c.stopTurn.id
		c.mu.Unlock()
		if !current {
			return
		}
		c.emitStopTimeout(turnID)
		// A notice subscriber may finish the turn or press Stop itself.
		// prepareStop rechecks the exact timer transition under c.mu.
		_, _ = c.requestStop(req)
	}))
}

func (c *Controller) emitStopTimeout(turnID string) {
	slog.Info("control: stop auto-finalization deadline reached; firing the executor force-abandon (tl2567)")
	c.sink.Emit(event.Event{
		Kind: event.Notice, Code: event.NoticeCodeStopEscalated, Level: event.LevelWarn, TurnID: turnID,
		Text:   "Stop timed out waiting for the turn to settle; the executor is force-finalizing it automatically.",
		Detail: "level=force",
	})
}

func (c *Controller) armStopEscalation() {
	c.mu.Lock()
	live := c.cancel != nil
	if live && c.stopLevel == StopLevelNone {
		c.armStopEscalationLocked()
	}
	c.mu.Unlock()
	if !live {
		c.logNoTurnStopReceipt("arm_stop_escalation", c.noTurnOutcome())
	}
	c.refreshRuntimeState(event.Event{})
}

// applyStopForceLocked fires the executor force-abandon transition. Callers
// hold c.mu; the signal itself is delivered by the caller of prepareStop.
func (c *Controller) applyStopForceLocked() stopAction {
	action := stopAction{level: StopLevelForce, turnID: c.stopTurn.id}
	if c.stopLevel != StopLevelForce {
		action.force = c.forceCancel
	}
	c.stopLevel = StopLevelForce
	c.stopDeadline = time.Time{}
	c.clearStopTimersLocked()
	return action
}

// resetStopEscalationLocked drops the stop state once the turn is gone
// (completed, failed, or force-unwound): the next stop starts fresh.
// Callers hold c.mu.
func (c *Controller) resetStopEscalationLocked() {
	c.stopTurn.epoch++
	c.stopTurn.id = ""
	c.stopLevel = StopLevelNone
	c.stopDeadline = time.Time{}
	c.clearStopTimersLocked()
}

func (c *Controller) clearStopTimersLocked() {
	for _, t := range c.stopTimers {
		t.Stop()
	}
	c.stopTimers = nil
}

// stopForceContext is a small helper for tests: it mirrors the admission
// wiring (independent force context + stamped Done channel).
func stopForceContext(base context.Context) (context.Context, context.CancelFunc, context.CancelFunc) {
	ctx, cancel := context.WithCancel(base)
	forceCtx, forceCancel := context.WithCancel(base)
	return agent.WithStopForce(ctx, forceCtx.Done()), cancel, forceCancel
}
