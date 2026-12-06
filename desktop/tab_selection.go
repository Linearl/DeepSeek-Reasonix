package main

import (
	"log/slog"
	"time"
)



// logSlowSetActiveTab is the backend half of the tab-switch timing family
// (tab_timing.go): the frontend stage probes only cover the WebView side, so
// the 1050ms SetActiveTab behind issue #37 had no desktop.log trace to answer
// with. Threshold matches slowTabSwitchLogMs — switches happen constantly and
// only the ones the user experiences as slow are worth a line — and the
// snapshot/save segments name the two known-expensive I/O points (session
// snapshot, tabs write) so the log attributes the latency instead of just
// counting it.
func logSlowSetActiveTab(start time.Time, tabID, path string, snapshotMs, saveMs int64) {
	total := time.Since(start)
	if total.Milliseconds() < slowTabSwitchLogMs {
		return
	}
	slog.Info("desktop: SetActiveTab slow",
		"tab", tabID, "path", path,
		"total_ms", total.Milliseconds(),
		"snapshot_ms", snapshotMs, "save_ms", saveMs)
}


