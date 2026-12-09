package agent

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

// tl1587 验收钉：满窗（≈1M）会话触发压缩时，摘要请求输入有界（分段/降载，
// 不整窗喂）；单发摘要失败≤1 次即进分段道；分段失败兜底不直接裁剪最早历史；
// 分段道命中在 tl1562 风格结构化日志可观测。现场=20261114 包92 的 31 行失败链
// （输出截断→空响应→传输中断→fail-streak→Diet→投影回退全量→裁剪最早历史）。

// segmentStubProvider 是 tl1587 的窗口共享 stub：按请求输入字节数阈值区分
// 「大请求失败（空响应形态，包92 之②）/小请求成功」，并记录每个请求。
// 阈值用字节（wire 尺寸）而非 census 估算——后者对 ASCII 按 1 rune=1 token
// 计价偏高 4 倍，无法稳定区分「单发段请求」与「分片请求」两档。
type segmentStubProvider struct {
	mu             sync.Mutex
	window         int
	bigThreshold   int  // request bytes above this = a "big" request
	failBig        bool // big requests fail with the empty-response shape
	failSingleRung bool // 携带单发 lead 的请求失败（空响应形态）——tl2120 r2：ladder 段合法超任何字节阈值后，「只失败单发 rung」的注入改按指令形态判别，与段大小解耦
	allEmpty       bool // every request fails with the empty-response shape
	streamErr      error
	requests       []provider.Request
}

func (p *segmentStubProvider) Name() string { return "segment-stub" }

func (p *segmentStubProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return provider.ContextBudgetPolicy{
		WindowMode: provider.ContextWindowShared, AutoOutputTokens: 8192,
		MaxOutputTokens: 8192, LimitMode: provider.OutputLimitOmitWhenSafe,
	}
}

func segmentRequestBytes(req provider.Request) int {
	n := 0
	for _, m := range req.Messages {
		n += len(m.Content)
	}
	return n
}

func (p *segmentStubProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	cp := req
	cp.Messages = append([]provider.Message(nil), req.Messages...)
	p.requests = append(p.requests, cp)
	big := segmentRequestBytes(req) > p.bigThreshold
	fail := p.streamErr != nil || p.allEmpty || (p.failBig && big) ||
		(p.failSingleRung && requestContains(req, "Compact the preceding conversation prefix"))
	p.mu.Unlock()
	ch := make(chan provider.Chunk, 4)
	if fail {
		if p.streamErr != nil {
			ch <- provider.Chunk{Type: provider.ChunkError, Err: p.streamErr}
		}
		// else: the stream closes with no content — the empty provider response
		// shape (包92 ②) that runSummaryRequest reports as empty output.
		close(ch)
		return ch, nil
	}
	ch <- provider.Chunk{Type: provider.ChunkText, Text: "- goal: keep going\n- pending: continue"}
	ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: &provider.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12, RequestCount: 1}}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func (p *segmentStubProvider) recorded() []provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.Request(nil), p.requests...)
}

func (p *segmentStubProvider) setAllEmpty(v bool) {
	p.mu.Lock()
	p.allEmpty = v
	p.mu.Unlock()
}

// bigWindowSegmentSession builds a session whose fold region dwarfs the segment
// bound: `turns` assistant turns of ~500 tokens each (2000 ASCII chars at the
// cold 4-chars-per-token estimate).
func bigWindowSegmentSession(turns int) *Session {
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "standing constraint: keep the public API stable"})
	big := strings.Repeat("word ", 400)
	for i := 0; i < turns; i++ {
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: big})
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "continue"})
	}
	return sess
}

func segmentAgent(t *testing.T, prov provider.Provider, sess *Session, window int) *Agent {
	t.Helper()
	return New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: window,
		CompactRatio:  0.8,
		RecentKeep:    2,
		ArchiveDir:    t.TempDir(),
	}, event.Discard)
}

// bigRequestShapes counts DISTINCT big request shapes (by wire bytes). The
// provider layer may retry one failed request several times on its own
// (包92 现场「空响应 4 次 retry 全空」正是这层的行为，不在本件范围）；agent
// 层的契约是「失败≤1 次」——同一个大请求形态只允许一个，不得出现第二种
// 大形态（原尺寸重放/重规划）。
func bigRequestShapes(reqs []provider.Request, threshold int) int {
	seen := map[int]bool{}
	for _, req := range reqs {
		if n := segmentRequestBytes(req); n > threshold {
			seen[n] = true
		}
	}
	return len(seen)
}

func fragmentRequestCount(reqs []provider.Request) int {
	n := 0
	for _, req := range reqs {
		if requestContains(req, "This is fragment") {
			n++
		}
	}
	return n
}

// singleRungRequestCount counts DISTINCT request shapes carrying the
// single-send briefing instruction — the rung itself. tl2120 r2：fragment/merge
// 请求不再叠加单发基底（compact_tl2120r2_test.go 形态钉），该判别与段大小
// 解耦，替代旧的「>900KB 即大请求」字节阈值（ladder 段合法超阈值后失准）。
// 同形重放（tl1714 空响应 same-shape replay）计 1——「不按原尺寸重试刷屏」
// 的原契约语义就是形态唯一性。
func singleRungRequestCount(reqs []provider.Request) int {
	seen := map[int]bool{}
	for _, req := range reqs {
		if requestContains(req, "Compact the preceding conversation prefix") {
			seen[segmentRequestBytes(req)] = true
		}
	}
	return len(seen)
}

// 验收①：满窗(≈1M)会话触发压缩，单发摘要请求输入被分段上限约束（≈窗口的
// 四分之一），不再把近整窗（#9572 safe 上限 ≈94% 窗口）一次喂给摘要。
func TestFullWindowSummaryInputStaysWithinSegmentBound(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, bigThreshold: 2_000_000}
	sess := bigWindowSegmentSession(1600) // ≈813K tokens, over the 800K trigger
	a := segmentAgent(t, prov, sess, window)
	if seg, enforced := a.summarySegmentInputBudget(); !enforced || seg != window/4 {
		t.Fatalf("segment budget = %d enforced=%v, want %d", seg, enforced, window/4)
	}
	if est, fold := a.contextManager().currentPrepared().InputTokens, a.compactTrigger(); est < fold {
		t.Fatalf("fixture estimates %d tokens, below fold %d", est, fold)
	}

	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("prepare = %v", err)
	}
	reqs := prov.recorded()
	if len(reqs) == 0 {
		t.Fatal("no summary requests reached the provider")
	}
	// tl1770 拍板②（用户 20261123 15:05）取代了本验收的请求侧口径：摘要请求
	// 改全量送（整个视图+追加指令），不再受 25% 分段上限约束。
	// tl1889（用户 20261130 拍板）：fold 规划面的段预算同批退役——
	// boundedSummaryPrefixEnd 不再裁折叠区（maximumSafe #9572 only），
	// summarySegmentInputBudget 仅保留给分块恢复道。请求侧的新上限
	// = safe prompt budget（preFoldFullSendInput 的准入门）。
	safe, enforce := a.safeSummaryPromptTokenLimit()
	if !enforce {
		t.Fatal("safe prompt limit not enforced on a known-window provider")
	}
	viewMessages := len(a.sess.conversation.Snapshot())
	for i, req := range reqs {
		if got := a.estimatedRequestTokens(req); got > safe {
			t.Fatalf("summary request %d carried %d tokens, over the safe full-send budget %d", i, got, safe)
		}
	}
	// 全量送形态：首请求 = 整个视图 + 一条追加指令。
	// tl2152: 视图为按键去重后的形态——canonical 权威摘要副本被隐藏一份不占
	// 视图槽，请求数 = canonical 长度（已含该扣减）+ 1 条指令。
	if got, want := len(reqs[0].Messages), viewMessages; got != want {
		t.Fatalf("first summary request carries %d messages, want %d (dedup'd whole view + appended instruction)", got, want)
	}
	if r := a.sess.compactionState.LastReceipt; r == nil || r.Status != "applied" || latestDigest(a.sess.compactionState.Projection.Messages) == "" {
		t.Fatalf("receipt = %+v, want an applied summary with a digest", r)
	}
	// tl1889 fold 侧断言：813K 视图（window/4=250K 段界）的折叠区不得被 1/4
	// 裁死——若仍被 0.25 裁，saved 只有 ~200K 级；放开后应省 400K+。
	if r := a.sess.compactionState.LastReceipt; r != nil && r.Status == "applied" && r.SavedTokens > 0 && r.SavedTokens < 300_000 {
		t.Fatalf("compaction only saved %d tokens — segment budget still clipping the fold region", r.SavedTokens)
	}
}

// 验收②（pass 内）：单发摘要请求失败一次（空响应形态）即换分段道，分段道
// 落地；单发 rung 只出现一次，不按原尺寸重试刷屏。tl2120 r2：失败注入从字节
// 阈值（900KB 落在「单发 rung 失败、旧碎段成功」之间的标定已随 ladder 段合法
// 超阈值而失效）改按指令形态（failSingleRung），断言同改——带单发 lead 的
// 请求恰 1 条即「run 只发一次、无同形重放」。
func TestSingleSummaryFailureEscalatesToSegmentedInPass(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, failSingleRung: true}
	sess := bigWindowSegmentSession(1600)
	a := segmentAgent(t, prov, sess, window)

	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("prepare = %v", err)
	}
	reqs := prov.recorded()
	if got := singleRungRequestCount(reqs); got != 1 {
		t.Fatalf("distinct single-rung request shapes = %d, want exactly 1 failure before the segmented path (no same-size replay)", got)
	}
	if fragmentRequestCount(reqs) == 0 {
		t.Fatal("the segmented fragment path never engaged after the single failure")
	}
	if r := a.sess.compactionState.LastReceipt; r == nil || r.Status != "applied" || latestDigest(a.sess.compactionState.Projection.Messages) == "" {
		t.Fatalf("receipt = %+v, want the segmented path to land the digest", r)
	}
	if a.sess.compaction.segmentSummaryLatched.Load() {
		t.Fatal("a successful segmented install left the segment latch armed")
	}
}

// 验收②（跨 pass，tl1675 修订后的契约）：pass 1 全形态失败后闩武装；pass 2
// 的折叠段装得进单次请求预算（tl1587 规划上限 ≈1/4 窗口 < 单次预算），按
// tl1675 判据先重放一次单发 rung——失败一次即换分段道落地，两个 pass 各只
// 允许一次大请求形态（pass 内不按原尺寸重试的契约不变）。
func TestFailedPassRetriesSingleRungThenEscalatesNextPass(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, failSingleRung: true, allEmpty: true}
	sess := bigWindowSegmentSession(1600)
	a := segmentAgent(t, prov, sess, window)

	// pass 1: 单发 + 分段道全空响应 → 失败落账，闩武装（空响应类可武装）。
	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("prepare = %v", err)
	}
	if r := a.sess.compactionState.LastReceipt; r == nil || (r.Status != "blocked" && r.Status != "failed") {
		t.Fatalf("receipt = %+v, want the failure recorded", r)
	}
	if !a.sess.compaction.segmentSummaryLatched.Load() {
		t.Fatal("a failed pass did not arm the segment latch")
	}
	if got := singleRungRequestCount(prov.recorded()); got != 1 {
		t.Fatalf("pass 1 distinct single-rung shapes = %d, want exactly 1", got)
	}

	// provider 部分恢复（小请求能落地、大单发仍失败），视图增长换 hash：
	// pass 2 先重放一次单发 rung（tl1675：折叠段未超单次预算），失败一次即
	// 升级分段道落地。
	prov.setAllEmpty(false)
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "follow-up turn"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "acknowledged"})
	// pass1 的与 pass2 的折叠段字节可能完全一致（规划边界相同），provider 层
	// 对失败请求的自行重试会放大 wire 次数——清账后按 pass 各断言一次单发。
	prov.mu.Lock()
	prov.requests = nil
	prov.mu.Unlock()
	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("second prepare = %v", err)
	}
	reqs2 := prov.recorded()
	if got := singleRungRequestCount(reqs2); got != 1 {
		t.Fatalf("pass 2 distinct single-rung shapes = %d, want exactly 1 (the single-rung retry; no same-size replay within the pass)", got)
	}
	if fragmentRequestCount(reqs2) == 0 {
		t.Fatal("pass 2 never escalated to the segmented fragment path")
	}
	if r := a.sess.compactionState.LastReceipt; r == nil || r.Status != "applied" || latestDigest(a.sess.compactionState.Projection.Messages) == "" {
		t.Fatalf("receipt = %+v, want pass 2 to land via the segmented path", r)
	}
	if a.sess.compaction.segmentSummaryLatched.Load() {
		t.Fatal("a successful pass 2 left the segment latch armed")
	}
}

// 验收③：分段道也失败后兜底才裁剪——溢出道上截断救援前，分段道必须已尝试
// （fragment 请求在案）；截断是最后手段而非第一反应。
func TestTruncationRescueOnlyAfterSegmentedPathAttempted(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, bigThreshold: 900_000, streamErr: errors.New("provider transport failed")}
	sess := bigWindowSegmentSession(1600)
	a := segmentAgent(t, prov, sess, window)

	if err := prepareContext(context.Background(), a, CompactionTriggerOverflow); err != nil {
		t.Fatalf("prepare = %v, want the truncation rescue after the segmented path failed", err)
	}
	reqs := prov.recorded()
	// 分段道先于裁剪：fragment 请求必须已经发生。
	if fragmentRequestCount(reqs) == 0 {
		t.Fatal("the segmented path was never attempted before the truncation rescue")
	}
	if !truncatedRescue(a) {
		t.Fatalf("receipt = %+v, want the truncation rescue as the last resort", a.sess.compactionState.LastReceipt)
	}
}

// 验收③（硬顶之下）：分段失败后不裁剪最早历史——视图原样保留、失败落账、
// 等下一个视图再走分段重试。
func TestSegmentedFailureBelowCeilingKeepsHistoryIntact(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, bigThreshold: 900_000, streamErr: errors.New("provider transport failed")}
	sess := bigWindowSegmentSession(1600)
	a := segmentAgent(t, prov, sess, window)
	if est, hard := a.contextManager().currentPrepared().InputTokens, a.hardInputCeiling(); est >= hard {
		t.Fatalf("fixture estimates %d tokens, not below the ceiling %d", est, hard)
	}

	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("prepare = %v, want the failure absorbed below the ceiling", err)
	}
	if truncatedRescue(a) {
		t.Fatal("a below-ceiling segmented failure trimmed the earliest history")
	}
	r := a.sess.compactionState.LastReceipt
	if r == nil || (r.Status != "blocked" && r.Status != "failed") {
		t.Fatalf("receipt = %+v, want the failure recorded", r)
	}
	if fragmentRequestCount(prov.recorded()) == 0 {
		t.Fatal("the segmented path was never attempted below the ceiling")
	}
}

// 验收钉（单元）：分段预算只在「窗口共享 + 窗口大过地板四倍」时生效——
// 小窗口会话保持既有单发路径，独立窗口 provider 保持全量折叠。
func TestSummarySegmentInputBudgetEngagement(t *testing.T) {
	newWith := func(window int, prov provider.Provider) *Agent {
		return segmentAgent(t, prov, NewSession("sys"), window)
	}
	prov := &segmentStubProvider{window: 1 << 20}
	if budget, enforced := newWith(1_000_000, prov).summarySegmentInputBudget(); !enforced || budget != 250_000 {
		t.Fatalf("1M window: budget=%d enforced=%v, want 250000/true", budget, enforced)
	}
	if _, enforced := newWith(64_000, prov).summarySegmentInputBudget(); enforced {
		t.Fatal("64K window must stay on today's single-cap path (segment regime off)")
	}
	if _, enforced := newWith(30_000, prov).summarySegmentInputBudget(); enforced {
		t.Fatal("30K window must stay on today's single-cap path (segment regime off)")
	}
	// 独立窗口 provider：不设段上界（沿用 #9572 的独立窗口全量折叠契约）。
	independent := &fakeProvider{}
	if _, enforced := newWith(1_000_000, independent).summarySegmentInputBudget(); enforced {
		t.Fatal("a window-independent provider must keep the full fold (no segment cap)")
	}
}

// 验收钉（单元）：分段升级分类器——溢出归 replan→slim 阶梯、尺寸失败归既有
// chunked fallback、限流/鉴权归专用道；空响应与传输/未知形态升级分段。
func TestSummarySegmentEscalatableClassification(t *testing.T) {
	overflow := &provider.ContextLimitError{WindowTokens: 10, PromptTokens: 20}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"provider-overflow", overflow, false},
		{"output-truncated", fmt.Errorf("%w: provider reached the output token limit", errSummaryOutputTruncated), false},
		{"empty-output", errors.New("summarizer returned empty output"), true},
		{"transport", errors.New("provider transport failed"), true},
		{"rate-limit", errors.New("status 429: rate limited"), false},
		{"auth", errors.New("status 401: invalid api key"), false},
	}
	for _, tc := range cases {
		if got := summarySegmentEscalatable(tc.err); got != tc.want {
			t.Fatalf("%s: escalatable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// 验收④：分段路径命中必须在 tl1562 风格结构化日志可观测——升级行带会话
// 归属、fold/预算读数与失败形态（三形态 grep 之锚），成功行点名 segmented。
func TestSegmentedPathHitIsObservableInStructuredLog(t *testing.T) {
	const window = 1_000_000
	trail := captureSlog(t)
	prov := &segmentStubProvider{window: window, failSingleRung: true}
	sess := bigWindowSegmentSession(1600)
	a := segmentAgent(t, prov, sess, window)

	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("prepare = %v", err)
	}
	escalations := tl1562Lines(trail.String(), "segmenting the fold")
	if len(escalations) != 1 {
		t.Fatalf("segmenting lines = %d, want exactly 1:\n%s", len(escalations), trail.String())
	}
	requireLineFields(t, escalations[0],
		"trigger=pressure",
		"session=reasonix-",
		"fold_tokens=",
		"segment_budget=250000",
		"source_tokens=")
	if !strings.Contains(escalations[0], "err=") {
		t.Fatalf("segmenting line must carry the failure shape (err=):\n%s", escalations[0])
	}
	successes := tl1562Lines(trail.String(), "succeeded on the segmented path")
	if len(successes) != 1 {
		t.Fatalf("segmented success lines = %d, want exactly 1:\n%s", len(successes), trail.String())
	}
	requireLineFields(t, successes[0], "session=reasonix-", "spans=", "summary_input_mode=chunked")
}
