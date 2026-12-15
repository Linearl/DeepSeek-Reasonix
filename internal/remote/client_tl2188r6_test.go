package remote

// tl2188r6 client-level pins — the killer-directory defense.
//
// 定谳 (NAS 取证 20261215, three probe rounds, every target on its own
// connection): a specific set of paths makes the UGREEN sftp-server process
// die on ANY request touching them — STAT, REALPATH, OPENDIR alike — while
// the SSH transport and every other channel stay up. It is a per-path
// server fault: neither page size nor pacing nor a fresh connection is the
// lever (that retired the 20261214 "74K readdir burst" reading).
//
// The pins carry the defense:
//   - a pager whose own channel dies on the first touch of a directory,
//     with nothing delivered, is a verdict on THAT path: readable
//     ErrDirListingUnavailable, never "connection lost";
//   - the verdict is remembered for a cooldown — repeat requests cost zero
//     wire — and expires so a server-side fix is picked up;
//   - the verdict is path-exact: other directories on the same connection
//     keep paging, the shared sftp session stays usable, no reconnect;
//   - PagerError stage tagging + Delivered() (the discriminators above).
//
// 破坏即红 (red property, exercised by hand in the delivery report): drop
// the verdict block in DirPage and the first pin goes red on the error
// identity AND on the OPENDIR count (every retry re-hits the server).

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

// seedKillerRoot lays out: killer/ (2 files), normal/ (2 files), a.txt,
// b.txt. The server kills the channel on OPENDIR "killer" only.
func seedKillerRoot(t *testing.T) string {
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

// opCounters counts OPENDIR / INIT requests seen by the server.
type opCounters struct {
	mu               sync.Mutex
	openDir, initReq int
}

func (o *opCounters) onPacket(typ byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch typ {
	case 11: // SSH_FXP_OPENDIR
		o.openDir++
	case 1: // SSH_FXP_INIT
		o.initReq++
	}
}

func (o *opCounters) snapshot() (openDir, initReq int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.openDir, o.initReq
}

// statusRecorder collects supervisor status transitions (the zero-reconnect
// assertion).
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

// startKillerClient brings up a supervised client against a server that
// kills OPENDIR "killer", with a short verdict cooldown.
func startKillerClient(t *testing.T, root string, cooldown time.Duration) (*Client, *sshtest.Server, *opCounters, *statusRecorder) {
	t.Helper()
	counters := &opCounters{}
	srv := sshtest.Start(t, sshtest.Options{
		Password:          "x",
		SFTPRoot:          root,
		KillSFTPOnOpenDir: "killer",
		OnSFTPRequest:     counters.onPacket,
	})
	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.killerDirCooldownOverride = cooldown
	rec := &statusRecorder{}
	cancel := c.Subscribe(rec.onEvent)
	t.Cleanup(cancel)
	ctx, cancelCtx := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancelCtx)
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, srv, counters, rec
}

// TestClientDirPageKillerDirVerdictCooldownNoStorm is the main 破坏即红 pin
// for the defense. Red properties:
//   - error identity: a raw connection-lost error (the pre-R6 shape the
//     user saw as "加载失败: connection lost: read header: EOF") fails the
//     errors.Is check;
//   - cooldown: without the verdict memory every repeat request opens a new
//     pager and re-hits the server — the OPENDIR/INIT counts move;
//   - blast radius: any reconnect or a broken shared session fails the
//     last assertions.
func TestClientDirPageKillerDirVerdictCooldownNoStorm(t *testing.T) {
	_ = captureSlog(t)
	root := seedKillerRoot(t)
	c, srv, counters, rec := startKillerClient(t, root, time.Minute)
	ctx := context.Background()

	// --- first touch: the server kills the channel, the client reports a
	// readable verdict, not a connection fault.
	entries, done, err := c.DirPage(ctx, "killer", 2)
	if !errors.Is(err, ErrDirListingUnavailable) {
		t.Fatalf("first DirPage(killer) err = %v, want ErrDirListingUnavailable (raw connection-lost leaked to the user)", err)
	}
	if entries != nil || !done {
		t.Fatalf("first DirPage(killer) = %v done=%v, want nil/true", entries, done)
	}
	if sftpfs.IsConnLost(err) {
		t.Fatalf("verdict error still classifies as connection-lost — the heal/storm vocabulary must not see it: %v", err)
	}
	if _, killed := c.KillerDirDeadline("killer"); !killed {
		t.Fatal("no live verdict for killer after the first-touch death")
	}
	openDir1, init1 := counters.snapshot()
	if openDir1 != 1 || init1 != 1 {
		t.Fatalf("after first touch OPENDIR=%d INIT=%d, want 1/1 (exactly one pager, one opendir)", openDir1, init1)
	}
	if rec.count(StatusReconnecting) != 0 {
		t.Fatalf("a killer-directory verdict drove %d reconnects (it must never reach the heal/poke path)", rec.count(StatusReconnecting))
	}
	if got := srv.ConnCount(); got != 1 {
		t.Fatalf("server saw %d connections, want 1 (no dial on the verdict path)", got)
	}

	// --- cooldown: repeat requests cost zero wire.
	for i := 0; i < 5; i++ {
		_, _, err := c.DirPage(ctx, "killer", 2)
		if !errors.Is(err, ErrDirListingUnavailable) {
			t.Fatalf("cooldown request %d err = %v, want ErrDirListingUnavailable", i+1, err)
		}
	}
	if openDir, initReq := counters.snapshot(); openDir != openDir1 || initReq != init1 {
		t.Fatalf("cooldown requests touched the wire: OPENDIR %d→%d INIT %d→%d", openDir1, openDir, init1, initReq)
	}
	// Path-exact: the verdict is on "killer", not on its neighbours.
	for _, other := range []string{".", "normal", "killer2", "./killer"} {
		if _, killed := c.KillerDirDeadline(other); killed {
			t.Fatalf("verdict leaked onto %q (must be path-exact)", other)
		}
	}

	// --- blast radius: other directories keep paging, the shared session is
	// intact, still one connection, still zero reconnects.
	// Page size == entry count: a full page does not pre-read EOF (R5
	// semantics — the handle stays open for the next page), so done arrives
	// on the continuation.
	page, done, err := c.DirPage(ctx, "normal", 2)
	if err != nil {
		t.Fatalf("DirPage(normal) after the verdict: entries=%v done=%v err=%v", namesOf(page), done, err)
	}
	if names := namesOf(page); len(names) != 2 || names[0] != "x1.txt" || names[1] != "x2.txt" {
		t.Fatalf("DirPage(normal) = %v, want [x1.txt x2.txt]", names)
	}
	if tail, tailDone, err := c.DirPage(ctx, "normal", 2); err != nil || !tailDone || len(tail) != 0 {
		t.Fatalf("DirPage(normal) continuation = %v done=%v err=%v, want empty/complete", namesOf(tail), tailDone, err)
	}
	rootPage, _, err := c.DirPage(ctx, ".", 1)
	if err != nil || len(rootPage) != 1 {
		t.Fatalf("DirPage(.) after the verdict: entries=%v err=%v", namesOf(rootPage), err)
	}
	// Shared sftp session (the WithSFTP handle every other surface uses).
	err = c.WithSFTP(ctx, func(fs *sftpfs.FS) error {
		_, lerr := fs.List(ctx, ".")
		return lerr
	})
	if err != nil {
		t.Fatalf("shared session broken after the verdict: %v", err)
	}
	if rec.count(StatusReconnecting) != 0 || srv.ConnCount() != 1 {
		t.Fatalf("reconnects=%d connections=%d after neighbouring ops, want 0/1", rec.count(StatusReconnecting), srv.ConnCount())
	}
	if c.Status().Status != StatusConnected {
		t.Fatalf("status = %v, want connected", c.Status().Status)
	}
}

// TestClientDirPageKillerCooldownExpiryReprobes pins the first way a verdict
// ends: once the cooldown lapses the next request re-probes (and, on a
// still-broken server, records a fresh verdict — never a silent permanent
// refusal), so a server-side fix is never masked for longer than the
// cooldown.
func TestClientDirPageKillerCooldownExpiryReprobes(t *testing.T) {
	_ = captureSlog(t)
	root := seedKillerRoot(t)
	c, _, counters, _ := startKillerClient(t, root, 40*time.Millisecond)
	ctx := context.Background()

	if _, _, err := c.DirPage(ctx, "killer", 2); !errors.Is(err, ErrDirListingUnavailable) {
		t.Fatalf("first DirPage(killer) err = %v, want ErrDirListingUnavailable", err)
	}
	if _, killed := c.KillerDirDeadline("killer"); !killed {
		t.Fatal("verdict not recorded")
	}
	// Wait out the cooldown on the client clock (real clock here).
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, killed := c.KillerDirDeadline("killer"); !killed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("verdict did not expire within 5s (cooldown broken — a server fix could never be picked up)")
		}
		time.Sleep(10 * time.Millisecond)
	}
	openDir1, _ := counters.snapshot()
	// Still-broken server: the re-probe must hit the wire again and come back
	// as the same readable verdict (not a stale cached refusal).
	_, _, err := c.DirPage(ctx, "killer", 2)
	if !errors.Is(err, ErrDirListingUnavailable) {
		t.Fatalf("post-expiry DirPage(killer) err = %v, want ErrDirListingUnavailable", err)
	}
	if openDir, _ := counters.snapshot(); openDir != openDir1+1 {
		t.Fatalf("post-expiry OPENDIR = %d, want %d (the re-probe must reach the server)", openDir, openDir1+1)
	}
	if _, killed := c.KillerDirDeadline("killer"); !killed {
		t.Fatal("the re-probe on a still-broken server did not record a fresh verdict")
	}
}

// TestClientDirPageKillerVerdictClearsOnReconnect pins the second way a
// verdict ends: a reconnect clears verdicts (they describe the old
// transport's experience; the new generation deserves a fresh one).
//
// The cooldown here is LONG on purpose. The first cut of this pin used the
// 40ms cooldown of the expiry test and passed with the clearKillerDirs calls
// removed — the verdict was gone because it had simply expired during the
// reconnect, not because the generation reset cleared it (假绿, caught by
// the 破坏即红 pass). With a cooldown far longer than the reconnect, only
// the reset can make the verdict disappear.
func TestClientDirPageKillerVerdictClearsOnReconnect(t *testing.T) {
	_ = captureSlog(t)
	root := seedKillerRoot(t)
	c, srv, counters, _ := startKillerClient(t, root, time.Hour)
	ctx := context.Background()

	if _, _, err := c.DirPage(ctx, "killer", 2); !errors.Is(err, ErrDirListingUnavailable) {
		t.Fatalf("first DirPage(killer) err = %v, want ErrDirListingUnavailable", err)
	}
	if _, killed := c.KillerDirDeadline("killer"); !killed {
		t.Fatal("verdict not recorded")
	}
	openDirBefore, _ := counters.snapshot()

	// Drop the transport, let the supervisor reconnect.
	c.healthySessionMinOverride = time.Nanosecond
	c.pokeCrashLoopThresholdOverride = time.Nanosecond
	srv.DropConnections()
	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	for {
		if c.Status().Status == StatusConnected && srv.ConnCount() >= 2 {
			break
		}
		if waitCtx.Err() != nil {
			t.Fatalf("no reconnect: status=%v conns=%d", c.Status().Status, srv.ConnCount())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, killed := c.KillerDirDeadline("killer"); killed {
		t.Fatal("verdict survived a reconnect with a 1h cooldown (must clear with the pagers on every generation)")
	}
	// The fresh generation re-probes instead of inheriting the old refusal:
	// the wire is hit again and the still-broken server yields a new verdict.
	if _, _, err := c.DirPage(ctx, "killer", 2); !errors.Is(err, ErrDirListingUnavailable) {
		t.Fatalf("post-reconnect DirPage(killer) err = %v, want ErrDirListingUnavailable", err)
	}
	if openDir, _ := counters.snapshot(); openDir != openDirBefore+1 {
		t.Fatalf("post-reconnect OPENDIR = %d, want %d (the new generation must re-probe)", openDir, openDirBefore+1)
	}
}

// TestClientDirPageSmallDirPagesNormallyWithKillerServer is the regression
// pin: on a server that kills one directory, ordinary directories page to
// completion with no loss and no duplicates, and never acquire a verdict.
func TestClientDirPageSmallDirPagesNormallyWithKillerServer(t *testing.T) {
	_ = captureSlog(t)
	root := seedKillerRoot(t)
	c, _, _, rec := startKillerClient(t, root, time.Minute)
	ctx := context.Background()

	// Trigger the verdict first, so the regression is measured WITH a live
	// killer memory in the same client.
	if _, _, err := c.DirPage(ctx, "killer", 2); !errors.Is(err, ErrDirListingUnavailable) {
		t.Fatalf("DirPage(killer) err = %v, want ErrDirListingUnavailable", err)
	}
	want := map[string][]string{
		"normal": {"x1.txt", "x2.txt"},
		".":      {"a.txt", "b.txt", "killer", "normal"},
	}
	for dir, wantNames := range want {
		var got []string
		pages := 0
		for {
			page, done, err := c.DirPage(ctx, dir, 1)
			if err != nil {
				t.Fatalf("DirPage(%q) page %d: %v", dir, pages+1, err)
			}
			if len(page) > 1 {
				t.Fatalf("DirPage(%q) page %d delivered %d, max is 1", dir, pages+1, len(page))
			}
			got = append(got, namesOf(page)...)
			pages++
			if done {
				break
			}
			if pages > 8 {
				t.Fatalf("DirPage(%q) never reported done", dir)
			}
		}
		if len(got) != len(wantNames) {
			t.Fatalf("DirPage(%q) collected %v, want %v", dir, got, wantNames)
		}
		for i := range wantNames {
			if got[i] != wantNames[i] {
				t.Fatalf("DirPage(%q)[%d] = %q, want %q (collected %v)", dir, i, got[i], wantNames[i], got)
			}
		}
		if _, killed := c.KillerDirDeadline(dir); killed {
			t.Fatalf("ordinary directory %q acquired a verdict (cooldown misfire)", dir)
		}
	}
	if rec.count(StatusReconnecting) != 0 {
		t.Fatalf("regression run saw %d reconnects", rec.count(StatusReconnecting))
	}
}

// TestDirPagerErrorStageAndDelivered pins the discriminators the verdict
// logic is built on:
//   - establishment failure (subsystem refused) = PagerStageSession;
//   - wire death mid-listing (OPENDIR killed) = PagerStageReaddir inside the
//     connection-lost family;
//   - caller cancellation is NOT a pager error (never a verdict);
//   - Delivered() counts what the caller actually received.
func TestDirPagerErrorStageAndDelivered(t *testing.T) {
	root := seedKillerRoot(t)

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
		t.Fatalf("Next(killer) must be in the connection-lost family (the verdict discriminator): %v", err)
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
		t.Fatalf("cancellation classified as a pager error (would become a killer verdict): %v", err)
	}
}
