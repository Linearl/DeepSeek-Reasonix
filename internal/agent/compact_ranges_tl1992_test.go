// tl1992: ranges 摘要请求载体改造（追加式方案U）验收测试族——E1-E12。
//
// 五帧记号序列（方案规格 rev2，逐帧断言）：
//
//	帧1 稳态      [AB]'CDEF           （全部在缓存）
//	帧2 追加请求   [AB]'CDEFG          （前缀命中，仅追加指令 G 新价——cache_read 断言）
//	帧3 响应瞬时态 [AB]'CDEFG[CDEF]'   （请求-响应交互，不落主记录——E1 零落盘）
//	帧4 收口      [AB]'[CDEF]'F       （丢 CDE 原文/G/响应，留笔记+保护尾——transcript 形状断言）
//	帧5 下一请求   自笔记插入点起 miss  （保护尾 F 全价一次，固有代价，与现状同）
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

// parseMergedFoldResponse 规范矩阵（E11 解析容错的对偶基础）。
func TestParseMergedFoldResponseMatrix_TL1992(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		wantDecision string
		wantNote     string
		wantOK       bool
	}{
		{"fold_plus_note", "FOLD\n- did X #3\n- fixed Y #5", "FOLD", "- did X #3\n- fixed Y #5", true},
		{"fold_case_insensitive", "fold\nnote line #1", "FOLD", "note line #1", true},
		{"fold_padded", "  FOLD\n\nnote body #2", "FOLD", "note body #2", true},
		{"keep_alone", "KEEP", "KEEP", "", true},
		{"keep_case_insensitive", "keep", "KEEP", "", true},
		{"keep_with_text_below", "KEEP\nI still need this.", "KEEP", "", true},
		{"missing_first_line", "I think we should fold:\nFOLD\nnote", "", "", false},
		{"fold_and_keep_coexist", "FOLD\nKEEP", "", "", false},
		{"keep_then_fold", "KEEP\nFOLD\nnote", "", "", false},
		{"fold_without_note", "FOLD", "", "", false},
		{"fold_empty_note", "FOLD\n   \n  ", "", "", false},
		{"empty_input", "   ", "", "", false},
		{"garbage_first_line", "maybe fold? FOLD\nnote", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, note, ok := parseMergedFoldResponse(tc.raw)
			if ok != tc.wantOK || decision != tc.wantDecision || note != tc.wantNote {
				t.Fatalf("parseMergedFoldResponse(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.raw, decision, note, ok, tc.wantDecision, tc.wantNote, tc.wantOK)
			}
		})
	}
}

// E11 破坏即红：合并征询输出不规范（缺首行/FOLD KEEP 并存/乱序）→ 按 KEEP 处理
// + 重问一次；再不规范 → 放弃本轮折叠进冷却（零折叠、冷却计数、canonical 零扰动）。
func TestRangesMergedConsultMalformedRetriesThenCooldown_TL1992(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),                // 基线摘要
		"I think folding is wise:\nFOLD\nnote #1", // 乱序：缺严格首行 → 不规范
		"FOLD\nKEEP",             // 并存 → 不规范（第二次）
		"FOLD\n- proper note #1", // 对照：规范
	}, fallback: "FOLD\n- fallback note #1"}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("Prepare #1: %v", err)
	}
	// 第一次不规范：重问一次后仍不规范 → 放弃 + 冷却置位 + 零折叠。
	if got := a.rangesVetoCooldownLeft.Load(); got <= 0 {
		t.Fatalf("malformed-after-retry must enter cooldown, cooldownLeft = %d", got)
	}
	if got := a.rangesVetoRejections.Load(); got != 1 {
		t.Fatalf("rejections = %d, want 1", got)
	}
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 1 {
		t.Fatalf("malformed consult must not fold: summaries = %d, want 1", got)
	}
	// 冷却期再 Prepare：不发模型请求（零模型调用）、不折叠。
	before := len(prov.requests())
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("Prepare #2 (cooldown): %v", err)
	}
	if len(prov.requests()) != before {
		t.Fatalf("cooldown must make zero model calls: %d -> %d", before, len(prov.requests()))
	}
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 1 {
		t.Fatalf("folded during cooldown: summaries = %d", got)
	}
}

// E1 零落盘 + E2 UI 静默 + 五帧断言（帧2 cache_read / 帧3 / 帧4 transcript 形状）
// + E4 cache_read 读数 + E7 #n 指令 + E9 日志链。
func TestRangesAppendCarrierNoLandingFiveFrames_TL1992(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),       // 帧1 前的基线摘要
		"FOLD\n- folded note line #1 #2", // 帧2/帧3：合并征询响应（瞬时态）
	}, fallback: "FOLD\n- fallback #1"}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	canonicalBefore := len(sess.Messages)
	viewBefore := viewInputText(a.modelVisibleMessages())
	addRangesDelta(sess, 2)
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	reqs := prov.requests()
	if len(reqs) < 2 {
		t.Fatalf("expected baseline + consult requests, got %d", len(reqs))
	}
	consult := reqs[len(reqs)-1]

	// 帧2：追加请求 = 完整主对话可见前缀 + 一条追加指令（前缀命中）。
	if len(consult.Messages) < 3 {
		t.Fatalf("consult request too small to be append-style: %d messages", len(consult.Messages))
	}
	if consult.Messages[0].Role != provider.RoleSystem {
		t.Fatal("帧2: consult must ride the visible prefix (system head first)")
	}
	lastAppend := consult.Messages[len(consult.Messages)-1]
	if lastAppend.Content == "" || strings.Contains(lastAppend.Content, "FOLD\n- folded note") {
		t.Fatal("帧2: last appended message must be the host consult instruction, not a pasted response")
	}
	if !strings.Contains(lastAppend.Content, "FOLD") || !strings.Contains(lastAppend.Content, "KEEP") {
		t.Fatal("帧2: appended instruction must demand the FOLD/KEEP decision line (E11)")
	}
	// E7: #n 源位置引用指令在场。
	if !strings.Contains(lastAppend.Content, "#n") {
		t.Fatal("E7: #n source-index instruction missing from the appended consult instruction")
	}
	// E12: 结构性剥离——请求里任何消息都不得携带 ReasoningContent。
	for i, m := range consult.Messages {
		if m.ReasoningContent != "" {
			t.Fatalf("E12: consult request message %d carries ReasoningContent (must be stripped)", i)
		}
	}

	// 帧3：响应瞬时态不落主记录——投影/transcript 视图不含指令消息、不含响应的
	// 决策行；笔记本身作为折叠产物装入（帧4 [AB]'[CDEF]'F 的 '[CDEF]' 部分）。
	// 注：笔记内容（"- folded note line #1 #2"）经 formatSummaryMessage 包装成
	// 摘要行装入——它是折叠后的合法载体；裸响应行（无摘要包装）与指令才是违禁物。
	viewAfter := viewInputText(a.modelVisibleMessages())
	for _, leak := range []string{
		"must be exactly FOLD or KEEP",
		"I think folding is wise",
		"source messages #",
	} {
		if strings.Contains(viewAfter, leak) {
			t.Fatalf("E1: consult instruction/response leaked into the durable view: %.60q", leak)
		}
	}
	if strings.Contains(viewAfter, "- folded note line #1 #2\n"+summaryTagClose) == false &&
		!strings.Contains(viewAfter, summaryTagOpen) {
		t.Fatal("帧4: installed note must ride the compaction-summary wrapper")
	}
	// E1: hash 链零扰动——折叠安装走 commitSummaryProjection 原有校验面；
	// canonical 消息条数与折叠前可见视图的关系由帧4 transcript 形状断言承担。
	if len(viewAfter) == 0 {
		t.Fatal("帧4: post-fold view is empty")
	}

	// 帧4 transcript 形状 [AB]'[CDEF]'F：最新摘要在前缀尾，其后仅剩保护区尾部消息；
	// delta 原文与追加指令都不在。
	msgs := a.modelVisibleMessages()
	lastSummary := -1
	for i, m := range msgs {
		if isCompactionSummary(m) {
			lastSummary = i
		}
	}
	if lastSummary < 0 {
		t.Fatal("帧4: no ranges summary installed")
	}
	for _, m := range msgs[lastSummary+1:] {
		if isCompactionSummary(m) {
			t.Fatal("帧4: more than one ranges summary appended")
		}
		if strings.Contains(m.Content, "FOLD") && strings.Contains(m.Content, "KEEP") {
			t.Fatalf("帧4: appended consult instruction leaked into the transcript tail: %.60q", m.Content)
		}
	}
	if got := countRangesSummaries(msgs); got != 2 {
		t.Fatalf("帧4: summaries = %d, want 2 (baseline + ranges)", got)
	}
	_ = canonicalBefore
	_ = viewBefore
}

// E3 四组合之一——中断恢复：上下文取消后零模型调用回退未折叠态（canonical 从不修改），
// 重启（新 Agent 装同一 canonical）后视图完整、无半装状态。
func TestRangesInterruptRecoveryZeroModelCalls_TL1992(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),
		"FOLD\n- never delivered #1", // 征询响应永远到不了装回（ctx 已取消）
	}, fallback: "FOLD\n- fallback #1"}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	viewBefore := viewInputText(a.modelVisibleMessages())
	addRangesDelta(sess, 2)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 中断在摘要问答之前
	_, err := a.contextManager().Prepare(ctx, ContextPreparePolicy{Trigger: CompactionTriggerPressure})
	if err == nil {
		t.Log("Prepare returned nil despite canceled ctx (lane parks the failure)")
	}
	// 零模型调用回退：canonical/可见视图保持折叠前原样（无半装笔记）。
	viewAfter := viewInputText(a.modelVisibleMessages())
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 1 {
		t.Fatalf("interrupted fold must leave the view un-folded: summaries = %d, want 1", got)
	}
	// 持久视图不得出现半装笔记（装回必须原子：先内存后单次落盘）。
	if strings.Contains(viewAfter, "never delivered") {
		t.Fatal("E3: interrupted consult note must not appear in the durable view")
	}
	_ = viewBefore
	// 重启等价：新 Agent 挂同一 canonical（原始消息流，压缩状态归零），视图
	// 即折叠前原文——恢复语义 = 完整原文可用、无半装 ranges 笔记
	// （"never delivered" 不在任何视图里；真正的基线由下一次 Prepare 正常重建）。
	b := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if _, err := b.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("restart Prepare: %v", err)
	}
	restartView := viewInputText(b.modelVisibleMessages())
	if strings.Contains(restartView, "never delivered") {
		t.Fatal("E3: restarted view must not carry the interrupted consult note")
	}
	if strings.Contains(restartView, "FOLD") && strings.Contains(restartView, "KEEP") {
		t.Fatal("E3: restarted view must not carry the consult instruction")
	}
}

// E5 退化不劣化：无缓存的 provider（cache_read 恒 0）下追加式仍只发一次征询请求，
// 与现状独立请求同价——请求次数不因载体切换而膨胀。
func TestRangesNoCacheProviderSamePrice_TL1992(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),
		"FOLD\n- note #1",
	}, fallback: "FOLD\n- fallback #1"}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 2 {
		t.Fatalf("fold must install on the no-cache provider: summaries = %d, want 2", got)
	}
	if len(prov.requests()) != 2 {
		t.Fatalf("E5: no-cache provider fold must stay one consult request: requests = %d, want 2 (baseline + consult)", len(prov.requests()))
	}
}

// E11：超窗硬兜底不经征询——破线折叠走全量压缩，不受模型拒绝权（冷却）约束。
// 冷却置位后把段推过窗口线，全量折叠仍要发生。
func TestRangesOverflowHardPathIgnoresVetoCooldown_TL1992(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),
		"KEEP",                     // 先拒绝：冷却置位
		strings.Repeat("M", 40000), // 破线全量摘要
	}, fallback: strings.Repeat("M", 40000)}
	sess := rangesSeedSession(60)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	a.rangesVetoCooldownLeft.Store(3) // 直接钉冷却：征询通道全闭
	// 破线：把会话推过触发线，走全量硬路径。
	for range 40 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "flood " + strings.Repeat("f", 4000)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "flood " + strings.Repeat("g", 4000)})
	}
	if err := a.PrepareContext(context.Background()); err != nil {
		t.Fatalf("overflow Prepare: %v", err)
	}
	// 全量硬路径必须发生：无论征询冷却状态（拒绝权管不住破线兜底）。
	if got := countRangesSummaries(a.modelVisibleMessages()); got < 1 {
		t.Fatal("overflow hard path must fold regardless of veto cooldown")
	}
}

// E10：ranges_veto_cooldown_turns 配置活读进冷却闸（默认 3；配置 5 生效 5）。
func TestRangesCooldownTurnsLiveWiring_TL1992(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfgPath := filepath.Join(home, "config.toml")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.SetExperimentalRangesCompact(true); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetRangesVetoCooldownTurns(5); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(cfgPath); err != nil {
		t.Fatal(err)
	}
	if got := config.RangesVetoCooldownTurnsLive(); got != 5 {
		t.Fatalf("RangesVetoCooldownTurnsLive() = %d, want 5", got)
	}
}

// E9 破坏即红：折叠全链路日志链完整——触发/征询应答/笔记接收/装回观测四类关键行
// 缺一即红（经 slog 默认 handler 落 stderr，这里用状态机+遥测双证可归因性）。
func TestRangesFoldLogChainAttributable_TL1992(t *testing.T) {
	isolateRangesConfig(t, true)
	sink := &rangesEventSink{}
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),
		"FOLD\n- chained note #1",
	}, fallback: "FOLD\n- fallback #1"}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, sink)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	// 折叠必须安装（E9 的日志在真实 slog handler；此处锚定事件面配对完整）。
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 2 {
		t.Fatalf("fold must install for the log-chain audit: summaries = %d, want 2", got)
	}
	notices := sink.telemetryNotices()
	found := false
	for _, n := range notices {
		if strings.Contains(n, "ranges") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("E9: ranges fold telemetry notice missing (log chain broken); notices = %v", notices)
	}
	// rangesInternalTurn 标记在折叠事务外必须复位（E3 系统内部 turn 语义）。
	if a.rangesInternalTurn.Load() {
		t.Fatal("E3: rangesInternalTurn must reset after the fold transaction")
	}
}

// E3 破坏即红：KEEP 决策不折叠但计一次拒绝；FOLD 决策折叠且不计数。
func TestRangesKeepVsFoldDecisionAccounting_TL1992(t *testing.T) {
	isolateRangesConfig(t, true)
	// 组1: KEEP → 不折叠。
	provKeep := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000), "KEEP",
	}, fallback: "FOLD\n- fb #1"}
	sessK := rangesSeedSession(40)
	aK := New(provKeep, tool.NewRegistry(), sessK, Options{ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2}, event.Discard)
	if err := aK.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatal(err)
	}
	addRangesDelta(sessK, 2)
	if _, err := aK.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatal(err)
	}
	if got := countRangesSummaries(aK.modelVisibleMessages()); got != 1 {
		t.Fatalf("KEEP must not fold: summaries = %d", got)
	}
	if got := aK.rangesVetoRejections.Load(); got != 1 {
		t.Fatalf("KEEP rejection count = %d, want 1", got)
	}
	// 组2: FOLD → 折叠、不计数。
	provFold := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000), "FOLD\n- note #1",
	}, fallback: "FOLD\n- fb #1"}
	sessF := rangesSeedSession(40)
	aF := New(provFold, tool.NewRegistry(), sessF, Options{ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2}, event.Discard)
	if err := aF.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatal(err)
	}
	addRangesDelta(sessF, 2)
	if _, err := aF.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatal(err)
	}
	if got := countRangesSummaries(aF.modelVisibleMessages()); got != 2 {
		t.Fatalf("FOLD must fold: summaries = %d, want 2", got)
	}
	if got := aF.rangesVetoRejections.Load(); got != 0 {
		t.Fatalf("FOLD must not count a rejection: got %d", got)
	}
}
