package agent

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/provider"
)

// writeRecoveryBranchAtPath persists one bounded recovery lane. collision is
// true only when path already contains content this Session did not persist;
// callers rotate lanes instead of overwriting that independent transcript.
func (s *Session) writeRecoveryBranchAtPath(
	path string,
	opts RecoveryBranchOptions,
	msgs []provider.Message,
	digest [sha256.Size]byte,
	version uint64,
	rewriteVersion int,
	preview string,
	turns int,
	digestText string,
	recoveryDepth int,
	shutdown bool,
) (RecoveryBranchInfo, bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return RecoveryBranchInfo{}, false, fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	// 946: the in-process wait is bounded like every other save-path lock
	// acquisition; the ErrSessionFileLockHeld wrap keeps the caller's
	// degrade-one-more-lane machinery engaged.
	unlockPath, err := lockSessionSavePath(path, "recovery")
	if err != nil {
		return RecoveryBranchInfo{}, false, fmt.Errorf("lock recovery session path: %w", err)
	}
	defer unlockPath()
	unlockFile, err := lockSessionFile(path)
	if err != nil {
		return RecoveryBranchInfo{}, false, fmt.Errorf("lock recovery session file: %w", err)
	}
	defer unlockFile()
	if loaded, loadErr := loadSessionUnlocked(path); loadErr == nil && loaded != nil {
		existingDigest, digestErr := digestSessionMessages(loaded.Snapshot())
		if digestErr != nil {
			return RecoveryBranchInfo{}, false, digestErr
		}
		if bytes.Equal(existingDigest[:], digest[:]) {
			unlockMeta, lockErr := LockSessionMetaPath(path)
			if lockErr != nil {
				return RecoveryBranchInfo{}, false, lockErr
			}
			defer unlockMeta()
			if _, err := copyValidContextProjection(opts.OriginalPath, path, msgs); err != nil {
				slog.Warn("session: recovery branch did not inherit context projection", "path", path, "err", err)
			}
			meta, err := s.saveRecoveryBranchMetaLocked(path, opts, preview, turns, digestText, recoveryDepth, true)
			if err != nil {
				return RecoveryBranchInfo{}, false, err
			}
			if err := writeSessionEventIndex(path, msgs, digest, meta.Revision); err != nil {
				slog.Warn("session: keeping recovery branch after event index write failure", "path", path, "err", err)
			}
			if err := refreshSessionDisplayIndex(path, msgs, digest, meta.Revision, -1); err != nil {
				slog.Warn("session: keeping recovery branch after display index write failure", "path", path, "err", err)
			}
			s.markPersisted(path, digest, version, meta.Revision, rewriteVersion)
			return RecoveryBranchInfo{Path: path, Digest: digestText, Existing: true, Meta: meta, Preview: preview, Turns: turns}, false, nil
		}
		state := s.persistState(path)
		if !state.ok || !bytes.Equal(state.digest[:], existingDigest[:]) {
			return RecoveryBranchInfo{}, true, nil
		}
	} else if loadErr != nil && !os.IsNotExist(loadErr) {
		return RecoveryBranchInfo{}, false, loadErr
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return RecoveryBranchInfo{}, false, fmt.Errorf("create recovery session dir: %w", err)
	}
	unlockMeta, err := LockSessionMetaPath(path)
	if err != nil {
		return RecoveryBranchInfo{}, false, err
	}
	defer unlockMeta()
	meta, err := s.prepareRecoveryBranchMetaLocked(path, opts, preview, turns, digestText, recoveryDepth, false)
	if err != nil {
		return RecoveryBranchInfo{}, false, err
	}
	probe, err := probeSessionEventLog(path)
	if err != nil {
		return RecoveryBranchInfo{}, false, err
	}
	if probe.native {
		if err := writeRecoveryEventLog(path, msgs, digest, meta.Revision, shutdown); err != nil {
			return RecoveryBranchInfo{}, false, err
		}
	}
	if err := writeSessionMessages(path, msgs); err != nil {
		return RecoveryBranchInfo{}, false, err
	}
	if _, err := copyValidContextProjection(opts.OriginalPath, path, msgs); err != nil {
		slog.Warn("session: recovery branch did not inherit context projection", "path", path, "err", err)
	}
	if err := saveBranchMeta(path, meta, true); err != nil {
		return RecoveryBranchInfo{}, false, err
	}
	if err := writeSessionEventIndex(path, msgs, digest, meta.Revision); err != nil {
		slog.Warn("session: keeping recovery branch after event index write failure", "path", path, "err", err)
	}
	if err := refreshSessionDisplayIndex(path, msgs, digest, meta.Revision, -1); err != nil {
		slog.Warn("session: keeping recovery branch after display index write failure", "path", path, "err", err)
	}
	s.markPersisted(path, digest, version, meta.Revision, rewriteVersion)
	return RecoveryBranchInfo{Path: path, Digest: digestText, Meta: meta, Preview: preview, Turns: turns}, false, nil
}

// CopyValidContextProjection copies a parent's projection to this session's
// path only when the covered canonical prefix still matches. Forks use it to
// preserve compacted context without borrowing stale parent history.
func (s *Session) CopyValidContextProjection(originalPath, targetPath string) (bool, error) {
	if s == nil {
		return false, nil
	}
	return copyValidContextProjection(originalPath, targetPath, s.Snapshot())
}

func copyValidContextProjection(originalPath, targetPath string, msgs []provider.Message) (bool, error) {
	if _, ok, err := LoadCompactionState(targetPath); err != nil {
		return false, err
	} else if ok {
		return false, nil
	}
	st, ok, err := LoadCompactionState(originalPath)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	migratePromotedCoveredPrefixHash(&st, msgs)
	n := st.Projection.CoveredCount
	if len(st.Projection.Messages) == 0 || n <= 0 || n > len(msgs) ||
		st.Projection.CoveredPrefixHash == "" ||
		coveredPrefixHash(msgs, n) != st.Projection.CoveredPrefixHash {
		return false, nil
	}
	// tl1651 主修①: an inherited sidecar starts its own lifecycle at the copy.
	// SaveCompactionState only fills UpdatedAt when it is zero, so the copy used
	// to carry the PARENT's timestamp verbatim — the 20261117 incident read
	// "sidecar_updated_at=2026-10-26" in a session created 2026-11-15 and the
	// inheritance trail (fork/recovery-copy via this helper) was invisible,
	// which read exactly like a cross-session sidecar leak. Restamping the
	// timestamp and logging the transplant keeps the design guarantee (each
	// session owns ONE sidecar file, still path-derived) while making an
	// inherited fold attributable.
	inheritedAt := st.UpdatedAt
	st.UpdatedAt = time.Now().UTC()
	if err := SaveCompactionState(targetPath, st); err != nil {
		return false, err
	}
	// tl2257 写口对账断言（只观测）：fork/recovery 继承（graft）的 sidecar
	// 落盘出口（继承本身已过 covered-prefix hash 门，此处为出口侧观测）。
	auditProjectionWriteExit(targetPath, "projection_graft", st, msgs)
	slog.Info("agent: context projection inherited from parent session",
		"writer", SessionWriterID(),
		"source", originalPath,
		"target", targetPath,
		"covered_count", n,
		"inherited_updated_at", inheritedAt.UTC().Format(time.RFC3339Nano))
	return true, nil
}

// healEmptyCheckpointFromWAL rebuilds a missing or 0-byte checkpoint from its
// own valid event log. Healthy checkpoints return before probing the WAL.
func healEmptyCheckpointFromWAL(path string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	info, statErr := os.Stat(path)
	needHeal := statErr != nil && os.IsNotExist(statErr)
	if statErr == nil {
		needHeal = info.Size() == 0
	}
	if !needHeal {
		return nil
	}
	probe, err := probeSessionEventLog(path)
	if err != nil {
		return err
	}
	if !probe.native || probe.size <= 0 || probe.futureSchema {
		return nil
	}
	msgs, fromEvents, damaged, err := loadSessionMessages(path)
	if err != nil || !fromEvents || damaged || len(msgs) == 0 {
		return nil
	}
	if err := writeSessionMessages(path, msgs); err != nil {
		return fmt.Errorf("rebuild checkpoint from WAL: %w", err)
	}
	return nil
}
