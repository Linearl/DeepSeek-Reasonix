package cli

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/secperm"
)

// tl2543: the CLI's gateway-token write path gets the same protected ACL redo
// as the desktop's. Explicit t.TempDir() path only — never the real token
// file — and a placeholder token value.
func TestWriteGatewayTokenFileCLIHardensACL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway-token")
	writeGatewayTokenFileCLI(path, "test-token-not-a-real-credential")
	changed, err := secperm.HardenFile(path)
	if err != nil {
		t.Fatalf("verify pass: %v", err)
	}
	if changed {
		t.Fatal("gateway-token not compliant after writeGatewayTokenFileCLI")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "test-token-not-a-real-credential" {
		t.Fatalf("token content changed by the ACL pass: err=%v content=%q", err, string(b))
	}
}
