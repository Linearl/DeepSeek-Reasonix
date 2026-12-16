package main

// manage_sessions_shells.go — 任务 892A manage_sessions 工具族绑定壳（包143 manage 簇二刷 M2：
// 实现迁包）。分层归属=绑定壳：wails 导出签名保形 + 逐次注入宿主适配器
// （manageHost，见 manage_hooks_wiring.go）。实现体=
// internal/desktop/session/manage_sessions.go；本文件无域逻辑（壳→域委托由
// manage_shell_pins_test.go 机械钉住）。wire/view 类型经别名保类型同一性
// （tl2011 波2 先例）。注释随符号走，原文零改动。
import (
	"encoding/json"

	"reasonix/desktop/internal/desktop/session"
)

// ── view types (the B-slice frontend contract) ──────────────────────────────

// ManageSessionsTopicView is one grouped session in the list view. Order is
// the index inside its group's topicIds array (the persisted manual order).
type ManageSessionsTopicView = session.ManageSessionsTopicView

// ManageSessionsGroupView is one session group with its nesting. ParentID is
// the tool/frontend-facing spelling of the stored `parent` field (task-350
// additive key); Depth starts at 0 for top-level groups.
type ManageSessionsGroupView = session.ManageSessionsGroupView

// ManageSessionsProjectGroupView is one project-group catalog entity.
type ManageSessionsProjectGroupView = session.ManageSessionsProjectGroupView

// ManageSessionsSessionView reports one session's group membership + order.
// GroupPath is the title chain root→leaf, so a caller can render the nesting
// without walking parents itself.
type ManageSessionsSessionView = session.ManageSessionsSessionView

// ManageSessionsListResult is the `list` action payload. Groups is keyed by
// roster: "global" for the global sidebar, "project|<root>" for a project.
type ManageSessionsListResult = session.ManageSessionsListResult

// ManageSessionsGroupResult reports one group mutation.
type ManageSessionsGroupResult = session.ManageSessionsGroupResult

// ── Wails-exposed entry points（签名保形；宿主适配器逐次注入）──────────────────

// CreateSessionGroup creates an empty group, optionally nested under parentID.
// An unknown parent is rejected up front — creating an orphan would already
// fail the save-side validation, but failing here names the culprit.
func (a *App) CreateSessionGroup(scope, workspaceRoot, groupID, title, parentID string) (ManageSessionsGroupResult, error) {
	return session.CreateSessionGroup(manageHost{a}, scope, workspaceRoot, groupID, title, parentID)
}

// RenameSessionGroup retitles a group, keeping id, parent and membership.
func (a *App) RenameSessionGroup(scope, workspaceRoot, groupID, title string) (ManageSessionsGroupResult, error) {
	return session.RenameSessionGroup(manageHost{a}, scope, workspaceRoot, groupID, title)
}

// DeleteSessionGroup implements the proposal flow (提案制): without confirm
// it returns the deletion plan and writes nothing; with confirm=true it
// executes the planned semantics — 升顶 default, cascade for the whole
// subtree. Sessions are unfiled, never deleted.
func (a *App) DeleteSessionGroup(scope, workspaceRoot, groupID string, cascade, confirm bool) (ManageSessionsGroupResult, error) {
	return session.DeleteSessionGroup(manageHost{a}, scope, workspaceRoot, groupID, cascade, confirm)
}

// ReorderTopicInGroup moves one filed topic inside its group's member order —
// the manual order the sidebar drag produces. The topic must already be a
// member; index is clamped into range so a stale drag target cannot fail the
// write after the frontend already moved the row.
func (a *App) ReorderTopicInGroup(scope, workspaceRoot, topicID, groupID string, index int) (ManageSessionsGroupResult, error) {
	return session.ReorderTopicInGroup(manageHost{a}, scope, workspaceRoot, topicID, groupID, index)
}

func (a *App) CreateProjectGroup(groupID, title, parentID string) (ManageSessionsGroupResult, error) {
	return session.CreateProjectGroup(manageHost{a}, groupID, title, parentID)
}

func (a *App) RenameProjectGroup(groupID, title string) (ManageSessionsGroupResult, error) {
	return session.RenameProjectGroup(manageHost{a}, groupID, title)
}

// DeleteProjectGroup mirrors DeleteSessionGroup's proposal flow on the
// catalog: plan without confirm, execute with it, default 升顶 / opt-in
// cascade, projects of deleted groups unfiled.
func (a *App) DeleteProjectGroup(groupID string, cascade, confirm bool) (ManageSessionsGroupResult, error) {
	return session.DeleteProjectGroup(manageHost{a}, groupID, cascade, confirm)
}

// SetProjectGroup writes one project→group assignment into the project-group
// catalog store (tl2293): the desktop-side writer for Projects[].ProjectGroup,
// which until now had no non-empty write path (tl2266 根因：归属只在
// localStorage). groupID "" ungroups.
func (a *App) SetProjectGroup(root, groupID string) (ManageSessionsGroupResult, error) {
	return session.SetProjectGroup(manageHost{a}, root, groupID)
}

// ManageSessionsList builds the `list` payload: every roster's groups with
// nesting/order, the project-group catalog, and each session's membership.
func (a *App) ManageSessionsList() (ManageSessionsListResult, error) {
	return session.ManageSessionsList(manageHost{a})
}

// RollbackManageOperation restores the `before` snapshot of one logged write.
// There is no interlock against newer writes beyond the versioned save's own
// validation — rolling back an old op after later edits replays history, so
// callers should roll back the newest matching op promptly.
func (a *App) RollbackManageOperation(opID string) (ManageSessionsGroupResult, error) {
	return session.RollbackManageOperation(manageHost{a}, opID)
}

// ManageSessions is the single dispatch face behind the agent's
// manage_sessions tool and the frontend's grouping actions. Action names match
// the tool schema; the args are the same JSON object, so the tool forwards
// them verbatim after target resolution.
func (a *App) ManageSessions(action string, args json.RawMessage) (json.RawMessage, error) {
	return session.ManageSessions(manageHost{a}, action, args)
}

// AgentManageSessions adapts ManageSessions to the agent capability
// signature (agent.ManageSessionsFunc). Kept tiny so boot wiring stays a
// one-liner.
func (a *App) AgentManageSessions(action string, args json.RawMessage) (json.RawMessage, error) {
	return session.ManageSessions(manageHost{a}, action, args)
}
