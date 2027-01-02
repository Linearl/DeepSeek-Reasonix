package control

import (
	"context"
	"errors"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/event"
)

type approvalSourceKey struct {
	owner *Controller
	path  string
}

type approvalSource struct {
	contact   string
	messageID string
}

// MessageID binds the first lookup to the admitted delivery. Generation
// detects a replacement even if the same message is registered again.
type CascadeGrant struct {
	*Controller
	MessageID  string
	Generation uint64
}

type approvalHopKey struct{}

type approvalHop struct {
	owner    *Controller
	delegate agent.Asker
	source   CascadeSource
	grant    CascadeGrant
	turn     context.Context
	turnID   string
	epoch    string
}

var errStaleApprovalSource = errors.New("approval source no longer current")

// A forwarded approval arrives on the child's context. Only the receiver's
// own admitted turn can nominate the next source.
func (c *Controller) approvalSender(ctx context.Context, path string) approvalSource {
	if hop, _ := ctx.Value(approvalHopKey{}).(*approvalHop); hop != nil {
		if hop.grant.Controller != c || hop.turn == nil {
			return approvalSource{}
		}
		ctx = hop.turn
	}
	sender, _ := ctx.Value(approvalSourceKey{c, path}).(approvalSource)
	return sender
}

func (c *Controller) approvalDelegate(ctx context.Context) *approvalHop {
	if ctx.Err() != nil || c.onCascadeDelegate == nil || c.onCascadeSourceCapability == nil {
		return nil
	}
	path := c.SessionPath()
	sender := c.approvalSender(ctx, path)
	if sender.contact == "" || sender.messageID == "" || !config.CascadeApprovalLive() {
		return nil
	}
	delegate, source, ok := c.onCascadeDelegate(path)
	if !ok || delegate == nil || source != sender.contact {
		return nil
	}
	capability := c.onCascadeSourceCapability(source)
	if capability == nil || capability.Contact != source || !cascadeLegal(askRouteInputs{source: *capability, cascadeLive: true}) {
		return nil
	}
	hop := &approvalHop{owner: c, delegate: delegate, source: *capability}
	switch d := delegate.(type) {
	case CascadeGrant:
		if d.Generation == 0 || d.MessageID != sender.messageID {
			return nil
		}
		hop.grant = d
	case *Controller:
		hop.grant.Controller = d
	default:
		return hop
	}
	if !hop.bindTurn() {
		return nil
	}
	return hop
}

func (h *approvalHop) bindTurn() bool {
	c := h.grant.Controller
	if c == nil || c == h.owner {
		return false
	}
	h.turnID, h.epoch = c.promptIdentitySnapshot()
	c.mu.Lock()
	defer c.mu.Unlock()
	if h.turnID == "" || c.canceling || !c.matchesStopTurnLocked(h.turnID, "") {
		return false
	}
	h.turn = c.cascadeTurn
	return h.turn != nil && h.turn.Err() == nil
}

func (h *approvalHop) current(ctx context.Context) bool {
	now := h.owner.approvalDelegate(ctx)
	return now != nil && now.grant == h.grant && now.source.Contact == h.source.Contact &&
		now.turnID == h.turnID && now.epoch == h.epoch && ctx.Err() == nil
}

func (h *approvalHop) Ask(ctx context.Context, questions []event.AskQuestion) ([]event.AskAnswer, error) {
	if !h.current(ctx) {
		return nil, errStaleApprovalSource
	}
	wait := context.WithValue(ctx, approvalHopKey{}, h)
	if h.turn != nil {
		var cancel context.CancelFunc
		wait, cancel = context.WithCancel(wait)
		defer cancel()
		stop := context.AfterFunc(h.turn, cancel)
		defer stop()
	}
	answers, err := h.delegate.Ask(wait, questions)
	if err != nil {
		return nil, err
	}
	if wait.Err() != nil || !h.current(ctx) {
		return nil, errStaleApprovalSource
	}
	return answers, nil
}

// A forwarded prompt can queue behind another card while its source finishes.
func (c *Controller) approvalPromptCurrent(ctx context.Context, identity PromptIdentity, turnID, epoch string) bool {
	hop, _ := ctx.Value(approvalHopKey{}).(*approvalHop)
	return hop == nil || (hop.grant.Controller == c && ctx.Err() == nil && hop.turn.Err() == nil &&
		hop.turnID == turnID && hop.epoch == epoch && identity.TurnID == turnID && identity.RuntimeEpoch == epoch)
}

func (c *Controller) askApprovalSource(ctx context.Context, tool, subject, reason string, args []byte) (source string, allow bool, err error) {
	if agent.CascadeHopExhausted(ctx) {
		return "", false, nil
	}
	// tl2681 (tl2678 D1): the tl2602 attended screen gates approvals too —
	// ask mode never delegates the confirmation; an attended session keeps
	// its approvals local. A-3 (2521) was exactly the unguarded path.
	if c.ToolApprovalMode() == ToolApprovalAsk {
		return "", false, nil
	}
	if !c.autopilot.Load() && c.approvalSender(ctx, c.SessionPath()).contact == "" {
		return "", false, nil
	}
	delegate := c.approvalDelegate(ctx)
	if delegate == nil {
		return "", false, nil
	}
	// tl2681 (tl2678 D2/R3): no mounted answer surface (LiveResponder) means
	// nobody home — fail-closed local. Approval-only: the ask lane never
	// reads this field (Non-goal: its routeAsk chain untouched).
	if !delegate.source.LiveResponder {
		return "", false, nil
	}
	route := cascadeRoute(askRouteInputs{source: delegate.source, cascadeWait: c.approvalCascadeWait()})
	question := event.AskQuestion{
		ID: "approval-" + tool, Header: tool, Prompt: approvalCascadePrompt(subject, reason),
		Options: []event.AskOption{
			{Label: "Allow", Description: "grant this one request"},
			{Label: "Deny", Description: "refuse and let the model find another way"},
		},
	}
	c.markCascadeWaitBegin(route.Source, 1)
	defer c.markCascadeWaitEnd()
	wait, cancel := context.WithTimeout(ctx, route.Deadline)
	defer cancel()
	answers, err := delegate.Ask(withoutHeartbeatTurn(agent.WithCascadeHop(wait)), []event.AskQuestion{question})
	if err != nil {
		return route.Source, false, err
	}
	if wait.Err() != nil {
		return route.Source, false, wait.Err()
	}
	if len(answers) != 1 || answers[0].QuestionID != question.ID || len(answers[0].Selected) != 1 {
		return route.Source, false, errors.New("missing or ambiguous approval answer")
	}
	selection := answers[0].Selected[0]
	allow = selection == "Allow" || (selection == autopilotNoHumanAnswer && askRiskOfApproval(tool, subject, reason, args) == askRiskReversible)
	return route.Source, allow, nil
}

// approvalCascadePrompt renders the tool decision as the question the task
// source sees (task 225). It carries the same three facts the local dialog
// shows — subject, tool, reason — so the source's ask-risk classifier judges
// the same text a human would, keeping the risk boundary in one place.
func approvalCascadePrompt(subject, reason string) string {
	var b strings.Builder
	b.WriteString("The delegated session requests approval for: ")
	b.WriteString(strings.TrimSpace(subject))
	if r := strings.TrimSpace(reason); r != "" {
		b.WriteString(" (")
		b.WriteString(r)
		b.WriteString(")")
	}
	return b.String()
}
