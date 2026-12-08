package beaconusage

import (
	"testing"
	"time"

	"reasonix/internal/config"
)

func TestPrivacyAllowlistsRejectPathsContentAndUnknowns(t *testing.T) {
	badInputs := []struct {
		signal string
		bucket string
	}{
		// Paths & user directories must never pass
		{SignalPanelOpen, `C:\Users\alice\secret\tasklist.db`},
		{SignalPanelOpen, "/home/alice/.config/reasonix/config.toml"},
		{SignalPanelOpen, "../workspace"},
		{SignalPanelOpen, "workspace/sub"},
		{SignalPanelOpen, "settings:general"},
		{SignalPanelOpen, "unknown_panel"},
		{SignalPanelOpen, "user prompt hello world"},
		{SignalPanelOpen, ""},
		// Dock tab closed allowlist
		{SignalDockTab, "files/secret.go"},
		{SignalDockTab, "custom_tab"},
		{SignalDockTab, "FILES"},
		// Frontend must never inject lab_nondefault_group directly
		{SignalLabNonDefaultGroup, "ui"},
		// Arbitrary signal names rejected
		{"custom_signal", "workspace"},
		{"chat_message", "hello"},
	}
	for _, tc := range badInputs {
		if _, _, ok := ValidateFrontendEvent(tc.signal, tc.bucket); ok {
			t.Fatalf("ValidateFrontendEvent(%q, %q) = true, want false (privacy/allowlist breach)", tc.signal, tc.bucket)
		}
	}

	// Every allowlisted ID must itself pass SAFE token validation.
	for _, sig := range []string{SignalPanelOpen, SignalDockTab, SignalLabNonDefaultGroup} {
		buckets := SortedAllowedBuckets(sig)
		if len(buckets) == 0 {
			t.Fatalf("allowlist for %q is empty", sig)
		}
		for _, b := range buckets {
			if err := ValidateUsageCounter(sig, b, 1); err != nil {
				t.Fatalf("allowlisted (%s, %s) failed ValidateUsageCounter: %v", sig, b, err)
			}
		}
	}
}

func TestDedupTrackerSuppressesDuplicatesAndTracksTimestamp(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	tracker := NewDedupTracker(func() time.Time { return now })

	// First panel_open accepted with caller timestamp.
	ts1 := now.UnixMilli()
	sig, bkt, at, ok := tracker.Accept(SignalPanelOpen, "tasklist", ts1)
	if !ok || sig != SignalPanelOpen || bkt != "tasklist" {
		t.Fatalf("first panel_open rejected: ok=%v sig=%q bkt=%q", ok, sig, bkt)
	}
	if at.UnixMilli() != ts1 {
		t.Fatalf("timestamp = %d, want %d", at.UnixMilli(), ts1)
	}
	stored, has := tracker.LastPanelOpenTimestamp("tasklist")
	if !has || stored.UnixMilli() != ts1 {
		t.Fatalf("LastPanelOpenTimestamp = (%v, %v), want %d", stored, has, ts1)
	}

	// Exact same timestamp replay -> suppressed (anti-duplicate).
	if _, _, _, ok := tracker.Accept(SignalPanelOpen, "tasklist", ts1); ok {
		t.Fatal("duplicate panel_open with identical timestamp was accepted, want suppressed")
	}

	// Within dedup window (500ms < 1s) -> suppressed.
	now = now.Add(500 * time.Millisecond)
	if _, _, _, ok := tracker.Accept(SignalPanelOpen, "tasklist", now.UnixMilli()); ok {
		t.Fatal("rapid duplicate panel_open within dedup window was accepted, want suppressed")
	}

	// Distinct panel within same window -> accepted independently.
	if _, _, _, ok := tracker.Accept(SignalPanelOpen, "history", now.UnixMilli()); !ok {
		t.Fatal("distinct panel_open(history) was wrongly suppressed")
	}

	// After dedup window elapses -> same panel accepted again.
	now = now.Add(1500 * time.Millisecond)
	if _, _, _, ok := tracker.Accept(SignalPanelOpen, "tasklist", now.UnixMilli()); !ok {
		t.Fatal("panel_open(tasklist) after dedup window should be accepted")
	}

	// dock_tab: duplicate same-tab within bounce window suppressed, distinct switches accepted.
	if _, _, _, ok := tracker.Accept(SignalDockTab, "files", now.UnixMilli()); !ok {
		t.Fatal("first dock_tab(files) rejected")
	}
	if _, _, _, ok := tracker.Accept(SignalDockTab, "files", now.UnixMilli()); ok {
		t.Fatal("duplicate dock_tab(files) with identical timestamp was accepted, want suppressed")
	}
	now = now.Add(50 * time.Millisecond)
	if _, _, _, ok := tracker.Accept(SignalDockTab, "files", now.UnixMilli()); ok {
		t.Fatal("duplicate consecutive dock_tab(files) within bounce window was accepted, want suppressed")
	}
	// Switching to a different tab and back is genuine user navigation -> accepted.
	if _, _, _, ok := tracker.Accept(SignalDockTab, "changed", now.UnixMilli()); !ok {
		t.Fatal("dock_tab(changed) rejected")
	}
	now = now.Add(10 * time.Millisecond)
	if _, _, _, ok := tracker.Accept(SignalDockTab, "files", now.UnixMilli()); !ok {
		t.Fatal("dock_tab(files) after switching away to changed should be accepted")
	}
}

func TestCountLabNonDefaultByGroup(t *testing.T) {
	if got := CountLabNonDefaultByGroup(nil); len(got) != 0 {
		t.Fatalf("nil config counts = %v, want empty", got)
	}

	// Built-in default config must have ZERO non-default counts (no false positives).
	def := config.Default()
	if got := CountLabNonDefaultByGroup(def); len(got) != 0 {
		t.Fatalf("default config non-default counts = %v, want empty", got)
	}

	// Enabling only experimental_beacon_usage_signals must NOT fabricate a non-default lab group.
	onlyTelemetry := config.Default()
	onlyTelemetry.Desktop.ExperimentalBeaconUsageSignals = true
	if got := CountLabNonDefaultByGroup(onlyTelemetry); len(got) != 0 {
		t.Fatalf("telemetry-only config non-default counts = %v, want empty", got)
	}

	// Flipping switches across groups produces exact per-group counts with zero content/paths.
	cfg := config.Default()
	cfg.Agent.ExperimentalFullAccess = false             // automation (+1; default is true)
	cfg.Agent.ExperimentalDecisionPatterns = true        // automation (+1)
	cfg.Agent.ExperimentalProactiveCompact = true        // efficiency (+1)
	cfg.Desktop.ExperimentalSplitView = true             // ui (+1)
	cfg.Desktop.ExperimentalTableWrap = true             // ui (+1)
	cfg.Desktop.ExperimentalComposerToolsFold = true     // ui (+1)
	cfg.Desktop.TasklistDBPath = `C:\Users\secret\tl.db` // observability (+1, path NEVER appears)
	cfg.Desktop.ExperimentalCDPDebugPort = true          // dev-debug (+1)
	cfg.Desktop.ExperimentalJsonlZstd = true             // storage (+1)
	cfg.Agent.ExperimentalCapabilityGroups = true        // infra (+1)

	got := CountLabNonDefaultByGroup(cfg)
	want := map[string]int{
		"automation":    2,
		"efficiency":    1,
		"ui":            3,
		"observability": 1,
		"dev-debug":     1,
		"storage":       1,
		"infra":         1,
	}
	if len(got) != len(want) {
		t.Fatalf("group count len = %d (%v), want %d (%v)", len(got), got, len(want), want)
	}
	entries := make([]CounterEntry, 0, len(got))
	for g, wantN := range want {
		if got[g] != wantN {
			t.Fatalf("group %q = %d, want %d (full: %v)", g, got[g], wantN, got)
		}
		entries = append(entries, CounterEntry{Signal: SignalLabNonDefaultGroup, Bucket: g, Count: got[g]})
	}
	if err := ValidatePayloadPrivacy(entries); err != nil {
		t.Fatalf("lab_nondefault_group entries failed privacy check: %v", err)
	}
}
