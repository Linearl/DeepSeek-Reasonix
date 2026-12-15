package plugin

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"reasonix/internal/tool"
)

// reviveLateListener re-binds the address of a closed httptest listener and
// serves the original handler, simulating "the HTTP MCP server comes up a
// moment after the client booted" (issue #123). Returns a stop func.
func reviveLateListener(t *testing.T, addr string, handler http.Handler) (stop func()) {
	t.Helper()
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		l, err := net.Listen("tcp", addr)
		if err == nil {
			srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
			done := make(chan struct{})
			go func() {
				_ = srv.Serve(l)
				close(done)
			}()
			return func() {
				_ = srv.Close()
				<-done
			}
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("could not re-bind %s after closing the boot-time listener: %v", addr, lastErr)
	return nil
}

// waitForFailure waits until host.Failures() records a failure for name —
// i.e. the boot kick's first connect has failed and the spawn is parked in
// the failed state.
func waitForFailure(t *testing.T, host *Host, name string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, f := range host.Failures() {
			if f.Name == name {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no failure recorded for %q within %v (failures: %v)", name, timeout, host.Failures())
}

// lateHTTPSpec returns the spec for the "server comes up late" fixture that
// shares mcpHTTPServer's handler contract (Bearer secret, greet tool).
func lateHTTPSpec(addr string) Spec {
	return Spec{
		Name:           "late",
		Type:           "http",
		URL:            "http://" + addr + "/mcp",
		Headers:        map[string]string{"Authorization": "Bearer secret"},
		StartupTimeout: 3 * time.Second,
	}
}

// TestLazyFailedFirstConnectAutoReconnectsWhenServerReady is the tl2246
// break-if-red case (acceptance #4): an HTTP MCP server that is DOWN during
// the boot kick must connect automatically once it comes up, inside the
// reconnect delay sequence, without a manual retry or restart (acceptance #1).
// On the unfixed code the failed spawn replays its cached error forever and
// the server never appears.
func TestLazyFailedFirstConnectAutoReconnectsWhenServerReady(t *testing.T) {
	redirectCache(t)
	srv := mcpHTTPServer(t, false)
	addr := srv.Listener.Addr().String()
	// Take the endpoint DOWN before any client touches it: the boot kick
	// connect must be refused.
	if err := srv.Listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	spec := lateHTTPSpec(addr)
	host := NewHost()
	defer host.Close()
	reg := tool.NewRegistry()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Cache miss: one connect stub, exactly the boot surface a brand-new
	// server gets. Kick manually AFTER injecting the short retry delays so
	// the test observes the loop deterministically.
	tools := LazyToolset(spec, nil, host, reg, ctx, false)
	if len(tools) != 1 || tools[0].Name() != "mcp__late__connect" {
		t.Fatalf("cache-miss LazyToolset returned %v, want one connect stub", names(tools))
	}
	shared := tools[0].(*lazyTool).shared
	shared.retryDelays = []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond}
	shared.kick()

	// The kick fails while the endpoint is down; the spawn parks in failed.
	waitForFailure(t, host, "late", 10*time.Second)
	if _, ok := reg.Get("mcp__late__greet"); ok {
		t.Fatal("real tool registered while the server is still down")
	}

	// The server comes up shortly after boot (issue #123: well within the
	// production 1/2/5/10/30s sequence).
	stopServe := reviveLateListener(t, addr, srv.Config.Handler)
	defer stopServe()

	// Acceptance #1/#4: the transport connects by itself inside the delay
	// sequence; the stub swaps to the real tool; a tool call succeeds —
	// all without a manual retry or a restart.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := reg.Get("mcp__late__greet"); ok {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	greet, ok := reg.Get("mcp__late__greet")
	if !ok {
		t.Fatalf("real tool mcp__late__greet never registered after the server came up (reg has %d tools)", reg.Len())
	}
	if !slices.Contains(host.ServerNames(), "late") {
		t.Fatalf("server %q never connected (connected: %v)", "late", host.ServerNames())
	}
	out, err := greet.Execute(ctx, json.RawMessage(`{"arguments":{"name":"world"}}`))
	if err != nil {
		t.Fatalf("tools/call after auto-reconnect: %v", err)
	}
	if !strings.Contains(out, "hello world") {
		t.Fatalf("tools/call result = %q, want it to contain %q", out, "hello world")
	}
	if len(host.Failures()) != 0 {
		t.Fatalf("failure record not cleared after reconnect: %v", host.Failures())
	}
}

// TestLazyFailedSpawnCallRetriesThenSucceeds drives the call-driven half of
// tl2246 (fix direction #2): a call into a failed spawn must get one live
// reconnect chance instead of replaying the cached "failed to start" error
// forever. The first call (server still down) fails as before; once the
// server is up, the very next call reconnects and executes.
func TestLazyFailedSpawnCallRetriesThenSucceeds(t *testing.T) {
	redirectCache(t)
	srv := mcpHTTPServer(t, false)
	addr := srv.Listener.Addr().String()
	if err := srv.Listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	spec := lateHTTPSpec(addr)
	cs := CachedSchema{
		CacheKey:     SchemaCacheKey(spec),
		Capabilities: map[string]bool{"tools": true},
		Tools: []CachedTool{{
			Name:        "greet",
			Description: "Greet someone.",
			Schema:      json.RawMessage(`{"type":"object"}`),
			ReadOnly:    true,
		}},
	}
	if err := SaveCachedSchema(spec.Name, cs); err != nil {
		t.Fatalf("SaveCachedSchema: %v", err)
	}

	host := NewHost()
	defer host.Close()
	reg := tool.NewRegistry()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Cache hit: the pinned greet placeholder, kick at boot like the
	// product default for cache-miss servers (the kick fails here).
	tools := LazyToolset(spec, &cs, host, reg, ctx, true)
	if len(tools) != 1 || tools[0].Name() != "mcp__late__greet" {
		t.Fatalf("cache-hit LazyToolset returned %v, want the pinned greet placeholder", names(tools))
	}
	shared := tools[0].(*lazyTool).shared
	shared.retryDelays = []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}
	shared.waitBudget = 700 * time.Millisecond

	// The boot kick fails (endpoint down), spawn parks in failed.
	waitForFailure(t, host, "late", 10*time.Second)

	// A call while the server is still down fails — but on the fixed code
	// it has already re-armed the handshake, exactly like a manual retry.
	if _, err := tools[0].Execute(ctx, json.RawMessage(`{"arguments":{"name":"x"}}`)); err == nil {
		t.Fatal("execute against a down server unexpectedly succeeded")
	}

	// The server comes up. No restart, no /mcp retry: the very next call
	// reconnects and executes. On the unfixed code this call replays the
	// cached failure forever — that is the red this test guards.
	stopServe := reviveLateListener(t, addr, srv.Config.Handler)
	defer stopServe()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if out, err := tools[0].Execute(ctx, json.RawMessage(`{"arguments":{"name":"world"}}`)); err == nil {
			if !strings.Contains(out, "hello world") {
				t.Fatalf("tools/call result = %q, want it to contain %q", out, "hello world")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_, err := tools[0].Execute(ctx, json.RawMessage(`{"arguments":{"name":"world"}}`))
	t.Fatalf("call never succeeded after the server came up: last error = %v", err)
}
