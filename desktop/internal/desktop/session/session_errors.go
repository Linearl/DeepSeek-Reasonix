// Package session hosts the desktop session domain (tl2011 分包批次 D).
// 本文件是 sanitized session 文件错误族：破坏性/恢复操作撞上真实文件系统
// 阻碍时给 UI 的无路径可行动错误（迁移自根 session_errors.go，行为零变更）。
//
// 分层归属：域服务（internal/desktop/session）——禁 import 壳与前端类型；
// main 侧经根 session_shims.go 薄壳委托，签名与迁移前逐字对应。
package session

import (
	"errors"
	"log/slog"
	"syscall"

	"reasonix/internal/agent"
	"reasonix/internal/secrets"
)

// ErrSessionBusyElsewhere / ErrSessionBusyZombie / ErrSessionBusyUnidentifiedHolder /
// ErrSessionBusyUnidentifiedHolderAfterForce 迁移自根 sessions.go（tl2011 基础簇）。
// 与下方 sanitized 错误同纪律：不带路径，raw OS 错误文本不进 UI。值不可变，
// main 侧别名（session_shims.go）仅共享同一 error 值，无写入面。
var (
	// ErrSessionBusyElsewhere：会话正被另一个 Reasonix 窗口/进程使用。
	ErrSessionBusyElsewhere = errors.New("this session is in use by another Reasonix window or process — close that window (or quit the other Reasonix instance), then retry")
	// ErrSessionBusyZombie：会话被崩溃进程遗留的锁占住。
	ErrSessionBusyZombie = errors.New("this session was left locked by a crashed Reasonix process — restart Reasonix to clear it, then retry")
	// ErrSessionBusyUnidentifiedHolder：租约被无法识别归属的遗留记录锁住。
	ErrSessionBusyUnidentifiedHolder = errors.New("this session's lease is locked by a leftover record whose holder cannot be identified — use force archive to clear the leftover, then retry")
	// ErrSessionBusyUnidentifiedHolderAfterForce：force archive 清了遗留记录但本窗口仍有匿名持有者。
	ErrSessionBusyUnidentifiedHolderAfterForce = errors.New("force archive cleared the leftover lease records, but this session is still held inside this Reasonix window by an unidentified holder — attach desktop.log and report this, or restart Reasonix and archive before the session opens")
)

// Sanitized errors surfaced when a destructive or restore session operation
// hits a real filesystem blocker. Like ErrSessionBusyElsewhere, they
// intentionally carry no path, so raw OS error text never reaches the UI.
var (
	errSessionFileLocked        = errors.New("a session file is temporarily locked by another program (often antivirus or sync tools) — wait a moment and retry")
	errSessionFileAccessDenied  = errors.New("access to a session file was denied — close programs that may be using it or check folder permissions, then retry")
	errSessionDiskFull          = errors.New("not enough disk space to finish the operation — free some space and retry")
	errSessionHistoryUnreadable = errors.New("session history could not be loaded safely; the session files were left unchanged")
)

// FriendlySessionLoadError keeps decoder details and local paths in logs while
// preserving the already path-free replay-budget error for the startup banner.
// A failed authoritative event log must never be hidden by opening an empty
// session or falling back to an older checkpoint.
func FriendlySessionLoadError(err error) error {
	if err == nil || errors.Is(err, agent.ErrSessionReplayLimitExceeded) {
		return err
	}
	if friendly := FriendlySessionFileError(err); !errors.Is(friendly, err) {
		return friendly
	}
	slog.Warn("desktop: session history load failed", "err", err)
	return errSessionHistoryUnreadable
}

// FriendlySessionFileError rewrites raw OS-level filesystem errors from the
// session trash/restore/purge flows (e.g. a Windows sharing violation while a
// scanner holds a transcript) into the actionable, path-free errors above.
// The original error is logged so diagnostics keep the path and errno.
// Unrecognized errors — including already-sanitized ones like
// ErrSessionBusyElsewhere — pass through unchanged.
func FriendlySessionFileError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, agent.ErrSessionFileLockHeld) {
		return ErrSessionBusyElsewhere
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return err
	}
	var friendly error
	switch {
	case isFileInUseErrno(errno):
		friendly = errSessionFileLocked
	case isAccessDeniedErrno(errno):
		friendly = errSessionFileAccessDenied
	case isDiskFullErrno(errno):
		friendly = errSessionDiskFull
	default:
		return err
	}
	// codeql[go/clear-text-logging] the flagged chain only carries the provider
	// env-var NAME from config validation errors, never the key value;
	// RedactError also strips any provider-echoed key text.
	slog.Warn("desktop: session file operation blocked", "err", secrets.RedactError(err))
	return friendly
}
