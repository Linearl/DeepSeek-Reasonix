package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/shellsafe"
	"reasonix/internal/tool"
)

// Task 482（fence 退役）: no longer produced anywhere — the run-tail join that
// returned it was removed with the barrier. Kept as an exported symbol only for
// source compatibility; do not new-code against it.
var ErrToolRecoveryRequired = errors.New("recovery_required: an external tool effect has not been confirmed")

// noticeCodeSideEffectFreeAutoResolved marks the task-433 auto-resolution
// notice so frontends can localize or filter it. Text carries the tool name
// and the verdict only — never arguments or output.
const noticeCodeSideEffectFreeAutoResolved = "tool_recovery_side_effect_free"

// sideEffectFreeResolution names the verdict recorded on an auto-resolved
// record: the interrupted call could not have landed an external effect, so
// 「未生效」 is the only truthful state and no human confirmation is needed.
const sideEffectFreeResolution = "side_effect_free"

// pairedTranscriptResultResolution marks a record re-stamped from its paired
// tool result (任务 1143): the effect outcome is proven by the transcript's own
// result message, so a stale started/unknown state from a mid-tool crash or an
// over-broad ledger reopen must not present the call as「结果未知」.
const pairedTranscriptResultResolution = "paired_transcript_result"

// noSideEffectTools is the task-433 enumerable whitelist: tools whose calls
// cannot produce an external effect by construction, so an interrupted call is
// auto-resolved as not started instead of stranding the turn behind the review
// panel. Anything not listed here (write_file, git writes, network sends, MCP
// tools, …) keeps the manual panel; when in doubt, leave a tool out. Extending
// the whitelist means adding one row here.
var noSideEffectTools = map[string]bool{
	tool.HostAsk: true, // ask: 问用户选择题，无外部副作用
	"read_file":  true, // 只读文件工具
	"glob":       true,
	"grep":       true,
	"ls":         true,
	"todo_write": true, // 会话内 todo 状态，不落外部
}

// interruptedCallSideEffectFree reports whether a call of this tool, whose
// outcome is unknown, can be judged「未生效」on its own: no external effect was
// possible, so there is nothing to verify. bash needs its arguments — the
// command text decides via shellsafe, the single source of truth for read-only
// classification; it fails closed, so an unparsable or unknown command stays
// out of the whitelist (宁可多人工核实，不可误放).
func interruptedCallSideEffectFree(canonicalTool string, args json.RawMessage) bool {
	if noSideEffectTools[canonicalTool] {
		return true
	}
	if canonicalTool == "bash" {
		return bashCommandSideEffectFree(args)
	}
	return false
}

// bashCommandSideEffectFree accepts only statically proven read-only probes.
// Declared write roots (additional_write_dirs) are write intent and disqualify
// the call regardless of the command text.
func bashCommandSideEffectFree(args json.RawMessage) bool {
	var params struct {
		Command             string   `json:"command"`
		AdditionalWriteDirs []string `json:"additional_write_dirs"`
	}
	if err := json.Unmarshal(args, &params); err != nil {
		return false
	}
	if len(params.AdditionalWriteDirs) > 0 {
		return false
	}
	return shellsafe.ClassifyBash(params.Command).IsPermissionReader()
}

// Approval modes under which an unresolved tool effect no longer blocks writes. Values mirror
// control.ToolApprovalAuto / ToolApprovalYolo; spelled here because agent must not import control.
// Anything else (notably the default "ask") keeps the barrier.
const (
	toolApprovalModeAuto = "auto"
	toolApprovalModeYolo = "yolo"
)

type toolApprovalModeContextKey struct{}

// WithToolApprovalMode carries the session's tool-approval mode into agent turns so the
// recovery fence can exempt auto/yolo sessions: those modes already delegate write decisions
// to policy, and stranding them behind a button nobody will press is the task-107 blind spot.
func WithToolApprovalMode(ctx context.Context, mode string) context.Context {
	return context.WithValue(ctx, toolApprovalModeContextKey{}, mode)
}

func toolApprovalModeAutoApproved(mode string) bool {
	return mode == toolApprovalModeAuto || mode == toolApprovalModeYolo
}

type unattendedRunContextKey struct{}

// WithUnattendedRun marks the turn as one nobody can answer a prompt for (task
// 49 A1 autopilot). It complements the approval mode rather than replacing it:
// --autopilot is independent of the tool-approval mode, so an unattended run in
// ask mode would otherwise keep the fence and strand itself (task 107 P0-0).
func WithUnattendedRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, unattendedRunContextKey{}, true)
}

// toolRecoveryExempt reports whether this turn may write while an earlier
// external effect is still unresolved. Both halves are per-turn context, so no
// shared mutable switch has to be kept in sync with the approval posture.
func toolRecoveryExempt(ctx context.Context) bool {
	if mode, _ := ctx.Value(toolApprovalModeContextKey{}).(string); toolApprovalModeAutoApproved(mode) {
		return true
	}
	unattended, _ := ctx.Value(unattendedRunContextKey{}).(bool)
	return unattended
}

// toolRecoveryModeLabel names the turn's fence posture for the task-406 log
// lines (recovery record created / fence released). Read-only: it derives the
// label from the same ctx bindings the exemption reads, with autopilot (an
// agent-level posture) winning over the unattended flag its controller also
// sets. Anything else - notably "ask" - is "normal", the posture that used to
// keep the full fence.
func (a *Agent) toolRecoveryModeLabel(ctx context.Context) string {
	if a != nil && a.autopilot {
		return "autopilot"
	}
	if mode, _ := ctx.Value(toolApprovalModeContextKey{}).(string); mode == toolApprovalModeYolo {
		return "yolo"
	} else if mode == toolApprovalModeAuto {
		return "auto"
	}
	if unattended, _ := ctx.Value(unattendedRunContextKey{}).(bool); unattended {
		return "unattended"
	}
	return "normal"
}

// recoveryLogSessionName is the greppable session identity for the task-406
// fence log lines (created / waived / released); empty for pathless sessions.
func (a *Agent) recoveryLogSessionName() string {
	if a == nil || strings.TrimSpace(a.sess.path) == "" {
		return ""
	}
	return filepath.Base(a.sess.path)
}

func recoveryDigest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

func (s *Session) toolRecoveryRecord(callID string) *provider.ToolCallRecord {
	for _, m := range slices.Backward(s.Snapshot()) {
		for _, c := range m.ToolCalls {
			if c.ID == callID && c.Recovery != nil {
				r := *c.Recovery
				r.Arguments = append(json.RawMessage(nil), r.Arguments...)
				return &r
			}
		}
	}
	return nil
}

// Metadata updates detach the call slice so concurrent snapshots remain immutable.
func (s *Session) setToolRecoveryRecord(id string, r provider.ToolCallRecord) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range slices.Backward(s.Messages) {
		for j, call := range s.Messages[i].ToolCalls {
			if call.ID != id {
				continue
			}
			if call.Recovery != nil && call.Recovery.Identity.AttemptID != r.Identity.AttemptID {
				return false
			}
			calls := append([]provider.ToolCall(nil), s.Messages[i].ToolCalls...)
			r.Arguments = append(json.RawMessage(nil), r.Arguments...)
			calls[j].Recovery = &r
			s.Messages[i].ToolCalls = calls
			s.version++
			s.recoveryMetadataVersion = s.version
			return true
		}
	}
	return false
}

func (a *Agent) beginToolRecovery(ctx context.Context, p *toolCallPlan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Task 433: settle no-side-effect interrupted calls up front. A whitelisted
	// call (ask / read-only probe / read tools) cannot have landed an external
	// effect, so its leftover record is resolved as「未生效」right here — a
	// session reloaded with such a record must not light up the review panel.
	// Task 482（fence 退役）: this settle is the one part of the old barrier
	// path that stays — it cleans the record state, it no longer gates writes.
	a.settlePairedTranscriptResults() // 任务 1143: 转录已配对结果的残留记录先按证据结算
	a.resolveSideEffectFreeInterruptedCalls()
	// Task 482（fence 退役）: the former write barrier lived here — with a
	// pending unresolved write effect, non-exempt writes were stopped with a
	// recovery_required error after a host-verifiable release attempt. The
	// stop is removed by user decision: a tool failure no longer fences the
	// session. Effect records keep being written below, so the review panel,
	// cross-session classification and statistics keep their input.
	prior, _ := ctx.Value(recoveryRetryKey{}).(*provider.ToolCallRecord)
	var params any
	decoder := json.NewDecoder(bytes.NewReader(p.permArgs))
	decoder.UseNumber()
	if err := decoder.Decode(&params); err != nil {
		return err
	}
	canonical, err := json.Marshal(params)
	if err != nil {
		return err
	}
	attempt := make([]byte, 16)
	if _, err := rand.Read(attempt); err != nil {
		return err
	}
	msgs := a.sess.conversation.Snapshot()
	identity := provider.ActionIdentity{CallID: p.call.ID, CanonicalTool: p.permName, ArgumentDigest: recoveryDigest(canonical), AttemptID: hex.EncodeToString(attempt)}
	if len(msgs) > 0 {
		identity.SessionID = msgs[0].ID
	}
	for _, m := range slices.Backward(msgs) {
		if IsUserAuthoredTurnMessage(m) {
			identity.TurnID = m.ID
			break
		}
	}
	// tl1280: the schema-2 open-turn marker (OpenTurn) left with the write-path
	// slow lane; the last user-authored turn above is the identity the
	// schema-1 in-flight meta marker already tracks.
	// Unknown resource scopes intentionally cover the session. No guessed path
	// or model-provided scope may weaken the unresolved-effect barrier.
	identity.ResourceScope = "session:" + identity.SessionID
	if verifier, ok := p.runTool.(tool.EffectVerifier); ok {
		identity.ResourceScope = verifier.RecoveryScope()
		if identity.ResourceScope == "" {
			return fmt.Errorf("tool recovery sink identity unavailable")
		}
	}
	keyInput := identity
	if !p.readOnly && confirmedRecoveryEffect(msgs, identity) {
		return fmt.Errorf("the user confirmed this exact effect already happened; no write was repeated")
	}
	keyInput.AttemptID = ""
	keyJSON, _ := json.Marshal(keyInput)
	r := provider.ToolCallRecord{Identity: identity, State: provider.ToolRunStarted, ReadOnly: p.readOnly, Arguments: append(json.RawMessage(nil), p.permArgs...), IdempotencyKey: recoveryDigest(keyJSON), StartedAt: time.Now().UnixMilli()}
	if prior != nil {
		if prior.Identity.CanonicalTool != identity.CanonicalTool || prior.Identity.ArgumentDigest != identity.ArgumentDigest || prior.Identity.ResourceScope != identity.ResourceScope {
			return fmt.Errorf("retry target changed during policy resolution")
		}
		r.IdempotencyKey = prior.IdempotencyKey
	}
	p.cctx = tool.WithRecoveryIdempotencyKey(p.cctx, r.IdempotencyKey)
	p.call.Recovery = &r
	if a.sess.conversation.setToolRecoveryRecord(p.call.ID, r) {
		if err := event.EmitChecked(a.svc.sink, event.Event{Kind: event.Notice, RecoveryCheckpoint: true}); err != nil {
			r.State = provider.ToolRunNotStarted
			a.sess.conversation.setToolRecoveryRecord(p.call.ID, r)
			return err
		}
	} else {
		// tl2056: the start record failing to persist used to be silent; the
		// finished record would then have no durable begin evidence at all.
		slog.Error("agent: tool recovery record persist failed",
			"session", a.recoveryLogSessionName(),
			"call", p.call.ID,
			"tool", p.call.Name,
			"state", string(r.State))
	}
	if err := a.emitToolStarted(p.call); err != nil {
		r.State = provider.ToolRunNotStarted
		a.sess.conversation.setToolRecoveryRecord(p.call.ID, r)
		return err
	}
	if prior != nil {
		old := *prior
		old.SupersededBy = r.Identity.AttemptID
		if !a.Session().setToolRecoveryRecord(old.Identity.CallID, old) {
			return fmt.Errorf("original retry attempt changed")
		}
		if err := event.EmitChecked(a.svc.sink, event.Event{Kind: event.Notice, RecoveryCheckpoint: true}); err != nil {
			a.Session().setToolRecoveryRecord(prior.Identity.CallID, *prior)
			return err
		}
	}
	return nil
}

// finishToolRecovery closes one attempt's record. Task 406: when the outcome
// leaves a write unresolved, that fact is logged here - session, mode,
// interrupted-call digest and durations - so a later stall report can be
// checked against logs instead of inferred from a static tail snapshot.
// Task 482（fence 退役）: the line says "recovery record created", not "fence"
// — nothing blocks anymore; it only reports an unresolved record. Log only;
// the state transitions below are untouched.
func (a *Agent) finishToolRecovery(ctx context.Context, call provider.ToolCall, out toolOutcome) {
	r := a.sess.conversation.toolRecoveryRecord(call.ID)
	if r == nil {
		return
	}
	r.State = outcomeRunState(out)
	if out.executed && out.errMsg != "" && r.State == provider.ToolRunCompleted {
		r.State = provider.ToolRunFailed
	}
	// Task 433: an interrupted whitelisted call (cancelled/timed out with an
	// unknown outcome) is decided on the spot instead of stranding the turn:
	// no external effect was possible, so「未生效」is recorded durably with a
	// notice for traceability, and the run ends without the review panel or
	// the ErrToolRecoveryRequired barrier. Write-capable tools keep the manual
	// path below.
	if r.State == provider.ToolRunUnknown && interruptedCallSideEffectFree(r.Identity.CanonicalTool, r.Arguments) {
		a.autoResolveSideEffectFreeRecord(*r)
		return
	}
	// An explicit tool error proves failure, not absence of partial effects.
	r.FinishedAt = time.Now().UnixMilli()
	r.ResultDigest = recoveryDigest([]byte(out.output))
	// tl2056: a failed record persist is exactly the silent 48-minute shape the
	// incident report demanded a greppable ERROR for — never swallow it.
	if !a.sess.conversation.setToolRecoveryRecord(call.ID, *r) {
		slog.Error("agent: tool recovery record persist failed",
			"session", a.recoveryLogSessionName(),
			"call", call.ID,
			"tool", call.Name,
			"state", string(r.State))
		return
	}
	if !r.ReadOnly && unresolvedToolRecord(*r) {
		var turnMs int64
		if started := a.turn.budget.started; !started.IsZero() {
			turnMs = time.Since(started).Milliseconds()
		}
		// tl2056r2 R2-3（fence 生命周期·等待开始）: the fence-wait anchor now
		// carries call_id and the expected confirmation source so the whole
		// fence story joins on one key (fire mark → release → manual paths).
		slog.Info("agent: recovery record created",
			"session", a.recoveryLogSessionName(),
			"call", call.ID,
			"mode", a.toolRecoveryModeLabel(ctx),
			"tool", call.Name,
			"args_digest", r.Identity.ArgumentDigest,
			"duration_ms", r.FinishedAt-r.StartedAt,
			"turn_duration_ms", turnMs,
			"state", string(r.State),
			"confirm_source", "next_turn_pair_scan")
	}
	// tl2056: an unresolved record has exactly one future settler — the next
	// turn's begin (settlePairedTranscriptResults). If no next turn ever comes
	// (stop force-grace killed the turn: the 20261206 incident), the watchdog
	// is the backstop that keeps the window bounded and loud.
	// tl2056r2: the fence-age deadline is armed here too — the release half
	// runs on its own bound regardless of the fire mark.
	if unresolvedToolRecord(*r) {
		a.armToolSettleWatchdog(call.ID)
		a.armToolSettleFenceRelease(call.ID)
	}
}

// resolveSideEffectFreeInterruptedCalls settles every pending record whose
// call is provably free of external effects (task 433). Called before the
// write barrier is judged so leftover whitelisted records — including ones
// loaded from storage with an unresolved state — can never fence a write or
// light up the review panel.
func (a *Agent) resolveSideEffectFreeInterruptedCalls() {
	for _, r := range a.PendingToolRecovery() {
		if !interruptedCallSideEffectFree(r.Identity.CanonicalTool, r.Arguments) {
			continue
		}
		a.autoResolveSideEffectFreeRecord(r)
	}
}

// 任务 1143（中断记录采集口径）：pairedTranscriptResultStates collects the
// tool-call → result evidence the transcript itself already carries. A record
// can survive as started/unknown when the process died between the record's
// begin checkpoint and its finish update (or a ledger reopen proved only
// "was started"); the paired tool result message is the stronger fact — the
// tool demonstrably returned. Interrupted placeholders are not evidence and
// stay excluded; for repeated results of one call the newest (backward scan)
// wins, matching how the rest of the recovery chain reads the tail.
func pairedTranscriptResultStates(msgs []provider.Message) map[string]provider.ToolRunState {
	states := map[string]provider.ToolRunState{}
	for _, m := range slices.Backward(msgs) {
		if m.Role != provider.RoleTool || m.ToolCallID == "" {
			continue
		}
		if _, seen := states[m.ToolCallID]; seen {
			continue
		}
		if provider.IsInterruptedPlaceholder(m) {
			continue
		}
		states[m.ToolCallID] = provider.ToolResultRunState(m)
	}
	return states
}

// settlePairedTranscriptResults fixes stale unresolved records the transcript
// already contradicts (任务 1143): a record stuck in started/unknown whose call
// has a paired tool result is re-stamped from that result (completed/failed/
// not_started) with a host-sourced resolution. Called at the turn boundary
// next to the task-433 settle so a record revived by a mid-tool crash or an
// over-broad ledger reopen cannot outlive its own completion evidence. Scans
// the transcript directly — the read-side filter in PendingToolRecovery hides
// exactly these records, so settling through it would see nothing. Best
// effort like the other metadata settles: a rejected update keeps the record
// as-is and the read-side filter still answers truthfully.
func (a *Agent) settlePairedTranscriptResults() {
	if a == nil || a.sess.conversation == nil {
		return
	}
	// tl2056r2 R2-3: no early return on an empty pair map — an unresolved
	// record with NO paired result anywhere is exactly the「回应丢失」shape
	// the breakpoint anchor must name (per-record below).
	states := pairedTranscriptResultStates(a.sess.conversation.Snapshot())
	for _, m := range a.sess.conversation.Snapshot() {
		for _, call := range m.ToolCalls {
			if call.Recovery == nil || !unresolvedToolRecord(*call.Recovery) {
				continue
			}
			state, ok := states[call.ID]
			if !ok || state == provider.ToolRunUnknown {
				// tl2056r2 R2-3（settle 确认链·回应丢失锚）: the pairing scan
				// ran and this record's confirmation still is not usable —
				// either no paired result at all or the paired result is
				// itself unknown. This is the「确认链为什么断」breakpoint
				// anchor (WARN: abnormal node); it recurs per turn begin
				// while the record stays stuck, which is the persistence
				// signal, not noise.
				reason := "no_paired_result"
				if ok {
					reason = "paired_result_state_unknown"
				}
				slog.Warn("agent: settle pair confirmation missing at turn begin",
					"session", a.recoveryLogSessionName(),
					"call", call.ID,
					"tool", call.Recovery.Identity.CanonicalTool,
					"fence_state", string(call.Recovery.State),
					"reason", reason)
				continue
			}
			resolved := *call.Recovery
			resolved.State = state
			resolved.Resolution = pairedTranscriptResultResolution
			resolved.ResolutionSource = "host"
			resolved.ResolvedAt = time.Now().UnixMilli()
			// tl2056r2 R2-3（settle 确认链·回应到达 + state 翻转锚）: normal
			// path logs too (INFO) so a healthy timeline can be reconstructed
			// from the log alone.
			slog.Info("agent: settle pair settled record",
				"session", a.recoveryLogSessionName(),
				"call", call.ID,
				"tool", call.Recovery.Identity.CanonicalTool,
				"state_from", string(call.Recovery.State),
				"state_to", string(state),
				"resolution", pairedTranscriptResultResolution)
			a.sess.conversation.setToolRecoveryRecord(call.ID, resolved)
		}
	}
}

// autoResolveSideEffectFreeRecord marks one record as「未生效」(never started)
// with a host-sourced resolution and emits a trace notice naming only the tool
// and the verdict. Like the host-verified-absent path this checkpoint is best
// effort: the in-memory record is the evidence, and rolling it back would
// resurrect a barrier that cannot correspond to any real effect.
func (a *Agent) autoResolveSideEffectFreeRecord(r provider.ToolCallRecord) {
	resolved := r
	resolved.State = provider.ToolRunNotStarted
	resolved.Resolution = sideEffectFreeResolution
	resolved.ResolutionSource = "host"
	resolved.ResolvedAt = time.Now().UnixMilli()
	if !a.sess.conversation.setToolRecoveryRecord(r.Identity.CallID, resolved) {
		// tl2056: a lost auto-resolution would resurrect the record as
		// unresolved on the next read — loud, not silent.
		slog.Error("agent: tool recovery record persist failed",
			"session", a.recoveryLogSessionName(),
			"call", r.Identity.CallID,
			"state", string(resolved.State),
			"resolution", sideEffectFreeResolution)
		return
	}
	name := strings.TrimSpace(r.Identity.CanonicalTool)
	if name == "" {
		name = "tool"
	}
	if err := event.EmitChecked(a.svc.sink, event.Event{
		Kind:               event.Notice,
		Level:              event.LevelInfo,
		Code:               noticeCodeSideEffectFreeAutoResolved,
		Text:               fmt.Sprintf("interrupted %s call auto-resolved as not started: no external side effect possible; safe to re-issue", name),
		Detail:             sideEffectFreeResolution,
		RecoveryCheckpoint: true,
	}); err != nil {
		slog.Warn("agent: side-effect-free auto-resolution not persisted", "call", r.Identity.CallID, "err", err)
	}
}

func unresolvedToolRecord(r provider.ToolCallRecord) bool {
	if r.SupersededBy != "" {
		return false
	}
	return r.State == provider.ToolRunStarted || r.State == provider.ToolRunRunning || r.State == provider.ToolRunUnknown || (r.State == provider.ToolRunFailed && !r.ReadOnly && r.EffectSummary == "effect_unknown")
}

// Rewriting model history cannot erase evidence of an unresolved external
// effect. A local-only receipt survives compaction/rewind on the same session.
func retainUnresolvedToolRecords(previous, next []provider.Message) []provider.Message {
	seen := map[string]bool{}
	for _, m := range next {
		for _, c := range m.ToolCalls {
			if c.Recovery != nil {
				seen[c.Recovery.Identity.AttemptID] = true
			}
		}
	}
	for _, m := range previous {
		for _, c := range m.ToolCalls {
			if c.Recovery == nil || c.Recovery.ReadOnly || (!unresolvedToolRecord(*c.Recovery) && c.Recovery.State != provider.ToolRunUserConfirmed) || seen[c.Recovery.Identity.AttemptID] {
				continue
			}
			seen[c.Recovery.Identity.AttemptID] = true
			next = append(append([]provider.Message(nil), next...), provider.Message{Role: provider.RoleTool, LocalOnly: true, ToolCallID: provider.LocalOnlyToolID, Name: provider.LocalOnlyToolName, ToolCalls: []provider.ToolCall{c}})
		}
	}
	return next
}

// PendingToolRecovery reads durable execution facts, independent of prompt-tail
// consumption. Records are detached before leaving the session boundary.
//
// 任务 1143（中断记录采集口径）：a record whose call has a paired, non-placeholder
// tool result in the transcript is no longer reported as interrupted/unknown —
// the result message is the proof the tool returned, so「工具已成功返回 + 纯文本
// 收尾」must not surface as「结果未知」. Only a call with no answered result
// (the genuine interruption shape) stays pending here.
func (a *Agent) PendingToolRecovery() []provider.ToolCallRecord {
	result := []provider.ToolCallRecord{}
	if a == nil || a.sess.conversation == nil {
		return result
	}
	paired := pairedTranscriptResultStates(a.sess.conversation.Snapshot())
	seen := map[string]bool{}
	for _, m := range slices.Backward(a.sess.conversation.Snapshot()) {
		for _, call := range m.ToolCalls {
			if call.Recovery == nil {
				continue
			}
			r := *call.Recovery
			id := r.Identity.AttemptID
			if seen[id] {
				continue
			}
			seen[id] = true
			if !unresolvedToolRecord(r) {
				continue
			}
			// 转录已配对明确结果：工具已返回，不再按「结果未知」上报。
			if state, ok := paired[r.Identity.CallID]; ok && state != provider.ToolRunUnknown {
				continue
			}
			r.Arguments = append(json.RawMessage(nil), r.Arguments...)
			result = append(result, r)
		}
	}
	return result
}

// Task 482（fence 退役）: resolveHostVerifiableEffects and pendingToolLabel —
// the host auto-release half of the old fence and the barrier error copy
// helper — are removed with the barrier they served. The manual panel release
// paths (tool_recovery_actions.go) are untouched: they settle record state.
