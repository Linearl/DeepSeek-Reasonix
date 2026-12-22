package memory

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl2406 tests for the streaming index scanner: bounded memory on giant
// lines, encoding rejection, and BOM handling.

func TestScanIndexLinesBasic(t *testing.T) {
	input := "alpha\n\nbeta\ngamma" // no trailing newline
	var got []indexLine
	if _, err := scanIndexLines(strings.NewReader(input), func(l indexLine) error {
		got = append(got, l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wantText := []string{"alpha", "", "beta", "gamma"}
	if len(got) != len(wantText) {
		t.Fatalf("scanned %d lines, want %d: %+v", len(got), len(wantText), got)
	}
	for i, w := range wantText {
		if got[i].text != w {
			t.Fatalf("line %d = %q, want %q", i+1, got[i].text, w)
		}
		if got[i].number != i+1 {
			t.Fatalf("line %d carries number %d", i+1, got[i].number)
		}
	}
}

func TestScanIndexLinesCRLF(t *testing.T) {
	var got []indexLine
	if _, err := scanIndexLines(strings.NewReader("a\r\nb\r\n"), func(l indexLine) error {
		got = append(got, l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// CR stays in the text (callers TrimRight "\r" like the pre-tl2406 code).
	if len(got) != 2 || got[0].text != "a\r" || got[1].text != "b\r" {
		t.Fatalf("CRLF scan mismatch: %+v", got)
	}
}

func TestScanIndexLinesGiantLineTruncated(t *testing.T) {
	// A 5MB single line must not materialize: the surfaced text is capped at
	// ManagedIndexLineMaxBytes and the original length is reported separately.
	giant := strings.Repeat("x", 5*1024*1024)
	input := "first\n" + giant + "\nlast\n"
	var lines []indexLine
	if _, err := scanIndexLines(strings.NewReader(input), func(l indexLine) error {
		lines = append(lines, l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 {
		t.Fatalf("scanned %d lines, want 3", len(lines))
	}
	g := lines[1]
	if !g.truncated {
		t.Fatal("giant line not marked truncated")
	}
	if len(g.text) != ManagedIndexLineMaxBytes {
		t.Fatalf("giant line text = %d bytes, want capped at %d", len(g.text), ManagedIndexLineMaxBytes)
	}
	if g.byteLen != int64(len(giant)) {
		t.Fatalf("giant line byteLen = %d, want %d", g.byteLen, len(giant))
	}
	if lines[2].text != "last" {
		t.Fatalf("line after the giant line lost: %q", lines[2].text)
	}
}

func TestScanIndexLinesUTF16Rejected(t *testing.T) {
	// UTF-16LE BOM: byte-oriented classification would misclassify every
	// managed line, so the scanner fails loudly instead.
	utf16le := []byte{0xFF, 0xFE, 'a', 0, 'b', 0}
	if _, err := scanIndexLines(bytes.NewReader(utf16le), func(l indexLine) error { return nil }); !errors.Is(err, errIndexEncodingUnsupported) {
		t.Fatalf("UTF-16LE scan err = %v, want errIndexEncodingUnsupported", err)
	}
	utf16be := []byte{0xFE, 0xFF, 0, 'a', 0, 'b'}
	if _, err := scanIndexLines(bytes.NewReader(utf16be), func(l indexLine) error { return nil }); !errors.Is(err, errIndexEncodingUnsupported) {
		t.Fatalf("UTF-16BE scan err = %v, want errIndexEncodingUnsupported", err)
	}
}

func TestScanIndexLinesUTF8BOMSkipped(t *testing.T) {
	input := "\xEF\xBB\xBF- [a](a.md) — keep\n"
	var got []indexLine
	if _, err := scanIndexLines(strings.NewReader(input), func(l indexLine) error {
		got = append(got, l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.HasPrefix(got[0].text, "- [a]") {
		t.Fatalf("BOM not skipped: %+v", got)
	}
	if !indexLineRe.MatchString(got[0].text) {
		t.Fatalf("BOM-prefixed managed line no longer matches indexLineRe: %q", got[0].text)
	}
}

func TestScanIndexLinesVisitErrorPropagates(t *testing.T) {
	sentinel := errors.New("stop")
	_, err := scanIndexLines(strings.NewReader("a\nb\nc\n"), func(l indexLine) error {
		if l.text == "b" {
			return sentinel
		}
		return nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("visit error not propagated: %v", err)
	}
}

// TestScanNeverBuffersWholeFile is the structural half of the memory-safety
// gate (acceptance #6): the scanner reads through a fixed bufio.Reader, so no
// code path in index_scan.go may call whole-file readers. The dynamic
// sublinearity assertion lives in TestReclaimAllocSublinearInInput.
func TestNoWholeFileIndexReads(t *testing.T) {
	// Static guard: the old readIndexIn pattern — an encoding-decoding whole
	// read of MEMORY.md — must not come back. Reads it directly from this
	// package's sources so the guard trips on the exact regression shape.
	names, err := filepath.Glob("index_*.go")
	if err != nil {
		t.Fatal(err)
	}
	names = append(names, "store.go", "store_index.go", "reclaim.go")
	for _, n := range names {
		if strings.HasSuffix(n, "_test.go") {
			continue // this test's own banned-pattern literals must not self-trip
		}
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatalf("read %s: %v", n, err)
		}
		src := string(b)
		for _, banned := range []string{
			"ReadFileUTF8(filepath.Join(dir, indexFile))",
			"os.ReadFile(filepath.Join(dir, indexFile))",
			"io.ReadAll(",
		} {
			if strings.Contains(src, banned) {
				t.Fatalf("%s contains banned whole-file read pattern %q (tl2406 memory-safety gate)", n, banned)
			}
		}
	}
}
