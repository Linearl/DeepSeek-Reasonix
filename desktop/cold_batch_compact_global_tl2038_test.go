package main

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tl2038 验收 2（破坏即红）：Global 路径并发峰值硬断言。50 个任务、调用方
// 传 waveSize=10（超过硬上限）——分批器必须把每批钳到
// coldBatchCompactMaxConcurrency（5），任何时刻在飞任务数超过 5 即红；
// 结果按输入顺序齐全。这就是「现有钉（tl2001 信号量钉）沿用 + Global 路径
// 接线」：tl2001 的钉锁信号量本身，本钉锁分批器不得把批量放大到上限之外。
func TestRunColdBatchCompactWavesConcurrencyCap(t *testing.T) {
	const jobs = 50
	var inFlight, peak atomic.Int64
	input := make([]coldBatchJob, jobs)
	for i := range input {
		input[i] = coldBatchJob{Path: fmt.Sprintf("sess-%02d", i), Title: fmt.Sprintf("job %d", i)}
	}
	results := runColdBatchCompactWaves(input, 10, 0, func(j coldBatchJob) coldBatchSessionResult {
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
	if p := peak.Load(); p > coldBatchCompactMaxConcurrency {
		t.Fatalf("concurrency peak = %d, hard cap = %d — wave sizing escaped the ceiling", p, coldBatchCompactMaxConcurrency)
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

// tl2038 验收 3（破坏即红）：分批唤醒的波次边界。12 个任务、每批 5、批间隔
// 5ms——下一波的第一个任务开始时刻不得早于上一波最后一个任务结束时刻加
// 批间隔（波与波严格不重叠、间隔真实存在）；50 个冷会话同时唤醒的旧世界
// （连续信号量补位或一次性全起）在这里必红。elapsed 下限兜底整批结构。
func TestRunColdBatchCompactWavesWaveBoundaries(t *testing.T) {
	const jobs = 12
	const waveSize = 5
	const interval = 5 * time.Millisecond
	const epsilon = 2 * time.Millisecond // 时钟采样偏差容差（只松下界，不设上界）
	type span struct{ start, end time.Time }
	spans := make([]span, jobs)
	input := make([]coldBatchJob, jobs)
	locator := make(map[string]int, jobs)
	for i := range input {
		input[i] = coldBatchJob{Path: fmt.Sprintf("sess-%02d", i)}
		locator[input[i].Path] = i
	}
	batchStart := time.Now()
	runColdBatchCompactWaves(input, waveSize, interval, func(j coldBatchJob) coldBatchSessionResult {
		s := &spans[locator[j.Path]]
		s.start = time.Now()
		time.Sleep(3 * time.Millisecond)
		s.end = time.Now()
		return coldBatchSessionResult{Path: j.Path, Status: coldBatchStatusCompacted}
	})
	elapsed := time.Since(batchStart)
	waves := (jobs + waveSize - 1) / waveSize
	for w := 1; w < waves; w++ {
		prevEnd := w*waveSize - 1
		curStart := w * waveSize
		lastEnd := spans[prevEnd].end
		if lastEnd.IsZero() {
			t.Fatalf("wave %d last job never recorded an end", w-1)
		}
		firstStart := spans[curStart].start
		if firstStart.Before(lastEnd.Add(interval - epsilon)) {
			t.Fatalf("wave %d started %v after wave %d finished — waves overlap or the batch pause vanished",
				w, firstStart.Sub(lastEnd), w-1)
		}
	}
	// 整批下限：波间隔真实发生的粗粒度证据（不卡上限——压缩耗时不设防）。
	if minElapsed := time.Duration(waves-1) * interval; elapsed < minElapsed-epsilon {
		t.Fatalf("batch elapsed %v, want >= %v (%d waves × pause) — the between-wave pause did not happen", elapsed, minElapsed, waves)
	}
}

// tl2001 验收 6 口径随行：单会话失败不中断 Global 批量——failed 行带原因，
// 其余照常压缩，结果清单一个不少。
func TestRunColdBatchCompactWavesSingleFailureContinues(t *testing.T) {
	input := make([]coldBatchJob, 12)
	for i := range input {
		input[i] = coldBatchJob{Path: fmt.Sprintf("sess-%02d", i)}
	}
	input[7].Path = "boom"
	results := runColdBatchCompactWaves(input, 5, 0, func(j coldBatchJob) coldBatchSessionResult {
		if j.Path == "boom" {
			return coldBatchSessionResult{Path: j.Path, Status: coldBatchStatusFailed, Reason: "provider 500"}
		}
		return coldBatchSessionResult{Path: j.Path, Status: coldBatchStatusCompacted}
	})
	if len(results) != len(input) {
		t.Fatalf("results = %d, want %d — a failure aborted the global batch", len(results), len(input))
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
	if failed != 1 || compacted != 11 {
		t.Fatalf("failed=%d compacted=%d, want 1/11", failed, compacted)
	}
}

// 空候选（全库没有合格冷会话）：零波次、空结果、不 panic。
func TestRunColdBatchCompactWavesEmptyJobs(t *testing.T) {
	results := runColdBatchCompactWaves(nil, 5, time.Second, func(j coldBatchJob) coldBatchSessionResult {
		t.Fatalf("no job should run on an empty candidate list")
		return coldBatchSessionResult{}
	})
	if len(results) != 0 {
		t.Fatalf("results = %d, want 0", len(results))
	}
}

// 批间隔读取口径：默认 30s；env 覆盖合法值生效；非法/负值回默认（绝不静默
// 变成意外值）。
func TestColdBatchCompactWaveInterval(t *testing.T) {
	t.Setenv(coldBatchCompactWaveIntervalEnv, "")
	if got := coldBatchCompactWaveInterval(); got != coldBatchCompactWaveIntervalDefault {
		t.Fatalf("default interval = %v, want %v", got, coldBatchCompactWaveIntervalDefault)
	}
	t.Setenv(coldBatchCompactWaveIntervalEnv, "0s")
	if got := coldBatchCompactWaveInterval(); got != 0 {
		t.Fatalf("zero override = %v, want 0", got)
	}
	t.Setenv(coldBatchCompactWaveIntervalEnv, "250ms")
	if got := coldBatchCompactWaveInterval(); got != 250*time.Millisecond {
		t.Fatalf("override = %v, want 250ms", got)
	}
	t.Setenv(coldBatchCompactWaveIntervalEnv, "not-a-duration")
	if got := coldBatchCompactWaveInterval(); got != coldBatchCompactWaveIntervalDefault {
		t.Fatalf("unparsable override = %v, want the default", got)
	}
	t.Setenv(coldBatchCompactWaveIntervalEnv, "-5s")
	if got := coldBatchCompactWaveInterval(); got != coldBatchCompactWaveIntervalDefault {
		t.Fatalf("negative override = %v, want the default", got)
	}
}

// tl2036 R4 口径在 Global 路径的接线（破坏即红）：压缩模型未配置时 Global
// 批量必须照常启动（回退对话模型），不得沿用 tl2001 项目路径的门口拒绝——
// 若有人把「未配压缩模型即拒绝」搬到本入口，err != nil 即红。批次本体在
// 零候选下即刻完成，守卫放行即全链跑通的证据。
func TestCompactColdSessionsGlobalFallsBackWhenNoCompactModel(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	a := &App{}
	if err := a.CompactColdSessionsGlobal(); err != nil {
		t.Fatalf("global batch must start without a configured compact model (tl2036 R4: serve by the conversation model), got: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for compactColdSessionsRunning.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if compactColdSessionsRunning.Load() {
		t.Fatalf("global batch did not finish (guard stuck) — the background run crashed or deadlocked")
	}
}

// 重入守卫沿用 tl2001 口径：项目批量或全局批量任一在跑时，第二次点击被拒绝
// （不排队），拒绝不清在飞标记。
func TestCompactColdSessionsGlobalRefusesOverlap(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	t.Cleanup(func() { compactColdSessionsRunning.Store(false) })
	compactColdSessionsRunning.Store(true)
	a := &App{}
	err := a.CompactColdSessionsGlobal()
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("overlapping global batch must be refused with an explicit error, got: %v", err)
	}
	if !compactColdSessionsRunning.Load() {
		t.Fatalf("refusal must not clear the in-flight guard set by the running batch")
	}
}
