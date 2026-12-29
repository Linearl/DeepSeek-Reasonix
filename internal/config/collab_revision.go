package config

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
)

// CollabRevision covers the TOML inputs of the agent settings used during
// a mail pass. Unlike a display cache, size and mtime alone cannot establish
// that an allow/deny list is unchanged. Nothing is cached in this package.
type CollabRevision struct {
	user, projectPath, fallbackPath string
	project, fallback               [sha256.Size]byte
}

// SessionCollabRevision follows LoadForRoot's user/legacy selection and
// project link checks. The last-known-good file matters when user TOML is
// broken. A failed probe disables sharing, never config loading.
func SessionCollabRevision(root string) (CollabRevision, bool) {
	var v CollabRevision
	user, _, err := userAssemblyCacheKey()
	if err != nil {
		return v, false
	}
	v.user = user
	// LoadForRoot validates the primary even when reading a legacy file.
	if primary := userConfigPath(); primary != "" && primary != userConfigLoadPath() {
		if _, err := resolveConfigAccessPath(primary, true); err != nil {
			return v, false
		}
	}
	path, err := resolveConfigAccessPath(filepath.Join(resolveRoot(root), "reasonix.toml"), false)
	if err != nil {
		return v, false
	}
	v.projectPath = path
	v.fallbackPath = LastKnownGoodConfigPath()
	var ok bool
	if v.project, ok = collabFileDigest(path); !ok {
		return v, false
	}
	v.fallback, ok = collabFileDigest(v.fallbackPath)
	return v, ok
}

func collabFileDigest(path string) ([sha256.Size]byte, bool) {
	if path == "" {
		return [sha256.Size]byte{}, true
	}
	if strings.Contains(path, "..") {
		return [sha256.Size]byte{}, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return [sha256.Size]byte{}, os.IsNotExist(err)
	}
	if !info.Mode().IsRegular() {
		return [sha256.Size]byte{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256(b), true
}
