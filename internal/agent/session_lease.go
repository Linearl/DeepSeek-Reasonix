package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/fileutil"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/store"
)

var ErrSessionLeaseHeld = errors.New("session lease held by another runtime")

// sessionLeaseOwners reserves a canonical session path for one in-process
// acquisition attempt or live lease. sessionLeaseActiveOwners contains only
// generations that have acquired the cross-process lock and written their
// lease metadata. Keeping the two states separate prevents ownership-sensitive
// repair from treating a pending or failed acquisition as proof of ownership.
// Storing identities instead of bare sentinels lets release and reclaim use
// CompareAndDelete without an old generation evicting a newer one.
var (
	sessionLeaseOwners       sync.Map
	sessionLeaseActiveOwners sync.Map
	sessionLeaseSeq          atomic.Uint64
)

// sessionLeaseLiveLeases tracks every live *SessionLease this process holds,
// keyed by canonical session path. tl1392: a lease whose desktop-layer binding
// was lost (a tab closed without release, a collab bridge drop) used to be
// unreachable to force-archive repair — its in-process owner entry and its OS
// lock handle both survived with nothing left able to name them, so every
// re-acquire bounced off the registry entry while the disk said "no holder".
// The registry gives the orphan sweep (SweepOrphanInProcessSessionLease) a
// real handle to release exactly the object that blocks the session.
var sessionLeaseLiveLeases sync.Map

// registerSessionLeaseLive publishes l as the live lease for its path. The
// acquire paths call it right before returning the lease; the last writer of
// a path wins (a reclaim overwrites a stale predecessor whose lock it already
// proved dead).
func registerSessionLeaseLive(l *SessionLease) {
	if l == nil || l.path == "" {
		return
	}
	sessionLeaseLiveLeases.Store(l.path, l)
}

// unregisterSessionLeaseLive retires l's registration, but only while it is
// still the registered lease for the path — a successor (reclaim/handoff
// takeover) must never be unregistered by a stale predecessor's teardown.
func unregisterSessionLeaseLive(l *SessionLease) {
	if l == nil {
		return
	}
	if cur, ok := sessionLeaseLiveLeases.Load(l.path); ok && cur == l {
		sessionLeaseLiveLeases.Delete(l.path)
	}
}

// liveSessionLeaseFor returns the registered lease for path, skipping entries
// whose release has already begun. It never invents a lease from the owner
// map: only objects this process actually acquired and has not released are
// returned.
func liveSessionLeaseFor(path string) *SessionLease {
	cur, ok := sessionLeaseLiveLeases.Load(path)
	if !ok {
		return nil
	}
	lease, _ := cur.(*SessionLease)
	if lease == nil || lease.Released() {
		return nil
	}
	return lease
}

type SessionLeaseInfo struct {
	SessionPath      string    `json:"session_path"`
	WriterID         string    `json:"writer_id"`
	PID              int       `json:"pid"`
	Hostname         string    `json:"hostname,omitempty"`
	AcquiredAt       time.Time `json:"acquired_at"`
	HandoffTo        string    `json:"handoff_to,omitempty"`
	HandoffID        string    `json:"handoff_id,omitempty"`
	HandoffExpiresAt time.Time `json:"handoff_expires_at,omitempty"`
	// Turn is the optional active-turn registration for this session (task
	// 290 S1). Absent (nil) means "no turn registered by this writer" and
	// keeps the sidecar byte-identical to the pre-290 shape. Readers that do
	// not know the field ignore it (standard encoding/json behavior — the
	// same compatibility the handoff fields rely on).
	Turn *SessionLeaseTurn `json:"turn,omitempty"`
}

// SessionLeaseTurn names the turn a writer is currently running inside the
// leased session so another local process can address it (task 290). The
// control endpoint is short-lived: it only exists while the turn runs, and
// the token dies with the turn. This record is purely for lookup — it grants
// no write authority and is never a recovery input (turnevent.Ledger stays
// the single authority for turn state).
type SessionLeaseTurn struct {
	TurnID    string                   `json:"turn_id"`
	Status    string                   `json:"status,omitempty"`
	StartedAt time.Time                `json:"started_at"`
	Control   *SessionLeaseTurnControl `json:"control,omitempty"`
}

// SessionLeaseTurnControl is the loopback-only dispatch endpoint of the
// process that owns the turn. kind is "tcp" for now (127.0.0.1/::1 only);
// the token is a short-lived shared secret, never written to transcripts.
type SessionLeaseTurnControl struct {
	Kind  string `json:"kind"`
	Addr  string `json:"addr"`
	Token string `json:"token,omitempty"`
}

// MarshalJSON makes the zero time genuinely optional. encoding/json does not
// apply omitempty to a value time.Time, and writing year 1 would make legacy
// metadata look like an explicit (expired) reservation. Older readers still
// ignore these unknown fields, but they do not enforce an active reservation:
// every concurrent writer sharing a state directory must therefore be upgraded
// before takeover is used.
func (i SessionLeaseInfo) MarshalJSON() ([]byte, error) {
	type wire struct {
		SessionPath      string     `json:"session_path"`
		WriterID         string     `json:"writer_id"`
		PID              int        `json:"pid"`
		Hostname         string     `json:"hostname,omitempty"`
		AcquiredAt       time.Time  `json:"acquired_at"`
		HandoffTo        string     `json:"handoff_to,omitempty"`
		HandoffID        string     `json:"handoff_id,omitempty"`
		HandoffExpiresAt *time.Time `json:"handoff_expires_at,omitempty"`
		// Task 290 S1: kept in lockstep with the struct tag above — the wire
		// copy is hand-written, so a field missing here is silently dropped
		// from every persisted sidecar (the 81/123 render-table lesson).
		Turn *SessionLeaseTurn `json:"turn,omitempty"`
	}
	var expires *time.Time
	if !i.HandoffExpiresAt.IsZero() {
		value := i.HandoffExpiresAt
		expires = &value
	}
	return json.Marshal(wire{
		SessionPath: i.SessionPath, WriterID: i.WriterID, PID: i.PID, Hostname: i.Hostname,
		AcquiredAt: i.AcquiredAt, HandoffTo: i.HandoffTo, HandoffID: i.HandoffID, HandoffExpiresAt: expires,
		Turn: i.Turn,
	})
}

// SessionLeaseHandoffWindow bounds how long a released lease stays reserved
// for its explicitly named successor. The OS lock is free during this window,
// but new-version callers must present the matching writer and generation.
const SessionLeaseHandoffWindow = 30 * time.Second

const sessionLeaseOwnerOffset int64 = 1

func sessionLeaseOwnerBytes(b []byte) []byte {
	payload := make([]byte, sessionLeaseOwnerOffset+int64(len(b)))
	payload[0] = ' '
	copy(payload[sessionLeaseOwnerOffset:], b)
	return payload
}

type SessionLeaseError struct {
	Path string
	Info *SessionLeaseInfo
	// HeldInProcess is the tl1429 in-process registry evidence for the lock
	// behind this refusal: when the on-disk identity record is missing or
	// pid-less (the constant pid=0 form), the registry still says WHO holds
	// the lock (which runtime/op, since when). Empty when the registry holds
	// no entry for the lock — i.e. a genuinely unbooked holder.
	HeldInProcess []SessionLockHolderEvidence
}

func (e *SessionLeaseError) Error() string {
	if e == nil {
		return ErrSessionLeaseHeld.Error()
	}
	var msg string
	if e.Info != nil && e.Info.WriterID != "" {
		msg = fmt.Sprintf("%s: %s is held by %s", ErrSessionLeaseHeld, e.Path, e.Info.WriterID)
	} else {
		msg = fmt.Sprintf("%s: %s", ErrSessionLeaseHeld, e.Path)
	}
	if len(e.HeldInProcess) > 0 {
		msg += " (lock held inside this process: " + e.HeldInProcess[0].String() + ")"
	}
	return msg
}

func (e *SessionLeaseError) Unwrap() error {
	return ErrSessionLeaseHeld
}

type SessionLease struct {
	path            string
	ownerID         uint64
	mu              sync.Mutex
	leaseLock       *sessionLockFile
	released        bool
	writeGeneration uint64
	// activeSaves counts authority-guarded save cycles still inside path/file
	// locks. Release waits for this to reach zero so a rebind cannot revoke
	// mid-write and create an ABA ownership hole.
	activeSaves int
	// releaseWait is closed when activeSaves drains to zero while a Release
	// is waiting. At most one waiter is parked.
	releaseWait chan struct{}
	// writerOnce caches the SessionWriter facade for this lease. One writer
	// per lease keeps the writer's save serialization meaningful across
	// controller rebinds.
	writerOnce sync.Once
	writer     *SessionWriter
	// beforeReleaseLock is a test hook for the registry-before-unlock invariant.
	beforeReleaseLock func()
	// beforeReleaseWait is a test hook reached only after Release observes an
	// in-flight authority-guarded save and before it parks.
	beforeReleaseWait func()
	// beforeHandoffWrite is a test hook for reservation persistence failures.
	beforeHandoffWrite func() error
}

// Writer returns the single SessionWriter facade bound to this lease. The
// first call creates it; every authority minted for a controller rebind goes
// through the same writer, so all of the lease's saves serialize together.
func (l *SessionLease) Writer() *SessionWriter {
	if l == nil {
		return nil
	}
	l.writerOnce.Do(func() {
		info, err := LoadSessionLeaseInfo(l.path)
		if err != nil || info == nil {
			info = &SessionLeaseInfo{}
		}
		l.writer = &SessionWriter{lease: l, info: *info}
	})
	return l.writer
}

func TryAcquireSessionLease(path string) (*SessionLease, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("empty session path")
	}
	path = canonicalSessionSavePath(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	ownerID := sessionLeaseSeq.Add(1)
	if _, loaded := sessionLeaseOwners.LoadOrStore(path, ownerID); loaded {
		info, _ := LoadSessionLeaseInfo(path)
		return nil, &SessionLeaseError{Path: path, Info: info}
	}
	leaseLock, err := tryTakeSessionLeaseLock(path)
	if err != nil {
		sessionLeaseOwners.CompareAndDelete(path, ownerID)
		if errors.Is(err, ErrSessionLeaseHeld) {
			info, _ := LoadSessionLeaseInfo(path)
			return nil, &SessionLeaseError{Path: path, Info: info}
		}
		return nil, err
	}
	// tl1429: name the hold in the in-process lock registry so a later refusal
	// can dump WHO holds the lock (runtime/op + time) instead of pid=0.
	leaseLock.annotateSessionLock("session_lease_acquire")
	// A handoff reservation is stored inside the lock file before the previous
	// holder unlocks it. Re-check only after acquiring the OS lock so a plain
	// contender cannot race between reservation publication and unlock.
	if info, infoErr := LoadSessionLeaseInfo(path); infoErr == nil && handoffReservationActive(info, time.Now().UTC()) {
		leaseLock.Unlock()
		sessionLeaseOwners.CompareAndDelete(path, ownerID)
		return nil, &SessionLeaseError{Path: path, Info: info}
	}
	// The OS lock proves any active-registry entry left without its reservation
	// is stale. Clear it before publishing this generation.
	sessionLeaseActiveOwners.Delete(path)
	lease := &SessionLease{path: path, ownerID: ownerID, leaseLock: leaseLock}
	if err := publishSessionLeaseOwner(leaseLock, path); err != nil {
		lease.Release()
		return nil, err
	}
	sessionLeaseActiveOwners.Store(path, ownerID)
	registerSessionLeaseLive(lease)
	return lease, nil
}

// TryReclaimCurrentProcessSessionLease re-acquires a lease whose in-process
// owner entry was orphaned (a lease dropped without Release). The OS lease
// lock is the arbiter: an active holder keeps its lock file locked for the
// whole hold, so reclaiming from one fails with ErrSessionLeaseHeld without
// touching the holder's entry. Holding the lock proves nobody does, which
// also covers metadata-damage states — a missing or unreadable lease info
// (deleted by the user, quarantined by AV, torn by a crash) with a free lock
// is a leftover, not a holder, and must not wedge the session as busy.
func TryReclaimCurrentProcessSessionLease(path string) (*SessionLease, error) {
	path = canonicalSessionSavePath(path)
	info, err := LoadSessionLeaseInfo(path)
	switch {
	case err == nil:
		if handoffReservationActive(info, time.Now().UTC()) {
			return nil, &SessionLeaseError{Path: path, Info: info}
		}
		if info == nil || info.PID != os.Getpid() || info.WriterID != SessionWriterID() {
			// A readable info naming another live runtime: never steal it.
			// (A crashed foreign leftover is separated from a live holder by
			// the lock probe in SessionLeaseHeldByOtherRuntime; reclaim is
			// only for leases this process lost track of.)
			return nil, &SessionLeaseError{Path: path, Info: info}
		}
	case os.IsNotExist(err):
		// The holder finished releasing (info removed first) or the sidecar
		// was deleted out from under an orphaned entry. Either way the lock
		// probe below decides; info identity has nothing left to say.
		info = nil
	default:
		// Unreadable info hides the holder's identity, but the lock still
		// tells the truth: a live holder keeps it locked. Fall through to the
		// probe instead of wedging on metadata damage.
		info = nil
	}
	leaseLock, err := tryTakeSessionLeaseLock(path)
	if err != nil {
		if errors.Is(err, ErrSessionLeaseHeld) {
			return nil, &SessionLeaseError{Path: path, Info: info}
		}
		return nil, err
	}
	leaseLock.annotateSessionLock("session_lease_reclaim")
	// Holding the OS lock proves no live lease owns this path right now, so
	// overwriting the stale owner entry is safe; concurrent reclaimers fail
	// the lock above and never reach this store, and a stale lease released
	// later misses its CompareAndDelete against the new owner id.
	ownerID := sessionLeaseSeq.Add(1)
	lease := &SessionLease{path: path, ownerID: ownerID, leaseLock: leaseLock}
	sessionLeaseActiveOwners.Delete(path)
	sessionLeaseOwners.Store(path, ownerID)
	if err := publishSessionLeaseOwner(leaseLock, path); err != nil {
		lease.Release()
		return nil, err
	}
	sessionLeaseActiveOwners.Store(path, ownerID)
	registerSessionLeaseLive(lease)
	return lease, nil
}

// SessionLeaseHeldByOtherRuntime reports whether path's session lease is held
// by a live runtime other than the calling process. Callers use it to keep
// destructive operations away from sessions another process may be writing;
// leases held by this process report false because callers tear their own
// runtimes down before acting. The lock file is only probed when a foreign
// lease info file exists, so the common uncontended case never touches the
// lock; a probe cannot steal a live lease because holders keep the lock held
// for their whole lifetime.
func SessionLeaseHeldByOtherRuntime(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	path = canonicalSessionSavePath(path)
	if _, ok := sessionLeaseActiveOwners.Load(path); ok {
		// Held by this process; no need to touch the lock file.
		return false
	}
	info, err := LoadSessionLeaseInfo(path)
	if err != nil {
		if os.IsNotExist(err) {
			// No info file means no holder: live holders keep it present for
			// their whole hold.
			return false
		}
		unlock, lockErr := tryLockSessionLeaseFile(path)
		if lockErr == nil {
			// Corrupt/empty info with a free lock is a crash leftover. Remove the
			// bad metadata so future probes do not keep reporting a ghost owner.
			_ = os.Remove(sessionLeaseInfoPath(path))
			unlock()
			return false
		}
		// An unreadable info file with a live lock still hides the holder's
		// identity, so err on the side of treating the session as busy.
		return true
	}
	if info != nil && info.PID == os.Getpid() && info.WriterID == SessionWriterID() {
		return false
	}
	unlock, err := tryLockSessionLeaseFile(path)
	if err == nil {
		if handoffReservationActive(info, time.Now().UTC()) {
			unlock()
			return false
		}
		// Foreign info but a free lock: leftover from a crashed process.
		_ = os.Remove(sessionLeaseInfoPath(path))
		unlock()
		return false
	}
	return true
}

// ClearStaleSessionLeaseInfo retires a stale lease record for path: the
// identity sources (.lease.lock payload and the legacy .lease.json sidecar)
// are removed only while the OS lock is provably free, so a live holder is
// never touched. Callers decide staleness (dead pid, self leftover) and pass
// that judgment via the returned flag; this function is the atomic
// "verify-free-then-remove" primitive both the restore reconcile (task 456 ①)
// and the local-lease takeover adoption (task 456 ②) share.
//
// An active handoff reservation is a live protocol state even on a free lock
// (the previous holder published it just before unlocking), so it is preserved
// and reported as not cleared. No record at all also reports false: there is
// nothing to clear.
func ClearStaleSessionLeaseInfo(path string) (bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	path = canonicalSessionSavePath(path)
	if strings.TrimSpace(path) == "" {
		return false, fmt.Errorf("empty session path")
	}
	info, infoErr := LoadSessionLeaseInfo(path)
	switch {
	case infoErr == nil:
		// Usable identity; the handoff check below decides.
	case os.IsNotExist(infoErr):
		// No identity source at all: nothing to retire. (A corrupt source
		// still names no usable holder; fall through and let the lock
		// decide, mirroring SessionLeaseHeldByOtherRuntime.)
		return false, nil
	case errors.Is(infoErr, errSessionLeaseInfoCorrupt):
		info = nil
	default:
		return false, infoErr
	}
	leaseLock, err := tryTakeSessionLeaseLock(path)
	if err != nil {
		if errors.Is(err, ErrSessionLeaseHeld) {
			// A live holder keeps the lock for its whole lifetime; its record
			// is by definition not stale.
			return false, nil
		}
		return false, err
	}
	if info != nil && handoffReservationActive(info, time.Now().UTC()) {
		leaseLock.Unlock()
		return false, nil
	}
	// Free-lock proof in hand: the record names nobody. Remove the sidecar
	// first (Release does the same), then delete the lock file itself with the
	// lock still held so its embedded stale identity cannot be read again.
	// RemoveAndUnlock unlocks internally on every path.
	_ = os.Remove(sessionLeaseInfoPath(path))
	_ = leaseLock.RemoveAndUnlock()
	return true, nil
}

// SweepOrphanInProcessSessionLease clears the tl1392 orphan form: an in-process
// owner entry (and possibly a live-but-unbound lease object) that survived its
// own disk record. Evidence discipline: the sweep only fires when the lease
// identity on disk is missing, torn, or pid-less — a healthy holder publishes
// and keeps its identity present for its whole hold, so "the disk record is
// gone while this process still books the path" is residue by definition and
// clearing it is as legitimate as retiring the stale disk record itself.
//
// Two residue halves are cleared, in lock-arbiter order:
//
//  1. A live lease object registered for the path (sessionLeaseLiveLeases) is
//     released through the normal Release path — the save-drain included, so
//     an in-flight authority-guarded save can never be revoked mid-write.
//     Only registered objects are released; nothing is invented from the
//     owner map alone. This is the half that reclaim cannot reach: the
//     object's OS lock keeps TryReclaimCurrentProcessSessionLease failing
//     forever while the disk record it tore away no longer names it.
//  2. The owner-map entry is discarded only while this sweep holds the OS
//     lock (the same verify-free-then-act arbitration
//     ClearStaleSessionLeaseInfo uses), so a genuinely held session is never
//     stripped and a pending acquire attempt keeps cleaning up after itself.
//
// The window where this can touch a fresh acquisition is the microseconds
// between an acquire's lock take and its identity publish; the released
// acquirer then fails its attempt with ErrSessionLeaseHeld and retries, which
// is strictly better than the orphan wedging every acquire forever. A refusal
// is not an error: a record naming a usable holder (or a lock that stays held
// with no registered object to release) returns cleared=0 and the caller
// keeps its normal refusal path.
func SweepOrphanInProcessSessionLease(path string) (cleared int, err error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return 0, fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	path = canonicalSessionSavePath(path)
	if strings.TrimSpace(path) == "" {
		return 0, fmt.Errorf("empty session path")
	}
	info, infoErr := LoadSessionLeaseInfo(path)
	switch {
	case infoErr == nil && info != nil && info.PID > 0:
		// A usable holder identity on disk: not an orphan. Even a self-named
		// record means some runtime published it — the sweep has no say here.
		return 0, nil
	case infoErr == nil:
		// A pid-less record: identity residue (the tl1383 holder_class=unknown
		// pid=0 family). Evidence stands; the lock arbiter below decides.
	case os.IsNotExist(infoErr), errors.Is(infoErr, errSessionLeaseInfoCorrupt):
		// Missing or torn record: the residue evidence itself.
	default:
		// Unreadable record (permission damage, ...): identity hidden. The
		// lock arbiter below keeps any live holder protected anyway.
	}

	// Half 1: release the registered-but-unbound object. Release is
	// synchronous, so its OS lock is gone by the time it returns and the lock
	// take below can proceed.
	if lease := liveSessionLeaseFor(path); lease != nil {
		lease.Release()
		cleared++
		slog.Info("session: orphan sweep released an unbound in-process lease holder",
			"session_base", filepath.Base(path), "owner_generation", lease.ownerID)
	}

	// Half 2: discard the leftover owner entry while the lock is provably
	// free. A lock still held with nothing registered to release names a
	// holder this process cannot identify (another process, or a leaked
	// handle from before the registry existed): leave it and report what was
	// cleared so far.
	leaseLock, lockErr := tryTakeSessionLeaseLock(path)
	if lockErr != nil {
		// tl1429b: the lock registry separates the two unidentifiable-holder
		// forms. A BOOKED handle is this process's own leftover (the lost-
		// binding self-lock: no lease object, no owner entry, a pid-less disk
		// record — exactly the evidence gate this sweep sits behind), so
		// evicting it is as legitimate as retiring the stale disk record in
		// the free-lock branch. It heals the ordinary archive path through the
		// reclaim heal (sweep → retry reclaim), which used to refuse forever
		// until the user escalated to force/terminal. An unbooked lock stays
		// untouched: outside this process, never grabbed.
		if SessionLeaseLockHeldInProcess(path) {
			// tl1429b-2: an in-flight removal guard is a LIVE owner, not an
			// orphan. The guard's goroutine (archive trash, delayed trash,
			// cleanup-pending reconcile) still exists and will release the
			// lock when its step completes; evicting the handle here would
			// let this sweep's caller trash the session concurrently with
			// that goroutine — the double-record corruption shape. The
			// caller's heal fails, the refusal stays, and the in-flight op
			// finishes the job it already holds the locks for.
			if sessionLeaseLockHeldByInFlightRemovalGuard(path) {
				slog.Info("session: orphan sweep left an in-flight removal guard in place",
					"session_base", filepath.Base(path))
				return cleared, nil
			}
			if evicted := takeRegisteredSessionLock(store.SessionLeaseLock(path)); evicted != nil {
				_ = evicted.RemoveAndUnlock()
				cleared++
				slog.Info("session: orphan sweep evicted an unbound in-process lease lock handle",
					"session_base", filepath.Base(path))
			}
			// With the handle gone the lock is free: the same owner/identity
			// teardown as the free-lock branch applies.
			if cur, ok := sessionLeaseOwners.Load(path); ok {
				if sessionLeaseOwners.CompareAndDelete(path, cur) {
					cleared++
				}
			}
			sessionLeaseActiveOwners.Delete(path)
			_ = os.Remove(sessionLeaseInfoPath(path))
			if cleared > 0 {
				slog.Info("session: orphan sweep discarded the leftover in-process lease owner entry",
					"session_base", filepath.Base(path))
			}
		}
		return cleared, nil
	}
	if cur, ok := sessionLeaseOwners.Load(path); ok {
		if sessionLeaseOwners.CompareAndDelete(path, cur) {
			cleared++
		}
	}
	// Holding the lock proves no active owner exists; a stale active entry is
	// residue by the same proof.
	sessionLeaseActiveOwners.Delete(path)
	// Remove the probe-created (empty) lock file with the lock held so the
	// identity probe cannot keep reading a torn ghost record.
	_ = leaseLock.RemoveAndUnlock()
	if cleared > 0 {
		slog.Info("session: orphan sweep discarded the leftover in-process lease owner entry",
			"session_base", filepath.Base(path))
	}
	return cleared, nil
}

// InspectSessionLease reports the published owner and whether the OS lock is
// currently held. It never acquires ownership and preserves live handoff
// reservations. Serve uses it to prove that /adopt callers really own the
// session they claim.
func InspectSessionLease(path string) (*SessionLeaseInfo, bool, error) {
	if strings.TrimSpace(path) == "" {
		return nil, false, fmt.Errorf("empty session path")
	}
	path = canonicalSessionSavePath(path)
	info, err := LoadSessionLeaseInfo(path)
	if err != nil {
		return nil, false, err
	}
	if _, ok := sessionLeaseActiveOwners.Load(path); ok {
		return info, true, nil
	}
	unlock, lockErr := tryLockSessionLeaseFile(path)
	if lockErr != nil {
		if errors.Is(lockErr, ErrSessionLeaseHeld) {
			return info, true, nil
		}
		return info, false, lockErr
	}
	unlock()
	return info, false, nil
}

// SessionLeaseHeldByCurrentRuntime reports whether this process has completed
// acquisition of path's session lease. Pending reservations and generations
// already retiring report false, so callers cannot authorize destructive repair
// before the OS lock is held or after release has begun.
func SessionLeaseHeldByCurrentRuntime(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	_, ok := sessionLeaseActiveOwners.Load(canonicalSessionSavePath(path))
	return ok
}

// SessionLeaseActiveOwnerKeys snapshots the canonical paths this process
// currently holds an ACQUIRED lease for (task 485: the desktop leak sweeper
// walks exactly these — a lease registered as active but owned by no live
// in-process runtime is a leak candidate). Keys are the same canonical form
// TryAcquireSessionLease publishes; the slice is sorted for stable logs.
func SessionLeaseActiveOwnerKeys() []string {
	var keys []string
	sessionLeaseActiveOwners.Range(func(key, _ any) bool {
		if path, ok := key.(string); ok && path != "" {
			keys = append(keys, path)
		}
		return true
	})
	sort.Strings(keys)
	return keys
}

func (l *SessionLease) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Released reports whether Release has already run (or begun retiring) this
// lease. Task 485: the desktop leak sweeper uses it to skip stale tracker
// entries instead of logging a phantom release. Release itself stays
// idempotent regardless of what callers do with this.
func (l *SessionLease) Released() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.released
}

// ReleaseForHandoff publishes a target-writer reservation while the current
// lease lock is still held, then releases the OS lock without deleting the
// metadata. A persistence failure leaves the current lease fully active.
func (l *SessionLease) ReleaseForHandoff(targetWriterID, handoffID string) error {
	if l == nil {
		return nil
	}
	targetWriterID = strings.TrimSpace(targetWriterID)
	handoffID = strings.TrimSpace(handoffID)
	if targetWriterID == "" || handoffID == "" {
		return fmt.Errorf("handoff target writer id and generation are required")
	}
	for {
		l.mu.Lock()
		if l.released {
			l.mu.Unlock()
			return ErrSessionLeaseHeld
		}
		if l.activeSaves == 0 {
			break
		}
		if l.releaseWait == nil {
			l.releaseWait = make(chan struct{})
		}
		wait := l.releaseWait
		beforeReleaseWait := l.beforeReleaseWait
		l.mu.Unlock()
		if beforeReleaseWait != nil {
			beforeReleaseWait()
		}
		<-wait
	}
	if l.beforeHandoffWrite != nil {
		if err := l.beforeHandoffWrite(); err != nil {
			l.mu.Unlock()
			return err
		}
	}
	info := newSessionLeaseInfo(l.path)
	info.HandoffTo = targetWriterID
	info.HandoffID = handoffID
	info.HandoffExpiresAt = time.Now().UTC().Add(SessionLeaseHandoffWindow)
	if err := writeSessionLeaseInfo(l.leaseLock, info); err != nil {
		l.mu.Unlock()
		return err
	}
	l.released = true
	leaseLock := l.leaseLock
	l.leaseLock = nil
	l.mu.Unlock()
	unregisterSessionLeaseLive(l)

	sessionLeaseActiveOwners.CompareAndDelete(l.path, l.ownerID)
	sessionLeaseOwners.CompareAndDelete(l.path, l.ownerID)
	if leaseLock != nil {
		leaseLock.Unlock()
	}
	_ = os.Remove(sessionLeaseInfoPath(l.path))
	_ = removeStaleSessionLockSidecar(l.path, store.SessionLockFile(l.path))
	return nil
}

// TryAcquireSessionLeaseWithHandoff consumes one unexpired reservation for the
// current process writer. The reservation is checked again while holding the
// OS lock, fencing stale grants and check-then-use races.
func TryAcquireSessionLeaseWithHandoff(path, sourceWriterID, handoffID string) (*SessionLease, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("empty session path")
	}
	path = canonicalSessionSavePath(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	ownerID := sessionLeaseSeq.Add(1)
	if _, loaded := sessionLeaseOwners.LoadOrStore(path, ownerID); loaded {
		info, _ := LoadSessionLeaseInfo(path)
		return nil, &SessionLeaseError{Path: path, Info: info}
	}
	leaseLock, err := tryTakeSessionLeaseLock(path)
	if err != nil {
		sessionLeaseOwners.CompareAndDelete(path, ownerID)
		info, _ := LoadSessionLeaseInfo(path)
		if errors.Is(err, ErrSessionLeaseHeld) {
			return nil, &SessionLeaseError{Path: path, Info: info}
		}
		return nil, err
	}
	info, infoErr := LoadSessionLeaseInfo(path)
	if infoErr != nil || !handoffReservationMatches(info, sourceWriterID, SessionWriterID(), handoffID, time.Now().UTC()) {
		leaseLock.Unlock()
		sessionLeaseOwners.CompareAndDelete(path, ownerID)
		return nil, &SessionLeaseError{Path: path, Info: info}
	}
	leaseLock.annotateSessionLock("session_lease_handoff_acquire")
	sessionLeaseActiveOwners.Delete(path)
	lease := &SessionLease{path: path, ownerID: ownerID, leaseLock: leaseLock}
	if err := publishSessionLeaseOwner(leaseLock, path); err != nil {
		lease.Release()
		return nil, err
	}
	sessionLeaseActiveOwners.Store(path, ownerID)
	registerSessionLeaseLive(lease)
	_ = os.Remove(sessionLeaseInfoPath(path))
	return lease, nil
}

func handoffReservationActive(info *SessionLeaseInfo, now time.Time) bool {
	if info == nil || strings.TrimSpace(info.HandoffTo) == "" || strings.TrimSpace(info.HandoffID) == "" {
		return false
	}
	return info.HandoffExpiresAt.IsZero() || now.Before(info.HandoffExpiresAt)
}

func handoffReservationMatches(info *SessionLeaseInfo, sourceWriterID, targetWriterID, handoffID string, now time.Time) bool {
	if !handoffReservationActive(info, now) {
		return false
	}
	return strings.TrimSpace(info.WriterID) == strings.TrimSpace(sourceWriterID) &&
		strings.TrimSpace(info.HandoffTo) == strings.TrimSpace(targetWriterID) &&
		strings.TrimSpace(info.HandoffID) == strings.TrimSpace(handoffID)
}

func (l *SessionLease) Release() {
	// Task 196: time this wait. The loop spins on a channel and never logs, so a
	// long wait is indistinguishable from a hang in desktop.log.
	releaseWaitStart := time.Now()
	lastActiveSaves := 0
	if l == nil {
		return
	}
	// Wait for authority-guarded saves to finish before revoking ownership.
	// Without this, a concurrent save that already passed Valid() can finish
	// after a successor lease is issued for the same path (ABA).
	for {
		l.mu.Lock()
		if l.released {
			l.mu.Unlock()
			return
		}
		if l.activeSaves > 0 {
			lastActiveSaves = l.activeSaves
		}
		if l.activeSaves == 0 {
			break
		}
		if l.releaseWait == nil {
			l.releaseWait = make(chan struct{})
		}
		wait := l.releaseWait
		beforeReleaseWait := l.beforeReleaseWait
		l.mu.Unlock()
		if beforeReleaseWait != nil {
			beforeReleaseWait()
		}
		<-wait
	}
	l.released = true
	leaseLock := l.leaseLock
	l.leaseLock = nil
	beforeReleaseLock := l.beforeReleaseLock
	l.mu.Unlock()
	unregisterSessionLeaseLive(l)
	if waited := time.Since(releaseWaitStart); waited >= sessionSaveLockWarnWait {
		slog.Warn("session: lease release waited for in-flight saves",
			"path", l.path, "wait_ms", waited.Milliseconds(), "active_saves", lastActiveSaves)
	}

	// Revoke ownership-sensitive repair before the OS lock becomes available
	// to a successor. CompareAndDelete keeps a stale generation from
	// deauthorizing a newer reclaimed lease.
	sessionLeaseActiveOwners.CompareAndDelete(l.path, l.ownerID)
	_ = os.Remove(sessionLeaseInfoPath(l.path))
	// Only remove the entry this lease owns: after a reclaim the map may
	// already point at a newer lease for the same path.
	sessionLeaseOwners.CompareAndDelete(l.path, l.ownerID)
	if beforeReleaseLock != nil {
		beforeReleaseLock()
	}
	if leaseLock != nil {
		// Delete the exact lock file while its lock is still held. Besides
		// retiring the sidecar, retaining the lock object enables an atomic
		// handoff to SessionRemovalGuard without an unlock/reacquire window.
		_ = leaseLock.RemoveAndUnlock()
	}
	_ = removeStaleSessionLockSidecar(l.path, store.SessionLockFile(l.path))
}

func newSessionLeaseInfo(path string) SessionLeaseInfo {
	host, _ := os.Hostname()
	return SessionLeaseInfo{
		SessionPath: path,
		WriterID:    SessionWriterID(),
		PID:         os.Getpid(),
		Hostname:    host,
		AcquiredAt:  time.Now().UTC(),
	}
}

// publishSessionLeaseOwner writes the holder identity into the .lease.lock
// file itself through the held lock handle. New writes never create a
// .lease.json sidecar; readers fall back to it only for sessions last held
// by an older build.
func publishSessionLeaseOwner(leaseLock *sessionLockFile, path string) error {
	info := newSessionLeaseInfo(canonicalSessionSavePath(path))
	return writeSessionLeaseInfo(leaseLock, info)
}

func writeSessionLeaseInfo(leaseLock *sessionLockFile, info SessionLeaseInfo) error {
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if leaseLock == nil {
		return errors.New("session lease lock not held")
	}
	return leaseLock.writeOwnerInfo(b)
}

// errSessionLeaseInfoCorrupt marks a present-but-undecodable lease-info
// source (empty or invalid bytes). Readers treat it as "identity hidden,
// let the lock decide" instead of "no holder".
var errSessionLeaseInfoCorrupt = errors.New("session lease info corrupt")

// SessionLeaseIdentityUnreadable reports whether err means the session's
// lease identity record exists but cannot be decoded (torn write, AV
// quarantine, byte damage) — the "identity hidden" residue form. The orphan
// sweep treats it exactly like a missing record (evidence the in-process
// holder outlived its identity); callers outside the agent package share that
// judgment through this predicate instead of string-matching.
func SessionLeaseIdentityUnreadable(err error) bool {
	return errors.Is(err, errSessionLeaseInfoCorrupt)
}

// LoadSessionLeaseInfo reports the holder identity for path. New writers
// publish it inside .lease.lock; the .lease.json sidecar is a read-only
// compatibility source for sessions last held by older builds. An empty or
// undecodable source reads as corrupt (the live lock is the truth); only the
// absence of both sources reads as no-holder.
func LoadSessionLeaseInfo(path string) (*SessionLeaseInfo, error) {
	lockPath := store.SessionLeaseLock(canonicalSessionSavePath(path))
	if raw, err := readSessionLeaseLockFile(lockPath); err == nil {
		b := fileencoding.DecodeToUTF8(raw)
		if info, decodeErr := decodeSessionLeaseInfo(b); decodeErr == nil {
			return info, nil
		} else if !errors.Is(decodeErr, os.ErrNotExist) {
			return nil, decodeErr
		}
	} else if !os.IsNotExist(err) {
		// An unreadable lock file (permission damage, torn disk) still hides
		// the holder identity; fail on the read rather than silently falling
		// back to the legacy sidecar.
		return nil, err
	}
	b, err := fileencoding.ReadFileUTF8(sessionLeaseInfoPath(path))
	if err != nil {
		return nil, err
	}
	return decodeSessionLeaseInfo(b)
}

func decodeSessionLeaseInfo(b []byte) (*SessionLeaseInfo, error) {
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, errSessionLeaseInfoCorrupt
	}
	var info SessionLeaseInfo
	if err := json.Unmarshal(b, &info); err != nil {
		return nil, fmt.Errorf("%w: %w", errSessionLeaseInfoCorrupt, err)
	}
	return &info, nil
}

// SaveSessionLeaseInfo writes the legacy .lease.json sidecar. Production
// writers publish owner identity inside .lease.lock instead; this remains for
// tests and tooling that need to stage the compatibility read path.
func SaveSessionLeaseInfo(path string, info SessionLeaseInfo) error {
	leasePath := sessionLeaseInfoPath(path)
	if err := os.MkdirAll(filepath.Dir(leasePath), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(leasePath), ".lease.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := fileutil.ReplaceFile(tmpPath, leasePath); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}

func sessionLeaseInfoPath(path string) string {
	return store.SessionLeaseInfo(canonicalSessionSavePath(path))
}

// unleasedWriteObserved dedupes the write-authority probe below to one report
// per canonical path per process.
var unleasedWriteObserved sync.Map

// observeUnleasedSessionWrite is the store-P2 write-authority probe: the target
// model is "the lease holder is the only writer of a session's content", but
// enforcement can't land before we know every writer that currently saves
// without holding the lease (fresh-session creation saves before the first
// Rebind, headless runs, recovery tooling, ...). Until then this only records
// evidence: one structured warning per path per process, never a failure. The
// snapshot-conflict machinery stays the safety net for the writers this
// surfaces.
func observeUnleasedSessionWrite(path string, mode sessionSaveMode) {
	canonical := canonicalSessionSavePath(path)
	if _, ok := sessionLeaseOwners.Load(canonical); ok {
		return
	}
	if _, seen := unleasedWriteObserved.LoadOrStore(canonical, struct{}{}); seen {
		return
	}
	slog.Warn("session: save without a held lease (write-authority probe, store P2)",
		"path", filepath.Base(path),
		"mode", int(mode),
		"writer", SessionWriterID(),
	)
}
