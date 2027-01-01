package heartbeat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
)

func detailFixture(t *testing.T) (*HeartbeatEngine, TaskRef, []HeartbeatTask) {
	t.Helper()
	_, e := newTestAdapter(t)
	tasks := make([]HeartbeatTask, 100)
	for i := range tasks {
		tasks[i] = HeartbeatTask{
			ID: fmt.Sprintf("same-%02d", i), CreatedAt: int64(1000 + i), Title: "相同标题",
			Prompt: fmt.Sprintf("private sibling %02d", i), Interval: fmt.Sprintf("%dm", i+1),
		}
	}
	a := &tasks[43]
	a.Prompt, a.Interval = "整理周报", "168h|weekly:mon@09:00"
	a.LastRunAt, a.TopicID, a.IdleStreak, a.MaxRuns, a.RunsUsed = 1234, "original", 2, 4, 4
	a.RunHistory = []HeartbeatRun{{At: 1234, TopicID: "original", Idle: true}}
	a.NotifyChannels = boolPtr(true)
	if err := e.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	return e, TaskRef{ID: a.ID, CreatedAt: a.CreatedAt}, tasks
}

func getDetail(t *testing.T, e *HeartbeatEngine, ref TaskRef) TaskDetail {
	t.Helper()
	detail, err := e.TaskDetail(ref)
	if err != nil {
		t.Fatal(err)
	}
	assertOnlyTarget(t, ref, detail)
	return detail
}

func assertOnlyTarget(t *testing.T, ref TaskRef, detail TaskDetail) {
	t.Helper()
	data, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Task.ID != ref.ID || detail.Task.CreatedAt != ref.CreatedAt || detail.ETag == "" ||
		bytes.Contains(data, []byte("private sibling")) || bytes.Contains(data, []byte(`"tasks"`)) {
		t.Fatalf("single task response violated identity or isolation: %s", data)
	}
}

func configBytes(t *testing.T, e *HeartbeatEngine) []byte {
	t.Helper()
	data, err := os.ReadFile(e.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestConversationTaskDetailOnlyTarget(t *testing.T) {
	e, ref, tasks := detailFixture(t)
	before := configBytes(t, e)
	view := getDetail(t, e, ref)
	if !bytes.Equal(before, configBytes(t, e)) || len(e.Tasks) != 0 || view.ReadOnly || view.Task.Prompt != "整理周报" {
		t.Fatal("read changed engine state or selected a sibling")
	}
	update := func(changes map[string]any) {
		t.Helper()
		next, err := e.UpdateTask(TaskUpdate{Target: ref, Revision: view.Revision, ETag: view.ETag, Changes: changes})
		if err != nil {
			t.Fatal(err)
		}
		assertOnlyTarget(t, ref, next)
		if next.Revision != view.Revision+1 || next.ETag == view.ETag {
			t.Fatal("write did not advance exactly one revision and ETag")
		}
		view = next
	}
	update(map[string]any{"title": "新标题", "prompt": "新指令", "interval": "0 10 * * 1", "notifyChannels": false, "priority": "P0"})
	a := &tasks[43]
	a.Title, a.Prompt, a.Interval, a.NotifyChannels, a.Priority = "新标题", "新指令", "0 10 * * 1", boolPtr(false), "P0"
	if !reflect.DeepEqual(view.Task, *a) {
		t.Fatalf("lost fields: %+v", view.Task)
	}
	update(map[string]any{"enabled": true})
	a.Enabled, a.RunsUsed = true, 0
	if !reflect.DeepEqual(view.Task, *a) {
		t.Fatalf("re-enable budget/history: %+v", view.Task)
	}
	update(map[string]any{"enabled": false})
	a.Enabled = false
	reopened := getDetail(t, NewEngine(nil), ref)
	if !reflect.DeepEqual(view, reopened) || !reflect.DeepEqual(e.Tasks, tasks) || !reflect.DeepEqual(e.ReloadConfig().Tasks, tasks) {
		t.Fatal("reopen, scheduler, management page or one of 99 siblings diverged")
	}
	t.Logf("target %s, 99 unchanged siblings, revision 1 -> %d, runsUsed 4 -> %d, history %d", ref.ID, view.Revision, reopened.Task.RunsUsed, len(reopened.Task.RunHistory))
}

func TestConversationTaskDetailRejectsInvalidWrites(t *testing.T) {
	e, ref, _ := detailFixture(t)
	view := getDetail(t, e, ref)
	before := configBytes(t, e)
	for _, changes := range []map[string]any{
		nil, {}, {"title": ""}, {"prompt": "  "}, {"interval": "bad"}, {"maxRuns": -1}, {"priority": "P4"},
		{"id": "same-42"}, {"createdAt": 1}, {"runsUsed": 0}, {"lastRunAt": 0}, {"runHistory": []any{}},
		{"idleStreak": 0}, {"tasks": []any{}}, {"enabled": true, "prompt": "draft"}, {"enabled": nil},
		{"enabled": "yes"}, {"Title": "wrong case"}, {"approvalMode": "bad"}, {"timeWindowStart": "25:00"},
	} {
		result, err := e.UpdateTask(TaskUpdate{Target: ref, Revision: view.Revision, ETag: view.ETag, Changes: changes})
		if err == nil || result.Task.ID != "" {
			t.Fatalf("accepted invalid patch %v: %+v", changes, result)
		}
	}
	same, err := e.UpdateTask(TaskUpdate{Target: ref, Revision: view.Revision, ETag: view.ETag, Changes: map[string]any{"prompt": view.Task.Prompt}})
	if err != nil || same.Revision != view.Revision || !bytes.Equal(before, configBytes(t, e)) {
		t.Fatalf("noop or invalid edits wrote: %v", err)
	}
}

func TestConversationTaskDetailOldCardsAndCAS(t *testing.T) {
	e, ref, tasks := detailFixture(t)
	old := getDetail(t, e, ref)
	request := TaskUpdate{Target: ref, Revision: old.Revision, ETag: old.ETag, Changes: map[string]any{"prompt": "stale"}}
	checkRejected := func(want error) {
		t.Helper()
		before := configBytes(t, e)
		got, err := e.UpdateTask(request)
		if !errors.Is(err, want) || got.Task.ID != "" || !bytes.Equal(before, configBytes(t, e)) {
			t.Fatalf("rejected write = %+v, %v, want %v without data or mutation", got, err, want)
		}
	}
	request.Revision++
	checkRejected(ErrHeartbeatConfigConflict)
	request.Revision--
	external := bytes.Replace(configBytes(t, e), []byte("整理周报"), []byte("外部修改"), 1)
	if err := os.WriteFile(e.ConfigPath(), external, 0600); err != nil {
		t.Fatal(err)
	}
	checkRejected(ErrHeartbeatConfigConflict)
	renamed := getDetail(t, e, ref)
	if renamed.Task.Prompt != "外部修改" || renamed.Revision != old.Revision || renamed.ETag == old.ETag {
		t.Fatal("ETag-only edit not observed")
	}
	tasks[43].Title = "外部改名"
	if err := e.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	if getDetail(t, e, ref).Task.Title != "外部改名" {
		t.Fatal("old card failed to follow rename")
	}
	checkRejected(ErrHeartbeatConfigConflict)
	for _, invalid := range []TaskRef{{}, {ID: " ", CreatedAt: 1}, {ID: ref.ID}, {ID: ref.ID, CreatedAt: ref.CreatedAt + 1}} {
		if _, err := e.TaskDetail(invalid); !errors.Is(err, errTaskMissing) {
			t.Fatalf("invalid identity %+v: %v", invalid, err)
		}
	}
	tasks[43].ID = "replacement"
	if err := e.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TaskDetail(ref); !errors.Is(err, errTaskMissing) {
		t.Fatalf("same title replacement: %v", err)
	}
	checkRejected(errTaskMissing)
	tasks[43].ID = ref.ID
	tasks[43].CreatedAt++
	if err := e.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	checkRejected(errTaskMissing)
	tasks[43].CreatedAt = ref.CreatedAt
	tasks[42] = tasks[43]
	if err := e.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	checkRejected(errTaskMissing)
	if len(e.ReloadConfig().Tasks) != 100 {
		t.Fatal("stale card created or removed a task")
	}
}

func TestConversationTaskDetailUnavailable(t *testing.T) {
	e, ref, tasks := detailFixture(t)
	var absent *HeartbeatEngine
	if _, err := absent.TaskDetail(ref); !errors.Is(err, errTaskUnavailable) {
		t.Fatal(err)
	}
	if _, err := absent.UpdateTask(TaskUpdate{Target: ref}); !errors.Is(err, errTaskUnavailable) {
		t.Fatal(err)
	}
	tasks[9].Priority = "invalid"
	if err := e.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	before := configBytes(t, e)
	view := getDetail(t, e, ref)
	if !view.ReadOnly {
		t.Fatal("repairing a sibling would violate isolation")
	}
	_, err := e.UpdateTask(TaskUpdate{Target: ref, Revision: view.Revision, ETag: view.ETag, Changes: map[string]any{"enabled": true}})
	if !errors.Is(err, errTaskReadOnly) || !bytes.Equal(before, configBytes(t, e)) {
		t.Fatalf("read-only write: %v", err)
	}
	if err := os.WriteFile(e.ConfigPath(), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TaskDetail(ref); !errors.Is(err, errTaskUnavailable) {
		t.Fatalf("malformed config: %v", err)
	}
}

func TestConversationTaskBuiltinReceipts(t *testing.T) {
	adapter, e := newTestAdapter(t)
	builtin.SetHeartbeatManager(adapter)
	t.Cleanup(func() { builtin.SetHeartbeatManager(nil) })
	execute := func(id, name, args string) *provider.HeartbeatReceipt {
		t.Helper()
		target, ok := tool.LookupBuiltin(name)
		if !ok {
			t.Fatal("missing registered builtin", name)
		}
		ctx, receipt := builtin.WithHeartbeatReceipt(context.Background(), provider.ToolCall{ID: id, Name: name})
		result, err := target.Execute(ctx, json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		confirmed := receipt.Confirmed(id, name, provider.ToolRunCompleted)
		if confirmed == nil || strings.Contains(result, "secret instruction") {
			t.Fatalf("missing or overbroad receipt: %s", result)
		}
		return confirmed
	}
	const upsert = "heartbeat_task_upsert"
	a := execute("create", upsert, `{"title":"周报","prompt":"secret instruction","interval":"1h","expected_revision":0}`)
	if a.Action != "created" || a.Enabled || a.Title != "周报" || a.Interval != "1h" {
		t.Fatalf("default create: %+v", a)
	}
	b := execute("explicit", upsert, `{"title":"周报","prompt":"secret instruction","interval":"2h","enabled":true,"expected_revision":1}`)
	if b.TaskID == a.TaskID || !b.Enabled {
		t.Fatalf("explicit create: %+v", b)
	}
	edited := execute("edit", upsert, fmt.Sprintf(`{"id":%q,"interval":"30m","expected_revision":2}`, a.TaskID))
	if edited.Action != "updated" || edited.Title != "周报" || edited.CreatedAt != a.CreatedAt || edited.Interval != "30m" {
		t.Fatalf("merged receipt: %+v", edited)
	}
	toggle := execute("enable", "heartbeat_task_enable", fmt.Sprintf(`{"id":%q,"enabled":true,"expected_revision":3}`, a.TaskID))
	view := getDetail(t, e, TaskRef{ID: a.TaskID, CreatedAt: a.CreatedAt})
	if toggle.Action != "toggled" || !toggle.Enabled || toggle.TaskID != a.TaskID || toggle.Revision != view.Revision || !view.Task.Enabled {
		t.Fatalf("toggle receipt %+v", toggle)
	}
}
