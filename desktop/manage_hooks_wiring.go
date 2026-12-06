package main

// manage_hooks_wiring.go — 包143 manage 簇二刷随件：session 域服务的宿主面适配器
// （分层归属=装配，D14 允许的两类之一；G 批壳收拢时并入 app.go 装配段）。
//
// manage_sessions.go 的实现体迁 internal/desktop/session 后，域函数经
// ManageSessionsHost 端口访问宿主。本适配器把两类宿主能力接到端口上：
//   ① App 实例能力——分组 roster 读写、projects 文件、写变更信号、collab/topic
//      跨域操作（init 时拿不到 App 实例，故端口在壳调用时逐次传入，不走 init 钩子）；
//   ② 仍留根的 project_tree_organization 分组纯函数族（校验/删除规划）——
//      该域迁包后这组转发方法退役，域内改直连。
// 约束：本文件只做转发与取数，不含域逻辑（装配不等于实现）；域侧不得反向依赖此处。

import (
	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
)

// 编译期断言：适配器满足域端口（端口增删方法时此处先红）。
var _ session.ManageSessionsHost = manageHost{}
var _ session.SessionLabelHost = manageHost{}

// manageHost adapts *App plus the root-side helpers to the session package's
// host ports: ManageSessionsHost (manage_sessions) and SessionLabelHost
// (display label chain).
type manageHost struct{ a *App }

// ── session-group roster ────────────────────────────────────────────────────

func (h manageHost) GetProjectGroups(scope, workspaceRoot string) (session.ProjectGroupsSnapshot, error) {
	return h.a.GetProjectGroups(scope, workspaceRoot)
}

func (h manageHost) SaveSessionGroups(scope, workspaceRoot string, groups []tabcore.DesktopGroup) error {
	return h.a.SaveSessionGroups(scope, workspaceRoot, groups)
}

func (h manageHost) SaveSessionGroupsVersioned(scope, workspaceRoot string, expectedRevision uint64, groups []tabcore.DesktopGroup) (session.ProjectGroupsSnapshot, error) {
	return h.a.SaveSessionGroupsVersioned(scope, workspaceRoot, expectedRevision, groups)
}

func (h manageHost) FilterKnownGroupMembers(groups []tabcore.DesktopGroup) []tabcore.DesktopGroup {
	return h.a.filterKnownGroupMembers(groups)
}

// ── projects 文件 ───────────────────────────────────────────────────────────

func (h manageHost) LoadProjectsFile() tabcore.DesktopProjectFile {
	return loadProjectsFile()
}

func (h manageHost) UpdateProjectsFile(mutator func(*tabcore.DesktopProjectFile) (bool, error)) error {
	return updateProjectsFile(mutator)
}

// ── 写变更信号 ───────────────────────────────────────────────────────────────

// EmitManageSessionsWriteChanged is the task-892 write contract: every write
// action publishes the reason="metadata" v2 tree event. It is emitted
// synchronously here (the catalog's own publish rides an async sync and may
// lag a manual refresh), and the catalog metadata sync is requested on top so
// the catalog rows converge too.
func (h manageHost) EmitManageSessionsWriteChanged() {
	revision := uint64(0)
	if catalog := h.a.sessionCatalog.Load(); catalog != nil {
		revision = catalog.Status().Revision
	}
	h.a.emitProjectTreeChangedV2(revision, nil, "metadata")
	h.a.requestSessionCatalogMetadataSync()
}

// ── 分组树规划/校验（纯函数，现由根 project_tree_organization.go 提供）──────────

func (h manageHost) NormalizeOrganizationTarget(scope, workspaceRoot string) (string, string, error) {
	return normalizeOrganizationTarget(scope, workspaceRoot)
}

func (h manageHost) PlanGroupDeletion(groups []tabcore.DesktopGroup, groupID string, cascade bool) (session.DeleteGroupsPlan, error) {
	return planGroupDeletion(groups, groupID, cascade)
}

func (h manageHost) ApplyGroupDeletion(groups []tabcore.DesktopGroup, groupID string, cascade bool) ([]tabcore.DesktopGroup, session.DeleteGroupsPlan, error) {
	return applyGroupDeletion(groups, groupID, cascade)
}

func (h manageHost) ValidateProjectGroups(groups []tabcore.DesktopProjectGroup) error {
	return validateProjectGroups(groups)
}

func (h manageHost) NonNilGroups(groups []tabcore.DesktopGroup) []tabcore.DesktopGroup {
	return nonNilGroups(groups)
}

// ── 话题标题 ─────────────────────────────────────────────────────────────────

func (h manageHost) LoadTopicTitles(workspaceRoot string) map[string]string {
	return loadTopicTitles(workspaceRoot)
}

// ── 跨域操作 ─────────────────────────────────────────────────────────────────

func (h manageHost) RenameCollabSession(topicID, sessionPath, title string) (agent.RenameSessionResult, error) {
	return h.a.renameCollabSession(topicID, sessionPath, title)
}

func (h manageHost) MoveCollabTopicToGroup(topicID, sessionPath, scope, workspaceRoot, groupID, groupTitle string) (agent.MoveTopicToGroupResult, error) {
	return h.a.moveCollabTopicToGroup(topicID, sessionPath, scope, workspaceRoot, groupID, groupTitle)
}

// TopicTrashSessionPaths narrows the host's trash-target scan to what the
// archive dry-run reports: the session file paths (order preserved).
func (h manageHost) TopicTrashSessionPaths(topicID string) ([]string, error) {
	targets, err := h.a.topicTrashTargetsFromDirIndexes(topicID, topicSessionIndexForDir)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(targets))
	for _, target := range targets {
		paths = append(paths, target.sessionPath)
	}
	return paths, nil
}

func (h manageHost) TopicHasActiveRuntimeWork(topicID string) bool {
	return h.a.topicHasActiveRuntimeWork(topicID)
}

func (h manageHost) TrashTopic(topicID string) error {
	return h.a.TrashTopic(topicID)
}

// ── 显示标签端口（SessionLabelHost，M3c）──────────────────────────────────────

func (h manageHost) TopicTitleFromText(text string) string {
	return topicTitleFromText(text)
}

func (h manageHost) LocalizedDefaultTopicTitle() string {
	return h.a.localizedDefaultTopicTitle()
}

// RecoveredSessionLabelSuffix is the locale-aware marker for recovery-named
// transcripts (the marker's contract lives on the domain port). 字面量原值零改动。
func (h manageHost) RecoveredSessionLabelSuffix() string {
	switch h.a.DesktopLocale.Load() {
	case desktopLocaleZh:
		return "（已恢复）"
	case desktopLocaleZhTW:
		return "（已恢復）"
	default:
		return " (recovered)"
	}
}
