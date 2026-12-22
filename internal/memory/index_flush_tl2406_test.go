package memory

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// tl2406 Block B tests (write-side self-healing): acceptance #1 break-it-red,
// the rebuild path for damaged-but-live entries, failure isolation on
// quarantine errors, and byte-identical output for healthy files.

func appendToIndex(t *testing.T, dir, text string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, indexFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func readIndexBytes(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func indexLineNames(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := scanIndexFileForNames(dir, &names)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	return names
}

func scanIndexFileForNames(dir string, names *[]string) error {
	f, err := os.Open(filepath.Join(dir, indexFile))
	if err != nil {
		return err
	}
	defer f.Close()
	_, scanErr := scanIndexLines(f, func(l indexLine) error {
		trimmed := strings.TrimRight(l.text, "\r")
		if mt := indexLineRe.FindStringSubmatch(trimmed); mt != nil {
			*names = append(*names, mt[1])
		}
		return nil
	})
	return scanErr
}

func quarantineRecords(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, ReclaimedDirName))
	if err != nil {
		t.Fatalf("read _reclaimed: %v", err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "MEMORY-malformed-") {
			out = append(out, filepath.Join(dir, ReclaimedDirName, e.Name()))
		}
	}
	return out
}

// TestSaveQuarantinesGiantUnmanagedLine is acceptance #1 (break-it-red): one
// Save over a giant unmanaged line, and the assertion that the line is GONE.
func TestSaveQuarantinesGiantUnmanagedLine(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Save(Memory{Name: "alpha", Description: "keep", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	// External-write shape: a hand-pasted giant line with NO parseable target
	// (the 470-line forensics subclass: "- [标题" without "](name.md)").
	giant := "- [标题" + strings.Repeat("锟", 4*1024*1024)
	appendToIndex(t, s.Dir, giant+"\n")
	beforeSize := len(readIndexBytes(t, filepath.Join(s.Dir, indexFile)))

	if _, err := s.Save(Memory{Name: "beta", Description: "new", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatalf("Save with giant line: %v", err)
	}

	after := readIndexBytes(t, filepath.Join(s.Dir, indexFile))
	if strings.Contains(after, giant[:100]) {
		t.Fatal("giant unmanaged line preserved verbatim after Save (acceptance #1 red)")
	}
	if len(after) > 64*1024 {
		t.Fatalf("index still %d bytes after flush; giant line must shed", len(after))
	}
	if beforeSize <= len(after) {
		t.Fatalf("weak assertion fired: before=%d after=%d", beforeSize, len(after))
	}
	// Both healthy entries survive, including the one written before the poison.
	if !strings.Contains(after, "alpha.md") || !strings.Contains(after, "beta.md") {
		t.Fatalf("healthy index lines lost:\n%s", after)
	}
	// The quarantine holds the record with provenance (the giant line lands
	// on line 4: header, blank, alpha, giant).
	recs := quarantineRecords(t, s.Dir)
	if len(recs) == 0 {
		t.Fatal("no quarantine record under _reclaimed/")
	}
	rec := readIndexBytes(t, recs[0])
	if !strings.Contains(rec, "line 4") || !strings.Contains(rec, "12582921 bytes") {
		t.Fatalf("quarantine record missing provenance:\n%s", rec)
	}
}

// TestSaveQuarantinesGiantLineWithDeadTarget covers the second forensics
// subclass: parseable `](name.md)` target but no em-dash and no matching fact
// file — giant lines of this shape must not survive either.
func TestSaveQuarantinesGiantLineWithDeadTarget(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Save(Memory{Name: "alpha", Description: "keep", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	giant := "- [lost](lost.md) " + strings.Repeat("锟", 4*1024*1024) // no em-dash, no lost.md
	appendToIndex(t, s.Dir, giant+"\n")

	if _, err := s.Save(Memory{Name: "beta", Description: "new", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	after := readIndexBytes(t, filepath.Join(s.Dir, indexFile))
	if strings.Contains(after, giant[:100]) {
		t.Fatal("giant dead-target line preserved verbatim")
	}
	if len(quarantineRecords(t, s.Dir)) == 0 {
		t.Fatal("no quarantine record for dead-target giant line")
	}
}

// TestFlushRebuildsDamagedLineWithLiveTarget: damaged-but-live entries are
// REBUILT from the frontmatter, never deleted, and the rebuild is idempotent.
func TestFlushRebuildsDamagedLineWithLiveTarget(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Save(Memory{Name: "alpha", Description: "durable fact", Type: TypeFeedback, Scope: FactScopeGlobal, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	// Damage the line the way the double-transcode does: eat the em-dash.
	idx := filepath.Join(s.Dir, indexFile)
	damaged := strings.ReplaceAll(readIndexBytes(t, idx), " — ", " 鈥 ") // em-dash slot destroyed
	if damaged == readIndexBytes(t, idx) {
		t.Fatal("fixture did not damage the em-dash")
	}
	if err := os.WriteFile(idx, []byte(damaged), 0o644); err != nil {
		t.Fatal(err)
	}

	// The next save must rebuild alpha's line from its fact file.
	if _, err := s.Save(Memory{Name: "beta", Description: "new", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	after := readIndexBytes(t, idx)
	if !strings.Contains(after, " — [") {
		t.Fatalf("rebuilt line missing canonical em-dash form:\n%s", after)
	}
	// TypeFeedback + global scope resolves to legacy-pinned, so the rebuilt
	// line carries the " pinned" marker exactly like the Save-time render did.
	if !strings.Contains(after, "[global/feedback pinned]") {
		t.Fatalf("rebuilt line lost scope/type markers:\n%s", after)
	}
	names := indexLineNames(t, s.Dir)
	if len(names) != 2 || names[0] != "alpha" || names[1] != "beta" {
		t.Fatalf("rebuild lost or reordered entries: %v", names)
	}
	if strings.Count(after, "alpha.md") != 1 {
		t.Fatalf("rebuild duplicated the entry:\n%s", after)
	}

	// Idempotence: flushing the same lines again must be byte-identical.
	if _, err := s.Save(Memory{Name: "beta", Description: "new", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	if again := readIndexBytes(t, idx); again != after {
		t.Fatalf("rebuild not idempotent:\n--- first ---\n%s\n--- second ---\n%s", after, again)
	}
}

// TestFlushFailureIsolationOnQuarantineError: a quarantine write failure must
// abort the flush with MEMORY.md byte-identical (failure-mode family 9:
// degrade to "no change", loud log, no library corruption).
func TestFlushFailureIsolationOnQuarantineError(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Save(Memory{Name: "alpha", Description: "keep", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	// Sabotage: _reclaimed exists as a FILE, so MkdirAll fails on quarantine.
	if err := os.WriteFile(filepath.Join(s.Dir, ReclaimedDirName), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	giant := strings.Repeat("x", 2*ManagedIndexLineMaxBytes)
	appendToIndex(t, s.Dir, giant+"\n")
	before := readIndexBytes(t, filepath.Join(s.Dir, indexFile))

	if _, err := s.Save(Memory{Name: "beta", Description: "new", Type: TypeProject, Body: "body"}); err == nil {
		t.Fatal("Save should report the quarantine failure")
	}
	if after := readIndexBytes(t, filepath.Join(s.Dir, indexFile)); after != before {
		t.Fatalf("MEMORY.md changed despite the quarantine failure:\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}
	// The fact file itself was still written (existing contract: the entry
	// lands, the index refuses), and a later save with the sabotage removed
	// succeeds — self-healing retries.
	if err := os.Remove(filepath.Join(s.Dir, ReclaimedDirName)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(Memory{Name: "beta", Description: "new", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatalf("retry after sabotage removed: %v", err)
	}
	after := readIndexBytes(t, filepath.Join(s.Dir, indexFile))
	if strings.Contains(after, giant[:100]) {
		t.Fatal("giant line survived the retry")
	}
}

// TestFlushPreservesHandwrittenContent: blank lines, the heading, and short
// hand-written prose are preserved byte-for-byte (hand content is never
// dropped by the hot path).
func TestFlushPreservesHandwrittenContent(t *testing.T) {
	dir := t.TempDir()
	manual := "# My notes\n\nsome hand-written paragraph.\n\n- [alpha](alpha.md) — [project/project] desc\n\ntrailing note\n"
	if err := os.WriteFile(filepath.Join(dir, indexFile), []byte(manual), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := flushIndexIn(dir, map[string]string{"alpha": "- [alpha](alpha.md) — [project/project] desc"}); err != nil {
		t.Fatal(err)
	}
	if got := readIndexBytes(t, filepath.Join(dir, indexFile)); got != manual {
		t.Fatalf("hand content changed:\n--- want ---\n%s\n--- got ---\n%s", manual, got)
	}
}

// TestFlushHealthyIndexByteIdentical pins the consumption-compat guarantee:
// for a healthy file the streaming rewrite produces exactly the bytes the
// pre-tl2406 implementation produced (order, blank runs, header, tail).
func TestFlushHealthyIndexByteIdentical(t *testing.T) {
	cases := []struct {
		name, in string
		lines    map[string]string
		want     string
	}{
		{"header only", "", map[string]string{"a": "- [a](a.md) — x"}, "# Memory\n\n- [a](a.md) — x\n"},
		// Pre-tl2406 split artifact: a newline-terminated file keeps one blank
		// line between the preserved section and appended entries.
		{"append to hand content", "# T\n\nnote\n", map[string]string{"a": "- [a](a.md) — x"}, "# T\n\nnote\n\n- [a](a.md) — x\n"},
		{"append after single line", "# T\n", map[string]string{"a": "- [a](a.md) — x"}, "# T\n\n- [a](a.md) — x\n"},
		{"append no trailing newline", "# T", map[string]string{"a": "- [a](a.md) — x"}, "# T\n- [a](a.md) — x\n"},
		{"replace managed keep order", "top\n\n- [a](a.md) — old\n- [b](b.md) — oldb\n\nend\n",
			map[string]string{"b": "- [b](b.md) — newb"},
			"top\n\n- [b](b.md) — newb\n\nend\n"},
		{"drop stale managed", "- [a](a.md) — stale\n- [b](b.md) — keep\n",
			map[string]string{"b": "- [b](b.md) — keep"},
			"- [b](b.md) — keep\n"},
		{"trailing blanks collapse", "a\n\n\n\n", map[string]string{}, "a\n"},
		{"all blanks no entries", "\n\n\n", map[string]string{}, ""},
		// Leading blanks are PRESERVED hand content: the pre-tl2406 TrimRight
		// only ever touched the file tail.
		{"blank then entry", "\n\n- [a](a.md) — x\n\n", map[string]string{"a": "- [a](a.md) — x"}, "\n\n- [a](a.md) — x\n"},
		{"new entry after blanks", "# M\n\n", map[string]string{"a": "- [a](a.md) — x"}, "# M\n\n\n- [a](a.md) — x\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, indexFile), []byte(tc.in), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := flushIndexIn(dir, tc.lines); err != nil {
				t.Fatal(err)
			}
			if got := readIndexBytes(t, filepath.Join(dir, indexFile)); got != tc.want {
				t.Fatalf("output drift:\n--- want ---\n%q\n--- got ---\n%q", tc.want, got)
			}
		})
	}
}
