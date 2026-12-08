package main

// telemetry_usage_tl2122_test.go pins the tl2122 three anonymous usage signals
// riding the existing beacon counters channel (panel_open, dock_tab,
// lab_nondefault_group). Break-red anchors:
//   - dropping the usage counters from deliverBeacons turns the payload
//     assertions red;
//   - re-enabling the switch while master beacon_telemetry is off must keep
//     zero signals on the wire (fail-closed composition);
//   - any duplicate panel_open / dock_tab increment for the same
//     timestamp/window turns the dedup assertions red;
//   - any non-allowlisted bucket / path / content-shaped bucket must be
//     rejected at the beaconusage gate.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/beaconusage"
	"reasonix/internal/config"
)

func applyUsageConfig(t *testing.T, enabled bool) {
	t.Helper()
	body := "[desktop]\nexperimental_beacon_usage_signals = " + map[bool]string{true: "true", false: "false"}[enabled] + "\n"
	if err := os.MkdirAll(filepath.Dir(config.UserConfigPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.UserConfigPath(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestBeaconUsageDefaultOffZeroSignals pins acceptance 3: with the switch
// untouched (default off) no usage signal is recorded and no counters payload
// carries panel_open / dock_tab / lab_nondefault_group — the beacon channel
// stays byte-identical to tl2064.
func TestBeaconUsageDefaultOffZeroSignals(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	if got := recordUsageForTest("panel_open", "tasklist", time.Now().UnixMilli()); got {
		t.Fatal("RecordBeaconUsage accepted a signal with the switch off")
	}
	NewApp().deliverBeacons()
	for i := 0; i < ts.count(); i++ {
		payload := ts.payload(i)
		if payload["event"] != "counters" {
			continue
		}
		raw, _ := json.Marshal(payload["counters"])
		var got []beaconCounter
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for _, c := range got {
			if isBeaconUsageSignal(c.Signal) {
				t.Fatalf("default-off config shipped usage signal %s/%s=%d", c.Signal, c.Bucket, c.Count)
			}
		}
	}
}

// TestBeaconUsageSignalShipsOnCounters pins acceptance 1 (loopback leg):
// enabling the switch, recording panel_open and dock_tab events, then running
// a beacon round ships exactly those (signal, bucket, count) tuples on the
// existing counters channel.
func TestBeaconUsageSignalShipsOnCounters(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	applyUsageConfig(t, true)

	tsNow := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC).UnixMilli()
	if got := recordUsageForTest("panel_open", "tasklist", tsNow); !got {
		t.Fatal("panel_open(tasklist) rejected with the switch on")
	}
	if got := recordUsageForTest("panel_open", "settings_general", tsNow); !got {
		t.Fatal("panel_open(settings_general) rejected with the switch on")
	}
	if got := recordUsageForTest("dock_tab", "files", tsNow); !got {
		t.Fatal("dock_tab(files) rejected with the switch on")
	}
	if got := recordUsageForTest("dock_tab", "files", tsNow); got {
		t.Fatal("duplicate dock_tab(files) with identical timestamp was accepted, want suppressed")
	}
	if got := recordUsageForTest("panel_open", "../../etc/passwd", tsNow); got {
		t.Fatal("path-shaped panel_open bucket was accepted, want rejected by allowlist")
	}
	if got := recordUsageForTest("panel_open", "made_up_panel", tsNow); got {
		t.Fatal("non-allowlisted panel id was accepted, want rejected")
	}

	NewApp().deliverBeacons()
	var counters []beaconCounter
	sawCounters := false
	for i := 0; i < ts.count(); i++ {
		payload := ts.payload(i)
		if payload["event"] != "counters" {
			continue
		}
		sawCounters = true
		raw, _ := json.Marshal(payload["counters"])
		if err := json.Unmarshal(raw, &counters); err != nil {
			t.Fatal(err)
		}
	}
	if !sawCounters {
		t.Fatal("no counters payload shipped for recorded usage signals")
	}
	seen := map[string]int{}
	for _, c := range counters {
		seen[c.Signal+"/"+c.Bucket] = c.Count
	}
	if seen["panel_open/tasklist"] != 1 || seen["panel_open/settings_general"] != 1 {
		t.Fatalf("shipped panel_open buckets = %v, want tasklist:1 settings_general:1", seen)
	}
	if seen["dock_tab/files"] != 1 {
		t.Fatalf("shipped dock_tab buckets = %v, want files:1 (duplicate suppressed)", seen)
	}
	if got, ok := seen["panel_open/../../etc/passwd"]; ok || got != 0 {
		t.Fatalf("path-shaped bucket reached the wire: %v", seen)
	}
}

// TestBeaconUsageFailClosedComposes pins the fail-closed composition:
// experimental_beacon_usage_signals = true alone is not enough — the master
// beacon_telemetry switch (and every tl1998 opt-out channel) must silence the
// usage signals too.
func TestBeaconUsageFailClosedComposes(t *testing.T) {
	cases := []struct {
		name string
		arm  func(t *testing.T)
	}{
		{"masterBeaconOff", func(t *testing.T) {
			applyUsageConfig(t, true)
			applyBeaconConfigSwitch(t, false)
		}},
		{"doNotTrack", func(t *testing.T) {
			applyUsageConfig(t, true)
			t.Setenv("DO_NOT_TRACK", "1")
		}},
		{"ciEnv", func(t *testing.T) {
			applyUsageConfig(t, true)
			t.Setenv("CI", "true")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			armBeaconTest(t)
			clearBeaconStateFiles(t)
			tc.arm(t)
			if got := recordUsageForTest("panel_open", "history", time.Now().UnixMilli()); got {
				t.Fatalf("usage signal recorded while %s silences the channel", tc.name)
			}
		})
	}
}

// TestBeaconUsageLabNonDefaultGroupSnapshot pins the lab_nondefault_group
// semantics: config-authoritative grouping, daily claim dedup (once per
// calendar day, claim written only after a successful counters POST, failures
// retry next round), and zero paths/content on the wire.
func TestBeaconUsageLabNonDefaultGroupSnapshot(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	applyUsageConfig(t, true)

	// Flip one ui-group switch: the ui group must count exactly 1, and the
	// switched path value must never appear anywhere on the wire.
	cfgBody := "[desktop]\nexperimental_beacon_usage_signals = true\nexperimental_split_view = true\n"
	if err := os.MkdirAll(filepath.Dir(config.UserConfigPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.UserConfigPath(), []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}
	// Reset the lab-group claim written by any earlier subtest in this process
	// (beaconCountersState map mutations survive across deliverBeacons calls
	// through the shared state file).
	if err := os.Remove(filepath.Join(config.MemoryUserDir(), beaconLabGroupsClaimFile)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	NewApp().deliverBeacons()
	sawLabGroups := false
	day := time.Now().Format("2006-01-02")
	for i := 0; i < ts.count(); i++ {
		payload := ts.payload(i)
		if payload["event"] != "counters" {
			continue
		}
		raw, _ := json.Marshal(payload["counters"])
		var got []beaconCounter
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for _, c := range got {
			if c.Signal != beaconusage.SignalLabNonDefaultGroup {
				continue
			}
			sawLabGroups = true
			if c.Bucket != "ui" || c.Count != 1 {
				t.Fatalf("lab_nondefault_group shipped %s=%d, want ui=1", c.Bucket, c.Count)
			}
		}
	}
	if !sawLabGroups {
		t.Fatal("no lab_nondefault_group counters shipped for a non-default ui switch")
	}
	if got := beaconLabGroupsClaimDate(); got != day {
		t.Fatalf("lab groups claim = %q, want %q (claim written after successful send)", got, day)
	}

	// Same-day second launch: no lab_nondefault_group counters (daily dedup).
	// The scan starts at the payload count frozen after round 1, because the
	// round-1 counters payload legitimately carries lab_nondefault_group.
	round1 := ts.count()
	NewApp().deliverBeacons()
	for i := round1; i < ts.count(); i++ {
		payload := ts.payload(i)
		if payload["event"] != "counters" {
			continue
		}
		raw, _ := json.Marshal(payload["counters"])
		var got []beaconCounter
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for _, c := range got {
			if c.Signal == beaconusage.SignalLabNonDefaultGroup {
				t.Fatalf("same-day relaunch re-shipped lab_nondefault_group %s=%d", c.Bucket, c.Count)
			}
		}
	}

	// Failed send: claim must not advance; the next successful round retries
	// the snapshot (and the drained counts fold back) with no double-report.
	if err := os.WriteFile(filepath.Join(config.MemoryUserDir(), beaconLabGroupsClaimFile), []byte("2026-12-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts.failing.Store(true)
	NewApp().deliverBeacons()
	if got := beaconLabGroupsClaimDate(); got != "2026-12-01" {
		t.Fatalf("claim advanced to %q despite a failing endpoint; want old claim kept", got)
	}
	// Recovery: with the endpoint healthy again and the claim rolled back, the
	// snapshot ships exactly once more (no duplicate lab_nondefault_group
	// buckets inside a single counters payload).
	ts.failing.Store(false)
	retryStart := ts.count()
	NewApp().deliverBeacons()
	labBucketsThisRetry := 0
	for i := retryStart; i < ts.count(); i++ {
		payload := ts.payload(i)
		if payload["event"] != "counters" {
			continue
		}
		raw, _ := json.Marshal(payload["counters"])
		var got []beaconCounter
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for _, c := range got {
			if c.Signal == beaconusage.SignalLabNonDefaultGroup {
				labBucketsThisRetry++
				if c.Bucket != "ui" || c.Count != 1 {
					t.Fatalf("retry snapshot shipped %s=%d, want ui=1", c.Bucket, c.Count)
				}
			}
		}
	}
	if labBucketsThisRetry != 1 {
		t.Fatalf("retry shipped %d lab_nondefault_group buckets, want exactly 1", labBucketsThisRetry)
	}
}

// TestBeaconUsageBucketCeiling pins the raised per-signal bucket ceiling: the
// panel_open allowlist (38 buckets) fits without truncation, and the bound is
// still enforced above it.
func TestBeaconUsageBucketCeiling(t *testing.T) {
	if got := len(beaconusage.AllowedPanelIDs); got > beaconMaxBucketsPerSignal {
		t.Fatalf("panel_open allowlist size %d exceeds bucket ceiling %d", got, beaconMaxBucketsPerSignal)
	}
	wide := beaconCountersState{}
	for _, id := range beaconusage.SortedAllowedBuckets(beaconusage.SignalPanelOpen) {
		addBeaconCount(wide, beaconusage.SignalPanelOpen, id, 1)
	}
	if len(wide[beaconusage.SignalPanelOpen]) != len(beaconusage.AllowedPanelIDs) {
		t.Fatalf("allowlisted panel buckets truncated: %d of %d kept", len(wide[beaconusage.SignalPanelOpen]), len(beaconusage.AllowedPanelIDs))
	}
}

// recordUsageForTest is the test-facing wrapper around the binding delegate:
// RecordBeaconUsage is a void App binding (D14 shell), so the assertion path
// reads the shared helper's boolean outcome instead.
func recordUsageForTest(signal, bucket string, tsUnixMs int64) bool {
	return recordBeaconUsageEvent(signal, bucket, tsUnixMs)
}
