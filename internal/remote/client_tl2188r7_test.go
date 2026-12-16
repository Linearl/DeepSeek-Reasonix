package remote

// tl2188r7 client-level pins — the pager rides the WithSFTP liveness/heal
// mouth.
//
// 定谳更正 (20261215, 用户质疑复核): the tl2188r6 "per-path killer server"
// verdict was DISPROVEN — WinSCP over 2222/SFTP lists the same paths
// cleanly, a Go probe (rx's own DirPager implementation) succeeds 24/24 on
// all four "poison" directories, and paramiko is stable. UGREEN's
// sftp-server has no such bug. The production shape behind the original
// verdict (desktop.log.3:2925, 08:12:27, op=list_dir_page elapsed_ms=134,
// "connection lost: read header: EOF", the ONLY remote event in the whole
// window — zero connection-level lines) is a STALE CONNECTION handed to the
// pager: R5's pagerFor opened the subsystem channel on the raw cached
// c.ssh, bypassing the WithSFTP probe/heal that R1-R2 built for exactly
// this failure mode.
//
// The pins carry the fix:
//   - a stale connection (transport dead / sessions killed while the
//     supervisor still reports Connected) is detected BEFORE the pager
//     channel opens: DirPage heals through the WithSFTP cycle (same probe →
//     serial heal → bounded budget → S2 breaker — no second mechanism) and
//     the listing succeeds;
//   - a pager channel killed on the FIRST touch (nothing delivered) runs
//     the heal cycle and a BOUNDED paced rebuild budget (tl2188r8: initial
//     + immediate retry + 2 paced rebuilds = 4) — a healthy shared session
//     short-circuits to no reconnect, so a server-side channel kill never
//     fuels a reconnect storm;
//   - a fresh connection pays exactly one probe round trip at pager
//     creation; paging an already-live pager costs no extra round trips;
//   - no killer-directory verdict/cooldown anywhere: a path that fails is
//     reported as the raw connection-lost family error (retryable),
//     never sentenced to a 30s refusal.
//
// 破坏即红 (red proof in the delivery report): drop the probe/heal from
// pagerFor and pin 1 fails with the raw EOF the user saw; drop the
// first-touch heal and pin 2 stops retrying; drop the probe entirely and
// pin 3 sees zero REALPATH traffic.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// seedPagerRoot lays out: killer/ (2 files), normal/ (2 files), a.txt,
// b.txt. The "killer" layout stays because pin 2 injects the channel-kill
// fault through sshtest (kept as test infrastructure after the R6 verdict
// retraction); the other pins only use "normal" and ".".
func seedPagerRoot(t *testing.T) string {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	for _, dir := range []string{"killer", "normal"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"x1.txt", "x2.txt"} {
			if err := os.WriteFile(filepath.Join(root, dir, name), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// opCounters counts REALPATH / OPENDIR / INIT / READDIR requests seen by the
// server (SFTP packet type bytes: INIT=1, OPENDIR=11, READDIR=12,
// REALPATH=16).
type opCounters struct {
	mu                              sync.Mutex
	realPath, openDir, initReq, rdn int
}

func (o *opCounters) onPacket(typ byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch typ {
	case 16:
		o.realPath++
	case 11:
		o.openDir++
	case 1:
		o.initReq++
	case 12:
		o.rdn++
	}
}

func (o *opCounters) snapshot() (realPath, openDir, initReq, rdn int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.realPath, o.openDir, o.initReq, o.rdn
}

// statusRecorder collects supervisor status transitions (the reconnect
// counting).
type statusRecorder struct {
	mu   sync.Mutex
	seen []Status
}

func (s *statusRecorder) onEvent(ev StatusEvent) {
	s.mu.Lock()
	s.seen = append(s.seen, ev.Status)
	s.mu.Unlock()
}

func (s *statusRecorder) count(st Status) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, got := range s.seen {
		if got == st {
			n++
		}
	}
	return n
}

// startPagerClient brings up a supervised client against srv with the
// packet counters and status recorder wired.
func startPagerClient(t *testing.T, srv *sshtest.Server) (*Client, *opCounters, *statusRecorder) {
	t.Helper()
	counters := &opCounters{}
	srv.SetOnSFTPRequest(counters.onPacket)
	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := &statusRecorder{}
	cancel := c.Subscribe(rec.onEvent)
	t.Cleanup(cancel)
	ctx, cancelCtx := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancelCtx)
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, counters, rec
}

// TestClientDirPageStaleConnectionHealsOnceNoStorm is the main 破坏即红 pin
// for tl2188r7. Injection: the server drops the TCP connection (the NAS
// sshd was restarted; the client's cached c.ssh is dead but the supervisor
// may not have noticed yet). Red properties:
//   - without the creation-time probe/heal, DirPage hands the stale
//     transport to NewDirPager and returns the production shape
//     ("connection lost: read header: EOF" at ~134ms) to the user;
//   - with it, the listing succeeds on the healed connection;
//   - the recovery is ONE heal → ONE reconnect (no storm: exactly one new
//     connection, one Reconnecting transition, final status Connected).
func TestClientDirPageStaleConnectionHealsOnceNoStorm(t *testing.T) {
	_ = captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})
	c, counters, rec := startPagerClient(t, srv)
	ctx := context.Background()

	// Prime: one full listing through the pager proves the connection and
	// the shared handle are live before the fault.
	page, done, err := c.DirPage(ctx, "normal", 2)
	if err != nil || len(page) != 2 {
		t.Fatalf("prime DirPage(normal) = %v done=%v err=%v, want 2 entries", namesOf(page), done, err)
	}
	if tail, tailDone, terr := c.DirPage(ctx, "normal", 2); terr != nil || !tailDone || len(tail) != 0 {
		t.Fatalf("prime continuation = %v done=%v err=%v, want empty/complete", namesOf(tail), tailDone, terr)
	}
	connsBefore := srv.ConnCount()

	// Fault: kill the TCP connection. The client's cached c.ssh is now
	// stale — the shape the production log shows (EOF on the next SFTP op,
	// no connection-level events before it).
	srv.DropConnections()

	// The listing that used to fail (red on the pre-R7 code) must heal and
	// succeed: probe → stale → heal (poke → redial) → fresh pager → pages.
	entries, done, err := c.DirPage(ctx, "normal", 2)
	if err != nil {
		t.Fatalf("DirPage(normal) on a stale connection err = %v (want healed listing; the pager must not hand the stale transport to the user)", err)
	}
	if len(entries) != 2 || namesOf(entries)[0] != "x1.txt" {
		t.Fatalf("healed DirPage(normal) = %v, want [x1.txt x2.txt]", namesOf(entries))
	}
	if done {
		t.Fatalf("healed DirPage(normal) reported done on the first page — page discipline broken")
	}
	if tail, tailDone, terr := c.DirPage(ctx, "normal", 2); terr != nil || !tailDone || len(tail) != 0 {
		t.Fatalf("healed continuation = %v done=%v err=%v, want empty/complete", namesOf(tail), tailDone, terr)
	}
	if got := srv.ConnCount(); got != connsBefore+1 {
		t.Fatalf("server saw %d connections (before %d), want exactly one reconnect — a storm would dial more", got, connsBefore)
	}
	if n := rec.count(StatusReconnecting); n != 1 {
		t.Fatalf("reconnecting transitions = %d, want 1 (single heal, no loop)", n)
	}
	if c.Status().Status != StatusConnected {
		t.Fatalf("status = %v, want connected", c.Status().Status)
	}
	if _, openDir, initReq, _ := counters.snapshot(); openDir < 2 || initReq < 2 {
		t.Fatalf("OPENDIR=%d INIT=%d, want >=2 each (pager rebuilt on the fresh generation)", openDir, initReq)
	}
}

// TestClientDirPageFirstTouchChannelDeathHealsWithoutReconnect pins the
// second defense line: a pager channel killed on the FIRST touch of a
// directory runs the heal cycle and the bounded paced rebuild budget, then
// reports honestly — retryable, NOT a killer verdict, NOT a 30s cooldown.
// tl2188r8 budget: 1 initial pager + 1 immediate heal retry + 2 paced
// rebuilds = 4 establishments against a fault that never clears.
// tl2188r9: BOTH path forms must die for the honest error — the last
// rebuild slot now retries the trailing-slash equivalent form (the
// 20261216 NAS shape: only the bare form dies), so this pin injects the
// killer in BOTH forms (Bare "killer" + exact "killer/"). The shared
// session stays healthy throughout, so every probe short-circuits WITHOUT a
// reconnect (transport up → no poke → no storm) — the R7 no-storm spine is
// unchanged; only the retry budget grew (the 0214 relapse showed the single
// retry landing on the same burst kill the shared-handle heal has ridden
// out with maxStaleHealRounds since tl2188r2).
func TestClientDirPageFirstTouchChannelDeathHealsWithoutReconnect(t *testing.T) {
	_ = captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{
		Password:              "x",
		SFTPRoot:              root,
		KillSFTPOnOpenDirBare: "killer",
		KillSFTPOnOpenDir:     "killer/",
	})
	c, counters, rec := startPagerClient(t, srv)
	ctx := context.Background()
	connsBefore := srv.ConnCount()

	entries, done, err := c.DirPage(ctx, "killer", 2)
	if err == nil {
		t.Fatalf("DirPage(killer) on a channel-killing injector err = nil, want failure")
	}
	if entries != nil || !done {
		t.Fatalf("DirPage(killer) = %v done=%v, want nil/true", entries, done)
	}
	if !sftpfs.IsConnLost(err) {
		t.Fatalf("DirPage(killer) err = %v, want the connection-lost family (retryable; the R6 ErrDirListingUnavailable verdict is gone)", err)
	}
	if _, openDir, _, _ := counters.snapshot(); openDir != 4 {
		t.Fatalf("OPENDIR = %d, want 4 (tl2188r8/r9 budget: initial + immediate retry + bare paced + slash paced; more = unbounded loop, fewer = regressed budget)", openDir)
	}
	if got := srv.ConnCount(); got != connsBefore {
		t.Fatalf("server saw %d connections (before %d): a healthy shared session must short-circuit the heal with NO reconnect", got, connsBefore)
	}
	if n := rec.count(StatusReconnecting); n != 0 {
		t.Fatalf("reconnecting transitions = %d, want 0 (no storm fuel from a pager-channel death)", n)
	}

	// Neighbours unaffected: the shared session and other directories keep
	// paging on the same connection.
	page, _, err := c.DirPage(ctx, "normal", 2)
	if err != nil || len(page) != 2 {
		t.Fatalf("DirPage(normal) after the killer failure: %v err=%v", namesOf(page), err)
	}
	if tail, tailDone, terr := c.DirPage(ctx, "normal", 2); terr != nil || !tailDone || len(tail) != 0 {
		t.Fatalf("DirPage(normal) continuation = %v done=%v err=%v", namesOf(tail), tailDone, terr)
	}
	if got := srv.ConnCount(); got != connsBefore {
		t.Fatalf("neighbour paging dialed %d connections (before %d)", got, connsBefore)
	}
}

// TestClientDirPageFreshConnSingleProbeAndPageReuseNoRoundTrip pins the
// regression guard: on a fresh connection, creating a pager pays exactly
// ONE probe round trip (the WithSFTP liveness RealPath), and paging an
// already-live pager pays NONE. Red property: any regression that drops the
// probe shows zero REALPATH traffic; any that probes every page shows
// REALPATH climbing with the page count.
func TestClientDirPageFreshConnSingleProbeAndPageReuseNoRoundTrip(t *testing.T) {
	_ = captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})
	c, counters, _ := startPagerClient(t, srv)
	ctx := context.Background()

	page, _, err := c.DirPage(ctx, "normal", 2)
	if err != nil || len(page) != 2 {
		t.Fatalf("DirPage(normal) page 1 = %v err=%v", namesOf(page), err)
	}
	rp1, od1, init1, _ := counters.snapshot()
	if rp1 != 1 {
		t.Fatalf("REALPATH = %d after the first page, want exactly 1 (the creation-time liveness probe; 0 = probe missing, >1 = extra round trips)", rp1)
	}
	// INIT: at most two — the shared handle's own handshake (created by the
	// probe when this is the first WithSFTP-family op) plus the pager's. The
	// count must NOT grow with pages.
	if init1 < 1 || init1 > 2 || od1 != 1 {
		t.Fatalf("INIT=%d OPENDIR=%d after the first page, want INIT 1-2 (shared handle + pager) and OPENDIR 1", init1, od1)
	}
	// Page 2 reuses the live pager: zero extra probe/INIT/OPENDIR round
	// trips.
	if _, _, err := c.DirPage(ctx, "normal", 2); err != nil {
		t.Fatalf("DirPage(normal) page 2: %v", err)
	}
	rp2, od2, init2, rdn2 := counters.snapshot()
	if rp2 != rp1 || init2 != init1 || od2 != od1 {
		t.Fatalf("page 2 moved probes: REALPATH %d→%d INIT %d→%d OPENDIR %d→%d (a live pager must be reused with no extra round trips)", rp1, rp2, init1, init2, od1, od2)
	}
	if rdn2 == 0 {
		t.Fatal("READDIR = 0 after two pages — the listing never hit the wire")
	}
}

// TestDirPagerErrorStageAndDelivered pins the discriminators the heal logic
// is built on:
//   - establishment failure (subsystem refused) = PagerStageSession;
//   - wire death mid-listing (OPENDIR killed) = PagerStageReaddir inside the
//     connection-lost family;
//   - caller cancellation is NOT a pager error (never fed to the heal path);
//   - Delivered() counts what the caller actually received.
func TestDirPagerErrorStageAndDelivered(t *testing.T) {
	root := seedPagerRoot(t)

	// (a) establishment failure: one sftp slot per connection, already
	// taken by a first pager on the same transport.
	srvA := sshtest.Start(t, sshtest.Options{SFTPRoot: root, MaxSFTPSessionsPerConn: 1})
	clA := dialRawSSHTL2188r5(t, srvA)
	first, err := sftpfs.NewDirPager(clA, ".")
	if err != nil {
		t.Fatalf("first pager on the connection: %v", err)
	}
	defer first.Close()
	_, err = sftpfs.NewDirPager(clA, ".")
	stage, isPager := sftpfs.PagerStageOf(err)
	if err == nil || !isPager {
		t.Fatalf("second pager err = %v (pager=%v), want a PagerError", err, isPager)
	}
	if stage != sftpfs.PagerStageSession {
		t.Fatalf("second pager stage = %v, want Session (the subsystem was refused before any directory was touched)", stage)
	}
	if sftpfs.IsConnLost(err) {
		t.Fatalf("a refused subsystem must not classify as connection-lost (it would feed the heal path): %v", err)
	}

	// (b) wire death on first touch + (d) Delivered.
	srvB := sshtest.Start(t, sshtest.Options{SFTPRoot: root, KillSFTPOnOpenDir: "killer"})
	clB := dialRawSSHTL2188r5(t, srvB)
	p, err := sftpfs.NewDirPager(clB, "killer")
	if err != nil {
		t.Fatalf("NewDirPager(killer): %v (INIT must succeed; the server kills on OPENDIR)", err)
	}
	_, _, err = p.Next(context.Background(), 2)
	stage, isPager = sftpfs.PagerStageOf(err)
	if err == nil || !isPager || stage != sftpfs.PagerStageReaddir {
		t.Fatalf("Next(killer) err = %v stage=%v pager=%v, want Readdir", err, stage, isPager)
	}
	if !sftpfs.IsConnLost(err) {
		t.Fatalf("Next(killer) must be in the connection-lost family (the first-touch heal discriminator): %v", err)
	}
	if got := p.Delivered(); got != 0 {
		t.Fatalf("Delivered() = %d after a first-touch death, want 0", got)
	}
	_ = p.Close()

	// Delivered on a healthy pager: 2 + 2 over two pages.
	p2, err := sftpfs.NewDirPager(clB, "normal")
	if err != nil {
		t.Fatalf("NewDirPager(normal): %v", err)
	}
	defer p2.Close()
	page, _, err := p2.Next(context.Background(), 2)
	if err != nil || len(page) != 2 {
		t.Fatalf("page 1(normal) = %v err=%v", namesOf(page), err)
	}
	if got := p2.Delivered(); got != 2 {
		t.Fatalf("Delivered() = %d after one 2-entry page, want 2", got)
	}

	// (c) cancellation is not a pager error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = p2.Next(ctx, 2)
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Next err = %v, want context.Canceled", err)
	}
	if _, isPager := sftpfs.PagerStageOf(err); isPager {
		t.Fatalf("cancellation classified as a pager error (would feed the heal path): %v", err)
	}
}
