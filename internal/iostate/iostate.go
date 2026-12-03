// Package iostate keeps the process-wide aggregate counters of IO slow-state
// events (canonical path resolution timeouts, session save-path lock waits,
// git-root walk timeouts) and persists them so the NEXT process can attribute
// "the previous run died inside an IO storm" without re-deriving it from
// scattered WARN lines (tl1977 steer②: crash 前最后状态留痕).
//
// Why a dedicated package: the event sites live in internal/sandbox
// (canonical.go), internal/agent (save.go), internal/boot (git-root walk) and
// internal/workspacelease (git-root walk) — packages that internal/config
// already depends on (config/write_access.go imports sandbox), so a state
// sink that imports config would cycle. The state-file path is therefore
// injected by each binary's main from config.MemoryUserDir()
// (SetStatePath); before injection the counters stay in memory only and the
// persist calls no-op — the desktop boot summary is the only consumer today,
// and it always injects before any event can fire.
//
// Persistence discipline: counters update unconditionally; the file write is
// throttled to at most one per persistMinInterval so an IO storm cannot turn
// this sink into a write storm of its own (a save whose wait just warned
// must not pay another file write per event on a saturated disk). A crash
// therefore loses at most the last throttle window of counts — the aggregate
// shape of a minutes-long storm survives, which is the only claim this
// record makes.
//
// Consume semantics: ConsumePreviousRun reads the file written by earlier
// processes (or earlier runs in the same process shape) and removes it, so
// each boot summary surfaces exactly "events since the previous summary
// consumed the file". The desktop boot summary is the consume point; a boot
// that crashes before the summary emits keeps the evidence for the next one.
package iostate

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"reasonix/internal/fileutil"
)

// schemaVersion guards the on-disk shape; additive fields only, readers
// refuse unknown versions and keep the file for a newer writer.
const schemaVersion = 1

// persistMinInterval bounds the write rate of this sink (see package comment).
const persistMinInterval = 2 * time.Second

// Snapshot is the counter set the boot summary surfaces as prev_io_* attrs.
type Snapshot struct {
	CanonicalTimeouts int64 `json:"canonicalTimeouts"`
	LockWaits         int64 `json:"lockWaits"`
	LockWaitMaxMs     int64 `json:"lockWaitMaxMs"`
	// GitRootTimeouts counts the task-460 bounded .git walk timeouts (boot
	// startup walk + workspace-lease identity walk — the same event type on
	// both sites: network drive offline / dead share). tl1986: 接入 tl1977
	// 候拍板 Q① 拍板的那一项。
	GitRootTimeouts int64 `json:"gitRootTimeouts"`
}

// diskState is the persisted shape (Snapshot + provenance).
type diskState struct {
	SchemaVersion int `json:"schemaVersion"`
	Snapshot
	LastEventAt string `json:"lastEventAt,omitempty"` // RFC3339, last counted event
}

var (
	canonicalTimeouts atomic.Int64
	lockWaits         atomic.Int64
	lockWaitMaxMs     atomic.Int64
	gitRootTimeouts   atomic.Int64
	lastEventAt       atomic.Value // string, RFC3339

	// statePath is injected by each binary's main (package comment: the
	// config import would cycle). Empty = memory-only.
	statePath atomic.Value // string

	// lastPersistAtMs throttles the disk writes; CAS-claimed.
	lastPersistAtMs atomic.Int64
)

// SetStatePath injects the persistence sink. Call once from a binary's main
// before any IO runs; later calls overwrite (tests only).
func SetStatePath(path string) {
	statePath.Store(path)
}

// statePathForRead resolves the injected sink ("", memory-only).
func statePathForRead() string {
	v, _ := statePath.Load().(string)
	return v
}

// NoteCanonicalTimeout counts one canonical path resolution that hit its
// budget (internal/sandbox canonical walk timeout — the log line's own words:
// slow disk or unreachable network drive).
func NoteCanonicalTimeout() {
	canonicalTimeouts.Add(1)
	touchAndMaybePersist()
}

// NoteGitRootTimeout counts one bounded .git walk that hit its budget. Both
// emitters (boot startup root discovery, workspace-lease identity resolution)
// report the same event type — the log lines' own words: network drive
// offline. tl1986 接入；既有两挂点（canonical 超时/保存锁等待）不受影响。
func NoteGitRootTimeout() {
	gitRootTimeouts.Add(1)
	touchAndMaybePersist()
}

// NoteLockWait counts one session save-path lock wait above the warn
// threshold (including the budget-exceeded declines — the worst waits).
func NoteLockWait(waited time.Duration) {
	lockWaits.Add(1)
	ms := waited.Milliseconds()
	for {
		cur := lockWaitMaxMs.Load()
		if ms <= cur || lockWaitMaxMs.CompareAndSwap(cur, ms) {
			break
		}
	}
	touchAndMaybePersist()
}

// CurrentSnapshot returns the current process's counters without touching the
// disk.
func CurrentSnapshot() Snapshot {
	return Snapshot{
		CanonicalTimeouts: canonicalTimeouts.Load(),
		LockWaits:         lockWaits.Load(),
		LockWaitMaxMs:     lockWaitMaxMs.Load(),
		GitRootTimeouts:   gitRootTimeouts.Load(),
	}
}

// touchAndMaybePersist stamps the last event and persists when this event is
// the first one inside a fresh throttle window (CAS-claimed so concurrent
// storms pay one write, not N).
func touchAndMaybePersist() {
	lastEventAt.Store(time.Now().UTC().Format(time.RFC3339))
	now := time.Now().UnixMilli()
	last := lastPersistAtMs.Load()
	if now-last < persistMinInterval.Milliseconds() {
		return
	}
	if !lastPersistAtMs.CompareAndSwap(last, now) {
		return
	}
	persist()
}

// persist writes the current counters to the injected sink. Best effort:
// a diagnostic sink must never fail its caller (the caller is inside the
// save path or the canonical timeout branch — both already mid-warn).
func persist() {
	path := statePathForRead()
	if path == "" {
		return
	}
	body, err := json.Marshal(diskState{
		SchemaVersion: schemaVersion,
		Snapshot:      CurrentSnapshot(),
		LastEventAt:   lastEventAtValue(),
	})
	if err != nil {
		return
	}
	if err := fileutil.AtomicWriteFile(path, body, 0o600); err != nil {
		slog.Debug("iostate: persist unavailable", "path", filepath.Dir(path), "err", err)
	}
}

func lastEventAtValue() string {
	v, _ := lastEventAt.Load().(string)
	return v
}

// ConsumePreviousRun reads and removes the sink file, returning the counters
// accumulated since the previous consume (zero Snapshot when the file is
// absent, unreadable, or written by an unknown schema — the evidence stays
// on disk in the unknown-schema case for a newer reader). One consume per
// boot-summary emit; a boot that never emits keeps the evidence for the
// next boot.
func ConsumePreviousRun() Snapshot {
	path := statePathForRead()
	if path == "" {
		return Snapshot{}
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}
	}
	var st diskState
	if json.Unmarshal(body, &st) != nil || st.SchemaVersion != schemaVersion {
		return Snapshot{}
	}
	_ = os.Remove(path)
	return st.Snapshot
}
