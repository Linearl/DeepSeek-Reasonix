package remote

// tl2188r5 S1b/S2 client-level pins:
//   - DirPage registry lifecycle: paged delivery through the supervised
//     client, completion retires the pager, reconnect clears the registry
//     (fresh listing on the new transport — the S1 策略面 behavior);
//   - the S2 exponential poke ladder (first fast death = R4 floor, then 2×,
//     4× … capped — 135-round storm dial-side pacing);
//   - the S2 stale breaker: three consecutive heal-exhausted ops open it,
//     further ops fail fast WITHOUT calling the op body (the storm's fuel
//     line), cooldown lapse re-arms, success closes.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// seedPagerRootFourFiles gives a deterministic sorted listing: a1..b2 first
// page (max=2), c3..d4 second.
func seedPagerRootFourFiles(t *testing.T) string {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	for _, name := range []string{"a1.txt", "b2.txt", "c3.txt", "d4.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestClientDirPageRegistryLifecycle pins the S1b registry behavior: pages
// advance through the persistent handle, completion retires the pager, and a
// heal-driven reconnect (installConn) clears the registry so the next DirPage
// restarts from page 1 on the fresh transport. Red property: a registry that
// survives reconnect would continue the OLD handle (dead) or skip pages.
func TestClientDirPageRegistryLifecycle(t *testing.T) {
	buf := captureSlog(t)
	root := seedPagerRootFourFiles(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Keepalive out of the picture: the poke drives the reconnect these
	// assertions rely on.
	c.healthySessionMinOverride = time.Nanosecond
	c.pokeCrashLoopThresholdOverride = time.Nanosecond

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	page1, done, err := c.DirPage(ctx, ".", 2)
	if err != nil || done {
		t.Fatalf("page 1: entries=%v done=%v err=%v", namesOf(page1), done, err)
	}
	if names := namesOf(page1); len(names) != 2 || names[0] != "a1.txt" || names[1] != "b2.txt" {
		t.Fatalf("page 1 = %v, want [a1.txt b2.txt]", names)
	}
	c.mu.Lock()
	live := len(c.pagers)
	c.mu.Unlock()
	if live != 1 {
		t.Fatalf("live pagers after page 1 = %d, want 1", live)
	}

	page2, done, err := c.DirPage(ctx, ".", 2)
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	// Protocol truth: page 2 drained the buffered remainder but the EOF
	// status has not been seen — done must NOT be guessed, so page 2 reports
	// done=false and the caller's NEXT call pays the EOF probe (empty page +
	// done). The frontend's 加载更多 row handles this as one extra click.
	if done {
		t.Fatal("page 2 must not claim completion before the EOF status (done must not be guessed)")
	}
	if names := namesOf(page2); len(names) != 2 || names[0] != "c3.txt" || names[1] != "d4.txt" {
		t.Fatalf("page 2 = %v, want [c3.txt d4.txt]", names)
	}
	page3, done, err := c.DirPage(ctx, ".", 2)
	if err != nil {
		t.Fatalf("page 3 (EOF probe): %v", err)
	}
	if !done || len(page3) != 0 {
		t.Fatalf("page 3 = (%d entries, done=%v), want the empty EOF page", len(page3), done)
	}
	c.mu.Lock()
	live = len(c.pagers)
	c.mu.Unlock()
	if live != 0 {
		t.Fatalf("live pagers after completion = %d, want 0 (completed listing must retire its pager)", live)
	}

	// Reconnect clears the registry: poison + heal (the standard tl2188
	// injection), then a fresh listing starts from page 1 again. Materialize
	// the SHARED handle first — c.SFTP() lazily creates a fresh (healthy)
	// session, so killing before materializing would poison nothing.
	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("shared handle materialization failed: %v", err)
	}
	srv.KillSFTPSessions()
	poisoned, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP after subsystem kill: %v", ferr)
	}
	poisonUntilConnLost(t, poisoned)
	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("heal failed: %v", err)
	}
	if logs := buf.String(); !strings.Contains(logs, "connection restored") {
		t.Fatalf("reconnect did not happen:\n%s", logs)
	}

	page1again, done, err := c.DirPage(ctx, ".", 2)
	if err != nil || done {
		t.Fatalf("page 1 after reconnect: done=%v err=%v", done, err)
	}
	if names := namesOf(page1again); len(names) != 2 || names[0] != "a1.txt" || names[1] != "b2.txt" {
		t.Fatalf("post-reconnect page 1 = %v, want a fresh [a1.txt b2.txt] (registry must clear on reconnect)", names)
	}
}

func namesOf(entries []sftpfs.Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

// TestPokeBackoffLadder pins the S2 dial-side pacing math: the FIRST fast
// death waits exactly the R4 floor (contract unchanged), consecutive ones
// double, the cap bounds the ladder. Red property: a constant-floor
// regression makes death 3 wait 500ms instead of 2s and goes red.
func TestPokeBackoffLadder(t *testing.T) {
	host, err := ResolveHost(nil, "ladder@example.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{Host: host, HostKeys: &HostKeyPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	// Defaults: floor 500ms, cap 8s.
	want := map[int]time.Duration{
		1: 500 * time.Millisecond,
		2: time.Second,
		3: 2 * time.Second,
		4: 4 * time.Second,
		5: 8 * time.Second,
		6: 8 * time.Second, // capped
		0: 500 * time.Millisecond,
	}
	for death, d := range want {
		if got := c.pokeBackoffDelayFor(death); got != d {
			t.Fatalf("pokeBackoffDelayFor(%d) = %v, want %v", death, got, d)
		}
	}
	// Overrides scale the ladder and cap it (test acceleration shape).
	c.pokeCrashLoopFloorOverride = 10 * time.Millisecond
	c.pokeBackoffCapOverride = 33 * time.Millisecond
	if got := c.pokeBackoffDelayFor(1); got != 10*time.Millisecond {
		t.Fatalf("override floor: delay(1) = %v, want 10ms", got)
	}
	if got := c.pokeBackoffDelayFor(2); got != 20*time.Millisecond {
		t.Fatalf("override floor: delay(2) = %v, want 20ms", got)
	}
	if got := c.pokeBackoffDelayFor(3); got != 33*time.Millisecond {
		t.Fatalf("override cap: delay(3) = %v, want 33ms (40ms capped)", got)
	}
	if got := c.pokeBackoffDelayFor(9); got != 33*time.Millisecond {
		t.Fatalf("override cap: delay(9) = %v, want 33ms", got)
	}
}

// TestPokeFastDeathsReset pins the consecutive counter semantics: only a
// session that lived past the crash-loop threshold (or healthySessionMin)
// breaks the streak.
func TestPokeFastDeathsReset(t *testing.T) {
	host, err := ResolveHost(nil, "streak@example.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{Host: host, HostKeys: &HostKeyPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		c.bumpPokeFastDeaths()
	}
	c.resetPokeFastDeaths()
	if got := c.bumpPokeFastDeaths(); got != 1 {
		t.Fatalf("after reset, streak = %d, want 1", got)
	}
}

// TestStaleBreakerFailFast pins the S2 op-side storm breaker (破坏即红):
// threshold consecutive exhausted heals open the breaker; while open,
// WithSFTP fails fast with ErrStaleBreakerOpen and NEVER CALLS the op body —
// that is the mechanical end of the 135-round reconnect storm (ops stopped
// driving pokes). Red property: removing the entry check runs the op body
// and the sentinel disappears — both assertions go red.
func TestStaleBreakerFailFast(t *testing.T) {
	host, err := ResolveHost(nil, "breaker@example.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{Host: host, HostKeys: &HostKeyPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	c.staleBreakerThresholdOverride = 3
	c.staleBreakerCooldownOverride = 200 * time.Millisecond
	// The post-cooldown call has no server: keep the heal cycle from riding
	// out the full production window waiting for a supervisor that will
	// never publish connected.
	c.staleRetryWindow = 10 * time.Millisecond

	for range 3 {
		c.recordStaleFailure()
	}
	if open, _ := c.staleBreakerRemaining(); !open {
		t.Fatal("breaker not open after 3 consecutive stale failures")
	}

	var calls atomic.Int64
	err = c.WithSFTP(context.Background(), func(*sftpfs.FS) error {
		calls.Add(1)
		return nil
	})
	if !errors.Is(err, ErrStaleBreakerOpen) {
		t.Fatalf("WithSFTP while breaker open = %v, want ErrStaleBreakerOpen", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("op body ran %d times while breaker open, want 0 (the op must fail fast, not re-fuel the storm)", got)
	}

	// Cooldown lapse re-arms: the next call proceeds (no server → the
	// not-connected error, NOT the breaker sentinel).
	time.Sleep(250 * time.Millisecond)
	if open, _ := c.staleBreakerRemaining(); open {
		t.Fatal("breaker still open after cooldown")
	}
	err = c.WithSFTP(context.Background(), func(*sftpfs.FS) error {
		calls.Add(1)
		return nil
	})
	if errors.Is(err, ErrStaleBreakerOpen) {
		t.Fatalf("WithSFTP after cooldown returned the breaker sentinel: %v (half-open must re-arm)", err)
	}

	// Success closes the breaker and clears the streak even while open.
	for range 3 {
		c.recordStaleFailure()
	}
	c.recordStaleSuccess()
	if open, _ := c.staleBreakerRemaining(); open {
		t.Fatal("breaker open after a successful op (success must close it)")
	}
}

// TestStaleBreakerOpensFromRealExhaustedHeals pins the full NAS-killer
// integration shape: every op kills its fresh session mid-body (the 18:27:45
// form — reconnect succeeds, then the fresh session dies again), so each
// WithSFTP exhausts its full heal budget on a conn-lost error. Three
// consecutive such ops must open the breaker (log pin), and the fourth op
// fails fast without running. Red property: without the breaker counting
// heal exhaustions, the fourth op runs its body and no "stale breaker open"
// line exists.
func TestStaleBreakerOpensFromRealExhaustedHeals(t *testing.T) {
	buf := captureSlog(t)
	root := seedPagerRootFourFiles(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.staleRetryWindow = 500 * time.Millisecond
	c.staleBreakerThresholdOverride = 3
	c.staleBreakerCooldownOverride = 5 * time.Second
	// Disable the S2 poke ladder for this test: sessions here die within
	// milliseconds (killed in the op body), so the ladder would stretch the
	// supervisor's redial past the heal window and ops would surface
	// ErrNotConnected instead of exhausting heals on conn-lost. The ladder
	// has its own pin (TestPokeBackoffLadder); this test isolates the breaker.
	c.pokeCrashLoopFloorOverride = time.Millisecond
	c.pokeBackoffCapOverride = time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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

	// Every run kills the session before listing — modeling the NAS that
	// kills freshly established sessions (the R2 Form A shape, but never
	// recovering: every heal round dies too).
	killer := func(fsys *sftpfs.FS) error {
		srv.KillSFTPSessions()
		return listUntilConnLost(ctx, fsys)
	}
	for i := range 3 {
		err := c.WithSFTP(ctx, killer)
		if err == nil {
			t.Fatalf("op %d unexpectedly succeeded (kill-everything server must exhaust the heal)", i+1)
		}
		if !sftpfs.IsConnLost(err) {
			t.Fatalf("op %d error = %v, want the connection-lost family", i+1, err)
		}
	}
	if logs := buf.String(); !strings.Contains(logs, "stale breaker open") {
		t.Fatalf("breaker did not open after 3 consecutive exhausted heals:\n%s", logs)
	}

	var calls atomic.Int64
	err = c.WithSFTP(ctx, func(*sftpfs.FS) error {
		calls.Add(1)
		return nil
	})
	if !errors.Is(err, ErrStaleBreakerOpen) {
		t.Fatalf("op after breaker open = %v, want ErrStaleBreakerOpen", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("op body ran %d times after breaker opened, want 0", got)
	}
}
