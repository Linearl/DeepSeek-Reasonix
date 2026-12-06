package main

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

// tl2001 验收 2：三条件筛选表驱动。两条对偶（冷却内的大会话不压 / 超冷却的
// 小会话不压）就在表里——任一条件单独成立都不足以入选，破坏即红。
func TestColdBatchCompactSelection(t *testing.T) {
	const kb = int64(1024)
	// 整秒固定时钟：毫秒时间戳往返无截断，「恰好等于阈值」边界才可构造。
	now := time.Unix(1_700_000_000, 0)
	longAgo := now.Add(-200 * time.Hour).UnixMilli()
	recent := now.Add(-1 * time.Hour).UnixMilli()
	cases := []struct {
		name           string
		lastActivityAt int64
		sizeBytes      int64
		idleHours      int
		minBytes       int64
		want           bool
		wantReason     string
	}{
		{
			name:           "eligible: past cooldown and above floor",
			lastActivityAt: longAgo, sizeBytes: 500 * kb, idleHours: 144, minBytes: 400 * kb,
			want: true, wantReason: "eligible",
		},
		{
			// 对偶 ①：冷却时间内的大会话不压（体积条件不豁免冷却条件）。
			name:           "duel A: huge but inside cooldown window",
			lastActivityAt: recent, sizeBytes: 5 << 20, idleHours: 144, minBytes: 400 * kb,
			want: false, wantReason: "not idle past the cooldown",
		},
		{
			// 对偶 ②：超冷却时间的小会话不压（过短对话不值得压）。
			name:           "duel B: cold but tiny",
			lastActivityAt: longAgo, sizeBytes: 100 * kb, idleHours: 144, minBytes: 400 * kb,
			want: false, wantReason: "context under the size floor",
		},
		{
			// 边界：空闲恰好等于冷却阈值 → 不压（严格大于才入选）。
			name:           "boundary: idle exactly at threshold",
			lastActivityAt: now.Add(-144 * time.Hour).UnixMilli(), sizeBytes: 500 * kb, idleHours: 144, minBytes: 400 * kb,
			want: false, wantReason: "not idle past the cooldown",
		},
		{
			// 边界：体积恰好等于门限 → 压（< 才算 under floor）。
			name:           "boundary: size exactly at floor",
			lastActivityAt: longAgo, sizeBytes: 400 * kb, idleHours: 144, minBytes: 400 * kb,
			want: true, wantReason: "eligible",
		},
		{
			name:           "no activity stamp",
			lastActivityAt: 0, sizeBytes: 500 * kb, idleHours: 144, minBytes: 400 * kb,
			want: false, wantReason: "no activity stamp",
		},
		{
			name:           "invalid config: idleHours zero",
			lastActivityAt: longAgo, sizeBytes: 500 * kb, idleHours: 0, minBytes: 400 * kb,
			want: false, wantReason: "invalid config",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := coldBatchCompactSelection(now, tc.lastActivityAt, tc.sizeBytes, tc.idleHours, tc.minBytes)
			if got != tc.want || reason != tc.wantReason {
				t.Fatalf("coldBatchCompactSelection = (%v, %q), want (%v, %q)", got, reason, tc.want, tc.wantReason)
			}
		})
	}
}

// tl2001 验收 5（破坏即红）：并发峰值硬上限。16 个任务、上限 5 —— 任何时刻
// 在飞任务数不得超过 5（观察到的峰值超 5 即红）；结果按输入顺序齐全。
func TestRunColdBatchCappedConcurrency(t *testing.T) {
	const jobs = 16
	const limit = coldBatchCompactMaxConcurrency
	var inFlight, peak atomic.Int64
	input := make([]coldBatchJob, jobs)
	for i := range input {
		input[i] = coldBatchJob{Path: fmt.Sprintf("sess-%02d", i), Title: fmt.Sprintf("job %d", i)}
	}
	results := runColdBatchCapped(input, limit, func(j coldBatchJob) coldBatchSessionResult {
		cur := inFlight.Add(1)
		for {
			p := peak.Load()
			if cur <= p || peak.CompareAndSwap(p, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		// 交出调度权，放大并发窗口，让超限一定有机会暴露。
		time.Sleep(2 * time.Millisecond)
		return coldBatchSessionResult{Path: j.Path, Title: j.Title, Status: coldBatchStatusCompacted}
	})
	if p := peak.Load(); p > limit {
		t.Fatalf("concurrency peak = %d, cap = %d — semaphore broken", p, limit)
	}
	if len(results) != jobs {
		t.Fatalf("results = %d, want %d", len(results), jobs)
	}
	for i, r := range results {
		if r.Status != coldBatchStatusCompacted || r.Path != input[i].Path {
			t.Fatalf("result[%d] = %+v, want compacted %s (order or completion lost)", i, r, input[i].Path)
		}
	}
}

// tl2001 验收 6（破坏即红）：单会话失败不中断批量——一个 failed 行，其余
// 照常压缩，结果清单一个不少。
func TestRunColdBatchCappedSingleFailureContinues(t *testing.T) {
	input := []coldBatchJob{
		{Path: "a"}, {Path: "boom"}, {Path: "c"}, {Path: "d"},
	}
	results := runColdBatchCapped(input, 4, func(j coldBatchJob) coldBatchSessionResult {
		if j.Path == "boom" {
			return coldBatchSessionResult{Path: j.Path, Status: coldBatchStatusFailed, Reason: "provider 500"}
		}
		return coldBatchSessionResult{Path: j.Path, Status: coldBatchStatusCompacted}
	})
	if len(results) != len(input) {
		t.Fatalf("results = %d, want %d — a failure aborted the batch", len(results), len(input))
	}
	var failed, compacted int
	for _, r := range results {
		switch r.Status {
		case coldBatchStatusFailed:
			failed++
			if r.Reason == "" {
				t.Fatalf("failed row %q carries no reason", r.Path)
			}
		case coldBatchStatusCompacted:
			compacted++
		}
	}
	if failed != 1 || compacted != 3 {
		t.Fatalf("failed=%d compacted=%d, want 1/3", failed, compacted)
	}
}

// tl2036 R4（翻转 tl2001 验收 4，破坏即红）：未配冷压缩模型时右键批量
// 不再拒绝——直接启动并用对话模型压（agent 侧冷道缺省回退对话目的地，
// 与 TestHotCompactWithoutCompactModelUnchanged 同一缺省形态）。若有人把
// tl2001 的门口拒绝接回来，这里 err != nil 即红。验收 3 的确定性代理面。
func TestCompactColdSessionsFallsBackToConversationModel(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	t.Cleanup(func() { compactColdSessionsRunning.Store(false) })
	// 零值 App：无会话、无 wails ctx（emit 全部空操作），批量空跑一轮即收尾。
	a := &App{registry: desktopremote.NewRegistry()}
	if err := a.CompactColdSessionsForProject(t.TempDir()); err != nil {
		t.Fatalf("batch refused without a configured compact model — the tl2001 door rejection must stay retired (tl2036 R4): %v", err)
	}
	// 批量在后台跑完（守卫释放=整批收尾）：轮询等守卫回落，超时即红。
	deadline := time.Now().Add(5 * time.Second)
	for compactColdSessionsRunning.Load() {
		if time.Now().After(deadline) {
			t.Fatal("batch never finished — the running guard stayed set past the deadline")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 重入守卫：一批在跑时第二次点击被拒绝（不排队），拒绝同样放行守卫标记。
func TestCompactColdSessionsRefusesOverlap(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	t.Cleanup(func() { compactColdSessionsRunning.Store(false) })
	compactColdSessionsRunning.Store(true)
	a := &App{registry: desktopremote.NewRegistry()}
	err := a.CompactColdSessionsForProject(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("overlapping batch must be refused with an explicit error, got: %v", err)
	}
	if !compactColdSessionsRunning.Load() {
		t.Fatalf("refusal must not clear the in-flight guard set by the running batch")
	}
}

// tl2001 验收 3 后半：阈值拨盘改后，批量读取的是生效值（0=内置默认，
// 存储值原样跟随）——把 config 两条 setter 和批量的取数口径钉在一条链上。
func TestColdBatchThresholdsLiveRead(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		t.Fatalf("fresh config load: %v (%v)", cfg, err)
	}
	if got := config.ColdBatchCompactEffectiveIdleHours(cfg); got != config.ColdBatchCompactIdleHoursDefault {
		t.Fatalf("fresh idle hours = %d, want built-in default %d", got, config.ColdBatchCompactIdleHoursDefault)
	}
	if got := config.ColdBatchCompactEffectiveMinBytes(cfg); got != config.ColdBatchCompactMinBytesDefault {
		t.Fatalf("fresh min bytes = %d, want built-in default %d", got, config.ColdBatchCompactMinBytesDefault)
	}
	if err := cfg.SetColdBatchCompactIdleHours(48); err != nil {
		t.Fatalf("set 48h: %v", err)
	}
	if err := cfg.SetColdBatchCompactMinBytes(2 << 20); err != nil {
		t.Fatalf("set 2MiB: %v", err)
	}
	if got := config.ColdBatchCompactEffectiveIdleHours(cfg); got != 48 {
		t.Fatalf("idle hours after set = %d, want 48 (filter threshold must follow the dial)", got)
	}
	if got := config.ColdBatchCompactEffectiveMinBytes(cfg); got != 2<<20 {
		t.Fatalf("min bytes after set = %d, want %d", got, int64(2<<20))
	}
	// selection 端对拨盘的真实敏感性：同一会话在 144h 档不合格、48h 档合格。
	now := time.Now()
	activity := now.Add(-72 * time.Hour).UnixMilli()
	if ok, _ := coldBatchCompactSelection(now, activity, 500*1024, 144, 400*1024); ok {
		t.Fatalf("72h-old session must not pass a 144h cooldown")
	}
	if ok, reason := coldBatchCompactSelection(now, activity, 500*1024, 48, 400*1024); !ok {
		t.Fatalf("72h-old session must pass a 48h cooldown, reason=%q", reason)
	}
}

// 并发守卫本身不能被同步入口泄漏：成功拒绝路径（root 为空）同样放行标记。
func TestCompactColdSessionsEmptyRootReleases(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	a := &App{registry: desktopremote.NewRegistry()}
	if err := a.CompactColdSessionsForProject("   "); err == nil {
		t.Fatalf("empty workspace root must be refused")
	}
	if compactColdSessionsRunning.Load() {
		t.Fatalf("refused batch must release the running guard")
	}
}
