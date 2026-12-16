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
// Two pins after the tl2188r8r2 withdrawal (continuation inline heal pulled
// back — see the first pin's doc for why):
//   - continuation pages: the heal gate stays Delivered()==0 (the R7
//     contract). A continuation EOF reports honestly and rebuilds NOTHING
//     inline — pin 1 pins the deliberate withdrawal;
//   - burst kills on the FIRST touch: the R7 single retry grows a bounded,
//     paced rebuild loop (maxStaleHealRounds has bounded the shared-handle
//     heal at 2 rounds since tl2188r2 for the same server behavior; the
//     pager path now has the same vocabulary) — pin 2.
//
// 破坏即红 (red proof): re-open the heal mouth to continuation pages
// (Delivered gate dropped) and pin 1 fails — the inline rebuild would
// return a page instead of the error; drop the paced rebuild loop and pin 2
// fails at the second OPENDIR; unbind the loop (retry forever) and the
// killer-injector pin
// (TestClientDirPageFirstTouchChannelDeathHealsWithoutReconnect) sees
// OPENDIR climb past 4.

import (
	"context"
	"testing"

	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// TestClientDirPageContinuationEOFReportsHonestly is the tl2188r8r2 pin: a
// continuation page whose READDIR dies mid-listing (page 1 already
// delivered) does NOT enter the heal mouth — the error is reported honestly
// and the frontend's existing 重试 button re-arms a fresh listing (the R7
// contract).
//
// This is a deliberate withdrawal, not an omission: an inline heal rebuild
// restarts the listing at the TOP of the directory (SFTP readdir has no
// seek), so it would return PAGE 1 to a caller asking for page k+1 — the
// frontend's 加载更多 de-dups appends by path, so the replay lands as zero
// growth and the user sees "clicked load-more, nothing happened". The real
// fix (fast-forward past the delivered prefix) needs same-directory
// ordering stability across two independent OPENDIRs, which the NAS did not
// offer on 2026-12-16 (the target directory would not list at all: 6/6
// fresh connections died with "connection lost: read header: EOF"; see the
// delivery report, 返工停手 section). Until ordering is proven, continuation
// pages report honestly — no silent no-growth spins.
func TestClientDirPageContinuationEOFReportsHonestly(t *testing.T) {
	_ = captureSlog(t)
	root := seedPagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{
		Password: "x",
		SFTPRoot: root,
		// The 2nd READDIR (the continuation) dies with the production
		// "read header: EOF" shape.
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
	_, openDirBefore, _, _ := counters.snapshot()

	// Page 2's READDIR is the killed one. The caller gets the error (the
	// frontend renders its retryable error row and keeps the loaded prefix);
	// no inline heal/rebuild may fire for a continuation page.
	page2, done2, err2 := c.DirPage(ctx, "normal", 2)
	if err2 == nil {
		t.Fatalf("continuation after a mid-page EOF err = nil, want the honest connection-lost error (inline continuation heal is withdrawn — a rebuilt pager would replay page 1)")
	}
	if len(page2) != 0 || !done2 {
		t.Fatalf("failed continuation = %v done=%v, want nil/true (the manager drops the partial page)", namesOf(page2), done2)
	}
	if !sftpfs.IsConnLost(err2) {
		t.Fatalf("continuation err = %v, want the connection-lost family (retryable)", err2)
	}

	// The withdrawal is visible in the wire budget: NO rebuild fired, so no
	// new OPENDIR (the dead pager's OPENDIR already happened on page 1) and
	// no reconnect (a healthy transport must not be poked).
	if _, openDir, _, _ := counters.snapshot(); openDir != openDirBefore {
		t.Fatalf("OPENDIR = %d (before %d): a continuation page must not inline-rebuild the pager — the fix is the frontend retry, not a top-of-listing replay", openDir, openDirBefore)
	}
	if got := srv.ConnCount(); got != connsBefore {
		t.Fatalf("server saw %d connections (before %d): the continuation failure must not dial", got, connsBefore)
	}
	if n := rec.count(StatusReconnecting); n != 0 {
		t.Fatalf("reconnecting transitions = %d, want 0 (session kills are not transport events)", n)
	}

	// The user-facing recovery path: the frontend retry re-arms a FRESH
	// listing (loadDir drops the accumulated entries and starts over), which
	// on this injector succeeds from the top (READDIR #2 was the only kill).
	page3, done3, err3 := c.DirPage(ctx, "normal", 2)
	if err3 != nil || len(page3) != 2 || done3 {
		t.Fatalf("retry (fresh listing) = %v done=%v err=%v, want 2 entries", namesOf(page3), done3, err3)
	}
}

// TestClientDirPageBoundedRebuildsRideOutBurstKills is pin 2: a burst of
// fresh-session kills right after a restore (the 0214 shape: the R7 heal
// short-circuits on the healthy transport, its single retry lands on another
// kill, and the error surfaces) is ridden out by a BOUNDED, PACED rebuild
// loop — the pager-path twin of maxStaleHealRounds — that lands when the
// server settles. Budget: 1 initial + 1 heal retry + 2 paced rebuilds = 4
// (tl2188r9: the last rebuild rides the trailing-slash wire form).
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
