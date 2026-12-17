// sessions.go — desktop 会话域基座（tl2011 分包批次 D 基础簇）：会话路径校验族、
// 标题/display/planner-display sidecar 族、trash 机制族。迁移自根 sessions.go，
// 行为零变更；分层归属=域服务（internal/desktop/session），禁 import 壳与前端类型。
// App 触点（desktopSessionDir 空 root→globalWorkspaceRoot 递归、sessionRemovalMu
// 锁纪律面）留根 session_app_retained.go；宿主侧回调经 hook var 注入（见下方
// topicDirMarkerInvalidator / plannerDisplayRecorder，main init 装配，nil=跳过，
// tl2010e sink-hook 先例）。

package session

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"
	"reasonix/internal/i18n"
	"reasonix/internal/store"
)

// sessions.go holds the desktop-only session-management state that the shared
// kernel doesn't model: custom display titles. A session on disk is just a JSONL
// transcript named by timestamp+model, with no title slot — so the history panel
// stores user-chosen names in a sidecar map (basename → title) next to the .jsonl
// files. The preview (first user message) is the default name; a title overrides
// it. Deleting a session also drops its title entry.

const SessionTitlesFile = ".titles.json"
const SessionDisplayFile = ".display.json"
const SessionPlannerDisplayFile = ".planner-display.json"
const SessionTrashDir = ".trash"
const SessionTrashMetaFile = ".trash-meta.json"

const (
	// Durable sidecar publication includes an fsync while holding the update
	// lock. Keep enough queue budget for a burst of in-process writers on
	// slower Windows disks, but fail external contention quickly so turn
	// completion and retry-queue handoff do not stall behind another process.
	SessionSidecarQueueTimeout        = 5 * time.Second
	SessionSidecarExternalLockTimeout = 750 * time.Millisecond
)

var (
	SessionTitlesQueueTimeout                = SessionSidecarQueueTimeout
	SessionPlannerDisplayExternalLockTimeout = SessionSidecarExternalLockTimeout
	SessionDisplayExternalLockTimeout        = SessionSidecarExternalLockTimeout
)

func SessionTitlesPath(dir string) string  { return filepath.Join(dir, SessionTitlesFile) }
func SessionDisplayPath(dir string) string { return filepath.Join(dir, SessionDisplayFile) }
func SessionTrashPath(dir string) string   { return filepath.Join(dir, SessionTrashDir) }

func loadSessionTitlesForUpdate(dir string) (map[string]string, error) {
	return loadStringMapForUpdate(SessionTitlesPath(dir))
}

func UpdateSessionTitles(dir string, mutate func(map[string]string) bool) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.TrimSpace(dir) == "" {
		return errors.New("title directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), SessionTitlesQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, SessionTitlesPath(dir)+".lock", SessionSidecarExternalLockTimeout)
	if err != nil {
		return fmt.Errorf("lock title sidecar: %w", err)
	}
	defer release()

	m, err := loadSessionTitlesForUpdate(dir)
	if err != nil {
		return err
	}
	if !mutate(m) {
		return nil
	}
	return SaveSessionTitles(dir, m)
}

// SaveSessionTitles writes the map durably and atomically. Keep this on the
// shared helper so the temporary file is fsynced before it is published.
func SaveSessionTitles(dir string, m map[string]string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(SessionTitlesPath(dir), b, 0o600)
}

// SetSessionTitle sets (or, with an empty title, clears) a session's custom name.
func SetSessionTitle(dir, sessionPath, title string) error {
	sessionPath, _, err := ValidateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	key := filepath.Base(sessionPath)
	return UpdateSessionTitles(dir, func(m map[string]string) bool {
		title = strings.TrimSpace(title)
		if title == "" {
			if _, ok := m[key]; !ok {
				return false
			}
			delete(m, key)
			return true
		}
		if m[key] == title {
			return false
		}
		m[key] = title
		return true
	})
}

// DeleteSessionFile moves a session's .jsonl and file sidecars into the local
// trash. Title/display sidecars stay in place so trash previews and restores can
// preserve the user's labels.
func DeleteSessionFile(dir, sessionPath string) error {
	sessionPath, key, err := ValidateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	return TrashSessionArtifacts(dir, sessionPath, key)
}

type TrashedSessionMeta struct {
	Key       string `json:"key"`
	DeletedAt int64  `json:"deletedAt"`
}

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

func SessionOwnedArtifactPaths(sessionPath string) []string {
	key := filepath.Base(sessionPath)
	artifacts := SessionTrashArtifacts(sessionPath, key)
	paths := make([]string, 0, len(artifacts))
	for _, artifact := range artifacts {
		if strings.TrimSpace(artifact.Src) != "" {
			paths = append(paths, artifact.Src)
		}
	}
	return paths
}

func TrashSessionArtifacts(dir, sessionPath, key string) error {
	return TrashSessionArtifactsBeforeMove(dir, sessionPath, key, nil)
}

func ValidateSessionTrashTarget(dir, sessionPath, key string) error {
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
	if _, err := os.Stat(sessionPath); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	itemDir := filepath.Join(SessionTrashPath(dir), key)
	if info, err := os.Stat(itemDir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("session trash target is not a directory: %s", key)
		}
		trashPath := filepath.Join(itemDir, key)
		if trashInfo, err := os.Stat(trashPath); err == nil && !trashInfo.IsDir() {
			removable, err := liveSessionRemovableWithExistingTrash(sessionPath, trashPath)
			if err != nil {
				return err
			}
			if removable {
				return nil
			}
			// tl1367 line 1: probe-path refusals carry the holder identity too —
			// a duplicate trash target blocked by a live holder used to surface
			// the bare sentinel with nothing to act on.
			if busy := sessionLeaseHeldBusyErrorFromProbe(sessionPath); busy != nil {
				return busy
			}
			return nil
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

type preparedSessionTrashTarget struct {
	shouldMove     bool
	itemDir        string
	allocateUnique bool
}

func prepareSessionTrashTarget(dir, sessionPath, key string) (preparedSessionTrashTarget, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return preparedSessionTrashTarget{}, fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(sessionPath, "..") {
		return preparedSessionTrashTarget{}, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(key, "..") {
		return preparedSessionTrashTarget{}, fmt.Errorf("invalid path %q: traversal not allowed", key)
	}
	if _, err := os.Stat(sessionPath); os.IsNotExist(err) {
		return preparedSessionTrashTarget{}, nil
	} else if err != nil {
		return preparedSessionTrashTarget{}, err
	}
	itemDir := filepath.Join(SessionTrashPath(dir), key)
	if info, err := os.Stat(itemDir); err == nil {
		if !info.IsDir() {
			return preparedSessionTrashTarget{}, fmt.Errorf("session trash target is not a directory: %s", key)
		}
		trashPath := filepath.Join(itemDir, key)
		if trashInfo, err := os.Stat(trashPath); err == nil && !trashInfo.IsDir() {
			removable, err := liveSessionRemovableWithExistingTrash(sessionPath, trashPath)
			if err != nil {
				return preparedSessionTrashTarget{}, err
			}
			if removable {
				return preparedSessionTrashTarget{}, RemoveDesktopSessionArtifacts(sessionPath)
			}
			// tl1367 line 1: identity-carrying refusal, same as the validate pass.
			if busy := sessionLeaseHeldBusyErrorFromProbe(sessionPath); busy != nil {
				return preparedSessionTrashTarget{}, busy
			}
			return preparedSessionTrashTarget{shouldMove: true, allocateUnique: true}, nil
		} else if err != nil && !os.IsNotExist(err) {
			return preparedSessionTrashTarget{}, err
		}
		if err := os.RemoveAll(itemDir); err != nil {
			return preparedSessionTrashTarget{}, err
		}
	} else if !os.IsNotExist(err) {
		return preparedSessionTrashTarget{}, err
	}
	return preparedSessionTrashTarget{shouldMove: true, itemDir: itemDir}, nil
}

func ReserveUniqueSessionTrashItemDir(dir, key string) (string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", key)
	}
	root := SessionTrashPath(dir)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	stem := strings.TrimSuffix(key, ".jsonl")
	for i := range 100 {
		name := fmt.Sprintf("%s.jsonl-deleted-%d-%02d", stem, time.Now().UnixNano(), i)
		itemDir := filepath.Join(root, name)
		if err := os.Mkdir(itemDir, 0o755); err == nil {
			return itemDir, nil
		} else if !os.IsExist(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("could not allocate unique trash target for session: %s", key)
}

// liveSessionRemovableWithExistingTrash reports whether a live session file may
// be removed even though a trash copy already exists under the same key: the
// live file must be discardable (empty stub) or byte-identical to the trash
// copy, and no other runtime may hold its session lease — another process could
// be mid-write, and removing the file would silently drop its next save.
func liveSessionRemovableWithExistingTrash(sessionPath, trashPath string) (bool, error) {
	discardable, err := LiveSessionDiscardable(sessionPath)
	if err != nil {
		return false, err
	}
	duplicate := false
	if !discardable {
		duplicate, err = TrashSessionMatchesLive(sessionPath, trashPath)
		if err != nil {
			return false, err
		}
	}
	if !discardable && !duplicate {
		return false, nil
	}
	return !agent.SessionLeaseHeldByOtherRuntime(sessionPath), nil
}

func LiveSessionDiscardable(sessionPath string) (bool, error) {
	if agent.IsCleanupPending(sessionPath) {
		return true, nil
	}
	return LiveSessionContentDiscardable(sessionPath)
}

func LiveSessionContentDiscardable(sessionPath string) (bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	info, err := os.Stat(sessionPath)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if info.IsDir() {
		return false, nil
	}
	if info.Size() == 0 {
		return true, nil
	}
	session, err := agent.LoadSession(sessionPath)
	if err != nil {
		return false, nil
	}
	return !session.HasContent(), nil
}

func TrashSessionMatchesLive(sessionPath, trashPath string) (bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(trashPath, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", trashPath)
	}
	if _, err := os.Stat(sessionPath); err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	// Compare decoded transcripts, not .jsonl bytes: the .jsonl file is only
	// a checkpoint cache and can lag the authoritative event log (legacy
	// schema-1 sessions, a save whose non-fatal checkpoint write failed, a
	// crash between the log append and the checkpoint refresh), so two
	// byte-identical checkpoints can hide diverged event logs — and treating
	// them as duplicates would delete the live session's newer history.
	return agent.SessionsShareContent(sessionPath, trashPath)
}

// SessionFileHasConversationContent answers through agent's bounded content
// probe (tl1228): same verdict as the LoadSession+HasContent it replaces, but
// never materializing message bodies. The resolve phase of every session open
// ran a full replay here just for this boolean (measured 3.87s on a big
// session, tl1223); the probe turns it into a byte scan. The error contract
// is unchanged: a failed load reads as no content.
func SessionFileHasConversationContent(sessionPath string) bool {
	// tl2296 path-injection barrier: has-content = keep (conservative).
	if strings.Contains(sessionPath, "..") {
		return true
	}
	if strings.TrimSpace(sessionPath) == "" || agent.IsCleanupPending(sessionPath) {
		return false
	}
	info, err := os.Stat(sessionPath)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	return agent.SessionHasConversationContent(sessionPath)
}

func TrashSessionArtifactsBeforeMove(dir, sessionPath, key string, beforeMove func()) error {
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
	if err := ValidateSessionTrashTarget(dir, sessionPath, key); err != nil {
		return err
	}
	target, err := prepareSessionTrashTarget(dir, sessionPath, key)
	if err != nil {
		return err
	}
	if !target.shouldMove {
		return agent.ClearCleanupPending(sessionPath)
	}
	// Acquired after prepareSessionTrashTarget: the duplicate-trash path in
	// there takes its own removal guard, and the guard is not reentrant.
	guard, err := AcquireSessionRemovalGuardForOp("session_trash_move", sessionPath)
	if err != nil {
		return err
	}
	defer guard.Release()
	if err := callTopicDirMarkerInvalidator(dir); err != nil {
		return err
	}
	itemDir := target.itemDir
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	if target.allocateUnique {
		itemDir, err = ReserveUniqueSessionTrashItemDir(dir, key)
		if err != nil {
			return err
		}
	} else if err := os.MkdirAll(itemDir, 0o755); err != nil {
		return err
	}
	if beforeMove != nil {
		beforeMove()
	}
	// tl1442-ext: the full store inventory moves counted, the stem-prefix
	// sweep guarantees zero residue for shapes the inventory does not list,
	// and the deletion log carries the same counting keys as every other
	// deletion chain.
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

// TrashedBucketRecord is one listing-valid trash bucket with its trash-meta
// fields folded in (tl1474). The old chain read `.trash-meta.json` twice per
// record — once for the key inside the listing walk, once more via
// TrashedSessionDeletedAt during assembly — and on the reporting machine each
// of those tiny reads cost ~10ms cold. One read now feeds both.
type TrashedBucketRecord struct {
	Path      string // validated transcript path inside the bucket
	DeletedAt int64  // from the same meta bytes the key came from; 0 when absent/unparseable
}

// ListTrashedSessionBuckets is the folded form of ListTrashedSessionFiles:
// identical bucket walk, identical key selection, identical validation — with
// deletedAt captured from the same meta read instead of a second file read
// per record. Restore/purge/clear keep consuming ListTrashedSessionFiles.
func ListTrashedSessionBuckets(dir string) ([]TrashedBucketRecord, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	root := SessionTrashPath(dir)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []TrashedBucketRecord{}, nil
		}
		return nil, err
	}
	records := []TrashedBucketRecord{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		itemDir := filepath.Join(root, e.Name())
		keys := []string{}
		deletedAt := int64(0)
		if b, err := tabcore.ReadFileUTF8(filepath.Join(itemDir, SessionTrashMetaFile)); err == nil {
			var meta TrashedSessionMeta
			if json.Unmarshal(b, &meta) == nil {
				// Same bytes, same decode: deletedAt rides the key read
				// (TrashedSessionDeletedAt's semantics — unparseable/missing
				// meta yields 0 — preserved).
				deletedAt = meta.DeletedAt
				if store.IsSessionTranscriptName(meta.Key) {
					keys = append(keys, meta.Key)
				}
			}
		}
		if store.IsSessionTranscriptName(e.Name()) {
			keys = append(keys, e.Name())
		}
		if len(keys) == 0 {
			// tl1429b: a meta-less unique bucket (crash between the artifact
			// move and the meta write) used to vanish from this listing while
			// its bytes sat in the trash forever. Offer its transcript-named
			// entries and ValidateTrashedSessionPath's meta-less fallback
			// accepts the pair, keeping the record visible AND clearable.
			// tl1449: 从「恰 1」放宽为「取第一个」——多 transcript 桶此前整桶
			// 静默漏列。桶是还原/清除的单桶语义,一条记录足以代表整桶。
			inner, _ := os.ReadDir(itemDir)
			named := []string{}
			for _, fe := range inner {
				if !fe.IsDir() && store.IsSessionTranscriptName(fe.Name()) {
					named = append(named, fe.Name())
				}
			}
			if len(named) > 0 {
				keys = append(keys, named[0])
			}
		}
		// tl1449: 每桶至多出一条;transcript 已消失的空壳桶(meta 在、内容没了,
		// restore/purge 半途失败的中间态)此前因 os.Stat 失败被静默跳过——不可
		// 见即不可清,清空后永远躺在磁盘上(症状②③的磁盘残留面)。结构性有效
		// (validate 放行)即出记录;transcript 的存在与否不再决定列与不列。
		for _, key := range keys {
			path := filepath.Join(itemDir, key)
			validPath, _, _, err := ValidateTrashedSessionPath(dir, path)
			if err != nil {
				continue
			}
			// tl2296 path-injection barrier: guard the exact sink-reaching variable.
			if strings.Contains(validPath, "..") {
				continue
			}
			info, statErr := os.Stat(validPath)
			if statErr != nil && !os.IsNotExist(statErr) {
				continue
			}
			if statErr == nil && info.IsDir() {
				continue
			}
			records = append(records, TrashedBucketRecord{Path: validPath, DeletedAt: deletedAt})
			break
		}
	}
	return records, nil
}

func ListTrashedSessionFiles(dir string) ([]string, error) {
	records, err := ListTrashedSessionBuckets(dir)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(records))
	for i, record := range records {
		paths[i] = record.Path
	}
	return paths, nil
}

func TrashedSessionDeletedAt(path string) int64 {
	b, err := tabcore.ReadFileUTF8(filepath.Join(filepath.Dir(path), SessionTrashMetaFile))
	if err != nil {
		return 0
	}
	var meta TrashedSessionMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return 0
	}
	return meta.DeletedAt
}

func PurgeTrashedSessionFile(dir, path string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	_, key, itemDir, err := ValidateTrashedSessionPath(dir, path)
	if err != nil {
		return err
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	if err := os.RemoveAll(itemDir); err != nil {
		return err
	}
	if err := UpdateSessionTitles(dir, func(m map[string]string) bool {
		if _, ok := m[key]; !ok {
			return false
		}
		delete(m, key)
		return true
	}); err != nil {
		return err
	}
	if err := removeSessionDisplayKey(dir, key); err != nil {
		return err
	}
	if err := RemoveSessionPlannerDisplay(dir, key); err != nil {
		return err
	}
	return nil
}

func MovePathIfExists(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	if _, err := os.Lstat(src); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	// Try os.Rename first — it's atomic and fast when it works.
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if sourcePathMissing(src) {
		return nil
	} else if !isRenameCrossDeviceOrBusy(err) {
		return err
	}
	// Fallback: copy then remove. This handles cross-device moves and the
	// Windows case where a directory rename fails because a handle is briefly
	// held open (e.g. antivirus scan, indexing, or a just-closed file).
	return CopyAndRemove(src, dst)
}

// isRenameCrossDeviceOrBusy reports whether err is a cross-device rename or
// a "file busy" error that a copy+remove fallback can recover from.
func isRenameCrossDeviceOrBusy(err error) bool {
	if err == nil {
		return false
	}
	// Cross-device link.
	le := &os.LinkError{}
	if errors.As(err, &le) {
		if errors.Is(le.Err, syscall.EXDEV) {
			return true
		}
		// Windows: "The process cannot access the file because it is being used by another process."
		var errno syscall.Errno
		if errors.As(le.Err, &errno) {
			return errno == 32 // ERROR_SHARING_VIOLATION
		}
	}
	return false
}

func sourcePathMissing(src string) bool {
	// tl2296 path-injection barrier: missing = skip the move (conservative).
	if strings.Contains(src, "..") {
		return true
	}
	if strings.TrimSpace(src) == "" {
		return true
	}
	_, err := os.Lstat(src)
	return os.IsNotExist(err)
}

// CopyPathFn is a seam for tests to simulate a source vanishing mid-copy.
var CopyPathFn = CopyPath

// CopyAndRemove recursively copies src to dst, then removes src. Used as a
// fallback when os.Rename fails (cross-device or Windows file-lock races).
func CopyAndRemove(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	if err := CopyPathFn(src, dst); err != nil {
		if sourcePathMissing(src) {
			// The source vanished mid-copy; drop the partial destination so
			// the trash never keeps a truncated artifact that a later restore
			// would resurrect as a corrupted transcript.
			_ = os.RemoveAll(dst)
			return nil
		}
		return err
	}
	// On Windows, wait briefly for any file handle release.
	time.Sleep(10 * time.Millisecond)
	return os.RemoveAll(src)
}

func CopyPath(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	info, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		return CopySymlink(src, dst)
	case mode.IsDir():
		return CopyDir(src, dst, mode.Perm())
	case mode.IsRegular():
		return CopyFile(src, dst, mode.Perm())
	default:
		return fmt.Errorf("unsupported file type in rename fallback: %s", src)
	}
}

func CopyDir(src, dst string, mode os.FileMode) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	if err := os.MkdirAll(dst, mode); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		if os.IsNotExist(err) {
			_ = os.RemoveAll(dst)
			return nil
		}
		return err
	}
	for _, e := range entries {
		srcPath := filepath.Join(src, e.Name())
		dstPath := filepath.Join(dst, e.Name())
		if err := CopyPath(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func CopyFile(src, dst string, mode os.FileMode) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	// Open source file.
	in, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	// Create destination file.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		in.Close()
		return err
	}
	// Copy content.
	_, err = io.Copy(out, in)
	// Close both files before any removal.
	closeErr := out.Close()
	in.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return nil
}

func CopySymlink(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	target, err := os.Readlink(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.Symlink(target, dst)
}

func TrashSubagentArtifacts(dir, sessionPath, itemDir string, report *agent.TrashMoveReport) error {
	artifacts, err := agent.ListSubagentsByParent(dir, agent.BranchID(sessionPath))
	if err != nil {
		return err
	}
	trashSubagentDir := filepath.Join(itemDir, "subagents")
	for _, artifact := range artifacts {
		stem := strings.TrimSuffix(filepath.Base(artifact.SessionPath), store.SessionTranscriptSuffix)
		paths := []string{artifact.SessionPath, artifact.MetaPath}
		paths = append(paths, store.SessionSidecarFiles(artifact.SessionPath)...)
		for _, src := range paths {
			if strings.TrimSpace(src) == "" {
				continue
			}
			if _, err := agent.MoveTrashArtifactTo(src, filepath.Join(trashSubagentDir, filepath.Base(src)), stem, report); err != nil {
				return err
			}
		}
	}
	return nil
}

func CheckRestoreSubagentConflicts(dir, itemDir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	trashSubagentDir := filepath.Join(itemDir, "subagents")
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(trashSubagentDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", trashSubagentDir)
	}
	entries, err := os.ReadDir(trashSubagentDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		target := filepath.Join(dir, "subagents", entry.Name())
		// tl2296 path-injection barrier: guard the exact sink-reaching variable.
		if strings.Contains(target, "..") {
			return err
		}
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("subagent artifact already exists: %s", entry.Name())
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func RestoreSubagentArtifacts(dir, itemDir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	trashSubagentDir := filepath.Join(itemDir, "subagents")
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(trashSubagentDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", trashSubagentDir)
	}
	entries, err := os.ReadDir(trashSubagentDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := MovePathIfExists(filepath.Join(trashSubagentDir, entry.Name()), filepath.Join(dir, "subagents", entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// IsSessionShapedFileName reports whether a file name names a file the session
// surfaces may touch as a conversation transcript: a primary transcript, a
// guardian sidecar, or an unsaved-dump crash-safety copy. The guardian
// transcript is a session-shaped conversation in its own right — it is written
// through the same save path as a main transcript (internal/guardian
// Session.Save) and the versions panel lists it as a conversation the user can
// scan and preview (任务 1146 返修). The guardian and unsaved-dump exclusions
// in store.IsSessionTranscriptName are scan-time classification — a sidecar
// must not shadow its parent session in directory listings (incident F154-4;
// tl2127: a dump must never be ADOPTED as a session row) — not a containment
// verdict; this boundary only asks whether the file is transcript-shaped at
// all, while directory containment is enforced separately below. The dump
// inclusion here keeps the ownership/trash chains (archive meta pass, path
// validation) able to physically move an adopted dump family when the user
// deletes its leaked topic (the e746256bda94 precedent), while the listing
// exclusion keeps it invisible to every discovery surface.
func IsSessionShapedFileName(name string) bool {
	return store.IsSessionTranscriptName(name) ||
		strings.HasSuffix(name, ".guardian.jsonl") ||
		strings.HasSuffix(name, store.SessionUnsavedDumpSuffix)
}

func ValidateSessionPath(dir, sessionPath string) (string, string, error) {
	if strings.TrimSpace(sessionPath) == "" {
		return "", "", fmt.Errorf("empty session path")
	}
	// tl2076: DotDot barrier (tl2052/#353/#354 form, recognized by CodeQL's
	// TaintedPathCustomizations.DotDotCheck): a path containing a ".." segment
	// is not a session file path, so every IO face below (Lstat, EvalSymlinks)
	// is provably traversal-free. No-op for real session paths, which never
	// contain ".."; fail-closed for names carrying ".." as a bare substring.
	if strings.Contains(sessionPath, "..") {
		return "", "", fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	path := sessionPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(absDir, path)
	}
	absPath, err := filepath.Abs(path)
	// tl2296 path-injection barrier: guard the exact sink-reaching variable (tl2076 param guard upstream already present).
	if strings.Contains(absPath, "..") {
		return "", "", fmt.Errorf("invalid path %q: traversal not allowed", absPath)
	}
	if err != nil {
		return "", "", err
	}
	if !IsSessionShapedFileName(filepath.Base(absPath)) {
		return "", "", fmt.Errorf("not a session file: %s", sessionPath)
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("session path outside session dir: %s", sessionPath)
	}
	if info, err := os.Lstat(absPath); err == nil {
		if info.IsDir() {
			return "", "", fmt.Errorf("not a session file: %s", sessionPath)
		}
		realDir, dirErr := filepath.EvalSymlinks(absDir)
		if dirErr != nil {
			realDir = absDir
		}
		realPath, err := filepath.EvalSymlinks(absPath)
		if err != nil {
			return "", "", err
		}
		rel, err := filepath.Rel(realDir, realPath)
		if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
			return "", "", fmt.Errorf("session path escapes session dir: %s", sessionPath)
		}
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	return absPath, filepath.Base(absPath), nil
}

func ValidateTrashedSessionPath(dir, sessionPath string) (string, string, string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return "", "", "", fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(sessionPath, "..") {
		return "", "", "", fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.TrimSpace(sessionPath) == "" {
		return "", "", "", fmt.Errorf("empty session path")
	}
	root, err := filepath.Abs(SessionTrashPath(dir))
	if err != nil {
		return "", "", "", err
	}
	path := sessionPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	absPath, err := filepath.Abs(path)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(absPath, "..") {
		return "", "", "", fmt.Errorf("invalid path %q: traversal not allowed", absPath)
	}
	if err != nil {
		return "", "", "", err
	}
	if !store.IsSessionTranscriptName(filepath.Base(absPath)) {
		return "", "", "", fmt.Errorf("not a session file: %s", sessionPath)
	}
	rel, err := filepath.Rel(root, absPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return "", "", "", fmt.Errorf("session path outside trash dir: %s", sessionPath)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 {
		// tl1429b-2 .trash 白名单:结构不符的路径落到统一兜底(见下方),不再
		// 直接判死——清空/恢复本就是 .trash 内的销毁/取回语义。
		if accepted, abs, item := acceptTrashContainedSessionPath(root, absPath, fmt.Errorf("invalid trash session path: %s", sessionPath)); accepted {
			return abs, filepath.Base(abs), item, nil
		}
		return "", "", "", fmt.Errorf("invalid trash session path: %s", sessionPath)
	}
	if parts[0] != parts[1] {
		b, metaErr := tabcore.ReadFileUTF8(filepath.Join(root, parts[0], SessionTrashMetaFile))
		if metaErr == nil {
			var meta TrashedSessionMeta
			if json.Unmarshal(b, &meta) != nil || meta.Key != parts[1] {
				metaErr = fmt.Errorf("trash meta key mismatch")
			}
		}
		if metaErr != nil {
			// tl1429b: a unique bucket whose meta was lost (a crash between
			// the artifact move and the meta write, or a torn write) used to
			// hard-fail here, and every later purge/restore/clear of that
			// record surfaced as "trashed session path outside known session
			// dirs" — the stuck second trash record of the 2026-11-05
			// package-78 scene. The bucket lives inside .trash with a
			// transcript-named entry; purge/restore are destructive flows
			// over this directory by construction, so accept the pair when
			// the target file really sits in the bucket instead of wedging
			// on metadata.
			if _, statErr := os.Lstat(filepath.Join(root, parts[0], parts[1])); statErr != nil {
				// tl1429b-2 .trash 白名单:meta 与直读都救不回时,同样落到
				// 统一兜底(真实在桶内即放行),兜底不接再按原错误判死。
				if accepted, abs, item := acceptTrashContainedSessionPath(root, absPath, fmt.Errorf("invalid trash session path: %s", sessionPath)); accepted {
					return abs, filepath.Base(abs), item, nil
				}
				return "", "", "", fmt.Errorf("invalid trash session path: %s", sessionPath)
			}
		}
	}
	if info, err := os.Lstat(absPath); err == nil {
		if info.IsDir() {
			return "", "", "", fmt.Errorf("not a session file: %s", sessionPath)
		}
		realRoot, dirErr := filepath.EvalSymlinks(root)
		if dirErr != nil {
			realRoot = root
		}
		realPath, err := filepath.EvalSymlinks(absPath)
		if err != nil {
			return "", "", "", err
		}
		rel, err := filepath.Rel(realRoot, realPath)
		if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
			return "", "", "", fmt.Errorf("session path escapes trash dir: %s", sessionPath)
		}
	} else if !os.IsNotExist(err) {
		return "", "", "", err
	}
	return absPath, filepath.Base(absPath), filepath.Dir(absPath), nil
}

// acceptTrashContainedSessionPath is the tl1429b-2 last-resort whitelist for a
// trashed-session path that failed the strict structural checks: accept it
// when the target PROVABLY sits inside this trash root — a transcript-named,
// existing file at least one bucket level below .trash with no ".." escape
// (the earlier checks already rejected non-transcript names and raw escapes).
// Purge/restore are destructive flows scoped to this directory by
// construction; a wedge here is the "trashed session path outside known
// session dirs" dead end the 2026-11-06 package-79 scene reported for the
// stuck second record. The strict error rides the log line so the next field
// report carries the WHY without another package round-trip.
func acceptTrashContainedSessionPath(root, absPath string, strictErr error) (bool, string, string) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return false, "", ""
	}
	if strings.Contains(absPath, "..") {
		return false, "", ""
	}
	if !store.IsSessionTranscriptName(filepath.Base(absPath)) {
		return false, "", ""
	}
	rel, err := filepath.Rel(root, absPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return false, "", ""
	}
	if len(strings.Split(rel, string(filepath.Separator))) < 2 {
		return false, "", "" // directly inside .trash root: no bucket, refuse
	}
	info, err := os.Lstat(absPath)
	if err != nil || info.IsDir() {
		return false, "", ""
	}
	slog.Info("desktop: accepted a trash-contained session path through the whitelist fallback",
		"session_base", filepath.Base(absPath), "strict_error", strictErr.Error())
	return true, absPath, filepath.Dir(absPath)
}

type SessionDisplayMap map[string]map[string]string

type SessionPlannerDisplayMap map[string][]PlannerDisplayTurn

type PlannerDisplayTurn struct {
	TurnID   string                   `json:"turnId,omitempty"`
	UserHash string                   `json:"userHash"`
	Messages []tabcore.HistoryMessage `json:"messages"`
}

var errCorruptSessionPlannerDisplay = errors.New("corrupt planner display sidecar")

// SessionPlannerDisplayUpdateAfterLoad is a subprocess-test seam. Production
// leaves it nil; tests use it to force two independent processes into the old
// stale read-modify-write window without relying on scheduler timing.
var SessionPlannerDisplayUpdateAfterLoad func()

func MessageDisplayKey(content string) string {
	sum := sha256.Sum256([]byte(content))
	return fmt.Sprintf("%x", sum[:])
}

// LoadSessionDisplays reads the display sidecar. Task 371 (B7): the write path
// reports a corrupt sidecar strictly, but the read path used to swallow the
// same corruption and hand back an empty map — display names silently reverted
// to raw prompts and the next read-modify-write persisted the loss. A corrupt
// file is now backed up before any later save overwrites it, and said so.
func LoadSessionDisplays(dir string) SessionDisplayMap {
	m := SessionDisplayMap{}
	path := SessionDisplayPath(dir)
	b, err := tabcore.ReadFileUTF8(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("desktop: failed to read session display sidecar; falling back to raw titles", "path", path, "err", err)
		}
		return m
	}
	if err := json.Unmarshal(b, &m); err != nil {
		if bakErr := fileutil.BackupCorruptJSONFile(path, b, 0o600); bakErr != nil {
			slog.Error("desktop: session display sidecar corrupt AND backup failed; next save wipes remaining names", "path", path, "err", err, "backupErr", bakErr)
		} else {
			slog.Warn("desktop: session display sidecar corrupt; corrupt copy backed up", "path", path, "backup", path+".corrupt", "err", err)
		}
	}
	return m
}

func SessionPlannerDisplayPath(dir string) string {
	return filepath.Join(dir, SessionPlannerDisplayFile)
}

func LoadSessionPlannerDisplays(dir string) SessionPlannerDisplayMap {
	// 任务 451 方案 A：改为带 mtime+size 校验、写侧失效与并发单飞的侧车
	// 缓存，消除每次切片对项目级 .planner-display.json 的整读+重解析
	// （打点 planner-turns 相位，实测 38-41%）。外语义不变：文件缺席、读
	// 失败、解析失败仍回非 nil 空 map；返回值共享只读。
	return LoadCachedSessionPlannerDisplays(dir)
}

func loadSessionPlannerDisplaysForUpdate(dir string) (SessionPlannerDisplayMap, error) {
	m := SessionPlannerDisplayMap{}
	b, err := tabcore.ReadFileUTF8(SessionPlannerDisplayPath(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%w: %w", errCorruptSessionPlannerDisplay, err)
	}
	if m == nil {
		m = SessionPlannerDisplayMap{}
	}
	return m, nil
}

func SaveSessionPlannerDisplays(dir string, m SessionPlannerDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := fileutil.AtomicWriteFile(SessionPlannerDisplayPath(dir), b, 0o600); err != nil {
		return err
	}
	// 任务 451 方案 A 写侧失效：写成功即删缓存条目，下一次装载重读，
	// 不依赖 mtime 粒度。
	InvalidateSessionPlannerDisplayCache(dir)
	return nil
}

func SaveOrRemoveSessionPlannerDisplays(dir string, m SessionPlannerDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if len(m) == 0 {
		err := os.Remove(SessionPlannerDisplayPath(dir))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		// 删除成功同样失效缓存（条目可能是负缓存"文件缺席"，也可能
		// 是过期数据）。
		InvalidateSessionPlannerDisplayCache(dir)
		return nil
	}
	return SaveSessionPlannerDisplays(dir, m)
}

func UpdateSessionPlannerDisplays(dir string, recoverCorrupt bool, mutate func(SessionPlannerDisplayMap) bool) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.TrimSpace(dir) == "" {
		return errors.New("planner display directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), SessionSidecarQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, SessionPlannerDisplayPath(dir)+".lock", SessionPlannerDisplayExternalLockTimeout)
	if err != nil {
		return fmt.Errorf("lock planner display sidecar: %w", err)
	}
	defer release()

	m, err := loadSessionPlannerDisplaysForUpdate(dir)
	if err != nil {
		if !recoverCorrupt || !errors.Is(err, errCorruptSessionPlannerDisplay) {
			return err
		}
		// A corrupt shared map cannot be edited safely. Destructive cleanup is
		// allowed to retire the unreadable sidecar so deleted-session display
		// data does not linger and later records can start from a valid map.
		if removeErr := os.Remove(SessionPlannerDisplayPath(dir)); removeErr != nil && !os.IsNotExist(removeErr) {
			return errors.Join(err, removeErr)
		}
		m = SessionPlannerDisplayMap{}
	}
	if SessionPlannerDisplayUpdateAfterLoad != nil {
		SessionPlannerDisplayUpdateAfterLoad()
	}
	if !mutate(m) {
		return nil
	}
	return SaveOrRemoveSessionPlannerDisplays(dir, m)
}

func RecordSessionPlannerDisplay(dir, sessionPath, userContent string, messages []tabcore.HistoryMessage) error {
	return RecordSessionPlannerDisplayForTurn(dir, sessionPath, "", userContent, messages)
}

func RemoveSessionPlannerDisplay(dir, sessionPath string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	key := filepath.Base(sessionPath)
	return UpdateSessionPlannerDisplays(dir, true, func(m SessionPlannerDisplayMap) bool {
		if _, ok := m[key]; !ok {
			return false
		}
		delete(m, key)
		return true
	})
}

func PruneSessionPlannerDisplays(dir string, protected map[string]struct{}) error {
	return UpdateSessionPlannerDisplays(dir, true, func(m SessionPlannerDisplayMap) bool {
		changed := false
		for key := range m {
			if sessionDisplayKeyStillOwned(dir, key, protected) {
				continue
			}
			delete(m, key)
			changed = true
		}
		return changed
	})
}

func SessionPlannerDisplayTurns(dir, sessionPath string) []PlannerDisplayTurn {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	turns := LoadSessionPlannerDisplays(dir)[filepath.Base(sessionPath)]
	if len(turns) == 0 {
		return nil
	}
	out := make([]PlannerDisplayTurn, 0, len(turns))
	for _, turn := range turns {
		if strings.TrimSpace(turn.UserHash) == "" || len(turn.Messages) == 0 {
			continue
		}
		messages := tabcore.CloneHistoryMessages(turn.Messages)
		// tl1923 存量处置：transient 化之前落盘的 sentinel 禁用/恢复告知行
		// 仍留在 sidecar 里，读侧在此剔除（显示面自然消失，sidecar 不写回
		// ——显示数据可再生，写回要过 filelock 并发面，风险大于收益）。
		// 匹配集合与发射方同源：禁用告知是 boot 发射方硬编码的中文固定文案
		// （不走 i18n，任何语言同值）；恢复告知引用 i18n 三语 catalog 现值。
		var filtered []tabcore.HistoryMessage
		for _, msg := range messages {
			if isSentinelTransientNoticeRow(msg) {
				continue
			}
			filtered = append(filtered, msg)
		}
		if len(filtered) == 0 {
			continue
		}
		out = append(out, PlannerDisplayTurn{
			TurnID:   turn.TurnID,
			UserHash: turn.UserHash,
			Messages: filtered,
		})
	}
	return out
}

// isSentinelTransientNoticeRow reports whether a persisted history row is one
// of the [sentinel].disabled_rules notices that tl1923 made transient. Rows
// written before the change carry no Notice Code, so the match is by exact
// content: the disabled notice's fixed Chinese text (the emitter hard-codes
// it, every language sees the same string) and the restored notice's three
// catalogue values (emitted under whichever language the process ran with).
// Exact equality only — no prefix/substring — so tool outputs or user messages
// quoting the wording can never be caught by this filter.
func isSentinelTransientNoticeRow(msg tabcore.HistoryMessage) bool {
	if msg.Role != "notice" {
		return false
	}
	if msg.Code == event.NoticeCodeSentinelDisabledRules || msg.Code == event.NoticeCodeSentinelDisabledRulesRestored {
		return true
	}
	if msg.Content == "Sentinel 硬规则已被配置禁用。" {
		return true
	}
	for _, catalog := range []i18n.Messages{i18n.English, i18n.Chinese, i18n.ChineseTraditional} {
		if msg.Content == catalog.SentinelDisabledRulesRestored {
			return true
		}
	}
	return false
}

func SaveSessionDisplays(dir string, m SessionDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(SessionDisplayPath(dir), b, 0o600)
}

func saveOrRemoveSessionDisplays(dir string, m SessionDisplayMap) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if len(m) == 0 {
		err := os.Remove(SessionDisplayPath(dir))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return SaveSessionDisplays(dir, m)
}

// updateSessionDisplays serializes the display sidecar's read-modify-write
// cycle. Parallel tabs can record display text concurrently; atomic rename
// protects readers from partial JSON but cannot prevent the last writer from
// replacing another tab's freshly added keys (#6873).
func updateSessionDisplays(dir string, mutate func(SessionDisplayMap) bool) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.TrimSpace(dir) == "" {
		return errors.New("display directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), SessionSidecarQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, SessionDisplayPath(dir)+".lock", SessionDisplayExternalLockTimeout)
	if err != nil {
		return fmt.Errorf("lock display sidecar: %w", err)
	}
	defer release()

	m := LoadSessionDisplays(dir)
	if !mutate(m) {
		return nil
	}
	return saveOrRemoveSessionDisplays(dir, m)
}

func removeSessionDisplayKey(dir, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	return updateSessionDisplays(dir, func(m SessionDisplayMap) bool {
		if m[key] == nil {
			return false
		}
		delete(m, key)
		return true
	})
}

func RemoveSessionDisplay(dir, sessionPath string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	return removeSessionDisplayKey(dir, filepath.Base(sessionPath))
}

func PruneSessionDisplays(dir string, protected map[string]struct{}) error {
	return updateSessionDisplays(dir, func(m SessionDisplayMap) bool {
		if len(m) == 0 {
			return false
		}
		changed := false
		for key := range m {
			if sessionDisplayKeyStillOwned(dir, key, protected) {
				continue
			}
			delete(m, key)
			changed = true
		}
		return changed
	})
}

func sessionDisplayKeyStillOwned(dir, key string, protected map[string]struct{}) bool {
	key = strings.TrimSpace(key)
	if key == "" || filepath.Base(key) != key || !store.IsSessionTranscriptName(key) {
		return false
	}
	if protected != nil {
		if _, ok := protected[key]; ok {
			return true
		}
	}
	sessionPath := filepath.Join(dir, key)
	if info, err := os.Stat(sessionPath); err == nil && !info.IsDir() {
		return true
	}
	trashPath := filepath.Join(SessionTrashPath(dir), key, key)
	if info, err := os.Stat(trashPath); err == nil && !info.IsDir() {
		return true
	}
	if paths, err := ListTrashedSessionFiles(dir); err == nil {
		for _, path := range paths {
			if filepath.Base(path) == key {
				return true
			}
		}
	}
	return false
}

func RecordSessionDisplay(dir, sessionPath, content, display string) error {
	if strings.TrimSpace(sessionPath) == "" || content == display || strings.TrimSpace(display) == "" {
		return nil
	}
	return updateSessionDisplays(dir, func(m SessionDisplayMap) bool {
		key := filepath.Base(sessionPath)
		if m[key] == nil {
			m[key] = map[string]string{}
		}
		m[key][MessageDisplayKey(content)] = display
		return true
	})
}

// SessionDisplayResolver loads the sidecar once and returns a per-message
// resolver, so a transcript of N messages doesn't re-read .display.json N times.
func SessionDisplayResolver(dir, sessionPath string) func(content string) string {
	return SessionDisplayResolverFromMap(LoadSessionDisplays(dir), sessionPath)
}

func SessionDisplayResolverFromMap(displays SessionDisplayMap, sessionPath string) func(content string) string {
	byHash := displays[filepath.Base(sessionPath)]
	return func(content string) string {
		if byHash != nil {
			if display := byHash[MessageDisplayKey(content)]; strings.TrimSpace(display) != "" {
				return display
			}
		}
		return historyReplayUserContent(content)
	}
}

func ResolveSessionDisplay(dir, sessionPath, content string) string {
	return SessionDisplayResolver(dir, sessionPath)(content)
}

// ── 宿主侧 hook（main init 装配；nil=跳过，tl2010e sink-hook 先例）─────────

// topicDirMarkerInvalidator：topic 目录标记失效（topic_migration_marker.go，F1 批锚定）。
var topicDirMarkerInvalidator func(dir string) error

// historyReplayUserContent 包内私有副本（迁移前自根 app_history.go 经 main 符号引用；
// 1 行 control 组合，副本义务：与根 app_history.go historyReplayUserContent 双份同改，
// 登记 handoff tl2011 §双份同改——先例 unixMilliOrZero tl2009）。
func historyReplayUserContent(content string) string {
	return control.StripReferencedContextPrefix(control.StripComposePrefixes(content))
}

// loadStringMapForUpdate 整迁自根 tabs.go（唯一调用方即本文件，零副本）。
func loadStringMapForUpdate(path string) (map[string]string, error) {
	m := map[string]string{}
	b, err := tabcore.ReadFileUTF8(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return map[string]string{}, nil
	}
	return m, nil
}

// callTopicDirMarkerInvalidator nil 安全委托（迁移前无条件调用 invalidateTopicDirMarkers；
// main init 必装，nil 仅出现在包内裸测试路径——按无宿主降级跳过）。
func callTopicDirMarkerInvalidator(dir string) error {
	if topicDirMarkerInvalidator == nil {
		return nil
	}
	return topicDirMarkerInvalidator(dir)
}

// topicSessionIndexInvalidator：topic 会话索引失效（tabs.go invalidateTopicSessionIndexForPath，F1 批锚定）。
var topicSessionIndexInvalidator func(path string)

// topicOwnedResidueRemover：topic 归属残留清除（topic_archive_terminal.go removeSessionOwnedResidue，F1 批锚定）。
var topicOwnedResidueRemover func(sessionPath, key string)

// callTopicSessionIndexInvalidator nil 安全委托。
func callTopicSessionIndexInvalidator(path string) {
	if topicSessionIndexInvalidator == nil {
		return
	}
	topicSessionIndexInvalidator(path)
}

// callTopicOwnedResidueRemover nil 安全委托。
func callTopicOwnedResidueRemover(sessionPath, key string) {
	if topicOwnedResidueRemover == nil {
		return
	}
	topicOwnedResidueRemover(sessionPath, key)
}

// callPlannerDisplayRecorder nil 安全委托（同上）。
// SetHostHooks main init 装配入口（见各 hook var 注释；包内裸测试不装=无宿主降级跳过）。
func SetHostHooks(
	topicInvalidator func(dir string) error,
	topicIndexInvalidator func(path string),
	topicResidueRemover func(sessionPath, key string),
) {
	topicDirMarkerInvalidator = topicInvalidator
	topicSessionIndexInvalidator = topicIndexInvalidator
	topicOwnedResidueRemover = topicResidueRemover
}

// ReconcileDesktopCleanupPendingLocked 迁移自根留根件（tl2011 S2 追加段：其 trash 兄弟
// 已随包，App 状态触点为零，包内直落）。Caller holds a.sessionRemovalMu（锁获取点仍在
// main 侧 App 方法，评估报告 §6-2 铁律不变）。
// reconcileDesktopCleanupPendingLocked runs the cleanup-pending reconcile for
// one session dir. Caller holds a.sessionRemovalMu (the restore preflight
// calls this variant from inside its own held mutex).
func ReconcileDesktopCleanupPendingLocked(dir string) error {
	return agent.ReconcileCleanupPending(dir, func(item agent.CleanupPendingInfo) error {
		if strings.TrimSpace(item.Meta.Operation) == "delete" {
			sessionPath, key, err := ValidateSessionPath(dir, item.SessionPath)
			if err != nil {
				return err
			}
			return ReconcileDesktopTrashSessionArtifacts(dir, sessionPath, key)
		}
		return RemoveDesktopSessionArtifacts(item.SessionPath)
	})
}
