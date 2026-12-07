package session

// tl2076 break-red pair for CodeQL #358 (go/path-injection at
// sessions.go:1120, os.Lstat(absPath)). The pins:
//   - traversal-shaped session paths (any form that escapes dir) must be
//     rejected by ValidateSessionPath — this is the protection CodeQL could
//     not prove and this task rewrites into the provable DotDot-barrier form;
//   - a legitimate in-dir session file must stay accepted, so the rejection
//     pins above cannot go green by "reject everything".
//
// Red evidence (recorded during development): with the guard chain
// (DotDot barrier + Rel containment + EvalSymlinks containment) stripped,
// TestTl2076ValidateSessionPathRejectsTraversal fails — the escaped absPath
// is returned to the caller with no error, i.e. the Lstat/EvalSymlinks IO
// faces flagged by #358 run on a traversal path.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// traversalSessionPath builds a path that lexically escapes dir via ".."
// segments. String concatenation on purpose: filepath.Join would Clean the
// traversal away before ValidateSessionPath ever sees it.
func traversalSessionPath(dir string, hops int) string {
	sep := string(os.PathSeparator)
	parts := make([]string, 0, hops+2)
	parts = append(parts, dir)
	for i := 0; i < hops; i++ {
		parts = append(parts, "..")
	}
	parts = append(parts, "tl2076-evil.jsonl")
	return strings.Join(parts, sep)
}

func TestTl2076ValidateSessionPathRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"relative-one-hop":  ".." + string(os.PathSeparator) + "tl2076-evil.jsonl",
		"absolute-one-hop":  traversalSessionPath(dir, 1),
		"absolute-two-hop":  traversalSessionPath(dir, 2),
		"escape-with-embed": traversalSessionPath(dir, 1) + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "deeper.jsonl",
	}
	for name, sessionPath := range cases {
		abs, base, err := ValidateSessionPath(dir, sessionPath)
		if err == nil {
			t.Fatalf("%s: traversal path %q was accepted (abs=%q base=%q) — the ValidateSessionPath guards regressed", name, sessionPath, abs, base)
		}
		if abs != "" || base != "" {
			t.Fatalf("%s: rejected traversal must not return a usable path, got abs=%q base=%q", name, abs, base)
		}
		if !strings.Contains(err.Error(), "session path") {
			t.Fatalf("%s: unexpected rejection reason: %v", name, err)
		}
	}
}

func TestTl2076ValidateSessionPathStillAcceptsInDirFile(t *testing.T) {
	dir := t.TempDir()
	// Control: the rejections above must come from traversal detection, not
	// from a broken validator that refuses everything.
	abs, base, err := ValidateSessionPath(dir, "tl2076-ok.jsonl")
	if err != nil {
		t.Fatalf("in-dir session file rejected: %v", err)
	}
	if base != "tl2076-ok.jsonl" || abs != filepath.Join(dir, "tl2076-ok.jsonl") {
		t.Fatalf("in-dir result = %q / %q, want the plain in-dir path", abs, base)
	}
}
