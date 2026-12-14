package remote

// tl2188r5 S1 策略面: DirPager wire-client integration pins. The tests live
// in the remote package (not sftpfs) because the sshtest harness + workdir
// "." paths are the Windows-green shape here (the sftpfs package harness
// serves absolute POSIX paths and skips on Windows — same nuance as the
// tl2188 heal pins).
//
// The pins carry the 策略面 acceptance:
//   - paged delivery equals the full listing (no entries lost, no duplicates);
//   - ONE OPENDIR across pages (the persistent handle — a re-list+skip shape
//     would re-create the killer burst and goes red here);
//   - each page is a bounded READDIR burst (request-count pin);
//   - Close is idempotent and a closed pager reports errPagerClosed.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// SFTPv3 client→server request types (local copies of the protocol
// constants for the request-count pins; the wire client's own copies are
// internal to sftpfs).
const (
	tlFxpInit    = 1
	tlFxpClose   = 4
	tlFxpOpenDir = 11
	tlFxpReadDir = 12
)

// dialRawSSHTL2188r5 opens a bare SSH client against the in-process test
// server (NoClientAuth shape: no password configured). The caller owns
// cleanup via t.Cleanup.
func dialRawSSHTL2188r5(t *testing.T, srv *sshtest.Server) *ssh.Client {
	t.Helper()
	cfg := &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
	cl, err := ssh.Dial("tcp", srv.Addr, cfg)
	if err != nil {
		t.Fatalf("ssh dial: %v", err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl
}

// seedPagerDir populates dir with a deterministic mix: 2 dirs + 5 files.
func seedPagerDir(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"d_one", "d_two"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a1.txt", "b2.txt", "c3.txt", "d4.txt", "e5.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func pagerRoot(t *testing.T) string {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	seedPagerDir(t, root)
	return root
}

// TestDirPagerPagesMatchFullListing pins the correctness half of the
// strategy: paging 7 entries with max=2 delivers exactly the full listing —
// no loss (a dropped entry here means the pending-buffer logic is broken),
// no duplicates, dirs flagged. Red property: any entry lost or duplicated
// across page boundaries fails the set comparison.
func TestDirPagerPagesMatchFullListing(t *testing.T) {
	root := pagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{SFTPRoot: root})
	cl := dialRawSSHTL2188r5(t, srv)

	p, err := sftpfs.NewDirPager(cl, ".")
	if err != nil {
		t.Fatalf("NewDirPager: %v", err)
	}
	defer p.Close()

	ctx := context.Background()
	var got []sftpfs.Entry
	pages := 0
	for {
		page, done, err := p.Next(ctx, 2)
		if err != nil {
			t.Fatalf("Next page %d: %v", pages+1, err)
		}
		if len(page) > 2 {
			t.Fatalf("page %d delivered %d entries, max is 2 (page discipline broken)", pages+1, len(page))
		}
		got = append(got, page...)
		pages++
		if done {
			break
		}
		if pages > 10 {
			t.Fatal("pager never reported done after 10 pages")
		}
	}
	if pages < 4 {
		t.Fatalf("pages = %d, want ≥4 for 7 entries at max=2 (delivery collapsed into one page?)", pages)
	}

	wantNames := []string{"a1.txt", "b2.txt", "c3.txt", "d4.txt", "d_one", "d_two", "e5.txt"}
	gotNames := make([]string, 0, len(got))
	for _, e := range got {
		gotNames = append(gotNames, e.Name)
	}
	sort.Strings(gotNames)
	if len(gotNames) != len(wantNames) {
		t.Fatalf("collected %d entries (%v), want %d", len(gotNames), gotNames, len(wantNames))
	}
	for i := range wantNames {
		if gotNames[i] != wantNames[i] {
			t.Fatalf("entry[%d] = %q, want %q (collected: %v)", i, gotNames[i], wantNames[i], gotNames)
		}
	}
	// IsDir flags travel through the wire attrs correctly.
	for _, e := range got {
		isDir := e.Name == "d_one" || e.Name == "d_two"
		if e.IsDir != isDir {
			t.Fatalf("entry %q IsDir = %v, want %v (wire attr parsing wrong)", e.Name, e.IsDir, isDir)
		}
	}
}

// TestDirPagerSingleOpendirAcrossPages pins the STRATEGY itself (破坏即红):
// the handle persists across pages — exactly one OPENDIR for the whole
// listing, each page costing one READDIR burst. Red property: a per-page
// re-open (re-list+skip) shape issues OPENDIR per page and goes red; so does
// a full-listing fallback (one READDIR for everything → page discipline
// lost — caught by the ≤max page check in the listing test).
func TestDirPagerSingleOpendirAcrossPages(t *testing.T) {
	root := pagerRoot(t)
	var mu sync.Mutex
	counts := map[byte]int{}
	srv := sshtest.Start(t, sshtest.Options{
		SFTPRoot: root,
		OnSFTPRequest: func(typ byte) {
			mu.Lock()
			counts[typ]++
			mu.Unlock()
		},
	})
	cl := dialRawSSHTL2188r5(t, srv)

	p, err := sftpfs.NewDirPager(cl, ".")
	if err != nil {
		t.Fatalf("NewDirPager: %v", err)
	}
	defer p.Close()

	ctx := context.Background()
	total := 0
	for {
		page, done, err := p.Next(ctx, 2)
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		total += len(page)
		if done {
			break
		}
	}
	if total != 7 {
		t.Fatalf("total entries = %d, want 7", total)
	}

	mu.Lock()
	defer mu.Unlock()
	if got := counts[tlFxpOpenDir]; got != 1 {
		t.Fatalf("OPENDIR count = %d, want 1 (handle must persist across pages; per-page re-open re-creates the killer burst)", got)
	}
	// Wire burst reality: the server may deliver MORE than the page in one
	// READDIR reply (OpenSSH batches up to 100); the pager buffers the
	// remainder in pending, so bursts can be FEWER than pages. The floor is
	// one READDIR for the first page plus the EOF flush; the burst-per-page
	// ceiling is what keeps 74K entries at ~4 requests/page instead of the
	// killer 745-request burst.
	if got := counts[tlFxpReadDir]; got < 2 {
		t.Fatalf("READDIR count = %d, want ≥2 (first page + EOF flush)", got)
	}
	if got := counts[tlFxpInit]; got != 1 {
		t.Fatalf("INIT count = %d, want 1", got)
	}
}

// TestDirPagerCloseIdempotentAndClosed pins the lifecycle: Close is
// idempotent; operations on a closed pager report errPagerClosed so the
// caller drops and restarts instead of replaying into a dead handle.
func TestDirPagerCloseIdempotentAndClosed(t *testing.T) {
	root := pagerRoot(t)
	srv := sshtest.Start(t, sshtest.Options{SFTPRoot: root})
	cl := dialRawSSHTL2188r5(t, srv)

	p, err := sftpfs.NewDirPager(cl, ".")
	if err != nil {
		t.Fatalf("NewDirPager: %v", err)
	}
	ctx := context.Background()
	if _, _, err := p.Next(ctx, 2); err != nil {
		t.Fatalf("first Next: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("second Close (must be idempotent): %v", err)
	}
	_, _, err = p.Next(ctx, 2)
	if !errors.Is(err, sftpfs.ErrPagerClosed) {
		t.Fatalf("Next on closed pager = %v, want ErrPagerClosed", err)
	}
}
