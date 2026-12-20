// tl2366 投影预防①：前插与改写后校验摘要覆盖，冷启优先从主记录可信恢复。
//
// 故障（诊断 20261219 §4.5）：graft 前插 K 条后主记录 covered 声明仍指旧坐标
// ——侧车缺失/换模型时 canonical 恢复吞前插块+重放旧段+假绿校验。
// 修法：graft 事务内平移 covered 声明 N→N+K 并累计写前插声明行，恢复侧放回
// 前插原文；历史样本（无声明行）走事件日志痕迹门拒绝。四组冷启动各验：前插
// 两条按序一次、旧段不重放、摘要不重复、活尾部按序。
package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// seedTl2366FoldedMain 落一条与真实 CompactNow 时序同构的主线：压缩发生在
// 5 条对话之后（全量摘要覆盖 sys+E1..E5，covered=6，写入时点 anchorIdx ==
// covered 恒等），随后正常对话追加 F/G（活尾）。主记录消息序：
//
//	sys(0) E1(1) E2(2) E3(3) E4(4) E5(5) summary(6) F(7) G(8)
func seedTl2366FoldedMain(t *testing.T, dir, name string) string {
	t.Helper()
	mainPath := filepath.Join(dir, name+".jsonl")
	s := NewSession("sys")
	for i := 1; i <= 5; i++ {
		if i%2 == 1 {
			s.Add(userTurn(fmt.Sprintf("E%d folded history", i)))
		} else {
			s.Add(assistantTurn(fmt.Sprintf("E%d folded history", i)))
		}
	}
	// appendCompactionSummaryLocked 同构：covered = append 前 canonical 全长
	// = 6（sys+E1..E5），摘要 append 后 anchorIdx == covered 恒等。
	s.Add(formatSummaryMessageCovered(SummaryKindFull, "digest of E1..E5", 6))
	s.Add(userTurn("F new question"))
	s.Add(assistantTurn("G new answer"))
	if err := s.Save(mainPath); err != nil {
		t.Fatalf("save main: %v", err)
	}
	return mainPath
}

// seedTl2366Backup 落一份「修复前副本」：压缩前 fork 的完整历史 A/B + E1..E5
// + F/G（无摘要）。副本独有前缀 [A,B]，与主线共享 E1..E5/F/G → graft gap=[A,B]。
func seedTl2366Backup(t *testing.T, dir, name string) string {
	t.Helper()
	backupDir := filepath.Join(dir, name+".pre-repair-20261220T120000")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(backupDir, name+".jsonl")
	b := NewSession("sys")
	b.Add(userTurn("A prepended original"))
	b.Add(assistantTurn("B prepended original"))
	for i := 1; i <= 5; i++ {
		if i%2 == 1 {
			b.Add(userTurn(fmt.Sprintf("E%d folded history", i)))
		} else {
			b.Add(assistantTurn(fmt.Sprintf("E%d folded history", i)))
		}
	}
	b.Add(userTurn("F new question"))
	b.Add(assistantTurn("G new answer"))
	if err := b.Save(backupPath); err != nil {
		t.Fatalf("save backup: %v", err)
	}
	return backupPath
}

// seedTl2366Sidecar 写一份与主线 covered 声明同构的 sealed 侧车（tl2106 测试
// 同款）：covered=6，投影体 = sys + 摘要，语料与 pinned 锚齐全。
func seedTl2366Sidecar(t *testing.T, mainPath string) CompactionState {
	t.Helper()
	msgs := loadSnapshot(t, mainPath)
	const covered = 6
	body := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		formatSummaryMessageCovered(SummaryKindFull, "digest of E1..E5", 6),
	}
	state := CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		TranscriptVersion: 0,
		PromptCacheKey:    promptCacheKey("workspace", BranchID(mainPath), "provider/model"),
		Projection: ContextProjection{
			Messages:             body,
			ProjectionVersion:    1,
			CoveredCount:         covered,
			CoveredPrefixHash:    coveredPrefixHash(msgs, covered),
			CoveredMessageHashes: coveredMessageFingerprints(msgs, covered),
			PinnedContextHash:    pinnedContextCoverageHash(msgs, covered),
			SummaryHash:          summaryContentHash("digest of E1..E5"),
		},
	}
	if err := SaveCompactionState(mainPath, state); err != nil {
		t.Fatalf("save sidecar: %v", err)
	}
	return state
}

// visibleMarkersOf 提取可见视图的标记序列（sys→SYS、E1..E5→Ei、A/B、F/G、摘要→SUM）。
func visibleMarkersOf(msgs []provider.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if isCompactionSummary(m) {
			out = append(out, "SUM")
			continue
		}
		text := UserMessageText(m)
		if text == "" && m.Role == provider.RoleAssistant {
			text = m.Content
		}
		if m.Role == provider.RoleSystem {
			out = append(out, "SYS")
			continue
		}
		switch {
		case strings.HasPrefix(text, "A prepended"):
			out = append(out, "A")
		case strings.HasPrefix(text, "B prepended"):
			out = append(out, "B")
		case strings.HasPrefix(text, "C second prepend"):
			out = append(out, "C")
		case strings.HasPrefix(text, "D second prepend"):
			out = append(out, "D")
		case strings.HasPrefix(text, "E") && strings.Contains(text, "folded history"):
			out = append(out, strings.Fields(text)[0])
		case strings.HasPrefix(text, "F new"):
			out = append(out, "F")
		case strings.HasPrefix(text, "G new"):
			out = append(out, "G")
		default:
			out = append(out, "?"+text)
		}
	}
	return out
}

func wantSequence(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("visible view = [%s], want [%s]（前插原文/旧段不重放/摘要/活尾的序都必须恰好一致）",
			strings.Join(got, ","), strings.Join(want, ","))
	}
}

// 组1 对照钉：同模型且侧车存在 → tl2106 corpus 迁移道保住投影，前插原文进
// 视图（现状已通，本件不得回退）。
func TestTl2366SidecarPresentGraftMigrationServesGraftedOriginals(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedTl2366FoldedMain(t, dir, "topic")
	seedTl2366Sidecar(t, mainPath)
	backupPath := seedTl2366Backup(t, dir, "topic")

	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("graft: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("grafted = %d, want 2 (A/B 独有前缀)", report.Grafted)
	}

	a := reopenProjectionAgent(t, mainPath)
	snap := a.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid {
		t.Fatalf("sidecar-present group must keep serving the projection (tl2106 道不得回退), checkpoint=%q", snap.CheckpointState)
	}
	wantSequence(t, visibleMarkersOf(a.modelVisibleMessages()),
		"SYS", "A", "B", "SUM", "F", "G")
}

// 组3 反例（破坏即红，先让旧实现失败）：同模型且侧车缺失 → canonical 恢复。
// 旧实现按旧 covered=6 拼接：前插 A/B 被吞（两条都缺）、E4/E5 重放旧段、
// 再对当前 canonical 全量算新哈希（假绿）。
func TestTl2366CanonicalRecoveryKeepsGraftedOriginalsWhenSidecarMissing(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedTl2366FoldedMain(t, dir, "topic")
	backupPath := seedTl2366Backup(t, dir, "topic")

	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("graft: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("grafted = %d, want 2", report.Grafted)
	}

	a := reopenProjectionAgent(t, mainPath)
	snap := a.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid {
		t.Fatalf("canonical recovery must serve a valid projection, checkpoint=%q", snap.CheckpointState)
	}
	wantSequence(t, visibleMarkersOf(a.modelVisibleMessages()),
		"SYS", "A", "B", "SUM", "F", "G")
}

// 组4 反例：先让侧车迁移成功一次（republish），再删侧车 → canonical 恢复。
// 主记录 covered 声明从未被 graft 更新，差值推导必须与第一次恢复同构
//（迁移没有累加、重复冷启结果一致）。
func TestTl2366CanonicalRecoveryAfterMigrationThenSidecarLoss(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedTl2366FoldedMain(t, dir, "topic")
	seedTl2366Sidecar(t, mainPath)
	backupPath := seedTl2366Backup(t, dir, "topic")

	if _, err := GraftSessionExternalPrefix(mainPath, backupPath); err != nil {
		t.Fatalf("graft: %v", err)
	}
	first := reopenProjectionAgent(t, mainPath)
	wantSequence(t, visibleMarkersOf(first.modelVisibleMessages()),
		"SYS", "A", "B", "SUM", "F", "G")

	// 删侧车：迁移成功后再无侧车（诊断组4）。
	if err := RemoveCompactionState(mainPath); err != nil {
		t.Fatalf("remove sidecar: %v", err)
	}
	second := reopenProjectionAgent(t, mainPath)
	snap := second.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid {
		t.Fatalf("post-loss canonical recovery must serve a valid projection, checkpoint=%q", snap.CheckpointState)
	}
	wantSequence(t, visibleMarkersOf(second.modelVisibleMessages()),
		"SYS", "A", "B", "SUM", "F", "G")
}

// 组2 反例：侧车在但换模型（lineage key 变化）→ 投影不得静默丢失前插关系，
// 恢复视图同样必须保留前插原文。
func TestTl2366ModelSwitchRecoveryKeepsGraftedOriginals(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedTl2366FoldedMain(t, dir, "topic")
	seedTl2366Sidecar(t, mainPath)
	backupPath := seedTl2366Backup(t, dir, "topic")

	if _, err := GraftSessionExternalPrefix(mainPath, backupPath); err != nil {
		t.Fatalf("graft: %v", err)
	}
	// 换模型重开：ModelRef 变化 → lineage key 失配。
	loaded, err := LoadSession(mainPath)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	a := New(nil, tool.NewRegistry(), loaded, Options{
		SessionPath: mainPath,
		WorkspaceID: "workspace",
		ModelRef:    "provider/model-b",
	}, event.Discard)
	wantSequence(t, visibleMarkersOf(a.modelVisibleMessages()),
		"SYS", "A", "B", "SUM", "F", "G")
}

// 重锚往返①：full wrapper covered 平移 N→N+K、声明累计 P→P+K、声明行落在
// 元数据区（kind/covered 之后、lead 之前）。
