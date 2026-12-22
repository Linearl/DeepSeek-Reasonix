package agent

// tl2370 分段压缩保底③：进度卡区分计划段、实际请求和最终应用结果。
//
// 对偶破坏面（先在旧实现上跑红再修，判据见各测试头注）：
//   ① 末编号倒推（旧 segmentSplit 追加 + lastSegmentID()−1）：并发双父段
//      交错拆分时左右互换或指向别家子段——TestSegmentSplitConcurrentOwnership
//      在并发屏障下断言同锁返回编号与 Parent 链（旧实现红）。
//   ② 字符计量（旧 estimateMessagesTokens 输入读数）：与规划尺
//      estimatedPromptTokens 倍数随内容漂（20261219 诊断 §4.6：800 单元
//      ASCII 规划 125,097 vs 事件 499,944）——TestSegmentTokensMatchPlanning
//      Caliber 逐段断言与规划口径逐字相等（旧实现红）。
//
// 验收矩阵：3 轮×4 段×1 合并=12 段 15 请求；15/15 后合并失败（总发送=wire
// 实测计数，段数不得混作请求数、不得标已应用）；新规划 6 段+1 合并=7 请求；
// 单发/复用不重发/取消/失败/缺尾/提交拒绝逐一核对；迟到事件不得改写终态。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2370CollectingSink collects emitted events for assertions.
type tl2370CollectingSink struct {
	mu     sync.Mutex
	events []event.Event
}

func (s *tl2370CollectingSink) Emit(e event.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *tl2370CollectingSink) snapshot() []event.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]event.Event(nil), s.events...)
}

// tl2370Reply is one scripted provider reply: text for success; mergeFail
// (when set) fails MERGE-shaped requests only (fragments stay healthy).
type tl2370Reply struct {
	text      string
	mergeFail error
}

// tl2370StubProvider replays replies per call; the last one repeats. Merge
// requests carry mergeBriefingLead — a scripted mergeFail turns them into a
// trusted shared-window overflow (provider.AsContextLimitError classifies it
// as a size failure, so the merge degrade ladder owns the recovery while the
// fragments finish cleanly).
type tl2370StubProvider struct {
	mu       sync.Mutex
	window   int
	replies  []tl2370Reply
	calls    int
	requests []provider.Request
}

func (p *tl2370StubProvider) Name() string { return "tl2370-stub" }

func (p *tl2370StubProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return provider.ContextBudgetPolicy{
		WindowMode: provider.ContextWindowShared, AutoOutputTokens: 8192,
		MaxOutputTokens: 32768, LimitMode: provider.OutputLimitOmitWhenSafe,
	}
}

func (p *tl2370StubProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	cp := req
	cp.Messages = append([]provider.Message(nil), req.Messages...)
	p.requests = append(p.requests, cp)
	i := p.calls
	if i >= len(p.replies) {
		i = len(p.replies) - 1
	}
	reply := p.replies[i]
	p.calls++
	isMerge := requestContains(req, mergeBriefingLead)
	p.mu.Unlock()
	ch := make(chan provider.Chunk, 4)
	if isMerge && reply.mergeFail != nil {
		ch <- provider.Chunk{Type: provider.ChunkError, Err: reply.mergeFail}
		close(ch)
		return ch, nil
	}
	ch <- provider.Chunk{Type: provider.ChunkText, Text: reply.text}
	ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: &provider.Usage{
		PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150, RequestCount: 1,
	}}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func (p *tl2370StubProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *tl2370StubProvider) wireRequests() []provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.Request(nil), p.requests...)
}

func tl2370Agent(t *testing.T, prov provider.Provider, window int, sink event.Sink) *Agent {
	t.Helper()
	return New(prov, tool.NewRegistry(), NewSession("sys"), Options{
		ContextWindow: window, CompactRatio: 0.8, RecentKeep: 2, ArchiveDir: t.TempDir(),
	}, sink)
}

func tl2370Chunk(unitChars, units int) []provider.Message {
	msgs := make([]provider.Message, 0, units)
	for i := 0; i < units; i++ {
		msgs = append(msgs, provider.Message{Role: provider.RoleUser, Content: strings.Repeat("word ", unitChars/5)})
	}
	return msgs
}

// ── 破坏即红①：并发双父段交错拆分，左右编号与归属必须在同一锁内确定 ────────

// TestSegmentSplitConcurrentOwnership returns the two child IDs under the same
// lock the insert runs in: each returned ID maps 1:1 to the inserted child of
// THIS parent (Parent link + message shape), left = right−1, and no other
// worker's split can interleave between allocation and use. 破坏即红①：旧实现
// 在锁外用 lastSegmentID()/−1 倒推，屏障并发下左右互换或指向别家子段（本测试
// 对旧实现形态为红；overlay 复核见交付回执）。偶发面 ×3（20261216 口径）。
func TestSegmentSplitConcurrentOwnership(t *testing.T) {
	for attempt := 1; attempt <= 3; attempt++ {
		t.Run(fmt.Sprintf("attempt-%d", attempt), func(t *testing.T) {
			a := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, event.Discard)
			run := newChunkedSummaryRun(a)
			chunks := [][]provider.Message{tl2370Chunk(100, 3), tl2370Chunk(100, 3)}
			run.initSegments(chunks)

			const (
				parentA = 1
				parentB = 2
			)
			var (
				idsA, idsB [2]int
				start      = make(chan struct{})
				done       = make(chan struct{}, 2)
			)
			split := func(parent, leftUnits, rightUnits int, out *[2]int) {
				<-start
				l, r := run.segmentSplit(parent, leftUnits, rightUnits, leftUnits*100, rightUnits*100)
				out[0], out[1] = l, r
				done <- struct{}{}
			}
			go split(parentA, 1, 2, &idsA)
			go split(parentB, 2, 1, &idsB)
			close(start)
			<-done
			<-done

			snapshot := run.snapshotForTest()
			check := func(parent int, ids [2]int, leftUnits, rightUnits int) {
				t.Helper()
				if ids[0] <= 0 || ids[1] != ids[0]+1 {
					t.Fatalf("parent %d: returned ids %v, want left/right consecutive (left=right-1)", parent, ids)
				}
				left := findSegment(snapshot, ids[0])
				right := findSegment(snapshot, ids[1])
				if left == nil || right == nil {
					t.Fatalf("parent %d: returned ids %v not present in the segment list", parent, ids)
				}
				if left.Parent != parent || right.Parent != parent {
					t.Fatalf("parent %d: child parent links = %d/%d, want %d/%d (归属错位=旧倒推形态)", parent, left.Parent, right.Parent, parent, parent)
				}
				if left.Messages != leftUnits || right.Messages != rightUnits {
					t.Fatalf("parent %d: left/right messages = %d/%d, want %d/%d (左右互换形态)", parent, left.Messages, right.Messages, leftUnits, rightUnits)
				}
				if left.Status != "pending" || right.Status != "pending" {
					t.Fatalf("parent %d: fresh children must be pending, got %s/%s", parent, left.Status, right.Status)
				}
				// 来源顺序：子段紧跟父段原位，后续兄弟仍在它们之后。
				pi, li, ri := indexOfSeg(snapshot, parent), indexOfSeg(snapshot, ids[0]), indexOfSeg(snapshot, ids[1])
				if pi < 0 || li != pi+1 || ri != pi+2 {
					t.Fatalf("parent %d: list positions parent=%d left=%d right=%d, want children at parent+1/parent+2 (来源顺序)", parent, pi, li, ri)
				}
			}
			check(parentA, idsA, 1, 2)
			check(parentB, idsB, 2, 1)
			if idsA[0] == idsB[0] || idsA[1] == idsB[1] {
				t.Fatalf("two concurrent splits produced colliding ids: A=%v B=%v", idsA, idsB)
			}
			// 父段退役且明细可追溯。
			for _, seg := range snapshot {
				if seg.Index == parentA || seg.Index == parentB {
					if seg.Status != "split" {
						t.Fatalf("parent %d must retire as split, got %s", seg.Index, seg.Status)
					}
				}
			}
			if run.statsForTest().SplitCount != 2 {
				t.Fatalf("SplitCount = %d, want 2 (运行时拆分计数)", run.statsForTest().SplitCount)
			}
		})
	}
}

// TestSegmentSplitParentCannotReceiveCompletion: the retired parent must never
// take a child's completion event (segmentLocked refuses split rows), and the
// children keep their own state.
func TestSegmentSplitParentCannotReceiveCompletion(t *testing.T) {
	a := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, event.Discard)
	run := newChunkedSummaryRun(a)
	run.initSegments([][]provider.Message{tl2370Chunk(100, 4)})
	left, right := run.segmentSplit(1, 2, 2, 200, 200)
	if left == 0 {
		t.Fatal("segmentSplit returned no ids for a live parent")
	}
	run.segmentRunning(left)
	run.segmentDone(left, 100)
	// 父段的完成/运行事件全部无效：状态停在 split。
	run.segmentRunning(1)
	run.segmentDone(1, 999)
	snapshot := run.snapshotForTest()
	parent := findSegment(snapshot, 1)
	if parent == nil || parent.Status != "split" {
		t.Fatalf("parent status = %v, want split (不能再领子段完成事件)", parent)
	}
	if seg := findSegment(snapshot, left); seg == nil || seg.Status != "done" || seg.OutputTokens != 100 {
		t.Fatalf("left child state = %+v, want done/100", seg)
	}
	if seg := findSegment(snapshot, right); seg == nil || seg.Status != "pending" {
		t.Fatalf("right child state = %+v, want pending (不受左段事件影响)", seg)
	}
	if n := run.validSegmentCountForTest(); n != 2 {
		t.Fatalf("valid segment count = %d, want 2 (父段退出有效段计数)", n)
	}
}

// ── 破坏即红②：分段输入读数与规划口径逐字相等 ──────────────────────────────

// TestSegmentTokensMatchPlanningCaliber: per-segment input tokens must equal
// the SAME ruler the splitter priced the chunk with (Agent.estimatedPromptTokens
// — the calibrated window-comparable ruler). 破坏即红②：旧实现用
// estimateMessagesTokens（字符启发式，倍数随内容漂移——诊断 §4.6 的
// 125,097 vs 499,944），任何 CJK/工具消息上与规划尺不等即红。
// 800 单元 ASCII 批 + 中文/工具/混合内容各一批。
func TestSegmentTokensMatchPlanningCaliber(t *testing.T) {
	a := tl2370Agent(t, &tl2370StubProvider{window: 400_000}, 400_000, event.Discard)

	ascii := make([]provider.Message, 0, 800)
	for i := 0; i < 800; i++ {
		ascii = append(ascii, provider.Message{Role: provider.RoleUser, Content: strings.Repeat("ascii word ", 250)}) // 2500 chars
	}
	cjk := make([]provider.Message, 0, 60)
	for i := 0; i < 60; i++ {
		cjk = append(cjk, provider.Message{Role: provider.RoleUser, Content: strings.Repeat("压缩内容", 400)})
	}
	mixed := make([]provider.Message, 0, 120)
	for i := 0; i < 120; i++ {
		if i%4 == 0 {
			mixed = append(mixed, provider.Message{
				Role: provider.RoleAssistant,
				ToolCalls: []provider.ToolCall{{
					ID: fmt.Sprintf("call-%d", i), Name: "read_file",
					Arguments: `{"path":"src/compaction.go"}`,
				}},
			})
			continue
		}
		mixed = append(mixed, provider.Message{Role: provider.RoleUser, Content: strings.Repeat("mixed 内容 ", 900)})
	}

	batches := map[string][]provider.Message{"ascii-800": ascii, "cjk": cjk, "mixed-tools": mixed}
	for name, fold := range batches {
		t.Run(name, func(t *testing.T) {
			chunks := a.splitExtractChunks(fold, extractChunkOverlapTokens, a.extractChunkSizes())
			if len(chunks) < 2 {
				t.Fatalf("fixture split = %d chunks, want ≥2", len(chunks))
			}
			run := newChunkedSummaryRun(a)
			run.initSegments(chunks)
			snapshot := run.snapshotForTest()
			if len(snapshot) != len(chunks) {
				t.Fatalf("segment rows = %d, want %d", len(snapshot), len(chunks))
			}
			for i, seg := range snapshot {
				want := a.estimatedPromptTokens(chunks[i])
				if seg.Tokens != want {
					t.Fatalf("chunk %d: segment tokens = %d, want planning caliber %d (字符计量回归即红)", i, seg.Tokens, want)
				}
			}
		})
	}
}

// ── 运行统计：实际发送（wire 实测）与逻辑调用分开计数 ────────────────────────

// TestChunkedRunStatsCountActualSends: the rate-limit resume re-sends the same
// content — one extra actual send AND one retry; a pre-cancelled logical call
// sends nothing.
func TestChunkedRunStatsCountActualSends(t *testing.T) {
	old := summaryRateLimitWaitDefault
	summaryRateLimitWaitDefault = 1
	t.Cleanup(func() { summaryRateLimitWaitDefault = old })

	prov := &tl2370StubProvider{window: 1_000_000, replies: []tl2370Reply{{text: "- goal: ok"}}}
	a := tl2370Agent(t, prov, 1_000_000, event.Discard)
	run := newChunkedSummaryRun(a)

	// 一次 429：逻辑调用 2 次，实际发送 2 次，其中重试 1。
	run.initSegments([][]provider.Message{tl2370Chunk(100, 2)})
	// stub 首调用返回 429：用独立 stub 更直接——这里直接驱动 summarize 两形态。
	rlProv := &tl429OnceProvider{inner: &tl2370StubProvider{window: 1_000_000, replies: []tl2370Reply{{text: "- goal: ok"}}}}
	a2 := tl2370Agent(t, rlProv, 1_000_000, event.Discard)
	run2 := newChunkedSummaryRun(a2)
	run2.initSegments([][]provider.Message{tl2370Chunk(100, 2)})
	res, err := run2.summarizeSegment(context.Background(), tl2370Chunk(100, 2), "inst", 0)
	if err != nil {
		t.Fatalf("rate-limited summarize should resume and succeed: %v", err)
	}
	if strings.TrimSpace(res.Text) == "" {
		t.Fatal("empty digest after resume")
	}
	stats := run2.statsForTest()
	if stats.SegmentRequests != 2 {
		t.Fatalf("SegmentRequests = %d, want 2 (初发+429 续发都到达 wire)", stats.SegmentRequests)
	}
	if stats.RetryRequests != 1 {
		t.Fatalf("RetryRequests = %d, want 1 (同内容重发=重试子集)", stats.RetryRequests)
	}
	if run2.calls != 2 {
		t.Fatalf("logical calls = %d, want 2 (逻辑调用与实际发送分列)", run2.calls)
	}

	// 取消：ctx 已取消的逻辑调用不发送、不计数（缺数据≠推算）。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := run.statsForTest()
	if _, err := run.summarizeSegment(ctx, tl2370Chunk(100, 2), "inst", 0); err == nil {
		t.Fatal("cancelled summarize must fail")
	}
	after := run.statsForTest()
	if after.SegmentRequests != before.SegmentRequests {
		t.Fatalf("cancelled call must not count a send: %d → %d", before.SegmentRequests, after.SegmentRequests)
	}
}

// tl429OnceProvider fails the FIRST stream with a 429 then delegates.
type tl429OnceProvider struct {
	inner  *tl2370StubProvider
	failed bool
	mu     sync.Mutex
}

func (p *tl429OnceProvider) Name() string { return "tl429-once" }

func (p *tl429OnceProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return p.inner.ContextBudgetPolicy()
}

func (p *tl429OnceProvider) Stream(ctx context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	first := !p.failed
	p.failed = true
	p.mu.Unlock()
	if first {
		ch := make(chan provider.Chunk, 1)
		ch <- provider.Chunk{Type: provider.ChunkError, Err: errors.New("provider returned status 429 too many requests")}
		close(ch)
		return ch, nil
	}
	return p.inner.Stream(ctx, req)
}

// ── 阶段与事件面 ─────────────────────────────────────────────────────────────

// TestChunkedPassStageSequence: the progress stream carries the stage ladder
// segments → segments_done → merging → committing, and the stats ride the
// same events.
func TestChunkedPassStageSequence(t *testing.T) {
	sink := &tl2370CollectingSink{}
	prov := &tl2370StubProvider{window: 1_000_000, replies: []tl2370Reply{{text: "- goal: digest"}}}
	a := tl2370Agent(t, prov, 1_000_000, sink)

	chunks := make([][]provider.Message, 0, 3)
	for i := 0; i < 3; i++ {
		chunks = append(chunks, tl2370Chunk(200, 4))
	}
	a.compactionLiveBegin("manual", 1)
	defer a.compactionLiveStop()
	run := newChunkedSummaryRun(a)
	if _, err := a.summarizeExtractChunks(context.Background(), chunks, "", nil, run); err != nil {
		t.Fatalf("summarizeExtractChunks: %v", err)
	}
	run.setStage(compactionStageCommitting)

	stages := []string{}
	var lastStats *event.CompactionRunStats
	for _, e := range sink.snapshot() {
		if e.Kind != event.CompactionProgress {
			continue
		}
		if e.Compaction.Stage != "" && (len(stages) == 0 || stages[len(stages)-1] != e.Compaction.Stage) {
			stages = append(stages, e.Compaction.Stage)
		}
		if e.Compaction.Stats != nil {
			lastStats = e.Compaction.Stats
		}
	}
	want := []string{compactionStageSegments, compactionStageSegmentsDone, compactionStageMerging, compactionStageCommitting}
	if len(stages) < len(want) {
		t.Fatalf("stage sequence = %v, want prefix %v (阶段词必须到达进度事件)", stages, want)
	}
	for i, w := range want {
		if stages[i] != w {
			t.Fatalf("stage sequence = %v, want %v at %d", stages, want, i)
		}
	}
	if lastStats == nil || lastStats.PlannedSegments != 3 || lastStats.SegmentRequests != 3 || lastStats.MergeRequests != 1 {
		t.Fatalf("final stats = %+v, want planned=3 segReqs=3 mergeReqs=1", lastStats)
	}
}

// TestMeterLateEventsAfterStopAreNoop: after the pass window closes (Done),
// late stats/stage/segment pushes must not emit (迟到事件不得把结束态重新变成
// 运行中；终态停表).
func TestMeterLateEventsAfterStopAreNoop(t *testing.T) {
	sink := &tl2370CollectingSink{}
	a := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, sink)
	a.compactionLiveBegin("manual", 1)
	a.compactionLiveSetSegments([]event.CompactionSegment{{Index: 1, Status: "done"}})
	a.compactionLiveSetRunStats(event.CompactionRunStats{PlannedSegments: 1, SegmentRequests: 1}, compactionStageSegments)
	a.compactionLiveStop()

	before := len(sink.snapshot())
	if a.compactionLive.setSegments([]event.CompactionSegment{{Index: 1, Status: "running"}}) {
		t.Fatal("setSegments after stop must be a noop")
	}
	if a.compactionLive.setRunStats(event.CompactionRunStats{PlannedSegments: 9}, compactionStageMerging) {
		t.Fatal("setRunStats after stop must be a noop")
	}
	if len(sink.snapshot()) != before {
		t.Fatalf("late events emitted after stop: %d → %d", before, len(sink.snapshot()))
	}
}

// ── 验收矩阵 ────────────────────────────────────────────────────────────────

// TestChunkedPassMatrixThreeRounds: 3 passes × 4 segments × 1 merge each —
// per-pass 4+1=5 requests, whole-session 12 segments planned / 15 requests
// sent, carried as absolute sessionStats (replayed events replace, never
// accumulate).
func TestChunkedPassMatrixThreeRounds(t *testing.T) {
	sink := &tl2370CollectingSink{}
	prov := &tl2370StubProvider{window: 1_000_000, replies: []tl2370Reply{{text: "- goal: digest"}}}
	a := tl2370Agent(t, prov, 1_000_000, sink)

	for pass := 1; pass <= 3; pass++ {
		a.compactionLiveBegin("manual", pass)
		run := newChunkedSummaryRun(a)
		chunks := make([][]provider.Message, 0, 4)
		for i := 0; i < 4; i++ {
			chunks = append(chunks, tl2370Chunk(200, 4))
		}
		if _, err := a.summarizeExtractChunks(context.Background(), chunks, "", nil, run); err != nil {
			t.Fatalf("pass %d: summarizeExtractChunks: %v", pass, err)
		}
		stats := run.statsForTest()
		if stats.PlannedSegments != 4 || stats.SegmentRequests != 4 || stats.MergeRequests != 1 || stats.RetryRequests != 0 {
			t.Fatalf("pass %d stats = %+v, want planned=4 seg=4 merge=1 retry=0", pass, stats)
		}
		// 会话累计只收已关闭 pass 的终值（Done 发射点的同款调用）。
		a.compactionSessionStatsClose(&stats)
		a.compactionLiveStop()
	}
	sess := a.compactionSessionStatsSnapshot(event.CompactionRunStats{})
	if sess == nil || sess.PlannedSegments != 12 || sess.SegmentRequests+sess.MergeRequests != 15 {
		t.Fatalf("session cumulative = %+v, want 12 segments / 15 requests", sess)
	}
	if got := prov.callCount(); got != 15 {
		t.Fatalf("wire sends = %d, want 15 (12 段 + 3 合并；卡片不得写成 15 段)", got)
	}
}

// TestChunkedPassNewPlanSixSegmentsSevenRequests: a fresh 6-chunk plan + 1
// merge reads 7 requests (20261219 诊断 §3.2 的同处理范围对照形态).
func TestChunkedPassNewPlanSixSegmentsSevenRequests(t *testing.T) {
	sink := &tl2370CollectingSink{}
	prov := &tl2370StubProvider{window: 1_000_000, replies: []tl2370Reply{{text: "- goal: digest"}}}
	a := tl2370Agent(t, prov, 1_000_000, sink)

	fold := make([]provider.Message, 0, 1000)
	for i := 0; i < 1000; i++ {
		fold = append(fold, provider.Message{Role: provider.RoleUser, Content: strings.Repeat("word ", 2000)}) // 10K chars ≈ 2.5K tokens
	}
	// 切分数断言必须在任何摘要请求之前：stub 的 usage 会教会会话校准比，
	// 运行后的 estimatedPromptTokens 不再是 cold 尺（规划口径=请求前 cold 尺）。
	chunks := a.splitExtractChunks(modelInputMessages(fold), extractChunkOverlapTokens, a.extractChunkSizes())
	if len(chunks) != 6 {
		t.Fatalf("planner split = %d chunks, want 6 (新规划样本)", len(chunks))
	}
	a.compactionLiveBegin("manual", 1)
	res, err := a.chunkedFoldSummary(context.Background(), fold, "", nil)
	// 终值从 meter 快照读（chunkedFoldSummary 自建 run；stop 前仍可读）。
	stats := a.compactionLiveStatsSnapshot()
	a.compactionLiveStop()
	if err != nil {
		t.Fatalf("chunkedFoldSummary: %v", err)
	}
	if strings.TrimSpace(res.Text) == "" {
		t.Fatal("empty digest")
	}
	if stats == nil {
		t.Fatal("pass stats missing after the run")
	}
	if stats.SegmentRequests+stats.MergeRequests != 7 {
		t.Fatalf("total requests = %d, want 7 (6 段+1 合并)", stats.SegmentRequests+stats.MergeRequests)
	}
}

// TestChunkedPassMergeFailureKeepsSegmentCount: 15/15 segments all complete,
// the merge ladder bottoms out — the pass fails, the card must NOT read the
// total send count as segments and must NOT read as applied. Segment count
// stays 15; seg+merge equals the WIRE send count exactly (实测对账).
// 偏差说明：20261219 诊断的「31 次」是当时的降级梯形态；现版降级梯（tl2120r3
// L3①②+二分）烧的合并请求由 wire 实测计数替代——不变式（段数≠请求数、失败
// 可见）不变。
func TestChunkedPassMergeFailureKeepsSegmentCount(t *testing.T) {
	sink := &tl2370CollectingSink{}
	mergeFail := &provider.ContextLimitError{
		APIError:         &provider.APIError{Provider: "tl2370-stub", Status: 400},
		WindowTokens:     1_000_000,
		RequestedTokens:  999_999,
		PromptTokens:     900_000,
		CompletionTokens: 99_999,
	}
	prov := &tl2370StubProvider{
		window:  1_000_000,
		replies: []tl2370Reply{{text: "- goal: digest", mergeFail: mergeFail}},
	}
	a := tl2370Agent(t, prov, 1_000_000, sink)

	chunks := make([][]provider.Message, 0, 15)
	for i := 0; i < 15; i++ {
		chunks = append(chunks, tl2370Chunk(100, 2))
	}
	a.compactionLiveBegin("manual", 1)
	defer a.compactionLiveStop()
	run := newChunkedSummaryRun(a)
	_, err := a.summarizeExtractChunks(context.Background(), chunks, "", nil, run)
	if err == nil {
		t.Fatal("merge failure must fail the pass (不得标已应用)")
	}
	stats := run.statsForTest()
	if stats.PlannedSegments != 15 {
		t.Fatalf("planned segments = %d, want 15 (段数不随请求量增长)", stats.PlannedSegments)
	}
	if stats.SegmentRequests != 15 {
		t.Fatalf("segment requests = %d, want 15 (15/15 全部完成)", stats.SegmentRequests)
	}
	wire := len(prov.wireRequests())
	if stats.SegmentRequests+stats.MergeRequests != wire {
		t.Fatalf("stats sends = %d, wire sends = %d (计数必须等于 wire 实测)", stats.SegmentRequests+stats.MergeRequests, wire)
	}
	if stats.MergeRequests <= 0 {
		t.Fatal("merge sends must be visible on the failed pass")
	}
	if stats.RetryRequests > stats.MergeRequests {
		t.Fatalf("retry %d exceeds its host category %d (重试是声明的子集)", stats.RetryRequests, stats.MergeRequests)
	}
}

// TestCompactionDoneCarriesStatsAndTruncatedFlag: the Done faces carry the
// final accounting — ok+缺尾 marker → SummaryTruncated; failed → stats +
// foldInstalled=false (本轮未应用); aborted → stats only.
func TestCompactionDoneCarriesStatsAndTruncatedFlag(t *testing.T) {
	sink := &tl2370CollectingSink{}
	a := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, sink)

	// ok + 缺尾。
	a.compactionLiveBegin("manual", 1)
	a.compactionLiveSetRunStats(event.CompactionRunStats{PlannedSegments: 2, SegmentRequests: 2, MergeRequests: 1}, compactionStageCommitting)
	a.emitCompactionSucceeded("manual", 4, "- goal: ok"+truncatedDigestTailMarker, "", CompactionTelemetry{})
	a.compactionLiveStop()
	done := lastKind(sink.snapshot(), event.CompactionDone)
	if done == nil {
		t.Fatal("no CompactionDone emitted")
	}
	if !done.Compaction.SummaryTruncated {
		t.Fatal("ok Done with the tail marker must set SummaryTruncated (摘要缺尾)")
	}
	if done.Compaction.Stats == nil || done.Compaction.Stats.PlannedSegments != 2 {
		t.Fatalf("ok Done stats = %+v, want planned=2", done.Compaction.Stats)
	}

	// ok 无标记 → false。
	sink2 := &tl2370CollectingSink{}
	a2 := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, sink2)
	a2.emitCompactionSucceeded("manual", 4, "- goal: complete", "", CompactionTelemetry{})
	done2 := lastKind(sink2.snapshot(), event.CompactionDone)
	if done2 == nil || done2.Compaction.SummaryTruncated {
		t.Fatalf("complete digest must not flag truncation: %+v", done2)
	}

	// failed + 本轮未应用。
	sink3 := &tl2370CollectingSink{}
	a3 := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, sink3)
	a3.compactionLiveBegin("manual", 1)
	a3.compactionLiveSetRunStats(event.CompactionRunStats{PlannedSegments: 15, SegmentRequests: 15, MergeRequests: 29}, compactionStageMerging)
	a3.compactionLiveSetSegments([]event.CompactionSegment{{Index: 1, Status: "done"}})
	a3.emitCompactionFailed("manual", errors.New("merge recovery exhausted"))
	a3.compactionLiveStop()
	done3 := lastKind(sink3.snapshot(), event.CompactionDone)
	if done3 == nil || done3.Compaction.Outcome != "failed" {
		t.Fatal("failed Done missing")
	}
	if done3.Compaction.FoldInstalled {
		t.Fatal("failed pass must carry foldInstalled=false (本轮未应用)")
	}
	if done3.Compaction.Stats == nil || done3.Compaction.Stats.MergeRequests != 29 {
		t.Fatalf("failed Done stats = %+v, want merge=29 (31 形态的现版对账)", done3.Compaction.Stats)
	}
	if len(done3.Compaction.Segments) != 1 {
		t.Fatal("failed Done keeps the segment snapshot")
	}

	// aborted（取消）也带计数。
	sink4 := &tl2370CollectingSink{}
	a4 := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, sink4)
	a4.compactionLiveBegin("manual", 1)
	a4.compactionLiveSetRunStats(event.CompactionRunStats{PlannedSegments: 4, SegmentRequests: 2}, compactionStageSegments)
	a4.emitCompactionAborted("manual")
	a4.compactionLiveStop()
	done4 := lastKind(sink4.snapshot(), event.CompactionDone)
	if done4 == nil || done4.Compaction.Outcome != "aborted" {
		t.Fatal("aborted Done missing")
	}
	if done4.Compaction.Stats == nil || done4.Compaction.Stats.SegmentRequests != 2 {
		t.Fatalf("aborted Done stats = %+v, want seg=2 (取消前烧掉的发送可见)", done4.Compaction.Stats)
	}
}

// TestSessionStatsResetOnNewSession: pass 1 opens a fresh session — the
// cumulative resets; a later pass does not.
func TestSessionStatsResetOnNewSession(t *testing.T) {
	sink := &tl2370CollectingSink{}
	a := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, sink)
	a.compactionSessionStatsClose(&event.CompactionRunStats{PlannedSegments: 12, SegmentRequests: 12, MergeRequests: 3})
	a.compactionLiveBegin("manual", 2) // 同会话续轮：不清
	if sess := a.compactionSessionStatsSnapshot(event.CompactionRunStats{}); sess == nil || sess.PlannedSegments != 12 {
		t.Fatalf("same-session pass must keep the cumulative: %+v", sess)
	}
	a.compactionLiveBegin("manual", 1) // 新会话：清零
	if sess := a.compactionSessionStatsSnapshot(event.CompactionRunStats{}); sess != nil {
		t.Fatalf("fresh session must reset the cumulative: %+v", sess)
	}
}

// TestReusedSegmentsRideTheWire: the carry-reuse counter reaches the progress
// wire (复用不重发 — carried digests never re-send a request; SegmentRequests
// stays untouched).
func TestReusedSegmentsRideTheWire(t *testing.T) {
	sink := &tl2370CollectingSink{}
	a := tl2370Agent(t, &tl2370StubProvider{window: 1_000_000}, 1_000_000, sink)
	a.compactionLiveBegin("manual", 1)
	defer a.compactionLiveStop()
	run := newChunkedSummaryRun(a)
	run.initSegments([][]provider.Message{tl2370Chunk(100, 2)})
	run.setReusedSegments(3)
	found := false
	for _, e := range sink.snapshot() {
		if e.Kind == event.CompactionProgress && e.Compaction.Stats != nil && e.Compaction.Stats.ReusedSegments == 3 {
			found = true
		}
	}
	if !found {
		t.Fatal("reusedSegments never reached the progress wire")
	}
	if run.statsForTest().SegmentRequests != 0 {
		t.Fatalf("reuse must not count segment requests: %d", run.statsForTest().SegmentRequests)
	}
}

// ── 测试面小助手 ─────────────────────────────────────────────────────────────

func (r *chunkedSummaryRun) snapshotForTest() []event.CompactionSegment {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]event.CompactionSegment(nil), r.segments...)
}

func (r *chunkedSummaryRun) statsForTest() event.CompactionRunStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

func (r *chunkedSummaryRun) validSegmentCountForTest() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, seg := range r.segments {
		if seg.Status != "split" {
			n++
		}
	}
	return n
}

func findSegment(segs []event.CompactionSegment, index int) *event.CompactionSegment {
	for i := range segs {
		if segs[i].Index == index {
			return &segs[i]
		}
	}
	return nil
}

func indexOfSeg(segs []event.CompactionSegment, index int) int {
	for i := range segs {
		if segs[i].Index == index {
			return i
		}
	}
	return -1
}

func lastKind(events []event.Event, kind event.Kind) *event.Event {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == kind {
			return &events[i]
		}
	}
	return nil
}
