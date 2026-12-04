package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl1227: schema-2 读兼容退役第二阶段——存量 schema-2 events 日志一次性无损迁移为
// schema-1 线性日志。无损口径（用户 20261028 拍板原文）：迁移后线性重放与迁移前
// replaySessionEventLog 对 selected head 的物化「消息内容/顺序/角色逐条一致」，以
// 逐条 role 比对 + save 链同一 identity 口径的内容 digest 比对为证；per-message
// 时间戳不在口径内（schema-1 replace 记录只承载一条记录级时间）。
// 原 DAG 日志字节先整体备份到 <log>.dagbak-tl1227 再落新日志，回滚 = 单文件
// 改回 + 删 schema-1 侧车；迁移函数与校验读数可独立复跑（check 模式只读）。
//
// tl1667 补记（迁移知识留存口）：存量 schema-2 日志一律由
// MigrateSessionEventLog 一次性迁移为 schema-1；schema-2 读面（tl1227）已
// 单路径化退役，凡是「须经 schema-2 读面取样」的场景（大库成本基线、selfheal
// 备份/瘦身读回、截断转录升级写链读回、refusal 缓存断言等）在代码路径上不再
// 可达。按 fork 开发纪律「禁止静默 SKIP」——不可达场景的测试应删除而非永久
// t.Skip；本注释即为该类 Skip 注释迁移知识的收口处（原残体见
// save_bench_710_test.go / session_backup_1116_test.go，tl1667 已删）。

// SessionEventLogMigrationMode decides whether MigrateSessionEventLog writes to disk.
type SessionEventLogMigrationMode string

const (
	// SessionEventLogMigrationCheck replays and verifies without touching any byte.
	SessionEventLogMigrationCheck SessionEventLogMigrationMode = "check"
	// SessionEventLogMigrationApply backs up the schema-2 log, writes the flat log, and
	// re-verifies from disk.
	SessionEventLogMigrationApply SessionEventLogMigrationMode = "apply"
)

// SessionEventLogMigrationBackupSuffix marks the preserved schema-2 bytes.
const SessionEventLogMigrationBackupSuffix = ".dagbak-tl1227"

// SessionEventLogMigrationStatus enumerates the per-session outcomes.
type SessionEventLogMigrationStatus string

const (
	SessionEventLogMigrated        SessionEventLogMigrationStatus = "migrated"
	SessionEventLogChecked         SessionEventLogMigrationStatus = "checked"
	SessionEventLogSkipNotSchema2  SessionEventLogMigrationStatus = "skipped-not-schema2"
	SessionEventLogSkipLease       SessionEventLogMigrationStatus = "skipped-lease-held"
	SessionEventLogSkipDamaged     SessionEventLogMigrationStatus = "skipped-damaged"
	SessionEventLogSkipForeignHead SessionEventLogMigrationStatus = "skipped-foreign-or-oversize"
)

// SessionEventLogMigrationReport is one session's migration/verification reading.
type SessionEventLogMigrationReport struct {
	SessionPath    string                         `json:"session_path"`
	LogPath        string                         `json:"log_path"`
	Mode           SessionEventLogMigrationMode   `json:"mode"`
	Status         SessionEventLogMigrationStatus `json:"status"`
	HeadID         string                         `json:"head_id,omitempty"`
	HeadCount      int                            `json:"head_count,omitempty"`
	MessageCount   int                            `json:"message_count,omitempty"`
	RolesMatch     bool                           `json:"roles_match"`
	DigestMatch    bool                           `json:"digest_match"`
	ReplayedOK     bool                           `json:"replayed_ok"`
	DamagedSource  bool                           `json:"damaged_source,omitempty"`
	LogBytesBefore int64                          `json:"log_bytes_before,omitempty"`
	LogBytesAfter  int64                          `json:"log_bytes_after,omitempty"`
	BackupPath     string                         `json:"backup_path,omitempty"`
	Detail         string                         `json:"detail,omitempty"`
}

// ErrSessionEventLogMigrationFailed wraps a verify mismatch after an apply; the
// backup sidecar still holds the original bytes.
var ErrSessionEventLogMigrationFailed = errors.New("session event log migration: post-apply verify failed")

// MigrateSessionEventLog migrates one schema-2 event log to the schema-1 flat
// form, or verifies it in check mode. The sessionPath is the session's main
// transcript path; the event log and its sidecars are derived from it, so
// guardian/repairlog sidecars are migrated by passing their own transcript
// path (<stem>.guardian.jsonl etc.).
func MigrateSessionEventLog(ctx context.Context, sessionPath string, mode SessionEventLogMigrationMode) (*SessionEventLogMigrationReport, error) {
	report := &SessionEventLogMigrationReport{SessionPath: sessionPath, Mode: mode}
	report.LogPath = store.SessionEventLog(sessionPath)
	if report.LogPath == "" {
		return report, fmt.Errorf("session event log migration: empty session path")
	}
	limits := limitsForSessionLog(sessionPath, defaultSessionReplayLimits)
	probe, err := probeSessionEventLogWithLimits(sessionPath, limits)
	if err != nil {
		return report, err
	}
	if !probe.schema2 {
		report.Status = SessionEventLogSkipNotSchema2
		return report, nil
	}
	report.LogBytesBefore = probe.size
	st, err := replaySchema2EventLog(ctx, report.LogPath, limits)
	if err != nil {
		return report, fmt.Errorf("session event log migration: replay: %w", err)
	}
	if st.damaged {
		// A torn log cannot be proven lossless; leave it for the rescue paths.
		report.Status = SessionEventLogSkipDamaged
		report.DamagedSource = true
		return report, nil
	}
	headID := st.selectedHead()
	msgs, _ := st.materialize(headID)
	digest, err := digestSessionMessages(msgs)
	if err != nil {
		return report, fmt.Errorf("session event log migration: digest: %w", err)
	}
	report.HeadID = headID
	report.HeadCount = len(st.heads)
	report.MessageCount = len(msgs)

	roles := make([]provider.Role, len(msgs))
	for i := range msgs {
		roles[i] = msgs[i].Role
	}

	switch mode {
	case SessionEventLogMigrationCheck:
		report.Status = SessionEventLogChecked
		report.ReplayedOK = true
		report.RolesMatch = true
		report.DigestMatch = true
		return report, nil
	case SessionEventLogMigrationApply:
		// A live foreign runtime may append behind our back; skip those and
		// let a later offline window pick them up.
		if SessionLeaseHeldByOtherRuntime(sessionPath) {
			report.Status = SessionEventLogSkipLease
			return report, nil
		}
		return applySessionEventLogMigration(sessionPath, report, msgs, roles, digest)
	default:
		return report, fmt.Errorf("session event log migration: unknown mode %q", mode)
	}
}

// applySessionEventLogMigration backs up the schema-2 bytes, rewrites the log as a
// single schema-1 replace record, refreshes the shared index sidecar, drops
// the stale fold checkpoint, and re-verifies from disk.
func applySessionEventLogMigration(sessionPath string, report *SessionEventLogMigrationReport, msgs []provider.Message, roles []provider.Role, digest [sha256.Size]byte) (*SessionEventLogMigrationReport, error) {
	backupPath := report.LogPath + SessionEventLogMigrationBackupSuffix
	if err := copyFileAtomic(report.LogPath, backupPath); err != nil {
		return report, fmt.Errorf("session event log migration: backup: %w", err)
	}
	report.BackupPath = backupPath
	baseRevision, _, err := sessionContentRevision(sessionPath)
	if err != nil {
		// A missing/unreadable ledger is fine for a rewrite: schema-1 saves
		// treat a ledger without artifacts the same way (baseRevision 0).
		if sessionArtifactsHaveContent(sessionPath) {
			return report, fmt.Errorf("session event log migration: revision ledger: %w", err)
		}
		baseRevision = 0
	}
	if err := compactSessionEventLog(sessionPath, msgs, digest, baseRevision, "tl1227 schema2-to-flat migration"); err != nil {
		return report, fmt.Errorf("session event log migration: write flat log: %w", err)
	}
	if err := writeSessionEventIndex(sessionPath, msgs, digest, baseRevision+1); err != nil {
		// The log itself already landed; index loss is reported, not fatal —
		// the next schema-1 save rebuilds it.
		slog.Warn("session: event log migration kept the flat log after index write failure", "path", sessionPath, "err", err)
	}
	_ = os.Remove(report.LogPath + eventLogCheckpointSuffix)

	// Verify from disk: the probe must now classify the log as native schema-1
	// and the replay must match the materialized chain entry by entry.
	post, err := probeSessionEventLog(sessionPath)
	if err != nil {
		return report, err
	}
	report.LogBytesAfter = post.size
	if !post.native || post.schema2 {
		report.Detail = fmt.Sprintf("post-apply probe native=%t schema2=%t", post.native, post.schema2)
		return report, fmt.Errorf("%w: %s", ErrSessionEventLogMigrationFailed, report.Detail)
	}
	replay, err := replaySessionEventLog(report.LogPath)
	if err != nil {
		return report, fmt.Errorf("session event log migration: post-apply replay: %w", err)
	}
	report.RolesMatch = len(replay.msgs) == len(roles)
	if report.RolesMatch {
		for i := range roles {
			if replay.msgs[i].Role != roles[i] {
				report.RolesMatch = false
				report.Detail = fmt.Sprintf("role mismatch at %d: %v != %v", i, replay.msgs[i].Role, roles[i])
				break
			}
		}
	} else {
		report.Detail = fmt.Sprintf("message count mismatch: %d != %d", len(replay.msgs), len(roles))
	}
	postDigest, digestErr := digestSessionMessages(replay.msgs)
	report.DigestMatch = digestErr == nil && postDigest == digest
	report.ReplayedOK = !replay.damaged
	if !report.RolesMatch || !report.DigestMatch || !report.ReplayedOK {
		return report, fmt.Errorf("%w: %s", ErrSessionEventLogMigrationFailed, report.Detail)
	}
	report.Status = SessionEventLogMigrated
	return report, nil
}

// copyFileAtomic preserves the original log bytes at dst via tmp+rename so a
// crash mid-copy cannot destroy the only copy.
func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(src), ".dagbak-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, dst)
}
