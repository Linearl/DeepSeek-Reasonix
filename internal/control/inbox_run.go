package control

import (
	"context"
	"fmt"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/skill"
	"reasonix/internal/textutil"
)

// RunInboxTurn synchronously claims and executes one durable item. Bot and ACP
// use this path so their blocking response sink remains attached through every
// queued follow-up while Controller still owns durable state and ack semantics.
func (c *Controller) RunInboxTurn(ctx context.Context, id string) error {
	st, err := c.ensureInbox()
	if err != nil {
		return err
	}
	meta, env, err := st.ReadItem(id)
	if err != nil {
		return err
	}
	if meta.State != sessioninbox.StateQueued {
		return sessioninbox.ErrInvalidState
	}
	run, block, err := c.prepareInboxRun(id, env)
	if err != nil {
		return err
	}
	if block != "" {
		_ = st.SetState(id, sessioninbox.StateBlocked, block)
		_ = st.SetPaused(true)
		return fmt.Errorf("%w: %s", sessioninbox.ErrInvalidState, block)
	}
	// tl2256: mint the transcript id ONCE here — the announce (below) and the
	// user message the run loop appends must carry the SAME durable identity,
	// so the frontend gate adjudicates the live/replay/hydrate triple by id.
	// The slot is take-once (goal continuation turns mint fresh).
	msgID := agent.NewMessageID()
	return c.runSynchronousTurn(ctx, func() error {
		c.inbox.admissionMu.Lock()
		defer c.inbox.admissionMu.Unlock()
		c.inbox.trackAdmission(id)
		defer c.inbox.untrackAdmission(id)
		if err := st.ClaimItem(id); err != nil {
			return err
		}
		c.inbox.mu.Lock()
		c.inbox.trackActive(id)
		// tl2260: same folded-member binding as the async admission path.
		c.inbox.recordMergedMembers(id, mergedMemberIDsFromExtra(env.Extra))
		c.inbox.mu.Unlock()
		c.emitInboxUserInput(id, textutil.FirstTrimmed(env.DisplayText, env.SubmitText), meta.CreatedAt, env.Extra[mergedSegmentsExtraKey], msgID)
		return nil
	}, func(runCtx context.Context) error {
		return run(agent.WithTurnUserMessageID(runCtx, msgID))
	})
}

func (c *Controller) prepareInboxRun(id string, env sessioninbox.PromptEnvelope) (func(context.Context) error, string, error) {
	submit, frozenImages, block, err := applyInboxReferences(env)
	if err != nil || block != "" {
		return nil, block, err
	}
	display := textutil.FirstTrimmed(env.DisplayText, submit)
	raw := textutil.FirstTrimmed(env.RawText, submit)
	requests := controlInvocationsFromInbox(env)
	loads := env.Extra[parkedSkillKey]
	if len(requests) == 0 {
		return func(ctx context.Context) error {
			recordSkillLoads(ctx, c.skills.store, loads)
			return c.runGoalLoopWithFrozenImagesRawDisplay(c.inboxTurnContext(ctx, env), submit, raw, display, frozenImages)
		}, "", nil
	}
	prepared, err := c.prepareInvocationTurn(submit, requests)
	if err != nil {
		return nil, err.Error(), nil
	}
	return func(ctx context.Context) error {
		recordSkillLoads(ctx, c.skills.store, loads)
		ctx = context.WithValue(ctx, inboxInvocationKey{}, id)
		return c.runPreparedInvocationTurn(c.inboxTurnContext(ctx, env), prepared, submit, raw, display, frozenImages)
	}, "", nil
}

// Only the envelope admitted as this turn's input can nominate an approval
// source. A steer, an edited message or another tab's grant cannot do so.
func (c *Controller) inboxTurnContext(ctx context.Context, env sessioninbox.PromptEnvelope) context.Context {
	ctx = c.withTurnFormat(ctx, strings.TrimSpace(env.Format))
	path := c.SessionPath()
	source, ok := strings.CutPrefix(env.Source, "collab:")
	sender := approvalSource{contact: source, messageID: env.CollabMsgID}
	if !ok || strings.TrimSpace(source) == "" || strings.TrimSpace(env.CollabMsgID) == "" ||
		env.CollabMailTo == "" || env.CollabMailTo == source || env.CollabMailTo != agent.SessionContactID(path) {
		sender = approvalSource{}
	} else if len(mergedMemberIDsFromExtra(env.Extra)) > 1 {
		// A single grant cannot cover a batch. Keep its delegated status
		// so the unattended fallback cannot self-approve it.
		sender.messageID = ""
	}
	ctx = context.WithValue(ctx, approvalSourceKey{c, path}, sender)
	c.mu.Lock()
	if c.cascadeTurn != nil && c.cascadeTurn.Done() == ctx.Done() {
		c.cascadeTurn = ctx
	}
	c.mu.Unlock()
	return ctx
}

// emitInboxUserInput announces a consumed inbox item as the input of a newly
// admitted turn (task 580). The wire protocol has no other user-message
// channel — composer submissions render their row optimistically and history
// reloads only happen on hydrate — so without this event an externally
// triggered turn (collab mail, idle-turn bridge, bot/ACP) starts with no user
// row on the transcript. Best-effort by contract: a nil/empty sink or blank
// display must never fail the admission that is already reserved.
//
// at (tl 1152) is the item's durable CreatedAt (enqueue wall clock). It rides
// the event (and the turn-event ledger) so a replayed or late delivery — the
// next-morning frontend reprojecting overnight turns through the seq-gap
// repair — stamps the bubble with the real send time instead of the replay
// batch's processing time (the 2026-10-25 "overnight bubbles all show 09:34"
// report). Zero keeps the legacy unstamped behaviour.
//
// mergedSegments (tl2151) is the merged carrier's structured segments stamp
// (Extra[mergedSegmentsExtraKey] JSON, set by mergeInboxEnvelope). It rides
// the event and the turn-event ledger the same way, so the merged card keeps
// its per-segment faces across replays; empty (and wire-omitted) on non-merged
// envelopes.
//
// messageID (tl2256) is the transcript id minted for the user message this
// announce precedes (WithTurnUserMessageID bridges it into the run loop). It
// rides the event and the ledger like At, so live emission, replay and the
// hydrate page (HistoryMessage.MessageID) expose one identity per message.
// Empty keeps the legacy no-id announce (consumers fall back to the existing
// heuristics).
func (c *Controller) emitInboxUserInput(itemID, display string, at time.Time, mergedSegments string, messageID string) {
	if c == nil || strings.TrimSpace(display) == "" {
		return
	}
	var atMs int64
	if !at.IsZero() {
		atMs = at.UnixMilli()
	}
	c.sink.Emit(event.Event{Kind: event.UserInput, Text: display, ItemID: itemID, MessageID: messageID, At: atMs, MergedSegments: mergedSegments})
}

// submitPreparedInboxTurn starts an already-classified inbox envelope without
// interpreting slash commands, shell shortcuts, or @references a second time.
// display is the envelope's user-visible text (task 580): once admission
// succeeds it is announced to frontends as a UserInput event so the consumed
// message renders as a user row immediately instead of waiting for a history
// reload. at is the item's durable CreatedAt (tl 1152, see emitInboxUserInput).
// mergedSegments (tl2151) is the merged carrier's structured segments stamp
// (Extra[mergedSegmentsExtraKey]); empty on non-merged envelopes.
// mergedMembers (tl2260) carries the folded member ids (mergedFrom) so the
// turn-done consume boundary can retire carrier AND members by id in one
// settle call; empty on non-merged envelopes.
func (c *Controller) submitPreparedInboxTurn(itemID, display string, at time.Time, mergedSegments string, mergedMembers []string, run func(context.Context) error) admissionResult {
	// tl2256: same mint-once bridge as RunInboxTurn — announce id == transcript
	// id, stamped take-once into the run ctx.
	msgID := agent.NewMessageID()
	return c.runGuardedInbox(func(runCtx context.Context) error {
		return run(agent.WithTurnUserMessageID(runCtx, msgID))
	}, func() {
		c.inbox.mu.Lock()
		c.inbox.trackActive(itemID)
		c.inbox.recordMergedMembers(itemID, mergedMembers)
		c.inbox.mu.Unlock()
		c.emitInboxUserInput(itemID, display, at, mergedSegments, msgID)
	})
}

func (c *Controller) sessionInboxInvocations(requests []InvocationRequest) []sessioninbox.StructuredInvocation {
	if len(requests) == 0 {
		return nil
	}
	visible := c.skills.slashList()
	out := make([]sessioninbox.StructuredInvocation, 0, len(requests))
	for _, request := range requests {
		inv := sessioninbox.StructuredInvocation{Name: request.Name, Kind: request.Kind, Offset: request.Offset}
		if sk, ok := skill.ResolveSlashSkill(visible, request.Name); ok {
			inv.SkillOrigin = skillOriginDigest(sk)
		}
		out = append(out, inv)
	}
	return out
}

func controlInvocationsFromInbox(env sessioninbox.PromptEnvelope) []InvocationRequest {
	stored := env.Invocations
	if len(stored) == 0 && env.Invocation != nil {
		stored = []sessioninbox.StructuredInvocation{*env.Invocation}
	}
	out := make([]InvocationRequest, 0, len(stored))
	for _, invocation := range stored {
		out = append(out, InvocationRequest{Name: invocation.Name, Kind: invocation.Kind, Offset: invocation.Offset, skillOrigin: invocation.SkillOrigin})
	}
	return out
}
