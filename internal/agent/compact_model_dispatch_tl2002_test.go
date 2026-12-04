package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// tl2002 模型分派测试族：热道（对齐单发 cache_prefix）走对话目的地命中前缀
// 缓存；冷道（miss 形态 / cold_batch 批量）维持 tl707 冷压缩模型口径。
// 破坏即红对偶：热道低命中 WARN（前缀对齐失效嫌疑）与未设置冷压缩模型时
// 热压缩正常回退。

// cacheUsageProvider wraps a fake provider and emits a usage chunk with the
// given cache split, so the hot-lane WARN readout has a measurement to judge.
type cacheUsageProvider struct {
	fakeProvider
	hit, miss int
}

func (p *cacheUsageProvider) Stream(ctx context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	ch, err := p.fakeProvider.Stream(ctx, req)
	if err != nil {
		return ch, err
	}
	out := make(chan provider.Chunk, len(ch)+1)
	go func() {
		defer close(out)
		for c := range ch {
			out <- c
		}
		out <- provider.Chunk{Type: provider.ChunkUsage, Usage: &provider.Usage{
			PromptTokens:    p.hit + p.miss,
			TotalTokens:     p.hit + p.miss,
			CacheHitTokens:  p.hit,
			CacheMissTokens: p.miss,
		}}
	}()
	return out, nil
}

// 验收①分派半边：armed 冷压缩模型时，热会话的全量压缩摘要请求（对齐 replay
// 形态）必须走对话目的地——冷压缩模型零调用，用量事件归因对话 ref + 构造
// pricing（成本对偶的记账面：热压缩按对话模型命中价计费）。
func TestHotFullCompactionServesConversationDestination(t *testing.T) {
	pricing := &provider.Pricing{Currency: "USD", Input: 3}
	compactPricing := &provider.Pricing{Currency: "USD", Input: 0.5}
	home := &destCountProvider{Provider: &fakeProvider{reply: "home digest", promptTokens: 42}}
	econ := &destCountProvider{Provider: &fakeProvider{reply: "econ digest", promptTokens: 42}}
	resolver := &fakeModelResolver{providers: map[string]provider.Provider{
		"econ/m3": econ,
	}}
	sink := &recordSink{}
	sess := foldableSessionOverForce(6)
	a := New(home, nil, sess, Options{
		ModelRef:            "fake/a",
		Pricing:             pricing,
		ModelResolver:       resolver,
		CompactModel:        "econ/m3",
		CompactModelPricing: compactPricing,
		ContextWindow:       5000,
		CompactRatio:        0.5, RecentKeep: 2,
		ArchiveDir: t.TempDir(),
	}, sink)

	if err := prepareContext(context.Background(), a, CompactionTriggerManual); err != nil {
		t.Fatalf("manual compact = %v", err)
	}
	if got := home.calls.Load(); got != 1 {
		t.Fatalf("conversation destination served %d summary requests, want 1 (hot lane)", got)
	}
	if got := econ.calls.Load(); got != 0 {
		t.Fatalf("compact model served %d summary requests, want 0 (the aligned request must not pay the compact lane)", got)
	}
	if resolver.last.Ref != "" {
		t.Fatalf("resolver saw ref %q, want untouched (the hot lane never consults the compact resolver)", resolver.last.Ref)
	}
	events := sink.kinds(event.Usage)
	if len(events) != 1 {
		t.Fatalf("usage events = %d, want exactly 1 compaction event", len(events))
	}
	if events[0].ModelRef != "fake/a" || events[0].UsageSource != event.UsageSourceCompaction {
		t.Fatalf("usage event = ref %q source %q, want the conversation ref + compaction source", events[0].ModelRef, events[0].UsageSource)
	}
	if events[0].Pricing != pricing {
		t.Fatal("usage event lost the construction pricing (hot compaction must bill the conversation model)")
	}
	r := a.sess.compactionState.LastReceipt
	if r == nil || r.Status != "applied" {
		t.Fatalf("receipt = %+v, want an applied fold", r)
	}
}

// 验收②：cold_batch 批量（desktop 冷循环 / tl2001 复用口径）即使在对齐形态
// 下也走冷压缩模型——会话前缀早已凉透，热道命中不成立，全价 miss 必须落
// 在便宜的压缩模型上（口径不变，回归钉）。
func TestColdBatchTriggerServesCompactDestination(t *testing.T) {
	compactPricing := &provider.Pricing{Currency: "USD", Input: 0.5}
	home := &destCountProvider{Provider: &fakeProvider{reply: "home digest", promptTokens: 42}}
	econ := &destCountProvider{Provider: &fakeProvider{reply: "econ digest", promptTokens: 42}}
	resolver := &fakeModelResolver{providers: map[string]provider.Provider{
		"econ/m3": econ,
	}}
	sess := foldableSessionOverForce(6)
	a := New(home, nil, sess, Options{
		ModelRef:            "fake/a",
		ModelResolver:       resolver,
		CompactModel:        "econ/m3",
		CompactModelPricing: compactPricing,
		ContextWindow:       5000,
		CompactRatio:        0.5, RecentKeep: 2,
		ArchiveDir: t.TempDir(),
	}, event.Discard)

	if err := prepareContext(context.Background(), a, CompactionTriggerColdBatch); err != nil {
		t.Fatalf("cold-batch compact = %v", err)
	}
	if got := econ.calls.Load(); got != 1 {
		t.Fatalf("compact model served %d summary requests, want 1 (cold batch keeps the 冷压缩模型)", got)
	}
	if got := home.calls.Load(); got != 0 {
		t.Fatalf("conversation destination served %d summary requests, want 0", got)
	}
}

// 验收②对偶：miss 形态（slim 转写）即使非 cold_batch 也走冷压缩模型——
// 转写形态与已缓存前缀零重合。
func TestMissShapedSlimSummaryServesCompactDestination(t *testing.T) {
	home := &destCountProvider{Provider: &fakeProvider{reply: "home digest", promptTokens: 42}}
	econ := &destCountProvider{Provider: &fakeProvider{reply: "econ digest", promptTokens: 42}}
	resolver := &fakeModelResolver{providers: map[string]provider.Provider{
		"econ/m3": econ,
	}}
	sess := foldableSessionOverForce(3)
	a := New(home, nil, sess, Options{
		ModelRef:      "fake/a",
		ModelResolver: resolver,
		CompactModel:  "econ/m3",
		ContextWindow: 5000,
		ArchiveDir:    t.TempDir(),
	}, event.Discard)

	res, _, err := a.summarizeFold(context.Background(), CompactionTriggerManual,
		sess.Messages, "", 100, SummaryInputSlim, foldRequest{})
	if err != nil {
		t.Fatalf("slim summarizeFold = %v", err)
	}
	if !strings.Contains(res.Text, "econ digest") {
		t.Fatalf("summary = %q, want the compact model's reply", res.Text)
	}
	if got := econ.calls.Load(); got != 1 {
		t.Fatalf("compact model served %d requests, want 1 (slim cannot hit the prefix cache)", got)
	}
	if got := home.calls.Load(); got != 0 {
		t.Fatalf("conversation destination served %d requests, want 0", got)
	}
	if res.ServingHot {
		t.Fatal("slim lane must stamp ServingHot=false")
	}
	if res.ServingRef != "econ/m3" {
		t.Fatalf("serving ref stamp = %q, want the compact ref", res.ServingRef)
	}
}

// 验收⑤②破坏即红：冷压缩模型未设置时热压缩照常（回退对话目的地，不报错、
// 不触碰 resolver）——707 之前的缺省形态在热道上逐字节保持。
func TestHotCompactWithoutCompactModelUnchanged(t *testing.T) {
	home := &destCountProvider{Provider: &fakeProvider{reply: "home digest", promptTokens: 42}}
	sess := foldableSessionOverForce(3)
	a := New(home, nil, sess, Options{
		ModelRef:      "fake/a",
		ContextWindow: 5000,
		ArchiveDir:    t.TempDir(),
	}, event.Discard)

	summary, _, err := a.summarize(context.Background(), sess.Messages[1:], "", true)
	if err != nil {
		t.Fatalf("hot summarize without an armed compact model = %v, want the conversation destination to serve", err)
	}
	if !strings.Contains(summary, "home digest") {
		t.Fatalf("summary = %q, want the conversation reply", summary)
	}
	if got := home.calls.Load(); got != 1 {
		t.Fatalf("conversation destination served %d requests, want 1", got)
	}
	if _, armed := a.compactModelResolvedForTest(); armed {
		t.Fatal("no compact model is armed; the resolution cache must stay empty")
	}
}

// 验收⑤①破坏即红：热道请求实测 hit=0（前缀对齐失效签名）时 WARN 必须出现；
// 冷道同读数不告警（miss 是冷道的预期形态）。
func TestHotCompactLowHitRatioWarns(t *testing.T) {
	logs := captureSlogFor912(t)
	home := &destCountProvider{Provider: &cacheUsageProvider{
		fakeProvider: fakeProvider{reply: "home digest"},
		hit:          0, miss: 500,
	}}
	sess := foldableSessionOverForce(3)
	a := New(home, nil, sess, Options{
		ModelRef:      "fake/a",
		ContextWindow: 5000,
		ArchiveDir:    t.TempDir(),
	}, event.Discard)

	if _, _, err := a.summarize(context.Background(), sess.Messages[1:], "", true); err != nil {
		t.Fatalf("hot summarize = %v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "prefix alignment suspect") {
		t.Fatalf("hot compaction with hit=0 must WARN on prefix alignment, log:\n%s", out)
	}
	if !strings.Contains(out, "cache_hit_tokens=0") || !strings.Contains(out, "cache_miss_tokens=500") {
		t.Fatalf("WARN must carry the hit/miss readout, log:\n%s", out)
	}

	// 冷道对偶：同读数（hit=0）是冷道的预期形态，不得告警。
	logs.Reset()
	if _, _, err := a.summarize(context.Background(), sess.Messages[1:], "", false); err != nil {
		t.Fatalf("cold summarize = %v", err)
	}
	if strings.Contains(logs.String(), "prefix alignment suspect") {
		t.Fatalf("cold compaction must not trip the hot-lane WARN, log:\n%s", logs.String())
	}
}

// 阈值可配：env 覆盖生效、越界/非法值回退默认 0.80、命中达标不告警。
func TestHotCompactHitWarnThresholdEnv(t *testing.T) {
	t.Setenv("REASONIX_HOT_COMPACT_HIT_WARN_RATIO", "0.5")
	if got := hotCompactHitWarnThreshold(); got != 0.5 {
		t.Fatalf("threshold = %v, want the env override 0.5", got)
	}
	if hotCompactHitRatioWarn(60, 40) {
		t.Fatal("hit ratio 0.6 must stay silent under the 0.5 threshold")
	}
	if !hotCompactHitRatioWarn(40, 60) {
		t.Fatal("hit ratio 0.4 must warn under the 0.5 threshold")
	}

	t.Setenv("REASONIX_HOT_COMPACT_HIT_WARN_RATIO", "not-a-number")
	if got := hotCompactHitWarnThreshold(); got != hotCompactHitWarnDefault {
		t.Fatalf("threshold = %v, want the default on a malformed env value", got)
	}
	t.Setenv("REASONIX_HOT_COMPACT_HIT_WARN_RATIO", "1.5")
	if got := hotCompactHitWarnThreshold(); got != hotCompactHitWarnDefault {
		t.Fatalf("threshold = %v, want the default on an out-of-range env value", got)
	}
	// 默认阈值 0.80 下：前缀对齐成立的高命中（0.9）静默——验收①的
	// 「实测 cache_read 占比高 = 命中成立」单测代理面。
	t.Setenv("REASONIX_HOT_COMPACT_HIT_WARN_RATIO", "")
	if got := hotCompactHitWarnThreshold(); got != hotCompactHitWarnDefault {
		t.Fatalf("threshold = %v, want the default with the env unset", got)
	}
	if hotCompactHitRatioWarn(90, 10) {
		t.Fatal("a 0.9 hit ratio must stay silent under the default 0.80 threshold")
	}
	// 无测量不告警：usage 缺 cache 面（hit+miss=0）是「没测到」不是「失效」。
	if hotCompactHitRatioWarn(0, 0) {
		t.Fatal("zero hit AND zero miss is no measurement, not an alignment failure")
	}
}

// 验收①前缀对齐面：摘要请求 = 归一化对话视图（逐字节同形）+ 恰一条追加的
// 压缩指令——这是热道命中前缀缓存的字节级前提。
func TestSummaryRequestPrefixAlignedWithConversationView(t *testing.T) {
	home := &fakeProvider{reply: "digest"}
	sess := foldableSessionOverForce(6)
	a := New(home, nil, sess, Options{ModelRef: "fake/a", ContextWindow: 5000, ArchiveDir: t.TempDir()}, event.Discard)

	view := a.modelVisibleMessages()
	req := a.summaryRequest(view, "")
	want := a.normalizeModelRequestMessages(view)
	if len(req.Messages) != len(want)+1 {
		t.Fatalf("summary request carries %d messages, want the normalized view (%d) + exactly one appended instruction", len(req.Messages), len(want))
	}
	if !reflect.DeepEqual(req.Messages[:len(want)], want) {
		t.Fatal("summary request prefix diverges from the normalized conversation view — the hot lane could never hit the prefix cache")
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Role != provider.RoleUser || !IsCompactionBriefingInstruction(last.Content) {
		t.Fatalf("appended message = role %q, want the compaction instruction user message", last.Role)
	}
	// 工具面同形：与对话请求同源（providerToolSchemas），序列化前缀才可能重合。
	if len(a.summaryRequest(view, "").Tools) != len(a.providerToolSchemas()) {
		t.Fatal("summary request tool surface diverges from the conversation tool surface")
	}
}

// cold_batch 标签继承 manual 折叠语义（裁段门/单飞预算/失败救援一致）——
// desktop 冷循环从 manual 标签迁来，行为只差模型分派。
func TestColdBatchTriggerIsManualClass(t *testing.T) {
	if !IsManualClassTrigger(CompactionTriggerColdBatch) {
		t.Fatal("cold_batch must carry the manual behavior class (the cold loop's fold semantics are unchanged)")
	}
}
