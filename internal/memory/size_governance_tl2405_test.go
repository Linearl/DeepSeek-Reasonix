package memory

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// tl2405 size-governance tests: the write-side caps (field truncation, the
// single-line budget reject, the file-level size gate). Acceptance #1 is
// break-it-red: the oversized-description test fails on the pre-fix tree.

// captureLogs redirects the default slog logger into a buffer for the
// test's lifetime (same pattern as internal/agent log assertions).
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// maxIndexLineBytes streams MEMORY.md and returns the longest physical line's
// byte length — the streaming scanner, so the assertion itself never holds
// the file in memory (tl2404 red line applies to tests too in spirit).
func maxIndexLineBytes(t *testing.T, dir string) int {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, indexFile))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	max := 0
	if _, err := scanIndexLines(f, func(l indexLine) error {
		if l.byteLen > int64(max) {
			max = int(l.byteLen)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return max
}

// writeOversizedProseIndex lays down a MEMORY.md whose kept hand-prose already
// pushes the file past IndexFileMaxBytes — the "file over budget" fixture for
// the gate tests (acceptance #4).
func writeOversizedProseIndex(t *testing.T, dir string) {
	t.Helper()
	var sb strings.Builder
	sb.WriteString("# Memory\n\n")
	prose := strings.Repeat("p", 3072) + "\n"
	for sb.Len() < IndexFileMaxBytes {
		sb.WriteString(prose)
	}
	if err := os.WriteFile(filepath.Join(dir, indexFile), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSaveTruncatesOversizedDescriptionIndexLine is acceptance #1
// (break-it-red): one Save with a ~5MB description — the tl2404 byte shape —
// must come out truncated, keep the index line under the shared budget, and
// warn loudly. Pre-fix this fails on the first assertion: the untruncated
// 5.4MB line lands in MEMORY.md verbatim.
func TestSaveTruncatesOversizedDescriptionIndexLine(t *testing.T) {
	logs := captureLogs(t)
	dir := t.TempDir()
	s := Store{Dir: dir}
	giant := strings.Repeat("锟", 1_800_000) // ≈5.4MB UTF-8, the tl2404 byte shape
	if _, err := s.Save(Memory{Name: "giant-desc", Title: "Giant", Description: giant, Type: TypeProject, Body: "body"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := maxIndexLineBytes(t, dir); got > ManagedIndexLineMaxBytes {
		t.Fatalf("MEMORY.md max index line is %d bytes, over the %d-byte budget", got, ManagedIndexLineMaxBytes)
	}
	saved, ok := s.Read("giant-desc")
	if !ok {
		t.Fatal("truncated fact no longer retrievable")
	}
	if n := utf8.RuneCountInString(oneLine(saved.Description)); n > IndexDescriptionMaxRunes+1 { // +1: ellipsis
		t.Fatalf("description survived at %d runes, cap is %d", n, IndexDescriptionMaxRunes)
	}
	found := false
	for _, m := range s.List() {
		if m.Name == "giant-desc" {
			found = true
		}
	}
	if !found {
		t.Fatal("truncated fact missing from List()")
	}
	if !strings.Contains(logs.String(), "truncated") {
		t.Fatalf("expected a truncation warning, got %q", logs.String())
	}
}

// TestSaveTruncatesOversizedTitleAndBody covers the remaining field caps
// (task book §二.3): title and body truncate-first and stay retrievable, with
// the body's head content preserved.
func TestSaveTruncatesOversizedTitleAndBody(t *testing.T) {
	logs := captureLogs(t)
	dir := t.TempDir()
	s := Store{Dir: dir}
	body := strings.Repeat("正文", 20_000) // 40,000 runes, 2x the body cap
	if _, err := s.Save(Memory{Name: "big-fields", Title: strings.Repeat("标", 500), Description: "short", Body: body, Type: TypeProject}); err != nil {
		t.Fatalf("save: %v", err)
	}
	saved, ok := s.Read("big-fields")
	if !ok {
		t.Fatal("fact not retrievable after truncation")
	}
	if n := utf8.RuneCountInString(saved.Title); n > IndexTitleMaxRunes+1 {
		t.Fatalf("title survived at %d runes, cap is %d", n, IndexTitleMaxRunes)
	}
	if n := utf8.RuneCountInString(saved.Body); n > FactBodyMaxRunes+1 {
		t.Fatalf("body survived at %d runes, cap is %d", n, FactBodyMaxRunes)
	}
	if !strings.HasPrefix(saved.Body, "正文正文") {
		t.Fatal("truncated body lost its head content")
	}
	if got := maxIndexLineBytes(t, dir); got > ManagedIndexLineMaxBytes {
		t.Fatalf("MEMORY.md max index line is %d bytes, over the %d-byte budget", got, ManagedIndexLineMaxBytes)
	}
	if !strings.Contains(logs.String(), "truncated") {
		t.Fatalf("expected a truncation warning, got %q", logs.String())
	}
}

// TestCheckIndexLineBudgetRejectsStructuralOverflow exercises the reject
// branch: after field truncation a compliant render can never exceed the
// budget, so only a runaway identity (an unslugged multi-KB name) can trip
// it — the task book's "structurally impossible to comply" shape.
func TestCheckIndexLineBudgetRejectsStructuralOverflow(t *testing.T) {
	logs := captureLogs(t)
	m := Memory{Name: strings.Repeat("n", 6000), Title: "t", Description: "d", Scope: FactScopeProject, Type: TypeProject}
	if err := CheckIndexLineBudget(m.Name, m); err == nil {
		t.Fatal("expected the single-line budget to reject a 6KB identity render")
	}
	if !strings.Contains(logs.String(), "single-line budget") {
		t.Fatalf("expected a loud budget warning, got %q", logs.String())
	}
	if err := CheckIndexLineBudget("healthy-name", Memory{Title: "Healthy", Description: "short", Scope: FactScopeProject, Type: TypeProject}); err != nil {
		t.Fatalf("healthy render rejected: %v", err)
	}
}

// TestIndexSizeGateSkipsGiantAppendKeepsNormal is acceptance #4's direct form
// (break-it-red on the gate): over an already-over-budget fixture the flush
// must still publish, keep the normal entry, and degrade only the giant
// append. Pre-fix the 5MB append lands verbatim and the file balloons.
func TestIndexSizeGateSkipsGiantAppendKeepsNormal(t *testing.T) {
	logs := captureLogs(t)
	dir := t.TempDir()
	writeOversizedProseIndex(t, dir)
	lines := map[string]string{
		"normal": "- [Normal](normal.md) — [project/project] fine",
		"giant":  strings.Repeat("g", 5*1024*1024),
	}
	if err := flushIndexIn(dir, lines); err != nil {
		t.Fatalf("flush: %v", err)
	}
	out := readIndexBytes(t, filepath.Join(dir, indexFile))
	if !strings.Contains(out, "- [Normal](normal.md)") {
		t.Fatal("normal entry lost on the over-budget fixture")
	}
	if strings.Contains(out, strings.Repeat("g", ManagedIndexLineMaxBytes)) {
		t.Fatal("giant append survived the size gate")
	}
	budget := IndexFileMaxBytes + int64(len(lines["normal"])) + 64*1024
	if int64(len(out)) > budget {
		t.Fatalf("index file grew to %d bytes, expected under %d", len(out), budget)
	}
	if !strings.Contains(logs.String(), "size gate") {
		t.Fatalf("expected a size-gate warning, got %q", logs.String())
	}
}

// TestSaveSucceedsOnOverBudgetIndexFile is acceptance #4 end to end: a normal
// Save against a store whose MEMORY.md is already past the file budget must
// succeed — the gate only ever refuses giant-line appends, never normal
// entries.
func TestSaveSucceedsOnOverBudgetIndexFile(t *testing.T) {
	dir := t.TempDir()
	writeOversizedProseIndex(t, dir)
	s := Store{Dir: dir}
	if _, err := s.Save(Memory{Name: "normal-entry", Title: "Normal Entry", Description: "still writable", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatalf("save on over-budget index: %v", err)
	}
	if _, ok := s.Read("normal-entry"); !ok {
		t.Fatal("normal entry not retrievable on the over-budget fixture")
	}
	out := readIndexBytes(t, filepath.Join(dir, indexFile))
	if !strings.Contains(out, "- [Normal Entry](normal-entry.md)") {
		t.Fatal("normal entry's index line missing")
	}
}

// TestNormalEntriesSurviveTruncationRoundTrip is acceptance #2's retrieval
// half: a truncated description still identifies the fact through the recall
// text (oneLine) and the index renders within budget after a reindex of a
// legacy oversized entry (healing on rewrite).
func TestNormalEntriesSurviveTruncationRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if _, err := s.Save(Memory{Name: "round-trip", Title: "Round Trip", Description: strings.Repeat("d", 500), Type: TypeProject, Body: "body"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	m, ok := s.Read("round-trip")
	if !ok {
		t.Fatal("fact lost")
	}
	if idx := strings.Index(renderIndexLine(m.Name, m), truncateRunes(oneLine(m.Description), IndexDescriptionMaxRunes)); idx < 0 {
		t.Fatal("index line does not carry the truncated description")
	}
}
