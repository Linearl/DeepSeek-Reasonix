package agent

import (
	"errors"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2126 — stale 快照口径（Q3 核心）：压缩对账面（commitSummaryProjection 的
// CAS + explicitCompressionSnapshotCurrent）此前用裸 transcriptVersion +
// coveredPrefixHash 对账，把「memory/instruction refresh 重写 leading system
// 槽位」（SetLeadingSystemPromptWithReason，不在 tl1669 await 漏斗内）误判成
// 对话变更 → errCompressStaleContext → 分钟级分段压缩整轮白跑（包145 现场
// 20261209 06:33/06:34 两条 refresh 打炸 16 段）。
//
// 修法（用户拍板二选一的量级裁定=方案①）：投影校验面
// （projectionMatchesAfterSystemRefresh）与装配面（modelVisibleFromProjection
// 从 canonical 刷新 system 槽）早已确立「system 变更≠对话变更」语义；本件把
// 压缩对账面对齐到同一判据（prefixMatchesIgnoringLeadingSystems 单源核心），
// 而不是新造「压缩期间挂起刷新」的排队机制（跨包新并发面，违背减法优先）。
// 语义读法：refresh 照常立即生效（验收②），只是不再打死在飞的压缩 pass。

// tl2126Fixture 会话：1 条 system + 2 条对话消息（可折叠形态不必要——CAS 是
// 纯对账面，不跑摘要请求）。
func tl2126Fixture() *Session {
	return &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "base prompt v1"},
		{Role: provider.RoleUser, Content: "old request one"},
		{Role: provider.RoleAssistant, Content: "old answer one"},
		{Role: provider.RoleUser, Content: "live request"},
	}}
}

// tl2126CommitFrozen 用快照 comparands 构造一次 CAS 安装（压缩 pass 终点的
// commitSummaryProjection 形态）：canonical/version 在 pass 开始时冻结，
// commit 在 pass 结束时核对 live。
func tl2126CommitFrozen(a *Agent, snapCanonical []provider.Message, snapVersion uint64) error {
	projected := append([]provider.Message(nil), snapCanonical[0:1]...)
	projected = append(projected, formatSummaryMessage(SummaryKindFull, "digest"))
	a.sess.compactionMu.Lock()
	projectionVersion := a.sess.compactionState.Projection.ProjectionVersion
	generation := a.sess.compactionState.Generation
	a.sess.compactionMu.Unlock()
	_, err := a.commitSummaryProjection(summaryProjectionCommit{
		canonical:         append([]provider.Message(nil), snapCanonical...),
		projected:         projected,
		fold:              snapCanonical[1:3],
		transcriptVersion: snapVersion, projectionVersion: projectionVersion,
		generation: generation, trigger: CompactionTriggerPressure, summary: "digest",
		inputHash: "ih", outputHash: "oh", sourceTokens: 100, projectionTokens: 40,
		covered: len(snapCanonical),
	})
	return err
}

// TestTl2126SystemOnlyRefreshDoesNotVoidCompactionCommit 是验收①的修后绿面：
// 压缩 pass 进行中 memory/instruction refresh 重写 leading system（现场
// 06:33/06:34 形态），pass 照常安装——不再整轮作废。
func TestTl2126SystemOnlyRefreshDoesNotVoidCompactionCommit(t *testing.T) {
	sess := tl2126Fixture()
	a := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	snapCanonical, snapVersion := a.sess.conversation.snapshotMessagesVersion()

	// 压缩窗口中间：refresh 重写 system 槽位（等长、仅 system 内容变）。
	if !a.sess.conversation.SetLeadingSystemPromptWithReason("base prompt v2 with refreshed memory", "compact_memory_refresh") {
		t.Fatal("fixture: the refresh write did not land")
	}

	if err := tl2126CommitFrozen(a, snapCanonical, snapVersion); err != nil {
		t.Fatalf("a system-only refresh voided the pass (%v) — the commit CAS still prices the leading system slot as conversation change", err)
	}
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if st.LastReceipt == nil || st.LastReceipt.Status != "applied" {
		t.Fatalf("receipt = %+v, want an applied fold", st.LastReceipt)
	}
}

// TestTl2126ConversationEditStillVoidsCommit 是 fail-closed 守护对偶：同一
// 写入形态落在对话槽位（内容改写 / append）仍然是 stale——豁免只认
// leading system 槽位，判据收紧面不许被一起放宽。
func TestTl2126ConversationEditStillVoidsCommit(t *testing.T) {
	sess := tl2126Fixture()
	a := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	snapCanonical, snapVersion := a.sess.conversation.snapshotMessagesVersion()

	// 形态A：对话消息内容改写（任何 rewrite/snip 形写入者的同构）。
	sess.mu.Lock()
	sess.Messages[1].Content = "old request one (edited by a rewrite)"
	sess.version++
	sess.mu.Unlock()
	if err := tl2126CommitFrozen(a, snapCanonical, snapVersion); !errors.Is(err, errCompressStaleContext) {
		t.Fatalf("a conversation-role edit must stay stale, got %v", err)
	}

	// 形态B：对话 append（长度变化，system 豁免不覆盖）。
	snapCanonical2, snapVersion2 := a.sess.conversation.snapshotMessagesVersion()
	a.sess.conversation.Add(provider.Message{Role: provider.RoleAssistant, Content: "a new round"})
	if err := tl2126CommitFrozen(a, snapCanonical2, snapVersion2); !errors.Is(err, errCompressStaleContext) {
		t.Fatalf("a conversation append must stay stale, got %v", err)
	}

	// 形态C：version 不变但对话内容变（防御形态——version 是快路径，判据仍须
	// 兜底）。恢复到快照态后只改对话槽、不 bump version。
	sess.mu.Lock()
	sess.Messages = append([]provider.Message(nil), snapCanonical...)
	sess.version = snapVersion2
	sess.mu.Unlock()
	sess.mu.Lock()
	sess.Messages[2].Content = "old answer one (tampered)"
	sess.mu.Unlock()
	if err := tl2126CommitFrozen(a, snapCanonical2, snapVersion2); !errors.Is(err, errCompressStaleContext) {
		t.Fatalf("a same-version conversation edit must stay stale, got %v", err)
	}
}

// TestTl2126ExplicitSnapshotToleratesSystemRefreshOnly 把同一口径钉到显式
// compress 工具道（snapshotExplicitCompression → compressVisibleRange 入口
// 判定）：refresh 后快照仍 current；对话任何变化仍 stale。
func TestTl2126ExplicitSnapshotToleratesSystemRefreshOnly(t *testing.T) {
	sess := tl2126Fixture()
	a := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	snap := a.snapshotExplicitCompression()

	if !a.explicitCompressionSnapshotCurrent(snap) {
		t.Fatal("fixture: a fresh snapshot must read current")
	}
	// refresh 落位：快照仍 current。
	if !a.sess.conversation.SetLeadingSystemPromptWithReason("base prompt v2", "compact_memory_refresh") {
		t.Fatal("fixture: the refresh write did not land")
	}
	if !a.explicitCompressionSnapshotCurrent(snap) {
		t.Fatal("a system-only refresh must not stale the explicit compression snapshot")
	}

	// 对话 append：stale。
	snap2 := a.snapshotExplicitCompression()
	a.sess.conversation.Add(provider.Message{Role: provider.RoleUser, Content: "another turn"})
	if a.explicitCompressionSnapshotCurrent(snap2) {
		t.Fatal("a conversation append must stale the explicit compression snapshot")
	}

	// 对话内容改写（等长）：stale。
	snap3 := a.snapshotExplicitCompression()
	sess.mu.Lock()
	sess.Messages[1].Content = "tampered request"
	sess.version++
	sess.mu.Unlock()
	if a.explicitCompressionSnapshotCurrent(snap3) {
		t.Fatal("a conversation-role edit must stale the explicit compression snapshot")
	}
}

// TestTl2126PrefixCoreTable 钉单源核心的判别面表：system 槽豁免的边界形态。
// projectionMatchesAfterSystemRefresh 与两个压缩对账点共用此核心——这张表就
// 是三处判官的共同真相源（破坏即红：回退任一处到裸 hash 对账，本表所钉的
// system-only 形态即从该判官处读 false）。
func TestTl2126PrefixCoreTable(t *testing.T) {
	sealed := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys v1"},
		{Role: provider.RoleUser, Content: "u1"},
		{Role: provider.RoleAssistant, Content: "a1"},
	}
	sealedHash := coveredPrefixHash(sealed, len(sealed))
	current := append([]provider.Message(nil), sealed...)
	current[0].Content = "sys v2"
	grown := append(append([]provider.Message(nil), current...), provider.Message{Role: provider.RoleUser, Content: "u2"})

	cases := []struct {
		name    string
		sealed  []provider.Message
		current []provider.Message
		n       int
		hash    string
		want    bool
	}{
		{"system-only rewrite matches", sealed, current, len(current), sealedHash, true},
		{"byte-identical matches", sealed, sealed, len(sealed), sealedHash, true},
		{"conversation edit fails closed", sealed, func() []provider.Message {
			c := append([]provider.Message(nil), sealed...)
			c[1].Content = "tampered"
			return c
		}(), len(sealed), sealedHash, false},
		// 对账全量（n = len(current)）：CAS/快照判定点的调用形态。多出的对话
		// 尾巴进哈希 → 失配 fail closed。
		{"length change fails closed", sealed, grown, len(grown), sealedHash, false},
		{"no system slot to substitute fails closed", sealed[1:], current, len(current), sealedHash, false},
		{"sealed counterpart not system fails closed", func() []provider.Message {
			c := append([]provider.Message(nil), sealed...)
			c[0].Role = provider.RoleUser
			return c
		}(), current, len(current), sealedHash, false},
		{"empty current fails closed", sealed, current, 0, sealedHash, false},
		{"n past current fails closed", sealed, current, len(current) + 1, sealedHash, false},
	}
	for _, tc := range cases {
		if got := prefixMatchesIgnoringLeadingSystems(tc.sealed, tc.current, tc.n, tc.hash); got != tc.want {
			t.Fatalf("%s: prefixMatchesIgnoringLeadingSystems = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestTl2126RefreshedPromptServesTheWire 是验收②的读数面：refresh 照常立即
// 生效——投影合法（豁免语义）且装配视图的 system 槽从 canonical 取新值
// （modelVisibleFromProjection 既有机制），刷新内容不迟到也不被旧投影盖回。
func TestTl2126RefreshedPromptServesTheWire(t *testing.T) {
	sess := tl2126Fixture()
	a := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	canonical, version := a.sess.conversation.snapshotMessagesVersion()

	// 一代投影体：旧 system + 摘要（封存在 refresh 之前）。
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{
		SchemaVersion: compactionStateSchemaCurrent, Generation: 1, TranscriptVersion: version,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "base prompt v1"},
				formatSummaryMessage(SummaryKindFull, "digest"),
			},
			CoveredCount:      len(canonical),
			CoveredPrefixHash: coveredPrefixHash(canonical, len(canonical)),
			ProjectionVersion: 1,
			SourceTokens:      100, ProjectionTokens: 30,
		},
	}
	a.sess.compactionMu.Unlock()

	// refresh 落位。
	if !a.sess.conversation.SetLeadingSystemPromptWithReason("base prompt v2 + memory", "compact_memory_refresh") {
		t.Fatal("fixture: the refresh write did not land")
	}

	// 装配读的是 live canonical（refresh 后的新 system）——服务路径的取数形态。
	liveCanonical, _ := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if !projectionValid(st, liveCanonical) {
		t.Fatal("a system-only refresh must not invalidate the projection body (validation lane)")
	}
	visible := modelVisibleFromProjection(st.Projection, liveCanonical)
	if len(visible) == 0 || visible[0].Role != provider.RoleSystem || visible[0].Content != "base prompt v2 + memory" {
		t.Fatalf("the wire view must serve the refreshed system prompt, got %+v", visible[:min(2, len(visible))])
	}
	// 摘要槽不受 refresh 影响。
	if !isCompactionSummary(visible[1]) {
		t.Fatalf("the summary slot must survive the refresh, got %+v", visible[1])
	}
}
