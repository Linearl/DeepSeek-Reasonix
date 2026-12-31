package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/turnevent"
)

// turnEventSink persists lifecycle envelopes before frontend publication.
// Provider-facing transcript messages remain a separate artifact.
type turnEventSink struct {
	event.AuditForwarder
	innerMu sync.RWMutex
	inner   event.Sink
	stream  event.Sink
	c       *Controller
	publish atomic.Int32
}

type turnEventDurableSink struct{ owner *turnEventSink }

// turnEventState has an independent lock so ledger I/O never holds c.mu.
type turnEventState struct {
	mu                   sync.RWMutex
	ledger               *turnevent.Ledger
	err                  error
	lastAdmissionFailure time.Time
	// tl1409: diverged-conflict admission terminal state. A diverged snapshot
	// conflict is a persistent shape, not a transient write failure — retrying
	// it at a fixed cadence forever (the 2026-11-05 field incident) burns CPU
	// and floods the log without ever converging. conflictRetries /
	// conflictLastAttempt drive the bounded exponential backoff,
	// conflictSuspended marks the terminal state reached after the retry
	// budget is spent (see turn_admission_conflict.go).
	conflictRetries     int
	conflictLastAttempt time.Time
	conflictSuspended   bool
	suspendWarned       time.Time
}

func newTurnEventSink(inner event.Sink, c *Controller) *turnEventSink {
	s := &turnEventSink{inner: inner, c: c}
	s.stream = event.Coalesce(&turnEventDurableSink{owner: s}, event.DefaultStreamDeltaWindow)
	s.AuditForwarder = event.AuditForwarder{Inner: s.stream}
	return s
}

func (s *turnEventSink) InboxChanged(snap sessioninbox.InboxSnapshot) {
	if s != nil {
		notifyInboxChanged(s.innerSnapshot(), snap)
	}
}

var _ event.OptionalSinkCapabilities = (*turnEventSink)(nil)
var _ event.CheckedSink = (*turnEventSink)(nil)
var _ event.OptionalSinkCapabilities = (*turnEventDurableSink)(nil)
var _ event.CheckedSink = (*turnEventDurableSink)(nil)

func (s *turnEventSink) Emit(e event.Event) {
	if s == nil {
		return
	}
	s.observe(e)
	if turnEventSynchronousBarrier(e.Kind) {
		if err := event.EmitChecked(s.stream, e); err != nil {
			s.fail(err)
		}
		return
	}
	s.stream.Emit(e)
}

// observe feeds every raw event to the ledger's routing and to the liveness
// tracker before ordering, so silence is measured from real emission time.
func (s *turnEventSink) observe(e event.Event) {
	if s.c == nil {
		return
	}
	if ledger := s.c.turnEventLedger(); ledger != nil {
		ledger.ObserveRawEvent(e)
	}
	s.c.liveness.observe(e, time.Now())
}

func turnEventSynchronousBarrier(kind event.Kind) bool {
	switch kind {
	case event.ToolDispatch, event.ToolStarted, event.ToolResult, event.AskRequest, event.ApprovalRequest,
		event.MCPInteractionRequest, event.PromptAnswered, event.PromptClosed, event.TurnStatusChanged,
		event.TurnStarted, event.TurnDone:
		return true
	default:
		return false
	}
}

func (s *turnEventSink) EmitChecked(e event.Event) error {
	if s == nil {
		return nil
	}
	s.observe(e)
	var err error
	if s.publish.Load() > 0 && e.Kind == event.PromptAnswered {
		// A frontend may answer during prompt publication, so the coalescer cannot
		// wait on itself. Only that already-ordered PromptAnswered barrier may use
		// this re-entrant path; other checked events preserve coalescer ordering.
		err = (&turnEventDurableSink{owner: s}).EmitChecked(e)
	} else {
		err = event.EmitChecked(s.stream, e)
	}
	if err != nil {
		s.fail(err)
	}
	return err
}

func (s *turnEventSink) fail(err error) {
	if s != nil && s.c != nil && err != nil {
		s.c.failTurnEventLedger(err)
	}
}

func (s *turnEventSink) innerSnapshot() event.Sink {
	if s == nil {
		return nil
	}
	s.innerMu.RLock()
	defer s.innerMu.RUnlock()
	return s.inner
}

func (s *turnEventSink) setInner(inner event.Sink) {
	if s == nil {
		return
	}
	s.innerMu.Lock()
	s.inner = inner
	s.innerMu.Unlock()
}

func (s *turnEventSink) publishInner(e event.Event) {
	inner := s.innerSnapshot()
	if inner == nil {
		return
	}
	s.publish.Add(1)
	defer s.publish.Add(-1)
	inner.Emit(e)
}

// emitChecked persists before publish and returns durability failures to the
// admission boundary. It also suppresses the executor's duplicate TurnStarted
// because the controller has already committed that transition before the
// provider goroutine is launched.
func (s *turnEventSink) persistAndPublish(e event.Event) error {
	if s == nil || s.c == nil {
		return nil
	}
	if e.RecoveryCheckpoint {
		return s.c.checkpointToolTranscript()
	}
	if err := s.c.stampToolRecoveryEvent(e); err != nil {
		return err
	}
	ledger := s.c.turnEventLedger()
	if ledger == nil {
		s.c.refreshRuntimeState(e)
		s.publishInner(e)
		return nil
	}
	if staleTurnStatus(e, ledger) {
		return nil
	}
	// Outside-turn notices are not lifecycle records and must pass through after
	// bootstrap or a terminal event.
	if ledger.ActiveTurnID() == "" {
		s.c.refreshRuntimeState(e)
		s.publishInner(e)
		return nil
	}
	if e.Kind == event.TurnStarted && ledger.CurrentStatus() == event.TurnInProgress {
		return nil
	}
	// tl1923: transient notices are live-only (event.Event.Transient) — they
	// must never enter the turn ledger, or the replay projection would render
	// them again on every reload of the session. Publish straight through
	// without touching ledger state; the live wire fan-out below is unchanged.
	if e.Kind == event.Notice && e.Transient {
		s.c.refreshRuntimeState(e)
		s.publishInner(e)
		return nil
	}
	status := e.Status
	if status == "" {
		status = ledger.CurrentStatus()
	}
	switch e.Kind {
	case event.TurnStarted:
		status = event.TurnInProgress
	case event.AskRequest, event.ApprovalRequest, event.MCPInteractionRequest:
		status = event.TurnWaitingUser
	case event.TurnDone:
		status = terminalTurnStatus(e)
		s.c.updateTurnLedgerTranscript(ledger)
	case event.TurnStatusChanged:
		// The emitter supplied the exact transition in e.Status.
	}
	if e.WriteIntent || e.Kind == event.ToolResult || (e.Kind == event.ToolDispatch && !e.Tool.Partial && !e.Tool.ReadOnly) {
		if err := s.c.checkpointToolTranscript(); err != nil {
			return fmt.Errorf("checkpoint tool transcript: %w", err)
		}
	}
	if e.WriteIntent {
		return nil
	}
	stamped, ok, err := ledger.Append(e, status)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	s.c.refreshRuntimeState(stamped)
	s.publishInner(stamped)
	if e.Kind == event.TurnDone && !ledger.ProjectionAckRequired() {
		if err := ledger.AcknowledgeProjection(stamped.TurnID); err != nil {
			return err
		}
	}
	return nil
}

func (s *turnEventDurableSink) Emit(e event.Event) {
	_ = s.EmitChecked(e)
}

func (s *turnEventDurableSink) EmitChecked(e event.Event) error {
	if s == nil || s.owner == nil {
		return nil
	}
	err := s.owner.persistAndPublish(e)
	if err == nil {
		return nil
	}
	// Async stream callers cannot observe checked errors. Fail the Turn here so
	// a poisoned WAL immediately cancels provider, prompt, and process work.
	slog.Error("controller: append turn event ledger", "err", err, "kind", e.Kind)
	s.owner.fail(err)
	if e.Kind == event.TurnDone {
		// The durable terminal failed, so publish a sequence-free control-plane
		// failure only to release UI state. It is never treated as ledger truth.
		e.Err = errors.Join(e.Err, err)
		e.Status = event.TurnFailed
		if inner := s.owner.innerSnapshot(); inner != nil {
			inner.Emit(e)
		}
	}
	return err
}

func (s *turnEventDurableSink) inner() event.Sink {
	if s == nil || s.owner == nil {
		return nil
	}
	return s.owner.innerSnapshot()
}

func (s *turnEventDurableSink) RecordDelegationAudit(a evidence.DelegationAudit) {
	event.RecordDelegationAudit(s.inner(), a)
}
func (s *turnEventDurableSink) RecordReadinessAudit(a evidence.ReadinessAudit) {
	event.RecordReadinessAudit(s.inner(), a)
}
func (s *turnEventDurableSink) RecordAnchorSafetyAudit(a event.AnchorSafetyAudit) {
	event.RecordAnchorSafetyAudit(s.inner(), a)
}
func (s *turnEventDurableSink) RecordTurnCompletion() { event.RecordTurnCompletion(s.inner()) }
func (s *turnEventDurableSink) RecordContractShadow(a event.ContractShadowAudit) {
	event.RecordContractShadow(s.inner(), a)
}
func (s *turnEventDurableSink) RecordCompletionReport(a event.CompletionReportAudit) {
	event.RecordCompletionReport(s.inner(), a)
}
func (s *turnEventDurableSink) RecordMemoryRecall(a event.MemoryRecallAudit) {
	event.RecordMemoryRecall(s.inner(), a)
}
func (s *turnEventDurableSink) RecordDelegationAdmission(a event.DelegationAdmissionAudit) {
	event.RecordDelegationAdmission(s.inner(), a)
}
func (s *turnEventDurableSink) RecordOutcomeProgress(a evidence.OutcomeSample) {
	event.RecordOutcomeProgress(s.inner(), a)
}
func (s *turnEventDurableSink) RecordProtocolRecovery(a event.ProtocolRecoveryAudit) {
	event.RecordProtocolRecovery(s.inner(), a)
}
func (s *turnEventDurableSink) RecordWorkspaceMutation(a event.WorkspaceMutation) {
	event.RecordWorkspaceMutation(s.inner(), a)
}
func (s *turnEventDurableSink) RecordRunBudget(a event.RunBudgetSample) {
	event.RecordRunBudget(s.inner(), a)
}
func (s *turnEventDurableSink) RecordSubagentLifecycle(a event.SubagentLifecycleInfo) {
	event.RecordSubagentLifecycle(s.inner(), a)
}

func terminalTurnStatus(e event.Event) event.TurnStatus {
	if e.Recovery != nil && e.Recovery.State == "recovery_required" {
		return event.TurnRecoveryRequired
	}
	if e.Cancelled || errors.Is(e.Err, context.Canceled) {
		return event.TurnInterrupted
	}
	if e.Err != nil {
		return event.TurnFailed
	}
	return event.TurnCompleted
}

func (c *Controller) turnEventLedger() *turnevent.Ledger {
	if c == nil {
		return nil
	}
	c.turnEvents.mu.RLock()
	defer c.turnEvents.mu.RUnlock()
	return c.turnEvents.ledger
}

func (c *Controller) turnEventLedgerError() error {
	if c == nil {
		return nil
	}
	c.turnEvents.mu.RLock()
	defer c.turnEvents.mu.RUnlock()
	return c.turnEvents.err
}

// turnAdmissionRetryCooldown is how long a failed turn-admission latch stays
// refused before prepareTurnAdmission gives it one clear-and-retry (tl1292).
const turnAdmissionRetryCooldown = 30 * time.Second

// prepareTurnAdmission wraps the turn body with the durable admission
// sequence. userMessage (tl2355) rides the persisted turn_started frame with
// the user message that opens the turn — remote frontends render the user's
// own row the moment the frame lands instead of waiting for a transcript
// hydrate. Nil keeps the frame byte-identical to the legacy shape (emitters
// without the text at hand — host-generated turns — pass nil).
func (c *Controller) prepareTurnAdmission(body func(context.Context) error, userMessage *event.TurnUserMessage) func(context.Context) error {
	admissionErr := c.turnEventLedgerError()
	if admissionErr != nil {
		var conflict *agent.SessionSnapshotConflictError
		if errors.As(admissionErr, &conflict) && conflict != nil && conflict.Kind == agent.SessionSnapshotConflictDiverged {
			// tl1409: a diverged snapshot conflict latched into the admission
			// error is a persistent shape (a dead second writer on disk), not
			// the transient write failure tl1292 targets. The cooldown
			// clear-and-retry below would replay it forever at a fixed cadence
			// — every failed attempt also refreshes lastAdmissionFailure, so a
			// submission source faster than the cooldown starves the retry
			// permanently. Route it through the bounded terminal channel
			// instead: exponential backoff, a retry limit, takeover self-heal
			// on each due attempt, and a suspension with an explicit user
			// notice when the budget runs out. On self-heal success the latch
			// is cleared and admission falls through to the normal path.
			if blocked := c.gateDivergedTurnAdmission(conflict, admissionErr); blocked != nil {
				return blocked
			}
			admissionErr = c.turnEventLedgerError()
		} else {
			// tl1292: a transient write failure (a rename denied while a concurrent
			// reader holds a large session log open) used to latch until a manual
			// reopen. Once per cooldown window, clear it and let the normal path
			// re-attempt: the ledger poison is write-path only, so re-opening the
			// O_APPEND writer is safe, and clearing the cached admission error lets
			// a cleared condition actually take effect instead of replaying the
			// same latched error forever.
			c.turnEvents.mu.RLock()
			last := c.turnEvents.lastAdmissionFailure
			c.turnEvents.mu.RUnlock()
			if time.Since(last) >= turnAdmissionRetryCooldown {
				if ledger := c.turnEventLedger(); ledger != nil {
					_ = ledger.ClearTransientPoison()
				}
				c.turnEvents.mu.Lock()
				c.turnEvents.err = nil
				c.turnEvents.lastAdmissionFailure = time.Now()
				c.turnEvents.mu.Unlock()
				admissionErr = nil
			}
		}
	}
	if ledger := c.turnEventLedger(); admissionErr == nil && ledger != nil {
		// Publish the identity with the cancel handle under c.mu. Before
		// Begin, an old active ledger entry cannot identify this admission.
		c.mu.Lock()
		turnID, err := ledger.Begin()
		c.stopTurn.id = turnID
		c.mu.Unlock()
		if err != nil {
			admissionErr = err
		} else if err := c.emitTurnEventChecked(event.Event{Kind: event.TurnStatusChanged, Status: event.TurnQueued}); err != nil {
			admissionErr = err
		} else if err := c.emitTurnEventChecked(event.Event{Kind: event.TurnStarted, Status: event.TurnInProgress, UserMessage: userMessage}); err != nil {
			admissionErr = err
		}
	}
	if admissionErr == nil {
		return body
	}
	slog.Error("controller: persist turn admission", "err", admissionErr)
	c.turnEvents.mu.Lock()
	c.turnEvents.lastAdmissionFailure = time.Now()
	c.turnEvents.mu.Unlock()
	return func(context.Context) error { return fmt.Errorf("persist turn admission: %w", admissionErr) }
}

func (c *Controller) applyTurnDoneProtocol(done event.Event, cancelRequested bool) event.Event {
	if cancelRequested {
		// Interruption is a terminal state, not a send failure; partial text is
		// already display-only by this point.
		done.Err = nil
	}
	return done
}

func (c *Controller) turnEventRuntimeStatus() (string, event.TurnStatus, uint64, uint64) {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return "", "", 0, 0
	}
	latest, replayAfter := ledger.ProjectionCursor()
	return ledger.ActiveTurnID(), ledger.CurrentStatus(), latest, replayAfter
}

func (c *Controller) rebindTurnEvents(sessionPath string) {
	defer c.refreshRuntimeState(event.Event{})
	if c == nil {
		return
	}
	ledger, err := turnevent.Open(sessionPath, agent.BranchID(sessionPath))
	if err != nil {
		// Normalize platform-specific open errors behind the same storage
		// sentinel used by append failures. Keep the original error in the
		// chain so unsupported-schema callers can still inspect its type.
		err = fmt.Errorf("%w: %w", turnevent.ErrTurnLedgerUnavailable, err)
		slog.Warn("controller: open turn event ledger", "err", err, "session", agent.BranchID(sessionPath))
		c.turnEvents.mu.Lock()
		c.turnEvents.ledger = nil
		c.turnEvents.err = err
		c.turnEvents.mu.Unlock()
		return
	}
	c.turnEvents.mu.Lock()
	previous := c.turnEvents.ledger
	c.turnEvents.ledger = ledger
	c.turnEvents.err = nil
	// tl1409: a rebind is the user's explicit recovery action (reopen this
	// session, switch back to its tab). It re-arms the diverged-admission
	// terminal ladder from a clean slate — automatic retries never will.
	c.turnEvents.conflictRetries = 0
	c.turnEvents.conflictLastAttempt = time.Time{}
	c.turnEvents.conflictSuspended = false
	c.turnEvents.suspendWarned = time.Time{}
	c.turnEvents.mu.Unlock()
	if previous != nil && previous != ledger {
		if closeErr := previous.Close(); closeErr != nil {
			slog.Warn("controller: close previous turn event ledger", "err", closeErr)
		}
	}
}

func (c *Controller) failTurnEventLedger(err error) {
	defer c.refreshRuntimeState(event.Event{})
	if c == nil || err == nil {
		return
	}
	c.turnEvents.mu.Lock()
	if c.turnEvents.err == nil {
		c.turnEvents.err = err
	}
	c.turnEvents.mu.Unlock()
	c.mu.Lock()
	cancel := c.cancel
	if cancel != nil {
		c.canceling = true
		c.cancelingSince = time.Now()
	}
	c.mu.Unlock()
	if cancel != nil {
		// Cancel and prompt resolvers may hold promptResolveMu while this
		// synchronous failure callback runs. Use the owners' internal locks to
		// invalidate pending resolutions without reentering the submission lock.
		c.promptOwner.CancelAll()
		c.approval.clearAll()
		cancel()
	}
}

// staleTurnStatus reports a status stamped for a turn that has since reached
// its terminal event; cancelling is sticky, so it must not reach the next turn.
func staleTurnStatus(e event.Event, ledger *turnevent.Ledger) bool {
	stopNotice := e.Kind == event.Notice && e.Code == event.NoticeCodeStopEscalated
	return (e.Kind == event.TurnStatusChanged || stopNotice) && e.TurnID != "" && e.TurnID != ledger.ActiveTurnID()
}

// emitTurnStatus stamps the transition with the turn that requested it so the
// ledger can drop it if that turn already reached its terminal event.
func (c *Controller) emitTurnStatus(status event.TurnStatus, turnID string) {
	if c == nil || status == "" {
		return
	}
	c.sink.Emit(event.Event{Kind: event.TurnStatusChanged, Status: status, TurnID: turnID})
}

// markCascadeWaitBegin stamps the delegated wait (the task-225 cascade) into
// the turn ledger — and deliberately NOT into the live event stream. Task
// 732, fork issue #40: a forwarded ask blocks the child's open turn for up to
// DefaultAutopilotAskWait without emitting a local ask (that would
// double-prompt), so the ledger used to sit silent and the doctor
// responsiveness reader classified the bounded wait as a hang — the "silent"
// verdict is the hang-analysis trigger. The waiting_user record fixes the
// durable truth: the doctor checks waiting_user before its silence window, so
// the wait reads as "waiting_user" (not stuck) instead of a false hang. The
// flip bypasses publish on purpose: on the live stream a waiting_user flips
// the composer and tab to "待确认" with no panel to answer (the controller
// holds no pending prompt during the delegated wait) — exactly the stale
// waiting state task 730 just taught the UI to distrust. The one notice IS
// published: it is the visible audit line that keeps a waiting_user record
// without a local ask explainable in the transcript.
func (c *Controller) markCascadeWaitBegin(source string, questions int) {
	if ledger := c.turnEventLedger(); ledger != nil {
		c.appendCascadeWaitStatus(ledger, event.TurnWaitingUser)
	}
	c.sink.Emit(event.Event{
		Kind:   event.Notice,
		Level:  event.LevelInfo,
		Code:   "cascade_ask_wait",
		Text:   fmt.Sprintf("cascade · %d prompt(s) forwarded to task source %s — the turn waits for the source's decision (bounded); not stuck", questions, source),
		Detail: "已转交任务来源会话处理。可按 Esc 或停止本轮来取消等待。",
	})
}

// markCascadeWaitEnd restores the turn to in_progress once the delegate
// answered or gave up. When the delegate failed, the fall-through local prompt
// immediately re-emits its own request (waiting_user again); when it
// succeeded the turn really is streaming again.
func (c *Controller) markCascadeWaitEnd() {
	if ledger := c.turnEventLedger(); ledger != nil {
		c.appendCascadeWaitStatus(ledger, event.TurnInProgress)
	}
}

// appendCascadeWaitStatus writes one turn_status record straight to the
// ledger, skipping the live publish. Append carries the ledger's own guards:
// no active turn is a no-op, a terminal turn drops the record, and
// nextTurnStatus clamps (a turn that started cancelling during the wait stays
// cancelling), so a turn that ended while the delegate was blocked cannot be
// corrupted. A rejected stamp is logged, never failed hard: a diagnostic
// stamp must not kill the turn it describes.
func (c *Controller) appendCascadeWaitStatus(ledger *turnevent.Ledger, status event.TurnStatus) {
	if _, _, err := ledger.Append(event.Event{Kind: event.TurnStatusChanged, Status: status}, status); err != nil {
		slog.Warn("controller: cascade wait ledger stamp rejected", "err", err)
	}
}

// emitTurnEventChecked reaches the lifecycle sink below the inbox observer so
// admission can fail closed on disk errors instead of starting an unledgered
// provider request. Lifecycle events do not participate in inbox notice logic.
func (c *Controller) emitTurnEventChecked(e event.Event) error {
	if c == nil {
		return nil
	}
	if e.ItemID != "" && e.TurnID == "" {
		if identity, ok := c.promptOwner.Identity(e.ItemID); ok {
			e.TurnID = identity.TurnID
			e.PromptKind = string(identity.Kind)
		}
	} else if e.ItemID != "" && e.PromptKind == "" {
		if identity, ok := c.promptOwner.Identity(e.ItemID); ok {
			e.PromptKind = string(identity.Kind)
		}
	}
	return event.EmitChecked(c.sink, e)
}

// SetTurnEventRoutingMetadata attaches desktop routing identity to lifecycle
// envelopes only. It never changes provider-visible prompts or tool schemas.
func (c *Controller) SetTurnEventRoutingMetadata(runtimeEpoch, submissionID string) {
	c.promptResolveMu.Lock()
	c.promptRuntimeEpoch = runtimeEpoch
	c.promptResolveMu.Unlock()
	if ledger := c.turnEventLedger(); ledger != nil {
		ledger.RequireProjectionAck(true)
		ledger.SetRoutingMetadata(runtimeEpoch, submissionID)
	}
}

// TurnEventsAfter returns the durable lifecycle suffix used by reconnecting
// frontends to close sequence gaps.
func (c *Controller) TurnEventsAfter(after uint64) ([]turnevent.Envelope, error) {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return []turnevent.Envelope{}, nil
	}
	return ledger.EventsAfter(after)
}

func (c *Controller) TurnEventReplay(after uint64) (turnevent.ReplayView, error) {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return turnevent.ReplayView{Events: []turnevent.Envelope{}}, nil
	}
	return ledger.Replay(after)
}

func (c *Controller) AcknowledgeTurnProjection(turnID string) error {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return nil
	}
	return ledger.AcknowledgeProjection(turnID)
}

func (c *Controller) ObserveTurnProjectionRetry() {
	if ledger := c.turnEventLedger(); ledger != nil {
		ledger.ObserveProjectionRetry()
	}
}

func (c *Controller) PendingTurnProjections() []turnevent.PendingProjection {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return []turnevent.PendingProjection{}
	}
	return ledger.PendingProjections()
}

func (c *Controller) TurnEventMetrics() turnevent.MetricsSnapshot {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return turnevent.MetricsSnapshot{}
	}
	return ledger.MetricsSnapshot()
}

func (c *Controller) DrainTurnEventMetrics() turnevent.MetricsSnapshot {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return turnevent.MetricsSnapshot{}
	}
	return ledger.DrainMetrics()
}

// TurnIDForSubmission exposes the synchronous admission receipt without
// depending on whether the provider is still running when Wails returns.
func (c *Controller) TurnIDForSubmission(submissionID string) string {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return ""
	}
	return ledger.TurnIDForSubmission(submissionID)
}

// turnEventRoutingSubmissionID reports the submission id staged for the next
// admission (tl2256 R4) — the desktop submit path stages routing before Submit,
// durable inbox turns stage nothing. Empty means "no submission-keyed receipt
// channel": the mint-once bridge must not upgrade the admission frame.
func (c *Controller) turnEventRoutingSubmissionID() string {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return ""
	}
	return ledger.PendingSubmissionRoutingID()
}

// MessageIDForSubmission exposes the admission-time minted transcript message
// id for one submission (tl2256 R4 B1): the desktop submit receipt hands it
// back to the tab that drew the optimistic row, closing the identity chain
// before any history page is fetched.
func (c *Controller) MessageIDForSubmission(submissionID string) string {
	ledger := c.turnEventLedger()
	if ledger == nil {
		return ""
	}
	return ledger.MessageIDForSubmission(submissionID)
}
