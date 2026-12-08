package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/beaconusage"
)

// dispatchWailsBoundCall reproduces Wails v2 BoundMethod.ParseArgs + Call
// (github.com/wailsapp/wails/v2/internal/binding/boundMethod.go:40-59):
// each JSON raw argument is decoded via encoding/json.Unmarshal into a new
// value of the Go parameter's exact reflect.Type before invoking fn.
func dispatchWailsBoundCall(fn any, rawArgs []json.RawMessage) error {
	fnVal := reflect.ValueOf(fn)
	fnType := fnVal.Type()
	if len(rawArgs) != fnType.NumIn() {
		return fmt.Errorf("received %d arguments, expected %d", len(rawArgs), fnType.NumIn())
	}
	callArgs := make([]reflect.Value, fnType.NumIn())
	for i, raw := range rawArgs {
		paramType := fnType.In(i)
		ptr := reflect.New(paramType).Interface()
		if err := json.Unmarshal(raw, ptr); err != nil {
			return fmt.Errorf("error parsing arguments: %w", err)
		}
		callArgs[i] = reflect.ValueOf(ptr).Elem()
	}
	fnVal.Call(callArgs)
	return nil
}

type capturedTimingRecord struct {
	tab    string
	stage  string
	msKind slog.Kind
	msInt  int64
}

type timingCaptureHandler struct {
	mu      sync.Mutex
	records []capturedTimingRecord
}

func (h *timingCaptureHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *timingCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "desktop: tab switch timing" {
		return nil
	}
	var rec capturedTimingRecord
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "tab":
			rec.tab = a.Value.String()
		case "stage":
			rec.stage = a.Value.String()
		case "ms":
			rec.msKind = a.Value.Kind()
			if a.Value.Kind() == slog.KindInt64 {
				rec.msInt = a.Value.Int64()
			}
		}
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, rec)
	h.mu.Unlock()
	return nil
}

func (h *timingCaptureHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *timingCaptureHandler) WithGroup(_ string) slog.Handler      { return h }

func (h *timingCaptureHandler) snapshot() []capturedTimingRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]capturedTimingRecord, len(h.records))
	copy(out, h.records)
	return out
}

func installTimingCaptureLogger(t *testing.T) *timingCaptureHandler {
	t.Helper()
	h := &timingCaptureHandler{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return h
}

// TestReportTabSwitchTimingFloat699ReplayRecovered (tl2123 验收 1 + 验收 3 Go 侧破坏即红):
// Replays 699 fractional performance.now() payloads matching the real launcher.log
// incident (feedback-20261208-202624) through Wails-identical JSON argument
// unmarshaling:
//   - baseline legacy int signature: 699/699 parse errors, 0 logged (100% lost)
//   - fixed App.ReportTabSwitchTiming: 0/699 parse errors, 100% above-threshold
//     stages recovered with rounded integer ms attributes.
func TestReportTabSwitchTimingFloat699ReplayRecovered(t *testing.T) {
	type sample struct {
		tab   string
		stage string
		rawMs string
		msVal float64
	}
	// Pattern mirrors actual launcher.log stages and fractional values from WebView2
	// performance.now() (bridge/convert across startup, switch-tab, open-topic,
	// session-changed, plus switch-out teardown).
	templates := []sample{
		{"tab_d4ab2295b8e0651ff264b9f4a1041c77", "startup:history/bridge", "2154.7000000178814", 2154.7000000178814},
		{"tab_d4ab2295b8e0651ff264b9f4a1041c77", "startup:history/convert", "4.0999999940395355", 4.0999999940395355},
		{"tab_d4ab2295b8e0651ff264b9f4a1041c77", "switch-tab:history/bridge", "283.5", 283.5},
		{"tab_d4ab2295b8e0651ff264b9f4a1041c77", "switch-tab:history/convert", "0.699999988079071", 0.699999988079071},
		{"tab_5884affaf4728ff181d2ad8b66781577", "session-changed:history/bridge", "579.5", 579.5},
		{"tab_5884affaf4728ff181d2ad8b66781577", "open-topic:history/bridge", "262.60000002384186", 262.60000002384186},
		{"tab_7bf6c4b1cb5038773f6ff5fc17b82dd4", "switch-out:teardown", "75.4", 75.4},
	}

	const totalSamples = 699
	payloads := make([][]json.RawMessage, totalSamples)
	wantLogged := 0
	for i := 0; i < totalSamples; i++ {
		tpl := templates[i%len(templates)]
		tabJSON, _ := json.Marshal(tpl.tab)
		stageJSON, _ := json.Marshal(tpl.stage)
		payloads[i] = []json.RawMessage{tabJSON, stageJSON, json.RawMessage(tpl.rawMs)}

		threshold := slowTabSwitchLogMs
		if strings.HasPrefix(tpl.stage, switchOutStagePrefix) {
			threshold = switchOutLogMs
		}
		if int(math.Round(tpl.msVal)) >= threshold {
			wantLogged++
		}
	}

	// 1. Before-fix baseline: legacy int parameter rejects every single float payload.
	beforeFailed := 0
	beforeLogged := 0
	var firstBaselineErr string
	legacyIntBinding := func(tabID string, stage string, ms int) {
		beforeLogged++
	}
	for _, rawArgs := range payloads {
		if err := dispatchWailsBoundCall(legacyIntBinding, rawArgs); err != nil {
			beforeFailed++
			if firstBaselineErr == "" {
				firstBaselineErr = err.Error()
			}
		}
	}
	if beforeFailed != totalSamples || beforeLogged != 0 {
		t.Fatalf("baseline legacy int binding: failed=%d logged=%d, want failed=%d logged=0",
			beforeFailed, beforeLogged, totalSamples)
	}
	if !strings.Contains(firstBaselineErr, "cannot unmarshal number") || !strings.Contains(firstBaselineErr, "into Go value of type int") {
		t.Fatalf("baseline error = %q, want Wails json int unmarshal mismatch", firstBaselineErr)
	}

	// 2. After-fix production App.ReportTabSwitchTiming: 0/699 parse errors, all slow stages recovered.
	capture := installTimingCaptureLogger(t)
	app := &App{}
	afterFailed := 0
	var firstAfterErr error
	for _, rawArgs := range payloads {
		if err := dispatchWailsBoundCall(app.ReportTabSwitchTiming, rawArgs); err != nil {
			afterFailed++
			if firstAfterErr == nil {
				firstAfterErr = err
			}
		}
	}
	records := capture.snapshot()
	t.Logf("TL2123_REPLAY_READOUT before_lost=%d/%d before_logged=%d after_lost=%d/%d after_parsed=%d/%d after_logged=%d expected_above_threshold=%d baseline_err=%q",
		beforeFailed, totalSamples, beforeLogged, afterFailed, totalSamples, totalSamples-afterFailed, totalSamples, len(records), wantLogged, firstBaselineErr)

	if afterFailed != 0 {
		t.Fatalf("fixed ReportTabSwitchTiming lost %d/%d float payloads (first err: %v)", afterFailed, totalSamples, firstAfterErr)
	}
	if len(records) != wantLogged {
		t.Fatalf("recovered log count = %d, want %d above-threshold entries", len(records), wantLogged)
	}
	for idx, rec := range records {
		if rec.msKind != slog.KindInt64 {
			t.Fatalf("record[%d] logged ms kind = %v, want integer (KindInt64)", idx, rec.msKind)
		}
		if rec.msInt < switchOutLogMs {
			t.Fatalf("record[%d] logged below-threshold ms=%d stage=%q", idx, rec.msInt, rec.stage)
		}
	}
	// Spot-check exact rounded values for the first full cycle of above-threshold samples:
	// 2154.7 -> 2155, 283.5 -> 284, 579.5 -> 580, 262.6 -> 263, 75.4 -> 75.
	wantFirstFive := []struct {
		stage string
		ms    int64
	}{
		{"startup:history/bridge", 2155},
		{"switch-tab:history/bridge", 284},
		{"session-changed:history/bridge", 580},
		{"open-topic:history/bridge", 263},
		{"switch-out:teardown", 75},
	}
	for i, w := range wantFirstFive {
		if records[i].stage != w.stage || records[i].msInt != w.ms {
			t.Fatalf("record[%d] = (%q, %d), want (%q, %d)", i, records[i].stage, records[i].msInt, w.stage, w.ms)
		}
	}
}

func TestReportTabSwitchTimingRoundingAndBoundaries(t *testing.T) {
	capture := installTimingCaptureLogger(t)
	app := &App{}

	// Below threshold & non-finite / negative sanitization -> silently dropped.
	app.ReportTabSwitchTiming("tab-1", "startup:history/bridge", 149.4)
	app.ReportTabSwitchTiming("tab-1", "switch-out:release", 49.4)
	app.ReportTabSwitchTiming("tab-1", "startup:history/bridge", 0)
	app.ReportTabSwitchTiming("tab-1", "startup:history/bridge", -500.5)
	app.ReportTabSwitchTiming("tab-1", "startup:history/bridge", math.NaN())
	app.ReportTabSwitchTiming("tab-1", "startup:history/bridge", math.Inf(1))
	app.ReportTabSwitchTiming("tab-1", "startup:history/bridge", math.Inf(-1))
	if got := len(capture.snapshot()); got != 0 {
		t.Fatalf("dropped-case log count = %d, want 0 (%+v)", got, capture.snapshot())
	}

	// Exact rounding thresholds & integer JSON compatibility & overflow clamp.
	cases := []struct {
		stage  string
		rawMs  string
		wantMs int64
	}{
		{"startup:history/bridge", "149.5", 150},
		{"switch-out:release", "49.5", 50},
		{"switch-tab:history/bridge", "580", 580},
		{"startup:total", "1e20", math.MaxInt32},
	}
	for _, tc := range cases {
		tabJSON, _ := json.Marshal("tab-b")
		stageJSON, _ := json.Marshal(tc.stage)
		if err := dispatchWailsBoundCall(app.ReportTabSwitchTiming, []json.RawMessage{tabJSON, stageJSON, json.RawMessage(tc.rawMs)}); err != nil {
			t.Fatalf("dispatch (%s, %s) failed: %v", tc.stage, tc.rawMs, err)
		}
	}

	records := capture.snapshot()
	if len(records) != len(cases) {
		t.Fatalf("logged count = %d, want %d", len(records), len(cases))
	}
	for i, tc := range cases {
		if records[i].stage != tc.stage || records[i].msInt != tc.wantMs {
			t.Fatalf("case[%d] = (%q, %d), want (%q, %d)", i, records[i].stage, records[i].msInt, tc.stage, tc.wantMs)
		}
	}
}

// TestBeaconUsageFloatTimestampWailsInterop (tl2123 验收 2):
// Audits tl2122's three beaconusage signals for the exact same Wails JSON
// float->int unmarshal class:
//   - panel_open & dock_tab cross Wails IPC via RecordBeaconUsage(signal, bucket, tsUnixMs):
//     verifies legacy int64 rejects fractional Unix ms while fixed float64 accepts
//     fractional timestamps, rounds accurately, preserves dedup & LastPanelOpenTimestamp.
//   - lab_nondefault_group is pure Go config inspection (CountLabNonDefaultByGroup -> int)
//     and never crosses JS->Go JSON number unmarshaling.
func TestBeaconUsageFloatTimestampWailsInterop(t *testing.T) {
	ts := armBeaconTest(t)
	resetUsageTestState(t)
	applyUsageConfig(t, true)

	baseNow := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	curNow := baseNow
	oldTracker := beaconUsageTracker
	beaconUsageTracker = beaconusage.NewDedupTracker(func() time.Time { return curNow })
	t.Cleanup(func() { beaconUsageTracker = oldTracker })

	baseMs := baseNow.UnixMilli()
	// Fractional Unix ms strings such as performance.timeOrigin + performance.now().
	frac1 := fmt.Sprintf("%d.7", baseMs+123)      // rounds to baseMs+124
	frac1Dup := fmt.Sprintf("%d.2", baseMs+124)   // rounds to baseMs+124 -> exact dedup!
	frac2 := fmt.Sprintf("%d.4", baseMs+2123)     // +2s -> rounds to baseMs+2123 -> accepted!
	fracDock := fmt.Sprintf("%d.6", baseMs+2200)  // rounds to baseMs+2201

	// Baseline proof: legacy int64 binding fails on fractional tsUnixMs.
	legacyInt64 := func(signal, bucket string, tsUnixMs int64) {}
	if err := dispatchWailsBoundCall(legacyInt64, []json.RawMessage{
		json.RawMessage(`"panel_open"`),
		json.RawMessage(`"tasklist"`),
		json.RawMessage(frac1),
	}); err == nil || !strings.Contains(err.Error(), "cannot unmarshal number") {
		t.Fatalf("legacy int64 binding error = %v, want json int64 unmarshal error", err)
	}

	// Fixed production App.RecordBeaconUsage accepts fractional timestamps cleanly.
	app := NewApp()
	calls := []struct {
		sig    string
		bucket string
		rawTs  string
	}{
		{"panel_open", "tasklist", frac1},
		{"panel_open", "tasklist", frac1Dup},
		{"panel_open", "tasklist", frac2},
		{"dock_tab", "files", fracDock},
	}
	for _, c := range calls {
		sigJSON, _ := json.Marshal(c.sig)
		bktJSON, _ := json.Marshal(c.bucket)
		if err := dispatchWailsBoundCall(app.RecordBeaconUsage, []json.RawMessage{sigJSON, bktJSON, json.RawMessage(c.rawTs)}); err != nil {
			t.Fatalf("fixed RecordBeaconUsage(%s, %s, %s) failed: %v", c.sig, c.bucket, c.rawTs, err)
		}
	}

	// Verify rounded timestamp landed in DedupTracker.
	if gotTS, ok := beaconUsageTracker.LastPanelOpenTimestamp("tasklist"); !ok || gotTS.UnixMilli() != baseMs+2123 {
		t.Fatalf("LastPanelOpenTimestamp(tasklist) = (%v, %v), want %d", gotTS, ok, baseMs+2123)
	}

	// Verify non-finite / negative values safely fall back to 0 without panic.
	if got := normalizeUnixMs(math.NaN()); got != 0 {
		t.Fatalf("normalizeUnixMs(NaN) = %d, want 0", got)
	}
	if got := normalizeUnixMs(math.Inf(1)); got != 0 {
		t.Fatalf("normalizeUnixMs(+Inf) = %d, want 0", got)
	}
	if got := normalizeUnixMs(-123.4); got != 0 {
		t.Fatalf("normalizeUnixMs(-123.4) = %d, want 0", got)
	}

	// Deliver over loopback and assert both IPC signals recovered with exact counts.
	app.deliverBeacons()
	seen := map[string]int{}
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
			seen[c.Signal+"/"+c.Bucket] = c.Count
		}
	}
	if seen["panel_open/tasklist"] != 2 || seen["dock_tab/files"] != 1 {
		t.Fatalf("beaconusage float-ts counts = %v, want panel_open/tasklist=2 and dock_tab/files=1", seen)
	}
}
