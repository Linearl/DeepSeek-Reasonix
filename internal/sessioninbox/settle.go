package sessioninbox

import (
	"log/slog"
	"strings"
	"time"
)

// SettleAppliedResidue drops Uncertain rows whose body matches an
// already-applied instruction receipt (P15).
//
// Older recovery passes rewrote orphaned in-flight items to Uncertain without
// consulting any application record, so guidance that had long been applied
// kept replaying onto the shelf as "pending" after every restart. The session
// transcript is the durable application receipt for desktop-source rows (they
// carry no collab mailbox cursor): the caller — the Controller, once per store
// open — matches candidate bodies against the steer texts actually injected
// there. The matcher receives the row's meta alongside its body so hosts can
// match on the authoritative item id first (task 543: a merged receipt stamps
// every member id in its segment headers) and fall back to text comparison.
//
// Only Uncertain rows qualify. Queued rows are live user intent (the user may
// deliberately repeat a finished instruction) and Blocked rows carry their own
// review reason, so both stay user-decided. A body that cannot be read is kept
// too: an unreadable row is never auto-dropped.
//
// Uncertain rows the matcher does not recognise are kept and counted: task 543
// logs them (count + sample ids) instead of letting them slip through
// silently, which is how merged-consumed residue hid before the matcher
// understood merged receipts.
//
// The drop mirrors the settled-residue path: idempotency keys and receipts for
// dropped rows are cleared so re-sending the same instruction later enqueues a
// fresh item instead of deduplicating onto a deleted one.
func (s *Store) SettleAppliedResidue(match func(meta InboxItemMeta, env PromptEnvelope) bool) (int, error) {
	if s == nil {
		return 0, ErrClosed
	}
	if match == nil {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return 0, err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return 0, err
	}
	next := s.man.clone()
	kept := next.Items[:0]
	var removed []InboxItemMeta
	var unmatched []string           // uncertain rows kept without an applied-steer match
	var droppedIDs map[string]string // idempotency key -> itemID (settle deletions)
	for _, item := range next.Items {
		if item.State != StateUncertain {
			kept = append(kept, item)
			continue
		}
		env, readErr := s.readBlobLocked(blobNameFor(item), item.Checksum)
		if readErr != nil || !match(item, env) {
			if readErr == nil {
				unmatched = append(unmatched, item.ID)
			}
			kept = append(kept, item)
			continue
		}
		removed = append(removed, item)
		if item.Idempotency != "" {
			if droppedIDs == nil {
				droppedIDs = map[string]string{}
			}
			droppedIDs[item.Idempotency] = item.ID
		}
	}
	if len(unmatched) > 0 {
		slog.Info("sessioninbox: uncertain residue kept without an applied-steer match",
			"count", len(unmatched), "sampleIDs", boundedSamples(unmatched, 3))
	}
	if len(removed) == 0 {
		return 0, nil
	}
	next.Items = kept
	for key, itemID := range droppedIDs {
		if id, ok := next.Idempotency[key]; ok && id == itemID {
			delete(next.Idempotency, key)
			delete(next.IdempotencyHashes, key)
		}
		delete(next.Receipts, key)
	}
	clearPauseIfEmpty(next)
	if err := s.commitManifestLocked(next); err != nil {
		return 0, err
	}
	for _, item := range removed {
		s.removeBlobLocked(blobNameFor(item))
	}
	s.notifyLocked(s.snapshotLocked())
	return len(removed), nil
}

// boundedSamples caps a sample id list for log lines so a large backlog cannot
// bloat one entry.
func boundedSamples(ids []string, n int) []string {
	if len(ids) > n {
		return append([]string(nil), ids[:n]...)
	}
	return ids
}

// SettleConsumedGuidanceResidue drops StateSteerConsumed rows whose bodies
// still sit on the session transcript — the durable injection receipt. This
// is the 任务1004 in-process sweep: MarkSteerConsumed is the delivery boundary
// the loader commits *before* the instruction reaches the agent, so the row
// itself is already application evidence; the transcript match only adds the
// confirmation that the same text was recorded by the session that will keep
// running.
//
// Face it fixes: a stalled run is abandoned by a Cancel in the same process
// (the 1008 stop/recover flow), so no store reopen and no roster restore point
// ever runs. The previous recovery drop (P15) only fires from RecoverOrphaned-
// InFlightOwnedBy on open/rebind, and the 840/1004 planned-restart sweep only
// fires from the roster chain — the consumed copies just sat in the manifest
// until some later restart finally dropped them. Worse, until then a
// re-injection (turn-end flush, retry) could find the row still present and
// re-apply the same guidance twice.
//
// The sweep is safe on rows that have not crossed the delivery boundary: a
// queued follow-up may legitimately repeat a finished instruction (the user
// meant to send it again), and an uncertain park keeps its review face. Only
// StateSteerConsumed rows qualify, and only when the matcher vouches for their
// body — the caller passes the same transcript matcher P15 uses. Idempotency
// keys and receipts travel with the row (the settled-deletion shape shared by
// the other two settle passes).
func (s *Store) SettleConsumedGuidanceResidue(match func(meta InboxItemMeta, env PromptEnvelope) bool) (int, error) {
	if s == nil {
		return 0, ErrClosed
	}
	if match == nil {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return 0, err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return 0, err
	}
	next := s.man.clone()
	kept := next.Items[:0]
	var removed []InboxItemMeta
	var unmatched []string           // consumed rows kept without a transcript receipt
	var droppedIDs map[string]string // idempotency key -> itemID (settle deletions)
	for _, item := range next.Items {
		if item.State != StateSteerConsumed {
			kept = append(kept, item)
			continue
		}
		env, readErr := s.readBlobLocked(blobNameFor(item), item.Checksum)
		if readErr != nil || !match(item, env) {
			if readErr == nil {
				unmatched = append(unmatched, item.ID)
			}
			kept = append(kept, item)
			continue
		}
		removed = append(removed, item)
		if item.Idempotency != "" {
			if droppedIDs == nil {
				droppedIDs = map[string]string{}
			}
			droppedIDs[item.Idempotency] = item.ID
		}
	}
	if len(unmatched) > 0 {
		slog.Info("sessioninbox: consumed residue kept without a transcript receipt",
			"count", len(unmatched), "sampleIDs", boundedSamples(unmatched, 3))
	}
	if len(removed) == 0 {
		return 0, nil
	}
	next.Items = kept
	for key, itemID := range droppedIDs {
		if id, ok := next.Idempotency[key]; ok && id == itemID {
			delete(next.Idempotency, key)
			delete(next.IdempotencyHashes, key)
		}
		delete(next.Receipts, key)
	}
	clearPauseIfEmpty(next)
	if err := s.commitManifestLocked(next); err != nil {
		return 0, err
	}
	for _, item := range removed {
		s.removeBlobLocked(blobNameFor(item))
	}
	s.notifyLocked(s.snapshotLocked())
	return len(removed), nil
}

// SettlePlannedRestartResidue drops the admission-proven review parks whose
// source mail carries a settled delivery receipt (任务840: the planned-restart
// read confirmation).
//
// Face it fixes: an unattended update restart kills the consuming process
// mid-turn, recovery rewrites the orphaned rows to Uncertain (RestartOrphan /
// SteerUnapplied), and neither settle pass can clear them — the transcript
// matcher has no steer receipt for them, and RecoverOrphanedInFlightOwnedBy's
// settled drop skips both parks by design (585/641/589b: no injection
// evidence). The rows then replay onto the shelf with a retry button even
// though their content was consumed before the restart (实测 2026-10-13: three
// consumed guidance messages back as pending after the 24.1 unattended update).
//
// The missing evidence is supplied by the CALLER, not the row: this method is
// only invoked from the task-254 roster consumption point, where the roster
// entry proves THIS restart was planned by the update chain (the same
// planned-vs-crash distinction task 435 drew for the fence), and the
// delivered callback is the task-570 delivery receipt / recipient cursor —
// the collab mail's durable read confirmation, written at delivery time and
// immune to the restart window. Admission is proven by the parked reasons
// themselves: both are only ever written for rows that were already admitted
// into a turn of the PREVIOUS process.
//
// Safety net against a wrong drop: a truly unconsumed collab row is re-delivered
// by the pump, which dedupes onto a fresh row via the idempotency key — an
// at-least-once contract, never silent loss.
//
// BlockReasonTranscriptNotDurable stays untouched (its content did not reach
// the transcript, so the review park is the honest face), and so does every
// Queued/Blocked row and every row the callback cannot vouch for. The drop
// mirrors SettleAppliedResidue: idempotency keys and receipts travel with the
// row.
//
// 任务1004（1008 复发新形态）：停摆期积压的 steer 在恢复后其 durable 副本可能
// 已越过 MarkSteerConsumed 交付边界（StateSteerConsumed），但既没有 park 原因
// 也不是 Uncertain —— 既躲过 840 settle（只匹配 Uncertain+两 park 原因），又
// 在下一次进程重启的 loadOrInit 里被有意跳过（P15 注释：留给
// RecoverOrphanedInFlightOwnedBy 当 applied residue 丢弃，但那个 drop 只在
// store open/rebind 时跑，1008 现场恢复路径不经过 store 重开，副本就留在
// shelf 上重入显示）。本方法补上第三种形态：StateSteerConsumed 且交付已结算
// 的行，在计划内恢复/清扫点直接丢弃——交付回执本身即应用证据（MarkSteerConsumed
// 在指令交给 agent 之前落盘，与 589b 的"accept ≠ injection"论证无关：consume
// 已经是 injection 之后的边界）。StateSteerConsumed 不检查 BlockReason（该
// 状态本身即 admission-proven 的已消费形态，无 park 原因可查）。
func (s *Store) SettlePlannedRestartResidue(delivered func(InboxItemMeta) bool) (int, error) {
	if s == nil {
		return 0, ErrClosed
	}
	if delivered == nil {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return 0, err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return 0, err
	}
	next := s.man.clone()
	kept := next.Items[:0]
	var removed []InboxItemMeta
	var droppedIDs map[string]string // idempotency key -> itemID (settle deletions)
	for _, item := range next.Items {
		// 任务1004: StateSteerConsumed 已越过 durable 交付边界（应用证据由
		// 消费本身提供），交付回执确认来源消息已送达即可丢弃——无需 park
		// 原因。其余状态维持 840 原判据（Uncertain + 两 park 原因）。
		if item.State != StateSteerConsumed &&
			(item.State != StateUncertain ||
				(item.BlockReason != BlockReasonRestartOrphan && item.BlockReason != BlockReasonSteerUnapplied)) {
			kept = append(kept, item)
			continue
		}
		if !delivered(item) {
			kept = append(kept, item)
			continue
		}
		removed = append(removed, item)
		if item.Idempotency != "" {
			if droppedIDs == nil {
				droppedIDs = map[string]string{}
			}
			droppedIDs[item.Idempotency] = item.ID
		}
	}
	if len(removed) == 0 {
		return 0, nil
	}
	next.Items = kept
	for key, itemID := range droppedIDs {
		if id, ok := next.Idempotency[key]; ok && id == itemID {
			delete(next.Idempotency, key)
			delete(next.IdempotencyHashes, key)
		}
		delete(next.Receipts, key)
	}
	clearPauseIfEmpty(next)
	if err := s.commitManifestLocked(next); err != nil {
		return 0, err
	}
	for _, item := range removed {
		s.removeBlobLocked(blobNameFor(item))
	}
	s.notifyLocked(s.snapshotLocked())
	return len(removed), nil
}

// dropRowsForSettle is the shared settled-deletion shape of every settle pass:
// idempotency keys and receipts travel with the dropped rows so a re-send of
// the same instruction later enqueues a fresh item instead of deduplicating
// onto a deleted one. Caller has already built next/kept/removed and checked
// that removed is non-empty.
func (s *Store) dropRowsForSettle(next *manifest, kept []InboxItemMeta, removed []InboxItemMeta) error {
	droppedIDs := make(map[string]string, len(removed))
	for _, item := range removed {
		if item.Idempotency != "" {
			droppedIDs[item.Idempotency] = item.ID
		}
	}
	next.Items = kept
	for key, itemID := range droppedIDs {
		if id, ok := next.Idempotency[key]; ok && id == itemID {
			delete(next.Idempotency, key)
			delete(next.IdempotencyHashes, key)
		}
		delete(next.Receipts, key)
	}
	clearPauseIfEmpty(next)
	if err := s.commitManifestLocked(next); err != nil {
		return err
	}
	for _, item := range removed {
		s.removeBlobLocked(blobNameFor(item))
	}
	s.notifyLocked(s.snapshotLocked())
	return nil
}

// MarkDeliveryConsumed (tl2260) stamps the durable consume boundary onto the
// named ids and settles the parked rows among them BY ID.
//
// The caller is the injection side: the turn-done boundary after the transcript
// snapshot became durable (follow-ups, where the ids are the running set and
// mergedFrom names every member folded into a merged carrier), and the steer
// loader right after MarkSteerConsumed (where the ids are the folded members).
// Both call sites OWN the evidence: an id listed here provably had its content
// reach the transcript — the carrier's merged body verbatim includes every
// member's segment. That is the O(1) answer to tl543: one settle call for a
// merged ×N construction retires every member by id, no text matching, no
// granularity mismatch.
//
// Per id:
//   - a surviving row is stamped Delivery=consumed. For in-flight states
//     (running / steer_accepted / steer_consumed) the stamp is all that
//     happens — their own ack or recovery paths finish them (the stamp→ack
//     crash window leaves a row whose consumed stamp the next reconcile sweep
//     settles by id).
//   - a PARKED row (queued / blocked / uncertain) is settled in the same
//     commit: stamped settled-and-removed. Its content already rode a consumed
//     carrier, so keeping it would re-dispatch an applied instruction. This is
//     the merge crash-window face: a member whose delete failed at merge time
//     parks blocked("merged into …") and must not replay after the carrier was
//     consumed.
//   - an unknown id is a no-op (the row was already removed — the normal face
//     of members deleted at merge time).
//
// Returns the rows it settled (stamped + removed), in no particular order.
func (s *Store) MarkDeliveryConsumed(ids []string) ([]InboxItemMeta, error) {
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
		return nil, nil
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
	next := s.man.clone()
	now := time.Now().UTC()
	var settled []InboxItemMeta
	kept := next.Items[:0]
	stamped := false
	for _, item := range next.Items {
		if _, hit := wanted[item.ID]; !hit {
			kept = append(kept, item)
			continue
		}
		switch item.State {
		case StateQueued, StateBlocked, StateUncertain:
			// Parked duplicate of consumed content: settled-and-removed by id.
			item.Delivery = DeliverySettled
			item.UpdatedAt = now
			settled = append(settled, item)
		default:
			// In-flight: stamp only; the ack/recovery path owns the removal.
			item.Delivery = DeliveryConsumed
			item.UpdatedAt = now
			stamped = true
			kept = append(kept, item)
		}
	}
	if len(settled) == 0 && !stamped {
		return nil, nil
	}
	if err := s.dropRowsForSettle(next, kept, settled); err != nil {
		return nil, err
	}
	return settled, nil
}

// SettleConsumedByDelivery (tl2260) is the id-keyed reconcile sweep: every
// surviving row whose durable delivery stamp proves application (consumed or
// settled) is dropped with no blob read and no text matching. This is the
// structural replacement for the residueMatcher's content comparison on rows
// carrying the field; legacy rows (empty stamp) are untouched here and keep
// going through the matcher (消费侧兼容: reading supports both shapes).
//
// Rows whose own settlement paths are stronger or contract-bound stay:
//   - running / steer_accepted: mid-admission — a running row with a fresh
//     consumed stamp sits in the stamp→ack window and its own ack finishes
//     it; a steer_accepted row cannot carry consumed at all.
//   - StateSteerConsumed: two existing paths already own it — the restart
//     recovery drops it unconditionally (P15), and the in-process sweeps
//     drop it only with an injection receipt (任务1004's keep-half for
//     receipt-less copies). This sweep must not add a third, stronger
//     settlement path that would break that contract.
func (s *Store) SettleConsumedByDelivery() ([]InboxItemMeta, error) {
	if s == nil {
		return nil, ErrClosed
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
	next := s.man.clone()
	var removed []InboxItemMeta
	kept := next.Items[:0]
	for _, item := range next.Items {
		if item.Delivery == DeliveryConsumed || item.Delivery == DeliverySettled {
			switch item.State {
			case StateRunning, StateSteerAccepted, StateSteerConsumed:
				kept = append(kept, item)
				continue
			}
			removed = append(removed, item)
			continue
		}
		kept = append(kept, item)
	}
	if len(removed) == 0 {
		return nil, nil
	}
	if err := s.dropRowsForSettle(next, kept, removed); err != nil {
		return nil, err
	}
	return removed, nil
}
