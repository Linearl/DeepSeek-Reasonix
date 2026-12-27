package servepool

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/secperm"
)

// tl2543: the spawn-time serve token write must leave the file in the
// protected state (and must never fail the spawn when hardening does). The
// fixture is a t.TempDir project tree with a placeholder token.
func TestWriteServeTokenFileHardensACL(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), ".reasonix", "serve.token")
	// spawn creates the port dir itself (servepool.go MkdirAll) before calling
	// writeServeTokenFile; mirror that sequence here.
	if err := os.MkdirAll(filepath.Dir(tokenFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeServeTokenFile(tokenFile, "test-token-not-a-real-credential"); err != nil {
		t.Fatalf("writeServeTokenFile: %v", err)
	}
	// A compliant file makes the next harden pass a no-op; a non-compliant
	// one would rewrite it (changed=true), so this doubles as the compliance
	// assertion without re-implementing the ACL probe here.
	changed, err := secperm.HardenFile(tokenFile)
	if err != nil {
		t.Fatalf("verify pass: %v", err)
	}
	if changed {
		t.Fatal("serve.token not compliant after writeServeTokenFile")
	}
	if b, err := os.ReadFile(tokenFile); err != nil || string(b) != "test-token-not-a-real-credential" {
		t.Fatalf("token content changed by the ACL pass: err=%v content=%q", err, string(b))
	}
}

// 对偶：写入前把文件造坏（继承型）也必须在写入路径上被收紧——spawn 对已存在
// 的旧令牌文件做覆盖写时同样生效。
func TestWriteServeTokenFileRepairsInheritedToken(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), ".reasonix", "serve.token")
	if err := os.MkdirAll(filepath.Dir(tokenFile), 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-existing inherited token file (the pre-fix on-disk state).
	if err := os.WriteFile(tokenFile, []byte("old-not-real"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeServeTokenFile(tokenFile, "test-token-not-a-real-credential"); err != nil {
		t.Fatalf("writeServeTokenFile: %v", err)
	}
	changed, err := secperm.HardenFile(tokenFile)
	if err != nil {
		t.Fatalf("verify pass: %v", err)
	}
	if changed {
		t.Fatal("overwritten serve.token still not compliant after writeServeTokenFile")
	}
}
