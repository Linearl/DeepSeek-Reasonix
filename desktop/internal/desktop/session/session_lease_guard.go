package session

// session_lease_guard.go — 会话租约忙误/移除守卫/自愈族（tl2011 D 批纯移动拆分，源 sessions.go）。
// SessionLeaseHeldBusy 系错误、busy detail/classification、RemovalGuard 获取、holder 缺失判定、HealUnidentifiedLeaseHolder。
// 逐字节搬运零变更；分层归属=域服务。

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/agent"
)

// SessionLeaseHeldBusyAfterForceError wraps a force-archive refusal whose
// cause is still the identity-missing form. Error() renders the after-force
// copy (never a second force recommendation); Unwrap keeps the original chain
// reachable so errors.As(*agent.SessionLeaseError) and
// errors.Is(agent.ErrSessionLeaseHeld) keep working for logs and probes.
type SessionLeaseHeldBusyAfterForceError struct{ Cause error }

func (e *SessionLeaseHeldBusyAfterForceError) Error() string {
	return ErrSessionBusyUnidentifiedHolderAfterForce.Error()
}

func (e *SessionLeaseHeldBusyAfterForceError) Unwrap() []error {
	return []error{ErrSessionBusyUnidentifiedHolderAfterForce, e.Cause}
}

// SessionLeaseHeldBusyError wraps a lease-held refusal so the tl1201 sentinel
// classification (zombie vs live holder) keeps flowing through errors.Is
// while the original *agent.SessionLeaseError stays reachable for the detail
// renderer (tl1258: the batch failure list shows holder pid, acquire time,
// and the matching next step instead of one bare "in use" line per topic).
type SessionLeaseHeldBusyError struct{ Cause error }

func (e *SessionLeaseHeldBusyError) Error() string {
	// tl1367-fix defect A: the single-archive chain (TrashTopic / TrashTopicForce /
	// DeleteSession) used to render only the classification sentinel, so the
	// frontend never saw the holder block and every lease-busy toast degraded to
	// the generic "another Reasonix window" copy even when the holder was this
	// very window. Render the full detail — the same machine-readable holder
	// block + sentence the batch failure list and the occupancy probe already
	// show (SessionLeaseBusyDetail) — while Unwrap keeps the sentinel reachable
	// for errors.Is and the original lease error reachable for errors.As.
	return SessionLeaseBusyDetail(e.Cause)
}

// Unwrap exposes both faces: the classified sentinel (sentinel comparisons
// across the desktop codebase keep working) and the original lease error
// (errors.As(*agent.SessionLeaseError) keeps working for detail rendering).
func (e *SessionLeaseHeldBusyError) Unwrap() []error {
	return []error{SessionLeaseBusyClassification(e.Cause), e.Cause}
}

// SessionLeaseBusyDetail renders the complete human-facing reason for a
// lease-held refusal: who holds the session (this instance / another live
// window / a crashed leftover / a reused pid) plus the matching next step.
// tl1367 line 1: every holder branch now carries the full holder identity —
// process name and image path, hostname, acquire time, writer id — so the
// user and the log can tell exactly WHICH program holds the session without
// capturing the scene by hand. tl1367 line 2: the text is prefixed with the
// machine-readable holder block ([reasonix-holder k="v" ...], see
// SessionLeaseHolderBlock) so the frontend can render localized copy from
// structured values while an older frontend that toasts the raw text still
// reads a complete English sentence. Refusals without usable lease info
// degrade to the upgraded ErrSessionBusyElsewhere text.
func SessionLeaseBusyDetail(err error) string {
	var leaseErr *agent.SessionLeaseError
	if errors.As(err, &leaseErr) && leaseErr != nil && (leaseErr.Info == nil || leaseErr.Info.PID <= 0) {
		// tl1383: no usable identity — never the "another window" fallback
		// (the user would hunt for a window nobody can name). The leftover
		// copy names the two repairs that work without a holder identity.
		return ErrSessionBusyUnidentifiedHolder.Error()
	}
	if errors.As(err, &leaseErr) && leaseErr != nil && leaseErr.Info != nil && leaseErr.Info.PID > 0 {
		info := leaseErr.Info
		since := desktopLeaseSinceSuffix(info)
		identity := leaseHolderIdentityText(info)
		block := SessionLeaseHolderBlock(SessionLeaseHolderClass(info, DesktopLeaseAlive), info)
		var sentence string
		switch info.PID {
		case os.Getpid():
			// tl1367-fix defect B: "another runtime of this instance" read as
			// somebody else's window and sent the user hunting for a window
			// that does not exist — the holder is THIS window (its own tab or
			// background runtime). The guidance names the real next step:
			// close this session's tab or stop its run.
			sentence = fmt.Sprintf("this session is running in this Reasonix window (pid %d%s%s) — close that session's tab, or stop its run, then retry", info.PID, identity, since)
		default:
			if !DesktopLeaseAlive(info.PID) {
				sentence = fmt.Sprintf("this session was left locked by a crashed Reasonix process (pid %d%s%s) — restart Reasonix to clear the leftover lock, then retry", info.PID, identity, since)
			} else if !agent.ProcessLooksLikeSelf(info.PID) {
				sentence = fmt.Sprintf("this session's stale lease record names pid %d%s%s — that pid now belongs to another program, so the record is a leftover; force archive clears it, then retry", info.PID, identity, since)
			} else {
				sentence = fmt.Sprintf("this session is in use by another Reasonix window or process (pid %d%s%s) — close that window or quit the other Reasonix instance, then retry", info.PID, identity, since)
			}
		}
		if block == "" {
			return sentence
		}
		return block + " " + sentence
	}
	return ErrSessionBusyElsewhere.Error()
}

// leaseHolderIdentityText renders ", process name (path), host X, writer Y"
// for the holder when resolvable — the human-readable face of the tl1367
// line 1 identity requirement inside the desktop detail text.
func leaseHolderIdentityText(info *agent.SessionLeaseInfo) string {
	var parts []string
	if label := agent.ReasonixProcessLabel(info.PID); label != "" {
		parts = append(parts, "process "+label)
	}
	if host := strings.TrimSpace(info.Hostname); host != "" {
		parts = append(parts, "host "+host)
	}
	if writer := strings.TrimSpace(info.WriterID); writer != "" {
		parts = append(parts, "writer "+writer)
	}
	if len(parts) == 0 {
		return ""
	}
	return ", " + strings.Join(parts, ", ")
}

// desktopLeaseSinceSuffix renders ", since HH:MM" for a usable acquire time
// (same shape as control.leaseAcquiredSinceSuffix; local copy because that
// one is unexported and the desktop module must not grow a control dependency
// it does not already have).
func desktopLeaseSinceSuffix(info *agent.SessionLeaseInfo) string {
	if info == nil || info.AcquiredAt.IsZero() {
		return ""
	}
	return ", since " + info.AcquiredAt.Local().Format("15:04")
}

// SessionLeaseBusyClassification maps a lease-held refusal onto the sanitized
// busy error. A refusal with no usable holder identity reports
// ErrSessionBusyUnidentifiedHolder (tl1383: never the "another window" copy
// for a holder nobody can name); a holder pid that is alive (or unknown but
// named) is real mutual exclusion and reports ErrSessionBusyElsewhere
// unchanged; a DEAD pid is the zombie leftover form and reports
// ErrSessionBusyZombie (tl 1201) — and so is an ALIVE pid whose executable is
// not this application (tl1367: pid reuse, a stale record with no window to
// close, same restart-to-clear repair).
func SessionLeaseBusyClassification(err error) error {
	var leaseErr *agent.SessionLeaseError
	if errors.As(err, &leaseErr) && leaseErr != nil {
		if leaseErr.Info == nil || leaseErr.Info.PID <= 0 {
			return ErrSessionBusyUnidentifiedHolder
		}
		if pid := leaseErr.Info.PID; pid != os.Getpid() {
			if !DesktopLeaseAlive(pid) || !agent.ProcessLooksLikeSelf(pid) {
				return ErrSessionBusyZombie
			}
		}
	}
	return ErrSessionBusyElsewhere
}

// AcquireSessionRemovalGuard wraps agent.TryAcquireSessionRemovalGuard with
// the sanitized busy error. The guard holds the session's save and lease
// locks across the destructive operation and deletes the lock files
// atomically with the release — a one-shot busy probe followed by RemoveAll
// would let another process acquire the lease in between and then lose its
// freshly locked lease file, breaking cross-process mutual exclusion.
//
// tl1383: a refusal whose lease error carries NO usable holder identity
// (holder_class=unknown pid=0, the 2026-11-04 08:23/09:08 archive refusals)
// is healed once through the lock-arbitrated reclaim primitive instead of
// refusing forever. The lease doctrine (TryReclaimCurrentProcessSessionLease)
// already says a missing or unreadable identity record with a free lock is a
// leftover, not a holder — the removal-guard path just never invoked it, so
// the leftover kept wedging archives and force-archive had no lever either.
// The OS lock stays the arbiter: a live holder of the lock file keeps the
// reclaim failing, so nothing is ever grabbed silently; a refusal that
// survives the heal keeps the original error (identity, sentinel, forceable
// mark) unchanged.
// AcquireSessionRemovalGuard is the op-tag-free form kept for existing
// callers and tests; production flows use AcquireSessionRemovalGuardForOp so
// the field log can pair acquire/refuse/heal timelines per component
// (tl1429b-2: the 08:26 loop was unattributable because only refusals logged).
func AcquireSessionRemovalGuard(sessionPath string) (*agent.SessionRemovalGuard, error) {
	return AcquireSessionRemovalGuardForOp("archive", sessionPath)
}

// AcquireSessionRemovalGuardForOp wraps agent.TryAcquireSessionRemovalGuard
// with the sanitized busy error. The guard holds the session's save and lease
// locks across the destructive operation and deletes the lock files
// atomically with the release — a one-shot busy probe followed by RemoveAll
// would let another process acquire the lease in between and then lose its
// freshly locked lease file, breaking cross-process mutual exclusion.
//
// tl1383: a refusal whose lease error carries NO usable holder identity
// (holder_class=unknown pid=0, the 2026-11-04 08:23/09:08 archive refusals)
// is healed once through the lock-arbitrated reclaim primitive instead of
// refusing forever. The lease doctrine (TryReclaimCurrentProcessSessionLease)
// already says a missing or unreadable identity record with a free lock is a
// leftover, not a holder — the removal-guard path just never invoked it, so
// the leftover kept wedging archives and force-archive had no lever either.
// The OS lock stays the arbiter: a live holder of the lock file keeps the
// reclaim failing, so nothing is ever grabbed silently; a refusal that
// survives the heal keeps the original error (identity, sentinel, forceable
// mark) unchanged.
//
// tl1429b-2: both outcomes log the acquiring op (op= tag) — the success line
// is the acquire-side timestamp the field log pairs against the refusal and
// heal lines to answer "who took the lock when" without another package
// round-trip.
func AcquireSessionRemovalGuardForOp(op, sessionPath string) (*agent.SessionRemovalGuard, error) {
	started := time.Now()
	guard, err := WithSessionLeaseContentionRetry(func() (*agent.SessionRemovalGuard, error) {
		return agent.TryAcquireSessionRemovalGuard(sessionPath)
	})
	if err != nil {
		if errors.Is(err, agent.ErrSessionLeaseHeld) {
			// tl1258: the wrapper renders the same tl1201 sentinel text but
			// keeps the original lease error reachable (Unwrap), so the batch
			// failure renderer can read holder pid/acquire time from it. The
			// holder lands in the log too (task 272 G4 precedent: a refusal
			// reaches the UI and the log) — tl1367 line 1 upgrades that log
			// entry to the full holder identity (class, pid, process name and
			// image path, hostname, acquire time, writer id) so a retry leaves
			// a complete traceable holder record even after the toast is gone.
			// Logged values name the holder process only — never the path.
			logSessionLeaseHolderRefusal("desktop: session removal guard refused by lease holder", err, op)
			if healed, healErr := HealUnidentifiedLeaseHolder(sessionPath, err); healErr == nil {
				slog.Info("desktop: removal guard healed an unidentified lease holder via reclaim",
					"op", op, "session_base", filepath.Base(sessionPath),
					"waited_ms", time.Since(started).Milliseconds())
				return healed, nil
			}
			return nil, &SessionLeaseHeldBusyError{Cause: err}
		}
		return nil, err
	}
	slog.Info("desktop: session removal guard acquired",
		"op", op, "session_base", filepath.Base(sessionPath),
		"waited_ms", time.Since(started).Milliseconds())
	return guard, nil
}

// SessionLeaseHolderIdentityMissing reports whether a lease refusal names no
// usable holder at all (no readable identity record, or a record without a
// pid). tl1383: this is the residue form — a live holder's identity is always
// published into the held .lease.lock, so identity-missing means the record
// was lost (torn write, AV quarantine, external delete) while a stale refusal
// state survived. The classification maps this form onto
// ErrSessionBusyUnidentifiedHolder so the copy never misdirects the user to a
// window that may not exist.
func SessionLeaseHolderIdentityMissing(err error) bool {
	var leaseErr *agent.SessionLeaseError
	if !errors.As(err, &leaseErr) || leaseErr == nil {
		return false
	}
	return leaseErr.Info == nil || leaseErr.Info.PID <= 0
}

// SessionLeaseHealCandidate reports whether a removal-guard refusal is the
// tl1383 residue shape the reclaim heal may repair: either the refusal names
// NO holder (identity record lost), or it names THIS process while the
// identity record is gone entirely — the 2026-11-04 incident form, where an
// in-process registry entry survived its own record (the 0330 build refused
// with holder_class=unknown pid=0 for exactly this shape). Live holders keep
// the lock file present for their whole hold, so a self entry beside a
// missing record is an orphaned entry, and the reclaim's lock take stays the
// arbiter: a still-live handle (a holder whose record was quarantined but
// whose lock lives) keeps the heal failing and the refusal intact.
//
// tl1383-1392: a TORN record (present but undecodable) is the same residue —
// the orphan sweep's own evidence gate already reads corrupt like missing,
// but the heal gate used to accept only the missing form, so the self-backfill
// identity (tl1367-fix defect A) masked the tear and the orphan survived every
// archive attempt with a "close that session's tab" refusal no unbound orphan
// can act on.
func SessionLeaseHealCandidate(sessionPath string, cause error) bool {
	if SessionLeaseHolderIdentityMissing(cause) {
		return true
	}
	var leaseErr *agent.SessionLeaseError
	if !errors.As(cause, &leaseErr) || leaseErr == nil || leaseErr.Info == nil {
		return false
	}
	if leaseErr.Info.PID != os.Getpid() {
		return false
	}
	_, infoErr := agent.LoadSessionLeaseInfo(sessionPath)
	return os.IsNotExist(infoErr) || agent.SessionLeaseIdentityUnreadable(infoErr)
}

// HealUnidentifiedLeaseHolder is the tl1383 one-shot repair for a removal-guard
// refusal in the residue shape: reclaim the lease through the
// OS-lock-arbitrated primitive (a live holder's lock keeps it failing; a
// leftover with a free lock is adopted and its stale registry entry
// overwritten), then convert the adopted lease into the removal guard the
// caller wanted. Any failure returns the original refusal path — the heal only
// ever ADDS a success form, it never widens what gets refused or grabbed.
func HealUnidentifiedLeaseHolder(sessionPath string, cause error) (*agent.SessionRemovalGuard, error) {
	if !SessionLeaseHealCandidate(sessionPath, cause) {
		return nil, cause
	}
	lease, reclaimErr := agent.TryReclaimCurrentProcessSessionLease(sessionPath)
	if reclaimErr != nil {
		// tl1392: reclaim loses to a lock its lock-take cannot win — the
		// orphan form where a live-but-unbound lease object still holds the OS
		// lock after its disk record was torn away. Sweep the orphan first
		// (release the registered object through the save-drain, discard the
		// registry entry) and retry the reclaim once; the sweep's own evidence
		// discipline keeps a usable holder record untouched, so this only ever
		// ADDS a success form.
		if cleared, sweepErr := agent.SweepOrphanInProcessSessionLease(sessionPath); sweepErr != nil {
			slog.Warn("desktop: removal guard heal orphan sweep failed", "err", sweepErr)
		} else if cleared > 0 {
			slog.Info("desktop: removal guard heal swept an orphan in-process lease holder before reclaiming",
				"cleared", cleared)
			lease, reclaimErr = agent.TryReclaimCurrentProcessSessionLease(sessionPath)
		}
		if reclaimErr != nil {
			return nil, reclaimErr
		}
	}
	guard, convErr := lease.TryConvertToRemovalGuard()
	if convErr != nil {
		lease.Release()
		return nil, convErr
	}
	return guard, nil
}
