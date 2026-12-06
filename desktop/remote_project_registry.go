package main

import (
	"path"
	"strings"

	"reasonix/internal/config"
)



// resolveOverlappingWorkspace finds the existing pin on the same host that the
// requested workspace should merge into: an exact match wins, then the
// nearest ancestor pin, then the shallowest descendant pin. Remote paths are
// POSIX; "~" and unresolvable relatives simply never overlap (safe default).
func resolveOverlappingWorkspace(existing []config.RemoteProjectEntry, hostID, workspace string) (string, bool) {
	target := cleanRemoteWorkspace(workspace)
	if target == "" {
		return "", false
	}
	ancestor, ancestorDepth := "", -1
	descendant, descendantDepth := "", 1<<30
	for _, p := range existing {
		if p.HostID != hostID {
			continue
		}
		cand := cleanRemoteWorkspace(p.Workspace)
		if cand == "" {
			continue
		}
		switch {
		case cand == target:
			return p.Workspace, true
		case isRemoteSubpath(cand, target): // existing pin is an ancestor of the request
			if d := pathDepth(cand); ancestor == "" || d > ancestorDepth {
				ancestor, ancestorDepth = p.Workspace, d
			}
		case isRemoteSubpath(target, cand): // existing pin is a descendant of the request
			if d := pathDepth(cand); descendant == "" || d < descendantDepth {
				descendant, descendantDepth = p.Workspace, d
			}
		}
	}
	if ancestor != "" {
		return ancestor, true
	}
	return descendant, descendant != ""
}

func cleanRemoteWorkspace(ws string) string {
	ws = strings.TrimSpace(ws)
	if ws == "" || ws == "~" {
		return ws
	}
	return path.Clean(strings.TrimRight(ws, "/"))
}

// isRemoteSubpath reports parent/child nesting between two cleaned POSIX
// paths; equal paths are deliberately not subpaths of each other.
func isRemoteSubpath(parent, child string) bool {
	if parent == "/" {
		return strings.HasPrefix(child, "/") && child != "/"
	}
	return strings.HasPrefix(child, parent+"/")
}

func pathDepth(cleaned string) int {
	if cleaned == "" || cleaned == "/" {
		return 0
	}
	return strings.Count(cleaned, "/")
}



func remoteProjectEntryToView(p config.RemoteProjectEntry) RemoteProjectView {
	return RemoteProjectView{HostID: p.HostID, Workspace: p.Workspace, Title: p.Title}
}


