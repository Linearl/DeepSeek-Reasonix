package config

import (
	"strings"
	"testing"
)

// crash_report_endpoint_tl2262_test.go pins the tl2262 fail-closed crash/quality
// collection switch: the upstream crash.reasonix.io endpoint is NXDOMAIN, so
// every report upload surface (desktop crash reports, desktop metrics, CLI
// report send, CLI usage statistics) now derives its endpoint from this single
// user-global key whose DEFAULT IS EMPTY = uploads disabled.

// TestCrashReportEndpointDefaultDisabled is the break-red guard: any default
// other than "" re-opens uploads to a dead domain for every existing user.
func TestCrashReportEndpointDefaultDisabled(t *testing.T) {
	if got := Default().CrashReportEndpoint(); got != "" {
		t.Fatalf("default crash_report_endpoint = %q, want empty (tl2262 fail-closed)", got)
	}
	var nilCfg *Config
	if got := nilCfg.CrashReportEndpoint(); got != "" {
		t.Fatalf("nil config crash_report_endpoint = %q, want empty", got)
	}
}

// TestCrashReportEndpointParsedAndTrimmed pins the decode: the key lives under
// [telemetry], is user-global, and the getter trims surrounding space so a
// stray space cannot produce a malformed URL.
func TestCrashReportEndpointParsedAndTrimmed(t *testing.T) {
	var cfg Config
	if _, err := decodeTOMLBytes([]byte("[telemetry]\ncrash_report_endpoint = \" https://crash.example.test \"\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if got := cfg.CrashReportEndpoint(); got != "https://crash.example.test" {
		t.Fatalf("crash_report_endpoint = %q, want trimmed https://crash.example.test", got)
	}
}

// TestRenderCrashReportEndpointOnlyWhenSet pins the canonical render: the
// default renders as ABSENCE (fail-closed round-trips as no key, not as an
// empty string), a set value round-trips, and setting the endpoint alone —
// without cli_metrics — still emits the [telemetry] section so a later save
// cannot silently drop the key (render-test regression class).
func TestRenderCrashReportEndpointOnlyWhenSet(t *testing.T) {
	user := RenderTOMLForScope(Default(), RenderScopeUser)
	if strings.Contains(user, "crash_report_endpoint") {
		t.Fatalf("default user render must omit crash_report_endpoint:\n%s", user)
	}

	cfg := Default()
	cfg.Telemetry.CrashReportEndpoint = "https://crash.example.test"
	user = RenderTOMLForScope(cfg, RenderScopeUser)
	if !strings.Contains(user, "[telemetry]") {
		t.Fatalf("endpoint-only config lost the [telemetry] section:\n%s", user)
	}
	if !strings.Contains(user, `crash_report_endpoint = "https://crash.example.test"`) {
		t.Fatalf("set crash_report_endpoint did not round-trip:\n%s", user)
	}
}
