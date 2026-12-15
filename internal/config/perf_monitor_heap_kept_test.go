package config

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// TestSetPerfMonitorHeapKeptClamps: 0 means "back to the built-in default
// (15)" and is stored as-is; every explicit value lands in 1..180 — a
// hand-edited config must not prune every scene down to zero, nor let a typo
// keep hundreds of ~0.7MB dumps on disk.
func TestSetPerfMonitorHeapKeptClamps(t *testing.T) {
	c := Default()
	for _, tc := range []struct{ in, want int }{
		{0, 0}, {1, 1}, {2, 2}, {15, 15}, {180, 180}, {181, 180}, {10000, 180},
	} {
		if err := c.SetPerfMonitorHeapKept(tc.in); err != nil {
			t.Fatalf("set %d: %v", tc.in, err)
		}
		if c.Agent.PerfMonitorHeapKept != tc.want {
			t.Fatalf("set %d stored agent=%d, want %d", tc.in, c.Agent.PerfMonitorHeapKept, tc.want)
		}
		if c.Desktop.PerfMonitorHeapKept != tc.want {
			t.Fatalf("set %d stored desktop mirror=%d, want %d", tc.in, c.Desktop.PerfMonitorHeapKept, tc.want)
		}
	}
}

// TestPerfMonitorHeapKeptTOML: the key is unset by default (0 = the prune loop
// keeps the built-in 15), an explicit value decodes verbatim under [agent],
// and a set value survives a render/decode round trip on both faces ([agent]
// and the [desktop] settings-view mirror).
func TestPerfMonitorHeapKeptTOML(t *testing.T) {
	// Default: the key is absent, the stored zero is the "keep the default" mark.
	var blank Config
	if _, err := toml.Decode("", &blank); err != nil {
		t.Fatal(err)
	}
	if blank.Agent.PerfMonitorHeapKept != 0 {
		t.Fatalf("default = %d, want 0 (keep built-in default)", blank.Agent.PerfMonitorHeapKept)
	}

	// Explicit value decodes verbatim (the key lives under [agent]).
	var explicit Config
	if _, err := toml.Decode("[agent]\nperf_monitor_heap_kept = 5", &explicit); err != nil {
		t.Fatal(err)
	}
	if explicit.Agent.PerfMonitorHeapKept != 5 {
		t.Fatalf("explicit = %d, want 5", explicit.Agent.PerfMonitorHeapKept)
	}

	// Round trip: a set value must render and decode back unchanged.
	c := Default()
	if err := c.SetPerfMonitorHeapKept(5); err != nil {
		t.Fatal(err)
	}
	rendered := RenderTOML(c)
	if !strings.Contains(rendered, "perf_monitor_heap_kept = 5") {
		t.Fatalf("rendered config is missing the heap kept key:\n%s", rendered)
	}
	var got Config
	if _, err := toml.Decode(rendered, &got); err != nil {
		t.Fatalf("rendered TOML does not parse: %v", err)
	}
	if got.Agent.PerfMonitorHeapKept != 5 {
		t.Fatalf("round trip lost the agent value: got %d, want 5", got.Agent.PerfMonitorHeapKept)
	}
	if got.Desktop.PerfMonitorHeapKept != 5 {
		t.Fatalf("round trip lost the desktop mirror value: got %d, want 5", got.Desktop.PerfMonitorHeapKept)
	}
}

// TestPerfMonitorHeapKeptDefaultsTo15: the built-in default is the 20261211
// user ruling (15), NOT the old hardcoded 3 — breaking this back to the old
// constant must fail this test (破坏即红①的回退半边).
func TestPerfMonitorHeapKeptDefaultsTo15(t *testing.T) {
	if PerfMonitorHeapKeptDefault != 15 {
		t.Fatalf("PerfMonitorHeapKeptDefault = %d, want 15 (20261211 ruling)", PerfMonitorHeapKeptDefault)
	}
	if PerfMonitorHeapKeptMin != 1 {
		t.Fatalf("PerfMonitorHeapKeptMin = %d, want 1 (at least one scene must survive)", PerfMonitorHeapKeptMin)
	}
	if PerfMonitorHeapKeptMax != 180 {
		t.Fatalf("PerfMonitorHeapKeptMax = %d, want 180 (~3 hours at the 60s cadence)", PerfMonitorHeapKeptMax)
	}
}
