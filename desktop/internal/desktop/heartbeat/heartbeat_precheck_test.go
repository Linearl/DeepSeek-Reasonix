package heartbeat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/tool/builtin"
)

func TestHeartbeatGateSchemaReadAndSave(t *testing.T) {
	_, e := newTestAdapter(t)
	if err := os.MkdirAll(filepath.Dir(e.ConfigPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{
		`{"schemaVersion":5,"tasks":[{"precheck":"test -f tmp/ready"}]}`,
		`{"schemaVersion":5,"tasks":[{"interval":"0 9 * * *","missedRunGraceMinutes":1}]}`,
		`{"tasks":[{"precheck":"test -f tmp/ready"}]}`,
		`{"schemaVersion":6,"tasks":[{"precheck":null}]}`,
		`{"schemaVersion":6,"tasks":[{"missedRunGraceMinutes":null}]}`,
	} {
		if err := os.WriteFile(e.ConfigPath(), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ReadConfigSnapshot(); err == nil {
			t.Fatalf("invalid gate accepted: %s", data)
		}
		if err := e.SaveTasks(nil); err == nil {
			t.Fatalf("invalid config overwritten: %s", data)
		}
	}
	legacy := `{"schemaVersion":5,"tasks":[{"id":"old","interval":"0 9 * * *","precheck":"","missedRunGraceMinutes":0,"notifyChannels":null}]}`
	if err := os.WriteFile(e.ConfigPath(), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := e.ReadConfigSnapshot()
	if err != nil || snapshot.Cfg.SchemaVersion != 5 || len(snapshot.Cfg.Tasks) != 1 {
		t.Fatalf("legacy config rejected: %+v err=%v", snapshot.Cfg, err)
	}
	task := snapshot.Cfg.Tasks[0]
	for _, grace := range []int{1, 0} {
		task.MissedRunGraceMinutes = grace
		if err := e.SaveTasks([]HeartbeatTask{task}); err != nil {
			t.Fatal(err)
		}
		if got, err := e.ReadConfigSnapshot(); err != nil || got.Cfg.SchemaVersion != 6 {
			t.Fatalf("v6 must survive clearing the last condition: %+v err=%v", got.Cfg, err)
		}
	}
}

func TestHeartbeatCronGraceBounds(t *testing.T) {
	task := HeartbeatTask{Interval: "0 9 * * *", Enabled: true}
	if TaskDueAt(task, replayAt(9, 1, 0)) {
		t.Fatal("legacy cron must not catch up without an explicit grace")
	}
	task.MissedRunGraceMinutes = 5
	now := replayAt(9, 5, 59)
	if !TaskDueAt(task, now) || TaskDueAt(task, replayAt(9, 6, 0)) {
		t.Fatal("grace must include five additional minutes, and expire on minute six")
	}
	if next, hint := NextRunAt(task, now); !next.Equal(now) || hint != "due-now" {
		t.Fatalf("projection disagrees with cron grace: %v %q", next, hint)
	}
	task.CreatedAt = replayMs(replayAt(9, 2, 0))
	if TaskDueAt(task, now) {
		t.Fatal("must not catch up a slot before the task was created")
	}
	task.Interval = "*/2 9 * * *"
	if !TaskDueAt(task, now) {
		t.Fatal("latest eligible slot at 09:04 should be due")
	}
	task.LastRunAt = replayMs(replayAt(9, 4, 30))
	if TaskDueAt(task, now) {
		t.Fatal("a completed slot or an older backlog must not replay")
	}
}

func TestHeartbeatScheduledRechecksTimeAndBudget(t *testing.T) {
	clock := &replayClock{}
	host := newReplayHost(clock)
	host.setWait("slow", true, 2*time.Second)
	for _, name := range []string{"expired", "next", "spent"} {
		host.setWait(name, true, 0)
	}
	expired := HeartbeatTask{ID: "expired", Title: "expired", Prompt: "p", Enabled: true, Interval: "0 9 * * *", MissedRunGraceMinutes: 1}
	spent := HeartbeatTask{ID: "spent", Title: "spent", Prompt: "p", Enabled: true, Interval: "5m", MaxRuns: 1}
	r := newReplayEngine(t, clock, host, []HeartbeatTask{
		{ID: "slow", Title: "slow", Prompt: "p", Enabled: true, Interval: "5m"},
		expired,
		{ID: "next", Title: "next", Prompt: "p", Enabled: true, Interval: "2 9 * * *"},
		spent,
	})
	// Simulate another writer exhausting a still-enabled task after selection.
	tasks := r.engine.ListTasks()
	TaskByID(tasks, spent.ID).RunsUsed = 1
	if err := r.engine.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	start := replayAt(9, 1, 59)
	r.tickOnce(t, start)
	if len(r.submitTimes("slow")) != 1 || len(r.submitTimes("next")) != 1 || len(r.submitTimes("expired")) != 0 {
		t.Fatalf("serial tick used stale time: %v", host.events)
	}
	r.engine.ExecuteScheduledTask(expired, start)
	got := r.engine.ExecuteScheduledTask(spent, start)
	if len(r.submitTimes("expired")) != 0 || len(r.submitTimes("spent")) != 0 || !BudgetExhausted(got) || got.LastRunAt != 0 {
		t.Fatalf("stale selection bypassed the lease checks: %+v events=%v", got, host.events)
	}
}

func TestHeartbeatPrecheckSkipsOnceAndRecovers(t *testing.T) {
	clock := &replayClock{}
	host := newReplayHost(clock)
	host.setWait("probe", true, 0)
	task := HeartbeatTask{
		ID: "probe", Title: "probe", Prompt: "probe", Interval: "*/10 * * * *",
		Enabled: true, Precheck: "test -f tmp/ready", MissedRunGraceMinutes: 5, MaxRuns: 1,
	}
	r := newReplayEngine(t, clock, host, []HeartbeatTask{task})
	dir := filepath.Join(filepath.Dir(r.engine.ConfigPath()), "global-workspace", "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Missing marker at wake. A second tick and a stale runtime still share
	// the same attempted slot through the lease + on-disk revalidation.
	r.tickOnce(t, replayAt(9, 3, 0))
	if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.tickOnce(t, replayAt(9, 3, 30))
	r.engine.ExecuteScheduledTask(task, replayAt(9, 4, 0))
	snapshot, err := r.engine.ReadConfigSnapshot()
	if err != nil || len(snapshot.Cfg.Tasks) != 1 || snapshot.Cfg.SchemaVersion != 6 {
		t.Fatalf("expected one v6 task: %+v err=%v", snapshot.Cfg, err)
	}
	got := snapshot.Cfg.Tasks[0]
	view := heartbeatTaskToView(got, clock.Now())
	if len(host.events) != 0 || got.TopicID != "" || got.RunsUsed != 0 || !got.Enabled ||
		got.LastRunAt != replayMs(replayAt(9, 3, 0)) || len(got.RunHistory) != 1 ||
		got.RunHistory[0].Status != "skipped_precheck" || got.RunHistory[0].Reason != "nonzero" ||
		view.RunCount != 0 || view.LastRunStatus != "skipped_precheck" || view.LastRunReason != "nonzero" {
		t.Fatalf("skip must survive reload without creating a topic, charging or retrying: %+v events=%v", got, host.events)
	}
	r.tickOnce(t, replayAt(9, 12, 0))
	got = r.finalTask("probe")
	view = heartbeatTaskToView(got, clock.Now())
	if len(r.submitTimes("probe")) != 1 || got.RunsUsed != 1 || got.Enabled ||
		view.LastRunStatus != "" || view.LastRunReason != "" || view.RunCount != 1 ||
		len(got.RunHistory) != 2 || got.RunHistory[1].Status != "" || got.RunHistory[1].TopicID == "" {
		t.Fatalf("the next slot must submit once and spend the budget: %+v", got)
	}
}

func TestHeartbeatPrecheckBlockedAcrossMinute(t *testing.T) {
	clock := &replayClock{}
	host := newReplayHost(clock)
	task := HeartbeatTask{ID: "blocked", Title: "blocked", Prompt: "p", Interval: "* * * * *", Enabled: true, Precheck: "test -f tmp/ready", MaxRuns: 1}
	r := newReplayEngine(t, clock, host, []HeartbeatTask{task})
	oldOpen, oldTimeout, oldSlots := precheckOpenRoot, precheckTimeout, precheckSlots
	t.Cleanup(func() { precheckOpenRoot, precheckTimeout, precheckSlots = oldOpen, oldTimeout, oldSlots })
	precheckTimeout = 100 * time.Millisecond
	precheckSlots = make(chan struct{}, 1)
	start, next := replayAt(9, 0, 59), replayAt(9, 1, 0)
	entered, release := make(chan struct{}, 2), make(chan struct{})
	defer close(release)
	precheckOpenRoot = func(string) (*os.Root, error) {
		clock.advanceTo(next)
		entered <- struct{}{}
		<-release
		return nil, os.ErrNotExist
	}
	r.tickOnce(t, start)
	got := r.finalTask(task.Title)
	if len(entered) != 1 || len(host.events) != 0 || got.RunsUsed != 0 ||
		got.LastRunAt != start.UnixMilli() || !TaskDueAt(got, next) || len(got.RunHistory) != 1 ||
		got.RunHistory[0].At != start.UnixMilli() || got.RunHistory[0].Reason != "timeout" {
		t.Fatalf("blocked probe must only skip its starting minute: %+v events=%v", got, host.events)
	}
	if reason := r.engine.checkPrecondition(task.Precheck); reason != "timeout" || len(entered) != 1 || len(precheckSlots) != 1 {
		t.Fatalf("timed-out probe released its slot before the filesystem returned: %q probes=%d", reason, len(entered))
	}
}

func TestHeartbeatPrecheckTimeoutOnManualTrigger(t *testing.T) {
	clock := &replayClock{}
	host := newReplayHost(clock)
	host.setWait("manual", true, 0)
	r := newReplayEngine(t, clock, host, []HeartbeatTask{{
		ID: "manual", Title: "manual", Prompt: "p", Interval: "5m", Precheck: "test -f tmp/ready",
	}})
	old := precheckTimeout
	precheckTimeout = 0
	t.Cleanup(func() { precheckTimeout = old })
	r.engine.TriggerNow("manual")
	got := r.finalTask("manual")
	if len(host.events) != 0 || got.Enabled || len(got.RunHistory) != 1 ||
		got.RunHistory[0].Status != "skipped_precheck" || got.RunHistory[0].Reason != "timeout" {
		t.Fatalf("manual trigger ignored the deadline: %+v events=%v", got, host.events)
	}
}

func TestHeartbeatPrecheckEditContract(t *testing.T) {
	a, e := newTestAdapter(t)
	grace := 3
	patch := builtin.HeartbeatTaskPatch{
		Provided: map[string]bool{"title": true, "prompt": true, "interval": true, "precheck": true},
		Title:    "check", Prompt: "p", Interval: "0 9 * * *", Precheck: "test -f tmp/ready", MissedRunGraceMinutes: &grace,
	}
	created, err := a.UpsertTask(builtin.HeartbeatUpsertRequest{Patch: patch})
	if err != nil {
		t.Fatal(err)
	}
	view := mustList(t, a)
	if len(view.Tasks) != 1 || view.Tasks[0].Enabled || view.Tasks[0].Precheck != patch.Precheck || view.Tasks[0].MissedRunGraceMinutes != grace {
		t.Fatalf("upsert did not persist a paused task and its conditions: %+v", view)
	}
	bad := "test -f tmp/ready && echo unsafe"
	_, err = a.UpsertTask(builtin.HeartbeatUpsertRequest{
		ExpectedRevision: created.Revision,
		Patch:            builtin.HeartbeatTaskPatch{ID: created.TaskID, Provided: map[string]bool{"id": true, "precheck": true}, Precheck: bad},
	})
	if err == nil || !strings.Contains(err.Error(), "precheck") || mustList(t, a).Revision != created.Revision {
		t.Fatalf("agent surface accepted shell text or mutated the config: %v", err)
	}
	damaged := e.ListTasks()
	damaged[0].Enabled, damaged[0].Precheck = true, bad
	if err := ValidatePanelSave(damaged); err == nil {
		t.Fatal("panel accepted shell text")
	}
	repaired, notes := SanitizeTasks(damaged)
	if repaired[0].Enabled || len(notes) == 0 || e.checkPrecondition(bad) != "error" {
		t.Fatal("hand edits must fail closed, including on manual trigger")
	}
}
