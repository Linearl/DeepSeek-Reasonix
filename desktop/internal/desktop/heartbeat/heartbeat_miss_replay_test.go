package heartbeat

// heartbeat_miss_replay_test.go —— tl2391 真实调度器回放（20261220）：判定/执行/
// 等待/扣次/合并全部走生产代码，只替换时钟、控制器等待与提交结果三样（tl2391）。
// 红线：不改 tl327、不追补历史、不引入新调度器；删两文件并还原 timeNow 即回退。

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"
)

// ── 场景一：等待档位（0s / 20s / 60s ×2 等待者），等待路径 ×3 ─────────────────

func TestReplayWaitTiers(t *testing.T) {
	type tierCase struct {
		wait        time.Duration
		wantCronRun string // 期望 cron 启动时刻（"" = 当日漏跑）
		wantDaily   string
		wantA1      string
	}
	cases := []tierCase{
		{wait: 0, wantCronRun: "09:00:15", wantDaily: "09:00:15", wantA1: "08:59:45"},
		{wait: 20 * time.Second, wantCronRun: "09:00:25", wantDaily: "09:00:25", wantA1: "09:00:05"},
		{wait: 60 * time.Second, wantCronRun: "", wantDaily: "09:01:45", wantA1: "09:00:45"},
	}
	for _, tc := range cases {
		// 偶发路径同条件 ×3（虚拟时钟确定性回放，三次读数应逐位一致）。
		for rep := 1; rep <= 3; rep++ {
			t.Run(fmt.Sprintf("wait%vs_rep%d", tc.wait/time.Second, rep), func(t *testing.T) {
				clock := &replayClock{}
				host := newReplayHost(clock)
				host.setWait("RplIntervalA", true, tc.wait)
				host.setWait("RplIntervalB", true, tc.wait)
				host.setWait("RplCron0900", true, 0)
				host.setWait("RplDaily0900", true, 0)
				r := newReplayEngine(t, clock, host, replayTasks())
				r.nextTick = replayAt(8, 59, 45)
				// 跑到 09:03:45：覆盖目标分钟之后的 5 个判定点；不越过间隔任务
				// 的下一次到期（首启 +5m ≥ 09:04:45），避免混入第二次触发。
				r.runTicks(t, replayAt(9, 3, 45))

				r.dumpTimeline(t, fmt.Sprintf("等待%v×2", tc.wait), replayPlanned())

				a1 := r.submitTimes("RplIntervalA")
				a2 := r.submitTimes("RplIntervalB")
				c := r.submitTimes("RplCron0900")
				s := r.submitTimes("RplDaily0900")
				if len(a1) != 1 || replayFmt(a1[0]) != tc.wantA1 {
					t.Fatalf("A1 首启 %v, want [%s]", a1, tc.wantA1)
				}
				if len(a2) != 1 {
					t.Fatalf("A2 启动次数 = %d, want 1（重复执行代价必须为 0）", len(a2))
				}
				if tc.wantCronRun == "" {
					if len(c) != 0 {
						t.Fatalf("60s×2 档 cron 应整分错过（当日 0 启动），实际提交 %v", c)
					}
					// 漏跑证据：目标分后所有判定点均 false（tickLog 留痕）。
					for _, l := range r.tickLog {
						if strings.Contains(l, "RplCron0900:due=true") {
							t.Fatalf("cron 漏槽后仍出现 due=true：%s", l)
						}
					}
				} else {
					if len(c) != 1 || replayFmt(c[0]) != tc.wantCronRun {
						t.Fatalf("cron 启动 %v, want [%s]", c, tc.wantCronRun)
					}
					if c[0].In(replayTZ).Hour() != 9 || c[0].In(replayTZ).Minute() != 0 {
						t.Fatalf("cron 启动 %s 不在 09:00 目标分钟内", replayFmt(c[0]))
					}
				}
				if len(s) != 1 || replayFmt(s[0]) != tc.wantDaily {
					t.Fatalf("daily 启动 %v, want [%s]", s, tc.wantDaily)
				}
				for _, title := range replayTaskTitles() {
					if ft := r.finalTask(title); ft.RunsUsed != 0 {
						t.Fatalf("%s RunsUsed=%d, want 0（无 MaxRuns 不扣次）", title, ft.RunsUsed)
					}
				}
				yesterday := replayFmt(replayAt(9, 0, 10).AddDate(0, 0, -1))
				if got := replayFmt(time.UnixMilli(r.finalTask("RplCron0900").LastRunAt)); tc.wantCronRun == "" {
					if got != yesterday {
						t.Fatalf("cron 未跑时 LastRunAt 必须保持昨日 %s, got %s", yesterday, got)
					}
				} else if got != tc.wantCronRun {
					t.Fatalf("cron LastRunAt=%s, want %s", got, tc.wantCronRun)
				}
			})
		}
	}
}

// ── 场景二：60s 超时 defer 对照（检测到但推迟、不扣次），×3 ────────────────────

func TestReplayTimeoutDefer(t *testing.T) {
	for rep := 1; rep <= 3; rep++ {
		t.Run(fmt.Sprintf("rep%d", rep), func(t *testing.T) {
			clock := &replayClock{}
			host := newReplayHost(clock)
			// A1/A2 控制器永不就绪 → 每次尝试 60s（虚拟）超时 defer。
			host.setWait("RplIntervalA", false, 0)
			host.setWait("RplIntervalB", false, 0)
			host.setWait("RplCron0900", true, 0)
			host.setWait("RplDaily0900", true, 0)
			r := newReplayEngine(t, clock, host, replayTasks())
			r.nextTick = replayAt(8, 59, 45)
			r.runTicks(t, replayAt(9, 5, 45))
			// 采样点：cron 当日不再跑（09:06 / 09:30 / 10:00）。
			r.tickOnce(t, replayAt(9, 6, 15))
			r.tickOnce(t, replayAt(9, 30, 0))
			r.tickOnce(t, replayAt(10, 0, 0))

			r.dumpTimeline(t, "60s超时defer对照", replayPlanned())

			// defer 三不：不扣次、不动 LastRunAt、下 tick 重试（检测到但推迟）。
			for _, title := range []string{"RplIntervalA", "RplIntervalB"} {
				ft := r.finalTask(title)
				if ft.RunsUsed != 0 {
					t.Fatalf("%s defer 后 RunsUsed=%d, want 0（未达承诺点不扣次）", title, ft.RunsUsed)
				}
				if got := replayFmt(time.UnixMilli(ft.LastRunAt)); got != "08:50:00" {
					t.Fatalf("%s defer 后 LastRunAt=%s, want 08:50:00（不动）", title, got)
				}
				if len(r.submitTimes(title)) != 0 {
					t.Fatalf("%s defer 路径不应有提交尝试", title)
				}
			}
			// defer 的 60s×2 等待同样把 tick 推过 09:00 分 → cron 整分消失。
			if c := r.submitTimes("RplCron0900"); len(c) != 0 {
				t.Fatalf("defer 对照 cron 应当日漏跑, 实际 %v", c)
			}
			// daily 槽位语义：迟到补跑最近一槽（检测到但推迟 ≠ 丢失）。启动落在
			// 09:03:45 而非 09:01:45：tick2 里 A1/A2 仍判定到期、排在 S 之前各又
			// defer 60s，串行游标把 S 往后累加（真实引擎回放读数）。
			if s := r.submitTimes("RplDaily0900"); len(s) != 1 || replayFmt(s[0]) != "09:03:45" {
				t.Fatalf("daily 补跑 %v, want [09:03:45]", s)
			}
		})
	}
}

// ── 场景三：睡眠后 09:07:23 唤醒，×3 ──────────────────────────────────────────

func TestReplaySleepResume(t *testing.T) {
	for rep := 1; rep <= 3; rep++ {
		t.Run(fmt.Sprintf("rep%d", rep), func(t *testing.T) {
			clock := &replayClock{}
			host := newReplayHost(clock)
			for _, task := range replayTaskTitles() {
				host.setWait(task, true, 0)
			}
			r := newReplayEngine(t, clock, host, replayTasks())
			// 睡前一拍：08:54:45（四任务均未到期）。
			r.nextTick = replayAt(8, 54, 45)
			r.runTicks(t, replayAt(8, 55, 0))
			// 睡眠：进程冻结、ticker 无投递；唤醒后至多一个缓冲信号。
			r.tickOnce(t, replayAt(9, 7, 23))
			r.nextTick = replayAt(9, 7, 53) // ticker 恢复 30s 节拍
			r.runTicks(t, replayAt(9, 9, 0))

			r.dumpTimeline(t, "睡眠08:55→09:07:23唤醒", replayPlanned())

			// 间隔任务迟到 12m23s 补跑一次；daily 迟到 7m23s 补跑；cron 整分消失。
			if a := r.submitTimes("RplIntervalA"); len(a) != 1 || replayFmt(a[0]) != "09:07:23" {
				t.Fatalf("间隔A唤醒后 %v, want [09:07:23]", a)
			}
			if s := r.submitTimes("RplDaily0900"); len(s) != 1 || replayFmt(s[0]) != "09:07:23" {
				t.Fatalf("daily 唤醒后 %v, want [09:07:23]", s)
			}
			if c := r.submitTimes("RplCron0900"); len(c) != 0 {
				t.Fatalf("睡眠跨分 cron 应当日消失, 实际 %v", c)
			}
			for _, l := range r.tickLog {
				if strings.Contains(l, "RplCron0900:due=true") {
					t.Fatalf("唤醒后 cron 仍读 due=true：%s", l)
				}
			}
		})
	}
}

// ── 场景四：提交失败连环扣次（MaxRuns=5；120 秒跨度 vs 210 秒观察窗口） ────────

func TestReplaySubmitFailBudgetDrain(t *testing.T) {
	t.Run("interval5m", func(t *testing.T) {
		clock := &replayClock{}
		host := newReplayHost(clock)
		host.setWait("RplDrain", true, 0)
		host.submitFn = func(task string) bool { return false } // 恒失败
		tasks := []HeartbeatTask{{
			ID: "b1", Title: "RplDrain", Prompt: "replay probe", Interval: "5m", Enabled: true,
			LastRunAt: replayMs(replayAt(8, 50, 0)), MaxRuns: 5,
		}}
		r := newReplayEngine(t, clock, host, tasks)
		r.nextTick = replayAt(9, 0, 0)
		r.runTicks(t, replayAt(9, 3, 30)) // 观察窗口 210s

		r.dumpTimeline(t, "提交失败连环扣次 MaxRuns=5", map[string]time.Time{"RplDrain": replayAt(8, 55, 0)})

		charges := r.host.submits["RplDrain"]
		wantCharges := []string{"09:00:00", "09:00:30", "09:01:00", "09:01:30", "09:02:00"}
		if len(charges) != 5 {
			t.Fatalf("扣次次数 = %d, want 5；时刻 = %v", len(charges), charges)
		}
		for i, w := range wantCharges {
			if got := replayFmt(charges[i]); got != w {
				t.Fatalf("第 %d 次扣次 @ %s, want %s（每 30 秒检查一次）", i+1, got, w)
			}
		}
		if span := charges[4].Sub(charges[0]); span != 120*time.Second {
			t.Fatalf("五次扣减跨度 = %v, want 120s（≠210s 观察窗口本身）", span)
		}
		ft := r.finalTask("RplDrain")
		if ft.Enabled {
			t.Fatal("第 5 次扣次后必须耗尽自停")
		}
		if ft.RunsUsed != 5 || ft.MaxRuns != 5 {
			t.Fatalf("RunsUsed=%d/%d, want 5/5", ft.RunsUsed, ft.MaxRuns)
		}
		if len(ft.RunHistory) != 0 {
			t.Fatalf("空扣不得产生 RunHistory, got %d 条", len(ft.RunHistory))
		}
		if got := replayFmt(time.UnixMilli(ft.LastRunAt)); got != "08:50:00" {
			t.Fatalf("提交失败不得置位 LastRunAt, got %s", got)
		}
		// 观察窗口余段（09:02:30–09:03:30）无新扣次：耗尽即停。
		if n := len(r.host.submits["RplDrain"]); n != 5 {
			t.Fatalf("窗口余段出现额外提交, 共 %d 次", n)
		}
	})

	t.Run("cron0900", func(t *testing.T) {
		// cron 的提交失败连环扣次有分钟门止血：同分内每 tick 重扣，
		// 跨入 09:01 后 TaskDueAt=false 自然停扣（与 interval 全预算耗尽不同）。
		clock := &replayClock{}
		host := newReplayHost(clock)
		host.setWait("RplCronDrain", true, 0)
		host.submitFn = func(task string) bool { return false }
		tasks := []HeartbeatTask{{
			ID: "b2", Title: "RplCronDrain", Prompt: "replay probe", Interval: "0 9 * * *", Enabled: true,
			LastRunAt: replayMs(replayAt(9, 0, 10).AddDate(0, 0, -1)), MaxRuns: 5,
		}}
		r := newReplayEngine(t, clock, host, tasks)
		r.nextTick = replayAt(9, 0, 0)
		r.runTicks(t, replayAt(9, 3, 30))

		r.dumpTimeline(t, "cron提交失败（分钟门止血）", map[string]time.Time{"RplCronDrain": replayAt(9, 0, 0)})

		charges := r.host.submits["RplCronDrain"]
		if len(charges) != 2 {
			t.Fatalf("cron 提交失败扣次 = %d, want 2（09:00:00 与 09:00:30；09:01 起分钟门止血）", len(charges))
		}
		if replayFmt(charges[0]) != "09:00:00" || replayFmt(charges[1]) != "09:00:30" {
			t.Fatalf("cron 扣次时刻 = %v, want [09:00:00 09:00:30]", charges)
		}
		if ft := r.finalTask("RplCronDrain"); ft.RunsUsed != 2 || !ft.Enabled {
			t.Fatalf("cron 止血后 RunsUsed=%d enabled=%v, want 2/true", ft.RunsUsed, ft.Enabled)
		}
	})
}

// ── 场景五：跳过原因对照矩阵（复用现有日志给出可核查原因） ────────────────────

// captureLog 捕获 log 包与 slog 默认 handler 的输出（slog 默认经 log.Default()）。
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(orig) })
	return &buf
}

// skipCase 驱动单任务单路径：09:00:00 起 tick 一拍，返回引擎终态与日志。
func skipCase(t *testing.T, mutate func(r *replay)) (HeartbeatTask, *bytes.Buffer) {
	t.Helper()
	buf := captureLog(t)
	clock := &replayClock{}
	host := newReplayHost(clock)
	host.setWait("RplSkip", true, 0)
	tasks := []HeartbeatTask{{
		ID: "x1", Title: "RplSkip", Prompt: "replay probe", Interval: "5m", Enabled: true,
		LastRunAt: replayMs(replayAt(8, 50, 0)), MaxRuns: 3,
	}}
	r := newReplayEngine(t, clock, host, tasks)
	r.nextTick = replayAt(9, 0, 0)
	if mutate != nil {
		mutate(r)
	}
	r.runTicks(t, replayAt(9, 0, 1))
	r.dumpTimeline(t, "原因对照", map[string]time.Time{"RplSkip": replayAt(8, 55, 0)})
	return r.finalTask("RplSkip"), buf
}

func TestReplaySkipReasonMatrix(t *testing.T) {
	t.Run("notDue", func(t *testing.T) {
		// 未到期：TaskDueAt=false，根本不进执行链（改写 LastRunAt=08:58 → 5m 未到）。
		ft, buf := skipCase(t, func(r *replay) {
			tasks := []HeartbeatTask{{
				ID: "x1", Title: "RplSkip", Prompt: "replay probe", Interval: "5m", Enabled: true,
				LastRunAt: replayMs(replayAt(8, 58, 0)), MaxRuns: 3,
			}}
			if err := r.engine.SaveTasks(tasks); err != nil {
				t.Fatalf("seed: %v", err)
			}
			r.engine.ReloadConfig()
		})
		if ft.RunsUsed != 0 || len(ft.RunHistory) != 0 {
			t.Fatalf("未到期不得执行/扣次: runsUsed=%d history=%d", ft.RunsUsed, len(ft.RunHistory))
		}
		if s := buf.String(); strings.Contains(s, "submit skipped") || strings.Contains(s, "heartbeat]") {
			t.Fatalf("未到期不应产生执行链日志: %q", s)
		}
	})

	t.Run("claimConflict", func(t *testing.T) {
		// 进程内执行位冲突：同一任务上一次触发仍在执行。
		ft, buf := skipCase(t, func(r *replay) {
			if !r.engine.ClaimTask("x1") {
				t.Fatal("precondition: claim must succeed first")
			}
			t.Cleanup(func() { r.engine.ReleaseTask("x1") })
		})
		if ft.RunsUsed != 0 {
			t.Fatalf("claim 冲突不扣次, got %d", ft.RunsUsed)
		}
		if !strings.Contains(buf.String(), "already running") {
			t.Fatalf("缺少可核查的跳过原因日志（already running）: %q", buf.String())
		}
	})

	t.Run("crossProcessLease", func(t *testing.T) {
		// 跨进程文件租约冲突：另一 runtime 持有 run.lock。
		ft, buf := skipCase(t, func(r *replay) {
			release, err := r.engine.TryAcquireTaskLease("x1")
			if err != nil {
				t.Fatalf("precondition: acquire lease: %v", err)
			}
			t.Cleanup(release)
		})
		if ft.RunsUsed != 0 {
			t.Fatalf("租约冲突不扣次, got %d", ft.RunsUsed)
		}
		if !strings.Contains(buf.String(), "already owned by another runtime") {
			t.Fatalf("缺少可核查的跳过原因日志（already owned）: %q", buf.String())
		}
	})

	t.Run("controllerBusy", func(t *testing.T) {
		// 忙碌控制器：检测到但推迟，不扣次（破坏即红：SpendRunBudget 若被挪到
		// busy 检查之前，此断言变红）。
		ft, buf := skipCase(t, func(r *replay) {
			r.host.busy["tab:RplSkip"] = true
		})
		if ft.RunsUsed != 0 {
			t.Fatalf("忙碌 defer 不扣次, got %d", ft.RunsUsed)
		}
		if got := replayFmt(time.UnixMilli(ft.LastRunAt)); got != "08:50:00" {
			t.Fatalf("忙碌 defer 不动 LastRunAt, got %s", got)
		}
		if !strings.Contains(buf.String(), "controller busy") {
			t.Fatalf("缺少可核查的跳过原因日志（controller busy）: %q", buf.String())
		}
	})

	t.Run("noController", func(t *testing.T) {
		// 无控制器：等待预算耗尽（虚拟 60s）defer，不扣次。
		ft, buf := skipCase(t, func(r *replay) {
			r.host.setWait("RplSkip", false, 0)
		})
		if ft.RunsUsed != 0 {
			t.Fatalf("无控制器 defer 不扣次, got %d", ft.RunsUsed)
		}
		if !strings.Contains(buf.String(), "controller not ready") {
			t.Fatalf("缺少可核查的跳过原因日志（controller not ready）: %q", buf.String())
		}
	})

	t.Run("submitFailure", func(t *testing.T) {
		// 真正提交失败：已过承诺点 → 扣次 + LastRunAt 不动 + 无 RunHistory。
		ft, buf := skipCase(t, func(r *replay) {
			r.host.submitFn = func(task string) bool { return false }
		})
		if ft.RunsUsed != 1 {
			t.Fatalf("提交失败必须扣次（触发即计数）, got %d", ft.RunsUsed)
		}
		if got := replayFmt(time.UnixMilli(ft.LastRunAt)); got != "08:50:00" {
			t.Fatalf("提交失败不置位 LastRunAt, got %s", got)
		}
		if len(ft.RunHistory) != 0 {
			t.Fatalf("提交失败不得写入 RunHistory, got %d", len(ft.RunHistory))
		}
		if !strings.Contains(buf.String(), "submit skipped") {
			t.Fatalf("缺少可核查的失败原因日志（submit skipped）: %q", buf.String())
		}
		// 未成功启动不当作成功去重：LastRunAt 未动 → 下个 tick 仍判定到期。
		if !TaskDueAt(ft, replayAt(9, 0, 30)) {
			t.Fatal("提交失败后（LastRunAt 未动）下一 tick 仍应判定到期（重试单列于去重）")
		}
	})
}

// ── 场景六：破坏即红对偶 ──────────────────────────────────────────────────────

// TestReplayCronSameMinuteDedupGuard：同一 cron 计划在同一目标分钟内成功启动
// 至多一次。TaskDueAt 的 cron 同分去重或 LastRunAt 置位若被破坏，本测试变红。
func TestReplayCronSameMinuteDedupGuard(t *testing.T) {
	clock := &replayClock{}
	host := newReplayHost(clock)
	host.setWait("RplCronDedup", true, 0)
	tasks := []HeartbeatTask{{
		ID: "c9", Title: "RplCronDedup", Prompt: "replay probe", Interval: "0 9 * * *", Enabled: true,
		LastRunAt: replayMs(replayAt(9, 0, 10).AddDate(0, 0, -1)),
	}}
	r := newReplayEngine(t, clock, host, tasks)
	r.nextTick = replayAt(9, 0, 15)
	r.runTicks(t, replayAt(9, 1, 0)) // 09:00:15 与 09:00:45 两拍同分

	r.dumpTimeline(t, "cron同分去重守护", map[string]time.Time{"RplCronDedup": replayAt(9, 0, 0)})

	if c := r.submitTimes("RplCronDedup"); len(c) != 1 || replayFmt(c[0]) != "09:00:15" {
		t.Fatalf("同分必须恰好启动一次: %v", c)
	}
	ft := r.finalTask("RplCronDedup")
	if replayFmt(time.UnixMilli(ft.LastRunAt)) != "09:00:15" {
		t.Fatalf("成功启动后 LastRunAt 必须落在本分钟: %s", replayFmt(time.UnixMilli(ft.LastRunAt)))
	}
	// 同分内的下一次判定必须为 false（生产判定函数直读）。
	if TaskDueAt(ft, replayAt(9, 0, 45)) {
		t.Fatal("破坏即红：同分去重失效（TaskDueAt 在本分钟已跑后仍返回 true）")
	}
	if TaskDueAt(ft, replayAt(9, 1, 15)) {
		t.Fatal("破坏即红：跨分后 cron 仍返回 true（分钟门失效）")
	}
}

// TestReplayDeferredPathsNeverCharge：承诺点之前的每一条 defer 出口都不得扣次。
// SpendRunBudget 若被挪到 busy/无控制器/租约检查之前，本测试变红。
func TestReplayDeferredPathsNeverCharge(t *testing.T) {
	deferScenarios := []struct {
		name   string
		mutate func(r *replay)
	}{
		{"busy", func(r *replay) { r.host.busy["tab:RplCharge"] = true }},
		{"noController", func(r *replay) {
			r.host.setWait("RplCharge", false, 0)
		}},
		{"claim", func(r *replay) {
			if !r.engine.ClaimTask("q1") {
				t.Fatal("precondition: claim")
			}
			t.Cleanup(func() { r.engine.ReleaseTask("q1") })
		}},
	}
	for _, sc := range deferScenarios {
		t.Run(sc.name, func(t *testing.T) {
			captureLog(t)
			clock := &replayClock{}
			host := newReplayHost(clock)
			host.setWait("RplCharge", true, 0)
			tasks := []HeartbeatTask{{
				ID: "q1", Title: "RplCharge", Prompt: "replay probe", Interval: "5m", Enabled: true,
				LastRunAt: replayMs(replayAt(8, 50, 0)), MaxRuns: 2,
			}}
			r := newReplayEngine(t, clock, host, tasks)
			r.nextTick = replayAt(9, 0, 0)
			sc.mutate(r)
			r.runTicks(t, replayAt(9, 0, 1))
			if ft := r.finalTask("RplCharge"); ft.RunsUsed != 0 {
				t.Fatalf("%s defer 扣了次（RunsUsed=%d）——承诺点被破坏", sc.name, ft.RunsUsed)
			}
		})
	}
}
