package desktopremote

// tl2188 wiring pins: every explorer file op must route through
// SSHClient.WithSFTP so the stale-session heal (supervisor redial + one
// transparent retry on the fresh handle) applies. If an op regresses to a
// direct SFTP()+call, it surfaces the poisoned-handle error and these tests
// go red. The heal mechanics themselves are proven at the client level
// (internal/remote client_tl2188_test.go); here we pin the Manager wiring.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"reasonix/internal/remote"
	"reasonix/internal/remote/forward"
	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// healProbeClient fakes the SSHClient surface for the wiring pins: SFTP()
// always returns the poisoned shared handle, WithSFTP hands the op either the
// healed handle (rebuild succeeded) or — when none exists — the poisoned one
// again (rebuild exhausted), mirroring the real Client's two outcomes.
type healProbeClient struct {
	fs     *sftpfs.FS
	healed *sftpfs.FS
	calls  int
}

func (c *healProbeClient) Exec(context.Context, string) (remote.ExecResult, error) {
	return remote.ExecResult{}, nil
}

func (c *healProbeClient) SFTP() (*sftpfs.FS, error) { return c.fs, nil }

func (c *healProbeClient) WithSFTP(_ context.Context, fn func(*sftpfs.FS) error) error {
	c.calls++
	if c.healed != nil {
		return fn(c.healed)
	}
	return fn(c.fs)
}

func (c *healProbeClient) Start(context.Context) error               { return nil }
func (c *healProbeClient) Close() error                              { return nil }
func (c *healProbeClient) Subscribe(func(remote.StatusEvent)) func() { return func() {} }
func (c *healProbeClient) Forwards() *forward.Set                    { return forward.NewSet(nil) }

// tl2188r5: pager surface is unused by the heal-retry pins; the fake only
// needs to satisfy the SSHClient interface.
func (c *healProbeClient) DirPage(ctx context.Context, dir string, max int) ([]sftpfs.Entry, bool, error) {
	return nil, true, errors.New("healProbeClient: DirPage unused in test")
}
func (c *healProbeClient) DirPageClose(dir string) {}
func (c *healProbeClient) KillerDirDeadline(dir string) (time.Time, bool) {
	return time.Time{}, false
}

// dialHealFS opens one independent SSH connection with its own SFTP subsystem
// channel. Listings use "." (the SFTPRoot workdir): SFTP servers treat
// non-slash paths as workdir-relative, and a Windows drive path would be
// misjoined (same harness nuance as the client-level tl2188 tests).
func dialHealFS(t *testing.T, srv *sshtest.Server) *sftpfs.FS {
	t.Helper()
	cfg := &ssh.ClientConfig{
		User:            "heal",
		Auth:            []ssh.AuthMethod{ssh.Password("x")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
	cl, err := ssh.Dial("tcp", srv.Addr, cfg)
	if err != nil {
		t.Fatalf("ssh dial: %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	fs, err := sftpfs.New(cl)
	if err != nil {
		t.Fatalf("sftp new: %v", err)
	}
	return fs
}

func healTestRoot(t *testing.T) string {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	if err := os.MkdirAll(root+"/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestListDirRoutesThroughStaleHeal(t *testing.T) {
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	poisoned := dialHealFS(t, srv)
	// Inject the tl2188 stale-session state server-side, then open a fresh
	// SFTP channel for the healed handle.
	srv.KillSFTPSessions()
	healed := dialHealFS(t, srv)

	buf := captureSlogRemote(t)
	probe := &healProbeClient{fs: poisoned, healed: healed}
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	entries, err := m.ListDir(context.Background(), "nas", ".")
	if err != nil {
		t.Fatalf("ListDir did not ride out the stale session: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("healed listing came back empty")
	}
	if probe.calls != 1 {
		t.Fatalf("WithSFTP calls = %d, want 1 (op must route through the heal seam)", probe.calls)
	}
	if logs := buf.String(); strings.Contains(logs, "remote: file op failed") {
		t.Fatalf("healed op must not log a failure line:\n%s", logs)
	}
}

func TestListDirSurfacesErrorWhenHealExhausted(t *testing.T) {
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	poisoned := dialHealFS(t, srv)
	srv.KillSFTPSessions()

	buf := captureSlogRemote(t)
	probe := &healProbeClient{fs: poisoned} // no healed handle: rebuild exhausted
	m := newLoggedManager()
	m.SetManagedHostForTest("nas", &ManagedHost{Client: probe})

	_, err := m.ListDir(context.Background(), "nas", ".")
	if err == nil {
		t.Fatal("expected the poisoned listing to surface when the heal is exhausted")
	}
	if !sftpfs.IsConnLost(err) {
		t.Fatalf("want the connection-lost family back, got %v", err)
	}
	if probe.calls != 1 {
		t.Fatalf("WithSFTP calls = %d, want 1 (failure path must still consult the heal seam)", probe.calls)
	}
	logs := buf.String()
	for _, want := range []string{"op=list_dir", "host=nas", "error=\"connection lost"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("failure log missing %q in:\n%s", want, logs)
		}
	}
}
