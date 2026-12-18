package sessioninbox

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestQuarantineRequiresSourceInsideInbox(t *testing.T) {
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	s := &Store{dir: inbox}
	inside := filepath.Join(inbox, "manifest.json")
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.quarantineFileLocked(inside, "test"); err != nil {
		t.Fatalf("quarantine valid inbox file: %v", err)
	}
	if _, err := os.Stat(inside); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still exists or stat failed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(inbox, quarantineName))
	if err != nil || len(entries) != 1 {
		t.Fatalf("quarantine entries = %v, err=%v", entries, err)
	}

	external := filepath.Join(root, "outside.json")
	if err := os.WriteFile(external, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.quarantineFileLocked(external, "test"); err == nil {
		t.Fatal("quarantined path outside inbox")
	}
	if data, err := os.ReadFile(external); err != nil || string(data) != "keep" {
		t.Fatalf("outside file changed: data=%q err=%v", data, err)
	}
}
