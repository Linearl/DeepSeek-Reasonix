package main

import (
	"path/filepath"
	"strings"

	"reasonix/internal/config"
)

// LegacyWorkbenchDataView is a path-free summary of the files the removed
// Remote Workbench left behind. Mirrors are counted by file; sizes are summed
// recursively. The full paths never cross to the frontend.
type LegacyWorkbenchDataView struct {
	MirrorCount int   `json:"mirrorCount"`
	MirrorBytes int64 `json:"mirrorBytes"`
	TrustFile   bool  `json:"trustFile"`
}

// remoteLegacyWorkbenchMirrorDir is the fixed Reasonix private directory that
// the removed Remote Workbench mirror wrote session snapshots into.
func remoteLegacyWorkbenchMirrorDir() string {
	return filepath.Join(config.MemoryUserDir(), "remote-mirrors")
}

// remoteLegacyWorkbenchTrustPath is the fixed Reasonix private file that held
// per-host Provider authorization for the removed Remote Workbench.
func remoteLegacyWorkbenchTrustPath() string {
	return filepath.Join(config.MemoryUserDir(), "remote-provider-trust.json")
}





// withinReasonixPrivateDir verifies path resolves lexically inside the fixed
// Reasonix private state directory. MemoryUserDir is derived from the same
// env-scoped home the legacy artifacts were written into.
func withinReasonixPrivateDir(path string) bool {
	root := strings.TrimSpace(config.MemoryUserDir())
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, filepath.Clean(path))
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return false
	}
	return true
}
