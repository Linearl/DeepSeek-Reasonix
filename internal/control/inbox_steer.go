package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/skill"
	"reasonix/internal/textutil"
)

func steerAlreadyAdmitted(state sessioninbox.InboxState) bool {
	switch state {
	case sessioninbox.StateRunning, sessioninbox.StateSteerAccepted, sessioninbox.StateSteerConsumed:
		return true
	default:
		return false
	}
}

func (c *Controller) readSteerCandidate(st *sessioninbox.Store, id string) (sessioninbox.InboxItemMeta, sessioninbox.PromptEnvelope, error) {
	meta, env, err := st.ReadItem(id)
	if err != nil || (meta.State != sessioninbox.StateRunning && meta.State != sessioninbox.StateSteerAccepted && meta.State != sessioninbox.StateSteerConsumed) {
		return meta, env, err
	}
	recovered, err := st.RecoverOrphanedInFlightOwnedBy(c.inbox.ownsItem, c.inbox.settled)
	if err != nil {
		return sessioninbox.InboxItemMeta{}, sessioninbox.PromptEnvelope{}, err
	}
	if recovered > 0 {
		sessioninbox.NoteRecovered(recovered)
	}
	return st.ReadItem(id)
}

func (c *Controller) unlockInboxSteerAdmission(dispatch *bool) {
	c.inbox.admissionMu.Unlock()
	if *dispatch {
		c.maybeDispatchInbox()
	}
}

func inboxSteerLoader(st *sessioninbox.Store, itemID string) func() (agent.SteerPayload, error) {
	return inboxSteerLoaderWithSkills(st, itemID, nil, nil)
}

// inboxSteerLoaderWithSkills builds the consume-time loader; skills (tl2680)
// expands frozen entities via the pump's own composition. nil skills keeps the
// strict gateway's historical semantics (跨端只走 strict 入口).
func inboxSteerLoaderWithSkills(st *sessioninbox.Store, itemID string, store *skill.Store, skills *skillSet) func() (agent.SteerPayload, error) {
	return func() (agent.SteerPayload, error) {
		meta, env, err := st.ReadItem(itemID)
		if err != nil {
			if errors.Is(err, sessioninbox.ErrNotFound) {
				return agent.SteerPayload{}, agent.ErrSteerWithdrawn
			}
			return agent.SteerPayload{}, err
		}
		text := strings.TrimSpace(env.SubmitText)
		if text == "" {
			text = strings.TrimSpace(env.DisplayText)
		}
		if text == "" {
			return agent.SteerPayload{}, fmt.Errorf("inbox item %s has empty body", itemID)
		}
		materialized, images, block, materializeErr := applyInboxReferences(env)
		if materializeErr != nil {
			// tl1347: the body itself was readable — wrap it so the
			// unapplied-steer notice shows the user's original guidance
			// instead of a "(body load failed)" placeholder.
			return agent.SteerPayload{}, &agent.SteerBodyError{Body: text, Err: materializeErr}
		}
		if block != "" {
			return agent.SteerPayload{}, &agent.SteerBodyError{Body: text, Err: fmt.Errorf("frozen reference unavailable: %s", block)}
		}
		// tl2680: expand frozen entities BEFORE the consume transition — an
		// expansion failure must leave the item accepted for the unapplied
		// face, not consumed-and-lost (模型侧展开、用户侧徽章).
		display := ""
		var expandedInline []skill.Skill
		if skills != nil {
			if requests := controlInvocationsFromInbox(env); len(requests) > 0 {
				prepared, expandErr := skills.prepareInvocationComposition(materialized, requests)
				if expandErr != nil {
					return agent.SteerPayload{}, &agent.SteerBodyError{Body: text, Err: expandErr}
				}
				if len(prepared.subagents) > 0 {
					// Defense in depth behind canSteerEnvelope's subagent veto:
					// a chip can mislabel its Kind — RunAs resolution above is
					// the authoritative face.
					return agent.SteerPayload{}, &agent.SteerBodyError{Body: text, Err: fmt.Errorf("subagent invocation cannot steer the active turn")}
				}
				materialized = prepared.composed
				expandedInline = prepared.inline
				display = text
			}
		}
		// 任务870: frozen images ride the injected steer message so the next
		// provider request carries them. Admission is capability-gated in
		// trySteerInboxItem; a non-vision model never reaches this branch with
		// images (its steer is converted to a follow-up turn instead).
		// This compare-and-transition is the durable hand-off boundary and
		// closes the loader-vs-cancel gap after TrySteerInboxItem returns.
		if err := st.MarkSteerConsumed(itemID); err != nil {
			if errors.Is(err, sessioninbox.ErrNotFound) {
				return agent.SteerPayload{}, agent.ErrSteerWithdrawn
			}
			// tl1347: same body passthrough — the consume transition failed,
			// not the body read.
			return agent.SteerPayload{}, &agent.SteerBodyError{Body: text, Err: err}
		}
		recordSkillLoads(context.Background(), store, env.Extra[parkedSkillKey])
		// tl2680: per-chip receipts, same id derivation as the pump's
		// invocationOrigin — composer chips never write parkedSkillKey, so the
		// channels never double-count one entity.
		if display != "" {
			recordInvocationLoads(context.Background(), store, itemID, expandedInline)
		}
		// Task 309: the mail just entered the recipient's context — the read
		// level. Best-effort: a receipt failure must not fail the injection,
		// so the error is swallowed after this consume boundary succeeded.
		if env.ReceiptRequested {
			_ = sessioncollab.SendReadReceipt(config.SessionCollabMailDir(),
				strings.TrimPrefix(env.Source, "collab:"), env.CollabMailTo, env.CollabMsgID)
		}
		// Task 309 × 221: folded originals receipt from the meta bookkeeping.
		for _, ref := range meta.FoldedReceipts {
			_ = sessioncollab.SendReadReceipt(config.SessionCollabMailDir(),
				strings.TrimPrefix(env.Source, "collab:"), ref.MailTo, ref.MsgID)
		}
		// tl2260: folded members of a merged carrier share the consume evidence
		// (their bodies ride the merged body verbatim) — stamp them consumed and
		// settle any parked survivor by id. Best-effort like the receipt above:
		// a stamp failure leaves the members to the reconcile matcher path.
		if members := mergedMemberIDsFromExtra(env.Extra); len(members) > 0 {
			if _, err := st.MarkDeliveryConsumed(members); err != nil {
				slog.Warn("controller: stamp folded member delivery consumed", "id", itemID, "err", err)
			}
		}
		// tl1611: the durable enqueue wall clock rides the payload — the run
		// loop stamps it onto the injected provider message and the visible
		// Steer event (tl1152 contract: UserInput/Steer carry the item's
		// CreatedAt). Zero meta time keeps the unstamped fallback.
		var at int64
		if !meta.CreatedAt.IsZero() {
			at = meta.CreatedAt.UnixMilli()
		}
		return agent.SteerPayload{Text: textutil.FirstTrimmed(materialized, text), Images: images, At: at, Display: display}, nil
	}
}

const strictSteerTurnKey = "strictSteerTurnId"

// TryEnqueueStrictSteerForTurn is the gateway's no-fallback path. Resolve
// references before taking the turn and executor gates. Only a live intake
// can commit, and the store checks pause in that same disk transaction.
//
// tl2652: the exact-turn admission criteria are evaluated by the shared
// predicate admitExactTurnSteer (strict mode) — the same single
// implementation the lenient desktop entry uses. A stale turn or binding is
// rejected without follow-up degradation, because that would silently change
// the user's requested intent; the semantics contract lives in
// inbox_steer_admission.go.
func (c *Controller) TryEnqueueStrictSteerForTurn(turnID string, req InboxRequest) (sessioninbox.InboxReceipt, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" || req.ExpectedSessionPath == "" || strings.TrimSpace(req.Idempotency) == "" {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrInvalidState
	}
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	if st.SessionPath() != req.ExpectedSessionPath {
		return sessioninbox.InboxReceipt{}, ErrInboxSessionChanged
	}
	env, err := c.prepareInboxEnvelope(req)
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	if len(env.ReferenceErrors) != 0 || !c.steerImagesInjectable(env) {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrInvalidState
	}
	// A deferred management command cannot guarantee delivery in this turn.
	if _, compact := parseCompactCommand(inboxSteerCommandText(env)); compact {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrInvalidState
	}
	if env.Extra == nil {
		env.Extra = make(map[string]string)
	}
	// Extra participates in the durable request fingerprint. A follow-up or
	// a different turn cannot replay this key as a new steer.
	env.Extra[strictSteerTurnKey] = turnID
	c.inbox.mu.Lock()
	beforeAdmission := c.inbox.beforePreparedAdmission
	c.inbox.mu.Unlock()
	if beforeAdmission != nil {
		beforeAdmission()
	}

	c.inbox.admissionMu.Lock()
	defer c.inbox.admissionMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	// tl2652: 准入判定收敛到共享判据（strict 模式）——会话围栏/running/拆毁
	// 闸/回合账本围栏只此一份实现；任一归因非 OK 即 ErrInboxSessionChanged
	// coded 拒收（拒绝即终局，不转投 followup，契约见 inbox_steer_admission.go）。
	if verdict := c.admitExactTurnSteer(turnID, req.ExpectedSessionPath, steerAdmissionStrict); !verdict.Injectable {
		return sessioninbox.InboxReceipt{}, ErrInboxSessionChanged
	}
	var rec sessioninbox.InboxReceipt
	open := c.executor.AdmitSteerItem(func() (string, func() (agent.SteerPayload, error)) {
		rec, err = st.EnqueueAcceptedSteer(sessioninbox.EnqueueRequest{
			Intent: sessioninbox.IntentSteer, Envelope: env, Source: req.Source,
			Idempotency: req.Idempotency, SessionID: agent.BranchID(req.ExpectedSessionPath),
		}, c.inbox.trackAdmission)
		if err != nil || rec.Idempotent {
			return "", nil
		}
		return rec.ItemID, inboxSteerLoader(st, rec.ItemID)
	})
	if !open {
		return sessioninbox.InboxReceipt{}, ErrInboxSessionChanged
	}
	if err != nil || rec.Idempotent {
		return rec, err
	}
	c.inbox.mu.Lock()
	c.inbox.trackActive(rec.ItemID)
	c.inbox.mu.Unlock()
	c.inbox.untrackAdmission(rec.ItemID)
	sessioninbox.NoteEnqueue(int64(len(env.SubmitText)))
	sessioninbox.NoteSteerAccepted()
	return rec, nil
}

// TrySteerInboxItem persists intent=steer (if needed) and attempts mid-turn
// admission. Rejected steers stay queued as follow-up.
//
// The agent loader only captures the item ID and re-reads the blob on consume
// so large steer bodies do not accumulate in the agent heap.
func (c *Controller) TrySteerInboxItem(id string) (sessioninbox.InboxReceipt, error) {
	return c.trySteerInboxItem(id, "")
}

// TrySteerInboxItemForTurn applies an existing durable item only to the exact
// active turn. A stale target falls back to queued-follow-up semantics.
func (c *Controller) TrySteerInboxItemForTurn(turnID, id string) (sessioninbox.InboxReceipt, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return sessioninbox.InboxReceipt{}, fmt.Errorf("turnId is required")
	}
	return c.trySteerInboxItem(id, turnID)
}

func (c *Controller) canSteerEnvelope(env sessioninbox.PromptEnvelope) bool {
	// tl2680: the 0b0d2c03a3 inline-entity veto is lifted — the loader expands
	// chips via the pump's composition. Subagent chips keep their veto (no
	// mid-turn orchestration surface); images stay capability-gated (任务870).
	return !hasInboxSubagentInvocations(env) && c.steerImagesInjectable(env)
}

// steerImagesInjectable is the single image-capability admission criterion
// (tl2652) shared by lenient (canSteerEnvelope) and strict
// (TryEnqueueStrictSteerForTurn's envelope gate): frozen images only ride a
// mid-turn injection when the active model accepts image input.
func (c *Controller) steerImagesInjectable(env sessioninbox.PromptEnvelope) bool {
	return len(env.FrozenImages) == 0 || c.imageInputEnabled()
}

func (c *Controller) trySteerInboxItem(id, expectedTurnID string) (sessioninbox.InboxReceipt, error) {
	c.inbox.admissionMu.Lock()
	dispatchAfterUnlock := false
	defer c.unlockInboxSteerAdmission(&dispatchAfterUnlock)
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	meta, env, err := c.readSteerCandidate(st, id)
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	// RetryInboxItem may start this item while the frontend holds stale running=true.
	// Treat the follow-up Steer as idempotent: the current turn already owns the
	// durable body, so it must not be applied twice or reported as a false failure.
	if steerAlreadyAdmitted(meta.State) {
		return sessioninbox.InboxReceipt{
			ItemID:      id,
			Disposition: sessioninbox.DispositionSteerAccepted,
			Paused:      st.Snapshot().Paused,
			Capacity:    st.Snapshot().Capacity,
			Idempotent:  true,
		}, nil
	}
	if meta.State != sessioninbox.StateQueued && meta.State != sessioninbox.StateUncertain {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrInvalidState
	}
	snapshot := st.Snapshot()
	if snapshot.Paused {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrPaused
	}
	if meta.State == sessioninbox.StateUncertain {
		if err := st.SetState(id, sessioninbox.StateQueued, ""); err != nil {
			return sessioninbox.InboxReceipt{}, err
		}
	}
	cap := snapshot.Capacity
	// tl2652: 预检走同一份准入判据（admitExactTurnSteer）——本阶段只兑现
	// closed/rotating 两个专用收据面（保持排队 steer、不转 intent），其余
	// 归因留给 c.mu 下的权威评估，判定实现不在此重复。
	c.mu.Lock()
	pre := c.admitExactTurnSteer(expectedTurnID, "", steerAdmissionLenient)
	c.mu.Unlock()
	switch pre.Reason {
	case steerRejectClosed:
		return sessioninbox.InboxReceipt{ItemID: id, Disposition: sessioninbox.DispositionRejectedClosed, Capacity: cap}, nil
	case steerRejectRotating:
		dispatchAfterUnlock = true
		return sessioninbox.InboxReceipt{ItemID: id, Disposition: sessioninbox.DispositionRejectedRotating, Capacity: cap}, nil
	}
	// Capture only the store pointer + item id. Load body from disk at consume.
	// tl2680: the controller's skill set rides along so frozen invocation
	// entities expand into the model-side payload at consume time.
	loader := inboxSteerLoaderWithSkills(st, id, c.skills.store, &c.skills)
	steerable := c.canSteerEnvelope(env)
	// Persist the admission boundary before exposing the loader to the agent.
	// Holding c.mu for the short in-memory enqueue serializes active tracking
	// with finishGuardedTurn, so TurnDone cannot overtake an accepted steer.
	c.inbox.trackAdmission(id)
	defer c.inbox.untrackAdmission(id)
	if steerable {
		if err := st.SetState(id, sessioninbox.StateSteerAccepted, ""); err != nil {
			return sessioninbox.InboxReceipt{}, err
		}
	}
	c.mu.Lock()
	// tl2652: 权威准入评估走共享判据（lenient 模式）——成功条件与失败归因
	// 只此一份，与 strict 入口共享同一枚举；任务461-P9 退出窗口容忍是
	// lenient 模式的显式契约，实现在 admitExactTurnSteer，不再就地展开。
	verdict := c.admitExactTurnSteer(expectedTurnID, "", steerAdmissionLenient)
	runnable := verdict.Injectable && steerable
	accepted := false
	directCompact := false
	if runnable {
		if focus, isCompact := parseCompactCommand(inboxSteerCommandText(env)); isCompact {
			// A mid-turn /compact is the management command, not natural-language
			// guidance: park it so the run loop's tool-round gap runs the pass
			// directly instead of injecting the command text as a steer message
			// the model would have to interpret (it would chase the same request
			// with the compress tool, whose anchor rules reject steer text).
			c.requestMidTurnCompactLocked(focus)
			accepted, directCompact = true, true
		} else {
			accepted = c.executor.SteerItem(id, loader)
		}
	}
	if accepted {
		c.inbox.mu.Lock()
		c.inbox.trackActive(id)
		c.inbox.mu.Unlock()
	}
	c.mu.Unlock()
	if accepted {
		if directCompact {
			// The parked request consumes this item — no agent loader runs for
			// it, so stamp the durable consume boundary here (best effort: the
			// turn-end ack still dequeues the row).
			if err := st.MarkSteerConsumed(id); err != nil {
				slog.Warn("controller: mark mid-turn compact steer consumed", "id", id, "err", err)
			}
		}
		sessioninbox.NoteSteerAccepted()
		return sessioninbox.InboxReceipt{
			ItemID:      id,
			Disposition: sessioninbox.DispositionSteerAccepted,
			Paused:      st.Snapshot().Paused,
			Capacity:    cap,
		}, nil
	}
	// Rejected: keep as follow-up.
	if steerable {
		if err := st.SetState(id, sessioninbox.StateQueued, ""); err != nil {
			_ = st.ForcePause(true, 1)
			return sessioninbox.InboxReceipt{}, err
		}
	}
	if err := st.ConvertIntent(id, sessioninbox.IntentFollowup); err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	sessioninbox.NoteSteerRejected()
	dispatchAfterUnlock = true
	return sessioninbox.InboxReceipt{
		ItemID:      id,
		Disposition: sessioninbox.DispositionQueuedFollowup,
		Paused:      st.Snapshot().Paused,
		Capacity:    cap,
	}, nil
}
