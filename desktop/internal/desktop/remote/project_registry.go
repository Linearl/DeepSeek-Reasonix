package desktopremote

// project_registry.go — tl2083 波3：远端项目 pin 路径解析纯函数自 main
// （remote_project_registry.go）迁入。config 包类型入参，零 main 类型；
// RemoteProjectEntryToView 构造 main 视图类型，留 main（族③候选漂移时同批）。

import (
	"path"
	"strings"

	"reasonix/internal/config"
)

// ResolveOverlappingWorkspace finds the existing pin on the same host that the
// requested workspace should merge into: an exact match wins, then the
// nearest ancestor pin, then the shallowest descendant pin. Remote paths are
// POSIX; "~" and unresolvable relatives simply never overlap (safe default).
func ResolveOverlappingWorkspace(existing []config.RemoteProjectEntry, hostID, workspace string) (string, bool) {
	target := CleanRemoteWorkspace(workspace)
	if target == "" {
		return "", false
	}
	ancestor, ancestorDepth := "", -1
	descendant, descendantDepth := "", 1<<30
	for _, p := range existing {
		if p.HostID != hostID {
			continue
		}
		cand := CleanRemoteWorkspace(p.Workspace)
		if cand == "" {
			continue
		}
		switch {
		case cand == target:
			return p.Workspace, true
		case IsRemoteSubpath(cand, target): // existing pin is an ancestor of the request
			if d := PathDepth(cand); ancestor == "" || d > ancestorDepth {
				ancestor, ancestorDepth = p.Workspace, d
			}
		case IsRemoteSubpath(target, cand): // existing pin is a descendant of the request
			if d := PathDepth(cand); descendant == "" || d < descendantDepth {
				descendant, descendantDepth = p.Workspace, d
			}
		}
	}
	if ancestor != "" {
		return ancestor, true
	}
	return descendant, descendant != ""
}

func CleanRemoteWorkspace(ws string) string {
	ws = strings.TrimSpace(ws)
	if ws == "" || ws == "~" {
		return ws
	}
	return path.Clean(strings.TrimRight(ws, "/"))
}

// IsRemoteSubpath reports parent/child nesting between two cleaned POSIX
// paths; equal paths are deliberately not subpaths of each other.
func IsRemoteSubpath(parent, child string) bool {
	if parent == "/" {
		return strings.HasPrefix(child, "/") && child != "/"
	}
	return strings.HasPrefix(child, parent+"/")
}

func PathDepth(cleaned string) int {
	if cleaned == "" || cleaned == "/" {
		return 0
	}
	return strings.Count(cleaned, "/")
}
