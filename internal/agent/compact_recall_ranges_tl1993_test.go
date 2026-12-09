package agent

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl1993: ranges 折叠段纳入召回检索的验收测试族。
//
// 机制实证（交付报告 §0）：ranges 折叠经 commitSummaryProjection 把折叠段
// 纳入 CoveredCount，折叠段在 canonical[:covered] 搜索域内、可搜可寻址；
// 真正的病根是 E7 笔记 #n 引用的视图坐标与 recall canonical 坐标错位。
// 本文件锁定三件事：
//  1. 全流程（真实折叠事务）：折叠段可搜、可寻址、预算记账、超限整拒（验收1/2/4）;
//  2. 搜索排除可见段：kept 逐字副本不再占搜索命中（验收1/3 的对偶面）;
//  3. 笔记 ref 越覆盖边界 → 诚实拒因，不再假称「仍在上下文」（验收7 先红后绿）。

// rangesRecallFullFlow 驱动真实折叠事务：基线全量折 + ranges 小折（保护区开、
// 活跃轮在场）。场景几何（过 95% 缓存红线/几何预检/段上限/预算四道门的最小
// 自洽构造）：重前缀（7 万字符基线摘要，远大于折叠源）+ 轻保护区（2 条/400
// token）+ 尾垫小消息 + 折叠段含唯一关键词大消息 + 基线区含超大旧消息（供
// 超限整拒）。返回 agent、canonical、折叠段关键词位置、超限大消息位置。
func rangesRecallFullFlow(t *testing.T) (*Agent, []provider.Message, int, int) {
	t.Helper()
	isolateRangesConfig(t, true)
	// tl1957 保护区：显式打开，轻量参数让折点落在折叠段内。
	rangesProtectedTailDisabledForTest = false
	rangesProtectedTailForTestMsgs = 2
	rangesProtectedTailForTestTokens = 400
	t.Cleanup(func() {
		rangesProtectedTailDisabledForTest = true
		rangesProtectedTailForTestMsgs = 0
		rangesProtectedTailForTestTokens = 0
	})
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 70000), // 重前缀基线摘要（过几何预检/红线门的必需项）
		"FOLD\n- folded segment noted #2 #3",
	}, fallback: "FOLD\n- fallback note #1"}
	// 自定义种子：30 轮（前 20 轮 oldmarker 必被基线折掉，含一个 3 万字符的
	// 超大旧 user 消息），后 10 轮 seedmarker 落入 ranges 折叠段。
	msgs := []provider.Message{{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)}}
	for i := range 30 {
		marker := "seedmarker"
		if i < 20 {
			marker = "oldmarker"
		}
		body := strings.Repeat("q", 1200)
		if i == 3 {
			body = strings.Repeat("oldbulk ", 3800) // 超大旧消息：超限整拒的读对象
		}
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: marker + " question " + body},
			provider.Message{Role: provider.RoleAssistant, Content: marker + " answer " + strings.Repeat("a", 1200)},
		)
	}
	sess := &Session{Messages: msgs}
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 60_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	// 折叠段：唯一关键词的大消息（~6K 计费 token）+ 小回复；尾垫两轮小消息
	// 与活跃轮让保护区 token 并集在垫层内耗尽，折点落进折叠段。
	const activeTurnMarker = "quantumfern"
	sess.Add(provider.Message{Role: provider.RoleUser, Content: activeTurnMarker + " folded question " + strings.Repeat("padded folded body text ", 960)})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: activeTurnMarker + " folded work " + strings.Repeat("light body ", 100)})
	for range 2 {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: "filler turn " + strings.Repeat("f", 120)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "filler work " + strings.Repeat("g", 120)})
	}
	activeUser := provider.Message{
		Role: provider.RoleUser, Content: "active turn request stays verbatim", CreatedAt: 1_700_000_000_000,
	}
	sess.Add(activeUser)
	a.activeTurnCreatedAt.Store(activeUser.CreatedAt)
	if !rangesGapFoldMaintenanceForTest(t, a) {
		t.Fatalf("ranges lane did not arm below the fold trigger (ranges fold)")
	}
	a.sess.compactionMu.Lock()
	covered := a.sess.compactionState.Projection.CoveredCount
	a.sess.compactionMu.Unlock()
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	if covered <= 0 || covered >= len(canonical) {
		t.Fatalf("ranges fold did not leave a visible tail: covered=%d canonical=%d", covered, len(canonical))
	}
	foldedPos, smallFoldedPos, hugeFoldedPos := -1, -1, -1
	for i, m := range canonical {
		if i >= covered {
			break // 折叠段必在覆盖区内；超出即构造失败
		}
		switch {
		case strings.Contains(m.Content, activeTurnMarker) && foldedPos < 0:
			foldedPos = i
		case strings.Contains(m.Content, "seedmarker") && smallFoldedPos < 0:
			smallFoldedPos = i
		case strings.Contains(m.Content, "oldbulk") && hugeFoldedPos < 0:
			hugeFoldedPos = i
		}
	}
	if foldedPos < 0 || smallFoldedPos < 0 || hugeFoldedPos < 0 {
		t.Fatalf("folded fixtures missing: quantumfern=%d seedmarker=%d oldbulk=%d covered=%d", foldedPos, smallFoldedPos, hugeFoldedPos, covered)
	}
	return a, canonical, foldedPos, hugeFoldedPos
}

// 验收1/2/4：折叠段可搜、可寻址、预算记账、超限整单拒绝。
func TestRecallRangesFoldedSegmentSearchableAndAddressable_TL1993(t *testing.T) {
	a, canonical, foldedPos, hugeFoldedPos := rangesRecallFullFlow(t)

	// 验收1：query 搜索命中折叠段原文关键词（canonical 地址）。
	res, err := a.RecallContext(context.Background(), tool.RecallRequest{Query: "quantumfern"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	found := false
	for _, h := range res.Hits {
		if h.Position == foldedPos {
			found = true
		}
	}
	if !found {
		t.Fatalf("folded segment #%d not hit; hits=%+v text=%.200q", foldedPos, res.Hits, res.Text)
	}
	a.sess.compactionMu.Lock()
	spentAfterSearch := a.sess.compactionState.Recall.SpentTokens
	a.sess.compactionMu.Unlock()
	if spentAfterSearch <= 0 {
		t.Fatal("search did not charge the recall budget ledger")
	}

	// 验收2：折叠段位置可被 positions 寻址读取，不误报「仍在上下文」
	// （折叠段内的小消息，读回原词；q-user 本体留给超限用例之外的读面）。
	// tl2152: foldedPos-1 可能是基线权威摘要的 canonical 槽（读它=读摘要非
	// 原词）——向前找最近一条非摘要的折叠段消息作为读位。
	readPos := foldedPos - 1
	for readPos >= 0 && isCompactionSummary(canonical[readPos]) {
		readPos--
	}
	read, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{readPos}})
	if err != nil {
		t.Fatalf("read folded #%d: %v", readPos, err)
	}
	if !strings.Contains(read.Text, "seedmarker") {
		t.Fatalf("read back lost folded content:\n%.200q", read.Text)
	}
	a.sess.compactionMu.Lock()
	spentBeforeOverLimit := a.sess.compactionState.Recall.SpentTokens
	a.sess.compactionMu.Unlock()

	// 验收4：超限整单拒绝（超大折叠消息 > 剩余预算），ledger 不动。
	if _, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{hugeFoldedPos}}); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("want over-limit whole refusal, got %v", err)
	}
	a.sess.compactionMu.Lock()
	spentAfterRefusal := a.sess.compactionState.Recall.SpentTokens
	a.sess.compactionMu.Unlock()
	if spentAfterRefusal != spentBeforeOverLimit {
		t.Fatalf("refusal moved the ledger: %d -> %d", spentBeforeOverLimit, spentAfterRefusal)
	}

	// 对照：可见尾消息（≥ covered）维持「仍在上下文」原文案。
	tailPos := len(canonical) - 1
	_, err = a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{tailPos}})
	if err == nil || !strings.Contains(err.Error(), "still in your context") {
		t.Fatalf("true-visible tail #%d refusal must keep its message, got %v", tailPos, err)
	}
}

// 验收1/3 对偶面：kept 可见段（逐字副本在投影体里）不再占搜索命中——
// 可见段搜它无意义且白烧预算；真折叠段照常命中。
func TestRecallSearchExcludesVisibleKept_TL1993(t *testing.T) {
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "system stays"},
		{Role: provider.RoleUser, Content: "kept verbatim about the zephyrblade budget"},
		{Role: provider.RoleUser, Content: "folded twin about the zephyrblade budget"},
		{Role: provider.RoleAssistant, Content: "folded morningdew answer"},
		{Role: provider.RoleUser, Content: "live request"},
	}}
	a := New(&fakeProvider{reply: "summarized"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	digest := formatSummaryMessage(SummaryKindFull, "digest")
	kept := canonical[1] // kept 逐字副本
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{
		SchemaVersion: compactionStateSchemaCurrent,
		Generation:    2,
		Projection: ContextProjection{
			Messages:          []provider.Message{digest, kept},
			CoveredCount:      4,
			CoveredPrefixHash: coveredPrefixHash(canonical, 4),
			PinnedContextHash: pinnedContextCoverageHash(canonical, 4),
		},
	}
	a.sess.compactionMu.Unlock()

	res, err := a.RecallContext(context.Background(), tool.RecallRequest{Query: "zephyrblade"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	for _, h := range res.Hits {
		if h.Position == 1 {
			t.Fatalf("visible kept position #1 still searched (wasted budget): hits=%+v", res.Hits)
		}
	}
	hitFolded := false
	for _, h := range res.Hits {
		if h.Position == 2 {
			hitFolded = true
		}
	}
	if !hitFolded {
		t.Fatalf("folded twin #2 missing from hits: %+v", res.Hits)
	}
	// 真折叠段可寻址读回（验收2 的 canonical 坐标路径）。
	read, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{3}})
	if err != nil {
		t.Fatalf("read folded #3: %v", err)
	}
	if !strings.Contains(read.Text, "morningdew") {
		t.Fatalf("read back lost folded content:\n%.200q", read.Text)
	}
}

// 验收7（破坏即红）：笔记 ref 值越过覆盖边界——旧路径假称「仍在上下文，
// 去那里读」（假命题：ref 语义指向的内容已折叠），新路径给诚实拒因。
// 同时锁定两个对照：真可见位置维持原文案；折叠位置照常服务。
func TestRecallNoteRefBeyondCoveredHonestRefusal_TL1993(t *testing.T) {
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "system stays"},
		{Role: provider.RoleUser, Content: "folded request about the widget budget"},
		{Role: provider.RoleAssistant, Content: "folded planning"},
		{Role: provider.RoleAssistant, Content: "folded more planning"},
		{Role: provider.RoleUser, Content: "live request"},
		{Role: provider.RoleAssistant, Content: "live answer"},
		{Role: provider.RoleUser, Content: "second live request"},
	}}
	a := New(&fakeProvider{reply: "summarized"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	note := formatSummaryMessage(SummaryKindFull, "- touched widgets.go #4\n- fixed the budget #5")
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{
		SchemaVersion: compactionStateSchemaCurrent,
		Generation:    1,
		Projection: ContextProjection{
			Messages:          []provider.Message{formatSummaryMessage(SummaryKindFull, "digest"), note},
			CoveredCount:      4,
			CoveredPrefixHash: coveredPrefixHash(canonical, 4),
			PinnedContextHash: pinnedContextCoverageHash(canonical, 4),
		},
	}
	a.sess.compactionMu.Unlock()

	// 红转绿：#5 在笔记 ref 区间（#4..#5）且 ≥ covered=4 —— 旧文案是假命题
	// （ref 语义指向的内容已折叠，「去那里读」不可能）。
	_, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{5}})
	if err == nil {
		t.Fatal("want note-ref refusal, got nil")
	}
	if strings.Contains(err.Error(), "still in your context") {
		t.Fatalf("false claim survived: %v", err)
	}
	if !strings.Contains(err.Error(), "folded-work note") || !strings.Contains(err.Error(), "query") {
		t.Fatalf("want honest note-ref guidance with an existing next step, got %v", err)
	}

	// 对照A：#6 ≥ covered 且不在 ref 区间——真可见，维持原文案（任务书第3点：
	// 误报仅在位置真可见时才报）。
	_, err = a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{6}})
	if err == nil || !strings.Contains(err.Error(), "still in your context") {
		t.Fatalf("true-visible refusal must keep its message, got %v", err)
	}
	// 对照B：#1 折叠位置照常服务（canonical 坐标语义零变化）。
	read, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{1}})
	if err != nil {
		t.Fatalf("read folded #1: %v", err)
	}
	if !strings.Contains(read.Text, "widget budget") {
		t.Fatalf("read back lost folded content:\n%.200q", read.Text)
	}
}

// 笔记 ref 解析器：bullet 行的 #n 与 #n-m、指针文档排除、无 bullet 摘要零收、
// 不相邻区间不误并。
func TestParseRecallNoteRefs_TL1993(t *testing.T) {
	body := []provider.Message{
		formatSummaryMessage(SummaryKindFull, "plain digest without bullets"),                                                                          // 无 bullet → 零收
		{Role: provider.RoleUser, Content: "<folded-pointer>\nFolded work index\n#2 user_text\nrecall(positions=[2])\n- stray #30\n</folded-pointer>"}, // 指针文档整篇跳过
		formatSummaryMessage(SummaryKindFull, "- touched alpha.go #3\n- fixed beta.go #4 #5\n- ranged gamma.go #10-#12\nprose mentions #99 not in a bullet"),
	}
	ivs := parseRecallNoteRefs(body)
	if len(ivs) != 2 {
		t.Fatalf("want two intervals [3,5]+[10,12], got %+v", ivs)
	}
	if ivs[0].lo != 3 || ivs[0].hi != 5 || ivs[1].lo != 10 || ivs[1].hi != 12 {
		t.Fatalf("want [3,5]+[10,12], got %+v", ivs)
	}
	if !refIntervalsContain(ivs, 3) || !refIntervalsContain(ivs, 5) || !refIntervalsContain(ivs, 11) || !refIntervalsContain(ivs, 12) {
		t.Fatalf("interval membership wrong (inside) for %+v", ivs)
	}
	if refIntervalsContain(ivs, 6) || refIntervalsContain(ivs, 9) || refIntervalsContain(ivs, 13) || refIntervalsContain(ivs, 99) || refIntervalsContain(ivs, 30) {
		t.Fatalf("interval membership wrong (outside) for %+v", ivs)
	}
	if parseRecallNoteRefs(nil) != nil {
		t.Fatal("nil body must yield nil intervals")
	}
}

// 指纹多集差分：同文多条各配各的，超出投影体出现次数的 canonical 副本仍算折叠；
// 投影体为空退化为 nil（旧语义全折叠）。
func TestRecallVisibleBelowCoveredMultiset_TL1993(t *testing.T) {
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "twin line"},
		{Role: provider.RoleUser, Content: "twin line"},
		{Role: provider.RoleAssistant, Content: "folded assistant line"},
	}
	visible := recallVisibleBelowCovered(canonical, 4, []provider.Message{
		formatSummaryMessage(SummaryKindFull, "digest"),
		canonical[1], // kept 逐字副本：配掉一条 twin
	})
	if len(visible) != 1 || !visible[1] {
		t.Fatalf("want visible={1} (one twin consumed), got %+v", visible)
	}
	if recallVisibleBelowCovered(canonical, 4, nil) != nil {
		t.Fatal("empty body must degrade to nil (old semantics)")
	}
	if recallVisibleBelowCovered(canonical, 0, canonical) != nil {
		t.Fatal("covered=0 must degrade to nil")
	}
}
