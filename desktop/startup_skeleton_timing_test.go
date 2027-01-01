package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestStartupLeaseToSkeletonTiming(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	app.ctx = context.Background()
	rec := &tl153EventRecorder{}
	app.runtimeEvents.EmitFn = rec.record
	path := write456SessionPath(t, "startup.jsonl")
	f := desktopTabsFile{ActiveTab: "active", Tabs: []desktopTabEntry{
		{ID: "active", Scope: "global", SessionPath: path},
	}}
	logs := captureVerdictLogs(t, func() {
		start := time.Now()
		app.reconcileRestoredSessionKeys(f.Tabs)
		app.seedRestoredActiveTabIntent(f)
		tabs := app.restorePersistedTabs(context.Background(), f)
		if len(tabs) != 1 || tabs[0].ID != f.ActiveTab {
			t.Fatal("restored tab missing")
		}
		// Publish the real saved layout without dispatching a controller build.
		app.settleRestoredTabSkeleton(f, nil, start)
	})
	tl153WaitForTabsRestored(t, rec)
	for _, field := range []string{
		"startup session leases reconciled", "reconcile_ms=",
		"admission_ms=", "create_ms=", "state_ms=", "publish_ms=",
		"startup tab skeleton published", "lock_wait_ms=", "layout_ms=", "emit_ms=", "elapsed_ms=",
	} {
		if !strings.Contains(logs, field) {
			t.Errorf("missing %s in startup timing: %s", field, logs)
		}
	}
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "desktop: startup ") {
			if strings.Contains(line, path) {
				t.Error("startup timing leaked a session path")
			}
			t.Log(line)
		}
	}
}
