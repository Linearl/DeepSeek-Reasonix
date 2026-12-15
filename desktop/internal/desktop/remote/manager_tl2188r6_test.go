package desktopremote

// tl2188r6 Manager pin: the un-paged ListDir never reaches the shared SFTP
// session for a directory with a live killer verdict.
//
// 定谳 (NAS 取证 20261215): specific paths make the UGREEN sftp-server
// process die on ANY request touching them, taking the whole SFTP channel
// with it. ListDir lists through WithSFTP — the ONE shared channel every
// other directory and the workspace surface depend on — so an OPENDIR on a
// killer path here is exactly the "shared session dies → heal → reconnect →
// refresh-all → re-list" fuel behind the R4 loop. The paged path records
// the verdict (Client.DirPage); this pin guards the other door.
//
// 破坏即红: remove the KillerDirDeadline guard in Manager.ListDir and the
// first assertion goes red twice — the error comes back as a raw
// connection-lost (the shared channel was just killed server-side) instead
// of ErrDirListingUnavailable, and WithSFTP was called (calls != 0).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/remote"
	"reasonix/internal/remote/sshtest"
)

// killerSeamClient is healProbeClient with a scripted verdict table.
type killerSeamClient struct {
	healProbeClient
	killer map[string]bool
}

func (c *killerSeamClient) KillerDirDeadline(dir string) (time.Time, bool) {
	if c.killer[dir] {
		return time.Now().Add(time.Minute), true
	}
	return time.Time{}, false
}

func TestListDirRefusesKillerDirBeforeSharedHandle(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "killer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "killer", "k.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A real server that kills OPENDIR "killer": without the guard the shared
	// handle below is genuinely destroyed by the op under test.
	srv := sshtest.Start(t, sshtest.Options{
		Password:          "x",
		SFTPRoot:          root,
		KillSFTPOnOpenDir: "killer",
	})
	fs := dialHealFS(t, srv)
	probe := &killerSeamClient{
		healProbeClient: healProbeClient{fs: fs},
		killer:          map[string]bool{"killer": true},
	}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})
	ctx := context.Background()

	_, err := m.ListDir(ctx, "nas", "killer")
	if !errors.Is(err, remote.ErrDirListingUnavailable) {
		t.Fatalf("ListDir(killer) err = %v, want ErrDirListingUnavailable (the guard did not intercept before the shared handle)", err)
	}
	if probe.calls != 0 {
		t.Fatalf("WithSFTP calls = %d, want 0 (a killer dir must never be opened on the shared session)", probe.calls)
	}

	// The shared handle is intact: an ordinary listing still goes through
	// WithSFTP and succeeds.
	entries, err := m.ListDir(ctx, "nas", ".")
	if err != nil {
		t.Fatalf("ListDir(.) after refusing killer: %v (shared handle was touched/destroyed)", err)
	}
	if probe.calls != 1 {
		t.Fatalf("WithSFTP calls = %d, want 1 for the ordinary listing", probe.calls)
	}
	if len(entries) != 2 {
		t.Fatalf("ListDir(.) = %v, want 2 entries (a.txt, killer)", entryNames(entries))
	}
}

func entryNames(entries []RemoteDirEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}
