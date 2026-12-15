package main

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/config"
)

// TestPerfMonitorSettingsHeapKept resolves the tl2164 knob like its sampler
// siblings: unset (or non-positive) keeps the built-in 15 — NOT the old
// hardcoded 3 — an explicit value passes through, and a hand-edited value is
// clamped into 1..180 (a typo must not prune every scene away, nor keep
// hundreds of ~0.7MB dumps).
//
// 破坏即红①：把 perfMonitorSettings 里的回退改回旧硬编码 3（或把钳制上限
// 改坏），本测试立即红。
func TestPerfMonitorSettingsHeapKept(t *testing.T) {
	for _, tc := range []struct {
		name string
		val  int
		want int
	}{
		{"unset keeps the built-in 15", 0, 15},
		{"negative keeps the built-in 15 too", -7, 15},
		{"explicit passes through", 5, 5},
		{"explicit default value passes through", 15, 15},
		{"floor passes through", 1, 1},
		{"ceiling passes through", 180, 180},
		{"above the ceiling clamps to 180", 10000, 180},
	} {
		cfg := &config.Config{}
		cfg.Agent.PerfMonitorHeapKept = tc.val
		_, _, _, got, _ := perfMonitorSettings(cfg)
		if got != tc.want {
			t.Fatalf("%s: heap kept = %d, want %d", tc.name, got, tc.want)
		}
	}

	// nil config (caller without a loaded config) must keep the default too.
	if _, _, _, got, _ := perfMonitorSettings(nil); got != 15 {
		t.Fatalf("nil config heap kept = %d, want 15", got)
	}
}

// TestPruneHeapProfilesUsesConfiguredKept pins the rolling loop to the
// monitor's heapKept field: with kept=5, seven periodic dumps collapse to the
// newest five (oldest removed first) and the heap-high pool is untouched.
//
// 破坏即红②：若滚留逻辑回退为无视配置的硬编码（旧 3 或任何常量），本测试
// 立即红。
func TestPruneHeapProfilesUsesConfiguredKept(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 7 periodic dumps with distinct, chronologically sortable names; plus one
	// heap-high snapshot and one foreign file that the prune must ignore.
	for i := 1; i <= 7; i++ {
		write("heap-20261216-00000" + string(rune('0'+i)) + ".pprof")
	}
	write("heap-high-6144MB-20261216-000000.pprof")
	write("perf-sample-20261216.jsonl")

	monitor := &perfMonitor{dir: dir, heapKept: 5}
	monitor.pruneHeapProfiles()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var periodic, high int
	for _, e := range entries {
		name := e.Name()
		if filepath.Ext(name) != ".pprof" {
			continue
		}
		if len(name) > 10 && name[:10] == "heap-high-" {
			high++
			continue
		}
		periodic++
	}
	if periodic != 5 {
		t.Fatalf("periodic pool = %d files after prune, want 5 (kept from config)", periodic)
	}
	if high != 1 {
		t.Fatalf("heap-high pool = %d files, want 1 (never rotated by the periodic pool)", high)
	}
	// The removed files must be the OLDEST ones, not arbitrary victims.
	for _, name := range []string{"heap-20261216-000001.pprof", "heap-20261216-000002.pprof"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("oldest dump %s survived the prune (err=%v)", name, err)
		}
	}
	for _, name := range []string{"heap-20261216-000003.pprof", "heap-20261216-000007.pprof"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("fresh dump %s was pruned: %v", name, err)
		}
	}
}

// TestPruneHeapProfilesZeroKeptFallsBackToDefault covers the on-demand helper
// path (SaveHeapProfile / SampleHeapBreakdown build a bare perfMonitor with a
// zero heapKept): the prune must fall back to the built-in default 15 instead
// of deleting the whole pool.
func TestPruneHeapProfilesZeroKeptFallsBackToDefault(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 20; i++ {
		name := "heap-20261216-" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "0000.pprof"
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	monitor := &perfMonitor{dir: dir} // heapKept unset (0) — helper path
	monitor.pruneHeapProfiles()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(entries); got != config.PerfMonitorHeapKeptDefault {
		t.Fatalf("pool = %d files after helper-path prune, want %d (zero kept must fall back to the default, never wipe the pool)", got, config.PerfMonitorHeapKeptDefault)
	}
}

// TestHeapKeptOnDiskConfigDrivesPrune is the persistence pin for the tl2164
// acceptance "UI 改值 → 落盘 → 重启后滚留条数 = 配置值": a written config.toml
// (what the settings setter produces) must resolve through config.Load +
// perfMonitorSettings + newPerfMonitor into a prune loop that keeps exactly
// the configured count.
func TestHeapKeptOnDiskConfigDrivesPrune(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfgPath := filepath.Join(home, "config.toml")
	// The exact shape the settings panel's setter renders to disk.
	body := "[desktop]\nperf_monitor_heap_kept = 5\n\n[agent]\nperf_monitor_heap_kept = 5\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	interval, retention, heapInterval, kept, paths := perfMonitorSettings(loaded)
	if kept != 5 {
		t.Fatalf("loaded config resolved heap kept = %d, want 5", kept)
	}

	dir := t.TempDir()
	monitor := newPerfMonitor(nil, dir, interval, retention, heapInterval, kept, paths)
	for i := 1; i <= 8; i++ {
		name := "heap-20261216-0001" + string(rune('0'+i)) + ".pprof"
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	monitor.pruneHeapProfiles()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(entries); got != 5 {
		t.Fatalf("on-disk config kept=5 produced a %d-file pool, want 5", got)
	}
}

// Sanity guard so the default never silently drifts: the built-in default is
// the 20261211 ruling (15), and the resolution path must serve it when the
// config is completely empty.
func TestHeapKeptDefaultEndToEnd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	loaded, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	_, _, _, kept, _ := perfMonitorSettings(loaded)
	if kept != config.PerfMonitorHeapKeptDefault {
		t.Fatalf("empty config resolved heap kept = %d, want %d", kept, config.PerfMonitorHeapKeptDefault)
	}
}
