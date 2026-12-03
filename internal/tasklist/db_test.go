package tasklist_test

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/tasklist"
)

// tl1972 (CodeQL go/path-injection #342): Open's path may carry the tasklist
// tool's `db` argument (model-controlled, remote taint via submit body →
// tool-call args), so Open asserts the override is a *.db file before it
// touches the filesystem. These two tests pin the barrier from both sides:
//
//   - TestOpenRejectsNonDBSuffix is the 破坏即红 counterpart: delete the
//     suffix assertion in Open and this test goes red immediately.
//   - TestOpenSuffixGateOrdering proves the gate lets legitimate *.db inputs
//     through (a missing .db file must die on "not found", i.e. AFTER the
//     suffix gate) — a guard that rejected everything would also pass the
//     first test, so this catches the over-tightened regression.
func TestOpenRejectsNonDBSuffix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	_, err := tasklist.Open(path)
	if err == nil {
		t.Fatalf("Open(%q) succeeded; want .db-suffix rejection", path)
	}
	if !strings.Contains(err.Error(), ".db") {
		t.Fatalf("Open(%q) error = %v; want the .db-suffix message", path, err)
	}
}

func TestOpenSuffixGateOrdering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasklist.db")
	_, err := tasklist.Open(path)
	if err == nil {
		t.Fatalf("Open(%q) succeeded; want not-found error", path)
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Open(%q) error = %v; want the not-found error (suffix gate must pass .db inputs through)", path, err)
	}
}
