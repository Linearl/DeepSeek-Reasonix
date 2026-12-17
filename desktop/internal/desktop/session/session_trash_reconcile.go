package session

// 迁移自根（tl2011 S2c，trash 对账族；topic 索引/标记失效与 topic 残留清除经 host hook 注入）；分层归属=域服务。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/agent"
)

func ReconcileDesktopTrashSessionArtifacts(dir, sessionPath, key string) error {
	// Hold the removal guard across the whole move so no runtime can acquire
	// the session (or save into it) while its artifacts are relocated; the
	// lock sidecars are deleted atomically with the guard release.
	guard, err := AcquireSessionRemovalGuardForOp("cleanup_pending_reconcile", sessionPath)
	if err != nil {
		return err
	}
	return TrashSessionArtifactsWithGuard(dir, sessionPath, key, guard)
}

func TrashSessionArtifactsWithGuard(dir, sessionPath, key string, guard *agent.SessionRemovalGuard) error {
	if guard == nil {
		return ErrSessionBusyElsewhere
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(sessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(key, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", key)
	}
	// tl1429b: the transcript is already gone — a previous archive moved it
	// and the caller (the cleanup-pending reconcile) is re-trashing residue.
	// When NO bucket holds the transcript yet (the unique-bucket form), a
	// fresh allocation here minted a second, transcript-less record (the
	// package-78 double trash entry) while the first one stayed stuck behind
	// its own missing meta — tear the leftover sidecars instead. A bucket
	// that DOES hold the transcript keeps the flow below: remaining sidecars
	// move into it so a later restore brings them back (the committed
	// partial-move form).
	if _, statErr := os.Stat(sessionPath); os.IsNotExist(statErr) {
		bucketPath := filepath.Join(SessionTrashPath(dir), key, key)
		if _, bucketErr := os.Stat(bucketPath); os.IsNotExist(bucketErr) {
			callTopicOwnedResidueRemover(sessionPath, key)
			_ = agent.ClearCleanupPending(sessionPath)
			callTopicSessionIndexInvalidator(sessionPath)
			_ = guard.RemoveSidecarsAndRelease()
			return nil
		}
	}
	defer guard.Release()
	itemDir := filepath.Join(SessionTrashPath(dir), key)
	if info, err := os.Stat(itemDir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("session trash target is not a directory: %s", key)
		}
		trashPath := filepath.Join(itemDir, key)
		if trashInfo, err := os.Stat(trashPath); err == nil && !trashInfo.IsDir() {
			_, liveErr := os.Stat(sessionPath)
			if liveErr != nil && !os.IsNotExist(liveErr) {
				return liveErr
			}
			if liveErr == nil {
				discardable, err := LiveSessionContentDiscardable(sessionPath)
				if err != nil {
					return err
				}
				if discardable {
					return RemoveDesktopSessionArtifactsWithGuard(sessionPath, guard)
				}
				matches, err := TrashSessionMatchesLive(sessionPath, trashPath)
				if err != nil {
					return err
				}
				if matches {
					return RemoveDesktopSessionArtifactsWithGuard(sessionPath, guard)
				}
				itemDir, err = ReserveUniqueSessionTrashItemDir(dir, key)
				if err != nil {
					return err
				}
			}
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if os.IsNotExist(err) {
		if err := os.MkdirAll(itemDir, 0o755); err != nil {
			return err
		}
	} else {
		return err
	}
	defer callTopicSessionIndexInvalidator(sessionPath)
	if err := callTopicDirMarkerInvalidator(dir); err != nil {
		return err
	}
	// tl1442-ext: same full-inventory counted move + catch-all sweep as the
	// interactive delete, so a cleanup-pending completion reconciles against
	// the same counting log and leaves the same zero residue.
	report, err := MoveSessionTrashArtifactsToBucket(dir, sessionPath, key, itemDir)
	if err != nil {
		return err
	}
	if err := guard.RemoveSidecarsAndRelease(); err != nil {
		return err
	}
	meta := TrashedSessionMeta{Key: key, DeletedAt: time.Now().UnixMilli()}
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(itemDir, SessionTrashMetaFile), b, 0o644); err != nil {
		return err
	}
	if err := agent.ClearCleanupPending(sessionPath); err != nil {
		return err
	}
	LogSessionTrashMove(dir, key, &report)
	return nil
}
