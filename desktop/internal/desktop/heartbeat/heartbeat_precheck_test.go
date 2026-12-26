package heartbeat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/tool/builtin"
)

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
	if len(host.events) != 0 || got.TopicID != "" || got.RunsUsed != 0 || !got.Enabled ||
		got.LastRunAt != replayMs(replayAt(9, 3, 0)) || len(got.RunHistory) != 1 ||
		got.RunHistory[0].Status != "skipped_precheck" || got.RunHistory[0].Reason != "nonzero" ||
		heartbeatTaskToView(got, clock.Now()).RunCount != 0 {
		t.Fatalf("skip must survive reload without creating a topic, charging or retrying: %+v events=%v", got, host.events)
	}
	r.tickOnce(t, replayAt(9, 12, 0))
	got = r.finalTask("probe")
	if len(r.submitTimes("probe")) != 1 || got.RunsUsed != 1 || got.Enabled ||
		len(got.RunHistory) != 2 || got.RunHistory[1].Status != "" || got.RunHistory[1].TopicID == "" {
		t.Fatalf("the next slot must submit once and spend the budget: %+v", got)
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
