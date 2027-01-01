package control

import (
	"context"
	"strings"

	"reasonix/internal/sessioninbox"
	"reasonix/internal/textutil"
)

func (c *Controller) prepareInboxEnvelope(req InboxRequest) (sessioninbox.PromptEnvelope, error) {
	submit := strings.TrimSpace(textutil.FirstTrimmed(req.Submit, req.Raw))
	if submit == "" && len(req.Invocations) == 0 {
		submit = strings.TrimSpace(req.Display)
	}
	if submit == "" && len(req.Invocations) == 0 {
		return sessioninbox.PromptEnvelope{}, sessioninbox.ErrEmpty
	}
	display := textutil.FirstTrimmed(req.Display, submit)
	raw := textutil.FirstTrimmed(req.Raw, submit)
	env := sessioninbox.PromptEnvelope{
		DisplayText:  display,
		RawText:      raw,
		SubmitText:   submit,
		Format:       req.Format,
		Source:       req.Source,
		Idempotency:  req.Idempotency,
		ExplicitRefs: append([]string(nil), req.FreezeRefs...),
		Invocations:  c.sessionInboxInvocations(req.Invocations),
		Extra:        withSkillLoads(req.Extra, req.skillLoads),
		// Task 309 read-receipt bookkeeping, down to the durable item.
		ReceiptRequested: req.ReceiptRequested,
		CollabMsgID:      req.CollabMsgID,
		CollabMailTo:     req.CollabMailTo,
	}
	env.FrozenRefBlock, env.FrozenImages, env.ReferenceErrors = c.freezeInboxReferences(context.Background(), submit, req.FreezeRefs)
	return env, nil
}

func (c *Controller) freezeInboxReferences(ctx context.Context, submit string, explicit []string) (string, []string, []string) {
	var line strings.Builder
	line.WriteString(submit)
	for _, path := range explicit {
		path = strings.TrimSpace(path)
		if path != "" {
			line.WriteString(" @")
			line.WriteString(EscapeRefPath(path))
		}
	}
	input := line.String()
	if !c.HasRefs(input) {
		return "", nil, nil
	}
	block, errs := c.ResolveRefs(ctx, input)
	images := c.resolveInputImageCandidates(input)
	return block, images, errs
}

func applyInboxReferences(env sessioninbox.PromptEnvelope) (submit string, images []string, blockReason string, err error) {
	if len(env.ReferenceErrors) > 0 {
		return "", nil, strings.Join(env.ReferenceErrors, "; "), nil
	}
	submit = env.SubmitText
	images = append([]string(nil), env.FrozenImages...)
	if env.FrozenRefBlock != "" {
		submit = "Referenced context:\n\n" + env.FrozenRefBlock + "\n\n" + submit
		return submit, images, "", nil
	}
	if len(env.Refs) == 0 {
		return submit, images, "", nil
	}
	legacyBlock, bodies, materializeErr := sessioninbox.MaterializeRefs(context.Background(), "", env.Refs)
	if materializeErr != nil || legacyBlock != "" {
		return "", nil, legacyBlock, materializeErr
	}
	return sessioninbox.ApplyFrozenRefs(submit, bodies), images, "", nil
}
