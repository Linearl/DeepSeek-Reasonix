package main

// telemetry_theme_tl2064_test.go pins the tl2064 theme-mode usage field: every
// beacon payload carries the theme bucket (workbench|classic|unknown) read
// from the persisted desktop layout preference at send time, unknown raw
// values never leak onto the wire, and every committed layout switch records a
// bounded layout_switch counter on the existing counters channel (no second
// channel). Break-red anchors:
//   - dropping the Theme assignment from the deliverBeacons envelope (or the
//     json tag from beaconEnvelope) turns every payload assertion here red;
//   - removing the recordBeaconCounter call from SetDesktopLayoutStyle turns
//     the switch-counter assertions red;
//   - a raw layout value bypassing the config normalizer turns the fold-down
//     assertion red.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/config"
)

// applyLayoutConfig writes the desktop layout_style key the same way the
// settings toggle persists it (user-scope TOML), so the config load inside
// deliverBeacons sees the mode under test.
func applyLayoutConfig(t *testing.T, raw string) {
	t.Helper()
	userCfg := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "[desktop]\nlayout_style = \"" + raw + "\"\n"
	if err := os.WriteFile(userCfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestBeaconThemeBucketPresentOnEveryPayload pins the tl2064 acceptance: boot,
// daily, and counters payloads each carry a non-empty theme bucket resolved
// from the persisted layout preference — the default reads workbench, an
// explicit classic reads classic. Break-red: a payload without the theme key
// (missing or empty) fails the comparison, so dropping the field or its
// assignment cannot ship silently.
func TestBeaconThemeBucketPresentOnEveryPayload(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"defaultConfigReadsWorkbench", "", "workbench"},
		{"explicitWorkbench", "workbench", "workbench"},
		{"classic", "classic", "classic"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := armBeaconTest(t)
			clearBeaconStateFiles(t)
			applyLayoutConfig(t, tc.raw)
			recordBeaconCounter("probe", "seed", 1) // force a counters payload this round
			NewApp().deliverBeacons()
			if ts.count() != 3 {
				t.Fatalf("payloads = %d, want 3 (boot + daily + counters)", ts.count())
			}
			for i := 0; i < ts.count(); i++ {
				payload := ts.payload(i)
				theme, _ := payload["theme"].(string)
				if theme != tc.want {
					t.Fatalf("payload %d (event %v) theme = %q, want %q (missing/empty counts as a failure)", i, payload["event"], theme, tc.want)
				}
			}
		})
	}
}

// TestBeaconThemeUnknownRawValuesFoldToNormalized pins the guard against
// leaking unknown mode names onto the wire: a hand-edited or multi-machine
// synced raw value the config layer does not know ("neon") and the retired
// "creation" value both read as the normalized workbench bucket, never as the
// raw string.
func TestBeaconThemeUnknownRawValuesFoldToNormalized(t *testing.T) {
	for _, raw := range []string{"neon", "creation", "WORKBENCH", "  classic  "} {
		t.Run("raw_"+raw, func(t *testing.T) {
			ts := armBeaconTest(t)
			clearBeaconStateFiles(t)
			applyLayoutConfig(t, raw)
			NewApp().deliverBeacons()
			for i := 0; i < ts.count(); i++ {
				if got := ts.payload(i)["theme"]; got != "workbench" && got != "classic" {
					t.Fatalf("raw layout %q leaked as theme %v, want a normalized workbench/classic bucket", raw, got)
				}
			}
		})
	}
}

// TestBeaconThemeValueNilConfigDegradesToUnknown pins the fail-soft fallback:
// a config load failure must degrade to the unknown bucket (an explicit,
// countable server-side group), never an empty field and never a guessed mode.
func TestBeaconThemeValueNilConfigDegradesToUnknown(t *testing.T) {
	if got := beaconThemeValue(nil); got != "unknown" {
		t.Fatalf("beaconThemeValue(nil) = %q, want unknown", got)
	}
}

// TestLayoutSwitchRecordsBeaconCounter pins the tl2064 switch signal: every
// committed SetDesktopLayoutStyle call records one bounded layout_switch count
// whose bucket names the mode switched TO, riding the existing counters
// channel. The next launch's counters payload ships the accumulated switches
// together with that launch's own theme bucket. Break-red: dropping the
// recordBeaconCounter call from SetDesktopLayoutStyle leaves both the counters
// state and the shipped payload without layout_switch.
func TestLayoutSwitchRecordsBeaconCounter(t *testing.T) {
	ts := armBeaconTest(t)
	clearBeaconStateFiles(t)
	app := NewApp()
	if err := app.SetDesktopLayoutStyle("classic"); err != nil {
		t.Fatalf("switch to classic: %v", err)
	}
	if err := app.SetDesktopLayoutStyle("workbench"); err != nil {
		t.Fatalf("switch back to workbench: %v", err)
	}
	state := readBeaconCountersState(filepath.Join(config.MemoryUserDir(), beaconCountersFile))
	if state["layout_switch"]["classic"] != 1 || state["layout_switch"]["workbench"] != 1 {
		t.Fatalf("layout_switch counters = %v, want one classic + one workbench", state["layout_switch"])
	}

	NewApp().deliverBeacons() // ships the accumulated switches
	shipped := map[string]float64{}
	var sawCounters bool
	for i := 0; i < ts.count(); i++ {
		payload := ts.payload(i)
		if payload["event"] != "counters" {
			continue
		}
		sawCounters = true
		if payload["theme"] != "workbench" {
			t.Fatalf("counters payload theme = %v, want the launch's own persisted workbench mode", payload["theme"])
		}
		raw, _ := json.Marshal(payload["counters"])
		var got []beaconCounter
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		for _, c := range got {
			if c.Signal == "layout_switch" {
				shipped[c.Bucket] = float64(c.Count)
			}
		}
	}
	if !sawCounters {
		t.Fatal("no counters payload shipped for the recorded switches")
	}
	if shipped["classic"] != 1 || shipped["workbench"] != 1 {
		t.Fatalf("shipped layout_switch buckets = %v, want classic:1 workbench:1", shipped)
	}
}
