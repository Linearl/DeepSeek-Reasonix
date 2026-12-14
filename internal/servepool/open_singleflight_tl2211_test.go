package servepool

// tl2211: concurrent Opens of one stopped project must join the leader's
// spawn (channel-close singleflight, Manager.inflight) instead of returning
// instantly on state "starting" — the hole that made the gateway answer 503
// "project serve not ready" within the whole cold-spawn window (measured
// 27.9s) while the serve itself came up fine. Both tests here are the
// break-me-red twins of the fix: under the pre-fix code the followers return
// before the spawn finishes, so the success test fails on elapsed+Port and
// the failure test fails on the nil errors.

import (
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// runSlowReadyServeHelperTL2211 mimics a serve with a real cold-start delay:
// it sleeps SLOW_READY_MS first, then binds and writes the port file like the
// TL1867 ready helper, and stays alive until the pool kills it. The delay is
// what gives the concurrency tests a starting window wide enough for the
// followers to land inside it. Dispatched from TestMain's "serve" mode via
// REASONIX_SERVEPOOL_HELPER_SLOW_READY_MS (inherited env, so tests just
// t.Setenv it).
func runSlowReadyServeHelperTL2211(delayEnv string) {
	ms, _ := strconv.Atoi(delayEnv)
	if ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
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
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
	}
}

// waitForOpenInflight blocks until a leader's Open has registered its flight
// for id — proof the leader is inside spawn and every later caller must join.
// Construction failure is t.Fatal: a skipped guard is an untested guard.
func waitForOpenInflight(t *testing.T, m *Manager, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		_, ok := m.inflight[id]
		m.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no inflight Open registered within 3s — leader never entered spawn")
}

// openConcurrently fans out n Open calls once waitForOpenInflight has seen
// the leader's flight, and returns their errors after all have returned.
func openConcurrently(t *testing.T, m *Manager, id string, n int) []error {
	t.Helper()
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = m.Open(id)
		}(i)
	}
	wg.Wait()
	return errs
}

// TestOpenSingleflightSharesSpawnResult pins the success half of tl2211:
// every concurrent caller comes back only AFTER the leader's spawn finished
// and shares the nil result, so the gateway can proxy immediately (Port>0)
// instead of answering 503 inside the starting window.
func TestOpenSingleflightSharesSpawnResult(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_SERVEPOOL_HELPER_SLOW_READY_MS", "400")
	root := t.TempDir()
	id := WorkspaceSlug(root)
	m, err := NewManager(Config{
		ReasonixBin:  self, // slow-ready helper mode: port file appears ~400ms in
		ProjectRoots: []string{root},
		SpawnTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	leaderErr := make(chan error, 1)
	go func() { leaderErr <- m.Open(id) }()
	waitForOpenInflight(t, m, id)

	start := time.Now()
	const followers = 4
	errs := openConcurrently(t, m, id, followers)
	elapsed := time.Since(start)

	if err := <-leaderErr; err != nil {
		t.Fatalf("leader Open = %v, want nil", err)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("follower %d Open = %v, want shared nil", i, err)
		}
	}
	// Break-me-red: pre-fix followers returned instantly on "starting", so
	// this elapsed check fails first, then the Port check below fails too.
	if elapsed < 400*time.Millisecond {
		t.Fatalf("followers returned after %s, want blocked until the leader's spawn finished (~400ms) — singleflight join missing", elapsed.Round(time.Millisecond))
	}
	if port := m.Port(id); port == 0 {
		t.Fatal("Port = 0 after all Opens returned, want the running serve's port (pre-fix: this is exactly the gateway 503 hole)")
	}
	m.mu.Lock()
	left := len(m.inflight)
	m.mu.Unlock()
	if left != 0 {
		t.Fatalf("inflight holds %d entries after spawn completed, want 0 (886号 leak-family guard)", left)
	}
}

// TestOpenSingleflightSharesSpawnError pins the failure half: callers that
// join a doomed spawn all receive the leader's exact error — not an instant
// nil that the gateway would turn into the misleading "project serve not
// ready" while the real failure was a spawn timeout.
func TestOpenSingleflightSharesSpawnError(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	id := WorkspaceSlug(root)
	m, err := NewManager(Config{
		ReasonixBin:  self, // default helper: prints a marker, never writes the port file
		ProjectRoots: []string{root},
		SpawnTimeout: 600 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	leaderErr := make(chan error, 1)
	go func() { leaderErr <- m.Open(id) }()
	waitForOpenInflight(t, m, id)

	const followers = 4
	errs := openConcurrently(t, m, id, followers)

	leaderE := <-leaderErr
	if leaderE == nil {
		t.Fatal("leader Open = nil, want spawn timeout error")
	}
	want := leaderE.Error()
	for i, err := range errs {
		if err == nil {
			t.Fatalf("follower %d Open = nil, want the leader's shared spawn error", i)
		}
		if err.Error() != want {
			t.Fatalf("follower %d error = %q, want the leader's exact error %q", i, err.Error(), want)
		}
	}
	// One failed attempt stays "stopped" (not degraded), so the next Open
	// still retries — shared errors must not change the failure accounting.
	m.mu.Lock()
	st := m.projects[id].state
	left := len(m.inflight)
	m.mu.Unlock()
	if st != "stopped" {
		t.Fatalf("state after shared failure = %q, want stopped (failures=1, degraded needs 3)", st)
	}
	if left != 0 {
		t.Fatalf("inflight holds %d entries after failed spawn, want 0 (886号 leak-family guard)", left)
	}
}
