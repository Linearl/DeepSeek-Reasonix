package agent

import (
	"context"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// tl2036 R1 模型分派测试族：trigger→lane 语义拆分——cold_cache（task-297
// 桌面冷缓存循环）跟随请求形态分派，对齐 replay 形态走对话模型命中还热的
// 前缀缓存（切模型即烧前缀，promptCacheKey carries modelRef）；cold_batch
// （tl2001 项目右键批量）维持冷压缩模型口径不变。成对断言破坏即红：
// 映射任一半被翻（cold_cache 强冷 / cold_batch 放热）本文件即红。

// 成对断言①（纯映射面）：triggerForcesColdLane 的完整映射——cold_batch 是
// 唯一强制冷道的标签，cold_cache 与全部手动族标签都交还给形态规则。任何
// 一半被翻（把 cold_cache 也算进强制冷道，或把 cold_batch 放热）即红。
func TestTriggerForcesColdLaneMappingTl2036(t *testing.T) {
	if !triggerForcesColdLane(CompactionTriggerColdBatch) {
		t.Fatal("cold_batch must force the cold lane (tl2001 批量：前缀结构性凉透，全价 miss 落在便宜的冷压缩模型)")
	}
	if triggerForcesColdLane(CompactionTriggerColdCache) {
		t.Fatal("cold_cache must NOT force the cold lane (tl2036 R1：循环压的是还热的会话，切模型即烧前缀——对齐形态必须走对话模型)")
	}
	for _, tr := range []string{CompactionTriggerManual, CompactionTriggerUI, CompactionTriggerSlash, CompactionTriggerServe} {
		if triggerForcesColdLane(tr) {
			t.Fatalf("trigger %q must not force the cold lane (shape dispatch decides)", tr)
		}
	}
}

// 成对断言②（行为面·cold_cache 半）：armed 冷压缩模型时，cold_cache 全量
// 压缩的摘要请求（对齐 replay 形态）必须走对话目的地——冷压缩模型零调用，
// 用量事件归因对话 ref。tl2002 旧行为（cold_cache 骑 cold_batch 标签全数
// 派冷）下本测试红：econ.calls 会是 1。
func TestColdCacheTriggerServesConversationDestination(t *testing.T) {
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
		ModelResolver:       resolver,
		CompactModel:        "econ/m3",
		CompactModelPricing: compactPricing,
		ContextWindow:       5000,
		CompactRatio:        0.5, RecentKeep: 2,
		ArchiveDir: t.TempDir(),
	}, sink)

	if err := prepareContext(context.Background(), a, CompactionTriggerColdCache); err != nil {
		t.Fatalf("cold-cache compact = %v", err)
	}
	if got := home.calls.Load(); got != 1 {
		t.Fatalf("conversation destination served %d summary requests, want 1 (cold_cache rides the hot lane on the aligned shape)", got)
	}
	if got := econ.calls.Load(); got != 0 {
		t.Fatalf("compact model served %d summary requests, want 0 (switching models burns the warm prefix — promptCacheKey carries modelRef)", got)
	}
	events := sink.kinds(event.Usage)
	if len(events) != 1 {
		t.Fatalf("usage events = %d, want exactly 1 compaction event", len(events))
	}
	if events[0].ModelRef != "fake/a" {
		t.Fatalf("usage event ref = %q, want the conversation ref fake/a", events[0].ModelRef)
	}
	r := a.sess.compactionState.LastReceipt
	if r == nil || r.Trigger != CompactionTriggerColdCache {
		t.Fatalf("receipt trigger = %+v, want %q (the label must reach the receipt for attribution)", r, CompactionTriggerColdCache)
	}
}

// 成对断言②对偶半（行为面·cold_batch 半）：同一 armed 形态下 cold_batch
// 仍走冷压缩模型——tl2036 只拆 cold_cache，tl2001 批量口径零漂移。
func TestColdBatchTriggerStillServesCompactDestinationTl2036(t *testing.T) {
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
		CompactModelPricing: &provider.Pricing{Currency: "USD", Input: 0.5},
		ContextWindow:       5000,
		CompactRatio:        0.5, RecentKeep: 2,
		ArchiveDir: t.TempDir(),
	}, event.Discard)

	if err := prepareContext(context.Background(), a, CompactionTriggerColdBatch); err != nil {
		t.Fatalf("cold-batch compact = %v", err)
	}
	if got := econ.calls.Load(); got != 1 {
		t.Fatalf("compact model served %d summary requests, want 1 (cold_batch keeps the 冷压缩模型)", got)
	}
	if got := home.calls.Load(); got != 0 {
		t.Fatalf("conversation destination served %d summary requests, want 0", got)
	}
}

// cold_cache 标签继承 manual 折叠语义（与 cold_batch 同族，折叠核心一致，
// 行为只差分派车道）。
func TestColdCacheTriggerIsManualClass(t *testing.T) {
	if !IsManualClassTrigger(CompactionTriggerColdCache) {
		t.Fatal("cold_cache must carry the manual behavior class (the task-297 loop's fold semantics are unchanged)")
	}
}

// 未配冷压缩模型时 cold_cache 走对话模型（缺省形态）：armed 面之外的第二
// 证据——生产缺省（没人配 compact model）下循环摘要请求的 model ref =
// 对话模型，验收①的确定性代理面。
func TestColdCacheTriggerWithoutCompactModelServesConversation(t *testing.T) {
	home := &destCountProvider{Provider: &fakeProvider{reply: "home digest", promptTokens: 42}}
	sess := foldableSessionOverForce(6)
	a := New(home, nil, sess, Options{
		ModelRef:      "fake/a",
		ContextWindow: 5000,
		CompactRatio:  0.5, RecentKeep: 2,
		ArchiveDir: t.TempDir(),
	}, event.Discard)

	if err := prepareContext(context.Background(), a, CompactionTriggerColdCache); err != nil {
		t.Fatalf("cold-cache compact without an armed compact model = %v", err)
	}
	if got := home.calls.Load(); got != 1 {
		t.Fatalf("conversation destination served %d summary requests, want 1 (the default configuration serves the loop on the conversation model)", got)
	}
	if _, armed := a.compactModelResolvedForTest(); armed {
		t.Fatal("no compact model is armed; the resolution cache must stay empty")
	}
}
