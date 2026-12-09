package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

type SessionListingRepairStatus string

const (
	SessionListingRepairApplied        SessionListingRepairStatus = "applied"
	SessionListingRepairAlreadyCurrent SessionListingRepairStatus = "already_current"
	SessionListingRepairSourceChanged  SessionListingRepairStatus = "source_changed"
	SessionListingRepairDamaged        SessionListingRepairStatus = "damaged"
	SessionListingRepairUnsupported    SessionListingRepairStatus = "unsupported"
)

var ErrSessionListingRepairBusy = errors.New("session listing repair source is busy")

// SessionListingRepairResult describes one convergent repair attempt. Preview
// and Turns are safe to publish only for applied/already_current results.
type SessionListingRepairResult struct {
	Status             SessionListingRepairStatus
	Preview            string
	Turns              int
	LedgerRepaired     bool
	ContentFingerprint string
	MetaFingerprint    string
}

// SessionListingGeneration identifies the transcript/event-log generation and
// its metadata sidecar while all writer locks for the session remain held.
type SessionListingGeneration struct {
	ContentFingerprint string
	MetaFingerprint    string
}

// TryLockSessionListingGeneration fences catalog publication against a
// foreground writer. The caller must invoke the returned unlock function.
func TryLockSessionListingGeneration(path string) (SessionListingGeneration, func(), error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return SessionListingGeneration{}, nil, fmt.Errorf("empty session path")
	}
	unlock, err := lockSessionListingRepair(path)
	if err != nil {
		return SessionListingGeneration{}, nil, err
	}
	return SessionListingGeneration{
		ContentFingerprint: sessionListingCatalogContentFingerprint(path),
		MetaFingerprint:    sessionListingCatalogFileFingerprint(BranchMetaPath(path)),
	}, unlock, nil
}

// RepairSessionListingProjection repairs one session generation while holding
// only that session's save/file/meta locks. Foreground saves win immediately;
// callers persist a retry instead of waiting behind active work.
//
// Task 206 (T2): the full-transcript decode of the replay branch runs outside
// those locks - only the fingerprint re-check and the write-back are locked,
// and the before/after fingerprints act as the CAS fence (checked once after
// the decode, once right after the locks are taken).
func RepairSessionListingProjection(ctx context.Context, path string) (result SessionListingRepairResult, resultErr error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return SessionListingRepairResult{}, fmt.Errorf("empty session path")
	}
	// 任务 1071：分类闸门。只有真正的转录文件才允许进入「读入→重写」的投影
	// 修复通路。此前 .repairlog.jsonl（修复日志侧车）被 IsSessionTranscriptName
	// 误判为会话（见 store 分类排除），于是 catalog 修复队列把它当转录读入、
	// 再经 writeSessionMessagesContext 原子重写为「只剩 role 字段」的消息行——
	// 审计记录被清成 {"role":""}。防御纵深：即便旧版本 catalog 队列仍塞进了
	// 这类路径，这里也直接拒绝，绝不重写侧车。
	if !store.IsSessionTranscriptName(filepath.Base(path)) {
		return SessionListingRepairResult{Status: SessionListingRepairUnsupported}, nil
	}
	if err := ctx.Err(); err != nil {
		return SessionListingRepairResult{}, err
	}
	// Task 206 (T4): trash entries are storage the user chose to keep. The
	// repair worker must never spend its slot decoding them; users repair them
	// lazily through preview/restore, which loads via the main path anyway.
	if SessionPathInTrash(path) {
		return SessionListingRepairResult{Status: SessionListingRepairUnsupported}, nil
	}
	unlock, err := lockSessionListingRepair(path)
	if err != nil {
		return SessionListingRepairResult{}, err
	}
	// Audit M3 (rework, option B): the outer function has named results, so this
	// single defer is the one authoritative fingerprint fill-in for every exit
	// path — index hit, SourceChanged, damaged, and the replay commit alike.
	// Inner helpers use anonymous returns, so defers there never reach the
	// caller; keep the fill-in in exactly this one place.
	defer func() {
		result.ContentFingerprint = sessionListingCatalogContentFingerprint(path)
		result.MetaFingerprint = sessionListingCatalogFileFingerprint(BranchMetaPath(path))
	}()
	// Audit M1: load the branch meta under the repair locks so the RMW window
	// matches the rest of the meta sidecars; the read is cheap.
	meta, metaOK, err := LoadBranchMeta(path)
	if err != nil {
		unlock()
		if isDamagedSessionRepairError(err) {
			return SessionListingRepairResult{Status: SessionListingRepairDamaged}, nil
		}
		return SessionListingRepairResult{}, err
	}
	if !metaOK {
		meta = BranchMeta{ID: BranchID(path)}
	}
	var handled bool
	// Audit M2: the index branch is cheap, but release the locks via defer so a
	// panic inside the index repair cannot strand the per-path locks.
	func() {
		defer unlock()
		result, handled, err = repairSessionListingFromIndex(path, meta)
	}()
	if handled || err != nil {
		return result, err
	}
	// tl1459: the replay branch exists to rewrite the CAS ledger and costs a
	// full transcript decode. A session with a live lease holder owns its
	// ledger (see commitSessionListingReplay) and republishes its own listing
	// on its next save, so it is parked as busy before the decode — without
	// this, every 30s busy retry re-decoded an open multi-megabyte session.
	// The commit-side check stays as the guard against a lease acquired
	// between here and the locked write.
	//
	// tl1485d: the busy park has one hole that keeps an open conversation on
	// "1 个月" for the whole life of its lease — the frozen-stamp stock (collab/
	// detached appends whose UpdatedAt never moved) never reaches the replay
	// settle, and the same appends mean the session never saves again, so the
	// "its own saves heal it" assumption behind the yield never fires either.
	// When the tail probe shows the stamp frozen BELOW the transcript (behind,
	// with no ahead evidence), raise it with the same raise-only, message-level
	// discipline the save funnel uses — zero ledger fields touched, so the
	// tl1459 write-authority contract is unaffected. With a fresh listing
	// projection the row certifies as applied (the same standard the index
	// branch's AlreadyCurrent uses); with stale counts the stamp still settles
	// but the row stays busy — the counts belong to the replay. Ahead rows
	// keep the yield: dropping a stamp under a live writer without the full
	// decode stays out of scope. Converges: once the stamp is settled the
	// probe reports no mismatch and the cheap busy park resumes.
	if sessionLedgerOwnedByLiveWriter(path) {
		if behind, ahead := SessionListingActivityMismatch(path, meta.UpdatedAt); behind && !ahead {
			settled, err := settleSessionListingActivityFromTail(path)
			if err != nil {
				return SessionListingRepairResult{}, err
			}
			if settled && sessionListingProjectionFresh(meta.SchemaVersion, meta.Turns, meta.Revision,
				meta.ListingRevision, meta.ContentDigest, meta.ListingContentDigest) {
				return SessionListingRepairResult{Status: SessionListingRepairApplied, Preview: meta.Preview, Turns: meta.Turns}, nil
			}
		}
		return SessionListingRepairResult{}, ErrSessionListingRepairBusy
	}
	return repairSessionListingFromReplay(ctx, path, meta, result)
}

// sessionLedgerOwnedByLiveWriter reports whether a live runtime — this process
// or another — holds path's session lease. A crashed holder's OS lock is free,
// so its session reads as unowned and the repair heals it as before.
func sessionLedgerOwnedByLiveWriter(path string) bool {
	return SessionLeaseHeldByCurrentRuntime(path) || SessionLeaseHeldByOtherRuntime(path)
}

func lockSessionListingRepair(path string) (func(), error) {
	unlockSave, ok := tryLockSessionSavePath(path, "repair:listing")
	if !ok {
		return nil, ErrSessionListingRepairBusy
	}
	unlockFile, err := tryLockSessionFile(path)
	if err != nil {
		unlockSave()
		if errors.Is(err, ErrSessionFileLockHeld) {
			return nil, ErrSessionListingRepairBusy
		}
		return nil, err
	}
	unlockMeta, ok, err := tryLockSessionMetaPath(path)
	if err != nil {
		unlockFile()
		unlockSave()
		return nil, err
	}
	if !ok {
		unlockFile()
		unlockSave()
		return nil, ErrSessionListingRepairBusy
	}
	return func() { unlockMeta(); unlockFile(); unlockSave() }, nil
}

func repairSessionListingFromIndex(path string, meta BranchMeta) (SessionListingRepairResult, bool, error) {
	preview, turns, ok, unsupported, err := indexedSessionListing(path, meta)
	if err != nil {
		return SessionListingRepairResult{}, true, err
	}
	if unsupported {
		return SessionListingRepairResult{Status: SessionListingRepairUnsupported}, true, nil
	}
	if !ok {
		return SessionListingRepairResult{}, false, nil
	}
	// tl1485b: counts can be perfectly current while the activity stamp is
	// still hours ahead of the transcript (the dead meta-only pump).
	// tl1485c: the mirror stock form is equally real — a stamp frozen BELOW the
	// transcript's own newest message (collab/detached appends whose UpdatedAt
	// never moved). The index branch has no message-level times for any of its
	// outcomes — the AlreadyCurrent short-circuit and the counts fix alike — so
	// the two-way probe hands the row to the replay branch, whose full decode
	// settles the stamp exactly in whichever direction it diverges (raise-only
	// for behind, drop-to-message for ahead); the probe only gates whether the
	// decode is worth it. Without the behind arm the AlreadyCurrent short-
	// circuit certified counts while preserving the frozen "1 个月" stamp
	// forever (2026-11-08 二轮打回).
	if behind, ahead := SessionListingActivityMismatch(path, meta.UpdatedAt); behind || ahead {
		return SessionListingRepairResult{}, false, nil
	}
	if sessionListingProjectionFresh(meta.SchemaVersion, meta.Turns, meta.Revision,
		meta.ListingRevision, meta.ContentDigest, meta.ListingContentDigest) &&
		meta.Preview == preview && meta.Turns == turns {
		return SessionListingRepairResult{Status: SessionListingRepairAlreadyCurrent, Preview: preview, Turns: turns}, true, nil
	}
	meta.Preview, meta.Turns, meta.SchemaVersion = preview, turns, BranchMetaCountsVersion
	stampSessionListingProjection(&meta)
	if err := saveBranchMeta(path, meta, false); err != nil {
		return SessionListingRepairResult{}, true, err
	}
	return SessionListingRepairResult{Status: SessionListingRepairApplied, Preview: preview, Turns: turns}, true, nil
}

// repairSessionListingFromReplay decodes the transcript without holding the
// save/file/meta locks (Task 206 T2) and hands the result to the locked commit
// half. result carries the caller's named returns so the fingerprint fill-in
// keeps working on every early exit.
func repairSessionListingFromReplay(ctx context.Context, path string, meta BranchMeta, result SessionListingRepairResult) (SessionListingRepairResult, error) {
	// Fingerprint fill-in lives in the outer named-result function (audit M3
	// rework): defers here cannot reach the caller through anonymous returns.
	before, err := sessionRepairContentFingerprint(path)
	if err != nil {
		return SessionListingRepairResult{}, err
	}
	msgs, state, repairable, err := loadSessionDisplayMessagesContextUnlocked(ctx, path)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return SessionListingRepairResult{}, ctxErr
		}
		if isUnsupportedSessionRepairError(err) {
			return SessionListingRepairResult{Status: SessionListingRepairUnsupported}, nil
		}
		if isDamagedSessionRepairError(err) {
			return SessionListingRepairResult{Status: SessionListingRepairDamaged}, nil
		}
		return SessionListingRepairResult{}, err
	}
	if !repairable {
		return SessionListingRepairResult{Status: SessionListingRepairDamaged}, nil
	}
	if err := ctx.Err(); err != nil {
		return SessionListingRepairResult{}, err
	}
	after, err := sessionRepairContentFingerprint(path)
	if err != nil {
		return SessionListingRepairResult{}, err
	}
	if before != after {
		return SessionListingRepairResult{Status: SessionListingRepairSourceChanged}, nil
	}
	return commitSessionListingReplay(ctx, path, meta, before, msgs, state, result)
}

// commitSessionListingReplay is the locked half of the replay repair: it re-
// checks the CAS fence now that the locks are held, then publishes the decoded
// transcript. Extracted so the SourceChanged path stays unit-testable without
// racing a real decoder.
func commitSessionListingReplay(ctx context.Context, path string, meta BranchMeta, before string, msgs []provider.Message, state PersistedState, result SessionListingRepairResult) (SessionListingRepairResult, error) {
	unlock, err := lockSessionListingRepair(path)
	if err != nil {
		return SessionListingRepairResult{}, err
	}
	defer unlock()
	// The old fingerprint defer here was removed (audit M3 rework): this
	// function returns anonymously, so it never reached the caller. The outer
	// named-result defer is the single fill-in point.
	// Second CAS fence: the source may have changed between the unlocked decode
	// and this locked critical section.
	after, err := sessionRepairContentFingerprint(path)
	if err != nil {
		return SessionListingRepairResult{}, err
	}
	if before != after {
		return SessionListingRepairResult{Status: SessionListingRepairSourceChanged}, nil
	}

	preview, turns := SessionPreviewFromMessages(msgs)
	meta.RecentExcerpts = SessionRecentExcerptsFromMessages(msgs, recentExcerptCount)
	ledgerCurrent := meta.Revision > 0 && strings.TrimSpace(meta.ContentDigest) == state.DigestHex
	if meta.Recovered && strings.TrimSpace(meta.RecoveryDigest) != state.DigestHex {
		ledgerCurrent = false
	}
	ledgerRepaired := !ledgerCurrent
	if ledgerRepaired && sessionLedgerOwnedByLiveWriter(path) {
		// tl1459: a live writer holds this session's lease, so its in-memory
		// transcript is the authoritative side of any digest disagreement and
		// its own saves heal a stale ledger (save's ledgerStale path). Bumping
		// the CAS revision under it revoked the "write authority + unchanged
		// revision" ownership its next rewrite relied on: the 2026-11-06
		// early-stop incident logged four "dead writer" takeovers and one fork,
		// all with disk_writer=self_process, all caused by this repair. Yield
		// without writing anything; the catalog parks the row as busy and
		// repairs it once the session is released.
		slog.Debug("session: listing repair yields the ledger to a live writer",
			"path", path, "revision", meta.Revision)
		return SessionListingRepairResult{}, ErrSessionListingRepairBusy
	}
	if ledgerRepaired {
		meta.Revision = max(int64(1), meta.Revision+1)
		meta.ContentDigest = state.DigestHex
		if meta.Recovered || strings.TrimSpace(meta.RecoveryDigest) != "" {
			meta.RecoveryDigest = state.DigestHex
		}
		meta.WriterID = SessionWriterID()
	}
	meta.Preview = preview
	meta.Turns = turns
	meta.SchemaVersion = BranchMetaCountsVersion
	stampSessionListingProjection(&meta)
	// tl1485: the repair replay decodes the transcript anyway — heal existing
	// frozen UpdatedAt values with the same message-derived activity the commit
	// funnel publishes, so a session the user has not touched since the bug
	// repairs its sidebar time instead of waiting for its next message.
	// tl1485b: settle extends the same full-decode evidence to the stock heal
	// of the other direction — stamps the dead meta-only pump inflated hours
	// above the transcript drop back to the newest message time. Raise-only in
	// the save funnel stays untouched: a commit carries fresh messages and
	// their raise already overwrites any older inflation.
	settleSessionListingActivity(&meta, msgs)

	// The display index ranges describe the compatibility JSONL exactly, so
	// refresh it from this single authoritative replay before publishing meta.
	if err := writeSessionMessagesContext(ctx, path, msgs); err != nil {
		return SessionListingRepairResult{}, fmt.Errorf("write session display read model: %w", err)
	}
	if err := refreshSessionEventIndexContext(ctx, path, msgs, state.Digest, meta.Revision); err != nil {
		return SessionListingRepairResult{}, err
	}
	idx, err := BuildSessionDisplayIndexContext(ctx, msgs, meta.Revision, true, state.Digest)
	if err != nil {
		return SessionListingRepairResult{}, fmt.Errorf("encode session display index: %w", err)
	}
	if err := WriteSessionDisplayIndexContext(ctx, store.SessionDisplayIndex(path), idx); err != nil {
		return SessionListingRepairResult{}, err
	}
	if err := saveBranchMetaContext(ctx, path, meta, false); err != nil {
		return SessionListingRepairResult{}, err
	}
	if ledgerRepaired {
		// tl1459: a repaired ledger is a CAS revision this process wrote
		// without a save. Record it in the tl1443 commit trace so a live
		// writer that later conflicts on this revision names the repair
		// (peer_trigger=listing_repair) instead of "not_traced" — the
		// 2026-11-06 early-stop incident spent a day on exactly that blank.
		noteLedgerCommit(path, meta.Revision, state.Digest)
	}
	return SessionListingRepairResult{
		Status: SessionListingRepairApplied, Preview: preview, Turns: turns, LedgerRepaired: ledgerRepaired,
	}, nil
}

// sessionTrashDirName matches the desktop trash layout (desktop/sessions.go
// sessionTrashDir); this package cannot import package main.
const sessionTrashDirName = ".trash"

// SessionPathInTrash reports whether any segment of the cleaned path is the
// session trash directory. Exported for the sessioncatalog, whose repair queue
// must skip trash entries for the same reason (Task 206 T4).
func SessionPathInTrash(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	for _, seg := range strings.Split(filepath.ToSlash(filepath.Clean(path)), "/") {
		if seg == sessionTrashDirName {
			return true
		}
	}
	return false
}

func indexedSessionListing(path string, meta BranchMeta) (preview string, turns int, ok, unsupported bool, err error) {
	digest := strings.TrimSpace(meta.ContentDigest)
	if meta.Revision <= 0 || digest == "" || meta.Recovered && strings.TrimSpace(meta.RecoveryDigest) != digest {
		return "", 0, false, false, nil
	}
	idx, err := LoadSessionDisplayIndex(store.SessionDisplayIndex(path))
	if err != nil || idx == nil || !idx.ListingPreviewKnown || !idx.RevisionKnown ||
		idx.Revision != meta.Revision || idx.ContentDigest != digest {
		return "", 0, false, false, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", 0, false, false, err
	}
	if info.IsDir() || info.Size() != idx.TranscriptSize {
		return "", 0, false, false, nil
	}
	indexInfo, err := os.Stat(store.SessionDisplayIndex(path))
	if err != nil || !indexInfo.ModTime().After(SessionContentModTime(path)) {
		return "", 0, false, false, nil
	}
	probe, err := probeSessionEventLog(path)
	if err != nil {
		return "", 0, false, false, err
	}
	if probe.futureSchema {
		return "", 0, false, true, nil
	}
	if probe.native && probe.size > 0 {
		eventIdx, err := readSessionEventIndex(path)
		if err != nil || eventIdx == nil || eventIdx.LogSize != probe.size ||
			eventIdx.Revision != meta.Revision || eventIdx.ContentDigest != digest ||
			eventIdx.MessageCount != idx.MessageCount {
			return "", 0, false, false, nil
		}
		eventInfo, eventErr := os.Stat(store.SessionEventIndex(path))
		logInfo, logErr := os.Stat(store.SessionEventLog(path))
		if eventErr != nil || logErr != nil || !eventInfo.ModTime().After(logInfo.ModTime()) {
			return "", 0, false, false, nil
		}
	}
	return idx.ListingPreview, idx.AuthoredTurns, true, false, nil
}

func sessionRepairContentFingerprint(path string) (string, error) {
	h := sha256.New()
	for _, artifact := range []string{path, store.SessionEventLog(path)} {
		info, err := os.Stat(artifact)
		if err != nil {
			if os.IsNotExist(err) {
				_, _ = fmt.Fprintf(h, "missing\x00")
				continue
			}
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%d\x00%d\x00%d\x00", info.Size(), info.ModTime().UnixNano(), info.Mode())
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func sessionListingCatalogFileFingerprint(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

func sessionListingCatalogContentFingerprint(path string) string {
	return sessionListingCatalogFileFingerprint(path) + "|" + sessionListingCatalogFileFingerprint(store.SessionEventLog(path))
}

func isUnsupportedSessionRepairError(err error) bool {
	return errors.Is(err, ErrSessionReplayLimitExceeded) ||
		strings.Contains(err.Error(), "unsupported schema") ||
		strings.Contains(err.Error(), "supports up to") ||
		strings.Contains(err.Error(), "unsupported event type")
}

func isDamagedSessionRepairError(err error) bool {
	text := err.Error()
	return strings.Contains(text, "decode session transcript") ||
		strings.Contains(text, "decode session event log") ||
		strings.Contains(text, "decode ")
}
