package agent

// tl2105 分段压缩三缺陷的验收与「破坏即红」对偶用例。现场=20261208
// fork开发-新17 压缩停机（desktop.log.2 14:14-14:50）：
//
//   缺陷1：单请求摘要 fold 88-90 万 tokens 必撞 provider 输出上限
//   （finish_reason=length，四次白烧 TTFT；两次 out_tokens=0+length=窗口
//   饱和后输出余量≈0）——修法=窗饱和指纹（provider 计费为唯一可信信号）
//   + 饱和时跳过 2x 预算重试 + 闩绕过判断读指纹；
//   缺陷2：分块路径大 chunk 的 digest 必超输出预算，length 失败→半分裂→
//   重 summarize→merge 循环烧预算——修法=每 chunk guarded tokens ≤
//   输出预算×8 的 digest 上限；
//   缺陷3：控制面换绑活会话对象（save 冲突恢复梯子 adoptDiskSession）绕过
//   tl1669 写漏斗，13 请求整轮白烧；pressure 后台 rebuild 轮预算 5min 杀大
//   fold pass——修法=请求边界换代失速检查 + 轮预算 20min。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// saturationStubProvider replays a per-call script: each entry names the
// prompt tokens the provider bills and the finish reason it reports. An empty
// finish with text = a normal success; finish "length" reproduces the incident
// shape (usage arrives, the digest was cut at the provider's output cap).
type saturationStubProvider struct {
	mu     sync.Mutex
	window int
	// maxOutput 是策略声明的输出上限；0 = 旧默认 8192。tl2120 r2：admission
	// 层会把请求 MaxTokens 钳到这个声明值（output_budget.go admitOutputBudget
	// WithReserve 的 policy.MaxOutputTokens 分支），双倍预算重试要真正以 16384
	// 上路的测试必须声明 ≥16384。
	maxOutput int
	script    []saturationReply
	calls     int
	requests  []provider.Request
	// billByShape（tl2120r3 L2 fixture）：计费随请求形状（cold 尺
	// chars×0.25），防拍脑袋 script 计费数教出虚假标定比扭曲跨 pass 测量。
	billByShape bool
}

type saturationReply struct {
	promptTokens int
	finish       string
	text         string
	// partialText（tl2120r3 L3）：finish="length" 时随 usage 先发的部分文本
	// ——真机截断形态输出并非空，drain 据此把部分文本随截断错误一并返回。
	// 空 = 旧形态（仅 usage 的纯截断），既有脚本零变化。
	partialText string
	// staleErr（tl2120r3 L2）：真机 stale 形态——写入者越过 await 界后
	// canonical 前进，请求边界/commit CAS 判陈旧。注入 errCompressStaleContext。
	staleErr bool
}

// billByShape 计费换算：cold 尺 chars×0.25（与 fallbackTokPerChar 同源）。
func r3ShapeBilledTokens(req provider.Request) int {
	chars, _, _ := requestCalibrationTextShape(req, provider.SharedWindowInputPolicy{})
	return int(float64(chars)*0.25) + 1
}

func (p *saturationStubProvider) Name() string { return "saturation-stub" }

func (p *saturationStubProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	maxOut := p.maxOutput
	if maxOut <= 0 {
		maxOut = 8192
	}
	return provider.ContextBudgetPolicy{
		WindowMode: provider.ContextWindowShared, AutoOutputTokens: 8192,
		MaxOutputTokens: maxOut, LimitMode: provider.OutputLimitOmitWhenSafe,
	}
}

func (p *saturationStubProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	cp := req
	cp.Messages = append([]provider.Message(nil), req.Messages...)
	p.requests = append(p.requests, cp)
	i := p.calls
	if i >= len(p.script) {
		i = len(p.script) - 1
	}
	reply := p.script[i]
	p.calls++
	if p.billByShape {
		reply.promptTokens = r3ShapeBilledTokens(req)
	}
	p.mu.Unlock()
	ch := make(chan provider.Chunk, 4)
	if reply.staleErr {
		ch <- provider.Chunk{Type: provider.ChunkError, Err: fmt.Errorf("%w (fixture): the canonical moved past the pass", errCompressStaleContext)}
		close(ch)
		return ch, nil
	}
	if reply.finish != "" {
		if reply.partialText != "" {
			ch <- provider.Chunk{Type: provider.ChunkText, Text: reply.partialText}
		}
		ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: &provider.Usage{
			PromptTokens:     reply.promptTokens,
			CompletionTokens: 8192,
			TotalTokens:      reply.promptTokens + 8192,
			FinishReason:     reply.finish,
			RequestCount:     1,
		}}
		ch <- provider.Chunk{Type: provider.ChunkDone}
		close(ch)
		return ch, nil
	}
	ch <- provider.Chunk{Type: provider.ChunkText, Text: reply.text}
	ch <- provider.Chunk{Type: provider.ChunkUsage, Usage: &provider.Usage{
		PromptTokens: reply.promptTokens, CompletionTokens: 16, TotalTokens: reply.promptTokens + 16, RequestCount: 1,
	}}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func (p *saturationStubProvider) recorded() []provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]provider.Request(nil), p.requests...)
}

func (p *saturationStubProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func saturationAgent(t *testing.T, prov provider.Provider, window int) *Agent {
	t.Helper()
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "standing constraint: keep the public API stable"})
	sess.Add(provider.Message{Role: provider.RoleUser, Content: strings.Repeat("word ", 400)})
	return New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: window,
		CompactRatio:  0.8,
		RecentKeep:    2,
		ArchiveDir:    t.TempDir(),
	}, event.Discard)
}

// 验收 缺陷1 单元：饱和判据表——只有「finish=length 且计费输入吃掉窗口」
// 才算饱和；其余形态（正常 length 但输入小）必须留给任务812 的 2x 重试。
func TestSummaryOutputSaturatedPredicate(t *testing.T) {
	const window = 1_000_000
	const budget = 8192
	saturated := &provider.Usage{PromptTokens: window - 100, FinishReason: "length"}
	fitsRoom := &provider.Usage{PromptTokens: 500_000, FinishReason: "length"}
	notLength := &provider.Usage{PromptTokens: window - 100, FinishReason: "stop"}
	cases := []struct {
		name  string
		usage *provider.Usage
		want  bool
	}{
		{"nil-usage", nil, false},
		{"incident-shape", saturated, true},
		{"room-left-still-length", fitsRoom, false},
		{"not-length", notLength, false},
	}
	for _, tc := range cases {
		if got := summaryOutputSaturated(window, budget, tc.usage); got != tc.want {
			t.Fatalf("%s: summaryOutputSaturated = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// 验收 缺陷1b：饱和截断跳过 2x 预算重试（现场 14:38:12→14:38:38 白烧第二
// 波）。对偶：非饱和截断仍按任务812 重试一次——原语义不回归。
func TestSummarizeOnceSkipsDoubledBudgetRetryWhenSaturated(t *testing.T) {
	const window = 1_000_000
	fold := []provider.Message{
		{Role: provider.RoleUser, Content: strings.Repeat("word ", 400)},
		{Role: provider.RoleAssistant, Content: strings.Repeat("word ", 400)},
	}

	t.Run("saturated-no-retry", func(t *testing.T) {
		prov := &saturationStubProvider{window: window, script: []saturationReply{
			{promptTokens: window - 30, finish: "length"},
		}}
		a := saturationAgent(t, prov, window)
		_, _, err := a.summarizeOnce(context.Background(), fold, "", true)
		if !errors.Is(err, errSummaryOutputTruncated) {
			t.Fatalf("err = %v, want errSummaryOutputTruncated", err)
		}
		if got := prov.callCount(); got != 1 {
			t.Fatalf("provider calls = %d, want 1: a window-saturated request must not pay the doubled-budget retry", got)
		}
		if est := a.sess.compaction.summarySaturationFoldEst.Load(); est != window-30 {
			t.Fatalf("saturation fingerprint = %d, want %d", est, window-30)
		}
	})

	t.Run("unsaturated-still-retries-once", func(t *testing.T) {
		prov := &saturationStubProvider{window: window, script: []saturationReply{
			{promptTokens: 500_000, finish: "length"},
			{promptTokens: 500_000, text: "- goal: recovered digest"},
		}}
		a := saturationAgent(t, prov, window)
		summary, _, err := a.summarizeOnce(context.Background(), fold, "", true)
		if err != nil {
			t.Fatalf("err = %v, want nil (task-812 retry lands)", err)
		}
		if summary != "- goal: recovered digest" {
			t.Fatalf("summary = %q", summary)
		}
		if got := prov.callCount(); got != 2 {
			t.Fatalf("provider calls = %d, want 2: the non-saturated truncation keeps its one retry", got)
		}
	})
}

// 验收 缺陷1a：闩武装 + 窗饱和指纹 → 「fold fits 预算」的本地尺判定失效，
// pass 直进分段道（不再按漂移估算先烧一轮单发）。对偶①：无指纹时旧行为
// 保留（先跑单发 rung——证明指纹门承重，不是恒跳过）；对偶②：指纹量级与
// 当前 fold 不符（视图已缩水）时不跳过。
func TestSaturationFingerprintRoutesLatchedPassToChunked(t *testing.T) {
	const window = 1_000_000
	const billedSaturated = 1_048_570 // 20261208 现场 provider 计费输入

	build := func(t *testing.T) (*saturationStubProvider, *Agent) {
		prov := &saturationStubProvider{window: window, script: []saturationReply{
			{promptTokens: billedSaturated, text: "- goal: fragment digest"},
		}}
		a := segmentAgent(t, prov, bigWindowSegmentSession(1600), window)
		a.sess.compaction.segmentSummaryLatched.Store(true)
		a.sess.compaction.summarySaturationFoldEst.Store(billedSaturated)
		return prov, a
	}

	t.Run("fingerprint-skips-the-single-rung", func(t *testing.T) {
		trail := captureSlog(t)
		prov, a := build(t)
		if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
			t.Fatalf("prepare = %v", err)
		}
		if n := fragmentRequestCount(prov.recorded()); n == 0 {
			t.Fatal("no fragment requests: the saturated-regime fold must enter the chunked ladder directly")
		}
		// 单发 rung = 携带整个 fold 的那个请求。tl2120 r2 前按字节阈值判
		// （分片都在 digest 上限量级）；ladder 接管修复后粗段合法超 1MB
		// （439K tokens 段 ≈1.76MB wire），改按指令形态判别：tl2120 r2 起
		// fragment/merge 请求只携带各自模板、不再叠单发基底
		// （compact_tl2120r2_test.go 形态钉）——任何带单发 lead 的请求都是
		// 单发 rung 上了线。
		for _, req := range prov.recorded() {
			if requestContains(req, "Compact the preceding conversation prefix") {
				t.Fatal("the single rung rode the wire: a request carries the single-send briefing instruction")
			}
		}
		if r := a.sess.compactionState.LastReceipt; r == nil || r.Status != "applied" {
			t.Fatalf("receipt = %+v, want the chunked digest applied", r)
		}
		if a.sess.compaction.segmentSummaryLatched.Load() {
			t.Fatal("the latch survived a successful pass")
		}
		if est := a.sess.compaction.summarySaturationFoldEst.Load(); est != 0 {
			t.Fatalf("saturation fingerprint = %d, want 0 after a successful install", est)
		}
		if lines := tl1562Lines(trail.String(), "fold fits one summary request"); len(lines) != 0 {
			t.Fatalf("the latch-bypass line fired with the fingerprint armed:\n%s", trail.String())
		}
	})

	t.Run("dual-no-fingerprint-single-rung-runs-first", func(t *testing.T) {
		trail := captureSlog(t)
		prov, a := build(t)
		a.sess.compaction.summarySaturationFoldEst.Store(0) // 对偶①：抹掉指纹=回到修复前世界
		if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
			t.Fatalf("prepare = %v", err)
		}
		if lines := tl1562Lines(trail.String(), "fold fits one summary request"); len(lines) != 1 {
			t.Fatalf("latch-bypass lines = %d, want exactly 1 (the single rung must run when no fingerprint says otherwise):\n%s", len(lines), trail.String())
		}
		if reqs := prov.recorded(); len(reqs) == 0 || requestContains(reqs[0], "This is fragment") {
			t.Fatal("the first request was already a fragment — the dual expects the single rung first")
		}
	})

	t.Run("dual-different-regime-keeps-the-single-rung", func(t *testing.T) {
		prov, a := build(t)
		a.sess.compaction.summarySaturationFoldEst.Store(3_000_000) // 对偶②：指纹量级远超当前 fold（视图已缩水）
		if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
			t.Fatalf("prepare = %v", err)
		}
		if reqs := prov.recorded(); len(reqs) == 0 || requestContains(reqs[0], "This is fragment") {
			t.Fatal("a much smaller fold was routed to fragments by a stale fingerprint — the regime check failed")
		}
	})
}

// 验收 缺陷2（tl2120 拍板②改定语义）：digest ceiling=max(budget×8, 最大档×2)
// ——ladder 合法段（档位+单边界越界+overlap 加宽）一律放行，只裁超出下一
// 几何档的真正异常段（r1 的 min(tiers) 公式曾把粗档全部剁回碎段=16 段现场）；
// 时间序保持；对偶：原子单元超上限保持整块（恢复道兜底不丢内容）。
func TestChunkedFragmentsStayWithinDigestCeiling(t *testing.T) {
	a := agentOverForce(t, &fakeProvider{reply: "- goal: digest"}, foldableSessionOverForce(6))
	ceiling := a.chunkDigestTokenCeiling()
	tiers := a.extractChunkSizes()
	wantCeiling := max(8192*chunkDigestCompressionBound, tiers[len(tiers)-1]*2)
	if ceiling != wantCeiling {
		t.Fatalf("digest ceiling = %d, want %d (tl2120 拍板②：max(budget×8, 最大档×2))", ceiling, wantCeiling)
	}

	// 20 条 × ~2 万 tokens ≈ 40 万 tokens > 上限 131,072（5K 窗单档 64K×2）：
	// 必被切到上限内。
	big := strings.Repeat("word ", 16000) // 80000 ASCII chars ≈ 20000 cold tokens
	var chunk []provider.Message
	for i := 0; i < 20; i++ {
		chunk = append(chunk, provider.Message{Role: provider.RoleUser, Content: big})
	}
	if got := a.guardedSummaryInputTokens(chunk); got <= ceiling {
		t.Fatalf("fixture chunk = %d tokens, want > ceiling %d", got, ceiling)
	}
	pieces := a.splitChunksToDigestCeiling([][]provider.Message{chunk})
	if len(pieces) <= 1 {
		t.Fatal("the over-ceiling chunk was not split")
	}
	for i, piece := range pieces {
		if got := a.guardedSummaryInputTokens(piece); got > ceiling {
			t.Fatalf("piece %d = %d tokens > ceiling %d", i, got, ceiling)
		}
	}
	// 时间序保持：首片装着最旧消息、尾片装着最新消息（splitExtractFragment
	// 左=旧右=新，递归展开保序）。每个 fixture 消息有独立内容可按前缀识别。
	for i, piece := range pieces {
		for _, m := range piece {
			if !strings.HasPrefix(m.Content, big[:20]) {
				t.Fatalf("piece %d carries a foreign message: %q", i, m.Content[:20])
			}
		}
	}
	if pieces[0][0].Content != chunk[0].Content || pieces[len(pieces)-1][len(pieces[len(pieces)-1])-1].Content != chunk[len(chunk)-1].Content {
		t.Fatal("time order broken: oldest/newest message no longer bookend the pieces")
	}
	// 拼回后内容不丢：分片消息总数与原 chunk 一致。
	total := 0
	for _, piece := range pieces {
		total += len(piece)
	}
	if total != len(chunk) {
		t.Fatalf("split lost messages: %d pieces carry %d messages, want %d", len(pieces), total, len(chunk))
	}

	// 对偶：单个原子单元（assistant tool-call + 结果）超上限 → 保持整块，
	// 不许为凑上限制造孤儿 tool result。
	atomic := []provider.Message{
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "t1", Name: "read", Arguments: "{}"}}},
		{Role: provider.RoleTool, ToolCallID: "t1", Content: strings.Repeat("word ", 80000)},
	}
	kept := a.splitChunksToDigestCeiling([][]provider.Message{atomic})
	if len(kept) != 1 || len(kept[0]) != 2 {
		t.Fatalf("atomic over-ceiling chunk was split: %d pieces", len(kept))
	}
}

// 验收 缺陷2 端到端：chunkedFoldSummary 发出的每个 fragment 请求都在 digest
// 上限内（现场 14:40-14:45 四次 length→分裂循环的根治面）。
func TestChunkedFoldSummaryFragmentRequestsStayWithinCeiling(t *testing.T) {
	prov := &saturationStubProvider{window: 1_000_000, script: []saturationReply{
		{promptTokens: 50_000, text: "- goal: fragment digest"},
	}}
	a := segmentAgent(t, prov, bigWindowSegmentSession(1600), 1_000_000)
	fold := bigWindowSegmentSession(1600).Messages
	if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err != nil {
		t.Fatalf("chunkedFoldSummary = %v", err)
	}
	ceiling := a.chunkDigestTokenCeiling()
	sawFragment := false
	for _, req := range prov.recorded() {
		if !requestContains(req, "This is fragment") {
			continue
		}
		sawFragment = true
		// fragment 请求体（不含 system/指令）按冷尺折算不得超上限。
		body := provider.Request{Messages: req.Messages[:len(req.Messages)-1]}
		if got := coldShapeTokens(a.requestCalibrationShape(body)); got > ceiling {
			t.Fatalf("fragment body = %d tokens > ceiling %d", got, ceiling)
		}
	}
	if !sawFragment {
		t.Fatal("no fragment requests reached the provider")
	}
}

// 验收 缺陷3a：压缩 pass 进行中控制面换绑会话（reset/SetSession）→ 下一个
// 摘要请求不发即快速失败，包 errCompressStaleContext（下游 lane 语义不变）
// 与 errCompactionSessionReplaced（理由诚实）；对偶：换代未发生时请求照发。
func TestCompactionRequestBoundaryFailFastOnSessionSwap(t *testing.T) {
	sess := foldableSessionOverForce(6)
	prov := &fakeProvider{reply: "- goal: digest"}
	a := agentOverForce(t, prov, sess)

	stampCtx := func() context.Context {
		return withCompactionEpoch(context.Background(), a.conversationEpoch())
	}
	req := provider.Request{
		MaxTokens: 1024,
		Messages: []provider.Message{
			{Role: provider.RoleUser, Content: "compact this"},
		},
	}

	t.Run("dual-no-swap-request-dispatches", func(t *testing.T) {
		summary, _, err := a.runSummaryRequestWithBudget(stampCtx(), req, 1024, false)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if summary == "" {
			t.Fatal("empty summary without an error")
		}
	})

	t.Run("swap-fails-fast-before-dispatch", func(t *testing.T) {
		before := len(prov.got)
		// pass 在换绑前盖戳（生产=compactToProjectionLocked 入口一次），控制面
		// 随后换绑——后续请求带着旧 epoch 上路才应被判陈旧。
		passCtx := stampCtx()
		a.SetSession(foldableSessionOverForce(6)) // 恢复收养/save 冲突梯子的换绑面
		_, _, err := a.runSummaryRequestWithBudget(passCtx, req, 1024, false)
		if !errors.Is(err, errCompressStaleContext) || !errors.Is(err, errCompactionSessionReplaced) {
			t.Fatalf("err = %v, want both errCompressStaleContext and errCompactionSessionReplaced", err)
		}
		if got := len(prov.got); got != before {
			t.Fatalf("provider requests = %d, want %d: the request must fail before the wire", got, before)
		}
		// 下游 lane 语义：不武装段闩、不进分段道、不进瞬态重试。
		if segmentLatchArmable(err) {
			t.Fatal("the session-swap failure armed the segment latch — it says nothing about the single rung on the new lineage")
		}
		if summarySegmentEscalatable(err) {
			t.Fatal("the session-swap failure escalated into the fragment path")
		}
		if summaryTransientRetryable(err) {
			t.Fatal("the session-swap failure classified as transient — it would burn the retry ladder")
		}
	})

	t.Run("unstamped-ctx-unchanged", func(t *testing.T) {
		// 无 pass 戳的普通摘要调用者不受检查影响（opt-in 语义）。
		if _, _, err := a.runSummaryRequestWithBudget(context.Background(), req, 1024, false); err != nil {
			t.Fatalf("err = %v, want nil: callers outside a compaction pass must not see the liveness check", err)
		}
	})
}

// 验收 缺陷3b：后台 rebuild 轮预算覆盖「单发失败+分块兜底」的完整一轮
// （5min 轮预算是 20261208 两次 deadline 秒败的根因）。参数表锚——改动需
// 连同交付报告的参数表一起改。
func TestProjectionRebuildTimeoutCoversAFullBigFoldRound(t *testing.T) {
	if projectionRebuildTimeout != 20*time.Minute {
		t.Fatalf("projectionRebuildTimeout = %s, want 20m (tl2105: single-request TTFT alone was 230s, the chunked fallback 11m36s; a 5m round budget killed every round)", projectionRebuildTimeout)
	}
	if projectionRebuildTimeout <= compactionAwaitBound {
		t.Fatalf("rebuild round budget %s must exceed the writer await bound %s — a pass a writer queues behind cannot finish inside it", projectionRebuildTimeout, compactionAwaitBound)
	}
}
