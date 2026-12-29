package config

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// CollabRevision covers the TOML inputs of the agent settings used during
// a mail pass. Unlike a display cache, size and mtime alone cannot establish
// that an allow/deny list is unchanged. Nothing is cached in this package.
type CollabRevision struct {
	Sources                   CollabSources
	projectPath, fallbackPath string
	fallback                  [sha256.Size]byte
}

// CollabSources identifies the two TOML inputs actually merged. The recovery
// file is an invalidation signal only. A recovered config is never reusable.
type CollabSources struct {
	user    string
	project [sha256.Size]byte
}

type collabLoadInputs struct {
	userPath      string
	user, project []byte
	failed        bool
}

func (in *collabLoadInputs) merge(cfg *Config, path string, user bool) (toml.MetaData, error) {
	if in == nil {
		return mergeFileSnapshot(cfg, path)
	}
	raw := &in.project
	if user {
		in.userPath, raw = path, &in.user
	}
	meta, err := mergeFileSnapshotWithRead(cfg, path, tl2390TemplateReader(raw))
	if err != nil && *raw == nil {
		in.failed = true
	}
	return meta, err
}

// LoadForSessionCollab uses the runtime loader. Only reuse a result with
// matching sources and no load warnings. Even malformed bytes can reveal
// a concurrent edit, but a read or migration failure yields no stamp.
func LoadForSessionCollab(root string) (*Config, *CollabSources, error) {
	return loadForSessionCollab(root, runtimeLoadOptions())
}

// LoadForSessionCollabReadOnly skips migrations and credential resolution.
func LoadForSessionCollabReadOnly(root string) (*Config, *CollabSources, error) {
	return loadForSessionCollab(root, loadForRootOptions{})
}

func loadForSessionCollab(root string, opts loadForRootOptions) (*Config, *CollabSources, error) {
	var in collabLoadInputs
	opts.collab = &in
	cfg, err := loadForRoot(root, opts)
	if err != nil || cfg == nil || in.failed {
		return cfg, nil, err
	}
	sources := &CollabSources{user: userAssemblyCacheKeyForContent(in.userPath, in.user)}
	if in.project != nil {
		sources.project = sha256.Sum256(in.project)
	}
	return cfg, sources, nil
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
	v.Sources.user = user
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
	if v.Sources.project, ok = collabFileDigest(path); !ok {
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
