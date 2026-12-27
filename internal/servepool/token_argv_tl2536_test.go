package servepool

// tl2536: the pool hands a spawned serve its token by FILE, never on argv
// (on argv any process-lister reads it). The argv-dump helper snapshots
// argv + the token file's sha256 — never the value itself.

import (
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func runArgvDumpServeHelperTL2536(dumpPath string) {
	var b strings.Builder
	for _, a := range os.Args {
		b.WriteString(a)
		b.WriteByte('\n')
	}
	portFile := ""
	for i := 2; i+1 < len(os.Args); i++ {
		switch os.Args[i] {
		case "--port-file":
			portFile = os.Args[i+1]
		case "--token-file":
			// The real serve would read and hash this file for auth; mirror the
			// read so the test can tell "file carries the right token" from
			// "file unreadable".
			if raw, err := os.ReadFile(os.Args[i+1]); err == nil {
				sum := sha256.Sum256(raw)
				fmt.Fprintf(&b, "token-file-sha256=%x\n", sum)
			} else {
				fmt.Fprintf(&b, "token-file-read-error=%v\n", err)
			}
		}
	}
	// Snapshot BEFORE the port file: once the pool sees the port it may proxy
	// or reap, and the test must never race a half-written dump.
	if err := os.WriteFile(dumpPath, []byte(b.String()), 0o600); err != nil {
		os.Exit(4)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(3)
	}
	if portFile != "" {
		_ = os.WriteFile(portFile, []byte(ln.Addr().String()), 0o600)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
	}
}

var tokenShapedTL2536 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// TestSpawnHandsTokenByFileNotArgv is the fix's red line: the pre-fix spawn
// fails it on the "--token" argv entry. The file-hash twin guards the other
// direction — the child's file carries the pool's in-memory token.
func TestSpawnHandsTokenByFileNotArgv(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dump := filepath.Join(t.TempDir(), "argv.dump")
	t.Setenv("REASONIX_SERVEPOOL_HELPER_TL2536_ARGV_DUMP", dump)
	id := WorkspaceSlug(root)
	m, err := NewManager(Config{
		ReasonixBin:  self, // argv-dump helper mode: binds, writes the port file, stays up
		ProjectRoots: []string{root},
		SpawnTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if err := m.Open(id); err != nil {
		t.Fatalf("Open = %v, want nil", err)
	}

	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("helper did not dump its argv: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")

	m.mu.Lock()
	p := m.projects[id]
	memToken := p.token
	tokenFile := filepath.Join(m.portFileDir(p.root), "serve.token")
	m.mu.Unlock()
	if len(memToken) != 64 {
		t.Fatalf("pool token length = %d, want the 64-hex newToken shape", len(memToken))
	}

	// 1) The secret is not on the command line, in any form.
	for i, a := range lines {
		if a == "--token" {
			t.Fatalf("argv[%d] is --token: the token still rides the command line (pre-fix spawn)", i)
		}
		if a == memToken {
			t.Fatalf("argv[%d] carries the token value itself", i)
		}
		if tokenShapedTL2536.MatchString(a) {
			t.Fatalf("argv[%d] is token-shaped (64 hex) — a secret on argv: %q…", i, a[:8])
		}
	}
	// 2) The file wire is the one that was used, pointed at the pool's file.
	found := false
	for i := 2; i+1 < len(lines); i++ {
		if lines[i] == "--token-file" && lines[i+1] == tokenFile {
			found = true
		}
	}
	if !found {
		t.Fatalf("argv lacks --token-file %q; got %q", tokenFile, lines)
	}
	// 3) Twin: the file the child read holds the pool's token (hashed), so
	// the serve can authenticate with it exactly as --token would have.
	want := fmt.Sprintf("token-file-sha256=%x", sha256.Sum256([]byte(memToken)))
	if !containsLine(lines, want) {
		t.Fatalf("token file read by the child does not hold the pool's in-memory token; snapshot lines=%q", lines)
	}
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}
