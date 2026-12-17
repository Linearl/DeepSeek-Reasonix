package main

import (
	"os"
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
)

func parentSessionPathForTodoDismissal(sessionPath string) string {
	meta, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		return ""
	}
	parentID := strings.TrimSpace(meta.ParentID)
	if !safeTodoDismissalParentID(parentID) || parentID == agent.BranchID(sessionPath) {
		return ""
	}
	dir := filepath.Clean(filepath.Dir(sessionPath))
	candidate := filepath.Join(dir, parentID+".jsonl")
	if filepath.Dir(filepath.Clean(candidate)) != dir {
		return ""
	}
	return candidate
}

func safeTodoDismissalParentID(parentID string) bool {
	if parentID == "" || parentID == "." || parentID == ".." {
		return false
	}
	return filepath.Base(parentID) == parentID && !strings.ContainsAny(parentID, `/\`)
}

func uniqueExistingSessionPaths(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(path, "..") {
			continue
		}
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		key := agent.CanonicalSessionPath(path)
		if key == "" {
			key = path
		}
		if _, ok := seen[key]; ok {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			if _, metaErr := os.Stat(agent.BranchMetaPath(path)); metaErr != nil {
				continue
			}
		}
		seen[key] = struct{}{}
		out = append(out, path)
	}
	return out
}
