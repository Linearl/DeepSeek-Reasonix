package telemetry

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/netclient"
)

// sink_endpoint_tl2262_test.go pins the tl2262 fail-closed usage-statistics
// gate: the upstream crash.reasonix.io endpoint is NXDOMAIN, so with no
// configured [telemetry] crash_report_endpoint base the reporter must stay
// down entirely — no client, no DNS, no doomed uploads — and dead pending
// counters are cleaned like the explicit off path.

func TestStartWithoutEndpointStaysDown(t *testing.T) {
	clearPolicyEnv(t)
	home := t.TempDir()
	if err := appendPending(home, pendingPayload{
		Version: "v1.20.0", OS: "linux", Counters: []Counter{{Signal: "turns", Bucket: "count", Count: 1}},
	}); err != nil {
		t.Fatal(err)
	}

	if reporter := Start(Options{Mode: "on", Version: "v1.20.0", HomeDir: home, Interactive: true}); reporter != nil {
		t.Fatal("Start without a configured endpoint returned a reporter; uploads would target a dead domain")
	}
	if _, err := os.Stat(filepath.Join(home, pendingDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unshippable pending counters were not cleaned: %v", err)
	}
}

func TestStartWithEndpointUsesConfiguredBase(t *testing.T) {
	clearPolicyEnv(t)
	home := t.TempDir()
	reporter := Start(Options{
		Mode: "on", Version: "v1.20.0", HomeDir: home, Interactive: true,
		Endpoint: "http://127.0.0.1:0",
	})
	if reporter == nil {
		t.Fatal("Start with a configured endpoint returned nil")
	}
	if got := reporter.client.endpoint; got != "http://127.0.0.1:0/v1" {
		t.Fatalf("client endpoint = %q, want configured base + /v1", got)
	}
}

func TestNewClientWithoutEndpointFailsClosed(t *testing.T) {
	proxy := netclient.ProxySpec{}
	if c, err := newClient(t.TempDir(), "v1.20.0", proxy, "  "); err == nil || c != nil {
		t.Fatalf("newClient with blank base = %v, %v; want fail-closed error", c, err)
	}
	c, err := newClient(t.TempDir(), "v1.20.0", proxy, "https://collect.example.test/")
	if err != nil {
		t.Fatal(err)
	}
	if c.endpoint != "https://collect.example.test/v1" {
		t.Fatalf("client endpoint = %q, want trimmed base + /v1", c.endpoint)
	}
}
