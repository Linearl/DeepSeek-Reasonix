package session

import (
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
)

// session_manage_pure.go — collab 管理/分组判定的纯函数面（tl2011 波C3 迁移自根
// session_manage_collab.go；分层归属=域服务）。isRegisteredProjectWorkspace/
// resolveAuthoritativeTopicGroupingTarget 留 main（App/projects 宿主面）。

// CollabSessionTitle reads a session's current display title from the
// branch-meta sidecar with the same precedence the contact directory uses
// (agent.scanAddressable: CustomTitle, then TopicTitle) — 任务780: reporting
// the TopicTitle while the directory shows a CustomTitle made rename_session
// claim a "previousTitle" the user could not see anywhere.
func CollabSessionTitle(sessionPath string) string {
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

func CollabSessionMetaScopeAndRoot(sessionPath string) (string, string) {
	if strings.TrimSpace(sessionPath) == "" {
		return "", ""
	}
	meta, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		return "", ""
	}
	return strings.TrimSpace(meta.Scope), strings.TrimSpace(meta.WorkspaceRoot)
}

// TopicScopeFromProjectsFile locates a topic that has neither a transcript nor an
// open tab: a catalog-only topic lives in the projects file alone, and that is
// exactly when the caller has no scope of its own to report. findTopicLocation
// cannot see it (it looks at tabs and the session directory), so without this
// step a move would file the session under Global instead of its project.
func TopicScopeInProjectsFile(f tabcore.DesktopProjectFile, topicID string) (string, string, bool) {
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
