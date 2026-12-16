package main

import (
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/appstats"
)

// crash_endpoint_gate_tl2262_test.go pins the tl2262 fail-closed behavior: with
// no configured crash_report_endpoint (the fork default — the upstream
// crash.reasonix.io is NXDOMAIN) every upload path ships nothing, keeps the
// local archive, and stays silent. Break-red contract: any of these tests
// failing means a default-config install resumed doomed uploads.

func stubCrashEndpointForTest(t *testing.T, endpoint string) {
	t.Helper()
	old := crashEndpoint
	crashEndpoint = func() string { return endpoint }
	t.Cleanup(func() { crashEndpoint = old })
}

// TestReportCrashArchivesWithoutEndpoint: the frontend binding must archive
// into the pending queue and report success — never attempt a POST.
func TestReportCrashArchivesWithoutEndpoint(t *testing.T) {
	stubCrashEndpointForTest(t, "")
	t.Cleanup(removeAllPendingCrashes)
	removeAllPendingCrashes()

	if err := NewApp().ReportCrash("crash", "frontend boom on the report path"); err != nil {
		t.Fatalf("ReportCrash with no endpoint = %v, want nil (local archive)", err)
	}
	r, ok := readPending(t)
	if !ok {
		t.Fatal("no pending report archived without a configured endpoint")
	}
	if r.Kind != "crash" || r.EventID == "" || r.DedupKey == "" {
		t.Errorf("archived report missing identity/kind: %+v", r)
	}
}

// TestFlushPendingCrashKeepsQueueWithoutEndpoint: the launch flush must keep
// the archive (and leave the upload ledger untouched) instead of the old
// drop-on-telemetry-off wipe.
func TestFlushPendingCrashKeepsQueueWithoutEndpoint(t *testing.T) {
	stubCrashEndpointForTest(t, "")
	oldVersion := version
	t.Cleanup(func() {
		version = oldVersion
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	removeAllPendingCrashes()

	writePendingCrash("keep", "boom", []byte("stack"))
	if _, err := os.Stat(crashLedgerPath()); err == nil {
		t.Fatal("precondition: upload ledger should not exist yet")
	}

	NewApp().flushPendingCrash()

	if _, ok := readPending(t); !ok {
		t.Fatal("flush without a configured endpoint wiped the pending archive; tl2262 requires it to be kept")
	}
	if _, err := os.Stat(crashLedgerPath()); err == nil {
		t.Error("flush without a configured endpoint must not touch the upload ledger")
	}
}

// TestFlushPendingCrashAgesOutStaleWithoutEndpoint: the kept archive still
// ages out on the 14-day retention at launch time — with no endpoint there is
// no write path to trigger the write-time prune, so the flush owns the TTL.
func TestFlushPendingCrashAgesOutStaleWithoutEndpoint(t *testing.T) {
	stubCrashEndpointForTest(t, "")
	oldVersion := version
	t.Cleanup(func() {
		version = oldVersion
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	removeAllPendingCrashes()

	writePendingCrash("stale", "old boom", []byte("old stack"))
	hang := baseCrashReport("performance")
	hang.Source = "native.watchdog"
	hang.Label = "mac.main_thread.hang"
	hang.Message = "fresh hang"
	if !writePendingReport(hang, false) {
		t.Fatal("writePendingReport failed for the fresh report")
	}
	paths := pendingCrashPaths()
	if len(paths) != 2 {
		t.Fatalf("queue = %d files, want 2", len(paths))
	}
	staleTime := time.Now().Add(-pendingCrashRetention - 24*time.Hour)
	if err := os.Chtimes(paths[0], staleTime, staleTime); err != nil {
		t.Fatal(err)
	}

	NewApp().flushPendingCrash()

	if _, err := os.Stat(paths[0]); err == nil {
		t.Error("stale pending report survived the endpoint-less flush; the 14-day TTL must still apply")
	}
	if _, err := os.Stat(paths[1]); err != nil {
		t.Errorf("fresh pending report was aged out: %v", err)
	}
}

// TestReportMockCrashQueuesWithoutEndpoint: the lab drill degrades to the
// "queued" status — same shape as an upload failure — without any network.
func TestReportMockCrashQueuesWithoutEndpoint(t *testing.T) {
	stubCrashEndpointForTest(t, "")
	t.Cleanup(removeAllPendingCrashes)
	removeAllPendingCrashes()

	status, err := NewApp().ReportMockCrash("crash", `{"schemaVersion":3,"kind":"crash","source":"frontend.mock","label":"drill","message":"mock boom"}`)
	if err != nil {
		t.Fatalf("ReportMockCrash without endpoint = %v", err)
	}
	if status != "queued" {
		t.Fatalf("status = %q, want queued", status)
	}
	r, ok := readPending(t)
	if !ok {
		t.Fatal("mock drill did not archive without a configured endpoint")
	}
	if !r.TestMock {
		t.Error("archived mock lost its TestMock stamp")
	}
}

// TestCrashReportEndpointConfiguredBinding: the UI gate the lab send button
// reads — false exactly when uploads are disabled.
func TestCrashReportEndpointConfiguredBinding(t *testing.T) {
	stubCrashEndpointForTest(t, "")
	if NewApp().CrashReportEndpointConfigured() {
		t.Fatal("CrashReportEndpointConfigured = true with no endpoint configured")
	}
	srv := httptest.NewServer(nil)
	defer srv.Close()
	stubCrashEndpointForTest(t, srv.URL)
	if !NewApp().CrashReportEndpointConfigured() {
		t.Fatal("CrashReportEndpointConfigured = false with a configured endpoint")
	}
}

// TestPostMetricsFailsClosedWithoutEndpoint: the metrics flush helper must
// refuse to build a request when no endpoint resolves — belt and suspenders
// behind the flushMetrics gate.
func TestPostMetricsFailsClosedWithoutEndpoint(t *testing.T) {
	oldEndpoint := appstats.Endpoint
	appstats.Endpoint = func() string { return "" }
	t.Cleanup(func() { appstats.Endpoint = oldEndpoint })

	if postMetrics(t.Context(), appstats.Payload{Version: "v9.9.9", OS: "test"}) {
		t.Fatal("postMetrics reported success with no configured endpoint")
	}
}
