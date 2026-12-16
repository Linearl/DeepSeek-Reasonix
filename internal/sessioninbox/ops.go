package sessioninbox

import (
	"strings"
	"time"
)

// DeleteItem removes metadata first, then the blob (crash may leave orphan).
func (s *Store) DeleteItem(id string) error {
	return s.deleteItem(id, false)
}

// DeletePendingOrAcceptedItem atomically withdraws a queued item or an
// accepted-but-unconsumed steer. A concurrent consumed transition wins by
// making the delete fail with ErrInvalidState.
func (s *Store) DeletePendingOrAcceptedItem(id string) error {
	return s.deleteItem(id, true)
}

func (s *Store) deleteItem(id string, allowAcceptedSteer bool) error {
	if s == nil {
		return ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	meta, ok := s.man.item(id)
	if !ok {
		return ErrNotFound
	}
	if !isPendingState(meta.State) && !(allowAcceptedSteer && meta.State == StateSteerAccepted) {
		return ErrInvalidState
	}
	next := s.man.clone()
	keys := next.idempotencyKeysFor(id)
	next.rememberReceipt(keys, id, Disposition("deleted"), time.Now().UTC())
	removed, _ := next.removeItem(id)
	clearPauseIfEmpty(next)
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.removeBlobLocked(blobNameFor(removed))
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// DiscardPendingItems removes the named, not-yet-admitted items in one
// manifest transaction. Missing IDs are treated as already consumed so a
// frontend may safely cancel from a slightly stale metadata snapshot. Items
// that have crossed the admission boundary are never deleted here.
func (s *Store) DiscardPendingItems(ids []string) error {
	return s.DiscardPendingItemsOwned(ids, "")
}

// DiscardPendingItemsOwned atomically removes pending IDs belonging to source.
// Foreign-source IDs are ignored so one frontend cannot cancel another.
func (s *Store) DiscardPendingItemsOwned(ids []string, source string) error {
	_, err := s.DiscardPendingItemsOwnedMetasResultStrict(ids, source)
	return err
}

// DiscardPendingItemsOwnedResult atomically removes cancellable IDs belonging
// to source and returns exactly the IDs committed as discarded. Items that
// already crossed the durable delivery boundary are ignored instead of making
// a mixed batch fail as a whole.
func (s *Store) DiscardPendingItemsOwnedResult(ids []string, source string) ([]string, error) {
	metas, err := s.discardPendingItemsOwnedMetas(ids, source, false)
	if err != nil {
		return nil, err
	}
	return InboxItemIDs(metas), nil
}

// DiscardPendingItemsOwnedMetasResult is DiscardPendingItemsOwnedResult with
// the full item metadata (tl1747): the cancel observation line needs each
// discarded item's CollabMailTo / Source coordinates, which bare IDs cannot
// carry. The removal semantics are identical.
func (s *Store) DiscardPendingItemsOwnedMetasResult(ids []string, source string) ([]InboxItemMeta, error) {
	return s.discardPendingItemsOwnedMetas(ids, source, false)
}

// DiscardPendingItemsOwnedMetasResultStrict is the strict-mode variant used by
// DiscardPendingItemsOwned (any non-cancellable selected item fails the whole
// batch). It exists so the exported wrapper keeps its error-only contract.
func (s *Store) DiscardPendingItemsOwnedMetasResultStrict(ids []string, source string) ([]InboxItemMeta, error) {
	return s.discardPendingItemsOwnedMetas(ids, source, true)
}

// InboxItemIDs projects item metadata onto the bare-ID contract.
func InboxItemIDs(metas []InboxItemMeta) []string {
	out := make([]string, 0, len(metas))
	for _, item := range metas {
		out = append(out, item.ID)
	}
	return out
}

func (s *Store) discardPendingItemsOwnedMetas(ids []string, source string, strict bool) ([]InboxItemMeta, error) {
	if s == nil {
		return nil, ErrClosed
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			wanted[id] = struct{}{}
		}
	}
	if len(wanted) == 0 {
		return []InboxItemMeta{}, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return nil, err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return nil, err
	}
	for _, item := range s.man.Items {
		if _, ok := wanted[item.ID]; !ok {
			continue
		}
		if source != "" && item.Source != source {
			continue
		}
		switch item.State {
		case StateQueued, StateBlocked, StateUncertain:
		case StateSteerAccepted:
			if strict {
				return nil, ErrInvalidState
			}
		case StateRunning, StateSteerConsumed:
			if strict {
				return nil, ErrInvalidState
			}
		default:
			return nil, ErrInvalidState
		}
	}

	next := s.man.clone()
	removed := make([]InboxItemMeta, 0, len(wanted))
	kept := next.Items[:0]
	for _, item := range next.Items {
		_, selected := wanted[item.ID]
		owned := source == "" || item.Source == source
		cancellable := item.State == StateQueued || item.State == StateBlocked || item.State == StateUncertain || item.State == StateSteerAccepted
		if selected && owned && cancellable {
			removed = append(removed, item)
			continue
		}
		kept = append(kept, item)
	}
	if len(removed) == 0 {
		return []InboxItemMeta{}, nil
	}
	next.Items = kept
	now := time.Now().UTC()
	for _, item := range removed {
		keys := next.idempotencyKeysFor(item.ID)
		next.rememberReceipt(keys, item.ID, Disposition("discarded"), now)
		for _, key := range keys {
			delete(next.Idempotency, key)
			delete(next.IdempotencyHashes, key)
		}
	}
	clearPauseIfEmpty(next)
	if err := s.commitManifestLocked(next); err != nil {
		return nil, err
	}
	for _, item := range removed {
		s.removeBlobLocked(blobNameFor(item))
	}
	s.notifyLocked(s.snapshotLocked())
	return removed, nil
}

// MoveItem reorders the queue. toIndex is 0-based; values past the end append.
func (s *Store) MoveItem(id string, toIndex int) error {
	if s == nil {
		return ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	next := s.man.clone()
	from := next.indexOf(id)
	if from < 0 {
		return ErrNotFound
	}
	if !isPendingState(next.Items[from].State) {
		return ErrInvalidState
	}
	if toIndex < 0 {
		toIndex = 0
	}
	if toIndex >= len(next.Items) {
		toIndex = len(next.Items) - 1
	}
	if from == toIndex {
		return nil
	}
	it := next.Items[from]
	next.Items = append(next.Items[:from], next.Items[from+1:]...)
	if toIndex > len(next.Items) {
		toIndex = len(next.Items)
	}
	next.Items = append(next.Items[:toIndex], append([]InboxItemMeta{it}, next.Items[toIndex:]...)...)
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// SetPaused toggles the recovery/inspection pause flag.
//
// 任务709: this is the AUTOMATIC pause entry — crash recovery, reopen with
// backlog (PauseIfPending), blocked references, transcript trouble all land
// here and never mark the pause as user-held. Only SetUserPaused records a
// human decision.
func (s *Store) SetPaused(paused bool) error {
	if s == nil {
		return ErrClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	if s.man.Paused == paused {
		return nil
	}
	next := s.man.clone()
	next.Paused = paused
	if !paused {
		next.Recovered = false
		next.RecoveredN = 0
	}
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// SetUserPaused is the explicit human pause/resume entry (desktop queue
// panel, /queue command, bot & serve endpoints — everything that funnels
// through Controller.SetInboxPaused). 任务709: the provenance bit is what lets
// the desktop idle-turn bridge tell "user holds this queue" apart from the
// automatic pauses a restart/reopen leaves behind — the latter must not hold
// freshly delivered collab work hostage.
func (s *Store) SetUserPaused(paused bool) error {
	if s == nil {
		return ErrClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	if s.man.Paused == paused && s.man.UserPaused == paused {
		return nil
	}
	next := s.man.clone()
	next.Paused = paused
	next.UserPaused = paused
	if !paused {
		next.Recovered = false
		next.RecoveredN = 0
	}
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// ResumeAutoPause clears a pause that no human set (recovery, reopen backlog,
// error guards) and reports whether it did. A user-held pause is untouchable:
// 暂停是用户意志，系统侧（空闲开轮桥等）不越。任务709: the check and the
// commit share the manifest lock, so a user pausing between the bridge's
// snapshot and its wake cannot be overridden.
func (s *Store) ResumeAutoPause() (bool, error) {
	if s == nil {
		return false, ErrClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return false, err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return false, err
	}
	if !s.man.Paused || s.man.UserPaused {
		return false, nil
	}
	next := s.man.clone()
	next.Paused = false
	next.Recovered = false
	next.RecoveredN = 0
	if err := s.commitManifestLocked(next); err != nil {
		return false, err
	}
	s.notifyLocked(s.snapshotLocked())
	return true, nil
}

// PauseIfPending pauses dispatch only when the inbox still contains work.
func (s *Store) PauseIfPending() error {
	if s == nil {
		return ErrClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	if len(s.man.Items) == 0 || s.man.Paused {
		return nil
	}
	next := s.man.clone()
	next.Paused = true
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// SetState transitions one item's durable state.
func (s *Store) SetState(id string, state InboxState, blockReason string) error {
	if s == nil {
		return ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	next := s.man.clone()
	i := next.indexOf(id)
	if i < 0 {
		return ErrNotFound
	}
	next.Items[i].State = state
	next.Items[i].BlockReason = blockReason
	next.Items[i].UpdatedAt = time.Now().UTC()
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// MarkSteerConsumed is the durable steer delivery boundary. A loader must
// commit this transition before returning the instruction to the agent. If a
// commit this transition before returning the instruction to the agent. If a
// concurrent cancellation removed the accepted item first, the loader fails
// closed and the instruction is not applied.
func (s *Store) MarkSteerConsumed(id string) error {
	return s.transitionAcceptedSteer(id, StateSteerConsumed, "", true)
}

// MarkAcceptedSteerUncertain preserves an accepted steer that left the agent
// queue without being applied. It refuses to overwrite a consumed item.
func (s *Store) MarkAcceptedSteerUncertain(id, reason string) error {
	return s.transitionAcceptedSteer(id, StateUncertain, reason, false)
}

func (s *Store) transitionAcceptedSteer(id string, target InboxState, blockReason string, consumedIdempotent bool) error {
	if s == nil {
		return ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	next := s.man.clone()
	i := next.indexOf(id)
	if i < 0 {
		return ErrNotFound
	}
	if consumedIdempotent && next.Items[i].State == StateSteerConsumed {
		return nil
	}
	if next.Items[i].State != StateSteerAccepted {
		return ErrInvalidState
	}
	next.Items[i].State = target
	next.Items[i].BlockReason = blockReason
	// tl2260: accepted = delivered (admitted, not yet injected — the 589b
	// window); consumed = the loader's durable hand-off boundary.
	if target == StateSteerConsumed {
		next.Items[i].Delivery = DeliveryConsumed
	} else {
		next.Items[i].Delivery = DeliveryDelivered
	}
	next.Items[i].UpdatedAt = time.Now().UTC()
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// ClaimItem atomically transitions one queued item to running. It is the
// durable admission boundary for both asynchronous and synchronous frontends.
func (s *Store) ClaimItem(id string) error {
	if s == nil {
		return ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	if s.man.Paused {
		return ErrPaused
	}
	next := s.man.clone()
	i := next.indexOf(id)
	if i < 0 {
		return ErrNotFound
	}
	if next.Items[i].State != StateQueued {
		return ErrInvalidState
	}
	next.Items[i].State = StateRunning
	next.Items[i].BlockReason = ""
	// tl2260: durable admission = delivered. The stamp rides the same commit
	// as the state so the delivery chain never lags the lifecycle it mirrors.
	next.Items[i].Delivery = DeliveryDelivered
	next.Items[i].UpdatedAt = time.Now().UTC()
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// ConvertIntent changes followup ↔ steer while keeping the item queued.
func (s *Store) ConvertIntent(id string, intent InboxIntent) error {
	if s == nil {
		return ErrClosed
	}
	if intent != IntentSteer {
		intent = IntentFollowup
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	next := s.man.clone()
	i := next.indexOf(id)
	if i < 0 {
		return ErrNotFound
	}
	if !isPendingState(next.Items[i].State) {
		return ErrInvalidState
	}
	next.Items[i].Intent = intent
	next.Items[i].UpdatedAt = time.Now().UTC()
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// AckDequeue removes a running/consumed item after durable transcript commit.
func (s *Store) AckDequeue(id string) error {
	if s == nil {
		return ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	next := s.man.clone()
	keys := next.idempotencyKeysFor(id)
	next.rememberReceipt(keys, id, Disposition("acknowledged"), time.Now().UTC())
	removed, ok := next.removeItem(id)
	if !ok {
		return ErrNotFound
	}
	switch removed.State {
	case StateRunning, StateSteerAccepted, StateSteerConsumed:
	default:
		return ErrInvalidState
	}
	clearPauseIfEmpty(next)
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.removeBlobLocked(blobNameFor(removed))
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// RetryItem resets uncertain/blocked items to queued.
func (s *Store) RetryItem(id string) error {
	if s == nil {
		return ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return err
	}
	next := s.man.clone()
	i := next.indexOf(id)
	if i < 0 {
		return ErrNotFound
	}
	switch next.Items[i].State {
	case StateUncertain, StateBlocked:
		next.Items[i].State = StateQueued
		next.Items[i].BlockReason = ""
		// tl2260: a retry is the user's explicit decision to re-run the row —
		// reset the delivery chain with it. Leaving a consumed stamp behind
		// would let the next reconcile sweep drop the very work the user just
		// resurrected.
		next.Items[i].Delivery = DeliveryQueued
		next.Items[i].UpdatedAt = time.Now().UTC()
	default:
		return ErrInvalidState
	}
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// NextQueued returns the first FIFO queued follow-up (or rejected steer kept as
// follow-up) when the inbox is not paused.
func (s *Store) NextQueued() (InboxItemMeta, bool) {
	if s == nil {
		return InboxItemMeta{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if release, err := s.beginDiskTransactionLocked(); err == nil {
		release()
	}
	if s.man == nil || s.man.Paused || s.readonly {
		return InboxItemMeta{}, false
	}
	items := queuedDispatchItemsLocked(s.man)
	if len(items) == 0 {
		return InboxItemMeta{}, false
	}
	return items[0], true
}

// QueuedDispatchItems returns every dispatchable queued item in the same
// order NextQueued would admit them: queued follow-ups first (manifest FIFO),
// then any other queued intent (steers the user wants as turns). Task 221's
// drain-time merge reads this list to pick a merge group; it never reorders
// admission on its own.
func (s *Store) QueuedDispatchItems() []InboxItemMeta {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if release, err := s.beginDiskTransactionLocked(); err == nil {
		release()
	}
	if s.man == nil || s.man.Paused || s.readonly {
		return nil
	}
	return queuedDispatchItemsLocked(s.man)
}

func queuedDispatchItemsLocked(man *manifest) []InboxItemMeta {
	if man == nil {
		return nil
	}
	var followups, others []InboxItemMeta
	for _, it := range man.Items {
		if it.State != StateQueued {
			continue
		}
		// Rejected steers that remain intent=steer but queued are still follow-ups
		// for the dispatcher after ConvertIntent; only followup intent is admitted.
		if it.Intent == IntentFollowup {
			followups = append(followups, it)
		} else {
			others = append(others, it)
		}
	}
	return append(followups, others...)
}

// Pause marks paused=true without requiring a mutation check beyond schema.
func (s *Store) ForcePause(reasonRecovered bool, n int) error {
	if s == nil {
		return ErrClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	defer release()
	if s.closed || s.readonly {
		if s.readonly {
			return nil
		}
		return ErrClosed
	}
	next := s.man.clone()
	next.Paused = true
	if reasonRecovered {
		next.Recovered = true
		if n > 0 {
			next.RecoveredN = n
		}
	}
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

func clearPauseIfEmpty(m *manifest) {
	if m == nil || len(m.Items) > 0 {
		return
	}
	m.Paused = false
	m.UserPaused = false
	m.Recovered = false
	m.RecoveredN = 0
}

func isPendingState(state InboxState) bool {
	switch state {
	case StateQueued, StateBlocked, StateUncertain:
		return true
	default:
		return false
	}
}
