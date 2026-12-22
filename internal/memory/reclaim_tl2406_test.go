package memory

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// tl2406 Block A tests (one-shot reclaim): dry-run report counts, execution
// with zero entry loss (acceptance #2), injection-chain stability
// (acceptance #3), backup-failure isolation (acceptance #4), and idempotence.

// injectDamagedLine rewrites alpha's index line the double-transcode way
// (em-dash eaten) and appends one dead-target damaged line, one giant line,
// and one short orphan line. Returns the giant line text.
func injectMixedDamage(t *testing.T, dir string) string {
	t.Helper()
	idx := filepath.Join(dir, indexFile)
	lines := strings.Split(readIndexBytes(t, idx), "\n")
	for i, ln := range lines {
		if strings.Contains(ln, "(alpha.md)") {
			lines[i] = strings.Replace(ln, " — ", " 鈥 ", 1) // em-dash slot destroyed
			break
		}
	}
	giant := "- [标题" + strings.Repeat("锟", 4*1024*1024)
	out := strings.Join(lines, "\n") +
		"- [ghost](ghost.md) 鈥 dead target line\n" + // damaged shape, no ghost.md
		giant + "\n" +
		"\x95\xca\xef\xbf\xbd orphan junk\n"
	if err := os.WriteFile(idx, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	return giant
}

func namesOf(t *testing.T, s Store) []string {
	t.Helper()
	var out []string
	for _, m := range s.List() {
		out = append(out, m.Name)
	}
	sort.Strings(out)
	return out
}

func TestReclaimReportCounts(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, n := range []string{"alpha", "beta"} {
		if _, err := s.Save(Memory{Name: n, Description: "d", Type: TypeProject, Body: "body"}); err != nil {
			t.Fatal(err)
		}
	}
	injectMixedDamage(t, s.Dir)

	r, err := ReportMalformedIndex(filepath.Join(s.Dir, indexFile))
	if err != nil {
		t.Fatal(err)
	}
	if r.RebuiltLines != 1 {
		t.Errorf("RebuiltLines = %d, want 1 (alpha damaged, file alive)", r.RebuiltLines)
	}
	if r.SkippedDamage != 1 {
		t.Errorf("SkippedDamage = %d, want 1 (ghost dead target)", r.SkippedDamage)
	}
	if r.GiantLines != 1 {
		t.Errorf("GiantLines = %d, want 1", r.GiantLines)
	}
	if r.OrphanShort != 1 {
		t.Errorf("OrphanShort = %d, want 1", r.OrphanShort)
	}
	if r.ManagedLines != 1 || r.HandLines != 1 {
		t.Errorf("ManagedLines = %d HandLines = %d, want 1/1 (beta line + heading)", r.ManagedLines, r.HandLines)
	}
	if len(r.Samples) == 0 || len(r.Samples) > reclaimSampleMax {
		t.Errorf("Samples = %d, want 1..%d", len(r.Samples), reclaimSampleMax)
	}
	// Report mode must not have written anything.
	if _, err := os.Stat(filepath.Join(s.Dir, ReclaimedDirName)); !os.IsNotExist(err) {
		t.Error("report mode created _reclaimed/")
	}
}

func TestReclaimExecutesAndPreservesEntries(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, n := range []string{"alpha", "beta", "gamma"} {
		if _, err := s.Save(Memory{Name: n, Description: "d", Type: TypeProject, Body: "body"}); err != nil {
			t.Fatal(err)
		}
	}
	before := namesOf(t, s)
	giant := injectMixedDamage(t, s.Dir)

	r, err := ReclaimMalformedIndex(s.Dir)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	// Acceptance #2: zero entry loss — the List() name set is identical.
	after := namesOf(t, s)
	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Fatalf("entry names changed: before %v after %v", before, after)
	}
	// The giant line is gone from the index, quarantine and backup exist.
	idxText := readIndexBytes(t, filepath.Join(s.Dir, indexFile))
	if strings.Contains(idxText, giant[:100]) {
		t.Error("giant line still in MEMORY.md after reclaim")
	}
	if r.QuarantineFile == "" || r.BackupFile == "" {
		t.Fatalf("reclaim artifacts missing: %+v", r)
	}
	if _, err := os.Stat(r.QuarantineFile); err != nil {
		t.Errorf("quarantine file: %v", err)
	}
	if _, err := os.Stat(r.BackupFile); err != nil {
		t.Errorf("backup file: %v", err)
	}
	// The damaged-but-alive line was rebuilt (canonical em-dash form back).
	if !strings.Contains(idxText, "(alpha.md) — [") {
		t.Errorf("alpha line not rebuilt:\n%s", idxText)
	}
	// Provenance note at the head.
	if !strings.HasPrefix(idxText, "<!-- tl2406:") {
		t.Errorf("reclaim note missing at head:\n%s", idxText)
	}
	// Short damaged and orphan lines were preserved, never deleted.
	if !strings.Contains(idxText, "ghost.md") {
		t.Error("short dead-target line was deleted (must be preserved for human decision)")
	}
	if !strings.Contains(idxText, "orphan junk") {
		t.Error("short orphan line was deleted (must be preserved for human decision)")
	}
}

func TestReclaimIdempotent(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Save(Memory{Name: "alpha", Description: "d", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	injectMixedDamage(t, s.Dir)
	if _, err := ReclaimMalformedIndex(s.Dir); err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(s.Dir, indexFile)
	first := readIndexBytes(t, idx)

	r2, err := ReclaimMalformedIndex(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if r2.GiantLines != 0 || r2.RebuiltLines != 0 {
		t.Fatalf("second run still found work: giant=%d rebuilt=%d", r2.GiantLines, r2.RebuiltLines)
	}
	if second := readIndexBytes(t, idx); second != first {
		t.Fatalf("second reclaim changed the file:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestReclaimBackupFailureAborts(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Save(Memory{Name: "alpha", Description: "d", Type: TypeProject, Body: "body"}); err != nil {
		t.Fatal(err)
	}
	injectMixedDamage(t, s.Dir)
	// Sabotage: _reclaimed exists as a FILE → MkdirAll fails before backup.
	if err := os.WriteFile(filepath.Join(s.Dir, ReclaimedDirName), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(s.Dir, indexFile)
	before := readIndexBytes(t, idx)

	if _, err := ReclaimMalformedIndex(s.Dir); err == nil {
		t.Fatal("reclaim should report the backup failure")
	}
	if after := readIndexBytes(t, idx); after != before {
		t.Fatal("MEMORY.md changed despite the backup failure (acceptance #4)")
	}
}

func TestReclaimInjectionChainUnchanged(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, n := range []string{"alpha", "beta"} {
		if _, err := s.Save(Memory{Name: n, Description: "d", Type: TypeProject, Body: "body"}); err != nil {
			t.Fatal(err)
		}
	}
	injectMixedDamage(t, s.Dir)
	now := time.Now()
	injectionBefore := s.RenderInjectionIndex(s.ListAll(), now)
	indexBefore := s.Index()

	if _, err := ReclaimMalformedIndex(s.Dir); err != nil {
		t.Fatal(err)
	}
	// Acceptance #3: the injection chain (built from the fact files, not from
	// MEMORY.md) is byte-identical before and after the reclaim.
	if got := s.RenderInjectionIndex(s.ListAll(), now); got != injectionBefore {
		t.Fatalf("RenderInjectionIndex drifted:\n--- before ---\n%s\n--- after ---\n%s", injectionBefore, got)
	}
	if got := s.Index(); got != indexBefore {
		t.Fatalf("Index drifted:\n--- before ---\n%s\n--- after ---\n%s", indexBefore, got)
	}
}

func TestReportOnBackupFileReadOnly(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, indexFile)
	fixture := "- [a](a.md) — x\n" + strings.Repeat("y", 2*ManagedIndexLineMaxBytes) + "\n"
	if err := os.WriteFile(src, []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "MEMORY-copy.md.bak")
	if err := copyFileSync(src, backup); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ReportMalformedIndex(backup)
	if err != nil {
		t.Fatal(err)
	}
	if r.GiantLines != 1 || r.ManagedLines != 1 {
		t.Fatalf("backup report mismatch: %+v", r)
	}
	st2, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if !st2.ModTime().Equal(st.ModTime()) {
		t.Error("report mode modified the backup file")
	}
	if b := readIndexBytes(t, backup); b != fixture {
		t.Error("report mode changed the backup content")
	}
}
