package session

// session_group_migrate_artifacts.go — 包143 manage 簇二刷 M4：迁移文件搬移与回滚日志族
// （迁自根 session_group_migrate.go；分层归属=域服务）。整族随迁含目录形态/非前缀文件
// 不动/.meta 身份改写/回滚逐名登记语义。零新钩子：回滚失效经域包既有
// callTopicSessionIndexInvalidator，文件搬移经本包既有 MovePathIfExists 原语（moveFileOrDir
// 同前形态）；group_migration 主事务（MigrateSessionGroup/MoveSessionTopic）留根，
// 经 manage_shims.go 垫片与本件对接。注释随符号走，原文零改动。

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

// AppendUniqueDir appends dir to dirs unless an equivalent path is already
// present (case-insensitive, the same normalization globalSessionDirs uses).
func AppendUniqueDir(dirs []string, dir string) []string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return dirs
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	key := strings.ToLower(dir)
	for _, existing := range dirs {
		if strings.ToLower(existing) == key {
			return dirs
		}
	}
	return append(dirs, dir)
}

// GroupMigrationJournal records completed artifact moves so a mid-migration
// failure can restore the exact pre-move disk state. Moves are recorded after
// they complete; rollback walks the journal in reverse. A moved .meta carries
// its pre-move scope/workspaceRoot snapshot — the rewrite-to-target happens
// after the move, so a rollback must restore the scope too, not just the file.
type GroupMigrationJournal struct {
	entries []groupMigrationEntry
}

type groupMigrationEntry struct {
	from    string
	to      string
	hasMeta bool
	meta    agent.BranchMeta
}

func (j *GroupMigrationJournal) record(entry groupMigrationEntry) {
	j.entries = append(j.entries, entry)
}

func (j *GroupMigrationJournal) Rollback() {
	for i := len(j.entries) - 1; i >= 0; i-- {
		entry := j.entries[i]
		if err := moveFileOrDir(entry.to, entry.from); err != nil {
			slog.Warn("desktop: group migration rollback failed", "from", entry.to, "to", entry.from, "err", err)
			continue
		}
		if entry.hasMeta {
			// entry.from 是 .meta 文件路径；restoreMetaScope 收会话路径
			// （内部推导 <session>.meta）。".meta" 尾换算与 topic.AppendMissingFileTrashTargets
			// 同款（SessionMeta 拼在全转录路径之后）。
			owner := strings.TrimSuffix(entry.from, ".meta")
			if err := restoreMetaScope(owner, entry.meta); err != nil {
				slog.Warn("desktop: group migration rollback could not restore meta scope", "to", entry.from, "err", err)
			}
		}
		// 索引失效走包内既有路径键钩子（根侧自取 filepath.Dir，与迁移前
		// invalidateTopicSessionIndex(Dir(x)) 等价）。
		callTopicSessionIndexInvalidator(entry.to)
		callTopicSessionIndexInvalidator(entry.from)
	}
	j.entries = nil
}

// restoreMetaScope puts one moved-back .meta back to its pre-move
// scope/workspaceRoot (the same locked read-modify-write the forward
// rewrite uses).
func restoreMetaScope(ownerPath string, snapshot agent.BranchMeta) error {
	unlock, lockErr := agent.LockSessionMetaPath(ownerPath)
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	meta, ok, loadErr := agent.LoadBranchMeta(ownerPath)
	if loadErr != nil {
		return loadErr
	}
	if !ok {
		return nil
	}
	meta.Scope = snapshot.Scope
	meta.WorkspaceRoot = snapshot.WorkspaceRoot
	return agent.SaveBranchMetaPreserveUpdatedLocked(ownerPath, meta)
}

// MigrateSessionArtifacts moves one session's transcript plus every
// stem-prefixed sidecar (meta, event logs, leases, recovery copies, guardian
// companions, image packs — the whole family, including forms added later)
// from srcDir to dstDir, then rewrites every moved .meta to the target
// identity (scope + workspaceRoot). Completed moves are recorded in the
// journal. Returns the new transcript path.
func MigrateSessionArtifacts(srcDir, dstDir, sessionPath, targetScope, targetRoot string, journal *GroupMigrationJournal) (string, error) {
	base := filepath.Base(sessionPath)
	stem := strings.TrimSuffix(base, store.SessionTranscriptSuffix)
	prefix := stem + "."
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return "", err
	}
	names := []string{base}
	for _, entry := range entries {
		name := entry.Name()
		if name != base && strings.HasPrefix(name, prefix) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", err
	}
	for _, name := range names {
		from := filepath.Join(srcDir, name)
		to := filepath.Join(dstDir, name)
		if _, err := os.Lstat(to); err == nil {
			return "", fmt.Errorf("target already exists: %s", to)
		} else if !os.IsNotExist(err) {
			return "", err
		}
		// 回滚所需：meta 在搬移前的 scope/workspaceRoot 快照（搬移后立即被
		// 改写为目标身份，回滚只搬文件不够——半迁移态测试钉的就是这个）。
		entry := groupMigrationEntry{from: from, to: to}
		if strings.HasSuffix(name, store.SessionMetaFileSuffix) {
			ownerFrom := filepath.Join(srcDir, strings.TrimSuffix(name, ".meta"))
			if meta, ok, err := agent.LoadBranchMeta(ownerFrom); err == nil && ok {
				entry.hasMeta = true
				entry.meta = meta
			}
		}
		if err := moveFileOrDir(from, to); err != nil {
			return "", err
		}
		journal.record(entry)
	}
	// 侧车身份改写：主转录与全体随迁侧车（guardian/子代理各自的 .meta）
	// 一并指向目标分区——留下旧分区元数据就是跨区影子条目的种子。
	// meta 读改写走会话路径（Lock/Load/Save 内部推导 <session>.meta），
	// updateTopicSessionTitles 同款持锁纪律。
	newPath := filepath.Join(dstDir, base)
	for _, name := range names {
		if !strings.HasSuffix(name, store.SessionMetaFileSuffix) {
			continue
		}
		// <id>.jsonl.meta → 会话路径 = 去掉 ".meta" 尾（topic.AppendMissingFileTrashTargets
		// 同款换算：SessionMeta 拼在全转录路径之后）。
		ownerPath := filepath.Join(dstDir, strings.TrimSuffix(name, ".meta"))
		unlock, lockErr := agent.LockSessionMetaPath(ownerPath)
		if lockErr != nil {
			return "", lockErr
		}
		meta, ok, loadErr := agent.LoadBranchMeta(ownerPath)
		if loadErr != nil {
			unlock()
			return "", loadErr
		}
		if ok {
			meta.Scope = targetScope
			meta.WorkspaceRoot = targetRoot
			if saveErr := agent.SaveBranchMetaPreserveUpdatedLocked(ownerPath, meta); saveErr != nil {
				unlock()
				return "", saveErr
			}
		}
		unlock()
	}
	return newPath, nil
}

// moveFileOrDir moves src to dst, refusing an existing destination (the
// collision pre-check in migrateSessionArtifacts already filters the common
// case; this is the belt to those braces). The heavy lifting reuses the
// trash chain's move primitive: rename first, copy+remove fallback for
// cross-volume moves (global sessions under the home directory routinely
// migrate to projects on another drive) and Windows handle races.
func moveFileOrDir(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("target already exists: %s", dst)
	}
	return MovePathIfExists(src, dst)
}
