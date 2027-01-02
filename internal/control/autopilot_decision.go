package control

import (
	"time"
)

// Each arm gets a distinct channel. Closing it wakes parked timers too,
// and a later arm cannot make an earlier window current again.
type autopilotWindow struct {
	revoked        <-chan struct{}
	askWait        time.Duration
	approvalGrace  time.Duration
	timeoutRefusal bool
	autoContinue   bool
}

func (c *Controller) autopilotWindow() autopilotWindow {
	c.autopilotMu.Lock()
	defer c.autopilotMu.Unlock()
	return autopilotWindow{
		revoked:        c.autopilotRevoked,
		askWait:        c.autopilotAskWaitFor(),
		approvalGrace:  c.autopilotApprovalGrace,
		timeoutRefusal: c.autopilotAskTimeoutEnabled,
		autoContinue:   c.autopilotAskAutoContinue,
	}
}

func (w autopilotWindow) active() bool {
	select {
	case <-w.revoked:
		return false
	default:
		return w.revoked != nil
	}
}

// An explicit ask grant exempts reversible questions only. A queued prompt
// must also lose the countdown on the wire if its generation was revoked.
func (w autopilotWindow) askTimers(reversible, explicitGrant bool) (interactive, highRisk bool, waitMs int64) {
	if !w.active() || (reversible && explicitGrant) {
		return false, false, 0
	}
	return reversible, !reversible, w.askWait.Milliseconds()
}
