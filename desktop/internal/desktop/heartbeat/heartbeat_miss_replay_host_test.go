package heartbeat

// heartbeat_miss_replay_host_test.go —— tl2391 真实调度器回放的测试基建：
// 虚拟时钟、假宿主（控制器等待/提交结果的替换面）与 Tick 驱动器。
// 场景断言见 heartbeat_miss_replay_test.go；回放口径与回退说明见其文件头。

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/event"
)

// replayClock 是回放测试的虚拟时钟：回放器显式设定/推进。
type replayClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *replayClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}
func (c *replayClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}
func (c *replayClock) advanceTo(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.After(c.now) {
		c.now = t
	}
}

// 回放时区与固定日期（cron/daily 均无星期依赖，取周三）。
var replayTZ = time.FixedZone("TL2391CST", 8*3600)

func replayAt(h, m, s int) time.Time {
	return time.Date(2026, 12, 23, h, m, s, 0, replayTZ)
}
func replayMs(t time.Time) int64   { return t.UnixMilli() }
func replayFmt(t time.Time) string { return t.In(replayTZ).Format("15:04:05") }

// replayWait 是单个 tab 的等待脚本：等待 wait 虚拟时长后交付控制器；
// ready=false 表示控制器永不就绪（引擎按 ControllerWaitTimeout 超时 defer，
// 虚拟轴上推进 waitCap=60s 后放弃）。
type replayWait struct {
	ready   bool          // true=等待后交付控制器；false=永不就绪
	wait    time.Duration // 虚拟等待时长（就绪场景）
	waitCap time.Duration // 虚拟等待上限（超时场景终点；=生产 ControllerWaitTimeout 名义值）

	armed    bool      // OpenTab 时武装：标记一轮新的等待会话开始
	advanced bool      // 本会话已推进过虚拟时钟（每会话一次）
	sinceSet bool      // 本会话已记录等待起点
	since    time.Time // 等待起点（虚拟）
}

// replayEvent 记录执行链事件（虚拟时刻 + 任务 + 种类）。
type replayEvent struct {
	at   time.Time
	task string
	kind string // createTopic/openTab/ctrlReady/ctrlTimeout/submitOK/submitFail
}

// replayHost 实现 Host 回调面的回放假身。引擎与回放器在同一 goroutine 串行
// 调用（Tick 内无并发），字段不加锁。
type replayHost struct {
	clock    *replayClock
	waits    map[string]*replayWait // tabID → 等待脚本
	busy     map[string]bool        // tabID → 控制器忙碌（ControllerBusy 判 true）
	titles   map[string]string      // tabID → 任务 Title
	submitFn func(task string) bool // 提交结果脚本；nil = 恒成功
	events   []replayEvent
	submits  map[string][]time.Time // 每任务提交尝试时刻（成功+失败；尝试时刻=扣次时刻）
	readies  map[string][]time.Time
	timeouts map[string][]time.Time
}

func newReplayHost(clock *replayClock) *replayHost {
	return &replayHost{
		clock:    clock,
		waits:    map[string]*replayWait{},
		busy:     map[string]bool{},
		titles:   map[string]string{},
		submits:  map[string][]time.Time{},
		readies:  map[string][]time.Time{},
		timeouts: map[string][]time.Time{},
	}
}

func (h *replayHost) event(task, kind string) {
	h.events = append(h.events, replayEvent{at: h.clock.Now(), task: task, kind: kind})
}

// setWait 为任务设置等待脚本（tab 命名约定 tab:<Title>）。
func (h *replayHost) setWait(task string, ready bool, wait time.Duration) {
	h.waits["tab:"+task] = &replayWait{ready: ready, wait: wait, waitCap: 60 * time.Second}
	h.titles["tab:"+task] = task
}

// armWait 在任务进入执行链（OpenTab）时重置等待会话。放 OpenTab 而非
// CreateTopic：legacy 模式第二次起复用 TopicID、不再 CreateTopic。
func (h *replayHost) armWait(task string) {
	if ws := h.waits["tab:"+task]; ws != nil {
		ws.armed = true
		ws.advanced = false
		ws.sinceSet = false
	}
}

func (h *replayHost) asHost() *Host {
	return &Host{
		CreateTopic: func(scope, workspaceRoot, title string) (string, error) {
			task := strings.TrimPrefix(title, HeartbeatTitlePrefix)
			h.event(task, "createTopic")
			return "topic-" + task, nil
		},
		MarkTopicOrigin: func(workspaceRoot, topicID, origin, taskID string) error { return nil },
		OpenGlobalTab: func(topicID string) (string, error) {
			task := strings.TrimPrefix(topicID, "topic-")
			h.armWait(task)
			h.event(task, "openTab")
			return "tab:" + task, nil
		},
		TabBuildDone: func(tabID string) chan struct{} {
			// 等待会话的时间流逝：把虚拟时钟推到本轮等待的自然终点
			// （就绪 = since+wait；超时 = since+waitCap），每会话只推进一次。
			if ws := h.waits[tabID]; ws != nil && ws.armed && !ws.advanced && ws.sinceSet {
				end := ws.since.Add(ws.waitCap)
				if ws.ready {
					end = ws.since.Add(ws.wait)
				}
				h.clock.advanceTo(end)
				ws.advanced = true
				if !ws.ready {
					task := h.titles[tabID]
					h.timeouts[task] = append(h.timeouts[task], h.clock.Now())
					h.event(task, "ctrlTimeout")
				}
			}
			return nil // 无 in-flight build：引擎走 fallback poll 分支
		},
		CtrlByTabID: func(tabID string) RuntimeStatus {
			ws := h.waits[tabID]
			if ws == nil {
				return nil
			}
			if !ws.sinceSet {
				ws.since = h.clock.Now()
				ws.sinceSet = true
			}
			if ws.ready && !ws.since.Add(ws.wait).After(h.clock.Now()) {
				ws.sinceSet = false
				task := h.titles[tabID]
				h.readies[task] = append(h.readies[task], h.clock.Now())
				h.event(task, "ctrlReady")
				return &replayCtrl{status: control.RuntimeStatus{Running: h.busy[tabID]}}
			}
			return nil // 等待中
		},
		TabControllerWaitReason: func(tabID string) string {
			return "replay: controller never becomes ready"
		},
		SubmitTurn: func(tabID, prompt string, sink event.Sink) bool {
			task := h.titles[tabID]
			h.submits[task] = append(h.submits[task], h.clock.Now())
			// 承诺点扣次发生在引擎调用 SubmitTurn 之前（SpendRunBudget 在提交
			// 入口前），所以提交尝试时刻即扣次时刻。
			ok := h.submitFn == nil || h.submitFn(task)
			if ok {
				h.event(task, "submitOK")
			} else {
				h.event(task, "submitFail")
			}
			return ok
		},
		SetToolApprovalMode: func(tabID, mode string) {},
	}
}

// replayCtrl 是 RuntimeStatus 最小实现：状态由场景设定（busy 判定读 Running）。
type replayCtrl struct {
	status control.RuntimeStatus
}

func (c *replayCtrl) RuntimeStatus() control.RuntimeStatus { return c.status }

// ── 回放器：手动驱动真实 Tick（loop 的 ticker 合并语义另行实测） ─────────────

const replayTickPeriod = 30 * time.Second

type replay struct {
	clock    *replayClock
	engine   *HeartbeatEngine
	host     *replayHost
	nextTick time.Time
	tickLog  []string // 每 tick 的判定读数（检测列）
}

// detectLine 记录一个 tick 的检测读数：时刻 + 每个启用任务的生产判定值。
func (r *replay) detectLine(now time.Time) string {
	line := []string{"tick@" + replayFmt(now)}
	for _, task := range r.engine.ListTasks() {
		if !task.Enabled {
			line = append(line, task.Title+":disabled")
			continue
		}
		line = append(line, fmt.Sprintf("%s:due=%v", task.Title, TaskDueAt(task, now)))
	}
	return strings.Join(line, " ")
}

// runTicks 驱动真实 engine.Tick 直到 until。ticker 容量-1 合并语义：
// Tick 体运行期间到期的节拍合并为至多一个缓冲信号，体结束立即处理。
func (r *replay) runTicks(t *testing.T, until time.Time) {
	t.Helper()
	for r.nextTick.Before(until) {
		r.clock.set(r.nextTick)
		r.tickLog = append(r.tickLog, r.detectLine(r.nextTick))
		r.engine.Tick()
		end := r.clock.Now()
		next := r.nextTick.Add(replayTickPeriod)
		if end.After(next) {
			next = end // 缓冲信号：Tick 结束立即进入下一轮
		}
		r.nextTick = next
	}
}

// tickOnce 单发一个 Tick（睡眠唤醒、采样点用）。
func (r *replay) tickOnce(t *testing.T, at time.Time) {
	t.Helper()
	r.clock.set(at)
	r.tickLog = append(r.tickLog, r.detectLine(at))
	r.engine.Tick()
}

// dumpTimeline 输出归因记录：计划 | 检测 | 就绪/超时 | 提交 + 终态。
func (r *replay) dumpTimeline(t *testing.T, label string, planned map[string]time.Time) {
	t.Helper()
	t.Logf("[%s] tick 判定序列：", label)
	for _, l := range r.tickLog {
		t.Logf("  %s", l)
	}
	t.Logf("[%s] 归因四列（计划|检测|就绪|提交 + 终态）：", label)
	names := make([]string, 0, len(planned))
	for name := range planned {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, task := range names {
		var detect, ready, subm string
		for _, ev := range r.host.events {
			if ev.task != task {
				continue
			}
			switch ev.kind {
			case "createTopic", "openTab":
				if detect == "" {
					detect = replayFmt(ev.at)
				}
			case "ctrlReady":
				ready = replayFmt(ev.at)
			case "ctrlTimeout":
				ready = "超时@" + replayFmt(ev.at)
			case "submitOK", "submitFail":
				if subm == "" {
					subm = replayFmt(ev.at)
				} else {
					subm += "," + replayFmt(ev.at)
				}
			}
		}
		if detect == "" {
			detect = "（无tick判定到期）"
		}
		if ready == "" {
			ready = "-"
		}
		if subm == "" {
			subm = "-"
		}
		final := r.finalTask(task)
		launched := "-"
		if final.LastRunAt != 0 {
			launched = replayFmt(time.UnixMilli(final.LastRunAt))
		}
		t.Logf("  %s: 计划=%s | 检测=%s | 就绪=%s | 提交=%s | 启动(LastRunAt)=%s | RunsUsed=%d",
			task, replayFmt(planned[task]), detect, ready, subm, launched, final.RunsUsed)
	}
}

func (r *replay) finalTask(title string) HeartbeatTask {
	for _, task := range r.engine.ListTasks() {
		if task.Title == title {
			return task
		}
	}
	return HeartbeatTask{}
}

func (r *replay) submitTimes(title string) []time.Time { return r.host.submits[title] }

// newReplayEngine 构造隔离环境下的真实引擎并注入虚拟时钟。
func newReplayEngine(t *testing.T, clock *replayClock, host *replayHost, tasks []HeartbeatTask) *replay {
	t.Helper()
	isolateDesktopUserDirs(t)
	// ① 时钟替换（生产值 = time.Now；回退 = 还原变量）。
	origNow := timeNow
	timeNow = clock.Now
	t.Cleanup(func() { timeNow = origNow })
	// ② 等待墙钟压缩（虚拟上限仍按 waitCap=60s 场景值；生产名义值不变）。
	origWait := ControllerWaitTimeout
	ControllerWaitTimeout = 250 * time.Millisecond
	t.Cleanup(func() { ControllerWaitTimeout = origWait })

	clock.set(replayAt(0, 0, 0))
	eng := NewEngine(host.asHost())
	if err := eng.SaveTasks(tasks); err != nil {
		t.Fatalf("seed tasks: %v", err)
	}
	eng.ReloadConfig()
	return &replay{clock: clock, engine: eng, host: host, nextTick: clock.Now()}
}

// replayTasks 是调研03同款四任务集（间隔×2 + cron + daily）。
// Prompt 必填：load-time sanitize（tl1725）会把空 prompt 的启用任务禁用。
func replayTasks() []HeartbeatTask {
	return []HeartbeatTask{
		{ID: "a1", Title: "RplIntervalA", Prompt: "replay probe", Interval: "5m", Enabled: true, LastRunAt: replayMs(replayAt(8, 50, 0))},
		{ID: "a2", Title: "RplIntervalB", Prompt: "replay probe", Interval: "5m", Enabled: true, LastRunAt: replayMs(replayAt(8, 50, 0))},
		{ID: "c1", Title: "RplCron0900", Prompt: "replay probe", Interval: "0 9 * * *", Enabled: true, LastRunAt: replayMs(replayAt(9, 0, 10).AddDate(0, 0, -1))},
		{ID: "s1", Title: "RplDaily0900", Prompt: "replay probe", Interval: "24h|daily@09:00", Enabled: true, LastRunAt: replayMs(replayAt(9, 0, 10).AddDate(0, 0, -1))},
	}
}

func replayPlanned() map[string]time.Time {
	return map[string]time.Time{
		"RplIntervalA": replayAt(8, 55, 0), // LastRunAt 08:50 + 5m
		"RplIntervalB": replayAt(8, 55, 0),
		"RplCron0900":  replayAt(9, 0, 0), // cron 目标分钟
		"RplDaily0900": replayAt(9, 0, 0), // daily 槽位
	}
}

func replayTaskTitles() []string {
	return []string{"RplIntervalA", "RplIntervalB", "RplCron0900", "RplDaily0900"}
}
