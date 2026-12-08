package agent

// tl2106：pre-repair 副本合并后投影失效回退全量的回归与破坏即红面。
//
// 现场（新17 20261208）：GraftSessionExternalPrefix 把被换下的前身链整链前接
// 到主线头部（system 前导之后），sealed 覆盖前缀哈希从此必失配 → 首载校验
// hash_mismatch → body 丢弃 → 全量重压缩（billed=全量 3.25M）。修法=消费侧
// 兼容迁移道 migrateGraftedPrependedPrefixHash：语料逐槽证明旧被覆盖史在新
// 转录中完好（只增不改契约），前插感知重锚。
//
// 四组合（恢复路径=失败模式⑤一等公民）：合并（本文件回归）、失配（破坏即红）、
// 重建（sidecar 缺失走既有 kick 路不受本道影响）、回退（失配时按既有语义回退
// 全量视图——对偶保证迁移道不救假配）。

import (
	"path/filepath"
	"testing"

	"reasonix/internal/provider"
)

// seedTl2106Main 落一个「折叠后」主线：sys 前导 + E/D（被覆盖史）+ F/G（活尾部）。
func seedTl2106Main(t *testing.T, dir, name string) ([]provider.Message, uint64) {
	t.Helper()
	s := NewSession("sys")
	s.Add(userTurn("E folded summary"))
	s.Add(assistantTurn("D kept"))
	s.Add(userTurn("F new question"))
	s.Add(assistantTurn("G new answer"))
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

// seedTl2106State 写一份与 summaryProjectionState 同构的 sealed sidecar：
// covered=3（sys+E+D 被摘要覆盖，F/G 从 canonical 活拼），语料与 pinned 锚齐全。
func seedTl2106State(t *testing.T, path string, msgs []provider.Message, version uint64) CompactionState {
	t.Helper()
	const covered = 3
	body := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "[compacted context]"},
	}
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
			SummaryHash:          summaryContentHash("[compacted context]"),
		},
	}
	if err := SaveCompactionState(path, state); err != nil {
		t.Fatalf("save sidecar: %v", err)
	}
	return state
}

// 回归（验收3+5）：tl2004 合并工具把 pre-repair 副本接回主线后，重开会话的
// 投影必须保持服务（不回退全量），且下一步压缩拿到投影视图而非全量 canonical。
func TestTl2106PreRepairMergeKeepsProjectionServing(t *testing.T) {
	dir := t.TempDir()
	msgs, version := seedTl2106Main(t, dir, "topic")
	mainPath := filepath.Join(dir, "topic.jsonl")
	seedTl2106State(t, mainPath, msgs, version)

	// 合并前 billed 读数（投影视图）。
	before := reopenProjectionAgent(t, mainPath)
	snapBefore := before.ContextMaintenanceSnapshot()
	if !snapBefore.ProjectionValid || snapBefore.CheckpointState != "restored" {
		t.Fatalf("baseline must serve the projection: valid=%v checkpoint=%q",
			snapBefore.ProjectionValid, snapBefore.CheckpointState)
	}

	// tl2004 合并工具：备份独有前缀 [A,B] 接回主线头部（turnsOf 按 user 起始
	// 分组，备份 turns=[[A,B],[C,D]]，"D kept" 共享轮锚定 → gap=[A,B]，与
	// TestGraftSessionExternalPrefixRecoversFoldedHistory 同一读数）。
	backupPath := seedBackupTranscript(t, dir, "topic")
	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("graft: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("grafted = %d, want 2 (备份独有前缀 A/B)", report.Grafted)
	}

	// 合并后重开（恢复路径）：投影必须 restored，billed 保持投影值不回退全量。
	after := reopenProjectionAgent(t, mainPath)
	snapAfter := after.ContextMaintenanceSnapshot()
	if !snapAfter.ProjectionValid {
		t.Fatalf("projection must keep serving after the merge (tl2106 投影失效未修复): checkpoint=%q projected=%d canonical=%d",
			snapAfter.CheckpointState, snapAfter.ProjectedTokens, snapAfter.CanonicalTokens)
	}
	if snapAfter.CheckpointState != "restored" {
		t.Fatalf("checkpoint state after merge = %q, want restored", snapAfter.CheckpointState)
	}
	if snapAfter.ProjectedTokens >= snapAfter.CanonicalTokens {
		t.Fatalf("billed after merge = %d, full canonical = %d — 投影失效回退全量",
			snapAfter.ProjectedTokens, snapAfter.CanonicalTokens)
	}
	visible := after.modelVisibleMessages()
	if len(visible) != 6 {
		t.Fatalf("visible after merge = %d messages, want 6 ([sys,A,B,summary,F,G] — 嫁接史可查且不落全量 7 条)", len(visible))
	}
	if got := UserMessageText(visible[1]); got != "A original" {
		t.Fatalf("first grafted turn = %q, want A original (旧史在前)", got)
	}
	// 合并→投影→压缩链路一次通（验收5）：下一步折叠的输入必须是投影视图
	// （旧摘要复用、只压新增段），不是全量 canonical。
	canonical, curVersion := after.sess.conversation.snapshotMessagesVersion()
	foldInput, onProjection := after.visibleInputForFold(after.sess.compactionState, canonical, curVersion)
	if !onProjection {
		t.Fatal("next fold must consume the projected view, not full canonical")
	}
	if len(foldInput) != 6 {
		t.Fatalf("fold input = %d messages, want the 6-message projected view", len(foldInput))
	}
	// 实测读数（交付报告用证）。
	t.Logf("tl2106 billed 读数：合并前（投影）=%d，合并后（迁移投影）=%d，全量 canonical=%d，视图条数 before=%d after=%d",
		snapBefore.ProjectedTokens, snapAfter.ProjectedTokens, snapAfter.CanonicalTokens,
		len(before.modelVisibleMessages()), len(visible))
}

// tl2004 血缘通道（整链前接 ForkIndex=0，incident 同通道）同形态回归。
func TestTl2106KinshipWholeChainPrependKeepsProjectionServing(t *testing.T) {
	dir := t.TempDir()
	msgs, version := seedTl2106Main(t, dir, "kin")
	mainPath := filepath.Join(dir, "kin.jsonl")
	seedTl2106State(t, mainPath, msgs, version)

	// 与主线零内容交点的 pre-repair 备份（同 stem、可解析 stamp）→ 血缘通道
	// 整链前接（内容重叠通道必 unrelated）。
	backupDir := filepath.Join(dir, "kin.pre-repair-20261110T010000")
	backupPath := filepath.Join(backupDir, "kin.jsonl")
	b := NewSession("sys")
	b.Add(userTurn("X displaced turn one"))
	b.Add(assistantTurn("Y displaced turn two"))
	if err := b.Save(backupPath); err != nil {
		t.Fatalf("save backup: %v", err)
	}

	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("kinship graft: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("grafted = %d, want 2 (整链前接)", report.Grafted)
	}

	after := reopenProjectionAgent(t, mainPath)
	snapAfter := after.ContextMaintenanceSnapshot()
	if !snapAfter.ProjectionValid || snapAfter.CheckpointState != "restored" {
		t.Fatalf("kinship-channel merge must keep the projection serving: valid=%v checkpoint=%q",
			snapAfter.ProjectionValid, snapAfter.CheckpointState)
	}
	if snapAfter.ProjectedTokens >= snapAfter.CanonicalTokens {
		t.Fatalf("billed after kinship merge = %d, full canonical = %d — 回退全量",
			snapAfter.ProjectedTokens, snapAfter.CanonicalTokens)
	}
	t.Logf("tl2106 血缘通道 billed 读数：合并后（迁移投影）=%d，全量 canonical=%d",
		snapAfter.ProjectedTokens, snapAfter.CanonicalTokens)
}

// 破坏即红对偶（验收4）：故意失配的 sidecar 必须被丢弃——语料被篡改一格时
// 对齐证明不可能成立，迁移道不得救活假配，回退全量的既有语义保持。
func TestTl2106TamperedCorpusIsNotRescuedByMigration(t *testing.T) {
	dir := t.TempDir()
	msgs, version := seedTl2106Main(t, dir, "sick")
	mainPath := filepath.Join(dir, "sick.jsonl")
	state := seedTl2106State(t, mainPath, msgs, version)

	// 篡改被覆盖语料的一个非 system 槽（E 或 D 的指纹）——伪造失配。
	state.Projection.CoveredMessageHashes[2] = "tampered-fingerprint"
	if err := SaveCompactionState(mainPath, state); err != nil {
		t.Fatalf("rewrite tampered sidecar: %v", err)
	}

	backupPath := seedBackupTranscript(t, dir, "sick")
	if _, err := GraftSessionExternalPrefix(mainPath, backupPath); err != nil {
		t.Fatalf("graft: %v", err)
	}

	after := reopenProjectionAgent(t, mainPath)
	snapAfter := after.ContextMaintenanceSnapshot()
	if snapAfter.ProjectionValid {
		t.Fatal("tampered corpus must not be rescued by the graft migration (破坏即红)")
	}
	// 回退组合：body 被丢弃后视图落全量 canonical（回退全量的既有语义保持）。
	if snapAfter.ProjectedTokens < snapAfter.CanonicalTokens {
		t.Fatalf("dropped body must fall back to the canonical view: projected=%d canonical=%d",
			snapAfter.ProjectedTokens, snapAfter.CanonicalTokens)
	}
}

// 重建组合：合并后 sidecar 缺失走既有 sidecar_missing 重建路，不受迁移道影响。
func TestTl2106MissingSidecarAfterMergeStillRebuilds(t *testing.T) {
	dir := t.TempDir()
	msgs, version := seedTl2106Main(t, dir, "rebuild")
	mainPath := filepath.Join(dir, "rebuild.jsonl")
	seedTl2106State(t, mainPath, msgs, version)

	backupPath := seedBackupTranscript(t, dir, "rebuild")
	if _, err := GraftSessionExternalPrefix(mainPath, backupPath); err != nil {
		t.Fatalf("graft: %v", err)
	}
	if err := RemoveCompactionState(mainPath); err != nil {
		t.Fatalf("remove sidecar: %v", err)
	}

	after := reopenProjectionAgent(t, mainPath)
	snapAfter := after.ContextMaintenanceSnapshot()
	if snapAfter.ProjectionValid {
		t.Fatal("missing sidecar must not serve a projection")
	}
	if snapAfter.ProjectedTokens < snapAfter.CanonicalTokens {
		t.Fatalf("missing sidecar view = %d, want the canonical-level fallback %d",
			snapAfter.ProjectedTokens, snapAfter.CanonicalTokens)
	}
}

// 迁移道门禁单元面（fail-closed 逐门）：成功形态自洽 + 各拒绝门拒绝。
func TestTl2106GraftedPrefixMigrationGates(t *testing.T) {
	old := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("u1"),
		assistantTurn("a1"),
		userTurn("u2"),
		assistantTurn("a2"),
	}
	const covered = 4 // sys+u1+a1+u2 covered; a2 tail
	summary := "[compacted context]"
	sealed := func() CompactionState {
		return CompactionState{
			SchemaVersion: compactionStateSchemaCurrent,
			Projection: ContextProjection{
				Messages: []provider.Message{
					{Role: provider.RoleSystem, Content: "sys"},
					{Role: provider.RoleUser, Content: summary},
				},
				ProjectionVersion:    1,
				CoveredCount:         covered,
				CoveredPrefixHash:    coveredPrefixHash(old, covered),
				CoveredMessageHashes: coveredMessageFingerprints(old, covered),
				PinnedContextHash:    pinnedContextCoverageHash(old, covered),
				SummaryHash:          summaryContentHash(summary),
			},
		}
	}
	graft := func(extra []provider.Message, editOld func([]provider.Message) []provider.Message) []provider.Message {
		merged := append(append([]provider.Message(nil), old[:1]...), extra...)
		rest := append([]provider.Message(nil), old[1:]...)
		if editOld != nil {
			rest = editOld(rest)
		}
		return append(merged, rest...)
	}

	// 成功形态：前插两条后迁移必须自洽（重锚后校验即绿，body 嫁接史在 sys 后）。
	merged := graft([]provider.Message{userTurn("x1"), assistantTurn("x2")}, nil)
	st := sealed()
	if !migrateGraftedPrependedPrefixHash(&st, merged) {
		t.Fatal("prepend shape must migrate")
	}
	if st.Projection.CoveredCount != 6 {
		t.Fatalf("migrated covered = %d, want 6", st.Projection.CoveredCount)
	}
	if st.Projection.CoveredPrefixHash != coveredPrefixHash(merged, 6) {
		t.Fatal("migrated hash must re-anchor to the merged prefix")
	}
	if st.Projection.PinnedContextHash != pinnedContextCoverageHash(merged, 6) {
		t.Fatal("migrated pinned hash must re-anchor to the merged prefix")
	}
	if !projectionContentValid(st, merged) {
		t.Fatal("migrated state must validate against the merged transcript")
	}
	if len(st.Projection.Messages) != 4 {
		t.Fatalf("body = %d messages, want 4 ([sys,x1,x2,summary] — 嫁接史不得被摘要吞掉)", len(st.Projection.Messages))
	}
	if st.Projection.Messages[1].Content != "x1" {
		t.Fatalf("body slot 1 = %q, want x1 (grafted after the system block)", st.Projection.Messages[1].Content)
	}

	// 无语料（legacy sidecar）：拒。
	noCorpus := sealed()
	noCorpus.Projection.CoveredMessageHashes = nil
	if migrateGraftedPrependedPrefixHash(&noCorpus, merged) {
		t.Fatal("legacy sidecar without the corpus must refuse")
	}

	// system 前导被改写：拒（graft 逐字节保留 system 行，异动=非 graft 形态）。
	sysEdit := append([]provider.Message(nil), merged...)
	sysEdit[0] = provider.Message{Role: provider.RoleSystem, Content: "rewritten preamble"}
	stSys := sealed()
	if migrateGraftedPrependedPrefixHash(&stSys, sysEdit) {
		t.Fatal("rewritten system preamble must refuse")
	}

	// 旧被覆盖史中段被改：拒（对齐全 run 失配——第三方改写不得合法化）。
	midEdit := graft([]provider.Message{userTurn("x1")}, func(rest []provider.Message) []provider.Message {
		rest[1] = assistantTurn("a1 EDITED")
		return rest
	})
	stMid := sealed()
	if migrateGraftedPrependedPrefixHash(&stMid, midEdit) {
		t.Fatal("mid-history rewrite must refuse")
	}

	// 无失配（current=原转录）：拒（非本道业务，状态自有归属）。
	stSame := sealed()
	if migrateGraftedPrependedPrefixHash(&stSame, old) {
		t.Fatal("unchanged transcript must refuse (no mismatch to migrate)")
	}
}
