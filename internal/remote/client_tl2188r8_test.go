package remote

// tl2188r8 client-level pins — the 0214 装机 relapse (connection lifecycle).
//
// 装机取证 (desktop.log 2026-12-16 08:20-08:21, 0214 build with the R7 fix
// installed): one initial-dial timeout (08:20:40, ssh handshake i/o timeout),
// one reconnect → "connection restored" (08:20:41 attempt=1), then 23s later
// a single "remote: file op failed" op=list_dir_page path=anc_data/1.程序代码
// error="connection lost: read header: EOF" elapsed_ms=228 — and ZERO
// "stale sftp detected" / "reconnecting" / "recovered" lines after it, the
// only remote events in the whole window. The R7 skeleton cannot produce
// that shape from a stale transport (a probe failure would log
// "stale sftp detected, forcing reconnect" plus reconnecting/restored); the
// shape is the WITHSFTP PROBE SHORT-CIRCUITING on a healthy transport while
// the pager's fresh subsystem session dies server-side — and the R7 skeleton
// has exactly one heal-gated retry with no pacing, so a burst of fresh-
// session kills (the WithSFTP doc already records the NAS killing fresh
// sessions 322ms/685ms after restore) lands on the user.
//
// Two gaps, two pins (both red on the R7 code, green after the fix):
//   - continuation pages: the R7 heal gate is Delivered()==0, so a page that
//     fails after earlier pages landed NEVER enters the heal mouth — pin 1;
//   - burst kills: after the first heal+retry fails, R7 reports the error
//     with no further attempt — pin 2 pins a bounded, paced rebuild loop
//     (maxStaleHealRounds has bounded the shared-handle heal at 2 rounds
//     since tl2188r2 for the same server behavior; the pager path now has
//     the same vocabulary).
//
// 破坏即红 (red proof): drop the Delivered gate and pin 1's continuation
// fails with the raw EOF again; drop the paced rebuild loop and pin 2 fails
// at the second OPENDIR; unbound the loop (retry forever) and the killer-
// injector pin (TestClientDirPageFirstTouchChannelDeathHealsWithoutReconnect,
// updated to the R8 budget) sees OPENDIR climb past 4.

import (
	"context"
	"testing"

	"reasonix/internal/remote/sshtest"
)

// TestClientDirPageContinuationEOFHealsAndSucceeds is pin 1: a continuation
// page whose READDIR dies mid-listing (page 1 delivered) must enter the same
// heal mouth as a first touch — heal (probe-driven: healthy shared session
// short-circuits, no reconnect), rebuild the pager, and return a page.
//
// The rebuilt pager restarts the listing from the TOP of the directory —
// SFTP has no readdir seek, so the continuation cursor died with the
// channel. The frontend's 加载更多 append already de-dups by path (never
// trusts the wire to be replay-free), so a replayed prefix is dropped and
// the user's list stays correct.
func TestClientDirPageContinuationEOFHealsAndSucceeds(t *testing.T) {
	_ = captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{
		Password: "x",
		SFTPRoot: root,
		// The 2nd READDIR (the continuation) dies with the production
		// "read header: EOF" shape; every later READDIR passes.
		KillSFTPOnReadDirNth: 2,
	})
	c, counters, rec := startPagerClient(t, srv)
	ctx := context.Background()
	connsBefore := srv.ConnCount()

	// Page 1 rides the one sanctioned READDIR and delivers normally.
	page, done, err := c.DirPage(ctx, "normal", 2)
	if err != nil || len(page) != 2 || done {
		t.Fatalf("page 1 = %v done=%v err=%v, want 2 entries, listing still open", namesOf(page), done, err)
	}

	// Page 2's READDIR is the killed one. Red on the R7 code: Delivered()==2
	// keeps the heal gate shut and the raw EOF surfaces.
	page2, done2, err2 := c.DirPage(ctx, "normal", 2)
	if err2 != nil {
		t.Fatalf("continuation after a mid-page EOF err = %v (want a healed page via the same heal mouth as a first touch)", err2)
	}
	if len(page2) != 2 || done2 {
		t.Fatalf("healed continuation = %v done=%v, want the rebuilt pager's first page (2 entries, listing open)", namesOf(page2), done2)
	}
	if namesOf(page2)[0] != "x1.txt" {
		t.Fatalf("healed continuation = %v, want a restart from the top of the directory (x1.txt first)", namesOf(page2))
	}

	// The heal was transport-healthy: probe short-circuit, NO reconnect.
	if got := srv.ConnCount(); got != connsBefore {
		t.Fatalf("server saw %d connections (before %d): a healthy transport must short-circuit the heal with no dial", got, connsBefore)
	}
	if n := rec.count(StatusReconnecting); n != 0 {
		t.Fatalf("reconnecting transitions = %d, want 0 (the continuation heal must not fuel a reconnect storm)", n)
	}
	if _, openDir, _, _ := counters.snapshot(); openDir != 2 {
		t.Fatalf("OPENDIR = %d, want 2 (initial pager + one heal rebuild; more means the budget leaked)", openDir)
	}

	// The rebuilt listing continues paging normally.
	tail, tailDone, terr := c.DirPage(ctx, "normal", 2)
	if terr != nil || !tailDone || len(tail) != 0 {
		t.Fatalf("tail after the healed continuation = %v done=%v err=%v, want empty/complete", namesOf(tail), tailDone, terr)
	}
}

// TestClientDirPageBoundedRebuildsRideOutBurstKills is pin 2: a burst of
// fresh-session kills right after a restore (the 0214 shape: the R7 heal
// short-circuits on the healthy transport, its single retry lands on another
// kill, and the error surfaces) is ridden out by a BOUNDED, PACED rebuild
// loop — the pager-path twin of maxStaleHealRounds — that lands when the
// server settles. Budget: 1 initial + 1 heal retry + 2 paced rebuilds = 4
// pager establishments, backoff 250ms → 500ms between rebuilds; every
// rebuild rides the WithSFTP probe mouth (a transport that dies during the
// backoff is healed through the supervisor, not skipped).
func TestClientDirPageBoundedRebuildsRideOutBurstKills(t *testing.T) {
	_ = captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{
		Password: "x",
		SFTPRoot: root,
		// Kill the first 3 OPENDIRs across all channels, then settle — the
		// burst clears exactly where the bounded budget catches it (4th
		// establishment succeeds).
		KillSFTPOnOpenDirFirst: 3,
	})
	c, counters, rec := startPagerClient(t, srv)
	ctx := context.Background()
	connsBefore := srv.ConnCount()

	entries, done, err := c.DirPage(ctx, "normal", 2)
	if err != nil {
		t.Fatalf("DirPage under a 3-kill burst err = %v (want the paced rebuilds to land once the server settles)", err)
	}
	if len(entries) != 2 || done {
		t.Fatalf("DirPage after the burst = %v done=%v, want 2 entries, listing open", namesOf(entries), done)
	}

	// Budget exactly spent, not exceeded: 4 establishments total.
	if _, openDir, _, _ := counters.snapshot(); openDir != 4 {
		t.Fatalf("OPENDIR = %d, want 4 (initial + heal retry + 2 paced rebuilds; more means the loop is unbounded, fewer means the budget regressed)", openDir)
	}
	// The transport never died: every rebuild rode the probe short-circuit.
	if got := srv.ConnCount(); got != connsBefore {
		t.Fatalf("server saw %d connections (before %d): a burst of session kills must not dial", got, connsBefore)
	}
	if n := rec.count(StatusReconnecting); n != 0 {
		t.Fatalf("reconnecting transitions = %d, want 0 (session kills are not transport events)", n)
	}
}
