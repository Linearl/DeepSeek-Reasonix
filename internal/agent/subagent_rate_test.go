package agent

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// TestProgressRateSamplerSteadyAndRuneSSOT verifies the sliding window
// estimates throughput using rune counts via estimateLiveTokensFromRunes (the
// Go TPS-A SSOT), not raw UTF-8 byte length.
func TestProgressRateSamplerSteadyAndRuneSSOT(t *testing.T) {
	t0 := time.Unix(1000, 0)

	// ASCII: 40 runes (= 10 tokens) every 100ms for 1s => 100 tok/s.
	var ascii progressRateSampler
	ascii.add(t0, strings.Repeat("a", 40))
	for i := 1; i <= 10; i++ {
		ascii.add(t0.Add(time.Duration(i)*100*time.Millisecond), strings.Repeat("a", 40))
	}
	if got := ascii.rate(t0.Add(time.Second)); got != 120 { // tl1913 双密度 ASCII 0.3: 40r/100ms=12tok→120 tok/s
		t.Fatalf("ascii rate = %d, want 120", got)
	}

	// CJK: 40 runes (120 UTF-8 bytes) every 100ms for 1s => MUST equal 100 tok/s
	// (runes/4 via estimateLiveTokensFromRunes), NOT 300 tok/s (bytes/4).
	var cjk progressRateSampler
	cjk.add(t0, strings.Repeat("中", 40))
	for i := 1; i <= 10; i++ {
		cjk.add(t0.Add(time.Duration(i)*100*time.Millisecond), strings.Repeat("中", 40))
	}
	if got := cjk.rate(t0.Add(time.Second)); got != 120 { // tl1913 双密度 CJK 0.6 实测 120（rune SSOT）
		t.Fatalf("cjk rate = %d, want 120 (rune SSOT dual-density)", got)
	}
}

// TestProgressRateSamplerMinActiveFloor verifies sub-500ms bursts return 0
// (noise floor aligned with TPS-A / run-strip / compaction).
func TestProgressRateSamplerMinActiveFloor(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var r progressRateSampler
	r.add(t0, strings.Repeat("x", 40))
	for i := 1; i <= 4; i++ {
		r.add(t0.Add(time.Duration(i)*100*time.Millisecond), strings.Repeat("x", 40))
	}
	// Active duration = 400ms < 500ms floor.
	if got := r.rate(t0.Add(400 * time.Millisecond)); got != 0 {
		t.Fatalf("sub-floor rate at 400ms = %d, want 0", got)
	}
	// One more 100ms delta reaches 500ms floor -> 5*40 runes = 50 tokens / 0.5s = 100 tok/s.
	r.add(t0.Add(500*time.Millisecond), strings.Repeat("x", 40))
	if got := r.rate(t0.Add(500 * time.Millisecond)); got != 120 {
		t.Fatalf("rate at 500ms floor = %d, want 120", got)
	}
}

// TestProgressRateSamplerPauseExclusion verifies the >300ms pause rule:
// inter-delta gaps <= 300ms count toward active duration, while gaps > 300ms
// are excluded so stalls/pauses do not dilute active generation speed.
func TestProgressRateSamplerPauseExclusion(t *testing.T) {
	t0 := time.Unix(2000, 0)

	// Stream at 100 tok/s (40 runes / 100ms) for 500ms, pause 1000ms (>300ms),
	// then stream at 100 tok/s for 200ms more. Active = 700ms, rate stays 100
	// (if the 1000ms pause were mistakenly included, rate would drop to ~41).
	var r progressRateSampler
	r.add(t0, strings.Repeat("x", 40))
	for i := 1; i <= 5; i++ {
		r.add(t0.Add(time.Duration(i)*100*time.Millisecond), strings.Repeat("x", 40))
	}
	// 1000ms pause (> 300ms threshold): re-anchors burst, gap excluded.
	r.add(t0.Add(1500*time.Millisecond), strings.Repeat("x", 40))
	r.add(t0.Add(1600*time.Millisecond), strings.Repeat("x", 40))
	r.add(t0.Add(1700*time.Millisecond), strings.Repeat("x", 40))
	if got := r.rate(t0.Add(1700 * time.Millisecond)); got != 120 { // pause excluded
		t.Fatalf("rate across 1000ms pause = %d, want 120 (pause excluded)", got)
	}

	// Exact boundary check: 300ms gap IS included; 301ms gap IS excluded.
	var atBoundary progressRateSampler
	atBoundary.add(t0, strings.Repeat("a", 40))
	atBoundary.add(t0.Add(300*time.Millisecond), strings.Repeat("a", 60)) // 15 tok / 0.3s
	atBoundary.add(t0.Add(600*time.Millisecond), strings.Repeat("a", 60)) // 15 tok / 0.3s -> 30 tok / 0.6s = 50 tok/s
	if got := atBoundary.rate(t0.Add(600 * time.Millisecond)); got != 60 {
		t.Fatalf("300ms boundary rate = %d, want 60 (<=300ms included)", got)
	}

	var overBoundary progressRateSampler
	overBoundary.add(t0, strings.Repeat("a", 40))
	overBoundary.add(t0.Add(301*time.Millisecond), strings.Repeat("a", 60)) // >300ms excluded
	overBoundary.add(t0.Add(602*time.Millisecond), strings.Repeat("a", 60)) // >300ms excluded
	if got := overBoundary.rate(t0.Add(602 * time.Millisecond)); got != 0 {
		t.Fatalf("301ms boundary rate = %d, want 0 (>300ms excluded)", got)
	}
}

// TestProgressRateSamplerSlidingWindowEviction verifies old samples beyond the
// 3000ms window slide out and a silent stall decays cleanly back to 0.
func TestProgressRateSamplerSlidingWindowEviction(t *testing.T) {
	t0 := time.Unix(3000, 0)
	var r progressRateSampler

	// Fast burst for 1s: 80 runes / 100ms = 200 tok/s.
	r.add(t0, strings.Repeat("f", 80))
	for i := 1; i <= 10; i++ {
		r.add(t0.Add(time.Duration(i)*100*time.Millisecond), strings.Repeat("f", 80))
	}
	if got := r.rate(t0.Add(time.Second)); got != 240 {
		t.Fatalf("fast burst rate = %d, want 240", got)
	}

	// Slow steady stream for 3.2s: 20 runes / 100ms = 50 tok/s.
	for i := 11; i <= 42; i++ {
		r.add(t0.Add(time.Duration(i)*100*time.Millisecond), strings.Repeat("s", 20))
	}
	// At t=4.2s, window is [1.2s, 4.2s]: the entire fast burst (<=1.0s) slid out.
	if got := r.rate(t0.Add(4200 * time.Millisecond)); got != 60 {
		t.Fatalf("post-eviction steady rate = %d, want 60", got)
	}

	// Total silence past 3s window decays rate back to 0.
	if got := r.rate(t0.Add(7300 * time.Millisecond)); got != 0 {
		t.Fatalf("stalled rate after >3s silence = %d, want 0", got)
	}
	if r.hasActiveWindow(t0.Add(7300 * time.Millisecond)) {
		t.Fatal("hasActiveWindow must be false after all samples age out")
	}
}

// TestSubagentProgressEmitsTokensPerSecAndDecays verifies the end-to-end
// merger pipeline: streaming deltas populate event.Tool.TokensPerSec on status
// heartbeats, notice deltas do not inflate rate, preview budget trims do not
// lose counted runes, tool/terminal phases emit 0, and stalls decay back to 0.
func TestSubagentProgressEmitsTokensPerSecAndDecays(t *testing.T) {
	clock := newFakeProgressClock(time.Unix(100, 0))
	ch := make(chan event.Event, 256)
	trk := newTestTracker(t, clock, chanSink{ch: ch}, "child-tps")
	trk.running()
	waitEvent(t, ch, "running status")

	wrap := trk.wrap()
	// First reasoning delta opens reasoning phase; stream 10 more deltas at 100ms
	// intervals with 40 runes each (= 100 tok/s) plus notice noise (must not count).
	wrap.Emit(event.Event{Kind: event.Reasoning, Text: strings.Repeat("r", 40)})
	wrap.Emit(event.Event{Kind: event.Notice, Text: strings.Repeat("n", 4000)})
	for i := 1; i <= 12; i++ {
		clock.Advance(100 * time.Millisecond)
		wrap.Emit(event.Event{Kind: event.Reasoning, Text: strings.Repeat("r", 40)})
	}
	// Advance past the 1s heartbeat interval so the merger publishes TokensPerSec.
	clock.Advance(200 * time.Millisecond)

	events := collectFor(t, ch, 120*time.Millisecond)
	var liveTps []int
	for _, e := range events {
		if e.Tool.Name == event.SubagentProgressStatusName && e.Tool.Output == string(subagentPhaseReasoning) && e.Tool.TokensPerSec > 0 {
			liveTps = append(liveTps, e.Tool.TokensPerSec)
		}
		// Preview channels themselves never carry TokensPerSec.
		if e.Tool.Name != event.SubagentProgressStatusName && e.Tool.TokensPerSec != 0 {
			t.Fatalf("non-status progress event %q carried TokensPerSec=%d, want 0", e.Tool.Name, e.Tool.TokensPerSec)
		}
	}
	if len(liveTps) == 0 {
		t.Fatalf("expected at least one reasoning status heartbeat with TokensPerSec > 0, got events=%+v", events)
	}
	if last := liveTps[len(liveTps)-1]; last != 120 { // tl1913 双密度 ×1.2
		t.Fatalf("sampled TokensPerSec = %d, want 120 (notice channel must not inflate)", last)
	}

	// Silence for >3s decays the sliding window back to 0 and emits a 0-rate status.
	for range 4 {
		clock.Advance(time.Second)
	}
	decayEvents := collectFor(t, ch, 120*time.Millisecond)
	sawDecayZero := false
	for _, e := range decayEvents {
		if e.Tool.Name == event.SubagentProgressStatusName && e.Tool.Output == string(subagentPhaseReasoning) && e.Tool.TokensPerSec == 0 {
			sawDecayZero = true
		}
	}
	if !sawDecayZero {
		t.Fatalf("expected status heartbeat to decay TokensPerSec to 0 after >3s silence, got %+v", decayEvents)
	}

	// Resume streaming, then enter tool phase and finish: both tool and terminal
	// status events must carry TokensPerSec == 0.
	wrap.Emit(event.Event{Kind: event.Text, Text: strings.Repeat("t", 40)})
	for range 6 {
		clock.Advance(100 * time.Millisecond)
		wrap.Emit(event.Event{Kind: event.Text, Text: strings.Repeat("t", 40)})
	}
	clock.Advance(500 * time.Millisecond)
	_ = collectFor(t, ch, 80*time.Millisecond)

	wrap.Emit(event.Event{Kind: event.ToolDispatch, Tool: event.Tool{ID: "bash_1", Name: "bash"}})
	clock.Advance(subagentProgressMergeWindow)
	toolEv := waitEvent(t, ch, "tool phase status")
	for toolEv.Tool.Name != event.SubagentProgressStatusName || toolEv.Tool.Output != string(subagentPhaseTool) {
		toolEv = waitEvent(t, ch, "tool phase status")
	}
	if toolEv.Tool.TokensPerSec != 0 {
		t.Fatalf("tool phase status carried TokensPerSec=%d, want 0", toolEv.Tool.TokensPerSec)
	}

	trk.finish(nil, nil)
	var termEv *event.Event
	for _, e := range collectFor(t, ch, 100*time.Millisecond) {
		if e.Tool.Name == event.SubagentProgressStatusName && e.Tool.Output == string(subagentPhaseCompleted) {
			ev := e
			termEv = &ev
		}
	}
	if termEv == nil {
		t.Fatal("missing completed terminal status")
	}
	if termEv.Tool.TokensPerSec != 0 {
		t.Fatalf("terminal status carried TokensPerSec=%d, want 0", termEv.Tool.TokensPerSec)
	}
}

// TestSubagentProgressAttachJobRateForwardsAndGuardsSharedMerger verifies that:
//   1. An owned-merger tracker (single background task) forwards sampled tok/s
//      through jobs.Manager.SetJobRate(job.ID, tps) and surfaces in
//      RunningForSession even when multiple sessions exist (proving
//      findJobLocked("", jobID) resolves the sub-agent's job accurately).
//   2. A shared-merger tracker (fleet child) ignores attachJobRate so one
//      child cannot hijack a shared merger's rateSink.
func TestSubagentProgressAttachJobRateForwardsAndGuardsSharedMerger(t *testing.T) {
	jm := jobs.NewManager(event.Discard)
	defer jm.Close()

	release := make(chan struct{})
	defer close(release)
	// Seed another session's job first to prove findJobLocked("", jobID) picks
	// the exact sub-agent job across sessions.
	other := jm.StartForSession("session-other", "task", "other-job", func(_ context.Context, _ io.Writer) (string, error) {
		<-release
		return "", nil
	})
	target := jm.StartForSessionDetailCall("session-main", "task", "subagent-job", "", "call-sub-1", func(_ context.Context, _ io.Writer) (string, error) {
		<-release
		return "", nil
	})

	clock := newFakeProgressClock(time.Unix(500, 0))
	ch := make(chan event.Event, 128)
	ownedMerger := newSubagentProgressMerger(clock, chanSink{ch: ch}, "call-sub-1")
	defer ownedMerger.Close()
	ownedTrk := &subagentProgressTracker{
		merger:     ownedMerger,
		childID:    "call-sub-1",
		sink:       event.Discard,
		started:    clock.Now(),
		ownsMerger: true,
	}
	ownedTrk.attachJobRate(func(tps int) { jm.SetJobRate(target.ID, tps) })
	ownedTrk.running()
	waitEvent(t, ch, "running status")

	wrap := ownedTrk.wrap()
	wrap.Emit(event.Event{Kind: event.Text, Text: strings.Repeat("a", 40)})
	for range 12 {
		clock.Advance(100 * time.Millisecond)
		wrap.Emit(event.Event{Kind: event.Text, Text: strings.Repeat("a", 40)})
	}
	clock.Advance(200 * time.Millisecond)
	_ = collectFor(t, ch, 120*time.Millisecond)

	var gotTargetTps, gotOtherTps int
	for _, v := range jm.RunningForSession("session-main") {
		if v.ID == target.ID {
			gotTargetTps = v.Tps
		}
	}
	for _, v := range jm.RunningForSession("session-other") {
		if v.ID == other.ID {
			gotOtherTps = v.Tps
		}
	}
	if gotTargetTps != 120 {
		t.Fatalf("target background job view Tps = %d, want 120", gotTargetTps)
	}
	if gotOtherTps != 0 {
		t.Fatalf("other session job view Tps = %d, want 0 (must not cross-contaminate)", gotOtherTps)
	}

	// Dual-fail guard: shared merger (ownsMerger=false, fleet children) must
	// ignore attachJobRate.
	var mu sync.Mutex
	sharedCalled := false
	sharedTrk := newTestTracker(t, clock, event.Discard, "fleet-child-1")
	sharedTrk.attachJobRate(func(int) {
		mu.Lock()
		sharedCalled = true
		mu.Unlock()
	})
	if sharedTrk.merger.rateSink != nil {
		t.Fatal("shared merger must ignore attachJobRate")
	}
	mu.Lock()
	if sharedCalled {
		mu.Unlock()
		t.Fatal("shared merger rateSink must never be called")
	}
	mu.Unlock()
}

// TestSubagentProgressRateSurvivesPreviewTrim verifies that runes trimmed by
// the 8 KiB per-child preview budget are still counted by the rate sampler.
func TestSubagentProgressRateSurvivesPreviewTrim(t *testing.T) {
	clock := newFakeProgressClock(time.Unix(700, 0))
	ch := make(chan event.Event, 128)
	trk := newTestTracker(t, clock, chanSink{ch: ch}, "child-trim")
	trk.running()
	waitEvent(t, ch, "running status")

	wrap := trk.wrap()
	// 1200 CJK runes = 3600 UTF-8 bytes per chunk; 10 chunks exceed the 8 KiB
	// preview cap, forcing trimToBudgetLocked while producing 300 tok / 100ms = 3000 tok/s.
	chunk := strings.Repeat("字", 1200)
	wrap.Emit(event.Event{Kind: event.Text, Text: chunk})
	for range 12 {
		clock.Advance(100 * time.Millisecond)
		wrap.Emit(event.Event{Kind: event.Text, Text: chunk})
	}
	clock.Advance(200 * time.Millisecond)

	var maxTps int
	for _, e := range collectFor(t, ch, 120*time.Millisecond) {
		if e.Tool.Name == event.SubagentProgressStatusName && e.Tool.TokensPerSec > maxTps {
			maxTps = e.Tool.TokensPerSec
		}
	}
	if maxTps != 3600 {
		t.Fatalf("post-trim TokensPerSec = %d, want 3600 (trimmed runes must still count)", maxTps)
	}
}

type pacedStreamProvider struct {
	chunks  int
	delay   time.Duration
	payload string
	hold    chan struct{}
}

func (p *pacedStreamProvider) Name() string { return "paced-stream" }

func (p *pacedStreamProvider) Stream(ctx context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	ch := make(chan provider.Chunk, p.chunks+2)
	go func() {
		defer close(ch)
		for i := range p.chunks {
			if i > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(p.delay):
				}
			}
			ch <- provider.Chunk{Type: provider.ChunkText, Text: p.payload}
		}
		if p.hold != nil {
			select {
			case <-p.hold:
			case <-ctx.Done():
				return
			}
		}
		ch <- provider.Chunk{Type: provider.ChunkDone}
	}()
	return ch, nil
}

// TestRunProfileSpecBackgroundTaskPopulatesJobRate exercises the real
// RunProfileSpec(RunInBackground=true) wiring in task.go end-to-end: both the
// ToolProgress status stream (surface ⑥) and jobs.Manager.RunningForSession
// (surface ⑦ via SetJobRate -> findJobLocked("", jobID)) must observe live
// TokensPerSec > 0 while the background sub-agent streams.
func TestRunProfileSpecBackgroundTaskPopulatesJobRate(t *testing.T) {
	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	rec := &recordSink{}

	hold := make(chan struct{})
	prov := &pacedStreamProvider{
		chunks:  14,
		delay:   100 * time.Millisecond,
		payload: strings.Repeat("a", 40),
		hold:    hold,
	}
	task := newTestTaskTool(t, prov, tool.NewRegistry(), "sys", "", "", nil)

	ctx := withCallContext(context.Background(), "bg-call-1", rec, nil, false)
	ctx = WithParentSession(ctx, "sess-bg-tps")
	ctx = jobs.WithSession(jobs.WithManager(ctx, jm), "sess-bg-tps")

	out, err := task.RunProfileSpec(ctx, ProfileExecSpec{
		Task:   TaskSpec{Objective: "stream in background", Description: "bg tps test"},
		Grant:  CapabilityGrant{AllowNoTools: true},
		Worker: WorkerSpec{Kind: "task", Name: "task", SystemPrompt: "sys"},
		Sched:  SchedulerPolicy{RunInBackground: true},
	})
	if err != nil {
		t.Fatalf("RunProfileSpec background: %v", err)
	}
	if !strings.Contains(out, "Started background task") {
		t.Fatalf("unexpected background output: %q", out)
	}

	// Poll RunningForSession until the live job reports Tps > 0.
	deadline := time.Now().Add(4 * time.Second)
	var observedJobTps int
	for time.Now().Before(deadline) {
		for _, v := range jm.RunningForSession("sess-bg-tps") {
			if v.Kind == "task" && v.Tps > 0 {
				observedJobTps = v.Tps
				break
			}
		}
		if observedJobTps > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(hold)

	if observedJobTps <= 0 {
		t.Fatalf("background job view Tps never became positive (got %d)", observedJobTps)
	}

	// Wait for completion and verify ToolProgress status events also carried TokensPerSec > 0.
	waitDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(waitDeadline) && jm.HasUnfinishedForSession("sess-bg-tps") {
		time.Sleep(30 * time.Millisecond)
	}
	var observedEventTps int
	for _, e := range rec.kinds(event.ToolProgress) {
		if e.Tool.Name == event.SubagentProgressStatusName && e.Tool.TokensPerSec > observedEventTps {
			observedEventTps = e.Tool.TokensPerSec
		}
	}
	if observedEventTps <= 0 {
		t.Fatalf("background ToolProgress status events never carried TokensPerSec > 0")
	}
}
