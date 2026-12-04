package config

import (
	"strings"
	"testing"
)

// beacon_telemetry_tl1998_test.go pins the fork's own anonymous install beacon
// switch (tl1998, 2026-12-04 user decision A): default ON, persisted through
// the canonical render, and fully separate from the retired tl1665
// telemetry/metrics keys which stay hard-wired false.

// TestDesktopBeaconTelemetryDefaultOn pins decision A: a config with no
// beacon_telemetry key reports the beacon enabled. Break-red: flipping this
// default silently disables install counting for every existing user.
func TestDesktopBeaconTelemetryDefaultOn(t *testing.T) {
	cfg := Default()
	if !cfg.DesktopBeaconTelemetry() {
		t.Fatal("default beacon_telemetry = false, want true (decision A: default on)")
	}
	var nilCfg *Config
	if !nilCfg.DesktopBeaconTelemetry() {
		t.Fatal("nil config beacon_telemetry = false, want the nil-safe default true")
	}
}

// TestDesktopBeaconTelemetryKeyParsedAndSettable pins the round trip: the key
// decodes from TOML, the setter persists it, and explicit values override the
// default both ways.
func TestDesktopBeaconTelemetryKeyParsedAndSettable(t *testing.T) {
	var cfg Config
	if _, err := decodeTOMLBytes([]byte("[desktop]\nbeacon_telemetry = false\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.DesktopBeaconTelemetry() {
		t.Fatal("beacon_telemetry = false decoded as enabled")
	}
	if err := cfg.SetDesktopBeaconTelemetry(true); err != nil {
		t.Fatal(err)
	}
	if !cfg.DesktopBeaconTelemetry() {
		t.Fatal("SetDesktopBeaconTelemetry(true) did not take effect")
	}
	if cfg.Desktop.BeaconTelemetry == nil || !*cfg.Desktop.BeaconTelemetry {
		t.Fatal("setter did not persist the explicit key")
	}
}

// TestDesktopBeaconTelemetryIndependentOfRetiredKeys pins the channel split:
// the retired tl1665 keys must not influence the beacon switch in either
// direction, and the retired getters stay hard-wired false (the upstream
// crash/metrics channels remain retired even when the beacon is enabled).
func TestDesktopBeaconTelemetryIndependentOfRetiredKeys(t *testing.T) {
	cfg := Default()
	on := true
	off := false
	cfg.Desktop.Telemetry = &on
	cfg.Desktop.Metrics = &off
	if !cfg.DesktopBeaconTelemetry() {
		t.Fatal("stale telemetry = true disabled the beacon switch; the channels must stay independent")
	}
	if cfg.DesktopTelemetry() || cfg.DesktopMetrics() {
		t.Fatal("retired upstream channels re-enabled; tl1665 retirement must hold")
	}
}

// TestRenderBeaconTelemetryUnconditional pins the canonical render: the key
// renders in the user scope in both states, right beside the retired pair, so
// the settings switch round-trips through the file instead of being dropped
// on the next save (the render-test regression class documented above the
// quick_commands list).
func TestRenderBeaconTelemetryUnconditional(t *testing.T) {
	cfg := Default()
	user := RenderTOMLForScope(cfg, RenderScopeUser)
	if !strings.Contains(user, "beacon_telemetry = true") {
		t.Fatalf("default user render missing beacon_telemetry = true:\n%s", user)
	}
	if strings.Count(user, "beacon_telemetry") != 1 {
		t.Fatalf("beacon_telemetry rendered more than once:\n%s", user)
	}
	if err := cfg.SetDesktopBeaconTelemetry(false); err != nil {
		t.Fatal(err)
	}
	user = RenderTOMLForScope(cfg, RenderScopeUser)
	if !strings.Contains(user, "beacon_telemetry = false") {
		t.Fatalf("user render did not persist beacon_telemetry = false:\n%s", user)
	}
	project := RenderTOMLForScope(cfg, RenderScopeProject)
	if strings.Contains(project, "beacon_telemetry") {
		t.Fatalf("project render should not contain desktop keys:\n%s", project)
	}
}
