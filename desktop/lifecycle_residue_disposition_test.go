package main

// Ported from the retired task-377 gate guard test (tl2054): the gate never
// changed report behavior after task 1018, so the file went away with it —
// but three pieces of NON-gate coverage lived there and are kept here,
// rewritten without the removed runtime knob:
//  1. the scan-level disposition counts (benign read-and-clear, abnormal
//     reported — task 1018-fix2),
//  2. the legacy v1 observation path staying report-always,
//  3. the task-1027 wedge-point metrics bucket.
// The 847 structural fixes (restart-marker vouch + startup sweep) keep their
// own regression files untouched.

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/internal/config"
	"reasonix/internal/repair"
)

// Task 1018 (read-and-clear) + 1018-fix2 (abnormal phases keep reporting):
// one scan over four residue phases yields exactly two pending reports —
// the two benign phases (clean shutdown already underway) are cleared, the
// two abnormal phases (wedged + unknown) each write one, since they have no
// other crash sink (go.fatal / recoverToPending need a live process).
func TestLifecycleResidueBenignClearedAbnormalReported(t *testing.T) {
	runScan := func(t *testing.T) int {
		t.Helper()
		removeAllPendingCrashes()
		app := NewApp()
		app.lifecycle.previousRuns = []desktopLifecycleObservation{
			{Phase: "shutting_down", Version: "v1", Channel: "stable"},
			{Phase: "healthy", Version: "v1", Channel: "stable"},
			{Phase: "wedged", Version: "v1", Channel: "stable"},
			{Phase: "something_new", Version: "v1", Channel: "stable"},
		}
		app.recordPreviousRunDiagnostics()
		return pendingReportCount(t)
	}

	if got := runScan(t); got != 2 {
		t.Fatalf("pending reports = %d, want 2 (benign cleared, wedged + unknown reported — task 1018-fix2)", got)
	}
	removeAllPendingCrashes()

	// The phase classifier survives as the disposition label for the log and
	// the startup sweep: benign phases stay benign, wedged/unknown stay
	// abnormal.
	if !lifecycleNoiseBenign("shutting_down") || !lifecycleNoiseBenign("healthy") {
		t.Fatal("benign phases misclassified")
	}
	if lifecycleNoiseBenign("wedged") || lifecycleNoiseBenign("starting") || lifecycleNoiseBenign(" wedged ") {
		t.Fatal("non-benign phases must never classify as benign")
	}
}

// The read-and-clear never touches the legacy v1 startup observation path:
// an abnormal legacy observation still writes its report.
func TestLegacyAbnormalObservationStillReports(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	app.lifecycle.previousRun = repair.PreviousRunObservation{Abnormal: true, Phase: "shutting_down"}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("legacy abnormal observation suppressed: %d reports, want 1", got)
	}
}

// Task 1027 (issue #60): the metrics stream is the aggregatable companion
// surface — a wedged observation bumps the named bucket (tab-ID suffix
// enumerated away) so remote cuts can slice by wedge point without parsing
// report text. Planned-exit observations never touch the signal.
func TestWedgedResidueBumpsWedgePointMetric(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	agg := appstats.NewAggregator(config.MemoryUserDir(), version)
	if err := os.MkdirAll(filepath.Dir(agg.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	app.metrics.Store(agg)
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "wedged", Version: "v1", Channel: "stable", PID: 4242, WedgePoint: "closing_tab:webview-abc"},
		{Phase: "healthy", Version: "v1", Channel: "stable", PID: 4243},
	}
	app.recordPreviousRunDiagnostics()

	m := app.metrics.Load()
	if m == nil {
		t.Fatal("metrics aggregator missing after NewApp")
	}
	// recordPreviousRunDiagnostics persists on completion — the counters
	// have drained into the pending file by now.
	pending := appstats.ReadCounters(m.Path)
	if got := pending["desktop_exit_wedge_point"]["closing_tab"]; got != 1 {
		t.Fatalf("desktop_exit_wedge_point/closing_tab = %d, want 1 (enumerated stage bucket)", got)
	}
	if _, ok := pending["desktop_exit_wedge_point"]["healthy"]; ok {
		t.Fatal("a non-wedged exit must never bump the wedge point signal")
	}
}
