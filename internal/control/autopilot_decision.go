package control

import (
	"context"
	"time"

	"reasonix/internal/event"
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

// The resolver holds promptResolveMu through its buffered send. The sole
// receiver can safely return to the select for that reply, cancellation or
// revocation. A missing owner without a reply is never an expiry grant.
func (c *Controller) claimAskExpiry(ctx context.Context, id string, reply <-chan []event.AskAnswer, window autopilotWindow) (bool, error) {
	c.promptResolveMu.Lock()
	defer c.promptResolveMu.Unlock()
	if len(reply) != 0 || ctx.Err() != nil {
		return false, nil
	}
	if _, ok := c.promptOwner.Identity(id); !ok {
		return false, context.Canceled
	}
	if !window.active() {
		return false, nil
	}
	c.cancelOwnedPromptLocked(id)
	return true, nil
}

// Done and the winning reply can both be ready after a lost timer race.
// Never overwrite an adopted answer with an unanswered receipt.
func (c *Controller) cancelOrReceiveAsk(id string, reply <-chan []event.AskAnswer) ([]event.AskAnswer, bool) {
	c.promptResolveMu.Lock()
	defer c.promptResolveMu.Unlock()
	select {
	case answers := <-reply:
		return answers, true
	default:
		c.cancelOwnedPromptLocked(id)
		return nil, false
	}
}
