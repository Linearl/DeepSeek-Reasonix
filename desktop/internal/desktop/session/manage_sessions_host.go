package session

// manage_sessions_host.go — 包143 manage 簇二刷 M2 随件：manage_sessions 域的宿主端口。
//
// 分层归属=域服务内的端口定义（依赖倒置：域声明自己需要的宿主能力，由根侧
// manage_hooks_wiring.go 的 manageHost 适配器实现（簇内各端口共用）；域不 import 壳）。
// 端口在壳调用时逐次传入——无 init 时序、无全局态，域内测试直接注入假宿主。
// 其中分组规划/校验的纯函数（PlanGroupDeletion 等）仍留根
// project_tree_organization.go；该域迁包后这组方法退役、域内改直连。

import (
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
)

// ManageSessionsHost is the host surface the session-group management domain
// needs: the roster stores, the project-group catalog file, the write-change
// signal, the group-tree planning helpers and the cross-domain operations the
// dispatcher routes to.
type ManageSessionsHost interface {
	// ── session-group roster（CAS 存储：带版本号写入，版本不符即拒绝；锁纪律在实现内）──
	GetProjectGroups(scope, workspaceRoot string) (ProjectGroupsSnapshot, error)
	SaveSessionGroups(scope, workspaceRoot string, groups []tabcore.DesktopGroup) error
	SaveSessionGroupsVersioned(scope, workspaceRoot string, expectedRevision uint64, groups []tabcore.DesktopGroup) (ProjectGroupsSnapshot, error)
	// FilterKnownGroupMembers drops group member ids that no longer resolve to
	// a live catalog topic (#9518); when the catalog is not ready or the
	// lookup fails the groups come back untouched.
	FilterKnownGroupMembers(groups []tabcore.DesktopGroup) []tabcore.DesktopGroup

	// ── projects 文件（项目分组目录与各项目 roster 的落盘件；锁纪律在实现内）──
	LoadProjectsFile() tabcore.DesktopProjectFile
	UpdateProjectsFile(mutator func(*tabcore.DesktopProjectFile) (bool, error)) error

	// EmitManageSessionsWriteChanged fulfils the task-892 write contract: the
	// reason="metadata" v2 tree event (emitted synchronously) plus the catalog
	// metadata sync request.
	EmitManageSessionsWriteChanged()

	// ── 分组树规划/校验（纯函数，现由根 project_tree_organization.go 提供）──
	NormalizeOrganizationTarget(scope, workspaceRoot string) (string, string, error)
	PlanGroupDeletion(groups []tabcore.DesktopGroup, groupID string, cascade bool) (DeleteGroupsPlan, error)
	ApplyGroupDeletion(groups []tabcore.DesktopGroup, groupID string, cascade bool) ([]tabcore.DesktopGroup, DeleteGroupsPlan, error)
	ValidateProjectGroups(groups []tabcore.DesktopProjectGroup) error
	NonNilGroups(groups []tabcore.DesktopGroup) []tabcore.DesktopGroup

	// ── 话题标题（只读）──
	LoadTopicTitles(workspaceRoot string) map[string]string

	// ── 跨域操作（collab 侧分组 / topic 归档）──
	RenameCollabSession(topicID, sessionPath, title string) (agent.RenameSessionResult, error)
	MoveCollabTopicToGroup(topicID, sessionPath, scope, workspaceRoot, groupID, groupTitle string) (agent.MoveTopicToGroupResult, error)
	// TopicTrashSessionPaths lists the on-disk session files an archive of
	// topicID would move (the dry-run half of the archive action).
	TopicTrashSessionPaths(topicID string) ([]string, error)
	TopicHasActiveRuntimeWork(topicID string) bool
	TrashTopic(topicID string) error
}
