// tl2406 Block A: one-shot identify/quarantine/repair for malformed MEMORY.md
// index lines — the surviving-stock cleanup tl2404's stopgap and tl2405's
// write-side cap do not cover. Task book §四.A: the criterion is structural
// parseability (never length); the disposition is quarantine (reversible);
// damaged lines with live fact files are rebuilt from the frontmatter
// (idempotent); everything streams, so reporting on multi-GB backups is safe.
// Failure isolation: backup/quarantine failure aborts with MEMORY.md
// byte-identical; a nothing-to-do run writes nothing.
package memory

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	fileutil "reasonix/internal/fileutil"
)

// ReclaimReport is the dry-run / execution report for one index file.
type ReclaimReport struct {
	// Source is the file the report describes (MEMORY.md path, or an arbitrary
	// backup file for report-only runs).
	Source string
	// DryRun reports whether the run only measured (no files written).
	DryRun bool

	TotalLines    int   // every physical line scanned
	BlankLines    int   // empty lines (preserved, not counted as content)
	ManagedLines  int   // healthy managed index lines (preserved as-is)
	RebuiltLines  int   // damaged lines rebuilt from their fact file
	SkippedDamage int   // damaged lines whose target could not be resolved (preserved; needs a human decision)
	GiantLines    int   // giant lines quarantined (execution) or to be quarantined (dry-run)
	GiantBytes    int64 // original bytes of the giant lines
	OrphanShort   int   // short non-empty lines with no parseable target (preserved; needs a human decision)
	HandLines     int   // other preserved hand-written lines (headings, prose)

	OriginalBytes int64 // source file size in bytes
	ReleasedBytes int64 // bytes the index sheds: quarantined lines + rebuild shrinkage

	QuarantineFile string // execution: _reclaimed/MEMORY-malformed-<ts>.md
	BackupFile     string // execution: _reclaimed/MEMORY-before-reclaim-<ts>.md
	ReclaimNote    string // execution: the provenance comment injected at the file head ("" when nothing was reclaimed)

	// Samples holds bounded previews of the first non-preserved lines
	// (damaged/giant/orphan), for the task-book "20 lines for human review".
	Samples []string
}

// reclaimSampleMax bounds each sample preview; sample count is capped at 20.
const (
	reclaimSampleMax     = 20
	reclaimSamplePreview = 200
)

// ReportMalformedIndex streams one index-like file (the live MEMORY.md or any
// backup copy) and returns the classification report without touching any
// file. Safe on arbitrarily large backups: memory stays O(scan buffer).
func ReportMalformedIndex(path string) (ReclaimReport, error) {
	f, err := os.Open(path)
	if err != nil {
		return ReclaimReport{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ReclaimReport{}, err
	}
	r := ReclaimReport{Source: path, DryRun: true, OriginalBytes: info.Size()}
	_, err = scanIndexLines(f, func(l indexLine) error {
		classifyReclaimLine(&r, l)
		return nil
	})
	if errors.Is(err, errIndexEncodingUnsupported) {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	return r, err
}

// classifyReclaimLine folds one scanned line into the report counters. Shared
// by the report-only and the executing paths so both always agree on the
// classes.
func classifyReclaimLine(r *ReclaimReport, l indexLine) {
	r.TotalLines++
	trimmed := strings.TrimRight(l.text, "\r")
	switch {
	case trimmed == "":
		r.BlankLines++
	case indexLineRe.MatchString(trimmed):
		r.ManagedLines++
	case indexTargetRe.MatchString(trimmed):
		name := indexLineTargetName(trimmed)
		dir := filepath.Dir(r.Source)
		if fresh, ok := rebuildIndexLine(dir, name); ok {
			r.RebuiltLines++
			r.ReleasedBytes += l.byteLen - int64(len(fresh))
			r.addSample("rebuild", trimmed)
		} else if len(trimmed) >= ManagedIndexLineMaxBytes {
			// Damaged shape + dead target + giant: quarantine subclass (the
			// flush path quarantines these too — no immortality either way).
			r.GiantLines++
			r.GiantBytes += l.byteLen
			r.ReleasedBytes += l.byteLen
			r.addSample("giant", trimmed)
		} else {
			r.SkippedDamage++
			r.addSample("damaged", trimmed)
		}
	case len(trimmed) >= ManagedIndexLineMaxBytes:
		r.GiantLines++
		r.GiantBytes += l.byteLen
		r.ReleasedBytes += l.byteLen
		r.addSample("giant", trimmed)
	default:
		// Neither managed nor damaged and short: hand-written content
		// (headings, prose) or true short orphans. Both are PRESERVED — the
		// distinction is report-only (a leading # marks a heading).
		if strings.HasPrefix(trimmed, "#") {
			r.HandLines++
		} else {
			r.OrphanShort++
		}
		r.addSample("kept", trimmed)
	}
}

// addSample appends a bounded preview to the report's human-review samples.
func (r *ReclaimReport) addSample(class, trimmed string) {
	if len(r.Samples) >= reclaimSampleMax {
		return
	}
	preview := trimmed
	if len(preview) > reclaimSamplePreview {
		preview = preview[:reclaimSamplePreview] + "…"
	}
	r.Samples = append(r.Samples, fmt.Sprintf("[%s] %s", class, preview))
}

// ReclaimMalformedIndex runs the one-shot cleanup over dir's MEMORY.md:
// backup → stream-rewrite (rebuild damaged lines in place, quarantine giant
// lines, preserve hand content) → atomic publish. A run with nothing to do
// writes nothing (idempotent). Any failure leaves MEMORY.md byte-identical.
func ReclaimMalformedIndex(dir string) (ReclaimReport, error) {
	memoryStoreMutationMu.Lock()
	defer memoryStoreMutationMu.Unlock()

	path := filepath.Join(dir, indexFile)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ReclaimReport{Source: path, DryRun: false}, nil
		}
		return ReclaimReport{}, err
	}
	r := ReclaimReport{Source: path}
	info, err := f.Stat()
	if err == nil {
		r.OriginalBytes = info.Size()
	}
	_, err = scanIndexLines(f, func(l indexLine) error {
		classifyReclaimLine(&r, l)
		return nil
	})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if errors.Is(err, errIndexEncodingUnsupported) {
			slog.Error("memory: reclaim refused: MEMORY.md is not UTF-8", "path", path)
		}
		return ReclaimReport{}, err
	}

	// Idempotence: nothing damaged and nothing giant → do not touch any file.
	if r.RebuiltLines == 0 && r.GiantLines == 0 {
		r.DryRun = false
		return r, nil
	}

	qdir := filepath.Join(dir, ReclaimedDirName)
	if err := os.MkdirAll(qdir, 0o755); err != nil {
		return ReclaimReport{}, fmt.Errorf("memory: reclaim aborted: create %s: %w (MEMORY.md unchanged)", qdir, err)
	}

	// Backup first — the rollback source. A failure here aborts before any
	// mutation (acceptance #4).
	ts := time.Now().UTC().Format("20060102-150405")
	backupPath := filepath.Join(qdir, fmt.Sprintf("MEMORY-before-reclaim-%s.md", ts))
	if err := copyFileSync(path, backupPath); err != nil {
		slog.Error("memory: reclaim aborted: backup failed (MEMORY.md unchanged)",
			"dir", dir, "backup", backupPath, "err", err)
		return ReclaimReport{}, fmt.Errorf("memory: reclaim aborted: backup failed: %w (MEMORY.md unchanged)", err)
	}
	r.BackupFile = backupPath

	// The quarantine file name and the head note are decided before the
	// rewrite so the note can reference them (dry-run never reaches here).
	qpath := filepath.Join(qdir, fmt.Sprintf("MEMORY-malformed-%s.md", ts))
	r.ReclaimNote = fmt.Sprintf("<!-- tl2406: reclaimed %d malformed line(s), rebuilt %d damaged line(s); quarantine=%s backup=%s -->",
		r.GiantLines, r.RebuiltLines, filepath.Base(qpath), filepath.Base(backupPath))
	if err := rewriteIndexReclaim(dir, path, &r, qpath); err != nil {
		slog.Error("memory: reclaim aborted (MEMORY.md unchanged)", "dir", dir, "err", err)
		return ReclaimReport{}, err
	}
	r.QuarantineFile = qpath
	slog.Warn("memory: reclaimed malformed index lines",
		"dir", dir, "giant", r.GiantLines, "rebuilt", r.RebuiltLines,
		"released_bytes", r.ReleasedBytes, "quarantine", qpath, "backup", backupPath)
	return r, nil
}

// copyFileSync streams src → dst with an fsync, never holding more than the
// copy buffer in memory.
func copyFileSync(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	return copyFileSyncTo(in, dst)
}

// copyFileSyncTo owns in: it closes the source BEFORE the publish, because
// PublishStagedWrite renames onto a path that may be src itself (backup of
// MEMORY.md) and a still-open handle blocks that rename on Windows (no
// FILE_SHARE_DELETE).
func copyFileSyncTo(in *os.File, dst string) error {
	out, err := os.CreateTemp(filepath.Dir(dst), ".atomic-*.tmp")
	if err != nil {
		in.Close()
		return err
	}
	tmpPath := out.Name()
	_, copyErr := io.Copy(out, in)
	closeErr := in.Close()
	if copyErr != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if closeErr != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return fileutil.PublishStagedWrite(tmpPath, dst)
}

// rewriteIndexReclaim is the executing rewrite: managed/hand lines preserved
// byte-for-byte, damaged lines rebuilt in place, giant lines quarantined into
// qpath and removed, provenance note injected at the head. Publishes
// atomically; quarantine lands before the publish.
func rewriteIndexReclaim(dir, path string, r *ReclaimReport, qpath string) error {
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

	var qf *os.File
	defer func() {
		if qf != nil {
			name := qf.Name()
			_ = qf.Close()
			_ = os.Remove(name) // undoable until the publish commits
		}
	}()

	bw := bufio.NewWriterSize(tmp, indexScanBufferBytes)
	_, _ = bw.WriteString(r.ReclaimNote)
	_ = bw.WriteByte('\n')

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	// NOTE: no defer — the source handle must be closed before the publish
	// (the rename target IS this file; an open handle blocks it on Windows).
	_, err = scanIndexLines(f, func(l indexLine) error {
		trimmed := strings.TrimRight(l.text, "\r")
		switch {
		case trimmed == "":
			// Blank (or CR-only) line: the flush path writes a bare newline
			// for these, so the reclaim keeps the same shape.
			_ = bw.WriteByte('\n')
		case indexLineRe.MatchString(trimmed):
			_, _ = bw.WriteString(trimmed)
			_ = bw.WriteByte('\n')
		case indexTargetRe.MatchString(trimmed):
			name := indexLineTargetName(trimmed)
			if fresh, ok := rebuildIndexLine(dir, name); ok {
				_, _ = bw.WriteString(fresh)
			} else if len(trimmed) >= ManagedIndexLineMaxBytes {
				// Giant + failed rebuild: quarantine (matches classifyIndexFile).
				if err := quarantineGiantLine(qpath, &qf, l, trimmed); err != nil {
					return fmt.Errorf("memory: reclaim aborted: %w", err)
				}
				// not written to the new index
			} else {
				_, _ = bw.WriteString(trimmed)
			}
			_ = bw.WriteByte('\n')
		case len(trimmed) >= ManagedIndexLineMaxBytes:
			if err := quarantineGiantLine(qpath, &qf, l, trimmed); err != nil {
				return fmt.Errorf("memory: reclaim aborted: %w", err)
			}
			// not written to the new index
		default:
			_, _ = bw.WriteString(trimmed)
			_ = bw.WriteByte('\n')
		}
		return nil
	})
	// Close the source before the staging publish (Windows rename barrier).
	if cerr := f.Close(); cerr != nil {
		return cerr
	}
	if err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	// Close before publish: the rename in PublishStagedWrite is blocked on
	// Windows while the staging handle is still open.
	if err := tmp.Close(); err != nil {
		return err
	}
	// Quarantine lands before the publish (same rationale as the flush path:
	// a re-run may duplicate records, content is never lost).
	if qf != nil {
		if err := qf.Close(); err != nil {
			_ = os.Remove(qpath)
			return fmt.Errorf("memory: reclaim aborted: quarantine finalize: %w", err)
		}
		qf = nil
	}
	published = true
	return fileutil.PublishStagedWrite(tmpPath, path)
}
