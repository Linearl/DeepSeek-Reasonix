package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/planmode"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/textutil"
)

// ErrSubagentStopping is returned when a message targets a sub-agent whose
// previous run has stopped accepting mid-turn steers and is still unwinding /
// finalizing its terminal write on disk. Callers should retry shortly rather
// than silently parking the message.
var ErrSubagentStopping = errors.New("subagent is still finishing its previous run")

// SubagentWakeRequest is the unified input for delivering a message to an
// existing sub-agent ref — shared by the parent-model SendMessageTool and the
// desktop App.SendSubagentMessage / tl1953 main-area subagent input.
type SubagentWakeRequest struct {
	Ref           string
	From          string // subagentmailbox.FromParent | subagentmailbox.FromUser
	Summary       string
	Message       string
	ParentSession string // optional override; falls back to ParentSession(ctx)
	ParentCallID  string // optional dispatching tool call ID; falls back to CallContext(ctx)
	ParentSink    event.Sink
	Jobs          *jobs.Manager // optional override; falls back to jobs.FromContext(ctx)
	PlanMode      bool          // true when the parent is currently in Plan mode
}

// SubagentDeliveryReceipt is the unified delivery/wake outcome returned by
// TaskTool.DeliverOrWake.
type SubagentDeliveryReceipt struct {
	Ref         string
	MessageID   string
	Disposition string // steered | queued | parked | resumed_background
	JobID       string // populated on resumed_background
	ExecutionID string // populated on resumed_background
}

// DeliverOrWake routes one message to an existing sub-agent ref:
//
//  1. Running (live steer handle in GlobalRegistry) → persist + SteerItem
//     ("steered").
//  2. Stopping (no steer admission, per-ref store lock still held) → explicit
//     retryable ErrSubagentStopping (never silently parked).
//  3. Terminal (completed / failed / interrupted with persisted history) →
//     recompute permissions/model/tools against the parent's current state
//     (Plan mode strictly narrows writers to read-only), resume in background
//     via jobs.Manager, and return "resumed_background" with JobID &
//     ExecutionID.
func (t *TaskTool) DeliverOrWake(ctx context.Context, req SubagentWakeRequest) (SubagentDeliveryReceipt, error) {
	if t == nil {
		return SubagentDeliveryReceipt{}, fmt.Errorf("task tool is not configured")
	}
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		return SubagentDeliveryReceipt{}, fmt.Errorf("subagent reference is required")
	}
	if !validSubagentRef(ref) {
		return SubagentDeliveryReceipt{}, fmt.Errorf("invalid subagent reference %q", ref)
	}
	message := strings.TrimSpace(req.Message)
	if message == "" {
		return SubagentDeliveryReceipt{}, fmt.Errorf("message is required")
	}
	from := strings.TrimSpace(req.From)
	if from == "" {
		from = subagentmailbox.FromParent
	}
	summary := strings.TrimSpace(req.Summary)

	parentSession := textutil.First(strings.TrimSpace(req.ParentSession), strings.TrimSpace(ParentSession(ctx)))
	jm := req.Jobs
	if jm == nil {
		jm, _ = jobs.FromContext(ctx)
	}
	callID, callSink, _, hasCall := CallContext(ctx)
	parentID := textutil.First(strings.TrimSpace(req.ParentCallID), callID)
	parentSink := req.ParentSink
	if parentSink == nil && hasCall {
		parentSink = callSink
	}
	if parentSink == nil {
		parentSink = event.Discard
	}
	planMode := req.PlanMode || PlanModeFromContext(ctx)

	// 1. Live running sub-agent: steer mid-turn via the existing SteerItem channel.
	var prePersisted *subagentmailbox.Entry
	if steer, live := subagentmailbox.GlobalRegistry.Lookup(ref); live {
		mb := t.mailboxes.MailboxFor(ref)
		if mb == nil {
			return SubagentDeliveryReceipt{}, fmt.Errorf("subagent mailbox is not available for %q", ref)
		}
		entry, err := mb.Append(from, summary, message)
		if err != nil {
			return SubagentDeliveryReceipt{}, err
		}
		if steer(entry.ID, mb.Loader(entry.ID)) {
			return SubagentDeliveryReceipt{
				Ref:         ref,
				MessageID:   entry.ID,
				Disposition: subagentmailbox.DispositionSteered,
			}, nil
		}
		// Admission lost the terminal race. If the old run still holds the
		// per-ref store lock, roll back the pending entry and return a clear
		// retryable stopping error so the caller retries cleanly instead of
		// duplicating or silently parking the message.
		if t.transcripts != nil && t.transcripts.IsLocked(ref) {
			_ = mb.Remove(entry.ID)
			return SubagentDeliveryReceipt{}, fmt.Errorf("%w: subagent %q is finishing its previous run; retry shortly", ErrSubagentStopping, ref)
		}
		// Otherwise the old run already released its lock between Lookup and
		// IsLocked; fall through to terminal wake and consume this entry once.
		prePersisted = &entry
	}

	// 2. Old run still unwinding / finalizing on disk (per-ref lock held).
	if t.transcripts != nil && t.transcripts.IsLocked(ref) {
		return SubagentDeliveryReceipt{}, fmt.Errorf("%w: subagent %q is still finishing its previous run; retry shortly", ErrSubagentStopping, ref)
	}

	// 3. Terminal wake in background.
	if t.transcripts == nil {
		// No transcript store wired (minimal test harness): fall back to mailbox park.
		if t.mailboxes == nil {
			return SubagentDeliveryReceipt{}, fmt.Errorf("subagent store and mailbox are unavailable")
		}
		if prePersisted != nil {
			return SubagentDeliveryReceipt{
				Ref:         ref,
				MessageID:   prePersisted.ID,
				Disposition: subagentmailbox.DispositionParked,
			}, nil
		}
		receipt, err := t.mailboxes.Deliver(ref, from, summary, message)
		if err != nil {
			return SubagentDeliveryReceipt{}, err
		}
		return SubagentDeliveryReceipt{
			Ref:         ref,
			MessageID:   receipt.Entry.ID,
			Disposition: receipt.Disposition,
		}, nil
	}
	return t.wakeTerminalSubagent(ctx, jm, ref, message, summary, from, planMode, parentSession, parentID, parentSink, prePersisted)
}

// wakeTerminalSubagent performs the step-3 terminal wake: resume a completed,
// failed or interrupted sub-agent in the background. It revalidates the
// persisted meta against the requested parent session (tl1952 same-parent
// invariant), assembles the wake context (parent session, jobs manager, plan
// mode, call context), rebuilds the execution spec against the parent's
// CURRENT permissions via buildWakeSpec, dispatches it through the jobs
// manager, and records the delivered mailbox entry for the receipt.
// prePersisted carries an entry already appended during a microsecond terminal
// race in the live-steer branch: it is rolled back on guard failures and
// marked delivered before launch so DrainForContinue does not duplicate it.
func (t *TaskTool) wakeTerminalSubagent(ctx context.Context, jm *jobs.Manager, ref, message, summary, from string, planMode bool, parentSession, parentID string, parentSink event.Sink, prePersisted *subagentmailbox.Entry) (SubagentDeliveryReceipt, error) {
	if parentSession == "" {
		return SubagentDeliveryReceipt{}, fmt.Errorf("subagent wake requires a persisted parent session")
	}
	if jm == nil {
		return SubagentDeliveryReceipt{}, fmt.Errorf("background execution is not available in this context")
	}

	meta, err := t.transcripts.LoadMeta(ref)
	if err != nil {
		if prePersisted != nil {
			_ = t.mailboxes.MailboxFor(ref).Remove(prePersisted.ID)
		}
		return SubagentDeliveryReceipt{}, err
	}

	// tl1952: wake reuse is strictly same-parent (zcode-aligned
	// parentSessionId === request.sessionId). A ref owned by another parent
	// session is rejected here instead of sliding into PrepareContinue's
	// ancestor-fork logic, which would copy another session's transcript into
	// this session's lineage.
	if strings.TrimSpace(meta.ParentSession) != parentSession {
		if prePersisted != nil {
			_ = t.mailboxes.MailboxFor(ref).Remove(prePersisted.ID)
		}
		return SubagentDeliveryReceipt{}, fmt.Errorf("subagent reference %q belongs to parent session %q, current parent session is %q; send_message wake only reuses sub-agents of the same parent session, so dispatch a fresh sub-agent for this work instead", ref, strings.TrimSpace(meta.ParentSession), parentSession)
	}

	wakeCtx := WithParentSession(ctx, parentSession)
	wakeCtx = jobs.WithManager(wakeCtx, jm)
	wakeCtx = jobs.WithSession(wakeCtx, parentSession)
	wakeCtx = planmode.WithActive(wakeCtx, planMode)
	wakeCtx = withCallContext(wakeCtx, parentID, parentSink, nil, planMode)
	wakeCtx = context.WithValue(wakeCtx, profileWakeSource{}, from)

	spec, err := t.buildWakeSpec(wakeCtx, meta, message, summary, from, planMode)
	if err != nil {
		if prePersisted != nil {
			_ = t.mailboxes.MailboxFor(ref).Remove(prePersisted.ID)
		}
		return SubagentDeliveryReceipt{}, err
	}

	// If a pre-persisted entry existed from a microsecond terminal race, mark it
	// delivered before launching so DrainForContinue does not duplicate it.
	if prePersisted != nil {
		_ = t.mailboxes.MailboxFor(ref).MarkDelivered(prePersisted.ID)
	}

	_, dispatchMeta, err := t.runProfileSpec(wakeCtx, spec)
	if err != nil {
		return SubagentDeliveryReceipt{}, err
	}

	messageID := ""
	if prePersisted != nil {
		messageID = prePersisted.ID
	} else if mb := t.mailboxes.MailboxFor(ref); mb != nil {
		if entry, recErr := mb.RecordDelivered(from, summary, message); recErr == nil {
			messageID = entry.ID
		}
	}

	return SubagentDeliveryReceipt{
		Ref:         textutil.First(dispatchMeta.Ref, ref),
		MessageID:   messageID,
		Disposition: subagentmailbox.DispositionResumedBackground,
		JobID:       dispatchMeta.JobID,
		ExecutionID: dispatchMeta.ExecutionID,
	}, nil
}

// buildWakeSpec reconstructs a background ProfileExecSpec from persisted
// SubagentMeta while recomputing permissions, model, effort, and tools against
// the parent session's CURRENT state.
//
// Security invariant:
//   - If the original sub-agent was read-only, it stays read-only (never escalated).
//   - If the parent is currently in Plan mode, even a former writer sub-agent is
//     strictly narrowed to read-only (zero write tools + ReadOnlyExecution=true).
func (t *TaskTool) buildWakeSpec(ctx context.Context, meta SubagentMeta, message, summary, from string, planMode bool) (ProfileExecSpec, error) {
	wasReadOnly := meta.ReadOnly || meta.Capsule.SystemPromptSource == SystemPromptReadOnlyDefault
	forceReadOnly := wasReadOnly || planMode

	profile := strings.TrimSpace(meta.Profile)
	if profile == "" && strings.TrimSpace(meta.Kind) == "skill" {
		profile = strings.TrimSpace(meta.Name)
	}
	if t.profileLookup == nil {
		// Unit harnesses without a profile store fall back to base task/read-only prompt.
		profile = ""
	}

	var writePaths []string
	if !forceReadOnly && len(meta.WritePaths) > 0 {
		writePaths = meta.WritePaths
	}

	description := textutil.First(strings.TrimSpace(meta.Description), strings.TrimSpace(summary))
	spec, err := t.buildTaskSpec(
		ctx,
		message,
		description,
		profile,
		writePaths,
		meta.CallTools,
		0,  // default step budget
		"", // recompute model from parent/profile/config
		"", // recompute effort from parent/profile/config
		meta.Ref,
		"",
		true, // always background on wake
		forceReadOnly,
	)
	if err != nil {
		return ProfileExecSpec{}, err
	}
	if forceReadOnly && !spec.Worker.UseProfilePrompt {
		spec.Worker.SystemPrompt = DefaultReadOnlyTaskSystemPrompt
	}
	spec.Context.Ephemeral = false
	// Parent-initiated wakes notify the parent via task 553 (when enabled) and
	// <background-jobs>. User-initiated main-area subagent chat suppresses
	// automatic parent idle-session wake so chatting with a subagent does not
	// uninvitedly interrupt the parent conversation.
	spec.Sched.SuppressParentWake = (from == subagentmailbox.FromUser)
	return spec, nil
}
