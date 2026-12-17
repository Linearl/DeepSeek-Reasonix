package main

// tl1404 归档终局兜底。阶梯:正常归档 → 强制归档(撕 lease+save 锁)→ 终局
// 兜底(进程级清场)。tl1383/tl1392 治的是「已知根因」;本文件保证归档路径
// 没有无终局的死局:任何形态(缺文件残留活体 / holder unknown+save 锁长持 /
// fork·构建循环占门禁 / 运行中 runtime / 未知新根因)都必须在有限预算内归档
// 成功。核心约束:归档操作对用户必须总能成功;兜底代价(丢运行中 turn)在
// 强制归档确认文案里向用户预告,每个破坏性动作留 slog(who/why/清了什么)
// 供事后归因。
//
// 边界(有意不越):真实占用——一个活着的、可指认的其它 Reasonix 进程持有
// lease——永不静默抢锁(tl1367 line 1 契约);那种形态有明确的关闭路径,
// 不是死局。本进程名下的全部状态才是终局的清场范围。

import (
	"strings"
	"encoding/json"
	"errors"
	"log/slog"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

// terminalArchiveBudget bounds one terminal fallback attempt chain. The whole
// force-archive call must stay inside the user-visible ceiling (10s), so the
// terminal leaves headroom for the failed force attempt ahead of it.
const terminalArchiveBudget = 8 * time.Second

// terminalArchiveGatePollInterval paces the bounded gate wait and the retry
// loop. Small enough to converge fast, large enough not to spin the CPU.
const terminalArchiveGatePollInterval = 25 * time.Millisecond

// terminalArchiveFallbackRuns counts terminal-fallback entries. Observation
// counter for desktop.log forensics, and the seam the「可正常归档绝不触发兜底」
// acceptance pin asserts against.
var terminalArchiveFallbackRuns atomic.Int64

// errTopicArchiveTerminalTimeout is the honest failure when even the terminal
// fallback could not converge inside its budget (e.g. the runtime gates stayed
// hot for the whole window). Deliberately NOT in the forceable family: the
// frontend must not offer the force button again — the copy points at retry
// and the restart-then-archive fallback.
var errTopicArchiveTerminalTimeout = errors.New("the archive could not finish within its safety window — retry in a moment; if it keeps failing, restart Reasonix and archive before the session opens")

// errTopicArchiveExternalHolder is an INTERNAL sentinel: the terminal clear-down
// finished and the OS lease lock is still held by something outside this
// process — real occupation the terminal must never grab (tl1367 line 1; the
// identity record may be torn, so the lock itself is the arbiter). It wraps the
// original refusal to stop the retry loop immediately (an external holder does
// not free up inside the budget) and keeps the whole error chain reachable via
// Unwrap; the caller renders its own copy from the original refusal.
var errTopicArchiveExternalHolder = errors.New("terminal fallback stopped: the lease lock is held outside this process")

// terminalFallbackEligible reports whether a force-archive refusal may be
// escalated into the terminal fallback. The excluded form is REAL occupation:
// a refusal whose lease error names a LIVE foreign pid running this
// application (tl1367 line 1 — a working window of this app is never grabbed,
// silently or loudly; the user closes that window themselves). Everything
// else — identity-missing residue, self-held locks, zombie records, busy
// gates, active work in this window — is either this process's own state or
// an unnameable leftover, and the terminal owns it.
func terminalFallbackEligible(err error) bool {
	if err == nil {
		return false
	}
	var leaseErr *agent.SessionLeaseError
	if errors.As(err, &leaseErr) && leaseErr != nil && leaseErr.Info != nil && leaseErr.Info.PID > 0 && leaseErr.Info.PID != os.Getpid() {
		if desktopLeaseAlive(leaseErr.Info.PID) && agent.ProcessLooksLikeSelf(leaseErr.Info.PID) {
			return false
		}
	}
	return true
}

// terminalFallbackReason renders the WHY for the fallback's slog entry: the
// refusal class, never a path.
func terminalFallbackReason(err error) string {
	switch {
	case errors.Is(err, errTopicArchiveTerminalTimeout):
		return "terminal budget exhausted"
	case errors.Is(err, errTopicArchiveBusy):
		return "archive gates busy"
	case errors.Is(err, errTopicHasActiveWork):
		return "topic has active runtime work"
	case sessionLeaseHolderIdentityMissing(err):
		return "lease holder identity missing"
	case errors.Is(err, agent.ErrSessionLeaseHeld):
		return "session lease held"
	default:
		return "archive refused"
	}
}









// trashSessionArtifactsTerminal is the guard-less terminal trash: mutual
// exclusion yields to "the archive must succeed" — a guard that still cannot
// be taken after the in-process clear-down names a holder this process can
// never release (a foreign process, or a wedged foreign handle). The trash
// bucket is always allocated under a unique name, which skips every refusal
// branch the guarded version negotiates (duplicate-copy probing included).
// Session-owned sidecars and lock files are torn best-effort afterwards. A
// vanished transcript takes the direct pass: nothing to move, no bucket (an
// empty trash bucket is tl1363 zombie-entry debris), just residue teardown.
func trashSessionArtifactsTerminal(dir, sessionPath, key string) error {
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
	defer invalidateTopicSessionIndexForPath(sessionPath)
	if sessionTrashTargetFileMissing(sessionPath) {
		slog.Warn("desktop: terminal archive tearing a missing-file target's residue",
			"session_base", filepath.Base(sessionPath))
		removeSessionOwnedResidue(sessionPath, key)
		return agent.ClearCleanupPending(sessionPath)
	}
	itemDir, err := reserveUniqueSessionTrashItemDir(dir, key)
	if err != nil {
		return err
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	if err := invalidateTopicDirMarkers(dir); err != nil {
		return err
	}
	slog.Warn("desktop: terminal archive trashing a session without the removal guard",
		"session_base", filepath.Base(sessionPath))
	// tl1442-ext: same full-inventory counted move + catch-all sweep as the
	// guarded paths; the residue tear below stays as the guard-less backstop.
	report, err := moveSessionTrashArtifactsToBucket(dir, sessionPath, key, itemDir)
	if err != nil {
		return err
	}
	removeSessionOwnedResidue(sessionPath, key)
	meta := trashedSessionMeta{Key: key, DeletedAt: time.Now().UnixMilli()}
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(itemDir, sessionTrashMetaFile), b, 0o644); err != nil {
		return err
	}
	if err := agent.ClearCleanupPending(sessionPath); err != nil {
		return err
	}
	logSessionTrashMove(dir, key, &report)
	return nil
}

// removeSessionOwnedResidue tears every session-owned leftover the move did
// not take: the sidecars of a vanished transcript (meta/event/lock residue of
// the tl1363 zombie-entry family — the archive used to fake-succeed on such
// topics and leave the residue alive) and the lock/identity files a missing
// guard could not delete atomically. Best-effort with a per-failure log: a
// sidecar whose handle is still held by another process stays until that
// process exits (Windows deletes only under FILE_SHARE_DELETE handles); the
// slog line is the attribution trail (what was cleared, what was blocked).
func removeSessionOwnedResidue(sessionPath, key string) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return
	}
	if strings.Contains(key, "..") {
		return
	}
	removed, blocked := 0, 0
	tear := func(path string, kind string) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return
	}
		if path == "" {
			return
		}
		if err := os.RemoveAll(path); err == nil {
			removed++
		} else if !os.IsNotExist(err) {
			blocked++
			slog.Warn("desktop: topic archive could not tear a session-owned residue file",
				"kind", kind, "err", err)
		}
	}
	for _, artifact := range sessionTrashArtifacts(sessionPath, key) {
		tear(artifact.Src, filepath.Base(artifact.Src))
	}
	tear(store.SessionLeaseInfo(sessionPath), "lease_identity")
	tear(store.SessionLeaseLock(sessionPath), "lease_lock")
	tear(store.SessionLockFile(sessionPath), "save_lock")
	if removed+blocked > 0 {
		slog.Info("desktop: topic archive tore session-owned residue",
			"removed", removed, "blocked", blocked, "session_base", filepath.Base(sessionPath))
	}
}
