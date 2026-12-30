package control

import (
	"context"
	"log/slog"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// 任务461-P7 三级终止交互: the stop escalation state machine.
//
// The user-facing stop button escalates across three levels, and each press of
// the button advances exactly one level (the UI mirrors level + deadline from
// RuntimeStatus and simply calls CancelStop again — the kill semantics live
// here, not in the webview, so they survive a closed window):
//
//	L1 (1st press): the ordinary graceful cancel — the tool/turn keeps its
//	    normal exit window (acceptance: ≤1s when tools cooperate). A fallback
//	    timer opens the grace automatically when nothing responds (ruling ④).
//	L2 (2nd press): the bounded force grace — a countdown (default 15s, ruling
//	    ②) after which the executor force-abandons whatever is still running.
//	L3 (3rd press, or any press during the grace): immediate force — the
//	    force context fires the executor's abandon watchdog (goroutine 类工具
//	    记录+隔离，执行器不等它、UI 立即释放，ruling ⑤) alongside the turn
//	    cancel, which kills process-backed tools via their existing
//	    exec.Cancel/process-tree paths.
//
// The thresholds are vars so tests can shrink them; production runs on the
// defaults. 阈值可配置（ruling ⑦）：跑 build/test 这类长任务的会话可以把两个
// 窗口调大再停止，避免长任务被误升级。

var (
	// stopAutoGraceAfter bounds how long a normal (L1) stop may go without
	// the turn ending before the grace opens on its own (ruling ④'s 保底).
	stopAutoGraceAfter = 30 * time.Second
	// stopForceGrace is the L2 countdown: how long the force grace waits
	// before the executor force-abandons (ruling ②).
	stopForceGrace = 15 * time.Second
)

// Stop escalation levels (mirrored to the frontend via RuntimeStatus /
// RuntimeStateSnapshot.StopLevel).
const (
	StopLevelNone   = 0 // no stop in flight
	StopLevelNormal = 1 // L1: graceful cancel requested
	StopLevelGrace  = 2 // L2: force grace running (countdown to force)
	StopLevelForce  = 3 // L3: executor force-abandon fired
)

// CancelStop is the stop button's escalation entry. Each call advances one
// level; a controller with no live turn behaves like the ordinary Cancel.
func (c *Controller) CancelStop() {
	c.advanceStop(stopRequest{})
}

// CancelStopIfTurn advances only the named active turn. lockBinding pins the
// host binding for the decision and returns its unlock function, or nil on
// mismatch. The host lock never spans event delivery, cancellation or IO.
func (c *Controller) CancelStopIfTurn(expectedTurnID, expectedPath string, lockBinding func() func()) (level int, matched bool) {
	if c == nil || expectedTurnID == "" || lockBinding == nil {
		return StopLevelNone, false
	}
	return c.advanceStop(stopRequest{turnID: expectedTurnID, path: expectedPath, lockBinding: lockBinding})
}

type stopTurnIdentity struct {
	id    string // bound only after ledger.Begin succeeds
	epoch uint64 // changes on every reset, even without a ledger
}

type stopRequest struct {
	turnID      string
	path        string
	lockBinding func() func()
	level       int // zero advances one step; timers request one exact transition
	epoch       uint64
	automatic   bool
}

type stopAction struct {
	level  int
	turnID string
	target turnCancel
	force  context.CancelFunc
}

func (c *Controller) advanceStop(req stopRequest) (int, bool) {
	action, ok := c.prepareStop(req)
	if !ok {
		return StopLevelNone, false
	}
	// Force has an independent signal. An approval can be blocked in a
	// synchronous subscriber while holding promptResolveMu.
	if action.force != nil {
		action.force()
		slog.Warn("control: stop escalated to force (任务461-P7 L3); the executor will abandon tools that ignore termination")
	}
	if action.target.cancel != nil {
		c.promptResolveMu.Lock()
		c.signalCancel(action.target)
		c.promptResolveMu.Unlock()
	}
	if action.level == StopLevelNone {
		switch req.level {
		case StopLevelGrace:
			c.logNoTurnStopReceipt("open_stop_grace", c.noTurnOutcome())
			c.refreshRuntimeState(event.Event{})
		case StopLevelForce:
			c.logNoTurnStopReceipt("fire_stop_force", c.noTurnOutcome())
			c.refreshRuntimeState(event.Event{})
		default:
			c.finishCancel("", false, c.noTurnOutcome())
		}
		return StopLevelNone, false
	}
	if action.level == StopLevelGrace {
		slog.Info("control: force grace opened (任务461-P7 L2)", "grace_ms", stopForceGrace.Milliseconds())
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
	if req.automatic && !c.stopTimerCurrentLocked(req) {
		return stopAction{}, false
	}
	if c.cancel == nil {
		if req.level == StopLevelForce {
			c.resetStopEscalationLocked()
		}
		return stopAction{}, true
	}
	level := req.level
	if level == StopLevelNone {
		level = min(c.stopLevel+1, StopLevelForce)
	} else if c.stopLevel >= level {
		return stopAction{}, false
	}
	return c.applyStopLocked(level), true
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

func (c *Controller) applyStopLocked(level int) stopAction {
	action := stopAction{level: level, turnID: c.stopTurn.id}
	switch level {
	case StopLevelGrace:
		c.stopLevel = StopLevelGrace
		c.stopDeadline = time.Now().Add(stopForceGrace)
		c.scheduleStopLocked(stopForceGrace, StopLevelForce)
		return action
	case StopLevelForce:
		if c.stopLevel != StopLevelForce {
			action.force = c.forceCancel
		}
		c.stopLevel = StopLevelForce
		c.stopDeadline = time.Time{}
		c.clearStopTimersLocked()
	}
	action.target = c.captureCancelLocked(CancelSourceStopButton)
	return action
}

// A plain Cancel also arms L1. Do it before emitting any event, as an
// observer may finish this turn and start another synchronously.
func (c *Controller) armStopEscalationLocked() {
	c.stopLevel = StopLevelNormal
	c.stopDeadline = time.Time{}
	c.scheduleStopLocked(stopAutoGraceAfter, StopLevelGrace)
}

func (c *Controller) stopTimerCurrentLocked(req stopRequest) bool {
	return c.stopTurn.epoch == req.epoch && c.stopLevel+1 == req.level && c.cancel != nil
}

func (c *Controller) scheduleStopLocked(delay time.Duration, level int) {
	req := stopRequest{automatic: true, epoch: c.stopTurn.epoch, level: level}
	c.stopTimers = append(c.stopTimers, time.AfterFunc(delay, func() {
		c.mu.Lock()
		current, turnID := c.stopTimerCurrentLocked(req), c.stopTurn.id
		c.mu.Unlock()
		if !current {
			return
		}
		c.emitStopTimeout(level, turnID)
		// A notice subscriber may finish the turn or press Stop itself.
		// prepareStop rechecks the exact timer transition under c.mu.
		c.advanceStop(req)
	}))
}

func (c *Controller) emitStopTimeout(level int, turnID string) {
	notice := event.Event{Kind: event.Notice, Code: event.NoticeCodeStopEscalated, Level: event.LevelWarn, TurnID: turnID}
	if level == StopLevelGrace {
		slog.Info("control: stop unacknowledged; opening the force grace automatically (任务461-P7 ④)")
		notice.Text = "Stop timed out waiting for the turn to settle; escalating to force stop grace."
		notice.Detail = "level=grace"
	} else {
		slog.Info("control: force grace expired; firing the executor force-abandon (任务461-P7)")
		notice.Text = "Force-stop grace expired; the executor is abandoning tools that ignored termination."
		notice.Detail = "level=force"
	}
	c.sink.Emit(notice)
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

func (c *Controller) openStopGrace() {
	c.advanceStop(stopRequest{level: StopLevelGrace})
}

func (c *Controller) fireStopForce() {
	c.advanceStop(stopRequest{level: StopLevelForce})
}

// resetStopEscalationLocked drops the escalation state once the turn is gone
// (completed, failed, or force-unwound): the next stop starts fresh at L1.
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
