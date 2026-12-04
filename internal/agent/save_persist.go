package agent

import (
	"crypto/sha256"
	"log/slog"
	"os"

	"reasonix/internal/fileutil"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

func (s *Session) markPersisted(path string, digest [sha256.Size]byte, version uint64, revision int64, rewriteVersion int, persistedView []provider.Message) {
	// Recovery-lane writes stay unpaired so writer-tail CAS stays disarmed.
	// tl2003 验收④：视图随基线一并登记——ownsWritableBaseline 的同 revision
	// 授权条款需要基线视图做内容亲缘判定（盲写防护），nil 视图会把该条款在
	// recovery 车道上永久焊死；unpaired 语义（writer-tail CAS 不武装）不变。
	s.setPersistedBaseline(path, digest, version, revision, true, true, rewriteVersion, persistedView)
}

// markPersistedFromLoad anchors a loaded ledger. It is not write-verified, so
// it never arms the snapshot no-op on its own; ledgerClean (任务 831②) reports
// that the sidecar's content digest matches the freshly decoded transcript, a
// precondition for the clean-load no-op alongside the repair/damage/truncation
// guards setPersistedBaseline checks. view is the on-disk transcript, or the
// pre-repair raw view when load-time normalization changed it.
func (s *Session) markPersistedFromLoad(path string, digest [sha256.Size]byte, version uint64, revision int64, rewriteVersion int, view []provider.Message, ledgerClean bool) {
	s.setPersistedBaselineWithLedger(path, digest, version, revision, true, false, rewriteVersion, view, ledgerClean)
}

// markPersistedRevisionUnknown records digest+version when the meta sidecar
// is unreadable. Revision CAS stays disarmed until a successful save.
func (s *Session) markPersistedRevisionUnknown(path string, digest [sha256.Size]byte, version uint64, rewriteVersion int, view []provider.Message) {
	s.setPersistedBaseline(path, digest, version, 0, false, false, rewriteVersion, view)
}

// healMissingPersistedBaseline is the tl1843 fail-closed assembly gate: a
// session holding a write path onto an existing ledger-backed transcript with
// no assembled baseline of its own ("empty ledger page") used to classify and
// write with the revision CAS disarmed — the 2026-11-26 rev_lag=6719 shape
// (desktop.log.4:5852, base_revision=0, fork trace base_digest=""). The gate
// assembles the baseline from the observed disk state BEFORE the write is
// classified, so no save can proceed from a baseline-less object anymore, and
// stamps one structured attribution WARN: the d4 scan (tl1831) could not
// attribute which entry skipped the load-time assembly, and that second-layer
// gap stays invisible without this anchor.
//
// The healed baseline is revisionUnknown + healedFromDisk, mirroring the torn
// sidecar degradation (markPersistedRevisionUnknown) minus the ancestry that
// a real load proves: the live transcript never descended from the observed
// disk content, so ownsPersistedState refuses it and the conflict identity
// keeps BaseDigest empty. saveVerified/cleanLoad stay false, so the no-op
// fast paths cannot arm on it either — the first save still runs in full and
// markCheckpointPersisted replaces the state with a verified one on landing.
//
// Availability: the heal itself cannot fail (both the transcript and the
// ledger were read successfully to reach it; their read failures error the
// save unchanged), so nothing that saved before is refused now — append-shaped
// writes still land, diverged writes still conflict, and the takeover ladders
// still see the same conflict shape (BaseRevision 0, DiskRevision unchanged).
func (s *Session) healMissingPersistedBaseline(path string, diskDigest [sha256.Size]byte, ledger sessionLedger, diskMessages, liveMessages int, nextVersion uint64) sessionPersistState {
	s.mu.RLock()
	priorPath := ""
	if s.persisted.ok {
		priorPath = s.persisted.path
	}
	authBound := s.writeAuth != nil
	rewriteVersion := s.rewriteVersion
	s.mu.RUnlock()
	prior := priorPath
	if prior == "" {
		prior = "(none)"
	}
	origin, pid := LedgerWriterOrigin(ledger.writer)
	slog.Warn("session: save with no assembled persist baseline; baseline healed to observed disk state (tl1843)",
		"path", canonicalSessionSavePath(path),
		"disk_revision", ledger.revision,
		"disk_messages", diskMessages,
		"disk_digest", ShortDigest(digestString(diskDigest)),
		"live_messages", liveMessages,
		"ledger_writer", ledger.writer,
		"ledger_writer_origin", origin,
		"ledger_writer_pid", pid,
		"prior_baseline_path", prior,
		"authority_bound", authBound,
		"session_version", nextVersion,
		"rewrite_version", rewriteVersion,
		"writer", SessionWriterID(),
	)
	s.setPersistedBaseline(path, diskDigest, nextVersion, 0, false, false, rewriteVersion, nil)
	s.mu.Lock()
	s.persisted.healedFromDisk = true
	s.mu.Unlock()
	return s.persistState(path)
}

func (s *Session) setPersistedBaseline(path string, digest [sha256.Size]byte, version uint64, revision int64, revisionKnown, saveVerified bool, rewriteVersion int, persistedView []provider.Message) {
	s.setPersistedBaselineWithLedger(path, digest, version, revision, revisionKnown, saveVerified, rewriteVersion, persistedView, false)
}

func (s *Session) setPersistedBaselineWithLedger(path string, digest [sha256.Size]byte, version uint64, revision int64, revisionKnown, saveVerified bool, rewriteVersion int, persistedView []provider.Message, ledgerClean bool) {
	cleanLoad := false
	if !saveVerified {
		// 任务 831②: a load-time baseline only arms the snapshot no-op when
		// the load came back clean AND the ledger sidecar agrees with the
		// decoded bytes. Any repair (normalizedDirty), damaged log, first-paint
		// tail truncation, or a stale ledger (the aftermath of an interrupted
		// save) means the first save must still run in full and heal it.
		// The repair flags are read before the saveVerified branch below
		// clears them.
		cleanLoad = ledgerClean && !s.normalizedDirty && !s.eventLogDamaged && !s.tailTruncated
	}
	// Baseline log tail for the no-op re-check (任务 831②). Stat before the
	// lock: the value is advisory, and the no-op path re-verifies both this
	// size and the ledger identity before it skips, so a racing append can at
	// worst cost one extra stat.
	// tl1373: the stat targets flow through the shared path sanitizer
	// (meaning-preserving normalization); identity strings below keep the
	// caller's original spelling.
	statPath := fileutil.SanitizeFilePath(path)
	baselineLogTail := int64(0)
	if info, err := os.Stat(store.SessionEventLog(statPath)); err == nil {
		baselineLogTail = info.Size()
	}
	// tl1281: the checkpoint size rides along for the tail-window snapshot
	// skip. Advisory like logTail — the skip re-verifies it before acting.
	baselineCheckpointBytes := int64(0)
	if info, err := os.Stat(statPath); err == nil && !info.IsDir() {
		baselineCheckpointBytes = info.Size()
	}
	s.mu.Lock()
	s.persisted = sessionPersistState{
		path:            canonicalSessionSavePath(path),
		digest:          digest,
		version:         version,
		revision:        revision,
		revisionKnown:   revisionKnown,
		saveVerified:    saveVerified,
		cleanLoad:       cleanLoad,
		logTail:         baselineLogTail,
		checkpointBytes: baselineCheckpointBytes,
		ok:              true,
	}
	if rewriteVersion > s.persistedRewriteVersion {
		s.persistedRewriteVersion = rewriteVersion
	}
	if persistedView != nil {
		s.persistedMessages = append([]provider.Message(nil), persistedView...)
		s.persistedViewPath = canonicalSessionSavePath(path)
	} else {
		s.persistedMessages = nil
		s.persistedViewPath = ""
	}
	if saveVerified {
		s.normalizedDirty = false
		s.rawMessages = nil
		s.eventLogDamaged = false
	}
	writer := s.writeWriterLocked()
	s.mu.Unlock()
	if writer != nil {
		writer.RecordBaseline(path, revision, digestString(digest), revisionKnown, baselineLogTail)
	}
}

// writeWriterLocked returns the SessionWriter behind the bound authority.
// Callers hold s.mu.
func (s *Session) writeWriterLocked() *SessionWriter {
	if s.writeAuth == nil {
		return nil
	}
	return s.writeAuth.writer
}

// syncWriterBaseline copies this session's persist ledger onto the bound
// writer so the first save after Bind can CAS against the event-log tail.
func (s *Session) syncWriterBaseline(path string) {
	if s == nil {
		return
	}
	st := s.persistState(path)
	s.mu.RLock()
	writer := s.writeWriterLocked()
	s.mu.RUnlock()
	if writer == nil || !st.ok || !st.revisionKnown {
		return
	}
	logTail := int64(0)
	if info, err := os.Stat(store.SessionEventLog(fileutil.SanitizeFilePath(path))); err == nil {
		logTail = info.Size()
	}
	writer.RecordBaseline(path, st.revision, digestString(st.digest), true, logTail)
}
