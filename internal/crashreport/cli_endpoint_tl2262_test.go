package crashreport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"reasonix/internal/netclient"
)

// cli_endpoint_tl2262_test.go pins the tl2262 fail-closed CLI report send: an
// empty endpoint (the default — the upstream crash.reasonix.io is NXDOMAIN)
// fails closed with ErrEndpointUnconfigured BEFORE any network activity, and
// a configured endpoint is used verbatim as the ingest URL.

func TestSendWithoutEndpointFailsClosed(t *testing.T) {
	home := t.TempDir()
	if err := CapturePanic(home, "v1.20.0", "boom", []byte("goroutine 1 [running]:\nreasonix.run()")); err != nil {
		t.Fatal(err)
	}
	pending, err := Load(home, "")
	if err != nil {
		t.Fatal(err)
	}

	for _, blank := range []string{"", "   "} {
		err := Send(context.Background(), pending.Report, netclient.ProxySpec{}, blank)
		if !errors.Is(err, ErrEndpointUnconfigured) {
			t.Fatalf("Send(endpoint=%q) = %v, want ErrEndpointUnconfigured", blank, err)
		}
	}
	// The local report is untouched — Send never removes state.
	if _, err := Load(home, pending.ID); err != nil {
		t.Fatalf("failed-closed Send removed the local report: %v", err)
	}
}

func TestSendUsesConfiguredEndpointVerbatim(t *testing.T) {
	home := t.TempDir()
	if err := CapturePanic(home, "v1.20.0", "boom", []byte("goroutine 1 [running]:\nreasonix.run()")); err != nil {
		t.Fatal(err)
	}
	pending, err := Load(home, "")
	if err != nil {
		t.Fatal(err)
	}

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	if err := Send(context.Background(), pending.Report, netclient.ProxySpec{}, srv.URL); err != nil {
		t.Fatalf("Send with configured endpoint = %v", err)
	}
	if gotPath != "/" {
		t.Fatalf("request path = %q, want the server root (endpoint used verbatim)", gotPath)
	}
}
