package remote

// tl2188 stale-SFTP-session self-heal. Production failure shape (绿联 NAS
// sshd): the SFTP subsystem dies while the SSH transport stays up, pkg/sftp
// caches the loss, and every later file op fails instantly with its
// connection-lost family ("connection lost: EOF" at elapsed_ms=0), repeating
// until a manual disconnect/reconnect. These tests inject exactly that state
// server-side (sshtest.KillSFTPSessions: subsystem channels close, transports
// stay up, keepalive is hourly so it cannot intervene) and pin the heal:
// raw shared-handle ops stay poisoned (the red property WithSFTP intercepts),
// WithSFTP forces a supervisor redial and transparently retries once on the
// fresh handle.

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/netclient"
	"reasonix/internal/remote/sftpfs"
	"reasonix/internal/remote/sshtest"
)

// healTestRoot normalizes a temp dir to an all-forward-slash absolute path:
// Win32 accepts those, and it keeps sftpfs's POSIX path.Join from mixing
// separators on Windows (the same harness nuance the sftpfs/bootstrap tests
// document; here the SFTP round-trip itself stays local-path-clean).
func healTestRoot(t *testing.T) string {
	t.Helper()
	root := filepath.ToSlash(t.TempDir())
	if err := os.MkdirAll(root+"/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func healTestClient(t *testing.T, srv *sshtest.Server, dialer netclient.StreamDialer) (*Client, error) {
	t.Helper()
	host, err := ResolveHost(nil, "heal@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:     host,
		HostKeys: managedOnlyPolicy(t, true),
		Auth:     AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		Dialer:   dialer,
		// Keepalive deliberately out of the picture: with an hourly tick only
		// the stale-session poke can drive the reconnect these tests assert.
		Keepalive: KeepalivePolicy{Interval: time.Hour},
		Backoff:   BackoffPolicy{Initial: 5 * time.Millisecond, Max: 50 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, nil
}

// poisonUntilConnLost retries the listing until the poisoned handle reports
// the pkg/sftp connection-lost family. The client-side recv loop notices the
// server-side channel close asynchronously (sub-millisecond in practice), and
// only from then on does pkg/sftp guarantee the family error for new requests.
// Listings use "." (the SFTPRoot workdir): SFTP servers treat non-slash
// paths as workdir-relative, and a Windows drive path would be misjoined.
func poisonUntilConnLost(t *testing.T, fs *sftpfs.FS) {
	t.Helper()
	var last error
	for range 200 {
		_, err := fs.List(context.Background(), ".")
		if sftpfs.IsConnLost(err) {
			return
		}
		last = err
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("stale session never reported the connection-lost family; last error: %v", last)
}

// TestWithSFTPHealsKilledSFTPSession is the tl2188 hard acceptance: injecting
// a stale SFTP session must be intercepted (forced reconnect + one transparent
// retry), never surfaced to the op layer. Without the fix the red step alone
// would be the user-visible failure.
func TestWithSFTPHealsKilledSFTPSession(t *testing.T) {
	buf := captureSlog(t)
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	c, err := healTestClient(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	// Sanity: the healthy shared handle serves the listing.
	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("healthy listing failed: %v", err)
	}

	// Inject the stale-session state: SFTP subsystem channels die, the
	// transport (and the supervisor's Connected view) stays up.
	srv.KillSFTPSessions()

	// Red property: the raw shared handle is poisoned — ops fail fast with
	// the connection-lost family. This is the exact production state the fix
	// must intercept instead of surfacing.
	poisoned, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP after subsystem kill: %v", ferr)
	}
	poisonUntilConnLost(t, poisoned)

	// Heal: WithSFTP classifies the family error, pokes the supervisor, and
	// retries once on the fresh handle — the op layer sees success.
	var entries []sftpfs.Entry
	err = c.WithSFTP(ctx, func(fsys *sftpfs.FS) (err error) {
		entries, err = fsys.List(ctx, ".")
		return err
	})
	if err != nil {
		t.Fatalf("WithSFTP did not heal the stale session: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("healed listing came back empty")
	}
	if got := c.Status(); got.Status != StatusConnected {
		t.Fatalf("status after heal = %v, want connected", got.Status)
	}

	logs := buf.String()
	for _, want := range []string{
		"stale sftp detected",       // 判活动作打点
		"connection lost",           // supervisor 断连打点（poke 驱动）
		"reconnecting",              // 重连打点
		"connection restored",       // 恢复成功 INFO（连接层）
		"recovered after reconnect", // 恢复成功 INFO（操作层）
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log missing %q in:\n%s", want, logs)
		}
	}
}

// TestWithSFTPReturnsOriginalErrorWhenRedialFails pins the bounded-wait side:
// when the forced redial cannot succeed, WithSFTP hands the ORIGINAL stale
// error back after the retry window instead of hanging the caller.
func TestWithSFTPReturnsOriginalErrorWhenRedialFails(t *testing.T) {
	root := healTestRoot(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x", SFTPRoot: root})

	// First dial (the initial connect) succeeds; every later dial fails —
	// models a NAS that killed the subsystem and now refuses reconnects.
	var dials atomic.Int64
	dialer := netclient.DialerFunc(func(ctx context.Context, network, addr string) (net.Conn, error) {
		if dials.Add(1) > 1 {
			return nil, errors.New("tl2188: simulated NAS refusing reconnects")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	})

	c, err := healTestClient(t, srv, dialer)
	if err != nil {
		t.Fatal(err)
	}
	c.staleRetryWindow = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	// Materialize the shared SFTP handle first: SFTP() is lazy, and a handle
	// created after the kill would open a fresh (healthy) subsystem channel.
	if err := c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	}); err != nil {
		t.Fatalf("healthy listing failed: %v", err)
	}

	srv.KillSFTPSessions()
	poisoned, ferr := c.SFTP()
	if ferr != nil {
		t.Fatalf("SFTP after subsystem kill: %v", ferr)
	}
	poisonUntilConnLost(t, poisoned)

	start := time.Now()
	err = c.WithSFTP(ctx, func(fsys *sftpfs.FS) error {
		_, lerr := fsys.List(ctx, ".")
		return lerr
	})
	if !sftpfs.IsConnLost(err) {
		t.Fatalf("want the original stale-session error back, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("bounded wait exceeded: %v", elapsed)
	}
}
