package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl1919 agent 层同源一致性测试：
// 验证 PlanGraftSessionExternalPrefix（纯只读 dry-run 预判）与随后真实执行
// GraftSessionExternalPrefix 在全部形态下逐一严格对应，且 dry-run 绝不改写磁盘。
func TestTL1919PlanGraftMatchesActualExecutionAcrossAllShapes(t *testing.T) {
	dir := t.TempDir()

	type fixture struct {
		name           string
		mainPath       string
		backupPath     string
		wantStatus     ExternalPrefixGraftStatus
		wantSide       string
		wantReasonCode string
		wantGrafted    int
	}

	// 1. 可合并（正常折叠场景）
	m1Main := seedFoldedMain(t, dir, "mergeable")
	m1Backup := seedBackupTranscript(t, dir, "mergeable")

	// 2. 可合并（良性 LPC normalizedDirty 双脏，tl1918 放行形态）
	m2Main := filepath.Join(dir, "lpc.jsonl")
	m2Backup := filepath.Join(dir, "lpc.pre-repair-20261201T100000", "lpc.jsonl")
	writeLPCDirtyJSONL(t, m2Main, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: FoldPlaceholderContent(2)},
		{Role: provider.RoleAssistant, Content: "D kept reply"},
		lpcWrappedUser("F new"),
	})
	writeLPCDirtyJSONL(t, m2Backup, []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		lpcWrappedUser("A old"),
		{Role: provider.RoleAssistant, Content: "B old"},
		lpcWrappedUser("C shared"),
		{Role: provider.RoleAssistant, Content: "D kept reply"},
	})

	// 3. 已含全部历史（幂等 merged=false）
	covMain := filepath.Join(dir, "covered.jsonl")
	covBackup := filepath.Join(dir, "covered.pre-repair-20261201T110000", "covered.jsonl")
	if err := os.MkdirAll(filepath.Dir(covBackup), 0o755); err != nil {
		t.Fatal(err)
	}
	cs := NewSession("sys")
	cs.Add(userTurn("A shared"))
	cs.Add(assistantTurn("B shared"))
	cs.Add(userTurn("C newer"))
	if err := cs.Save(covMain); err != nil {
		t.Fatal(err)
	}
	cb := NewSession("sys")
	cb.Add(userTurn("A shared"))
	cb.Add(assistantTurn("B shared"))
	if err := cb.Save(covBackup); err != nil {
		t.Fatal(err)
	}

	// 4. backup-damaged（备份事件日志损坏）
	bdMain := seedFoldedMain(t, dir, "bdam")
	bdBackup := seedBackupTranscript(t, dir, "bdam")
	appendCorruptEventLine(t, bdBackup)

	// 5. owner-damaged（主线事件日志损坏）
	odMain := seedFoldedMain(t, dir, "odam")
	odBackup := seedBackupTranscript(t, dir, "odam")
	appendCorruptEventLine(t, odMain)

	// 6. both-damaged（双侧事件日志损坏）
	bothMain := seedFoldedMain(t, dir, "bothdam")
	bothBackup := seedBackupTranscript(t, dir, "bothdam")
	appendCorruptEventLine(t, bothMain)
	appendCorruptEventLine(t, bothBackup)

	// 7. backup-unreadable（备份 JSONL 损坏不可读）
	buMain := seedFoldedMain(t, dir, "bunread")
	buBackup := filepath.Join(dir, "bunread.pre-repair-20261201T120000", "bunread.jsonl")
	if err := os.MkdirAll(filepath.Dir(buBackup), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(buBackup, []byte("not-json-at-all\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 8. 血缘形态+零内容重合（tl2004 语义：原 unrelated 判定升级）——同 stem
	// +合法 stamp 的备份目录即血缘声明，无锚（本 case 不写 repairlog）走血缘
	// 通道，内容级校验（消息 id 零冲突+衔接点时间线）通过后整链前接 mergeable；
	// 执行后幂等转 covered 由 mergeable 分支的执行一致性断言链原样覆盖。真
	// 无关对话（非备份目录形态）的拒绝由 tl2004 新增对偶钉住
	// （TestTl2004NonBackupShapeUnrelatedStaysBlocked）。
	unMain := seedFoldedMain(t, dir, "unrel")
	unBackup := filepath.Join(dir, "unrel.pre-repair-20261201T130000", "unrel.jsonl")
	if err := os.MkdirAll(filepath.Dir(unBackup), 0o755); err != nil {
		t.Fatal(err)
	}
	ub := NewSession("sys")
	ub.Add(userTurn("completely different topic"))
	ub.Add(assistantTurn("completely different reply"))
	if err := ub.Save(unBackup); err != nil {
		t.Fatal(err)
	}

	cases := []fixture{
		{name: "mergeable-clean", mainPath: m1Main, backupPath: m1Backup, wantStatus: ExternalPrefixGraftMergeable, wantGrafted: 2},
		{name: "mergeable-lpc-degraded", mainPath: m2Main, backupPath: m2Backup, wantStatus: ExternalPrefixGraftMergeable, wantGrafted: 2},
		{name: "covered", mainPath: covMain, backupPath: covBackup, wantStatus: ExternalPrefixGraftCovered, wantGrafted: 0},
		{name: "backup-damaged", mainPath: bdMain, backupPath: bdBackup, wantStatus: ExternalPrefixGraftBlocked, wantSide: "backup", wantReasonCode: "backup-damaged"},
		{name: "owner-damaged", mainPath: odMain, backupPath: odBackup, wantStatus: ExternalPrefixGraftBlocked, wantSide: "owner", wantReasonCode: "owner-damaged"},
		{name: "both-damaged", mainPath: bothMain, backupPath: bothBackup, wantStatus: ExternalPrefixGraftBlocked, wantSide: "both", wantReasonCode: "both-damaged"},
		{name: "backup-unreadable", mainPath: buMain, backupPath: buBackup, wantStatus: ExternalPrefixGraftBlocked, wantSide: "backup", wantReasonCode: "backup-unreadable"},
		{name: "kinship-unrelated-content", mainPath: unMain, backupPath: unBackup, wantStatus: ExternalPrefixGraftMergeable, wantGrafted: 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mainBefore, err := os.ReadFile(tc.mainPath)
			if err != nil {
				t.Fatalf("read main before: %v", err)
			}
			plan := PlanGraftSessionExternalPrefix(tc.mainPath, tc.backupPath)
			mainAfterPlan, err := os.ReadFile(tc.mainPath)
			if err != nil {
				t.Fatalf("read main after plan: %v", err)
			}
			if string(mainBefore) != string(mainAfterPlan) {
				t.Fatal("PlanGraftSessionExternalPrefix must be strictly read-only")
			}

			if plan.Status != tc.wantStatus {
				t.Fatalf("plan.Status = %q, want %q (plan=%+v)", plan.Status, tc.wantStatus, plan)
			}
			if plan.Side != tc.wantSide {
				t.Fatalf("plan.Side = %q, want %q", plan.Side, tc.wantSide)
			}
			if plan.ReasonCode != tc.wantReasonCode {
				t.Fatalf("plan.ReasonCode = %q, want %q", plan.ReasonCode, tc.wantReasonCode)
			}
			if plan.Grafted != tc.wantGrafted {
				t.Fatalf("plan.Grafted = %d, want %d", plan.Grafted, tc.wantGrafted)
			}

			// 立即执行真实合并并逐一核对同源一致性。
			rep, execErr := GraftSessionExternalPrefix(tc.mainPath, tc.backupPath)
			switch plan.Status {
			case ExternalPrefixGraftMergeable:
				if execErr != nil {
					t.Fatalf("plan said mergeable, but actual graft failed: %v", execErr)
				}
				if rep.Grafted != plan.Grafted {
					t.Fatalf("actual grafted = %d, want plan.Grafted = %d", rep.Grafted, plan.Grafted)
				}
				// 合并后再干跑应立即转为 covered（幂等）。
				post := PlanGraftSessionExternalPrefix(tc.mainPath, tc.backupPath)
				if post.Status != ExternalPrefixGraftCovered || post.Grafted != 0 {
					t.Fatalf("post-merge plan = %+v, want covered with grafted=0", post)
				}
			case ExternalPrefixGraftCovered:
				if execErr != nil {
					t.Fatalf("plan said covered, but actual graft failed: %v", execErr)
				}
				if rep.Grafted != 0 {
					t.Fatalf("covered graft reported Grafted=%d, want 0", rep.Grafted)
				}
			case ExternalPrefixGraftBlocked:
				if execErr == nil {
					t.Fatalf("plan said blocked (%s), but actual graft succeeded: %+v", plan.ReasonCode, rep)
				}
				if !strings.Contains(execErr.Error(), plan.ReasonDetail) {
					t.Fatalf("actual error %q does not match plan.ReasonDetail %q", execErr.Error(), plan.ReasonDetail)
				}
			}
		})
	}
}

func appendCorruptEventLine(t *testing.T, transcriptPath string) {
	t.Helper()
	f, err := os.OpenFile(store.SessionEventLog(transcriptPath), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open event log %s: %v", transcriptPath, err)
	}
	defer f.Close()
	if _, err := f.WriteString("{corrupt-event-record\n"); err != nil {
		t.Fatalf("corrupt event log %s: %v", transcriptPath, err)
	}
}
