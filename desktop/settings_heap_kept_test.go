package main

import (
	"testing"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/internal/config"
)

// tl2164: the 60s heap-pool rolling size gained a settings-panel numeric
// input. The task 262 lesson applies verbatim — a config knob whose Wails App
// method or view mapping is missing turns into a silently-dead switch, so this
// file pins the whole desktop chain: the compile-time method pin, the on-disk
// save, both view readbacks, and the mirror-then-[agent] resolution the views
// share.
type heapKeptSetter interface {
	SetPerfMonitorHeapKept(kept int) error
}

var _ heapKeptSetter = (*App)(nil)

// TestSetPerfMonitorHeapKeptPersistsAndReadsBack: the setter must persist the
// clamped value and both the boot view and the settings view must read it back
// (out-of-range input is clamped by the config layer, tested in
// internal/config; here we pin the desktop mapping).
func TestSetPerfMonitorHeapKeptPersistsAndReadsBack(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{registry: desktopremote.NewRegistry()}

	if err := app.SetPerfMonitorHeapKept(5); err != nil {
		t.Fatalf("SetPerfMonitorHeapKept(5): %v", err)
	}
	cfg, err := config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("load saved user config: %v", err)
	}
	if cfg.Agent.PerfMonitorHeapKept != 5 {
		t.Fatalf("saved user config agent kept = %d, want 5", cfg.Agent.PerfMonitorHeapKept)
	}
	if cfg.Desktop.PerfMonitorHeapKept != 5 {
		t.Fatalf("saved user config desktop mirror = %d, want 5 (tl2164 dual write)", cfg.Desktop.PerfMonitorHeapKept)
	}
	if boot := app.DesktopStartupSettings(); boot.PerfMonitorHeapKept != 5 {
		t.Fatalf("DesktopStartupSettings view kept = %d, want 5", boot.PerfMonitorHeapKept)
	}
	if view := app.Settings(); view.PerfMonitorHeapKept != 5 {
		t.Fatalf("Settings view kept = %d, want 5", view.PerfMonitorHeapKept)
	}

	// Out-of-range input must land clamped on disk (no raw 0 kept as "unset",
	// no raw 10000 on disk).
	if err := app.SetPerfMonitorHeapKept(10000); err != nil {
		t.Fatalf("SetPerfMonitorHeapKept(10000): %v", err)
	}
	cfg, err = config.LoadForEditReadOnlyStrict(config.UserConfigPath())
	if err != nil {
		t.Fatalf("reload saved user config: %v", err)
	}
	if cfg.Agent.PerfMonitorHeapKept != config.PerfMonitorHeapKeptMax {
		t.Fatalf("above-ceiling input stored %d, want clamp to %d", cfg.Agent.PerfMonitorHeapKept, config.PerfMonitorHeapKeptMax)
	}
	if view := app.Settings(); view.PerfMonitorHeapKept != config.PerfMonitorHeapKeptMax {
		t.Fatalf("Settings view above-ceiling readback = %d, want %d", view.PerfMonitorHeapKept, config.PerfMonitorHeapKeptMax)
	}
}

// TestPerfMonitorHeapKeptForView: the [desktop] settings-view mirror wins; a
// zero mirror falls back to the hand-edited [agent] value (a manual
// config.toml edit must still show what the prune loop will keep); two zeros
// mean "built-in default" (the frontend renders 15).
func TestPerfMonitorHeapKeptForView(t *testing.T) {
	if got := settingsview.PerfMonitorHeapKeptForView(nil); got != 0 {
		t.Fatalf("nil config = %d, want 0", got)
	}

	cfg := &config.Config{}
	if got := settingsview.PerfMonitorHeapKeptForView(cfg); got != 0 {
		t.Fatalf("two zeros = %d, want 0 (built-in default)", got)
	}

	cfg = &config.Config{}
	cfg.Desktop.PerfMonitorHeapKept = 5
	cfg.Agent.PerfMonitorHeapKept = 9
	if got := settingsview.PerfMonitorHeapKeptForView(cfg); got != 5 {
		t.Fatalf("mirror present = %d, want 5 (mirror wins)", got)
	}

	cfg = &config.Config{}
	cfg.Agent.PerfMonitorHeapKept = 9
	if got := settingsview.PerfMonitorHeapKeptForView(cfg); got != 9 {
		t.Fatalf("hand-edited [agent] only = %d, want 9 (fallback)", got)
	}
}
