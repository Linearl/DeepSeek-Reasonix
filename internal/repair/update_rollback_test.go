package repair

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestFileUpdateRollbackCompensatesOnPartialFailure pins the release-unit
// contract: when restoring a later binary fails, the already-restored ones are
// renamed back so the install stays a coherent new-version unit (never mixed),
// the pending transaction survives, and a later rollback attempt succeeds.
func TestFileUpdateRollbackCompensatesOnPartialFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	added := filepath.Join(dir, "reasonix-update-helper.exe")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	for path, content := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := PrepareFileUpdate("v1", "v2", target, added, guard)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{target: "new-desktop", guard: "new-guard", added: "new-helper"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	originalPublish := rollbackPublishStage
	rollbackPublishStage = func(oldpath, newpath string) error {
		if strings.HasPrefix(oldpath, guard+".reasonix-rollback-stage-") && newpath == guard {
			return errors.New("injected rename failure")
		}
		return renameRepairNodeNoReplace(oldpath, newpath)
	}
	t.Cleanup(func() { rollbackPublishStage = originalPublish })

	result, err := RollbackPendingUpdateExact(tx)
	if err == nil {
		t.Fatal("rollback with injected failure should error")
	}
	if result.RolledBack {
		t.Fatalf("rollback result = %+v", result)
	}
	if result.MixedInstall {
		t.Fatalf("compensated rollback must not report a mixed install: %+v", result)
	}
	for path, want := range map[string]string{target: "new-desktop", guard: "new-guard", added: "new-helper"} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("compensated %s = %q, want %q", filepath.Base(path), got, want)
		}
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, "*.reasonix-rollback-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("rollback left staging files behind: %v (err=%v)", leftovers, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("pending update must survive a failed rollback for a retry")
	}

	rollbackPublishStage = originalPublish
	retry, err := RollbackPendingUpdateExact(tx)
	if err != nil {
		t.Fatal(err)
	}
	if !retry.RolledBack {
		t.Fatalf("retry result = %+v", retry)
	}
	for path, want := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("retried %s = %q, want %q", filepath.Base(path), got, want)
		}
	}
	if _, err := os.Stat(added); !os.IsNotExist(err) {
		t.Fatalf("new-release-only helper survived retried rollback: %v", err)
	}
}

func TestFileUpdateRollbackRejectsStageChangedDuringPublish(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}

	originalPublish := rollbackPublishStage
	rollbackPublishStage = func(stage, destination string) error {
		if err := os.WriteFile(stage, []byte("tampered"), 0o700); err != nil {
			return err
		}
		return renameRepairNodeNoReplace(stage, destination)
	}
	t.Cleanup(func() { rollbackPublishStage = originalPublish })

	result, err := RollbackPendingUpdateExact(tx)
	if err == nil || result.RolledBack || result.MixedInstall {
		t.Fatalf("rollback = %+v, %v; want compensated hash rejection", result, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("compensated target = %q, %v; want pre-rollback bytes", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("failed rollback removed pending transaction")
	}
}

func TestFileUpdateRollbackPreservesAsideReplacedBeforeCleanup(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}

	originalPublish := rollbackPublishStage
	rollbackPublishStage = func(oldpath, newpath string) error {
		if err := renameRepairNodeNoReplace(oldpath, newpath); err != nil {
			return err
		}
		return os.WriteFile(newpath+".reasonix-rollback-aside", []byte("concurrent-aside"), 0o700)
	}
	t.Cleanup(func() { rollbackPublishStage = originalPublish })

	result, err := RollbackPendingUpdateExact(tx)
	if err != nil || !result.RolledBack {
		t.Fatalf("rollback = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("restored target = %q, %v", got, err)
	}
	aside := target + ".reasonix-rollback-aside"
	if got, err := os.ReadFile(aside); err != nil || string(got) != "concurrent-aside" {
		t.Fatalf("concurrent aside = %q, %v", got, err)
	}
}

func TestFileUpdateRollbackCompensationPreservesRecreatedTarget(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	for path, content := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := PrepareFileUpdate("v1", "v2", target, guard)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{target: "new-desktop", guard: "new-guard"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	originalPublish := rollbackPublishStage
	rollbackPublishStage = func(oldpath, newpath string) error {
		if newpath == guard {
			if err := os.WriteFile(target, []byte("concurrent"), 0o700); err != nil {
				return err
			}
			return errors.New("injected publish failure")
		}
		return renameRepairNodeNoReplace(oldpath, newpath)
	}
	t.Cleanup(func() { rollbackPublishStage = originalPublish })

	result, err := RollbackPendingUpdateExact(tx)
	if err == nil || !result.MixedInstall || result.RolledBack {
		t.Fatalf("rollback = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "concurrent" {
		t.Fatalf("concurrent target = %q, %v", got, err)
	}
	aside := target + ".reasonix-rollback-aside"
	if got, err := os.ReadFile(aside); err != nil || string(got) != "new-desktop" {
		t.Fatalf("retained pre-rollback target = %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("failed compensation removed pending transaction")
	}
}

func TestFileUpdateRollbackRetryPreservesRetainedNewBinary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	for path, content := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := PrepareFileUpdate("v1", "v2", target, guard)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{target: "new-desktop", guard: "new-guard"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate a process crash after the first old binary was installed but
	// before its retained new-version aside was removed.
	targetAside := target + ".reasonix-rollback-aside"
	if err := os.Rename(target, targetAside); err != nil {
		t.Fatal(err)
	}
	if _, err := copyFileWithHashCreate(tx.Files[0].BackupPath, target, 0o700); err != nil {
		t.Fatal(err)
	}

	originalPublish := rollbackPublishStage
	rollbackPublishStage = func(oldpath, newpath string) error {
		if strings.HasPrefix(oldpath, guard+".reasonix-rollback-stage-") && newpath == guard {
			return errors.New("injected rename failure")
		}
		return renameRepairNodeNoReplace(oldpath, newpath)
	}
	t.Cleanup(func() { rollbackPublishStage = originalPublish })

	result, err := RollbackPendingUpdateExact(tx)
	if err == nil || !result.MixedInstall || result.RolledBack {
		t.Fatalf("compensated crash retry = %+v, %v", result, err)
	}
	for path, want := range map[string]string{target: "old-desktop", guard: "new-guard"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("compensated %s = %q (%v), want %q", filepath.Base(path), got, err, want)
		}
	}
	if got, err := os.ReadFile(targetAside); err != nil || string(got) != "new-desktop" {
		t.Fatalf("untrusted inherited aside was consumed: %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("failed crash retry removed pending transaction")
	}

	rollbackPublishStage = originalPublish
	retry, err := RollbackPendingUpdateExact(tx)
	if err != nil || !retry.RolledBack {
		t.Fatalf("retry after compensation = %+v, %v", retry, err)
	}
	for path, want := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("retried %s = %q (%v), want %q", filepath.Base(path), got, err, want)
		}
	}
}

func TestFileUpdateRollbackRechecksWholeReleaseUnitBeforeCommit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	for path, body := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := PrepareFileUpdate("v1", "v2", target, guard)
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{target: "new-desktop", guard: "new-guard"} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	originalSwap := rollbackSwapRename
	injected := false
	rollbackSwapRename = func(oldPath, newPath string) error {
		if !injected && oldPath == guard && newPath == guard+".reasonix-rollback-aside" {
			injected = true
			if err := os.WriteFile(target, []byte("uncooperative-after-first-publish"), 0o700); err != nil {
				return err
			}
		}
		return renameRepairNodeNoReplace(oldPath, newPath)
	}
	t.Cleanup(func() { rollbackSwapRename = originalSwap })

	result, err := RollbackPendingUpdateExact(tx)
	if err == nil || !strings.Contains(err.Error(), "verify restored release unit") {
		t.Fatalf("rollback error = %v, want final release-unit verification", err)
	}
	if !injected {
		t.Fatal("test did not mutate the first restored member")
	}
	if !result.MixedInstall {
		t.Fatalf("uncooperative drift was not reported as mixed: %+v", result)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "uncooperative-after-first-publish" {
		t.Fatalf("uncooperative target was overwritten: %q, %v", got, err)
	}
	if got, err := os.ReadFile(guard); err != nil || string(got) != "new-guard" {
		t.Fatalf("cooperative sibling was not compensated: %q, %v", got, err)
	}
	if got, err := os.ReadFile(target + ".reasonix-rollback-aside"); err != nil || string(got) != "new-desktop" {
		t.Fatalf("prior target recovery material was not preserved: %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("failed release-unit verification removed pending state")
	}
}
func TestRollbackReportsPendingCleanupFailureAndRemainsRetryable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}

	originalRemove := removePendingUpdateFile
	removePendingUpdateFile = func(string) error { return errors.New("injected remove failure") }
	t.Cleanup(func() { removePendingUpdateFile = originalRemove })
	result, err := RollbackPendingUpdateExact(tx)
	if err == nil || !result.RolledBack || !strings.Contains(err.Error(), "clear pending transaction") {
		t.Fatalf("rollback cleanup failure = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("restored target after cleanup failure = %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("injected cleanup failure unexpectedly removed pending transaction")
	}

	removePendingUpdateFile = originalRemove
	retry, err := RollbackPendingUpdateExact(tx)
	if err != nil || !retry.RolledBack {
		t.Fatalf("retry after cleanup failure = %+v, %v", retry, err)
	}
	if PendingUpdateExists() {
		t.Fatal("retry left pending transaction")
	}
}

// TestFileUpdateRollbackStageFailureLeavesInstallUntouched pins that a failure
// while staging (before any binary is swapped) leaves the live release unit
// exactly as it was.
func TestFileUpdateRollbackStageFailureLeavesInstallUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	for path, content := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := PrepareFileUpdate("v1", "v2", target, guard)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{target: "new-desktop", guard: "new-guard"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	originalCopy := rollbackStageCopy
	rollbackStageCopy = func(src, dst string, mode os.FileMode) (string, error) {
		if strings.HasPrefix(dst, guard+".reasonix-rollback-stage-") {
			return "", errors.New("injected copy failure")
		}
		return copyFileWithHashCreate(src, dst, mode)
	}
	t.Cleanup(func() { rollbackStageCopy = originalCopy })

	result, err := RollbackPendingUpdateExact(tx)
	if err == nil {
		t.Fatal("rollback with injected stage failure should error")
	}
	if result.RolledBack || result.MixedInstall {
		t.Fatalf("rollback result = %+v", result)
	}
	for path, want := range map[string]string{target: "new-desktop", guard: "new-guard"} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want untouched %q", filepath.Base(path), got, want)
		}
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, "*.reasonix-rollback-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("stage failure left staging files behind: %v (err=%v)", leftovers, err)
	}
}

func TestPrepareFileUpdateDoesNotOverwriteLegacyBackupName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(home, "repair", "updates")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyBackup := filepath.Join(backupDir, "reasonix-desktop.previous")
	if err := os.WriteFile(legacyBackup, []byte("unowned"), 0o600); err != nil {
		t.Fatal(err)
	}

	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if tx.BackupPath == legacyBackup {
		t.Fatal("new transaction reused the legacy fixed backup path")
	}
	if got, err := os.ReadFile(legacyBackup); err != nil || string(got) != "unowned" {
		t.Fatalf("legacy backup was overwritten: %q, %v", got, err)
	}
	if got, err := os.ReadFile(tx.BackupPath); err != nil || string(got) != "old" {
		t.Fatalf("transaction backup = %q, %v", got, err)
	}
}

func TestFileUpdateRollbackBypassesAndPreservesCrashedStage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}
	stage := target + ".reasonix-rollback-stage-crashed"
	if err := os.WriteFile(stage, []byte("unowned-stage"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := RollbackPendingUpdateExact(tx)
	if err != nil || !result.RolledBack || result.MixedInstall {
		t.Fatalf("rollback with crashed stage = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("restored target = %q, %v", got, err)
	}
	if got, err := os.ReadFile(stage); err != nil || string(got) != "unowned-stage" {
		t.Fatalf("preexisting stage was overwritten: %q, %v", got, err)
	}
	if PendingUpdateExists() {
		t.Fatal("successful rollback left pending recovery state")
	}
}

func TestRecordClaimedFileUpdateInstalledKeepsPendingPublicDuringSidecarCommit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}
	concurrent := *prepared
	concurrent.FromVersion = "concurrent"
	originalHook := installedUpdateAfterCreate
	var hookErr error
	var pendingBeforeRewrite *UpdateTransaction
	installedUpdateAfterCreate = func(string) {
		pendingBeforeRewrite, hookErr = ReadPendingUpdate()
		if hookErr == nil {
			hookErr = overwritePendingUpdateForTest(&concurrent)
		}
	}
	t.Cleanup(func() { installedUpdateAfterCreate = originalHook })

	if _, err := RecordClaimedFileUpdateInstalled(prepared, fileUpdateInstallReceiptsForTest(t, prepared)...); err == nil {
		t.Fatal("record installed update overwrote a concurrent pending rewrite")
	}
	if hookErr != nil {
		t.Fatalf("write concurrent pending transaction: %v", hookErr)
	}
	if pendingBeforeRewrite == nil || UpdateTransactionID(pendingBeforeRewrite) != UpdateTransactionID(prepared) {
		t.Fatalf("public pending transaction disappeared during sidecar commit: %+v", pendingBeforeRewrite)
	}
	current, err := ReadPendingUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if current.FromVersion != "concurrent" {
		t.Fatalf("public pending transaction = %+v", current)
	}
	if _, err := os.Stat(installedFileUpdateStatePath(prepared)); err != nil {
		t.Fatalf("transaction recovery sidecar was not retained: %v", err)
	}
}

func TestMarkUpdateHealthyRechecksReleaseUnitAfterPendingDisplacement(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}
	recorded, err := RecordClaimedFileUpdateInstalled(prepared, fileUpdateInstallReceiptsForTest(t, prepared)...)
	if err != nil {
		t.Fatal(err)
	}
	originalHook := updateCleanupAfterRename
	var hookErr error
	updateCleanupAfterRename = func(path, _ string) {
		if path == PendingUpdatePath() {
			hookErr = os.WriteFile(target, []byte("concurrent"), 0o700)
		}
	}
	t.Cleanup(func() { updateCleanupAfterRename = originalHook })

	if err := MarkUpdateHealthyExact(recorded.ToVersion, recorded.CreatedAt, UpdateTransactionID(recorded)); err == nil {
		t.Fatal("healthy commit accepted release-unit drift after pending displacement")
	}
	if hookErr != nil {
		t.Fatalf("write concurrent release file: %v", hookErr)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "concurrent" {
		t.Fatalf("concurrent release file = %q, %v", got, err)
	}
	current, err := ReadPendingUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if UpdateTransactionID(current) != UpdateTransactionID(recorded) {
		t.Fatalf("restored pending transaction = %+v", current)
	}
	if _, err := os.Stat(recorded.BackupPath); err != nil {
		t.Fatalf("healthy rejection removed rollback backup: %v", err)
	}
}

func TestMarkUpdateHealthyFailsClosedWhenPendingDisappearsBeforeCommit(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordClaimedFileUpdateInstalled(tx, fileUpdateInstallReceiptsForTest(t, tx)...); err != nil {
		t.Fatal(err)
	}

	originalHook := pendingUpdateBeforeCleanup
	var removeErr error
	pendingUpdateBeforeCleanup = func(path string) {
		removeErr = os.Remove(path)
	}
	t.Cleanup(func() { pendingUpdateBeforeCleanup = originalHook })

	if err := MarkUpdateHealthy("v2"); err == nil ||
		!strings.Contains(err.Error(), "disappeared before commit") {
		t.Fatalf("healthy commit after pending disappearance = %v", err)
	}
	if removeErr != nil {
		t.Fatalf("remove pending transaction: %v", removeErr)
	}
	if _, err := os.Stat(tx.BackupPath); err != nil {
		t.Fatalf("failed healthy commit removed rollback backup: %v", err)
	}
}

func TestFileUpdateRollbackRechecksReleaseUnitAfterPendingDisplacement(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}
	originalHook := updateCleanupAfterRename
	var hookErr error
	updateCleanupAfterRename = func(path, _ string) {
		if path == PendingUpdatePath() {
			hookErr = os.WriteFile(target, []byte("concurrent"), 0o700)
		}
	}
	t.Cleanup(func() { updateCleanupAfterRename = originalHook })

	result, err := RollbackPendingUpdateExact(tx)
	if err == nil || !result.RolledBack {
		t.Fatalf("rollback commit with late release drift = %+v, %v", result, err)
	}
	if hookErr != nil {
		t.Fatalf("write concurrent release file: %v", hookErr)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "concurrent" {
		t.Fatalf("concurrent release file = %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("late rollback drift removed pending recovery state")
	}
}

func TestRollbackPendingUpdateDirectRejectsDriftWhileWaitingForTargetLock(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("initial-new"), 0o700); err != nil {
		t.Fatal(err)
	}
	holder, err := lockRepairMutations(target)
	if err != nil {
		t.Fatal(err)
	}
	reachedTargetLock := make(chan struct{})
	originalHook := repairMutationBeforeLock
	targetKey := canonicalRepairPath(target)
	repairMutationBeforeLock = func(paths []string) {
		if len(paths) == 1 && paths[0] == targetKey {
			select {
			case <-reachedTargetLock:
			default:
				close(reachedTargetLock)
			}
		}
	}
	t.Cleanup(func() { repairMutationBeforeLock = originalHook })
	type rollbackResult struct {
		result UpdateRollbackResult
		err    error
	}
	done := make(chan rollbackResult, 1)
	go func() {
		result, err := RollbackPendingUpdateExact(tx)
		done <- rollbackResult{result: result, err: err}
	}()
	<-reachedTargetLock
	if err := os.WriteFile(target, []byte("changed-while-waiting"), 0o700); err != nil {
		t.Fatal(err)
	}
	holder()
	got := <-done
	if got.err == nil || got.result.RolledBack ||
		!strings.Contains(got.err.Error(), "preview changed since confirmation") {
		t.Fatalf("direct rollback after drift = %+v, %v", got.result, got.err)
	}
	if body, err := os.ReadFile(target); err != nil || string(body) != "changed-while-waiting" {
		t.Fatalf("drifted live target = %q, %v", body, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("rejected direct rollback removed pending transaction")
	}
}

func TestRetainUpdateRollbackNodeRetriesNameCollision(t *testing.T) {
	target := filepath.Join(t.TempDir(), "Reasonix.app")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	originalRename := rollbackSwapRename
	calls := 0
	rollbackSwapRename = func(oldPath, newPath string) error {
		calls++
		if calls == 1 {
			return os.ErrExist
		}
		return os.Rename(oldPath, newPath)
	}
	t.Cleanup(func() { rollbackSwapRename = originalRename })

	retained, err := retainUpdateRollbackNode(target, "reasonix-failed")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || !strings.Contains(retained, ".reasonix-failed-") {
		t.Fatalf("retain calls=%d path=%q", calls, retained)
	}
	if _, err := os.Stat(retained); err != nil {
		t.Fatalf("retained app bundle: %v", err)
	}
}

func TestFileUpdateRollbackPreservesLiveNodeWithoutInstalledOwnership(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("unbound-live"), 0o700); err != nil {
		t.Fatal(err)
	}

	result, err := RollbackPendingUpdateExact(tx)
	if err != nil || !result.RolledBack {
		t.Fatalf("rollback = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("restored target = %q, %v", got, err)
	}
	aside := target + ".reasonix-rollback-aside"
	if got, err := os.ReadFile(aside); err != nil || string(got) != "unbound-live" {
		t.Fatalf("unbound live node was not preserved: %q, %v", got, err)
	}
}

func TestPublishClaimedFileUpdateMemberUsesCompareAndPublish(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	claimed, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := PublishClaimedFileUpdateMemberExact(claimed, target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("published target = %q, %v", got, err)
	}
	aside := target + ".reasonix-update-aside-" + UpdateTransactionID(claimed)[:16]
	if _, err := os.Stat(aside); !os.IsNotExist(err) {
		t.Fatalf("verified prior target survived successful publish: %v", err)
	}
	current, err := ReadPendingUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(current, claimed) {
		t.Fatalf("member publish rewrote pending transaction: %+v", current)
	}
}

func TestRecordClaimedFileUpdateInstalledRejectsDriftAfterPublish(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	claimed, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishClaimedFileUpdateMemberExact(claimed, target, []byte("new"), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(target, []byte("concurrent"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordClaimedFileUpdateInstalled(claimed, receipt); err == nil ||
		!strings.Contains(err.Error(), "release unit changed while recording") {
		t.Fatalf("record after post-publish drift = %v", err)
	}
	if _, err := os.Lstat(installedFileUpdateStatePath(claimed)); !os.IsNotExist(err) {
		t.Fatalf("post-publish drift created installed sidecar: %v", err)
	}
	if !PendingUpdateExists() {
		t.Fatal("post-publish drift removed pending recovery state")
	}
}

func TestRecordClaimedFileUpdateInstalledRequiresCompletePublishReceipts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	claimed, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := RecordClaimedFileUpdateInstalled(claimed); err == nil ||
		!strings.Contains(err.Error(), "publish receipt is missing") {
		t.Fatalf("record without publish receipt = %v", err)
	}
	receipt := fileUpdateInstallReceiptsForTest(t, claimed)[0]
	if _, err := RecordClaimedFileUpdateInstalled(claimed, receipt, receipt); err == nil ||
		!strings.Contains(err.Error(), "duplicate publish receipt") {
		t.Fatalf("record with duplicate publish receipt = %v", err)
	}
	foreign := receipt
	foreign.UpdateTransactionID = strings.Repeat("0", 64)
	if _, err := RecordClaimedFileUpdateInstalled(claimed, foreign); err == nil ||
		!strings.Contains(err.Error(), "different transaction") {
		t.Fatalf("record with foreign publish receipt = %v", err)
	}
}

func TestPublishClaimedFileUpdateMemberPreservesConcurrentRecreate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	claimed, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	originalHook := fileUpdateAfterRetain
	var hookErr error
	fileUpdateAfterRetain = func(publicPath, _ string) {
		hookErr = os.WriteFile(publicPath, []byte("concurrent"), 0o700)
	}
	t.Cleanup(func() { fileUpdateAfterRetain = originalHook })

	if _, err := PublishClaimedFileUpdateMemberExact(claimed, target, []byte("new"), 0o700); err == nil {
		t.Fatal("member publish overwrote a concurrent target recreation")
	}
	if hookErr != nil {
		t.Fatalf("write concurrent target: %v", hookErr)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "concurrent" {
		t.Fatalf("concurrent target = %q, %v", got, err)
	}
	aside := target + ".reasonix-update-aside-" + UpdateTransactionID(claimed)[:16]
	if got, err := os.ReadFile(aside); err != nil || string(got) != "old" {
		t.Fatalf("verified prior target recovery material = %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("failed member publish removed pending recovery state")
	}
}

func TestPublishClaimedFileUpdateMemberRestoresPreparedFileWhenStageSwapped(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	claimed, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}

	originalHook := fileUpdateAfterRetain
	var hookErr error
	fileUpdateAfterRetain = func(_, _ string) {
		stages, err := filepath.Glob(filepath.Join(dir, ".reasonix-desktop.reasonix-update-stage-*"))
		if err != nil {
			hookErr = err
			return
		}
		if len(stages) != 1 {
			hookErr = errors.New("unexpected staged update file count")
			return
		}
		if err := os.Remove(stages[0]); err != nil {
			hookErr = err
			return
		}
		hookErr = os.WriteFile(stages[0], []byte("tampered-stage"), 0o700)
	}
	t.Cleanup(func() { fileUpdateAfterRetain = originalHook })

	_, err = PublishClaimedFileUpdateMemberExact(claimed, target, []byte("new"), 0o700)
	if err == nil || !strings.Contains(err.Error(), "installed reasonix-desktop changed") {
		t.Fatalf("stage-swapped member publish = %v", err)
	}
	if hookErr != nil {
		t.Fatalf("replace staged update: %v", hookErr)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("restored target = %q, %v", got, err)
	}
	rejected, err := filepath.Glob(target + ".reasonix-cleanup-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(rejected) != 1 {
		t.Fatalf("retained rejected files = %v", rejected)
	}
	if got, err := os.ReadFile(rejected[0]); err != nil || string(got) != "tampered-stage" {
		t.Fatalf("retained rejected file = %q, %v", got, err)
	}
	aside := target + ".reasonix-update-aside-" + UpdateTransactionID(claimed)[:16]
	if _, err := os.Lstat(aside); !os.IsNotExist(err) {
		t.Fatalf("restored prior target remained aside: %v", err)
	}
	if !PendingUpdateExists() {
		t.Fatal("stage-swapped member publish removed pending recovery state")
	}
}

func TestPublishClaimedFileUpdateMemberRejectsSameContentStageSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	claimed, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "external-new")
	if err := os.WriteFile(external, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}

	originalHook := fileUpdateAfterRetain
	var hookErr error
	fileUpdateAfterRetain = func(_, _ string) {
		stages, err := filepath.Glob(filepath.Join(dir, ".reasonix-desktop.reasonix-update-stage-*"))
		if err != nil {
			hookErr = err
			return
		}
		if len(stages) != 1 {
			hookErr = errors.New("unexpected staged update file count")
			return
		}
		if err := os.Remove(stages[0]); err != nil {
			hookErr = err
			return
		}
		hookErr = os.Symlink(external, stages[0])
	}
	t.Cleanup(func() { fileUpdateAfterRetain = originalHook })

	_, err = PublishClaimedFileUpdateMemberExact(claimed, target, []byte("new"), 0o700)
	if hookErr != nil {
		t.Skipf("replace staged update with symlink: %v", hookErr)
	}
	if err == nil || !strings.Contains(err.Error(), "installed reasonix-desktop changed") {
		t.Fatalf("symlink-swapped member publish = %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("restored target = %q, %v", got, err)
	}
	rejected, err := filepath.Glob(target + ".reasonix-cleanup-*")
	if err != nil || len(rejected) != 1 {
		t.Fatalf("retained rejected symlinks = %v, %v", rejected, err)
	}
	if got, err := os.Readlink(rejected[0]); err != nil || got != external {
		t.Fatalf("retained rejected symlink = %q, %v", got, err)
	}
	if got, err := os.ReadFile(external); err != nil || string(got) != "new" {
		t.Fatalf("external file changed = %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("symlink-swapped member publish removed pending recovery state")
	}
}

func TestFileUpdateRollbackCleansInstalledNodeBoundToTransaction(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir := t.TempDir()
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("installed"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordClaimedFileUpdateInstalled(prepared, fileUpdateInstallReceiptsForTest(t, prepared)...); err != nil {
		t.Fatal(err)
	}

	result, err := RollbackPendingUpdateExact(prepared)
	if err != nil || !result.RolledBack {
		t.Fatalf("rollback = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("restored target = %q, %v", got, err)
	}
	if _, err := os.Stat(target + ".reasonix-rollback-aside"); !os.IsNotExist(err) {
		t.Fatalf("transaction-owned installed node survived cleanup: %v", err)
	}
}
func TestAppBundleRollbackCleansReplacementBoundToStagingTree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "Reasonix.app")
	exe := filepath.Join(app, "Contents", "MacOS", "Reasonix")
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	staging, err := os.MkdirTemp("", "reasonix-mac-update-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(staging) })
	stagedApp := filepath.Join(staging, "Reasonix.app")
	stagedExe := filepath.Join(stagedApp, "Contents", "MacOS", "Reasonix")
	if err := os.MkdirAll(filepath.Dir(stagedExe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagedExe, []byte("installed"), 0o700); err != nil {
		t.Fatal(err)
	}
	backup := app + ".reasonix-update-backup"
	tx, err := PrepareAppBundleUpdateHandoff("v1", "v2", app, backup, stagedApp, staging, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(app, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("installed"), 0o700); err != nil {
		t.Fatal(err)
	}

	result, err := RollbackPendingUpdateExact(tx)
	if err != nil || !result.RolledBack {
		t.Fatalf("rollback = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(exe); err != nil || string(got) != "old" {
		t.Fatalf("restored bundle = %q, %v", got, err)
	}
	failed, err := filepath.Glob(app + ".reasonix-failed-*")
	if err != nil || len(failed) != 0 {
		t.Fatalf("transaction-owned replacement survived cleanup: %v, %v", failed, err)
	}
}
