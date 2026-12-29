package sessioninbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/internal/filelock"
	"reasonix/internal/store"
)

const (
	manifestName     = "manifest.json"
	blobsDirName     = "blobs"
	quarantineName   = "quarantine"
	blobSuffix       = ".json"
	diskLockName     = "transaction.lock"
	diskLockWait     = 5 * time.Second
	maxManifestBytes = 8 << 20
)

// Store is the transactional durable inbox for one session path.
// Disk I/O runs under store.mu only; callers must not hold Controller locks.
type Store struct {
	mu       sync.Mutex
	dir      string
	session  string // session transcript path
	runID    string
	limits   Limits
	man      *manifest
	readonly bool
	closed   bool
	// listeners receive revision bumps after durable commits (non-blocking).
	listeners []func(InboxSnapshot)
}

// Open binds a Store to the session's inbox directory. The directory is created
// for its transaction lock; body blobs remain lazy. Cross-process recovery
// marks uncertain items and pauses.
func Open(sessionPath string, limits Limits) (*Store, error) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return nil, fmt.Errorf("sessioninbox: empty session path")
	}
	dir := store.SessionInboxDir(sessionPath)
	s := &Store{
		dir:     dir,
		session: sessionPath,
		runID:   ProcessRunID(),
		limits:  limits.withDefaults(),
		man:     emptyManifest(ProcessRunID()),
	}
	if err := s.loadOrInit(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir returns the on-disk inbox directory.
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dir
}

// SessionPath returns the bound session transcript path.
func (s *Store) SessionPath() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}

// Rebind moves the store to a new session path without copying future work
// (used after rename migration that already relocated the directory).
func (s *Store) Rebind(sessionPath string) error {
	if s == nil {
		return ErrClosed
	}
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return fmt.Errorf("sessioninbox: empty session path")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	s.session = sessionPath
	s.dir = store.SessionInboxDir(sessionPath)
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	release()
	return nil
}

// Close seals the store. Further mutations fail with ErrClosed.
func (s *Store) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

// OnChange registers a non-blocking snapshot listener.
func (s *Store) OnChange(fn func(InboxSnapshot)) {
	if s == nil || fn == nil {
		return
	}
	s.mu.Lock()
	s.listeners = append(s.listeners, fn)
	s.mu.Unlock()
}

func (s *Store) loadOrInit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return err
	}
	release()
	return nil
}

// beginDiskTransactionLocked serializes every manifest read/modify/write with
// other Store instances and processes, then refreshes the in-memory snapshot.
// The caller must hold s.mu and call the returned release function.
func (s *Store) beginDiskTransactionLocked() (func(), error) {
	if err := ensurePrivateDir(s.dir); err != nil {
		return nil, fmt.Errorf("sessioninbox: create inbox directory: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), diskLockWait)
	defer cancel()
	release, err := filelock.Acquire(ctx, filepath.Join(s.dir, diskLockName))
	if err != nil {
		return nil, fmt.Errorf("sessioninbox: acquire disk lock: %w", err)
	}
	if err := s.loadOrInitLocked(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (s *Store) loadOrInitLocked() error {
	path := filepath.Join(s.dir, manifestName)
	data, err := readRegularFile(path, maxManifestBytes)
	if errors.Is(err, os.ErrNotExist) {
		s.man = emptyManifest(s.runID)
		s.readonly = false
		return nil
	}
	if err != nil {
		return fmt.Errorf("sessioninbox: read manifest: %w", err)
	}
	man, err := decodeManifest(data)
	if err != nil {
		// Corrupt manifest → quarantine, salvage orphan blobs as uncertain
		// items, pause for user inspection. Never present "0 recovered".
		_ = s.quarantineFileLocked(path, "manifest-corrupt")
		salvaged := s.salvageOrphanBlobsLocked()
		s.man = emptyManifest(s.runID)
		s.man.Paused = true
		s.man.Recovered = true
		s.man.RecoveredN = len(salvaged)
		s.man.Items = salvaged
		// 任务1094缺陷C：观测补强——manifest_corrupt 触发点单独可检索。
		s.logRecoveryEmit(RecoveryTriggerManifestCorrupt, "", len(salvaged), salvaged)
		return s.commitManifestLocked(s.man)
	}
	if man.SchemaVersion > SchemaVersion {
		s.man = man
		s.readonly = true
		s.man.Paused = true
		// 任务1094缺陷C：观测补强——schema_upgrade 触发点单独可检索。
		s.logRecoveryEmit(RecoveryTriggerSchemaUpgrade, man.RunID, 0, man.Items)
		return nil
	}
	migrated := man.SchemaVersion < SchemaVersion
	if migrated {
		for key, id := range man.Idempotency {
			if man.IdempotencyHashes[key] != "" {
				continue
			}
			meta, ok := man.item(id)
			if !ok {
				return fmt.Errorf("sessioninbox: migrate idempotency target: %w", ErrNotFound)
			}
			env, err := s.readBlobLocked(blobNameFor(meta), meta.Checksum)
			if err != nil {
				return fmt.Errorf("sessioninbox: migrate idempotency body: %w", err)
			}
			hash, err := idempotencyRequestHash(env)
			if err != nil {
				return fmt.Errorf("sessioninbox: migrate idempotency hash: %w", err)
			}
			man.IdempotencyHashes[key] = hash
		}
		man.SchemaVersion = SchemaVersion
	}
	// Cross-process recovery: another run left in-flight items.
	//
	// 任务1094缺陷A：判据从「recovered > 0 || len(man.Items) > 0」收窄为
	// 「recovered > 0」——「队列非空」不等于「有待恢复的指令」。旧判据把任何
	// 一次 RunID 变更后的普通排队条目（哪怕就是用户刚打的一条引导）也标成
	// Paused+Recovered，弹出「收件箱已暂停」却无从解释（RecoveredN==0 时横幅
	// 走 pausedTitle、不显示 N），这就是 1508 现场「已恢复 0 条」类错配与
	// 1094 现场「回合内引导不进引导、必须点恢复执行才能发」的共同根因。
	// 收窄后：纯排队（recovered==0 && items>0）走「正常排队」语义不弹门；
	// 真 recovered（StateQueued/Blocked/Uncertain/Running/SteerAccepted→
	// Uncertain）照旧弹门，868 原行为逐字不退。
	recovered := 0
	// tl1288: a RunID change alone is a durable-state transition even when the
	// scan recovers nothing — skipping the commit leaves the old RunID on
	// disk, so every later open/pass re-enters this branch and re-emits the
	// recovery line forever (production: one cross_process_recovery pass every
	// ~4s for hours, manifest.runId pinned to a process that no longer
	// exists). Commit the adopted RunID so the pass is once-per-process, not
	// once-per-tick.
	runIDChanged := false
	if man.RunID != "" && man.RunID != s.runID {
		runIDChanged = true
		// 任务1094缺陷C：观测补强——先留一份 RunID 变更前的旧值与条目快照，
		// 供 slog + recovery.jsonl 快照记录「谁把信箱标成 Paused」。
		oldRunID := man.RunID
		preRecoveryItems := make([]InboxItemMeta, len(man.Items))
		copy(preRecoveryItems, man.Items)
		for i := range man.Items {
			switch man.Items[i].State {
			case StateSteerAccepted:
				// Task 589b: the run id changes with every process, so THIS
				// branch — not the recovery pass's in-flight face — is what a
				// kill between steer accept and steer consume actually hits.
				// Park it reviewable with the graceful path's reason, or the
				// next settled pass drops it as delivered residue (the 570
				// delivery receipt predates the accept).
				man.Items[i].State = StateUncertain
				man.Items[i].BlockReason = BlockReasonSteerUnapplied
				man.Items[i].UpdatedAt = time.Now().UTC()
				recovered++
			case StateRunning:
				man.Items[i].State = StateUncertain
				man.Items[i].UpdatedAt = time.Now().UTC()
				recovered++
			case StateSteerConsumed:
				// P15: a consumed steer crossed the durable delivery boundary
				// before the previous run ended — the instruction was already
				// handed to the agent. Rewriting it to Uncertain resurrected
				// applied guidance onto the shelf after every update restart
				// (the composer-guidance twin of task 263). The row is left in
				// place for RecoverOrphanedInFlightOwnedBy, which drops it as
				// applied residue instead of recovering it as pending work.
			case StateQueued, StateBlocked, StateUncertain:
				recovered++
			}
		}
		// 任务1094缺陷A：只在真有恢复计数时置 Paused+Recovered；纯残留
		// 队列（如仅剩 StateSteerConsumed，按 P15 不计入 recovered）不再误暂停。
		if recovered > 0 {
			man.Paused = true
			man.Recovered = true
			man.RecoveredN = recovered
		}
		// 任务1094缺陷C：观测补强——cross_process_recovery 触发点单独可检索。
		s.logRecoveryEmit(RecoveryTriggerCrossProcess, oldRunID, recovered, preRecoveryItems)
	}
	man.RunID = s.runID
	s.man = man
	s.readonly = false
	if recovered > 0 || migrated || runIDChanged {
		return s.commitManifestLocked(man)
	}
	// GC orphan blobs without holding callers longer than needed.
	s.gcOrphansLocked()
	return nil
}

// Snapshot returns a copy of current metadata.
func (s *Store) Snapshot() InboxSnapshot {
	if s == nil {
		return InboxSnapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if release, err := s.beginDiskTransactionLocked(); err == nil {
		release()
	}
	return s.snapshotLocked()
}

// CachedSnapshot returns the Store's current in-memory metadata without taking
// the cross-process disk lock. It is for owner-local admission decisions that
// must not add disk-lock latency; Snapshot remains the authoritative refresh.
func (s *Store) CachedSnapshot() InboxSnapshot {
	if s == nil {
		return InboxSnapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// TryFreshSnapshot reads current metadata from disk without waiting for either
// the Store mutex or the cross-process transaction lock. It does not perform
// recovery, migration, cleanup, or any other durable mutation. Callers making
// latency-sensitive admission decisions should treat any error conservatively.
func (s *Store) TryFreshSnapshot() (InboxSnapshot, error) {
	if s == nil {
		return InboxSnapshot{}, ErrClosed
	}
	if !s.mu.TryLock() {
		return InboxSnapshot{}, ErrSnapshotBusy
	}
	defer s.mu.Unlock()
	if s.closed {
		return InboxSnapshot{}, ErrClosed
	}
	if err := validatePrivateDir(s.dir); err != nil {
		return InboxSnapshot{}, fmt.Errorf("sessioninbox: validate inbox directory: %w", err)
	}
	release, err := filelock.TryAcquire(filepath.Join(s.dir, diskLockName))
	if err != nil {
		if errors.Is(err, filelock.ErrHeld) {
			return InboxSnapshot{}, ErrSnapshotBusy
		}
		return InboxSnapshot{}, fmt.Errorf("sessioninbox: acquire disk lock: %w", err)
	}
	defer release()
	data, err := readRegularFile(filepath.Join(s.dir, manifestName), maxManifestBytes)
	if errors.Is(err, os.ErrNotExist) {
		return s.snapshotLocked(), nil
	}
	if err != nil {
		return InboxSnapshot{}, fmt.Errorf("sessioninbox: read manifest: %w", err)
	}
	man, err := decodeManifest(data)
	if err != nil {
		return InboxSnapshot{}, fmt.Errorf("sessioninbox: decode manifest: %w", err)
	}
	return s.snapshotFromManifestLocked(man, man.SchemaVersion > SchemaVersion), nil
}

func (s *Store) snapshotLocked() InboxSnapshot {
	m := s.man
	if m == nil {
		m = emptyManifest(s.runID)
	}
	return s.snapshotFromManifestLocked(m, s.readonly)
}

func (s *Store) snapshotFromManifestLocked(m *manifest, readonly bool) InboxSnapshot {
	items := append([]InboxItemMeta(nil), m.Items...)
	// tl1577 刀②: the gate-held parked count. NextQueued hides every queued
	// row behind Paused/readonly (ops.go) — this number is that hidden work,
	// surfaced so a stalled backlog is one queryable field instead of a
	// semantic someone has to re-derive from Paused+Items.
	heldQueued := 0
	if m.Paused || readonly {
		for _, it := range items {
			if it.State == StateQueued {
				heldQueued++
			}
		}
	}
	return InboxSnapshot{
		SchemaVersion: m.SchemaVersion,
		Revision:      m.Revision,
		Paused:        m.Paused,
		UserPaused:    m.UserPaused,
		Recovered:     m.Recovered,
		RecoveredN:    m.RecoveredN,
		Readonly:      readonly,
		HeldQueued:    heldQueued,
		RunID:         m.RunID,
		SessionPath:   s.session,
		Items:         items,
		Capacity: Capacity{
			Items:        len(items),
			MaxItems:     s.limits.MaxItems,
			Bytes:        m.totalBytes(),
			MaxBytes:     s.limits.MaxTotalBytes,
			MaxItemBytes: s.limits.MaxItemBytes,
		},
	}
}

// Enqueue durably appends an item. Only returns a receipt after blob+manifest
// commit succeed. Idempotent keys return the original item.
func (s *Store) Enqueue(req EnqueueRequest) (InboxReceipt, error) {
	return s.enqueue(req, nil)
}

// EnqueueAcceptedSteer commits directly as accepted under the caller's live
// steer intake gate. publish must only record lock-free ownership so recovery
// cannot observe an orphan between the commit and the caller's registration.
func (s *Store) EnqueueAcceptedSteer(req EnqueueRequest, publish func(string)) (InboxReceipt, error) {
	if publish == nil || req.Intent != IntentSteer || req.InitialState != "" {
		return InboxReceipt{}, ErrInvalidState
	}
	return s.enqueue(req, publish)
}

func (s *Store) enqueue(req EnqueueRequest, publishSteer func(string)) (InboxReceipt, error) {
	if s == nil {
		return InboxReceipt{}, ErrClosed
	}
	env := completeEnqueueEnvelope(req.Envelope)
	hasInvocation := env.Invocation != nil || len(env.Invocations) > 0
	if strings.TrimSpace(env.SubmitText) == "" && strings.TrimSpace(env.DisplayText) == "" && strings.TrimSpace(env.RawText) == "" && !hasInvocation {
		return InboxReceipt{}, ErrEmpty
	}
	intent := req.Intent
	if intent != IntentSteer {
		intent = IntentFollowup
	}
	idem := strings.TrimSpace(firstNonEmpty(req.Idempotency, env.Idempotency))
	if idem != "" && !validIdempotencyKey(idem) {
		return InboxReceipt{}, fmt.Errorf("sessioninbox: invalid idempotency key")
	}
	requestHash, err := idempotencyRequestHash(env)
	if err != nil {
		return InboxReceipt{}, err
	}
	// Without an explicit key, deduplicate mailbox retries by content.
	if idem == "" {
		idem = "auto:" + requestHash
	}
	source := strings.TrimSpace(firstNonEmpty(req.Source, env.Source))

	blobBytes, checksum, byteSize, err := encodeEnvelope(env)
	if err != nil {
		return InboxReceipt{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return InboxReceipt{}, err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return InboxReceipt{}, err
	}
	if receipt, found, err := s.idempotentReceiptLocked(idem, requestHash); err != nil || found {
		return receipt, err
	}
	if publishSteer != nil && s.man.Paused {
		return InboxReceipt{}, ErrPaused
	}
	if byteSize > s.limits.MaxItemBytes {
		return InboxReceipt{}, ErrItemTooLarge
	}
	if len(s.man.Items) >= s.limits.MaxItems {
		return InboxReceipt{}, ErrCapacityItems
	}
	if s.man.totalBytes()+byteSize > s.limits.MaxTotalBytes {
		return InboxReceipt{}, ErrCapacityBytes
	}

	id := newRandomID()
	blobName := id
	now := time.Now().UTC()
	// Neither a strict steer nor a parked row may ever appear in NextQueued.
	state, disposition := StateQueued, DispositionQueuedFollowup
	blockReason := ""
	if publishSteer != nil {
		state, disposition = StateSteerAccepted, DispositionSteerAccepted
	} else if req.InitialState == StateUncertain {
		state, blockReason = StateUncertain, req.InitialBlockReason
	}
	meta := InboxItemMeta{
		ID:          id,
		SessionID:   firstNonEmpty(req.SessionID, agentBranchID(s.session)),
		Intent:      intent,
		State:       state,
		BlockReason: blockReason,
		Revision:    s.man.Revision + 1,
		BlobName:    blobName,
		Source:      source,
		CreatedAt:   now,
		UpdatedAt:   now,
		Preview:     PreviewText(env.DisplayText, DefaultPreviewRunes),
		ByteSize:    byteSize,
		Checksum:    checksum,
		Idempotency: idem,
		// Task 309 read-receipt bookkeeping rides the envelope.
		ReceiptRequested: env.ReceiptRequested,
		CollabMsgID:      env.CollabMsgID,
		CollabMailTo:     env.CollabMailTo,
		Refs:             refSummaries(env.Refs),
		RunID:            s.runID,
		// tl2260: the persistent delivery id IS the item id (assigned above,
		// unique per row, never reused) and the delivery chain starts at queued
		// in the enqueue's own commit.
		Delivery: DeliveryQueued,
	}

	// Transaction: write blob → commit manifest → receipt.
	if err := s.writeBlobLocked(blobName, blobBytes); err != nil {
		return InboxReceipt{}, err
	}
	next := s.man.clone()
	next.Items = append(next.Items, meta)
	bindIdempotency(next, idem, id, requestHash)
	if err := s.commitManifestLocked(next); err != nil {
		s.removeBlobLocked(blobName)
		return InboxReceipt{}, err
	}
	if publishSteer != nil {
		publishSteer(id)
	}
	snap := s.snapshotLocked()
	s.notifyLocked(snap)
	return InboxReceipt{
		ItemID:      id,
		Disposition: disposition,
		Position:    len(next.Items),
		Paused:      next.Paused,
		Capacity:    snap.Capacity,
		ByteSize:    byteSize, // 任务999: feeds the >4 MiB soft notice
	}, nil
}

// ReadItem loads a full PromptEnvelope by ID.
func (s *Store) ReadItem(id string) (InboxItemMeta, PromptEnvelope, error) {
	if s == nil {
		return InboxItemMeta{}, PromptEnvelope{}, ErrClosed
	}
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return InboxItemMeta{}, PromptEnvelope{}, err
	}
	defer release()
	if s.closed {
		return InboxItemMeta{}, PromptEnvelope{}, ErrClosed
	}
	meta, ok := s.man.item(id)
	if !ok {
		return InboxItemMeta{}, PromptEnvelope{}, ErrNotFound
	}
	env, err := s.readBlobLocked(blobNameFor(meta), meta.Checksum)
	if err != nil {
		return meta, PromptEnvelope{}, err
	}
	return meta, env, nil
}

// UpdateItem writes a new immutable blob, switches the manifest pointer, then
// deletes the old blob. Pre-commit crashes leave only a GC-able orphan; after
// commit the checksum always points at the new body.
func (s *Store) UpdateItem(id string, env PromptEnvelope) (InboxItemMeta, error) {
	return s.UpdateItemWithIdempotency(id, env, "", PromptEnvelope{})
}

// UpdateItemWithIdempotency atomically updates an item and optionally binds an
// additional client idempotency key to it. aliasEnvelope is the original client
// request, not the merged body, so collect-mode redelivery remains deduplicated.
func (s *Store) UpdateItemWithIdempotency(id string, env PromptEnvelope, alias string, aliasEnvelope PromptEnvelope) (InboxItemMeta, error) {
	if s == nil {
		return InboxItemMeta{}, ErrClosed
	}
	id = strings.TrimSpace(id)
	alias = strings.TrimSpace(alias)
	if alias != "" && !validIdempotencyKey(alias) {
		return InboxItemMeta{}, fmt.Errorf("sessioninbox: invalid idempotency key")
	}
	env = normalizeEnvelope(env)
	if strings.TrimSpace(env.SubmitText) == "" && env.Invocation == nil && len(env.Invocations) == 0 {
		return InboxItemMeta{}, ErrEmpty
	}
	blobBytes, checksum, byteSize, err := encodeEnvelope(env)
	if err != nil {
		return InboxItemMeta{}, err
	}
	aliasHash := ""
	if alias != "" {
		aliasEnvelope = completeEnqueueEnvelope(aliasEnvelope)
		aliasHash, err = idempotencyRequestHash(aliasEnvelope)
		if err != nil {
			return InboxItemMeta{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.beginDiskTransactionLocked()
	if err != nil {
		return InboxItemMeta{}, err
	}
	defer release()
	if err := s.mutableLocked(); err != nil {
		return InboxItemMeta{}, err
	}
	meta, ok := s.man.item(id)
	if !ok {
		return InboxItemMeta{}, ErrNotFound
	}
	if !isPendingState(meta.State) {
		return InboxItemMeta{}, ErrInvalidState
	}
	replayed, err := s.idempotentAliasReplayLocked(alias, aliasHash, id)
	if err != nil {
		return InboxItemMeta{}, err
	}
	if replayed {
		return meta, nil
	}
	if byteSize > s.limits.MaxItemBytes {
		return InboxItemMeta{}, ErrItemTooLarge
	}
	delta := byteSize - meta.ByteSize
	if s.man.totalBytes()+delta > s.limits.MaxTotalBytes {
		return InboxItemMeta{}, ErrCapacityBytes
	}
	oldBlob := blobNameFor(meta)
	newBlob := id + "." + newRandomID()
	if err := s.writeBlobLocked(newBlob, blobBytes); err != nil {
		return InboxItemMeta{}, err
	}
	next := s.man.clone()
	i := next.indexOf(id)
	next.Items[i].BlobName = newBlob
	next.Items[i].ByteSize = byteSize
	next.Items[i].Checksum = checksum
	next.Items[i].Preview = PreviewText(env.DisplayText, DefaultPreviewRunes)
	next.Items[i].Refs = refSummaries(env.Refs)
	next.Items[i].UpdatedAt = time.Now().UTC()
	next.Items[i].Revision = next.Revision + 1
	// Task 309 × 221: fold the aliased mail's read-receipt bookkeeping into
	// the surviving row — consuming the merged body must receipt every folded
	// sender, not just the first mail. The alias row itself is about to be
	// superseded, so its bookkeeping is read off the current manifest.
	if alias != "" {
		if aliasID, ok := s.man.Idempotency[alias]; ok && aliasID != id {
			if aliasItem, found := s.man.item(aliasID); found {
				if aliasItem.CollabMsgID != "" || aliasItem.CollabMailTo != "" {
					next.Items[i].FoldedReceipts = append(next.Items[i].FoldedReceipts, ReceiptRef{
						MsgID:  aliasItem.CollabMsgID,
						MailTo: aliasItem.CollabMailTo,
					})
				}
			}
		}
	}
	bindIdempotency(next, alias, id, aliasHash)
	if next.Items[i].State == StateBlocked {
		next.Items[i].State = StateQueued
		next.Items[i].BlockReason = ""
	}
	if err := s.commitManifestLocked(next); err != nil {
		s.removeBlobLocked(newBlob)
		return InboxItemMeta{}, err
	}
	if oldBlob != newBlob {
		s.removeBlobLocked(oldBlob)
	}
	updated := next.Items[i]
	s.notifyLocked(s.snapshotLocked())
	return updated, nil
}

func (s *Store) removeBlobLocked(blobName string) {
	if err := validatePrivateDir(filepath.Join(s.dir, blobsDirName)); err != nil {
		return
	}
	path, err := s.blobPath(blobName)
	if err == nil {
		// tl2296 波4 (CodeQL go/path-injection): DotDotCheck-shaped barrier on
		// the resolved blob path ahead of the os.Remove sink below. blobPath
		// already validates the stem and confines the join under the blobs
		// dir; the traversal-shape guard is the CodeQL-visible barrier form
		// on the same variable, behaviorally a no-op for valid blob paths.
		if strings.Contains(path, "..") {
			return
		}
		_ = os.Remove(path)
	}
}
