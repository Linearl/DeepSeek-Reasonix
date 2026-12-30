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
	"strings"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/beaconusage"
	"reasonix/internal/config"
)

func resetUsageTestState(t *testing.T) {
	t.Helper()
	clearBeaconStateFiles(t)
	_ = os.Remove(filepath.Join(config.MemoryUserDir(), beaconLabGroupsClaimFile))
	beaconUsageTracker.Reset()
	t.Cleanup(func() { beaconUsageTracker.Reset() })
}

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

// TestBeaconUsageThreeSignalsLoopbackReadout pins acceptance 1 + 2 + 3 in one
// full loopback round: triggers all three signals (panel_open with panel IDs
// + timestamps, dock_tab switches, lab_nondefault_group from authoritative
// config including a path-bearing setting), injects duplicate events and
// forbidden path/content inputs, delivers through the real deliverBeacons() ->
// HTTP POST /t/beacon path, and asserts both exact aggregated counts and
// raw-wire zero-content / zero-path privacy.
func TestBeaconUsageThreeSignalsLoopbackReadout(t *testing.T) {
	ts := armBeaconTest(t)
	resetUsageTestState(t)

	// Arm usage signals + non-default switches across 3 lab groups (including
	// a Windows path value in tasklist_db_path to prove zero path leakage).
	// tl2594：experimental_table_wrap 随「表格按栏宽换行」开关退役——这行刻意
	// 留在文件里当「存量手写旧键」（真实 load 路径：WARN 不阻断、不计非默认）；
	// ui 组第二个非默认改由活键 experimental_approval_select 承担，期望仍 ui=2。
	cfgBody := strings.Join([]string{
		"[desktop]",
		"experimental_beacon_usage_signals = true",
		"experimental_split_view = true",
		"experimental_approval_select = true",
		"experimental_table_wrap = true",
		`tasklist_db_path = "C:\\Users\\alice\\secret-project\\tasklist.db"`,
		"[agent]",
		"experimental_decision_patterns = true",
		"",
	}, "\n")
	if err := os.MkdirAll(filepath.Dir(config.UserConfigPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.UserConfigPath(), []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}

	baseNow := time.Now().UTC().Truncate(time.Second)
	oldTracker := beaconUsageTracker
	curNow := baseNow
	beaconUsageTracker = beaconusage.NewDedupTracker(func() time.Time { return curNow })
	t.Cleanup(func() { beaconUsageTracker = oldTracker })

	app := NewApp()
	// Signal 1: panel_open (IDs + timestamps, plus duplicate suppression + path rejection)
	app.RecordBeaconUsage("panel_open", "workspace", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("panel_open", "workspace", float64(curNow.UnixMilli())) // exact duplicate -> suppressed
	app.RecordBeaconUsage("panel_open", "tasklist", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("panel_open", "history", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("panel_open", "collab_inbox", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("panel_open", "settings_experimental", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("panel_open", `C:\Users\alice\secret.txt`, float64(curNow.UnixMilli())) // forbidden path -> rejected
	curNow = curNow.Add(2 * time.Second)
	app.RecordBeaconUsage("panel_open", "tasklist", float64(curNow.UnixMilli())) // post-window reopen -> count=2

	if gotTS, ok := beaconUsageTracker.LastPanelOpenTimestamp("tasklist"); !ok || gotTS.UnixMilli() != curNow.UnixMilli() {
		t.Fatalf("LastPanelOpenTimestamp(tasklist) = (%v, %v), want %d", gotTS, ok, curNow.UnixMilli())
	}

	// Signal 2: dock_tab (genuine switches + bounce duplicate suppression)
	app.RecordBeaconUsage("dock_tab", "files", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("dock_tab", "files", float64(curNow.UnixMilli())) // duplicate -> suppressed
	app.RecordBeaconUsage("dock_tab", "changed", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("dock_tab", "subagents", float64(curNow.UnixMilli()))
	app.RecordBeaconUsage("dock_tab", "files", float64(curNow.Add(10*time.Millisecond).UnixMilli())) // genuine switch back -> files=2

	// Deliver full round through the key-enforcing loopback endpoint.
	app.deliverBeacons()

	var countersPayload map[string]any
	for i := 0; i < ts.count(); i++ {
		if p := ts.payload(i); p["event"] == "counters" {
			countersPayload = p
		}
	}
	if countersPayload == nil {
		t.Fatal("loopback round shipped no counters payload")
	}

	wireJSON, err := json.Marshal(countersPayload)
	if err != nil {
		t.Fatal(err)
	}
	wireStr := string(wireJSON)
	t.Logf("LOOPBACK_COUNTERS_JSON=%s", wireStr)

	// Privacy code-level assertion on raw serialized wire JSON: zero path / zero user content.
	for _, forbidden := range []string{"Users", "alice", "secret", "tasklist.db", `C:\`, "/etc/", "prompt"} {
		if strings.Contains(wireStr, forbidden) {
			t.Fatalf("privacy violation: wire JSON leaked forbidden token %q: %s", forbidden, wireStr)
		}
	}

	raw, _ := json.Marshal(countersPayload["counters"])
	var got []beaconCounter
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, c := range got {
		if isBeaconUsageSignal(c.Signal) {
			if err := beaconusage.ValidateUsageCounter(c.Signal, c.Bucket, c.Count); err != nil {
				t.Fatalf("emitted usage counter failed privacy/allowlist validation: %v", err)
			}
		}
		seen[c.Signal+"/"+c.Bucket] = c.Count
	}

	want := map[string]int{
		"panel_open/workspace":               1,
		"panel_open/tasklist":                2,
		"panel_open/history":                 1,
		"panel_open/collab_inbox":            1,
		"panel_open/settings_experimental":   1,
		"dock_tab/files":                     2,
		"dock_tab/changed":                   1,
		"dock_tab/subagents":                 1,
		"lab_nondefault_group/automation":    1,
		"lab_nondefault_group/ui":            2,
		"lab_nondefault_group/observability": 1,
	}
	for k, wantN := range want {
		if seen[k] != wantN {
			t.Fatalf("loopback counter %q = %d, want %d (all=%v)", k, seen[k], wantN, seen)
		}
	}
}

// TestBeaconUsageMidWindowShutoffStripsQueuedSignals pins fail-closed
// mid-window shutoff: even if usage counters were queued while the switch was
// on, flipping experimental_beacon_usage_signals back to false before
// deliverBeacons strips all three usage signals before wire serialization.
func TestBeaconUsageMidWindowShutoffStripsQueuedSignals(t *testing.T) {
	ts := armBeaconTest(t)
	resetUsageTestState(t)
	applyUsageConfig(t, true)

	nowMs := float64(time.Now().UnixMilli())
	NewApp().RecordBeaconUsage("panel_open", "workspace", nowMs)
	NewApp().RecordBeaconUsage("dock_tab", "files", nowMs)

	// Flip switch back OFF before delivery.
	applyUsageConfig(t, false)
	NewApp().deliverBeacons()

	for i := 0; i < ts.count(); i++ {
		p := ts.payload(i)
		if p["event"] != "counters" {
			continue
		}
		raw, _ := json.Marshal(p["counters"])
		var got []beaconCounter
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for _, c := range got {
			if isBeaconUsageSignal(c.Signal) {
				t.Fatalf("mid-window shutoff leaked queued usage signal %s/%s=%d", c.Signal, c.Bucket, c.Count)
			}
		}
	}
}

// recordUsageForTest is the test-facing wrapper around the binding delegate:
// RecordBeaconUsage is a void App binding (D14 shell), so the assertion path
// reads the shared helper's boolean outcome instead.
func recordUsageForTest(signal, bucket string, tsUnixMs int64) bool {
	return recordBeaconUsageEvent(signal, bucket, tsUnixMs)
}
