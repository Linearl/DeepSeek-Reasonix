package main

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

	"reasonix/internal/agent"
	"reasonix/internal/config"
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

const sessionTitlesFile = ".titles.json"
const sessionDisplayFile = ".display.json"
const sessionPlannerDisplayFile = ".planner-display.json"
const sessionTrashDir = ".trash"
const sessionTrashMetaFile = ".trash-meta.json"

const (
	// Durable sidecar publication includes an fsync while holding the update
	// lock. Keep enough queue budget for a burst of in-process writers on
	// slower Windows disks, but fail external contention quickly so turn
	// completion and retry-queue handoff do not stall behind another process.
	sessionSidecarQueueTimeout        = 5 * time.Second
	sessionSidecarExternalLockTimeout = 750 * time.Millisecond
)

var (
	sessionTitlesQueueTimeout                = sessionSidecarQueueTimeout
	sessionPlannerDisplayExternalLockTimeout = sessionSidecarExternalLockTimeout
	sessionDisplayExternalLockTimeout        = sessionSidecarExternalLockTimeout
)

func sessionTitlesPath(dir string) string  { return filepath.Join(dir, sessionTitlesFile) }
func sessionDisplayPath(dir string) string { return filepath.Join(dir, sessionDisplayFile) }
func sessionTrashPath(dir string) string   { return filepath.Join(dir, sessionTrashDir) }

func desktopSessionDir(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		// Task 156.B (audit §R6): an empty root means "global scope". Global
		// sessions live under the global-workspace project dir — the same
		// directory every other desktop component uses for global scope
		// (session_catalog_targets.go, topic_archive.go, tabs.go). Resolving
		// via os.Getwd() made the target depend on the process launch dir,
		// which silently scattered global sessions (or errored) depending on
		// how the app was started.
		return desktopSessionDir(globalWorkspaceRoot())
	}
	if dir := config.ProjectSessionDir(root); dir != "" {
		return dir
	}
	return config.SessionDir()
}

func loadSessionTitlesForUpdate(dir string) (map[string]string, error) {
	return loadStringMapForUpdate(sessionTitlesPath(dir))
}

func updateSessionTitles(dir string, mutate func(map[string]string) bool) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("title directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionTitlesQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, sessionTitlesPath(dir)+".lock", sessionSidecarExternalLockTimeout)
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
	return saveSessionTitles(dir, m)
}

// saveSessionTitles writes the map durably and atomically. Keep this on the
// shared helper so the temporary file is fsynced before it is published.
func saveSessionTitles(dir string, m map[string]string) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(sessionTitlesPath(dir), b, 0o600)
}

// setSessionTitle sets (or, with an empty title, clears) a session's custom name.
func setSessionTitle(dir, sessionPath, title string) error {
	sessionPath, _, err := validateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	key := filepath.Base(sessionPath)
	return updateSessionTitles(dir, func(m map[string]string) bool {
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

// deleteSessionFile moves a session's .jsonl and file sidecars into the local
// trash. Title/display sidecars stay in place so trash previews and restores can
// preserve the user's labels.
func deleteSessionFile(dir, sessionPath string) error {
	sessionPath, key, err := validateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	return trashSessionArtifacts(dir, sessionPath, key)
}

type trashedSessionMeta struct {
	Key       string `json:"key"`
	DeletedAt int64  `json:"deletedAt"`
}

// errSessionBusyElsewhere is the sanitized error surfaced when a destructive
// session operation is blocked by a live owner. It intentionally carries no
// writer id, hostname, or path. tl1258: the bare "in use" sentence failed the
// UX bar — the closing clause names the next step (close the other window /
// quit the other instance, then retry) so surfaces that show only the
// sentinel text still land an actionable message.
var errSessionBusyElsewhere = errors.New("this session is in use by another Reasonix window or process — close that window (or quit the other Reasonix instance), then retry")

// errSessionBusyZombie is the tl 1201 classification for a refusal whose
// recorded holder pid is DEAD: no window exists to close, so the old
// "in use by another window" text sent the user into the close-the-other-
// window loop. The actionable repair is the restart that reaps the crashed
// holder. Still sanitized (no path).
var errSessionBusyZombie = errors.New("this session was left locked by a crashed Reasonix process — restart Reasonix to clear it, then retry")

// errSessionBusyUnidentifiedHolder is the tl1383 classification for a refusal
// whose lease error carries NO usable holder identity (holder_class=unknown
// pid=0 — the 2026-11-04 08:23/09:08 archive refusals). "In use by another
// Reasonix window" sent the user hunting for a window nobody can name; the
// holder here is by definition unidentifiable (the record was lost while the
// refusal state survived). tl1392 copy discipline: the named next step must
// exist and work. Force archive is the repair the sweep actually implements
// (disk leftover retirement PLUS the tl1392 in-process orphan sweep), so it
// leads; the restart recommendation moved out of THIS form — restart only
// provably clears the DISK-residue shapes (errSessionBusyZombie keeps it),
// while the in-process orphan form came back after restarts because the boot
// restore re-acquired the session. Still sanitized (no path, no pid).
var errSessionBusyUnidentifiedHolder = errors.New("this session's lease is locked by a leftover record whose holder cannot be identified — use force archive to clear the leftover, then retry")

// errSessionBusyUnidentifiedHolderAfterForce is the tl1392 copy for a refusal
// that SURVIVES a force archive in the identity-missing form: force already
// ran its sweeps (disk leftovers + in-process orphans), so recommending force
// again is the self-referential loop the package-73 user was stuck in, and a
// bare "restart clears it" over-promises (the boot restore can re-acquire the
// session). What remains is a holder this code cannot name: the honest next
// steps are the report (desktop.log carries the sweep's audit lines) and the
// restart-then-archive-before-opening fallback. Never marked forceable — the
// frontend must not offer the force button the user just clicked.
var errSessionBusyUnidentifiedHolderAfterForce = errors.New("force archive cleared the leftover lease records, but this session is still held inside this Reasonix window by an unidentified holder — attach desktop.log and report this, or restart Reasonix and archive before the session opens")

// sessionLeaseHeldBusyAfterForceError wraps a force-archive refusal whose
// cause is still the identity-missing form. Error() renders the after-force
// copy (never a second force recommendation); Unwrap keeps the original chain
// reachable so errors.As(*agent.SessionLeaseError) and
// errors.Is(agent.ErrSessionLeaseHeld) keep working for logs and probes.
type sessionLeaseHeldBusyAfterForceError struct{ cause error }

func (e *sessionLeaseHeldBusyAfterForceError) Error() string {
	return errSessionBusyUnidentifiedHolderAfterForce.Error()
}

func (e *sessionLeaseHeldBusyAfterForceError) Unwrap() []error {
	return []error{errSessionBusyUnidentifiedHolderAfterForce, e.cause}
}

// sessionLeaseHeldBusyError wraps a lease-held refusal so the tl1201 sentinel
// classification (zombie vs live holder) keeps flowing through errors.Is
// while the original *agent.SessionLeaseError stays reachable for the detail
// renderer (tl1258: the batch failure list shows holder pid, acquire time,
// and the matching next step instead of one bare "in use" line per topic).
type sessionLeaseHeldBusyError struct{ cause error }

func (e *sessionLeaseHeldBusyError) Error() string {
	// tl1367-fix defect A: the single-archive chain (TrashTopic / TrashTopicForce /
	// DeleteSession) used to render only the classification sentinel, so the
	// frontend never saw the holder block and every lease-busy toast degraded to
	// the generic "another Reasonix window" copy even when the holder was this
	// very window. Render the full detail — the same machine-readable holder
	// block + sentence the batch failure list and the occupancy probe already
	// show (sessionLeaseBusyDetail) — while Unwrap keeps the sentinel reachable
	// for errors.Is and the original lease error reachable for errors.As.
	return sessionLeaseBusyDetail(e.cause)
}

// Unwrap exposes both faces: the classified sentinel (sentinel comparisons
// across the desktop codebase keep working) and the original lease error
// (errors.As(*agent.SessionLeaseError) keeps working for detail rendering).
func (e *sessionLeaseHeldBusyError) Unwrap() []error {
	return []error{sessionLeaseBusyClassification(e.cause), e.cause}
}

// sessionLeaseBusyDetail renders the complete human-facing reason for a
// lease-held refusal: who holds the session (this instance / another live
// window / a crashed leftover / a reused pid) plus the matching next step.
// tl1367 line 1: every holder branch now carries the full holder identity —
// process name and image path, hostname, acquire time, writer id — so the
// user and the log can tell exactly WHICH program holds the session without
// capturing the scene by hand. tl1367 line 2: the text is prefixed with the
// machine-readable holder block ([reasonix-holder k="v" ...], see
// sessionLeaseHolderBlock) so the frontend can render localized copy from
// structured values while an older frontend that toasts the raw text still
// reads a complete English sentence. Refusals without usable lease info
// degrade to the upgraded errSessionBusyElsewhere text.
func sessionLeaseBusyDetail(err error) string {
	var leaseErr *agent.SessionLeaseError
	if errors.As(err, &leaseErr) && leaseErr != nil && (leaseErr.Info == nil || leaseErr.Info.PID <= 0) {
		// tl1383: no usable identity — never the "another window" fallback
		// (the user would hunt for a window nobody can name). The leftover
		// copy names the two repairs that work without a holder identity.
		return errSessionBusyUnidentifiedHolder.Error()
	}
	if errors.As(err, &leaseErr) && leaseErr != nil && leaseErr.Info != nil && leaseErr.Info.PID > 0 {
		info := leaseErr.Info
		since := desktopLeaseSinceSuffix(info)
		identity := leaseHolderIdentityText(info)
		block := sessionLeaseHolderBlock(sessionLeaseHolderClass(info, desktopLeaseAlive), info)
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
			if !desktopLeaseAlive(info.PID) {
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
	return errSessionBusyElsewhere.Error()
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

// sessionLeaseBusyClassification maps a lease-held refusal onto the sanitized
// busy error. A refusal with no usable holder identity reports
// errSessionBusyUnidentifiedHolder (tl1383: never the "another window" copy
// for a holder nobody can name); a holder pid that is alive (or unknown but
// named) is real mutual exclusion and reports errSessionBusyElsewhere
// unchanged; a DEAD pid is the zombie leftover form and reports
// errSessionBusyZombie (tl 1201) — and so is an ALIVE pid whose executable is
// not this application (tl1367: pid reuse, a stale record with no window to
// close, same restart-to-clear repair).
func sessionLeaseBusyClassification(err error) error {
	var leaseErr *agent.SessionLeaseError
	if errors.As(err, &leaseErr) && leaseErr != nil {
		if leaseErr.Info == nil || leaseErr.Info.PID <= 0 {
			return errSessionBusyUnidentifiedHolder
		}
		if pid := leaseErr.Info.PID; pid != os.Getpid() {
			if !desktopLeaseAlive(pid) || !agent.ProcessLooksLikeSelf(pid) {
				return errSessionBusyZombie
			}
		}
	}
	return errSessionBusyElsewhere
}

// acquireSessionRemovalGuard wraps agent.TryAcquireSessionRemovalGuard with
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
// acquireSessionRemovalGuard is the op-tag-free form kept for existing
// callers and tests; production flows use acquireSessionRemovalGuardForOp so
// the field log can pair acquire/refuse/heal timelines per component
// (tl1429b-2: the 08:26 loop was unattributable because only refusals logged).
func acquireSessionRemovalGuard(sessionPath string) (*agent.SessionRemovalGuard, error) {
	return acquireSessionRemovalGuardForOp("archive", sessionPath)
}

// acquireSessionRemovalGuardForOp wraps agent.TryAcquireSessionRemovalGuard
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
func acquireSessionRemovalGuardForOp(op, sessionPath string) (*agent.SessionRemovalGuard, error) {
	started := time.Now()
	guard, err := withSessionLeaseContentionRetry(func() (*agent.SessionRemovalGuard, error) {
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
			if healed, healErr := healUnidentifiedLeaseHolder(sessionPath, err); healErr == nil {
				slog.Info("desktop: removal guard healed an unidentified lease holder via reclaim",
					"op", op, "session_base", filepath.Base(sessionPath),
					"waited_ms", time.Since(started).Milliseconds())
				return healed, nil
			}
			return nil, &sessionLeaseHeldBusyError{cause: err}
		}
		return nil, err
	}
	slog.Info("desktop: session removal guard acquired",
		"op", op, "session_base", filepath.Base(sessionPath),
		"waited_ms", time.Since(started).Milliseconds())
	return guard, nil
}

// sessionLeaseHolderIdentityMissing reports whether a lease refusal names no
// usable holder at all (no readable identity record, or a record without a
// pid). tl1383: this is the residue form — a live holder's identity is always
// published into the held .lease.lock, so identity-missing means the record
// was lost (torn write, AV quarantine, external delete) while a stale refusal
// state survived. The classification maps this form onto
// errSessionBusyUnidentifiedHolder so the copy never misdirects the user to a
// window that may not exist.
func sessionLeaseHolderIdentityMissing(err error) bool {
	var leaseErr *agent.SessionLeaseError
	if !errors.As(err, &leaseErr) || leaseErr == nil {
		return false
	}
	return leaseErr.Info == nil || leaseErr.Info.PID <= 0
}

// sessionLeaseHealCandidate reports whether a removal-guard refusal is the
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
func sessionLeaseHealCandidate(sessionPath string, cause error) bool {
	if sessionLeaseHolderIdentityMissing(cause) {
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

// healUnidentifiedLeaseHolder is the tl1383 one-shot repair for a removal-guard
// refusal in the residue shape: reclaim the lease through the
// OS-lock-arbitrated primitive (a live holder's lock keeps it failing; a
// leftover with a free lock is adopted and its stale registry entry
// overwritten), then convert the adopted lease into the removal guard the
// caller wanted. Any failure returns the original refusal path — the heal only
// ever ADDS a success form, it never widens what gets refused or grabbed.
func healUnidentifiedLeaseHolder(sessionPath string, cause error) (*agent.SessionRemovalGuard, error) {
	if !sessionLeaseHealCandidate(sessionPath, cause) {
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

func sessionOwnedArtifactPaths(sessionPath string) []string {
	key := filepath.Base(sessionPath)
	artifacts := sessionTrashArtifacts(sessionPath, key)
	paths := make([]string, 0, len(artifacts))
	for _, artifact := range artifacts {
		if strings.TrimSpace(artifact.src) != "" {
			paths = append(paths, artifact.src)
		}
	}
	return paths
}

func trashSessionArtifacts(dir, sessionPath, key string) error {
	return trashSessionArtifactsBeforeMove(dir, sessionPath, key, nil)
}

// sessionRemovalMuWaitBudget bounds how long a background reconcile waits for
// the session-removal mutex before giving this pass up (tl1429b-2). The mutex
// holders are bounded operations (an archive's trash phase, a restore
// preflight), so a short wait almost always succeeds; on timeout the
// cleanup-pending markers simply persist and the next boot/reconcile retries.
// Var: tests shorten it (same seam convention as deferredRebuildRetryInterval).
var sessionRemovalMuWaitBudget = 5 * time.Second

// sessionRemovalMuPollInterval paces the bounded mutex wait the same way the
// terminal archive paces its gate waits.
const sessionRemovalMuPollInterval = 25 * time.Millisecond

// lockSessionRemovalMuBounded takes a.sessionRemovalMu, waiting up to
// sessionRemovalMuWaitBudget. It reports false when the mutex stayed busy for
// the whole budget — callers skip their pass instead of racing the in-flight
// removal flow. Lock order note: callers may already hold runtimeRebuildMu
// (controller boot reconciles run under it), which matches the documented
// runtimeRebuildMu → sessionRemovalMu order; nothing takes runtimeRebuildMu
// while holding sessionRemovalMu.
func (a *App) lockSessionRemovalMuBounded() bool {
	deadline := time.Now().Add(sessionRemovalMuWaitBudget)
	for {
		if a.sessionRemovalMu.TryLock() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(sessionRemovalMuPollInterval)
	}
}

// reconcileDesktopCleanupPending is the controller-boot reconciler entry
// (CleanupPendingReconciler). tl1429b-2: the reconcile takes the session's
// removal guard per pending session, so it MUST serialize with the archive /
// restore / delayed-trash flows on a.sessionRemovalMu — an unserialized
// reconcile raced an in-flight removal guard, got refused, healed past it by
// evicting the LIVE guard's handles (the sweep treated an in-flight removal
// guard as an orphan), and trashed the same session concurrently — the
// 2026-11-06 08:26 refuse→heal(cleared=1)→refuse loop with double trash
// records. Busy for the whole budget: skip this pass; the markers persist and
// the next reconcile point retries.
func (a *App) reconcileDesktopCleanupPending(dir string) error {
	if !a.lockSessionRemovalMuBounded() {
		slog.Warn("desktop: cleanup-pending reconcile skipped this pass; a removal flow holds the session mutex",
			"dir_base", filepath.Base(dir))
		return nil
	}
	defer a.sessionRemovalMu.Unlock()
	return reconcileDesktopCleanupPendingLocked(dir)
}

// reconcileDesktopCleanupPendingLocked runs the cleanup-pending reconcile for
// one session dir. Caller holds a.sessionRemovalMu (the restore preflight
// calls this variant from inside its own held mutex).
func reconcileDesktopCleanupPendingLocked(dir string) error {
	return agent.ReconcileCleanupPending(dir, func(item agent.CleanupPendingInfo) error {
		if strings.TrimSpace(item.Meta.Operation) == "delete" {
			sessionPath, key, err := validateSessionPath(dir, item.SessionPath)
			if err != nil {
				return err
			}
			return reconcileDesktopTrashSessionArtifacts(dir, sessionPath, key)
		}
		return removeDesktopSessionArtifacts(item.SessionPath)
	})
}

func validateSessionTrashTarget(dir, sessionPath, key string) error {
	if _, err := os.Stat(sessionPath); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	itemDir := filepath.Join(sessionTrashPath(dir), key)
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
	if _, err := os.Stat(sessionPath); os.IsNotExist(err) {
		return preparedSessionTrashTarget{}, nil
	} else if err != nil {
		return preparedSessionTrashTarget{}, err
	}
	itemDir := filepath.Join(sessionTrashPath(dir), key)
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
				return preparedSessionTrashTarget{}, removeDesktopSessionArtifacts(sessionPath)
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

func reserveUniqueSessionTrashItemDir(dir, key string) (string, error) {
	root := sessionTrashPath(dir)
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
	discardable, err := liveSessionDiscardable(sessionPath)
	if err != nil {
		return false, err
	}
	duplicate := false
	if !discardable {
		duplicate, err = trashSessionMatchesLive(sessionPath, trashPath)
		if err != nil {
			return false, err
		}
	}
	if !discardable && !duplicate {
		return false, nil
	}
	return !agent.SessionLeaseHeldByOtherRuntime(sessionPath), nil
}

func liveSessionDiscardable(sessionPath string) (bool, error) {
	if agent.IsCleanupPending(sessionPath) {
		return true, nil
	}
	return liveSessionContentDiscardable(sessionPath)
}

func liveSessionContentDiscardable(sessionPath string) (bool, error) {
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

func trashSessionMatchesLive(sessionPath, trashPath string) (bool, error) {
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

// sessionFileHasConversationContent answers through agent's bounded content
// probe (tl1228): same verdict as the LoadSession+HasContent it replaces, but
// never materializing message bodies. The resolve phase of every session open
// ran a full replay here just for this boolean (measured 3.87s on a big
// session, tl1223); the probe turns it into a byte scan. The error contract
// is unchanged: a failed load reads as no content.
func sessionFileHasConversationContent(sessionPath string) bool {
	if strings.TrimSpace(sessionPath) == "" || agent.IsCleanupPending(sessionPath) {
		return false
	}
	info, err := os.Stat(sessionPath)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	return agent.SessionHasConversationContent(sessionPath)
}

func trashSessionArtifactsBeforeMove(dir, sessionPath, key string, beforeMove func()) error {
	if err := validateSessionTrashTarget(dir, sessionPath, key); err != nil {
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
	guard, err := acquireSessionRemovalGuardForOp("session_trash_move", sessionPath)
	if err != nil {
		return err
	}
	defer guard.Release()
	if err := invalidateTopicDirMarkers(dir); err != nil {
		return err
	}
	itemDir := target.itemDir
	if target.allocateUnique {
		itemDir, err = reserveUniqueSessionTrashItemDir(dir, key)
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
	report, err := moveSessionTrashArtifactsToBucket(dir, sessionPath, key, itemDir)
	if err != nil {
		return err
	}
	if err := guard.RemoveSidecarsAndRelease(); err != nil {
		return err
	}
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

// trashedBucketRecord is one listing-valid trash bucket with its trash-meta
// fields folded in (tl1474). The old chain read `.trash-meta.json` twice per
// record — once for the key inside the listing walk, once more via
// trashedSessionDeletedAt during assembly — and on the reporting machine each
// of those tiny reads cost ~10ms cold. One read now feeds both.
type trashedBucketRecord struct {
	Path      string // validated transcript path inside the bucket
	DeletedAt int64  // from the same meta bytes the key came from; 0 when absent/unparseable
}

// listTrashedSessionBuckets is the folded form of listTrashedSessionFiles:
// identical bucket walk, identical key selection, identical validation — with
// deletedAt captured from the same meta read instead of a second file read
// per record. Restore/purge/clear keep consuming listTrashedSessionFiles.
func listTrashedSessionBuckets(dir string) ([]trashedBucketRecord, error) {
	root := sessionTrashPath(dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []trashedBucketRecord{}, nil
		}
		return nil, err
	}
	records := []trashedBucketRecord{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		itemDir := filepath.Join(root, e.Name())
		keys := []string{}
		deletedAt := int64(0)
		if b, err := readFileUTF8(filepath.Join(itemDir, sessionTrashMetaFile)); err == nil {
			var meta trashedSessionMeta
			if json.Unmarshal(b, &meta) == nil {
				// Same bytes, same decode: deletedAt rides the key read
				// (trashedSessionDeletedAt's semantics — unparseable/missing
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
			// entries and validateTrashedSessionPath's meta-less fallback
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
			validPath, _, _, err := validateTrashedSessionPath(dir, path)
			if err != nil {
				continue
			}
			info, statErr := os.Stat(validPath)
			if statErr != nil && !os.IsNotExist(statErr) {
				continue
			}
			if statErr == nil && info.IsDir() {
				continue
			}
			records = append(records, trashedBucketRecord{Path: validPath, DeletedAt: deletedAt})
			break
		}
	}
	return records, nil
}

func listTrashedSessionFiles(dir string) ([]string, error) {
	records, err := listTrashedSessionBuckets(dir)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(records))
	for i, record := range records {
		paths[i] = record.Path
	}
	return paths, nil
}

func trashedSessionDeletedAt(path string) int64 {
	b, err := readFileUTF8(filepath.Join(filepath.Dir(path), sessionTrashMetaFile))
	if err != nil {
		return 0
	}
	var meta trashedSessionMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return 0
	}
	return meta.DeletedAt
}

func purgeTrashedSessionFile(dir, path string) error {
	_, key, itemDir, err := validateTrashedSessionPath(dir, path)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(itemDir); err != nil {
		return err
	}
	if err := updateSessionTitles(dir, func(m map[string]string) bool {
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
	if err := removeSessionPlannerDisplay(dir, key); err != nil {
		return err
	}
	return nil
}

func movePathIfExists(src, dst string) error {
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
	return copyAndRemove(src, dst)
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
	if strings.TrimSpace(src) == "" {
		return true
	}
	_, err := os.Lstat(src)
	return os.IsNotExist(err)
}

// copyPathFn is a seam for tests to simulate a source vanishing mid-copy.
var copyPathFn = copyPath

// copyAndRemove recursively copies src to dst, then removes src. Used as a
// fallback when os.Rename fails (cross-device or Windows file-lock races).
func copyAndRemove(src, dst string) error {
	if err := copyPathFn(src, dst); err != nil {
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

func copyPath(src, dst string) error {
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
		return copySymlink(src, dst)
	case mode.IsDir():
		return copyDir(src, dst, mode.Perm())
	case mode.IsRegular():
		return copyFile(src, dst, mode.Perm())
	default:
		return fmt.Errorf("unsupported file type in rename fallback: %s", src)
	}
}

func copyDir(src, dst string, mode os.FileMode) error {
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
		if err := copyPath(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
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

func copySymlink(src, dst string) error {
	target, err := os.Readlink(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.Symlink(target, dst)
}

func trashSubagentArtifacts(dir, sessionPath, itemDir string, report *agent.TrashMoveReport) error {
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

func checkRestoreSubagentConflicts(dir, itemDir string) error {
	trashSubagentDir := filepath.Join(itemDir, "subagents")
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
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("subagent artifact already exists: %s", entry.Name())
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func restoreSubagentArtifacts(dir, itemDir string) error {
	trashSubagentDir := filepath.Join(itemDir, "subagents")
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
		if err := movePathIfExists(filepath.Join(trashSubagentDir, entry.Name()), filepath.Join(dir, "subagents", entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// isSessionShapedFileName reports whether a file name names a file the session
// surfaces may touch as a conversation transcript: a primary transcript, or a
// guardian sidecar. The guardian transcript is a session-shaped conversation in
// its own right — it is written through the same save path as a main
// transcript (internal/guardian Session.Save) and the versions panel lists it
// as a conversation the user can scan and preview (任务 1146 返修). The
// guardian exclusion in store.IsSessionTranscriptName is scan-time
// classification — a sidecar must not shadow its parent session in directory
// listings (incident F154-4) — not a containment verdict; this boundary only
// asks whether the file is transcript-shaped at all, while directory
// containment is enforced separately below.
func isSessionShapedFileName(name string) bool {
	return store.IsSessionTranscriptName(name) || strings.HasSuffix(name, ".guardian.jsonl")
}

func validateSessionPath(dir, sessionPath string) (string, string, error) {
	if strings.TrimSpace(sessionPath) == "" {
		return "", "", fmt.Errorf("empty session path")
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
	if err != nil {
		return "", "", err
	}
	if !isSessionShapedFileName(filepath.Base(absPath)) {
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

func validateTrashedSessionPath(dir, sessionPath string) (string, string, string, error) {
	if strings.TrimSpace(sessionPath) == "" {
		return "", "", "", fmt.Errorf("empty session path")
	}
	root, err := filepath.Abs(sessionTrashPath(dir))
	if err != nil {
		return "", "", "", err
	}
	path := sessionPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	absPath, err := filepath.Abs(path)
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
		b, metaErr := readFileUTF8(filepath.Join(root, parts[0], sessionTrashMetaFile))
		if metaErr == nil {
			var meta trashedSessionMeta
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

type sessionDisplayMap map[string]map[string]string

type sessionPlannerDisplayMap map[string][]plannerDisplayTurn

type plannerDisplayTurn struct {
	TurnID   string           `json:"turnId,omitempty"`
	UserHash string           `json:"userHash"`
	Messages []HistoryMessage `json:"messages"`
}

var errCorruptSessionPlannerDisplay = errors.New("corrupt planner display sidecar")

// sessionPlannerDisplayUpdateAfterLoad is a subprocess-test seam. Production
// leaves it nil; tests use it to force two independent processes into the old
// stale read-modify-write window without relying on scheduler timing.
var sessionPlannerDisplayUpdateAfterLoad func()

func messageDisplayKey(content string) string {
	sum := sha256.Sum256([]byte(content))
	return fmt.Sprintf("%x", sum[:])
}

// loadSessionDisplays reads the display sidecar. Task 371 (B7): the write path
// reports a corrupt sidecar strictly, but the read path used to swallow the
// same corruption and hand back an empty map — display names silently reverted
// to raw prompts and the next read-modify-write persisted the loss. A corrupt
// file is now backed up before any later save overwrites it, and said so.
func loadSessionDisplays(dir string) sessionDisplayMap {
	m := sessionDisplayMap{}
	path := sessionDisplayPath(dir)
	b, err := readFileUTF8(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("desktop: failed to read session display sidecar; falling back to raw titles", "path", path, "err", err)
		}
		return m
	}
	if err := json.Unmarshal(b, &m); err != nil {
		if bakErr := backupCorruptJSONFile(path, b, 0o600); bakErr != nil {
			slog.Error("desktop: session display sidecar corrupt AND backup failed; next save wipes remaining names", "path", path, "err", err, "backupErr", bakErr)
		} else {
			slog.Warn("desktop: session display sidecar corrupt; corrupt copy backed up", "path", path, "backup", path+".corrupt", "err", err)
		}
	}
	return m
}

// backupCorruptJSONFile preserves unreadable JSON beside itself (best effort)
// before a later write replaces it. Shared by the B3/B7/B8 read paths; callers
// pass the same mode the live file is written with.
func backupCorruptJSONFile(path string, data []byte, mode os.FileMode) error {
	_ = os.Remove(path + ".corrupt")
	return os.WriteFile(path+".corrupt", data, mode)
}

func sessionPlannerDisplayPath(dir string) string {
	return filepath.Join(dir, sessionPlannerDisplayFile)
}

func loadSessionPlannerDisplays(dir string) sessionPlannerDisplayMap {
	// 任务 451 方案 A：改为带 mtime+size 校验、写侧失效与并发单飞的侧车
	// 缓存，消除每次切片对项目级 .planner-display.json 的整读+重解析
	// （打点 planner-turns 相位，实测 38-41%）。外语义不变：文件缺席、读
	// 失败、解析失败仍回非 nil 空 map；返回值共享只读。
	return loadCachedSessionPlannerDisplays(dir)
}

func loadSessionPlannerDisplaysForUpdate(dir string) (sessionPlannerDisplayMap, error) {
	m := sessionPlannerDisplayMap{}
	b, err := readFileUTF8(sessionPlannerDisplayPath(dir))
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
		m = sessionPlannerDisplayMap{}
	}
	return m, nil
}

func saveSessionPlannerDisplays(dir string, m sessionPlannerDisplayMap) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := fileutil.AtomicWriteFile(sessionPlannerDisplayPath(dir), b, 0o600); err != nil {
		return err
	}
	// 任务 451 方案 A 写侧失效：写成功即删缓存条目，下一次装载重读，
	// 不依赖 mtime 粒度。
	invalidateSessionPlannerDisplayCache(dir)
	return nil
}

func saveOrRemoveSessionPlannerDisplays(dir string, m sessionPlannerDisplayMap) error {
	if len(m) == 0 {
		err := os.Remove(sessionPlannerDisplayPath(dir))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		// 删除成功同样失效缓存（条目可能是负缓存"文件缺席"，也可能
		// 是过期数据）。
		invalidateSessionPlannerDisplayCache(dir)
		return nil
	}
	return saveSessionPlannerDisplays(dir, m)
}

func updateSessionPlannerDisplays(dir string, recoverCorrupt bool, mutate func(sessionPlannerDisplayMap) bool) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("planner display directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionSidecarQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, sessionPlannerDisplayPath(dir)+".lock", sessionPlannerDisplayExternalLockTimeout)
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
		if removeErr := os.Remove(sessionPlannerDisplayPath(dir)); removeErr != nil && !os.IsNotExist(removeErr) {
			return errors.Join(err, removeErr)
		}
		m = sessionPlannerDisplayMap{}
	}
	if sessionPlannerDisplayUpdateAfterLoad != nil {
		sessionPlannerDisplayUpdateAfterLoad()
	}
	if !mutate(m) {
		return nil
	}
	return saveOrRemoveSessionPlannerDisplays(dir, m)
}

func recordSessionPlannerDisplay(dir, sessionPath, userContent string, messages []HistoryMessage) error {
	return recordSessionPlannerDisplayForTurn(dir, sessionPath, "", userContent, messages)
}

func recordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent string, messages []HistoryMessage) error {
	if strings.TrimSpace(sessionPath) == "" || strings.TrimSpace(userContent) == "" || len(messages) == 0 {
		return nil
	}
	key := filepath.Base(sessionPath)
	turn := plannerDisplayTurn{
		TurnID:   strings.TrimSpace(turnID),
		UserHash: messageDisplayKey(userContent),
		Messages: cloneHistoryMessages(messages),
	}
	return updateSessionPlannerDisplays(dir, false, func(m sessionPlannerDisplayMap) bool {
		if turn.TurnID != "" {
			for i := range m[key] {
				if m[key][i].TurnID == turn.TurnID {
					m[key][i] = turn
					return true
				}
			}
		}
		m[key] = append(m[key], turn)
		return true
	})
}

func removeSessionPlannerDisplay(dir, sessionPath string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	key := filepath.Base(sessionPath)
	return updateSessionPlannerDisplays(dir, true, func(m sessionPlannerDisplayMap) bool {
		if _, ok := m[key]; !ok {
			return false
		}
		delete(m, key)
		return true
	})
}

func pruneSessionPlannerDisplays(dir string, protected map[string]struct{}) error {
	return updateSessionPlannerDisplays(dir, true, func(m sessionPlannerDisplayMap) bool {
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

func sessionPlannerDisplayTurns(dir, sessionPath string) []plannerDisplayTurn {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	turns := loadSessionPlannerDisplays(dir)[filepath.Base(sessionPath)]
	if len(turns) == 0 {
		return nil
	}
	out := make([]plannerDisplayTurn, 0, len(turns))
	for _, turn := range turns {
		if strings.TrimSpace(turn.UserHash) == "" || len(turn.Messages) == 0 {
			continue
		}
		messages := cloneHistoryMessages(turn.Messages)
		// tl1923 存量处置：transient 化之前落盘的 sentinel 禁用/恢复告知行
		// 仍留在 sidecar 里，读侧在此剔除（显示面自然消失，sidecar 不写回
		// ——显示数据可再生，写回要过 filelock 并发面，风险大于收益）。
		// 匹配集合与发射方同源：禁用告知是 boot 发射方硬编码的中文固定文案
		// （不走 i18n，任何语言同值）；恢复告知引用 i18n 三语 catalog 现值。
		var filtered []HistoryMessage
		for _, msg := range messages {
			if isSentinelTransientNoticeRow(msg) {
				continue
			}
			filtered = append(filtered, msg)
		}
		if len(filtered) == 0 {
			continue
		}
		out = append(out, plannerDisplayTurn{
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
func isSentinelTransientNoticeRow(msg HistoryMessage) bool {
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

func saveSessionDisplays(dir string, m sessionDisplayMap) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(sessionDisplayPath(dir), b, 0o600)
}

func saveOrRemoveSessionDisplays(dir string, m sessionDisplayMap) error {
	if len(m) == 0 {
		err := os.Remove(sessionDisplayPath(dir))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return saveSessionDisplays(dir, m)
}

// updateSessionDisplays serializes the display sidecar's read-modify-write
// cycle. Parallel tabs can record display text concurrently; atomic rename
// protects readers from partial JSON but cannot prevent the last writer from
// replacing another tab's freshly added keys (#6873).
func updateSessionDisplays(dir string, mutate func(sessionDisplayMap) bool) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("display directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionSidecarQueueTimeout)
	defer cancel()
	release, err := filelock.AcquireWithExternalTimeout(ctx, sessionDisplayPath(dir)+".lock", sessionDisplayExternalLockTimeout)
	if err != nil {
		return fmt.Errorf("lock display sidecar: %w", err)
	}
	defer release()

	m := loadSessionDisplays(dir)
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
	return updateSessionDisplays(dir, func(m sessionDisplayMap) bool {
		if m[key] == nil {
			return false
		}
		delete(m, key)
		return true
	})
}

func removeSessionDisplay(dir, sessionPath string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	return removeSessionDisplayKey(dir, filepath.Base(sessionPath))
}

func pruneSessionDisplays(dir string, protected map[string]struct{}) error {
	return updateSessionDisplays(dir, func(m sessionDisplayMap) bool {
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
	trashPath := filepath.Join(sessionTrashPath(dir), key, key)
	if info, err := os.Stat(trashPath); err == nil && !info.IsDir() {
		return true
	}
	if paths, err := listTrashedSessionFiles(dir); err == nil {
		for _, path := range paths {
			if filepath.Base(path) == key {
				return true
			}
		}
	}
	return false
}

func recordSessionDisplay(dir, sessionPath, content, display string) error {
	if strings.TrimSpace(sessionPath) == "" || content == display || strings.TrimSpace(display) == "" {
		return nil
	}
	return updateSessionDisplays(dir, func(m sessionDisplayMap) bool {
		key := filepath.Base(sessionPath)
		if m[key] == nil {
			m[key] = map[string]string{}
		}
		m[key][messageDisplayKey(content)] = display
		return true
	})
}

// sessionDisplayResolver loads the sidecar once and returns a per-message
// resolver, so a transcript of N messages doesn't re-read .display.json N times.
func sessionDisplayResolver(dir, sessionPath string) func(content string) string {
	return sessionDisplayResolverFromMap(loadSessionDisplays(dir), sessionPath)
}

func sessionDisplayResolverFromMap(displays sessionDisplayMap, sessionPath string) func(content string) string {
	byHash := displays[filepath.Base(sessionPath)]
	return func(content string) string {
		if byHash != nil {
			if display := byHash[messageDisplayKey(content)]; strings.TrimSpace(display) != "" {
				return display
			}
		}
		return historyReplayUserContent(content)
	}
}

func resolveSessionDisplay(dir, sessionPath, content string) string {
	return sessionDisplayResolver(dir, sessionPath)(content)
}
