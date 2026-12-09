package agent

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl1396 红线测试（tl2019 后单线口径）。判据设计与任务书一致：
//
//	全量压缩相对下降线（hitAfter ≥ hitBefore × 场景系数）是唯一判据——
//	重写投影必然断前缀（原态①豁免的理论必然），partial 绝对线（原态③）
//	已由 tl2019 废除（与折叠本性结构性冲突）。
//
// 全量变换由真实投影构建器 buildVisibleCompressionProjection 驱动——判据
// 钉住的是压缩链的实际产出，不是它的一个模型。partial 形态样本（保头逐字
// 保留 + 中后段小折）保留为退役证据面（TestPartialRedlineRetired_TL2019）。

// synCompactionSession 生成一段合成会话：固定 system 头 + n 轮
// user/assistant 交错（约 1/3 轮带 toolcall+toolresult）。所有尺寸随机但
// 由 seed 锚定，保证判据读数可复现。
func synCompactionSession(rng *rand.Rand) []provider.Message {
	n := 10 + rng.IntN(30) // 10..39 轮
	text := func(lo, hi int) string {
		return strings.Repeat(string(rune('a'+rng.IntN(26))), lo+rng.IntN(hi-lo+1))
	}
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 1800+rng.IntN(800))},
	}
	for range n {
		msgs = append(msgs, provider.Message{Role: provider.RoleUser, Content: text(100, 600)})
		if rng.IntN(3) == 0 {
			msgs = append(msgs,
				provider.Message{
					Role: provider.RoleAssistant,
					ToolCalls: []provider.ToolCall{{
						ID:        fmt.Sprintf("call_%d", rng.Int64N(1<<62)),
						Name:      "read_file",
						Arguments: `{"path":"` + text(8, 40) + `"}`,
					}},
				},
				provider.Message{Role: provider.RoleTool, ToolCallID: "x", Content: text(200, 800)})
		} else {
			msgs = append(msgs, provider.Message{Role: provider.RoleAssistant, Content: text(100, 600)})
		}
	}
	return msgs
}

// fullFoldProjection 走压缩链的真实投影构建器，把 visible[head:start] 折成
// 一条 summary（summary 尺寸按折叠内容的 foldRatio 近似典型压缩率）。
func fullFoldProjection(visible []provider.Message, start int, foldRatio float64) []provider.Message {
	fold := visible[1:start]
	foldChars := charsOfMessages(fold)
	summary := strings.Repeat("s", max(200, int(float64(foldChars)*foldRatio)))
	plan := visibleCompressionPlan{firstFold: 1}
	plan.foldMask = make([]bool, len(visible))
	for i := 1; i < start; i++ {
		plan.foldMask[i] = true
	}
	// buildVisibleCompressionProjection 自己包 formatSummaryMessage，这里传裸文本。
	out, _ := buildVisibleCompressionProjection(visible, plan, summary, -1)
	return out
}

// partialFoldProjection 是 tl1397 小段增量压缩的形态模型：保头 [0:k]
// 逐字节保留，仅把 [k:end] 折成一条小 summary，尾部原样保留。
func partialFoldProjection(visible []provider.Message, k, end int, foldRatio float64) []provider.Message {
	foldChars := charsOfMessages(visible[k:end])
	summary := strings.Repeat("s", max(50, int(float64(foldChars)*foldRatio)))
	out := append(append([]provider.Message(nil), visible[:k]...), formatSummaryMessage(SummaryKindFull, summary))
	return append(out, visible[end:]...)
}

// 标定池样本：before/cached（上一请求已缓存的前缀）压缩计划齐备。
type calibSample struct {
	turns      int
	startRatio float64 // fold 起点在会话消息中的位置
	foldRatio  float64 // 折叠压缩率
	hitBefore  float64
	hitAfter   float64
	ratio      float64 // hitAfter / hitBefore
}

func buildCalibSample(rng *rand.Rand) calibSample {
	visible := synCompactionSession(rng)
	n := len(visible)
	start := 1 + int(float64(n-1)*(0.3+rng.Float64()*0.5)) // fold 起点 30%..80%
	s := calibSample{
		turns:      n,
		startRatio: float64(start) / float64(n),
		foldRatio:  0.10 + rng.Float64()*0.20, // 典型压缩率 10%..30%
	}
	// cached = 上一请求的前缀（before 去掉最后一轮，即 2 条消息）。
	cached := visible[:max(1, n-2)]
	s.hitBefore = PrefixCacheHitRate(cached, visible)
	projected := fullFoldProjection(visible, start, s.foldRatio)
	s.hitAfter = PrefixCacheHitRate(cached, projected)
	if s.hitBefore <= 0 {
		s.hitBefore = 1e-9
	}
	s.ratio = s.hitAfter / s.hitBefore
	return s
}

// TestFullCompressionCacheRedline 态②门禁本体：合成池每个样本经真实投影
// 构建器做全量压缩，相对下降不得破线。系数是标定测试实测的保守下界
// （向下取 0.05 网格），标定测试与门禁共用同一个池，系数不可能漂移到
// 实测值之上。
func TestFullCompressionCacheRedline(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x71396, 0x1396))
	for i := range 240 {
		s := buildCalibSample(rng)
		if err := CheckCompressCacheRedline(CompressScenarioFull, s.hitBefore, s.hitAfter); err != nil {
			t.Fatalf("sample %d (turns=%d start=%.2f fold=%.2f): %v", i, s.turns, s.startRatio, s.foldRatio, err)
		}
	}
}

// TestFullCompressionLegitimatelyLowHitPasses tl2019 钉子：全量压缩的合法
// 样本普遍低命中（重写投影必然断前缀）——tl2019 废除 partial 绝对线后，
// 相对线是唯一判据，这些低命中样本全部放行，不得被任何绝对线误伤。
func TestFullCompressionLegitimatelyLowHitPasses(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x71396, 0x1396))
	below95 := 0
	for range 60 {
		s := buildCalibSample(rng)
		if s.hitAfter < 0.95 {
			below95++
		}
		if err := CheckCompressCacheRedline(CompressScenarioFull, s.hitBefore, s.hitAfter); err != nil {
			t.Fatalf("full sample inside its relative budget must pass: %v", err)
		}
	}
	if below95 == 0 {
		t.Fatal("calibration: no full-compression sample landed below 95%% hit — the low-hit premise is not exercised by reality, re-check the pool")
	}
	t.Logf("evidence: %d/60 full-compression samples sit below 95%% hit (as theory requires) and all pass the relative line", below95)
}

// TestFullCompressionCacheCalibration 场景系数标定（验收③，首版数据入库）：
// 同一合成池实测 hitAfter/hitBefore，输出 min/mean/p10，并断言入库系数
// 不高于实测保守下界。改压缩链后重跑此测试即可复现标定。
func TestFullCompressionCacheCalibration(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x71396, 0x1396))
	ratios := make([]float64, 0, 240)
	minS := calibSample{}
	for i := range 240 {
		s := buildCalibSample(rng)
		ratios = append(ratios, s.ratio)
		if i == 0 || s.ratio < minS.ratio {
			minS = s
		}
	}
	sum := 0.0
	for _, r := range ratios {
		sum += r
	}
	// p10（保守分位）。
	sorted := append([]float64(nil), ratios...)
	slicesSortFloat(sorted)
	p10 := sorted[len(sorted)*10/100]
	t.Logf("calibration pool: n=%d min=%.4f (turns=%d start=%.2f fold=%.2f hitBefore=%.4f hitAfter=%.4f) mean=%.4f p10=%.4f",
		len(ratios), minS.ratio, minS.turns, minS.startRatio, minS.foldRatio, minS.hitBefore, minS.hitAfter, sum/float64(len(ratios)), p10)
	if minS.ratio < fullCompressionCacheFloorRatio {
		t.Fatalf("calibration: measured lower bound %.4f < committed coefficient %.2f — the stored coefficient is not a conservative bound; re-measure and re-commit it",
			minS.ratio, fullCompressionCacheFloorRatio)
	}
}

func slicesSortFloat(xs []float64) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}

// TestPartialRedlineRetired_TL2019 退役钉子（tl2019）：partial 场景的 95%
// 绝对线判定已废除——判据与折叠本性结构性冲突（分叉点=笔记插入点，保头
// 要 ≈19×(笔记+尾) 才能过线，正常摘要下不可满足；全量压缩也从未追求 95%）。
// 本测试保留原标定池的合法/中段/负压缩三类样本读数作为证据（旧世界下中段
// 与负压缩样本必破线），并钉住：partial 场景名落 unknown-scenario 报错——
// 任何人重新加回 partial 分支/绝对线，本测试必红（破坏即红对偶）。
func TestPartialRedlineRetired_TL2019(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x71397, 0x1397))
	// 证据面：旧「合法」小折样本（保头占比高）与旧「破线」样本（中段折/
	// 负压缩膨胀）都只是普通读数，不再有绝对线裁决。
	for i := range 10 {
		visible := synCompactionSession(rng)
		n := len(visible)
		k := n * 97 / 100
		partial := partialFoldProjection(visible, k, n, 0.1+rng.Float64()*0.5)
		hit := PrefixCacheHitRate(visible, partial)
		if hit <= 0 || hit > 1 {
			t.Fatalf("sample %d: scorer readout out of range (hit=%v)", i, hit)
		}
	}
	// 中段折样本：旧世界 hit≈50% 必破线；新世界只是普通读数（低于 0.95 仍
	// 成立，证明样本确属旧世界会拒的档位——事务级放行由
	// compact_ranges_tl2019_test.go 的 hit<0.95 且安装用例钉住）。
	visible := synCompactionSession(rand.New(rand.NewPCG(0x71397, 0x1)))
	n := len(visible)
	k := n / 2
	mid := partialFoldProjection(visible, k, k+max(1, n/10), 0.3)
	midHit := PrefixCacheHitRate(visible, mid)
	if midHit >= 0.95 {
		t.Fatalf("mid-context partial sample should sit below 0.95 (proving it is a would-have-been-rejected tier), got %v", midHit)
	}
	// 退役钉子：partial 场景名必须报 unknown——绝对线复活即红。
	if err := CheckCompressCacheRedline("partial", 1.0, midHit); err == nil {
		t.Fatal("the partial absolute line was retired by tl2019; a partial scenario branch must not come back silently")
	}
}
