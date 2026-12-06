package main

import (
	"path/filepath"
	"strings"


	"reasonix/internal/config"
)

// Authorized write-directory management (desktop surface for #9167).
//
// These back the "authorized write directories" panel: querying what a project
// and the active session are currently allowed to write, and adding/removing
// entries. Project-scope writes persist into the project config
// [sandbox].allow_write (via SetProjectWriteAccess); session-scope writes
// apply to the active controller's in-memory session roots.

// WriteDirScope mirrors sandbox.ApprovalScope over the IPC integer boundary.
// Frontend sends 0 for project-level, 1 for session-level.
const (
	writeDirScopeProject = 0
	writeDirScopeSession = 1
)

// AuthorizedWriteDirs is the Wails-facing result for the write-directory
// management panel. It is a single struct (not multiple return values) because
// Wails binds only one value (or value+error); returning three scalars would be
// dropped and the frontend would receive nil.
type AuthorizedWriteDirs struct {
	Project []string `json:"project"`
	Global  []string `json:"global"`
	Session []string `json:"session"`
}

// SessionWriteDirsView is one selectable session in the write-directory panel's
// session picker (#9623): the tab id to target for grants, a display title,
// the session roots that tab's controller currently holds, and whether it is
// the active tab (the picker's default).
type SessionWriteDirsView struct {
	TabID   string   `json:"tabId"`
	Title   string   `json:"title"`
	Session []string `json:"session"`
	Active  bool     `json:"active"`
}















// removeUserAllowWriteDir drops dir from the user-level [sandbox] allow_write
// when it is present there (task 634: the panel's project column must remove
// the entry from whichever level owns it). No-op when the entry is absent or
// the user config cannot be read.
func removeUserAllowWriteDir(dir string) error {
	uc, err := config.LoadUserConfigReadOnly()
	if err != nil || uc == nil {
		return nil // best-effort: project-level removal already landed above
	}
	before := nonNilSlice(uc.AllowWriteRoots())
	kept := make([]string, 0, len(before))
	removed := false
	for _, p := range before {
		if writeDirEqual(p, dir) {
			removed = true
			continue
		}
		kept = append(kept, p)
	}
	if !removed {
		return nil
	}
	return config.SetUserAllowWrite(kept)
}





func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// appendUniq appends extra strings into roots, skipping duplicates.
func appendUniq(roots, extra []string) []string {
	for _, e := range extra {
		if e == "" || containsWriteDir(roots, e) {
			continue
		}
		roots = append(roots, e)
	}
	return roots
}

// projectConfigPathForWriteAccess matches control's helper: workspaceRoot/
// reasonix.toml when a workspace is active, else user config.
func projectConfigPathForWriteAccess(workspaceRoot string) string {
	if workspaceRoot != "" {
		return filepath.Join(workspaceRoot, "reasonix.toml")
	}
	path := config.SourcePath()
	if path == "" {
		path = "reasonix.toml"
	}
	return path
}

func containsWriteDir(roots []string, target string) bool {
	for _, r := range roots {
		if writeDirEqual(r, target) {
			return true
		}
	}
	return false
}

func writeDirEqual(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return a == b
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA == nil && errB == nil {
		return absA == absB
	}
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}


