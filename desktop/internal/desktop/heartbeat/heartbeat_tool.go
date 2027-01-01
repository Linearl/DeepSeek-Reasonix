package heartbeat

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"reasonix/internal/heartbeatcfg"
	"reasonix/internal/tool/builtin"
)

// Agent-facing heartbeat management (task 201): adapt the desktop engine to
// the builtin.HeartbeatManager seam so the agent tools list / upsert / toggle
// tasks through the engine's own parsers and CAS save path. The engine stays
// the single source of truth for the field contract — nothing here re-parses
// a config file or duplicates an interval grammar.

// NewManagerAdapter is called once during App startup, after the
// engine exists.
func NewManagerAdapter(e *HeartbeatEngine) builtin.HeartbeatManager {
	return managerAdapter{engine: e}
}

type managerAdapter struct {
	engine *HeartbeatEngine
}

func (a managerAdapter) ListTasks() (builtin.HeartbeatListView, error) {
	e := a.engine
	e.Mu.Lock()
	defer e.Mu.Unlock()
	// Read straight from disk so the agent sees external edits immediately,
	// exactly like the panel does on reload.
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil {
		return builtin.HeartbeatListView{}, err
	}
	// tl1725: the agent list is a load path too — surface hand-edit repairs the
	// same way the panel reload does (banner payload + throttled WARN). The
	// view below then shows the repaired rows (e.g. NextRunHint "disabled"
	// instead of "invalid-interval" on an enabled-but-broken task).
	e.NoteSanitizedConfigLocked(snapshot)
	e.RecordConfigSnapshotLocked(snapshot)
	e.Tasks = snapshot.Cfg.Tasks
	e.prunePendingTopicsLocked(e.Tasks)
	view := builtin.HeartbeatListView{Revision: snapshot.Cfg.Revision, ETag: snapshot.view().ETag, Tasks: make([]builtin.HeartbeatTaskView, 0, len(snapshot.Cfg.Tasks))}
	now := time.Now()
	for _, t := range snapshot.Cfg.Tasks {
		view.Tasks = append(view.Tasks, heartbeatTaskToView(t, now))
	}
	return view, nil
}

func heartbeatTaskToView(t HeartbeatTask, now time.Time) builtin.HeartbeatTaskView {
	next, hint := NextRunAt(t, now)
	runCount := 0
	var lastStatus, lastReason string
	for _, run := range t.RunHistory {
		if run.Status != skippedPrecheck {
			runCount++
		} else if run.At == t.LastRunAt {
			lastStatus, lastReason = run.Status, run.Reason
		}
	}
	return builtin.HeartbeatTaskView{
		ID:                     t.ID,
		Title:                  t.Title,
		Prompt:                 t.Prompt,
		Interval:               t.Interval,
		Precheck:               t.Precheck,
		MissedRunGraceMinutes:  t.MissedRunGraceMinutes,
		Enabled:                t.Enabled,
		Scope:                  t.Scope,
		WorkspaceRoot:          t.WorkspaceRoot,
		ApprovalMode:           t.ApprovalMode,
		TimeWindowStart:        t.TimeWindowStart,
		TimeWindowEnd:          t.TimeWindowEnd,
		NotifyChannels:         t.NotifyChannels,
		NewConversationEachRun: t.NewConversationEachRun,
		ReuseSession:           t.ReuseSession,
		Provider:               t.Provider,
		Model:                  t.Model,
		GoalMode:               t.GoalMode,
		GoalText:               t.GoalText,
		TopicID:                t.TopicID,
		LastRunAt:              t.LastRunAt,
		LastRunStatus:          lastStatus,
		LastRunReason:          lastReason,
		CreatedAt:              t.CreatedAt,
		RunCount:               runCount,
		// Task 327: maxRuns is writable budget, runsUsed is engine-owned read
		// only (k of the panel's k/N badge).
		MaxRuns:  t.MaxRuns,
		RunsUsed: t.RunsUsed,
		// tl2172: the tool face sees the same priority the panel does — the
		// field contract stays single-sourced on the engine struct.
		Priority:    t.Priority,
		NextRunAt:   UnixMilliOrZero(next),
		NextRunHint: hint,
	}
}

func (a managerAdapter) UpsertTask(req builtin.HeartbeatUpsertRequest) (builtin.HeartbeatUpsertResult, error) {
	e := a.engine
	e.Mu.Lock()
	defer e.Mu.Unlock()
	expected, err := e.ReadConfigSnapshot()
	if err != nil {
		return builtin.HeartbeatUpsertResult{}, err
	}
	if expected.Cfg.Revision != req.ExpectedRevision {
		return builtin.HeartbeatUpsertResult{}, RevisionConflict(expected.Cfg.Revision)
	}
	tasks := append([]HeartbeatTask(nil), expected.Cfg.Tasks...)
	patch := req.Patch
	now := time.Now()
	var edited HeartbeatTask
	created := false
	if strings.TrimSpace(patch.ID) == "" {
		if msg := MissingRequired(patch, "title", "prompt", "interval"); msg != "" {
			return builtin.HeartbeatUpsertResult{}, errors.New(msg)
		}
		created = true
		edited = HeartbeatTask{
			ID:        GenerateTaskID(),
			Title:     patch.Title,
			Prompt:    patch.Prompt,
			Interval:  patch.Interval,
			Enabled:   false, // tl2447: create paused unless the caller explicitly opts in.
			CreatedAt: now.UnixMilli(),
		}
		if err := ApplyPatch(&edited, patch); err != nil {
			return builtin.HeartbeatUpsertResult{}, err
		}
		// tl 1059: an explicit conversation binding on CREATE. The binding is
		// validated here (not in ApplyPatch) so the create-vs-update
		// distinction stays visible in one place: ResolveHeartbeatTopic uses a
		// pre-bound TopicID on the very first run in both resume and legacy
		// modes ("explicit binding beats first-run binding"), while
		// newConversationEachRun contradicts a fixed binding by definition.
		if strings.TrimSpace(patch.TopicID) != "" {
			if edited.NewConversationEachRun {
				return builtin.HeartbeatUpsertResult{}, fmt.Errorf("field \"topicId\": cannot be combined with newConversationEachRun — per-run-fresh conversations have no fixed binding; drop one of the two")
			}
			if !e.topicBindingTargetExists(strings.TrimSpace(patch.TopicID)) {
				return builtin.HeartbeatUpsertResult{}, fmt.Errorf("field \"topicId\": %q does not match any known conversation — pick the id from the session directory (heartbeat_task_list shows each task's bound topicId; the panel's session picker lists the rest)", patch.TopicID)
			}
			edited.TopicID = strings.TrimSpace(patch.TopicID)
		}
		tasks = append(tasks, edited)
	} else {
		// tl 1059: the agent update path refuses topicId edits outright. Since
		// tl1851 the PANEL can re-bind (the revision gate + the run-write-back
		// guard in MergeRunUpdates make that safe), but the agent
		// surface has no picker and no fresh-directory view, so it still hands
		// the user the panel path instead of a blind swap.
		if set := patch.Provided; set != nil && set["topicId"] {
			return builtin.HeartbeatUpsertResult{}, fmt.Errorf("field \"topicId\": cannot be changed by an agent update — re-bind from the automation panel's session picker, or create the task with topicId to bind it, or delete and recreate the task with the new binding")
		}
		idx := -1
		for i := range tasks {
			if tasks[i].ID == patch.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return builtin.HeartbeatUpsertResult{}, fmt.Errorf("task id %q does not exist — call heartbeat_task_list for current ids; refusing to create a task with a hand-picked id (omit id to create)", patch.ID)
		}
		edited = tasks[idx]
		if err := ApplyPatch(&edited, patch); err != nil {
			return builtin.HeartbeatUpsertResult{}, err
		}
		tasks[idx] = edited
	}
	if err := ValidateTaskEdit(edited); err != nil {
		return builtin.HeartbeatUpsertResult{}, err
	}
	// A task that stopped being goal-driven must not leave its goal running
	// (same invariant as ReplaceTasks, #31).
	var clearedGoal string
	if prev := TaskByID(expected.Cfg.Tasks, edited.ID); prev != nil && prev.GoalMode && !edited.GoalMode {
		clearedGoal = prev.TopicID
	}
	if err := e.writeTasks(tasks, expected, true, "agent-upsert"); err != nil {
		if errors.Is(err, ErrHeartbeatConfigConflict) {
			return builtin.HeartbeatUpsertResult{}, RevisionConflict(expected.Cfg.Revision)
		}
		return builtin.HeartbeatUpsertResult{}, err
	}
	latest, err := e.ReadConfigSnapshot()
	if err != nil {
		return builtin.HeartbeatUpsertResult{}, err
	}
	e.RecordConfigSnapshotLocked(latest)
	e.Tasks = latest.Cfg.Tasks
	e.prunePendingTopicsLocked(e.Tasks)
	if clearedGoal != "" && e.host != nil {
		e.host.ClearGoalForTopic(clearedGoal)
	}
	next, hint := NextRunAt(edited, now)
	kind, parsed, _ := ClassifyInterval(edited.Interval) // already validated above
	return builtin.HeartbeatUpsertResult{
		TaskID:         edited.ID,
		Title:          edited.Title,
		Interval:       edited.Interval,
		Enabled:        edited.Enabled,
		CreatedAt:      edited.CreatedAt,
		Created:        created,
		Revision:       latest.Cfg.Revision,
		ParsedInterval: parsed,
		IntervalKind:   kind,
		NextRunAt:      UnixMilliOrZero(next),
		NextRunHint:    hint,
	}, nil
}

func (a managerAdapter) SetEnabled(req builtin.HeartbeatSetEnabledRequest) (builtin.HeartbeatSetEnabledResult, error) {
	a.engine.Mu.Lock()
	result, taskTitle, err := a.engine.setEnabledLocked(req)
	a.engine.Mu.Unlock()
	if err != nil {
		return result, err
	}
	// tl1305 ④: a DISABLE answers "how much history am I leaving behind" —
	// counted OUTSIDE e.Mu because it walks session directories on disk (the
	// scan is a magnitude hint; a run landing mid-count simply means the number
	// is the pre-run snapshot). Enabling carries no count. app is nil on
	// hand-seeded test engines — the count is a hint, never worth a panic.
	if !req.Enabled && a.engine.host != nil {
		result.HistoricSessions = a.engine.host.CountHistorySessions(taskTitle)
	}
	return result, nil
}

// setEnabledLocked is SetEnabled's critical section: CAS-check, flip, persist,
// re-read — everything that must hold e.Mu. The task title travels back out so
// the caller can run the on-disk history scan after releasing the lock.
func (e *HeartbeatEngine) setEnabledLocked(req builtin.HeartbeatSetEnabledRequest) (builtin.HeartbeatSetEnabledResult, string, error) {
	expected, err := e.ReadConfigSnapshot()
	if err != nil {
		return builtin.HeartbeatSetEnabledResult{}, "", err
	}
	if expected.Cfg.Revision != req.ExpectedRevision {
		return builtin.HeartbeatSetEnabledResult{}, "", RevisionConflict(expected.Cfg.Revision)
	}
	tasks := append([]HeartbeatTask(nil), expected.Cfg.Tasks...)
	idx := -1
	for i := range tasks {
		if tasks[i].ID == req.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return builtin.HeartbeatSetEnabledResult{}, "", fmt.Errorf("task id %q does not exist — call heartbeat_task_list for current ids", req.ID)
	}
	tasks[idx].Enabled = req.Enabled
	if req.Enabled {
		if err := ValidateTaskEdit(tasks[idx]); err != nil {
			return builtin.HeartbeatSetEnabledResult{}, "", err
		}
	}
	if err := e.writeTasks(tasks, expected, true, "agent-set-enabled"); err != nil {
		if errors.Is(err, ErrHeartbeatConfigConflict) {
			return builtin.HeartbeatSetEnabledResult{}, "", RevisionConflict(expected.Cfg.Revision)
		}
		return builtin.HeartbeatSetEnabledResult{}, "", err
	}
	latest, err := e.ReadConfigSnapshot()
	if err != nil {
		return builtin.HeartbeatSetEnabledResult{}, "", err
	}
	e.RecordConfigSnapshotLocked(latest)
	e.Tasks = latest.Cfg.Tasks
	e.prunePendingTopicsLocked(e.Tasks)
	next, hint := NextRunAt(tasks[idx], time.Now())
	return builtin.HeartbeatSetEnabledResult{
		TaskID:      tasks[idx].ID,
		CreatedAt:   tasks[idx].CreatedAt,
		Enabled:     tasks[idx].Enabled,
		Revision:    latest.Cfg.Revision,
		NextRunAt:   UnixMilliOrZero(next),
		NextRunHint: hint,
	}, tasks[idx].Title, nil
}

func RevisionConflict(current uint64) error {
	return fmt.Errorf("%w (expected revision %d stale; current revision is %d) — call heartbeat_task_list again, re-apply your edit on top of the fresh list, and retry with the new expected_revision; do not blind-retry", ErrHeartbeatConfigConflict, current-1, current)
}

// topicBindingTargetExists resolves the injected topicExists gate (tl 1059).
// Nil gate = trusted binding: tests and hand-seeded engines skip the check,
// exactly like a hand-edited config's topicId is trusted today.
func (e *HeartbeatEngine) topicBindingTargetExists(topicID string) bool {
	return e.TopicExists == nil || e.TopicExists(topicID)
}

// ValidateTopicBindings checks the explicit topicId bindings (tl 1059)
// the caller introduced on NEW tasks — ids absent from the on-disk list — and,
// since tl1851, CHANGED bindings on existing rows (the panel's re-bind picker).
// An existing row whose submitted binding equals the disk binding is untouched
// and skips validation; a different (or cleared) binding is the user's
// deliberate re-bind, validated exactly like a create: the target must resolve,
// and it cannot be combined with per-run-fresh mode. Shared by the panel save
// (ReplaceTasks / ReplaceConfig) and the agent upsert adapter's create branch;
// the agent update path keeps refusing topicId edits outright.
func (e *HeartbeatEngine) ValidateTopicBindings(submitted, disk []HeartbeatTask) error {
	if len(submitted) == 0 {
		return nil
	}
	diskByID := make(map[string]HeartbeatTask, len(disk))
	for _, d := range disk {
		diskByID[d.ID] = d
	}
	for _, t := range submitted {
		binding := strings.TrimSpace(t.TopicID)
		if diskTask, exists := diskByID[t.ID]; exists {
			if strings.TrimSpace(diskTask.TopicID) == binding {
				continue // unchanged binding: disk-owned run state, untouched
			}
			// tl1851 deliberate re-bind (or unbind): fall through to the same
			// checks a create faces.
		}
		if binding == "" {
			continue // no explicit binding: first-run self-binding, unchanged
		}
		if t.NewConversationEachRun {
			return fmt.Errorf("task %q: topicId cannot be combined with newConversationEachRun — per-run-fresh conversations have no fixed binding; drop one of the two", t.Title)
		}
		if !e.topicBindingTargetExists(binding) {
			return fmt.Errorf("task %q: topicId %q does not match any known conversation — bind an existing conversation from the session picker", t.Title, binding)
		}
	}
	return nil
}

// MissingRequired names every required-for-create field the caller
// omitted, so one round trip reports all gaps.
func MissingRequired(patch builtin.HeartbeatTaskPatch, fields ...string) string {
	var missing []string
	for _, f := range fields {
		switch f {
		case "title":
			if strings.TrimSpace(patch.Title) == "" {
				missing = append(missing, f)
			}
		case "prompt":
			if strings.TrimSpace(patch.Prompt) == "" {
				missing = append(missing, f)
			}
		case "interval":
			if strings.TrimSpace(patch.Interval) == "" {
				missing = append(missing, f)
			}
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf("new task requires field(s) %s", strings.Join(missing, ", "))
}

// ApplyPatch merges the provided fields onto task. Merge semantics:
// absent keys keep the current value; a present empty string clears a string
// field. Provided keys were already validated by the tool layer.
func ApplyPatch(t *HeartbeatTask, patch builtin.HeartbeatTaskPatch) error {
	provided := patch.Provided
	set := func(key string) bool { return provided != nil && provided[key] }
	if set("title") {
		t.Title = patch.Title
	}
	if set("prompt") {
		t.Prompt = patch.Prompt
	}
	if set("interval") {
		t.Interval = patch.Interval
	}
	if set("precheck") {
		t.Precheck = patch.Precheck
	}
	if patch.MissedRunGraceMinutes != nil {
		t.MissedRunGraceMinutes = *patch.MissedRunGraceMinutes
	}
	if patch.Enabled != nil {
		t.Enabled = *patch.Enabled
	}
	if set("scope") {
		t.Scope = patch.Scope
	}
	if set("workspaceRoot") {
		t.WorkspaceRoot = patch.WorkspaceRoot
	}
	if set("approvalMode") {
		t.ApprovalMode = patch.ApprovalMode
	}
	if set("timeWindowStart") {
		t.TimeWindowStart = patch.TimeWindowStart
	}
	if set("timeWindowEnd") {
		t.TimeWindowEnd = patch.TimeWindowEnd
	}
	if patch.NotifyChannels != nil {
		t.NotifyChannels = patch.NotifyChannels
	}
	if patch.NewConversationEachRun != nil {
		t.NewConversationEachRun = *patch.NewConversationEachRun
	}
	if patch.ReuseSession != nil {
		t.ReuseSession = *patch.ReuseSession
	}
	if patch.MaxRuns != nil {
		t.MaxRuns = *patch.MaxRuns
	}
	if set("priority") {
		t.Priority = patch.Priority
	}
	if set("provider") {
		t.Provider = patch.Provider
	}
	if set("model") {
		t.Model = patch.Model
	}
	if patch.GoalMode != nil {
		t.GoalMode = *patch.GoalMode
	}
	if set("goalText") {
		t.GoalText = patch.GoalText
	}
	return nil
}

// ValidateTaskEdit rejects an invalid task with the offending field
// named. The scheduler would otherwise silently skip the task (its due check
// treats an unparsable interval as never due), which is exactly the failure
// mode task 201 removes.
func ValidateTaskEdit(t HeartbeatTask) error {
	if strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("field \"id\": must not be empty")
	}
	if strings.TrimSpace(t.Title) == "" {
		return fmt.Errorf("field \"title\": must not be empty")
	}
	if strings.TrimSpace(t.Prompt) == "" {
		return fmt.Errorf("field \"prompt\": must not be empty")
	}
	if _, _, err := ClassifyInterval(t.Interval); err != nil {
		return err
	}
	if err := heartbeatcfg.ValidatePrecheck(t.Precheck); err != nil {
		return err
	}
	if err := heartbeatcfg.ValidateGrace(t.Interval, t.MissedRunGraceMinutes); err != nil {
		return err
	}
	switch t.Scope {
	case "", "global", "project":
	default:
		return fmt.Errorf("field \"scope\": %q is invalid; use \"\" or \"global\" for the global workspace, \"project\" for a project-root task", t.Scope)
	}
	if t.Scope == "project" && strings.TrimSpace(t.WorkspaceRoot) == "" {
		return fmt.Errorf("field \"workspaceRoot\": required when scope=\"project\"")
	}
	switch strings.ToLower(strings.TrimSpace(t.ApprovalMode)) {
	case "", "ask", "auto", "yolo":
	default:
		return fmt.Errorf("field \"approvalMode\": %q is invalid; use \"ask\", \"auto\", or \"yolo\" (empty defaults to \"yolo\")", t.ApprovalMode)
	}
	if t.TimeWindowStart != "" {
		if _, _, ok := ParseClock(t.TimeWindowStart); !ok {
			return fmt.Errorf("field \"timeWindowStart\": %q is not a valid HH:MM time", t.TimeWindowStart)
		}
	}
	if t.TimeWindowEnd != "" {
		if _, _, ok := ParseClock(t.TimeWindowEnd); !ok {
			return fmt.Errorf("field \"timeWindowEnd\": %q is not a valid HH:MM time", t.TimeWindowEnd)
		}
	}
	if t.MaxRuns < 0 {
		// Task 327: 0 means unlimited, negative means nothing — reject instead
		// of normalizing, so a typo cannot silently remove the ceiling.
		return fmt.Errorf("field \"maxRuns\": %d is invalid; use 0 (unlimited, the default), 1 for a single run, or a positive N", t.MaxRuns)
	}
	// tl2172: same reject-don't-normalize contract as approvalMode. Empty is
	// valid (read side resolves it to the P2 default), anything outside
	// "P0".."P3" is refused so no dirty label ever reaches the file.
	if !isValidPriority(t.Priority) {
		return fmt.Errorf("field \"priority\": %q is invalid; use \"P0\", \"P1\", \"P2\", \"P3\", or \"\" (empty defaults to P2)", t.Priority)
	}
	return nil
}

// ValidatePanelSave is the panel-save face of the agent tools' field
// contract (tl1725): a full-table save re-validates every ENABLED task with the
// same ValidateTaskEdit the upsert tool enforces, so the panel can no
// longer persist an enabled task the scheduler would silently never run — the
// write-side half of closing the 20261028 invalid-interval incident.
//
// Disabled rows are skipped on purpose: they have no scheduling behavior, and
// the load-time sanitize (SanitizeTasks) may have just disabled
// damaged rows — letting the next panel save write that honest state back to
// disk is exactly how the repair reaches the file. Enabling such a row re-runs
// this gate because the row is then enabled.
func ValidatePanelSave(tasks []HeartbeatTask) error {
	for i := range tasks {
		if !tasks[i].Enabled {
			continue
		}
		if err := ValidateTaskEdit(tasks[i]); err != nil {
			return fmt.Errorf("task %q (%s): %w", tasks[i].ID, tasks[i].Title, err)
		}
	}
	return nil
}

// ClassifyInterval identifies which of the engine's three interval
// grammars applies and returns a parsed receipt. The grammars are tried in
// the engine's own precedence order (cron, named schedule, duration), so the
// classification matches how TaskDueAt will actually schedule it.
func ClassifyInterval(interval string) (kind, parsed string, err error) {
	s := strings.TrimSpace(interval)
	if s == "" {
		return "", "", fmt.Errorf("field \"interval\": must not be empty")
	}
	if IsCronExpr(s) {
		return "cron", s, nil
	}
	if sched, ok := ParseSchedule(s); ok {
		return sched.kind, s, nil
	}
	if idx := strings.Index(s, "|"); idx >= 0 {
		// "fallback|named" forms fall back to a duration; parse the fallback
		// part so an unusable fallback fails here instead of silently skipping.
		s = s[:idx]
	}
	d, perr := ParseInterval(s)
	if perr != nil || d <= 0 {
		return "", "", fmt.Errorf("field \"interval\": %q is not a valid interval; use a duration like \"30m\"/\"24h\", a 5-field cron expression like \"0 9 * * 1-5\", or a named schedule like \"168h|weekly:fri@18:00\"", interval)
	}
	return "duration", d.String(), nil
}

// GenerateTaskID mirrors the panel's random-id generator
// (App.HeartbeatGenerateID) so agent-created ids are indistinguishable.
func GenerateTaskID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 12)
	for i := range b {
		b[i] = chars[rand.Intn(len(chars))]
	}
	return string(b)
}

// ── Next-run projection ─────────────────────────────────────────────────────

// NextRunAt projects when the task will fire next, using the same
// grammar precedence as TaskDueAt (cron, named schedule, duration)
// plus the time-window adjustment. This is a display projection for the agent
// tools, not the scheduling source of truth; the scheduler keeps firing on
// TaskDueAt.
func NextRunAt(t HeartbeatTask, now time.Time) (time.Time, string) {
	// Task 327: an enabled-but-spent budget (only reachable through a hand edit
	// of the JSON, since every in-app re-enable resets the counter) never fires
	// again until the budget is reset, so it must not project a next run.
	if BudgetExhausted(t) {
		return time.Time{}, "budget-exhausted"
	}
	if !t.Enabled {
		return time.Time{}, "disabled"
	}
	kind, _, err := ClassifyInterval(t.Interval)
	if err != nil {
		return time.Time{}, "invalid-interval"
	}
	var next time.Time
	switch kind {
	case "cron":
		if t.MissedRunGraceMinutes > 0 && TaskDueAt(t, now) {
			return now, "due-now"
		}
		next = nextHeartbeatCronAt(t.Interval, now)
	case "duration":
		next = nextHeartbeatDurationAt(t, now)
	default:
		// Named schedules (daily/weekly/biweekly/monthly/yearly).
		next = nextHeartbeatScheduleAt(t, now, kind)
	}
	if next.IsZero() {
		return time.Time{}, "invalid-interval"
	}
	next = advanceIntoHeartbeatWindow(t, next, now)
	if !next.After(now) {
		if now.Sub(next) < 2*time.Minute {
			return now, "due-now"
		}
		return now, "overdue"
	}
	return next, ""
}

// nextHeartbeatCronAt scans minute-by-minute (the cron grammar's resolution)
// for the next matching minute within the following 8 days; a valid cron
// always matches within a week.
func nextHeartbeatCronAt(expr string, now time.Time) time.Time {
	candidate := now.Truncate(time.Minute).Add(time.Minute)
	limit := candidate.AddDate(0, 0, 8)
	for candidate.Before(limit) {
		if CronDue(expr, candidate) {
			return candidate
		}
		candidate = candidate.Add(time.Minute)
	}
	return time.Time{}
}

func nextHeartbeatDurationAt(t HeartbeatTask, now time.Time) time.Time {
	d, err := ParseInterval(t.Interval)
	if err != nil || d <= 0 {
		return time.Time{}
	}
	base := t.LastRunAt
	if base == 0 {
		base = t.CreatedAt
	}
	if base == 0 {
		// Never ran and no anchor: the scheduler fires on the first Tick, so
		// the honest projection is "now".
		return now
	}
	return time.UnixMilli(base).Add(d)
}

// nextHeartbeatScheduleAt mirrors PreviousScheduleAt forwards: the
// next calendar occurrence of the named schedule at or after now.
func nextHeartbeatScheduleAt(t HeartbeatTask, now time.Time, kind string) time.Time {
	s, ok := ParseSchedule(t.Interval)
	if !ok || !s.hasRules {
		return time.Time{}
	}
	switch kind {
	case "daily":
		candidate := dateAt(now.Year(), now.Month(), now.Day(), s.hour, s.minute, now.Location())
		if !candidate.After(now) {
			candidate = candidate.AddDate(0, 0, 1)
		}
		return candidate
	case "weekly":
		return nextHeartbeatWeeklyAt(s, now, 7, time.Time{})
	case "biweekly":
		anchor := ScheduleAnchor(t, now)
		return nextHeartbeatWeeklyAt(s, now, 14, anchor)
	case "monthly":
		return nextHeartbeatMonthlyAt(s, now)
	case "yearly":
		return nextHeartbeatYearlyAt(s, now)
	}
	return time.Time{}
}

func nextHeartbeatWeeklyAt(s heartbeatSchedule, now time.Time, windowDays int, anchor time.Time) time.Time {
	var best time.Time
	for offset := windowDays; offset >= 0; offset-- {
		day := now.AddDate(0, 0, offset)
		for _, wd := range s.days {
			if day.Weekday() != wd {
				continue
			}
			candidate := dateAt(day.Year(), day.Month(), day.Day(), s.hour, s.minute, now.Location())
			if !candidate.After(now) {
				continue
			}
			if !anchor.IsZero() && WeeksBetween(WeekStart(anchor), WeekStart(candidate))%2 != 0 {
				continue
			}
			if best.IsZero() || candidate.Before(best) {
				best = candidate
			}
		}
	}
	return best
}

func nextHeartbeatMonthlyAt(s heartbeatSchedule, now time.Time) time.Time {
	candidate := monthlyCandidate(now.Year(), now.Month(), s.day, s.hour, s.minute, now.Location())
	if !candidate.After(now) {
		nextMonth := now.AddDate(0, 1, 0)
		candidate = monthlyCandidate(nextMonth.Year(), nextMonth.Month(), s.day, s.hour, s.minute, now.Location())
	}
	return candidate
}

func nextHeartbeatYearlyAt(s heartbeatSchedule, now time.Time) time.Time {
	month := time.Month(s.month)
	candidate := monthlyCandidate(now.Year(), month, s.day, s.hour, s.minute, now.Location())
	if !candidate.After(now) {
		candidate = monthlyCandidate(now.Year()+1, month, s.day, s.hour, s.minute, now.Location())
	}
	return candidate
}

// advanceIntoHeartbeatWindow pushes a projection that falls outside the
// task's time window to the next window opening (start inclusive). An empty
// window changes nothing. If start is unset only end constrains; a projection
// past end rolls to the next day's midnight-anchored window, mirroring how
// WithinTimeWindow defers out-of-window ticks to a later Tick inside
// the window.
func advanceIntoHeartbeatWindow(t HeartbeatTask, candidate, now time.Time) time.Time {
	if t.TimeWindowStart == "" && t.TimeWindowEnd == "" {
		return candidate
	}
	startH, startM, startOK := ParseClock(t.TimeWindowStart)
	_, _, endOK := ParseClock(t.TimeWindowEnd)
	if !startOK && !endOK {
		return candidate
	}
	within := func(ts time.Time) bool {
		task := HeartbeatTask{TimeWindowStart: t.TimeWindowStart, TimeWindowEnd: t.TimeWindowEnd}
		return WithinTimeWindow(task, ts)
	}
	if within(candidate) {
		return candidate
	}
	if !startOK {
		// End-only window: next opening is the next midnight.
		midnight := dateAt(candidate.Year(), candidate.Month(), candidate.Day(), 0, 0, candidate.Location()).AddDate(0, 0, 1)
		if midnight.Before(candidate) {
			midnight = midnight.AddDate(0, 0, 1)
		}
		return midnight
	}
	open := dateAt(candidate.Year(), candidate.Month(), candidate.Day(), startH, startM, candidate.Location())
	if !open.After(candidate) {
		open = open.AddDate(0, 0, 1)
	}
	return open
}

// UnixMilliOrZero 是 main 包 session_heads.go 同名助手的包内副本（tl2009 批次B）：
// 三行纯函数，跨包引出不值一个共享 util 依赖；两份需同改（handoff 已登记）。
func UnixMilliOrZero(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMilli()
}
