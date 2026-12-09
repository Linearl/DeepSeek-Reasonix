package agent

// tl2120 r2（包146 装机复验两异常，rx 补丁27 派单）验收与破坏即红。
//
// 现象A：2.3M fold 手动压缩切 16 段均 ~150K，不按 128/256/512/768 ladder
// 递增（拍板①预期 4-5 段）。根因（file:line）：r1 的
// chunkDigestTokenCeiling=max(budget×8, **min(tiers)**)=125K（session_extract.go），
// 只保证 ceiling ≥ 最小档；250K/500K/750K 粗档全部高于该 ceiling，
// splitChunksToDigestCeiling 把每个粗档剁回最小档碎段，再撞
// maxDigestSafeChunks=ceil(1M/125K)×2=16 封顶——16 段 × ~144K 均值与现场
// 逐位吻合（#1=128.3K 即 ceiling 碎段的最小档投影）。r1 验收
// TestChunkLadderTokensAlignedSegmentCount 只钉了 splitExtractChunks 单级
// （ladder 本级绿），没钉 splitChunksToDigestCeiling 二次接管——假绿判例。
// 修复=ceiling 取 **max(tiers)**：ladder 档零接管（拍板②「不再半路接管」的
// 完整语义），只裁「档位+巨型原子单元越界」的 overshoot 段。
//
// 现象B：分段摘要 8192 截断→本轮中断。定位结论：分段道经
// run.summarize→foldToSummary→runCompactionSummary→summarizeOnce，
// **本就携带与单发对等的双倍预算重试**（compact.go summarizeOnce）+半分裂
// 恢复道（extractFragmentResilient）——rx 疑点「分段走 summarize 无重试」
// 不成立（本文件 TestFragmentTruncationRetriesAtDoubledBudgetAndRoundSurvives
// 以 wire 级请求实锤）。整轮中断是两个放大器的合成：①16 段（现象A）把 pass
// 时长推出 await 界；②fragment 请求经共享 summaryRequest 被再叠一层单发基底
// （compactionInstruction 的「Be exhaustive … prefer over- to under-
// including」+「## Task tree」全量 reproduce）与 fragment 模板的「capture
// everything this fragment establishes」（反 dedupe——碎片间去重设计在 merge
// 层）合流，密段（最新段事实密度最高）digest 写穿 8192。用户疑点「800K 压
// 8K 没超、150K 压 8K 反而超」的 file:line 答案：单发请求（800K→3534）的
// 基底带 supersede/dedupe 语义（compactionInstruction 尾段「Merge valid facts
// … remove facts superseded by later messages」），输出随「独特事实数」而非
// 输入大小走；fragment（150K→爆 8192）的模板要求逐条保全本段确立的事实且
// 叠了双基底。修复=fragment/merge 完整规格原样放行（standaloneBriefingInstruction），
// 不再叠加单发基底。

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// r2Fold 造 guard 尺 ≈tokens 的 fold（与 r1 tokenFold 同构）：每条 200K chars
// ≈ 50K cold tokens。
func r2Fold(messages int) []provider.Message {
	return tokenFold(messages)
}

func r2FragmentRequests(reqs []provider.Request) []provider.Request {
	out := make([]provider.Request, 0, len(reqs))
	for _, req := range reqs {
		if requestContains(req, fragmentBriefingLead) {
			out = append(out, req)
		}
	}
	return out
}

func r2RequestBody(a *Agent, req provider.Request) []provider.Message {
	// 末条=指令消息；其余=system 前缀+段体。
	return req.Messages[:len(req.Messages)-1]
}

// 验收①（现象A）：管线级 ladder 断言——splitExtractChunks+splitChunksToDigestCeiling
// 全链、以 wire 上真实发出的 fragment 请求数计段。1M 窗/2.3M fold → 5 段
// （125K→250K→500K→750K 递增 + 最旧余量段），段形呈 ladder（存在 ≥3×最小档
// 的粗段）；对偶红=r1 的 min(tiers) ceiling 同 fixture 切 16 段（count 红）且
// ceiling=125K < max tier（公式红）——两条断言在旧实现下同时红。
func TestChunkedFoldPipelineLadderSegmentCount(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, script: []saturationReply{
		{promptTokens: 100_000, text: "- goal: fragment digest"},
	}}
	a := segmentAgent(t, prov, NewSession("sys"), window)

	fold := r2Fold(46) // ≈2.3M guard tokens
	foldTokens := a.guardedSummaryInputTokens(fold)
	if foldTokens < 2_200_000 {
		t.Fatalf("fixture fold = %d tokens, want ≈2.3M", foldTokens)
	}
	tiers := a.extractChunkSizes()
	maxTier := tiers[len(tiers)-1]

	// 对偶红公式钉：ceiling 不得低于任何 ladder 档（r1 取 min(tiers)=125K 时
	// 此断言红——那正是 16 段现场的机制面）。
	if ceiling := a.chunkDigestTokenCeiling(); ceiling < maxTier {
		t.Fatalf("digest ceiling = %d < coarsest ladder tier %d — the min-tier ceiling re-splits every coarse chunk (the 16-segment incident)", ceiling, maxTier)
	}

	res, err := a.chunkedFoldSummary(context.Background(), fold, "", nil)
	if err != nil {
		t.Fatalf("chunkedFoldSummary = %v", err)
	}
	if strings.TrimSpace(res.Text) == "" {
		t.Fatal("empty digest")
	}

	frags := r2FragmentRequests(prov.recorded())
	if len(frags) < 4 || len(frags) > 5 {
		t.Fatalf("fragment requests = %d, want 4-5 (拍板① ladder；r1 min-tier ceiling 同 fixture 切 16 段即红)", len(frags))
	}
	// ladder 形：存在 ≥3×最小档的粗段（r1 碎段世界所有段 ≈最小档，此断言红）。
	minTier := tiers[0]
	sawCoarse := false
	total := 0
	for _, req := range frags {
		body := a.guardedSummaryInputTokens(r2RequestBody(a, req))
		total += body
		if body >= 3*minTier {
			sawCoarse = true
		}
		if body < minTier {
			t.Fatalf("fragment body = %d tokens < smallest tier %d — a shape the ladder never cuts", body, minTier)
		}
	}
	if !sawCoarse {
		t.Fatalf("no coarse fragment ≥ 3×min tier (%d): the ladder did not widen — ceiling re-split still owns the shape", 3*minTier)
	}
	// 段覆盖完整（overlap 允许少量重复计量）。
	if total < foldTokens {
		t.Fatalf("fragment bodies total %d tokens < fold %d — the split dropped content", total, foldTokens)
	}
	// merge 恰一次（5 份 digest 一发合并）。
	mergeCount := 0
	for _, req := range prov.recorded() {
		if requestContains(req, mergeBriefingLead) {
			mergeCount++
		}
	}
	if mergeCount != 1 {
		t.Fatalf("merge requests = %d, want 1", mergeCount)
	}
}

// 验收② green 腿（现象B）：fragment 首发撞 finish=length → summarizeOnce 的
// 双倍预算重试在 wire 上真实发生（MaxTokens 8192→16384）→ 整轮绿。这同时是
// rx 疑点「分段走 summarize、无 doubled-budget 重试」的反证：重试与单发道
// 完全对等。对偶红=无重试旧形态下同 script 第二发（16384）不存在、frag1 直接
// 失败、整轮 fail。
func TestFragmentTruncationRetriesAtDoubledBudgetAndRoundSurvives(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
		{promptTokens: 300_000, finish: "length"},                // frag1 首发：非饱和截断（300K ≪ 窗−budget/2）
		{promptTokens: 300_000, text: "- goal: fragment digest"}, // frag1 双倍预算重试：落
		{promptTokens: 100_000, text: "- goal: fragment digest"},
	}}
	a := segmentAgent(t, prov, NewSession("sys"), window)
	fold := r2Fold(46)

	res, err := a.chunkedFoldSummary(context.Background(), fold, "", nil)
	if err != nil {
		t.Fatalf("chunkedFoldSummary = %v — a fragment truncation must not kill the round", err)
	}
	if strings.TrimSpace(res.Text) == "" {
		t.Fatal("empty digest")
	}

	reqs := prov.recorded()
	retries := 0
	for _, req := range reqs {
		if req.MaxTokens == a.summaryOutputBudget()*summaryRetryBudgetMultiplier {
			retries++
		}
	}
	if retries != 1 {
		t.Fatalf("doubled-budget retry requests = %d, want exactly 1 (the fragment lane must own the same 任务812 retry the single lane has)", retries)
	}
	// 首发与重试同体：重试请求携带同一 fragment 指令与同一段体（不重切）。
	// 5 段中 frag1 发 2 条（首发+重试），frag2-5 各 1 条 = 6。
	frags := r2FragmentRequests(reqs)
	if len(frags) != 6 {
		t.Fatalf("fragment requests = %d, want 6 (5 段 + frag1 的同形重试，不重切)", len(frags))
	}
}

// 验收② half-split 腿：fragment 双败（首发+重试都 length）→ 半分裂恢复道
// 接管（左右子段各自带重试预算）→ 整轮绿。对偶红=装机现场「单段截断→整轮
// 中断」的形态：恢复道缺位时同 script 直接 err 非 nil。
func TestFragmentDoubleTruncationHalfSplitsAndRoundSurvives(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, maxOutput: 32768, script: []saturationReply{
		{promptTokens: 300_000, finish: "length"},                // frag1 首发
		{promptTokens: 300_000, finish: "length"},                // frag1 双倍预算重试仍截断
		{promptTokens: 100_000, text: "- goal: fragment digest"}, // 之后全落（含左右子段）
	}}
	a := segmentAgent(t, prov, NewSession("sys"), window)
	fold := r2Fold(46)

	res, err := a.chunkedFoldSummary(context.Background(), fold, "", nil)
	if err != nil {
		t.Fatalf("chunkedFoldSummary = %v — a doubly-truncating fragment must recover through the half-split lane", err)
	}
	if strings.TrimSpace(res.Text) == "" {
		t.Fatal("empty digest")
	}

	reqs := prov.recorded()
	retries := 0
	for _, req := range reqs {
		if req.MaxTokens == a.summaryOutputBudget()*summaryRetryBudgetMultiplier {
			retries++
		}
	}
	// frag1：首发(8192, length) → 双倍预算重试(16384, length) → 半分裂。
	// 子段与其余段一次落，故 16384 恰 1 条。
	if retries != 1 {
		t.Fatalf("doubled-budget retries = %d, want 1 (frag1 双败前的重试；子段首试即落)", retries)
	}
	// fragment 请求数：frag1 首发+重试 2 条 + 左右子段 2 条 + frag2-5 共 4 条 = 8。
	if frags := r2FragmentRequests(reqs); len(frags) != 8 {
		t.Fatalf("fragment requests = %d, want 8 (frag1 双发 + 半分裂两子段 + 其余 4 段)", len(frags))
	}
}

// 验收③（现象B prompt 形态钉）：fragment/merge 请求携带自己的完整简报规格，
// 不再被 summaryRequest 叠加单发基底（「Be exhaustive」+「## Task tree」是
// 密段 digest 写穿 8192 的放大器）；对照腿=单发请求仍携带单发基底（不回归）。
func TestFragmentAndMergeRequestsCarryStandaloneBriefingSpec(t *testing.T) {
	const window = 1_000_000
	prov := &saturationStubProvider{window: window, script: []saturationReply{
		{promptTokens: 100_000, text: "- goal: fragment digest"},
	}}
	a := segmentAgent(t, prov, NewSession("sys"), window)
	fold := r2Fold(46)
	if _, err := a.chunkedFoldSummary(context.Background(), fold, "", nil); err != nil {
		t.Fatalf("chunkedFoldSummary = %v", err)
	}

	singleSendLead := "Compact the preceding conversation prefix"
	for _, req := range prov.recorded() {
		instruction := req.Messages[len(req.Messages)-1].Content
		isFragment := strings.HasPrefix(strings.TrimSpace(instruction), fragmentBriefingLead)
		isMerge := strings.HasPrefix(strings.TrimSpace(instruction), mergeBriefingLead)
		if !isFragment && !isMerge {
			continue
		}
		if strings.Contains(instruction, singleSendLead) {
			t.Fatalf("%s request carries the single-send base instruction (the double-spec output blowup):\n%.120s...",
				map[bool]string{true: "fragment", false: "merge"}[isFragment], instruction)
		}
		if strings.Contains(instruction, "## Task tree") {
			t.Fatal("chunked-lane request still demands the unbounded Task-tree reproduction")
		}
	}
	// 对照腿：单发道基底不回归（同一 agent 的 summarize 走 compactionInstruction）。
	req := a.summaryRequest([]provider.Message{{Role: provider.RoleUser, Content: "word "}}, "")
	if tail := req.Messages[len(req.Messages)-1].Content; !strings.HasPrefix(tail, singleSendLead) {
		t.Fatalf("single-send instruction lost its base: %.80s", tail)
	}
}

// 验收① 公式级对偶红（多窗口扫）：ceiling ≥ 最大档 对每个窗口成立；r1 的
// min(tiers) 公式在多档窗口全红。未知窗 fallback 表（最大档 192K）同钉。
func TestChunkCeilingNeverBelowAnyLadderTier(t *testing.T) {
	for _, window := range []int{10_000, 200_000, 1_000_000, 2_000_000, 8_000_000, 0} {
		prov := &saturationStubProvider{window: window, script: []saturationReply{
			{promptTokens: 1000, text: "- goal: x"},
		}}
		a := segmentAgent(t, prov, NewSession("sys"), window)
		tiers := a.extractChunkSizes()
		ceiling := a.chunkDigestTokenCeiling()
		maxTier := tiers[len(tiers)-1]
		if ceiling < maxTier {
			t.Fatalf("window %d: ceiling %d < coarsest tier %d — min-tier ceiling red (16-segment mechanism)", window, ceiling, maxTier)
		}
		if ceiling < a.summaryOutputBudget()*chunkDigestCompressionBound {
			t.Fatalf("window %d: ceiling %d < digest bound %d", window, ceiling, a.summaryOutputBudget()*chunkDigestCompressionBound)
		}
	}
}
