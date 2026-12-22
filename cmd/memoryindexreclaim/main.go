// memoryindexreclaim — tl2406 one-shot tool for malformed MEMORY.md index
// lines: report (dry-run) and reclaim (quarantine + repair). The runtime
// write-side self-healing lives in internal/memory; this tool handles the
// surviving stock and reports backups without touching them. Reclaim backs
// MEMORY.md up into <dir>/_reclaimed/, rebuilds damaged lines with live fact
// files, quarantines giant lines, preserves hand content, publishes
// atomically — any failing step aborts with MEMORY.md unchanged.
package main

import (
	"flag"
	"fmt"
	"os"

	"reasonix/internal/memory"
)

func main() {
	file := flag.String("file", "", "report-only target: any MEMORY.md or backup file path")
	dir := flag.String("dir", "", "memory directory holding the live MEMORY.md")
	report := flag.Bool("report", false, "dry-run: report only, write nothing")
	execute := flag.Bool("execute", false, "execute the reclaim on <dir>/MEMORY.md")
	flag.Parse()

	switch {
	case *file != "":
		r, err := memory.ReportMalformedIndex(*file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "memoryindexreclaim: %v\n", err)
			os.Exit(1)
		}
		printReport(r)
	case *dir != "" && *execute:
		r, err := memory.ReclaimMalformedIndex(*dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "memoryindexreclaim: %v\n", err)
			os.Exit(1)
		}
		printReport(r)
		fmt.Printf("\nOK: reclaimed. Verify with -dir %s -report, then with the desktop memory panel.\n", *dir)
	case *dir != "" && *report:
		r, err := memory.ReportMalformedIndex(mustIndexPath(*dir))
		if err != nil {
			fmt.Fprintf(os.Stderr, "memoryindexreclaim: %v\n", err)
			os.Exit(1)
		}
		printReport(r)
	default:
		fmt.Fprintln(os.Stderr, `usage:
  memoryindexreclaim -file <path>            read-only report for any MEMORY.md or backup file
  memoryindexreclaim -dir <dir> -report      dry-run report for <dir>/MEMORY.md
  memoryindexreclaim -dir <dir> -execute     reclaim: backup + rebuild + quarantine, atomic publish
                                             (idempotent: nothing-to-do writes nothing)
exit codes: 0 success, 1 error, 2 usage`)
		os.Exit(2)
	}
}

func mustIndexPath(dir string) string {
	return dir + string(os.PathSeparator) + "MEMORY.md"
}

func printReport(r memory.ReclaimReport) {
	mode := "report (read-only)"
	if !r.DryRun {
		mode = "execute"
	}
	fmt.Printf("source: %s\nmode: %s\n", r.Source, mode)
	fmt.Printf("original: %d bytes, %d lines\n", r.OriginalBytes, r.TotalLines)
	fmt.Printf("lines: %d managed, %d blank, %d hand-written\n", r.ManagedLines, r.BlankLines, r.HandLines)
	fmt.Printf("damaged: %d rebuildable, %d skipped (target missing/unreadable)\n", r.RebuiltLines, r.SkippedDamage)
	fmt.Printf("giant: %d line(s), %d bytes -> quarantine\n", r.GiantLines, r.GiantBytes)
	fmt.Printf("short orphans (preserved, needs human decision): %d\n", r.OrphanShort)
	fmt.Printf("released: %d bytes\n", r.ReleasedBytes)
	if r.BackupFile != "" {
		fmt.Printf("backup: %s\n", r.BackupFile)
	}
	if r.QuarantineFile != "" {
		fmt.Printf("quarantine: %s\n", r.QuarantineFile)
	}
	if r.ReclaimNote != "" {
		fmt.Printf("head note: %s\n", r.ReclaimNote)
	}
	if len(r.Samples) > 0 {
		fmt.Printf("\nsamples (%d of the non-preserved lines, previews truncated):\n", len(r.Samples))
		for _, s := range r.Samples {
			fmt.Printf("  %s\n", s)
		}
	}
}
