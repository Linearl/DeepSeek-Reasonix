package main

import (
	"path/filepath"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/sessioncatalog"
)

// tl1415c B3（tl1446 双轨标准补 Go 面）：两条激活拒绝跨 Wails 边界带稳定
// 机器码（同 topic_archive.go 的 "reasonix_error:" 通道），前端按码出三语
// 人话（lib/recoveryActivateError.ts）；人话不虚构、技术原文保留在码后——
// 旧前端直出原文时句子的可读部分原样还在，不损失任何信息。
const (
	recoveryAlreadyMainCode = "reasonix_error:recovery_already_main: "
	recoveryActiveWorkCode  = "reasonix_error:recovery_active_work: "
)

type RecoveryLineageMember struct {
	Path            string `json:"path"`
	VersionKind     string `json:"versionKind,omitempty"`
	VersionState    string `json:"versionState,omitempty"`
	ParentVersionID string `json:"parentVersionId,omitempty"`
	Role            string `json:"role"`
	Canonical       bool   `json:"canonical"`
	Turns           int    `json:"turns"`
	Open            bool   `json:"open"`
	Running         bool   `json:"running"`
	VersionNote     string `json:"versionNote,omitempty"`
	Preview         string `json:"preview,omitempty"`
	CreatedAt       int64  `json:"createdAt,omitempty"`
	LastActivityAt  int64  `json:"lastActivityAt,omitempty"`
	// Head fields are set when the version is a head inside one schema-2 log.
	HeadID   string `json:"headId,omitempty"`
	HeadKind string `json:"headKind,omitempty"`
	HeadName string `json:"headName,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

type RecoveryLineageView struct {
	GroupID         string                  `json:"groupId"`
	State           string                  `json:"state"`
	BranchCount     int                     `json:"branchCount"`
	Unresolved      int                     `json:"unresolved"`
	CleanupEligible int                     `json:"cleanupEligible"`
	Members         []RecoveryLineageMember `json:"members"`
}

type SessionVersionStateView struct {
	ConversationID    string              `json:"conversationId,omitempty"`
	ActiveVersionID   string              `json:"activeVersionId,omitempty"`
	ActivePath        string              `json:"activePath,omitempty"`
	RecoveryVersionID string              `json:"recoveryVersionId,omitempty"`
	CanContinue       bool                `json:"canContinue"`
	RequiresChoice    bool                `json:"requiresChoice"`
	Lineage           RecoveryLineageView `json:"lineage"`
}









// preferredGroupMemberPathOfGroup resolves the explicit preference at filing
// level: the member the catalog filed as preferred (RecoveryPreferred is
// digest-validated at reconcile time via agent.RecoveryPreferenceCurrent) or
// carrying the preferred role (promoteCanonicalLeaves translates the validated
// flag into RecoveryRolePreferred).
func preferredGroupMemberPathOfGroup(topic sessioncatalog.TopicRecord, groupID string) string {
	for _, member := range topic.Sessions {
		if !recoveryRecordBelongsToGroup(member, groupID) {
			continue
		}
		if member.RecoveryPreferred || member.RecoveryRole == sessioncatalog.RecoveryRolePreferred {
			return member.Path
		}
	}
	return ""
}



type RecoveryCleanupRequest struct {
	Scope         string `json:"scope"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
	TopicID       string `json:"topicId"`
	Apply         bool   `json:"apply"`
}

type RecoveryPreferenceRequest struct {
	Scope         string `json:"scope"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
	TopicID       string `json:"topicId"`
	Path          string `json:"path"`
	HeadID        string `json:"headId,omitempty"` // a head of the schema-2 log at Path
}

type RecoveryCleanupItem struct {
	Path   string `json:"path"`
	HeadID string `json:"headId,omitempty"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type RecoveryCleanupResult struct {
	Eligible int                   `json:"eligible"`
	Moved    int                   `json:"moved"`
	Busy     int                   `json:"busy"`
	Kept     int                   `json:"kept"`
	DryRun   bool                  `json:"dryRun"`
	Items    []RecoveryCleanupItem `json:"items"`
}





func recordRecoveryLineageClassification(selectedPath string, view RecoveryLineageView) {
	outcome := ""
	switch view.State {
	case "covered", "adopted", "preferred", "diverged":
		outcome = "classified_" + view.State
	default:
		return
	}
	path := ""
	for _, member := range view.Members {
		if sameRecoveryLineagePath(member.Path, selectedPath) {
			path = member.Path
			break
		}
		if path == "" || member.Canonical {
			path = member.Path
		}
	}
	control.RecordRecoveryLifecycle(path, outcome)
}

func recoveryLineageSelection(topic sessioncatalog.TopicRecord, selectedPath string) (string, string, bool) {
	if sessioncatalog.PathIdentityKey(selectedPath) != "" {
		for _, record := range topic.Sessions {
			if !sameRecoveryLineagePath(record.Path, selectedPath) {
				continue
			}
			groupID := record.RecoveryGroupID
			if !record.Recovered {
				groupID = agent.BranchID(record.Path)
			}
			if groupID != "" && recoveryTopicHasGroup(topic, groupID) {
				return groupID, filepath.Dir(record.Path), true
			}
			return "", "", false
		}
		return "", "", false
	}

	groupID, directory := "", ""
	for _, record := range topic.Sessions {
		if !record.Recovered || record.RecoveryGroupID == "" {
			continue
		}
		if groupID != "" && groupID != record.RecoveryGroupID {
			// An older frontend cannot safely choose between multiple groups.
			return "", "", false
		}
		groupID, directory = record.RecoveryGroupID, filepath.Dir(record.Path)
	}
	return groupID, directory, groupID != "" && directory != ""
}

func sameRecoveryLineagePath(left, right string) bool {
	leftKey := sessioncatalog.PathIdentityKey(left)
	return leftKey != "" && leftKey == sessioncatalog.PathIdentityKey(right)
}

func recoveryTopicHasGroup(topic sessioncatalog.TopicRecord, groupID string) bool {
	for _, record := range topic.Sessions {
		if record.Recovered && record.RecoveryGroupID == groupID {
			return true
		}
	}
	return false
}

// recoveryTopicHasGroupMember reports whether one concrete path belongs to the
// lineage group via the same membership rule the group filter uses.
func recoveryTopicHasGroupMember(topic sessioncatalog.TopicRecord, groupID, path string) bool {
	for _, record := range topic.Sessions {
		if recoveryRecordBelongsToGroup(record, groupID) && sameRecoveryLineagePath(record.Path, path) {
			return true
		}
	}
	return false
}

func recoveryRecordBelongsToGroup(record sessioncatalog.SessionRecord, groupID string) bool {
	if record.Recovered {
		return record.RecoveryGroupID == groupID
	}
	return agent.BranchID(record.Path) == groupID
}

func recoveryLineageIsCovered(view RecoveryLineageView) bool {
	if view.State != "repairing" || view.CleanupEligible == 0 {
		return false
	}
	for _, member := range view.Members {
		if member.Role != sessioncatalog.RecoveryRoleNormal && member.Role != sessioncatalog.RecoveryRoleCoveredCopy {
			return false
		}
	}
	return true
}





func recoveryCleanupCanonical(topic sessioncatalog.TopicRecord) (canonical, rootID string) {
	for _, record := range topic.Sessions {
		if record.RecoveryCanonical && (record.RecoveryRole == sessioncatalog.RecoveryRoleAdopted || record.RecoveryRole == sessioncatalog.RecoveryRolePreferred) {
			return record.Path, record.RecoveryGroupID
		}
	}
	return "", ""
}
