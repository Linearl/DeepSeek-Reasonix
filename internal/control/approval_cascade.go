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

// A contact grant records a delivery, not ownership of future turns.
// Both the initial decision and the grace-period retry require the same
// live source as this turn, independently of the child's autopilot mode.
func (c *Controller) approvalDelegate(ctx context.Context) (agent.Asker, AskRoute) {
	if ctx.Err() != nil || c.onCascadeDelegate == nil || c.onCascadeSourceCapability == nil {
		return nil, AskRoute{}
	}
	path := c.SessionPath()
	sender, _ := ctx.Value(approvalSourceKey{c, path}).(string)
	if sender == "" || agent.CascadeHopExhausted(ctx) || !config.CascadeApprovalLive() {
		return nil, AskRoute{}
	}
	delegate, source, ok := c.onCascadeDelegate(path)
	if !ok || delegate == nil || source != sender {
		return nil, AskRoute{}
	}
	capability := c.onCascadeSourceCapability(source)
	if capability == nil || capability.Contact != source {
		return nil, AskRoute{}
	}
	in := askRouteInputs{source: *capability, cascadeLive: true, cascadeWait: c.cascadeAskWaitFromContext()}
	if !cascadeLegal(in) {
		return nil, AskRoute{}
	}
	return delegate, cascadeRoute(in)
}

func (c *Controller) askApprovalSource(ctx context.Context, tool, subject, reason string, args []byte) (source string, allow bool, err error) {
	delegate, route := c.approvalDelegate(ctx)
	if delegate == nil {
		return "", false, nil
	}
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
	if allow {
		// The grant can expire, be superseded or lose its responder during Ask.
		current, _ := c.approvalDelegate(wait)
		original, desktop := delegate.(*Controller)
		if current == nil || wait.Err() != nil || (desktop && current != original) {
			return route.Source, false, errors.New("approval source no longer current")
		}
	}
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
