package main

// tl1287⑤: 清理迁移备份的后端单测。
//
// 覆盖两条硬前提里可在包内验证的部分：清单按时间倒序、保留最近一份、
// run 现算清单并以 plan 时刻无关的方式删除。「迁移未归零拒绝清理」分支的
// 输入是 ScanEventLogMigration 的 pending/active 统计（其 fixtures 在
// internal/agent 包内，此处不重复造第二个 schema-2 真相源），本文件只验证
// 无 schema-2 会话时的归零通路。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/agent"
)

func writeDagbak(t *testing.T, path string, size int, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestEventLogBackupCleanupScanSortsNewestFirst(t *testing.T) {
	root := t.TempDir()
	base := time.Unix(1793000000, 0)
	old := filepath.Join(root, "proj", "sessions", "a.events.jsonl.dagbak-tl1227")
	mid := filepath.Join(root, "proj", "sessions", "b.events.jsonl.dagbak-tl1227")
	// 自愈快照树内的备份同样入列（同属迁移备份、同占体量）。
	inSnap := filepath.Join(root, "proj", "sessions", "c.pre-repair-20261030T000000", "c.events.jsonl.dagbak-tl1227")
	writeDagbak(t, old, 10, base)
	writeDagbak(t, mid, 20, base.Add(2*time.Hour))
	writeDagbak(t, inSnap, 40, base.Add(1*time.Hour))
	// 非 dagbak 文件不入列。
	if err := os.WriteFile(filepath.Join(root, "proj", "sessions", "a.events.jsonl"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	backups, err := eventLogBackupCleanupScan(root)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(backups) != 3 {
		t.Fatalf("backups = %d (%v), want 3", len(backups), backups)
	}
	if backups[0].Path != mid || backups[1].Path != inSnap || backups[2].Path != old {
		t.Fatalf("order must be newest first, got %v", backups)
	}
	if backups[0].Bytes != 20 || backups[2].Bytes != 10 {
		t.Fatalf("bytes not reported per file: %+v", backups)
	}
}

// TestEventLogBackupCleanupPlanAndRun 保住「check 归零 + 保留最近一份 + 倒序删」
// 的端到端语义：plan 给出将删清单与体量，run 真删且最近一份幸存。
func TestEventLogBackupCleanupPlanAndRun(t *testing.T) {
	t.Setenv("REASONIX_STATE_HOME", t.TempDir())
	root := filepath.Join(eventLogMigrationProjectsRoot(), "proj", "sessions")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	base := time.Unix(1793000000, 0)
	older := filepath.Join(root, "s1.events.jsonl.dagbak-tl1227")
	older2 := filepath.Join(root, "s2.events.jsonl.dagbak-tl1227")
	keep := filepath.Join(root, "s3.events.jsonl.dagbak-tl1227")
	writeDagbak(t, older, 100, base)
	writeDagbak(t, older2, 200, base.Add(time.Hour))
	writeDagbak(t, keep, 400, base.Add(2*time.Hour))

	app := &App{}
	plan := app.PlanEventLogBackupCleanup()
	if plan.Error != "" {
		t.Fatalf("plan error: %s", plan.Error)
	}
	if plan.RemainingMigrations != 0 {
		t.Fatalf("no schema-2 session exists, remaining = %d, want 0", plan.RemainingMigrations)
	}
	if plan.KeepPath != keep || plan.KeepBytes != 400 {
		t.Fatalf("keep = %s (%d), want the newest %s (400)", plan.KeepPath, plan.KeepBytes, keep)
	}
	if len(plan.Deletable) != 2 || plan.DeleteBytes != 300 {
		t.Fatalf("deletable = %d (%d bytes), want 2 (300)", len(plan.Deletable), plan.DeleteBytes)
	}
	// 确认弹层清单必须从新到旧展示（删除顺序与此一致）。
	if plan.Deletable[0].Path != older2 || plan.Deletable[1].Path != older {
		t.Fatalf("deletable order must be newest first: %v", plan.Deletable)
	}

	run, err := app.RunEventLogBackupCleanup()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Deleted != 2 || run.DeletedBytes != 300 || run.Failed != 0 {
		t.Fatalf("run = %+v, want deleted 2 / 300 bytes / 0 failed", run)
	}
	if run.KeptPath != keep {
		t.Fatalf("kept %s, want %s", run.KeptPath, keep)
	}
	// tl1573-r2 缺陷③：逐行结局——保留份首行，其余按删除顺序（时间从新到旧），
	// 每行带体积/时间；行数=备份总数，不得有 nil（JSON null 会崩前端表格）。
	if run.Rows == nil {
		t.Fatal("run.Rows must be an empty slice, never nil (nil marshals as JSON null)")
	}
	if len(run.Rows) != 3 {
		t.Fatalf("rows = %d, want 3 (kept + 2 deleted)", len(run.Rows))
	}
	if run.Rows[0].Path != keep || run.Rows[0].Outcome != "kept" || run.Rows[0].Bytes != 400 {
		t.Fatalf("row[0] = %+v, want the kept newest (%s, 400)", run.Rows[0], keep)
	}
	if run.Rows[1].Path != older2 || run.Rows[1].Outcome != "deleted" || run.Rows[1].Bytes != 200 {
		t.Fatalf("row[1] = %+v, want older2 deleted (200)", run.Rows[1])
	}
	if run.Rows[2].Path != older || run.Rows[2].Outcome != "deleted" || run.Rows[2].Bytes != 100 {
		t.Fatalf("row[2] = %+v, want older deleted (100)", run.Rows[2])
	}
	for i, row := range run.Rows {
		if row.ModifiedAt == 0 {
			t.Fatalf("row[%d] carries no modifiedAt (the result table needs the time column)", i)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("the newest backup must survive: %v", err)
	}
	for _, gone := range []string{older, older2} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s should be deleted (stat err=%v)", gone, err)
		}
	}
}

// TestEventLogBackupCleanupRefusesWhenMigrationBusy 只验证与迁移的互斥 CAS 分支
// （迁移未归零的拒绝分支依赖 ScanEventLogMigration 的 schema-2 fixtures，见文件头）。
func TestEventLogBackupCleanupRefusesWhenMigrationBusy(t *testing.T) {
	if !eventLogMigrationRunning.CompareAndSwap(false, true) {
		t.Fatal("failed to take the idle eventLogMigrationRunning flag")
	}
	defer eventLogMigrationRunning.Store(false)
	app := &App{}
	if _, err := app.RunEventLogBackupCleanup(); err == nil {
		t.Fatal("cleanup must refuse while a migration holds the flag")
	}
}

// TestDagBackupSuffixStillAgentOwned 防止 desktop 侧另立后缀字面量——备份
// 后缀的唯一事实源在 internal/agent（回滚指引、读端 probe 都认它）。
func TestDagBackupSuffixStillAgentOwned(t *testing.T) {
	if agent.SessionEventLogMigrationBackupSuffix != ".dagbak-tl1227" {
		t.Fatalf("backup suffix moved: %q", agent.SessionEventLogMigrationBackupSuffix)
	}
}

// TestEventLogMigrationScanAndRunSessionsNotNil（tl1573-r2 缺陷①）：Go nil slice 经
// Wails 序列化成 JSON `null`，前端对 sessions 的 filter/some 在 null 上直接崩
// （用户实测「扫描后页面加载失败」）。钉死 wire 契约：零命中/零目标时 scan 与
// run 的 Sessions 都必须是空切片而非 nil。
func TestEventLogMigrationScanAndRunSessionsNotNil(t *testing.T) {
	t.Setenv("REASONIX_STATE_HOME", t.TempDir())
	app := &App{}
	scan := app.ScanEventLogMigration()
	if scan.Sessions == nil {
		t.Fatal("scan.Sessions must be an empty slice, never nil (nil marshals as JSON null and crashes the frontend render)")
	}
	run, _ := app.RunEventLogMigration()
	// 空库（projects 根不存在）会走 collect 错误分支——错误返回的 view 同样
	// 携带非 nil Sessions（错误态的 wire 形态一并钉住）。
	if run.Sessions == nil {
		t.Fatal("run.Sessions must be an empty slice, never nil (nil marshals as JSON null and crashes the frontend render); error path included")
	}
}

// TestEventLogBackupCleanupScanEmptyRootReturnsEmptySlice（tl1573-r2 缺陷①）：零备份
// 时 eventLogBackupCleanupScan 不得返回 nil——plan view 的 Backups 直接赋值会把 nil
// 带给前端（JSON `null`）。
func TestEventLogBackupCleanupScanEmptyRootReturnsEmptySlice(t *testing.T) {
	backups, err := eventLogBackupCleanupScan(t.TempDir())
	if err != nil {
		t.Fatalf("scan on an empty root: %v", err)
	}
	if backups == nil {
		t.Fatal("scan must return an empty slice, never nil (nil marshals as JSON null)")
	}
}
