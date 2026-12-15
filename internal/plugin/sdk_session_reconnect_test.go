package plugin

import (
	"context"
	"testing"
	"time"
)

// TestTransportFirstConnectFailureDoesNotScheduleReconnect pins the tl2246
// layering: a transport whose FIRST connect fails must not run its own
// auto-reconnect loop — start() closes the failed transport and only a fresh
// Host-side connect can publish tools, so the reconnect belongs to the lazy
// spawn layer (issue #123). A loop spinning on the discarded transport would
// be pure waste.
func TestTransportFirstConnectFailureDoesNotScheduleReconnect(t *testing.T) {
	transport, err := newSDKSessionTransport(context.Background(), Spec{
		Name: "dead-http", Type: "http", URL: "http://127.0.0.1:1/mcp",
	}, HostProfileCore)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.close()
	transport.reconnectDelays = []time.Duration{50 * time.Millisecond}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := transport.acquire(ctx); err == nil {
		t.Fatal("acquire against a dead endpoint unexpectedly succeeded")
	}

	transport.mu.Lock()
	defer transport.mu.Unlock()
	if transport.everConnected.Load() {
		t.Fatal("everConnected set despite a failed first connect")
	}
	if transport.autoReconnecting {
		t.Fatal("transport scheduled auto-reconnect for a first-connect failure; the lazy spawn owns that reconnect")
	}
}

// TestTransportRebuildFailureAfterConnectSchedulesReconnect drives the
// tl2246 sibling gap: after at least one successful connect, a FAILED rebuild
// (dispatch-time invalidate + rebuild, racing the end-of-stream watcher away)
// must schedule the auto-reconnect loop instead of leaving the transport
// silent.
func TestTransportRebuildFailureAfterConnectSchedulesReconnect(t *testing.T) {
	transport, err := newSDKSessionTransport(context.Background(), Spec{
		Name: "dead-http", Type: "http", URL: "http://127.0.0.1:1/mcp",
	}, HostProfileCore)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.close()
	transport.reconnectDelays = []time.Duration{50 * time.Millisecond, 50 * time.Millisecond}
	// Simulate a previously successful connect (the endpoint has since died).
	transport.everConnected.Store(true)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := transport.acquire(ctx); err == nil {
		t.Fatal("rebuild against a dead endpoint unexpectedly succeeded")
	}

	transport.mu.Lock()
	reconnecting := transport.autoReconnecting
	transport.mu.Unlock()
	if !reconnecting {
		t.Fatal("failed rebuild after a past connect did not schedule auto-reconnect")
	}
}
