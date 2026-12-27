package heartbeat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reflect"
	"sort"
	"strings"
	"time"

	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"
	"reasonix/internal/heartbeatcfg"
)

// Keep the disk reader and panel's task decoder on the same null policy.
func (t *HeartbeatTask) UnmarshalJSON(data []byte) error {
	type plain HeartbeatTask
	return heartbeatcfg.UnmarshalTask(data, (*plain)(t))
}

// LoadTasks reads tasks from disk.
func (e *HeartbeatEngine) LoadTasks() []HeartbeatTask {
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil {
		return nil
	}
	return snapshot.Cfg.Tasks
}

func (e *HeartbeatEngine) ReadConfigSnapshot() (ConfigSnapshot, error) {
	path := e.ConfigPath()
	b, err := fileencoding.ReadFileUTF8(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ConfigSnapshot{}, nil
		}
		return ConfigSnapshot{}, err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return ConfigSnapshot{}, fmt.Errorf("invalid config: %w", err)
	}
	// Reject future schemas on read as well as write: the scheduler must not
	// execute tasks with scheduling or approval semantics this binary does not
	// understand.
	if cfg.SchemaVersion > heartbeatcfg.SchemaVersion {
		return ConfigSnapshot{}, fmt.Errorf("heartbeat config schemaVersion %d is newer than this binary supports (%d); upgrade Reasonix", cfg.SchemaVersion, heartbeatcfg.SchemaVersion)
	}
	for i, task := range cfg.Tasks {
		if err := heartbeatcfg.ValidateGateSchema(cfg.SchemaVersion, task.Precheck, task.MissedRunGraceMinutes); err != nil {
			return ConfigSnapshot{}, fmt.Errorf("invalid config: tasks[%d]: %w", i, err)
		}
	}
	// Merge the run-history sidecar (execution journal kept outside the main
	// config so an older binary cannot drop it on a full-table save). Union by
	// execution timestamp and keep the newest MaxRunHistory entries.
	runs, err := e.readRunHistorySidecar(cfg)
	if err != nil {
		return ConfigSnapshot{}, err
	}
	if len(runs) > 0 {
		for i := range cfg.Tasks {
			if hist, ok := runs[cfg.Tasks[i].ID]; ok && len(hist) > 0 {
				cfg.Tasks[i].RunHistory = mergeRunHistory(cfg.Tasks[i].RunHistory, hist)
			}
		}
	}
	// tl1725: this is the one read every consumer shares (scheduler adoption,
	// panel reload, agent list, run-state merge), so it is where a hand edit of
	// the JSON gets the same treatment the write paths enforce. The repairs ride
	// on the snapshot as notes; surfacing (banner + WARN) is the caller's job.
	var sanitizeNotes []string
	if repaired, notes := SanitizeTasks(cfg.Tasks); len(notes) > 0 {
		cfg.Tasks = repaired
		sanitizeNotes = notes
	}
	snapshot := ConfigSnapshot{
		Cfg:           cfg,
		digest:        sha256.Sum256(b),
		exists:        true,
		sanitizeNotes: sanitizeNotes,
	}
	return snapshot, nil
}

// SanitizeTasks repairs hand-edit damage at load time (tl1725). The
// agent tools and the panel save validate every edit through
// ValidateTaskEdit, but a direct edit of heartbeat-tasks.json bypasses
// both write paths — the 20261028 incident left a task with a broken interval
// that never ran while the panel looked normal. This is the load-side
// counterpart the research recommended: each rule mirrors a
// ValidateTaskEdit rule, normalized back to a safe default where one
// exists, and disabled outright where none does (TaskDueAt treats an
// unparsable interval as never due, so "disabled" is the honest version of a
// state the task was already in — visible instead of faked).
//
// The file on disk is left untouched: the load path must not take write side
// effects, every load re-derives the same repairs (idempotent), and a panel
// save of the sanitized view persists them naturally (disabled rows pass
// ValidatePanelSave by design).
func SanitizeTasks(tasks []HeartbeatTask) ([]HeartbeatTask, []string) {
	out := make([]HeartbeatTask, 0, len(tasks))
	var notes []string
	for i, t := range tasks {
		if strings.TrimSpace(t.ID) == "" {
			// An id-less row is unaddressable by every editor and invisible to
			// the panel's per-row editing; keep the load from silently carrying
			// it by dropping it and saying so.
			notes = append(notes, fmt.Sprintf("task #%d (%q) dropped: empty id", i, t.Title))
			continue
		}
		notes = append(notes, sanitizeHeartbeatTaskFields(&t)...)
		out = append(out, t)
	}
	return out, notes
}

// sanitizeHeartbeatTaskFields applies the per-task repairs in place and returns
// one note per repair. Rules mirror ValidateTaskEdit one-for-one, so a
// value the editors reject is exactly a value repaired or disabled here.
func sanitizeHeartbeatTaskFields(t *HeartbeatTask) []string {
	var notes []string
	label := t.Title
	if label == "" {
		label = t.ID
	} else {
		// Both handles: the title is what the panel shows, the id is what
		// every editor addresses — a repair note must let the user find the
		// row by either.
		label = fmt.Sprintf("%s (%s)", t.Title, t.ID)
	}

	// Fields with a safe default: normalize back to it and say so.
	if trimmed := strings.ToLower(strings.TrimSpace(t.ApprovalMode)); trimmed != "" {
		if v := NormalizeApprovalMode(t.ApprovalMode); v != trimmed {
			notes = append(notes, fmt.Sprintf("task %q: invalid approvalMode %q normalized to %q", label, t.ApprovalMode, v))
			t.ApprovalMode = v
		}
	}
	if t.Scope != "" && t.Scope != "global" && t.Scope != "project" {
		notes = append(notes, fmt.Sprintf("task %q: invalid scope %q normalized to global", label, t.Scope))
		t.Scope = ""
	}
	// tl2172: priority is a display label with a safe default ("" reads as P2),
	// so a hand-edited invalid value is cleared with a note instead of being
	// stored as dirty data — the mirror of the write-side ValidateTaskEdit rule.
	if !isValidPriority(t.Priority) {
		notes = append(notes, fmt.Sprintf("task %q: invalid priority %q cleared (empty defaults to P2)", label, t.Priority))
		t.Priority = ""
	}
	for _, side := range []struct {
		name  string
		value *string
	}{
		{"timeWindowStart", &t.TimeWindowStart},
		{"timeWindowEnd", &t.TimeWindowEnd},
	} {
		if *side.value == "" {
			continue
		}
		if _, _, ok := ParseClock(*side.value); !ok {
			notes = append(notes, fmt.Sprintf("task %q: invalid %s %q cleared (the scheduler ignored it anyway; now the config says no window)", label, side.name, *side.value))
			*side.value = ""
		}
	}

	// Fields without a safe default: an enabled task here would sit enabled
	// while silently never running. Disable instead of faking it.
	disable := func(reason string) {
		notes = append(notes, fmt.Sprintf("task %q: %s — task disabled", label, reason))
		t.Enabled = false
	}
	if strings.TrimSpace(t.Title) == "" {
		disable("empty title")
	}
	if strings.TrimSpace(t.Prompt) == "" {
		disable("empty prompt")
	}
	if _, _, err := ClassifyInterval(t.Interval); err != nil {
		disable(err.Error())
	}
	if err := heartbeatcfg.ValidatePrecheck(t.Precheck); err != nil {
		disable(err.Error())
	}
	if err := heartbeatcfg.ValidateGrace(t.Interval, t.MissedRunGraceMinutes); err != nil {
		disable(err.Error())
	}
	if t.Scope == "project" && strings.TrimSpace(t.WorkspaceRoot) == "" {
		disable(`scope="project" without workspaceRoot (repairing it to global would change where it runs)`)
	}
	if t.MaxRuns < 0 {
		disable(fmt.Sprintf("negative maxRuns %d (a typo must not silently become unlimited)", t.MaxRuns))
	}
	return notes
}

// NoteSanitizedConfigLocked records load-time hand-edit repairs (tl1725) on the
// engine's health surface. A sanitized read sets configHealthErr — the same
// channel the fail-open path uses, so the panel's resident banner (rendered
// from HeartbeatConfigView.ConfigError) makes the damage visible on the very
// reload that repaired it — and WARNs once per on-disk digest so a ticking
// engine cannot turn one bad hand edit into a log storm. A clean read clears
// the banner, exactly like the unconditional clear this call replaced. Unlike
// the fail-open path, the view stays fully saveable: the file parses fine, so
// fixing the fields in the panel and saving is a real repair route, not a
// degraded overwrite. Returns true when a WARN was emitted this call. Callers
// must hold e.Mu.
func (e *HeartbeatEngine) NoteSanitizedConfigLocked(snapshot ConfigSnapshot) bool {
	if len(snapshot.sanitizeNotes) == 0 {
		e.configHealthErr = ""
		return false
	}
	summary := SanitizeBanner(snapshot.sanitizeNotes)
	e.configHealthErr = summary
	if e.sanitizeWarned && e.sanitizeWarnDigest == snapshot.digest {
		return false
	}
	e.sanitizeWarned = true
	e.sanitizeWarnDigest = snapshot.digest
	slog.Warn("heartbeat config hand-edit repaired on load; fix the fields in heartbeat-tasks.json or re-save the panel to persist the repair",
		"issues", len(snapshot.sanitizeNotes), "detail", summary)
	return true
}

func (e *HeartbeatEngine) RecordConfigSnapshotLocked(snapshot ConfigSnapshot) {
	e.CfgRevision = snapshot.Cfg.Revision
	e.cfgDigest = snapshot.digest
	e.cfgKnown = snapshot.exists
	e.cfgInitialized = true
	if snapshot.exists {
		e.CfgDeleted = false
	}
}

// AdoptExternalEditsLocked compares the exact content digest so edits are
// detected even on filesystems with coarse mtimes.
func (e *HeartbeatEngine) AdoptExternalEditsLocked() {
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil {
		// 任务 823 ② fail-open: an invalid external edit is logged and the
		// in-memory task list keeps running unchanged (the scheduler must not
		// drop every task because one hand-edit broke a field type); the
		// health error is recorded so the panel banner stays up until the
		// file reads clean again.
		e.configHealthErr = err.Error()
		log.Printf("[heartbeat] invalid external config: %v (fail-open: keeping %d in-memory task(s))", err, len(e.Tasks))
		return
	}
	// tl1725: clean read clears the banner, sanitized read sets it with the
	// repair notes and the once-per-digest WARN. Replaces the old unconditional
	// clear, which behaved identically for a clean read.
	e.NoteSanitizedConfigLocked(snapshot)
	if !snapshot.exists {
		// Treat deletion of a previously observed config as authoritative.
		// Retaining the old tasks would execute them on the next Tick and recreate
		// the file from stale state.
		if e.cfgInitialized && e.cfgKnown {
			e.Tasks = nil
			e.PendingTopics = make(map[string]PendingTopic)
			e.CfgDeleted = true
			e.RecordConfigSnapshotLocked(snapshot)
		}
		return
	}
	if e.cfgKnown && snapshot.digest == e.cfgDigest {
		return
	}
	e.RecordConfigSnapshotLocked(snapshot)
	e.Tasks = snapshot.Cfg.Tasks
	e.prunePendingTopicsLocked(e.Tasks)
}

// sweepLegacyAutopilotGuardTasks removes heartbeat tasks left behind by the
// retired tl-547 autopilot auto-guard (ids prefixed "autoguard-", tl 1211).
// With the mechanism gone such a task would keep firing on its old cadence
// with no sweep, no panel entry and no owner session. Idempotent by
// construction: a task table without the prefix costs one read and no write,
// and the flag flip means later loads produce no side effects. Hand-created
// guard tasks (guard-* and plain random ids) never carry the prefix and are
// never touched.
func (e *HeartbeatEngine) sweepLegacyAutopilotGuardTasks() {
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil {
		// Same fail-open posture as AdoptExternalEditsLocked (任务 823 ②):
		// log and retry on the next Tick instead of dropping the sweep.
		log.Printf("[heartbeat] legacy autoguard sweep skipped, config read failed: %v", err)
		return
	}
	legacy := 0
	for _, t := range snapshot.Cfg.Tasks {
		if strings.HasPrefix(t.ID, "autoguard-") {
			legacy++
		}
	}
	if legacy == 0 {
		e.Mu.Lock()
		e.legacyGuardSwept = true
		e.Mu.Unlock()
		return
	}
	if err := e.mutateTasks("legacy-autoguard-sweep", func(tasks []HeartbeatTask) ([]HeartbeatTask, bool, error) {
		out := make([]HeartbeatTask, 0, len(tasks))
		changed := false
		for _, t := range tasks {
			if strings.HasPrefix(t.ID, "autoguard-") {
				changed = true
				continue
			}
			out = append(out, t)
		}
		return out, changed, nil
	}); err != nil {
		log.Printf("[heartbeat] legacy autoguard sweep failed: %v (will retry next Tick)", err)
		return
	}
	e.Mu.Lock()
	e.legacyGuardSwept = true
	e.Mu.Unlock()
	slog.Info(fmt.Sprintf("旧版 autopilot 自动守护机制已移除，已清理 %d 个遗留任务", legacy))
}

// SaveTasks writes tasks to disk atomically. The default writer tag covers
// test seeding and any caller that has no richer identity; production paths
// pass their own (task 941).
func (e *HeartbeatEngine) SaveTasks(tasks []HeartbeatTask) error {
	return e.writeTasks(tasks, ConfigSnapshot{}, false, "save-tasks")
}

// writeTasks persists the full task list. writer names the caller identity
// (task 941: every config write is stamped with who wrote it — run-state
// merge, panel save, agent upsert, guard sweep, rotation relay — so a
// high-frequency write storm can be attributed from the log instead of a
// snapshot-diff stakeout).
func (e *HeartbeatEngine) writeTasks(tasks []HeartbeatTask, expected ConfigSnapshot, compare bool, writer string) error {
	if tasks == nil {
		tasks = []HeartbeatTask{}
	}
	path := e.ConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	lockCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	release, err := filelock.Acquire(lockCtx, path+".lock")
	if err != nil {
		return err
	}
	defer release()

	// ReadConfigSnapshot rejects future schemas under the config lock,
	// before this writer can replace any task or its history.
	current, err := e.ReadConfigSnapshot()
	if err != nil {
		return err
	}
	if compare && (current.exists != expected.exists || current.digest != expected.digest || current.Cfg.Revision != expected.Cfg.Revision) {
		return ErrHeartbeatConfigConflict
	}
	// Task 327: re-enabling a task whose run budget is spent starts a fresh
	// budget (重开 = 重置计数). This is the single persistence choke point every
	// editor goes through — the settings panel, the agent tools'
	// heartbeat_task_enable / heartbeat_task_upsert, and the engine's own
	// writes — so the rule has exactly one home. A hand-edit of the JSON
	// bypasses it by design: an external re-enable keeps its counter (clear
	// runsUsed by hand if that is what you mean).
	for i := range tasks {
		if !tasks[i].Enabled || tasks[i].RunsUsed == 0 {
			continue
		}
		if prev := TaskByID(current.Cfg.Tasks, tasks[i].ID); prev != nil && prev.Enabled {
			continue // unchanged or still-running task: keep the counter
		}
		tasks[i].RunsUsed = 0
	}
	revision := current.Cfg.Revision + 1
	if !current.exists {
		revision = 1
	}
	// Keep run history only in the sidecar so older full-table writers cannot
	// drop it from heartbeat-tasks.json. The engine writes that owned state back
	// through writeRunHistorySidecar.
	sidecar := make(map[string][]HeartbeatRun, len(tasks))
	mainTasks := make([]HeartbeatTask, len(tasks))
	version := max(SchemaVersion, current.Cfg.SchemaVersion)
	for i, t := range tasks {
		if heartbeatcfg.RequiresGateSchema(t.Precheck, t.MissedRunGraceMinutes) {
			version = max(version, heartbeatcfg.GateSchemaVersion)
		}
		mainTasks[i] = t
		mainTasks[i].RunHistory = nil
		if len(t.RunHistory) > 0 {
			sidecar[t.ID] = t.RunHistory
		}
	}
	cfg := Config{SchemaVersion: version, Revision: revision, Tasks: mainTasks}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	// Publish the sidecar first; the main config is the two-file commit marker.
	// If the config write fails, restore the previous sidecar while the config
	// lock remains held.
	previousSidecar, sidecarReadErr := os.ReadFile(e.runHistoryPath())
	previousSidecarExists := sidecarReadErr == nil
	if sidecarReadErr != nil && !os.IsNotExist(sidecarReadErr) {
		return sidecarReadErr
	}
	if previousSidecarExists {
		var persistedSidecar heartbeatRunHistorySidecar
		if err := json.Unmarshal(previousSidecar, &persistedSidecar); err == nil && persistedSidecar.SchemaVersion > heartbeatRunHistorySchemaVersion {
			return fmt.Errorf("heartbeat run-history sidecar schemaVersion %d is newer than this binary supports (%d); upgrade Reasonix before editing", persistedSidecar.SchemaVersion, heartbeatRunHistorySchemaVersion)
		}
	}
	var previousGeneration *heartbeatRunHistoryGeneration
	if current.exists {
		previousGeneration = &heartbeatRunHistoryGeneration{
			Revision: current.Cfg.Revision,
			Runs:     heartbeatRunHistoryByTask(current.Cfg.Tasks),
		}
	}
	if err := e.writeRunHistorySidecar(revision, sidecar, previousGeneration); err != nil {
		return err
	}
	if err := fileutil.AtomicWriteFile(path, b, 0o644); err != nil {
		var rollbackErr error
		if previousSidecarExists {
			rollbackErr = fileutil.AtomicWriteFile(e.runHistoryPath(), previousSidecar, 0o644)
		} else if removeErr := os.Remove(e.runHistoryPath()); removeErr != nil && !os.IsNotExist(removeErr) {
			rollbackErr = removeErr
		}
		if rollbackErr != nil {
			return fmt.Errorf("write heartbeat config: %w (restore run-history sidecar: %w)", err, rollbackErr)
		}
		return err
	}
	// Task 941: stamp every config write with the writer's identity and a
	// field-level change summary, so a high-frequency write storm (the
	// 20261017 07:1x incident: revision 6439→6460+ in minutes) is attributable
	// from the log alone instead of a snapshot-diff stakeout.
	slog.Info("heartbeat config written",
		"writer", writer,
		"rev_from", current.Cfg.Revision,
		"rev_to", revision,
		"changes", heartbeatConfigChangeSummary(current.Cfg.Tasks, tasks))
	return nil
}

// mutateTasks runs one CAS-protected edit of the whole task list (migrated
// here from the removed tl-547 autopilot guard, tl 1211). Every engine-side
// task-table rewrite that is not a panel save goes through it so they share
// the conflict retry and the in-memory/disk snapshot bookkeeping the panel's
// saves rely on — a write that skipped RecordConfigSnapshotLocked would make
// the next panel save report a phantom conflict. writer names the caller
// (task 941) and is stamped into every config write and conflict-retry log
// line this edit produces.
func (e *HeartbeatEngine) mutateTasks(writer string, mutate func(tasks []HeartbeatTask) ([]HeartbeatTask, bool, error)) error {
	if e == nil {
		return nil
	}
	e.Mu.Lock()
	defer e.Mu.Unlock()
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		expected, err := e.ReadConfigSnapshot()
		if err != nil {
			return err
		}
		// The closure may reslice (a deletion shrinks the list), so the header
		// it returns is the one that gets persisted — a reslice inside the
		// closure would otherwise be invisible to this caller.
		tasks, changed, err := mutate(append([]HeartbeatTask(nil), expected.Cfg.Tasks...))
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
		if err := e.writeTasks(tasks, expected, true, writer); err != nil {
			if errors.Is(err, ErrHeartbeatConfigConflict) {
				// Task 941: a silent CAS retry hides exactly the storm this
				// task exists to diagnose — every steal is now one log line.
				slog.Warn("heartbeat config CAS conflict, retrying",
					"writer", writer, "attempt", attempt)
				lastErr = err
				continue
			}
			return err
		}
		latest, err := e.ReadConfigSnapshot()
		if err != nil {
			return err
		}
		e.RecordConfigSnapshotLocked(latest)
		e.Tasks = latest.Cfg.Tasks
		e.prunePendingTopicsLocked(e.Tasks)
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	return ErrHeartbeatConfigConflict
}

// heartbeatConfigChangeSummary condenses one full-table save into a log-sized
// string: added (+id) and removed (-id) rows, plus per changed row the JSON
// field names that actually differ. Field names come from a JSON map diff, so
// future task fields are covered without touching this helper.
func heartbeatConfigChangeSummary(before, after []HeartbeatTask) string {
	beforeByID := make(map[string]HeartbeatTask, len(before))
	for _, t := range before {
		beforeByID[t.ID] = t
	}
	afterByID := make(map[string]HeartbeatTask, len(after))
	for _, t := range after {
		afterByID[t.ID] = t
	}
	parts := make([]string, 0, len(after))
	for _, t := range after {
		prev, ok := beforeByID[t.ID]
		if !ok {
			parts = append(parts, "+"+t.ID)
			continue
		}
		if fields := heartbeatTaskChangedFields(prev, t); len(fields) > 0 {
			parts = append(parts, t.ID+":{"+strings.Join(fields, ",")+"}")
		}
	}
	for _, t := range before {
		if _, ok := afterByID[t.ID]; !ok {
			parts = append(parts, "-"+t.ID)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}

// heartbeatTaskChangedFields lists the JSON field names that differ between
// two versions of one task, derived by unmarshalling both into generic maps —
// a structural diff that stays correct when the struct gains fields.
func heartbeatTaskChangedFields(prev, next HeartbeatTask) []string {
	prevJSON, err1 := json.Marshal(prev)
	nextJSON, err2 := json.Marshal(next)
	if err1 != nil || err2 != nil {
		return nil // cannot diff — the write stamp still lands, just without field detail
	}
	var prevMap, nextMap map[string]any
	if json.Unmarshal(prevJSON, &prevMap) != nil || json.Unmarshal(nextJSON, &nextMap) != nil {
		return nil
	}
	fields := make([]string, 0, 4)
	for key := range nextMap {
		if !reflect.DeepEqual(prevMap[key], nextMap[key]) {
			fields = append(fields, key)
		}
	}
	for key := range prevMap {
		if _, ok := nextMap[key]; !ok {
			fields = append(fields, key)
		}
	}
	sort.Strings(fields)
	return fields
}

// heartbeatUpdateIDs condenses a run-state update map into a sorted,
// comma-joined id list for log lines (task 941 observability).
func heartbeatUpdateIDs(updates map[string]HeartbeatTask) string {
	ids := make([]string, 0, len(updates))
	for id := range updates {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

func (e *HeartbeatEngine) MergeRunUpdatesLocked(updates map[string]HeartbeatTask) {
	if len(updates) == 0 {
		return
	}
	// Rebase onto the human/AI-editable disk list before saving. The engine owns
	// only run-state fields; task definitions added, edited, or deleted outside
	// this process remain authoritative.
	for attempt := 1; attempt <= 3; attempt++ {
		expected, err := e.ReadConfigSnapshot()
		if err != nil {
			log.Printf("[heartbeat] cannot read config before run-state merge: %v", err)
			return
		}
		tasks := expected.Cfg.Tasks
		if !expected.exists {
			switch {
			case e.CfgDeleted || (e.cfgInitialized && e.cfgKnown):
				// Observe deletion in this CAS loop too. A run can finish before the
				// next scheduler Tick adopts external edits; relying only on Tick
				// would let that completion recreate a file the user just removed.
				e.Tasks = nil
				e.PendingTopics = make(map[string]PendingTopic)
				e.CfgDeleted = true
				e.RecordConfigSnapshotLocked(expected)
				return
			case !e.cfgInitialized:
				// Only an engine that has never observed disk may bootstrap from an
				// in-memory list. Once a config existed, deletion is authoritative.
				tasks = append([]HeartbeatTask(nil), e.Tasks...)
			}
		}
		MergeRunUpdates(tasks, updates, e.topicDeleted)
		if err := e.writeTasks(tasks, expected, true, "run"); err != nil {
			if errors.Is(err, ErrHeartbeatConfigConflict) {
				// Task 941: an optimistic-lock steal used to retry silently —
				// seven consecutive steals during the 20261017 write storm left
				// no trace in the log. Every conflict retry is now visible.
				slog.Warn("heartbeat run-state merge: config changed concurrently, retrying",
					"attempt", attempt, "tasks", heartbeatUpdateIDs(updates))
				continue
			}
			log.Printf("[heartbeat] run-state merge failed: %v", err)
			return
		}
		latest, err := e.ReadConfigSnapshot()
		if err != nil {
			log.Printf("[heartbeat] reload after run-state merge: %v", err)
			return
		}
		e.RecordConfigSnapshotLocked(latest)
		e.Tasks = tasks
		e.prunePendingTopicsLocked(tasks)
		return
	}
	slog.Warn("heartbeat run-state merge lost repeated config races; next Tick will retry",
		"tasks", heartbeatUpdateIDs(updates))
}

func MergeRunUpdates(tasks []HeartbeatTask, updates map[string]HeartbeatTask, topicDeleted func(string) bool) {
	for i := range tasks {
		update, ok := updates[tasks[i].ID]
		if !ok {
			continue
		}
		// Run state is monotonic. A runtime that lost the cross-process lease may
		// merge a stale snapshot later, but must not roll back the owner's timestamp
		// or fresh-conversation topic.
		newerRun := update.LastRunAt > tasks[i].LastRunAt
		// tl1851: a fixed binding the user re-bound from the panel mid-run must
		// not be rolled back by this run's write-back (the run captured the OLD
		// binding at start). On a non-fresh task a differing disk binding is
		// either that deliberate re-bind — disk wins — or a tombstoned dead
		// binding this run just recreated (tl1363b self-heal), which must pass
		// through. Fresh-conversation tasks advance their topic every run, so
		// their updates always win as before.
		reboundOnDisk := tasks[i].TopicID != "" && tasks[i].TopicID != update.TopicID &&
			!FreshConversationMode(tasks[i]) && !(topicDeleted != nil && topicDeleted(tasks[i].TopicID))
		if update.TopicID != "" && !reboundOnDisk && (tasks[i].TopicID == "" || newerRun) {
			tasks[i].TopicID = update.TopicID
		}
		if newerRun {
			tasks[i].LastRunAt = update.LastRunAt
		}
		if tasks[i].CreatedAt == 0 && update.CreatedAt != 0 {
			tasks[i].CreatedAt = update.CreatedAt
		}
		// Merge run history: the on-disk list may be a stale snapshot (external
		// edits or a Tick that raced), so union by execution timestamp and keep
		// the most recent MaxRunHistory entries.
		if len(update.RunHistory) > 0 {
			tasks[i].RunHistory = mergeRunHistory(tasks[i].RunHistory, update.RunHistory)
		}
		// Task 327: the run budget is engine-owned run state. Publishing only
		// timestamps would silently resurrect a task the runtime just disabled
		// for spending maxRuns — the next Tick would see it enabled again while
		// the counter still read "spent". Take the higher counter so a stale
		// snapshot cannot hand out extra runs, and honor the runtime's terminal
		// disable against the disk's (authoritative) budget.
		if update.RunsUsed > tasks[i].RunsUsed {
			tasks[i].RunsUsed = update.RunsUsed
		}
		if tasks[i].MaxRuns > 0 && update.RunsUsed >= tasks[i].MaxRuns && !update.Enabled {
			tasks[i].Enabled = false
		}
		// IdleStreak is engine-owned run state: without this merge the streak
		// would reset to whatever the (possibly stale) disk snapshot carried,
		// so task 244 B1's idle-terminate could never count consecutive idle
		// runs. The update is rebuilt from the freshest config on every
		// trigger, so it is the authoritative value.
		tasks[i].IdleStreak = update.IdleStreak
	}
}

// mergeRunHistory unions two run-history lists by execution timestamp (At),
// dedupes, sorts oldest-first and keeps the newest MaxRunHistory entries. Used
// by both the update-merge and the disk-protection paths below.
func mergeRunHistory(base, extra []HeartbeatRun) []HeartbeatRun {
	merged := append([]HeartbeatRun(nil), base...)
	seen := make(map[int64]bool, len(merged))
	for _, r := range merged {
		seen[r.At] = true
	}
	for _, r := range extra {
		if !seen[r.At] {
			merged = append(merged, r)
		}
	}
	sort.Slice(merged, func(a, b int) bool { return merged[a].At < merged[b].At })
	if len(merged) > MaxRunHistory {
		merged = merged[len(merged)-MaxRunHistory:]
	}
	return merged
}

// MergeDiskRunHistory protects engine-owned execution state during a
// frontend full-list save. LastRunAt must not roll back and run history is
// unioned by timestamp so both snapshots survive.
//
// tl1851: TopicID is no longer forced back to the disk value. Both callers
// (ReplaceTasks / ReplaceConfig) run their revision/digest conflict gate BEFORE
// this merge, so a save that reaches this point carries a snapshot as fresh as
// the disk — any TopicID difference is therefore the user's deliberate re-bind
// from the panel picker, not stale run state, and it must persist. The gate
// keeps protecting against genuinely stale snapshots (they are rejected with
// ErrHeartbeatConfigConflict before the merge runs); LastRunAt / RunsUsed /
// RunHistory stay engine-owned here because a fresh snapshot can still lag a
// just-finished in-process run (the engine merges those after the panel load).
func MergeDiskRunHistory(submitted, disk []HeartbeatTask) []HeartbeatTask {
	if len(disk) == 0 {
		return submitted
	}
	diskByID := make(map[string]HeartbeatTask, len(disk))
	for _, d := range disk {
		diskByID[d.ID] = d
	}
	out := make([]HeartbeatTask, len(submitted))
	copy(out, submitted)
	for i := range out {
		diskTask, ok := diskByID[out[i].ID]
		if !ok {
			continue
		}
		out[i].LastRunAt = diskTask.LastRunAt
		// Task 327: runsUsed is engine-owned like LastRunAt — a stale panel
		// snapshot must not roll the counter back and grant extra runs. The one
		// legitimate reset (re-enable) is applied afterwards in writeTasks.
		if diskTask.RunsUsed > out[i].RunsUsed {
			out[i].RunsUsed = diskTask.RunsUsed
		}
		// Always union by At: once history reaches MaxRunHistory, a new disk run
		// replaces the oldest entry without changing length, so length comparison
		// would incorrectly drop the engine's new run.
		out[i].RunHistory = mergeRunHistory(out[i].RunHistory, diskTask.RunHistory)
	}
	return out
}
