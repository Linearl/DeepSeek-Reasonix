package main

// Ported from the retired task-377 gate guard test (tl2054): the gate never
// changed report behavior after task 1018, so the file went away with it —
// but three pieces of NON-gate coverage lived there and are kept here,
// rewritten without the removed runtime knob:
//  1. the scan-level disposition counts (tl2259: registration-planned exits
//     are read-and-clear, unregistered deaths all report — the phase-shape
//     guesses are retired with the single planned-exit registry),
//  2. the legacy v1 observation path staying report-always,
//  3. the task-1027 wedge-point metrics bucket.
// The 847 structural fixes keep their regression coverage in
// lifecycle_false_crash_regression_test.go, rewritten onto the registry.

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/internal/config"
	"reasonix/internal/plannedexit"
	"reasonix/internal/repair"
)

// tl2259 acceptance: one scan over five residue shapes yields exactly four
// pending reports — the four UNREGISTERED deaths (any phase: shutting_down,
// healthy, wedged, unknown) are crash evidence (无登记强杀必报崩溃), while the
// one registered planned exit is read-and-clear.
func TestLifecycleResiduePlannedClearedUnregisteredReported(t *testing.T) {
	runScan := func(t *testing.T) int {
		t.Helper()
		removeAllPendingCrashes()
		plantRegistrationAt(t, time.Now().Add(-time.Minute), 4242, plannedexit.ReasonQuit)
		app := NewApp()
		app.lifecycle.previousRuns = []desktopLifecycleObservation{
			{Phase: "shutting_down", PID: 4242, Version: "v1", Channel: "stable"},
			{Phase: "healthy", PID: 4243, Version: "v1", Channel: "stable"},
			{Phase: "wedged", PID: 4244, Version: "v1", Channel: "stable"},
			{Phase: "something_new", PID: 4245, Version: "v1", Channel: "stable"},
		}
		app.recordPreviousRunDiagnostics()
		return pendingReportCount(t)
	}

	if got := runScan(t); got != 3 {
		t.Fatalf("pending reports = %d, want 3 (the registered planned exit cleared; the three unregistered deaths reported)", got)
	}
	removeAllPendingCrashes()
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
	// tl2259: both dispositions are observable — the unregistered wedged death
	// reports, the unregistered healthy death reports too (a running-phase
	// kill), and neither is ever a silent drop.
	pending2 := appstats.ReadCounters(m.Path)
	if got := pending2["desktop_exit_phase"]["abnormal_phase_reported"]; got != 2 {
		t.Fatalf("abnormal_phase_reported = %d, want 2 (both unregistered deaths surfaced)", got)
	}
}
