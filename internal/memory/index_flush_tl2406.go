// tl2406: streaming rewrite of flushIndexIn — the structural fix for the
// malformed-index-line immortality bug (tl2404, task book §二①/§四.B). The old
// flush preserved every non-matching line verbatim, so a malformed line (em-dash
// eaten by a UTF-8↔GBK double decode) lived forever at ~8.4GB per save. The
// rewrite streams twice: managed lines replace/drop; damaged lines with a live
// target rebuild; giant lines quarantine into _reclaimed/; hand prose stays
// byte-for-byte; quarantine failure aborts with MEMORY.md unchanged. Healthy
// files come out byte-identical.
package memory

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	fileutil "reasonix/internal/fileutil"
)

// giantLinePreviewBytes bounds the preview copied into the quarantine file.
// Full original bytes live in the pre-reclaim backup, not in the quarantine
// records, so the quarantine file stays bounded even for an 18MB line.
const giantLinePreviewBytes = 200

// indexClassification: pass-1 read-only outcome plus pass-2 quarantine state.
type indexClassification struct {
	// hasIndex distinguishes "no MEMORY.md yet" (empty preserved section) from
	// a scanned file.
	hasIndex bool
	// preservedEmpty mirrors the pre-tl2406 flag: no managed line had a fresh
	// line to write and no non-blank non-managed line survives. When true and
	// new entries exist, the file starts with the "# Memory" header.
	preservedEmpty bool
	// rebuilds caches pass-1 rebuild results keyed by line number so pass 2
	// never re-reads fact files.
	rebuilds map[int]string
	// giantCount / giantBytes aggregate the giant lines found (pass 1 only;
	// pass 2 quarantines them).
	giantCount int
	giantBytes int64
	// skippedDamage counts short damaged lines whose rebuild failed (kept
	// verbatim; one aggregated Warn per flush instead of per-line spam).
	skippedDamage int
	// trailingNewline: the source ends with a newline (pre-tl2406 SplitSeq
	// turned that into an extra preserved blank line; reproduced in pass 2).
	trailingNewline bool

	// Pass-2 quarantine state. quarantineFile is the lazily opened record
	// file; publishQuarantine closes it after the staged content is durable
	// and before the index replacement publishes.
	dir              string
	quarantineFile   *os.File
	quarantinePath   string
	quarantined      int
	quarantinedBytes int64
}

// indexStreamWriter writes classified lines to the staging file while
// reproducing the pre-tl2406 output tail semantics (trailing blank-line runs
// collapse to a single newline; an all-blank file with no new entries writes
// empty).
type indexStreamWriter struct {
	w             *bufio.Writer
	pending       int   // consecutive strictly-empty lines not yet written
	body          bool  // any non-empty line written
	headerWritten bool  // "# Memory\n\n" prologue already written
	bytes         int64 // total bytes written so far (tl2405 gate accounting)
}

// header writes the prologue for an empty preserved section with new entries.
// Header mode drops preserved blank lines, like the pre-tl2406 replacement.
func (s *indexStreamWriter) header() {
	s.headerWritten = true
	s.body = true
	s.w.WriteString("# Memory\n\n")
	s.bytes += int64(len("# Memory\n\n"))
}

// line writes one output line. Strictly empty lines are deferred so the
// trailing-blank-line semantics can be reproduced at finish.
func (s *indexStreamWriter) line(text string) {
	if text == "" {
		if !s.headerWritten {
			s.pending++
		}
		return
	}
	s.flushPending()
	s.w.WriteString(text)
	s.w.WriteByte('\n')
	s.bytes += int64(len(text)) + 1
	s.body = true
}

func (s *indexStreamWriter) flushPending() {
	for i := 0; i < s.pending; i++ {
		s.w.WriteByte('\n')
	}
	s.pending = 0
}

// finish emulates the pre-tl2406 strings.TrimRight(result, "\n") + "\n" tail:
// every non-empty output line already carries its newline, so the only work
// left is dropping the trailing blank-line run (which TrimRight removed).
func (s *indexStreamWriter) finish() {
	s.pending = 0
}

// classifyIndexFile is pass 1: read-only streaming classification.
func classifyIndexFile(f *os.File, dir string, lines map[string]string) (indexClassification, error) {
	c := indexClassification{hasIndex: true, preservedEmpty: true, rebuilds: map[int]string{}}
	trailing, err := scanIndexLines(f, func(l indexLine) error {
		trimmed := strings.TrimRight(l.text, "\r")
		switch classifyIndexLine(trimmed) {
		case indexLineManaged:
			if mt := indexLineRe.FindStringSubmatch(trimmed); mt != nil {
				if _, ok := lines[mt[1]]; ok {
					c.preservedEmpty = false
				}
			}
		case indexLineRebuildable:
			name := indexLineTargetName(trimmed)
			if fresh, ok := rebuildIndexLine(dir, name); ok {
				c.rebuilds[l.number] = fresh
				c.preservedEmpty = false
				break
			}
			// Rebuild failed. A GIANT line must not survive either way (the
			// dead-target forensics subclass), so giant failures quarantine too;
			// short failures keep the line and log loudly (hot path never drops).
			if len(trimmed) >= ManagedIndexLineMaxBytes {
				c.giantCount++
				c.giantBytes += l.byteLen
				break
			}
			if strings.TrimSpace(trimmed) != "" {
				c.preservedEmpty = false
			}
			c.skippedDamage++ // aggregated Warn after the scan (no per-line spam)
		case indexLineGiant:
			c.giantCount++
			c.giantBytes += l.byteLen
		case indexLineKeep:
			if strings.TrimSpace(trimmed) != "" {
				c.preservedEmpty = false
			}
		}
		return nil
	})
	c.trailingNewline = trailing
	return c, err
}

// flushIndexIn rewrites MEMORY.md in the given directory from the managed
// lines, preserving hand-written content. See the file comment for the tl2406
// streaming rewrite rationale and line-disposal rules.
func flushIndexIn(dir string, lines map[string]string) error {
	path := filepath.Join(dir, indexFile)

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			// No index yet: preserved section is empty (pre-tl2406 semantics).
			return writeIndexStreaming(path, dir, lines, indexClassification{preservedEmpty: true})
		}
		return err
	}
	c, err := classifyIndexFile(f, dir, lines)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if errors.Is(err, errIndexEncodingUnsupported) {
			slog.Error("memory: MEMORY.md is not UTF-8; refusing to rewrite", "path", path)
		}
		return err
	}
	c.dir = dir
	if c.giantCount > 0 {
		slog.Warn("memory: giant malformed index lines detected; quarantining on this flush",
			"dir", dir, "lines", c.giantCount, "bytes", c.giantBytes)
	}
	if c.skippedDamage > 0 {
		slog.Warn("memory: damaged index lines not rebuildable; preserved verbatim (run memoryindexreclaim for the report)",
			"dir", dir, "lines", c.skippedDamage)
	}
	return writeIndexStreaming(path, dir, lines, c)
}

// writeIndexStreaming is pass 2: staging rewrite + quarantine + sorted new
// entries + atomic publish. Any failure leaves MEMORY.md untouched.
func writeIndexStreaming(path, dir string, lines map[string]string, c indexClassification) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".atomic-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	published := false
	defer func() {
		if !published {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	// Header condition (pre-tl2406): empty preserved section implies no
	// managed line carried a fresh line, so every entry in lines is
	// unprocessed — len(lines) is the equivalent test without the scan.
	writeHeader := c.preservedEmpty && len(lines) > 0

	// Quarantine path decided up front so records/logs reference one exact
	// name; flush and reclaim both run under the store's mutation lock.
	qpath := filepath.Join(dir, ReclaimedDirName, "MEMORY-malformed-"+time.Now().UTC().Format("20060102-150405.000")+".md")

	bw := bufio.NewWriterSize(tmp, indexScanBufferBytes)
	sw := &indexStreamWriter{w: bw}
	if writeHeader {
		sw.header()
	}

	processed := map[string]bool{}
	if c.hasIndex {
		if err := appendIndexScan(bw, sw, path, dir, qpath, lines, processed, &c); err != nil {
			return err
		}
	}

	names := make([]string, 0, len(lines))
	for n := range lines {
		if !processed[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	// Pre-tl2406 byte-compat: a trailing newline survived as one blank line
	// before the appended entries (header mode replaces the section instead).
	if c.hasIndex && c.trailingNewline && !sw.headerWritten && len(names) > 0 {
		sw.line("")
	}
	// tl2405 file-level size gate: past IndexFileMaxBytes a giant append
	// (≥ ManagedIndexLineMaxBytes) is refused, normal entries always pass —
	// degrade this line only, never block the flush (failure-mode ⑨).
	gateLines, gateBytes := 0, int64(0)
	for _, n := range names {
		line := lines[n]
		if len(line) >= ManagedIndexLineMaxBytes && sw.bytes+int64(len(line)) > IndexFileMaxBytes {
			gateLines++
			gateBytes += int64(len(line))
			continue
		}
		sw.line(line)
	}
	if gateLines > 0 {
		slog.Warn("memory: index size gate refused giant-line append; the fact file stays on disk without an index line",
			"dir", dir, "lines", gateLines, "bytes", gateBytes, "file_bytes", sw.bytes, "budget", IndexFileMaxBytes)
	}
	sw.finish()
	if err := bw.Flush(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	// Close before publish: PublishStagedWrite renames the staging file, and a
	// still-open handle blocks that rename on Windows (no FILE_SHARE_DELETE).
	if err := tmp.Close(); err != nil {
		return err
	}
	// Publish order: quarantine closes first, so a successful replacement
	// always has its records on disk; a publish failure only risks duplicate
	// records on the next attempt — never lost content.
	if err := c.publishQuarantine(); err != nil {
		return err
	}
	published = true
	return fileutil.PublishStagedWrite(tmpPath, path)
}

// appendIndexScan streams pass 2: classified output into sw, giant lines
// quarantined into qpath; processed collects written managed names.
func appendIndexScan(bw *bufio.Writer, sw *indexStreamWriter, path, dir, qpath string, lines map[string]string, processed map[string]bool, c *indexClassification) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var qf *os.File
	qCount, qBytes := 0, int64(0)
	abort := func(err error) error {
		if qf != nil {
			name := qf.Name()
			_ = qf.Close()
			_ = os.Remove(name) // quarantine stays undoable until the flush commits
			slog.Error("memory: index flush aborted; giant-line quarantine failed (MEMORY.md unchanged)",
				"dir", dir, "err", err)
		}
		return fmt.Errorf("memory: index flush aborted: %w", err)
	}

	_, err = scanIndexLines(f, func(l indexLine) error {
		trimmed := strings.TrimRight(l.text, "\r")
		switch classifyIndexLine(trimmed) {
		case indexLineManaged:
			if mt := indexLineRe.FindStringSubmatch(trimmed); mt != nil {
				if fresh, ok := lines[mt[1]]; ok {
					sw.line(fresh)
					processed[mt[1]] = true
				}
				// Managed line without a fresh line (fact gone): dropped —
				// a giant managed line disappears here without quarantine.
			}
		case indexLineRebuildable:
			if fresh, ok := c.rebuilds[l.number]; ok {
				sw.line(fresh)
			} else if len(trimmed) >= ManagedIndexLineMaxBytes {
				// Giant + failed rebuild: quarantine (see classifyIndexFile).
				if err := quarantineGiantLine(qpath, &qf, l, trimmed); err != nil {
					return abort(err)
				}
				qCount++
				qBytes += l.byteLen
			} else {
				sw.line(trimmed) // failed rebuild, short line: preserve verbatim
			}
		case indexLineGiant:
			if err := quarantineGiantLine(qpath, &qf, l, trimmed); err != nil {
				return abort(err)
			}
			qCount++
			qBytes += l.byteLen
		case indexLineKeep:
			sw.line(trimmed)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if qf != nil {
		c.quarantineFile = qf
		c.quarantinePath = qpath
		c.quarantined = qCount
		c.quarantinedBytes = qBytes
	}
	return nil
}

// publishQuarantine closes (finalizes) the quarantine file after the staging
// content is durable but before the index replacement publishes.
func (c *indexClassification) publishQuarantine() error {
	if c.quarantineFile == nil {
		return nil
	}
	if err := c.quarantineFile.Close(); err != nil {
		_ = os.Remove(c.quarantineFile.Name())
		c.quarantineFile = nil
		return fmt.Errorf("memory: quarantine finalize failed: %w", err)
	}
	slog.Warn("memory: quarantined giant malformed index lines",
		"dir", c.dir, "lines", c.quarantined, "bytes", c.quarantinedBytes, "file", c.quarantinePath)
	c.quarantineFile = nil
	return nil
}

// openQuarantineFile creates the quarantine record file at qpath (inside
// <dir>/_reclaimed/). Callers decide the timestamped path up front so reports
// and head notes can reference the exact name; an O_EXCL collision (two
// quarantining writers within one timestamp) fails the caller — both flush
// and reclaim run under the store's mutation lock, so this only fires across
// uncoordinated processes and the next attempt succeeds.
func openQuarantineFile(dir, qpath string) (*os.File, error) {
	qdir := filepath.Join(dir, ReclaimedDirName)
	if err := os.MkdirAll(qdir, 0o755); err != nil {
		return nil, fmt.Errorf("create %s: %w", qdir, err)
	}
	f, err := os.OpenFile(qpath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("create quarantine file: %w", err)
	}
	return f, nil
}

// quarantineGiantLine appends one giant line's bounded record to the lazily
// opened quarantine file at qpath.
func quarantineGiantLine(qpath string, qf **os.File, l indexLine, trimmed string) error {
	if *qf == nil {
		f, err := openQuarantineFile(filepath.Dir(filepath.Dir(qpath)), qpath)
		if err != nil {
			return err
		}
		*qf = f
	}
	rec := reclaimRecord{lineNumber: l.number, byteLen: int(l.byteLen), preview: boundedPreview(trimmed)}
	if _, err := fmt.Fprintf(*qf, "%s\n%s\n\n", rec.header(), rec.preview); err != nil {
		return fmt.Errorf("write quarantine record: %w", err)
	}
	return nil
}

// boundedPreview clips a line to giantLinePreviewBytes for the quarantine
// record.
func boundedPreview(trimmed string) string {
	if len(trimmed) > giantLinePreviewBytes {
		return trimmed[:giantLinePreviewBytes]
	}
	return trimmed
}
