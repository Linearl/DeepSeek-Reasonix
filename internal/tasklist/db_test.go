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

// tl1999 (CodeQL go/path-injection #342): the query models
// `!strings.Contains(p, "..")` as a SanitizerGuard barrier
// (TaintedPathCustomizations.qll DotDotCheck) — tl1972's HasSuffix+os.Stat
// pair is not in that list. This is the 破坏即红 counterpart of the DotDot
// gate: delete the Contains("..") rejection in Open and both cases below go
// red — the ".db"-suffixed traversal path then falls through the suffix gate
// and dies with the "not found" message instead. The message assertion
// (`must not contain`) also proves the traversal gate fires on a path the
// suffix gate would pass, i.e. it runs first.
func TestOpenRejectsDotDotTraversal(t *testing.T) {
	for _, path := range []string{
		filepath.Join("..", "..", "evil.db"),
		`..\evil.db`, // raw Windows-style traversal, suffix gate would pass it
	} {
		_, err := tasklist.Open(path)
		if err == nil {
			t.Fatalf("Open(%q) succeeded; want ..-traversal rejection", path)
		}
		if !strings.Contains(err.Error(), "must not contain") {
			t.Fatalf("Open(%q) error = %v; want the ..-segment message (traversal gate must fire before stat/suffix gates)", path, err)
		}
	}
}

// tl1999 验收③: the db override must keep working for legitimate paths —
// the full tool-entry shape (Create → Resolve → Open → read) at an override
// location outside the built-in default. 破坏即红 counterpart against
// over-tightening: a gate that rejected every override (e.g. pinning the
// path under a single trusted root) turns this red.
func TestResolveOpenLegitOverride(t *testing.T) {
	override := filepath.Join(t.TempDir(), "proj", "tasklist.db")
	if _, err := tasklist.Create(override); err != nil {
		t.Fatalf("Create(%q) failed: %v", override, err)
	}
	resolved := tasklist.Resolve(override)
	if resolved == "" {
		t.Fatal("Resolve returned empty for a legitimate override")
	}
	db, err := tasklist.Open(resolved)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v (legitimate override must stay usable)", resolved, err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM tasks").Scan(&n); err != nil {
		t.Fatalf("query freshly created override db: %v", err)
	}
	if n != 0 {
		t.Fatalf("fresh override db has %d tasks; want 0", n)
	}
}
