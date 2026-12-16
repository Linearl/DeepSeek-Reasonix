// Package plannedexit implements the single persistent registry for PLANNED
// desktop exits (tl2259). Every planned exit path registers BEFORE quitting;
// the crash judges (desktop lifecycle residue disposition and the launcher
// watchdog) recognize only "a death with no registration" as a crash.
//
// Why one registry (tl2259): the planned-exit vouches used to be scattered —
// the update-restart marker peek (tl847/876), the WebView2 recovery journal
// line (tl1530), and phase-shape guesses (shutting_down/healthy, task 377
// family). Each new false-crash shape added another exemption. The registry
// replaces the scattered vouches with one write ("this PID is about to exit
// on purpose, reason R") and one read ("did this dead PID register?"),
// so a planned exit proves itself instead of the judge inferring it.
//
// Semantics:
//   - Register: append {pid, at, reason, detail} under a cross-process file
//     lock (CLI and desktop and launcher may run concurrently; CLI processes
//     never read or write the registry — they have no crash-judge face).
//   - Vouch (peek): the launcher watchdog reads WITHOUT consuming — the same
//     registration must still vouch for the residue disposition when the
//     relaunched desktop boots. Unregistered deaths record death evidence and
//     (once) restart.
//   - Consume: the desktop residue disposition is the one-time consumer. The
//     dead PID's lifecycle record is dispositioned exactly once, so its
//     registration is consumed with it — a later death of a PID-reused
//     process cannot be excused by a spent entry.
//   - TTL + watermark: entries older than TTL expire (a registration whose
//     exit never happened must not swallow a later real crash of a reused
//     PID), and the sweep prunes expired entries plus the oldest ones past
//     MaxEntries, so a leftover registry never accumulates across boots.
//
// Lockstep note: desktop/update_restart_marker.go keeps its OWN file for the
// auto-resume gate (task 461-P2 session-resume semantics — a different
// consumer with consume-once rules). That marker no longer vouches crashes;
// both desktop and launcher vouch through this package only.
package plannedexit

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"
)

// SchemaVersion is the registry file's schema. A reader that sees a different
// (e.g. future) schema version treats the file as empty — fail-closed: no
// vouch — and never overwrites that file with a read's pruning; only an
// actual Register/Unwrite may replace it, because a missing registration
// costs a false crash report while a spent entry costs nothing.
const SchemaVersion = 1

// TTL bounds how long a registration may vouch. Aligned with the old marker
// and journal windows (10 minutes): the launcher waits the old PID at most
// 90s and the successor consumes well inside a minute, so a real handoff
// lands moments after registration; the TTL only ever bounds a registration
// whose exit never happened (crash between Register and Quit, relaunch
// failure without rollback).
const TTL = 10 * time.Minute

// MaxEntries is the watermark. A normal handoff writes 1-2 entries; 16 leaves
// headroom for a burst (update + webview2 restart racing a quit) without ever
// letting a leftover registry grow across boots.
const MaxEntries = 16

// Planned exit reasons. Grep-stable tokens: each Register call site uses one,
// and the disposition switch maps them to metrics buckets.
const (
	ReasonUpdatePublish    = "update_publish"         // restart-and-update (staged build publish)
	ReasonVersionSwitch    = "version_switch"         // switch back to an installed version
	ReasonUpdater          = "updater"                // official update channel relaunch (deb/portable)
	ReasonRestartActive    = "restart_active"         // restart_update tool's plain restart action
	ReasonWebview2Restart  = "webview2_restart"       // WebView2 recovery controlled relaunch
	ReasonQuit             = "quit"                   // normal shutdown completed (clean()/exit race residue)
	ReasonZoomRestart      = "zoom_restart"           // zoom-factor process restart
	ReasonMigrationRefused = "migration_refused"      // home-migration second-instance refusal (exit 3)
	ReasonMacUpdateHandoff = "mac_update_handoff"     // detached macOS self-update child
	ReasonLinuxRenderer    = "linux_renderer_restart" // Linux WebKit compatibility restart
)

// Entry is one planned-exit registration.
type Entry struct {
	PID    int    `json:"pid"`
	At     string `json:"at"` // RFC3339Nano, writer's clock
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

// registry is the on-disk shape.
type registry struct {
	SchemaVersion int     `json:"schemaVersion"`
	Entries       []Entry `json:"entries"`
}

var (
	// dirMu guards dirOverride (tests swap it; production leaves it empty).
	dirMu sync.Mutex
	// dirOverride, when non-empty, replaces the diagnostics dir. Test seam.
	dirOverride string
	// now is the clock seam for TTL tests.
	now = func() time.Time { return time.Now() }
)

// SetDirForTest pins the registry directory for the duration of a test.
func SetDirForTest(dir string) func() {
	dirMu.Lock()
	defer dirMu.Unlock()
	prev := dirOverride
	dirOverride = dir
	return func() {
		dirMu.Lock()
		defer dirMu.Unlock()
		dirOverride = prev
	}
}

// SetClockForTest pins the registry clock (a zero time restores real time) so
// TTL expiry can be exercised without sleeping.
func SetClockForTest(at time.Time) error {
	if at.IsZero() {
		now = func() time.Time { return time.Now() }
		return nil
	}
	now = func() time.Time { return at }
	return nil
}

// RegisterForPID plants a registration for an arbitrary PID. Production exits
// register their own PID (Register); this is the test writer that simulates
// "the previous process registered, then died" for the consumer faces
// (desktop residue disposition, launcher watchdog).
func RegisterForPID(pid int, reason, detail string) error {
	return registerPID(pid, reason, detail, now())
}

// Dir is the single construction of the registry directory.
func Dir() string {
	dirMu.Lock()
	defer dirMu.Unlock()
	if dirOverride != "" {
		return dirOverride
	}
	return filepath.Join(config.MemoryUserDir(), "diagnostics")
}

// Path is the single construction of the registry file path.
func Path() string { return filepath.Join(Dir(), "planned-exits.json") }

// lockPath is the cross-process serialization point for read-modify-write.
func lockPath() string { return Path() + ".lock" }

// Register records that this process is about to exit on purpose. Best-effort
// persistence with a loud failure log: a missing registration is the UNSAFE
// direction (the next judge reports a planned exit as a crash — the exact
// false positive tl2259 removes), so failures are named, never silent.
func Register(reason, detail string) error {
	return registerPID(os.Getpid(), reason, detail, now())
}

func registerPID(pid int, reason, detail string, at time.Time) error {
	if pid <= 0 {
		return fmt.Errorf("plannedexit: register needs a positive pid, got %d", pid)
	}
	entry := Entry{PID: pid, At: at.UTC().Format(time.RFC3339Nano), Reason: reason, Detail: detail}
	err := mutate(true, func(reg *registry) {
		reg.Entries = append(reg.Entries, entry)
		prune(reg, at)
	})
	if err != nil {
		slog.Error("plannedexit: 登记失败（该计划退出将被下一次启动误报为崩溃）", "pid", pid, "reason", reason, "err", err)
		return err
	}
	slog.Info("plannedexit: 计划退出已登记", "pid", pid, "reason", reason, "detail", detail)
	return nil
}

// Vouch reports whether the registry proves deadPID's exit was planned.
// READ-ONLY: the launcher watchdog peeks here because the same registration
// must still vouch for the residue disposition when the successor boots.
func Vouch(deadPID int) (Entry, bool) {
	return lookup(deadPID, false)
}

// Consume is the one-time read: the desktop residue disposition proves a dead
// PID's exit was planned AND spends the entry. A PID that dies twice cannot
// be excused twice — the second death finds no registration and reports.
func Consume(deadPID int) (Entry, bool) {
	return lookup(deadPID, true)
}

func lookup(deadPID int, consume bool) (Entry, bool) {
	if deadPID <= 0 {
		return Entry{}, false
	}
	var found Entry
	var hit bool
	err := mutate(false, func(reg *registry) {
		at := now()
		kept := reg.Entries[:0]
		for _, e := range reg.Entries {
			expired := at.Sub(parseOrZero(e.At)) > TTL
			if expired {
				continue // expired entries are swept by any read (watermark hygiene)
			}
			if e.PID == deadPID && !hit {
				found, hit = e, true
				if consume {
					continue // spending: drop the entry, keep scanning for other PIDs
				}
			}
			kept = append(kept, e)
		}
		reg.Entries = kept
	})
	if err != nil {
		// Fail-closed: an unreadable registry never vouches (a real crash keeps
		// reporting), matching the old marker/journal readers.
		return Entry{}, false
	}
	return found, hit
}

// Unregister rolls back a registration whose planned exit did NOT happen
// (the relaunch failed and the process lives on). Without the rollback the
// leftover entry would excuse the process's later real death within the TTL.
func Unregister(reason string) error {
	return mutate(true, func(reg *registry) {
		kept := reg.Entries[:0]
		for _, e := range reg.Entries {
			if e.PID == os.Getpid() && e.Reason == reason {
				continue
			}
			kept = append(kept, e)
		}
		reg.Entries = kept
	})
}

// Sweep prunes expired entries and the oldest ones past the watermark. Any
// read or write already prunes; Sweep exists for tests and for hygiene runs.
func Sweep() error {
	return mutate(false, func(reg *registry) {
		prune(reg, now())
	})
}

// prune drops expired entries and enforces the watermark (oldest first).
// Caller provides the reference clock.
func prune(reg *registry, at time.Time) {
	kept := reg.Entries[:0]
	for _, e := range reg.Entries {
		if at.Sub(parseOrZero(e.At)) > TTL {
			continue
		}
		kept = append(kept, e)
	}
	if len(kept) > MaxEntries {
		sort.Slice(kept, func(i, j int) bool { return parseOrZero(kept[i].At).Before(parseOrZero(kept[j].At)) })
		kept = append([]Entry(nil), kept[len(kept)-MaxEntries:]...)
	}
	reg.Entries = kept
}

func parseOrZero(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// mutate runs fn against the registry and persists the result atomically.
// writable marks operations that INTEND to change the file (Register /
// Unregister): only those may replace an unreadable or future-schema file —
// a read must never destroy evidence it cannot parse. When fn leaves the
// entries unchanged, nothing is written (a pure read has no disk side effect).
func mutate(writable bool, fn func(*registry)) error {
	path := Path()
	// The lock file lives beside the registry: make sure the directory exists
	// before locking, or a first-run write degrades to lock-free mode and a
	// concurrent writer can lose updates through the unlocked path.
	_ = os.MkdirAll(Dir(), 0o700)
	release, lockErr := acquireLock()
	if lockErr != nil {
		// Contended or broken lock: fall through best-effort. The atomic write
		// still lands; a lost update costs one registration, a missing one
		// costs a false crash report — asymmetric in favor of writing.
		slog.Warn("plannedexit: 登记锁不可用，退化为无锁写入", "err", lockErr)
	} else {
		defer release()
	}
	reg, future := readRegistry(path)
	before := append([]Entry(nil), reg.Entries...)
	fn(reg)
	unchanged := sameEntries(before, reg.Entries)
	// A read (or a no-op write) never rewrites a file this build cannot parse,
	// and a no-op never rewrites anything — a pure lookup has no disk side
	// effect beyond pruning entries it could parse.
	if unchanged || (future && !writable) {
		return nil
	}
	if reg.Entries == nil {
		reg.Entries = []Entry{}
	}
	body, err := json.Marshal(&registry{SchemaVersion: SchemaVersion, Entries: reg.Entries})
	if err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, body, 0o600)
}

// sameEntries reports shallow equality (order-sensitive) for change detection.
func sameEntries(a, b []Entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// readRegistry parses the file; ok=false means unreadable, unparseable, or a
// schema this build does not know (the caller sees an EMPTY registry so no
// vouch can ever come from a file we do not understand).
func readRegistry(path string) (*registry, bool) {
	body, err := os.ReadFile(path)
	if err != nil {
		return &registry{SchemaVersion: SchemaVersion, Entries: []Entry{}}, false
	}
	var reg registry
	if json.Unmarshal(body, &reg) != nil || reg.SchemaVersion != SchemaVersion {
		return &registry{SchemaVersion: SchemaVersion, Entries: []Entry{}}, true
	}
	if reg.Entries == nil {
		reg.Entries = []Entry{}
	}
	return &reg, false
}

// acquireLock serializes registry read-modify-writes across processes with a
// short budget: exit paths must not stall on a wedged holder.
func acquireLock() (func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	release, err := filelock.Acquire(ctx, lockPath())
	if err != nil {
		cancel()
		return nil, err
	}
	return func() {
		release()
		cancel()
	}, nil
}
