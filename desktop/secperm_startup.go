package main

import (
	"os"
	"path/filepath"

	"reasonix/internal/config"
	"reasonix/internal/secperm"
)

// tl2543 startup check: verify + tighten the four sensitive-object classes
// (protected, exactly user+SYSTEM+Administrators, no inheritance). Best
// effort: failures only WARN and count in secperm, never blocking startup.

// sensitiveObject is one candidate object for the startup check.
type sensitiveObject struct {
	kind string // secperm.Kind* value for the log line
	path string
	dir  bool
}

// sensitiveObjectPaths enumerates the four protected classes from live state.
// Objects that do not exist are skipped (the check verifies what Reasonix
// owns; it never creates objects as a side effect). The credential dir lives
// under the global workspace root (desktop/tabs.go globalWorkspaceRoot), and
// the per-project serve tokens under each registered project's .reasonix dir.
func sensitiveObjectPaths() []sensitiveObject {
	objects := []sensitiveObject{
		{kind: secperm.KindGatewayToken, path: filepath.Join(config.MemoryUserDir(), "gateway-token")},
		{kind: secperm.KindEnvFile, path: config.UserCredentialsPath()},
		{kind: secperm.KindCredentialDir, path: filepath.Join(globalWorkspaceRoot(), "credential"), dir: true},
	}
	for _, root := range projectRootsFromRegistry() {
		if filepath.Clean(root) == "" {
			continue
		}
		objects = append(objects, sensitiveObject{
			kind: secperm.KindServeToken,
			path: filepath.Join(root, ".reasonix", "serve.token"),
		})
	}
	return objects
}

// hardenSensitiveObjects tightens every existing object in the list.
func hardenSensitiveObjects(objects []sensitiveObject) {
	for _, obj := range objects {
		if fi, err := os.Stat(obj.path); err != nil || fi.IsDir() != obj.dir {
			// Missing, or the entry exists with the wrong type (e.g. a file
			// where the credential dir should be): leave it alone either way.
			continue
		}
		if obj.dir {
			secperm.HardenDirBestEffort(obj.kind, obj.path)
		} else {
			secperm.HardenFileBestEffort(obj.kind, obj.path)
		}
	}
}

// hardenSensitiveObjectsAtStartup is the startup hook: enumerate + tighten,
// asynchronously so the cold-start path never waits on ACL work.
func hardenSensitiveObjectsAtStartup() {
	hardenSensitiveObjects(sensitiveObjectPaths())
}
