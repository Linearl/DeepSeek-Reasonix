package agent

// tl2105b 用户四点拍板增量（20261208 16:2x from-main）验收与「破坏即红」
// 对偶用例。四增量：
//   1 指数表动态化：最小档 max(窗口/8,64K)，×2 递增，cap=min(窗口×3/4,2^n×最小)
//   2 fail-fast：foldTokens>singleBudget 直进分段道；latch 成功不清闩改条件复位
//   3 per-segment 结构化进度 emit + 前端悬浮 popover
//   4 贪婪前缀分组替代两两分层

import (
	"context"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// 验收 增量1：字节档随窗口缩放。对偶：未知窗口保持 legacy 表（若动态化
// 误伤 fallback，此红）；1M 窗最小档不再是 64K（改前形态，改后即红）。
func TestExtractChunkSizesWindowScaled(t *testing.T) {
	build := func(t *testing.T, window int) *Agent {
		t.Helper()
		return New(&fakeProvider{reply: "- goal: digest"}, tool.NewRegistry(), NewSession("sys"), Options{
			ContextWindow: window,
			ArchiveDir:    t.TempDir(),
		}, event.Discard)
	}
	// tl2120 单位对齐：阶梯全链 tokens（拍板①逐字），数值与 1M→128K 等不变。
	cases := []struct {
		name      string
		window    int
		wantToksK []int
	}{
		{"1m-window", 1 << 20, []int{128, 256, 512, 768}},
		{"512k-window", 512 << 10, []int{64, 128, 256, 384}},
		{"128k-window", 128 << 10, []int{64, 96}},
		{"tiny-window-single-tier", 60 << 10, []int{64}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := build(t, tc.window).extractChunkSizes()
			if len(got) != len(tc.wantToksK) {
				t.Fatalf("tiers = %v, want %v K tokens", got, tc.wantToksK)
			}
			for i, k := range tc.wantToksK {
				if got[i] != k<<10 {
					t.Fatalf("tier %d = %d tokens, want %dK tokens", i, got[i], k)
				}
			}
		})
	}
	t.Run("dual-unknown-window-keeps-legacy", func(t *testing.T) {
		got := build(t, 0).extractChunkSizes()
		legacy := legacyExtractChunkSizes() // tl2120：legacy 表已 tokens 化（原 bytes 表 ÷4 显式换算）
		if len(got) != len(legacy) {
			t.Fatalf("unknown-window tiers = %v, want the legacy table %v", got, legacy)
		}
		for i := range legacy {
			if got[i] != legacy[i] {
				t.Fatalf("unknown-window tier %d = %d, want legacy %d", i, got[i], legacy[i])
			}
		}
	})
	// 阶梯单调不减且末档即 cap（更老块停在 cap）。
	oneM := build(t, 1<<20).extractChunkSizes()
	for i := 1; i < len(oneM); i++ {
		if oneM[i] < oneM[i-1] {
			t.Fatalf("ladder not monotone: %v", oneM)
		}
	}
	if oneM[len(oneM)-1] != (1<<20)*3/4 {
		t.Fatalf("final tier %d, want the window cap %d", oneM[len(oneM)-1], (1<<20)*3/4)
	}
}

// 验收 增量2：估算超单发预算的 fold 直进分段道，零单发请求上 wire
// （对偶：fitting fold 先跑单发——TestLatchedPassRetriesSingleRungWhenFoldFitsBudget
// 与 tl2105 的 dual-no-fingerprint 子测已是该对偶的既有绿面）。
// 同时钉增量2 的 latch 生命周期：超预算的分块成功保闩。
func TestOversizedFoldGoesStraightToSegmentedAndKeepsLatch(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, bigThreshold: 900_000}
	a := segmentAgent(t, prov, bigWindowSegmentSession(2400), window) // est ≈1.2M > singleBudget ≈982K
	a.sess.compaction.segmentSummaryLatched.Store(true)               // 预置武装：钉「保闩」语义（fresh pass 本就无闩可保）

	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("prepare = %v", err)
	}
	reqs := prov.recorded()
	if len(reqs) == 0 {
		t.Fatal("no summary requests reached the provider")
	}
	// 零单发形态：单发 rung 携带整个 fold（≈4.8MB wire 体）。tl2120 r2 前按
	// 「无 >1MB 请求」字节阈值判；ladder 接管修复后粗段合法超 1MB（≈496K
	// tokens 段 ≈1.98MB wire 被误判）——改按指令形态判别：r2 起 fragment/merge
	// 请求只携带各自模板（compact_tl2120r2_test.go 形态钉），任何带单发 lead
	// 的请求都是单发 rung 上了线。
	for _, req := range reqs {
		if requestContains(req, "Compact the preceding conversation prefix") {
			t.Fatal("the single rung rode the wire (the oversized pre-check must skip the single rung)")
		}
	}
	if fragmentRequestCount(reqs) == 0 {
		t.Fatal("the oversized fold never entered the fragment path")
	}
	if r := a.sess.compactionState.LastReceipt; r == nil || r.Status != "applied" {
		t.Fatalf("receipt = %+v, want the chunked digest applied", r)
	}
	// 增量2 生命周期：超预算的分块成功保闩（下一 pass 大概率同形态）。
	if !a.sess.compaction.segmentSummaryLatched.Load() {
		t.Fatal("a chunked success on an oversized fold cleared the segment latch — the keep-on-success lifecycle is broken")
	}
}

// 验收 增量2 对偶（legacy 复位半边）：未设判定面（boundary 摘要等不经
// summarizeFold 的调用者）成功仍清闩——生命周期改动不误伤旧调用者。
func TestUnsetLatchDecisionStillClearsOnSuccess(t *testing.T) {
	a := agentOverForce(t, &fakeProvider{reply: "- kept: alpha constraint"}, foldableSessionOverForce(6))
	a.sess.compaction.segmentSummaryLatched.Store(true)
	a.emitCompactionSucceeded(CompactionTriggerPressure, 3, "digest", "", CompactionTelemetry{})
	if a.sess.compaction.segmentSummaryLatched.Load() {
		t.Fatal("a legacy (unset decision) success kept the latch armed")
	}
}

// 验收 增量4：超 mergeInputBudget 的碎片集按贪婪最老前缀分组——首合请求
// 只装得下的最大前缀（优先最老段），而非两两分层。对偶：全量装得下走快
// 路径一次合并（分组逻辑不误伤快路径）。
func TestGreedyMergePrefixGrouping(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, bigThreshold: 900_000}
	a := segmentAgent(t, prov, bigWindowSegmentSession(6), window)
	// 5 份 digest，每份 ≈140K planner tokens（estimateTextTokens 对 ASCII 返
	// rune 数=字符数，"word "×28000=140K）：全量 ≈700K 超 mergeInputBudget
	// （≈494K）；前缀 3 ≈420K 装得下 → k=3，而非 2/2 分层。
	digest := strings.Repeat("word ", 28000)
	parts := []string{digest, digest, digest, digest, digest}
	budget := a.mergeInputBudget()
	if estimateMessagesTokens(mergeDigestMessages(parts)) <= budget {
		t.Fatal("fixture must overflow the merge budget to exercise the greedy path")
	}
	if got := greedyMergePrefixCount(parts, budget); got != 3 {
		t.Fatalf("greedy prefix = %d, want 3", got)
	}
	if _, err := a.mergeFragmentsWithRun(context.Background(), parts, extractMergeInstruction, newChunkedSummaryRun(a), 0); err != nil {
		t.Fatalf("mergeFragmentsWithRun = %v", err)
	}
	var mergeRequests []provider.Request
	for _, req := range prov.recorded() {
		if requestContains(req, "Session fragment briefings") {
			mergeRequests = append(mergeRequests, req)
		}
	}
	if len(mergeRequests) == 0 {
		t.Fatal("no merge request reached the provider")
	}
	first := mergeRequests[0]
	for _, marker := range []string{"<fragment index=1>", "<fragment index=2>", "<fragment index=3>"} {
		if !requestContains(first, marker) {
			t.Fatalf("the first merge request is missing %s — the greedy oldest prefix did not merge first", marker)
		}
	}
	if requestContains(first, "<fragment index=4>") {
		t.Fatal("the first merge request carried fragment 4 — the prefix overshoot the budget")
	}
	// 对偶：装得下的集合走快路径——恰好一次全量合并，无分组轮。
	small := []string{"- a", "- b"}
	before := len(mergeRequests)
	if _, err := a.mergeFragmentsWithRun(context.Background(), small, extractMergeInstruction, newChunkedSummaryRun(a), 0); err != nil {
		t.Fatalf("fast-path merge = %v", err)
	}
	var newMerges int
	for _, req := range prov.recorded()[before:] {
		if requestContains(req, "Session fragment briefings") {
			newMerges++
		}
	}
	if newMerges != 1 {
		t.Fatalf("fast-path merge requests = %d, want exactly 1 (the whole set fits one request)", newMerges)
	}
}

// 验收 增量3：分块 pass 的每段状态（段索引/状态/长度/已输出 tokens）随
// CompactionProgress 结构化下发；对偶：单发摘要 pass 不带 segments
// （前端无 popover 腿，载荷与 legacy 逐字节同形）。
func TestChunkedSegmentsRideProgressEvents(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, script: []saturationReply{
		{promptTokens: 50_000, text: "- goal: fragment digest one"},
	}}
	// tl2120 tokens 口径：600 turns ≈ 300K tokens，1M 窗档（128K 起）切出 ≥2 段
	//（ceiling=131K 对超档段再接管）。
	a := segmentAgent(t, prov, bigWindowSegmentSession(600), window)
	a.compactionLive.begin("manual", 0)
	defer a.compactionLive.stop()

	var mu sync.Mutex
	var seen []event.Compaction
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionProgress {
			mu.Lock()
			seen = append(seen, e.Compaction)
			mu.Unlock()
		}
	})

	fold := bigWindowSegmentSession(600).Messages
	if _, err := a.chunkedFoldSummary(context.Background(), fold, "", func(done, total int) {
		a.compactionLiveFoldProgress(done, total)
	}); err != nil {
		t.Fatalf("chunkedFoldSummary = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	var withSegments int
	var last *event.Compaction
	for i := range seen {
		if len(seen[i].Segments) > 0 {
			withSegments++
			last = &seen[i]
		}
	}
	if withSegments == 0 {
		t.Fatal("no CompactionProgress event carried segments — the per-segment wire leg is dead")
	}
	live := 0
	for _, seg := range last.Segments {
		if seg.Status != "split" {
			live++
		}
		if seg.Index <= 0 {
			t.Fatalf("segment %d has a non-positive index", seg.Index)
		}
	}
	if live < 2 {
		t.Fatalf("segments = %d live entries, want the chunk work set (≥2)", live)
	}
	doneCount := 0
	for _, seg := range last.Segments {
		if seg.Status == "done" {
			doneCount++
			if seg.OutputTokens <= 0 {
				t.Fatalf("done segment #%d carries no output tokens", seg.Index)
			}
			if seg.Tokens <= 0 {
				t.Fatalf("done segment #%d carries no length estimate", seg.Index)
			}
		}
	}
	if doneCount == 0 {
		t.Fatal("no segment reached done — the run's segment lifecycle is broken")
	}

	// 对偶：非分块 pass（单发摘要）不带 segments——legacy 载荷形状不变。
	a2 := agentOverForce(t, &fakeProvider{reply: "- goal: digest"}, foldableSessionOverForce(6))
	a2.compactionLive.begin("manual", 0)
	defer a2.compactionLive.stop()
	if _, _, err := a2.runSummaryRequestWithBudget(withCompactionEpoch(context.Background(), a2.conversationEpoch()), provider.Request{
		MaxTokens: 1024,
		Messages:  []provider.Message{{Role: provider.RoleUser, Content: "compact this"}},
	}, 1024, false); err != nil {
		t.Fatalf("single summary = %v", err)
	}
	if state := a2.CompactionLiveState(); len(state.Segments) != 0 {
		t.Fatalf("single-summary pass carries %d segments — the popover leg must stay legacy-empty", len(state.Segments))
	}
}

// unitAlignmentTestAgent 提供 tl2120 tokens 计量切分钉子用的最小 agent
// （fakeProvider 独立窗策略=计量走 cold 尺；机制钉子不关心窗口缩放）。
func unitAlignmentTestAgent(t *testing.T) *Agent {
	t.Helper()
	return New(&fakeProvider{reply: "- goal: digest"}, tool.NewRegistry(), NewSession("sys"), Options{
		ArchiveDir: t.TempDir(),
	}, event.Discard)
}
