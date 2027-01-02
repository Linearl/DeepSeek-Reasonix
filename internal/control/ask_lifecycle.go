package control

import (
	"context"
	"errors"
	"log"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/pendingcards"
)

// One Ask invocation can visit a delegate, then a local panel. Only the
// panel gets a pending identity. Both attempts share one decision record.
type askLifecycle struct {
	c               *Controller
	questions       []event.AskQuestion
	id, turnID      string
	reply           <-chan []event.AskAnswer
	initiated       bool
	mailID, decider string
}

func (a *askLifecycle) surface() {
	if !a.initiated {
		a.initiated = true
		a.mailID = a.c.recordAskApprovalInitiated(a.c.SessionPath(), a.questions)
	}
}

func (a *askLifecycle) finish() {
	if a.decider == AskDeciderHuman {
		a.surface()
	}
	a.c.recordAskApprovalDecided(a.mailID, a.decider)
}

func (a *askLifecycle) forward(ctx context.Context, delegate agent.Asker, route AskRoute) ([]event.AskAnswer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := time.Now()
	answers, err := boundedAsk(ctx, delegate, a.questions, route.Deadline, func() {
		a.c.sink.Emit(event.Event{
			Kind: event.Notice, Level: event.LevelInfo, Code: "cascade_ask_forwarded",
			Text:   route.CancelNotice,
			Detail: "问题已转发给任务源会话代答；如需亲自处理可在等待期内取消（取消回合 / steer / Esc），超时自动回退到本会话面板。取消入口在 " + route.Deadline.Round(time.Second).String() + " 兜底内始终可见（任务 1022 验收③）",
		})
		a.c.markCascadeWaitBegin(route.Source, len(a.questions))
		a.surface()
	})
	a.c.markCascadeWaitEnd()
	if err != nil {
		log.Printf("[cascade-approval] delegate failed (tl2602 D2 wait=%s elapsed=%s parentCtxErr=%v)", route.Deadline.Round(time.Millisecond), time.Since(start).Round(time.Millisecond), ctx.Err())
		return nil, err
	}
	a.decider = AskDeciderCascadePrefix + route.Source
	return answers, nil
}

// A responder may finish after its deadline. Its reply belongs only to this
// hop, never to the fallback panel. The buffered send cannot stall a late writer.
func boundedAsk(ctx context.Context, delegate agent.Asker, questions []event.AskQuestion, wait time.Duration, onStart func()) ([]event.AskAnswer, error) {
	hop, cancel := context.WithTimeout(withoutHeartbeatTurn(agent.WithCascadeHop(ctx)), wait)
	defer cancel()
	type response struct {
		answers []event.AskAnswer
		err     error
	}
	result := make(chan response, 1)
	_, local := delegate.(*Controller)
	go func() {
		// This goroutine is outside the caller's tool panic boundary.
		defer func() {
			if recover() != nil {
				result <- response{err: errors.New("ask responder failed")}
			}
		}()
		if err := hop.Err(); err != nil {
			result <- response{err: err}
			return
		}
		answers, err := delegate.Ask(hop, questions)
		if !local && hop.Err() != nil {
			result <- response{err: hop.Err()}
			return
		}
		result <- response{answers, err}
	}()
	// Dispatch before publishing notices: synchronous sinks and receipt writes
	// must not use up a short caller deadline before the responder even starts.
	if onStart != nil {
		onStart()
	}
	// A controller arbitrates its own timer against a durable answer. Wait for
	// that verdict and its panel closure before opening the fallback panel.
	if local {
		r := <-result
		return r.answers, r.err
	}
	select {
	case <-hop.Done():
		// A result delivered before expiry still wins if publication was slow.
		select {
		case r := <-result:
			return r.answers, r.err
		default:
			return nil, hop.Err()
		}
	case r := <-result:
		return r.answers, r.err
	}
}

func (a *askLifecycle) answered(answers []event.AskAnswer) ([]event.AskAnswer, error) {
	a.decider = AskDeciderHuman
	// An immediate reply can arrive inside EmitChecked, before the card
	// exists. The waiter is the only place guaranteed to run after enqueue.
	outcome := "answered"
	if !askAnswersHaveSelection(answers) {
		outcome = "dismissed"
	}
	a.c.settlePendingCard(a.id, pendingcards.StateResolved, outcome)
	return answers, nil
}

// The ordinary approval timeout starts only after the panel is emitted. Share
// its cancellation with the resolver without charging time spent in the queue.
func (a *askLifecycle) waitContext(ctx context.Context) (context.Context, context.CancelFunc) {
	m := &a.c.approval
	wait, cancel := m.waitContext(ctx)
	if m.approvalTimeout > 0 {
		m.mu.Lock()
		if p, ok := m.asks[a.id]; ok {
			p.done = wait.Done()
			m.asks[a.id] = p
		}
		m.mu.Unlock()
	}
	return wait, cancel
}

// Check the same timer window published to GC. A paused window has no deadline.
func (p pendingAsk) expired() bool {
	select {
	case <-p.done:
		return true
	default:
	}
	if p.timer != nil {
		w := p.timer.window.Load()
		return w != nil && !w.deadline.IsZero() && !time.Now().Before(w.deadline)
	}
	return false
}

// A persisted answer owns the result even when a timer or cancellation
// also woke the select. Check the buffered reply under the resolver lock
// before either publishing a queued panel or retiring a visible one.
func (a *askLifecycle) claimPanel(ctx context.Context, expiry string) ([]event.AskAnswer, error, bool) {
	c := a.c
	c.promptResolveMu.Lock()
	defer c.promptResolveMu.Unlock()
	select {
	case answers := <-a.reply:
		answers, err := a.answered(answers)
		return answers, err, true
	default:
	}
	err := ctx.Err()
	if _, ok := c.promptOwner.Identity(a.id); !ok && err == nil {
		err = context.Canceled
	}
	if err == nil && expiry != "" && expiry != AskDeciderCancelled {
		a.decider = expiry
		// A policy decision is reconcilable, but has no adopted human selections.
		var outcome string
		switch expiry {
		case AskDeciderAutopilotAutoDecide:
			outcome = "auto_answered"
		case AskDeciderAutopilotTimeoutRefusal:
			outcome = "timeout_refused"
		case AskDeciderAutopilotTimeoutStop:
			outcome = "timeout_stopped"
		}
		c.recordPromptFinalDecision(a.id, a.turnID, PromptAsk, outcome, false, nil)
		// tl2498: a policy decision leaves the durable ask rows too — the
		// question row plus a final answer row carrying the outcome, so a
		// reloaded transcript shows how the ask ended even with no human pick.
		c.recordAskTranscriptRows(a.id, a.questions, outcome, nil)
	}
	if expiry != "" || err != nil {
		c.cancelOwnedPromptLocked(a.id)
	}
	return nil, err, err != nil
}

func (a *askLifecycle) endWait(ctx context.Context, decider string) ([]event.AskAnswer, error, bool) {
	answers, err, done := a.claimPanel(ctx, decider)
	if err != nil {
		a.c.recordUnansweredAsk(a.id, a.turnID, a.questions, err)
		a.c.expirePendingCardErr(a.id, err)
	} else if !done {
		a.c.expirePendingCard(a.id)
	}
	return answers, err, done
}
