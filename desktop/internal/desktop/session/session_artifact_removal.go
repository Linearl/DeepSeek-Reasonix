package session

// 迁移自根（tl2011 S2c，会话工件清除族；topic 索引/标记失效经 host hook 注入）；分层归属=域服务。

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

func RemoveDesktopSessionArtifactsWithGuard(path string, guard *agent.SessionRemovalGuard) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if guard == nil {
		return fmt.Errorf("session removal guard is required")
	}
	defer guard.Release()
	dir := filepath.Dir(path)
	if err := callTopicDirMarkerInvalidator(dir); err != nil {
		return err
	}
	defer callTopicSessionIndexInvalidator(path)
	// tl1442-ext: the full store inventory, counted in the same key format as
	// every other deletion chain, plus the hard form of the stem-prefix
	// catch-all sweep (the /clear chain has no bucket — unlisted shapes are
	// removed outright instead of moved).
	var report agent.TrashMoveReport
	stem := strings.TrimSuffix(filepath.Base(path), store.SessionTranscriptSuffix)
	for _, artifact := range SessionOwnedArtifactPaths(path) {
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(artifact, "..") {
			return fmt.Errorf("invalid path %q: traversal not allowed", artifact)
		}
		if strings.TrimSpace(artifact) == "" {
			continue
		}
		if info, err := os.Lstat(artifact); err == nil {
			if info.IsDir() {
				report.Dirs++
			} else {
				report.Files++
			}
			report.Categories = append(report.Categories, agent.StemRelativeSuffix(filepath.Base(artifact), stem))
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.RemoveAll(artifact); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	swept, err := sweepSessionTrashResidueHard(path, &report)
	if err != nil {
		return err
	}
	if swept > 0 {
		slog.Warn("desktop: session teardown swept stem-prefixed stragglers not in the sidecar inventory — extend store.SessionTrashSidecars",
			"path", filepath.Base(path), "names", strings.Join(report.Stragglers, ","))
	}
	agent.LogTrashMoveCounts("desktop: session artifacts removed", dir, filepath.Base(path), &report)
	if err := guard.RemoveSidecarsAndRelease(); err != nil {
		return err
	}
	if err := RemoveSessionDisplay(dir, path); err != nil {
		return err
	}
	if err := RemoveSessionPlannerDisplay(dir, path); err != nil {
		return err
	}
	if err := agent.DeleteSubagentsByParent(dir, agent.BranchID(path)); err != nil {
		return err
	}
	return agent.ClearCleanupPending(path)
}

// RemoveDesktopSessionArtifacts 抽取自根 app_session_delete.go（tl2011 S2c；
// app_session_delete.go 重流程留根，本件为薄入口委托 WithGuard 变体）。
func RemoveDesktopSessionArtifacts(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	guard, err := AcquireSessionRemovalGuardForOp("session_delete", path)
	if err != nil {
		return err
	}
	return RemoveDesktopSessionArtifactsWithGuard(path, guard)
}
