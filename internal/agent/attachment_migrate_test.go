package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl1875② scan → migrate → verify → idempotent round-trip over one session
// main record carrying one LARGE embedded data URL (migrated) and one small
// one (stays inline by the write-side lane's rule).
func TestAttachmentMigrationScanMigrateVerify(t *testing.T) {
	root := t.TempDir()
	sessions := filepath.Join(root, "projects", "proj", "sessions")
	if err := os.MkdirAll(sessions, 0o755); err != nil {
		t.Fatal(err)
	}
	big := "data:image/png;base64," + strings.Repeat("A", 300<<10) // > 256KiB
	small := "data:image/png;base64,AAAA"                          // stays inline
	rec := `{"role":"user","images":["` + big + `","` + small + `"]}` + "\n"
	path := filepath.Join(sessions, "s.jsonl")
	if err := os.WriteFile(path, []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	// a sidecar must be excluded from the file list
	if err := os.WriteFile(filepath.Join(sessions, "s.events.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := SessionJSONLFiles(root)
	if err != nil {
		t.Fatalf("SessionJSONLFiles: %v", err)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "s.jsonl" {
		t.Fatalf("files = %v, want only the main record", files)
	}

	// scan: only the large URL counts (dry-run, file untouched)
	scan, err := ScanAttachmentMigration(files)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if scan.FilesScanned != 1 || scan.FilesWithEmbedded != 1 || scan.DataURLs != 1 {
		t.Fatalf("scan = %+v, want 1/1/1", scan)
	}
	if scan.EstimatedBytes <= int64(attachmentDetachThreshold) {
		t.Fatalf("estimatedBytes = %d, want > threshold", scan.EstimatedBytes)
	}
	if before, _ := os.ReadFile(path); !strings.Contains(string(before), big) {
		t.Fatal("scan must not touch the file")
	}

	// migrate: backup + replace + verify
	backupRoot := filepath.Join(root, "backup")
	res, err := MigrateAttachmentFiles(files, backupRoot, root)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("migrate errors: %v", res.Errors)
	}
	if res.FilesMigrated != 1 || res.DataURLsMigrated != 1 || res.VerifiedFiles != 1 {
		t.Fatalf("result = %+v, want 1/1/1", res)
	}
	if res.BytesFreed <= 0 {
		t.Fatalf("bytesFreed = %d, want > 0", res.BytesFreed)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), big) {
		t.Fatal("large data URL still embedded after migration")
	}
	if !strings.Contains(string(after), attachmentRefPrefix) {
		t.Fatal("migration emitted no attachment reference")
	}
	if !strings.Contains(string(after), small) {
		t.Fatal("small data URL must stay inline")
	}
	// backup holds the original bytes
	backups, err := filepath.Glob(filepath.Join(res.BackupDir, "*.jsonl"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup glob = %v (%v), want one copy", backups, err)
	}
	orig, err := os.ReadFile(backups[0])
	if err != nil || !strings.Contains(string(orig), big) {
		t.Fatalf("backup lost the original data URL: %v", err)
	}
	// the attachment body exists under <root>/.reasonix/attachments
	entries, err := os.ReadDir(filepath.Join(root, ".reasonix", "attachments"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("attachment body missing: %v", err)
	}

	// idempotent second pass: nothing large left → zero work, zero errors
	scan2, err := ScanAttachmentMigration(files)
	if err != nil || scan2.DataURLs != 0 {
		t.Fatalf("post-migration scan = %+v (%v), want 0", scan2, err)
	}
	res2, err := MigrateAttachmentFiles(files, backupRoot, root)
	if err != nil || len(res2.Errors) != 0 {
		t.Fatalf("second migrate = %+v (%v)", res2, err)
	}
	if res2.FilesMigrated != 0 || res2.DataURLsMigrated != 0 {
		t.Fatalf("second migrate did work: %+v", res2)
	}
}
