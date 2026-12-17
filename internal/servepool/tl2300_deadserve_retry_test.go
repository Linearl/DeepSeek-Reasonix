package servepool

// tl2300: the "manifest state=running but the instance 502s" state split GC
// reported for the 03-方太快连 project. Mechanism (code audit on this branch):
//
//  1. A running serve dies out from under the pool (crash, external kill) —
//     the manager never notices: sweep only did idle reclamation, nothing
//     probed the process, so state=running + the stale port sat in memory
//     indefinitely while /manifest kept answering "running".
//  2. The next gateway proxy request dialed the dead port; the ReverseProxy
//     ErrorHandler answered 502 and finally invalidated the cache — so the
//     split was user-visible as exactly one 502, and a client that does not
//     retry (GC's session list) showed "conversation never loads".
//
// Two pinned fixes, each with its break-me-red probe:
//
//  A. sweep now probes running processes out-of-lock and converges dead ones
//     (stopLocked) — the split self-heals within one 30s tick instead of
//     living until the next request. TestSweepReapsDeadServeStateSplit.
//  B. the gateway ErrorHandler replays a dial-level failure once against a
//     synchronously respawned serve (GET/HEAD only — bodyless), so the
//     request that would have been the user-visible 502 pays the same
//     lazy-start wait every cold open already pays. Requests that never
//     reached an upstream are side-effect-free to replay. Concurrent and
//     bodyful requests keep the old self-heal-next-request behavior.
//     TestGatewayRetriesOnceAfterDeadServeDialFailure.
//
// Pre-fix red evidence: A fails on "state = running after sweep" (the split
// persists forever), B fails on "status = 502, want 200" (the exact GC
// report shape).

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// runHTTPServeHelperTL2300 mimics a serve that becomes ready immediately and
// answers every HTTP request with a fixed marker: proxied-to-live requests
// return 200 with the marker, while a dead port dials fail. Dispatched from
// TestMain's "serve" mode via REASONIX_SERVEPOOL_HELPER_HTTP.
func runHTTPServeHelperTL2300() {
	portFile := ""
	for i := 2; i+1 < len(os.Args); i++ {
		if os.Args[i] == "--port-file" {
			portFile = os.Args[i+1]
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(3)
	}
	if portFile != "" {
		_ = os.WriteFile(portFile, []byte(ln.Addr().String()), 0o600)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"helper":"tl2300","live":true}`)
	})
	_ = http.Serve(ln, mux)
}

// spawnHTTPHelper opens a project backed by the HTTP helper and returns the
// serve's pid, so tests can kill the process behind the pool's back (the
// crash shape: the manager keeps believing state=running).
func spawnHTTPHelper(t *testing.T, m *Manager, id string) int {
	t.Helper()
	if err := m.Open(id); err != nil {
		t.Fatalf("Open = %v, want the helper serve to become ready", err)
	}
	m.mu.Lock()
	pid := m.projects[id].cmd.Process.Pid
	m.mu.Unlock()
	return pid
}

// killAndWaitTermination kills the serve process behind the pool's back and
// blocks until the OS agrees it is dead, so the immediately-following probe
// (sweep's processAlive) sees a definitive verdict rather than racing the
// asynchronous teardown.
func killAndWaitTermination(t *testing.T, m *Manager, id string, pid int) {
	t.Helper()
	m.mu.Lock()
	proc := m.projects[id].cmd.Process
	m.mu.Unlock()
	if err := proc.Kill(); err != nil {
		t.Fatalf("Kill = %v, want the process to be killable", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("process still alive 5s after Kill; the test premise is broken")
}

// TestSweepReapsDeadServeStateSplit pins fix A: after the serve process dies
// behind the pool's back, the state split (manifest says running, port is
// dead) must converge to stopped on the next sweep, and the next Open must
// respawn cleanly. Pre-fix: sweep never probed liveness, so the split lived
// until some request happened to dial the dead port.
func TestSweepReapsDeadServeStateSplit(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_SERVEPOOL_HELPER_HTTP", "1")
	root := t.TempDir()
	m, err := NewManager(Config{
		ReasonixBin:  self,
		ProjectRoots: []string{root},
		SpawnTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	id := WorkspaceSlug(root)

	pid := spawnHTTPHelper(t, m, id)
	if state := m.Projects()[0].State; state != "running" {
		t.Fatalf("state = %s after a successful spawn, want running", state)
	}

	// The crash shape: the process dies, the pool does not know.
	killAndWaitTermination(t, m, id, pid)
	if state := m.Projects()[0].State; state != "running" {
		t.Fatalf("state = %s after the serve died behind the pool's back, want running (the tl2300 split premise)", state)
	}

	// One sweep must converge the split.
	m.sweep()
	ps := m.Projects()
	if ps[0].State != "stopped" {
		t.Fatalf("state = %s after sweep on a dead serve, want stopped (pre-fix: the split persists forever)", ps[0].State)
	}
	if port := m.Port(id); port != 0 {
		t.Fatalf("Port = %d after sweep on a dead serve, want 0", port)
	}

	// And the pool must serve the next client cleanly: a fresh spawn.
	if err := m.Open(id); err != nil {
		t.Fatalf("Open after sweep = %v, want a clean respawn", err)
	}
	if port := m.Port(id); port == 0 {
		t.Fatal("Port = 0 after respawn, want the new serve's port")
	}
}

// TestGatewayRetriesOnceAfterDeadServeDialFailure pins fix B at the gateway
// surface — the exact GC report: a proxied GET that dials a dead port must
// come back as a lazy-start wait plus the live answer (200 with the helper
// marker), not a 502. Pre-fix: the same GET answered 502 and only the NEXT
// request self-healed, which is what GC's session list rendered as
// "conversation never loads".
func TestGatewayRetriesOnceAfterDeadServeDialFailure(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_SERVEPOOL_HELPER_HTTP", "1")
	root := t.TempDir()
	m, err := NewManager(Config{
		ReasonixBin:  self,
		ProjectRoots: []string{root},
		SpawnTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()
	id := WorkspaceSlug(root)

	pid := spawnHTTPHelper(t, m, id)

	// Sanity: the live serve answers through the gateway.
	resp, err := http.Get(ts.URL + "/p/" + id + "/sessions?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"live":true`) {
		t.Fatalf("live GET = %d %q, want 200 with the helper marker", resp.StatusCode, body)
	}

	// The crash shape: the serve dies behind the pool's back.
	killAndWaitTermination(t, m, id, pid)

	// The request that used to be the user-visible 502: dial the dead port,
	// invalidate, respawn synchronously, replay once → 200.
	start := time.Now()
	resp, err = http.Get(ts.URL + "/p/" + id + "/sessions?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post-crash GET = %d %q, want 200 via the one-shot respawn retry (pre-fix: 502, the exact GC report)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"live":true`) {
		t.Fatalf("post-crash GET body = %q, want the respawned helper's marker (not an error body)", body)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("post-crash GET took %s, want it bounded by the respawn wait", elapsed.Round(time.Millisecond))
	}
}
