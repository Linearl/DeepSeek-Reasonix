package desktopremote

// tl2188r3 round-trip and regression pins for the Fast+Resilient directory
// listing (WinSCP-mapped): huge listings succeed slowly instead of failing,
// listing issues zero per-entry Stat requests, and interrupted listings
// deliver the received prefix instead of an error card. Runs against the
// in-process sshtest server with workdir-relative "." paths (Windows-green,
// same nuance as the tl2188 heal pins).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// createPlainFiles populates dir with n regular files named f%06d.txt.
func createPlainFiles(t *testing.T, dir string, n int) {
	t.Helper()
	for i := range n {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("f%06d.txt", i)))
		if err != nil {
			t.Fatalf("create file %d: %v", i, err)
		}
		_, _ = f.WriteString("x")
		_ = f.Close()
	}
}

// TestSFTPFSListLargeDirectorySucceeds pins acceptance 1: a >10K-entry
// directory lists completely (slow but success — the WinSCP resilience
// semantics) and the Manager surface delivers all of it with the large-form
// observation line in the log.
func TestSFTPFSListLargeDirectorySucceeds(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	const want = 12000
	createPlainFiles(t, root, want)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	fs := dialHealFS(t, srv)
	start := time.Now()
	entries, err := fs.List(context.Background(), ".")
	if err != nil {
		t.Fatalf("List of %d-entry directory: %v", want, err)
	}
	if len(entries) != want {
		t.Fatalf("entries = %d, want %d", len(entries), want)
	}
	t.Logf("listed %d entries in %v", len(entries), time.Since(start))

	// The Manager surface (explorer path) delivers the same listing with the
	// large-form observation line.
	buf := captureSlogRemote(t)
	probe := &healProbeClient{fs: fs}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})
	remote, err := m.ListDir(context.Background(), "nas", ".")
	if err != nil {
		t.Fatalf("ListDir of %d-entry directory: %v", want, err)
	}
	if len(remote) != want {
		t.Fatalf("ListDir entries = %d, want %d", len(remote), want)
	}
	logs := buf.String()
	for _, wantSub := range []string{"remote: dir listing delivered", "entries=12000", "partial=false"} {
		if !strings.Contains(logs, wantSub) {
			t.Fatalf("large-listing observation log missing %q in:\n%s", wantSub, logs)
		}
	}
}

// TestSFTPFSListIssuesNoStatRequests pins red证①: listing must issue zero
// Stat/Lstat/Readlink requests — every entry's attrs come from the READDIR
// replies (tl2188r3 removed the per-symlink serial Stat; WinSCP
// SftpFileSystem.cpp:626-824 parses attrs in place). Re-adding the serial
// Stat turns this red (the directory contains symlinks precisely so the
// regression fires). Symlink dir-ness is lazy: link entries report
// Symlink=true / IsDir=false and resolve when actually entered.
func TestSFTPFSListIssuesNoStatRequests(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	mustWrite := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	mustWrite("a.txt", "a")
	mustWrite("b.txt", "b")
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Symlinks are load-bearing for this pin (a regression to serial Stat
	// only fires on symlink entries): fail loudly if the environment cannot
	// create them — never silently skip the guard.
	if err := os.Symlink("a.txt", filepath.Join(root, "link-file")); err != nil {
		t.Fatalf("symlink unsupported in this environment, red证① cannot run: %v", err)
	}
	if err := os.Symlink("sub", filepath.Join(root, "link-dir")); err != nil {
		t.Fatalf("symlink unsupported in this environment, red证① cannot run: %v", err)
	}

	var mu sync.Mutex
	counts := map[byte]int{}
	srv := sshtest.Start(t, sshtest.Options{
		Password: "x",
		SFTPRoot: root,
		OnSFTPRequest: func(typ byte) {
			mu.Lock()
			defer mu.Unlock()
			counts[typ]++
		},
	})

	fs := dialHealFS(t, srv)
	entries, err := fs.List(context.Background(), ".")
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	mu.Lock()
	statFamily := counts[sshtest.FxpStat] + counts[sshtest.FxpLstat] + counts[sshtest.FxpReadlink]
	readdirs := counts[sshtest.FxpReaddir]
	opendirs := counts[sshtest.FxpOpendir]
	mu.Unlock()
	if statFamily != 0 {
		t.Fatalf("listing issued %d Stat/Lstat/Readlink requests (counts=%v), want 0 — per-entry serial Stat regressed", statFamily, counts)
	}
	if opendirs == 0 || readdirs == 0 {
		t.Fatalf("listing did not go through READDIR (opendir=%d readdir=%d)", opendirs, readdirs)
	}

	byName := map[string]sftpfs.Entry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if e := byName["link-file"]; !e.Symlink || e.IsDir {
		t.Fatalf("link-file = symlink=%v isDir=%v, want symlink=true isDir=false (lazy dir-ness)", e.Symlink, e.IsDir)
	}
	if e := byName["link-dir"]; !e.Symlink || e.IsDir {
		t.Fatalf("link-dir = symlink=%v isDir=%v, want symlink=true isDir=false (lazy dir-ness; pre-R3 this Stat'ed to true)", e.Symlink, e.IsDir)
	}
	if e := byName["sub"]; !e.IsDir {
		t.Fatalf("sub not reported as dir")
	}
	if e := byName["a.txt"]; e.Symlink || e.IsDir {
		t.Fatalf("a.txt misclassified: symlink=%v isDir=%v", e.Symlink, e.IsDir)
	}
}

// TestWorkspaceListTimeoutFloorPinned pins red证②'s constant face: the list
// deadline must never come back down to the old 10s hard-kill (the sole true
// killer of huge NAS listings — 线A §2.5).
func TestWorkspaceListTimeoutFloorPinned(t *testing.T) {
	if workspaceListTimeout < time.Minute {
		t.Fatalf("workspaceListTimeout = %v — back in hard-kill territory (pre-R3: 10s); slow-but-flowing NAS listings die again", workspaceListTimeout)
	}
}

// TestListDirSlowTransferSurvivesExtendedDeadline pins red证② functionally:
// a transfer whose readdir reply arrives at 18s — beyond the OLD 10s
// deadline AND beyond it plus the 5s flush grace — must still complete.
// Both hard-kill reverts turn this red: shrinking the constant back to 10s
// (deadline+grace expire at ~15s, error) and removing the awaitList flush
// (abandon at 10s, error). The constant-only revert is additionally caught
// in 0s by TestWorkspaceListTimeoutFloorPinned.
func TestListWorkspaceDirSlowTransferSurvivesExtendedDeadline(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	createPlainFiles(t, root, 2) // one READDIR batch → exactly one delayed reply
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root, SlowReaddir: 18 * time.Second})

	buf := captureSlogRemote(t)
	probe := &healProbeClient{fs: dialHealFS(t, srv)}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	start := time.Now()
	entries, err := m.ListWorkspaceDir(context.Background(), "nas", ".", "")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("slow-but-flowing listing must complete, got error after %v: %v (a 10s deadline + flush grace would kill here)", elapsed, err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if elapsed < 10*time.Second {
		t.Fatalf("transfer completed in %v — the 18s reply delay did not engage, pin proves nothing", elapsed)
	}
	if logs := buf.String(); strings.Contains(logs, "remote: file op failed") {
		t.Fatalf("slow transfer must not log a failure line:\n%s", logs)
	}
}

// cancelSoon cancels ctx after d — the navigation-away simulation.
func cancelSoon(d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(d); cancel() }()
	return ctx, cancel
}

// TestListWorkspaceDirDeliversPartialOnCancel pins red证③ at the workspace
// surface: canceling mid-transfer delivers the entries received so far with
// a nil error (no error card) plus the partial observation line — the
// pre-R3 shape (discard everything, surface the cancel as an error) is red.
func TestListWorkspaceDirDeliversPartialOnCancel(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	createPlainFiles(t, root, 2000)
	// 2000 entries ≈ 16 READDIR batches (128/reply, pkg/sftp server batching);
	// 300ms per reply ⇒ ~5s of transfer, cancel lands well inside it but long
	// after the first replies have landed.
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root, SlowReaddir: 300 * time.Millisecond})

	buf := captureSlogRemote(t)
	probe := &healProbeClient{fs: dialHealFS(t, srv)}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	ctx, cancel := cancelSoon(time.Second)
	defer cancel()
	entries, err := m.ListWorkspaceDir(ctx, "nas", ".", "")
	if err != nil {
		t.Fatalf("canceled listing must deliver the received prefix, got error: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("canceled listing delivered zero entries — partial delivery regressed")
	}
	t.Logf("delivered %d of 2000 entries after cancel", len(entries))
	logs := buf.String()
	if !strings.Contains(logs, "remote: dir listing delivered") || !strings.Contains(logs, "partial=true") {
		t.Fatalf("partial observation line missing in:\n%s", logs)
	}
	if strings.Contains(logs, "remote: file op failed") {
		t.Fatalf("partial delivery must not log a failure line:\n%s", logs)
	}
}

// TestListDirDeliversPartialOnCancel pins red证③ at the explorer surface
// (the op=list_dir path from the production error cards).
func TestListDirDeliversPartialOnCancel(t *testing.T) {
	root := filepath.ToSlash(t.TempDir())
	createPlainFiles(t, root, 2000)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root, SlowReaddir: 300 * time.Millisecond})

	buf := captureSlogRemote(t)
	probe := &healProbeClient{fs: dialHealFS(t, srv)}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	ctx, cancel := cancelSoon(time.Second)
	defer cancel()
	entries, err := m.ListDir(ctx, "nas", ".")
	if err != nil {
		t.Fatalf("canceled listing must deliver the received prefix, got error: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("canceled listing delivered zero entries — partial delivery regressed")
	}
	t.Logf("delivered %d of 2000 entries after cancel", len(entries))
	logs := buf.String()
	if !strings.Contains(logs, "remote: dir listing delivered") || !strings.Contains(logs, "partial=true") {
		t.Fatalf("partial observation line missing in:\n%s", logs)
	}
}

// partialListFake overrides List on the shared fake to return a received
// prefix plus sftpfs.ErrPartial — the sftpfs.List partial contract.
type partialListFake struct {
	*fakeWorkspaceSFTP
	entries []sftpfs.Entry
	err     error
}

func (f *partialListFake) List(context.Context, string) ([]sftpfs.Entry, error) {
	return f.entries, f.err
}

// TestListWorkspaceDirWithFSPreservesPartialPrefix pins the propagation
// seam: skip rules and ordering run on the received prefix and the
// ErrPartial marker travels to the caller unchanged (ListWorkspaceDir's
// delivery branch depends on both).
func TestListWorkspaceDirWithFSPreservesPartialPrefix(t *testing.T) {
	fake := &partialListFake{
		fakeWorkspaceSFTP: &fakeWorkspaceSFTP{
			realPaths: map[string]string{"/srv/app": "/srv/app"},
		},
		entries: []sftpfs.Entry{
			{Name: "zeta.txt"},
			{Name: "alpha", IsDir: true},
			{Name: "mid.txt"},
		},
		err: fmt.Errorf("%w: %w", sftpfs.ErrPartial, context.Canceled),
	}
	entries, err := listWorkspaceDirWithFS(context.Background(), fake, "/srv/app", "")
	if !errors.Is(err, sftpfs.ErrPartial) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want ErrPartial wrapping the cancel cause", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want the received 3 (prefix must not be dropped)", len(entries))
	}
	if entries[0].Name != "alpha" || entries[1].Name != "mid.txt" || entries[2].Name != "zeta.txt" {
		t.Fatalf("partial prefix not ordered dirs-first: %v", entries)
	}
}
