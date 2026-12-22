package memory

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// indexLinesExceptIn returns the managed MEMORY.md lines keyed by filename stem,
// dropping the entry for name and reporting whether it was present.
//
// tl2406: streams the file (scanIndexLines) instead of the previous
// whole-file readIndexIn — the write path must never materialize the full
// index in memory (tl2404 incident: a 4.2GB malformed index peaked ~8.4GB on
// every save). Non-managed lines are skipped here by construction: the
// keep-map only ever holds managed lines, so a giant malformed line costs one
// bounded scan, not one full-file allocation. A giant managed line (matched
// by prefix despite truncation) is kept truncated — safe, because its only
// consumer is flushIndexIn, which replaces it with the fresh render or drops
// it; the truncated text itself is never written back verbatim.
func indexLinesExceptIn(dir, name string) (map[string]string, bool, error) {
	f, err := os.Open(filepath.Join(dir, indexFile))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, false, nil
		}
		return nil, false, err
	}
	defer f.Close()
	keep := map[string]string{}
	contains := false
	_, err = scanIndexLines(f, func(l indexLine) error {
		trimmed := strings.TrimRight(l.text, "\r")
		if mt := indexLineRe.FindStringSubmatch(trimmed); mt != nil {
			if mt[1] == name {
				contains = true
			} else {
				keep[mt[1]] = trimmed
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errIndexEncodingUnsupported) {
			slog.Error("memory: MEMORY.md is not UTF-8; refusing to rewrite", "dir", dir)
		}
		return nil, false, err
	}
	return keep, contains, nil
}

func removeMemoryFromDir(path, name string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	dir := filepath.Dir(path)
	lines, _, err := indexLinesExceptIn(dir, name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return flushIndexIn(dir, lines)
}
