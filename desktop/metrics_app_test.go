package main

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"reasonix/desktop/internal/desktop/appstats"
)

// tl2079: the metrics aggregator family lives in appstats
// (internal/desktop/appstats/metrics_aggregator.go) together with its own
// behavior battery. This file keeps only the test whose subject is host-coupled
// (App.metrics wiring + the root dropped-events recorder).
//
// tl1665 context: the fork does not do telemetry — the aggregator is never
// armed in production (config.DesktopMetrics() hard-wired false); the plumbing
// stays for a later, deliberate teardown.

func TestRecordDroppedWebRuntimeEventsDrainsAtomicCount(t *testing.T) {
	oldVersion := version
	version = "v1.23.0"
	t.Cleanup(func() { version = oldVersion })

	dir := t.TempDir()
	app := NewApp()
	app.metrics.Store(appstats.NewAggregator(dir, version))
	var dropped atomic.Uint64
	dropped.Store(3)

	recordDroppedWebRuntimeEvents(app, "webview2", &dropped)
	recordDroppedWebRuntimeEvents(app, "webview2", &dropped)

	if got := dropped.Load(); got != 0 {
		t.Fatalf("dropped count = %d, want drained", got)
	}
	if got := appstats.ReadCounters(filepath.Join(dir, appstats.PendingFile))["desktop_web_runtime_dropped"]["webview2"]; got != 3 {
		t.Fatalf("desktop_web_runtime_dropped/webview2 = %d, want 3", got)
	}
}
