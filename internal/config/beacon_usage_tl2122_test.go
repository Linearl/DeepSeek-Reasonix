package config

import (
	"strings"
	"testing"
)

// beacon_usage_tl2122_test.go pins the tl2122 experimental switch
// ([desktop].experimental_beacon_usage_signals): default off (铁律 2),
// round-trip decode/render in user scope only, independent of the master
// beacon_telemetry switch and retired upstream keys, and registered in the
// constitutional ledger with a non-empty owner.

func TestDesktopBeaconUsageSignalsDefaultOff(t *testing.T) {
	cfg := Default()
	if cfg.DesktopBeaconUsageSignals() {
		t.Fatal("default experimental_beacon_usage_signals = true, want false (铁律 2: default off)")
	}
	var nilCfg *Config
	if nilCfg.DesktopBeaconUsageSignals() {
		t.Fatal("nil config experimental_beacon_usage_signals = true, want false")
	}
}

func TestDesktopBeaconUsageSignalsRoundTripAndScope(t *testing.T) {
	var cfg Config
	if _, err := decodeTOMLBytes([]byte("[desktop]\nexperimental_beacon_usage_signals = true\n"), &cfg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !cfg.DesktopBeaconUsageSignals() {
		t.Fatal("experimental_beacon_usage_signals = true decoded as false")
	}

	user := RenderTOMLForScope(&cfg, RenderScopeUser)
	if !strings.Contains(user, "experimental_beacon_usage_signals = true") {
		t.Fatalf("user render missing experimental_beacon_usage_signals = true:\n%s", user)
	}
	if strings.Count(user, "experimental_beacon_usage_signals") != 1 {
		t.Fatalf("experimental_beacon_usage_signals rendered more than once:\n%s", user)
	}

	project := RenderTOMLForScope(&cfg, RenderScopeProject)
	if strings.Contains(project, "experimental_beacon_usage_signals") {
		t.Fatalf("project render leaked desktop-only key experimental_beacon_usage_signals:\n%s", project)
	}

	if err := cfg.SetDesktopBeaconUsageSignals(false); err != nil {
		t.Fatalf("SetDesktopBeaconUsageSignals(false): %v", err)
	}
	if cfg.DesktopBeaconUsageSignals() {
		t.Fatal("SetDesktopBeaconUsageSignals(false) did not turn the switch off")
	}
	userOff := RenderTOMLForScope(&cfg, RenderScopeUser)
	if !strings.Contains(userOff, "experimental_beacon_usage_signals = false") {
		t.Fatalf("user render missing experimental_beacon_usage_signals = false:\n%s", userOff)
	}
}

func TestDesktopBeaconUsageSignalsIndependentOfMasterAndRetiredKeys(t *testing.T) {
	raw := "[desktop]\ntelemetry = true\nmetrics = true\nbeacon_telemetry = true\n"
	var cfg Config
	if _, err := decodeTOMLBytes([]byte(raw), &cfg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !cfg.DesktopBeaconTelemetry() {
		t.Fatal("master beacon_telemetry should stay true")
	}
	if cfg.DesktopBeaconUsageSignals() {
		t.Fatal("experimental_beacon_usage_signals must remain false unless explicitly enabled")
	}
	if cfg.DesktopTelemetry() || cfg.DesktopMetrics() {
		t.Fatal("retired tl1665 telemetry/metrics keys must remain hard-wired false")
	}
}

func TestDesktopBeaconUsageSignalsRegisteredInLedger(t *testing.T) {
	entry, ok := labNonFeatureKeys["experimental_beacon_usage_signals"]
	if !ok {
		t.Fatal("experimental_beacon_usage_signals missing from labNonFeatureKeys")
	}
	if strings.TrimSpace(entry.owner) == "" || strings.TrimSpace(entry.reason) == "" {
		t.Fatalf("experimental_beacon_usage_signals ledger entry missing owner/reason: %+v", entry)
	}
}
