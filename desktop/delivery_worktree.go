package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/workspacelease"
	"reasonix/internal/worktree"
)

var (
	inspectDeliveryWorktree  = worktree.Inspect
	createDeliveryWorktree   = worktree.Create
	rollbackDeliveryWorktree = worktree.RollbackCreate
)

// IsolatedWorktreeOpenResult is returned after an isolated Git workspace has
// been created and opened as a normal Reasonix project.
type IsolatedWorktreeOpenResult struct {
	WorkspaceRoot  string  `json:"workspaceRoot"`
	WorktreeRoot   string  `json:"worktreeRoot"`
	SourceRoot     string  `json:"sourceRoot"`
	Branch         string  `json:"branch"`
	SourceDirty    bool    `json:"sourceDirty"`
	SourceRevision string  `json:"sourceRevision,omitempty"`
	TaskID         string  `json:"taskId,omitempty"`
	ConversationID string  `json:"conversationId,omitempty"`
	Tab            TabMeta `json:"tab"`
}

// DeliveryWorktreeOpenResult is the deprecated alias of
// IsolatedWorktreeOpenResult kept bound for one compatibility version.
type DeliveryWorktreeOpenResult = IsolatedWorktreeOpenResult









var (
	inspectWorktreeMerge  = worktree.InspectMerge
	mergeWorktreeBack     = worktree.MergeBack
	finalizeWorktreeMerge = worktree.FinalizeMerge
	removeWorktreeProject = removeProject
)

// MergeWorktreeBackRequest binds a merge to the exact inspection the user
// confirmed. WorkspaceRoot is always resolved from TabID by the backend.
type MergeWorktreeBackRequest struct {
	TabID                      string `json:"tabId"`
	ExpectedTargetBranch       string `json:"expectedTargetBranch"`
	ExpectedTargetHead         string `json:"expectedTargetHead"`
	ExpectedWorktreeHead       string `json:"expectedWorktreeHead"`
	ExpectedWorktreeStateToken string `json:"expectedWorktreeStateToken"`
	AutoCommitDirty            bool   `json:"autoCommitDirty"`
}

// CloseMergedWorktreeTabRequest binds the lifecycle handoff to both the source
// and worktree identities observed by the frontend after navigation.
type CloseMergedWorktreeTabRequest struct {
	TabID                 string `json:"tabId"`
	WorktreeRoot          string `json:"worktreeRoot"`
	SourceTabID           string `json:"sourceTabId"`
	SourceRoot            string `json:"sourceRoot"`
	NavigationIntentToken string `json:"navigationIntentToken"`
}

type CloseMergedWorktreeTabResult struct {
	Closed     bool `json:"closed"`
	Idempotent bool `json:"idempotent"`
}























func mergeActivityActive(status string) bool {
	switch strings.TrimSpace(status) {
	case topicStatusThinking, topicStatusStreaming, topicStatusWaitingConfirmation, topicStatusBackgroundJob:
		return true
	default:
		return false
	}
}



func canonicalMergeRuntimeRoots(roots ...string) ([]string, error) {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(roots))
	for _, root := range roots {
		key, err := canonicalRuntimeRootErr(root)
		if err != nil {
			return nil, fmt.Errorf("resolve merge runtime identity: %w", err)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("merge runtime identity is empty")
	}
	sort.Strings(out)
	return out, nil
}



func canonicalRootOverlapsAny(candidate string, roots []string) bool {
	for _, root := range roots {
		if pathWithinCanonicalWorktree(candidate, root) || pathWithinCanonicalWorktree(root, candidate) {
			return true
		}
	}
	return false
}





func mergeRuntimeBlockersError(blockers []worktree.MergeBlocker) error {
	messages := make([]string, 0, len(blockers))
	for _, blocker := range blockers {
		messages = append(messages, blocker.Message)
	}
	return fmt.Errorf("merge runtime admission blocked: %s", strings.Join(messages, "; "))
}



func holdWorktreeMergeLeases(parent context.Context, roots ...string) (func(), error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	release, err := workspacelease.HoldWriteRoots(ctx, config.WorkspaceLeaseDir(), roots...)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("wait for merge workspace lease: %w", err)
	}
	return func() { release(); cancel() }, nil
}



func pathWithinWorktree(path, worktreeRoot string) bool {
	pathKey := canonicalRuntimeRoot(path)
	rootKey := canonicalRuntimeRoot(worktreeRoot)
	if pathKey == "" || rootKey == "" {
		return false
	}
	if pathKey == rootKey {
		return true
	}
	rel, err := filepath.Rel(rootKey, pathKey)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func canonicalRuntimeRoot(root string) string {
	canonical, _ := canonicalRuntimeRootErr(root)
	return canonical
}

func canonicalRuntimeRootErr(root string) (string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	root = strings.TrimSpace(root)
	if root == "" {
		return "", fmt.Errorf("workspace root is empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	probe := filepath.Clean(abs)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(probe, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", probe)
	}
	suffix := []string{}
	var probeInfo os.FileInfo
	for {
		if info, statErr := os.Lstat(probe); statErr == nil {
			probeInfo = info
			break
		} else if !os.IsNotExist(statErr) {
			return "", statErr
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		suffix = append(suffix, filepath.Base(probe))
		probe = parent
	}
	if resolved, resolveErr := filepath.EvalSymlinks(probe); resolveErr == nil {
		probe = resolved
	} else if errors.Is(resolveErr, os.ErrNotExist) && probeInfo != nil && probeInfo.Mode()&os.ModeSymlink != 0 {
		target, readErr := os.Readlink(probe)
		if readErr != nil {
			return "", readErr
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(probe), target)
		}
		probe, readErr = canonicalRuntimeRootErr(filepath.Clean(target))
		if readErr != nil {
			return "", readErr
		}
	} else if !os.IsNotExist(resolveErr) {
		return "", resolveErr
	}
	for _, component := range slices.Backward(suffix) {
		probe = filepath.Join(probe, component)
	}
	return workspacelease.CanonicalWorkspace(probe)
}



func pathWithinCanonicalWorktree(pathKey, worktreeKey string) bool {
	if pathKey == "" || worktreeKey == "" {
		return false
	}
	if pathKey == worktreeKey {
		return true
	}
	rel, err := filepath.Rel(worktreeKey, pathKey)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}












