package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2003（20261204 联网调研1 现场）：promote「备份+主线重建」把冷会话盘上真
// 身（243 条）换下、主线重建为分叉时的新对话链——重建链与备份无任何内容连
// 续性，版本管理合并扫描（内容连续性判据）判 unrelated、拼接判据（形态③b）
// 无 repairlog 锚 → 0 可合并死局。本文件钉修复的两条腿：
//  1. promote 事务落定即写修复记录锚（BackupDir 命中 = 备份是本主线被换下的
//     前身），合并扫描凭锚整链前接（≥1 可合并），拼接判据凭锚走折叠续接；
//  2. 对偶（破坏即红）：无锚 / 时间线不一致的备份保持 unrelated——无关链的
//     保护不放松。
// 附验收③回归：分叉（healed baseline + diverged）→ 副本 → promote 全链。

// tl2003SeedDisjointChain 种一条与前导 system 一起保存的短链（构造用，不动
// 真实会话文件）。name 缺省取 cold；同目录多种子时调用方给不同 name。
func tl2003SeedDisjointChain(t *testing.T, dir, system, firstUser string) string {
	t.Helper()
	return tl2003SeedNamedChain(t, dir, "20260608-082735-cold", system, firstUser)
}

func tl2003SeedNamedChain(t *testing.T, dir, name, system, firstUser string) string {
	t.Helper()
	path := filepath.Join(dir, name+".jsonl")
	if firstUser == "" {
		firstUser = "old question 1"
	}
	s := NewSession(system)
	s.Add(provider.Message{Role: provider.RoleUser, Content: firstUser})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "old answer 1"})
	s.Add(provider.Message{Role: provider.RoleUser, Content: "old question 2"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "old answer 2"})
	if err := s.Save(path); err != nil {
		t.Fatalf("seed chain: %v", err)
	}
	return path
}

// tl2003ForkDisjointRecoveryBranch 以「分叉时的新对话链」建副本（与主线无任
// 何共同历史——promote 重建后的主线形态）。
func tl2003ForkDisjointRecoveryBranch(t *testing.T, mainPath string) string {
	t.Helper()
	s := NewSession("sys-new")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "new day question"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "new day answer"})
	info, err := s.SaveRecoveryBranch(RecoveryBranchOptions{OriginalPath: mainPath})
	if err != nil {
		t.Fatalf("SaveRecoveryBranch: %v", err)
	}
	return info.Path
}

// tl2003BackupTranscript 返回备份目录内的主线转录副本路径。
func tl2003BackupTranscript(t *testing.T, backupDir string) string {
	t.Helper()
	stem := strings.TrimSuffix(filepath.Base(backupDir), "")
	idx := strings.LastIndex(filepath.Base(backupDir), store.SessionPreRepairBackupSuffix)
	if idx <= 0 {
		t.Fatalf("not a pre-repair backup dir: %s", backupDir)
	}
	stem = filepath.Base(backupDir)[:idx]
	transcript := filepath.Join(backupDir, stem+store.SessionTranscriptSuffix)
	if _, err := os.Stat(transcript); err != nil {
		t.Fatalf("backup transcript missing: %v", err)
	}
	return transcript
}

// TestTl2003PromoteAnchorScanMergesBackup 验收①主链：promote 落锚 →
// 合并扫描对无内容连续性的备份给出 ≥1 可合并（整链前接）→ graft 执行核把
// 旧史接回主线头部 → 拼接判据凭锚走折叠续接。同时覆盖验收③的复现链尾段
// （分叉副本 promote 回主线）。
func TestTl2003PromoteAnchorScanMergesBackup(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2003SeedDisjointChain(t, dir, "sys-old", "")
	recoveryPath := tl2003ForkDisjointRecoveryBranch(t, mainPath)

	archived, err := PromoteRecoveryBranchToMain(recoveryPath, mainPath)
	if err != nil {
		t.Fatalf("PromoteRecoveryBranchToMain: %v", err)
	}
	if archived == "" {
		t.Fatal("promotion archived nothing; the displaced chain has no backup")
	}

	// 锚1：promote 必须落修复记录锚（BackupDir 命中）。
	anchorAt, anchored := PreRepairRebuildAnchor(mainPath, archived)
	if !anchored {
		t.Fatal("promotion did not leave a repair-record anchor for its backup")
	}
	records, err := ListSessionRepairRecordsFor(mainPath)
	if err != nil || len(records) == 0 {
		t.Fatalf("repair log missing after promotion: %v", err)
	}
	found := false
	for _, rec := range records {
		if rec.BackupDir == archived {
			found = true
			if len(rec.Actions) == 0 || rec.Actions[0].Action != "promote_recovery_branch" {
				t.Fatalf("unexpected anchor action: %+v", rec.Actions)
			}
		}
	}
	if !found {
		t.Fatal("repair log has no record naming the promotion backup")
	}

	// 锚2：合并扫描对「重建主线 × 被换下备份」给出 mergeable（≥1 可合并）。
	backupTranscript := tl2003BackupTranscript(t, archived)
	plan := PlanGraftSessionExternalPrefix(mainPath, backupTranscript)
	if plan.Status != ExternalPrefixGraftMergeable {
		t.Fatalf("scan verdict = %s (%s), want mergeable", plan.Status, plan.ReasonDetail)
	}
	if plan.ForkIndex != 0 {
		t.Fatalf("anchored prepend ForkIndex = %d, want 0", plan.ForkIndex)
	}
	if plan.Grafted != 4 { // 备份 5 条 − 前导 system = 4
		t.Fatalf("Grafted = %d, want 4", plan.Grafted)
	}

	// 锚3：拼接判据凭同一锚走折叠续接（形态③b），两条恢复路径都活
	// （必须在 graft 落地前判——合并完成后备份被主线全覆盖，covered 是正确
	// 出口，不再是折叠续接形态）。
	splice, err := CheckPreRepairSplice(mainPath, backupTranscript, anchorAt)
	if err != nil {
		t.Fatalf("CheckPreRepairSplice: %v", err)
	}
	if !PreRepairSplicePlanSplicable(splice) || splice.Kind != PreRepairSpliceFoldContinuation {
		t.Fatalf("splice verdict = kind %q reason %q, want fold-continuation", splice.Kind, splice.Reason)
	}

	// 锚4：执行核真的把旧史接回主线头部（旧史在前、新史在后）。
	report, err := GraftSessionExternalPrefix(mainPath, backupTranscript)
	if err != nil {
		t.Fatalf("GraftSessionExternalPrefix: %v", err)
	}
	if report.Grafted != 4 {
		t.Fatalf("grafted = %d, want 4", report.Grafted)
	}
	merged := loadSnapshot(t, mainPath)
	if len(merged) != 7 { // sys-new + 4 旧史 + 2 新链
		t.Fatalf("merged messages = %d, want 7", len(merged))
	}
	if merged[0].Role != provider.RoleSystem || merged[0].Content != "sys-new" {
		t.Fatalf("identity preamble displaced: %+v", merged[0])
	}
	if merged[1].Content != "old question 1" || merged[4].Content != "old answer 2" {
		t.Fatalf("old history not prepended at the head: %+v", merged[1:5])
	}
	if merged[5].Content != "new day question" || merged[6].Content != "new day answer" {
		t.Fatalf("new chain not retained after the old history: %+v", merged[5:7])
	}
	for _, m := range merged {
		if m.Role == provider.RoleSystem && m.Content == "sys-old" {
			t.Fatal("backup system preamble must not duplicate into the merged chain")
		}
	}
}

// TestTl2003UnanchoredBackupStaysUnrelated 对偶：repairlog 登记与备份 stamp
// 对不上的备份必须保持 unrelated。tl2004 血缘通道落地后本测试的两段语义
// 分流（dec-62a9bc54fe02ecab：目录名 `<stem>.pre-repair-<ts>` 即血缘证明，
// 不依赖内容重合）：
//  1. 完全无登记的备份目录（同 stem + 合法 stamp）——tl2003 时判 unrelated
//     是因为当时只有「内容重合」一条判据；tl2004 血缘通道凭目录名血缘 +
//     内容级校验（消息 id 零冲突 + 衔接点时间线自洽，本构造两侧均无 id/
//     时间戳 → 校验通过）有意解锁为 mergeable（存量无锚备份的恢复死局正解）。
//     「无关链保护不放松」由验收④的对偶承担：非备份目录形态的异链保持
//     unrelated（见 TestTl2004NonBackupShapeUnrelatedStaysBlocked）。
//  2. repairlog 有本目录登记但锚判不成立（stamp 晚于登记时刻）——登记后
//     目录被换内容/伪造的篡改嫌疑形态，血缘通道 fail-closed 否决，保持
//     unrelated（本测试钉住的现场）。
func TestTl2003UnanchoredBackupStaysUnrelated(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2003SeedDisjointChain(t, dir, "sys-main", "")
	// 备份侧放一条与主线无交点的异链（promote 重建现场的内容形态：无任何
	// 共同消息）——同内容/共享头备份判 covered 是正确出口，不属本件形态。
	f := NewSession("sys-foreign")
	f.Add(provider.Message{Role: provider.RoleUser, Content: "foreign question"})
	f.Add(provider.Message{Role: provider.RoleAssistant, Content: "foreign answer"})
	foreignMsgs := f.Snapshot()

	// 不经 promote：手工构造一个无锚备份目录（模拟外部摆放/锚丢失现场）。
	backupDir := filepath.Join(dir, strings.TrimSuffix(filepath.Base(mainPath), ".jsonl")+store.SessionPreRepairBackupSuffix+"20261204T060000")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	digest, err := digestSessionMessages(foreignMsgs)
	if err != nil {
		t.Fatal(err)
	}
	foreignPath := filepath.Join(backupDir, strings.TrimSuffix(filepath.Base(mainPath), ".jsonl")+store.SessionTranscriptSuffix)
	if err := writeSessionMessages(foreignPath, foreignMsgs); err != nil {
		t.Fatal(err)
	}
	if err := appendSessionReplaceEvent(foreignPath, foreignMsgs, digest, 0, "foreign-seed"); err != nil {
		t.Fatal(err)
	}

	// tl2004 血缘通道：无登记 + 血缘形态 + 内容校验过 → 整链前接 mergeable
	// （仍需用户在 UI 确认，不静默合并）。
	plan := PlanGraftSessionExternalPrefix(mainPath, tl2003BackupTranscript(t, backupDir))
	if plan.Status != ExternalPrefixGraftMergeable || !plan.Kinship {
		t.Fatalf("unregistered kinship-shape verdict = %s kinship=%v, want mergeable via the tl2004 kinship channel", plan.Status, plan.Kinship)
	}

	// 时间线不一致（备份 stamp 晚于锚点）：同拒。锚点取 05:00，备份 stamp
	// 06:00 严格晚于锚点；同秒（stamp == 锚）是 promote 同一秒落地的正常
	// 形态，不算不一致。登记在场而锚不成立 = 篡改嫌疑，血缘通道一并否决。
	writeRepairLogRecord(mainPath, RepairRecord{
		At:        time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC).Format(time.RFC3339),
		Path:      mainPath,
		BackupDir: backupDir,
		Actions:   []SelfHealAction{{Action: "promote_recovery_branch", Status: "done"}},
	})
	if _, anchored := PreRepairRebuildAnchor(mainPath, backupDir); anchored {
		t.Fatal("backup newer than its own repair record must not anchor")
	}
	plan = PlanGraftSessionExternalPrefix(mainPath, tl2003BackupTranscript(t, backupDir))
	if plan.Status != ExternalPrefixGraftBlocked || plan.ReasonCode != "unrelated" {
		t.Fatalf("timeline-inconsistent verdict = %s/%s, want blocked/unrelated", plan.Status, plan.ReasonCode)
	}
}

// TestTl2003ColdSessionDivergedForkPromoteKeepsHistoryMergeable 验收③回归（复现路
// 径端到端）：idle>300h 冷会话盘上长链 + 一个从未装配基线的新会话对象
// （healed baseline，tl1843 gate）做 tab_autosave 保存 → diverged 分叉副本 →
// promote 回主线 → 备份可合并、历史零丢失。
func TestTl2003ColdSessionDivergedForkPromoteKeepsHistoryMergeable(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2003SeedDisjointChain(t, dir, "sys-old", "")

	// 冷会话新会话对象：内存里只有当天新对话（live=2+sys），对盘上长链落保
	// 存——基线从无到 heal（healed to observed），分类 diverged。
	live := NewSession("sys-new")
	live.Add(provider.Message{Role: provider.RoleUser, Content: "new day question"})
	live.Add(provider.Message{Role: provider.RoleAssistant, Content: "new day answer"})
	if err := live.SaveSnapshot(mainPath); err == nil {
		t.Fatal("cold-session diverged save unexpectedly succeeded (blind write)")
	}
	// diverged 冲突必须可分叉副本（检测与备份机制正确保留——non-goal 不动；
	// Session 层只回 conflict，副本创建走 controller 恢复梯的同一入口）。
	forkInfo, forkErr := live.SaveConflictRecoveryBranch(RecoveryBranchOptions{OriginalPath: mainPath})
	if forkErr != nil {
		t.Fatalf("SaveConflictRecoveryBranch: %v", forkErr)
	}

	// 副本转正回主线（主文件安静——测试进程无并发写者）。
	archived, err := PromoteRecoveryBranchToMain(forkInfo.Path, mainPath)
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if archived == "" {
		t.Fatal("promote archived nothing")
	}
	// 盘上真身零丢失：整目录备份里旧史 4 条完好。
	backupTranscript := tl2003BackupTranscript(t, archived)
	backupMsgs := loadSnapshot(t, backupTranscript)
	if len(backupMsgs) != 5 {
		t.Fatalf("backup messages = %d, want 5 (the displaced cold truth)", len(backupMsgs))
	}
	// 重建主线（新链）与备份经锚可合并。
	if _, anchored := PreRepairRebuildAnchor(mainPath, archived); !anchored {
		t.Fatal("promote left no repair-record anchor")
	}
	plan := PlanGraftSessionExternalPrefix(mainPath, backupTranscript)
	if plan.Status != ExternalPrefixGraftMergeable || plan.Grafted != 4 {
		t.Fatalf("scan verdict = %s grafted %d, want mergeable/4", plan.Status, plan.Grafted)
	}
}
