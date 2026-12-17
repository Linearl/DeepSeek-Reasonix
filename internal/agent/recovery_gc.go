package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"reasonix/internal/fileutil"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// Recovery-branch garbage collection. Conflict recovery forks a copy of the
// in-memory transcript whenever a save conflicts (#5993); the triggers are
// fixed, but every fork that ever happened still sits in the session list
// until the user trashes it by hand. Most of them preserve nothing: the
// original session went on to contain everything the fork saved. Those — and
// only those — are safe to reclaim automatically.

// RecoveryGCGracePeriod is how long a reclaimable recovery branch must sit
// idle before the periodic GC may collect it. A fresh fork is part of an
// active conflict flow — the user may be comparing it against the original.
const RecoveryGCGracePeriod = 24 * time.Hour

// RecoveryGCStartupGracePeriod is used for the first post-restore sweep so
// upgrade storms of covered copies are cleared within minutes rather than a
// full day, while still protecting a conflict the user is actively inspecting.
const RecoveryGCStartupGracePeriod = 15 * time.Minute

const (
	recoveryTrashDir             = ".trash"
	recoveryTrashMetaFile        = ".trash-meta.json"
	recoveryTrashOperationPrefix = "recovery-trash:"
	recoveryTrashPendingFile     = ".recovery-trash-pending.json"
	recoveryTrashStagingPrefix   = ".recovery-trash-staging-"
)

// ErrRecoveryBranchNotCovered means the branch cannot currently be proven
// redundant with its parent. Destructive callers must preserve it.
var ErrRecoveryBranchNotCovered = errors.New("recovery branch is not covered by its parent")

// ErrRecoveryBranchNotIdle means the branch has not yet passed the safety
// grace period. It remains visible and may be retried by a later GC pass.
var ErrRecoveryBranchNotIdle = errors.New("recovery branch is still inside its safety grace period")

type recoveryTrashMeta struct {
	Key       string `json:"key"`
	DeletedAt int64  `json:"deletedAt"`
}

type recoveryTrashPendingMeta struct {
	Key string `json:"key"`
}

// SessionLeaseHeld reports whether ANY live runtime — this process included —
// holds the session's write lease. SessionLeaseHeldByOtherRuntime deliberately
// answers false for the current process; GC needs the stricter question, since
// a branch open in one of our own tabs is just as much in use.
func SessionLeaseHeld(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	if _, ok := sessionLeaseOwners.Load(canonicalSessionSavePath(path)); ok {
		return true
	}
	return SessionLeaseHeldByOtherRuntime(path)
}

// RecoveryBranchCoveredByParent reports whether a conflict-recovery branch
// preserves no content that is absent from its parent. It deliberately reads
// both transcripts instead of trusting listing sidecars: stale metadata must
// never authorize hiding, migration skipping, bulk trash, or permanent purge.
// Missing/corrupt metadata, a changed branch, or a missing/diverged parent are
// all treated conservatively as not covered.
func RecoveryBranchCoveredByParent(path, parentDir string) bool {
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok || !meta.Recovered || strings.TrimSpace(meta.RecoveryDigest) == "" {
		return false
	}
	return recoveryBranchCoveredByParent(path, parentDir, meta)
}

// SessionContentCovers reports whether covering contains the complete message
// history stored in covered. It is intentionally conservative for catalog
// canonical promotion: repaired or damaged loads cannot authorize a redirect.
func SessionContentCovers(coveringPath, coveredPath string) bool {
	covering, ok := LoadSessionContentSnapshot(coveringPath)
	if !ok {
		return false
	}
	covered, ok := LoadSessionContentSnapshot(coveredPath)
	return ok && covering.Covers(covered)
}

// RecoveryPreferenceCurrent proves that the branch still has the exact content
// the user selected. Continued or externally edited branches fall back to an
// unresolved lineage until the user chooses again.
//
// tl1430b: a damaged-tail branch is no longer rejected up front. The tolerant
// replay is deterministic (same readable prefix every time), so a digest
// recorded against exactly those messages proves "this is what the user
// chose" just as well as on a clean log - refusing damaged logs up front
// silently voided explicit adoptions (the switch receipt fired while every
// downstream read stayed on the old line). Only a load failure or a digest
// mismatch (content drifted) voids the preference now.
func RecoveryPreferenceCurrent(path string, meta BranchMeta) bool {
	if !meta.RecoveryPreferred || strings.TrimSpace(meta.RecoveryPreferredDigest) == "" {
		return false
	}
	session, err := LoadSession(path)
	if err != nil || session == nil {
		return false
	}
	digest, err := digestSessionMessages(session.Snapshot())
	return err == nil && digestString(digest) == strings.TrimSpace(meta.RecoveryPreferredDigest)
}

// SessionContentSnapshot is an immutable, validated transcript projection used
// by the catalog. Its messages stay private so callers cannot accidentally use
// a classification read as a mutable Session.
type SessionContentSnapshot struct {
	messages []provider.Message
	digest   string
}

// contentSnapshotCache memoizes LoadSessionContentSnapshot per file version.
// Preview clicks, scans, and merge checks all ask for the same snapshot within
// seconds - rebuilding the message copy and re-digesting a 9k-message
// transcript on every click (and twice per click once Overlap re-reads both
// sides) is what made switching between branches feel like everything was
// recomputed from scratch (user report 2026-09-13). The key carries size and
// mtime so a rewritten file re-parses, and the eviction is a true LRU rather
// than a wholesale clear: flipping between two branches must keep both warm.
var contentSnapshotCache = struct {
	sync.Mutex
	order   []string
	entries map[string]SessionContentSnapshot
}{entries: map[string]SessionContentSnapshot{}}

const contentSnapshotCacheLimit = 12

func contentSnapshotCacheKey(path string) string {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return path + "|?"
	}
	// Task 195 (the same self-destruct pattern 187 fixed for v4 reads): a
	// size:mtime key changes on every append-only write, so the memoization
	// never survived a single save and every recovery-coverage check reloaded
	// the parent transcript in full. The content identity is stable across
	// metadata churn and moves exactly when content moves. A source without an
	// identity (schema-1 log, unreadable sidecar) keeps the old size/mtime
	// fallback rather than caching under a key too loose to trust.
	// Task 195 d-point minor (audit): Revision is bumped by sidecar META churn
	// (SaveBranchMeta title/topic edits) even though the bytes did not move —
	// including it re-broke the "stable across metadata churn" claim above.
	// The digest already carries content identity, so the key is path|digest.
	if state, known, err := SessionContentIdentity(path); err == nil && known && state.DigestHex != "" {
		return fmt.Sprintf("%s|%s", path, state.DigestHex)
	}
	info, err := os.Stat(path)
	if err != nil {
		return path + "|?"
	}
	return fmt.Sprintf("%s|%d|%d", path, info.Size(), info.ModTime().UnixNano())
}

func cachedContentSnapshot(key string) (SessionContentSnapshot, bool) {
	contentSnapshotCache.Lock()
	defer contentSnapshotCache.Unlock()
	snap, ok := contentSnapshotCache.entries[key]
	if ok {
		for i, k := range contentSnapshotCache.order {
			if k == key {
				contentSnapshotCache.order = append(contentSnapshotCache.order[:i], contentSnapshotCache.order[i+1:]...)
				contentSnapshotCache.order = append(contentSnapshotCache.order, key)
				break
			}
		}
	}
	return snap, ok
}

func storeContentSnapshot(key string, snap SessionContentSnapshot) {
	contentSnapshotCache.Lock()
	defer contentSnapshotCache.Unlock()
	if _, ok := contentSnapshotCache.entries[key]; !ok {
		contentSnapshotCache.order = append(contentSnapshotCache.order, key)
		for len(contentSnapshotCache.order) > contentSnapshotCacheLimit {
			oldest := contentSnapshotCache.order[0]
			contentSnapshotCache.order = contentSnapshotCache.order[1:]
			delete(contentSnapshotCache.entries, oldest)
		}
	}
	contentSnapshotCache.entries[key] = snap
}

// invalidateContentSnapshotCache evicts any in-memory cached snapshot (or
// refusal) for path after an in-place rewrite such as external prefix graft
// that updates the transcript without going through Session.Save's ledger
// digest bump. Without eviction, an immediate post-merge dry-run check would
// read the stale pre-merge snapshot from RAM.
func invalidateContentSnapshotCache(path string) {
	prefix := path + "|"
	contentSnapshotCache.Lock()
	kept := contentSnapshotCache.order[:0]
	for _, k := range contentSnapshotCache.order {
		if strings.HasPrefix(k, prefix) {
			delete(contentSnapshotCache.entries, k)
			continue
		}
		kept = append(kept, k)
	}
	contentSnapshotCache.order = kept
	contentSnapshotCache.Unlock()

	contentSnapshotRefusals.Lock()
	keptRef := contentSnapshotRefusals.order[:0]
	for _, k := range contentSnapshotRefusals.order {
		if strings.HasPrefix(k, prefix) {
			delete(contentSnapshotRefusals.entries, k)
			continue
		}
		keptRef = append(keptRef, k)
	}
	contentSnapshotRefusals.order = keptRef
	contentSnapshotRefusals.Unlock()
}

// contentSnapshotRefusals remembers strict loads that failed closed for one
// exact file version (tl1315). Dirty normalization and a damaged event log are
// properties of the bytes on disk, not of the moment, yet every directory
// reconcile asked again: the catalog classifies each recovery branch on every
// save-triggered scan, and each re-ask re-parsed a 40-55MB transcript while
// holding its save-path lock (measured 2.0-3.3s per file on the reporting
// machine, ~25 such files in one directory). A scan that could never prove a
// single covered copy therefore still ran 75-120s, crossed the 2-minute
// reconcile budget and flipped the whole catalog to degraded ("正在整理历史 —
// 失败"), while live savers queued behind those reads.
//
// The key extends the content identity with the transcript's and event log's
// size+mtime, so any write — append, heal, rewrite, archive/materialize —
// re-evaluates. Transient failures (I/O errors, lock budget exhaustion, a file
// missing mid-rename) are never remembered. Entries are tiny; the FIFO bound
// only caps a pathological directory.
var contentSnapshotRefusals = struct {
	sync.Mutex
	order   []string
	entries map[string]struct{}
}{entries: map[string]struct{}{}}

const contentSnapshotRefusalLimit = 512

// contentSnapshotLoadHook observes the full strict loads behind
// LoadSessionContentSnapshot. Tests only; production leaves it nil.
var contentSnapshotLoadHook func(path string)

func contentSnapshotFileStamp(path string) string {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return "-"
	}
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

func contentSnapshotRefusalKey(key, path string) string {
	return key + "|" + contentSnapshotFileStamp(path) + "|" + contentSnapshotFileStamp(SessionEventLogPath(path))
}

func contentSnapshotRefused(key string) bool {
	contentSnapshotRefusals.Lock()
	defer contentSnapshotRefusals.Unlock()
	_, ok := contentSnapshotRefusals.entries[key]
	return ok
}

func rememberContentSnapshotRefusal(key string) {
	contentSnapshotRefusals.Lock()
	defer contentSnapshotRefusals.Unlock()
	if _, ok := contentSnapshotRefusals.entries[key]; ok {
		return
	}
	contentSnapshotRefusals.entries[key] = struct{}{}
	contentSnapshotRefusals.order = append(contentSnapshotRefusals.order, key)
	for len(contentSnapshotRefusals.order) > contentSnapshotRefusalLimit {
		oldest := contentSnapshotRefusals.order[0]
		contentSnapshotRefusals.order = contentSnapshotRefusals.order[1:]
		delete(contentSnapshotRefusals.entries, oldest)
	}
}

// LoadSessionContentSnapshot loads one transcript once for lineage analysis.
// Dirty normalization and damaged event logs fail closed: neither may prove a
// canonical branch or authorize cleanup. Successful loads are memoized per
// file version. A fail-closed verdict is remembered for the exact file version
// it was reached on (see contentSnapshotRefusals); every other failure stays
// uncached because a file being written can change under us.
func LoadSessionContentSnapshot(path string) (SessionContentSnapshot, bool) {
	key := contentSnapshotCacheKey(path)
	if snap, ok := cachedContentSnapshot(key); ok {
		return snap, true
	}
	refusalKey := contentSnapshotRefusalKey(key, path)
	if contentSnapshotRefused(refusalKey) {
		return SessionContentSnapshot{}, false
	}
	if contentSnapshotLoadHook != nil {
		contentSnapshotLoadHook(path)
	}
	session, err := LoadSession(path)
	if err != nil || session == nil {
		return SessionContentSnapshot{}, false
	}
	if session.normalizedDirty || session.eventLogDamaged {
		// Remember only when the version did not move while we read it: a
		// save that landed between the stamp and the load must not pin its
		// predecessor's verdict onto the new bytes (or vice versa).
		if contentSnapshotRefusalKey(contentSnapshotCacheKey(path), path) == refusalKey {
			rememberContentSnapshotRefusal(refusalKey)
		}
		return SessionContentSnapshot{}, false
	}
	messages := session.Snapshot()
	digest, err := digestSessionMessages(messages)
	if err != nil {
		return SessionContentSnapshot{}, false
	}
	snap := SessionContentSnapshot{messages: messages, digest: digestString(digest)}
	storeContentSnapshot(key, snap)
	return snap, true
}

// Len is used only to discard candidates that cannot cover the longest member.
func (s SessionContentSnapshot) Len() int { return len(s.messages) }

// MatchesDigest binds catalog lineage decisions to the recovery ledger.
func (s SessionContentSnapshot) MatchesDigest(digest string) bool {
	return strings.TrimSpace(digest) != "" && s.digest == strings.TrimSpace(digest)
}

// Covers reports whether s contains all content in covered as a compatible
// prefix. Both snapshots have already passed the conservative load checks.
func (s SessionContentSnapshot) Covers(covered SessionContentSnapshot) bool {
	return messagesHavePrefix(s.messages, covered.messages) ||
		messagesHavePrefixWithCompatibleSystem(s.messages, covered.messages)
}

// CopyOverlap counts how much of a second transcript this one already contains and
// how much of it is unique to the other side.
//
// Covers answers a binary question, and a binary answer is not enough to choose a
// branch: a copy carrying a few hundred events of its own is work that was lost,
// not a duplicate, and the user has to be able to tell those apart before merging.
//
// The comparison deliberately mirrors Covers - the same leading-system strip and the
// same storage equality - so a report can never call a branch "unique" that Covers
// would have accepted, or the reverse.
type CopyOverlap struct {
	Shared int
	Unique int
}

func (s SessionContentSnapshot) Overlap(covered SessionContentSnapshot) CopyOverlap {
	full := messagesWithoutLeadingSystem(s.messages)
	other := messagesWithoutLeadingSystem(covered.messages)
	limit := len(other)
	if len(full) < limit {
		limit = len(full)
	}
	for i := 0; i < limit; i++ {
		if !messagesEqualForStorage(full[i], other[i]) {
			return CopyOverlap{Shared: i, Unique: len(other) - i}
		}
	}
	return CopyOverlap{Shared: limit, Unique: len(other) - limit}
}

// contentOverlapCache memoizes the pairwise comparison per file-version pair.
// The split itself is O(min(len)) over message equality, and the summary
// preview asks for it on every click of the same branch.
var contentOverlapCache = struct {
	sync.Mutex
	order   []string
	entries map[string]CopyOverlap
}{entries: map[string]CopyOverlap{}}

// SessionContentOverlap reports the split between a canonical transcript and a copy.
// ok is false when either side cannot be loaded safely - the same fail-closed rule
// SessionContentCovers applies, since a damaged log must not produce a merge hint.
// Successful splits are memoized per file-version pair; failures stay uncached.
func SessionContentOverlap(canonicalPath, copyPath string) (CopyOverlap, bool) {
	key := contentSnapshotCacheKey(canonicalPath) + "||" + contentSnapshotCacheKey(copyPath)
	contentOverlapCache.Lock()
	overlap, ok := contentOverlapCache.entries[key]
	if ok {
		for i, k := range contentOverlapCache.order {
			if k == key {
				contentOverlapCache.order = append(contentOverlapCache.order[:i], contentOverlapCache.order[i+1:]...)
				contentOverlapCache.order = append(contentOverlapCache.order, key)
				break
			}
		}
	}
	contentOverlapCache.Unlock()
	if ok {
		return overlap, true
	}
	canonical, ok := LoadSessionContentSnapshot(canonicalPath)
	if !ok {
		return CopyOverlap{}, false
	}
	copySnapshot, ok := LoadSessionContentSnapshot(copyPath)
	if !ok {
		return CopyOverlap{}, false
	}
	overlap = canonical.Overlap(copySnapshot)
	contentOverlapCache.Lock()
	if _, seen := contentOverlapCache.entries[key]; !seen {
		contentOverlapCache.order = append(contentOverlapCache.order, key)
		for len(contentOverlapCache.order) > 32 {
			oldest := contentOverlapCache.order[0]
			contentOverlapCache.order = contentOverlapCache.order[1:]
			delete(contentOverlapCache.entries, oldest)
		}
	}
	contentOverlapCache.entries[key] = overlap
	contentOverlapCache.Unlock()
	return overlap, true
}

// TryAcquireRecoveryParentGuard verifies that a recovery branch is covered by
// its parent while holding the parent's save and lease locks. The caller must
// keep the returned guard until permanent deletion finishes, then Release it.
// If the parent is open or being rewritten, acquisition fails without waiting
// so bulk cleanup preserves the branch and can be retried later.
func TryAcquireRecoveryParentGuard(path, parentDir string) (*SessionRemovalGuard, error) {
	return acquireRecoveryParentGuard(path, parentDir, false)
}

// TryAcquireRecoveryParentGuardUnchecked takes the same locks but does not require
// the parent transcript to contain the branch.
//
// The coverage proof keeps background cleanup from hiding work on its own. A merge
// has already made that judgement explicitly - the user saw which chain wins and
// confirmed it - so the leftover branches are the work they decided against. Without
// this path those branches stayed in the session directory forever: the merge
// reported them as "not merged" and nothing was ever able to remove them, which is
// what left seven copies behind after a fourteen-copy merge.
//
// The locks still apply, and the branch still lands in the recoverable .trash
// layout, so the decision remains reversible.
func TryAcquireRecoveryParentGuardUnchecked(path, parentDir string) (*SessionRemovalGuard, error) {
	return acquireRecoveryParentGuard(path, parentDir, true)
}

func acquireRecoveryParentGuard(path, parentDir string, skipCoverage bool) (*SessionRemovalGuard, error) {
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok || !meta.Recovered || strings.TrimSpace(meta.RecoveryDigest) == "" {
		return nil, ErrRecoveryBranchNotCovered
	}
	parentID := strings.TrimSpace(meta.ParentID)
	if parentID == "" {
		return nil, ErrRecoveryBranchNotCovered
	}
	parentDir = strings.TrimSpace(parentDir)
	if parentDir == "" {
		parentDir = filepath.Dir(path)
	}
	parentPath := filepath.Join(parentDir, parentID+".jsonl")
	if parentPath == path || !IsVisibleSession(parentPath) {
		return nil, ErrRecoveryBranchNotCovered
	}
	guard, err := TryAcquireSessionRemovalGuard(parentPath)
	if err != nil {
		return nil, err
	}
	if !skipCoverage && !recoveryBranchCoveredByParent(path, parentDir, meta) {
		guard.Release()
		return nil, ErrRecoveryBranchNotCovered
	}
	return guard, nil
}

// recoveryCoverageMemo memoizes recoveryBranchCoveredByParent verdicts per
// content identity (tl1474). The proof replays transcripts by design ("reads
// both transcripts instead of trusting listing sidecars", task 22b334f22), and
// the trash listing pays that once per recovery bucket — measured 14.0s across
// 25 buckets on the 2026-11-07 reporting machine (avg 560ms, large
// transcripts), paid on EVERY listing because the old chain cached nothing.
// This is the tl1315 fight (catalog scans re-parsing 40-55MB transcripts per
// reconcile) one layer down; the snapshot cache could not be reused here
// because a 45-bucket working set would pin hundreds of MB of message slices
// in RAM, so only the tiny bool verdict is memoized.
//
// Fence: the key carries the branch transcript/event-log/sidecar stamps, the
// decisive sidecar fields, and the parent path plus its transcript/event-log
// stamps — any write on either side, a parent appearing or disappearing, or a
// sidecar rewrite lands on a fresh key and re-proves. The 30s TTL bounds the
// one residue the stamps cannot see: a transient I/O failure with unchanged
// bytes would otherwise pin its conservative false for the process lifetime;
// with the TTL it re-proves like the pre-memo code after 30s. Entries are
// two small strings + a bool; the FIFO bound only caps a pathological
// directory, mirroring contentSnapshotRefusals.
var recoveryCoverageMemo = struct {
	sync.Mutex
	entries map[string]recoveryCoverageMemoEntry
	order   []string
}{entries: map[string]recoveryCoverageMemoEntry{}}

type recoveryCoverageMemoEntry struct {
	verdict   bool
	expiresAt time.Time
}

const (
	recoveryCoverageMemoTTL      = 30 * time.Second
	recoveryCoverageMemoTTLLimit = 512
)

func recoveryCoverageMemoStamp(path string) string {
	return contentSnapshotFileStamp(path)
}

func recoveryCoverageMemoKey(path, parentDir string, meta BranchMeta) string {
	parentID := strings.TrimSpace(meta.ParentID)
	parentDir = strings.TrimSpace(parentDir)
	if parentDir == "" {
		parentDir = filepath.Dir(path)
	}
	parentPath := filepath.Join(parentDir, parentID+".jsonl")
	var b strings.Builder
	b.WriteString(path)
	b.WriteString("|")
	b.WriteString(recoveryCoverageMemoStamp(path))
	b.WriteString("|")
	b.WriteString(recoveryCoverageMemoStamp(SessionEventLogPath(path)))
	b.WriteString("|")
	b.WriteString(recoveryCoverageMemoStamp(BranchMetaPath(path)))
	b.WriteString("|")
	b.WriteString(fmt.Sprintf("%t:%s:%s", meta.Recovered, strings.TrimSpace(meta.RecoveryDigest), parentID))
	b.WriteString("|")
	b.WriteString(parentPath)
	b.WriteString("|")
	b.WriteString(recoveryCoverageMemoStamp(parentPath))
	b.WriteString("|")
	b.WriteString(recoveryCoverageMemoStamp(SessionEventLogPath(parentPath)))
	return b.String()
}

func recoveryBranchCoveredByParent(path, parentDir string, meta BranchMeta) bool {
	key := recoveryCoverageMemoKey(path, parentDir, meta)
	now := time.Now()
	recoveryCoverageMemo.Lock()
	if entry, ok := recoveryCoverageMemo.entries[key]; ok && now.Before(entry.expiresAt) {
		recoveryCoverageMemo.Unlock()
		return entry.verdict
	}
	recoveryCoverageMemo.Unlock()

	verdict := recoveryBranchCoveredByParentCompute(path, parentDir, meta)

	recoveryCoverageMemo.Lock()
	if _, ok := recoveryCoverageMemo.entries[key]; !ok {
		recoveryCoverageMemo.order = append(recoveryCoverageMemo.order, key)
		for len(recoveryCoverageMemo.order) > recoveryCoverageMemoTTLLimit {
			oldest := recoveryCoverageMemo.order[0]
			recoveryCoverageMemo.order = recoveryCoverageMemo.order[1:]
			delete(recoveryCoverageMemo.entries, oldest)
		}
	}
	recoveryCoverageMemo.entries[key] = recoveryCoverageMemoEntry{verdict: verdict, expiresAt: time.Now().Add(recoveryCoverageMemoTTL)}
	recoveryCoverageMemo.Unlock()
	return verdict
}

// recoveryBranchCoveredByParentCompute is the unmemoized proof; the memo
// wrapper above owns every call site (trash listing, purge gates, GC scans).
func recoveryBranchCoveredByParentCompute(path, parentDir string, meta BranchMeta) bool {
	parentID := strings.TrimSpace(meta.ParentID)
	if parentID == "" {
		return false
	}
	branch, err := LoadSession(path)
	if err != nil || branch == nil {
		return false
	}
	branchMsgs := branch.Snapshot()
	branchDigest, err := digestSessionMessages(branchMsgs)
	if err != nil || digestString(branchDigest) != strings.TrimSpace(meta.RecoveryDigest) {
		// Continued on (or undigestable): this is someone's conversation now.
		return false
	}
	parentDir = strings.TrimSpace(parentDir)
	if parentDir == "" {
		parentDir = filepath.Dir(path)
	}
	parentPath := filepath.Join(parentDir, parentID+".jsonl")
	if parentPath == path || !IsVisibleSession(parentPath) {
		return false
	}
	parent, err := LoadSession(parentPath)
	if err != nil || parent == nil {
		return false
	}
	parentMsgs := parent.Snapshot()
	parentDigest, err := digestSessionMessages(parentMsgs)
	if err != nil {
		return false
	}
	return bytes.Equal(parentDigest[:], branchDigest[:]) ||
		messagesHavePrefix(parentMsgs, branchMsgs) ||
		messagesHavePrefixWithCompatibleSystem(parentMsgs, branchMsgs)
}

// ReclaimableRecoveryBranches scans dir for conflict-recovery branches that
// are safe to dispose of. Every condition must hold — when in doubt the branch
// stays, because a recovery branch exists precisely to prevent data loss:
//
//  1. The branch meta says Recovered and records the fork digest.
//  2. The transcript still matches that fork digest: the branch was never
//     continued on. A single follow-up turn disqualifies it permanently.
//  3. The parent transcript (meta.ParentID, same directory) exists and covers
//     the branch content — equal digest, or the branch is a strict prefix
//     (allowing a compatible leading-system swap). These are the same checks
//     SaveRecoveryBranch uses to declare a recovery not needed in the first
//     place, so "covered" here means the fork preserves nothing unique.
//  4. No live runtime holds the branch's session lease.
//  5. The branch has been idle for at least grace.
//
// It returns candidate paths only; disposal (trash, delete) is caller policy.
func ReclaimableRecoveryBranches(dir string, now time.Time, grace time.Duration) ([]string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		// tl1652: transcript-only classification through the store's single
		// source of truth — audit sidecars (repairlog, rewrite attribution
		// journal) sharing the stem must not enter the recovery enumeration.
		if e.IsDir() || !store.IsSessionTranscriptName(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if !IsVisibleSession(path) {
			continue
		}
		meta, ok, err := LoadBranchMeta(path)
		if err != nil || !ok || !meta.Recovered || strings.TrimSpace(meta.RecoveryDigest) == "" {
			continue
		}
		if strings.TrimSpace(meta.ParentID) == "" {
			continue
		}
		if !recoveryBranchIdle(path, meta, now, grace) {
			continue
		}
		if SessionLeaseHeld(path) {
			continue
		}
		if !recoveryBranchCoveredByParent(path, dir, meta) {
			continue
		}
		out = append(out, path)
	}
	return out, nil
}

// TrashCoveredRecoveryBranch moves a redundant recovery branch into the same
// recoverable .trash layout used by Desktop. This is the explicit/manual cleanup
// path, so it does not require the background GC idle grace period. Parent
// coverage is rechecked while both parent and branch removal guards are held.
func TrashCoveredRecoveryBranch(path, parentDir string) error {
	return trashCoveredRecoveryBranch(path, parentDir, false, false)
}

// TrashRecoveryBranchCoveredBy moves path to recoverable trash when canonical
// contains its complete transcript. Unlike TrashCoveredRecoveryBranch this is
// lineage-aware: legacy recovery storms form chains, so an adopted leaf may
// cover an ancestor even though that ancestor's immediate parent does not cover
// it. Both transcripts are held behind removal guards while coverage is proved.
func TrashRecoveryBranchCoveredBy(path, canonicalPath, parentDir string) error {
	path = filepath.Clean(strings.TrimSpace(path))
	canonicalPath = filepath.Clean(strings.TrimSpace(canonicalPath))
	parentDir = filepath.Clean(strings.TrimSpace(parentDir))
	if path == "." || canonicalPath == "." || parentDir == "." || path == canonicalPath ||
		filepath.Dir(path) != parentDir || filepath.Dir(canonicalPath) != parentDir {
		return ErrRecoveryBranchNotCovered
	}
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok || !meta.Recovered {
		return ErrRecoveryBranchNotCovered
	}
	paths := []string{path, canonicalPath}
	sort.Strings(paths)
	guards := make(map[string]*SessionRemovalGuard, len(paths))
	for _, guardedPath := range paths {
		guard, guardErr := TryAcquireSessionRemovalGuard(guardedPath)
		if guardErr != nil {
			for _, held := range guards {
				held.Release()
			}
			return guardErr
		}
		guards[guardedPath] = guard
	}
	defer func() {
		for _, guard := range guards {
			guard.Release()
		}
	}()
	if !SessionContentCovers(canonicalPath, path) {
		return ErrRecoveryBranchNotCovered
	}
	key := filepath.Base(path)
	if !validRecoveryTrashKey(key) {
		return fmt.Errorf("invalid recovery session path")
	}
	stageDir, err := reserveRecoveryTrashStage(parentDir)
	if err != nil {
		return err
	}
	if err := prepareRecoveryTrashStage(path, key, stageDir); err != nil {
		return err
	}
	return finishRecoveryTrashStage(parentDir, path, key, stageDir, guards[path])
}

// ReparentRecoveryCanonical shortens a proved recovery chain to root ->
// canonical without rewriting either transcript. This preserves discovery for
// older versions after covered intermediate branches are moved to trash.
func ReparentRecoveryCanonical(canonicalPath, rootID, parentDir string) error {
	canonicalPath = filepath.Clean(strings.TrimSpace(canonicalPath))
	parentDir = filepath.Clean(strings.TrimSpace(parentDir))
	rootID = strings.TrimSpace(rootID)
	rootPath := filepath.Join(parentDir, rootID+".jsonl")
	if canonicalPath == "." || parentDir == "." || rootID == "" || filepath.Base(rootID) != rootID ||
		filepath.Dir(canonicalPath) != parentDir || canonicalPath == rootPath {
		return ErrRecoveryBranchNotCovered
	}
	paths := []string{canonicalPath, rootPath}
	sort.Strings(paths)
	guards := make([]*SessionRemovalGuard, 0, len(paths))
	for _, path := range paths {
		guard, err := TryAcquireSessionRemovalGuard(path)
		if err != nil {
			for _, held := range guards {
				held.Release()
			}
			return err
		}
		guards = append(guards, guard)
	}
	defer func() {
		for _, guard := range guards {
			guard.Release()
		}
	}()
	if !SessionContentCovers(canonicalPath, rootPath) {
		return ErrRecoveryBranchNotCovered
	}
	return UpdateBranchMeta(canonicalPath, false, func(meta *BranchMeta) error {
		if !meta.Recovered {
			return ErrRecoveryBranchNotCovered
		}
		meta.ParentID = rootID
		meta.RecoveryDepth = 1
		return nil
	})
}

// TrashRecoveryBranchForced archives a recovery branch the user has discarded by
// choosing another chain to keep, without requiring the winner to cover it.
//
// A merge after a main-side compaction routinely leaves copies that the winner does
// not contain: they hold turns from the branch that lost. Those turns are what the
// user decided against, and leaving the files behind keeps the session directory
// cluttered with branches nothing will ever read again. They go to the same
// recoverable .trash layout, so the decision is reversible.
func TrashRecoveryBranchForced(path, parentDir string) error {
	return trashCoveredRecoveryBranch(path, parentDir, false, true)
}

// TrashReclaimableRecoveryBranch is the background-GC variant. In addition to
// the same atomic coverage proof, it requires the branch to remain idle for the
// full grace period.
func TrashReclaimableRecoveryBranch(path, parentDir string) error {
	return trashCoveredRecoveryBranch(path, parentDir, true, false)
}

// sameSessionDirSpelling reports whether two cleaned directory spellings name
// the same directory. Windows filenames are case-insensitive, and the desktop
// legitimately produces two spellings for one session directory: the panel's
// scan face spells it as the directory exists on disk, while the path gate
// resolves it through WorkspaceSlug's case-folded form. Byte-comparing the two
// faces refused every panel-listed branch on such machines (tl1414 实测：副本
// 删除确认后静默无反应，「must be a direct child」拒绝只落在面板底部一行小
// 字里), so the containment check folds case where the platform does.
func sameSessionDirSpelling(a, b string) bool {
	if a == b {
		return true
	}
	return runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

func trashCoveredRecoveryBranch(path, parentDir string, requireIdle, force bool) error {
	path = filepath.Clean(strings.TrimSpace(path))
	parentDir = filepath.Clean(strings.TrimSpace(parentDir))
	if path == "." || parentDir == "." || !sameSessionDirSpelling(filepath.Dir(path), parentDir) {
		return fmt.Errorf("recovery branch must be a direct child of its session directory")
	}
	key := filepath.Base(path)
	// The sidecars share the copy's stem; without this check a forced sweep
	// would happily archive one as if it were a transcript, and the copy list
	// would offer it as a merge candidate. tl1652: classification goes through
	// the store's single source of truth so new audit sidecars (repairlog,
	// rewrite attribution journal) are excluded by construction.
	if !store.IsSessionTranscriptName(key) {
		return fmt.Errorf("invalid recovery session path")
	}

	// force skips the coverage proof at the guard too: the caller is a merge whose
	// user already chose the winner, and leaving the branch behind is what made
	// "merge" report copies it could never clean up. The locks still apply.
	//
	// A forced sweep skips the parent guard entirely, not just its coverage proof:
	// the guard's preconditions (recovered flag, digest, a resolvable parent id)
	// describe what background cleanup may assume, and damaged or exotic copies
	// fail them while the preview has already shown their content. The merge runs
	// under its own runtime mutation lock and takes the branch's removal guard
	// below, so moving the files into the recoverable .trash is safe without the
	// parent's locks.
	var parentGuard *SessionRemovalGuard
	if !force {
		guard, err := acquireRecoveryParentGuard(path, parentDir, false)
		if err != nil {
			return err
		}
		parentGuard = guard
		defer parentGuard.Release()
	}

	branchGuard, err := TryAcquireSessionRemovalGuard(path)
	if err != nil {
		return err
	}
	defer branchGuard.Release()
	if requireIdle {
		meta, ok, err := LoadBranchMeta(path)
		if err != nil || !ok || !recoveryBranchIdle(path, meta, time.Now(), RecoveryGCGracePeriod) {
			return ErrRecoveryBranchNotIdle
		}
	}
	// force marks a branch the user has explicitly discarded by choosing another
	// chain. The coverage proof exists so background cleanup can never hide work
	// on its own; a merge has just made that judgement explicitly, with the chain
	// that wins visible to the user beforehand. The branch still lands in the same
	// recoverable .trash layout, so the choice can be undone.
	if !force && !RecoveryBranchCoveredByParent(path, parentDir) {
		return ErrRecoveryBranchNotCovered
	}

	stageDir, err := reserveRecoveryTrashStage(parentDir)
	if err != nil {
		return err
	}
	// Keep the move invisible until every artifact is staged. Older Reasonix
	// versions ignore the non-session staging directory, while new versions can
	// finish it from the durable in-directory marker after a crash. Publishing is
	// one same-filesystem rename, so Desktop can never restore or purge a split
	// transcript/sidecar set.
	if err := prepareRecoveryTrashStage(path, key, stageDir); err != nil {
		return err
	}
	return finishRecoveryTrashStage(parentDir, path, key, stageDir, branchGuard)
}

func recoveryBranchIdle(path string, meta BranchMeta, now time.Time, grace time.Duration) bool {
	idleSince := meta.UpdatedAt
	if idleSince.IsZero() {
		info, err := os.Stat(path)
		if err != nil {
			return false
		}
		idleSince = info.ModTime()
	}
	return now.Sub(idleSince) >= grace
}

// reconcileRecoveryTrashPending completes an interrupted move left by the
// pre-staging recovery-trash protocol. Keep this compatibility path so users
// upgrading from an intermediate build do not strand its typed marker.
func reconcileRecoveryTrashPending(item CleanupPendingInfo) (bool, error) {
	operation := strings.TrimSpace(item.Meta.Operation)
	if !strings.HasPrefix(operation, recoveryTrashOperationPrefix) {
		return false, nil
	}
	itemName := strings.TrimPrefix(operation, recoveryTrashOperationPrefix)
	if itemName == "" || filepath.Base(itemName) != itemName || itemName == "." || itemName == ".." {
		return true, fmt.Errorf("invalid recovery trash target")
	}
	path := filepath.Clean(item.SessionPath)
	dir := filepath.Dir(path)
	key := filepath.Base(path)
	guard, err := TryAcquireSessionRemovalGuard(path)
	if err != nil {
		return true, err
	}
	defer guard.Release()
	return true, finishRecoveryTrashMove(dir, path, key, filepath.Join(dir, recoveryTrashDir, itemName), guard)
}

// reconcileRecoveryTrashStages completes the atomic staging protocol used by
// new runtimes. A staging directory is intentionally not a valid Desktop trash
// item: it has neither a session-shaped directory name nor .trash-meta.json.
// Once complete, the whole directory is renamed into place atomically.
func reconcileRecoveryTrashStages(dir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	root := filepath.Join(dir, recoveryTrashDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		itemDir := filepath.Join(root, entry.Name())
		if strings.Contains(itemDir, "..") {
			continue
		}
		if _, err := os.Stat(filepath.Join(itemDir, recoveryTrashPendingFile)); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			errs = append(errs, fmt.Errorf("inspect recovery trash stage %s: %w", itemDir, err))
			continue
		}
		if err := reconcileRecoveryTrashStage(dir, itemDir); err != nil {
			errs = append(errs, fmt.Errorf("reconcile recovery trash stage %s: %w", itemDir, err))
		}
	}
	return errors.Join(errs...)
}

func reconcileRecoveryTrashStage(dir, itemDir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	pending, err := readRecoveryTrashPending(itemDir)
	if err != nil {
		return err
	}
	key := strings.TrimSpace(pending.Key)
	if !validRecoveryTrashKey(key) {
		return fmt.Errorf("invalid recovery trash key")
	}
	stagedPath := filepath.Join(itemDir, key)
	staged, err := regularRecoveryTrashPath(stagedPath)
	if err != nil {
		return err
	}

	// A non-staging name means the atomic directory rename already succeeded;
	// only visibility metadata/final marker cleanup may remain.
	if !strings.HasPrefix(filepath.Base(itemDir), recoveryTrashStagingPrefix) {
		if !staged {
			return fmt.Errorf("published recovery trash item is missing transcript")
		}
		if _, err := os.Stat(filepath.Join(itemDir, recoveryTrashMetaFile)); err == nil {
			return clearRecoveryTrashPending(itemDir)
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := writeRecoveryTrashMetaExisting(itemDir, key); err != nil {
			if os.IsNotExist(err) {
				return nil // restored or purged after complete publication
			}
			return err
		}
		return clearRecoveryTrashPending(itemDir)
	}

	livePath := filepath.Join(dir, key)
	live, err := regularRecoveryTrashPath(livePath)
	if err != nil {
		return err
	}
	switch {
	case live && !staged:
		// The durable marker landed but the first rename did not. No session
		// artifact has moved, so discard the empty stage and let a later GC pass
		// revalidate coverage before trying again.
		return removeEmptyRecoveryTrashStage(itemDir)
	case live && staged:
		return fmt.Errorf("live and staged recovery transcripts both exist")
	case !live && !staged:
		return fmt.Errorf("recovery trash stage is missing transcript")
	}

	guard, err := TryAcquireSessionRemovalGuard(livePath)
	if err != nil {
		return err
	}
	defer guard.Release()
	return finishRecoveryTrashStage(dir, livePath, key, itemDir, guard)
}

func regularRecoveryTrashPath(path string) (bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("recovery trash path is not a regular file: %s", path)
	}
	return true, nil
}

func removeEmptyRecoveryTrashStage(itemDir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	entries, err := os.ReadDir(itemDir)
	if err != nil {
		return err
	}
	if len(entries) != 1 || entries[0].Name() != recoveryTrashPendingFile || entries[0].IsDir() {
		return fmt.Errorf("recovery trash stage contains artifacts without a transcript")
	}
	return os.RemoveAll(itemDir)
}

func reserveRecoveryTrashStage(dir string) (string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	root := filepath.Join(dir, recoveryTrashDir)
	// tl2296 path-injection barrier: guard the exact sink-reaching variable.
	if strings.Contains(root, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, recoveryTrashStagingPrefix)
}

func prepareRecoveryTrashStage(path, key, stageDir string) error {
	if err := writeRecoveryTrashPending(stageDir, key); err != nil {
		return err
	}
	return moveRecoveryTrashPath(path, filepath.Join(stageDir, key))
}

func finishRecoveryTrashStage(dir, path, key, stageDir string, guard *SessionRemovalGuard) error {
	report, err := moveRecoveryTrashArtifacts(dir, path, stageDir)
	if err != nil {
		return err
	}
	itemDir, err := publishRecoveryTrashStage(dir, key, stageDir)
	if err != nil {
		return err
	}
	if err := writeRecoveryTrashMetaExisting(itemDir, key); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		// A complete entry may be restored or purged as soon as it is published.
		// In that case there is nothing left for this producer to finalize.
		return guard.RemoveSidecarsAndRelease()
	}
	if err := clearRecoveryTrashPending(itemDir); err != nil {
		return err
	}
	logRecoveryTrashMove(dir, key, report)
	if err := ClearCleanupPending(path); err != nil {
		return err
	}
	return guard.RemoveSidecarsAndRelease()
}

// logRecoveryTrashMove is the deletion log's counting line (tl1442 requirement
// 3): the trash move itself answers 删了几文件/几目录/几侧车类别, for every
// caller of the family (desktop branch delete, conversation delete, background
// GC, CLI catalog) in one place. Stragglers already carried a Warn of their own
// when the sweep caught any.
func logRecoveryTrashMove(dir, key string, report recoveryTrashMoveReport) {
	LogTrashMoveCounts("agent: recovery branch artifacts trashed", dir, key, &report)
}

// LogTrashMoveCounts is the shared counting-log format (tl1442, tl1442-ext
// 同格式对账): files / dirs / categories / category_names / stragglers. Every
// deletion chain logs its move through this one function, so a single file
// deleted through any path reconciles against the same key vocabulary.
func LogTrashMoveCounts(msg, dir, key string, report *TrashMoveReport) {
	if report == nil {
		return
	}
	slog.Info(msg,
		"key", key,
		"dir", dir,
		"files", report.Files,
		"dirs", report.Dirs,
		"categories", len(report.Categories),
		"category_names", strings.Join(report.Categories, ","),
		"stragglers", len(report.Stragglers))
}

func publishRecoveryTrashStage(dir, key, stageDir string) (string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(stageDir, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", stageDir)
	}
	root := filepath.Join(dir, recoveryTrashDir)
	stem := strings.TrimSuffix(key, filepath.Ext(key))
	stamp := time.Now().UTC().UnixMilli()
	for i := range 1000 {
		name := key
		if i > 0 {
			name = fmt.Sprintf("%s-recovery-%d-%d", stem, stamp, i)
		}
		itemDir := filepath.Join(root, name)
		if _, err := os.Lstat(itemDir); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if err := os.Rename(stageDir, itemDir); err == nil {
			return itemDir, nil
		} else if _, statErr := os.Lstat(itemDir); statErr == nil {
			continue // another producer won this candidate
		} else if !os.IsNotExist(statErr) {
			return "", statErr
		} else {
			return "", err
		}
	}
	return "", fmt.Errorf("could not publish recovery trash target")
}

func writeRecoveryTrashPending(itemDir, key string) error {
	if !validRecoveryTrashKey(key) {
		return fmt.Errorf("invalid recovery trash key")
	}
	b, err := json.MarshalIndent(recoveryTrashPendingMeta{Key: key}, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.AtomicWriteFileStrict(filepath.Join(itemDir, recoveryTrashPendingFile), b, 0o644)
}

func readRecoveryTrashPending(itemDir string) (recoveryTrashPendingMeta, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return recoveryTrashPendingMeta{}, fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	b, err := os.ReadFile(filepath.Join(itemDir, recoveryTrashPendingFile))
	if err != nil {
		return recoveryTrashPendingMeta{}, err
	}
	var meta recoveryTrashPendingMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return recoveryTrashPendingMeta{}, err
	}
	return meta, nil
}

func clearRecoveryTrashPending(itemDir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	err := os.Remove(filepath.Join(itemDir, recoveryTrashPendingFile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func validRecoveryTrashKey(key string) bool {
	return key != "" && filepath.Base(key) == key && key != "." && key != ".." &&
		strings.HasSuffix(key, store.SessionTranscriptSuffix) && !strings.HasSuffix(key, store.SessionEventLogSuffix)
}

func reserveRecoveryTrashItemDir(dir, key string) (string, string, error) {
	root := filepath.Join(dir, recoveryTrashDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", "", err
	}
	stem := strings.TrimSuffix(key, filepath.Ext(key))
	for i := range 1000 {
		name := key
		if i > 0 {
			name = fmt.Sprintf("%s-recovery-%d-%d", stem, time.Now().UTC().UnixMilli(), i)
		}
		itemDir := filepath.Join(root, name)
		if err := os.Mkdir(itemDir, 0o755); err == nil {
			return name, itemDir, nil
		} else if !os.IsExist(err) {
			return "", "", err
		}
	}
	return "", "", fmt.Errorf("could not reserve recovery trash target")
}

func finishRecoveryTrashMove(dir, path, key, itemDir string, guard *SessionRemovalGuard) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	if err := os.MkdirAll(itemDir, 0o755); err != nil {
		return err
	}
	report, err := moveRecoveryTrashArtifacts(dir, path, itemDir)
	if err != nil {
		return err
	}
	if err := writeRecoveryTrashMeta(itemDir, key); err != nil {
		return err
	}
	// Keep the branch guard until the trash entry is complete and the hidden
	// marker is cleared. No runtime can bind the now-vacant live path in the
	// middle and inherit an incomplete cleanup state.
	if err := ClearCleanupPending(path); err != nil {
		return err
	}
	logRecoveryTrashMove(dir, key, report)
	return guard.RemoveSidecarsAndRelease()
}

func moveRecoveryTrashArtifacts(dir, path, itemDir string) (recoveryTrashMoveReport, error) {
	var report recoveryTrashMoveReport
	seen := make(map[string]bool)
	key := filepath.Base(path)
	stem := strings.TrimSuffix(key, store.SessionTranscriptSuffix)
	for _, src := range recoveryTrashSidecars(path) {
		moved, err := moveRecoveryTrashCounted(src, stem, itemDir, &report)
		if err != nil {
			return report, err
		}
		if moved {
			seen[filepath.Base(src)] = true
		}
	}
	// The stage protocol owns the transcript: prepareRecoveryTrashStage moved
	// it before this function ran, so it never matches the sweep below.
	seen[key] = true
	swept, err := sweepRecoveryTrashStragglers(dir, stem, runtimeHandleNames(path), itemDir, seen, &report)
	if err != nil {
		return report, err
	}
	if swept > 0 {
		// A straggler means the explicit inventory above missed a shape the
		// session directory actually carried — the same blacklist-style lesson
		// sessionBackupAllowlist recorded (task 1116). The sweep keeps deletion
		// correct; this line keeps the inventory honest.
		slog.Warn("agent: recovery branch trash swept stem-prefixed stragglers not in the sidecar inventory — extend store.SessionTrashSidecars",
			"key", key, "dir", dir, "names", strings.Join(report.Stragglers, ","))
	}
	if err := moveRecoverySubagentArtifacts(dir, path, itemDir, &report); err != nil {
		return report, err
	}
	sort.Strings(report.Categories)
	return report, nil
}

// recoveryTrashMoveReport counts what one recovery-trash move actually
// relocated, so the deletion log can answer 删了几文件/几目录/几侧车类别
// (tl1442 requirement 3) instead of a bare "deleted".
type recoveryTrashMoveReport struct {
	// Files counts regular-file entries moved out of the session directory
	// (sidecars, straggler sweeps, and subagent transcripts included).
	Files int
	// Dirs counts directory artifacts moved (checkpoints, jobs, inbox,
	// reminders, pre-repair backups, imgpack).
	Dirs int
	// Categories lists the distinct stem-relative suffixes that moved
	// ("jsonl.meta", "guardian.jsonl", "pre-repair-20261105T020006", …), so
	// the log names which sidecar families the branch actually carried.
	Categories []string
	// Stragglers names the stem-prefixed entries the catch-all sweep moved
	// because the explicit inventory did not list them. Empty in the steady
	// state; every non-empty run is an inventory gap to close.
	Stragglers []string
}

// TrashMoveReport is the exported name of the shared deletion-counting report.
// tl1442-ext wires the desktop main chain and merge-promote onto the same
// counting format as the recovery trash chain, so the report type travels with
// the exported move/sweep helpers below. The alias keeps every recovery-chain
// declaration and test valid unchanged.
type TrashMoveReport = recoveryTrashMoveReport

// MoveTrashArtifactTo moves one session-owned artifact to an explicit
// destination (the desktop trash bucket names entries after the session key,
// not after the live path), classifying it into the report. Missing sources
// are the normal case (a session carries only the sidecars its life produced)
// and count nothing. stem is the owning session stem used to name the
// category; an artifact whose base does not start with "stem." (defensive:
// should not happen for paths the inventory derives) falls back to its full
// base name.
func MoveTrashArtifactTo(src, dst, stem string, report *TrashMoveReport) (bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	info, err := os.Lstat(src)
	if os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := moveRecoveryTrashPath(src, dst); err != nil {
		return false, err
	}
	if info.IsDir() {
		report.Dirs++
	} else {
		report.Files++
	}
	report.Categories = append(report.Categories, StemRelativeSuffix(filepath.Base(dst), stem))
	return true, nil
}

// moveRecoveryTrashCounted moves src beside the staged transcript when it
// exists, classifying it into the report. Missing sources are the normal case
// (a branch carries only the sidecars its life produced) and count nothing.
// stem is the owning session stem used to name the category; an artifact whose
// base does not start with "stem." (defensive: should not happen for paths the
// inventory derives) falls back to its full base name.
func moveRecoveryTrashCounted(src, stem, itemDir string, report *recoveryTrashMoveReport) (bool, error) {
	return MoveTrashArtifactTo(src, filepath.Join(itemDir, filepath.Base(src)), stem, report)
}

// sweepRecoveryTrashStragglers moves every remaining session-directory entry
// that shares the branch's stem prefix ("stem." followed by anything) into the
// trash entry. The explicit inventory above covers every shape observed on
// disk or produced by code; the sweep is the structural guarantee that "deleted"
// means zero residue even for a shape invented after this list was written —
// the repair-time ".jsonl.bak-<stamp>-<tag>" copies the 2026-11-05 field
// measurement found are exactly such a shape. Runtime handles are excluded:
// the removal guard owns the lock/lease files (deleted atomically with its
// release) and the delayed-cleanup marker (cleared by ClearCleanupPending at
// the end of both finish paths).
//
// The stem+"." anchor cannot reach a sibling session: generated names continue
// with "-recovery-<hash>" or nothing, never with a dot, so another transcript
// (or its sidecars) never matches this prefix.
// runtimeHandleNames names the stem-prefixed entries the catch-all sweep must
// leave alone because a live owner manages them: the two lock files the removal
// guard holds (deleted atomically with its release), the lease identity record
// it deletes, and the delayed-cleanup marker ClearCleanupPending removes at the
// end of both finish paths.
func runtimeHandleNames(sessionPath string) map[string]bool {
	return TrashRuntimeHandleNames(sessionPath)
}

// TrashRuntimeHandleNames is the exported sweep-exclusion set: the lock files
// the removal guard deletes at its release, the lease identity record, and the
// delayed-cleanup marker ClearCleanupPending removes. Every chain that runs
// the stem-prefix catch-all sweep must exclude these names so the sweep never
// carries away a live owner's handles.
func TrashRuntimeHandleNames(sessionPath string) map[string]bool {
	base := func(p string) string { return filepath.Base(p) }
	return map[string]bool{
		base(store.SessionLockFile(sessionPath)):       true,
		base(store.SessionLeaseLock(sessionPath)):      true,
		base(store.SessionLeaseInfo(sessionPath)):      true,
		base(store.SessionCleanupPending(sessionPath)): true,
	}
}

func sweepRecoveryTrashStragglers(dir, stem string, excluded map[string]bool, itemDir string, seen map[string]bool, report *recoveryTrashMoveReport) (int, error) {
	return SweepTrashStragglers(dir, stem, excluded, itemDir, seen, report)
}

// SweepTrashStragglers moves every remaining session-directory entry that
// shares the stem prefix ("stem." followed by anything) into itemDir, counting
// the moves into report and naming them as Stragglers — the exported catch-all
// sweep the desktop main chain runs alongside the recovery trash chain. The
// stem+"." anchor cannot reach a sibling session: generated names continue
// with "-recovery-<hash>" or nothing, never with a dot, so another transcript
// (or its sidecars) never matches this prefix.
func SweepTrashStragglers(dir, stem string, excluded map[string]bool, itemDir string, seen map[string]bool, report *TrashMoveReport) (int, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return 0, fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(itemDir, "..") {
		return 0, fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	swept := 0
	for _, entry := range entries {
		name := entry.Name()
		if seen[name] || excluded[name] {
			continue
		}
		if !strings.HasPrefix(name, stem+".") {
			continue
		}
		src := filepath.Join(dir, name)
		moved, moveErr := moveRecoveryTrashCounted(src, stem, itemDir, report)
		if moveErr != nil {
			return swept, moveErr
		}
		if moved {
			report.Stragglers = append(report.Stragglers, name)
			swept++
		}
	}
	return swept, nil
}

// stemRelativeSuffix names an artifact by what follows its owning session stem:
// "<stem>.jsonl.meta" -> "jsonl.meta". This is the deletion log's category
// vocabulary — stable, self-maintaining, and equal to the rel keys
// sessionBackupAllowlist already uses. A base that does not carry the stem
// prefix falls back to the full name so the log never loses the entry.
func stemRelativeSuffix(base, stem string) string {
	return StemRelativeSuffix(base, stem)
}

// StemRelativeSuffix is the exported category namer shared by every deletion
// chain's counting log (tl1442 format): see stemRelativeSuffix.
func StemRelativeSuffix(base, stem string) string {
	prefix := stem + "."
	if strings.HasPrefix(base, prefix) && len(base) > len(prefix) {
		return base[len(prefix):]
	}
	return base
}

func prepareRecoveryTrashEntry(path, key, itemDir string) error {
	if err := writeRecoveryTrashMeta(itemDir, key); err != nil {
		return err
	}
	return moveRecoveryTrashPath(path, filepath.Join(itemDir, key))
}

func writeRecoveryTrashMeta(itemDir, key string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	meta := recoveryTrashMeta{Key: key, DeletedAt: time.Now().UnixMilli()}
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(itemDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(itemDir, recoveryTrashMetaFile), b, 0o644)
}

func writeRecoveryTrashMetaExisting(itemDir, key string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	meta := recoveryTrashMeta{Key: key, DeletedAt: time.Now().UnixMilli()}
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(itemDir, recoveryTrashMetaFile), b, 0o644)
}

// recoveryTrashSidecars lists every session-owned artifact that follows the
// transcript into the recoverable .trash. tl1442-ext (2026-11-07 用户裁决 A):
// the inventory itself moved to store.SessionTrashSidecars so the desktop main
// chain and merge-promote derive from the same single source — this wrapper
// only forwards, and the inventory-equality pin in recovery_gc_sidecars_test.go
// keeps the forwarding honest.
//
// Runtime handles (lock/lease files, cleanup-pending) and the staged
// transcript itself are intentionally not there — the removal guard and the
// stage protocol own them.
func recoveryTrashSidecars(path string) []string {
	return store.SessionTrashSidecars(path)
}

func moveRecoverySubagentArtifacts(dir, path, itemDir string, report *recoveryTrashMoveReport) error {
	artifacts, err := ListSubagentsByParent(dir, BranchID(path))
	if err != nil {
		return err
	}
	targetDir := filepath.Join(itemDir, "subagents")
	for _, artifact := range artifacts {
		stem := strings.TrimSuffix(filepath.Base(artifact.SessionPath), store.SessionTranscriptSuffix)
		paths := []string{artifact.SessionPath, artifact.MetaPath}
		paths = append(paths, store.SessionSidecarFiles(artifact.SessionPath)...)
		for _, src := range paths {
			if _, err := moveRecoveryTrashCounted(src, stem, targetDir, report); err != nil {
				return err
			}
		}
	}
	return nil
}

func moveRecoveryTrashPath(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	if strings.TrimSpace(src) == "" {
		return nil
	}
	if _, err := os.Lstat(src); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}
