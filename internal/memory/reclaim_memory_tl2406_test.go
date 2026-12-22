package memory

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// tl2406 acceptance #6 (memory-safety gate): the reclaim tooling must not
// grow its peak allocation linearly with the input file. Two structurally
// identical samples (same shape, same line counts ratio, 8x apart in volume)
// are reclaimed while sampling runtime.MemStats.TotalAlloc — a monotonic
// cumulative counter immune to GC timing. The streaming implementation
// allocates the scan/staging buffers once, so the 8x sample must stay far
// below 8x the allocations of the 1x sample. A whole-file read would push the
// big sample's TotalAlloc up by its full size and trip this test.
func TestReclaimAllocSublinearInInputSize(t *testing.T) {
	if testing.Short() {
		t.Skip("alloc comparison needs real fixtures")
	}
	const giantRunes = 256 * 1024 // per giant line, ~768KB in UTF-8
	build := func(t *testing.T, giants int) string {
		dir := t.TempDir()
		s := Store{Dir: dir}
		if _, err := s.Save(Memory{Name: "alpha", Description: "d", Type: TypeProject, Body: "body"}); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		b.WriteString(readIndexBytes(t, filepath.Join(dir, indexFile)))
		for i := 0; i < giants; i++ {
			b.WriteString("- [标题")
			b.WriteString(strings.Repeat("锟", giantRunes))
			b.WriteString("\n")
		}
		if err := os.WriteFile(filepath.Join(dir, indexFile), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	sample := func(t *testing.T, giants int) (alloc uint64) {
		dir := build(t, giants)
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := ReclaimMalformedIndex(dir); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}

	small := sample(t, 2)  // ~1.5MB input
	large := sample(t, 16) // ~12MB input, 8x the small sample

	t.Logf("alloc small(2 giants)=%dKB large(16 giants)=%dKB ratio=%.2f",
		small/1024, large/1024, float64(large)/float64(small))
	// Linear-in-input behavior would land at ~8x. Streaming should be ~1x.
	// The 5x ceiling leaves room for allocator noise while still failing any
	// whole-file materialization.
	if small == 0 {
		t.Fatal("no allocation measured for the small sample")
	}
	if large > small*5 {
		t.Fatalf("peak allocation grew superlinearly: large=%d small=%d (ratio %.1f > 5) — whole-file read suspected",
			large, small, float64(large)/float64(small))
	}
}
