package control

import (
	"sync/atomic"
	"time"
)

// AskTimerSnapshot is a sample of the live decision window, not an answer or authorization.
type AskTimerSnapshot struct {
	State       string
	RemainingMs int64
	Revision    uint64
}

// One Ask loop publishes immutable samples. The zero deadline means parked.
type askTimerWindow struct {
	deadline time.Time
	revision uint64
}

type askTimerWatch struct {
	window atomic.Pointer[askTimerWindow]
}

// Takeover, hover, and reconnect can race with expiry. Drain only a tick
// that is already available before the same Ask loop reuses this timer.
func stopAndDrainAskTimer(timer *time.Timer) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
}

// Arm the existing timer, never a second wake-up. Hover can reset the
// per-question window but cannot move the absolute budget deadline.
func (w *askTimerWatch) arm(timer *time.Timer, wait time.Duration, limit time.Time) *time.Timer {
	// Do not let a concurrent reader reuse the old window during Reset.
	var previous *askTimerWindow
	if w != nil {
		previous = w.window.Swap(nil)
	}
	deadline := time.Now().Add(wait)
	if timer == nil {
		timer = time.NewTimer(wait)
	} else {
		timer.Reset(wait)
	}
	if !limit.IsZero() && limit.Before(deadline) {
		deadline = limit
	}
	if w != nil {
		w.publish(previous, deadline)
	}
	return timer
}

func (w *askTimerWatch) pause() {
	if w == nil {
		return
	}
	current := w.window.Load()
	if current != nil && !current.deadline.IsZero() {
		w.publish(current, time.Time{})
	}
}

func (w *askTimerWatch) publish(current *askTimerWindow, deadline time.Time) {
	revision := uint64(1)
	if current != nil {
		revision = current.revision + 1
	}
	w.window.Store(&askTimerWindow{deadline: deadline, revision: revision})
}

func (w *askTimerWatch) sample() (AskTimerSnapshot, bool) {
	if w == nil {
		return AskTimerSnapshot{}, false
	}
	current := w.window.Load()
	if current == nil || current.revision == 0 {
		return AskTimerSnapshot{}, false
	}
	if current.deadline.IsZero() {
		return AskTimerSnapshot{State: "paused", Revision: current.revision}, true
	}
	remaining := time.Until(current.deadline).Milliseconds()
	if remaining <= 0 || w.window.Load() != current {
		return AskTimerSnapshot{}, false
	}
	return AskTimerSnapshot{State: "running", RemainingMs: remaining, Revision: current.revision}, true
}

// PendingAskTimer omits the optional readout if the decision boundary is
// busy. It never waits for a writer to persist or invokes a prompt callback.
func (c *Controller) PendingAskTimer(identity PromptIdentity) (AskTimerSnapshot, bool) {
	if c == nil || identity.Kind != PromptAsk || identity.PromptID == "" || identity.TurnID == "" || !c.promptResolveMu.TryLock() {
		return AskTimerSnapshot{}, false
	}
	defer c.promptResolveMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed || identity.RuntimeEpoch != c.promptRuntimeEpoch {
		return AskTimerSnapshot{}, false
	}
	turnID, _, _, _ := c.turnEventRuntimeStatus()
	if turnID != identity.TurnID {
		return AskTimerSnapshot{}, false
	}
	owned, ok := c.promptOwner.Prompt(identity.PromptID)
	if !ok || owned.Identity != identity || owned.State != PromptPending {
		return AskTimerSnapshot{}, false
	}
	a := &c.approval
	a.mu.Lock()
	defer a.mu.Unlock()
	pending, ok := a.asks[identity.PromptID]
	if !ok || pending.queued || a.askResolutions[identity.PromptID] != nil {
		return AskTimerSnapshot{}, false
	}
	return pending.timer.sample()
}
