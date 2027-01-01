// tl2366 投影预防①：前插与改写后校验摘要覆盖，冷启优先从主记录可信恢复。
//
// 故障（诊断 20261219 §4.5）：graft 前插 K 条后主记录 covered 声明仍指旧坐标
// ——侧车缺失/换模型时 canonical 恢复吞前插块+重放旧段+假绿校验。
// 修法：graft 事务内平移 covered 声明 N→N+K 并累计写前插声明行，恢复侧放回
// 前插原文；历史样本（无声明行）走事件日志痕迹门拒绝。四组冷启动各验：前插
// 两条按序一次、旧段不重放、摘要不重复、活尾部按序。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/store"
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
// （迁移没有累加、重复冷启结果一致）。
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
func TestTl2366ReanchorFullWrapperRoundTrip(t *testing.T) {
	m := formatSummaryMessageCovered(SummaryKindFull, "digest of E1..E5", 6)
	re, ok := reanchorSummaryWrapperContent(m, 2)
	if !ok {
		t.Fatal("full wrapper with coverage must re-anchor")
	}
	if got := summaryCoveredOf(re); got != 8 {
		t.Fatalf("covered after re-anchor = %d, want 8 (6+2)", got)
	}
	if got := summaryPrependedOf(re); got != 2 {
		t.Fatalf("prepended after re-anchor = %d, want 2", got)
	}
	if got := unwrapSummaryText(re); got != "digest of E1..E5" {
		t.Fatalf("digest text must survive re-anchor byte-for-byte, got %q", got)
	}
	if summaryContentHash(unwrapSummaryText(re)) != summaryContentHash("digest of E1..E5") {
		t.Fatal("SummaryHash input must not drift across re-anchor")
	}
	// 累计：再前插 3 条 → covered 11、声明 5。
	re2, ok := reanchorSummaryWrapperContent(re, 3)
	if !ok {
		t.Fatal("second prepend must re-anchor again")
	}
	if got := summaryCoveredOf(re2); got != 11 {
		t.Fatalf("covered after second re-anchor = %d, want 11 (8+3)", got)
	}
	if got := summaryPrependedOf(re2); got != 5 {
		t.Fatalf("prepended after second re-anchor = %d, want 5 (2+3 累计)", got)
	}
}

// 重锚往返②：range wrapper 平移 covered 但不带前插声明（声明只属于 full
// anchor）；legacy（无 covered 行）wrapper 不动；摘要正文引用标记字面量不得
// 被读成声明。
func TestTl2366ReanchorRangeAndLegacyWrapper(t *testing.T) {
	rangeWrap := formatSummaryMessageCovered(SummaryKindRange, "range note", 4)
	re, ok := reanchorSummaryWrapperContent(rangeWrap, 2)
	if !ok {
		t.Fatal("range wrapper with coverage must shift its coverage")
	}
	if got := summaryCoveredOf(re); got != 6 {
		t.Fatalf("range covered after re-anchor = %d, want 6", got)
	}
	if got := summaryPrependedOf(re); got != 0 {
		t.Fatalf("range wrapper must not carry a prepend declaration, got %d", got)
	}
	legacy := formatSummaryMessage(SummaryKindFull, "legacy digest")
	re, ok = reanchorSummaryWrapperContent(legacy, 2)
	if ok {
		t.Fatal("legacy wrapper without coverage must stay untouched")
	}
	if re.Content != legacy.Content {
		t.Fatal("legacy wrapper content must remain byte-identical")
	}
	quoted := formatSummaryMessageCovered(SummaryKindFull,
		"the digest quotes "+summaryPrependedLine(99)+" in prose", 6)
	re, ok = reanchorSummaryWrapperContent(quoted, 2)
	if !ok {
		t.Fatal("quoted marker must not block re-anchoring")
	}
	if got := summaryPrependedOf(re); got != 2 {
		t.Fatalf("digest-quoted marker must not override the declaration: got %d, want 2", got)
	}
}

// 反例（破坏即红）：伪造过大的前插声明（前插块越过平移后的代表区终点）→
// canonical 恢复拒绝候选（fail-closed），不产出错位视图。
func TestTl2366PrependDeclarationOverrunRefused(t *testing.T) {
	// covered 平移后伪造声明 99：sysCount=1，1+99 > covered → 自洽性破坏。
	// 字符串手术直接替换声明行的值（模拟外部篡改/写入方 bug）。
	base := formatSummaryMessageCovered(SummaryKindFull, "digest", 8)
	shifted, ok := reanchorSummaryWrapperContent(base, 1)
	if !ok {
		t.Fatal("fixture wrapper must re-anchor")
	}
	tampered := shifted
	tampered.Content = strings.Replace(shifted.Content,
		summaryPrependedLine(1), summaryPrependedLine(99), 1)
	if got := summaryPrependedOf(tampered); got != 99 {
		t.Fatalf("fixture must carry the tampered declaration, got %d", got)
	}
	canonical := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		userTurn("A"), assistantTurn("B"),
		userTurn("m1"), assistantTurn("m2"),
		userTurn("m3"), assistantTurn("m4"),
		tampered,
		userTurn("live tail"),
	}
	a := New(nil, tool.NewRegistry(), &Session{Messages: append([]provider.Message(nil), canonical...)}, Options{}, event.Discard)
	if _, ok := a.recoverCanonicalSummaryProjection(canonical); ok {
		t.Fatal("prepend declaration overrunning its coverage must refuse (fail-closed)")
	}
}

// 反例（历史样本门）：本修复之前发生的 graft（事件日志留痕、主记录无声明
// 行）→ canonical 恢复拒绝候选，不产出吞前插块+重放旧段的假绿视图。
func TestTl2366PreTl2366GraftSampleRefused(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedTl2366FoldedMain(t, dir, "topic")
	// 手工构造「修复前 graft 过」的主记录形态：消息层前插 A/B（graft 的
	// 结果），covered 声明保持 graft 前旧值、无前插声明行（tl2366 之前的
	// 写口不会写）——完全同构于历史数据。行层直写绕过 Session 版本检查。
	msgs := loadSnapshot(t, mainPath)
	inserted := []provider.Message{
		userTurn("A prepended original"),
		assistantTurn("B prepended original"),
	}
	rewritten := append(append([]provider.Message(nil), msgs[:1]...), inserted...)
	rewritten = append(rewritten, msgs[1:]...)
	lines := make([]string, 0, len(rewritten))
	for _, m := range rewritten {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal message: %v", err)
		}
		lines = append(lines, string(b))
	}
	if err := os.WriteFile(mainPath, joinTranscriptLines(lines), 0o600); err != nil {
		t.Fatalf("rewrite main: %v", err)
	}
	// 事件日志写入前插族 replace 记录（graft 事务本就折叠出的痕迹）。
	tracePath := store.SessionEventLog(mainPath)
	rec := sessionEventRecord{
		SchemaVersion: sessionEventSchemaVersion,
		Type:          sessionEventTypeReplace,
		Reason:        "external-prefix-graft",
		CreatedAt:     time.Now().UTC(),
	}
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	if err := os.WriteFile(tracePath, append(b, '\n'), 0o600); err != nil {
		t.Fatalf("write event trace: %v", err)
	}
	if !sessionHasPrependGraftTrace(mainPath) {
		t.Fatal("trace probe must find the graft replace record")
	}
	a := reopenProjectionAgent(t, mainPath)
	snap := a.ContextMaintenanceSnapshot()
	if snap.ProjectionValid && snap.CheckpointState == "restored" {
		// 历史样本必须拒绝 canonical 候选；恢复失败走 kick/尾部视图，
		// 不允许假绿投影重新入场。
		t.Fatalf("pre-tl2366 sample must be refused, got valid projection (checkpoint=%q)", snap.CheckpointState)
	}
}

// 对照：从未前插的会话（无事件痕迹+无声明行）→ canonical 恢复照常工作
// （删侧车自愈现状路径不得被历史样本门误伤）。
func TestTl2366PurePrependFreeSessionStillRecovers(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedTl2366FoldedMain(t, dir, "topic")
	a := reopenProjectionAgent(t, mainPath)
	snap := a.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid {
		t.Fatalf("prepend-free session must keep the canonical recovery lane, checkpoint=%q", snap.CheckpointState)
	}
	wantSequence(t, visibleMarkersOf(a.modelVisibleMessages()),
		"SYS", "SUM", "F", "G")
}

// 多次前插：两次 graft 声明累计（2+2=4），恢复视图前插块=4 条且旧段不重放。
func TestTl2366MultiplePrependsAccumulate(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedTl2366FoldedMain(t, dir, "topic")
	backup1 := seedTl2366Backup(t, dir, "topic")
	if _, err := GraftSessionExternalPrefix(mainPath, backup1); err != nil {
		t.Fatalf("graft 1: %v", err)
	}
	// 第二份备份：再往头上叠两条（C/D + 原 A/B 前缀），与合并后主线共享
	// A/B 及其后全部 → gap=[C,D]。
	backupDir := filepath.Join(dir, "topic.second-20261221T000000")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	backup2 := filepath.Join(backupDir, "topic.jsonl")
	b := NewSession("sys")
	b.Add(userTurn("C second prepend"))
	b.Add(assistantTurn("D second prepend"))
	msgs := loadSnapshot(t, mainPath)
	for _, m := range msgs[1:] { // 去掉 sys 前导后整链共享
		b.Add(m)
	}
	if err := b.Save(backup2); err != nil {
		t.Fatalf("save backup2: %v", err)
	}
	report, err := GraftSessionExternalPrefix(mainPath, backup2)
	if err != nil {
		t.Fatalf("graft 2: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("second graft = %d, want 2", report.Grafted)
	}
	a := reopenProjectionAgent(t, mainPath)
	snap := a.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid {
		t.Fatalf("twice-prepended session must recover, checkpoint=%q", snap.CheckpointState)
	}
	wantSequence(t, visibleMarkersOf(a.modelVisibleMessages()),
		"SYS", "C", "D", "A", "B", "SUM", "F", "G")
}

// 任务书固定链路的链路级验收。

// 固定链路 CompactNow → Save → GraftSessionExternalPrefix → LoadSession →
// Resume → Run：首要验收对象=下次真实请求。真 Agent+假模型走完整压缩安装，
// graft 前插后重开并 Run 一轮，断言模拟服务实际收到的消息序列：前插两条和
// 活尾部按序各一次、旧段不重复、摘要不重复。
func TestTl2366EndToEndChainNextRequestKeepsGraftedOriginals(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "session.jsonl")

	prov1 := &fakeProvider{reply: "digest of the folded history"}
	s := NewSession("sys")
	for i := 1; i <= 7; i++ {
		s.Add(userTurn(fmt.Sprintf("m%d original history", i) + strings.Repeat(" detail", 300)))
	}
	a := New(prov1, tool.NewRegistry(), s, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: mainPath, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if err := s.Save(mainPath); err != nil {
		t.Fatalf("save main: %v", err)
	}

	// 备份=压缩前 fork：A/B 独有前缀 + 原始 7 条（无摘要）。
	backupDir := filepath.Join(dir, "session.pre-repair-20261221T080000")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(backupDir, "session.jsonl")
	b := NewSession("sys")
	b.Add(userTurn("A prepended original"))
	b.Add(assistantTurn("B prepended original"))
	for i := 1; i <= 7; i++ {
		b.Add(userTurn(fmt.Sprintf("m%d original history", i) + strings.Repeat(" detail", 300)))
	}
	if err := b.Save(backupPath); err != nil {
		t.Fatalf("save backup: %v", err)
	}
	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("graft: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("grafted = %d, want 2", report.Grafted)
	}

	// 重开（换模型形态：lineage key 变化）→ Run 一轮，检查假模型实际收到什么。
	loaded, err := LoadSession(mainPath)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	prov2 := &fakeProvider{reply: "ack"}
	reopened := New(prov2, tool.NewRegistry(), loaded, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: mainPath, WorkspaceID: "workspace", ModelRef: "provider/model-b",
	}, event.Discard)
	if err := reopened.Run(context.Background(), "check the recovered view"); err != nil {
		t.Fatalf("Run after reopen: %v", err)
	}

	counts := map[string]int{}
	for _, m := range prov2.got {
		switch {
		case strings.Contains(m.Content, "A prepended original"):
			counts["A"]++
		case strings.Contains(m.Content, "B prepended original"):
			counts["B"]++
		case isCompactionSummary(m):
			counts["SUM"]++
		case strings.Contains(m.Content, "original history"):
			if i, err := strconv.Atoi(strings.TrimPrefix(strings.Fields(m.Content)[0], "m")); err == nil && i >= 6 {
				counts["kept"]++
			} else {
				counts[strings.Fields(m.Content)[0]]++
			}
		case strings.Contains(m.Content, "check the recovered view"):
			counts["NEW"]++
		}
	}
	if counts["A"] != 1 || counts["B"] != 1 {
		t.Fatalf("next real request must carry each grafted message exactly once: A=%d B=%d", counts["A"], counts["B"])
	}
	if counts["SUM"] != 1 {
		t.Fatalf("next real request must carry exactly one summary, got %d", counts["SUM"])
	}
	if counts["NEW"] != 1 {
		t.Fatalf("next real request must carry the new turn once, got %d", counts["NEW"])
	}
	for i := 1; i <= 5; i++ {
		if counts[fmt.Sprintf("m%d", i)] != 0 {
			t.Fatalf("already-covered m%d must not replay into the next request, got %d", i, counts[fmt.Sprintf("m%d", i)])
		}
	}
	// RecentKeep=2 在 7 连续 user 夹具下 covered=7（m1..m6 被摘要覆盖），活尾
	// 只有 m7 一条——恢复视图把活的 kept 尾精确送一次。
	if counts["kept"] != 1 {
		t.Fatalf("live kept tail must ride exactly once, got %d; full counts=%v", counts["kept"], counts)
	}
}

// 340 万 token 验收场景，全尺寸夹具。

// 场景：约 340 万 token 原文、可信摘要覆盖约 310 万、摘要约 2 万、未覆盖约
// 30 万、窗口 100 万。graft 前插两条后侧车缺失冷启：自动恢复不发摘要请求、
// 不运行本地精简、不裁剪（计入开销仍在安全线内）。
func TestTl2366LargeScaleRecoveryStaysWithinSafetyLine(t *testing.T) {
	const window = 1_000_000
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "big.jsonl")

	// 原文：62 条大消息 ≈3.1M（覆盖区）+ 6 条 ≈0.3M（活尾）≈3.4M；
	// 摘要文本 ≈2 万 token；前插 2 条 ≈0.1M。
	s := NewSession("sys")
	for i := 0; i < 62; i++ {
		s.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("rxbig%03d ", i) + strings.Repeat("word ", 40000)})
	}
	summaryText := strings.Repeat("digest line with lots of detail ", 2200) // ≈80KB ≈2 万 token
	s.Add(formatSummaryMessageCovered(SummaryKindFull, summaryText, 63))    // sys+62
	for i := 62; i < 68; i++ {
		s.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("rxbig%03d ", i) + strings.Repeat("word ", 40000)})
	}
	if err := s.Save(mainPath); err != nil {
		t.Fatalf("save big main: %v", err)
	}

	// 备份=前插 2 条大消息 + 主线全部原文（无摘要）。
	backupDir := filepath.Join(dir, "big.pre-repair-20261221T080000")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(backupDir, "big.jsonl")
	b := NewSession("sys")
	b.Add(provider.Message{Role: provider.RoleUser, Content: "rxprependA " + strings.Repeat("word ", 40000)})
	b.Add(provider.Message{Role: provider.RoleUser, Content: "rxprependB " + strings.Repeat("word ", 40000)})
	msgs := loadSnapshot(t, mainPath)
	for _, m := range msgs[1:] {
		if isCompactionSummary(m) {
			continue // 备份是压缩前形态，不含摘要
		}
		b.Add(m)
	}
	if err := b.Save(backupPath); err != nil {
		t.Fatalf("save big backup: %v", err)
	}

	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("graft: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("grafted = %d, want 2", report.Grafted)
	}

	prov := &fakeProvider{reply: "should never be called"}
	reopened := New(prov, tool.NewRegistry(), func() *Session {
		loaded, err := LoadSession(mainPath)
		if err != nil {
			t.Fatalf("LoadSession: %v", err)
		}
		return loaded
	}(), Options{
		SessionPath: mainPath, WorkspaceID: "workspace", ModelRef: "provider/model",
	}, event.Discard)
	snap := reopened.ContextMaintenanceSnapshot()
	if !snap.ProjectionValid {
		t.Fatalf("large-scale canonical recovery must serve a valid projection, checkpoint=%q", snap.CheckpointState)
	}
	if snap.CheckpointState != "restored" {
		t.Fatalf("checkpoint after large-scale recovery = %q, want restored", snap.CheckpointState)
	}
	if snap.ProjectedTokens >= window {
		t.Fatalf("projected view = %d tokens, must stay inside the %d window after recovery (安全线内自动恢复)",
			snap.ProjectedTokens, window)
	}
	// 自动恢复不发摘要请求：重开路径零 LLM（fake 模型从未被调用）。
	if len(prov.got) != 0 {
		t.Fatalf("recovery must not issue any summary request, provider saw %d messages", len(prov.got))
	}
	// 不裁剪：恢复回执是 canonical 恢复（summary/重新拼装），不是 truncate。
	if st := reopened.sess.compactionState; st.LastReceipt != nil && st.LastReceipt.Action == "truncate" {
		t.Fatal("recovery must not fall back to truncation")
	}
	// 旧内容不整批送压：视图里被覆盖原文（rxbig000..061）不重现，前插与活尾保留。
	visible := reopened.modelVisibleMessages()
	coveredReplay, graftedSeen, tailSeen := 0, 0, 0
	for _, m := range visible {
		if isCompactionSummary(m) {
			continue
		}
		text := m.Content
		switch {
		case strings.HasPrefix(text, "rxprepend"):
			graftedSeen++
		case strings.HasPrefix(text, "rxbig"):
			if n, err := strconv.Atoi(strings.TrimPrefix(strings.Fields(text)[0], "rxbig")); err == nil {
				if n >= 62 {
					tailSeen++
				} else {
					coveredReplay++
				}
			}
		}
	}
	if coveredReplay != 0 {
		t.Fatalf("covered originals must not replay into the recovered view, saw %d", coveredReplay)
	}
	if graftedSeen != 2 || tailSeen == 0 {
		t.Fatalf("grafted originals = %d (want 2), live tail markers = %d (want >0)", graftedSeen, tailSeen)
	}
	t.Logf("TL2366SCALE projected=%d window=%d grafted=2 tail_markers=%d", snap.ProjectedTokens, window, tailSeen)
}
