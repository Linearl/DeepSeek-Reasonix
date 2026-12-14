package desktopremote

// tl2188r5 S1c Manager pins: the explorer's paged listing surface passes the
// aligned page size (400, = frontend REMOTE_TREE_CHUNK_SIZE from tl2199r2),
// maps done/entries 1:1, and CloseDirListing routes to the client's
// DirPageClose. Pure fakes — no wire.

import (
	"context"
	"errors"
	"testing"

	"reasonix/internal/remote"
	"reasonix/internal/remote/forward"
	"reasonix/internal/remote/sftpfs"
)

// pagerSeamClient fakes the SSHClient pager seam, recording DirPage calls
// (dir, max) and serving scripted pages.
type pagerSeamClient struct {
	healProbeClient
	dirs   []string
	maxs   []int
	pages  []sftpfsPagedReply
	calls  int
	closed []string
}

type sftpfsPagedReply struct {
	entries []sftpfs.Entry
	done    bool
	err     error
}

func (c *pagerSeamClient) DirPage(_ context.Context, dir string, max int) ([]sftpfs.Entry, bool, error) {
	c.dirs = append(c.dirs, dir)
	c.maxs = append(c.maxs, max)
	i := c.calls
	c.calls++
	if i >= len(c.pages) {
		return nil, true, nil
	}
	r := c.pages[i]
	return r.entries, r.done, r.err
}

func (c *pagerSeamClient) DirPageClose(dir string) {
	c.closed = append(c.closed, dir)
}

// TestListDirPageUsesAlignedPageSizeAndMapsDone pins the 前端对齐哨兵: the
// Manager requests exactly remoteListPageSize (400) entries per page —
// one wire page lands as one frontend paint block (tl2199r2). Red property:
// someone decoupling the backend page size from the frontend chunk breaks
// the one-page-one-block alignment this pin guards.
func TestListDirPageUsesAlignedPageSizeAndMapsDone(t *testing.T) {
	probe := &pagerSeamClient{
		pages: []sftpfsPagedReply{
			{entries: []sftpfs.Entry{
				{Name: "a.txt", Path: "./a.txt", IsDir: false, Size: 3, ModTime: 1700000000},
			}, done: false},
			{entries: []sftpfs.Entry{
				{Name: "b", Path: "./b", IsDir: true},
			}, done: true},
		},
	}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	page, err := m.ListDirPage(context.Background(), "nas", ".")
	if err != nil {
		t.Fatalf("ListDirPage: %v", err)
	}
	if got := probe.maxs[0]; got != remoteListPageSize {
		t.Fatalf("page max = %d, want %d (backend page size must stay aligned with the frontend REMOTE_TREE_CHUNK_SIZE)", got, remoteListPageSize)
	}
	if remoteListPageSize != 400 {
		t.Fatalf("remoteListPageSize = %d, want 400 (the tl2199r2 alignment contract)", remoteListPageSize)
	}
	if page.Done || len(page.Entries) != 1 || page.Entries[0].Name != "a.txt" || page.Entries[0].Size != 3 || page.Entries[0].MtimeUnix != 1700000000 {
		t.Fatalf("page mapping wrong: %+v", page)
	}

	page2, err := m.ListDirPage(context.Background(), "nas", ".")
	if err != nil {
		t.Fatalf("ListDirPage 2: %v", err)
	}
	if !page2.Done || len(page2.Entries) != 1 || page2.Entries[0].Name != "b" || !page2.Entries[0].IsDir {
		t.Fatalf("page 2 mapping wrong: %+v", page2)
	}
}

// TestListDirPageSurfacesError pins the failure contract: a pager error
// returns to the caller verbatim (frontend retry re-arms a fresh pager) and
// lands an op log line — no heal/poke detour on the pager path.
func TestListDirPageSurfacesError(t *testing.T) {
	probe := &pagerSeamClient{
		pages: []sftpfsPagedReply{
			{err: errors.New("sftpfs: boom")},
		},
	}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	_, err := m.ListDirPage(context.Background(), "nas", ".")
	if err == nil || err.Error() != "sftpfs: boom" {
		t.Fatalf("ListDirPage error = %v, want the pager error verbatim", err)
	}
}

// TestCloseDirListingRoutesToClient pins the collapse seam: CloseDirListing
// forwards the path to the client's DirPageClose (releases the server-side
// handle early).
func TestCloseDirListingRoutesToClient(t *testing.T) {
	probe := &pagerSeamClient{}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	m.CloseDirListing("nas", "./big")
	if len(probe.closed) != 1 || probe.closed[0] != "./big" {
		t.Fatalf("DirPageClose calls = %v, want [./big]", probe.closed)
	}
}

// Compile-time SSHClient satisfaction check for the fake.
var _ SSHClient = (*pagerSeamClient)(nil)

// Silence unused imports when the fake embeds healProbeClient (which pulls
// these in for its own methods).
var (
	_ = remote.ExecResult{}
	_ = forward.NewSet
)
