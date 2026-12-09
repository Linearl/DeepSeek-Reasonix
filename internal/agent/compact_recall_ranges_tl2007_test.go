package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2007: sidecar 折叠区间登记字段验收测试族。
//
// 锁定四件事（任务书验收 1-4）：
//  1. 读写一致：真实折叠事务 → 登记值 == 折叠时几何现算真值（RefStart=投影体
//     长度、CanonicalStart=旧覆盖数），查表翻译逐项与现算公式一致，读回内容指纹
//     一致，sidecar JSON 往返保真；
//  2. 旧会话降级：无 fold_ranges 字段 → 逐字回退 tl1993 现算路径（拒因文案、
//     直读语义零变化）；幽灵登记（笔记不在场）不翻译；
//  3. 破坏即红：全流程断言「登记恰增一条 + ref 读回折叠段原文」——移除登记
//     写入后 FoldRanges 为空 → 翻译不启用 → 读回错文（oldmarker），断言必红；
//  4. 写入点唯一：折叠后走 curate/blocked 回执/truncate 事务 → 记录数不变
//     （不丢、不派生），无任何事务伪造新记录。

// rangesFoldRegistrationFlow 是 rangesRecallFullFlow 的插桩变体：ranges 折叠
// 前抓取状态快照（现算真值来源：prior=旧覆盖数、body=旧投影体长度），折叠后
// 一起返回。场景几何与 tl1993 相同（重前缀基线摘要 + 轻保护区 + 折叠段唯一
// 关键词 + 笔记引用 #2 #3）。
func rangesFoldRegistrationFlow(t *testing.T) (*Agent, []provider.Message, CompactionState, CompactionState) {
	t.Helper()
	isolateRangesConfig(t, true)
	rangesProtectedTailDisabledForTest = false
	rangesProtectedTailForTestMsgs = 2
	rangesProtectedTailForTestTokens = 400
	t.Cleanup(func() {
		rangesProtectedTailDisabledForTest = true
		rangesProtectedTailForTestMsgs = 0
		rangesProtectedTailForTestTokens = 0
	})
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 70000),           // 重前缀基线摘要
		"FOLD\n- folded segment noted #2 #3", // ranges 笔记：引用 #2 #3（现算在场域）
	}, fallback: "FOLD\n- fallback note #1"}
	msgs := []provider.Message{{Role: provider.RoleSystem, Content: strings.Repeat("S", 4000)}}
	for i := range 30 {
		marker := "seedmarker"
		if i < 20 {
			marker = "oldmarker"
		}
		body := strings.Repeat("q", 1200)
		if i == 3 {
			body = strings.Repeat("oldbulk ", 3800) // 超大旧消息：基线折的经济性来源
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
	// 折叠前快照：prior/body 是登记现算真值的独立来源（几何公式
	// CanonicalStart = prior + (segStart - body)，ranges 常态 segStart == body）。
	a.sess.compactionMu.Lock()
	before := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if !rangesGapFoldMaintenanceForTest(t, a) {
		t.Fatalf("ranges lane did not arm below the fold trigger (ranges fold)")
	}
	a.sess.compactionMu.Lock()
	after := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	if after.Projection.CoveredCount <= before.Projection.CoveredCount || after.Projection.CoveredCount >= len(canonical) {
		t.Fatalf("ranges fold geometry off: prior=%d covered=%d canonical=%d",
			before.Projection.CoveredCount, after.Projection.CoveredCount, len(canonical))
	}
	return a, canonical, before, after
}

// 验收1+3：折叠→登记→查表翻译与现算真值逐项一致；破坏即红——登记写入被
// 移除时记录数为 0，本测试的每一条断言都无从满足。
func TestFoldRangeRegistrationMatchesGeometry_TL2007(t *testing.T) {
	a, canonical, before, after := rangesFoldRegistrationFlow(t)

	prior, body := before.Projection.CoveredCount, len(before.Projection.Messages)
	covEnd := after.Projection.CoveredCount
	if len(after.FoldRanges) != 1 {
		t.Fatalf("want exactly one fold-range record after one ranges fold, got %d (破坏即红: 登记写入被移除则此处为 0)", len(after.FoldRanges))
	}
	rec := after.FoldRanges[0]
	// 现算真值：segStart = rangesSegmentStart(视图) = 投影体末尾之后 = body；
	// CanonicalStart = prior + (segStart - body) = prior；RefEnd = end-1 ≥ RefStart。
	if rec.RefStart != body {
		t.Fatalf("RefStart = %d, want fold-time body %d", rec.RefStart, body)
	}
	if rec.CanonicalStart != prior {
		t.Fatalf("CanonicalStart = %d, want prior covered %d", rec.CanonicalStart, prior)
	}
	if rec.RefEnd < rec.RefStart {
		t.Fatalf("empty/inverted ref interval [%d,%d]", rec.RefStart, rec.RefEnd)
	}
	// 几何恒等式（tl2152 可见槽口径）：commit 的覆盖终点 == 从登记起点走
	// (end-segStart) 个可见 canonical 槽（与 projectionCoverageForFold 同一
	// 映射的结构性保证；折叠段内嵌被去重隐藏的权威摘要副本时两者同步跳槽）。
	if got := visibleCanonicalSlot(after.Projection.Messages, canonical, rec.CanonicalStart, rec.RefEnd+1-rec.RefStart); got != covEnd {
		t.Fatalf("visible-slot walk from %d over %d slots = %d, want committed coverage %d",
			rec.CanonicalStart, rec.RefEnd+1-rec.RefStart, got, covEnd)
	}
	// NoteHash 链到同折安装的投影（同一 summary 的 content hash）。
	if rec.NoteHash != after.Projection.SummaryHash {
		t.Fatalf("NoteHash %q != projection SummaryHash %q", rec.NoteHash, after.Projection.SummaryHash)
	}
	if rec.ProjectionVersion != after.Projection.ProjectionVersion {
		t.Fatalf("ProjectionVersion %d != installed %d", rec.ProjectionVersion, after.Projection.ProjectionVersion)
	}

	// sidecar JSON 往返：新字段序列化键名与反解码保真（旧 reader 的未知字段
	// 容忍路径 = 旧 sidecar 无此键，验收2 单测另盖）。
	blob, err := json.Marshal(after)
	if err != nil {
		t.Fatalf("marshal sidecar: %v", err)
	}
	if !strings.Contains(string(blob), `"fold_ranges"`) {
		t.Fatalf("sidecar JSON lost the fold_ranges key")
	}
	var roundTrip CompactionState
	if err := json.Unmarshal(blob, &roundTrip); err != nil {
		t.Fatalf("unmarshal sidecar: %v", err)
	}
	if len(roundTrip.FoldRanges) != 1 || roundTrip.FoldRanges[0] != rec {
		t.Fatalf("round trip lost the record: %+v vs %+v", roundTrip.FoldRanges, after.FoldRanges)
	}

	// 查表翻译逐项 == 现算公式：笔记文本在场引用（#2 #3）逐一映射到
	// canonical[prior + (n - body)]（本场景=prior 起的折叠段头部，seedmarker
	// 尾段轮次），内容是该 canonical 位置的原词。
	a.sess.compactionMu.Lock()
	noteRefs := parseRecallNoteRefs(after.Projection.Messages)
	a.sess.compactionMu.Unlock()
	if !refIntervalsContain(noteRefs, 2) || !refIntervalsContain(noteRefs, 3) {
		t.Fatalf("note refs missing quoted citations: %+v", noteRefs)
	}
	for _, ref := range []int{2, 3} {
		c, ok := foldRangeTranslate(after.FoldRanges, ref, after.Projection.Messages, canonical, prior)
		if !ok {
			t.Fatalf("ref #%d not found in the log", ref)
		}
		// tl2152: 现算真值 = 可见槽行走（CanonicalStart 起第 (ref-RefStart) 个
		// 可见槽），与登记/covered 同一映射；无隐藏槽时与线性公式逐槽等价。
		if want := visibleCanonicalSlot(after.Projection.Messages, canonical, rec.CanonicalStart, ref-rec.RefStart); c != want {
			t.Fatalf("ref #%d translated to #%d, want computed #%d", ref, c, want)
		}
		if c < prior || c >= covEnd {
			t.Fatalf("ref #%d → #%d escapes the folded segment [%d,%d)", ref, c, prior, covEnd)
		}
		if !strings.Contains(canonical[c].Content, "seedmarker") {
			t.Fatalf("ref #%d → #%d content mismatch (want the segment's verbatim body, got %.80q)", ref, c, canonical[c].Content)
		}
	}
	// 折叠段深处的位置查表同样可达：quantumfern 的 canonical 位置按几何反推
	// ref 编号，查表必须翻回原位并命中原词。
	quantumPos := -1
	for i, m := range canonical {
		if strings.Contains(m.Content, "quantumfern") {
			quantumPos = i
			break
		}
	}
	if quantumPos < 0 {
		t.Fatal("fixture lost the quantumfern message")
	}
	// tl2152: ref 是视图坐标——canonical 段内嵌的被去重隐藏摘要副本不占视图
	// 槽，deep ref 按「CanonicalStart→quantumPos 之间的可见槽数」反推（线性
	// 算式会差隐藏槽位数）。
	quantumRef := rec.RefStart
	{
		hkeys := summaryContentKeys(after.Projection.Messages)
		for ci := rec.CanonicalStart; ci < quantumPos && ci < len(canonical); ci++ {
			if !(isCompactionSummary(canonical[ci]) && hkeys[summaryContentKey(canonical[ci])]) {
				quantumRef++
			}
		}
	}
	c, ok := foldRangeTranslate(after.FoldRanges, quantumRef, after.Projection.Messages, canonical, prior)
	if !ok || c != quantumPos {
		t.Fatalf("deep ref #%d (canonical #%d) translated to (%d,%v), want identity back", quantumRef, quantumPos, c, ok)
	}
	if !strings.Contains(canonical[c].Content, "quantumfern") {
		t.Fatalf("deep ref #%d → #%d is not the folded-segment message (%.80q)", quantumRef, c, canonical[c].Content)
	}
	// 区间外不命中。
	if _, ok := foldRangeTranslate(after.FoldRanges, rec.RefEnd+1, after.Projection.Messages, canonical, prior); ok {
		t.Fatalf("position past the interval must not translate")
	}
	if _, ok := foldRangeTranslate(nil, 2, nil, nil, 0); ok {
		t.Fatalf("nil log must not translate (legacy degradation guard)")
	}
}

// 验收1/3 核心读面：ref < covered 的静默读错文被查表翻译修复；破坏即红=
// 移除登记写入后同一请求读到 canonical[2] 的 oldmarker 旧文，断言必红。
// 场景几何（实测）：基线折 prior=covered(尾 6 条逐字保留)、投影体 body=2 条
// （系统+摘要），笔记引用 #2 #3 ↔ canonical prior+(ref-body)（折叠段头部）。
func TestRecallNoteRefTranslated_TL2007(t *testing.T) {
	a, canonical, before, after := rangesFoldRegistrationFlow(t)
	prior, body := before.Projection.CoveredCount, len(before.Projection.Messages)

	// 笔记引用 #2（视图坐标）↔ canonical prior+(2-body)。旧路径读 canonical[2]
	// （i=0 轮 oldmarker assistant）= 错文；查表翻译读回折叠段原词（seedmarker
	// 折叠段头部）。
	res, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{2}})
	if err != nil {
		t.Fatalf("translated read: %v", err)
	}
	wantPos := prior + (2 - body)
	if !strings.Contains(canonical[wantPos].Content, "seedmarker") {
		t.Fatalf("fixture drift: canonical#%d is not the segment head (%.80q)", wantPos, canonical[wantPos].Content)
	}
	if !strings.Contains(res.Text, "seedmarker") {
		t.Fatalf("translated read lost the folded-segment content (静默读错文未修复):\n%.200q", res.Text)
	}
	if strings.Contains(res.Text, "oldmarker") {
		t.Fatalf("translated read served the un-translated canonical[2] body (破坏即红面):\n%.200q", res.Text)
	}
	if !strings.Contains(res.Text, "(note ref #2)") {
		t.Fatalf("translated read must carry the note-ref marker so the model can tell the coordinate switch:\n%.200q", res.Text)
	}
	// 读回头部以翻译后的 canonical 地址命名。
	wantHead := fmt.Sprintf("#%d (note ref #2)", wantPos)
	if !strings.HasPrefix(res.Text, wantHead) {
		t.Fatalf("translated read head must address the canonical position %q:\n%.200q", wantHead, res.Text)
	}
	// 记账照旧（同一每代预算，翻译不绕额度）。
	a.sess.compactionMu.Lock()
	spent := a.sess.compactionState.Recall.SpentTokens
	a.sess.compactionMu.Unlock()
	if spent <= 0 {
		t.Fatal("translated read did not charge the recall budget ledger")
	}

	// 对偶A（守门②）：登记区间命中但不在笔记引用域 → 不翻译，旧直读语义。
	// canonical[8]（oldmarker 轮 assistant）< covered 且数值上落在登记 ref 区间
	// [body, RefEnd] 内——只有在场域判据能挡住这次数值重叠。
	direct := 8
	if direct >= after.Projection.CoveredCount {
		t.Fatalf("fixture drift: direct probe #%d is past coverage", direct)
	}
	res, err = a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{direct}})
	if err != nil {
		t.Fatalf("direct canonical read #%d: %v", direct, err)
	}
	if !strings.Contains(res.Text, "oldmarker") || strings.Contains(res.Text, "(note ref") {
		t.Fatalf("canonical-coordinate read must keep the old semantics (content + no marker):\n%.200q", res.Text)
	}

	// 对偶B：位置在登记区间外且 ≥ covered → 「not folded」原文案不变。
	// （顺带锁定翻译所查的日志恰有一条——翻译生效的前提在此。）
	if len(after.FoldRanges) != 1 {
		t.Fatalf("fixture lost the fold-range log: %d", len(after.FoldRanges))
	}
	tailPos := len(canonical) - 1
	_, err = a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{tailPos}})
	if err == nil || !strings.Contains(err.Error(), "still in your context") {
		t.Fatalf("true-visible tail #%d refusal must keep its message, got %v", tailPos, err)
	}
}

// 验收1（ref ≥ covered 升级面）：tl1993 的诚实拒因在有登记时升级为直接读回
// 内容；无登记（旧会话）同一请求仍是拒因（验收2 的降级对照在同文件另测）。
func TestRecallNoteRefBeyondCoveredTranslatedRead_TL2007(t *testing.T) {
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "system stays"},
		{Role: provider.RoleUser, Content: "folded request about the widget budget"},
		{Role: provider.RoleAssistant, Content: "folded planning"},
		{Role: provider.RoleAssistant, Content: "folded more planning"},
		{Role: provider.RoleUser, Content: "live request"},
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
		// 登记声称 ref [4,5] ↔ canonical [2,3]（折叠时视图坐标比 canonical
		// 老一段——首折场景的典型形态）。
		FoldRanges: []FoldRangeRecord{{
			NoteHash: "notehash", RefStart: 4, RefEnd: 5, CanonicalStart: 2, ProjectionVersion: 1,
		}},
	}
	a.sess.compactionMu.Unlock()

	// #5 ≥ covered=4（tl1993 域=拒因）但登记命中 → c = 2 + (5-4) = 3 < covered
	// → 升级为直接读回 canonical[3]，不再让模型去绕 query 搜索。
	res, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{5}})
	if err != nil {
		t.Fatalf("translated read of ref beyond covered: %v", err)
	}
	if !strings.Contains(res.Text, "folded more planning") || !strings.Contains(res.Text, "(note ref #5)") {
		t.Fatalf("want translated content with marker:\n%.200q", res.Text)
	}

	// 守门：翻译结果越出可读折叠域（≥ covered）→ 回退旧语义（拒因），绝不因
	// 登记失真放大可读域。
	a.sess.compactionMu.Lock()
	a.sess.compactionState.FoldRanges = []FoldRangeRecord{{
		NoteHash: "notehash", RefStart: 4, RefEnd: 5, CanonicalStart: 4, ProjectionVersion: 1,
	}}
	a.sess.compactionMu.Unlock()
	_, err = a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{5}})
	if err == nil || !strings.Contains(err.Error(), "folded-work note") {
		t.Fatalf("out-of-domain translation must fall back to the honest refusal, got %v", err)
	}
}

// 验收2：旧会话降级——无 fold_ranges 字段逐字回退 tl1993 现算路径；幽灵登记
// （笔记不在场）不翻译。
func TestRecallLegacySidecarWithoutFoldRanges_TL2007(t *testing.T) {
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
		// 无 FoldRanges 字段 = tl1993 交付时的 sidecar 形态（零迁移面）。
	}
	a.sess.compactionMu.Unlock()

	// ref #5 ≥ covered 且在笔记引用区间 → tl1993 诚实拒因文案逐字不变。
	_, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{5}})
	if err == nil {
		t.Fatal("want the tl1993 note-ref refusal, got nil")
	}
	if strings.Contains(err.Error(), "still in your context") || !strings.Contains(err.Error(), "folded-work note") || !strings.Contains(err.Error(), "query") {
		t.Fatalf("legacy refusal wording changed: %v", err)
	}
	// canonical 坐标直读照旧（#1 < covered，不在笔记引用区间 → 无翻译干预）。
	read, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{1}})
	if err != nil {
		t.Fatalf("legacy direct read: %v", err)
	}
	if !strings.Contains(read.Text, "widget budget") || strings.Contains(read.Text, "(note ref") {
		t.Fatalf("legacy direct read must keep old semantics:\n%.200q", read.Text)
	}

	// 幽灵登记：有登记但笔记不在场（被后续全量折替换后的 sidecar 残留）——
	// 在场域（现算 noteRefs）不命中 → 不翻译，直读旧语义。
	a.sess.compactionMu.Lock()
	a.sess.compactionState.FoldRanges = []FoldRangeRecord{{
		NoteHash: "ghost", RefStart: 1, RefEnd: 2, CanonicalStart: 10, ProjectionVersion: 9,
	}}
	a.sess.compactionState.Projection.Messages = []provider.Message{formatSummaryMessage(SummaryKindFull, "digest only, no bullets, no notes")} // 笔记消失
	a.sess.compactionMu.Unlock()
	read, err = a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{1}})
	if err != nil {
		t.Fatalf("ghost-registry read: %v", err)
	}
	if !strings.Contains(read.Text, "widget budget") || strings.Contains(read.Text, "(note ref") {
		t.Fatalf("ghost registry must not translate:\n%.200q", read.Text)
	}
}

// 验收4：写入点唯一（折叠事务随件）+ 各事务替换点继承不丢、不派生。折叠后
// 依次走 curate 安装、blocked 回执、truncate 安装，记录数与内容恒不变——任何
// 一处出现第二条记录即「幽灵派生」实锤，任何一处丢失即继承破洞。
func TestFoldRangesSurviveTransactions_TL2007(t *testing.T) {
	a, canonical, _, after := rangesFoldRegistrationFlow(t)
	_ = canonical
	baseline := append([]FoldRangeRecord(nil), after.FoldRanges...)
	if len(baseline) != 1 {
		t.Fatalf("fixture want one record, got %d", len(baseline))
	}

	// curate 安装（继承修补点）：CAS 参数取当前快照，投影 = 可见视图原样。
	a.sess.compactionMu.Lock()
	snap := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	visible, _ := a.visibleInputForFold(snap, canonicalSnapshot(a), 0)
	curateCanonical, curateVersion := a.sess.conversation.snapshotMessagesVersion()
	if _, err := a.commitCurateProjection(curateProjectionCommit{
		canonical: curateCanonical, projected: visible,
		transcriptVersion: curateVersion, projectionVersion: snap.Projection.ProjectionVersion,
		generation: snap.Generation, inputHash: "ih", outputHash: "oh",
		sourceTokens: 500, projectionTokens: 400, covered: len(curateCanonical),
	}); err != nil {
		t.Fatalf("curate install: %v", err)
	}
	a.sess.compactionMu.Lock()
	n := len(a.sess.compactionState.FoldRanges)
	a.sess.compactionMu.Unlock()
	if n != 1 {
		t.Fatalf("curate must carry the log through unchanged, got %d records", n)
	}

	// blocked 回执（值拷贝天然继承面）。
	a.recordContextMaintenanceBlocked("ih-blocked", CompactionTriggerPressure, "summary", "test blocked reason")
	a.sess.compactionMu.Lock()
	n = len(a.sess.compactionState.FoldRanges)
	a.sess.compactionMu.Unlock()
	if n != 1 {
		t.Fatalf("blocked receipt must not disturb the log, got %d records", n)
	}

	// truncate 安装（快照拷贝天然继承面）：目标 = 视图 -1 条，触发 affected>0。
	if ok, err := a.truncateToProjectionLocked(CompactionTriggerManual, len(visible)-1); err != nil || !ok {
		t.Fatalf("truncate install: ok=%v err=%v", ok, err)
	}
	a.sess.compactionMu.Lock()
	got := append([]FoldRangeRecord(nil), a.sess.compactionState.FoldRanges...)
	a.sess.compactionMu.Unlock()
	if len(got) != 1 {
		t.Fatalf("truncate must not derive or drop records, got %d", len(got))
	}
	if got[0] != baseline[0] {
		t.Fatalf("record mutated across transactions: %+v vs %+v", got[0], baseline[0])
	}
}

func canonicalSnapshot(a *Agent) []provider.Message {
	c, _ := a.sess.conversation.snapshotMessagesVersion()
	return c
}
