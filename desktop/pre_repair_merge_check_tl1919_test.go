package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/agent"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl1919 桌面侧同源一致性测试：
// 覆盖全部形态（可合并 / 已含全部历史 / backup-damaged / owner-damaged /
// backup-unreadable / transcript-missing / orphan / owner-archived / unrelated /
// outside-session-dirs），逐一断言 CheckPreRepairMergeability 与随后
// MergePreRepairBackup 执行结果严格 1:1 一致。
func TestTL1919CheckPreRepairMergeabilityParityWithMerge(t *testing.T) {
	sessions := stagePreRepairFixture(t)
	app := &App{registry: desktopremote.NewRegistry()}

	// 1. 可合并
	mergeableDir := seedMergeFixture(t, sessions, "mergeable")

	// 2. 已含全部历史（covered）
	coveredOwner := filepath.Join(sessions, "covered.jsonl")
	coveredSess := agent.NewSession("sys")
	coveredSess.Add(provider.Message{Role: provider.RoleUser, Content: "A shared"})
	coveredSess.Add(provider.Message{Role: provider.RoleAssistant, Content: "B shared"})
	coveredSess.Add(provider.Message{Role: provider.RoleUser, Content: "C newer"})
	if err := coveredSess.Save(coveredOwner); err != nil {
		t.Fatal(err)
	}
	coveredDir := filepath.Join(sessions, "covered.pre-repair-20261110T010000")
	if err := os.MkdirAll(coveredDir, 0o755); err != nil {
		t.Fatal(err)
	}
	coveredBackup := agent.NewSession("sys")
	coveredBackup.Add(provider.Message{Role: provider.RoleUser, Content: "A shared"})
	coveredBackup.Add(provider.Message{Role: provider.RoleAssistant, Content: "B shared"})
	if err := coveredBackup.Save(filepath.Join(coveredDir, "covered.jsonl")); err != nil {
		t.Fatal(err)
	}

	// 3. backup-damaged
	bdDir := seedMergeFixture(t, sessions, "bdam")
	corruptEventLog(t, filepath.Join(bdDir, "bdam.jsonl"))

	// 4. owner-damaged
	odDir := seedMergeFixture(t, sessions, "odam")
	corruptEventLog(t, filepath.Join(sessions, "odam.jsonl"))

	// 5. backup-unreadable（仅损毁备份转录且无事件日志可回放）
	buDir := seedMergeFixture(t, sessions, "bunread")
	_ = os.Remove(store.SessionEventLog(filepath.Join(buDir, "bunread.jsonl")))
	if err := os.WriteFile(filepath.Join(buDir, "bunread.jsonl"), []byte("{not-valid-jsonl\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 6. transcript-missing
	tmDir := seedMergeFixture(t, sessions, "tmissing")
	if err := os.Remove(filepath.Join(tmDir, "tmissing.jsonl")); err != nil {
		t.Fatal(err)
	}

	// 7. orphan
	orphanDir := seedMergeFixture(t, sessions, "orphan1919")
	if err := os.Remove(filepath.Join(sessions, "orphan1919.jsonl")); err != nil {
		t.Fatal(err)
	}

	// 8. owner-archived
	archOrig := seedMergeFixture(t, sessions, "arch1919")
	bucket := filepath.Join(sessions, ".trash", "arch1919.jsonl-deleted-1")
	if err := os.MkdirAll(bucket, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(sessions, "arch1919.jsonl"), filepath.Join(bucket, "arch1919.jsonl")); err != nil {
		t.Fatal(err)
	}
	archDir := filepath.Join(bucket, filepath.Base(archOrig))
	if err := os.Rename(archOrig, archDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucket, sessionTrashMetaFile), []byte(`{"key":"arch1919.jsonl","deletedAt":1729000000000}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 9. 血缘形态+零内容重合（tl2004 语义：原 unrelated 判定升级）——同 stem
	// +合法 stamp 备份目录旁侧有活宿主 = 血缘声明成立，无锚走血缘通道，内容
	// 级校验（id 零冲突+衔接点时间线）通过 → mergeable。真无关（非备份目录
	// 形态）的拒绝由 agent 层对偶钉住（TestTl2004NonBackupShapeUnrelatedStaysBlocked）。
	unrelOwner := filepath.Join(sessions, "unrel1919.jsonl")
	unrelOwnerSess := agent.NewSession("sys")
	unrelOwnerSess.Add(provider.Message{Role: provider.RoleUser, Content: "owner topic A"})
	unrelOwnerSess.Add(provider.Message{Role: provider.RoleAssistant, Content: "owner reply B"})
	if err := unrelOwnerSess.Save(unrelOwner); err != nil {
		t.Fatal(err)
	}
	unrelDir := filepath.Join(sessions, "unrel1919.pre-repair-20261110T010000")
	if err := os.MkdirAll(unrelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unrelBackup := agent.NewSession("sys")
	unrelBackup.Add(provider.Message{Role: provider.RoleUser, Content: "totally unrelated"})
	unrelBackup.Add(provider.Message{Role: provider.RoleAssistant, Content: "totally unrelated reply"})
	if err := unrelBackup.Save(filepath.Join(unrelDir, "unrel1919.jsonl")); err != nil {
		t.Fatal(err)
	}

	// 10. outside-session-dirs
	outsideDir := seedMergeFixture(t, t.TempDir(), "outside1919")

	cases := []struct {
		name       string
		dir        string
		wantStatus string
		wantSide   string
		wantReason string
	}{
		{name: "mergeable", dir: mergeableDir, wantStatus: "mergeable"},
		{name: "covered", dir: coveredDir, wantStatus: "covered"},
		{name: "backup-damaged", dir: bdDir, wantStatus: "blocked", wantSide: "backup", wantReason: "backup-damaged"},
		{name: "owner-damaged", dir: odDir, wantStatus: "blocked", wantSide: "owner", wantReason: "owner-damaged"},
		{name: "backup-unreadable", dir: buDir, wantStatus: "blocked", wantSide: "backup", wantReason: "backup-unreadable"},
		{name: "transcript-missing", dir: tmDir, wantStatus: "blocked", wantSide: "backup", wantReason: "transcript-missing"},
		{name: "orphan", dir: orphanDir, wantStatus: "blocked", wantSide: "owner", wantReason: "orphan"},
		{name: "owner-archived", dir: archDir, wantStatus: "blocked", wantSide: "owner", wantReason: "owner-archived"},
		{name: "kinship-unrelated-content", dir: unrelDir, wantStatus: "mergeable"},
		{name: "outside-session-dirs", dir: outsideDir, wantStatus: "blocked", wantSide: "backup", wantReason: "outside-session-dirs"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check, err := app.CheckPreRepairMergeability(tc.dir)
			if err != nil {
				t.Fatalf("CheckPreRepairMergeability error: %v", err)
			}
			if check.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (check=%+v)", check.Status, tc.wantStatus, check)
			}
			if check.Side != tc.wantSide {
				t.Fatalf("side = %q, want %q", check.Side, tc.wantSide)
			}
			if check.ReasonCode != tc.wantReason {
				t.Fatalf("reasonCode = %q, want %q", check.ReasonCode, tc.wantReason)
			}

			view, mergeErr := app.MergePreRepairBackup(tc.dir)
			switch check.Status {
			case "mergeable":
				if mergeErr != nil {
					t.Fatalf("check said mergeable, but MergePreRepairBackup failed: %v", mergeErr)
				}
				if !view.Merged || view.Grafted != check.Grafted {
					t.Fatalf("merge view = %+v, want Merged=true Grafted=%d", view, check.Grafted)
				}
				// 合并后再扫必须刷新为 covered
				after, aerr := app.CheckPreRepairMergeability(tc.dir)
				if aerr != nil {
					t.Fatalf("post-merge check error: %v", aerr)
				}
				if after.Status != "covered" || after.Grafted != 0 {
					t.Fatalf("post-merge check = %+v, want covered with grafted=0", after)
				}
			case "covered":
				if mergeErr != nil {
					t.Fatalf("check said covered, but MergePreRepairBackup failed: %v", mergeErr)
				}
				if view.Merged || view.Grafted != 0 {
					t.Fatalf("merge view = %+v, want Merged=false Grafted=0", view)
				}
			case "blocked":
				if mergeErr == nil {
					t.Fatalf("check said blocked (%s), but MergePreRepairBackup succeeded: %+v", check.ReasonCode, view)
				}
				if check.ReasonDetail == "" || !strings.Contains(mergeErr.Error(), check.ReasonDetail) {
					t.Fatalf("mergeErr %q does not correspond to check.ReasonDetail %q", mergeErr.Error(), check.ReasonDetail)
				}
			}
		})
	}
}

// tl1919 批量性能读数（47 项混合形态基准；合成小样本供单测测速，真实大会话耗时以装机实测为准）。
func TestTL1919CheckPreRepairMergeability47ItemsTiming(t *testing.T) {
	sessions := stagePreRepairFixture(t)
	app := &App{registry: desktopremote.NewRegistry()}

	const total = 47
	dirs := make([]string, 0, total)
	for i := 0; i < total; i++ {
		stem := fmt.Sprintf("batch%02d", i)
		dir := seedMergeFixture(t, sessions, stem)
		switch i % 4 {
		case 0: // mergeable
		case 1: // covered (merge once now or build covered)
			if _, err := app.MergePreRepairBackup(dir); err != nil {
				t.Fatalf("seed covered %d: %v", i, err)
			}
		case 2: // orphan
			if err := os.Remove(filepath.Join(sessions, stem+".jsonl")); err != nil {
				t.Fatal(err)
			}
		case 3: // backup-damaged
			corruptEventLog(t, filepath.Join(dir, stem+".jsonl"))
		}
		dirs = append(dirs, dir)
	}

	start := time.Now()
	counts := map[string]int{}
	for _, dir := range dirs {
		verdict, err := app.CheckPreRepairMergeability(dir)
		if err != nil {
			t.Fatalf("check %s: %v", dir, err)
		}
		counts[verdict.Status]++
	}
	elapsed := time.Since(start)
	t.Logf("tl1919 47-item synthetic dry-run scan: %v (mergeable=%d, covered=%d, blocked=%d)",
		elapsed, counts["mergeable"], counts["covered"], counts["blocked"])

	if counts["mergeable"] != 12 || counts["covered"] != 12 || counts["blocked"] != 23 {
		t.Fatalf("unexpected 47-item counts = %+v, want mergeable=12 covered=12 blocked=23", counts)
	}
}

func corruptEventLog(t *testing.T, transcriptPath string) {
	t.Helper()
	f, err := os.OpenFile(store.SessionEventLog(transcriptPath), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open event log %s: %v", transcriptPath, err)
	}
	defer f.Close()
	if _, err := f.WriteString("{corrupt event record\n"); err != nil {
		t.Fatalf("write corrupt event %s: %v", transcriptPath, err)
	}
}
