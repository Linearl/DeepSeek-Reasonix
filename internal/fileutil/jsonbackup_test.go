package fileutil

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestBackupCorruptJSONFileReplacesPriorBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	backup := path + ".corrupt"
	if err := os.WriteFile(backup, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := BackupCorruptJSONFile(path, []byte("broken"), 0o640); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "broken" {
		t.Fatalf("backup contents = %q, want %q", got, "broken")
	}
}

func TestBackupCorruptJSONFileReplacesBackupHardlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	backup := path + ".corrupt"
	target := filepath.Join(dir, "outside.json")
	if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, backup); err != nil {
		t.Fatalf("create backup hardlink: %v", err)
	}

	if err := BackupCorruptJSONFile(path, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "untouched" {
		t.Fatalf("hardlink target contents = %q, want untouched", got)
	}
	got, err = os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "broken" {
		t.Fatalf("backup contents = %q, want broken", got)
	}
}

func TestBackupCorruptJSONFilePreservesPriorBackupOnRenameFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	backup := path + ".corrupt"
	if err := os.WriteFile(backup, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	originalRename := renameFile
	renameFile = func(from, to string) error {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameFile = originalRename })

	if err := BackupCorruptJSONFile(path, []byte("broken"), 0o600); !errors.Is(err, syscall.EXDEV) {
		t.Fatalf("backup rename error = %v, want EXDEV", err)
	}
	got, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old" {
		t.Fatalf("prior backup = %q, want old", got)
	}
}

func TestBackupCorruptJSONFileAcceptsRelativeParentPath(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(root, "child"))

	if err := BackupCorruptJSONFile(filepath.Join("..", "state.json"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "state.json.corrupt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "broken" {
		t.Fatalf("backup contents = %q, want %q", got, "broken")
	}
}
