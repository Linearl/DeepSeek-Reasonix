package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/heartbeat"
	"sync"
	"testing"
	"time"

	"reasonix/internal/filelock"
)

func TestHeartbeatRunCompletionObservesDeletionBeforeNextTick(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := newHeartbeatEngine(nil)
	if err := engine.SaveTasks([]HeartbeatTask{{ID: "deleted", Title: "old", Interval: "1h", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := engine.ReadConfigSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	engine.Mu.Lock()
	engine.RecordConfigSnapshotLocked(snapshot)
	engine.Tasks = append([]HeartbeatTask(nil), snapshot.Cfg.Tasks...)
	if err := os.Remove(engine.ConfigPath()); err != nil {
		engine.Mu.Unlock()
		t.Fatal(err)
	}
	// Simulate a run that finishes before the scheduler's next external-edit
	// adoption pass. The completion merge itself must observe the deletion.
	engine.MergeRunUpdatesLocked(map[string]HeartbeatTask{"deleted": {ID: "deleted", LastRunAt: 123}})
	deleted := engine.CfgDeleted
	taskCount := len(engine.Tasks)
	engine.Mu.Unlock()

	if !deleted || taskCount != 0 {
		t.Fatalf("run completion retained deleted config: tasks=%d deleted=%v", taskCount, deleted)
	}
	if _, err := os.Stat(engine.ConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("run completion recreated deleted heartbeat config, stat err=%v", err)
	}
}

func TestHeartbeatTaskLeaseIsCrossEngine(t *testing.T) {
	isolateDesktopUserDirs(t)
	first := newHeartbeatEngine(nil)
	second := newHeartbeatEngine(nil)
	release, err := first.TryAcquireTaskLease("same-task")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.TryAcquireTaskLease("same-task"); !errors.Is(err, filelock.ErrHeld) {
		t.Fatalf("second task lease err=%v, want filelock.ErrHeld", err)
	}
	release()
	retry, err := second.TryAcquireTaskLease("same-task")
	if err != nil {
		t.Fatalf("task lease after release: %v", err)
	}
	retry()
}

// Task 199: the model override must survive the save that the editor now
// actually enables — heartbeat-tasks.json gains tasks[].provider/model and
// the engine reads them back, which is what execution-time
// heartbeat.ModelRef(t.Provider, t.Model) consumes.
func TestHeartbeatModelOverridePersistsAcrossSaveAndLoad(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := newHeartbeatEngine(nil)
	task := HeartbeatTask{
		ID: "override", Title: "t", Prompt: "p", Interval: "1h", Enabled: true,
		Provider: "mimo", Model: "mimo-v2.6-pro",
	}
	if err := engine.SaveTasks([]HeartbeatTask{task}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(engine.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	var onDisk struct {
		Tasks []struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if len(onDisk.Tasks) != 1 || onDisk.Tasks[0].Provider != "mimo" || onDisk.Tasks[0].Model != "mimo-v2.6-pro" {
		t.Fatalf("persisted override = %+v, want provider=mimo model=mimo-v2.6-pro", onDisk.Tasks)
	}
	reloaded := newHeartbeatEngine(nil)
	tasks := reloaded.LoadTasks()
	if len(tasks) != 1 || tasks[0].Provider != "mimo" || tasks[0].Model != "mimo-v2.6-pro" {
		t.Fatalf("loaded override = %+v, want provider/model round-tripped", tasks)
	}
	if ref := heartbeat.ModelRef(tasks[0].Provider, tasks[0].Model); ref != "mimo/mimo-v2.6-pro" {
		t.Fatalf("heartbeat.ModelRef = %q, want mimo/mimo-v2.6-pro", ref)
	}
}

func TestHeartbeatTaskLeaseCoversRunStatePersistence(t *testing.T) {
	isolateDesktopUserDirs(t)
	ctrl := &heartbeatSignalingCtrlStub{submittedSignal: make(chan struct{})}
	app := NewApp()
	app.tabs = map[string]*WorkspaceTab{
		"heartbeat-tab": {
			ID:          "heartbeat-tab",
			Scope:       "global",
			TopicID:     "topic",
			TopicTitle:  "Heartbeat",
			Ready:       true,
			Ctrl:        ctrl,
			DisabledMCP: map[string]ServerView{},
		},
	}
	app.tabOrder = []string{"heartbeat-tab"}
	first := newHeartbeatEngine(app)
	second := newHeartbeatEngine(nil)
	task := HeartbeatTask{ID: "same-task", Title: "same", Prompt: "ping", Interval: "1h", Enabled: true, TopicID: "topic"}
	if err := first.SaveTasks([]HeartbeatTask{task}); err != nil {
		t.Fatal(err)
	}
	first.ReloadConfig()

	configRelease, err := filelock.Acquire(context.Background(), first.ConfigPath()+".lock")
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan HeartbeatTask, 1)
	go func() { result <- first.ExecuteTask(task) }()
	<-ctrl.submittedSignal

	if release, err := second.TryAcquireTaskLease(task.ID); !errors.Is(err, filelock.ErrHeld) {
		if err == nil {
			release()
		}
		t.Fatalf("lease became available before run-state persistence: %v", err)
	}
	configRelease()
	completed := <-result
	if completed.LastRunAt == 0 {
		t.Fatal("successful execution did not update LastRunAt")
	}
	if release, err := second.TryAcquireTaskLease(task.ID); err != nil {
		t.Fatalf("lease was not released after persistence: %v", err)
	} else {
		release()
	}
	onDisk := first.LoadTasks()
	if len(onDisk) != 1 || onDisk[0].LastRunAt != completed.LastRunAt {
		t.Fatalf("lease released before durable completion: disk=%+v completed=%+v", onDisk, completed)
	}
}

func TestHeartbeatScheduledTaskRevalidatesAfterLeaseHandoff(t *testing.T) {
	isolateDesktopUserDirs(t)
	first := newHeartbeatEngine(nil)
	second := newHeartbeatEngine(nil)
	now := time.Date(2026, 6, 18, 9, 2, 10, 0, time.UTC)
	stale := HeartbeatTask{ID: "same-task", Title: "same", Interval: "* * * * *", Enabled: true}
	if err := first.SaveTasks([]HeartbeatTask{stale}); err != nil {
		t.Fatal(err)
	}
	first.ReloadConfig()
	second.ReloadConfig()

	completed := stale
	completed.LastRunAt = now.Add(-time.Second).UnixMilli()
	first.Mu.Lock()
	first.MergeRunUpdatesLocked(map[string]HeartbeatTask{stale.ID: completed})
	first.Mu.Unlock()

	got := second.ExecuteScheduledTask(stale, now)
	if got.LastRunAt != completed.LastRunAt {
		t.Fatalf("stale owner did not adopt persisted occurrence: LastRunAt=%d, want %d", got.LastRunAt, completed.LastRunAt)
	}
}

func TestMergeHeartbeatRunUpdatesKeepsRunHistory(t *testing.T) {
	tasks := []HeartbeatTask{{ID: "t1", Title: "task", RunHistory: []HeartbeatRun{{At: 100, TopicID: "a"}}}}
	updates := map[string]HeartbeatTask{
		"t1": {ID: "t1", Title: "task", LastRunAt: 200, RunHistory: []HeartbeatRun{{At: 100, TopicID: "a"}, {At: 200, TopicID: "b"}}},
	}
	heartbeat.MergeRunUpdates(tasks, updates, nil)
	got := tasks[0].RunHistory
	if len(got) != 2 {
		t.Fatalf("run history len=%d, want 2 (deduped union)", len(got))
	}
	if got[0].At != 100 || got[1].At != 200 {
		t.Fatalf("run history order=%v, want [100 200]", got)
	}
	if tasks[0].LastRunAt != 200 {
		t.Fatalf("LastRunAt=%d, want 200", tasks[0].LastRunAt)
	}
}

func TestMergeHeartbeatRunUpdatesCapsHistory(t *testing.T) {
	tasks := []HeartbeatTask{{ID: "t1"}}
	updates := map[string]HeartbeatTask{"t1": {ID: "t1"}}
	history := make([]HeartbeatRun, 0, heartbeat.MaxRunHistory+5)
	for i := range heartbeat.MaxRunHistory + 5 {
		history = append(history, HeartbeatRun{At: int64(i)})
	}
	updates["t1"] = HeartbeatTask{ID: "t1", RunHistory: history}
	heartbeat.MergeRunUpdates(tasks, updates, nil)
	if got := len(tasks[0].RunHistory); got != heartbeat.MaxRunHistory {
		t.Fatalf("run history len=%d, want %d", got, heartbeat.MaxRunHistory)
	}
	if tasks[0].RunHistory[0].At != int64(5) {
		t.Fatalf("oldest kept run At=%d, want 5", tasks[0].RunHistory[0].At)
	}
}

// TestHeartbeatReplaceTasksPreservesRunHistory: 前端整表保存（ReplaceTasks）时，
// 前端快照可能不含引擎刚写入的 runHistory（竞态/旧 state），不得清空磁盘已有的历史。
// 回归：此前 ReplaceTasks 直接整表覆写，会把引擎已持久化的 runHistory 全部冲掉。
func TestHeartbeatReplaceTasksPreservesRunHistory(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := &heartbeat.HeartbeatEngine{}
	// 引擎已执行两次：磁盘上有 2 条 runHistory
	if err := engine.ReplaceTasks([]HeartbeatTask{{
		ID:         "t1",
		Title:      "task",
		RunHistory: []HeartbeatRun{{At: 100, TopicID: "a"}, {At: 200, TopicID: "b"}},
	}}); err != nil {
		t.Fatalf("seed ReplaceTasks: %v", err)
	}

	// 前端旧快照：只改了 enabled，runHistory 字段缺失（竞态下 load 到旧数据）。
	// tl1725 起整表保存对 enabled 任务做工具同款字段校验，fixture 补齐
	// prompt/interval 使其贴近真实前端提交（编辑器必填项）。
	if err := engine.ReplaceTasks([]HeartbeatTask{{
		ID:       "t1",
		Title:    "task",
		Prompt:   "p",
		Interval: "1h",
		Enabled:  true,
	}}); err != nil {
		t.Fatalf("stale ReplaceTasks: %v", err)
	}

	got := engine.ListTasks()
	if len(got) != 1 {
		t.Fatalf("tasks len=%d, want 1", len(got))
	}
	if len(got[0].RunHistory) != 2 {
		t.Fatalf("run history len=%d, want 2 (stale frontend save must not clear engine-written history): %+v", len(got[0].RunHistory), got[0].RunHistory)
	}
}

// TestHeartbeatReplaceConfigPreservesRunHistory: ReplaceConfig（revision/ETag 校验的
// 前端保存）同样不得用旧快照清掉引擎已写入的 runHistory。
func TestHeartbeatReplaceConfigPreservesRunHistory(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := &heartbeat.HeartbeatEngine{}
	seed := []HeartbeatTask{{ID: "t1", Title: "task", RunHistory: []HeartbeatRun{{At: 100, TopicID: "a"}}}}
	view, err := engine.ReplaceConfig(HeartbeatConfigUpdate{Revision: 0, Tasks: seed})
	if err != nil {
		t.Fatalf("seed ReplaceConfig: %v", err)
	}
	// 引擎随后写入一条新执行（模拟后台执行落盘）
	if err := engine.ReplaceTasks([]HeartbeatTask{{ID: "t1", Title: "task", RunHistory: []HeartbeatRun{{At: 100, TopicID: "a"}, {At: 200, TopicID: "b"}}}}); err != nil {
		t.Fatalf("engine run write: %v", err)
	}
	// 前端旧快照（revision 过期场景改用全新 engine 读取磁盘模拟 stale load）：
	// 直接验证磁盘保护——重新加载磁盘后前端提交不含 runHistory 的旧快照
	reloaded := &heartbeat.HeartbeatEngine{}
	snap, err := reloaded.ReadConfigSnapshot()
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	_ = view
	stale := []HeartbeatTask{{ID: "t1", Title: "task", Enabled: true}}
	protected := heartbeat.MergeDiskRunHistory(stale, snap.Cfg.Tasks)
	if len(protected[0].RunHistory) != 2 {
		t.Fatalf("protected run history len=%d, want 2: %+v", len(protected[0].RunHistory), protected[0].RunHistory)
	}
}

// TestMergeHeartbeatDiskRunHistoryPreservesAllEngineRunState: tl1851 起契约
// 分两半——TopicID 是用户可改绑字段（提交值直接生效；两个调用方的
// revision/digest 门保证到达这里的快照不旧，差异=面板蓄意改绑），
// LastRunAt/RunsUsed/RunHistory 仍是引擎运行态，旧快照不得回滚。
func TestMergeHeartbeatDiskRunHistoryPreservesAllEngineRunState(t *testing.T) {
	submitted := []HeartbeatTask{{
		ID:         "t1",
		Title:      "edited title",
		TopicID:    "rebound-topic", // tl1851: 面板改绑，跟随提交值
		LastRunAt:  100,
		RunHistory: []HeartbeatRun{{At: 100, TopicID: "stale-topic"}},
	}}
	disk := []HeartbeatTask{{
		ID:         "t1",
		Title:      "old title",
		TopicID:    "fresh-topic",
		LastRunAt:  200,
		RunHistory: []HeartbeatRun{{At: 200, TopicID: "fresh-topic"}},
	}}

	got := heartbeat.MergeDiskRunHistory(submitted, disk)
	if got[0].Title != "edited title" {
		t.Fatalf("user-owned title=%q, want edited title", got[0].Title)
	}
	if got[0].TopicID != "rebound-topic" {
		t.Fatalf("panel re-bind not persisted: topic=%q, want rebound-topic", got[0].TopicID)
	}
	if got[0].LastRunAt != 200 {
		t.Fatalf("engine run state rolled back: lastRunAt=%d, want 200", got[0].LastRunAt)
	}
	if len(got[0].RunHistory) != 2 {
		t.Fatalf("run history len=%d, want union of both snapshots", len(got[0].RunHistory))
	}
}

// TestHeartbeatMergeRunUpdatesPersistsRunHistory: 模拟 TriggerNow 的完整写盘链路——
// executeTask 返回含 runHistory 的 t → mergeRunUpdatesLocked → 磁盘。验证 runHistory 真实落盘。
func TestHeartbeatMergeRunUpdatesPersistsRunHistory(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := &heartbeat.HeartbeatEngine{}
	// 先建立基线任务（磁盘 + 内存一致）。tl1725：enabled 任务走工具同款
	// 校验，fixture 补齐必填字段。
	seed := []HeartbeatTask{{ID: "t1", Title: "task", Prompt: "p", Interval: "1h", Enabled: true}}
	if err := engine.ReplaceTasks(seed); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// 模拟 executeTask 返回值：lastRunAt 更新 + runHistory 追加 1 条
	updates := map[string]HeartbeatTask{
		"t1": {
			ID:         "t1",
			Title:      "task",
			Enabled:    true,
			LastRunAt:  200,
			TopicID:    "topic-b",
			RunHistory: []HeartbeatRun{{At: 200, TopicID: "topic-b"}},
		},
	}
	engine.MergeRunUpdatesLocked(updates)

	// 从磁盘重新读，确认 runHistory 落盘
	reloaded := &heartbeat.HeartbeatEngine{}
	snap, err := reloaded.ReadConfigSnapshot()
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if len(snap.Cfg.Tasks) != 1 {
		t.Fatalf("tasks len=%d", len(snap.Cfg.Tasks))
	}
	got := snap.Cfg.Tasks[0]
	if got.LastRunAt != 200 {
		t.Fatalf("LastRunAt=%d, want 200", got.LastRunAt)
	}
	if len(got.RunHistory) != 1 {
		t.Fatalf("run history on disk len=%d, want 1: %+v", len(got.RunHistory), got.RunHistory)
	}
}

// TestCronDueDomDowOrSemantics: 标准 cron 中 day-of-month 与 day-of-week 双受限时
// 为 OR 语义（任一匹配即触发），非 AND。回归：此前实现要求两者同时匹配。
func TestCronDueDomDowOrSemantics(t *testing.T) {
	// "0 9 1 * 1": fires on 1st of month OR Monday
	// 2026-08-03 is a Monday, not the 1st → should fire
	mon := time.Date(2026, 8, 3, 9, 0, 0, 0, time.Local)
	if !heartbeat.CronDue("0 9 1 * 1", mon) {
		t.Fatalf("Monday 09:00 should match (dow OR dom)")
	}
	// 2026-08-01 is a Saturday, not Monday → should fire (dom=1)
	sat := time.Date(2026, 8, 1, 9, 0, 0, 0, time.Local)
	if !heartbeat.CronDue("0 9 1 * 1", sat) {
		t.Fatalf("1st of month should match (dow OR dom)")
	}
	// 2026-08-05 is Wednesday, not 1st/Monday → should NOT fire
	wed := time.Date(2026, 8, 5, 9, 0, 0, 0, time.Local)
	if heartbeat.CronDue("0 9 1 * 1", wed) {
		t.Fatalf("Wednesday should not match")
	}
	// "0 9 * * 1": only dow restricted → Monday only
	tue := time.Date(2026, 8, 4, 9, 0, 0, 0, time.Local)
	if heartbeat.CronDue("0 9 * * 1", tue) {
		t.Fatalf("Tuesday should not match dow=1-only")
	}
	// "0 9 1 * *": only dom restricted → 1st only
	if heartbeat.CronDue("0 9 1 * *", mon) {
		t.Fatalf("Monday (not 1st) should not match dom-only")
	}
}

func TestCronStepAnchorsAndSingleValueSteps(t *testing.T) {
	loc := time.UTC
	if !heartbeat.CronDue("0 0 * */2 *", time.Date(2026, time.January, 1, 0, 0, 0, 0, loc)) {
		t.Fatal("*/2 month step must anchor at January, the field minimum")
	}
	if heartbeat.CronDue("0 0 * */2 *", time.Date(2026, time.February, 1, 0, 0, 0, 0, loc)) {
		t.Fatal("*/2 month step must skip February")
	}
	if !heartbeat.CronDue("0 0 */2 * *", time.Date(2026, time.January, 1, 0, 0, 0, 0, loc)) {
		t.Fatal("*/2 day-of-month step must anchor at day 1")
	}
	if !heartbeat.IsCronExpr("1/2 * * * *") {
		t.Fatal("single-value step should be accepted consistently")
	}
	if !heartbeat.CronDue("1/2 * * * *", time.Date(2026, time.January, 1, 0, 3, 0, 0, loc)) {
		t.Fatal("1/2 minute step should match 1, 3, 5, ...")
	}
	if heartbeat.CronDue("1/2 * * * *", time.Date(2026, time.January, 1, 0, 2, 0, 0, loc)) {
		t.Fatal("1/2 minute step must not match minute 2")
	}
}

func TestWeeksBetweenUsesCivilDatesAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		a    time.Time
		b    time.Time
	}{
		{"spring forward", time.Date(2026, time.March, 2, 0, 0, 0, 0, loc), time.Date(2026, time.March, 16, 0, 0, 0, 0, loc)},
		{"fall back", time.Date(2026, time.October, 26, 0, 0, 0, 0, loc), time.Date(2026, time.November, 9, 0, 0, 0, 0, loc)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := heartbeat.WeeksBetween(heartbeat.WeekStart(tc.a), heartbeat.WeekStart(tc.b)); got != 2 {
				t.Fatalf("weeksBetween=%d, want 2", got)
			}
		})
	}
}

// TestHeartbeatConfigSchemaVersionWritten: 新版本保存的配置必须带 schemaVersion=2，
// 供未来版本识别格式；旧配置（无字段）读取兼容且升级保存后带版本号。
func TestHeartbeatConfigSchemaVersionWritten(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := &heartbeat.HeartbeatEngine{}
	if err := engine.SaveTasks([]HeartbeatTask{{ID: "t1", Title: "task", Interval: "1h", Enabled: false}}); err != nil {
		t.Fatalf("save: %v", err)
	}
	data, err := os.ReadFile(engine.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	var cfg heartbeat.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.SchemaVersion != heartbeat.SchemaVersion {
		t.Fatalf("schemaVersion = %d, want %d", cfg.SchemaVersion, heartbeat.SchemaVersion)
	}
	// 旧格式（无 schemaVersion）仍可读：模拟 v1 配置
	legacy := `{"tasks":[{"id":"legacy","title":"L","interval":"1h","enabled":false}]}`
	if err := os.WriteFile(engine.ConfigPath(), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	engine.ReloadTasks()
	if err := engine.ReplaceTasks(engine.ListTasks()); err != nil {
		t.Fatalf("legacy upgrade save: %v", err)
	}
	data, _ = os.ReadFile(engine.ConfigPath())
	_ = json.Unmarshal(data, &cfg)
	if cfg.SchemaVersion != heartbeat.SchemaVersion {
		t.Fatalf("legacy upgrade schemaVersion = %d, want %d", cfg.SchemaVersion, heartbeat.SchemaVersion)
	}
}

// TestHeartbeatConfigForwardProtection: 未来版本（更高 schemaVersion）写入的配置，
// 当前二进制整表保存必须拒绝，不能静默降级覆盖 runHistory 等未来字段。
func TestHeartbeatConfigForwardProtection(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := &heartbeat.HeartbeatEngine{}
	future := `{"schemaVersion":99,"tasks":[{"id":"f","title":"future","interval":"1h","enabled":false,"runHistory":[{"at":100,"topicId":"x"}]}]}`
	if err := os.MkdirAll(filepath.Dir(engine.ConfigPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine.ConfigPath(), []byte(future), 0o644); err != nil {
		t.Fatal(err)
	}
	engine.ReloadTasks() // 读取成功（未知高版本不阻塞读取）
	err := engine.ReplaceTasks([]HeartbeatTask{{ID: "f", Title: "edited", Interval: "2h", Enabled: true}})
	if err == nil {
		t.Fatal("ReplaceTasks on future-schema config must be refused")
	}
	// 磁盘内容未被覆盖
	data, _ := os.ReadFile(engine.ConfigPath())
	if !bytes.Contains(data, []byte(`"schemaVersion":99`)) {
		t.Fatalf("future config was overwritten: %s", data)
	}
}

func TestCronDueDowSevenSundayAlias(t *testing.T) {
	// "0 9 * * 7": 7 is the standard Sunday alias in the dow field — it must
	// fire on Sundays (time.Weekday() == 0), not silently never match.
	sunday := time.Date(2026, 8, 9, 9, 0, 0, 0, time.Local) // 2026-08-09 is a Sunday
	if !heartbeat.CronDue("0 9 * * 7", sunday) {
		t.Fatalf("Sunday 09:00 should match dow=7 (Sunday alias)")
	}
	// "0 9 * * 0,7": both Sunday spellings together
	if !heartbeat.CronDue("0 9 * * 0,7", sunday) {
		t.Fatalf("Sunday 09:00 should match dow=0,7")
	}
	// A non-Sunday must not match dow=7
	monday := time.Date(2026, 8, 10, 9, 0, 0, 0, time.Local)
	if heartbeat.CronDue("0 9 * * 7", monday) {
		t.Fatalf("Monday should not match dow=7")
	}
	// "0 9 * * 6-7": dow range ending in 7 covers Sunday (6=Sat, 7=Sun)
	if !heartbeat.CronDue("0 9 * * 6-7", sunday) {
		t.Fatalf("Sunday should match dow range 6-7")
	}
}

func TestIsCronExprFieldBounds(t *testing.T) {
	// dom/month are 1-based: 0 can never match and must be rejected so the
	// UI refuses the expression instead of silently scheduling a task that
	// never fires (e.g. "0 0 0 * *" typed as "midnight every day").
	rejected := []string{
		"0 0 0 * *",    // dom 0
		"0 0 1 0 *",    // month 0
		"0 0 32 * *",   // dom 32
		"0 0 1 13 *",   // month 13
		"0 0 * 0-13 *", // month range with 0
		"*/0 * * * *",  // zero step never fires (minute % 0)
		"0 0 5-1 * *",  // descending range never matches
		"0 60 * * *",   // hour 60
		"0 0 1 * 8",    // dow 8 out of range
	}
	for _, expr := range rejected {
		if heartbeat.IsCronExpr(expr) {
			t.Fatalf("heartbeat.IsCronExpr(%q) should be false (out-of-bounds field)", expr)
		}
	}
	accepted := []string{
		"0 9 * * 7",   // dow 7 is a valid Sunday alias
		"0 9 1 1 0-7", // dow range 0-7 valid
		"*/15 * * * *",
		"0 9 1-31 * *",
		"5-10/2 * * * *", // stepping range
	}
	for _, expr := range accepted {
		if !heartbeat.IsCronExpr(expr) {
			t.Fatalf("heartbeat.IsCronExpr(%q) should be true", expr)
		}
	}
}

// TestHeartbeatConfigForwardProtectionOnRead: 读侧也要拒绝更高 schema 的配置——
// 不能加载并按旧逻辑执行（调度/权限语义可能已变化）。此前只在写入侧拒绝。
func TestHeartbeatConfigForwardProtectionOnRead(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := &heartbeat.HeartbeatEngine{}
	future := `{"schemaVersion":99,"tasks":[{"id":"f","title":"future","interval":"1h","enabled":false}]}`
	if err := os.MkdirAll(filepath.Dir(engine.ConfigPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine.ConfigPath(), []byte(future), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ReadConfigSnapshot(); err == nil {
		t.Fatal("readConfigSnapshot should reject a future schemaVersion")
	}
	if tasks := engine.LoadTasks(); tasks != nil {
		t.Fatal("loadTasks should refuse to load a future schemaVersion")
	}
}

// ── Task 941 ①: writer-identity stamp on every config write ─────────────────

// heartbeatSlogCapture records slog records so a test can pin the write stamp
// (writer / rev pair / change summary) without scraping stdout.
type heartbeatSlogCapture struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *heartbeatSlogCapture) Enabled(context.Context, slog.Level) bool { return true }
func (h *heartbeatSlogCapture) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}
func (h *heartbeatSlogCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *heartbeatSlogCapture) WithGroup(string) slog.Handler      { return h }

func (h *heartbeatSlogCapture) find(msg string) (slog.Record, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.records {
		if r.Message == msg {
			return r, true
		}
	}
	return slog.Record{}, false
}

// heartbeatSlogAttr returns one record attribute rendered as a string.
func heartbeatSlogAttr(r slog.Record, key string) (string, bool) {
	var out string
	found := false
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			out = fmt.Sprint(a.Value.Any())
			found = true
			return false
		}
		return true
	})
	return out, found
}

// Task 941 ① acceptance: a heartbeat-tasks.json write emits one log record
// carrying the writer identity ("run" for the run-state merge), the revision
// transition and the field-level change summary — the 20261017 write storm
// (revision 6439→6460+) must be attributable from the log alone.
func TestHeartbeatConfigWriteStampsWriter(t *testing.T) {
	isolateDesktopUserDirs(t)
	engine := newHeartbeatEngine(nil)
	if err := engine.SaveTasks([]HeartbeatTask{{ID: "watched", Title: "w", Interval: "1h", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := engine.ReadConfigSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	engine.Mu.Lock()
	engine.RecordConfigSnapshotLocked(snapshot)
	engine.Tasks = append([]HeartbeatTask(nil), snapshot.Cfg.Tasks...)
	revBefore := snapshot.Cfg.Revision

	capture := &heartbeatSlogCapture{}
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(capture))
	engine.MergeRunUpdatesLocked(map[string]HeartbeatTask{"watched": {ID: "watched", LastRunAt: 1729200000000}})
	slog.SetDefault(prevLogger)
	engine.Mu.Unlock()

	record, ok := capture.find("heartbeat config written")
	if !ok {
		t.Fatal("run-state merge must emit the \"heartbeat config written\" stamp (task 941)")
	}
	if writer, _ := heartbeatSlogAttr(record, "writer"); writer != "run" {
		t.Fatalf("writer = %q, want \"run\"", writer)
	}
	if from, _ := heartbeatSlogAttr(record, "rev_from"); from != fmt.Sprint(revBefore) {
		t.Fatalf("rev_from = %q, want %d", from, revBefore)
	}
	if to, _ := heartbeatSlogAttr(record, "rev_to"); to != fmt.Sprint(revBefore+1) {
		t.Fatalf("rev_to = %q, want %d", to, revBefore+1)
	}
	if changes, _ := heartbeatSlogAttr(record, "changes"); changes != "watched:{lastRunAt}" {
		t.Fatalf("changes = %q, want \"watched:{lastRunAt}\"", changes)
	}

	// The stamp reflects reality: the persisted revision moved by exactly one.
	after, err := engine.ReadConfigSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if after.Cfg.Revision != revBefore+1 {
		t.Fatalf("persisted revision = %d, want %d", after.Cfg.Revision, revBefore+1)
	}
}
