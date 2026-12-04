package agent

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2019 (20261204 用户三次拍板,方案 a):ranges 触发兜底对齐规格——
// 保头膨胀阀/段窗帽/几何门三门删除,同尺装门
// 95% 红线(partial 场景)一并废除,笔记输出预算固定 [256,4096](废除
// window/200 比例缩放)。触发条件回到规格 4 条(开关开 / <80% 全量线 /
// 段≥阈值 / 段非空);触发兜底由回合间隙写入承担(tl2017 B 腿)。
//
// 本文件钉住任务书验收 3/4 与派单书「开关全关=模型可见面逐字节一致」条款:
//  1. 预算固定:任意窗口预算=4096,下限 256,比例缩放废除(破坏即红:
//     恢复 window/200 缩放必红);
//  2. 场景①用户实例复刻:40K 保头+段 50K 首折 → 折叠执行、笔记 ≤4096、
//     折后回落 ~50K;
//  3. 场景②preserved>半窗+段≥50K → 折叠执行(原保头膨胀阀用例
//     反转为通过,恢复 valve 必红);
//  4. 场景③段 250K~1M → 折叠执行(原段窗帽用例反转为通过,
//     恢复 over-cap 必红);
//  5. 场景④折后命中 <95% 档不再被拒(原几何门/装门红线用例反转
//     为通过):80% 档 + ≈95% 边缘卡线案例,实测 hit<0.95 且安装——
//     红线在预检或装门任一位置复活必红;
//  6. 开关全关 = Prepare 前后模型可见面逐字节一致。

// rangesManualDigestSession_TL2019 手工构造「基线摘要头 + delta 段」会话:
// system 4K 字符 + digest(digestChars 字符,手工基线摘要,不跑全量) +
// deltaPairs 轮 user/assistant(每条 ~8000 字符 ≈ 2000 计费 token)。测试
// 包 TestMain 默认关闭尾部保护区(既有折叠语义测试世界),投影尾缀为空,
// 折叠区=整个 delta 段——各场景的命中/回落断言按此口径构造。
func rangesManualDigestSession_TL2019(digestChars, deltaPairs int) *Session {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)},
		formatSummaryMessage(strings.Repeat("D", digestChars)),
	}
	for range deltaPairs {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: "delta question " + strings.Repeat("d", 7984)},
			provider.Message{Role: provider.RoleAssistant, Content: "delta answer " + strings.Repeat("w", 7987)},
		)
	}
	return &Session{Messages: msgs}
}

// runRangesFoldScenario_TL2019 跑一次 pressure 通道 Prepare(阈值钩子钉
// 50000,与规格默认一致),返回 Prepare 前后视图、笔记请求的 MaxTokens 与
// agent(供计费尺读数断言)。
func runRangesFoldScenario_TL2019(t *testing.T, window, digestChars, deltaPairs int, note string) (*Agent, []provider.Message, []provider.Message, int) {
	t.Helper()
	withThresholdHook(t, 50_000)
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{note}}
	sess := rangesManualDigestSession_TL2019(digestChars, deltaPairs)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: window, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	pre := a.modelVisibleMessages()
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	post := a.modelVisibleMessages()
	reqs := prov.requests()
	if len(reqs) == 0 {
		t.Fatal("no note request captured (the fold never consulted the model)")
	}
	return a, pre, post, reqs[len(reqs)-1].MaxTokens
}

// 验收3:预算固定 clamp [256,4096]——任意窗口预算=4096、下限 256、
// window/200 比例缩放废除(恢复缩放:512K 窗 → 2560≠4096,必红)。
func TestRangesNoteOutputBudgetFixedClamp_TL2019(t *testing.T) {
	for _, w := range []int{-5, 0, 1, 100_000, 256_000, 512_000, 800_000, 2_000_000} {
		got := rangesNoteOutputBudget(w)
		if got != 4096 {
			t.Fatalf("window %d: budget = %d, want fixed 4096 (proportional scaling must stay retired)", w, got)
		}
		if got < 256 || got > 4096 {
			t.Fatalf("window %d: budget %d outside the clamp [256,4096]", w, got)
		}
	}
}

// 场景①(用户实例复刻):40K 保头(system+基线摘要)+段 50K 首折 →
// 折叠执行、笔记 ≤4096、折后回落 ~50K(40K 头+笔记)。
func TestRangesFoldUserInstanceReplay_TL2019(t *testing.T) {
	// preserved ≈ 1000+39000=40K tok;段 30 条×2K=60K tok;窗口 150K:
	// est ≈ 100K < 120K 折线。
	a, pre, post, noteMax := runRangesFoldScenario_TL2019(t, 150_000, 156_000, 15,
		"FOLD\n- "+strings.Repeat("n", 600)+" #1")
	if got := countRangesSummaries(post); got != 2 {
		t.Fatalf("user-instance fold did not install: summaries = %d, want 2 (digest + note)", got)
	}
	if a.rangesFoldIndex.Load() != 1 {
		t.Fatalf("rangesFoldIndex = %d, want 1", a.rangesFoldIndex.Load())
	}
	if noteMax != 4096 {
		t.Fatalf("note request MaxTokens = %d, want 4096 (fixed budget)", noteMax)
	}
	if preTok, postTok := a.estimatedVisibleRequestTokens(pre), a.estimatedVisibleRequestTokens(post); postTok > preTok {
		t.Fatalf("fold grew the view: %d -> %d tokens", preTok, postTok)
	}
	if postTok := a.estimatedVisibleRequestTokens(post); postTok < 35_000 || postTok > 60_000 {
		t.Fatalf("post-fold view = %d tokens, want ~50K (head falls back to head+note+tail)", postTok)
	}
}

// 场景②(原保头膨胀阀用例反转):preserved ≈131K > 半窗 125K
// (窗口 250K)+段 60K≥50K → 折叠执行。旧保头膨胀阀在此必拒;恢复必红。
func TestRangesFoldExecutesFatHeadOverHalfWindow_TL2019(t *testing.T) {
	a, pre, post, noteMax := runRangesFoldScenario_TL2019(t, 250_000, 520_000, 15,
		"FOLD\n- "+strings.Repeat("n", 600)+" #1")
	if got := countRangesSummaries(post); got != 2 {
		t.Fatalf("fat-head fold did not install: summaries = %d, want 2", got)
	}
	if a.rangesFoldIndex.Load() != 1 {
		t.Fatalf("rangesFoldIndex = %d, want 1", a.rangesFoldIndex.Load())
	}
	if noteMax != 4096 {
		t.Fatalf("note request MaxTokens = %d, want 4096", noteMax)
	}
	preserved := a.estimatedPromptTokens(pre[:2]) // system + 基线摘要
	if preserved <= 250_000/2 {
		t.Fatalf("construction drifted: preserved = %d tokens, want > half window 125K (the old valve would not have fired)", preserved)
	}
	if a.estimatedVisibleRequestTokens(post) >= a.estimatedVisibleRequestTokens(pre) {
		t.Fatal("fold grew the view")
	}
}

// 场景③(原段窗帽用例反转):段 ≈252K tok(1M 字符)远超旧
// window/4 帽(100K)+段≥50K → 折叠执行。旧段窗帽在此必拒;恢复必红。
func TestRangesFoldExecutesJumboSegment_TL2019(t *testing.T) {
	a, pre, post, noteMax := runRangesFoldScenario_TL2019(t, 400_000, 40_000, 63,
		"FOLD\n- "+strings.Repeat("n", 600)+" #1")
	if got := countRangesSummaries(post); got != 2 {
		t.Fatalf("jumbo-segment fold did not install: summaries = %d, want 2", got)
	}
	if a.rangesFoldIndex.Load() != 1 {
		t.Fatalf("rangesFoldIndex = %d, want 1", a.rangesFoldIndex.Load())
	}
	if noteMax != 4096 {
		t.Fatalf("note request MaxTokens = %d, want 4096", noteMax)
	}
	if seg := a.estimatedVisibleRequestTokens(pre) - a.estimatedPromptTokens(pre[:2]); seg < 250_000 {
		t.Fatalf("construction drifted: segment = %d tokens, want ≥250K (beyond the old window/4 cap)", seg)
	}
	if a.estimatedVisibleRequestTokens(post) >= a.estimatedVisibleRequestTokens(pre) {
		t.Fatal("fold grew the view")
	}
}

// 场景④(80% 档,原几何门用例反转):保头 40K、笔记 ≈16K(测试世界无
// 保护尾)→ 折后实测命中 ≈0.71 < 0.95,折叠照常安装。旧几何门预检在此
// 必拒;红线在任一位置复活必红。
func TestRangesFoldInstallsBelow95PercentHit_TL2019(t *testing.T) {
	a, pre, post, noteMax := runRangesFoldScenario_TL2019(t, 150_000, 156_000, 15,
		"FOLD\n- "+strings.Repeat("n", 16000)+" #1")
	if got := countRangesSummaries(post); got != 2 {
		t.Fatalf("sub-95%%-hit fold did not install: summaries = %d, want 2", got)
	}
	if a.rangesFoldIndex.Load() != 1 {
		t.Fatalf("rangesFoldIndex = %d, want 1", a.rangesFoldIndex.Load())
	}
	if noteMax != 4096 {
		t.Fatalf("note request MaxTokens = %d, want 4096", noteMax)
	}
	hit := PrefixCacheHitRate(pre, post)
	if hit >= 0.95 {
		t.Fatalf("construction drifted: hit = %.4f, want < 0.95 (this tier must genuinely sit below the retired line)", hit)
	}
}

// 场景④(卡线案例):200K→250K 折 50K 回 200K——保头 ≈190K、笔记 ≈44K
// 字符(≈11K tok,测试世界无保护尾)→ 命中 ≈0.945,压在旧 95% 线下方
// 边缘,折叠照常安装。
func TestRangesFoldInstallsAtRedlineEdge_TL2019(t *testing.T) {
	a, pre, post, noteMax := runRangesFoldScenario_TL2019(t, 400_000, 756_000, 15,
		"FOLD\n- "+strings.Repeat("n", 44000)+" #1")
	if got := countRangesSummaries(post); got != 2 {
		t.Fatalf("redline-edge fold did not install: summaries = %d, want 2", got)
	}
	if a.rangesFoldIndex.Load() != 1 {
		t.Fatalf("rangesFoldIndex = %d, want 1", a.rangesFoldIndex.Load())
	}
	if noteMax != 4096 {
		t.Fatalf("note request MaxTokens = %d, want 4096", noteMax)
	}
	hit := PrefixCacheHitRate(pre, post)
	if hit >= 0.95 {
		t.Fatalf("construction drifted: hit = %.4f, want < 0.95 (edge case must sit strictly below the retired line)", hit)
	}
}

// 派单书补充条款:开关全关 = Prepare 前后模型可见面逐字节一致(铁律 2 的
// 逐字节钉;与 TestRangesFoldDisabledByDefault 的计数断言互为补充)。
func TestRangesSwitchOffViewByteIdentical_TL2019(t *testing.T) {
	isolateRangesConfig(t, false)
	prov := &rangesScriptProvider{replies: []string{strings.Repeat("D", 30000)}}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	pre := a.modelVisibleMessages()
	if err := a.PrepareContext(context.Background()); err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	post := a.modelVisibleMessages()
	if len(pre) != len(post) {
		t.Fatalf("switch off: view length changed %d -> %d", len(pre), len(post))
	}
	for i := range pre {
		if pre[i].Role != post[i].Role || pre[i].Content != post[i].Content || pre[i].ToolCallID != post[i].ToolCallID {
			t.Fatalf("switch off: view byte-shifted at %d: pre(%s,%.40q) post(%s,%.40q)", i, pre[i].Role, pre[i].Content, post[i].Role, post[i].Content)
		}
	}
	if len(prov.requests()) != 1 {
		t.Fatalf("switch off: summarizer requests = %d, want only the baseline digest", len(prov.requests()))
	}
}
