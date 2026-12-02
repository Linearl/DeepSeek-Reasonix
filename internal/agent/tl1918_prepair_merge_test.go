package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl1918 验收矩阵（pre-repair 合并回主线被 tl1315 快照 fail-closed 误伤修复 +
// Diet 产物 content continuity 密码学等价证明）：
//
//  ① LPC-only 良性 normalizedDirty（owner + backup 双脏，模拟 44/48 现场）→
//     GraftSessionExternalPrefix 放行并成功接回独有历史；tl1315 严格快照保持 fail-closed。
//  ② NormalizeSession（dangling tool call）+ LPC 混合脏备份（模拟调研员3 现场）→
//     GraftSessionExternalPrefix 放行接回；covered 幂等出口 Grafted=0 且 AfterMessages>0。
//  ③ 破坏即红（安全对偶 tl1315 + 方案 C 归因）：eventLogDamaged / 不可读损坏转录
//     （owner 侧 / backup 侧 / 两侧）仍 100% fail-closed 拒绝，且错误信息明确点名
//     main line / backup 与具体原因（damaged / unreadable）。
//  ④ Diet strip_images SHA-256(shortSHA8) 密码学等价证明：
//     - 真实 data-URL <-> strip 占位对 → messagesDietStripEquivalent=true，
//       CheckPreRepairSplice 分叉长链可拼 + GraftSessionExternalPrefix 可找回分叉点；
//     - 破坏即红（安全对偶 tl1203）：改文本 1 字节 / 改图片 data-URL 1 字节 / 伪造假 sha8
//       占位 / 非法格式占位 → 全部 fail-closed（false / 拒拼 / 拒 graft）。
//  ⑤ Diet fold 续接内容连续性证明（模拟 fork开发-新16 064039/064225 无 repairAt 形态）：
//     - owner 头为 [本地折叠] + 含 strip_images 保留尾，backup 为折叠前全文，repairAt=0 →
//       CheckPreRepairSplice 返回 fold-continuation（Segment=[0,forkIdx), SplicePoint=0），
//       RegisterPreRepairSplice 纯元信息落袋且主线转录与事件日志逐字节不动；
//     - 破坏即红（安全对偶 tl1203）：主线有折叠占位但备份为无关/被篡改链且 repairAt=0 →
//       必须拒绝（no content continuity and no repair-record anchor）。
//  ⑥ tl1938 UTF-8 迁移道 + tl1831c stale-keep 共存回归：
//     含 LPC dirty + 原始非法 UTF-8 的会话在 graft 与 sidecar 加载两条路径互不干扰，
//     `isDeterministicLoadNormalization` 自证校验在正常迁移通过、篡改内存视图时失败。

// writeLPCDirtyJSONL writes a transcript containing a legacy provider-wrapped
// user message (empty RawContent + <context-state> wrapper) so LoadSession
// triggers migrateLegacyProviderContent (normalizedDirty=true, NormalizeSession
// NO-OP) and LoadSessionContentSnapshot fails closed per tl1315.
func writeLPCDirtyJSONL(t *testing.T, path string, msgs []provider.Message) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeLegacyJSONLSession(t, path, msgs)
	sess, err := LoadSession(path)
	if err != nil || sess == nil {
		t.Fatalf("fixture load %s: %v", path, err)
	}
	if !sess.normalizedDirty || sess.eventLogDamaged {
		t.Fatalf("fixture %s decayed: dirty=%v damaged=%v, want dirty=true damaged=false", path, sess.normalizedDirty, sess.eventLogDamaged)
	}
	if _, ok := LoadSessionContentSnapshot(path); ok {
		t.Fatalf("fixture %s decayed: strict snapshot must fail closed per tl1315", path)
	}
}

func lpcWrappedUser(text string) provider.Message {
	return provider.Message{
		Role:    provider.RoleUser,
		Content: "<context-state>上下文 12k/1000k (1%)</context-state>\n\n" + text,
	}
}

// ① LPC-only 双脏（44/48 现场形态）：GraftSessionExternalPrefix 放行接回，
// 且 LoadSessionContentSnapshot（tl1315）一字不动仍对未落盘脏文件 fail-closed。
func TestTL1918GraftAllowsBenignLPCDirtyBothSidesAndKeepsStrictSnapshotClosed(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "topic.jsonl")
	backupPath := filepath.Join(dir, "topic.pre-repair-20261201T100000", "topic.jsonl")

	writeLPCDirtyJSONL(t, mainPath, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: FoldPlaceholderContent(2)},
		{Role: provider.RoleAssistant, Content: "D kept reply"},
		lpcWrappedUser("F new question after fold"),
		{Role: provider.RoleAssistant, Content: "G new answer"},
	})
	writeLPCDirtyJSONL(t, backupPath, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		lpcWrappedUser("A original opener"),
		{Role: provider.RoleAssistant, Content: "B original reply"},
		lpcWrappedUser("C original turn 2"),
		{Role: provider.RoleAssistant, Content: "D kept reply"},
	})

	// 前置钉：tl1315 严格快照继续对两者 fail-closed（消费侧兼容红线）。
	if _, ok := LoadSessionContentSnapshot(mainPath); ok {
		t.Fatal("tl1315 regression: strict snapshot must still refuse LPC-dirty main")
	}
	if _, ok := LoadSessionContentSnapshot(backupPath); ok {
		t.Fatal("tl1315 regression: strict snapshot must still refuse LPC-dirty backup")
	}

	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("GraftSessionExternalPrefix on benign LPC-dirty pair failed: %v", err)
	}
	if report.Grafted != 2 || report.ForkIndex != 2 {
		t.Fatalf("report = %+v, want Grafted=2 ForkIndex=2 (A/B 轮次接回)", report)
	}
	if report.AfterMessages != 7 {
		t.Fatalf("AfterMessages = %d, want 7 (5 original + 2 grafted)", report.AfterMessages)
	}

	// 核验合并结果：旧史在前（A）、新史在后（F/G）。
	loaded, err := LoadSession(mainPath)
	if err != nil {
		t.Fatalf("LoadSession merged: %v", err)
	}
	msgs := loaded.Snapshot()
	if got := UserMessageText(msgs[1]); got != "A original opener" {
		t.Fatalf("first user turn = %q, want %q", got, "A original opener")
	}
	if got := UserMessageText(msgs[len(msgs)-2]); got != "F new question after fold" {
		t.Fatalf("newest user turn = %q, want %q", got, "F new question after fold")
	}
}

// ② NormalizeSession（dangling tool call）+ LPC 混合脏备份（调研员3 #42 形态）
// 与 covered 幂等出口（AfterMessages 不因 dirty owner 退化为 0）。
func TestTL1918GraftAllowsNormalizeDirtyBackupAndCoveredIdempotentAfterMessages(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "researcher3.jsonl")
	backupPath := filepath.Join(dir, "researcher3.pre-repair-20261123T091022", "researcher3.jsonl")

	// owner 干净（与调研员3 现场一致：owner strict ok，backup dirty）。
	owner := NewSession("sys")
	owner.Add(provider.Message{Role: provider.RoleUser, Content: FoldPlaceholderContent(2)})
	owner.Add(provider.Message{Role: provider.RoleAssistant, Content: "D kept reply"})
	owner.Add(provider.Message{Role: provider.RoleUser, Content: "F new"})
	if err := owner.Save(mainPath); err != nil {
		t.Fatal(err)
	}

	// backup 同时命中 LPC + dangling tool call（NormalizeSession 补占位结果）。
	writeLPCDirtyJSONL(t, backupPath, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		lpcWrappedUser("A original"),
		{Role: provider.RoleAssistant, Content: "B original"},
		{Role: provider.RoleUser, Content: "C shared turn"},
		{Role: provider.RoleAssistant, Content: "D kept reply"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-inflight", Name: "bash", Arguments: `{"cmd":"ls"}`}}},
	})

	report, err := GraftSessionExternalPrefix(mainPath, backupPath)
	if err != nil {
		t.Fatalf("graft dangling+LPC backup: %v", err)
	}
	if report.Grafted != 2 {
		t.Fatalf("report = %+v, want Grafted=2", report)
	}

	// covered 幂等出口（owner LPC dirty，但已包含 backup 全部轮次）：
	// 必须 Grafted=0 且 AfterMessages 报告 owner 真实条数（非 0）。
	covOwner := filepath.Join(dir, "covered.jsonl")
	covBackup := filepath.Join(dir, "covered.pre-repair-20261123T091022", "covered.jsonl")
	shared := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		lpcWrappedUser("A shared"),
		{Role: provider.RoleAssistant, Content: "B shared"},
	}
	writeLPCDirtyJSONL(t, covOwner, append(shared, provider.Message{Role: provider.RoleUser, Content: "C extra"}))
	writeLPCDirtyJSONL(t, covBackup, shared)

	covReport, err := GraftSessionExternalPrefix(covOwner, covBackup)
	if err != nil {
		t.Fatalf("covered graft on dirty owner: %v", err)
	}
	if covReport.Grafted != 0 {
		t.Fatalf("covered Grafted = %d, want 0", covReport.Grafted)
	}
	if covReport.AfterMessages != 4 {
		t.Fatalf("covered AfterMessages = %d, want 4 (must not fall back to 0 on dirty owner)", covReport.AfterMessages)
	}
}

// ③ 破坏即红（安全对偶 tl1315 + 方案 C 侧别归因）：
// eventLogDamaged / 不可读损坏转录必须继续 fail-closed 拒绝，且错误信息明确点名侧别与原因。
func TestTL1918GraftStillFailsClosedOnDamagedOrUnreadableWithAttribution(t *testing.T) {
	dir := t.TempDir()
	goodMain := seedFoldedMain(t, dir, "goodmain")

	// 3a: 备份事件日志损坏 → 拒绝并点名 backup + damaged。
	damagedBackup := filepath.Join(dir, "goodmain.pre-repair-20261110T010000", "goodmain.jsonl")
	if err := os.MkdirAll(filepath.Dir(damagedBackup), 0o755); err != nil {
		t.Fatal(err)
	}
	b := NewSession("sys")
	b.Add(userTurn("A original"))
	b.Add(assistantTurn("D kept"))
	if err := b.Save(damagedBackup); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(store.SessionEventLog(damagedBackup), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{corrupt event record\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	if _, err := GraftSessionExternalPrefix(goodMain, damagedBackup); err == nil {
		t.Fatal("damaged backup event log MUST fail closed")
	} else {
		msg := err.Error()
		if !strings.Contains(msg, "backup") || !strings.Contains(msg, "damaged") {
			t.Fatalf("damaged backup error = %q, want side (backup) and reason (damaged)", msg)
		}
	}

	// 3b: 主线事件日志损坏 → 拒绝并点名 main line + damaged。
	damagedMain := seedFoldedMain(t, dir, "badmain")
	goodBackup := seedBackupTranscript(t, dir, "badmain")
	mf, err := os.OpenFile(store.SessionEventLog(damagedMain), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mf.WriteString("{corrupt main event\n"); err != nil {
		mf.Close()
		t.Fatal(err)
	}
	mf.Close()

	if _, err := GraftSessionExternalPrefix(damagedMain, goodBackup); err == nil {
		t.Fatal("damaged main event log MUST fail closed")
	} else {
		msg := err.Error()
		if !strings.Contains(msg, "main line") || !strings.Contains(msg, "damaged") {
			t.Fatalf("damaged main error = %q, want side (main line) and reason (damaged)", msg)
		}
	}

	// 3c: 备份转录不可读 → 拒绝并点名 backup + unreadable。
	brokenBackup := filepath.Join(dir, "goodmain.pre-repair-20261110T020000", "goodmain.jsonl")
	if err := os.MkdirAll(filepath.Dir(brokenBackup), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brokenBackup, []byte("not-json-at-all\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := GraftSessionExternalPrefix(goodMain, brokenBackup); err == nil {
		t.Fatal("unreadable backup MUST fail closed")
	} else {
		msg := err.Error()
		if !strings.Contains(msg, "backup") || !strings.Contains(msg, "unreadable") {
			t.Fatalf("unreadable backup error = %q, want side (backup) and reason (unreadable)", msg)
		}
	}
}

// ④ Diet strip_images SHA-256(shortSHA8) 密码学等价证明 + tl1203 篡改对偶钉。
func TestTL1918DietStripImagesCryptographicEquivalenceAndTamperRefusal(t *testing.T) {
	imgData := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	orig := provider.Message{
		Role:    provider.RoleUser,
		Content: "please inspect this screenshot",
		Images:  []string{imgData},
	}
	stripped := stripMessageImages([]provider.Message{orig})[0]
	if stripped.Images[0] == imgData || !IsStrippedImagePlaceholder(stripped.Images[0]) {
		t.Fatalf("fixture decayed: stripped image = %q", stripped.Images[0])
	}

	// 正向证明：原图与真实 strip 产物双向等价。
	if !messagesDietStripEquivalent(orig, stripped) || !messagesDietStripEquivalent(stripped, orig) {
		t.Fatal("genuine data-URL <-> strip_images pair must prove equivalent")
	}

	// 破坏即红对偶（tl1203）：任何内容/图片字节/假 sha8 篡改必须全部拒绝。
	tamperedText := stripped
	tamperedText.Content = "please inspect this screenshot (tampered)"
	if messagesDietStripEquivalent(orig, tamperedText) {
		t.Fatal("text tamper MUST NOT pass strip_images equivalence")
	}

	tamperedImg := orig
	tamperedImg.Images = []string{imgData + "X"}
	if messagesDietStripEquivalent(tamperedImg, stripped) {
		t.Fatal("1-byte image tamper MUST NOT pass strip_images equivalence (shortSHA8 mismatch)")
	}

	forgedSHA := stripped
	forgedSHA.Images = []string{"[image: embedded payload stripped, sha8=00000000, original in repair backup]"}
	if messagesDietStripEquivalent(orig, forgedSHA) {
		t.Fatal("forged sha8 placeholder MUST NOT pass strip_images equivalence")
	}

	badPlaceholder := stripped
	badPlaceholder.Images = []string{"[image: stripped]"}
	if messagesDietStripEquivalent(orig, badPlaceholder) {
		t.Fatal("non-canonical placeholder MUST NOT pass strip_images equivalence")
	}

	// 端到端 4a：CheckPreRepairSplice 分叉长链在共享前缀含 strip_images 时仍能识别分叉点 k。
	dir := t.TempDir()
	ownerPath := filepath.Join(dir, "strip_fork.jsonl")
	backupPath := filepath.Join(dir, "strip_fork.pre-repair-20261202T064039", "strip_fork.jsonl")
	if err := os.MkdirAll(filepath.Dir(backupPath), 0o755); err != nil {
		t.Fatal(err)
	}
	owner := NewSession("sys")
	owner.Add(stripped)
	owner.Add(assistantTurn("saw screenshot"))
	owner.Add(userTurn("new branch turn"))
	owner.Add(assistantTurn("new branch reply"))
	if err := owner.Save(ownerPath); err != nil {
		t.Fatal(err)
	}
	backup := NewSession("sys")
	backup.Add(orig)
	backup.Add(assistantTurn("saw screenshot"))
	backup.Add(userTurn("old branch turn"))
	backup.Add(assistantTurn("old branch reply"))
	if err := backup.Save(backupPath); err != nil {
		t.Fatal(err)
	}

	plan, err := CheckPreRepairSplice(ownerPath, backupPath, 0)
	if err != nil {
		t.Fatalf("CheckPreRepairSplice with strip_images prefix: %v", err)
	}
	if plan.Kind != PreRepairSpliceDiverged || plan.SharedPrefix != 2 || plan.SegmentMessages != 2 {
		t.Fatalf("plan = %+v, want diverged-long-chain SharedPrefix=2 SegmentMessages=2", plan)
	}

	// 端到端 4b：GraftSessionExternalPrefix 在唯一重合轮次被 strip_images 剥图时也能找到分叉点。
	gOwnerPath := filepath.Join(dir, "strip_graft.jsonl")
	gBackupPath := filepath.Join(dir, "strip_graft.pre-repair-20261202T064039", "strip_graft.jsonl")
	if err := os.MkdirAll(filepath.Dir(gBackupPath), 0o755); err != nil {
		t.Fatal(err)
	}
	gOwner := NewSession("sys")
	gOwner.Add(provider.Message{Role: provider.RoleUser, Content: FoldPlaceholderContent(2)})
	gOwner.Add(stripped)
	gOwner.Add(assistantTurn("after image"))
	if err := gOwner.Save(gOwnerPath); err != nil {
		t.Fatal(err)
	}
	gBackup := NewSession("sys")
	gBackup.Add(userTurn("lost opener"))
	gBackup.Add(assistantTurn("lost reply"))
	gBackup.Add(orig)
	if err := gBackup.Save(gBackupPath); err != nil {
		t.Fatal(err)
	}
	gRep, err := GraftSessionExternalPrefix(gOwnerPath, gBackupPath)
	if err != nil {
		t.Fatalf("GraftSessionExternalPrefix with strip_images rejoin: %v", err)
	}
	if gRep.Grafted != 2 || gRep.ForkIndex != 2 {
		t.Fatalf("gRep = %+v, want Grafted=2 ForkIndex=2", gRep)
	}
}

// ⑤ Diet fold 续接内容连续性证明（模拟新16 064039/064225：owner 头为 [本地折叠]、
// 保留尾含 strip_images、无 repairlog 锚点 repairAt=0）+ tl1203 篡改/无关链对偶钉。
func TestTL1918DietFoldContinuityWithoutRepairAnchorAndTamperRefusal(t *testing.T) {
	dir := t.TempDir()
	imgData := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAEklEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	origWithImg := provider.Message{Role: provider.RoleUser, Content: "check screenshot #16", Images: []string{imgData}}
	strippedWithImg := stripMessageImages([]provider.Message{origWithImg})[0]

	ownerPath := filepath.Join(dir, "new16.jsonl")
	backupPath := filepath.Join(dir, "new16.pre-repair-20261202T064039", "new16.jsonl")
	if err := os.MkdirAll(filepath.Dir(backupPath), 0o755); err != nil {
		t.Fatal(err)
	}

	// owner：头部被 Diet 折叠成 [本地折叠]，保留尾含 strip_images 剥图后的消息 + 新对话。
	writeLPCDirtyJSONL(t, ownerPath, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: FoldPlaceholderContent(4)},
		strippedWithImg,
		{Role: provider.RoleAssistant, Content: "kept reply after screenshot"},
		lpcWrappedUser("new question after diet"),
		{Role: provider.RoleAssistant, Content: "new answer after diet"},
	})
	// backup：折叠前全文（4 条丢失旧史 + 2 条保留尾原版含 data-URL 图片）。
	writeLPCDirtyJSONL(t, backupPath, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		lpcWrappedUser("old turn 1"),
		{Role: provider.RoleAssistant, Content: "old reply 1"},
		lpcWrappedUser("old turn 2"),
		{Role: provider.RoleAssistant, Content: "old reply 2"},
		origWithImg,
		{Role: provider.RoleAssistant, Content: "kept reply after screenshot"},
	})

	// repairAt=0（无 repairlog 锚点，与 064039/064225 现场一致）。
	plan, err := CheckPreRepairSplice(ownerPath, backupPath, 0)
	if err != nil {
		t.Fatalf("CheckPreRepairSplice Diet fold continuity: %v", err)
	}
	if !PreRepairSplicePlanSplicable(plan) {
		t.Fatalf("plan = %+v, want splicable via Diet fold rejoin continuity", plan)
	}
	if plan.Kind != PreRepairSpliceFoldContinuation || plan.SplicePoint != 0 ||
		plan.SegmentStart != 0 || plan.SegmentEnd != 4 || plan.SegmentMessages != 4 {
		t.Fatalf("plan = %+v, want fold-continuation Segment=[0,4) SplicePoint=0", plan)
	}
	if plan.Degraded != "owner backup" {
		t.Fatalf("plan.Degraded = %q, want %q", plan.Degraded, "owner backup")
	}

	// 纯元信息登记：主线转录字节零改动。
	beforeOwnerBytes, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := RegisterPreRepairSplice(ownerPath, PreRepairSpliceRequest{
		BackupDir:        filepath.Dir(backupPath),
		BackupTranscript: backupPath,
		Stamp:            "20261202T064039",
		Plan:             plan,
		Source:           PreRepairSpliceSourceManual,
	})
	if err != nil {
		t.Fatalf("RegisterPreRepairSplice: %v", err)
	}
	if entry.SegmentStart != 0 || entry.SegmentEnd != 4 || entry.SegmentHash == "" {
		t.Fatalf("entry = %+v, want segment [0,4) with checksum", entry)
	}
	afterOwnerBytes, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeOwnerBytes) != string(afterOwnerBytes) {
		t.Fatal("metadata-only Diet splice MUST NOT touch main transcript bytes")
	}

	// 破坏即红对偶 5a：主线虽有折叠占位，但备份是无关链且 repairAt=0 → 必须拒绝！
	unrelatedBackup := filepath.Join(dir, "new16.pre-repair-20261202T065000", "new16.jsonl")
	if err := os.MkdirAll(filepath.Dir(unrelatedBackup), 0o755); err != nil {
		t.Fatal(err)
	}
	unrel := NewSession("sys")
	unrel.Add(userTurn("totally unrelated conversation"))
	unrel.Add(assistantTurn("totally unrelated reply"))
	if err := unrel.Save(unrelatedBackup); err != nil {
		t.Fatal(err)
	}
	refused, err := CheckPreRepairSplice(ownerPath, unrelatedBackup, 0)
	if err != nil {
		t.Fatalf("check unrelated: %v", err)
	}
	if PreRepairSplicePlanSplicable(refused) {
		t.Fatalf("unrelated backup MUST NOT pass Diet fold continuity without anchor: %+v", refused)
	}

	// 破坏即红对偶 5b：篡改保留尾内容与图片 1 字节 → 必须拒绝！
	tamperedBackup := filepath.Join(dir, "new16.pre-repair-20261202T065500", "new16.jsonl")
	if err := os.MkdirAll(filepath.Dir(tamperedBackup), 0o755); err != nil {
		t.Fatal(err)
	}
	tampImg := origWithImg
	tampImg.Images = []string{imgData + "Z"}
	tamp := NewSession("sys")
	tamp.Add(userTurn("old turn 1"))
	tamp.Add(assistantTurn("old reply 1"))
	tamp.Add(tampImg)
	tamp.Add(assistantTurn("tampered kept reply"))
	if err := tamp.Save(tamperedBackup); err != nil {
		t.Fatal(err)
	}
	refusedTamp, err := CheckPreRepairSplice(ownerPath, tamperedBackup, 0)
	if err != nil {
		t.Fatalf("check tampered: %v", err)
	}
	if PreRepairSplicePlanSplicable(refusedTamp) {
		t.Fatalf("tampered backup MUST NOT pass Diet fold continuity: %+v", refusedTamp)
	}
}

// ⑥ tl1938 UTF-8 迁移道 + tl1831c stale-keep + isDeterministicLoadNormalization 共存回归。
func TestTL1918CoexistsWithTL1938UTF8MigrationAndDeterministicNormProof(t *testing.T) {
	// 6a: isDeterministicLoadNormalization 破坏即红对偶：
	// 正常 LPC 迁移通过，篡改 sess.Messages 内存内容立即失败。
	dir := t.TempDir()
	path := filepath.Join(dir, "det.jsonl")
	writeLPCDirtyJSONL(t, path, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		lpcWrappedUser("hello"),
		{Role: provider.RoleAssistant, Content: "world"},
	})
	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if !isDeterministicLoadNormalization(sess) {
		t.Fatal("genuine LPC dirty session must pass deterministic normalization proof")
	}
	sess.Messages[2].Content = "tampered in memory"
	if isDeterministicLoadNormalization(sess) {
		t.Fatal("tampered session MUST fail deterministic normalization proof")
	}

	// 6b: 含原始非法 UTF-8 + LPC dirty 的 pre-repair 备份，经 graft 后，
	// tl1938 消费侧迁移与 coveredPrefixHash 均保持稳定无冲突。
	gbk := "output:\xb8\xd6\xce\xc4\xbc\xfe"
	if utf8.ValidString(gbk) {
		t.Fatal("fixture broken: gbk must be invalid UTF-8")
	}
	uMain := filepath.Join(dir, "utf8.jsonl")
	uBackup := filepath.Join(dir, "utf8.pre-repair-20261202T070000", "utf8.jsonl")
	writeLPCDirtyJSONL(t, uMain, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: FoldPlaceholderContent(2)},
		{Role: provider.RoleAssistant, Content: "shared reply"},
		lpcWrappedUser("after fold"),
	})
	writeLPCDirtyJSONL(t, uBackup, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		lpcWrappedUser("earlier turn"),
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c1", Name: "bash", Arguments: `{}`}}},
		{Role: provider.RoleTool, ToolCallID: "c1", Name: "bash", Content: gbk},
		{Role: provider.RoleUser, Content: "rejoin turn"},
		{Role: provider.RoleAssistant, Content: "shared reply"},
	})
	rep, err := GraftSessionExternalPrefix(uMain, uBackup)
	if err != nil {
		t.Fatalf("graft with invalid-UTF8 + LPC: %v", err)
	}
	if rep.Grafted != 3 {
		t.Fatalf("rep = %+v, want Grafted=3", rep)
	}

	// 验证 tl1938 迁移道仍对存量 pre-fix UTF-8 sidecar 正常工作且对真篡改保持拒绝。
	inMem := tl1938IncidentShapeTranscript()
	n := len(inMem)
	legacyVis := sanitizedPipeline(inMem, n)
	st := CompactionState{
		SchemaVersion: compactionStateSchemaV4,
		Projection: ContextProjection{
			CoveredCount:         n,
			CoveredPrefixHash:    tl1938LegacyProviderVisibleFingerprint(legacyVis),
			CoveredMessageHashes: tl1938LegacyPerMessageFingerprints(legacyVis),
			Messages:             []provider.Message{{Role: provider.RoleUser, Content: "summary"}},
		},
	}
	u1938Path := filepath.Join(dir, "u1938.jsonl")
	writeLegacyJSONLSession(t, u1938Path, inMem)
	reloaded, err := LoadSession(u1938Path)
	if err != nil {
		t.Fatal(err)
	}
	if !migrateInvalidUTF8PrefixHash(&st, reloaded.Snapshot()) {
		t.Fatal("tl1938 coexistence regression: migrateInvalidUTF8PrefixHash must still migrate pre-fix sidecar")
	}
}
