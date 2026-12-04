package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2004 方案一（主）：pre-repair 血缘合并识别。目录名
// "<stem>.pre-repair-<UTC紧凑时间>"（同 stem、stamp 可解析）本身就是备份
// 机制的血缘声明，不依赖内容重合、不依赖 repairlog 锚（锚通道是 tl2003
// 修复后才有的，存量备份无锚）。血缘不是无条件放行：内容级校验（消息 id
// 零冲突 + 衔接点时间线自洽）是准入条件；非备份目录形态的异链保持
// unrelated（验收④，保护不回退）。
//
// 各测试对应关系：
//   - TestTl2004KinshipScanMergesUnrelatedBackup      验收①（本案复现：零重合存量备份 → ≥1 可合并 → 合并历史恢复）
//   - TestTl2004KinshipIdConflictRefusedWithDetail    验收②（id 冲突拒绝 + 冲突明细）+ 破坏即红（删准入即红）
//   - TestTl2004KinshipTimelineConflictRefused        验收②补充（衔接点时间线倒挂拒绝）
//   - TestTl2004NonBackupShapeUnrelatedStaysBlocked   验收④（真无关对话仍拒绝）
//   - TestTl2004KinshipShapeGuards                    验收⑤（同名误配：stem 不符/stamp 不可解析不触发血缘）

// tl2004SeedMainLine 种一条主线：前导 system + N 条历史（带可选 id/timestamp
// 的构造自由度归调用方——需要时直接改返回消息再写盘）。
func tl2004SeedMainLine(t *testing.T, dir, system string) string {
	t.Helper()
	path := filepath.Join(dir, "20260608-082735-main.jsonl")
	s := NewSession(system)
	s.Add(provider.Message{Role: provider.RoleUser, Content: "main question 1"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "main answer 1"})
	s.Add(provider.Message{Role: provider.RoleUser, Content: "main question 2"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "main answer 2"})
	if err := s.Save(path); err != nil {
		t.Fatalf("seed main line: %v", err)
	}
	return path
}

// tl2004WriteBackup 把备份消息写进 <stem>.pre-repair-<stamp> 目录（不经备份
// 机制：模拟存量备份/锚丢失现场——tl2003 对偶同款构造）。
func tl2004WriteBackup(t *testing.T, mainPath, stamp string, msgs []provider.Message) (backupDir, transcript string) {
	t.Helper()
	stem := strings.TrimSuffix(filepath.Base(mainPath), store.SessionTranscriptSuffix)
	backupDir = filepath.Join(filepath.Dir(mainPath), stem+store.SessionPreRepairBackupSuffix+stamp)
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript = filepath.Join(backupDir, stem+store.SessionTranscriptSuffix)
	if err := writeSessionMessages(transcript, msgs); err != nil {
		t.Fatal(err)
	}
	digest, err := digestSessionMessages(msgs)
	if err != nil {
		t.Fatal(err)
	}
	if err := appendSessionReplaceEvent(transcript, msgs, digest, 0, "tl2004-seed"); err != nil {
		t.Fatal(err)
	}
	return backupDir, transcript
}

// TestTl2004KinshipScanMergesUnrelatedBackup 验收①（本案复现，按 243 vs 35
// 的形态缩样：零内容重合 + 无 repairlog 锚的存量备份）：扫描给出 ≥1 可合并
// （整链前接、kinship 标记），graft 执行后备份全部历史接回主线头部、主线
// 既有行零改动（行数守恒=对屏核对数）。
func TestTl2004KinshipScanMergesUnrelatedBackup(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2004SeedMainLine(t, dir, "sys-main")

	// 存量备份：被换下的旧真身（5 条历史，与主线零重合、无 id 无时间戳——
	// 旧格式形态），目录名带合法 stamp，无任何 repairlog 登记。
	backup := NewSession("sys-backup")
	backup.Add(provider.Message{Role: provider.RoleUser, Content: "old question 1"})
	backup.Add(provider.Message{Role: provider.RoleAssistant, Content: "old answer 1"})
	backup.Add(provider.Message{Role: provider.RoleUser, Content: "old question 2"})
	backup.Add(provider.Message{Role: provider.RoleAssistant, Content: "old answer 2"})
	backup.Add(provider.Message{Role: provider.RoleUser, Content: "old question 3"})
	backupMsgs := backup.Snapshot()
	_, transcript := tl2004WriteBackup(t, mainPath, "20261204T060000", backupMsgs)

	// 锚通道确认不可用（存量现场：无锚）。
	if _, anchored := PreRepairRebuildAnchor(mainPath, filepath.Dir(transcript)); anchored {
		t.Fatal("test premise broken: the seeded backup unexpectedly has a repair anchor")
	}

	// 扫描：血缘通道 mergeable，整链前接（ForkIndex=0、Grafted=备份全部历史）。
	plan := PlanGraftSessionExternalPrefix(mainPath, transcript)
	if plan.Status != ExternalPrefixGraftMergeable {
		t.Fatalf("kinship scan verdict = %s (%s), want mergeable", plan.Status, plan.ReasonDetail)
	}
	if !plan.Kinship {
		t.Fatal("mergeable verdict did not come from the kinship channel")
	}
	if plan.ForkIndex != 0 || plan.Grafted != 5 {
		t.Fatalf("kinship plan ForkIndex=%d Grafted=%d, want 0/5 (whole chain prepends)", plan.ForkIndex, plan.Grafted)
	}

	// 执行：合并后 = sys(1) + 备份历史(5) + 主线历史(4) = 10 条；主线行零改动。
	report, err := GraftSessionExternalPrefix(mainPath, transcript)
	if err != nil {
		t.Fatalf("GraftSessionExternalPrefix: %v", err)
	}
	if report.Grafted != 5 || report.ForkIndex != 0 {
		t.Fatalf("graft report grafted=%d forkIndex=%d, want 5/0", report.Grafted, report.ForkIndex)
	}
	if report.AfterMessages != 10 {
		t.Fatalf("after messages = %d, want 10 (1 preamble + 5 backup + 4 main)", report.AfterMessages)
	}
	merged := loadSnapshot(t, mainPath)
	if len(merged) != 10 {
		t.Fatalf("merged messages = %d, want 10", len(merged))
	}
	if merged[0].Role != provider.RoleSystem || merged[0].Content != "sys-main" {
		t.Fatalf("identity preamble displaced: %+v", merged[0])
	}
	if merged[1].Content != "old question 1" || merged[5].Content != "old question 3" {
		t.Fatalf("backup history not prepended at the head: %+v", merged[1:6])
	}
	if merged[6].Content != "main question 1" || merged[9].Content != "main answer 2" {
		t.Fatalf("main line not retained after the backup history: %+v", merged[6:10])
	}
}

// TestTl2004KinshipIdConflictRefusedWithDetail 验收②（id 冲突拒绝并列出冲
// 突明细）+ 破坏即红对偶：血缘通道的内容级校验是准入条件——若把准入删掉
// （血缘无条件放行），本测试必红。同一消息 id 在两边携带不同内容（同源改
// 写/篡改形态），合并会把重复 id 放进一条转录：拒绝，ReasonDetail 点名冲突 id。
func TestTl2004KinshipIdConflictRefusedWithDetail(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2004SeedMainLine(t, dir, "sys-main")

	// 取主线首条历史消息的真实 ID（Session.Add 自动分配），塞给备份里一条
	// 内容不同的消息——同 id 异内容冲突形态（同源改写/篡改）。
	mainMsgs := loadSnapshot(t, mainPath)
	conflictID := ""
	for _, m := range mainMsgs {
		if m.Role != provider.RoleSystem && m.ID != "" {
			conflictID = m.ID
			break
		}
	}
	if conflictID == "" {
		t.Fatal("main line seeded without message ids; cannot build the conflict shape")
	}

	backup := NewSession("sys-backup")
	backup.Add(provider.Message{
		Role: provider.RoleUser, Content: "rewritten question under the same id", ID: conflictID,
	})
	backup.Add(provider.Message{Role: provider.RoleAssistant, Content: "backup answer"})
	backupMsgs := backup.Snapshot()
	_, transcript := tl2004WriteBackup(t, mainPath, "20261204T060000", backupMsgs)

	plan := PlanGraftSessionExternalPrefix(mainPath, transcript)
	if plan.Status != ExternalPrefixGraftBlocked || plan.ReasonCode != "kinship-id-conflict" {
		t.Fatalf("id-conflict verdict = %s/%s, want blocked/kinship-id-conflict", plan.Status, plan.ReasonCode)
	}
	if !strings.Contains(plan.ReasonDetail, conflictID) {
		t.Fatalf("conflict detail does not name the conflicting id %s: %q", conflictID, plan.ReasonDetail)
	}
}

// TestTl2004KinshipTimelineConflictRefused 衔接点时间线自洽（准入条件之二）：
// 两侧消息都带 CreatedAt 时，备份尾部不得晚于主线首部历史——备份接在主线
// 头部，「备份结束于主线开始之后」不是被换下的前身（衔接点不合法）。
func TestTl2004KinshipTimelineConflictRefused(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2004SeedMainLine(t, dir, "sys-main")

	// 主线历史带时间戳（第一毫秒起）。改写 .jsonl 的同时必须重写事件日志
	// （events.jsonl 是权威转录源，读道重放事件日志——tl2003 15:03 案的教训）。
	mainMsgs := loadSnapshot(t, mainPath)
	for i, m := range mainMsgs {
		if m.Role != provider.RoleSystem {
			mainMsgs[i].CreatedAt = 1_700_000_000_000 + int64(i)*1000
		}
	}
	if err := writeSessionMessages(mainPath, mainMsgs); err != nil {
		t.Fatal(err)
	}
	mainDigest, err := digestSessionMessages(mainMsgs)
	if err != nil {
		t.Fatal(err)
	}
	if err := appendSessionReplaceEvent(mainPath, mainMsgs, mainDigest, 0, "tl2004-timeline-seed"); err != nil {
		t.Fatal(err)
	}

	// 备份历史结束于主线首条之后（时间线倒挂）。
	backup := NewSession("sys-backup")
	backup.Add(provider.Message{Role: provider.RoleUser, Content: "future question"})
	backup.Add(provider.Message{Role: provider.RoleAssistant, Content: "future answer"})
	backupMsgs := backup.Snapshot()
	backupMsgs[len(backupMsgs)-1].CreatedAt = 1_700_000_100_000
	_, transcript := tl2004WriteBackup(t, mainPath, "20261204T060000", backupMsgs)

	plan := PlanGraftSessionExternalPrefix(mainPath, transcript)
	if plan.Status != ExternalPrefixGraftBlocked || plan.ReasonCode != "kinship-timeline-conflict" {
		t.Fatalf("timeline-conflict verdict = %s/%s, want blocked/kinship-timeline-conflict", plan.Status, plan.ReasonCode)
	}
}

// TestTl2004NonBackupShapeUnrelatedStaysBlocked 验收④（保护不回退）：真无关
// 对话——非 pre-repair 目录形态的外部转录（血缘声明不存在）——保持
// unrelated。血缘通道只对备份目录形态开启，普通旁侧异链不因本件放松。
func TestTl2004NonBackupShapeUnrelatedStaysBlocked(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2004SeedMainLine(t, dir, "sys-main")

	// 旁侧普通命名目录（不是 <stem>.pre-repair-<stamp>）里塞异链转录。
	foreign := NewSession("sys-foreign")
	foreign.Add(provider.Message{Role: provider.RoleUser, Content: "unrelated question"})
	foreign.Add(provider.Message{Role: provider.RoleAssistant, Content: "unrelated answer"})
	foreignMsgs := foreign.Snapshot()

	foreignDir := filepath.Join(dir, "sibling-notes")
	if err := os.MkdirAll(foreignDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreignPath := filepath.Join(foreignDir, "20260608-082735-main.jsonl")
	if err := writeSessionMessages(foreignPath, foreignMsgs); err != nil {
		t.Fatal(err)
	}
	digest, err := digestSessionMessages(foreignMsgs)
	if err != nil {
		t.Fatal(err)
	}
	if err := appendSessionReplaceEvent(foreignPath, foreignMsgs, digest, 0, "tl2004-foreign-seed"); err != nil {
		t.Fatal(err)
	}

	plan := PlanGraftSessionExternalPrefix(mainPath, foreignPath)
	if plan.Status != ExternalPrefixGraftBlocked || plan.ReasonCode != "unrelated" {
		t.Fatalf("non-backup-shape verdict = %s/%s, want blocked/unrelated (protection must not regress)", plan.Status, plan.ReasonCode)
	}
}

// TestTl2004KinshipShapeGuards 验收⑤（血缘误配防护）：血缘声明本身有两道
// 形态守卫——stem 不匹配（目录被挪到别的会话旁）与 stamp 不可解析（目录名
// 不是机制命名形态）都不触发血缘通道，落 unrelated。若守卫被删（任何同名
// 目录都进血缘通道），本测试必红。
func TestTl2004KinshipShapeGuards(t *testing.T) {
	dir := t.TempDir()
	mainPath := tl2004SeedMainLine(t, dir, "sys-main")

	backup := NewSession("sys-foreign")
	backup.Add(provider.Message{Role: provider.RoleUser, Content: "mismatched question"})
	backup.Add(provider.Message{Role: provider.RoleAssistant, Content: "mismatched answer"})
	msgs := backup.Snapshot()

	// 形态守卫①：stem 不匹配——备份目录的 stem 与宿主 stem 不同（非 pre-repair
	// 关系：机制备份永远与宿主同 stem 同目录）。
	mismatchedStemDir := filepath.Join(filepath.Dir(mainPath), "some-other-session"+store.SessionPreRepairBackupSuffix+"20261204T060000")
	if err := os.MkdirAll(mismatchedStemDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mismatchedPath := filepath.Join(mismatchedStemDir, "some-other-session"+store.SessionTranscriptSuffix)
	if err := writeSessionMessages(mismatchedPath, msgs); err != nil {
		t.Fatal(err)
	}
	plan := PlanGraftSessionExternalPrefix(mainPath, mismatchedPath)
	if plan.Status != ExternalPrefixGraftBlocked || plan.ReasonCode != "unrelated" {
		t.Fatalf("stem-mismatch verdict = %s/%s, want blocked/unrelated", plan.Status, plan.ReasonCode)
	}

	// 形态守卫②：stamp 不可解析——后缀像但时间戳不是机制格式（手工命名）。
	badStampDir := filepath.Join(filepath.Dir(mainPath), strings.TrimSuffix(filepath.Base(mainPath), store.SessionTranscriptSuffix)+store.SessionPreRepairBackupSuffix+"not-a-stamp")
	if err := os.MkdirAll(badStampDir, 0o755); err != nil {
		t.Fatal(err)
	}
	badStampPath := filepath.Join(badStampDir, strings.TrimSuffix(filepath.Base(mainPath), store.SessionTranscriptSuffix)+store.SessionTranscriptSuffix)
	if err := writeSessionMessages(badStampPath, msgs); err != nil {
		t.Fatal(err)
	}
	plan = PlanGraftSessionExternalPrefix(mainPath, badStampPath)
	if plan.Status != ExternalPrefixGraftBlocked || plan.ReasonCode != "unrelated" {
		t.Fatalf("bad-stamp verdict = %s/%s, want blocked/unrelated", plan.Status, plan.ReasonCode)
	}
}
