package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"reasonix/internal/secperm"
)

// tl2543 fixtures live entirely in t.TempDir(); every "token" is the fake
// placeholder from the secperm tests. Nothing here touches the real
// %APPDATA%\reasonix objects.
const fakeServeToken = "test-token-not-a-real-credential"

func writeFileRaw(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The startup orchestration must tighten every existing object and silently
// skip missing ones, returning normally either way (降级：不 panic、照常返回).
func TestHardenSensitiveObjectsTightensAndSkipsMissing(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows DACL assertion")
	}
	root := t.TempDir()
	gateway := filepath.Join(root, "gateway-token")
	env := filepath.Join(root, ".env")
	credDir := filepath.Join(root, "credential")
	writeFileRaw(t, gateway, fakeServeToken)
	writeFileRaw(t, env, "PROVIDER_KEY=placeholder\n")
	if err := os.MkdirAll(credDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileRaw(t, filepath.Join(credDir, "sample.env"), "PROVIDER_KEY=placeholder\n")
	projectRoot := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(projectRoot, ".reasonix"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileRaw(t, filepath.Join(projectRoot, ".reasonix", "serve.token"), fakeServeToken)

	objects := []sensitiveObject{
		{kind: secperm.KindGatewayToken, path: gateway},
		{kind: secperm.KindEnvFile, path: env},
		{kind: secperm.KindCredentialDir, path: credDir, dir: true},
		{kind: secperm.KindServeToken, path: filepath.Join(projectRoot, ".reasonix", "serve.token")},
		// Missing entries must be skipped without failing the run.
		{kind: secperm.KindGatewayToken, path: filepath.Join(root, "not-there")},
		{kind: secperm.KindServeToken, path: filepath.Join(root, "no-such-project", ".reasonix", "serve.token")},
	}

	hardenSensitiveObjects(objects) // must return normally

	// Every surviving object now satisfies the contract: a second Harden pass
	// must be a no-op (changed=false), which is exactly how the startup check
	// stays read-only for compliant objects.
	for _, obj := range objects {
		if _, err := os.Stat(obj.path); err != nil {
			continue // skipped fixtures
		}
		var changed bool
		var err error
		if obj.dir {
			changed, err = secperm.HardenDir(obj.path)
		} else {
			changed, err = secperm.HardenFile(obj.path)
		}
		if err != nil {
			t.Fatalf("%s (%s): second pass: %v", obj.kind, obj.path, err)
		}
		if changed {
			t.Fatalf("%s (%s): still not compliant after the startup pass", obj.kind, obj.path)
		}
	}
	// The credential dir's stored file must have inherited the new grants via
	// the directory's inheritable ACEs.
	assertChildInheritsProtectedGrants(t, filepath.Join(credDir, "sample.env"))
}

// sensitiveObjectPaths builds its list from live state; with everything
// missing it must not touch anything or fail.
func TestSensitiveObjectPathsHandlesEmptyState(t *testing.T) {
	objects := sensitiveObjectPaths()
	for _, obj := range objects {
		if obj.path == "" {
			t.Fatalf("%s: empty path in the startup object list", obj.kind)
		}
	}
	hardenSensitiveObjects(objects) // none of these exist in a bare test env
}

// The desktop gateway-token write path must leave the file compliant
// (t.TempDir() path only, placeholder token value).
func TestWriteGatewayTokenFileHardensACL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway-token")
	writeGatewayTokenFile(path, "test-token-not-a-real-credential")
	changed, err := secperm.HardenFile(path)
	if err != nil {
		t.Fatalf("verify pass: %v", err)
	}
	if changed {
		t.Fatal("gateway-token not compliant after writeGatewayTokenFile")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "test-token-not-a-real-credential" {
		t.Fatalf("token content changed by the ACL pass: err=%v content=%q", err, string(b))
	}
}
