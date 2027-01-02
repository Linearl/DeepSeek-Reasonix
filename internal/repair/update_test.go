package repair

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func fileUpdateInstallReceiptsForTest(t *testing.T, tx *UpdateTransaction) []FileUpdateInstallReceipt {
	t.Helper()
	receipts := make([]FileUpdateInstallReceipt, 0, len(tx.Files))
	for _, file := range tx.Files {
		if _, err := os.Lstat(file.TargetPath); err != nil {
			if os.IsNotExist(err) && file.MissingBefore {
				continue
			}
			t.Fatalf("inspect installed test release member %s: %v", file.TargetPath, err)
		}
		receipts = append(receipts, FileUpdateInstallReceipt{
			UpdateTransactionID: UpdateTransactionID(tx),
			TargetPath:          file.TargetPath,
			InstalledStateID:    repairPlanReleaseNodeState(file.TargetPath),
		})
	}
	return receipts
}

func TestReconcilePendingFileUpdateCancelsPreparedReleaseUnit(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}

	result, err := ReconcilePendingUpdate("v2")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Cleared || result.RolledBack || result.AwaitingHealth {
		t.Fatalf("reconcile result = %+v", result)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("prepared target changed = %q, %v", got, err)
	}
	for _, file := range tx.Files {
		if _, err := os.Stat(file.BackupPath); !os.IsNotExist(err) {
			t.Fatalf("prepared backup survived cancellation: %v", err)
		}
	}
	if PendingUpdateExists() {
		t.Fatal("pending file update survived cancellation")
	}
}

// TestReconcilePendingFileUpdateQuarantinesForeignTarget: a self-describing
// transaction whose launcher and target directories no longer match (install
// layout moved to versions\<version>\, or the old install directory is gone)
// cannot be resumed or rolled back by this installation. Leaving the marker
// blocks every future update permanently, so reconciliation quarantines it the
// same way preparation does, without touching the target or rollback material
// (#7391, #7416).
func TestReconcilePendingFileUpdateQuarantinesForeignTarget(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}

	// The install layout moved: the current launcher now lives in a different
	// directory from the transaction target.
	repairExecutable = func() (string, error) { return filepath.Join(t.TempDir(), "reasonix-guard"), nil }

	result, err := ReconcilePendingUpdate("v2")
	if err != nil {
		t.Fatalf("reconcile foreign-target transaction: %v", err)
	}
	if !result.Pending || !result.Cleared || result.RolledBack || result.AwaitingHealth {
		t.Fatalf("reconcile result = %+v", result)
	}
	if PendingUpdateExists() {
		t.Fatal("foreign-target marker survived reconciliation")
	}
	// The marker is quarantined, not deleted, and the target plus rollback
	// material are untouched.
	quarantined, err := filepath.Glob(PendingUpdatePath() + ".unusable-*")
	if err != nil || len(quarantined) != 1 {
		t.Fatalf("quarantined markers = %v, %v; want exactly one", quarantined, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("prepared target changed = %q, %v", got, err)
	}
	for _, file := range tx.Files {
		if _, err := os.Stat(file.BackupPath); err != nil {
			t.Fatalf("rollback backup disappeared: %v", err)
		}
	}
}

// TestPrepareFileUpdateQuarantinesForeignTarget: preparation must offer the
// same exit as reconciliation for a self-describing marker that is not valid
// for this installation, so callers that skip reconciliation (or reach prepare
// first) do not dead-end forever on the marker (#7391, #7416).
func TestPrepareFileUpdateQuarantinesForeignTarget(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareFileUpdate("v1", "v2", target); err != nil {
		t.Fatal(err)
	}

	// The install layout moved: the launcher now lives in a different
	// directory from the first transaction's target.
	newLauncherDir := t.TempDir()
	repairExecutable = func() (string, error) { return filepath.Join(newLauncherDir, "reasonix-guard"), nil }
	newTarget := filepath.Join(newLauncherDir, "reasonix-desktop")
	if err := os.WriteFile(newTarget, []byte("old2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareFileUpdate("v2", "v3", newTarget); err != nil {
		t.Fatalf("prepare after quarantining a foreign-target marker: %v", err)
	}
	quarantined, err := filepath.Glob(PendingUpdatePath() + ".unusable-*")
	if err != nil || len(quarantined) != 1 {
		t.Fatalf("quarantined markers = %v, %v; want exactly one", quarantined, err)
	}
}

func TestReconcileForeignQuarantineRejectsMarkerReplacement(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareFileUpdate("v1", "v2", target); err != nil {
		t.Fatal(err)
	}
	repairExecutable = func() (string, error) { return filepath.Join(t.TempDir(), "reasonix-guard"), nil }
	digest, err := pendingUpdateMarkerDigest(PendingUpdatePath())
	if err != nil {
		t.Fatal(err)
	}
	replacement := &UpdateTransaction{
		SchemaVersion: updateTransactionVersion,
		FromVersion:   "v2",
		ToVersion:     "v3",
		Platform:      "test/amd64",
		TargetKind:    "file",
		TargetPath:    target,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := overwritePendingUpdateForTest(replacement); err != nil {
		t.Fatal(err)
	}
	if _, err := quarantinePendingUpdateAfterReconcile("test", digest, true); err == nil || !strings.Contains(err.Error(), "changed while waiting") {
		t.Fatalf("quarantine after marker replacement = %v, want a replacement error", err)
	}
	if !PendingUpdateExists() {
		t.Fatal("replacement marker was quarantined")
	}
	if got := quarantinedCopies(t); len(got) != 0 {
		t.Fatalf("quarantined copies = %v, want none", got)
	}
}

func TestSelfDescribingInvalidTransactionRemainsBlocked(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	tx.BackupSHA256 = ""
	if err := overwritePendingUpdateForTest(tx); err != nil {
		t.Fatal(err)
	}
	if _, err := ReconcilePendingUpdate("v1"); err == nil || !strings.Contains(err.Error(), "backup hash is missing") {
		t.Fatalf("reconcile invalid self-describing transaction = %v, want validation failure", err)
	}
	if _, err := PrepareFileUpdate("v1", "v3", target); err == nil || !strings.Contains(err.Error(), "backup hash is missing") {
		t.Fatalf("prepare over invalid self-describing transaction = %v, want validation failure", err)
	}
	if !PendingUpdateExists() {
		t.Fatal("invalid self-describing marker was quarantined or removed")
	}
	if got := quarantinedCopies(t); len(got) != 0 {
		t.Fatalf("quarantined copies = %v, want none", got)
	}
}

func TestReconcilePendingFileUpdateLeavesBoundProbationaryReleaseUnit(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishClaimedFileUpdateMemberExact(tx, target, []byte("new"), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordClaimedFileUpdateInstalled(tx, receipt); err != nil {
		t.Fatal(err)
	}

	result, err := ReconcilePendingUpdate("v2")
	if !errors.Is(err, ErrPendingUpdateAwaitingHealth) {
		t.Fatalf("reconcile error = %v", err)
	}
	if !result.Pending || !result.AwaitingHealth || result.Cleared || result.RolledBack {
		t.Fatalf("reconcile result = %+v", result)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("probationary target changed = %q, %v", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("probationary transaction was removed")
	}
}

func TestUpdateVersionsEqualNormalizesLeadingV(t *testing.T) {
	if !UpdateVersionsEqual("1.19.7", "v1.19.7") {
		t.Fatal("expected 1.19.7 and v1.19.7 to match")
	}
	if !UpdateVersionsEqual("v1.20.0", "V1.20.0") {
		t.Fatal("expected case-insensitive v prefix normalization")
	}
	if UpdateVersionsEqual("v1.19.7", "v1.19.8") {
		t.Fatal("different versions must not match")
	}
	if UpdateVersionsEqual("", "v1") {
		t.Fatal("empty version must not match")
	}
}

func TestReconcilePendingFileUpdateCommitsStaleProbationaryReleaseUnit(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	// Do not rewrite CreatedAt: it is part of the transaction identity that
	// install-evidence binding requires. Force the stale decision instead.
	pendingUpdateHealthIsStaleOverride = func(*UpdateTransaction) bool { return true }
	t.Cleanup(func() { pendingUpdateHealthIsStaleOverride = nil })

	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishClaimedFileUpdateMemberExact(tx, target, []byte("new"), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordClaimedFileUpdateInstalled(tx, receipt); err != nil {
		t.Fatal(err)
	}

	// Version-prefix mismatch used to skip health commits; reconcile must still heal.
	result, err := ReconcilePendingUpdate("2")
	if err != nil {
		t.Fatalf("reconcile stale probationary update: %v", err)
	}
	if !result.Healthy || !result.Cleared || result.AwaitingHealth || result.Pending {
		t.Fatalf("reconcile result = %+v", result)
	}
	if PendingUpdateExists() {
		t.Fatal("stale probationary transaction survived reconcile")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("installed target changed = %q, %v", got, err)
	}
}

func TestAbandonPendingUpdateCommitsProbationaryReleaseUnit(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishClaimedFileUpdateMemberExact(tx, target, []byte("new"), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordClaimedFileUpdateInstalled(tx, receipt); err != nil {
		t.Fatal(err)
	}

	result, err := AbandonPendingUpdate("v2")
	if err != nil {
		t.Fatalf("abandon: %v", err)
	}
	if !result.Healthy || !result.Cleared {
		t.Fatalf("abandon result = %+v", result)
	}
	if PendingUpdateExists() {
		t.Fatal("pending transaction survived abandon")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("installed target changed = %q, %v", got, err)
	}
}

func TestAbandonPendingUpdateForceRetiresWhenBackupDigestBroken(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := PublishClaimedFileUpdateMemberExact(tx, target, []byte("new"), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordClaimedFileUpdateInstalled(tx, receipt); err != nil {
		t.Fatal(err)
	}

	// Corrupt backup: MarkUpdateHealthy fails; abandon must still force-retire.
	if strings.TrimSpace(tx.BackupPath) == "" {
		t.Fatal("expected prepared backup path")
	}
	if err := os.WriteFile(tx.BackupPath, []byte("corrupted-backup"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := MarkUpdateHealthy("v2"); err == nil {
		t.Fatal("MarkUpdateHealthy should fail when backup digest drifts")
	}
	if !PendingUpdateExists() {
		t.Fatal("pending transaction was removed by failed MarkUpdateHealthy")
	}

	result, err := AbandonPendingUpdate("v2")
	if err != nil {
		t.Fatalf("abandon with broken backup: %v", err)
	}
	if !result.Healthy || !result.Cleared || result.AwaitingHealth || result.Pending {
		t.Fatalf("abandon result = %+v", result)
	}
	if PendingUpdateExists() {
		t.Fatal("pending transaction survived force-retire abandon")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("installed target changed = %q, %v", got, err)
	}
}

func TestReconcilePendingFileUpdateRollsBackPublishedReleaseUnit(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareFileUpdate("v1", "v2", target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}

	result, err := ReconcilePendingUpdate("v1")
	if err != nil {
		t.Fatal(err)
	}
	if !result.RolledBack || result.Cleared || result.AwaitingHealth {
		t.Fatalf("reconcile result = %+v", result)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "old" {
		t.Fatalf("published target was not restored = %q, %v", got, err)
	}
	if PendingUpdateExists() {
		t.Fatal("pending file update survived rollback")
	}
}
func TestRollbackPendingUpdateRejectsUnexpectedVersion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(dir, "reasonix-guard"), nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	if err := os.WriteFile(target, []byte("v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareFileUpdate("v1", "v2", target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("v2"), 0o700); err != nil {
		t.Fatal(err)
	}
	result, err := rollbackPendingUpdateInvocation("v3", "", "")
	if err != nil || result.RolledBack {
		t.Fatalf("rollback = %+v, %v", result, err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "v2" {
		t.Fatalf("target = %q (%v), want v2", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("mismatched rollback removed the pending transaction")
	}
}

func TestRollbackPendingUpdateFailsClosedWhenStateLockIsUnavailable(t *testing.T) {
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

	originalAcquire := acquirePendingUpdateLock
	acquirePendingUpdateLock = func() (func(), error) {
		return nil, errors.New("injected lock failure")
	}
	t.Cleanup(func() { acquirePendingUpdateLock = originalAcquire })

	if _, err := RollbackPendingUpdateExact(tx); err == nil || !strings.Contains(err.Error(), "lock pending transaction") {
		t.Fatalf("rollback error = %v, want strict lock failure", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "new" {
		t.Fatalf("target changed without pending lock: %q (%v)", got, err)
	}
	if !PendingUpdateExists() {
		t.Fatal("pending update was removed without pending lock")
	}
}

func TestPrepareFileUpdatePreservesExistingPendingTransaction(t *testing.T) {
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
	if err := os.WriteFile(target, []byte("v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	first, err := PrepareFileUpdate("v1", "v2", target)
	if err != nil {
		t.Fatal(err)
	}
	pendingBefore, err := os.ReadFile(PendingUpdatePath())
	if err != nil {
		t.Fatal(err)
	}
	backupBefore, err := os.ReadFile(first.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("v2"), 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := PrepareFileUpdate("v2", "v3", target); err == nil ||
		!strings.Contains(err.Error(), "pending update already exists") {
		t.Fatalf("second prepare error = %v, want existing-pending rejection", err)
	}
	pendingAfter, err := os.ReadFile(PendingUpdatePath())
	if err != nil {
		t.Fatal(err)
	}
	backupAfter, err := os.ReadFile(first.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pendingAfter, pendingBefore) {
		t.Fatal("rejected prepare changed the existing pending transaction")
	}
	if !bytes.Equal(backupAfter, backupBefore) {
		t.Fatalf("rejected prepare changed rollback backup: got %q, want %q", backupAfter, backupBefore)
	}
}
func TestUpdateTransitionsRecheckPendingAfterTargetLock(t *testing.T) {
	t.Run("rollback", func(t *testing.T) {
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
		changed := *tx
		changed.FromVersion = "rewritten"
		originalHook := repairMutationBeforeLock
		var once sync.Once
		repairMutationBeforeLock = func([]string) {
			once.Do(func() {
				if err := overwritePendingUpdateForTest(&changed); err != nil {
					t.Fatal(err)
				}
			})
		}
		t.Cleanup(func() { repairMutationBeforeLock = originalHook })

		result, err := RollbackPendingUpdateExact(tx)
		if err == nil || result.RolledBack || !strings.Contains(err.Error(), "changed while waiting") {
			t.Fatalf("rollback after pending rewrite = %+v, %v", result, err)
		}
		if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
			t.Fatalf("rollback touched target after pending rewrite: %q, %v", got, err)
		}
		current, err := ReadPendingUpdate()
		if err != nil || current.FromVersion != changed.FromVersion {
			t.Fatalf("rewritten pending transaction = %+v, %v", current, err)
		}
	})

	t.Run("healthy", func(t *testing.T) {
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
		changed := *tx
		changed.FromVersion = "rewritten"
		originalHook := repairMutationBeforeLock
		var once sync.Once
		repairMutationBeforeLock = func([]string) {
			once.Do(func() {
				if err := overwritePendingUpdateForTest(&changed); err != nil {
					t.Fatal(err)
				}
			})
		}
		t.Cleanup(func() { repairMutationBeforeLock = originalHook })

		if err := MarkUpdateHealthyExact(tx.ToVersion, tx.CreatedAt, UpdateTransactionID(tx)); err == nil ||
			!strings.Contains(err.Error(), "changed while waiting") {
			t.Fatalf("healthy commit after pending rewrite = %v", err)
		}
		if _, err := ReadPendingUpdate(); err != nil {
			t.Fatalf("healthy commit removed rewritten transaction: %v", err)
		}
		if _, err := os.Stat(tx.BackupPath); err != nil {
			t.Fatalf("healthy commit removed backup after pending rewrite: %v", err)
		}
	})
}

func TestGenericUpdateTransitionsBindPendingBeforeWaitingForLock(t *testing.T) {
	t.Run("rollback", func(t *testing.T) {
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
		if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
			t.Fatal(err)
		}
		replacement := *tx
		replacement.FromVersion = "replacement"
		originalAcquire := acquirePendingUpdateLock
		acquirePendingUpdateLock = func() (func(), error) {
			if err := overwritePendingUpdateForTest(&replacement); err != nil {
				t.Fatal(err)
			}
			return func() {}, nil
		}
		t.Cleanup(func() { acquirePendingUpdateLock = originalAcquire })

		result, err := RollbackPendingUpdateExact(tx)
		if err == nil || result.RolledBack ||
			!strings.Contains(err.Error(), "pending transaction changed") {
			t.Fatalf("generic rollback after pending-lock replacement = %+v, %v", result, err)
		}
		if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
			t.Fatalf("replacement transaction target changed: %q, %v", got, err)
		}
	})

	t.Run("healthy", func(t *testing.T) {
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
		if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := RecordClaimedFileUpdateInstalled(tx, fileUpdateInstallReceiptsForTest(t, tx)...); err != nil {
			t.Fatal(err)
		}
		replacement := *tx
		replacement.FromVersion = "replacement"
		originalAcquire := acquirePendingUpdateLock
		acquirePendingUpdateLock = func() (func(), error) {
			if err := overwritePendingUpdateForTest(&replacement); err != nil {
				t.Fatal(err)
			}
			return func() {}, nil
		}
		t.Cleanup(func() { acquirePendingUpdateLock = originalAcquire })

		if err := MarkUpdateHealthy("v2"); err == nil ||
			!strings.Contains(err.Error(), "pending transaction changed") {
			t.Fatalf("generic healthy commit after pending-lock replacement = %v", err)
		}
		if _, err := os.Stat(tx.BackupPath); err != nil {
			t.Fatalf("generic healthy commit removed prior backup: %v", err)
		}
	})

	t.Run("cancel", func(t *testing.T) {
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
		replacement := *tx
		replacement.FromVersion = "replacement"
		originalAcquire := acquirePendingUpdateLock
		acquirePendingUpdateLock = func() (func(), error) {
			if err := overwritePendingUpdateForTest(&replacement); err != nil {
				t.Fatal(err)
			}
			return func() {}, nil
		}
		t.Cleanup(func() { acquirePendingUpdateLock = originalAcquire })

		if err := CancelPendingUpdateExact(tx); err == nil ||
			!strings.Contains(err.Error(), "pending transaction changed") {
			t.Fatalf("generic cancel after pending-lock replacement = %v", err)
		}
		if _, err := os.Stat(tx.BackupPath); err != nil {
			t.Fatalf("generic cancel removed prior backup: %v", err)
		}
	})
}

func TestCancelPendingFileUpdateRejectsLiveDrift(t *testing.T) {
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
	if err := os.WriteFile(target, []byte("unconfirmed"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := CancelPendingUpdateExact(tx); err == nil {
		t.Fatal("cancel accepted a release file changed after prepare")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "unconfirmed" {
		t.Fatalf("cancel changed drifted release file: %q, %v", got, err)
	}
	if _, err := ReadPendingUpdate(); err != nil {
		t.Fatalf("cancel removed pending recovery state: %v", err)
	}
	if _, err := os.Stat(tx.BackupPath); err != nil {
		t.Fatalf("cancel removed rollback backup: %v", err)
	}
}
func TestMarkUpdateHealthyExactRejectsRewrittenTransaction(t *testing.T) {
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
	changed := *tx
	changed.FromVersion = "rewritten"
	if err := overwritePendingUpdateForTest(&changed); err != nil {
		t.Fatal(err)
	}

	if err := MarkUpdateHealthyExact(tx.ToVersion, tx.CreatedAt, UpdateTransactionID(tx)); err == nil ||
		!strings.Contains(err.Error(), "pending transaction changed") {
		t.Fatalf("healthy exact error = %v, want full transaction rejection", err)
	}
	current, err := ReadPendingUpdate()
	if err != nil || current.FromVersion != changed.FromVersion {
		t.Fatalf("rewritten transaction = %+v, %v", current, err)
	}
	if _, err := os.Stat(tx.BackupPath); err != nil {
		t.Fatalf("exact health rejection removed backup: %v", err)
	}
}
func TestClearUpdateApplyFailureExactPreservesDifferentTransactionMarker(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	first := &UpdateTransaction{
		SchemaVersion: 1,
		ToVersion:     "v2",
		Platform:      "windows/amd64",
		TargetKind:    "file",
		TargetPath:    filepath.Join(t.TempDir(), "reasonix-desktop"),
		CreatedAt:     "2026-07-29T00:00:00Z",
	}
	second := *first
	second.CreatedAt = "2026-07-29T00:00:01Z"
	if err := MarkUpdateApplyFailedExact(first, "publish interrupted"); err != nil {
		t.Fatal(err)
	}
	if err := ClearUpdateApplyFailureExact(&second); err == nil {
		t.Fatal("different transaction cleared update failure marker")
	}
	if failure, ok := ReadUpdateApplyFailure(); !ok ||
		failure.UpdateTransactionID != UpdateTransactionID(first) {
		t.Fatalf("preserved failure marker = %+v, present=%v", failure, ok)
	}
	if err := ClearUpdateApplyFailureExact(first); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadUpdateApplyFailure(); ok {
		t.Fatal("matching transaction marker was not cleared")
	}
}
func TestHealthyUpdateRemovesBackup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	target := filepath.Join(t.TempDir(), "reasonix-desktop")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return filepath.Join(filepath.Dir(target), "reasonix-guard"), nil }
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
	if err := MarkUpdateHealthy("v1"); err != nil {
		t.Fatal(err)
	}
	if !PendingUpdateExists() {
		t.Fatal("mismatched version committed pending update")
	}
	if err := MarkUpdateHealthy("v2"); err != nil {
		t.Fatal(err)
	}
	if PendingUpdateExists() {
		t.Fatal("pending update remains after health confirmation")
	}
	if _, err := os.Stat(tx.BackupPath); !os.IsNotExist(err) {
		t.Fatalf("backup still exists: %v", err)
	}
}

func TestMarkUpdateHealthyRejectsFileTransactionWithoutInstalledBinding(t *testing.T) {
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
	if err := os.WriteFile(target, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := MarkUpdateHealthyExact(tx.ToVersion, tx.CreatedAt, UpdateTransactionID(tx)); err == nil ||
		!strings.Contains(err.Error(), "installed release-unit state is missing") {
		t.Fatalf("healthy commit without installed binding = %v", err)
	}
	if _, err := ReadPendingUpdate(); err != nil {
		t.Fatalf("healthy rejection removed pending state: %v", err)
	}
	if _, err := os.Stat(tx.BackupPath); err != nil {
		t.Fatalf("healthy rejection removed backup: %v", err)
	}
}

func TestRecordClaimedFileUpdateInstalledBindsCompleteReleaseUnit(t *testing.T) {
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
	prepared, err := PrepareFileUpdate("v1", "v2", target, guard)
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{target: "new-desktop", guard: "new-guard"} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	recorded, err := RecordClaimedFileUpdateInstalled(prepared, fileUpdateInstallReceiptsForTest(t, prepared)...)
	if err != nil {
		t.Fatal(err)
	}
	if len(recorded.Files) != 2 {
		t.Fatalf("recorded release unit = %+v", recorded.Files)
	}
	record, err := readInstalledFileUpdateState(recorded)
	if err != nil {
		t.Fatal(err)
	}
	if len(record.InstalledStateIDs) != len(recorded.Files) {
		t.Fatalf("installed sidecar = %+v", record)
	}
	for i, stateID := range record.InstalledStateIDs {
		if stateID == "" {
			t.Fatalf("installed state missing for %s", recorded.Files[i].TargetPath)
		}
	}
	persisted, err := ReadPendingUpdate()
	if err != nil || UpdateTransactionID(persisted) != UpdateTransactionID(recorded) {
		t.Fatalf("persisted installed release unit = %+v, %v", persisted, err)
	}

	if err := os.WriteFile(guard, []byte("drifted-guard"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := MarkUpdateHealthyExact(recorded.ToVersion, recorded.CreatedAt, UpdateTransactionID(recorded)); err == nil ||
		!strings.Contains(err.Error(), "installed release file") {
		t.Fatalf("healthy error = %v, want installed sibling drift rejection", err)
	}
	if !PendingUpdateExists() {
		t.Fatal("drifted installed release unit removed pending state")
	}
	if _, err := os.Stat(prepared.BackupPath); err != nil {
		t.Fatalf("drifted installed release unit removed rollback backup: %v", err)
	}

	if err := os.WriteFile(guard, []byte("new-guard"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := MarkUpdateHealthyExact(recorded.ToVersion, recorded.CreatedAt, UpdateTransactionID(recorded)); err != nil {
		t.Fatalf("healthy exact after restoring installed state: %v", err)
	}
	if PendingUpdateExists() {
		t.Fatal("verified installed release unit retained pending state")
	}
	if _, err := os.Stat(installedFileUpdateStatePath(recorded)); !os.IsNotExist(err) {
		t.Fatalf("installed-state sidecar survived healthy commit: %v", err)
	}
}

func TestRecordClaimedFileUpdateInstalledBindsOptionalMissingSibling(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "reasonix-desktop")
	guard := filepath.Join(dir, "reasonix-guard")
	optionalCLI := filepath.Join(dir, "reasonix")
	originalExecutable := repairExecutable
	repairExecutable = func() (string, error) { return guard, nil }
	t.Cleanup(func() { repairExecutable = originalExecutable })
	for path, body := range map[string]string{target: "old-desktop", guard: "old-guard"} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	prepared, err := PrepareFileUpdate("v1", "v2", target, guard, optionalCLI)
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{target: "new-desktop", guard: "new-guard"} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	recorded, err := RecordClaimedFileUpdateInstalled(prepared, fileUpdateInstallReceiptsForTest(t, prepared)...)
	if err != nil {
		t.Fatal(err)
	}
	record, err := readInstalledFileUpdateState(recorded)
	if err != nil {
		t.Fatal(err)
	}
	if len(recorded.Files) != 3 || !recorded.Files[2].MissingBefore ||
		len(record.InstalledStateIDs) != 3 || record.InstalledStateIDs[2] == "" {
		t.Fatalf("optional installed release state = %+v", recorded.Files)
	}
	if err := MarkUpdateHealthyExact(recorded.ToVersion, recorded.CreatedAt, UpdateTransactionID(recorded)); err != nil {
		t.Fatalf("healthy exact with still-missing optional sibling: %v", err)
	}
}

func TestReadPendingUpdateRejectsPartialInstalledReleaseUnitState(t *testing.T) {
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
	for _, path := range []string{target, guard} {
		if err := os.WriteFile(path, []byte("old"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := PrepareFileUpdate("v1", "v2", target, guard)
	if err != nil {
		t.Fatal(err)
	}
	tx.Files[0].InstalledStateID = strings.Repeat("a", 64)
	if err := overwritePendingUpdateForTest(tx); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPendingUpdate(); err == nil ||
		!strings.Contains(err.Error(), "installed release-unit state is incomplete") {
		t.Fatalf("ReadPendingUpdate error = %v, want partial installed-state rejection", err)
	}
}
func TestMarkUpdateHealthyPreservesPendingRecreatedDuringCleanup(t *testing.T) {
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
	if _, err := RecordClaimedFileUpdateInstalled(tx, fileUpdateInstallReceiptsForTest(t, tx)...); err != nil {
		t.Fatal(err)
	}
	replacement := *tx
	replacement.CreatedAt = time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)

	originalHook := updateCleanupAfterRename
	injected := false
	updateCleanupAfterRename = func(oldpath, _ string) {
		if !injected && oldpath == PendingUpdatePath() {
			injected = true
			if err := overwritePendingUpdateForTest(&replacement); err != nil {
				t.Errorf("recreate pending transaction: %v", err)
			}
		}
	}
	t.Cleanup(func() { updateCleanupAfterRename = originalHook })

	if err := MarkUpdateHealthyExact(tx.ToVersion, tx.CreatedAt, UpdateTransactionID(tx)); err != nil {
		t.Fatal(err)
	}
	current, err := readPendingUpdateUnchecked()
	if err != nil || current.CreatedAt != replacement.CreatedAt {
		t.Fatalf("concurrent pending transaction = %+v, %v", current, err)
	}
}

func TestMarkUpdateHealthyPreservesBackupRecreatedDuringCleanup(t *testing.T) {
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
	if _, err := RecordClaimedFileUpdateInstalled(tx, fileUpdateInstallReceiptsForTest(t, tx)...); err != nil {
		t.Fatal(err)
	}

	originalHook := updateCleanupAfterRename
	injected := false
	updateCleanupAfterRename = func(oldpath, _ string) {
		if !injected && oldpath == tx.BackupPath {
			injected = true
			if err := os.WriteFile(oldpath, []byte("concurrent"), 0o700); err != nil {
				t.Errorf("recreate backup path: %v", err)
			}
		}
	}
	t.Cleanup(func() { updateCleanupAfterRename = originalHook })

	if err := MarkUpdateHealthyExact(tx.ToVersion, tx.CreatedAt, UpdateTransactionID(tx)); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(tx.BackupPath); err != nil || string(got) != "concurrent" {
		t.Fatalf("concurrent backup path = %q, %v", got, err)
	}
}
