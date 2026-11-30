package tasklist_test

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/tasklist"
)

// TestCreateBootstrapsEmptyDatabase pins tl1872: Create makes an EMPTY
// tasklist database (mkdir + schema) at the resolved path, is idempotent, and
// leaves zero task rows — writes stay in tl.py (SSOT), this only removes the
// panel's "database missing" dead end.
func TestCreateBootstrapsEmptyDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "tasklist.db")

	got, err := tasklist.Create(path)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got == "" {
		t.Fatal("create returned empty path")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("db file missing after create: %v", err)
	}

	// Read back through the read-only path: 0 rows, schema present.
	db, err := tasklist.Open(path)
	if err != nil {
		t.Fatalf("open after create: %v", err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM tasks").Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("fresh database must be empty, got %d rows", n)
	}

	// Idempotent: second create is a no-op.
	if _, err := tasklist.Create(path); err != nil {
		t.Fatalf("second create: %v", err)
	}
}
