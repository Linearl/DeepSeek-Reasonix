package remote

// tl2188r2: R1's stale-session heal mechanically worked (predicate fired,
// poke tore down, redial succeeded) yet the user still saw "connection lost:
// EOF" error cards after install. Desktop.log (18:27-19:07) pinned three
// forms R1 did not cover:
//
//   Form B — the poke-driven redial rides out the supervisor's exponential
//   backoff (attempt 5-8 -> 15-60s full-jitter ceilings, client.go supervise
//   sleepBackoff), which exceeds WithSFTP's 10s bounded wait, so every heal
//   expired into a user-visible error (4 cards, stale-detect -> op-fail
//   exactly 10.000s apart).
//
//   Form A — the NAS kills even fresh SFTP sessions (322ms / 685ms after
//   restore), so R1's single retry landed on an already-dead generation
//   (2 cards).
//
//   Form C — the initial dial died with handshake EOF 45ms in and the
//   supervisor stopped, needing a manual reconnect (18:27:15).
//
// These tests inject each form against the in-process server and pin the R2
// supervisor behavior: pokes redial immediately, healthy sessions reset the
// backoff attempt counter, transient initial-dial failures retry before
// stopping.

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/netclient"
	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// TestStalePokeRedialSkipsBackoff is the Form B red: with the R1 pacing the
// poke-driven redial waits a full-jitter slice of the backoff ceiling before
// dialing, so a 500ms WithSFTP window expires and the stale error surfaces.
// tl2188r2 redials poked generations immediately — the op heals inside the
// window regardless of how large the ceiling is (here: one hour, so a
// backoff-driven redial can never win).
func TestStalePokeRedialSkipsBackoff(t *testing.T) {
	buf := captureSlog(t)
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	host, err := ResolveHost(nil, "heal@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:      host,
		HostKeys:  managedOnlyPolicy(t, true),
		Auth:      AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		Keepalive: KeepalivePolicy{Interval: time.Hour},
		// An hour-long backoff ceiling: with the R1 pacing the poked redial
		// draws a full-jitter wait from [0, 1h] and the 500ms window below
		// always expires first (the jitter floor is 0, so the R1 failure mode
		// is probabilistic-but-overwhelming; under tl2188r2 the wait does not
		// exist and this test is deterministic).
		Backoff: BackoffPolicy{Initial: time.Hour, Max: time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.staleRetryWindow = 500 * time.Millisecond
	// tl2188r4: this test verifies the R2 contract (poke-driven redial skips
	// backoff). Disable the crash-loop floor threshold so the floor does not
	// interfere — the test's session dies quickly (real clock, no advance),
	// which would otherwise trigger the floor and exceed the 500ms window.
	c.pokeCrashLoopThresholdOverride = 1 // 1ns: never a crash-loop in this test
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	// Materialize the shared handle, then inject the stale-session state.
	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("healthy listing failed: %v", err)
	}
	srv.KillSFTPSessions()
	poisoned, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP after subsystem kill: %v", ferr)
	}
	poisonUntilConnLost(t, poisoned)

	start := time.Now()
	err = c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	})
	if err != nil {
		t.Fatalf("WithSFTP did not heal within the window (backoff stalled the redial): %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("heal took %v — the poke redial is riding out backoff", elapsed)
	}

	logs := buf.String()
	for _, want := range []string{"stale sftp detected", "reconnecting", "connection restored", "recovered after reconnect"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log missing %q in:\n%s", want, logs)
		}
	}
}

// TestHealthySessionResetsReconnectAttempt pins the attempt-counter reset: a
// session that lived longer than healthySessionMin proves the path works, so
// the next transport-level drop restarts the backoff ladder at attempt 1
// instead of inheriting the whole day's failure history. The second
// reconnect here reports attempt=1; the pre-R2 counter (monotonic for the
// Client's lifetime) would report 2.
func TestHealthySessionResetsReconnectAttempt(t *testing.T) {
	clock := newFakeClock()
	srv := sshtest.Start(t, sshtest.Options{Password: "x"})

	host, err := ResolveHost(nil, "reset@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:      host,
		HostKeys:  managedOnlyPolicy(t, true),
		Auth:      AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		Keepalive: KeepalivePolicy{Interval: -1}, // disabled: Wait/poke drive watch
		Backoff:   BackoffPolicy{Initial: 10 * time.Millisecond, Max: 50 * time.Millisecond},
		Clock:     clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	c.healthySessionMinOverride = time.Minute

	type ev struct {
		status  Status
		attempt int
	}
	events := make(chan ev, 32)
	c.Subscribe(func(se StatusEvent) {
		select {
		case events <- ev{se.Status, se.Attempt}:
		default:
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	waitReconnecting := func() int {
		t.Helper()
		for {
			select {
			case e := <-events:
				if e.status == StatusReconnecting {
					return e.attempt
				}
			case <-time.After(5 * time.Second):
				t.Fatal("never observed Reconnecting")
			}
		}
	}
	waitStatus := func(want Status) {
		t.Helper()
		for {
			select {
			case e := <-events:
				if e.status == want {
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("never observed %v", want)
			}
		}
	}

	// Generation 1 lived healthily past the reset threshold, then dropped.
	clock.advance(2 * time.Minute)
	srv.DropConnections()
	waitForWaiters(t, clock, 1) // backoff sleeper registered
	clock.advance(5 * time.Second)
	if got := waitReconnecting(); got != 1 {
		t.Fatalf("first reconnect attempt = %d, want 1", got)
	}
	waitStatus(StatusConnected)

	// Generation 2 also lived past the threshold: the counter must reset
	// again (pre-R2 it would inherit attempt=1 and report 2).
	clock.advance(2 * time.Minute)
	srv.DropConnections()
	waitForWaiters(t, clock, 1)
	clock.advance(5 * time.Second)
	if got := waitReconnecting(); got != 1 {
		t.Fatalf("second reconnect attempt = %d, want 1 (healthy session must reset the counter)", got)
	}
	waitStatus(StatusConnected)
}

// eofConn answers the SSH client's version write and then EOFs the read, so
// the handshake dies with exactly the production shape ("ssh: handshake
// failed: EOF", 18:27:15 desktop.log).
type eofConn struct{ net.Conn }

func (c eofConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c eofConn) Write(b []byte) (int, error) {
	return len(b), nil
}

// TestInitialDialTransientRetriesBeforeStop is the Form C red: the R1
// supervisor stopped on the first transient initial-dial failure and the user
// had to reconnect manually. tl2188r2 retries the transient handshake EOF
// before stopping, so a NAS-side blip recovers without user action.
func TestInitialDialTransientRetriesBeforeStop(t *testing.T) {
	buf := captureSlog(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x"})

	var dials atomic.Int64
	dialer := netclient.DialerFunc(func(ctx context.Context, network, addr string) (net.Conn, error) {
		if dials.Add(1) <= 2 {
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return eofConn{c1}, nil
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	})

	host, err := ResolveHost(nil, "dial@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:      host,
		HostKeys:  managedOnlyPolicy(t, true),
		Auth:      AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		Dialer:    dialer,
		Keepalive: KeepalivePolicy{Interval: time.Hour},
		Backoff:   BackoffPolicy{Initial: 5 * time.Millisecond, Max: 20 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start after transient handshake EOFs: %v", err)
	}
	defer c.Close()
	if got := dials.Load(); got != 3 {
		t.Fatalf("dial count = %d, want 3 (two transient retries then success)", got)
	}

	logs := buf.String()
	for _, want := range []string{"initial dial failed, retrying (transient)", "connection restored"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log missing %q in:\n%s", want, logs)
		}
	}
}

// TestHealthySessionResetOnlyAfterThreshold guards the other side of the
// reset: sessions that die young must NOT reset the counter, or a flapping
// server would keep the backoff at its floor forever.
func TestHealthySessionResetOnlyAfterThreshold(t *testing.T) {
	clock := newFakeClock()
	srv := sshtest.Start(t, sshtest.Options{Password: "x"})

	host, err := ResolveHost(nil, "young@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:      host,
		HostKeys:  managedOnlyPolicy(t, true),
		Auth:      AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		Keepalive: KeepalivePolicy{Interval: -1},
		Backoff:   BackoffPolicy{Initial: 10 * time.Millisecond, Max: 50 * time.Millisecond},
		Clock:     clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	c.healthySessionMinOverride = time.Minute

	var mu sync.Mutex
	var attempts []int
	c.Subscribe(func(se StatusEvent) {
		if se.Status == StatusReconnecting {
			mu.Lock()
			attempts = append(attempts, se.Attempt)
			mu.Unlock()
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	// Session died YOUNG (below the threshold): counter keeps growing.
	srv.DropConnections()
	waitForWaiters(t, clock, 1)
	clock.advance(5 * time.Second)
	waitForAttempt(t, &mu, &attempts, 1, 1)
	waitForStatusEvent(t, c, StatusConnected)

	srv.DropConnections()
	waitForWaiters(t, clock, 1)
	clock.advance(5 * time.Second)
	waitForAttempt(t, &mu, &attempts, 2, 2)
}

func waitForAttempt(t *testing.T, mu *sync.Mutex, attempts *[]int, index, want int) {
	t.Helper()
	for range 200 {
		mu.Lock()
		n := len(*attempts)
		mu.Unlock()
		if n > index {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*attempts) < index {
		t.Fatalf("only %d reconnect attempts observed, want at least %d", len(*attempts), index)
	}
	if got := (*attempts)[index-1]; got != want {
		t.Fatalf("reconnect attempt #%d = %d, want %d", index, got, want)
	}
}

func waitForStatusEvent(t *testing.T, c *Client, want Status) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c.Status().Status == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("status never reached %v (last=%v)", want, c.Status().Status)
}

// listUntilConnLost returns once the listing reports the connection-lost
// family (the client-side recv loop notices a server-side channel close
// asynchronously); it hands back the last listing error otherwise.
func listUntilConnLost(ctx context.Context, fs *sftpfs.FS) error {
	var last error
	for range 200 {
		_, err := fs.List(ctx, ".")
		if sftpfs.IsConnLost(err) {
			return err
		}
		last = err
		time.Sleep(5 * time.Millisecond)
	}
	return last
}

// TestListHonorsContextCancellation pins the tl2188r2 listing cancellation
// surface: List runs through pkg/sftp's context-aware ReadDir behind the
// ctx-honoring run wrapper, so a canceled navigation aborts the transfer
// instead of riding it out. WithSFTP's own ctx guard sits upstream of this
// (it returns before fetching the handle), so the raw handle is used here.
func TestListHonorsContextCancellation(t *testing.T) {
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	fs, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP: %v", ferr)
	}
	canceled, ccancel := context.WithCancel(context.Background())
	ccancel()
	start := time.Now()
	if _, err := fs.List(canceled, "."); !errors.Is(err, context.Canceled) {
		t.Fatalf("List with canceled ctx: err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("canceled List took %v — ctx is not honored", elapsed)
	}
}

// TestWithSFTPProbeHealsBeforeFirstAttempt pins the pre-reuse liveness probe
// (tl2188r2, 复用前探针): a poisoned shared handle is detected by the probe,
// so the user op runs exactly ONCE — against the healed handle. RED property:
// removing the probe makes fn run against the poisoned handle first (run
// count 2), which is the "user op fails first, heals on retry" R1 shape this
// probe exists to eliminate.
func TestWithSFTPProbeHealsBeforeFirstAttempt(t *testing.T) {
	buf := captureSlog(t)
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("healthy listing failed: %v", err)
	}

	srv.KillSFTPSessions()
	poisoned, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP after subsystem kill: %v", ferr)
	}
	poisonUntilConnLost(t, poisoned)

	runs := 0
	var entries []sftpfs.Entry
	err = c.WithSFTP(ctx, func(fsys *sftpfs.FS) (err error) {
		runs++
		entries, err = fsys.List(ctx, ".")
		return err
	})
	if err != nil {
		t.Fatalf("WithSFTP did not heal: %v", err)
	}
	if runs != 1 {
		t.Fatalf("op ran %d times, want 1 — the probe must catch the poisoned handle before the op fails (red: without the probe the first run fails and heals on retry)", runs)
	}
	if len(entries) == 0 {
		t.Fatal("healed listing came back empty")
	}
	logs := buf.String()
	for _, want := range []string{"stale sftp detected", "connection restored", "recovered after reconnect"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log missing %q in:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "retry failed after reconnect") {
		t.Fatalf("probe-detected stale must not produce a failed op attempt:\n%s", logs)
	}
}

// TestWithSFTPHealsAcrossConsecutiveFreshConnDeaths is the Form A red: the
// NAS (18:27:45 desktop.log) kills even freshly restored sessions, so the R1
// single retry landed on an already-dead generation and surfaced the error.
// tl2188r2 heals across two consecutive fresh-connection deaths inside the
// same bounded window. RED property: with R1's retry-once, the second death
// exhausts the heal and the error surfaces to the caller.
func TestWithSFTPHealsAcrossConsecutiveFreshConnDeaths(t *testing.T) {
	buf := captureSlog(t)
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("healthy listing failed: %v", err)
	}

	// The op kills the current session before listing, for its first two
	// runs — modeling the NAS killing freshly established sessions; the
	// third run rides a session nobody killed.
	var kills atomic.Int64
	runs := 0
	err = c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		runs++
		if kills.Add(1) <= 2 {
			srv.KillSFTPSessions()
			return listUntilConnLost(ctx, fsys)
		}
		_, lerr := fsys.List(ctx, ".")
		return lerr
	})
	if err != nil {
		t.Fatalf("WithSFTP did not ride out consecutive fresh-connection deaths: %v", err)
	}
	if runs != 3 {
		t.Fatalf("op ran %d times, want 3 (initial + two heal rounds)", runs)
	}
	logs := buf.String()
	for _, want := range []string{"stale sftp detected", "reconnecting", "connection restored", "recovered after reconnect"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log missing %q in:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "retry failed after reconnect") {
		t.Fatalf("multi-round heal must not surface a failed retry:\n%s", logs)
	}
}
