package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl1957 (rev3/rev4): ranges 小折一期——尾部保护区(3条+5K)、摘要输入含尾
// +防双描述、阈值配置化(veto 通道)与打点四态。规格=全局工作区
// ranges触发与恢复统一规格-20261203.md;冲突序 rev4 > 规格 > 任务书。
//
// 本文件钉住验收 1/2/4 与阈值钳制(验收 3 的 config 半边);验收 5(全开关
// 关=基线逐字节一致)由既有 TestRangesFoldDisabledByDefault + tl1419 boot
// 门控测试承载;验收 6(组卡)在前端测试。

// enableProtectedTailForTest 显式打开尾部保护区(与 TestMain 的禁用态相反)
// 并注册自恢复——保护区专属测试用;值为生产常量 (3, 5000)。
func enableProtectedTailForTest(t *testing.T) {
	t.Helper()
	rangesProtectedTailDisabledForTest = false
	rangesProtectedTailForTestMsgs = rangesProtectedTailMsgs
	rangesProtectedTailForTestTokens = rangesProtectedTailTokens
	t.Cleanup(func() {
		rangesProtectedTailDisabledForTest = true
		rangesProtectedTailForTestMsgs = 0
		rangesProtectedTailForTestTokens = 0
	})
}

// viewInputText renders a message slice the same way requestInputText renders
// a request (test-side helper for view assertions).
func viewInputText(msgs []provider.Message) string {
	return requestInputText(provider.Request{Messages: msgs})
}

// withThresholdHook overrides rangesDeltaTriggerForTest for one test (TestMain
// pins 512 package-wide; the run-time config read path is verified here).
func withThresholdHook(t *testing.T, v int) {
	t.Helper()
	old := rangesDeltaTriggerForTest
	rangesDeltaTriggerForTest = v
	t.Cleanup(func() { rangesDeltaTriggerForTest = old })
}

// rangesABCDESession 构造验收①的 A'BCDE 流:A' = 手工基线摘要(大:几何门
// 与 95% 红线要保头前缀占主导),B = 保护区之外的可折消息,C/D/E = 保护区
// 内的最近 3 条消息(各 ~2000 计费 token,合计 6000 > 5000,token 覆盖区
// 不越过 C)。
func rangesABCDESession() *Session {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)},
		formatSummaryMessage(strings.Repeat("D", 700000)),
		{Role: provider.RoleUser, Content: "Bmarker " + strings.Repeat("b", 4000)},
		{Role: provider.RoleUser, Content: "Cmarker " + strings.Repeat("c", 8000)},
		{Role: provider.RoleAssistant, Content: "Dmarker " + strings.Repeat("d", 8000)},
		{Role: provider.RoleAssistant, Content: "Emarker " + strings.Repeat("e", 8000)},
	}
	return &Session{Messages: msgs}
}

// 验收①(边界数学):保护区边界=「最近 keepMsgs 条」与「最后 keepTokens」
// 两个覆盖区起点的更早者,再与调用方 keep 边界取更早者。
func TestRangesProtectedTailBoundaryMath(t *testing.T) {
	enableProtectedTailForTest(t)
	a := New(nil, tool.NewRegistry(), &Session{Messages: nil}, Options{}, event.Discard)
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 100)},
		{Role: provider.RoleUser, Content: strings.Repeat("m", 4000)}, // ~1000 tok
		{Role: provider.RoleAssistant, Content: strings.Repeat("m", 4000)},
		{Role: provider.RoleUser, Content: strings.Repeat("m", 4000)},
		{Role: provider.RoleAssistant, Content: strings.Repeat("m", 4000)},
		{Role: provider.RoleAssistant, Content: strings.Repeat("m", 4000)},
	}
	// 小消息(~1000 tok/条):token 覆盖区须累计 5 条才 ≥5000 → 止于 1;
	// msg 覆盖区止于 3。并集起点=1(token 区绑定)。
	if got := a.rangesProtectedTailBoundary(msgs, len(msgs)); got != 1 {
		t.Fatalf("boundary = %d, want 1 (token zone needs 5 small messages to reach 5000)", got)
	}
	// 大消息(~2000 tok/条):token 覆盖区止于 3(后 3 条 6000≥5000),
	// msg 覆盖区亦 3 → 并集=3;与 keep=2(活跃轮更早)取更早=2。
	msgs2k := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 100)},
		{Role: provider.RoleUser, Content: strings.Repeat("m", 8000)},
		{Role: provider.RoleAssistant, Content: strings.Repeat("m", 8000)},
		{Role: provider.RoleUser, Content: strings.Repeat("m", 8000)},
		{Role: provider.RoleAssistant, Content: strings.Repeat("m", 8000)},
		{Role: provider.RoleAssistant, Content: strings.Repeat("m", 8000)},
	}
	if got := a.rangesProtectedTailBoundary(msgs2k, len(msgs2k)); got != 3 {
		t.Fatalf("boundary = %d, want 3 (both zones start at 3)", got)
	}
	if got := a.rangesProtectedTailBoundary(msgs2k, 2); got != 2 {
		t.Fatalf("boundary = %d, want 2 (active-turn keep is earlier)", got)
	}
	// 超大末条(~7500 tok):token 覆盖区止于 3;msg 覆盖区(最后 3 条)=1;
	// 并集=1(msg 区绑定)。
	big := []provider.Message{
		{Role: provider.RoleSystem, Content: strings.Repeat("S", 100)},
		{Role: provider.RoleUser, Content: strings.Repeat("m", 100)},
		{Role: provider.RoleUser, Content: strings.Repeat("m", 30000)}, // ~7500 tok
		{Role: provider.RoleAssistant, Content: strings.Repeat("m", 30000)},
	}
	if got := a.rangesProtectedTailBoundary(big, len(big)); got != 1 {
		t.Fatalf("boundary = %d, want 1 (last-3 zone binds)", got)
	}
	// 禁用哨兵=保护区关闭:折点=调用方 keep(既有测试世界)。
	rangesProtectedTailDisabledForTest = true
	defer func() { rangesProtectedTailDisabledForTest = false }()
	if got := a.rangesProtectedTailBoundary(msgs, len(msgs)); got != len(msgs) {
		t.Fatalf("boundary = %d, want %d (protection disabled)", got, len(msgs))
	}
}

// 验收①(事务流):A'BCDE 流下折叠只折保护区之前的 B;C/D/E(含 user 消息)
// 逐字保留在投影尾缀;user 消息在保护区内不豁免于折点判定(保护区是位置性
// 的)但位置保护使其逐字。
func TestRangesFoldRespectsProtectedTail(t *testing.T) {
	enableProtectedTailForTest(t)
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{"FOLD\n- " + strings.Repeat("n", 600) + " #1"}}
	sess := rangesABCDESession()
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 400_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	prepared, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 2 {
		t.Fatalf("summaries = %d, want 2 (digest + ranges note; fold declined unexpectedly)", got)
	}
	// 折后视图:B 已折成笔记(不再逐字),C/D/E 逐字在后缀。
	viewText := viewInputText(a.modelVisibleMessages())
	if strings.Contains(viewText, "Bmarker") {
		t.Fatal("B (outside the protected tail) was not folded; the protected-tail boundary did not apply")
	}
	for _, marker := range []string{"Cmarker", "Dmarker", "Emarker"} {
		if !strings.Contains(viewText, marker) {
			t.Fatalf("protected-tail message %s missing from the post-fold view (must stay verbatim)", marker)
		}
	}
	// 注入面纪律:Prepare 返回的请求视图与持久视图,都不得把保护区外的
	// 断言搞混——tl1992 E11 合并式征询下模型即决策者、已知折叠发生:
	// 陈述式尾注省略(任务书 E11「陈述式注入可省」),请求视图=折叠后视图原样。
	tail := prepared.Messages[len(prepared.Messages)-1]
	if strings.Contains(tail.Content, "folded into a short running summary") {
		t.Fatalf("tl1992: statement tail note must be omitted under merged consult, got: %.80q", tail.Content)
	}
	// 任何征询/陈述注入都不得进入持久可见视图(E1 零落盘的注入面半边)。
	if strings.Contains(viewInputText(a.modelVisibleMessages()), "folded into a short running summary") {
		t.Fatal("statement note leaked into the durable view (must be request-only)")
	}
}

// tl1992 (方案U 追加式载体): 摘要请求输入 = 完整主对话可见前缀（含基线摘要 A'，
// 为命中 provider 前缀缓存——帧2）+ 折叠段(B) + 保护尾(C/D/E 原文在场)，且 E7 源位置
// 引用指令(#n)与 E12 防漏(thinking 剥离)指令在场；已被更早基线折叠的历史不重读。
func TestRangesSummaryInputIncludesProtectedTail(t *testing.T) {
	enableProtectedTailForTest(t)
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{"FOLD\n- " + strings.Repeat("n", 600) + " #1"}}
	a := New(prov, tool.NewRegistry(), rangesABCDESession(), Options{
		ContextWindow: 400_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	reqs := prov.requests()
	if len(reqs) == 0 {
		t.Fatal("no summary request captured")
	}
	input := requestInputText(reqs[len(reqs)-1])
	// 折叠段(B)与保护尾(C/D/E)都要在输入里(= 追加指令前的主对话前缀)。
	for _, marker := range []string{"Bmarker", "Cmarker", "Dmarker", "Emarker"} {
		if !strings.Contains(input, marker) {
			t.Fatalf("summary input missing %s (append-style carrier must carry the visible prefix)", marker)
		}
	}
	// E7: 每条 bullet 末尾标注来源消息序号 #n 的指令在场。
	if !strings.Contains(input, "#n") {
		t.Fatal("E7 source-index (#n) instruction missing from the consult request")
	}
	// E11: 首行 FOLD/KEEP 决策要求在场。
	if !strings.Contains(input, "FOLD") || !strings.Contains(input, "KEEP") {
		t.Fatal("E11 FOLD/KEEP decision line missing from the consult request")
	}
	// E12: 防漏指令在场（不升格 thinking 为事实）。
	if !strings.Contains(input, "never promote a hint into a fact") {
		t.Fatal("E12 thinking anti-leak instruction missing from the consult request")
	}
	// 防双描述指令在场（含保护尾时）。
	if !strings.Contains(input, "background reference only") {
		t.Fatal("anti-double-description instruction missing from the note request")
	}
	// 追加式前缀复用(帧2): system 头在请求首位。
	msgs := reqs[len(reqs)-1].Messages
	if len(msgs) == 0 || msgs[0].Role != provider.RoleSystem {
		t.Fatal("append-style request must start with the system head")
	}
}

// 验收 3(config 半边):阈值钳制 0=默认 / 下限 20K / 上限 100K,写读一致
// (SaveTo→Load 往返);运行时读路径(rangesDeltaTriggerTokens)同样钳制。
func TestRangesFoldThresholdClamp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfgPath := filepath.Join(home, "config.toml")
	for _, tc := range []struct{ in, want int }{
		{0, 0}, // 0=默认标记,运行时读默认 50000
		{15000, 20000},
		{50000, 50000},
		{75000, 75000},
		{200000, 100000},
	} {
		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if err := cfg.SetRangesFoldThresholdTokens(tc.in); err != nil {
			t.Fatalf("SetRangesFoldThresholdTokens(%d): %v", tc.in, err)
		}
		if err := cfg.SaveTo(cfgPath); err != nil {
			t.Fatalf("SaveTo: %v", err)
		}
		// 写读一致:重载后原值回到字段(render 行承载持久化)。
		rt, err := config.Load()
		if err != nil {
			t.Fatalf("re-Load: %v", err)
		}
		if got := rt.Agent.RangesFoldThresholdTokens; got != tc.want {
			t.Fatalf("round-trip %d: stored %d, want %d", tc.in, got, tc.want)
		}
	}
	// 运行时读路径:测试钩子归零后,rangesDeltaTriggerTokens 读配置并钳制。
	withThresholdHook(t, 0)
	setThreshold := func(v int) {
		t.Helper()
		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if err := cfg.SetRangesFoldThresholdTokens(v); err != nil {
			t.Fatalf("SetRangesFoldThresholdTokens(%d): %v", v, err)
		}
		if err := cfg.SaveTo(cfgPath); err != nil {
			t.Fatalf("SaveTo: %v", err)
		}
	}
	setThreshold(75000)
	if got := rangesDeltaTriggerTokens(400000); got != 75000 {
		t.Fatalf("runtime threshold = %d, want 75000", got)
	}
	setThreshold(5)
	if got := rangesDeltaTriggerTokens(400000); got != config.RangesFoldThresholdMinTokens {
		t.Fatalf("runtime threshold = %d, want %d (min clamp)", got, config.RangesFoldThresholdMinTokens)
	}
	setThreshold(500000)
	if got := rangesDeltaTriggerTokens(400000); got != config.RangesFoldThresholdMaxTokens {
		t.Fatalf("runtime threshold = %d, want %d (max clamp)", got, config.RangesFoldThresholdMaxTokens)
	}
	setThreshold(0)
	if got := rangesDeltaTriggerTokens(400000); got != config.RangesFoldThresholdDefaultTokens {
		t.Fatalf("runtime threshold = %d, want %d (default)", got, config.RangesFoldThresholdDefaultTokens)
	}
}

// tl1992 (E11): 合并式征询唯一路径——FOLD+笔记一次完成，且不向主对话注入陈述式尾注。
func TestRangesVetoStatementMode(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{strings.Repeat("D", 30000), "FOLD\n- " + strings.Repeat("n", 600) + " #1"}}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	prepared, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 2 {
		t.Fatalf("summaries = %d, want 2 (merged consult FOLD must install)", got)
	}
	tail := prepared.Messages[len(prepared.Messages)-1]
	if strings.Contains(tail.Content, "folded into a short running summary") {
		t.Fatalf("tl1992 E11: statement tail note must be omitted, got: %.80q", tail.Content)
	}
	if a.rangesVetoCooldownLeft.Load() != 0 || a.rangesVetoRejections.Load() != 0 {
		t.Fatal("FOLD must not arm cooldown or increment rejections")
	}
}

// tl1992 (E10/E11): 始终征询语义——KEEP 进入轮次冷却（默认 3 轮）→ 冷却期不征询不折叠
// → 冷却耗尽后重新征询 → FOLD 装回；模型自调 compress_ranges 也可清零冷却。
func TestRangesVetoConsultAndCooldown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.SetExperimentalRangesCompact(true); err != nil {
		t.Fatalf("SetExperimentalRangesCompact: %v", err)
	}
	if err := cfg.SetRangesVetoCooldownTurns(2); err != nil {
		t.Fatalf("SetRangesVetoCooldownTurns: %v", err)
	}
	if err := cfg.SetExperimentalModelRangesCompact(true); err != nil {
		t.Fatalf("SetExperimentalModelRangesCompact: %v", err)
	}
	if err := cfg.SaveTo(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	prov := &rangesScriptProvider{replies: []string{
		"KEEP",
		"FOLD\n- " + strings.Repeat("n", 600) + " #1",
	}, fallback: "FOLD\n- " + strings.Repeat("n", 600) + " #1"}
	sess := rangesABCDESession()
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 400_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	prepare := func() {
		t.Helper()
		if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
	}
	// 轮1: 合并式征询返回 KEEP → 不折叠，进入 2 轮冷却。
	prepare()
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 1 {
		t.Fatalf("KEEP must not fold: summaries = %d, want 1", got)
	}
	if got := a.rangesVetoCooldownLeft.Load(); got != 2 {
		t.Fatalf("cooldownLeft = %d, want 2", got)
	}
	if got := a.rangesVetoRejections.Load(); got != 1 {
		t.Fatalf("rejections = %d, want 1", got)
	}
	callsAfterKeep := len(prov.requests())
	// 轮2、轮3: 冷却中 → 不发模型请求、不折叠。
	prepare()
	prepare()
	if len(prov.requests()) != callsAfterKeep {
		t.Fatalf("cooldown must not invoke provider: calls %d -> %d", callsAfterKeep, len(prov.requests()))
	}
	if got := a.rangesVetoCooldownLeft.Load(); got != 0 {
		t.Fatalf("cooldownLeft after 2 turns = %d, want 0", got)
	}
	// 轮4: 冷却耗尽 → 重新征询返回 FOLD → 折叠安装。
	prepare()
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 2 {
		t.Fatalf("summaries = %d, want 2 after cooldown expiry + FOLD", got)
	}
	if got := a.rangesVetoRejections.Load(); got != 1 {
		t.Fatalf("rejections = %d, want still 1", got)
	}
}
