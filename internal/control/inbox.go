package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/textutil"
)

// TurnAdmission is the exported classification of TrySubmitInboxItem /
// TrySteerInboxItem results.
type TurnAdmission string

const (
	AdmissionStarted          TurnAdmission = "started"
	AdmissionSteerAccepted    TurnAdmission = "steer_accepted"
	AdmissionQueuedFollowup   TurnAdmission = "queued_followup"
	AdmissionRejectedBusy     TurnAdmission = "rejected_busy"
	AdmissionRejectedRotating TurnAdmission = "rejected_rotating"
	AdmissionRejectedClosed   TurnAdmission = "rejected_closed"
	AdmissionRejectedCapacity TurnAdmission = "rejected_capacity"
)

// InboxRequest is the frontend-facing enqueue payload.
type InboxRequest struct {
	ExpectedSessionPath string // optional exact-session fence; never persisted
	Intent              sessioninbox.InboxIntent
	Display             string
	Raw                 string
	Submit              string
	Format              string
	Source              string
	Idempotency         string
	// Task 309 read-receipt request: when set, the recipient sends a system
	// receipt back to the collab sender once this item is consumed into
	// context (steer injection / drain). Delivery confirmation already rides
	// the enqueue return value.
	ReceiptRequested bool
	CollabMsgID      string
	CollabMailTo     string
	Invocations      []InvocationRequest
	Extra            map[string]string
	// FreezeRefs lists workspace-relative paths to freeze at enqueue time.
	FreezeRefs []string
	// InitialParkReason (tl1357b) writes the row UNCERTAIN with this block
	// reason in the enqueue's own manifest commit — a parked replay row must
	// never be dispatch-visible as queued, not even between two commits. Empty
	// keeps the ordinary queued admission.
	InitialParkReason string
}

// Inbox port on SessionAPI.
type Inbox interface {
	EnqueueInbox(req InboxRequest) (sessioninbox.InboxReceipt, error)
	InboxSnapshot() sessioninbox.InboxSnapshot
	ReadInboxItem(id string) (sessioninbox.InboxItemMeta, sessioninbox.PromptEnvelope, error)
	UpdateInboxItem(id string, display, raw, submit string) (sessioninbox.InboxItemMeta, error)
	AppendInboxItem(id, text, idempotency string, extra map[string]string) (sessioninbox.InboxItemMeta, error)
	DeleteInboxItem(id string) error
	CancelWithInboxItems(ids []string, source string) error
	CancelWithInboxItemsResult(ids []string, source string) (InboxCancelResult, error)
	MoveInboxItem(id string, toIndex int) error
	SetInboxPaused(paused bool) error
	// Task 300: unpause without dispatching pending work — recovery hand-offs
	// (the auto-resume) must not replay leftover inbox content into the turn.
	SetInboxPausedPassive(paused bool) error
	// 任务709: clear a pause that no human set (crash recovery / reopen
	// backlog / error guards); a user-held pause is returned untouched. The
	// desktop idle-turn bridge wakes stale sessions through this instead of
	// silently skipping every paused target.
	ResumeInboxAutoPause() (bool, error)
	RetryInboxItem(id string) error
	RefreshInboxReferences(id string) error
	TrySubmitInboxItem(id string) (sessioninbox.InboxReceipt, error)
	RunInboxTurn(ctx context.Context, id string) error
	TrySteerInboxItem(id string) (sessioninbox.InboxReceipt, error)
	TryEnqueueAndSteer(req InboxRequest) (sessioninbox.InboxReceipt, error)
	TryEnqueueFollowup(req InboxRequest) (sessioninbox.InboxReceipt, error)
	// 任务 229 G3: the single guidance-injection entry — steer-first with the
	// durable fallback, fixed source/priority/text grammar. See guidance.go.
	InjectGuidance(req GuidanceRequest) (sessioninbox.InboxReceipt, error)
}

// Compile-time port satisfaction.
var _ Inbox = (*Controller)(nil)

// inboxState is controller-owned inbox wiring (disk store + active items).
type inboxState struct {
	// admissionMu serializes competing admission state machines. Snapshot
	// recovery and completion never hold it across Store I/O.
	admissionMu sync.Mutex
	// scanMu joins autonomous sidecar reads at shutdown without waiting for a
	// dispatcher that may itself retire this controller during host admission.
	scanMu sync.Mutex
	mu     sync.Mutex
	store  *sessioninbox.Store
	closed bool // seals new sidecar opens when controller teardown starts
	// activeItemIDs includes the running follow-up and every accepted steer.
	// TurnDone durable-acks the set so multi-steer rounds leave no orphans.
	activeItemIDs map[string]struct{}
	// mergedMembers (tl2260) records, per admitted item id, the ids of every
	// inbox row folded into its merged carrier body (mergeExtra's mergedFrom).
	// The turn-done consume boundary reads it so ONE settle call retires the
	// carrier AND its members by id — the O(1) answer to tl543's merged ×N
	// vs single-settle granularity mismatch. Guarded by mu; entries are taken
	// (and deleted) at turn done, so the map holds at most the live set.
	mergedMembers map[string][]string
	// stallRequeue (tl-1213) lists the items the preflight-stall watchdog
	// found still steer_accepted when it aborted the turn, bound to the turn
	// generation. onInboxTurnDone requeues them as follow-up (the pump's own
	// rejected-steer semantics) instead of acknowledging them done, so queued
	// guidance survives the collapsed turn and runs at the next dispatch.
	stallRequeue    []string
	stallRequeueGen uint64
	// activeOwnership mirrors activeItemIDs for lock-free recovery checks while
	// the Store owns its transaction lock. admittingOwnership covers the narrow
	// durable-claim -> active-registration transition.
	activeOwnership    sync.Map
	admittingOwnership sync.Map
	// Task 263: settledItem reports whether an in-flight item's source message
	// was already consumed (the collab mailbox cursor), so recovery drops it
	// along the completion path instead of resurrecting consumed work. Like
	// ownsItem it is lock-free — Store recovery calls it under its own lock.
	// nil keeps the pre-263 behaviour (everything in-flight is recovered).
	settledItem func(sessioninbox.InboxItemMeta) bool
	// P15: appliedReceipts lists the guidance texts the session transcript
	// already injected as mid-turn steers. Residue rows in Uncertain whose
	// body matches one of them were applied before the restart and settle on
	// store open instead of replaying onto the shelf. nil disables settling.
	appliedReceipts func(sessionPath string) map[string]struct{}
	// 任务866: appliedBodies lists the bodies of every plain user turn the
	// transcript durably holds — the follow-up twin of appliedReceipts. A
	// follow-up row consumed by a turn leaves no steer receipt, so without
	// this face its Uncertain residue (the TranscriptNotDurable park a failed
	// turn snapshot writes) replays onto the shelf after every restart. nil
	// keeps the P15-only behaviour.
	appliedBodies   func(sessionPath string) map[string]struct{}
	dispatching     bool
	dispatchPending bool
	// Retry bookkeeping is guarded by mu. Retries are bounded so a persistent
	// disk or materialization failure cannot create a hot background loop.
	dispatchRetryAttempts  int
	dispatchRetryScheduled bool
	// 任务579: bounded host-independent retries for the runtime-unpublished
	// dead path. Before this state the kick for ErrInboxRuntimeUnpublished was
	// dropped as idle — silent, permanent backlog on detached runtimes. The
	// item is recorded so the exhaustion report can name it (and its collab
	// receipt coordinates) when the retry budget runs out.
	runtimeRetryAttempts int
	runtimeRetryTimer    *time.Timer
	runtimeRetryItem     sessioninbox.InboxItemMeta
	// runtimeRetryScheduled guards single-instance arming across both the
	// production timer and the deterministic test seam.
	runtimeRetryScheduled bool
	// scheduleRuntimeRetry replaces the production timer in deterministic tests.
	scheduleRuntimeRetry func(delay time.Duration, retry func())
	// beforePreparedAdmission is a deterministic test hook for the gap between
	// durable preparation and Controller admission. Production leaves it nil.
	beforePreparedAdmission func()
	// beforeCompletionSnapshot exposes the slow snapshot boundary without
	// changing production behavior.
	beforeCompletionSnapshot func()
	// snapshotCompletion (任务585) replaces the completion transcript snapshot
	// in deterministic tests, so both (durable, err) branches are reachable.
	// Production leaves it nil and the real durability-aware snapshot runs.
	snapshotCompletion func() (bool, error)
	// beforeCompletionAck exposes the ownership-to-ack boundary to race tests.
	beforeCompletionAck func()
	// beforeSnapshotRead exposes the final Store snapshot boundary to lock tests.
	beforeSnapshotRead func()
	// afterDispatchScan exposes the empty-scan boundary for lost-wakeup tests.
	afterDispatchScan func(found bool)
	// beforeDispatchSubmit injects a transient owner-level dispatch failure.
	beforeDispatchSubmit func(itemID string) error
	// scheduleDispatchRetry replaces the production timer in deterministic tests.
	scheduleDispatchRetry func(delay time.Duration, retry func())
	// tl1339 刀①: gate-held visibility bookkeeping (all guarded by mu; pure
	// observation — none of these alter dispatch decisions).
	// gateHeldLogged arms the once-per-episode WARN of traceInboxGateHeld:
	// queued follow-ups parked behind the Paused/readonly manifest gate. It is
	// deliberately NOT reset by resetInboxDispatchRetries (which fires on every
	// idle scan) — only the gate actually lifting ends the episode.
	gateHeldLogged bool
	// dispatchRetryLastID/Err pin the failure the retry budget is being burned
	// on, so the budget-exhausted WARN can name the item that kept failing
	// (the per-attempt WARNs already do; the exhaustion point previously
	// carried nothing).
	dispatchRetryLastID  string
	dispatchRetryLastErr error
	// dispatchRetryExhaustedLogged arms the once-per-episode WARN at the
	// scheduleInboxDispatchRetry stand-down boundary (报告 §2.1 #6/#9). Reset
	// by resetInboxDispatchRetries: a kick that stops failing ends the
	// episode, and a later re-exhaustion earns a fresh WARN.
	dispatchRetryExhaustedLogged bool
}

func (s *inboxState) trackActive(id string) {
	if s == nil || id == "" {
		return
	}
	if s.activeItemIDs == nil {
		s.activeItemIDs = make(map[string]struct{})
	}
	s.activeOwnership.Store(id, struct{}{})
	s.activeItemIDs[id] = struct{}{}
}

func (s *inboxState) untrackActive(id string) {
	if s == nil || id == "" {
		return
	}
	if s.activeItemIDs != nil {
		delete(s.activeItemIDs, id)
	}
	s.activeOwnership.Delete(id)
}

func (s *inboxState) untrackActiveSet(ids []string) {
	if s == nil {
		return
	}
	for _, id := range ids {
		if s.activeItemIDs != nil {
			delete(s.activeItemIDs, id)
		}
		s.activeOwnership.Delete(id)
	}
}

func (s *inboxState) clearActive() {
	if s == nil {
		return
	}
	s.activeItemIDs = nil
	s.activeOwnership.Clear()
	s.mergedMembers = nil
}

// recordMergedMembers (tl2260) binds the folded member ids to an admitted
// item at admission time, when the envelope is in hand. No-op without members.
func (s *inboxState) recordMergedMembers(id string, members []string) {
	if s == nil || id == "" || len(members) == 0 {
		return
	}
	if s.mergedMembers == nil {
		s.mergedMembers = make(map[string][]string)
	}
	s.mergedMembers[id] = members
}

// takeMergedMembers collects and clears the folded member ids recorded for
// the given admitted ids (tl2260). Called once at the turn-done boundary.
func (s *inboxState) takeMergedMembers(ids []string) []string {
	if s == nil || len(s.mergedMembers) == 0 {
		return nil
	}
	var out []string
	for _, id := range ids {
		members, ok := s.mergedMembers[id]
		if !ok {
			continue
		}
		delete(s.mergedMembers, id)
		out = append(out, members...)
	}
	return out
}

func (s *inboxState) trackAdmission(id string) {
	if s != nil && id != "" {
		s.admittingOwnership.Store(id, struct{}{})
	}
}

func (s *inboxState) untrackAdmission(id string) {
	if s != nil && id != "" {
		s.admittingOwnership.Delete(id)
	}
}

// ownsItem is intentionally lock-free: Store recovery calls it while holding
// its own transaction lock, and no Store -> Controller lock edge is allowed.
func (s *inboxState) ownsItem(id string) bool {
	if s == nil || id == "" {
		return false
	}
	if _, ok := s.admittingOwnership.Load(id); ok {
		return true
	}
	_, ok := s.activeOwnership.Load(id)
	return ok
}

// settled is the recovery-facing view of settledItem: nil probe reports false,
// so the recovery keeps its old behaviour for hosts that never inject one.
func (s *inboxState) settled(meta sessioninbox.InboxItemMeta) bool {
	if s == nil || s.settledItem == nil {
		return false
	}
	return s.settledItem(meta)
}

// residueMatcher builds the P15 body matcher for SettleAppliedResidue. A row
// counts as already applied when any of these holds, most authoritative first:
//   - its item id appears in a merged receipt's segment header (task 543:
//     mergeInboxEnvelope stamps every member id, and ids are unique per row —
//     an id hit survives trim/line-ending drift that defeats text comparison);
//   - its body equals one receipt text exactly (the P15 single-steer path,
//     which also settles a merged carrier row: the carrier holds the merged
//     full text verbatim);
//   - its body equals one merged segment body (task 543 text fallback for
//     member rows whose id is no longer recoverable from the receipt);
//   - its body equals one plain user-turn body the transcript durably holds
//     (任务866: the follow-up face. A follow-up row consumed by a turn —
//     typically a degraded collab follow-up later parked TranscriptNotDurable
//     by a failed turn snapshot — leaves no steer receipt, so without this
//     face its Uncertain residue replays onto the shelf after every restart.
//     Exact equality keeps the repeat instruction honest: matching text means
//     the same instruction already ran in this conversation).
//
// Both receipt loaders missing (host never injected either, or the transcript
// holds neither a steer nor a plain user turn) return nil so nothing is
// auto-settled.
func (s *inboxState) residueMatcher(sessionPath string) func(sessioninbox.InboxItemMeta, sessioninbox.PromptEnvelope) bool {
	if s == nil || (s.appliedReceipts == nil && s.appliedBodies == nil) {
		return nil
	}
	var texts map[string]struct{}
	if s.appliedReceipts != nil {
		texts = s.appliedReceipts(sessionPath)
	}
	var bodies map[string]struct{}
	if s.appliedBodies != nil {
		bodies = s.appliedBodies(sessionPath)
	}
	if len(texts) == 0 && len(bodies) == 0 {
		return nil
	}
	memberIDs := make(map[string]struct{})
	segmentBodies := make(map[string]struct{})
	for text := range texts {
		ids, bodies, merged := parseMergedSteerSegments(text)
		if !merged {
			continue
		}
		for _, id := range ids {
			memberIDs[id] = struct{}{}
		}
		for _, body := range bodies {
			segmentBodies[body] = struct{}{}
		}
	}
	return func(meta sessioninbox.InboxItemMeta, env sessioninbox.PromptEnvelope) bool {
		if _, ok := memberIDs[meta.ID]; ok {
			return true
		}
		text := strings.TrimSpace(env.SubmitText)
		if text == "" {
			text = strings.TrimSpace(env.DisplayText)
		}
		if text == "" {
			text = strings.TrimSpace(env.RawText)
		}
		if text == "" {
			return false
		}
		if _, ok := texts[text]; ok {
			return true
		}
		if _, ok := segmentBodies[text]; ok {
			return true
		}
		_, ok := bodies[text]
		return ok
	}
}

// SettlePlannedRestartGuidance is the 任务840 planned-restart read confirmation.
// The desktop restore point calls it from the task-254 roster consumption
// chain — the one place where a restart is provably planned by the update
// chain — BEFORE it clears the recovery pause, so guidance rows the previous
// process had already admitted into a turn do not replay onto the shelf with
// a retry button after an unattended update restart (实测 2026-10-13: three
// consumed guidance messages back as pending).
//
// Evidence contract (all three must hold for a drop):
//   - the row parks as Uncertain with BlockReasonRestartOrphan or
//     BlockReasonSteerUnapplied — both are only ever written for rows a
//     previous process had already admitted into a turn;
//   - the collab delivery evidence (task-570 receipt / recipient cursor,
//     the same settled probe recovery consults) confirms the source mail was
//     delivered — non-collab rows never pass this probe;
//   - the caller is the roster consumption point, so the restart interruption
//     was planned, not a crash.
//
// BlockReasonTranscriptNotDurable rows stay for review (their content never
// reached the transcript), and a wrong drop is self-healing: the pump
// re-delivers an unconsumed collab mail onto a fresh idempotency-keyed row.
// tl2260: the sweep runs as the unified reconcile hook's planned form — the
// 840 step rides the same pass as the orphan recovery, the id-keyed delivery
// sweep and the matcher steps, so a planned restart stops missing whichever
// settle face the older per-form entries did not cover. Returns the number
// of rows the whole pass settled; hosts without the settled probe
// (settledItem == nil) are a no-op.
func (c *Controller) SettlePlannedRestartGuidance() int {
	if c == nil || c.inbox.settledItem == nil {
		return 0
	}
	st, err := c.ensureInbox()
	if err != nil {
		slog.Warn("controller: planned-restart guidance settle", "err", err)
		return 0
	}
	_, report := c.reconcileInboxOnRecoverySnapshot(st, reconcileStagePlannedRestart, true)
	return report.totalSettled()
}

// SettleConsumedGuidanceResidue is the 任务1004 in-process sweep entry, now a
// thin wrapper over the unified reconcile hook (tl2260): the matcher step for
// StateSteerConsumed queue copies a stall abandoned by Cancel left behind,
// plus the id-keyed delivery sweep for rows carrying the tl2260 stamp. Kept
// as a named entry so the 1004 contract and its test stay addressable.
// Returns the number of rows the whole pass settled.
func (c *Controller) SettleConsumedGuidanceResidue(stage string) int {
	if c == nil {
		return 0
	}
	return c.reconcileInboxStageSweep(stage).totalSettled()
}

func (s *inboxState) activeIDs() []string {
	if s == nil || len(s.activeItemIDs) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.activeItemIDs))
	for id := range s.activeItemIDs {
		out = append(out, id)
	}
	return out
}

func (c *Controller) bindInboxStoreNotifications(st *sessioninbox.Store) {
	if c == nil || st == nil {
		return
	}
	st.OnChange(func(snap sessioninbox.InboxSnapshot) {
		notifyInboxChanged(c.sink, snap)
	})
}

func (c *Controller) ensureInbox() (*sessioninbox.Store, error) {
	path := c.SessionPath()
	if path == "" {
		return nil, fmt.Errorf("inbox requires a persisted session path")
	}
	c.inbox.mu.Lock()
	defer c.inbox.mu.Unlock()
	if c.inbox.store != nil && c.inbox.store.SessionPath() == path {
		return c.inbox.store, nil
	}
	if c.inbox.closed {
		return nil, fmt.Errorf("controller inbox is closed")
	}
	if c.inbox.store != nil {
		c.inbox.store.Close()
		c.inbox.store = nil
	}
	st, err := sessioninbox.Open(path, sessioninbox.Limits{})
	if err != nil {
		return nil, err
	}
	c.bindInboxStoreNotifications(st)
	c.inbox.store = st
	// tl2260: the whole recovery sweep is the unified reconcile hook (orphans
	// → id-keyed delivery sweep → matcher steps), then the snapshot that feeds
	// the recovered notice. Same ordering as rebindInbox — both sites are the
	// same hook with a different registered stage. The promote form (tl1352
	// adoptDiskSession path swap) lands here too: its next inbox use reopens
	// the store for the new path through this same block.
	snap, _ := c.reconcileInboxOnRecoverySnapshot(st, reconcileStageOpen, false)
	if snap.Recovered && snap.RecoveredN > 0 {
		c.sink.Emit(event.Event{
			Kind:  event.Notice,
			Level: event.LevelWarn,
			Code:  "inbox_recovered",
			Text:  inboxRecoveredNoticeText(snap.RecoveredN),
		})
		sessioninbox.NoteRecovered(snap.RecoveredN)
	}
	return st, nil
}

// rebindInbox opens the inbox for the current session path. Safe across
// NewSession/Resume/SetSessionPath; does not copy items on fork.
func (c *Controller) rebindInbox() {
	path := c.SessionPath()
	c.inbox.mu.Lock()
	defer c.inbox.mu.Unlock()
	if c.inbox.closed {
		return
	}
	if c.inbox.store != nil {
		if path != "" && c.inbox.store.SessionPath() == path {
			return
		}
		// Pending work must remain inspectable if this session is reopened.
		_ = c.inbox.store.PauseIfPending()
		c.inbox.store.Close()
		c.inbox.store = nil
		c.inbox.clearActive()
	}
	if path == "" {
		return
	}
	st, err := sessioninbox.Open(path, sessioninbox.Limits{})
	if err != nil {
		slog.Warn("controller: open session inbox", "err", err, "path", path)
		return
	}
	c.bindInboxStoreNotifications(st)
	c.inbox.store = st
	// tl2260: same unified hook as ensureInbox with the rebind stage — the
	// sweep runs before the snapshot that feeds the recovered notice, so
	// processed guidance never counts or replays after a reopen.
	snap, _ := c.reconcileInboxOnRecoverySnapshot(st, reconcileStageRebind, false)
	if snap.Recovered && snap.RecoveredN > 0 {
		// Emit after unlock via deferred sink call would race; emit here.
		go func(n int) {
			c.sink.Emit(event.Event{
				Kind:  event.Notice,
				Level: event.LevelWarn,
				Code:  "inbox_recovered",
				Text:  inboxRecoveredNoticeText(n),
			})
		}(snap.RecoveredN)
		sessioninbox.NoteRecovered(snap.RecoveredN)
	}
}

// inboxRecoveredNoticeText is the single wording source for the recovered
// banner shared by ensureInbox (inline emit) and rebindInbox (goroutine emit).
func inboxRecoveredNoticeText(n int) string {
	return fmt.Sprintf("Recovered %d pending instruction(s). Inbox is paused — review with /queue before resuming.", n)
}

// parkStateFor maps a tl1357b initial-park reason onto the store's initial
// state: a reason means "born uncertain", empty means the ordinary queued
// admission.
func parkStateFor(initialParkReason string) sessioninbox.InboxState {
	if strings.TrimSpace(initialParkReason) != "" {
		return sessioninbox.StateUncertain
	}
	return sessioninbox.StateQueued
}

func (c *Controller) pauseInboxOnRotate() {
	c.inbox.mu.Lock()
	st := c.inbox.store
	c.inbox.mu.Unlock()
	if st != nil {
		_ = st.PauseIfPending()
	}
}

// EnqueueInbox durably queues an instruction. Only returns a receipt after
// blob+manifest commit. Does not auto-start a turn (call TrySubmit / dispatcher).
func (c *Controller) EnqueueInbox(req InboxRequest) (sessioninbox.InboxReceipt, error) {
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	if req.ExpectedSessionPath != "" && st.SessionPath() != req.ExpectedSessionPath {
		return sessioninbox.InboxReceipt{}, ErrInboxSessionChanged
	}
	submit := strings.TrimSpace(textutil.FirstTrimmed(req.Submit, req.Raw))
	if submit == "" && len(req.Invocations) == 0 {
		submit = strings.TrimSpace(req.Display)
	}
	if submit == "" && len(req.Invocations) == 0 {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrEmpty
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
		Invocations:  sessionInboxInvocations(req.Invocations),
		Extra:        maps.Clone(req.Extra),
		// Task 309 read-receipt bookkeeping, down to the durable item.
		ReceiptRequested: req.ReceiptRequested,
		CollabMsgID:      req.CollabMsgID,
		CollabMailTo:     req.CollabMailTo,
	}
	env.FrozenRefBlock, env.FrozenImages, env.ReferenceErrors = c.freezeInboxReferences(context.Background(), submit, req.FreezeRefs)
	intent := req.Intent
	if intent != sessioninbox.IntentSteer {
		intent = sessioninbox.IntentFollowup
	}
	rec, err := st.Enqueue(sessioninbox.EnqueueRequest{
		Intent:             intent,
		Envelope:           env,
		Source:             req.Source,
		Idempotency:        req.Idempotency,
		SessionID:          agent.BranchID(st.SessionPath()),
		InitialState:       parkStateFor(req.InitialParkReason),
		InitialBlockReason: req.InitialParkReason,
	})
	if err != nil {
		if errors.Is(err, sessioninbox.ErrCapacityItems) || errors.Is(err, sessioninbox.ErrCapacityBytes) || errors.Is(err, sessioninbox.ErrItemTooLarge) {
			sessioninbox.NoteCapacityReject()
		} else {
			sessioninbox.NoteTxFail()
		}
		return sessioninbox.InboxReceipt{}, err
	}
	if !rec.Idempotent && len(env.ReferenceErrors) > 0 {
		reason := strings.Join(env.ReferenceErrors, "; ")
		if stateErr := st.SetState(rec.ItemID, sessioninbox.StateBlocked, reason); stateErr != nil {
			return sessioninbox.InboxReceipt{}, stateErr
		}
		if pauseErr := st.SetPaused(true); pauseErr != nil {
			return sessioninbox.InboxReceipt{}, pauseErr
		}
		rec.Paused = true
	}
	sessioninbox.NoteEnqueue(int64(len(env.SubmitText)))
	// 任务999: soft notice above the 4 MiB advisory threshold. The item was
	// admitted (hard ceiling stays DefaultMaxItemBytes) and nothing needs
	// action, so this follows the 任务894 no-action tier: a UI Notice event,
	// never an injected model message. Idempotent replays stay silent — the
	// first delivery already said it once.
	if !rec.Idempotent && rec.ByteSize > sessioninbox.SoftNoticeItemBytes {
		c.sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelInfo,
			Code:   event.NoticeCodeInboxLargeItem,
			Text:   "This instruction is over 4 MiB; many images add transfer overhead and may slow the response.",
			Detail: fmt.Sprintf("item_bytes=%d limit=%d", rec.ByteSize, sessioninbox.DefaultMaxItemBytes),
		})
	}
	// Task 51 backend: warn when the session event log is inside the replay
	// fence band so the user can compact before inbox delivery starts failing.
	// Observation only — never blocks a successful enqueue.
	if sp := st.SessionPath(); sp != "" {
		if budget := agent.SessionReplayBudgetFor(sp); budget.ApproachingFence(0.90) {
			c.sink.Emit(event.Event{
				Kind:   event.Notice,
				Level:  event.LevelWarn,
				Text:   "Session history is approaching the safe replay limit; compact or split the conversation soon.",
				Detail: fmt.Sprintf("encoded_bytes=%d limit=%d ratio=%.0f%%", budget.Size, budget.Limit, budget.Ratio*100),
			})
		}
	}
	return rec, nil
}

func (c *Controller) InboxSnapshot() sessioninbox.InboxSnapshot {
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxSnapshot{}
	}
	if recovered, recoverErr := st.RecoverOrphanedInFlightOwnedBy(c.inbox.ownsItem, c.inbox.settled); recoverErr != nil {
		slog.Warn("controller: recover orphaned inbox items", "err", recoverErr)
	} else if recovered > 0 {
		sessioninbox.NoteRecovered(recovered)
	}
	c.inbox.mu.Lock()
	beforeSnapshotRead := c.inbox.beforeSnapshotRead
	c.inbox.mu.Unlock()
	if beforeSnapshotRead != nil {
		beforeSnapshotRead()
	}
	return st.Snapshot()
}

func (c *Controller) ReadInboxItem(id string) (sessioninbox.InboxItemMeta, sessioninbox.PromptEnvelope, error) {
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxItemMeta{}, sessioninbox.PromptEnvelope{}, err
	}
	return st.ReadItem(id)
}

func (c *Controller) UpdateInboxItem(id, display, raw, submit string) (sessioninbox.InboxItemMeta, error) {
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxItemMeta{}, err
	}
	submit = strings.TrimSpace(textutil.FirstTrimmed(submit, raw, display))
	display = textutil.FirstTrimmed(display, submit)
	raw = textutil.FirstTrimmed(raw, submit)
	_, previous, err := st.ReadItem(id)
	if err != nil {
		return sessioninbox.InboxItemMeta{}, err
	}
	env := sessioninbox.PromptEnvelope{
		DisplayText:  display,
		RawText:      raw,
		SubmitText:   submit,
		Format:       previous.Format,
		Source:       previous.Source,
		ExplicitRefs: append([]string(nil), previous.ExplicitRefs...),
		Invocation:   previous.Invocation,
		Invocations:  append([]sessioninbox.StructuredInvocation(nil), previous.Invocations...),
		Attachments:  append([]string(nil), previous.Attachments...),
		Extra:        maps.Clone(previous.Extra),
	}
	env.FrozenRefBlock, env.FrozenImages, env.ReferenceErrors = c.freezeInboxReferences(context.Background(), submit, env.ExplicitRefs)
	updated, err := st.UpdateItem(id, env)
	if err != nil {
		return sessioninbox.InboxItemMeta{}, err
	}
	if len(env.ReferenceErrors) > 0 {
		reason := strings.Join(env.ReferenceErrors, "; ")
		if err := st.SetState(id, sessioninbox.StateBlocked, reason); err != nil {
			return sessioninbox.InboxItemMeta{}, err
		}
		_ = st.SetPaused(true)
		updated.State = sessioninbox.StateBlocked
		updated.BlockReason = reason
	}
	return updated, nil
}

// AppendInboxItem atomically merges collect-mode text and binds the inbound
// platform message ID as an idempotency alias for the existing durable item.
func (c *Controller) AppendInboxItem(id, text, idempotency string, extra map[string]string) (sessioninbox.InboxItemMeta, error) {
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxItemMeta{}, err
	}
	_, previous, err := st.ReadItem(id)
	if err != nil {
		return sessioninbox.InboxItemMeta{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return sessioninbox.InboxItemMeta{}, sessioninbox.ErrEmpty
	}
	merged := strings.TrimSpace(previous.SubmitText)
	if merged != "" {
		merged += "\n" + text
	} else {
		merged = text
	}
	env := previous
	env.DisplayText = merged
	env.RawText = merged
	env.SubmitText = merged
	if len(extra) > 0 {
		env.Extra = maps.Clone(extra)
	}
	env.FrozenRefBlock, env.FrozenImages, env.ReferenceErrors = c.freezeInboxReferences(context.Background(), merged, env.ExplicitRefs)
	aliasEnv := sessioninbox.PromptEnvelope{
		DisplayText: text,
		RawText:     text,
		SubmitText:  text,
		Source:      previous.Source,
		Extra:       maps.Clone(extra),
	}
	updated, err := st.UpdateItemWithIdempotency(id, env, idempotency, aliasEnv)
	if err != nil {
		return sessioninbox.InboxItemMeta{}, err
	}
	if len(env.ReferenceErrors) > 0 {
		reason := strings.Join(env.ReferenceErrors, "; ")
		if err := st.SetState(id, sessioninbox.StateBlocked, reason); err != nil {
			return sessioninbox.InboxItemMeta{}, err
		}
		_ = st.SetPaused(true)
		updated.State = sessioninbox.StateBlocked
		updated.BlockReason = reason
	}
	return updated, nil
}

func (c *Controller) DeleteInboxItem(id string) error {
	c.inbox.admissionMu.Lock()
	defer c.inbox.admissionMu.Unlock()
	st, err := c.ensureInbox()
	if err != nil {
		return err
	}
	if _, recoverErr := st.RecoverOrphanedInFlightOwnedBy(c.inbox.ownsItem, c.inbox.settled); recoverErr != nil {
		slog.Warn("controller: recover inbox item before delete", "err", recoverErr, "id", id)
	}
	err = st.DeletePendingOrAcceptedItem(id)
	if err == nil || errors.Is(err, sessioninbox.ErrNotFound) {
		return nil
	}
	return err
}

func (c *Controller) MoveInboxItem(id string, toIndex int) error {
	st, err := c.ensureInbox()
	if err != nil {
		return err
	}
	return st.MoveItem(id, toIndex)
}

func (c *Controller) SetInboxPaused(paused bool) error {
	return c.setInboxPaused(paused, true)
}

// SetInboxPausedPassive changes pause state without starting a background turn.
// Blocking transports such as Bot own their render sink and drain explicitly.
func (c *Controller) SetInboxPausedPassive(paused bool) error {
	return c.setInboxPaused(paused, false)
}

// setInboxPaused is the explicit human/host pause-resume entry (desktop queue
// panel, /queue, serve & bot endpoints). 任务709: it records USER provenance on
// the durable pause so the desktop idle-turn bridge can keep its hands off a
// queue a person is holding while still waking the automatic pauses a restart
// leaves behind. Automatic pause paths call the store directly and never set
// this bit.
func (c *Controller) setInboxPaused(paused, dispatch bool) error {
	st, err := c.ensureInbox()
	if err != nil {
		return err
	}
	if err := st.SetUserPaused(paused); err != nil {
		return err
	}
	if paused {
		sessioninbox.NotePaused()
	} else if dispatch {
		// On resume, try to dispatch if idle.
		c.maybeDispatchInbox()
	}
	return nil
}

// ResumeInboxAutoPause clears a pause that no human set (crash recovery,
// reopen with backlog, error guards) and reports whether a pause was actually
// cleared. 任务709: the idle-turn bridge's wake primitive — a stale session
// whose inbox was auto-paused on stand-up must not hold freshly delivered
// collab work hostage until a human walks by. A user-held pause returns
// (false, nil) untouched: 暂停是用户意志，桥不越。Unlike SetInboxPaused(false)
// this does NOT kick the internal dispatcher — the bridge opens the turn
// itself, so the wake stays single-owner and budget-guarded.
func (c *Controller) ResumeInboxAutoPause() (bool, error) {
	st, err := c.ensureInbox()
	if err != nil {
		return false, err
	}
	return st.ResumeAutoPause()
}

func (c *Controller) RetryInboxItem(id string) error {
	return c.retryInboxItem(id, true)
}

// RetryInboxItemPassive requeues an item without detached background dispatch.
func (c *Controller) RetryInboxItemPassive(id string) error {
	return c.retryInboxItem(id, false)
}

func (c *Controller) retryInboxItem(id string, dispatch bool) error {
	st, err := c.ensureInbox()
	if err != nil {
		return err
	}
	if err := st.RetryItem(id); err != nil {
		return err
	}
	if dispatch {
		c.maybeDispatchInbox()
	}
	return nil
}

func (c *Controller) RefreshInboxReferences(id string) error {
	st, err := c.ensureInbox()
	if err != nil {
		return err
	}
	meta, env, err := st.ReadItem(id)
	if err != nil {
		return err
	}
	_ = meta
	env.Refs = nil
	env.FrozenRefBlock, env.FrozenImages, env.ReferenceErrors = c.freezeInboxReferences(context.Background(), env.SubmitText, env.ExplicitRefs)
	_, err = st.UpdateItem(id, env)
	if err == nil && len(env.ReferenceErrors) > 0 {
		reason := strings.Join(env.ReferenceErrors, "; ")
		err = st.SetState(id, sessioninbox.StateBlocked, reason)
		_ = st.SetPaused(true)
	}
	return err
}

// TrySubmitInboxItem admits a queued item as a new turn when the session is idle.
func (c *Controller) TrySubmitInboxItem(id string) (sessioninbox.InboxReceipt, error) {
	c.mu.Lock()
	beforeDispatch := c.modelSettings.beforeInboxDispatch
	c.mu.Unlock()
	if beforeDispatch != nil {
		release, err := beforeDispatch(c)
		if err != nil {
			return sessioninbox.InboxReceipt{}, err
		}
		if release != nil {
			defer release()
		}
	}
	c.inbox.admissionMu.Lock()
	defer c.inbox.admissionMu.Unlock()
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	meta, env, err := st.ReadItem(id)
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	if meta.State != sessioninbox.StateQueued {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrInvalidState
	}
	if st.Snapshot().Paused {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrPaused
	}
	run, block, materializeErr := c.prepareInboxRun(env)
	if materializeErr != nil {
		return sessioninbox.InboxReceipt{}, materializeErr
	}
	if block != "" {
		_ = st.SetState(id, sessioninbox.StateBlocked, block)
		_ = st.SetPaused(true)
		return sessioninbox.InboxReceipt{}, fmt.Errorf("%w: %s", sessioninbox.ErrInvalidState, block)
	}
	// Persist the in-flight state before admission. Active tracking is installed
	// only after Controller admission is reserved and before the turn can finish.
	c.inbox.trackAdmission(id)
	defer c.inbox.untrackAdmission(id)
	if err := st.ClaimItem(id); err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	c.inbox.mu.Lock()
	beforeAdmission := c.inbox.beforePreparedAdmission
	c.inbox.mu.Unlock()
	if beforeAdmission != nil {
		beforeAdmission()
	}
	// Start the classified envelope directly. Submit would parse @tokens again
	// and mix live workspace bytes with the enqueue-time snapshot.
	result := c.submitPreparedInboxTurn(id, textutil.FirstTrimmed(env.DisplayText, env.SubmitText), meta.CreatedAt, env.Extra[mergedSegmentsExtraKey], mergedMemberIDsFromExtra(env.Extra), run)
	if result != turnStarted {
		if err := st.SetState(id, sessioninbox.StateQueued, ""); err != nil {
			_ = st.ForcePause(true, 1)
			return sessioninbox.InboxReceipt{}, err
		}
		return c.receiptForAdmissionResult(id, st, result), nil
	}
	// tl1563 已读推进（口径：进入上下文 且 回合运行中）：turnStarted 意味着
	// 条目已成为本回合的开工上下文且回合开始运行 —— 群聊 fan-out 行在此刻
	// 推进 read_at。被拒分支（上方回退 queued）消息未进入上下文，不推进。
	// Best-effort：推进失败不影响本轮。折叠件（task 309 × 221）一并推进。
	advanceChannelReadOnConsume(meta.CollabMailTo, append([]string{meta.CollabMsgID}, foldedReceiptIDs(meta)...))
	return sessioninbox.InboxReceipt{
		ItemID:      id,
		Disposition: sessioninbox.DispositionStarted,
		Capacity:    st.Snapshot().Capacity,
	}, nil
}

// foldedReceiptIDs lists the delivery ids of the original mails folded into
// one inbox item by a merge (task 309 × 221): consuming the merged body
// advances every folded original, not just the first mail.
func foldedReceiptIDs(meta sessioninbox.InboxItemMeta) []string {
	if len(meta.FoldedReceipts) == 0 {
		return nil
	}
	ids := make([]string, 0, len(meta.FoldedReceipts))
	for _, ref := range meta.FoldedReceipts {
		ids = append(ids, ref.MsgID)
	}
	return ids
}

func (c *Controller) receiptForAdmissionResult(id string, st *sessioninbox.Store, result admissionResult) sessioninbox.InboxReceipt {
	disposition := sessioninbox.DispositionRejectedBusy
	switch result {
	case turnDroppedClosed:
		disposition = sessioninbox.DispositionRejectedClosed
	case turnDroppedRotating:
		disposition = sessioninbox.DispositionRejectedRotating
	}
	return sessioninbox.InboxReceipt{ItemID: id, Disposition: disposition, Capacity: st.Snapshot().Capacity}
}

// onInboxTurnDone acknowledges durable completion of every active inbox item
// (running follow-up + all steers accepted this turn). Dispatch of the next
// item is deferred until the finishing window closes so admission is not
// rejected as busy. tl-1213: items the preflight-stall watchdog armed for
// requeue (still steer_accepted when their turn was auto-aborted) are put back
// on the queue as follow-up instead of acknowledged, so guidance queued for a
// collapsed turn runs at the next dispatch instead of dying with it.
func (c *Controller) onInboxTurnDone(generation uint64) {
	c.inbox.mu.Lock()
	// Keep these IDs published as live ownership while SnapshotActivity runs.
	// Inbox recovery can therefore proceed without waiting on extension hooks,
	// transcript I/O, or the session file lock and will preserve this turn.
	ids := c.inbox.activeIDs()
	st := c.inbox.store
	beforeSnapshot := c.inbox.beforeCompletionSnapshot
	beforeAck := c.inbox.beforeCompletionAck
	snapshotCompletion := c.inbox.snapshotCompletion
	c.inbox.mu.Unlock()
	if st == nil || len(ids) == 0 {
		return
	}
	if beforeSnapshot != nil {
		beforeSnapshot()
	}
	// Transcript snapshot is the durable receipt boundary for the whole set.
	// 任务585: consume the durability half. A transcript that reached disk makes
	// every applied item DONE even when a later metadata write failed — update
	// restarts fail here routinely with session-write-authority-stale AFTER the
	// transcript saved, and parking the items as Uncertain resurrected already
	// processed messages onto the shelf, where every retry re-injected them
	// (实测 2026-10-07：四次更新重启各留 1-2 条 WARN，队列残留与之一一对应).
	// Same contract as finishInFlightTurn: only a transcript that did NOT become
	// durable keeps the items as recoverable work — a real write failure still
	// parks them, so nothing silently drops.
	var durable bool
	var serr error
	if snapshotCompletion != nil {
		durable, serr = snapshotCompletion()
	} else {
		durable, serr = c.snapshotWithDurability(true, false, false, false, false)
	}
	if serr != nil && !durable {
		slog.Warn("controller: inbox turn snapshot", "err", serr)
		for _, id := range ids {
			_ = st.SetState(id, sessioninbox.StateUncertain, sessioninbox.BlockReasonTranscriptNotDurable)
		}
		_ = st.SetPaused(true)
		c.inbox.mu.Lock()
		c.inbox.untrackActiveSet(ids)
		c.inbox.mu.Unlock()
		sessioninbox.NoteUncertain()
		return
	}
	if serr != nil {
		slog.Warn("controller: inbox turn transcript durable before metadata update failed", "err", serr)
	}
	// Keep ownership published through every durable acknowledgement. Recovery
	// can run concurrently, sees these IDs as live without a Controller lock,
	// and ownership is removed only after dequeue or uncertain state is durable.
	if beforeAck != nil {
		beforeAck()
	}
	// tl-1213: requeue the watchdog-armed set (guidance that never reached the
	// model) instead of acking it done. flushSteerQueue may already have
	// flipped a row to steer_consumed while rendering its unapplied note — the
	// body still never entered a provider request, so the reset to queued is
	// sound. A row that fails to requeue falls through to the ordinary ack so
	// today's semantics survive any store error.
	requeue := make(map[string]struct{})
	for _, id := range c.takeSteerRequeue(generation) {
		requeue[id] = struct{}{}
	}
	// tl2260: the transcript snapshot that just became durable IS the consume
	// receipt for the applied set. Stamp delivery=consumed on every applied
	// item (requeue-armed rows never injected — they keep delivered) and on
	// every member folded into a merged carrier, settling parked members by
	// id in the same commit. A crash after this commit but before the ack
	// leaves rows whose consumed stamp the next reconcile pass settles by id —
	// the 585 update-restart face, without transcript text matching.
	applied := make([]string, 0, len(ids)+4)
	for _, id := range ids {
		if _, ok := requeue[id]; !ok {
			applied = append(applied, id)
		}
	}
	// takeMergedMembers touches mu-guarded state; onInboxTurnDone runs outside
	// the lock, so take it around the collection.
	c.inbox.mu.Lock()
	applied = append(applied, c.inbox.takeMergedMembers(ids)...)
	c.inbox.mu.Unlock()
	if len(applied) > 0 {
		if _, err := st.MarkDeliveryConsumed(applied); err != nil {
			slog.Warn("controller: stamp delivery consumed at turn done", "err", err)
		}
	}
	ackFailed := false
	for _, id := range ids {
		if _, ok := requeue[id]; ok {
			if err := st.SetState(id, sessioninbox.StateQueued, ""); err == nil {
				if err := st.ConvertIntent(id, sessioninbox.IntentFollowup); err == nil {
					continue
				}
			}
			slog.Warn("controller: preflight-stall steer requeue failed; acknowledging instead", "id", id)
		}
		if err := st.AckDequeue(id); err != nil {
			if errors.Is(err, sessioninbox.ErrNotFound) {
				continue
			}
			slog.Warn("controller: inbox ack dequeue", "err", err, "id", id)
			_ = st.SetState(id, sessioninbox.StateUncertain, "turn completed but inbox acknowledgement failed")
			ackFailed = true
		}
	}
	if ackFailed {
		_ = st.SetPaused(true)
		sessioninbox.NoteUncertain()
	}
	c.inbox.mu.Lock()
	c.inbox.untrackActiveSet(ids)
	c.inbox.mu.Unlock()
}

// releaseUnownedInboxClaims is the 任务807 finishing-gate reconciliation. An
// item enqueued while the TurnDone fan-out window was open can be claimed by
// a dispatch pipeline that then dies before its turn ever runs (the pipeline
// goroutine is abandoned or panics; a 796/303 generation bump goes stale).
// What it leaves behind is durable StateRunning with no live owner:
// invisible to NextQueued (which only admits queued items), unreachable by
// the desktop bridge's queued-head scan, and stranded as `running:1` in the
// 796 sweep summary — the 实测 §6.1 face — until a restart's recovery rewrites
// it to Uncertain and pauses the queue (false human review for work whose
// transcript never snapshotted, i.e. work that never ran).
//
// Both finishing-gate boundaries — the normal close (finishGuardedTurn) and
// the 796 heal reopen (HealStuckFinishing) — run this pass right before their
// dispatch kick: a window-era stray requeues and is consumed in the same
// breath, with no pause and no review detour. This complements (never
// replaces) the store-level RecoverOrphanedInFlightOwnedBy: that pass runs on
// snapshot/open for cross-restart orphans and parks them Uncertain on
// purpose; this pass runs in-process where "claimed, never tracked, never
// ran" is provable.
//
// Race-safety: an item mid-admission is protected by admittingOwnership —
// both claim paths (TrySubmitInboxItem, RunInboxTurn) track admission before
// ClaimItem — so ownsItem holds across the claim-to-active gap and this pass
// never releases a claim whose pipeline is alive.
func (c *Controller) releaseUnownedInboxClaims(stage string) {
	if c == nil {
		return
	}
	st, err := c.ensureInbox()
	if err != nil {
		return
	}
	for _, item := range st.Snapshot().Items {
		if item.State != sessioninbox.StateRunning || c.inbox.ownsItem(item.ID) {
			continue
		}
		if err := st.SetState(item.ID, sessioninbox.StateQueued, ""); err != nil {
			slog.Warn("controller: release unowned inbox claim", "stage", stage, "id", item.ID, "err", err)
			continue
		}
		slog.Info("controller: released unowned inbox claim at finishing gate boundary (任务807)",
			"stage", stage, "id", item.ID, "source", item.Source)
	}
}

// onInboxUnappliedSteer keeps accepted-but-unapplied steers for inspection.
func (c *Controller) onInboxUnappliedSteer(itemID string) {
	if itemID == "" {
		return
	}
	st, err := c.ensureInbox()
	if err != nil {
		return
	}
	if err := st.MarkAcceptedSteerUncertain(itemID, sessioninbox.BlockReasonSteerUnapplied); err != nil {
		if errors.Is(err, sessioninbox.ErrNotFound) {
			c.inbox.mu.Lock()
			c.inbox.untrackActive(itemID)
			c.inbox.mu.Unlock()
		}
		return
	}
	_ = st.SetPaused(true)
	c.inbox.mu.Lock()
	c.inbox.untrackActive(itemID)
	c.inbox.mu.Unlock()
	sessioninbox.NoteUncertain()
}

// TryEnqueueAndSteer is a convenience for frontends: durable steer then TrySteer.
func (c *Controller) TryEnqueueAndSteer(req InboxRequest) (sessioninbox.InboxReceipt, error) {
	return c.tryEnqueueAndSteerForTurn("", req)
}

// TryEnqueueAndSteerForTurn preserves the durable fallback semantics while
// fencing the mid-turn steer against the exact lifecycle turn observed by the
// caller. If that turn has already ended, the instruction remains a queued
// follow-up and is never injected into a replacement turn.
func (c *Controller) TryEnqueueAndSteerForTurn(turnID string, req InboxRequest) (sessioninbox.InboxReceipt, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return sessioninbox.InboxReceipt{}, fmt.Errorf("turnId is required")
	}
	return c.tryEnqueueAndSteerForTurn(turnID, req)
}

func (c *Controller) tryEnqueueAndSteerForTurn(turnID string, req InboxRequest) (sessioninbox.InboxReceipt, error) {
	req.Intent = sessioninbox.IntentSteer
	rec, err := c.EnqueueInbox(req)
	if err != nil {
		return rec, err
	}
	steered, err := c.trySteerInboxItem(rec.ItemID, turnID)
	if errors.Is(err, sessioninbox.ErrPaused) {
		rec.Disposition = sessioninbox.DispositionQueuedFollowup
		rec.Paused = true
		return rec, nil
	}
	if err != nil {
		return rec, err
	}
	return steered, nil
}

// TryEnqueueFollowup durably queues a follow-up and may dispatch if idle.
func (c *Controller) TryEnqueueFollowup(req InboxRequest) (sessioninbox.InboxReceipt, error) {
	req.Intent = sessioninbox.IntentFollowup
	rec, err := c.EnqueueInbox(req)
	if err != nil {
		return rec, err
	}
	if !c.Running() {
		c.maybeDispatchInbox()
	}
	return rec, nil
}
