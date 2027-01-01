package agent

// tl2130：局部压缩起点=前一摘要终点之后（摘要链保护，billion-context 本意
// 回归）——09:5x T5-合法拍板定稿版。
//
// 需求基准（用户拍板，配图 T5-合法卡片）：真顶线全量压缩包含此前所有摘要
// 段（不分来源）、旧摘要全不保留=整链重组成 S′ 是要的行为；缺陷收窄为
// **局部压缩轮折叠前摘要**（违反 R2「局部不碰前摘要」）。全量道一根手指
// 不动（non-goal）。
//
// 本件修法=局部道识别失败防护（主犯候选5）：isCompactionSummary 不认最新
// 摘要时 segStart 停在更老锚或 -1=起点不可信 → fail closed decline（禁静
// 默用错起点）。
//
// 字母推演验收基准（五形态，body 09:5x 版）：
//
//	初始全量：[sys][S1]h      ← S1 压到尾、原文尾 h 逐字保留（锚）
//	第一轮局部：fold 起点=h → S2=hijkl（h 必须进 fold）→ [sys][S1][S2]p
//	第二轮局部：fold 起点=p 之后 → [sys][S1][S2][S3]…链式累积
//	真顶线全量（T5-合法）：整链 S1…Sn 全并入 → [sys][S′]新尾巴，旧摘要全不保留

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2130 摘要体取证 helper：从视图取第 i 条摘要（按序）。
func tl2130SummaryAt(msgs []provider.Message, i int) provider.Message {
	n := -1
	for _, m := range msgs {
		if isCompactionSummary(m) {
			n++
			if n == i {
				return m
			}
		}
	}
	return provider.Message{}
}

// tl2130ContentsIn 报告 needles 是否逐字出现在 msgs 里。
func tl2130ContentsIn(msgs []provider.Message, needles ...string) bool {
	joined := strings.Builder{}
	for _, m := range msgs {
		joined.WriteString(m.Content)
	}
	for _, needle := range needles {
		if !strings.Contains(joined.String(), needle) {
			return false
		}
	}
	return true
}

// tl2130CorruptNewestSummaryPrefix 把投影体里最新一条摘要的前缀改写
// （isCompactionSummary 前缀判据失守=「最新摘要识别失败」的构造形态）。
func tl2130CorruptNewestSummaryPrefix(t *testing.T, a *Agent) {
	t.Helper()
	a.sess.compactionMu.Lock()
	state := a.sess.compactionState
	corrupted := false
	for i := len(state.Projection.Messages) - 1; i >= 0; i-- {
		if isCompactionSummary(state.Projection.Messages[i]) {
			m := state.Projection.Messages[i]
			m.Content = "third-party edit, " + m.Content
			state.Projection.Messages[i] = m
			corrupted = true
			break
		}
	}
	a.sess.compactionState = state
	a.sess.compactionMu.Unlock()
	if !corrupted {
		t.Fatal("fixture failed to corrupt the newest summary")
	}
}

// 验收1+3+4+7（字母推演五形态之局部四形态+首压基线+链式并存）：初始全量
// [sys][S1]h（S1 kind=full、oldmarker 全折、原文尾 seedmarker 逐字保留）
// → 第一轮局部 fold 起点=h（h 必须进 fold：笔记请求含尾锚+增量、不含
// S1/oldmarker）→ [sys][S1][S2]p → 第二轮链式 → [sys][S1][S2][S3]，全程
// D1/N1 逐字保全。
func TestTl2130LetterFormsLocalChain(t *testing.T) {
	isolateModelRangesConfig(t, 5, 2)
	const digestText = "TTTTTTTT" // rangesScriptProvider 首弹=全量摘要回复
	prov := &rangesScriptProvider{
		replies: []string{
			strings.Repeat("D", 30000), // 全量基线摘要（迭代一 harness 同参数）
			"note-one: " + strings.Repeat("n", 400),
			"note-two: " + strings.Repeat("m", 400),
		},
	}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)

	// 初始全量：真全量建基线（验收3）——[sys][S1]+原文尾。
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	view := a.modelVisibleMessages()
	if got := countRangesSummaries(view); got != 1 {
		t.Fatalf("baseline view summaries = %d, want 1", got)
	}
	s1 := tl2130SummaryAt(view, 0)
	if got := explicitSummaryKind(s1); got != SummaryKindFull {
		t.Fatalf("baseline digest kind = %q, want full", got)
	}
	if strings.Contains(joinContents(view), "oldmarker") {
		t.Fatal("the baseline fold left oldmarker raw history in the view")
	}
	if !tl2130ContentsIn(view, "seedmarker") {
		t.Fatal("the verbatim tail anchor (h) is missing after the baseline full fold")
	}
	d1Content := s1.Content

	// 第一轮局部：fold 起点=h（S1 终点后第一条）→ [sys][S1][S2]p。
	addRangesDelta(sess, 2)
	prov.got = nil
	res, err := a.RangesFoldCompact(context.Background(), tool.RangesFoldRequest{})
	if err != nil {
		t.Fatalf("first local fold: %v", err)
	}
	if res.Status != "ok" {
		t.Fatalf("first local fold status = %q reason = %q, want ok", res.Status, res.Reason)
	}
	view = a.modelVisibleMessages()
	if got := countRangesSummaries(view); got != 2 {
		t.Fatalf("after the first local fold summaries = %d, want 2 ([sys][S1][S2]p)", got)
	}
	if got := explicitSummaryKind(tl2130SummaryAt(view, 1)); got != SummaryKindRange {
		t.Fatalf("first note kind = %q, want range", got)
	}
	// h 必须进 fold：笔记请求=可见头前缀（sys+链，tl1992 追加式前缀复用）
	// +折叠段+指令——seedmarker 只可能出现在折叠段（它在 D1 之后的视图区），
	// 请求含 seedmarker ⟺ 段起点=S1 终点后（h 锚进 fold）。oldmarker（已
	// 折史）在头前缀与折叠段都无席位，出现即吞史=缺陷形态。
	reqIn := joinContents(prov.requests()[len(prov.requests())-1].Messages)
	if !strings.Contains(reqIn, "seedmarker") {
		t.Fatal("the raw tail anchor (h) did not enter the local fold input")
	}
	if !strings.Contains(reqIn, "delta") {
		t.Fatal("the delta increment did not enter the local fold input")
	}
	if strings.Contains(reqIn, "oldmarker") {
		t.Fatal("the local fold input swallowed already-folded history — wrong start")
	}
	// S1 逐字保全。
	if tl2130SummaryAt(view, 0).Content != d1Content {
		t.Fatal("the baseline digest was altered by the local fold (the tl2130 defect shape)")
	}
	n1 := tl2130SummaryAt(view, 1)
	n1Content := n1.Content

	// 第二轮局部：fold 起点=p 之后 → [sys][S1][S2][S3] 链式（验收7）。
	addRangesDelta(sess, 2)
	prov.got = nil
	res, err = a.RangesFoldCompact(context.Background(), tool.RangesFoldRequest{})
	if err != nil {
		t.Fatalf("second local fold: %v", err)
	}
	if res.Status != "ok" {
		t.Fatalf("second local fold status = %q reason = %q, want ok", res.Status, res.Reason)
	}
	view = a.modelVisibleMessages()
	if got := countRangesSummaries(view); got != 3 {
		t.Fatalf("after the second local fold summaries = %d, want 3 (chained)", got)
	}
	if got := explicitSummaryKind(tl2130SummaryAt(view, 2)); got != SummaryKindRange {
		t.Fatalf("second note kind = %q, want range", got)
	}
	// D1/N1 全程逐字保全（局部轮不碰前摘要=R2）。
	if tl2130SummaryAt(view, 0).Content != d1Content || tl2130SummaryAt(view, 1).Content != n1Content {
		t.Fatal("a prior summary was re-digested by a local fold (the tl2130 defect shape)")
	}
	reqIn = joinContents(prov.requests()[len(prov.requests())-1].Messages)
	if strings.Contains(reqIn, "oldmarker") {
		t.Fatal("the second local fold re-read already-folded history — wrong start")
	}
}

// 验收2（T5-合法回归，防回退）：真顶线（est≥fold，ranges 拒管归全量）触发
// 全量 → fold 输入包含整链 S1…Sn、产出 S′、旧链不残留、新尾巴在。钉住需
// 求基准行为，防「保链」方向回潮。
func TestTl2130T5LegalToplineReorganizesWholeChain(t *testing.T) {
	isolateModelRangesConfig(t, 5, 2)
	prov := &rangesScriptProvider{
		replies: []string{
			strings.Repeat("D", 30000),
			"note-one: " + strings.Repeat("n", 400),
			"note-two: " + strings.Repeat("m", 400),
			"T5 digest: whole-chain reorganization briefing",
		},
	}
	sess := rangesSeedSession(40)
	// 窗 15K/ratio 0.5 → 触发线 7.5K：链式视图 est（实测 ≈8.8K）必过线
	// （真顶线形态）。
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 15_000, CompactRatio: 0.5, RecentKeep: 2,
	}, event.Discard)

	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	if _, err := a.RangesFoldCompact(context.Background(), tool.RangesFoldRequest{}); err != nil {
		t.Fatalf("first local fold: %v", err)
	}
	addRangesDelta(sess, 2)
	if _, err := a.RangesFoldCompact(context.Background(), tool.RangesFoldRequest{}); err != nil {
		t.Fatalf("second local fold: %v", err)
	}
	view := a.modelVisibleMessages()
	if got := countRangesSummaries(view); got != 3 {
		t.Fatalf("fixture chain = %d summaries, want 3", got)
	}
	// 链后再攒真实增量：全量道的 fold 得有新鲜内容（tl1713 低收益门：
	// 纯摘要视图 yield=0 会被拒——那本身是既有正确行为），T5 的现实场景
	// =链后有增量时顶线到点整链重组。
	addRangesDelta(sess, 12)
	view = a.modelVisibleMessages()
	if est := a.estimatedVisibleRequestTokens(view); est <= a.compactTrigger() {
		t.Fatalf("fixture est %d below trigger %d — the topline would not fire", est, a.compactTrigger())
	}

	// 真顶线：est≥fold → ranges 拒管 → 全量接管整链重组（T5-合法）。
	if err := prepareContext(context.Background(), a, CompactionTriggerPressure); err != nil {
		t.Fatalf("topline pressure pass: %v", err)
	}
	view = a.modelVisibleMessages()
	if got := countRangesSummaries(view); got != 1 {
		t.Fatalf("after the topline full pass summaries = %d, want exactly 1 (T5-legal: the whole chain reorganizes into S′)", got)
	}
	s := tl2130SummaryAt(view, 0)
	if got := explicitSummaryKind(s); got != SummaryKindFull {
		t.Fatalf("S′ kind = %q, want full", got)
	}
	if !strings.Contains(s.Content, "T5 digest") {
		t.Fatalf("S′ is not the fresh whole-chain digest: %.120s", s.Content)
	}
	// 旧链不残留：D1/N1/N2 文本不在视图；新尾巴在。
	if tl2130ContentsIn(view, strings.Repeat("D", 30000), "note-one", "note-two") {
		t.Fatal("an old summary survived the T5-legal topline reorganization (chain-protection regression)")
	}
	if !tl2130ContentsIn(view, "delta") {
		t.Fatal("the verbatim new tail is missing after the T5-legal reorganization")
	}
	// fold 输入包含整链（S1…Sn 全进 fold）：full-send 请求含旧链文本。
	var sawChainInRequest bool
	for _, req := range prov.requests() {
		if tl2130ContentsIn(req.Messages, strings.Repeat("D", 30000), "note-one", "note-two") {
			sawChainInRequest = true
			break
		}
	}
	if !sawChainInRequest {
		t.Fatal("no summary request carried the whole prior chain — the topline fold input missed S1…Sn (T5-legal regression)")
	}
}

// 验收6（红②绿面）：最新摘要识别失败（前缀改写）→ 局部道 **decline**
// （fail closed，拒因带 summary-recognition-failure），不安装任何笔记——
// 禁静默用错起点。现状（无守护）会从更老锚起折、把未识别笔记当原文吞进
// 新笔记=红。
func TestTl2130RecognitionFailureDeclinesLocalFold(t *testing.T) {
	isolateModelRangesConfig(t, 5, 2)
	prov := &rangesScriptProvider{
		replies: []string{
			strings.Repeat("D", 30000),
			"note-one: " + strings.Repeat("n", 400),
		},
	}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	if _, err := a.RangesFoldCompact(context.Background(), tool.RangesFoldRequest{}); err != nil {
		t.Fatalf("first local fold: %v", err)
	}
	view := a.modelVisibleMessages()
	if got := countRangesSummaries(view); got != 2 {
		t.Fatalf("fixture chain = %d summaries, want 2", got)
	}
	d1Content := tl2130SummaryAt(view, 0).Content

	// 构造「最新摘要识别失败」：N1 前缀改写 → 链扫描只能停在 D1。
	tl2130CorruptNewestSummaryPrefix(t, a)

	addRangesDelta(sess, 2)
	res, err := a.RangesFoldCompact(context.Background(), tool.RangesFoldRequest{})
	if err != nil {
		t.Fatalf("local fold over the corrupted chain: %v", err)
	}
	if res.Status != "rejected" {
		t.Fatalf("status = %q, want rejected (recognition failure must not fold from a possibly-wrong start)", res.Status)
	}
	if !strings.Contains(res.Reason, "summary-recognition-failure") {
		t.Fatalf("reason = %q, want the tl2130 recognition-failure decline", res.Reason)
	}
	// 无新笔记安装；D1 逐字仍在（未识别的 N1 也没被吞）。
	view = a.modelVisibleMessages()
	if got := countRangesSummaries(view); got != 1 {
		t.Fatalf("a note was installed over a corrupted chain (silent wrong start): summaries = %d, want 1", got)
	}
	if got := tl2130SummaryAt(view, 0).Content; got != d1Content {
		t.Fatal("the baseline digest was altered across the declined fold")
	}
}
