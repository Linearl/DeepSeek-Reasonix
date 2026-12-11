// Heartbeat task engine — scheduled AI prompts that create or update topics.
// 迁移自根 heartbeat.go（tl2009 批次B）：引擎本体按域落 internal/desktop/heartbeat，
// App 依赖经 Host 注入（见 host.go），绑定面壳留在根 heartbeat.go。

package heartbeat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/filelock"
	"reasonix/internal/secrets"
)

// ── Data model ──────────────────────────────────────────────────────────────
// HeartbeatTask defines a single scheduled prompt.
type HeartbeatTask struct {
	ID                     string         `json:"id"`
	Title                  string         `json:"title"`    // user-visible label
	Prompt                 string         `json:"prompt"`   // the prompt to submit
	Interval               string         `json:"interval"` // e.g. "5m", "1h", "30s"
	Enabled                bool           `json:"enabled"`
	Scope                  string         `json:"scope,omitempty"`                  // "global" or "project"
	WorkspaceRoot          string         `json:"workspaceRoot,omitempty"`          // project root path when scope="project"
	TopicID                string         `json:"topicId,omitempty"`                // created topic, reused on re-run
	LastRunAt              int64          `json:"lastRunAt,omitempty"`              // unix millis
	NewConversationEachRun bool           `json:"newConversationEachRun,omitempty"` // true = create new topic every run
	RunHistory             []HeartbeatRun `json:"runHistory,omitempty"`             // recent executions (oldest first, capped)
	CreatedAt              int64          `json:"createdAt,omitempty"`
	ApprovalMode           string         `json:"approvalMode"`              // "ask" | "auto" | "yolo"; empty defaults to "yolo"
	TimeWindowStart        string         `json:"timeWindowStart,omitempty"` // "HH:MM" — interval tasks only run after this time (inclusive)
	TimeWindowEnd          string         `json:"timeWindowEnd,omitempty"`   // "HH:MM" — interval tasks only run before this time (exclusive)
	NotifyChannels         *bool          `json:"notifyChannels,omitempty"`  // true = push to bot channels; nil/false = skip
	// Per-task model override (#9070). Empty keeps the topic's current model.
	// Accepts the Config.ResolveModel ref forms: "provider/model", a provider
	// name (its default model), or a bare model name. Invalid refs are logged
	// and the run falls back to the tab's current model instead of skipping.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// Goal mode (#31) keeps the scheduled task running until its goal is met
	// instead of stopping after one turn. An empty GoalText falls back to
	// Prompt, so a task that already states its objective needs no extra field.
	GoalMode bool   `json:"goalMode,omitempty"`
	GoalText string `json:"goalText,omitempty"`
	// ReuseSession enables "resume an existing conversation" mode (task 437):
	// every run appends the prompt to the conversation bound at TopicID, so
	// context stays continuous and no extra session is spawned per run. The
	// bound conversation is often the user's own working session, so a run is
	// skipped entirely (LastRunAt untouched, retried next Tick) while that
	// conversation's controller is busy — a heartbeat never injects into a
	// turn the user is running. ReuseSession takes precedence over
	// NewConversationEachRun when both are set. Off (default) keeps the
	// existing new-per-run / legacy semantics byte-for-byte unchanged.
	ReuseSession bool `json:"reuseSession,omitempty"`
	// IdleStreak counts consecutive runs whose conversation stayed a shell
	// (task 244 B1). Only advanced while experimental_autonomous_idle_terminate
	// is on; reaching IdleTerminateStrikes disables the task.
	IdleStreak int `json:"idleStreak,omitempty"`
	// MaxRuns caps how many times a task may run (task 327). 0 = unlimited,
	// which is byte-for-byte today's repeating behavior, so every existing task
	// is unaffected. MaxRuns=1 is the "single run" case and is deliberately not
	// a separate "once" grammar: one primitive covers single, N runs, and the
	// guard-task self-close floor task 326 builds on. Interval keeps deciding
	// when to fire; MaxRuns only decides when to stop. Charged 触发即计数 by
	// SpendRunBudget, so a bounded task always terminates.
	MaxRuns int `json:"maxRuns,omitempty"`
	// RunsUsed is how much of MaxRuns has been charged (task 327). Engine-owned
	// run state like topicId/lastRunAt: a stale panel save must not roll it
	// back, and it is reset only by an explicit false→true re-enable (see
	// writeTasks). Surfaced read-only as the k of the panel's "k/N" badge.
	RunsUsed int `json:"runsUsed,omitempty"`
	// Priority is a user-set display label "P0".."P3" (tl2172). It never
	// affects scheduling — only the panel's badge, filter and sort. Empty
	// (every pre-v5 task) reads as the P2 default on the read side, so no
	// migration touches historical configs; an unset level also stays
	// badge-less in the panel (quiet default view). Invalid non-empty values
	// are rejected on every write path (ValidateTaskEdit, same contract as
	// approvalMode) and cleared with a note by the load-time sanitize.
	Priority string `json:"priority,omitempty"`
}

// isValidPriority reports whether p is a storable priority value: one of
// "P0".."P3", or "" (= unset, which every reader resolves to P2). Strict on
// purpose — "p1"/"high"/"P4" are rejected or sanitized, never normalized.
func isValidPriority(p string) bool {
	switch p {
	case "", "P0", "P1", "P2", "P3":
		return true
	}
	return false
}

// HeartbeatRun records a single successful execution of a heartbeat task.
// TopicID is the conversation created/reused by that run (may be empty if
// the run produced no topic).
type HeartbeatRun struct {
	At      int64  `json:"at"`      // unix millis execution time
	TopicID string `json:"topicId"` // topic used/created by this run

	// Idle marks that this run's conversation produced no real history — the
	// prompt was submitted but the topic stayed a shell (task 244 B1). Backfilled
	// when the next run evaluates it; always false while the experiment is off.
	Idle bool `json:"idle,omitempty"`
}

// MaxRunHistory caps how many recent executions are kept per task.
const MaxRunHistory = 20

// Config is the on-disk format.
type Config struct {
	SchemaVersion int             `json:"schemaVersion,omitempty"`
	Revision      uint64          `json:"revision,omitempty"`
	Tasks         []HeartbeatTask `json:"tasks"`
}
type ConfigSnapshot struct {
	Cfg    Config
	digest [sha256.Size]byte
	exists bool
	// sanitizeNotes (tl1725): one human-readable description per hand-edit
	// repair applied by SanitizeTasks while building this snapshot.
	// Empty for a clean read. The notes travel on the snapshot so consumers can
	// surface them (panel banner / WARN log) without re-deriving the diff.
	sanitizeNotes []string
}

// HeartbeatConfigView is the revisioned Wails contract used by current
// frontends. ETag detects external editors that do not increment Revision.
// ConfigError is the fail-open health surface (任务 823 ②): non-empty when the
// last load/reload saw an invalid config — the panel renders it as a resident
// warning banner instead of silently showing an empty list.
type HeartbeatConfigView struct {
	Revision    uint64          `json:"revision"`
	ETag        string          `json:"etag"`
	Tasks       []HeartbeatTask `json:"tasks"`
	ConfigError string          `json:"configError,omitempty"`
}
type HeartbeatConfigUpdate struct {
	Revision uint64          `json:"revision"`
	ETag     string          `json:"etag"`
	Tasks    []HeartbeatTask `json:"tasks"`
}

func (s ConfigSnapshot) view() HeartbeatConfigView {
	tasks := s.Cfg.Tasks
	if tasks == nil {
		tasks = []HeartbeatTask{}
	}
	etag := ""
	if s.exists {
		etag = hex.EncodeToString(s.digest[:])
	}
	// tl1725: a sanitized snapshot carries its repair notes on the banner so
	// the panel sees the damage on the very reload that repaired it. The view
	// keeps a working ETag (unlike the 823② degraded view) — the file parses
	// fine, so saving the repair from the panel is a legitimate route.
	return HeartbeatConfigView{Revision: s.Cfg.Revision, ETag: etag, Tasks: tasks, ConfigError: SanitizeBanner(s.sanitizeNotes)}
}

// SanitizeBanner renders load-time hand-edit repair notes as the
// panel banner payload. Shared by snapshot.view() and
// NoteSanitizedConfigLocked so the banner text and the WARN log cannot drift.
func SanitizeBanner(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return "config repaired on load (hand-edit protection): " + strings.Join(notes, "; ")
}

// ModelRef combines the optional per-task provider/model override
// (#9070) into a single SetModelForTab ref. Forms: "provider/model", a bare
// provider name (its default model), or a bare model name — all resolved by
// the tab's SetModelForTab via Config.ResolveModel. Empty pair means "keep
// the topic's current model".
func ModelRef(provider, model string) string {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	switch {
	case provider != "" && model != "":
		return provider + "/" + model
	case provider != "":
		return provider
	case model != "":
		return model
	}
	return ""
}

type PendingTopic struct {
	TopicID   string
	Submitted bool
}

// ConfigPath returns the JSON file path.
func (e *HeartbeatEngine) ConfigPath() string {
	dir := config.MemoryUserDir()
	if dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "heartbeat-tasks.json")
}

// Start launches the scheduler goroutine.
func (e *HeartbeatEngine) Start() {
	e.Mu.Lock()
	defer e.Mu.Unlock()
	if e.running {
		return
	}
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil {
		// 任务 823 ② fail-open: an invalid config no longer means a silent
		// engine. Cold start has no in-memory tasks to keep, so the engine
		// starts empty but records the health error — the panel's resident
		// banner (HeartbeatConfigView.ConfigError) tells the user why the
		// task list is empty and `reasonix heartbeat validate` names the
		// exact field.
		e.configHealthErr = err.Error()
		log.Printf("[heartbeat] invalid config: %v (fail-open: starting with no tasks)", err)
	} else {
		// tl1725: a clean read clears the health banner, a sanitized read sets
		// it (same call, notes on the snapshot decide). Also emits the
		// once-per-digest WARN so a cold start on damaged JSON is visible.
		e.NoteSanitizedConfigLocked(snapshot)
		e.RecordConfigSnapshotLocked(snapshot)
		e.Tasks = snapshot.Cfg.Tasks
	}
	e.running = true
	go e.loop()
	log.Printf("[heartbeat] engine started (%d tasks)", len(e.Tasks))
}

// Stop signals the scheduler goroutine to exit.
// Running reports whether Start has left the loop alive (restart/shutdown
// hooks assert on it; tl2009 过渡导出).
func (e *HeartbeatEngine) Running() bool {
	return e.running
}

func (e *HeartbeatEngine) Stop() {
	e.Mu.Lock()
	defer e.Mu.Unlock()
	if !e.running {
		return
	}
	e.running = false
	close(e.done)
}

// loop is the main scheduler loop — Tick every 30s and check each enabled task.
func (e *HeartbeatEngine) loop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.done:
			return
		case <-ticker.C:
			e.Tick()
		}
	}
}

// Tick checks every enabled task and runs those whose interval has elapsed.
// It first adopts any external edit to the config file (human/AI-editable),
// then merges results (topicId, lastRunAt) rather than replacing the full
// list, so concurrent HeartbeatSaveTasks edits are not lost.
func (e *HeartbeatEngine) Tick() {
	e.Mu.Lock()
	e.AdoptExternalEditsLocked()
	tasks := append([]HeartbeatTask(nil), e.Tasks...)
	e.Mu.Unlock()

	// Task 500: the reuse-session rotation sweep — advances in-flight handoff
	// relays (marker checks) and, throttled, detects topics over the rotation
	// thresholds. Gated cheap: with rotation disabled in its config or no
	// eligible task in memory it costs one config read and one loop.
	e.ReconcileRotationsCheap()
	// tl 1211: one-shot sweep of autoguard- tasks left behind by the removed
	// tl-547 auto-guard. After the first clean pass this is one flag check;
	// a failed config read retries on the next Tick.
	if !e.legacyGuardSwept {
		e.sweepLegacyAutopilotGuardTasks()
	}
	e.Mu.Lock()
	tasks = append([]HeartbeatTask(nil), e.Tasks...)
	e.Mu.Unlock()

	now := time.Now()
	for _, t := range tasks {
		if !t.Enabled {
			continue
		}
		if !TaskDueAt(t, now) {
			continue
		}
		e.ExecuteScheduledTask(t, now)
	}
}

// NormalizeApprovalMode returns a valid approval mode for the task.
// Empty or unknown values default to "yolo" so that scheduled tasks run
// without interrupting the user for permission prompts.
func NormalizeApprovalMode(mode string) string {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	switch normalized {
	case "ask", "auto", "yolo":
		return normalized
	default:
		return "yolo"
	}
}

type RuntimeStatus interface {
	RuntimeStatus() control.RuntimeStatus
}

func ControllerBusy(ctrl RuntimeStatus) bool {
	status := ctrl.RuntimeStatus()
	return status.Running || status.PendingPrompt
}

// ControllerWaitTimeout bounds how long one heartbeat run waits for a
// tab's controller build before giving up. It is a safety net, not a schedule:
// the wait ends as soon as the build signals completion. 60s is ~6x the slowest
// cold boot measured on this machine (10.23s for a heartbeat session), so a
// healthy-but-slow boot no longer loses the race the way the previous fixed
// 40×250ms window did (task 197). A var so tests can compress the clock.
// ControllerWaitTimeout bounds waiting for a topic tab's controller
// before a run retries next Tick (task 244 B7: threshold-derivation note).
// Method borrowed from MiMo's liveness work (actor/schema.ts:104-140: 43,120
// measured intervals, p99.9=296.8s, stall/abandon set above it): derive such
// bounds from a measured high percentile, not taste. This 60s is NOT a
// measurement -- controller build is empirically seconds, so 60s is a
// conservative multiple on that observation. To harden it: sample wait
// durations from RunHistory/slog, take p99.9, set the bound above it with
// headroom; until then cite it as a conservative constant, never as data.
var ControllerWaitTimeout = 60 * time.Second

// ControllerPollInterval is the fallback poll used only while the tab
// has no in-flight build to wait on: a tab that is between builds, or one whose
// build finished and cleared the channel before the first read.
const ControllerPollInterval = 50 * time.Millisecond

// AwaitTabController returns the tab's controller once its build has finished,
// or nil if ControllerWaitTimeout elapses first.
//
// It waits on tab.buildDone — closed exactly once by the build's terminal defer
// on every exit path — instead of sleeping a fixed number of rounds. The
// controller is published before that close, so the signal is both faster than
// a poll and immune to boot-time drift. The channel is re-read on every round
// because a superseded build replaces it; the deadline timer and the fallback
// ticker are stopped on every return path so nothing leaks into the next run.
func (e *HeartbeatEngine) AwaitTabController(tabID string) RuntimeStatus {
	deadline := time.NewTimer(ControllerWaitTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(ControllerPollInterval)
	defer ticker.Stop()
	for {
		if candidate := e.host.CtrlByTabID(tabID); candidate != nil {
			return candidate
		}
		buildDone := e.host.TabBuildDone(tabID)
		if buildDone == nil {
			// No build in flight: either the controller is already published
			// (checked above) or the build failed. Keep polling so a build that
			// starts a moment later — openTopicTab still wiring the tab up — is
			// not missed, but never past the deadline.
			select {
			case <-deadline.C:
				return nil
			case <-ticker.C:
			}
			continue
		}
		select {
		case <-deadline.C:
			return nil
		case <-buildDone:
			// Re-check on the next round: the build may have failed, leaving the
			// controller nil.
		case <-ticker.C:
		}
	}
}

// ExecuteTask runs one heartbeat: creates/opens topic, submits prompt.
// Returns the updated task (topicId and LastRunAt may change).
// On controller failure the task is returned WITHOUT updating LastRunAt,
// so it will be retried on the next Tick.
func (e *HeartbeatEngine) ExecuteTask(t HeartbeatTask) HeartbeatTask {
	return e.executeTaskWithLease(t, nil)
}
func (e *HeartbeatEngine) ExecuteScheduledTask(t HeartbeatTask, dueAt time.Time) HeartbeatTask {
	return e.executeTaskWithLease(t, func(task HeartbeatTask) (HeartbeatTask, bool) {
		snapshot, err := e.ReadConfigSnapshot()
		if err != nil {
			log.Printf("[heartbeat] cannot revalidate task %q before execution: %v", task.Title, err)
			return task, false
		}
		for _, current := range snapshot.Cfg.Tasks {
			if current.ID == task.ID {
				return current, current.Enabled && TaskDueAt(current, dueAt)
			}
		}
		return task, false
	})
}
func (e *HeartbeatEngine) executeTaskWithLease(t HeartbeatTask, prepare func(HeartbeatTask) (HeartbeatTask, bool)) HeartbeatTask {
	if !e.ClaimTask(t.ID) {
		log.Printf("[heartbeat] task %q is already running, skipping overlapping trigger", t.Title)
		return t
	}
	releaseLease, err := e.TryAcquireTaskLease(t.ID)
	if err != nil {
		log.Printf("[heartbeat] task %q is already owned by another runtime, skipping", t.Title)
		e.ReleaseTask(t.ID)
		return t
	}
	defer func() {
		releaseLease()
		e.ReleaseTask(t.ID)
	}()
	if prepare != nil {
		var ready bool
		t, ready = prepare(t)
		if !ready {
			return t
		}
	}
	updated := e.ExecuteTaskOwned(t)
	e.Mu.Lock()
	e.MergeRunUpdatesLocked(map[string]HeartbeatTask{updated.ID: updated})
	e.Mu.Unlock()
	return updated
}

// TryAcquireTaskLease extends the in-process reservation to other Reasonix
// processes. The lease is held from before topic creation through prompt
// submission, and the OS releases it automatically if the process is killed.
func (e *HeartbeatEngine) TryAcquireTaskLease(taskID string) (func(), error) {
	path := e.heartbeatTaskLeasePath(taskID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return filelock.TryAcquire(path)
}
func (e *HeartbeatEngine) heartbeatTaskLeasePath(taskID string) string {
	digest := sha256.Sum256([]byte(taskID))
	return e.ConfigPath() + "." + hex.EncodeToString(digest[:8]) + ".run.lock"
}
func (e *HeartbeatEngine) ClaimTask(id string) bool {
	e.Mu.Lock()
	defer e.Mu.Unlock()
	if e.runningTasks == nil {
		e.runningTasks = make(map[string]struct{})
	}
	if _, exists := e.runningTasks[id]; exists {
		return false
	}
	e.runningTasks[id] = struct{}{}
	return true
}
func (e *HeartbeatEngine) ReleaseTask(id string) {
	e.Mu.Lock()
	delete(e.runningTasks, id)
	e.Mu.Unlock()
}

// ReuseMode reports whether a run resumes the conversation bound at
// TopicID (task 437). ReuseSession wins over NewConversationEachRun when both
// are set, so a task on the wire never has an ambiguous session mode.
func ReuseMode(t HeartbeatTask) bool {
	return t.ReuseSession
}

// heartbeatBackgroundOn evaluates the task-742 background gate. Nil gate
// (tests, engines built without the app wiring) reads as off — the zero-value
// contract keeps every existing caller on the baseline path.
func (e *HeartbeatEngine) heartbeatBackgroundOn() bool {
	return e != nil && e.HeartbeatBackground != nil && e.HeartbeatBackground()
}

// FreshConversationMode reports whether a run spawns a fresh topic.
// Off while reuse mode is active — the pending-topic in-flight guard is a
// fresh-conversation mechanism and must never latch onto a bound conversation.
func FreshConversationMode(t HeartbeatTask) bool {
	return t.NewConversationEachRun && !t.ReuseSession
}

// ResolveHeartbeatTopic selects or creates the topic for one run.
//
// For ReuseSession (task 437, resume mode):
//   - Append to the conversation bound at TopicID; the first run creates one
//     and binds it (persisted, so the panel can show the binding).
//   - A binding that already existed is NOT re-stamped with the heartbeat
//     origin: the bound conversation is often the user's own working session,
//     and re-stamping would re-file it under the heartbeat group on every run.
//     Only a topic this run created gets the stamp.
//
// For NewConversationEachRun:
//   - Reuse a pending topic from a failed pre-submit attempt.
//   - Re-check a submitted topic until its controller is idle, so a long
//     previous run cannot overlap with the next scheduled fresh topic.
//   - Once the submitted topic is idle and due again, clear it and create a
//     fresh topic.
//   - topicId is always updated to the latest conversation so the task list
//     always points to the most recent session regardless of mode switch.
//
// For the legacy mode:
//   - Reuse the persisted topicID if available; create one on first run.
func (e *HeartbeatEngine) ResolveHeartbeatTopic(t HeartbeatTask, scope, workspaceRoot, title string) (HeartbeatTask, string, bool, bool) {
	var topicID string
	var pendingSubmitted bool
	// Non-resume modes refresh the heartbeat origin on every run (task 17).
	// Resume mode stamps only a topic it created itself: a pre-existing binding
	// is often the user's own working session and must keep its grouping.
	stampOrigin := true
	createdForResume := false
	// tl1363b: a binding to a DELETED topic is a dead binding. Reusing the
	// tombstoned id made the run reopen the conversation, the open mint a
	// fresh session file under it, and the tab-build repair clear the
	// tombstone + prepend the id back into the sidebar index — the deleted
	// conversation's organization reference bounced into topicOrder[0] about
	// a minute later (the 2026-11-05 feedback, delete_session reported
	// trashed=true yet the entry came back). A dead binding falls through to
	// the first-run path: this run creates a fresh topic and the task binding
	// moves to it. The deleted topic stays deleted.
	bindingDead := func(id string) bool {
		if strings.TrimSpace(id) == "" {
			return true
		}
		if e.topicDeleted(id) {
			log.Printf("[heartbeat] bound topic %q was deleted; starting a fresh conversation for %q", id, t.Title)
			return true
		}
		return false
	}
	if ReuseMode(t) {
		topicID = t.TopicID
		if bindingDead(topicID) {
			topicID = ""
		}
		if topicID == "" {
			createdID, err := e.host.CreateTopic(scope, workspaceRoot, title)
			if err != nil {
				log.Printf("[heartbeat] CreateTopic(%q): %v", t.Title, err)
				t.LastRunAt = time.Now().UnixMilli()
				return t, "", false, false
			}
			topicID = createdID
			t.TopicID = topicID
			createdForResume = true
		}
		stampOrigin = createdForResume
	} else if FreshConversationMode(t) {
		e.Mu.Lock()
		pending := e.PendingTopics[t.ID]
		e.Mu.Unlock()
		topicID = pending.TopicID
		pendingSubmitted = pending.Submitted
		if topicID == "" {
			// No pending topic — create a fresh one.
			createdID, err := e.host.CreateTopic(scope, workspaceRoot, title)
			if err != nil {
				log.Printf("[heartbeat] CreateTopic(%q): %v", t.Title, err)
				t.LastRunAt = time.Now().UnixMilli()
				return t, "", false, false
			}
			topicID = createdID
			t.TopicID = topicID // always persist the latest topic
			// Save in-memory for retry safety (NOT persisted to disk).
			e.Mu.Lock()
			if e.PendingTopics == nil {
				e.PendingTopics = make(map[string]PendingTopic)
			}
			e.PendingTopics[t.ID] = PendingTopic{TopicID: topicID}
			e.Mu.Unlock()
		}
	} else {
		topicID = t.TopicID
		if bindingDead(topicID) {
			topicID = ""
		}
		if topicID == "" {
			createdID, err := e.host.CreateTopic(scope, workspaceRoot, title)
			if err != nil {
				log.Printf("[heartbeat] CreateTopic(%q): %v", t.Title, err)
				t.LastRunAt = time.Now().UnixMilli()
				return t, "", false, false
			}
			topicID = createdID
			t.TopicID = topicID
		}
	}
	// Stamp the origin so automatic grouping can find heartbeat sessions without
	// guessing from a renameable title (task 17). Idempotent by design: running
	// an existing task refreshes the stamp rather than duplicating it. Resume
	// mode skips this for a pre-existing binding so a bound user conversation
	// keeps its own grouping.
	if topicID != "" && stampOrigin {
		if err := e.host.MarkTopicOrigin(workspaceRoot, topicID, HeartbeatTopicOrigin, t.ID); err != nil {
			log.Printf("[heartbeat] markTopicOrigin(%q): %v", topicID, err)
		}
	}
	return t, topicID, pendingSubmitted, true
}

// HeartbeatTopicOrigin marks topics created by the automation scheduler; the
// desktop reads it to file them under the heartbeat group automatically.
const HeartbeatTopicOrigin = "heartbeat"

// HeartbeatTitlePrefix is the title convention every scheduler-created
// conversation carries ("Heartbeat: <task title>", heartbeat.go's run title;
// rotation successors keep it). The 755 origin restore keys off it so a user
// named conversation is never re-filed by inference.
const HeartbeatTitlePrefix = "Heartbeat: "

func TaskByID(tasks []HeartbeatTask, id string) *HeartbeatTask {
	for i := range tasks {
		if tasks[i].ID == id {
			return &tasks[i]
		}
	}
	return nil
}

// IdleTerminateStrikes is the strike ceiling for task 244 B1: three
// consecutive runs that produced no conversation history disable the task
// (MiMo sentinel's three-idle self-terminate, ported as an opt-in burn guard).
const IdleTerminateStrikes = 3

// IdleStreakNext folds one run's outcome into the streak: an idle run
// extends it, any productive run resets it. Pure so both states are testable
// without a wired app.
func IdleStreakNext(prevStreak int, prevIdle bool) int {
	if prevIdle {
		return prevStreak + 1
	}
	return 0
}

// evaluateIdleStreak applies task 244 B1's guard to a task about to run. Off
// (default) it is a no-op — no streak advances, no task is disabled — so the
// zero-regression contract is the early return itself.
func (e *HeartbeatEngine) evaluateIdleStreak(t HeartbeatTask, prevIdle bool) HeartbeatTask {
	if e == nil || e.IdleTerminate == nil || !e.IdleTerminate() {
		return t
	}
	if len(t.RunHistory) > 0 {
		t.RunHistory[len(t.RunHistory)-1].Idle = prevIdle
	}
	t.IdleStreak = IdleStreakNext(t.IdleStreak, prevIdle)
	if t.IdleStreak >= IdleTerminateStrikes {
		slog.Warn("heartbeat: autonomous idle terminate — task disabled",
			"task", t.ID, "title", t.Title,
			"idle_streak", t.IdleStreak,
			"last_run_idle", prevIdle,
			"gate", "experimental_autonomous_idle_terminate")
		t.Enabled = false
	}
	return t
}

// SpendRunBudget charges one trigger against t.MaxRuns (task 327) and flips
// the task off once the budget is gone, reusing the existing enabled switch so
// no second scheduler mechanism is introduced.
//
// Semantics written down here because the task spec leaves them to the
// implementer:
//   - 触发即计数: the charge happens at the attempt's commitment point, so a
//     failed submit spends a unit just like a successful one — the guarantee
//     that matters is "a finite task always stops", not "a finite task always
//     succeeds".
//   - Deferrals (not due, lease held, no controller, busy controller) charge
//     nothing; they are the scheduler deciding not to fire yet.
//   - 重开 = 重置计数: re-enabling an exhausted task starts a fresh budget.
//     That transition is detected once, at the persistence choke point
//     (writeTasks), so panel saves and agent-tool edits share one rule.
//   - MaxRuns <= 0 is unlimited: the function is a no-op and today's repeating
//     behavior is untouched.
func (e *HeartbeatEngine) SpendRunBudget(t HeartbeatTask) HeartbeatTask {
	if t.MaxRuns <= 0 {
		return t
	}
	t.RunsUsed++
	if t.RunsUsed >= t.MaxRuns {
		t.Enabled = false
		slog.Info("heartbeat: run budget exhausted — task disabled",
			"task", t.ID, "title", t.Title,
			"max_runs", t.MaxRuns, "runs_used", t.RunsUsed,
			"gate", "maxRuns")
	}
	return t
}

// BudgetExhausted reports whether a task has no run budget left. Used
// to refuse a manual trigger instead of silently spending an extra unit (task
// 327).
func BudgetExhausted(t HeartbeatTask) bool {
	return t.MaxRuns > 0 && t.RunsUsed >= t.MaxRuns
}

// ListTasks returns a copy of the current tasks (in-memory).
func (e *HeartbeatEngine) ListTasks() []HeartbeatTask {
	e.Mu.Lock()
	defer e.Mu.Unlock()
	out := make([]HeartbeatTask, len(e.Tasks))
	copy(out, e.Tasks)
	return out
}

// ReloadTasks reloads the task list from disk and replaces the in-memory copy.
func (e *HeartbeatEngine) ReloadTasks() []HeartbeatTask {
	return e.ReloadConfig().Tasks
}
func (e *HeartbeatEngine) ReloadConfig() HeartbeatConfigView {
	e.Mu.Lock()
	defer e.Mu.Unlock()
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil {
		// 任务 823 ② fail-open: keep serving the in-memory task list (the
		// scheduler keeps running it — AdoptExternalEditsLocked has the same
		// contract) and surface the load error on the view instead of
		// collapsing the panel to an empty list. The empty ETag makes any
		// save attempt conflict against the broken on-disk state, so the
		// invalid file can never be overwritten from a degraded view.
		e.configHealthErr = err.Error()
		log.Printf("[heartbeat] reload config: %v (fail-open: keeping %d in-memory task(s))", err, len(e.Tasks))
		fallback := ConfigSnapshot{Cfg: Config{Revision: e.CfgRevision, Tasks: e.Tasks}}
		view := fallback.view()
		view.ConfigError = e.configHealthErr
		return view
	}
	// tl1725: clean read clears the banner, sanitized read sets it with the
	// repair notes (and WARNs once per digest) — the hand-edit damage that the
	// write-path validation never saw becomes visible on this very reload.
	e.NoteSanitizedConfigLocked(snapshot)
	e.RecordConfigSnapshotLocked(snapshot)
	e.Tasks = snapshot.Cfg.Tasks
	e.prunePendingTopicsLocked(e.Tasks)
	return snapshot.view()
}

// ReplaceTasks atomically replaces the task list and persists it.
func (e *HeartbeatEngine) ReplaceTasks(tasks []HeartbeatTask) error {
	e.Mu.Lock()
	defer e.Mu.Unlock()
	expected, err := e.ReadConfigSnapshot()
	if err != nil {
		return err
	}
	if e.cfgInitialized && (expected.exists != e.cfgKnown || expected.digest != e.cfgDigest || expected.Cfg.Revision != e.CfgRevision) {
		return ErrHeartbeatConfigConflict
	}
	// Protect run-state written by the engine since the frontend snapshot was
	// loaded: a stale panel save (e.g. toggling enabled) must not clear the
	// runHistory that a background execution persisted meanwhile.
	tasks = MergeDiskRunHistory(tasks, expected.Cfg.Tasks)
	// tl 1059: an explicit topicId binding on a NEW task must reference a real
	// conversation and stay incompatible with per-run-fresh mode; existing rows
	// keep the disk binding either way.
	if err := e.ValidateTopicBindings(tasks, expected.Cfg.Tasks); err != nil {
		return err
	}
	// tl1725: same field contract as the agent tools — an enabled task the
	// scheduler would silently never run must not pass a panel save either.
	if err := ValidatePanelSave(tasks); err != nil {
		return err
	}
	if err := e.writeTasks(tasks, expected, true, "panel-save"); err != nil {
		return err
	}
	latest, err := e.ReadConfigSnapshot()
	if err != nil {
		return err
	}
	e.RecordConfigSnapshotLocked(latest)
	oldTasks := e.Tasks
	e.Tasks = tasks
	e.prunePendingTopicsLocked(tasks)
	// A task that stopped being goal-driven must not leave its goal running:
	// clear it when the task is deleted or goal mode is switched off (#31).
	for _, old := range oldTasks {
		if !old.GoalMode {
			continue
		}
		if still := TaskByID(tasks, old.ID); still != nil && still.GoalMode {
			continue
		}
		e.host.ClearGoalForTopic(old.TopicID)
	}
	e.TrashOrphanHeartbeatTopicsLocked(oldTasks, tasks)
	return nil
}

// ReplaceConfig applies a frontend edit only when its revision and ETag still
// identify the exact config the user edited. This prevents a stale panel from
// overwriting an external or second-process change.
func (e *HeartbeatEngine) ReplaceConfig(update HeartbeatConfigUpdate) (HeartbeatConfigView, error) {
	e.Mu.Lock()
	defer e.Mu.Unlock()
	expected, err := e.ReadConfigSnapshot()
	if err != nil {
		return HeartbeatConfigView{}, err
	}
	if expected.Cfg.Revision != update.Revision || expected.view().ETag != update.ETag {
		return expected.view(), ErrHeartbeatConfigConflict
	}
	tasks := MergeDiskRunHistory(update.Tasks, expected.Cfg.Tasks)
	// tl 1059: same create-only binding gate as ReplaceTasks — see there.
	if err := e.ValidateTopicBindings(tasks, expected.Cfg.Tasks); err != nil {
		return expected.view(), err
	}
	// tl1725: same field contract as the agent tools (see ReplaceTasks).
	if err := ValidatePanelSave(tasks); err != nil {
		return expected.view(), err
	}
	if err := e.writeTasks(tasks, expected, true, "panel-save-cas"); err != nil {
		return expected.view(), err
	}
	latest, err := e.ReadConfigSnapshot()
	if err != nil {
		return HeartbeatConfigView{}, err
	}
	e.RecordConfigSnapshotLocked(latest)
	oldTasks := e.Tasks
	e.Tasks = latest.Cfg.Tasks
	e.prunePendingTopicsLocked(e.Tasks)
	e.TrashOrphanHeartbeatTopicsLocked(oldTasks, e.Tasks)
	return latest.view(), nil
}
func (e *HeartbeatEngine) prunePendingTopicsLocked(tasks []HeartbeatTask) {
	if len(e.PendingTopics) == 0 {
		return
	}
	keep := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		if FreshConversationMode(task) {
			keep[task.ID] = true
		}
	}
	for id := range e.PendingTopics {
		if !keep[id] {
			delete(e.PendingTopics, id)
		}
	}
}

// TopicIsShell reports whether a topic is an empty shell left by a
// heartbeat run that created it but never wrote real history (#9614).
//
// Two signals, in order of precedence:
//  1. The topic-state record carries CreatedAtMS == 0 (a real history timestamp
//     is always non-zero) — the signal the diagnostic confirmed.
//  2. Fallback: the topic is absent from the topic-state table but has no real
//     session file at all. Such topics (e.g. earlier heartbeat ghosts whose
//     orphan session files were removed but whose topic remained live in
//     desktop-projects.json globalTopics) are shells too. Unlike the session
//     index — which cannot see a shell that has no main *.jsonl — reusing the
//     index here is correct: it only indexes .jsonl, so "not indexed" means
//     "no real session file".
//
// Returns false when the topic holds real history or cannot be assessed.
//
// The body lives in TopicIsShellOnApp so the delete_session
// registry-shell face (task tl-1144) consumes the exact same verdict instead
// of a reimplementation that could drift; this method is a thin delegate.
func (e *HeartbeatEngine) TopicIsShell(topicID, workspaceRoot string) bool {
	if e.host == nil || e.host.TopicIsShell == nil {
		return false
	}
	return e.host.TopicIsShell(topicID, workspaceRoot)
}

// TopicRegistered reports whether the topic exists in the project registry
// (globalTopics or any project's Topics), i.e. it was created at some point.
// An arbitrary/never-created id must never be treated as a shell to archive.
func (e *HeartbeatEngine) TopicRegistered(topicID string) bool {
	if e.host == nil || e.host.TopicRegistered == nil {
		return false
	}
	return e.host.TopicRegistered(topicID)
}

// TopicHasAnySessionFile reports whether any known session directory indexes a
// session for the topic. A real session carries a main *.jsonl that the
// topic-session index sees; a shell has none.
func (e *HeartbeatEngine) TopicHasAnySessionFile(topicID string) bool {
	if e.host == nil || e.host.TopicHasSessionFile == nil {
		return false
	}
	return e.host.TopicHasSessionFile(topicID)
}

// TrashOrphanHeartbeatTopicsLocked is the #9614 cleanup: when a heartbeat task
// is removed (deleted/disabled), cascade-archive any topic that task created
// but left as an empty shell (created_at_ms=0). Safe by construction — only
// empty shells are touched, via TrashTopicForce (removal guards + recycle, never
// a hard delete). Called under e.Mu.
func (e *HeartbeatEngine) TrashOrphanHeartbeatTopicsLocked(oldTasks, newTasks []HeartbeatTask) {
	kept := make(map[string]bool, len(newTasks))
	for _, task := range newTasks {
		kept[task.ID] = true
	}
	removed := map[string]bool{}
	for _, task := range oldTasks {
		if !kept[task.ID] {
			removed[task.ID] = true
		}
	}
	touched := map[string]string{} // topicID -> workspaceRoot
	for _, task := range oldTasks {
		if !removed[task.ID] {
			continue
		}
		wsRoot := task.WorkspaceRoot
		if id := strings.TrimSpace(task.TopicID); id != "" {
			touched[id] = wsRoot
		}
		for _, run := range task.RunHistory {
			if id := strings.TrimSpace(run.TopicID); id != "" {
				touched[id] = wsRoot
			}
		}
	}
	for topicID, wsRoot := range touched {
		if !e.TopicIsShell(topicID, wsRoot) {
			continue
		}
		if err := e.host.TrashTopicForce(topicID); err != nil {
			log.Printf("[heartbeat] orphan topic shell cleanup %s: %v", topicID, err)
		} else {
			log.Printf("[heartbeat] archived orphan topic shell %s", topicID)
		}
	}
}

// TriggerNow runs a single task immediately by ID.
func (e *HeartbeatEngine) TriggerNow(id string) {
	e.Mu.Lock()
	tasks := append([]HeartbeatTask(nil), e.Tasks...)
	e.Mu.Unlock()
	for _, t := range tasks {
		if t.ID == id {
			e.executeTaskWithLease(t, func(task HeartbeatTask) (HeartbeatTask, bool) {
				snapshot, err := e.ReadConfigSnapshot()
				if err != nil {
					log.Printf("[heartbeat] cannot revalidate task %q before manual execution: %v", task.Title, err)
					return task, false
				}
				for _, current := range snapshot.Cfg.Tasks {
					if current.ID != task.ID {
						continue
					}
					// Task 327: an exhausted task is finished. A manual trigger
					// refuses instead of spending a unit the budget never
					// granted, so maxRuns is a real ceiling for every entry.
					if BudgetExhausted(current) {
						log.Printf("[heartbeat] task %q already ran its full budget (%d/%d), not triggering",
							current.Title, current.RunsUsed, current.MaxRuns)
						return current, false
					}
					return current, true
				}
				return task, false
			})
			return
		}
	}
}

// SchemaVersion is the current on-disk config schema version.
// v1 (schemaVersion absent/0): interval-only tasks, no runHistory.
// v2: adds runHistory per task (execution history, capped at MaxRunHistory).
// v3: adds ReuseSession per task (task 437, resume-an-existing-conversation
// mode). An older binary doing a full-table save would silently drop the flag
// and revert the task to new-per-run, so v3 claims forward protection: an
// older binary refuses to write a newer config instead of downgrading it.
// v4: adds MaxRuns/RunsUsed per task (task 327, run-count budget). Losing
// maxRuns on an old binary's full-table save is worse than losing a mode
// switch — a bounded once/N-run task silently becomes an unbounded repeating
// one and keeps spending turns, so v4 extends the same forward protection.
// v5: adds Priority per task (tl2172, panel badge/filter/sort label). Priority
// never changes scheduling, but an old binary's full-table save would silently
// strip every user-set level, and a re-labeled P0 task quietly re-reading as
// P2 is exactly the "config changed without anyone noticing" class v3/v4
// guard against — so v5 claims the same forward protection.
//
// Migration boundary: configs written by v2+ binaries are read fine by older
// binaries (unknown fields are ignored by json.Unmarshal), but an older
// binary doing a full-table save (ReplaceTasks/ReplaceConfig) will silently
// drop runHistory because it doesn't know the field. This is a one-way
// upgrade — once a v2+ binary has saved, do not run an older binary that
// writes the config. writeTasks refuses to overwrite a config with a
// schemaVersion newer than this binary understands (forward protection).
const SchemaVersion = 5

// ErrHeartbeatConfigConflict means another writer changed the config after
// this engine last read it. Callers should reload before retrying the edit.

var ErrHeartbeatConfigConflict = errors.New("heartbeat config changed concurrently")

// ── Engine ──────────────────────────────────────────────────────────────────
// HeartbeatEngine runs scheduled task execution in a background goroutine.
// It is owned by App and started during App.startup.

type HeartbeatEngine struct {
	Mu             sync.Mutex
	Tasks          []HeartbeatTask
	CfgRevision    uint64                  // persisted config revision last observed
	cfgDigest      [sha256.Size]byte       // decoded config bytes last observed
	cfgKnown       bool                    // cfgDigest describes an existing file
	cfgInitialized bool                    // engine has observed existing or missing config state
	CfgDeleted     bool                    // an existing config was removed externally
	PendingTopics  map[string]PendingTopic // in-memory retry/in-flight safety for NewConversationEachRun
	runningTasks   map[string]struct{}     // task-level execution reservation shared by Tick and TriggerNow
	done           chan struct{}
	running        bool
	host           *Host // 注入的宿主回调面（迁移前为 app *App 直调，tl2009 批次B）

	// idleTerminate reads experimental_autonomous_idle_terminate at call time
	// (task 244 B1, S4 call-time evaluation so a settings toggle applies to the
	// next run without a restart). Nil = always off.
	IdleTerminate func() bool

	// heartbeatBackground reads experimental_heartbeat_background at call time
	// (task 742, same S4 contract as idleTerminate): a run opens its topic,
	// submits, then parks the tab detached (task 264 semantics). Nil = always
	// off, which keeps the baseline visible-tab behaviour byte-for-byte.
	HeartbeatBackground func() bool

	// topicExists (tl 1059) resolves whether a topic id names a real
	// conversation, gating the create-only explicit topicId binding on both
	// editor paths (agent upsert + panel save). Nil (tests, CLI engines built
	// without wiring) = the existence check is skipped — the binding is then
	// trusted, matching how a hand-edited config's topicId is trusted today.
	TopicExists func(topicID string) bool

	// Task 500 (reuse-session rotation): the engine-owned state sidecar cache
	// and an injectable stats resolver. RotationStats nil = real filesystem
	// resolution via the topic-session index; tests override it to keep the
	// state machine off the disk. Both guarded by mu like the rest of the
	// engine.
	rotationState *RotationState
	RotationStats RotationStatsResolver

	// configHealthErr is the fail-open health record (任务 823 ②): the last
	// config load/reload error, or "" when the config last read clean. While
	// it is set the engine keeps running its in-memory task list instead of
	// silently dropping everything, and every HeartbeatConfigView carries the
	// error so the panel can show a resident warning banner. Guarded by mu.
	configHealthErr string

	// legacyGuardSwept (tl 1211): the one-shot cleanup of autoguard- tasks
	// left behind by the removed tl-547 autopilot auto-guard has completed.
	// Guarded by mu.
	legacyGuardSwept bool

	// sanitizeWarnDigest / sanitizeWarned (tl1725): WARN-log throttling for
	// load-time hand-edit repair. The same on-disk digest warns once; a changed
	// digest (another hand edit) warns again. The panel banner (configHealthErr)
	// is intentionally NOT throttled — it is an idempotent assignment. Guarded
	// by mu.
	sanitizeWarnDigest [sha256.Size]byte
	sanitizeWarned     bool
}

// RunScope normalizes the scope/root pair one run targets.
//
// A builtin root — the global workspace, the session dirs (task 186) — is
// host-owned: the sidebar never renders a project node for it, and
// stripBuiltinProjects drops any entry naming it on every save. A project-scope
// run pointed at one therefore creates a topic that is indexed nowhere and a
// conversation reachable only while its tab is open, which is how the task-197
// heartbeat lost its session on close. Such runs are global-scope runs: the
// built-in Global folder is the one node that legitimately carries that root,
// and its sessions live in the very same session directory.
// 迁移前为包级 RunScope；builtin-root downgrade 依赖 main 的
// normalizeWorkspaceScope，tl2009 起经宿主注入（无宿主=只做空 scope 默认）。
func (e *HeartbeatEngine) RunScope(scope, workspaceRoot string) (string, string) {
	if scope == "" {
		scope = "global"
	}
	if e.host == nil || e.host.NormalizeWorkspaceScope == nil {
		return scope, workspaceRoot
	}
	// Task 186: the builtin-root downgrade lives in one shared helper every
	// tab-open path applies, so a run and a manual open cannot drift apart.
	return e.host.NormalizeWorkspaceScope(scope, workspaceRoot)
}

func (e *HeartbeatEngine) ExecuteTaskOwned(t HeartbeatTask) HeartbeatTask {
	title := "Heartbeat: " + t.Title
	scope, workspaceRoot := e.RunScope(t.Scope, t.WorkspaceRoot)
	t, topicID, pendingSubmitted, ok := e.ResolveHeartbeatTopic(t, scope, workspaceRoot, title)
	if !ok {
		// Task 327: this exit already advanced LastRunAt (the clock spent a
		// slot), so the run budget must be charged with it — otherwise a
		// permanently failing task would retry forever and never terminate.
		return e.SpendRunBudget(t)
	}

	// Task 742: background mode. The gate is read at call time (task 244 B1
	// S4 precedent — a settings toggle applies to the next run), and the
	// visible-before snapshot must precede the open so a tab the USER opened
	// is never yanked out of the strip after the run; only tabs the run
	// itself opened (or promoted back from a previous detached run) park.
	background := e.heartbeatBackgroundOn()
	visibleBefore := background && e.host.TopicTabVisible(scope, workspaceRoot, topicID)

	// Open the tab for the topic (creates one if needed) without changing the
	// user's active tab or active workspace pointer. Background mode routes
	// through the prefer-live open so a runtime parked detached by a previous
	// run promotes back into the strip (one controller per session) instead of
	// double-building over the lease the detached tab still holds.
	var tabID string
	var err error
	if background {
		tabID, err = e.host.OpenHeartbeatTab(scope, workspaceRoot, topicID)
	} else if scope == "project" && workspaceRoot != "" {
		tabID, err = e.host.OpenProjectTab(workspaceRoot, topicID)
	} else {
		tabID, err = e.host.OpenGlobalTab(topicID)
	}
	if err != nil {
		log.Printf("[heartbeat] OpenTab(%q): %s", t.Title, secrets.RedactError(err))
		t.LastRunAt = time.Now().UnixMilli()
		return e.SpendRunBudget(t) // clock spent a slot → charge with it (task 327)
	}

	// Wait for the tab's controller to be built (it's started asynchronously in
	// a goroutine by openTopicTab) before touching the tab's mode or prompt.
	ctrl := e.AwaitTabController(tabID)
	if ctrl == nil {
		// Diagnosable skip: LastRunAt deliberately stays untouched so the next
		// Tick retries, but the panel then keeps showing "never ran", so the
		// reason has to be in the log (task 197).
		slog.Warn("[heartbeat] controller not ready, skipping run",
			"task", t.ID,
			"title", t.Title,
			"tab", tabID,
			"topic", topicID,
			"waited", ControllerWaitTimeout.String(),
			"reason", e.host.TabControllerWaitReason(tabID))
		// Task 865: the tab the run itself opened (or promoted) must not linger
		// in the strip forever just because this run gave up — the deferred-park
		// waiter takes it back out once the controller publishes idle.
		if background && !visibleBefore {
			e.host.DeferPark(tabID)
		}
		return t // don't update LastRunAt — retry next Tick
	}
	if ControllerBusy(ctrl) {
		// Task 437 (resume mode): the bound conversation may be the user's own
		// working session — a busy controller means a turn is in flight, so the
		// run must not inject. Skip here and at submit time (beginTabTurn
		// rejects a running turn) without touching LastRunAt; the next Tick
		// retries when the conversation is idle again.
		if ReuseMode(t) {
			log.Printf("[heartbeat] resume target busy for %q, skipping (retries next Tick)", t.Title)
		} else {
			log.Printf("[heartbeat] controller busy for %q, skipping", t.Title)
		}
		// Task 865: same no-self-lock rule as above — a tab this run put into
		// the strip (typically the previous run's runtime promoted back while
		// its turn is still running) is taken out again once the turn goes
		// idle, instead of flipping every later run into visible-before.
		if background && !visibleBefore {
			e.host.DeferPark(tabID)
		}
		return t // don't change approval mode for an existing turn — retry next Tick
	}
	if FreshConversationMode(t) && pendingSubmitted {
		e.Mu.Lock()
		if pending := e.PendingTopics[t.ID]; pending.TopicID == topicID && pending.Submitted {
			delete(e.PendingTopics, t.ID)
		}
		e.Mu.Unlock()
		// Task 742: the previous run finished and this run moves on to a fresh
		// topic — if the done conversation was only promoted for this check,
		// park it back so the strip stays clean. A tab the user has open stays
		// (visibleBefore), exactly like the baseline behaviour. Task 865: the
		// parked turn is this task's own finished run, so the fence reads the
		// owned variant; a refusal arms the deferred park instead of leaving
		// the tab to self-lock into the strip.
		if background && !visibleBefore {
			if err := e.host.ParkTabAsDetachedOwned(tabID); err != nil {
				log.Printf("[heartbeat] background re-park for %q: %s (tab stays visible)", t.Title, secrets.RedactError(err))
				e.host.DeferPark(tabID)
			}
		}
		return e.ExecuteTaskOwned(t)
	}

	// Task 327 (maxRuns): the attempt is committed here — topic resolved, tab
	// open, controller built and idle. Everything after this point is charged
	// 触发即计数 whether it ends in a submitted prompt or a failed submit, so a
	// bounded task always terminates; the deferral exits above (no controller,
	// busy controller, held lease, not due) never reached an attempt and cost
	// nothing. The recursion just above re-enters without charging again.
	t = e.SpendRunBudget(t)

	// Set the task's approval mode only after confirming the controller is idle.
	// SetToolApprovalModeForTab may drain pending approvals for auto/yolo modes,
	// so applying it to a busy reused topic would accidentally approve a previous
	// turn instead of preparing this heartbeat prompt.
	mode := NormalizeApprovalMode(t.ApprovalMode)
	t.ApprovalMode = mode
	e.host.SetToolApprovalMode(tabID, mode)
	// tl1298: fresh-conversation sessions are heartbeat-owned, so persist the
	// task's tier into the session meta at set time — a later reopen (detached
	// re-promote, tab rebind, app restart) then births the tab in the task's
	// mode instead of re-deriving ask from an empty meta field and re-running
	// this whole fix one turn late. Resume/legacy bindings stay out on
	// purpose: those conversations are often the user's own (task 437) and
	// keep the snapshot-on-close persistence semantics.
	if FreshConversationMode(t) {
		e.host.PinToolApprovalMode(tabID, mode)
	}

	// Per-task model override (#9070): switch the tab onto the task's
	// provider/model before submitting so one heartbeat task always runs on
	// the model its prompt was written for, regardless of which topic it
	// reuses. An invalid ref logs and degrades to the tab's current model —
	// the run still happens rather than being skipped.
	if ref := ModelRef(t.Provider, t.Model); ref != "" {
		if err := e.host.SetModelForTab(tabID, ref); err != nil {
			log.Printf("[heartbeat] model override %q for %q ignored: %s", ref, t.Title, secrets.RedactError(err))
		}
	}

	// Attach bot event forwarding if the bot runtime is active and has
	// session-mapped targets. The forwarder is set on the tab's event sink
	// so AI output events are streamed to connected bot channels in
	// real-time alongside the desktop UI.
	var botForwarder event.Sink
	if t.NotifyChannels != nil && *t.NotifyChannels {
		botForwarder = e.host.BotForwarderForTab(tabID)
	}

	// Goal mode (#31): set the goal before submitting so goal_run_boundary keeps
	// the run going across turns instead of stopping after the first answer.
	if t.GoalMode {
		goal := t.GoalText
		if goal == "" {
			goal = t.Prompt
		}
		if err := e.host.SetGoalForTab(tabID, goal); err != nil {
			log.Printf("[heartbeat] goal mode for %q ignored: %s", t.Title, secrets.RedactError(err))
		}
	}

	// Task 500: a rotation wake carries the handoff instruction (or, for a
	// successor's first run, the read-the-handoff bootstrap) instead of the
	// task's own prompt. Evaluated after the idle checks — a rotation prompt,
	// like any other, is only ever submitted to an idle conversation.
	prompt := t.Prompt
	var rotationKind RotationPromptKind
	if override, kind := e.rotationPromptOverride(t); kind != RotationPromptNone {
		prompt, rotationKind = override, kind
	}

	// Submit as a plain user turn so scheduled prompts cannot invoke desktop
	// shell or slash-command handlers such as "!cmd", "/clear", or "/compact".
	// Task 1062: submitted through the heartbeat variant so the turn context
	// carries the heartbeat-turn marker — asks fired during the run take the
	// short unattended backstop instead of hanging on an unwatched panel.
	if !e.host.SubmitTurn(tabID, prompt, botForwarder) {
		log.Printf("[heartbeat] submit skipped for %q", t.Title)
		e.rotationPromptSubmitFailed(t, rotationKind)
		return t
	}
	switch rotationKind {
	case RotationPromptHandoff:
		// The carry already moved the topic to handoff_pending (CAS inside
		// rotationPromptOverride); nothing further to do.
	case RotationPromptBootstrap:
		e.rotationBootstrapDelivered(t.ID)
	}

	// Task 742: background mode — the prompt is in, so the run's tab goes back
	// out of the strip: parkTabAsDetachedOwned moves the SAME runtime into the
	// detached pool (task 264 semantics), the turn keeps running, the sink
	// keeps forwarding (bot channels stay live), and the next run promotes the
	// runtime back through the prefer-live open. Parking is best-effort (the
	// 264 ruling): on failure the tab stays visible and the run still counts.
	// A tab the user had open never parks (visibleBefore).
	//
	// Task 865: the turn on this tab is the one THIS run just submitted — the
	// plain park's Running fence read that same submit success as "user
	// foreground turn" and refused, so every background run left its tab in
	// the strip (the 864 root cause: submit success ⟺ plain park refused ⟺
	// visible-before self-lock). The owned variant exempts the turn fence and
	// keeps only the active-tab one; a refusal still arms the deferred park so
	// the tab leaves the strip once its turn goes idle.
	if background && !visibleBefore {
		// tl1500 刀②: detached 后台回合墙钟上限——无人值守回合失控（2026-11-08
		// 装机挂死的车队源头）不再无界。到期走既有取消路径收尾，见
		// detached_turn_wallclock.go。ctrl 形参是窄接口（RuntimeStatus），
		// 看门狗要的 RuntimeStatus/Cancel 从 tab 的完整控制器取；必须先于 park
		// 武装——park 之后 tab 离开 tabs 注册表，ctrlByTabID 就取不到了。
		e.host.ArmDetachedTurnWallClock(t.ID, tabID, e.host.CtrlByTabID(tabID))
		if err := e.host.ParkTabAsDetachedOwned(tabID); err != nil {
			log.Printf("[heartbeat] background park for %q: %s (tab stays visible)", t.Title, secrets.RedactError(err))
			e.host.DeferPark(tabID)
		} else {
			log.Printf("[heartbeat] task %q run parked detached (background mode)", t.Title)
		}
	}

	// After a successful submit, keep the topic as an in-flight guard. The next
	// due run will busy-check this controller before creating a fresh topic.
	if FreshConversationMode(t) {
		e.Mu.Lock()
		if e.PendingTopics == nil {
			e.PendingTopics = make(map[string]PendingTopic)
		}
		e.PendingTopics[t.ID] = PendingTopic{TopicID: topicID, Submitted: true}
		e.Mu.Unlock()
	}

	t.LastRunAt = time.Now().UnixMilli()
	if t.CreatedAt == 0 {
		t.CreatedAt = t.LastRunAt
	}
	// 追加本次成功执行记录（最新追加到尾部，前端倒序展示；最多保留 20 条）
	t.RunHistory = append(t.RunHistory, HeartbeatRun{At: t.LastRunAt, TopicID: topicID})
	if len(t.RunHistory) > MaxRunHistory {
		t.RunHistory = t.RunHistory[len(t.RunHistory)-MaxRunHistory:]
	}
	return t
}
