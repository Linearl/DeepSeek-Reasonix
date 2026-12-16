package appstats

import "testing"

// metrics_endpoint_tl2262_test.go pins the tl2262 fail-closed metrics ingest
// derivation: an unconfigured crash_report_endpoint (the fork default) yields
// "" — callers must treat that as "POST nothing". Break-red contract: a
// non-empty derivation for an empty base means a hardcoded (retired
// crash.reasonix.io) fallback snuck back in.

func TestMetricsEndpointFromBaseFailsClosed(t *testing.T) {
	if got := MetricsEndpointFromBase(""); got != "" {
		t.Fatalf("empty base derived metrics endpoint %q, want empty", got)
	}
	if got := MetricsEndpointFromBase("   "); got != "" {
		t.Fatalf("blank base derived metrics endpoint %q, want empty", got)
	}
}

func TestMetricsEndpointFromBaseJoinsPath(t *testing.T) {
	tests := []struct{ base, want string }{
		{"https://collect.example.test", "https://collect.example.test/v1/metrics"},
		{"https://collect.example.test/", "https://collect.example.test/v1/metrics"},
		{"http://127.0.0.1:9911", "http://127.0.0.1:9911/v1/metrics"},
	}
	for _, tt := range tests {
		if got := MetricsEndpointFromBase(tt.base); got != tt.want {
			t.Fatalf("MetricsEndpointFromBase(%q) = %q, want %q", tt.base, got, tt.want)
		}
	}
}
