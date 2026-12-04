// Package appstate: tl2010b Group-2 sunk state types. Each block
// below was moved verbatim from its home file (fields case-only
// exported); lock-discipline comments travel with the fields.
package appstate

import (
	"sync"
	"sync/atomic"
	"time"

	"maps"

	"reasonix/internal/config"
	"reasonix/internal/sessioncatalog"
)

// ---- tl2010b batch ----

// asyncEffortRebuildState tracks one tab's background effort rebuild loop
// (tl1388). latest holds a level requested while a rebuild was already in
// flight; the running loop rebuilds for it after the in-flight swap lands.
// Guarded by App.asyncEffortMu.
type AsyncEffortRebuildState struct {
	Latest string
}

// boundaryRestartRequest is one queued mid-turn restart (tl1500 刀④返修,
// 2026-11-09 用户拍板二轮①; tl1585 扩至全回合): the turn that called
// restart_update keeps its reference here until the turn boundary fires the
// existing restart path. action is "execute" (perform the staged target) or
// "restart" (relaunch the current version).
type BoundaryRestartRequest struct {
	Action        string
	CallerSession string
}

// pendingUpdateTarget is what set_target staged for execute.
type PendingUpdateTarget struct {
	Kind    string // "staging" | "installed"
	Version string // normalized version label (staging: from version.txt)
}

// contextUsageNotice state (任务 1021): per-tab "a timeout notice is already
// showing" marker plus a suppressed-repeat counter. Guarded by
// contextUsageCacheMu — the same lock the gauge cache uses, so the marker's
// lifetime is shared with the cache entries that caused the timeouts.
type ContextUsageNoticeState struct {
	Armed    bool // a timeout notice was emitted and not yet cleared
	Suppress int  // timeouts folded into that notice since it was emitted
}
type CrashAnalysisRun struct {
	SessionPath string
	StartedAt   time.Time
	SeenRunning bool
	Done        bool
	DoneAt      time.Time
}

// foregroundSubagentEntry is the registry record for one running foreground
// sub-agent, keyed by ref within its tab's set.
type ForegroundSubagentEntry struct {
	ExecutionID      string
	Name             string
	Description      string
	StartedAt        int64 // unix milliseconds
	ParentToolCallID string
	LastActivity     int64 // unix milliseconds; tl1447 活跃性判定面
}
type NavigationIntentFence struct {
	Mu    sync.Mutex
	Token string
	// beforeCloseFinalHook is test-only. It pauses after the off-lock snapshot
	// and before the navigation-fenced removal phase.
	BeforeCloseFinalHook func()
}
type RemoteTabLayoutState struct {
	Order      []string
	StripOrder []string
	ActiveID   string
}
type RemoteRuntimeSync struct {
	Mu          sync.Mutex
	Pending     bool
	Unsupported map[string]string
}
type DesktopCatalogReconcileJob struct {
	Target sessioncatalog.DirectoryTarget
	Dirty  bool
	Done   chan struct{}
}
type SessionCatalogRebuildFlight struct {
	Done chan struct{}
	Err  error
}
type ProjectTreeRuntimeState struct {
	// activityAt records the last activity-status event per tab ID. The TTL
	// watchdog reaps a live status that sees no terminating event; the state
	// lives here (not on WorkspaceTab) to keep tabs.go within budget.
	ActivityMu sync.Mutex
	ActivityAt map[string]time.Time
}

// WorktreeMergeReservationSnapshot is immutable after publication. Controller
// publication reads it while holding runtimeAdmissionMu's read side, which is
// ordered after the write-side reservation publication without reacquiring the
// runtime-owner mutex.
type WorktreeMergeReservationSnapshot struct {
	Roots []string
}
type WorktreeRuntimeReservations struct {
	Mu            sync.Mutex
	Cleanup       map[string]struct{}
	Merge         map[string]struct{}
	MergeSnapshot atomic.Pointer[WorktreeMergeReservationSnapshot]
}

// EffortPhaseTrail is one attempt's record. gen is the attempt token:
// beginEffortReadPhase bumps a counter, so a stale attempt's render/flag/drop
// become no-ops after a newer attempt for the same tab replaced the entry.
type EffortPhaseTrail struct {
	Gen      uint64
	TimedOut bool
	Events   []EffortPhaseEvent
}

// EffortPhaseEvent is one phase entry: name + when the read entered it.
// Duration is derived at render time (until the next entry; the last entry
// reports its current age), so a stuck read's last number keeps growing.
type EffortPhaseEvent struct {
	Phase string
	At    time.Time
}

// effortPhaseState groups the trail's own lifetime state so App carries one
// field instead of three loose scalars (struct-state rule); all methods
// below go through it.
type EffortPhaseState struct {
	Mu     sync.Mutex
	Trails map[string]*EffortPhaseTrail
	Gen    uint64
}
type WakeClaimant string
type WakeOutcome string

// WakeClaim 是一次在飞的拉起认领。
type WakeClaim struct {
	Claimant WakeClaimant
	Since    time.Time
}

// WakeLedgerEntry 是记账单点的一行：谁（Claimant）对哪个会话做了什么开轮
// 决定、结果与原因。1007 的病灶——「已读没开轮、原因无处查」——由本行回答。
type WakeLedgerEntry struct {
	SessionPath string      `json:"sessionPath"`
	ContactID   string      `json:"contactId,omitempty"`
	Claimant    string      `json:"claimant"`
	Outcome     WakeOutcome `json:"outcome"`
	Reason      string      `json:"reason,omitempty"`
	ItemID      string      `json:"itemId,omitempty"`
	At          time.Time   `json:"at"`
}

// wakeArbiter 持有幂等认领表与记账单点。零值可用（map 惰性建）。
type WakeArbiter struct {
	Mu     sync.Mutex
	Claims map[string]WakeClaim // sessionRuntimeKey → 在飞认领

	Ledger map[string]WakeLedgerEntry // sessionRuntimeKey → 最近一次开轮结果
}

// snapshotTiming is the task-889 split of one snapshot access: wait is the
// time to acquire the per-root mutex (a reader queued behind a sibling's
// slow load), stat the freshness fingerprints (os.Stat over the tracked
// sources), load the configLoadForRoot call itself (0 when warm). The
// effort-read breakdown carries all three, so a slow snapshot_ms answers
// "disk stall on the stat, a sibling's load, or my own reload" instead of
// just "snapshot was slow".
type SnapshotTiming struct {
	Wait time.Duration
	Stat time.Duration
	Load time.Duration
}

// configFileStamp is the os.Stat fingerprint of one tracked config source.
type ConfigFileStamp struct {
	Exists bool
	Size   int64
	Mtime  time.Time
}

// ConfigSnapshot is the cached LoadForRoot result for one workspace root plus
// the fingerprints captured just before that load.
type ConfigSnapshot struct {
	Mu     sync.Mutex
	Cfg    *config.Config
	Loaded bool
	// reloads counts completed full loads since the snapshot was created.
	// Observability only (task 639 breakdown line distinguishes a warm hit
	// from a load the read had to pay); guarded by mu like the rest.
	Reloads uint64
	// sources and stamps are captured before the load, so a file replaced
	// while it was being read no longer matches and forces a reload on the
	// next call instead of serving a snapshot assembled from torn state.
	Sources []string
	Stamps  []ConfigFileStamp
}

func (s *ProjectTreeRuntimeState) SetActivityAt(tabID string, at time.Time) { // 锁纪律：activityMu 仅此方法与 ActivityAtSnapshot 触碰
	s.ActivityMu.Lock()
	defer s.ActivityMu.Unlock()
	if s.ActivityAt == nil {
		s.ActivityAt = map[string]time.Time{}
	}
	s.ActivityAt[tabID] = at
}

func (s *ProjectTreeRuntimeState) ActivityAtSnapshot() map[string]time.Time {
	s.ActivityMu.Lock()
	defer s.ActivityMu.Unlock()
	out := make(map[string]time.Time, len(s.ActivityAt))
	maps.Copy(out, s.ActivityAt)
	return out
}
