package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func (a *Agent) recoveryCall(attempt string) (provider.ToolCall, error) {
	for _, m := range a.Session().Snapshot() {
		for _, call := range m.ToolCalls {
			if call.Recovery != nil && call.Recovery.Identity.AttemptID == attempt {
				return call, nil
			}
		}
	}
	return provider.ToolCall{}, fmt.Errorf("recovery action is stale or unavailable")
}

func (a *Agent) InspectToolRecovery(ctx context.Context, attempt string) (provider.ToolCallRecord, error) {
	call, err := a.recoveryCall(attempt)
	if err != nil {
		return provider.ToolCallRecord{}, err
	}
	r := *call.Recovery
	if !unresolvedToolRecord(r) {
		return r, fmt.Errorf("tool recovery is already resolved")
	}
	t := a.recoveryInspectionTarget(ctx, call)
	state := "unknown"
	if t != nil {
		if verifier, ok := t.(tool.EffectVerifier); ok {
			if verifier.RecoveryScope() == "" || verifier.RecoveryScope() != r.Identity.ResourceScope {
				return r, fmt.Errorf("tool recovery sink identity changed")
			}
			inspection, err := verifier.InspectEffect(ctx, r.IdempotencyKey, r.Arguments)
			if err != nil {
				return r, err
			}
			if inspection.State == "present" {
				state = "present"
			} else if inspection.State == "absent" && inspection.Fenced {
				state = "absent_fenced"
			}
		} else if _, satisfied := checkRecordedWrite(ctx, t, call); satisfied {
			state = "postcondition_satisfied"
		}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return r, err
	}
	r.InspectionID = hex.EncodeToString(id[:])
	r.InspectionState = state
	if !a.Session().setToolRecoveryRecord(call.ID, r) {
		return r, fmt.Errorf("recovery attempt changed")
	}
	// Best effort. The inspection itself has already succeeded and its id must stay usable:
	// the panel disables confirm/reject without it, so rolling the record back here left a
	// session that cannot write its log (an oversize one under replay protection) with no way
	// to clear the gate at all - the buttons stayed grey and writes stayed blocked forever.
	// A missing checkpoint costs bookkeeping, not correctness.
	if err := event.EmitChecked(a.svc.sink, event.Event{Kind: event.Notice, RecoveryCheckpoint: true}); err != nil {
		slog.Warn("agent: recovery inspection checkpoint not persisted; keeping the inspection valid",
			"call", call.ID, "err", err)
	}
	return r, nil
}

func (a *Agent) ResolveToolRecovery(attempt, inspection, action string) error {
	call, err := a.recoveryCall(attempt)
	if err != nil {
		return err
	}
	r := *call.Recovery
	if !unresolvedToolRecord(r) {
		return fmt.Errorf("tool recovery is already resolved")
	}
	if inspection == "" || r.InspectionID != inspection {
		return fmt.Errorf("inspect this exact attempt before resolving it")
	}
	switch action {
	case "confirm":
		r.State = provider.ToolRunUserConfirmed
	case "reject": // Rejecting a retry does not prove the external effect absent.
	default:
		return fmt.Errorf("unsupported recovery action")
	}
	r.Resolution = action
	r.ResolvedAt = time.Now().UnixMilli()
	r.ResolutionSource = "user"
	if !a.Session().setToolRecoveryRecord(call.ID, r) {
		return fmt.Errorf("recovery attempt changed")
	}
	// Task 406: the release half of the fence lifecycle - how long the fence
	// stood before the panel lifted it. Log only; the rollback path below is
	// untouched (an unpersisted confirmation never reaches here).
	// tl2056r2 R2-3: call_id joins the fence lifecycle anchors on one key.
	slog.Info("agent: recovery fence released",
		"session", a.recoveryLogSessionName(),
		"source", "manual",
		"resolution", action,
		"call", call.ID,
		"tool", call.Name,
		"wait_ms", r.ResolvedAt-r.StartedAt,
		"fence_wait_ms", r.ResolvedAt-r.FinishedAt)
	// Unlike the inspection checkpoint, this one must not be best-effort: it is the record that
	// the barrier was lifted. An unpersisted confirmation must not remove an effect barrier, so
	// the in-memory state is rolled back and the error surfaced - pinned by
	// TestToolRecoveryConfirmationRollsBackOnStorageFailure.
	//
	// The stranding that motivated the best-effort change is handled on the inspection side
	// instead: it was the empty inspection_id, not a failed confirmation, that kept the panel's
	// confirm/reject buttons disabled.
	if err := event.EmitChecked(a.svc.sink, event.Event{Kind: event.Notice, RecoveryCheckpoint: true}); err != nil {
		a.Session().setToolRecoveryRecord(call.ID, *call.Recovery)
		return err
	}
	return nil
}

// restartResumeResolution marks a record settled by the restart resume chain
// (task 435): the effect's outcome is still unknown, but the interruption was
// the host's own planned restart and the roster-resumed run owns the continue
// decision — so the review panel must not demand a human for it. The prompt
// tail still tells the model the outcome-unknown facts and the inspect-before-
// retry duty; only the host-side fence goes. Source stays "host": nobody
// confirmed anything.
const restartResumeResolution = "interrupted_by_restart"

// dismissResolution marks a record the user explicitly cleared from the review
// panel (X3 显式清除入口). Like restartResumeResolution, dismissing is not
// evidence: the effect's outcome stays unknown and nothing was executed. What
// it changes is exactly one thing — the write fence stops standing, so the
// session is usable again without demanding the two-step inspect→confirm flow
// from a user who just wants the card gone. Source is "user": a human pressed
// the button, unlike the host-sourced auto-resolutions.
const dismissResolution = "dismissed_by_user"

// ResolveToolRecoveryDismissed settles one pending effect record as
// user-dismissed. No inspection is required: this is the one-step escape hatch
// for a review card the user cannot or does not want to walk through. It only
// ever touches recovery metadata (the same setToolRecoveryRecord path the run
// loop itself uses mid-turn), so it stays safe to call while a turn is running
// — the controller gate still refuses it during session rotation/teardown.
func (a *Agent) ResolveToolRecoveryDismissed(attempt string) error {
	call, err := a.recoveryCall(attempt)
	if err != nil {
		return err
	}
	r := *call.Recovery
	if !unresolvedToolRecord(r) {
		return fmt.Errorf("tool recovery is already resolved")
	}
	r.State = provider.ToolRunNotStarted
	r.Resolution = dismissResolution
	r.ResolutionSource = "user"
	r.ResolvedAt = time.Now().UnixMilli()
	if !a.Session().setToolRecoveryRecord(call.ID, r) {
		return fmt.Errorf("recovery attempt changed")
	}
	slog.Info("agent: recovery fence released",
		"session", a.recoveryLogSessionName(),
		"source", "user",
		"resolution", dismissResolution,
		"call", call.ID,
		"tool", call.Name,
		"wait_ms", r.ResolvedAt-r.StartedAt,
		"fence_wait_ms", r.ResolvedAt-r.FinishedAt)
	// Same rollback rule as confirm (see ResolveToolRecovery): an unpersisted
	// dismissal must not lift a barrier, so the in-memory state reverts and the
	// error surfaces.
	if err := event.EmitChecked(a.svc.sink, event.Event{Kind: event.Notice, RecoveryCheckpoint: true}); err != nil {
		a.Session().setToolRecoveryRecord(call.ID, *call.Recovery)
		return err
	}
	return nil
}

// ResolveInterruptedByRestart settles every unresolved effect record this
// session still carries (task 435). Called by the resume chain when a
// restart-staged session is restored and its continue prompt is on its way —
// the roster entry is exactly what distinguishes a planned restart
// interruption from a genuine crash: only the former reaches here, so a crash
// interruption keeps the manual review panel (两者区分). The settled records
// keep their facts (tool, digest, arguments, timestamps); the state moves to
// not_started with the restartResumeResolution label, which empties
// PendingToolRecovery — the face the review panel and the write barrier read.
// Returns how many records were settled.
func (a *Agent) ResolveInterruptedByRestart() int {
	if a == nil || a.sess.conversation == nil {
		return 0
	}
	settled := 0
	for _, r := range a.PendingToolRecovery() {
		resolved := r
		resolved.State = provider.ToolRunNotStarted
		resolved.Resolution = restartResumeResolution
		resolved.ResolutionSource = "host"
		resolved.ResolvedAt = time.Now().UnixMilli()
		if !a.sess.conversation.setToolRecoveryRecord(r.Identity.CallID, resolved) {
			continue
		}
		settled++
		slog.Info("agent: recovery fence released",
			"session", a.recoveryLogSessionName(),
			"source", "auto",
			"resolution", restartResumeResolution,
			"call", r.Identity.CallID,
			"tool", r.Identity.CanonicalTool,
			"wait_ms", resolved.ResolvedAt-r.StartedAt,
			"fence_wait_ms", resolved.ResolvedAt-r.FinishedAt)
	}
	return settled
}

// newTurnDismissalResolution marks a leftover interrupted-call record the run
// loop settled because the user answered it by moving on (task 717): a new
// user message started a turn, the turn ran to its end, and the record was
// still pending — continuing the conversation is the dismissal gesture, so
// the 「中断的工具调用记录」 fold-out must not outlive it. Like every other
// resolution this is metadata only: the record keeps its facts (tool, digest,
// timestamps) in the session, and PendingToolRecovery — the panel's input —
// drops it. Source stays "user": the gesture was the user's new message, the
// host only executed the settlement at the turn boundary. It is distinct from
// dismissResolution (the 636 manual ✕) so session data can tell "user pressed
// the button" from "user went on with the conversation".
const newTurnDismissalResolution = "dismissed_by_new_turn"

// ResolveInterruptedByNewTurn settles the records in prior (the pre-turn
// pending snapshot taken in Run) that are STILL unresolved at turn end, and
// returns how many were settled. Records already resolved mid-turn — the
// side-effect-free whitelist, superseded retries, a manual 636 dismissal —
// never reach here (they left PendingToolRecovery), and interruptions the
// closing turn itself created are not in prior, so they stay visible for the
// next turn to judge: the automatic face only ever retires records the user
// had already seen before they chose to continue.
func (a *Agent) ResolveInterruptedByNewTurn(prior []provider.ToolCallRecord) int {
	if a == nil || a.sess.conversation == nil || len(prior) == 0 {
		return 0
	}
	priorAttempts := make(map[string]bool, len(prior))
	for _, r := range prior {
		if r.Identity.AttemptID != "" {
			priorAttempts[r.Identity.AttemptID] = true
		}
	}
	settled := 0
	for _, r := range a.PendingToolRecovery() {
		if !priorAttempts[r.Identity.AttemptID] {
			continue
		}
		resolved := r
		resolved.State = provider.ToolRunNotStarted
		resolved.Resolution = newTurnDismissalResolution
		resolved.ResolutionSource = "user"
		resolved.ResolvedAt = time.Now().UnixMilli()
		if !a.sess.conversation.setToolRecoveryRecord(r.Identity.CallID, resolved) {
			continue
		}
		settled++
		slog.Info("agent: recovery fence released",
			"session", a.recoveryLogSessionName(),
			"source", "user",
			"resolution", newTurnDismissalResolution,
			"call", r.Identity.CallID,
			"tool", r.Identity.CanonicalTool,
			"wait_ms", resolved.ResolvedAt-r.StartedAt,
			"fence_wait_ms", resolved.ResolvedAt-r.FinishedAt)
	}
	return settled
}

type recoveryRetryKey struct{}

// RetryToolRecovery executes only stored arguments through the ordinary
// parse/policy/lease/hook pipeline, with a fresh call and attempt identity.
func (a *Agent) RetryToolRecovery(ctx context.Context, attempt, inspection string) error {
	call, err := a.recoveryCall(attempt)
	if err != nil {
		return err
	}
	r := *call.Recovery
	if !unresolvedToolRecord(r) || inspection == "" || inspection != r.InspectionID {
		return fmt.Errorf("inspect the current unresolved attempt before retry")
	}
	if a.stragglers.live.Load() != 0 {
		return fmt.Errorf("the previous executor is still running")
	}
	t := a.recoveryInspectionTarget(ctx, call)
	if t == nil {
		return fmt.Errorf("tool target unavailable")
	}
	if !r.ReadOnly || !t.ReadOnly() {
		verifier, ok := t.(tool.EffectVerifier)
		if !ok {
			return fmt.Errorf("tool cannot prove a fenced absent effect; retry refused")
		}
		if verifier.RecoveryScope() == "" || verifier.RecoveryScope() != r.Identity.ResourceScope {
			return fmt.Errorf("tool recovery sink identity changed")
		}
		state, err := verifier.InspectEffect(ctx, r.IdempotencyKey, r.Arguments)
		if err != nil {
			return err
		}
		if state.State != "absent" || !state.Fenced {
			return fmt.Errorf("previous effect is not proven absent and fenced")
		}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	call.ID = "retry_" + hex.EncodeToString(id[:])
	call.Recovery = nil
	// tl1669: canonical write → the compaction-await funnel.
	a.appendTurnMessage(ctx, provider.Message{Role: provider.RoleAssistant, LocalOnly: true, ToolCalls: []provider.ToolCall{call}})
	ctx = context.WithValue(ctx, recoveryRetryKey{}, &r)
	out := a.executeOne(ctx, &a.turn, call)
	a.finishToolRecovery(ctx, call, out)
	a.appendTurnMessage(ctx, provider.Message{Role: provider.RoleTool, LocalOnly: true, ToolCallID: call.ID, Name: call.Name, Content: out.output, ToolRunState: outcomeRunState(out)})
	if err := event.EmitChecked(a.svc.sink, event.Event{Kind: event.Notice, RecoveryCheckpoint: true}); err != nil {
		return err
	}
	if out.errMsg != "" {
		return fmt.Errorf("retry did not complete: %s", out.errMsg)
	}
	return nil
}

// Resolve a proxy without executing its commit callback. A renamed or
// unavailable target cannot supply evidence for the previous capability.
func (a *Agent) recoveryInspectionTarget(ctx context.Context, call provider.ToolCall) tool.Tool {
	t, _, ambiguous := a.svc.tools.ResolveCall(call.Name)
	if t == nil || len(ambiguous) != 0 {
		return nil
	}
	if resolver, ok := t.(tool.CallResolver); ok {
		r, err := resolver.ResolveCall(ctx, json.RawMessage(call.Arguments))
		if err != nil || r.Unavailable || r.Target == nil || call.Recovery == nil || r.TargetName != call.Recovery.Identity.CanonicalTool {
			return nil
		}
		t = r.Target
	}
	return t
}
