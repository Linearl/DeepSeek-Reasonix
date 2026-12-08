package session

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/safego"
	"reasonix/internal/sessioninbox"
)

// session_collab_idle_turn.go — 任务569 空闲开轮桥状态机核（tl2011 波C2 迁移自根
// session_collab_idle_turn.go；分层归属=域服务）。形态=交接包探明 bridge Host 5 回调：
// bridge 全方法零 App seam（实读确认），状态面（idle 时钟/在飞标记/head 观察/失败
// 开门记录）自持；宿主面（escalateStuckInboxForTab/healCollabTargetWriteAuthority/
// sessionCollabLiveTargets/tabs 快照——pump 侧 5 方法）留 main。switch-gate 判例
// （任务579 去开关：桥始终打开，3 次有界预算+守卫④互斥门保留）注释随符号走。
// 类型名导出：main 侧 pump.idleTurnBridge 字段经别名同型续用。

// IdleTurnTargetView is one pump pass's view of a live collab target, flattened
// so the sweep core is unit-testable without a desktop App (same seam pattern
// as collabDelivery).
type IdleTurnTargetView struct {
	ContactID string
	// tabID is the desktop tab backing this target (empty for runtime-only
	// contacts). 任务731 S2: when this item's opening budget is spent, the
	// autopilot abnormal-stop watchdog escalates a session-level wake
	// through it (see autopilot_resume.go).
	TabID string
	// activeTab marks the currently focused visible tab: the user may be about
	// to type there, so the bridge never opens a turn (边界 2).
	ActiveTab bool
	Running   bool
	// 任务709: paused now means USER-held only (snap.Paused && snap.UserPaused)
	// — a queue a person is holding, never opened. autoPaused marks the
	// automatic pauses a restart/reopen leaves behind (snap.Paused &&
	// !snap.UserPaused): the bridge clears one before opening so a stale
	// session's fresh delivery is not held hostage (708 实测盲区).
	Paused     bool
	AutoPaused bool
	// resume clears the automatic pause (Controller.ResumeInboxAutoPause).
	// A user pause that lands between the snapshot and the wake wins: the
	// store-level check is atomic. Tests inject a stub; nil + autoPaused would
	// be a wiring bug, so the sweep treats it as a persistent failure.
	Resume   func() error
	QueuedID string // FIFO head queued item, "" when none
	// 任务796 observability: "state:count" summary of every durable inbox
	// item, so a target with NO queued head can still be told apart — an
	// empty inbox reads "none", a stranded running/uncertain item reads
	// "running:1" and explains why the bridge sees no work.
	ItemsSummary string
	// 任务309 receipt coordinates + collab source of the queued head, so a
	// spent budget can answer the sender through get_message_status (570).
	// Empty for local queue entries.
	QueuedCollabMsgID  string
	QueuedCollabMailTo string
	QueuedSource       string
	// run opens one inbox turn (the Bot/ACP RunInboxTurn path). Tests inject a
	// stub; production asserts nothing — SessionAPI embeds Inbox.
	Run func(ctx context.Context, id string) error
	// 任务796: finishing mirrors the TurnDone fan-out window (RuntimeStatus.
	// Finishing). finishing-only (not running, finishing held past the leak
	// threshold) is the third 579-family anomaly — a wedged fan-out keeps the
	// admission gate shut while the bridge would otherwise read the target as
	// merely busy. finishingFor is the observed window age.
	Finishing    bool
	FinishingFor time.Duration
	// heal clears a wedged finishing window (Controller.HealStuckFinishing).
	// Tests inject a stub; nil disables the heal and keeps the skip+log
	// behaviour (observability without action).
	Heal func() (bool, time.Duration)
	// healStalledRunning clears a wedged RUNNING turn body (tl1288 — the
	// fourth 579-family shape): running=true held forever because the body
	// wedged with no TurnDone, so the 303 self-heal (submit-triggered) can
	// never reach it and every sweep tick reads skip:running — the 20261031
	// 01:07 scene held that skip for 11+ minutes with the tab projecting a
	// green dot and a work counter. Production wires
	// Controller.HealStalledRunning; tests inject a stub; nil keeps the
	// skip-only behaviour.
	HealStalledRunning func() (bool, time.Duration)
	// healWriteAuthority (tl1311) repairs a no-longer-writable target by
	// re-running the resource remount a manual tab reopen performs (a fresh
	// generation from the live lease, or a free-lock takeover + authority
	// rebind — App.healCollabTargetWriteAuthority). Fired when the opening
	// run fails with the stale/missing write-authority family. Tests inject
	// a stub; nil (dormant targets — every wake already builds a fresh
	// runtime, a remount by construction) keeps the 579 three-strike
	// behaviour.
	HealWriteAuthority func() bool
	// exhausted fires once per stuck item when the 3-strike budget is spent.
	// Production records a 570 receipt; tests collect. nil keeps log-only.
	Exhausted func(contactID, itemID, collabMsgID, collabMailTo, source string, attempts int, lastErr error)
	// retrying fires on every persistent failure BELOW the strike budget
	// (任务1017 批C-D): the per-attempt intermediate state, recorded as a
	// failed_retrying receipt so get_message_status can answer "retrying
	// 1/3" while the bridge is still working the head. nil keeps log-only.
	Retrying func(contactID, itemID, collabMsgID, collabMailTo, source string, attempts int, lastErr error)
}

// IdleTurnBridge is the pump-owned per-target state: when a target was first
// observed idle, which targets have a bridge turn in flight, and the 任务579
// per-item opening budget.
type IdleTurnBridge struct {
	mu        sync.Mutex
	idleSince map[string]time.Time
	inFlight  map[string]bool
	// headItem tracks the queue head we last saw per contact, so budget state
	// is keyed to (contact, head item) and reset when a different message
	// arrives. failCounts counts persistent opening failures for the head;
	// exhausted marks heads whose budget is spent (kept queued, not dropped).
	headItem   map[string]string
	failCounts map[string]int
	exhausted  map[string]bool
	// headSeen tracks when the current queue head was first observed per
	// contact (任务1017 批C): the age of an unchanged head is the stranding
	// clock the >10min WARN reports. Keyed by the item itself so the clock
	// survives across ticks regardless of budget bookkeeping; reset when the
	// head changes or clears.
	headSeen map[string]HeadObservation
	// lastFailed records the most recent persistent opening failure per
	// contact (任务1017 批B): {head item, time, error}. The sweep consults it
	// to detect the "target vanished from the live list right after its
	// opening attempt failed" shape (2026-10-19 17:31 现场) and say so out
	// loud instead of letting the contact go silent.
	lastFailed map[string]FailedOpening
	// idleTurnSweepLogKeys rate-limits the 任务796 sweep observability line:
	// key = contactID + "\x00" + decision, value = last emit time. A target
	// stuck in the same skip shape must not log one line per 4s pump tick.
	sweepLog map[string]time.Time
}

// FailedOpening is one contact's last persistent opening failure, kept so the
// sweep can name the item and the error when the target later vanishes.
type FailedOpening struct {
	itemID string
	at     time.Time
	err    error
}

// HeadObservation is one contact's unchanged-queue-head clock entry.
type HeadObservation struct {
	itemID string
	since  time.Time
}

func NewIdleTurnBridge() *IdleTurnBridge {
	return &IdleTurnBridge{
		idleSince:  map[string]time.Time{},
		inFlight:   map[string]bool{},
		headItem:   map[string]string{},
		failCounts: map[string]int{},
		exhausted:  map[string]bool{},
		headSeen:   map[string]HeadObservation{},
		lastFailed: map[string]FailedOpening{},
		sweepLog:   map[string]time.Time{},
	}
}

// logSweepDecision emits the rate-limited observability line for one target's
// evaluation. Pure formatting here; the rate-limit state lives on the bridge
// so tests can assert on the produced lines directly. Returns whether a line
// was emitted this call (任务1017 批C gates the paired slog.Warn on it).
func (b *IdleTurnBridge) logSweepDecision(target IdleTurnTargetView, decision SweepDecision, idle time.Duration, tracked bool, now time.Time) bool {
	if b == nil || target.ContactID == "" {
		return false
	}
	b.mu.Lock()
	key := target.ContactID + "\x00" + string(decision)
	if last, ok := b.sweepLog[key]; ok && now.Sub(last) < IdleTurnSweepLogInterval {
		b.mu.Unlock()
		return false
	}
	b.sweepLog[key] = now
	b.mu.Unlock()
	idleText := "untracked"
	if tracked {
		idleText = idle.Round(time.Second).String()
	}
	log.Printf("[idle-turn-sweep] contact=%s tab=%s decision=%s running=%v finishing=%v finishing_for=%s paused=user:%v/auto:%v active_tab=%v items=[%s] head=%s idle=%s in_flight=%v",
		target.ContactID, target.TabID, decision,
		target.Running, target.Finishing, target.FinishingFor.Round(time.Second),
		target.Paused, target.AutoPaused, target.ActiveTab,
		target.ItemsSummary, target.QueuedID, idleText, b.InFlightNow(target.ContactID))
	return true
}

// IdleTurnItemKey namespaces budget state to one (contact, head item) pair.
func IdleTurnItemKey(contactID, itemID string) string {
	return contactID + "\x00" + itemID
}

// noteHeadSeen advances the stranding clock for one contact's queue head
// (任务1017 批C). A new or changed head restarts the clock at now; an
// unchanged head returns how long it has held the position. Nil-map safe:
// a zero-value bridge treats the observation as new.
func (b *IdleTurnBridge) noteHeadSeen(contactID, itemID string, now time.Time) time.Duration {
	if b == nil || contactID == "" {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.headSeen == nil {
		b.headSeen = map[string]HeadObservation{}
	}
	if obs, ok := b.headSeen[contactID]; ok && obs.itemID == itemID {
		return now.Sub(obs.since)
	}
	b.headSeen[contactID] = HeadObservation{itemID: itemID, since: now}
	return 0
}

// clearHeadSeen drops one contact's stranding clock (head consumed or moved).
func (b *IdleTurnBridge) clearHeadSeen(contactID string) {
	if b == nil || contactID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.headSeen, contactID)
}

// recordFailedOpening remembers one contact's latest persistent opening
// failure (任务1017 批B) so the sweep can flag the target's later vanishing.
func (b *IdleTurnBridge) recordFailedOpening(contactID, itemID string, at time.Time, runErr error) {
	if b == nil || contactID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastFailed == nil {
		b.lastFailed = map[string]FailedOpening{}
	}
	b.lastFailed[contactID] = FailedOpening{itemID: itemID, at: at, err: runErr}
}

// clearFailedOpening forgets the failure marker once the contact is seen
// again in a sweep pass (presence proves the live list owns it again).
func (b *IdleTurnBridge) clearFailedOpening(contactID string) {
	if b == nil || contactID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.lastFailed, contactID)
}

// snapshotFailedOpenings copies the failure markers so the sweep can walk
// them without holding the bridge lock.
func (b *IdleTurnBridge) snapshotFailedOpenings() map[string]FailedOpening {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.lastFailed) == 0 {
		return nil
	}
	out := make(map[string]FailedOpening, len(b.lastFailed))
	for contactID, failure := range b.lastFailed {
		out[contactID] = failure
	}
	return out
}

// warnTargetVanished emits the rate-limited WARN for a contact that dropped
// out of the sweep's target list while its last opening attempt had failed
// and its item is still the durable queue head — the exact 2026-10-19 17:31
// shape (attempt 1 canceled → contact silent forever, zero skip logs because
// a target outside the list never even reaches the noisy check). The
// acceptance criterion "a failed attempt is followed by a next evaluation
// record within 60s" is what this line guarantees for the vanished case: the
// very next pump tick (4s) produces it when the normal sweep cannot.
func (b *IdleTurnBridge) warnTargetVanished(contactID string, failure FailedOpening, now time.Time) {
	if b == nil {
		return
	}
	b.mu.Lock()
	key := contactID + "\x00" + string(sweepWarnTargetVanished)
	if last, ok := b.sweepLog[key]; ok && now.Sub(last) < IdleTurnSweepLogInterval {
		b.mu.Unlock()
		return
	}
	b.sweepLog[key] = now
	b.mu.Unlock()
	slog.Warn("[idle-turn-sweep] collab target vanished from sweep after opening failure",
		"contact", contactID,
		"item", failure.itemID,
		"failed_at", failure.at.Format("15:04:05.000"),
		"since_failure", now.Sub(failure.at).Round(time.Second),
		"last_error", failure.err,
		"hint", "该 contact 已不在本轮 sweep 目标列表（live+runtime-only+dormant 反查都没接住）；队列消息将无人评估。排查 tab detach/ctrl 丢失/contact 注销路径")
}

// observeIdle records the idle clock for one target: running resets it (and
// the opening budget — a turn proves the session can run again), first idle
// observation starts it.
func (b *IdleTurnBridge) observeIdle(contactID string, running bool, now time.Time) {
	if b == nil || contactID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if running {
		delete(b.idleSince, contactID)
		b.clearContactBudgetLocked(contactID)
		return
	}
	if _, ok := b.idleSince[contactID]; !ok {
		b.idleSince[contactID] = now
	}
}

// clearContactBudgetLocked drops every budget entry belonging to one contact's
// current head (caller holds mu).
func (b *IdleTurnBridge) clearContactBudgetLocked(contactID string) {
	prefix := contactID + "\x00"
	for key := range b.failCounts {
		if len(key) > len(prefix) && key[:len(prefix)] == prefix {
			delete(b.failCounts, key)
		}
	}
	for key := range b.exhausted {
		if len(key) > len(prefix) && key[:len(prefix)] == prefix {
			delete(b.exhausted, key)
		}
	}
}

func (b *IdleTurnBridge) idleFor(contactID string, now time.Time) (time.Duration, bool) {
	if b == nil || contactID == "" {
		return 0, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	since, ok := b.idleSince[contactID]
	if !ok {
		return 0, false
	}
	return now.Sub(since), true
}

func (b *IdleTurnBridge) markInFlight(contactID string) bool {
	if b == nil || contactID == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.inFlight[contactID] {
		return false
	}
	b.inFlight[contactID] = true
	return true
}

func (b *IdleTurnBridge) clearInFlight(contactID string) {
	if b == nil || contactID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.inFlight, contactID)
}

// inFlightNow snapshots the in-flight flag for the 任务796 sweep log line.
func (b *IdleTurnBridge) InFlightNow(contactID string) bool {
	if b == nil || contactID == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.inFlight[contactID]
}

// advanceHead re-keys the budget when a different message becomes the queue
// head: a fresh message always gets a fresh budget, and the old head's spent
// state cannot leak onto it. Returns whether the head is suppressed.
func (b *IdleTurnBridge) advanceHead(contactID, itemID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.headItem[contactID] != itemID {
		b.clearContactBudgetLocked(contactID)
		b.headItem[contactID] = itemID
	}
	return b.exhausted[IdleTurnItemKey(contactID, itemID)]
}

// IdleTurnRaceError classifies the "someone else won" outcomes: the item is
// gone, owned by another admission path, blocked by materialization, or the
// queue got paused again — ErrPaused is the 任务709 edge where a user pause
// lands between the bridge's snapshot and its wake (the atomic store-level
// check let the resume through as a no-op, the claim then answers ErrPaused).
// A queue a human just took over is not a bridge failure and must not burn
// the opening budget.
func IdleTurnRaceError(err error) bool {
	return errors.Is(err, control.ErrTurnRunning) ||
		errors.Is(err, sessioninbox.ErrNotFound) ||
		errors.Is(err, sessioninbox.ErrInvalidState) ||
		errors.Is(err, sessioninbox.ErrPaused)
}

// recordOpeningFailure books one persistent failure against the head item's
// budget. At the 3rd strike the item is suppressed (kept queued — never
// dropped) and the exhaustion sink fires so the sender can see the state.
// 任务1017 批B: every persistent failure is also remembered per contact so
// the sweep can flag the target vanishing right after a failure.
func (b *IdleTurnBridge) recordOpeningFailure(target IdleTurnTargetView, itemID string, runErr error) {
	contactID := target.ContactID
	b.recordFailedOpening(contactID, itemID, time.Now(), runErr)
	b.mu.Lock()
	key := IdleTurnItemKey(contactID, itemID)
	b.failCounts[key]++
	attempts := b.failCounts[key]
	if attempts < IdleTurnMaxAttempts {
		b.mu.Unlock()
		log.Printf("[session-collab] idle-turn bridge: opening attempt %d/%d failed for contact %s item %s: %v",
			attempts, IdleTurnMaxAttempts, contactID, itemID, runErr)
		// 任务1017 批C-D: the intermediate state the sender can query —
		// failed_retrying with the attempt count, overwritten by a later
		// success or by the terminal exhausted receipt at strike 3.
		if hook := target.Retrying; hook != nil {
			hook(contactID, itemID, target.QueuedCollabMsgID, target.QueuedCollabMailTo, target.QueuedSource, attempts, runErr)
		}
		return
	}
	b.exhausted[key] = true
	delete(b.failCounts, key)
	hook := target.Exhausted
	b.mu.Unlock()
	log.Printf("[session-collab] idle-turn bridge: opening budget exhausted after %d attempts for contact %s item %s (msg %s); item stays queued, not dropped; last error: %v",
		IdleTurnMaxAttempts, contactID, itemID, target.QueuedCollabMsgID, runErr)
	if hook != nil {
		hook(contactID, itemID, target.QueuedCollabMsgID, target.QueuedCollabMailTo, target.QueuedSource, IdleTurnMaxAttempts, runErr)
	}
}

// sweepTargets is the bridge pass over one pump tick's flattened targets. It
// tracks the idle clock for every target, then opens at most one turn per
// eligible target. Purity stops at run(): each start goes out on its own
// goroutine because RunInboxTurn is synchronous for the whole turn.
//
// 任务796: every queued target gets a classified, rate-limited observability
// line ([idle-turn-sweep]) stating exactly which gate held it back, and the
// finishing-only leak shape (wedged TurnDone fan-out, 579 family shape 3) is
// healed through the controller seam instead of being skipped silently.
func (b *IdleTurnBridge) SweepTargets(targets []IdleTurnTargetView, now time.Time) {
	// 任务1017 批B: before anything else, check for targets that vanished
	// from this pass right after their opening attempt failed (2026-10-19
	// 17:31 shape: attempt 1 canceled, then zero sweep records ever again).
	// Presence clears the marker; absence past the rate limit says so out
	// loud — the "next evaluation" the acceptance criteria demand even when
	// the live list has already dropped the contact.
	present := make(map[string]bool, len(targets))
	for _, target := range targets {
		if target.ContactID != "" {
			present[target.ContactID] = true
		}
	}
	for contactID, failure := range b.snapshotFailedOpenings() {
		if present[contactID] {
			b.clearFailedOpening(contactID)
			continue
		}
		b.warnTargetVanished(contactID, failure, now)
	}
	for _, target := range targets {
		b.observeIdle(target.ContactID, target.Running, now)
	}
	for _, target := range targets {
		idle, tracked := b.idleFor(target.ContactID, now)
		// 任务1017 批C: the queue-head stranding clock. A user-held pause is
		// a person's will, not a strand — no alarm there. Every other held
		// head (active tab, running, warming, exhausted budget) past the
		// threshold gets one WARN per minute.
		if target.QueuedID != "" && !target.Paused {
			if stuck := b.noteHeadSeen(target.ContactID, target.QueuedID, now); stuck >= IdleTurnHeadStuckWarnTimeout {
				if b.logSweepDecision(target, sweepWarnHeadStuck, idle, tracked, now) {
					slog.Warn("[idle-turn-sweep] inbox queue head stuck past stranding threshold",
						"contact", target.ContactID,
						"tab", target.TabID,
						"item", target.QueuedID,
						"stuck_for", stuck.Round(time.Second),
						"threshold", IdleTurnHeadStuckWarnTimeout,
						"running", target.Running,
						"finishing", target.Finishing,
						"active_tab", target.ActiveTab,
						"items", target.ItemsSummary,
						"hint", "后续消息全部排在这条队首之后；若 attempt 失败与 target 消失成对出现，见 warn:target_vanished_after_failure")
				}
			}
		} else {
			b.clearHeadSeen(target.ContactID)
		}
		// 边界 2：active tab 是用户面前的会话，永不开轮。
		if target.ActiveTab || target.ContactID == "" {
			if target.ContactID != "" && target.QueuedID != "" {
				b.logSweepDecision(target, sweepSkipActiveTab, idle, tracked, now)
			}
			continue
		}
		// 任务796: a wedged TurnDone fan-out keeps RuntimeStatus().Running true
		// (the merge includes finishing), so the target reads as merely busy to
		// every check below and observeIdle never even starts its clock. The
		// unambiguous leak shape is the finishing flag itself held past the
		// threshold (a live FIFO drain re-stamps finishingSince each turn, so
		// an old stamp means no drain is flowing). Heal — reopen the gate —
		// and let the NEXT tick take the normal opening path; the heal never
		// opens a turn itself.
		if target.Finishing && target.FinishingFor >= IdleTurnFinishingStuckTimeout && target.QueuedID != "" && target.Heal != nil {
			healed, stuck := target.Heal()
			if healed {
				b.logSweepDecision(target, sweepHealedFinishing, idle, tracked, now)
				log.Printf("[session-collab] idle-turn bridge: healed finishing-only gate for contact %s (wedged %s ≥ %s, queued item %s re-arms next sweep)",
					target.ContactID, stuck.Round(time.Second), IdleTurnFinishingStuckTimeout, target.QueuedID)
				continue
			}
		}
		// tl1288: the fourth 579-family shape before it lands in skip:running —
		// running=true held by a WEDGED turn body (no finishing window; that is
		// the 796 shape above). The 303 self-heal only runs on the next submit
		// and an unattended target has no submitter, so without this probe the
		// skip holds forever (20261031 01:07: 11+ minutes of skip:running while
		// the tab projected a phantom busy state). The controller-side check
		// re-verifies every precondition (parked/compaction/background jobs/
		// ledger quiet), so a healthy turn — including a long-but-alive
		// foreground tool — is never abandoned here. No queuedID requirement:
		// the phantom projection must clear even when nothing is queued.
		if target.Running && !target.Finishing && target.HealStalledRunning != nil {
			if healed, stuck := target.HealStalledRunning(); healed {
				b.logSweepDecision(target, sweepHealedRunning, idle, tracked, now)
				log.Printf("[session-collab] idle-turn bridge: healed stalled-running target for contact %s (no turn activity for %s, threshold %s; the tab projection re-arms on the next sweep)",
					target.ContactID, stuck.Round(time.Second), IdleTurnRunningStuckTimeout)
				continue
			}
		}
		// 任务709：paused 只指用户显式持有（UserPaused）；自动暂停（重启恢复/
		// 重开遗留）不算——那种队列走下面的唤醒路径，stale 会话的新投递不再
		// 静默搁浅。
		if target.Running || target.Paused || target.QueuedID == "" {
			decision := sweepSkipRunning
			if !target.Running {
				if target.Paused {
					decision = sweepSkipPausedUser
				} else {
					decision = sweepSkipNoHead
				}
			}
			// A genuinely empty inbox is the healthy no-head shape: logging it
			// once a minute per target would be pure noise. Everything else —
			// a queued head held back by running/pause, or stranded items in
			// non-queued states (任务796 H4 shape) — is worth the trace.
			noisy := target.QueuedID != "" || target.ItemsSummary != "" && target.ItemsSummary != "none"
			if noisy {
				b.logSweepDecision(target, decision, idle, tracked, now)
			}
			continue
		}
		if target.Run == nil {
			b.logSweepDecision(target, sweepSkipNoRun, idle, tracked, now)
			continue
		}
		// 任务579：预算用尽的队首不再自动重开（保留队列，等新队首/会话活动
		// 复位预算），否则就是旧的「每 4s 无限重试」。
		if b.advanceHead(target.ContactID, target.QueuedID) {
			b.logSweepDecision(target, sweepSkipBudget, idle, tracked, now)
			continue
		}
		if !tracked || idle < SessionCollabIdleTurnDelay {
			b.logSweepDecision(target, sweepSkipWarming, idle, tracked, now)
			continue
		}
		if !b.markInFlight(target.ContactID) {
			b.logSweepDecision(target, sweepSkipInFlight, idle, tracked, now)
			continue // previous bridge turn still running for this target
		}
		b.logSweepDecision(target, sweepOpened, idle, tracked, now)
		id := target.QueuedID
		contact := target.ContactID
		run := target.Run
		resume := target.Resume
		autoPaused := target.AutoPaused
		safego.Go("sessioncollab.idle-turn", func() {
			defer b.clearInFlight(contact)
			if autoPaused {
				// 任务709：开轮前解除自动暂停。失败按持续性失败计 strike
				//（预算护住，不形成热循环）；用户在快照与唤醒之间恰好暂停的
				// 竞态由 store 层原子判定接住（resume 返回 false，无错）。
				if resume == nil {
					b.recordOpeningFailure(target, id, errors.New("auto-paused target has no resume seam"))
					return
				}
				if err := resume(); err != nil {
					log.Printf("[session-collab] idle-turn bridge: auto-pause resume failed for contact %s item %s: %v", contact, id, err)
					b.recordOpeningFailure(target, id, err)
					return
				}
				log.Printf("[session-collab] idle-turn bridge: cleared automatic inbox pause for contact %s before opening (stale session wake, 709)", contact)
			}
			log.Printf("[session-collab] idle-turn bridge: opening turn for contact %s (inbox item %s, idle %s ≥ N=%s)",
				contact, id, idle.Round(time.Second), SessionCollabIdleTurnDelay)
			err := run(context.Background(), id)
			if err == nil {
				b.clearBudget(contact, id)
				log.Printf("[session-collab] idle-turn bridge: turn completed for contact %s (inbox item %s consumed)", contact, id)
				return
			}
			if IdleTurnRaceError(err) {
				// ErrTurnRunning / ErrInvalidState / ErrNotFound mean another
				// admission path won the race for this item or the turn — the
				// item stays owned by whoever claimed it; not a bridge failure
				// and not a strike against the budget.
				b.clearBudget(contact, id)
				log.Printf("[session-collab] idle-turn bridge: turn for contact %s item %s ended with admission-race error: %v", contact, id, err)
				return
			}
			// tl1311: a no-longer-writable target is repairable, not stranded.
			// The failed run never consumed the item (ClaimItem fires only
			// after admission succeeds), so repairing the write authority here
			// and letting the NEXT sweep pass re-drive the same FIFO head is
			// exactly one re-injection — idempotent by the inbox claim state
			// machine. The repair runs BEFORE the strike: an authority failure
			// is not the target refusing work, it is the target unable to
			// accept it; burning the 579 budget on it would strand the head
			// behind a permanent exhausted receipt even though a remount fixes
			// it. A nil seam or a declined repair (live foreign holder, removed
			// tab) keeps the three-strike semantics unchanged.
			if IsSessionWriteAuthorityError(err) {
				if heal := target.HealWriteAuthority; heal != nil && heal() {
					b.clearBudget(contact, id)
					log.Printf("[session-collab] idle-turn bridge: healed no-longer-writable target %s (write authority remounted; item %s stays queued, next sweep re-opens it)", contact, id)
					return
				}
				b.recordOpeningFailure(target, id, err)
				return
			}
			// 任务579：持续性失败计一次 strike，3 次用尽后封存并上报。
			b.recordOpeningFailure(target, id, err)
		})
	}
}

// SessionCollabIdleTurnDelay is the idle window N of the task-569 bridge. The
// task book prescribes 30-60s; 45s sits in the middle: below it the bridge can
// fire between two of the user's own inputs, above it the silent-deadlock
// relief gets slow. The 4s pump period is the measurement resolution.
// 任务579 补充件：保持写死常量（不做可配），默认值即 45s。
const SessionCollabIdleTurnDelay = 45 * time.Second

// IdleTurnMaxAttempts is the 任务579 opening budget per stuck (contact, item):
// the initial attempt plus this many retries would be unbounded (the old
// behaviour re-opened every 4s tick forever); 3 strikes then the item is
// reported and suppressed until something changes (new head, contact ran).
const IdleTurnMaxAttempts = 3

// IdleTurnFinishingStuckTimeout is the 任务796 finishing-only leak threshold
// the bridge feeds to Controller.HealStuckFinishing. A TurnDone fan-out is a
// milliseconds-long window; when RuntimeStatus reports not-running but the
// finishing flag has held longer than this, the finisher goroutine is wedged
// inside Emit and the admission gate is shut forever (579 family shape 3:
// 20261007 146 min / 20261011 75+ min silent queue stranding). 90s mirrors
// control.FinishingStuckTimeout — twice Task 303's 45s running-stale bound,
// conservative against slow-but-alive fan-outs.
const IdleTurnFinishingStuckTimeout = 90 * time.Second

// IdleTurnRunningStuckTimeout is the tl1288 running-turn quiet threshold the
// bridge hands to Controller.HealStalledRunning: a RUNNING turn that has
// produced nothing for this long on EITHER wedge-probe evidence source (the
// turn event ledger for guarded turns; the sink-wide liveness tracker for the
// synchronous turns that never Begin the ledger — tl1394) has a wedged body —
// no TurnDone will ever arrive, the tab projects a phantom busy state (green
// dot + work counter), and every sweep tick would otherwise read skip:running
// forever. Mirrors control.RunningStallQuietTimeout (10min — deliberately far
// above the 90s fan-out bound: the false-positive cost is abandoning a
// genuinely slow foreground tool, so only silence no honest tool run can
// produce may clear the bar).
const IdleTurnRunningStuckTimeout = 10 * time.Minute

// IdleTurnCancelingStuckTimeout is the tl2094 canceling-held threshold the
// bridge feeds to Controller.HealStuckCanceling: CancelRequested=true while
// running=false and finishing=false — no live turn owns the flag anymore (the
// stop's own completion loop clears it in milliseconds; the 20261208 field
// scene held it for 17.8 minutes and the badge never left "stopping").
// 90s mirrors IdleTurnFinishingStuckTimeout — the flag-only heal has the same
// false-positive cost profile (dropping a cancel that a milliseconds-scale
// loop should have dropped), so the same conservative window applies.
const IdleTurnCancelingStuckTimeout = 90 * time.Second

// IdleTurnSweepLogInterval rate-limits the 任务796 sweep observability line
// per (contact, decision): the pump ticks every 4s and a healthy idle target
// waiting out its 45s window must not produce one log line per tick.
const IdleTurnSweepLogInterval = 60 * time.Second

// IdleTurnHeadStuckWarnTimeout is the 任务1017 批C queue-head stranding alarm
// (2026-10-20 根因定位报告 §四-#5): a queue head that stays the head for this
// long is no longer "waiting out its idle window" (45s) nor a normal turn —
// it is the 579-family stranding shape (failed opening, wedged fan-out, or a
// vanished target), and every later message queues behind it silently. The
// WARN line is rate-limited to once per minute per contact.
const IdleTurnHeadStuckWarnTimeout = 10 * time.Minute

// SweepDecision is the 任务796 classification of what one bridge pass did
// with a queued target. It is the observable answer to "why is this follow-up
// not being consumed" — the 20261011 incident had no such trace and stayed
// unexplained for 75+ minutes.
type SweepDecision string

const (
	sweepOpened          SweepDecision = "opened"
	sweepSkipActiveTab   SweepDecision = "skip:active_tab"
	sweepSkipRunning     SweepDecision = "skip:running"
	sweepHealedFinishing SweepDecision = "healed:finishing_only"
	// tl1288: a wedged RUNNING turn body healed out of the skip:running shape.
	sweepHealedRunning  SweepDecision = "healed:stalled_running"
	sweepSkipPausedUser SweepDecision = "skip:paused_user"
	sweepSkipNoHead     SweepDecision = "skip:no_queued_head"
	sweepSkipBudget     SweepDecision = "skip:budget_exhausted"
	sweepSkipWarming    SweepDecision = "skip:idle_warming"
	sweepSkipInFlight   SweepDecision = "skip:in_flight"
	sweepSkipNoRun      SweepDecision = "skip:no_run_seam"
	// 任务1017 批C: the queue head has held its position past the stranding
	// threshold — the WARN-level "this line is being silently blocked" trace.
	sweepWarnHeadStuck SweepDecision = "warn:head_stuck"
	// 任务1017 批B: a target whose opening attempt just failed is no longer
	// in this pass's target list at all — the 2026-10-19 17:31 shape where
	// the contact went permanently silent. WARN so the next现场 reads the
	// disappearance directly instead of deriving it from absent logs.
	sweepWarnTargetVanished SweepDecision = "warn:target_vanished_after_failure"
)

// clearBudget resets one head item's opening budget (success or lost race).
func (b *IdleTurnBridge) clearBudget(contactID, itemID string) {
	if b == nil || contactID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	key := IdleTurnItemKey(contactID, itemID)
	delete(b.failCounts, key)
	delete(b.exhausted, key)
}

// idleTurnSweepActive is the 守卫④ gate: the bridge and the drain_inbox
// consumption mode (experimental_collab_background_delivery, task 224) are
// mutually exclusive — when drain_inbox owns consumption the pump delivers
// nothing and the bridge must not open turns either. Pure so the exclusion
// stays regression-testable without boot state.
func IdleTurnSweepActive(backgroundDelivery bool) bool {
	return !backgroundDelivery
}

// summarizeInboxItems renders the 任务796 durable-state summary for one
// sweep log line: "state:count" pairs in first-seen order (small inboxes only,
// capped to keep the line bounded), "none" for an empty inbox. It exists so a
// target with no queued head can still be told apart — "queued:1" is the
// healthy wait, "running:1" strands a claim (H4 shape), "uncertain:1" waits
// for human review by design.
func SummarizeInboxItems(items []sessioninbox.InboxItemMeta) string {
	if len(items) == 0 {
		return "none"
	}
	order := make([]string, 0, 4)
	counts := map[string]int{}
	for i, item := range items {
		if i >= 16 {
			break
		}
		state := string(item.State)
		if counts[state] == 0 {
			order = append(order, state)
		}
		counts[state]++
	}
	parts := make([]string, 0, len(order))
	for _, state := range order {
		parts = append(parts, state+":"+strconv.Itoa(counts[state]))
	}
	return strings.Join(parts, ",")
}

// BridgeStrikesForTest 白盒测试缝（tl2011 波C2' 随件：dormant_wake 留根测试的
// failCounts 计数读面；F1 批测试迁入回收）。
func BridgeStrikesForTest(b *IdleTurnBridge) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	strikes := 0
	for _, n := range b.failCounts {
		strikes += n
	}
	return strikes
}

// BridgeLockForTest 暴露 bridge 锁（直查字段面测试用；同上回收义务）。
func BridgeLockForTest(b *IdleTurnBridge) *sync.Mutex { return &b.mu }
