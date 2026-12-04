package config

import (
	"strings"
	"testing"
)

// TestDagGraphCacheCapacityHelper pins the read-side semantics: unset (0) and
// out-of-range stored values read as the built-in default / clamp, so a
// hand-edited config can neither disable the cache nor request an unbounded
// one (task 196fix2).
func TestDagGraphCacheCapacityHelper(t *testing.T) {
	if got := SessionGraphCacheCapacity(nil); got != SessionGraphCacheCapacityDefault {
		t.Fatalf("nil config capacity = %d, want %d", got, SessionGraphCacheCapacityDefault)
	}
	cases := []struct {
		stored int
		want   int
	}{
		{0, SessionGraphCacheCapacityDefault}, // unset: built-in 3
		{-5, SessionGraphCacheCapacityDefault},
		{1, 1},
		{5, 5},
		{SessionGraphCacheCapacityMax, SessionGraphCacheCapacityMax},
		{99, SessionGraphCacheCapacityMax}, // clamp, never unbounded
	}
	for _, tc := range cases {
		cfg := &Config{}
		cfg.Agent.SessionGraphCacheCapacity = tc.stored
		if got := SessionGraphCacheCapacity(cfg); got != tc.want {
			t.Errorf("stored %d -> %d, want %d", tc.stored, got, tc.want)
		}
	}
}

// TestSetSessionGraphCacheCapacityValidation: the setter refuses out-of-range
// input instead of storing it (the settings UI and the file must not
// disagree about what the user picked).
func TestSetSessionGraphCacheCapacityValidation(t *testing.T) {
	c := &Config{}
	for _, bad := range []int{0, -1, SessionGraphCacheCapacityMax + 1} {
		if err := c.SetSessionGraphCacheCapacity(bad); err == nil {
			t.Errorf("capacity %d must be refused", bad)
		}
	}
	if c.Agent.SessionGraphCacheCapacity != 0 {
		t.Fatalf("a refused write must not mutate the config: got %d", c.Agent.SessionGraphCacheCapacity)
	}
	for _, good := range []int{1, 3, SessionGraphCacheCapacityMax} {
		if err := c.SetSessionGraphCacheCapacity(good); err != nil {
			t.Errorf("capacity %d must be accepted: %v", good, err)
		}
		if c.Agent.SessionGraphCacheCapacity != good {
			t.Errorf("stored %d, want %d", c.Agent.SessionGraphCacheCapacity, good)
		}
	}
}

// TestRenderDagGraphCacheCapacityLine pins the render table (81/123 lost-line
// lesson): the main renderer always emits the line — even at the unset value —
// so a hand-added tuned value survives the next settings save.
func TestRenderDagGraphCacheCapacityLine(t *testing.T) {
	out := RenderTOML(&Config{})
	if !strings.Contains(out, "session_graph_cache_capacity = 0") {
		t.Errorf("RenderTOML(defaults) must carry the line at the unset value:\n%s", out)
	}
	tuned := &Config{}
	tuned.Agent.SessionGraphCacheCapacity = 5
	out = RenderTOML(tuned)
	if !strings.Contains(out, "session_graph_cache_capacity = 5") {
		t.Errorf("RenderTOML(tuned) missing the tuned line:\n%s", out)
	}
}

// TestDagGraphCacheByteCapsHelpers pin the task-499 read-side semantics: 0
// and out-of-range read as the built-in default / clamp, and the per-entry
// ceiling never exceeds the total — one admission must not defeat the total.
func TestDagGraphCacheByteCapsHelpers(t *testing.T) {
	if got := SessionGraphCacheMaxMB(nil); got != SessionGraphCacheMaxMBDefault {
		t.Fatalf("nil config total = %d, want %d", got, SessionGraphCacheMaxMBDefault)
	}
	if got := SessionGraphCacheEntryMaxMB(nil); got != SessionGraphCacheEntryMaxMBDefault {
		t.Fatalf("nil config entry = %d, want %d", got, SessionGraphCacheEntryMaxMBDefault)
	}
	cases := []struct {
		total, entry int64
		wantTotal    int64
		wantEntry    int64
	}{
		{0, 0, SessionGraphCacheMaxMBDefault, SessionGraphCacheEntryMaxMBDefault}, // unset: built-ins
		{-1, -1, SessionGraphCacheMaxMBDefault, SessionGraphCacheEntryMaxMBDefault},
		{8, 8, SessionGraphCacheMaxMBDefault, SessionGraphCacheEntryMaxMBDefault}, // below min 16: default
		{512, 256, 512, 256}, // both in range
		{70000, 70000, SessionGraphCacheMaxMBMax, SessionGraphCacheMaxMBMax}, // clamped at the max
		{256, 4096, 256, 256}, // entry clamped under total
	}
	for _, tc := range cases {
		cfg := &Config{}
		cfg.Agent.SessionGraphCacheMaxMB = tc.total
		cfg.Agent.SessionGraphCacheEntryMaxMB = tc.entry
		if got := SessionGraphCacheMaxMB(cfg); got != tc.wantTotal {
			t.Errorf("total stored %d -> %d, want %d", tc.total, got, tc.wantTotal)
		}
		if got := SessionGraphCacheEntryMaxMB(cfg); got != tc.wantEntry {
			t.Errorf("entry stored %d (total %d) -> %d, want %d", tc.entry, tc.total, got, tc.wantEntry)
		}
	}
}

// TestSetDagGraphCacheByteCapsValidation: both setters refuse out-of-range
// values without mutating the config.
func TestSetDagGraphCacheByteCapsValidation(t *testing.T) {
	c := &Config{}
	for _, bad := range []int64{0, -1, 8, SessionGraphCacheMaxMBMax + 1} {
		if err := c.SetSessionGraphCacheMaxMB(bad); err == nil {
			t.Errorf("total %d must be refused", bad)
		}
		if err := c.SetSessionGraphCacheEntryMaxMB(bad); err == nil {
			t.Errorf("entry %d must be refused", bad)
		}
	}
	if c.Agent.SessionGraphCacheMaxMB != 0 || c.Agent.SessionGraphCacheEntryMaxMB != 0 {
		t.Fatalf("refused writes must not mutate the config: total=%d entry=%d",
			c.Agent.SessionGraphCacheMaxMB, c.Agent.SessionGraphCacheEntryMaxMB)
	}
	if err := c.SetSessionGraphCacheMaxMB(4096); err != nil {
		t.Fatalf("total 4096 must be accepted: %v", err)
	}
	if err := c.SetSessionGraphCacheEntryMaxMB(1024); err != nil {
		t.Fatalf("entry 1024 must be accepted: %v", err)
	}
	if c.Agent.SessionGraphCacheMaxMB != 4096 || c.Agent.SessionGraphCacheEntryMaxMB != 1024 {
		t.Fatalf("stored total=%d entry=%d, want 4096/1024",
			c.Agent.SessionGraphCacheMaxMB, c.Agent.SessionGraphCacheEntryMaxMB)
	}
}

// TestRenderDagGraphCacheByteCapLines: the render table always emits both
// task-499 lines, even at the unset value (81/123 lost-line lesson).
func TestRenderDagGraphCacheByteCapLines(t *testing.T) {
	out := RenderTOML(&Config{})
	if !strings.Contains(out, "session_graph_cache_max_mb = 0") || !strings.Contains(out, "session_graph_cache_entry_max_mb = 0") {
		t.Errorf("RenderTOML(defaults) must carry both byte-cap lines:\n%s", out)
	}
	tuned := &Config{}
	tuned.Agent.SessionGraphCacheMaxMB = 4096
	tuned.Agent.SessionGraphCacheEntryMaxMB = 512
	out = RenderTOML(tuned)
	if !strings.Contains(out, "session_graph_cache_max_mb = 4096") || !strings.Contains(out, "session_graph_cache_entry_max_mb = 512") {
		t.Errorf("RenderTOML(tuned) missing the tuned byte-cap lines:\n%s", out)
	}
}
