package main

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/i18n"
)

// Session management for the collaboration tool set (task 170).
//
// Both operations are metadata-only: they write the topic-title store and the
// branch-meta sidecar, never the transcript, so they are safe for a session that
// is mid-turn (no writer lease is touched) and need no "close it first" dance.
// Grouping keys off the topic id, so renaming never moves a session out of its
// group and a move never changes how the session is addressed.

// renameCollabSession is the host half of the agent's rename_session tool. It
// reuses the desktop's own rename paths, so every listing surface follows:
//
//   - RenameTopic owns the topic-title store (it also covers catalog-only topics
//     that have no transcript and no open tab) and projects the title into the
//     open tab and the branch-meta sidecar;
//   - RenameSession is the transcript-path entry, used when the session was
//     never filed as a topic.
//
// Both emit the project-tree change, which is what makes the sidebar, search and
// the contact directory agree without a manual refresh.
func (a *App) renameCollabSession(topicID, sessionPath, title string) (agent.RenameSessionResult, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return agent.RenameSessionResult{}, fmt.Errorf("title is required")
	}
	topicID = strings.TrimSpace(topicID)
	sessionPath = strings.TrimSpace(sessionPath)
	result := agent.RenameSessionResult{
		TopicID:     topicID,
		SessionPath: sessionPath,
		Previous:    collabSessionTitle(sessionPath),
		Title:       title,
	}
	if topicID != "" {
		if err := a.RenameTopic(topicID, title); err == nil {
			// 任务780: RenameTopic only writes the topic-facing surfaces (the
			// title store and the sidecar TopicTitle). The contact directory and
			// the sidebar session rows read the sidecar with CustomTitle first
			// (agent.scanAddressable), so a session that ever carried a manual
			// title kept showing the old name while this tool reported
			// listingSynced=true — the 2026-10-11 "rename did not reach the
			// directory" report. Write the CustomTitle through as well; a
			// failure here is reported instead of being swallowed into a
			// truthful-sounding synced flag.
			if sessionPath != "" {
				if err := a.RenameSession(sessionPath, title); err != nil {
					return result, err
				}
			}
			result.ListingSynced = true
			return result, nil
		}
		// Fall through: the topic entry may be gone while the transcript lives on.
	}
	if sessionPath == "" {
		return result, fmt.Errorf("session %q is neither a known topic nor a transcript path", strings.TrimSpace(topicID))
	}
	if err := a.RenameSession(sessionPath, title); err != nil {
		return result, err
	}
	result.ListingSynced = true
	return result, nil
}

// collabSessionTitle reads a session's current display title from the
// branch-meta sidecar with the same precedence the contact directory uses
// (agent.scanAddressable: CustomTitle, then TopicTitle) — 任务780: reporting
// the TopicTitle while the directory shows a CustomTitle made rename_session
// claim a "previousTitle" the user could not see anywhere.
func collabSessionTitle(sessionPath string) string {
	if strings.TrimSpace(sessionPath) == "" {
		return ""
	}
	meta, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		return ""
	}
	if trimmed := strings.TrimSpace(meta.CustomTitle); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(meta.TopicTitle)
}

// moveCollabTopicToGroup is the host half of the agent's move_topic_to_group
// tool. It delegates to MoveTopicToGroup, which removes the session from its
// previous group before filing it into the target one, then publishes the
// metadata revision so the sidebar drops the old row and shows the new one
// immediately (the same signal RenameTopic relies on).
func (a *App) moveCollabTopicToGroup(topicID, sessionPath, scope, workspaceRoot, groupID, groupTitle string) (agent.MoveTopicToGroupResult, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return agent.MoveTopicToGroupResult{}, fmt.Errorf("session is not filed as a topic, so it cannot be grouped")
	}
	scope, root, err := a.collabGroupingTarget(topicID, sessionPath, scope, workspaceRoot)
	if err != nil {
		return agent.MoveTopicToGroupResult{}, err
	}
	group, removed, alreadyFiled, err := a.MoveTopicToGroup(scope, root, topicID, groupID, groupTitle)
	if err != nil {
		return agent.MoveTopicToGroupResult{}, err
	}
	// The sidebar keeps its groups from GetProjectGroups and reloads them when the
	// catalog publishes a metadata revision (reason "metadata"). Emitting the
	// metadata change - not just the tree change - is what makes the moved row
	// leave the old group and appear in the target group without a manual refresh.
	a.emitProjectTreeMetadataChanged()
	return agent.MoveTopicToGroupResult{
		TopicID:      topicID,
		SessionPath:  strings.TrimSpace(sessionPath),
		Scope:        scope,
		ProjectRoot:  root,
		GroupID:      group.ID,
		Group:        group.Title,
		RemovedFrom:  removed,
		AlreadyFiled: alreadyFiled,
	}, nil
}

// collabGroupingTarget normalizes the scope/root a session's groups live under.
//
// Resolution & legacy degradation ladder (tl1948):
//  1. Explicit valid target: "global", or "project" with a registered,
//     non-blocked workspaceRoot (zero regression for normal sessions).
//  2. Authoritative ownership lookup when scope is omitted OR project root is
//     missing / blocked (points into app session storage such as <state>/projects
//     or <state>/projects/<slug>, or global-workspace) / unregistered:
//     a. desktop-projects.json registry (topicScopeFromProjectsFile)
//     b. session file directory (legacyMigrationTargetForDir)
//     c. open tabs and global session directory (findTopicLocation)
//  3. Sidecar meta attribution (if sessionPath exists): registered project root
//     or explicit "global" scope.
//  4. Legacy degradation: when project attribution fails (missing root or
//     corrupt storage path like <state>/projects) for a session with a known
//     scope or stored under Reasonix session storage, degrade to "global" so
//     grouping is not blocked.
//  5. Truly unresolvable cases (explicit unregistered external project, or
//     neither valid scope nor registered project) fail with a localized
//     human-readable error — never a raw "<state>/projects" not found error.
func (a *App) collabGroupingTarget(topicID, sessionPath, scope, workspaceRoot string) (string, string, error) {
	topicID = strings.TrimSpace(topicID)
	sessionPath = strings.TrimSpace(sessionPath)
	scope = strings.TrimSpace(scope)
	workspaceRoot = strings.TrimSpace(workspaceRoot)

	if scope == "global" {
		return normalizeOrganizationTarget("global", "")
	}
	if scope != "" && scope != "project" {
		return "", "", fmt.Errorf(i18n.M.TopicGroupingUnresolvedFmt, topicID)
	}
	if scope == "project" && isRegisteredProjectWorkspace(workspaceRoot) {
		return normalizeOrganizationTarget("project", workspaceRoot)
	}

	if resolvedScope, resolvedRoot, ok := a.resolveAuthoritativeTopicGroupingTarget(topicID, sessionPath); ok {
		return normalizeOrganizationTarget(resolvedScope, resolvedRoot)
	}

	metaScope, metaRoot := collabSessionMetaScopeAndRoot(sessionPath)
	if isRegisteredProjectWorkspace(metaRoot) {
		return normalizeOrganizationTarget("project", metaRoot)
	}
	if strings.EqualFold(metaScope, "global") {
		return normalizeOrganizationTarget("global", "")
	}

	blockedOrEmptyRoot := workspaceRoot == "" ||
		sessionBindingWorkspaceRootBlocked(workspaceRoot) ||
		sameProjectRoot(workspaceRoot, globalWorkspaceRoot())
	if blockedOrEmptyRoot && (scope == "project" || strings.EqualFold(metaScope, "project") || sessionPathInReasonixStorage(sessionPath)) {
		slog.Warn("desktop: move_topic_to_group degraded unresolved legacy session to global scope",
			"topic", topicID, "sessionPath", sessionPath, "scope", scope, "workspaceRoot", workspaceRoot)
		return normalizeOrganizationTarget("global", "")
	}

	unregistered := workspaceRoot
	if unregistered == "" {
		unregistered = metaRoot
	}
	if unregistered != "" && !sessionBindingWorkspaceRootBlocked(unregistered) && !sameProjectRoot(unregistered, globalWorkspaceRoot()) {
		return "", "", unregisteredProjectError(unregistered)
	}

	return "", "", fmt.Errorf(i18n.M.TopicGroupingUnresolvedFmt, topicID)
}

func isRegisteredProjectWorkspace(root string) bool {
	root = normalizeProjectRoot(root)
	if root == "" || sessionBindingWorkspaceRootBlocked(root) || sameProjectRoot(root, globalWorkspaceRoot()) {
		return false
	}
	return projectIndexByRoot(loadProjectsFile().Projects, root) >= 0
}

func (a *App) resolveAuthoritativeTopicGroupingTarget(topicID, sessionPath string) (string, string, bool) {
	if regScope, regRoot, ok := topicScopeFromProjectsFile(topicID); ok {
		if regScope == "global" {
			return "global", "", true
		}
		if regScope == "project" && isRegisteredProjectWorkspace(regRoot) {
			return "project", normalizeProjectRoot(regRoot), true
		}
	}
	if sessionPath != "" {
		if dirScope, dirRoot, _, ok := legacyMigrationTargetForDir(filepath.Dir(sessionPath)); ok {
			if dirScope == "global" {
				return "global", "", true
			}
			if dirScope == "project" && isRegisteredProjectWorkspace(dirRoot) {
				return "project", normalizeProjectRoot(dirRoot), true
			}
		}
	}
	if a != nil {
		if locScope, locRoot, ok := a.findTopicLocation(topicID); ok {
			if locScope == "global" {
				return "global", "", true
			}
			if locScope == "project" && isRegisteredProjectWorkspace(locRoot) {
				return "project", normalizeProjectRoot(locRoot), true
			}
		}
	}
	return "", "", false
}

func collabSessionMetaScopeAndRoot(sessionPath string) (string, string) {
	if strings.TrimSpace(sessionPath) == "" {
		return "", ""
	}
	meta, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		return "", ""
	}
	return strings.TrimSpace(meta.Scope), strings.TrimSpace(meta.WorkspaceRoot)
}

func sessionPathInReasonixStorage(sessionPath string) bool {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return false
	}
	return sessionBindingWorkspaceRootBlocked(filepath.Dir(sessionPath))
}

// topicScopeFromProjectsFile locates a topic that has neither a transcript nor an
// open tab: a catalog-only topic lives in the projects file alone, and that is
// exactly when the caller has no scope of its own to report. findTopicLocation
// cannot see it (it looks at tabs and the session directory), so without this
// step a move would file the session under Global instead of its project.
func topicScopeFromProjectsFile(topicID string) (string, string, bool) {
	return topicScopeInProjectsFile(loadProjectsFile(), topicID)
}

func topicScopeInProjectsFile(f desktopProjectFile, topicID string) (string, string, bool) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return "", "", false
	}
	for _, id := range f.GlobalTopics {
		if strings.TrimSpace(id) == topicID {
			return "global", "", true
		}
	}
	for _, project := range f.Projects {
		for _, id := range project.Topics {
			if strings.TrimSpace(id) == topicID {
				return "project", project.Root, true
			}
		}
	}
	return "", "", false
}
