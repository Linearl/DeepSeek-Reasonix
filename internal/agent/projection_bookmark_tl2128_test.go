package agent

// tl2128：摘要书签锚定恢复 + 回退态 fold 只取增量 De + 全量/局部摘要判别。
//
// 现场（新17 20261208，941K/3.25M 全价重算事故族）：首载 covered-prefix 哈
// 希失配 → body 丢弃 → 视图回退全量 canonical → 每条请求全价发送 + 背景重
// 建对全量原文跑 LLM 摘要。三部分验收（body 四条）的执行面：
//
//	验收1 锚定恢复：失配→书签恢复投影（system+摘要+摘要后消息），billed
//	      << 全量（书签锚定 vs 全价重算对比读数）；摘要后新增消息走既有投影
//	      变换（onProjection=true 拼接）。
//	验收2 增量 fold：回退态 fold 输入=书签拼接视图，不含书签前原文。
//	验收3 判别 a先b后：显式 kind 直接认定（不双验）；无 kind 存量走结构判
//	      别；破坏即红=去 a（链式笔记被 b 误判 full）+去 b（旧对话失锚）。
//	验收4 sidecar 零变化：kind 是消息内自描述行，schema/哈希口径不变；
//	      恢复道重发布走既有 needsNormalization 通道同构 state。
//
// 现场核实注：canonical 主记录不含摘要消息（新17 unsaved-dump 510 条 user
// 消息 0 条带 <compaction-summary> 包装，grep 命中均为工具输出里的字面量）
// ——书签的持久载体是随会话持久化的侧车投影体本身，恢复道扫它。

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/sessioncontext"
	"reasonix/internal/tool"
)

// seedTl2128Main 落一个「折叠后」主线：sys 前导 + A/B/C/D 被覆盖史（大段原
// 文，让「书签锚定 vs 全价重算」读数有量级）+ E/F 活尾部。
func seedTl2128Main(t *testing.T, dir, name string) ([]provider.Message, uint64) {
	t.Helper()
	folded := strings.Repeat("folded history paragraph with paths, ids and numbers. ", 120)
	s := NewSession("sys")
	s.Add(userTurn("A folded question " + folded))
	s.Add(assistantTurn("B folded answer " + folded))
	s.Add(userTurn("C folded follow-up " + folded))
	s.Add(assistantTurn("D folded result " + folded))
	s.Add(userTurn("E live question"))
	s.Add(assistantTurn("F live answer"))
	msgs, version := s.snapshotMessagesVersion()
	if version == 0 {
		t.Fatal("fixture must seal at a non-zero transcript version")
	}
	mainPath := filepath.Join(dir, name+".jsonl")
	if err := s.Save(mainPath); err != nil {
		t.Fatalf("save main: %v", err)
	}
	return msgs, version
}

// seedTl2128State 写一份 sealed sidecar（投影体/覆盖数由调用方给），哈希与
// 语料按既有 helper 对 canonical 封齐——书签形态与生产写侧同构。
func seedTl2128State(t *testing.T, path string, msgs []provider.Message, version uint64, body []provider.Message, covered int) CompactionState {
	t.Helper()
	state := CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		TranscriptVersion: version,
		PromptCacheKey:    promptCacheKey("workspace", BranchID(path), "provider/model"),
		Projection: ContextProjection{
			Messages:             body,
			TranscriptVersion:    version,
			ProjectionVersion:    1,
			CoveredCount:         covered,
			CoveredPrefixHash:    coveredPrefixHash(msgs, covered),
			CoveredMessageHashes: coveredMessageFingerprints(msgs, covered),
			PinnedContextHash:    pinnedContextCoverageHash(msgs, covered),
		},
	}
	if err := SaveCompactionState(path, state); err != nil {
		t.Fatalf("save sidecar: %v", err)
	}
	return state
}

// tamperCoveredCanonical 篡改被覆盖段的一条原文（A 的 user 槽内容）——伪造
// 链式前缀哈希失配。选 user 槽：漂移保留道（tl1785）的角色门对 user 槽失配
// 一律拒保留（真实改写形态），body 走到丢弃分支，恢复道才有入场机会。
func tamperCoveredCanonical(t *testing.T, mainPath string) {
	t.Helper()
	s, err := LoadSession(mainPath)
	if err != nil {
		t.Fatalf("load main for tamper: %v", err)
	}
	msgs, _ := s.snapshotMessagesVersion()
	for i := range msgs {
		if strings.HasPrefix(msgs[i].Content, "A folded question") {
			msgs[i].Content = "A rewritten by a third-party edit"
			break
		}
	}
	s.Rewrite(msgs, "tl2128 fixture: covered-prefix edit")
	if err := s.Save(mainPath); err != nil {
		t.Fatalf("save tampered main: %v", err)
	}
}

// 验收1（回归）：侧车失配 → 投影从最新全量摘要书签恢复（不回退全量），
// 恢复后请求体 = system + 摘要 + 摘要后消息（E/F 活拼），billed 读数远低于
// 全价重算，摘要后新增消息走既有投影变换（onProjection=true）。
func TestTl2128BookmarkRecoveryRestoresProjectionAfterMismatch(t *testing.T) {
	dir := t.TempDir()
	msgs, version := seedTl2128Main(t, dir, "tl2128")
	mainPath := filepath.Join(dir, "tl2128.jsonl")
	body := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		formatSummaryMessage(SummaryKindFull, "digest of A/B/C/D"),
	}
	seedTl2128State(t, mainPath, msgs, version, body, 5)
	tamperCoveredCanonical(t, mainPath)

	after := reopenProjectionAgent(t, mainPath)
	snap := after.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid || snap.CheckpointState != "restored" {
		t.Fatalf("bookmark recovery must restore the projection: valid=%v checkpoint=%q",
			snap.ProjectionValid, snap.CheckpointState)
	}
	// 恢复后请求体 = system + 摘要 + 摘要后消息（E/F），不是全量 canonical。
	visible := after.modelVisibleMessages()
	if len(visible) != 4 {
		t.Fatalf("recovered view = %d messages, want 4 ([sys, summary, E, F] — system+摘要+摘要后消息)", len(visible))
	}
	if got := UserMessageText(visible[1]); !strings.Contains(got, summaryTagOpen) || !strings.Contains(got, "digest of A/B/C/D") {
		t.Fatalf("view slot 1 must be the recovered summary bookmark, got %q", got)
	}
	if got := UserMessageText(visible[2]); got != "E live question" {
		t.Fatalf("view slot 2 = %q, want the live tail E (摘要后消息活拼)", got)
	}
	// 摘要后新增消息投影变换正确：fold 输入=投影视图（onProjection=true）。
	canonical, curVersion := after.sess.conversation.snapshotMessagesVersion()
	foldInput, onProjection := after.visibleInputForFold(after.sess.compactionState, canonical, curVersion)
	if !onProjection || len(foldInput) != len(visible) {
		t.Fatalf("post-recovery fold input must be the projected view: onProjection=%v len=%d want %d",
			onProjection, len(foldInput), len(visible))
	}
	// 书签锚定 vs 全价重算 对比读数（交付报告引用）。
	if snap.ProjectedTokens >= snap.CanonicalTokens {
		t.Fatalf("recovered billed = %d must sit well below full canonical = %d",
			snap.ProjectedTokens, snap.CanonicalTokens)
	}
	t.Logf("tl2128 锚定恢复读数：恢复后 billed=%d tokens，全量 canonical=%d tokens（书签锚定 vs 全价重算对比），视图条数=%d",
		snap.ProjectedTokens, snap.CanonicalTokens, len(visible))
}

// 验收1（sidecar 零变化）：恢复道重发布的侧车必须是同构 state——现有字段、
// 现有 schema 版本、哈希按既有 helper 对当前 canonical 重算，重开即绿。
func TestTl2128RecoveredStateRepublishesSameSchemaSidecar(t *testing.T) {
	dir := t.TempDir()
	msgs, version := seedTl2128Main(t, dir, "schema")
	mainPath := filepath.Join(dir, "schema.jsonl")
	body := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		formatSummaryMessage(SummaryKindFull, "digest of A/B/C/D"),
	}
	seedTl2128State(t, mainPath, msgs, version, body, 5)
	tamperCoveredCanonical(t, mainPath)

	first := reopenProjectionAgent(t, mainPath)
	if st := first.sess.compactionState; st.SchemaVersion != compactionStateSchemaCurrent ||
		st.Projection.CoveredCount != len(msgs) {
		t.Fatalf("recovered sidecar schema/coverage drifted: schema=%d covered=%d want %d",
			st.SchemaVersion, st.Projection.CoveredCount, len(msgs))
	}
	// 二次重开（恢复已落盘）：直接 restored，不再触发恢复道。
	second := reopenProjectionAgent(t, mainPath)
	snap := second.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid || snap.CheckpointState != "restored" {
		t.Fatalf("republished sidecar must load clean: valid=%v checkpoint=%q",
			snap.ProjectionValid, snap.CheckpointState)
	}
}

// 验收2（回归）：回退态 fold 只取增量 De——体在而校验不过时，fold 视图=
// 书签拼接（system+摘要链+canonical[C:]），书签前 abcd 原文不进 fold。
func TestTl2128FallbackFoldConsumesBookmarkSpliceNotRawCanonical(t *testing.T) {
	raw := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("A raw old question"),
		assistantTurn("B raw old answer"),
		userTurn("C raw later question"),
		assistantTurn("D raw later answer"),
		userTurn("E appended after the fold"),
	}
	st := CompactionState{
		SchemaVersion: compactionStateSchemaCurrent,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "sys"},
				formatSummaryMessage(SummaryKindFull, "digest of A/B/C/D"),
			},
			ProjectionVersion: 1,
			CoveredCount:      5,
			// 故意封一个与当前 canonical 不符的哈希 → projectionValid=false（回退态）。
			CoveredPrefixHash: "deadbeefdeadbeefdeadbeefdeadbeef",
		},
	}
	a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), raw...)}, Options{}, event.Discard)
	canonical, version := a.sess.conversation.snapshotMessagesVersion()
	foldInput, onProjection := a.visibleInputForFold(st, canonical, version)
	if !onProjection {
		t.Fatal("fallback fold must consume the bookmark splice view (onProjection=true)")
	}
	if len(foldInput) != 3 {
		t.Fatalf("fold view = %d messages, want 3 ([sys, summary, E] — 书签前 A-D 原文不进 fold)", len(foldInput))
	}
	for _, m := range foldInput {
		text := UserMessageText(m) + m.Content
		for _, bad := range []string{"A raw old question", "B raw old answer", "C raw later question", "D raw later answer"} {
			if strings.Contains(text, bad) {
				t.Fatalf("fold view leaks pre-bookmark raw %q (回退态破功即 3.25M 全量重压)", bad)
			}
		}
	}
	// 显式 compress 工具的同构面：快照视图同样=拼接（回退态 visible 的 abcd
	// 原文不进 fold）。
	a.sess.compactionState = st
	if got := len(a.snapshotExplicitCompression().visible); got != 3 {
		t.Fatalf("compress tool snapshot view = %d messages, want the 3-message splice", got)
	}
}

// 验收3-a（回归+不双验）：显式 kind 直接认定——kind=range 的链式笔记即便
// 结构上「前方无原文」也判 range；kind=full 的消息即便结构上前方有原文也判
// full（带 kind 直接认定，结构不符不推翻）。
func TestTl2128ExplicitKindTrustedOverStructure(t *testing.T) {
	chainBody := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		formatSummaryMessage(SummaryKindFull, "baseline digest"),
		formatSummaryMessage(SummaryKindRange, "- note line #5"),
	}
	if got := summaryKindOf(chainBody, 1); got != SummaryKindFull {
		t.Fatalf("kind=full baseline must judge full, got %q", got)
	}
	if got := summaryKindOf(chainBody, 2); got != SummaryKindRange {
		t.Fatalf("kind=range note in a summary chain must judge range by kind alone (a 优先), got %q", got)
	}
	// 不双验：kind 与结构矛盾时 kind 赢。
	contradictory := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("raw older text"),
		formatSummaryMessage(SummaryKindFull, "claims full"),
	}
	if got := summaryKindOf(contradictory, 2); got != SummaryKindFull {
		t.Fatalf("explicit kind must win over contradicting structure (不双验), got %q", got)
	}
}

// 验收3-b（回归）：无 kind 存量按结构判别——旧全量锚（前方只有 system）判
// full；旧局部笔记（前方有保留原文）判 range；isCompactionSummary 前缀匹配
// 不受 kind 行影响（存量旧消息兼容）。
func TestTl2128StructuralJudgeForLegacyKindlessMessages(t *testing.T) {
	legacySummary := func(digest string) provider.Message {
		return provider.Message{Role: provider.RoleUser, Content: summaryTagOpen + "\n" +
			"Summary of earlier conversation (older messages were compacted to save context):\n" +
			digest + "\n" + summaryTagClose}
	}
	legacyFull := legacySummary("old digest")
	if !isCompactionSummary(legacyFull) {
		t.Fatal("kind-less legacy summary must stay recognized by the prefix match")
	}
	fullBody := []provider.Message{{Role: provider.RoleSystem, Content: "sys"}, legacyFull}
	if got := structuralSummaryKind(fullBody, 1); got != SummaryKindFull {
		t.Fatalf("legacy kind-less full anchor must judge full, got %q", got)
	}
	noteBody := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("retained raw history"),
		legacySummary("- ranged note #7"),
	}
	if got := structuralSummaryKind(noteBody, 2); got != SummaryKindRange {
		t.Fatalf("legacy kind-less note with raw in front must judge range, got %q", got)
	}
	// 载体/pinned/LocalOnly 不算原文：夹在其间的全量锚仍判 full。
	snap := sessioncontext.Build(sessioncontext.Sections{Environment: "env facts"})
	carrierBody := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		provider.Message{Role: provider.RoleUser, Content: snap.Content, Origin: provider.MessageOriginHost},
		legacyFull,
	}
	if got := structuralSummaryKind(carrierBody, 2); got != SummaryKindFull {
		t.Fatalf("carriers are not raw; full anchor must stay full, got %q", got)
	}
}

// stripSummaryKindLineForTest 拨除包装内第一行的 kind 标记——「去掉 a 判别」
// 破坏面的模拟形态（同一消息回到 kind-less 存量形态）。
func stripSummaryKindLineForTest(content string) string {
	lines := strings.SplitN(content, "\n", 2)
	if len(lines) != 2 || !strings.HasPrefix(lines[0], summaryTagOpen) {
		return content
	}
	rest := lines[1]
	if strings.HasPrefix(rest, summaryKindMarkerPrefix) {
		nl := strings.IndexByte(rest, '\n')
		if nl >= 0 {
			rest = rest[nl+1:]
		}
	}
	return lines[0] + "\n" + rest
}

// 验收3 破坏即红①（去 a）：拨除显式 kind 判别后，链式 body 里的新消息
// （kind=range 笔记）被结构判别误判为 full——新消息误判用例红。
func TestTl2128BreakRedRemovingExplicitKindMisjudgesChainNotes(t *testing.T) {
	chainBody := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		formatSummaryMessage(SummaryKindFull, "baseline digest"),
		formatSummaryMessage(SummaryKindRange, "- note line #5"),
	}
	// 正道（a）：笔记判 range。
	if got := summaryKindOf(chainBody, 2); got != SummaryKindRange {
		t.Fatalf("baseline: kind=range note must judge range, got %q", got)
	}
	// 破坏面（去 a，全靠 b）：kind 行拨除的同一笔记 → 结构判别读 full（误判）。
	chainBody[2].Content = stripSummaryKindLineForTest(chainBody[2].Content)
	if got := explicitSummaryKind(chainBody[2]); got != "" {
		t.Fatalf("break-red setup: stripped note must have no kind, got %q", got)
	}
	if got := summaryKindOf(chainBody, 2); got != SummaryKindFull {
		t.Fatalf("with the explicit-kind judge removed, the chain note is misjudged %q — want full (the break-red misjudgment)", got)
	}
}

// 验收3 破坏即红②（去 b）：无 kind 存量旧对话——判别只剩 a 时直接失锚
// （恢复拒绝→回退全量）；b 在位时同一场景恢复成功。
func TestTl2128BreakRedRemovingStructuralJudgeLosesLegacyAnchor(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("A old"),
		assistantTurn("B old"),
		userTurn("C live"),
	}
	legacyBody := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		provider.Message{Role: provider.RoleUser, Content: summaryTagOpen + "\n" +
			"Summary of earlier conversation (older messages were compacted to save context):\n" +
			"legacy digest\n" + summaryTagClose},
	}
	// 正道（b）：结构判别认出旧全量锚 → 恢复成功。
	chain, anchor, ok := summaryBookmarkChain(legacyBody)
	if !ok || anchor != 1 || len(chain) != 1 {
		t.Fatalf("legacy kind-less full anchor must be found via the structural judge: ok=%v anchor=%d", ok, anchor)
	}
	a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), msgs...)}, Options{}, event.Discard)
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	st := CompactionState{
		SchemaVersion:  compactionStateSchemaCurrent,
		PromptCacheKey: promptCacheKey("workspace", BranchID("p"), "provider/model"),
		Projection: ContextProjection{
			Messages:          legacyBody,
			ProjectionVersion: 1,
			CoveredCount:      3,
			CoveredPrefixHash: "deadbeefdeadbeefdeadbeefdeadbeef",
		},
	}
	if _, ok := a.recoverBookmarkProjection(st, canonical); !ok {
		t.Fatal("legacy kind-less anchor must recover via the structural judge (去 b 即失锚用例红)")
	}
	// 破坏面（去 b）：判别只剩 a —— 无 kind 消息直接失锚。
	anchorExplicit := -1
	chainCount := 0
	for i, m := range legacyBody {
		if !isCompactionSummary(m) {
			continue
		}
		chainCount++
		if explicitSummaryKind(m) == SummaryKindFull {
			anchorExplicit = i
		}
	}
	if anchorExplicit >= 0 || chainCount == 0 {
		t.Fatalf("break-red setup: with only the explicit-kind judge the legacy anchor must be lost (anchor=%d chain=%d)", anchorExplicit, chainCount)
	}
}

// 验收1 破坏即红（去书签）：body 无书签/标签不闭合/内容为空 → 恢复拒绝 →
// 既有丢弃语义保持（不过才退全量）。
func TestTl2128RecoveryRefusesWithoutValidBookmark(t *testing.T) {
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("A"),
		assistantTurn("B"),
	}
	cases := map[string][]provider.Message{
		"无书签": {
			{Role: provider.RoleSystem, Content: "sys"},
			userTurn("kept raw message"),
		},
		"标签不闭合": {
			{Role: provider.RoleSystem, Content: "sys"},
			provider.Message{Role: provider.RoleUser, Content: summaryTagOpen + "\nSummary of earlier conversation (older messages were compacted to save context):\nunclosed digest"},
		},
		"内容为空": {
			{Role: provider.RoleSystem, Content: "sys"},
			provider.Message{Role: provider.RoleUser, Content: summaryTagOpen + "\n" + summaryTagClose},
		},
	}
	for name, body := range cases {
		a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), canonical...)}, Options{}, event.Discard)
		st := CompactionState{
			SchemaVersion:  compactionStateSchemaCurrent,
			PromptCacheKey: promptCacheKey("workspace", BranchID("p"), "provider/model"),
			Projection: ContextProjection{
				Messages:          body,
				ProjectionVersion: 1,
				CoveredCount:      2,
				CoveredPrefixHash: "deadbeefdeadbeefdeadbeefdeadbeef",
			},
		}
		if _, ok := a.recoverBookmarkProjection(st, canonical); ok {
			t.Fatalf("%s 的 body 不得被恢复道救活（不过才退全量）", name)
		}
	}
	// 覆盖越界（overflow 形态）不属失配族：拒绝。
	a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), canonical...)}, Options{}, event.Discard)
	st := CompactionState{
		SchemaVersion: compactionStateSchemaCurrent,
		Projection: ContextProjection{
			Messages:          []provider.Message{{Role: provider.RoleSystem, Content: "sys"}, formatSummaryMessage(SummaryKindFull, "digest")},
			ProjectionVersion: 1,
			CoveredCount:      9,
			CoveredPrefixHash: "deadbeefdeadbeefdeadbeefdeadbeef",
		},
	}
	if _, ok := a.recoverBookmarkProjection(st, canonical); ok {
		t.Fatal("covered overflow shape is not the mismatch family; must refuse")
	}
}

// 验收4 sidecar 口径补面：kind 行在包装层——同一裸摘要的 SummaryHash 不因
// kind 改变（summaryContentHash(raw) 口径不变），unwrap 往返三形态等值。
func TestTl2128SummaryHashStableAcrossKind(t *testing.T) {
	for _, tc := range []struct{ name, kind, digest string }{
		{"full", SummaryKindFull, "the digest body"},
		{"range", SummaryKindRange, "- note #5"},
		{"legacy", "", "old digest"},
	} {
		m := formatSummaryMessage(tc.kind, tc.digest)
		if got := unwrapSummaryText(m); got != tc.digest {
			t.Fatalf("%s unwrap = %q, want %q", tc.name, got, tc.digest)
		}
	}
	raw := "shared raw digest"
	a := summaryContentHash(unwrapSummaryText(formatSummaryMessage(SummaryKindFull, raw)))
	b := summaryContentHash(unwrapSummaryText(formatSummaryMessage(SummaryKindRange, raw)))
	if a != b || a != summaryContentHash(raw) {
		t.Fatalf("summary hash drifted across kind: %q vs %q vs raw %q", a, b, summaryContentHash(raw))
	}
}

// 验收1 补面（恢复保全链）：body=[sys][full][note(kind=range)] 链形态失配时，
// 重建体保留整条摘要链（笔记段覆盖不丢），锚点=最新全量摘要。
func TestTl2128RecoveryKeepsWholeSummaryChain(t *testing.T) {
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("A old raw"),
		assistantTurn("B old raw"),
		userTurn("C live"),
	}
	body := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		formatSummaryMessage(SummaryKindFull, "baseline digest"),
		formatSummaryMessage(SummaryKindRange, "- ranged note #5"),
		provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginHost,
			Content: sessioncontext.Build(sessioncontext.Sections{Environment: "env"}).Content},
	}
	a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), canonical...)}, Options{}, event.Discard)
	canonicalSnap, _ := a.sess.conversation.snapshotMessagesVersion()
	st := CompactionState{
		SchemaVersion:  compactionStateSchemaCurrent,
		PromptCacheKey: promptCacheKey("workspace", BranchID("p"), "provider/model"),
		Projection: ContextProjection{
			Messages:          body,
			ProjectionVersion: 1,
			CoveredCount:      3,
			CoveredPrefixHash: "deadbeefdeadbeefdeadbeefdeadbeef",
		},
	}
	rec, ok := a.recoverBookmarkProjection(st, canonicalSnap)
	if !ok {
		t.Fatal("chain body must recover")
	}
	// 重建体 = [sys] + 摘要链两条（full+range 都在）+ canonical[3:] 一条。
	if len(rec.Projection.Messages) != 4 {
		t.Fatalf("recovered body = %d messages, want 4 ([sys, full, note, C] — 摘要链不得丢笔记段)", len(rec.Projection.Messages))
	}
	if got := explicitSummaryKind(rec.Projection.Messages[1]); got != SummaryKindFull {
		t.Fatalf("chain slot 1 must stay the full anchor, got %q", got)
	}
	if got := explicitSummaryKind(rec.Projection.Messages[2]); got != SummaryKindRange {
		t.Fatalf("chain slot 2 must keep the range note, got %q", got)
	}
	if !strings.Contains(UserMessageText(rec.Projection.Messages[3]), "C live") {
		t.Fatalf("chain slot 3 must be the live tail, got %q", UserMessageText(rec.Projection.Messages[3]))
	}
	if rec.Projection.CoveredCount != len(canonicalSnap) {
		t.Fatalf("recovered covered = %d, want %d", rec.Projection.CoveredCount, len(canonicalSnap))
	}
}

// 验收3（写入面回归）：新产出摘要/笔记各带 kind 且值正确——全量道写 full、
// ranges 道写 range、显式工具 mid-view 道按结构标 range。
func TestTl2128WritersStampCorrectKinds(t *testing.T) {
	if got := explicitSummaryKind(formatSummaryMessage(SummaryKindFull, "d")); got != SummaryKindFull {
		t.Fatalf("full writer kind = %q", got)
	}
	if got := explicitSummaryKind(formatSummaryMessage(SummaryKindRange, "d")); got != SummaryKindRange {
		t.Fatalf("range writer kind = %q", got)
	}
	if got := explicitSummaryKind(formatSummaryMessage("", "legacy-shape digest")); got != "" {
		t.Fatalf("empty kind must stay kind-less (存量兼容形态), got %q", got)
	}
	// isCompactionSummary 前缀匹配不受 kind 行影响。
	if !isCompactionSummary(formatSummaryMessage(SummaryKindRange, "note")) {
		t.Fatal("kind line must not break the prefix match")
	}
	// buildVisibleCompressionProjection：fold 区起点=system 前缀 → full；
	// mid-view 区（保头原文在前）→ range。
	visible := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("older raw"),
		userTurn("anchor turn"),
		assistantTurn("reply"),
	}
	fullPlan := visibleCompressionPlan{foldMask: make([]bool, len(visible)), firstFold: 1}
	for i := 1; i < len(visible); i++ {
		fullPlan.foldMask[i] = true
	}
	out, _ := buildVisibleCompressionProjection(visible, fullPlan, "digest", -1)
	if got := explicitSummaryKind(out[1]); got != SummaryKindFull {
		t.Fatalf("head-anchored fold must label full, got %q", got)
	}
	midPlan := visibleCompressionPlan{foldMask: make([]bool, len(visible)), firstFold: 2}
	midPlan.foldMask[2], midPlan.foldMask[3] = true, true
	midOut, _ := buildVisibleCompressionProjection(visible, midPlan, "digest", -1)
	if got := explicitSummaryKind(midOut[2]); got != SummaryKindRange {
		t.Fatalf("mid-view fold (retained raw in front) must label range, got %q", got)
	}
}
