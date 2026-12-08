package agent

// tl2120 分段压缩单位错位返修验收（P1，包144 装机 B 组实测）：
// 拍板① base=max(窗口/8, 64K) tokens vs 实施 bytes 混用 → 段预算小 2-4 倍；
// digest ceiling（65,536 tokens）第二把尺接管 + maxDigestSafeChunks=32 固定
// 封顶 → 31 段过细 → 压缩窗口分钟级 → context changed 作废互为因果。
// 四条验收：段数≈7±2 档位可辨 / bytes 混用破坏即红 / 压缩期注入写入作废率 /
// 悬浮卡段数==实际请求段数。非目标：并发 4 / overlap 16 不动。

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// tokenFold 构造 guard 尺 ≈tokens 的 fold：ASCII 内容按 cold 尺 chars×0.25。
// 每条消息 200K chars ≈ 50K tokens。
func tokenFold(messages int) []provider.Message {
	fold := make([]provider.Message, 0, messages)
	for i := 0; i < messages; i++ {
		fold = append(fold, provider.Message{Role: provider.RoleUser, Content: strings.Repeat("word ", 40000)})
	}
	return fold
}

// 验收①②：1M 窗 / 3.4M tokens fold → 段数 ≈7±2、档位可辨。
// 破坏即红对偶：base 混回 bytes 语义（旧实现）时同 fixture 切出 31+ 段、
// 段 tokens 掉到 ~32K 量级——两条断言同时红。
func TestChunkLadderTokensAlignedSegmentCount(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, bigThreshold: 900_000}
	a := segmentAgent(t, prov, NewSession("sys"), window)

	fold := tokenFold(68) // ≈3.4M tokens（guard 尺）
	if got := a.guardedSummaryInputTokens(fold); got < 3_000_000 {
		t.Fatalf("fixture fold = %d tokens, want ≥3M", got)
	}
	tiers := a.extractChunkSizes()
	// 拍板①逐字：min tier = max(窗口/8, 64K tokens)——fixture 窗口恰 1,000,000
	// → 窗口/8 = 125,000 tokens（64K floor 不生效）。
	if tiers[0] != window/8 {
		t.Fatalf("min tier = %d tokens, want 窗口/8 = %d tokens (拍板①：max(窗口/8, 64K tokens))", tiers[0], window/8)
	}

	chunks := a.splitExtractChunks(fold, extractChunkOverlapTokens, tiers)
	if len(chunks) < 5 || len(chunks) > 9 {
		t.Fatalf("segments = %d, want 7±2 (拍板① tokens 口径；bytes 混用旧实现切 31+ 段即红)", len(chunks))
	}
	// 档位可辨：段 tokens 覆盖 ≥2 个阶梯档（128K/256K/512K/768K），且最大段
	// 不低于最小档（bytes 混用会把段砍到 ~32K → 此断言红）。
	distinctTiers := map[int]bool{}
	for _, chunk := range chunks {
		tok := a.guardedSummaryInputTokens(chunk)
		if tok < tiers[0]/2 {
			t.Fatalf("segment = %d tokens, below half the smallest tier %d — the bytes/token misalignment signature", tok, tiers[0])
		}
		bucket := 0
		for _, tier := range tiers {
			if tok >= tier/4*3 { // 落在档位的 75% 以上算该档
				bucket = tier
			}
		}
		distinctTiers[bucket] = true
	}
	if len(distinctTiers) < 2 {
		t.Fatalf("segment sizes span %d tiers, want ≥2 visible ladder tiers (128K/256K/512K/768K)", len(distinctTiers))
	}
	// 段覆盖完整：合计 tokens 不少于原 fold（overlap 允许少量重复计量）。
	total := 0
	for _, chunk := range chunks {
		total += a.guardedSummaryInputTokens(chunk)
	}
	if total < a.guardedSummaryInputTokens(fold) {
		t.Fatalf("chunks total %d tokens < fold %d — the split dropped content", total, a.guardedSummaryInputTokens(fold))
	}
	// 封顶挂钩：1M 窗 = ceil(1M/128K)×2 = 16（旧固定 32 退役）。
	if got := a.maxDigestSafeChunks(); got != 16 {
		t.Fatalf("maxDigestSafeChunks = %d, want 16 (ceil(窗口/最小档)×2)", got)
	}
	// ceiling 同口径：≥ 最小档（拍板②），不再对正常档二次接管。
	if ceiling := a.chunkDigestTokenCeiling(); ceiling < tiers[0] {
		t.Fatalf("digest ceiling = %d < min tier %d — the second ruler is taking over the ladder again", ceiling, tiers[0])
	}
}

// slowSegmentProvider wraps a stub with per-request latency so the chunked
// pass stays in flight long enough for concurrent injection writes to race it.
type slowSegmentProvider struct {
	inner     *segmentStubProvider
	perCall   time.Duration
	callDelay func()
}

func (p *slowSegmentProvider) Name() string { return "slow-segment" }

func (p *slowSegmentProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return p.inner.ContextBudgetPolicy()
}

func (p *slowSegmentProvider) Stream(ctx context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.callDelay()
	return p.inner.Stream(ctx, req)
}

// 验收③：压缩期注入写入作废率断言——chunked pass 在飞时并发注入写入走
// tl1669 排队（段数回到 7±2 → 时长回 awaitBound 界内），pass 落地、注入消息
// 入 canonical、作废率 0/2（装机现场：31 段连续作废 2 次）。
func TestChunkedPassSurvivesInjectionWrites(t *testing.T) {
	const window = 800_000
	for round := 0; round < 2; round++ {
		prov := &segmentStubProvider{window: window, bigThreshold: 900_000}
		slow := &slowSegmentProvider{inner: prov, callDelay: func() { time.Sleep(150 * time.Millisecond) }}
		a := segmentAgent(t, slow, bigWindowSegmentSession(2000), window)
		// 2000 turns est ≈1.0M > 窗 800K：规划位预判命中 → pass 直进分段道
		//（装机场景的段数形态），commit CAS 在场（chunkedFoldSummary 直调不产生
		// receipt，作废率必须量在全 pass 上）。

		passDone := make(chan error, 1)
		go func() {
			passDone <- prepareContext(context.Background(), a, CompactionTriggerPressure)
		}()
		time.Sleep(300 * time.Millisecond) // pass 在飞（首段 TTFT 内）

		// 注入三条写入（tl1669 漏斗：排队等 settle，不抢 CAS）。
		injected := []string{"injection-alpha", "injection-beta", "injection-gamma"}
		for _, text := range injected {
			a.appendTurnMessage(context.Background(), provider.Message{Role: provider.RoleUser, Content: text})
		}

		if err := <-passDone; err != nil {
			t.Fatalf("round %d: pressure pass = %v — the pass must land while writes queue behind it", round, err)
		}
		if receipt := a.sess.compactionState.LastReceipt; receipt == nil || receipt.Status != "applied" {
			t.Fatalf("round %d: receipt = %+v, want the chunked digest applied (作废率断言：不得 errCompressStaleContext)", round, a.sess.compactionState.LastReceipt)
		}
		if fragmentRequestCount(prov.recorded()) == 0 {
			t.Fatalf("round %d: the pass never entered the fragment path — the chunked fixture degenerated", round)
		}
		canonical, _ := a.sess.conversation.snapshotMessagesVersion()
		joined := ""
		for _, m := range canonical {
			joined += m.Content + "\n"
		}
		for _, text := range injected {
			if !strings.Contains(joined, text) {
				t.Fatalf("round %d: injected write %q lost — the funnel dropped a queued write", round, text)
			}
		}
	}
}

// 验收④：悬浮卡段数（段台账 live 叶子）== 实际发出的 fragment 请求段数——
// 无 split 形态下两者必须逐一对应。
func TestSegmentLedgerMatchesFragmentRequests(t *testing.T) {
	const window = 1_000_000
	prov := &segmentStubProvider{window: window, bigThreshold: 900_000}
	a := segmentAgent(t, prov, bigWindowSegmentSession(600), window)

	a.compactionLive.begin("manual", 0)
	defer a.compactionLive.stop()
	var mu sync.Mutex
	var lastSegments []event.CompactionSegment
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionProgress && len(e.Compaction.Segments) > 0 {
			mu.Lock()
			lastSegments = e.Compaction.Segments
			mu.Unlock()
		}
	})

	if _, err := a.chunkedFoldSummary(context.Background(), bigWindowSegmentSession(600).Messages, "", func(done, total int) {
		a.compactionLiveFoldProgress(done, total)
	}); err != nil {
		t.Fatalf("chunkedFoldSummary = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	live := 0
	for _, seg := range lastSegments {
		if seg.Status != "split" {
			live++
		}
	}
	fragments := fragmentRequestCount(prov.recorded())
	if live != fragments {
		t.Fatalf("ledger live segments = %d, provider fragment requests = %d — the hover popover would show a count the wire never ran", live, fragments)
	}
	if fragments == 0 {
		t.Fatal("no fragment requests reached the provider")
	}
}
