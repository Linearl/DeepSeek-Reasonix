package session

// 迁移自根 manage_sessions.go（包143 manage 簇二刷 M2：任务 892A manage_sessions 工具族
// 实现迁包；分层归属=域服务，禁 import 壳与前端类型）。宿主面经 ManageSessionsHost 端口
// 注入（根侧 manage_hooks_wiring.go 适配器，壳调用时逐次传入）：分组 roster 读写、
// projects 文件、写变更信号、collab/topic 跨域操作，以及仍留根的
// project_tree_organization 分组纯函数族（该域迁包后端口对应方法退役改直连）。
// 本文件无显式取锁（manageSessionsOpMu 只串行化域内操作日志追加）：宿主写口的锁纪律
// 留在宿主实现内（GetProjectGroups/SaveSessionGroups*/UpdateProjectsFile），锁获取点未
// 随迁（评估报告 §6-2 铁律）。注释随符号走，原文零改动。

// 任务 892A：manage_sessions 工具族的宿主半。单工具多 action（而非一堆小工具），
// 覆盖会话与分组的整理操作：
//
//	list / rename_session / move_session / reorder_session /
//	group_create / group_rename / group_delete（以上两套分组通用，kind 区分）/
//	rollback / op_log
//
// 设计约束（任务书）：
//   - 每个写 action ①写数据源（经 updateProjectsFile/SaveSessionGroupsVersioned，
//     sidecar 走 host API 链路，不直改文件）②发出 reason="metadata" 的
//     project-tree-changed-v2 事件——侧栏刷新只认它（20261009 清理战役实证）；
//   - 分级安全：轻操作（单实体 rename/reorder/create/move）自动执行；
//     删除（含批量影响面）强制提案制——先 dry-run 返回计划，confirm=true 才落地；
//   - 每次写留操作日志（JSONL，含 before/after 快照），rollback 可据此回退。
//
// 层级语义（892 拍板）：分组任意嵌套（ parentId ），默认删除 = 子组升顶
// （promote 到被删组的父层），cascade=true 才连子树一起删；会话只被摘组，
// 永不随组删除。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/agent"
)

const (
	// manageSessionsOpLogName is the operation log next to the other desktop
	// state files: one JSON line per manage write, newest last. The before
	// snapshot in each entry is the rollback source (task 892 安全：操作留
	// 日志可回退, 对齐 858 教训).
	manageSessionsOpLogName = "manage-sessions-operations.jsonl"
	// manageSessionsBatchThreshold flags plans at or above this blast radius
	// (deleted groups + unfiled topics) as batch operations in the proposal.
	// Deletion always needs confirm regardless; the flag tells the caller to
	// show the full list before confirming.
	manageSessionsBatchThreshold = 10
	// manageSessionsOpLogCap bounds how far back rollback can reach: the log
	// file is truncated to the newest entries past this size.
	manageSessionsOpLogMaxEntries = 500
)

// groupKind selects which of the two grouping systems a group_* action
// operates on. "session" = sidebar session groups (topics), "project" =
// the project-group catalog.
const (
	groupKindSession = "session"
	groupKindProject = "project"
	// groupKindProjectAssign marks project→group ASSIGNMENT writes (tl2293):
	// they mutate Projects[].ProjectGroup, not the catalog, so the rollback
	// switch deliberately rejects this kind — before/after snapshots hold the
	// assignment map, not a []DesktopProjectGroup roster, and "unsupported
	// kind" is the honest answer instead of a corrupt unmarshal.
	groupKindProjectAssign = "projectAssign"
)

var manageSessionsOpMu sync.Mutex

// manageSessionsScope defaults an omitted scope to the global roster — the
// tool's docs say "omit to let the host resolve", and for group_* actions
// with no session context that resolution is global.
func manageSessionsScope(scope string) string {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		return "global"
	}
	return scope
}

// ── view types (the B-slice frontend contract) ──────────────────────────────

// ManageSessionsTopicView is one grouped session in the list view. Order is
// the index inside its group's topicIds array (the persisted manual order).
type ManageSessionsTopicView struct {
	TopicID string `json:"topicId"`
	Title   string `json:"title"`
	Order   int    `json:"order"`
}

// ManageSessionsGroupView is one session group with its nesting. ParentID is
// the tool/frontend-facing spelling of the stored `parent` field (task-350
// additive key); Depth starts at 0 for top-level groups.
type ManageSessionsGroupView struct {
	ID       string                    `json:"id"`
	Title    string                    `json:"title"`
	ParentID string                    `json:"parentId,omitempty"`
	Depth    int                       `json:"depth"`
	Order    int                       `json:"order"`
	Topics   []ManageSessionsTopicView `json:"topics"`
}

// ManageSessionsProjectGroupView is one project-group catalog entity.
type ManageSessionsProjectGroupView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	ParentID  string `json:"parentId,omitempty"`
	Depth     int    `json:"depth"`
	SortOrder int    `json:"sortOrder"`
}

// ManageSessionsSessionView reports one session's group membership + order.
// GroupPath is the title chain root→leaf, so a caller can render the nesting
// without walking parents itself.
type ManageSessionsSessionView struct {
	TopicID       string   `json:"topicId"`
	Title         string   `json:"title"`
	Scope         string   `json:"scope"`
	WorkspaceRoot string   `json:"workspaceRoot,omitempty"`
	GroupID       string   `json:"groupId,omitempty"`
	GroupPath     []string `json:"groupPath,omitempty"`
	Order         int      `json:"order"`
}

// ManageSessionsListResult is the `list` action payload. Groups is keyed by
// roster: "global" for the global sidebar, "project|<root>" for a project.
type ManageSessionsListResult struct {
	Groups        map[string][]ManageSessionsGroupView `json:"groups"`
	ProjectGroups []ManageSessionsProjectGroupView     `json:"projectGroups"`
	Sessions      []ManageSessionsSessionView          `json:"sessions"`
	// ProjectAssignments is the project→group assignment map (tl2293): only
	// the non-empty Projects[].ProjectGroup entries, keyed by project root.
	// The frontend reads assignments from here once the catalog is adopted —
	// desktop-projects.json is the single source of truth and the
	// localStorage assign key stops being read or written.
	ProjectAssignments map[string]string `json:"projectAssignments,omitempty"`
}

// ManageSessionsGroupResult reports one group mutation.
type ManageSessionsGroupResult struct {
	Kind    string            `json:"kind"`
	Scope   string            `json:"scope,omitempty"`
	Root    string            `json:"workspaceRoot,omitempty"`
	GroupID string            `json:"groupId"`
	Title   string            `json:"title,omitempty"`
	Parent  string            `json:"parentId,omitempty"`
	Applied bool              `json:"applied"`
	Plan    *DeleteGroupsPlan `json:"plan,omitempty"`
	OpID    string            `json:"opId,omitempty"`
}

// ── operation log ───────────────────────────────────────────────────────────

// ManageSessionsOperation is one JSONL log line. Before/After hold the full
// roster snapshot (session groups or project groups, per Kind) so a rollback
// can restore the exact prior state through the versioned save.
type ManageSessionsOperation struct {
	OpID          string            `json:"opId"`
	At            string            `json:"at"`
	Action        string            `json:"action"`
	Kind          string            `json:"kind"`
	Scope         string            `json:"scope,omitempty"`
	WorkspaceRoot string            `json:"workspaceRoot,omitempty"`
	Subject       string            `json:"subject,omitempty"`
	Plan          *DeleteGroupsPlan `json:"plan,omitempty"`
	Before        json.RawMessage   `json:"before,omitempty"`
	After         json.RawMessage   `json:"after,omitempty"`
	Applied       bool              `json:"applied"`
	Error         string            `json:"error,omitempty"`
}

func manageSessionsOpLogPath() string {
	return filepath.Join(tabcore.DesktopConfigDir(), manageSessionsOpLogName)
}

func newManageSessionsOpID() string {
	return fmt.Sprintf("op-%d", time.Now().UnixNano())
}

// appendManageSessionsOp writes one log line and returns its op id. A log
// failure is returned, never swallowed — 892 安全约束要求写操作必留痕。
func appendManageSessionsOp(op ManageSessionsOperation) (string, error) {
	manageSessionsOpMu.Lock()
	defer manageSessionsOpMu.Unlock()

	if op.OpID == "" {
		op.OpID = newManageSessionsOpID()
	}
	if op.At == "" {
		op.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	line, err := json.Marshal(op)
	if err != nil {
		return op.OpID, err
	}
	path := manageSessionsOpLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return op.OpID, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return op.OpID, err
	}
	_, writeErr := f.Write(append(line, '\n'))
	closeErr := f.Close()
	if writeErr != nil {
		return op.OpID, writeErr
	}
	if closeErr != nil {
		return op.OpID, closeErr
	}
	return op.OpID, nil
}

// readManageSessionsOps returns the log, oldest first, bounded to the newest
// manageSessionsOpLogMaxEntries lines.
func readManageSessionsOps() ([]ManageSessionsOperation, error) {
	b, err := tabcore.ReadFileUTF8(manageSessionsOpLogPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	out := make([]ManageSessionsOperation, 0, 16)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var op ManageSessionsOperation
		if json.Unmarshal([]byte(line), &op) != nil {
			continue
		}
		out = append(out, op)
	}
	if len(out) > manageSessionsOpLogMaxEntries {
		out = out[len(out)-manageSessionsOpLogMaxEntries:]
	}
	return out, nil
}

// ── session-group write operations ──────────────────────────────────────────

// mutateSessionGroups applies one semantic change to a workspace's group
// roster through the CAS loop AddTopicToGroup uses: read snapshot, mutate,
// versioned save, retry on conflict. The mutate callback returns the group the
// change is about (for the result envelope) plus whether anything changed.
func mutateSessionGroups(host ManageSessionsHost, scope, workspaceRoot, subject string, mutate func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error)) (tabcore.DesktopGroup, []tabcore.DesktopGroup, []tabcore.DesktopGroup, error) {
	scope, workspaceRoot, err := host.NormalizeOrganizationTarget(scope, workspaceRoot)
	if err != nil {
		return tabcore.DesktopGroup{}, nil, nil, err
	}
	for attempt := 0; attempt < 5; attempt++ {
		snapshot, err := host.GetProjectGroups(scope, workspaceRoot)
		if err != nil {
			return tabcore.DesktopGroup{}, nil, nil, err
		}
		before := append([]tabcore.DesktopGroup(nil), snapshot.Groups...)
		groups := append([]tabcore.DesktopGroup(nil), snapshot.Groups...)
		next, target, changed, err := mutate(groups)
		if err != nil {
			return tabcore.DesktopGroup{}, nil, nil, err
		}
		if !changed {
			return target, before, before, nil
		}
		result, err := host.SaveSessionGroupsVersioned(scope, workspaceRoot, snapshot.Revision, next)
		if err != nil {
			return tabcore.DesktopGroup{}, before, nil, err
		}
		if result.Applied {
			return target, before, result.Groups, nil
		}
	}
	return tabcore.DesktopGroup{}, nil, nil, fmt.Errorf("session group %q: config changed concurrently, retry", subject)
}

// CreateSessionGroup creates an empty group, optionally nested under parentID.
// An unknown parent is rejected up front — creating an orphan would already
// fail the save-side validation, but failing here names the culprit.
func CreateSessionGroup(host ManageSessionsHost, scope, workspaceRoot, groupID, title, parentID string) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	groupID, title, parentID = strings.TrimSpace(groupID), strings.TrimSpace(title), strings.TrimSpace(parentID)
	if title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("title is required")
	}
	if groupID == "" {
		groupID = "collab-" + strings.ToLower(title)
	}
	if parentID == groupID {
		return ManageSessionsGroupResult{}, fmt.Errorf("group %q cannot be its own parent", groupID)
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID, Title: title, Parent: parentID}
	_, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		for _, group := range groups {
			if strings.EqualFold(group.ID, groupID) {
				return nil, group, false, fmt.Errorf("group %q already exists (title %q)", groupID, group.Title)
			}
		}
		if parentID != "" {
			found := false
			for _, group := range groups {
				if strings.EqualFold(group.ID, parentID) {
					found = true
					break
				}
			}
			if !found {
				return nil, tabcore.DesktopGroup{}, false, fmt.Errorf("parent group %q does not exist", parentID)
			}
		}
		created := tabcore.DesktopGroup{ID: groupID, Title: title, Parent: parentID, TopicIDs: []string{}}
		return append(groups, created), created, true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_create", groupKindSession, scope, workspaceRoot, groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("group created but operation log failed: %w", logErr)
	}
	return result, nil
}

func logManageSessionsWrite(action, kind, scope, workspaceRoot, subject string, plan *DeleteGroupsPlan, before, after any, applied bool) (string, error) {
	op := ManageSessionsOperation{Action: action, Kind: kind, Scope: scope, WorkspaceRoot: workspaceRoot, Subject: subject, Plan: plan, Applied: applied}
	if before != nil {
		if raw, err := json.Marshal(before); err == nil {
			op.Before = raw
		}
	}
	if after != nil {
		if raw, err := json.Marshal(after); err == nil {
			op.After = raw
		}
	}
	return appendManageSessionsOp(op)
}

// RenameSessionGroup retitles a group, keeping id, parent and membership.
func RenameSessionGroup(host ManageSessionsHost, scope, workspaceRoot, groupID, title string) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	groupID, title = strings.TrimSpace(groupID), strings.TrimSpace(title)
	if groupID == "" || title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId and title are required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID, Title: title}
	target, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		for i, group := range groups {
			if strings.EqualFold(group.ID, groupID) {
				if group.Title == title {
					return groups, group, false, nil
				}
				updated := group
				updated.Title = title
				groups[i] = updated
				return groups, updated, true, nil
			}
		}
		return nil, tabcore.DesktopGroup{}, false, fmt.Errorf("group %q not found", groupID)
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_rename", groupKindSession, scope, workspaceRoot, groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	result.Parent = target.Parent
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("group renamed but operation log failed: %w", logErr)
	}
	return result, nil
}

// DeleteSessionGroup implements the proposal flow (提案制): without confirm
// it returns the deletion plan and writes nothing; with confirm=true it
// executes the planned semantics — 升顶 default, cascade for the whole
// subtree. Sessions are unfiled, never deleted.
func DeleteSessionGroup(host ManageSessionsHost, scope, workspaceRoot, groupID string, cascade, confirm bool) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId is required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID}
	snapshot, err := host.GetProjectGroups(scope, workspaceRoot)
	if err != nil {
		return result, err
	}
	plan, err := host.PlanGroupDeletion(snapshot.Groups, groupID, cascade)
	if err != nil {
		return result, err
	}
	plan.Batch = len(plan.Deleted)+len(plan.UnfiledTopics) >= manageSessionsBatchThreshold
	result.Plan = &plan
	if !confirm {
		// Proposal only: nothing is written, nothing is logged as a mutation.
		return result, nil
	}
	_, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		next, _, applyErr := host.ApplyGroupDeletion(groups, groupID, cascade)
		if applyErr != nil {
			return nil, tabcore.DesktopGroup{}, false, applyErr
		}
		return next, tabcore.DesktopGroup{}, true, nil
	})
	if err != nil {
		// The plan was computed against a stale roster; re-report so the
		// caller can re-propose against the fresh state.
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_delete", groupKindSession, scope, workspaceRoot, groupID, &plan, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("group deleted but operation log failed: %w", logErr)
	}
	return result, nil
}

// ReorderTopicInGroup moves one filed topic inside its group's member order —
// the manual order the sidebar drag produces. The topic must already be a
// member; index is clamped into range so a stale drag target cannot fail the
// write after the frontend already moved the row.
func ReorderTopicInGroup(host ManageSessionsHost, scope, workspaceRoot, topicID, groupID string, index int) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	topicID, groupID = strings.TrimSpace(topicID), strings.TrimSpace(groupID)
	if topicID == "" || groupID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("topicId and groupId are required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID}
	target, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		for i, group := range groups {
			if !strings.EqualFold(group.ID, groupID) {
				continue
			}
			pos := -1
			for j, member := range group.TopicIDs {
				if member == topicID {
					pos = j
					break
				}
			}
			if pos < 0 {
				return nil, group, false, fmt.Errorf("topic %q is not in group %q", topicID, groupID)
			}
			if index < 0 {
				index = 0
			}
			if index >= len(group.TopicIDs) {
				index = len(group.TopicIDs) - 1
			}
			if pos == index {
				return groups, group, false, nil
			}
			members := append([]string(nil), group.TopicIDs...)
			members = append(members[:pos], members[pos+1:]...)
			updated := group
			updated.TopicIDs = append(members[:index], append([]string{topicID}, members[index:]...)...)
			groups[i] = updated
			return groups, updated, true, nil
		}
		return nil, tabcore.DesktopGroup{}, false, fmt.Errorf("group %q not found", groupID)
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("reorder_session", groupKindSession, scope, workspaceRoot, topicID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	result.Title = target.Title
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("session reordered but operation log failed: %w", logErr)
	}
	return result, nil
}

// ── project-group catalog operations ────────────────────────────────────────

// projectGroupsRoster converts the project-group catalog into the shared
// tabcore.DesktopGroup shape so the subtree/deletion helpers serve both systems.
func projectGroupsRoster(groups []tabcore.DesktopProjectGroup) []tabcore.DesktopGroup {
	out := make([]tabcore.DesktopGroup, 0, len(groups))
	for _, group := range groups {
		out = append(out, tabcore.DesktopGroup{ID: group.ID, Title: group.Title, Parent: group.Parent})
	}
	return out
}

// applyProjectGroupDeletion plans and applies a catalog deletion through the
// shared helpers, then clears project pointers at the deleted ids (a project
// whose group vanished is unfiled, not deleted).
func applyProjectGroupDeletion(host ManageSessionsHost, f *tabcore.DesktopProjectFile, groupID string, cascade bool) (DeleteGroupsPlan, bool, error) {
	roster := projectGroupsRoster(f.ProjectGroups)
	plan, err := host.PlanGroupDeletion(roster, groupID, cascade)
	if err != nil {
		return plan, false, err
	}
	deleted := make(map[string]bool, len(plan.Deleted))
	for _, id := range plan.Deleted {
		deleted[id] = true
	}
	next, _, applyErr := host.ApplyGroupDeletion(roster, groupID, cascade)
	if applyErr != nil {
		return plan, false, applyErr
	}
	restored := make([]tabcore.DesktopProjectGroup, 0, len(next))
	originals := make(map[string]tabcore.DesktopProjectGroup, len(f.ProjectGroups))
	for _, group := range f.ProjectGroups {
		originals[group.ID] = group
	}
	for _, group := range next {
		original := originals[group.ID]
		original.Title = group.Title
		original.Parent = group.Parent
		restored = append(restored, original)
	}
	changed := !equalProjectGroups(restored, f.ProjectGroups)
	for i := range f.Projects {
		if deleted[strings.TrimSpace(f.Projects[i].ProjectGroup)] {
			f.Projects[i].ProjectGroup = ""
			changed = true
		}
	}
	f.ProjectGroups = restored
	return plan, changed, nil
}

func CreateProjectGroup(host ManageSessionsHost, groupID, title, parentID string) (ManageSessionsGroupResult, error) {
	groupID, title, parentID = strings.TrimSpace(groupID), strings.TrimSpace(title), strings.TrimSpace(parentID)
	if title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("title is required")
	}
	if groupID == "" {
		groupID = "pgroup-" + strings.ToLower(title)
	}
	result := ManageSessionsGroupResult{Kind: groupKindProject, GroupID: groupID, Title: title, Parent: parentID}
	var before, after []tabcore.DesktopProjectGroup
	err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		before = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		for _, group := range f.ProjectGroups {
			if strings.EqualFold(group.ID, groupID) {
				return false, fmt.Errorf("project group %q already exists (title %q)", groupID, group.Title)
			}
		}
		if parentID != "" {
			found := false
			for _, group := range f.ProjectGroups {
				if strings.EqualFold(group.ID, parentID) {
					found = true
					break
				}
			}
			if !found {
				return false, fmt.Errorf("parent project group %q does not exist", parentID)
			}
		}
		candidate := append(append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...), tabcore.DesktopProjectGroup{ID: groupID, Title: title, Parent: parentID})
		if err := host.ValidateProjectGroups(candidate); err != nil {
			return false, err
		}
		f.ProjectGroups = candidate
		after = append([]tabcore.DesktopProjectGroup(nil), candidate...)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_create", groupKindProject, "", "", groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project group created but operation log failed: %w", logErr)
	}
	return result, nil
}

func RenameProjectGroup(host ManageSessionsHost, groupID, title string) (ManageSessionsGroupResult, error) {
	groupID, title = strings.TrimSpace(groupID), strings.TrimSpace(title)
	if groupID == "" || title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId and title are required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindProject, GroupID: groupID, Title: title}
	var before, after []tabcore.DesktopProjectGroup
	err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		before = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		changed := false
		for i, group := range f.ProjectGroups {
			if !strings.EqualFold(group.ID, groupID) {
				continue
			}
			if group.Title == title {
				return false, nil
			}
			f.ProjectGroups[i].Title = title
			changed = true
			break
		}
		if !changed {
			return false, fmt.Errorf("project group %q not found", groupID)
		}
		after = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_rename", groupKindProject, "", "", groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project group renamed but operation log failed: %w", logErr)
	}
	return result, nil
}

// DeleteProjectGroup mirrors DeleteSessionGroup's proposal flow on the
// catalog: plan without confirm, execute with it, default 升顶 / opt-in
// cascade, projects of deleted groups unfiled.
func DeleteProjectGroup(host ManageSessionsHost, groupID string, cascade, confirm bool) (ManageSessionsGroupResult, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId is required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindProject, GroupID: groupID}
	f := host.LoadProjectsFile()
	plan, err := host.PlanGroupDeletion(projectGroupsRoster(f.ProjectGroups), groupID, cascade)
	if err != nil {
		return result, err
	}
	plan.Batch = len(plan.Deleted)+len(plan.UnfiledTopics) >= manageSessionsBatchThreshold
	result.Plan = &plan
	if !confirm {
		return result, nil
	}
	var before, after []tabcore.DesktopProjectGroup
	err = host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		before = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		appliedPlan, changed, applyErr := applyProjectGroupDeletion(host, f, groupID, cascade)
		if applyErr != nil {
			return false, applyErr
		}
		if !changed {
			return false, nil
		}
		plan = appliedPlan
		after = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_delete", groupKindProject, "", "", groupID, &plan, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project group deleted but operation log failed: %w", logErr)
	}
	return result, nil
}

// SetProjectGroup writes one project→group assignment (tl2293, 治本件): the
// assignment lands in the project-group catalog's own store
// (desktop-projects.json Projects[].ProjectGroup via UpdateProjectsFile), the
// same file the manifest/tabs readers already consult — before this the
// frontend kept assignments in localStorage only, so the manifest carried
// the group keys with empty values and the GC-side grouping tree stayed
// blank (tl2266 根因实证). groupID "" (or whitespace) ungroups.
//
// Validation follows the catalog writers: the project root must be
// registered (an assignment for an unregistered root would never surface in
// the manifest) and a non-empty groupID must exist in the catalog — the
// canonical catalog spelling is stored so case drift cannot fork the
// reference. An unchanged write is a no-op (no file write, no event).
func SetProjectGroup(host ManageSessionsHost, root, groupID string) (ManageSessionsGroupResult, error) {
	root = NormalizeProjectRoot(root)
	groupID = strings.TrimSpace(groupID)
	if root == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("workspaceRoot is required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindProjectAssign, Root: root, GroupID: groupID}
	var before, after map[string]string
	err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		index := -1
		for i, project := range f.Projects {
			if SameProjectRoot(project.Root, root) {
				index = i
				break
			}
		}
		if index < 0 {
			return false, fmt.Errorf("no project is registered at %s", root)
		}
		stored := groupID
		if stored != "" {
			found := false
			for _, group := range f.ProjectGroups {
				if strings.EqualFold(group.ID, stored) {
					stored = group.ID
					found = true
					break
				}
			}
			if !found {
				return false, fmt.Errorf("project group %q does not exist", groupID)
			}
		}
		if f.Projects[index].ProjectGroup == stored {
			return false, nil
		}
		before = projectAssignments(f)
		f.Projects[index].ProjectGroup = stored
		after = projectAssignments(f)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	if before == nil {
		// The mutator reported no change (already assigned to that group):
		// applied stays false, nothing is logged or signalled — replaying the
		// localStorage migration over migrated entries must not fire a
		// metadata event per entry.
		return result, nil
	}
	opID, logErr := logManageSessionsWrite("project_move", groupKindProjectAssign, "", root, groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project moved but operation log failed: %w", logErr)
	}
	return result, nil
}

// projectAssignments collects the non-empty Projects[].ProjectGroup entries
// keyed by project root — the shared shape for the op-log snapshots and the
// list payload.
func projectAssignments(f *tabcore.DesktopProjectFile) map[string]string {
	out := make(map[string]string)
	for _, project := range f.Projects {
		if group := strings.TrimSpace(project.ProjectGroup); group != "" {
			out[project.Root] = group
		}
	}
	return out
}

// ── list ────────────────────────────────────────────────────────────────────

func manageSessionsGroupDepth(parents map[string]string, id string) int {
	depth := 0
	seen := map[string]bool{}
	for {
		parent, ok := parents[strings.TrimSpace(id)]
		if !ok || parent == "" || seen[parent] {
			return depth
		}
		seen[parent] = true
		depth++
		id = parent
	}
}

func manageSessionsGroupViews(groups []tabcore.DesktopGroup, titles map[string]string) []ManageSessionsGroupView {
	parents := make(map[string]string, len(groups))
	for _, group := range groups {
		parents[group.ID] = strings.TrimSpace(group.Parent)
	}
	out := make([]ManageSessionsGroupView, 0, len(groups))
	for order, group := range groups {
		view := ManageSessionsGroupView{
			ID: group.ID, Title: group.Title,
			ParentID: strings.TrimSpace(group.Parent),
			Depth:    manageSessionsGroupDepth(parents, group.ID),
			Order:    order,
			Topics:   make([]ManageSessionsTopicView, 0, len(group.TopicIDs)),
		}
		for i, topicID := range group.TopicIDs {
			view.Topics = append(view.Topics, ManageSessionsTopicView{TopicID: topicID, Title: titles[topicID], Order: i})
		}
		out = append(out, view)
	}
	return out
}

// ManageSessionsList builds the `list` payload: every roster's groups with
// nesting/order, the project-group catalog, and each session's membership.
func ManageSessionsList(host ManageSessionsHost) (ManageSessionsListResult, error) {
	f := host.LoadProjectsFile()
	result := ManageSessionsListResult{
		Groups:        map[string][]ManageSessionsGroupView{},
		ProjectGroups: []ManageSessionsProjectGroupView{},
		Sessions:      []ManageSessionsSessionView{},
	}
	appendRoster := func(key, workspaceRoot string, roster []tabcore.DesktopGroup) {
		titles := host.LoadTopicTitles(workspaceRoot)
		groups := host.FilterKnownGroupMembers(host.NonNilGroups(roster))
		result.Groups[key] = manageSessionsGroupViews(groups, titles)
		parents := make(map[string]string, len(groups))
		titlesByID := make(map[string]string, len(groups))
		for _, group := range groups {
			parents[group.ID] = strings.TrimSpace(group.Parent)
			titlesByID[group.ID] = group.Title
		}
		scope, wsRoot := "global", ""
		if key != "global" {
			scope, wsRoot = "project", workspaceRoot
		}
		for _, group := range groups {
			for order, topicID := range group.TopicIDs {
				view := ManageSessionsSessionView{TopicID: topicID, Title: titles[topicID], Scope: scope, WorkspaceRoot: wsRoot, GroupID: group.ID, Order: order}
				// GroupPath: root→leaf title chain.
				for id, guard := group.ID, 0; id != "" && guard < MaxSessionGroupDepth; guard++ {
					view.GroupPath = append([]string{titlesByID[id]}, view.GroupPath...)
					id = parents[id]
				}
				result.Sessions = append(result.Sessions, view)
			}
		}
	}
	appendRoster("global", "", f.GlobalGroups)
	for _, project := range f.Projects {
		appendRoster("project|"+project.Root, project.Root, project.Groups)
	}
	parents := make(map[string]string, len(f.ProjectGroups))
	for _, group := range f.ProjectGroups {
		parents[group.ID] = strings.TrimSpace(group.Parent)
	}
	for _, group := range f.ProjectGroups {
		result.ProjectGroups = append(result.ProjectGroups, ManageSessionsProjectGroupView{
			ID: group.ID, Title: group.Title,
			ParentID:  strings.TrimSpace(group.Parent),
			Depth:     manageSessionsGroupDepth(parents, group.ID),
			SortOrder: group.SortOrder,
		})
	}
	// tl2293: the assignment map rides the same pull as the catalog so the
	// frontend hydrates project→group from the store in one round trip.
	result.ProjectAssignments = projectAssignments(&f)
	return result, nil
}

// ── rollback ────────────────────────────────────────────────────────────────

// RollbackManageOperation restores the `before` snapshot of one logged write.
// There is no interlock against newer writes beyond the versioned save's own
// validation — rolling back an old op after later edits replays history, so
// callers should roll back the newest matching op promptly.
func RollbackManageOperation(host ManageSessionsHost, opID string) (ManageSessionsGroupResult, error) {
	opID = strings.TrimSpace(opID)
	if opID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("opId is required")
	}
	ops, err := readManageSessionsOps()
	if err != nil {
		return ManageSessionsGroupResult{}, err
	}
	for i := len(ops) - 1; i >= 0; i-- {
		op := ops[i]
		if op.OpID != opID || !op.Applied || len(op.Before) == 0 {
			continue
		}
		result := ManageSessionsGroupResult{Kind: op.Kind, Scope: op.Scope, Root: op.WorkspaceRoot, GroupID: op.Subject}
		switch op.Kind {
		case groupKindSession:
			var before []tabcore.DesktopGroup
			if err := json.Unmarshal(op.Before, &before); err != nil {
				return result, fmt.Errorf("rollback %q: corrupt before snapshot: %w", opID, err)
			}
			if err := host.SaveSessionGroups(op.Scope, op.WorkspaceRoot, before); err != nil {
				return result, fmt.Errorf("rollback %q: %w", opID, err)
			}
		case groupKindProject:
			var before []tabcore.DesktopProjectGroup
			if err := json.Unmarshal(op.Before, &before); err != nil {
				return result, fmt.Errorf("rollback %q: corrupt before snapshot: %w", opID, err)
			}
			if err := host.ValidateProjectGroups(before); err != nil {
				return result, fmt.Errorf("rollback %q: %w", opID, err)
			}
			if err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
				if equalProjectGroups(before, f.ProjectGroups) {
					return false, nil
				}
				f.ProjectGroups = append([]tabcore.DesktopProjectGroup(nil), before...)
				return true, nil
			}); err != nil {
				return result, fmt.Errorf("rollback %q: %w", opID, err)
			}
		default:
			return result, fmt.Errorf("rollback %q: unsupported kind %q", opID, op.Kind)
		}
		host.EmitManageSessionsWriteChanged()
		result.Applied = true
		if _, logErr := logManageSessionsWrite("rollback", op.Kind, op.Scope, op.WorkspaceRoot, opID, nil, nil, nil, true); logErr != nil {
			return result, fmt.Errorf("rollback applied but operation log failed: %w", logErr)
		}
		return result, nil
	}
	return ManageSessionsGroupResult{}, fmt.Errorf("operation %q not found in the manage-sessions log", opID)
}

func equalProjectGroups(left, right []tabcore.DesktopProjectGroup) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i].ID != right[i].ID || left[i].Title != right[i].Title || left[i].Parent != right[i].Parent || left[i].SortOrder != right[i].SortOrder {
			return false
		}
	}
	return true
}

// ── dispatch (the manage_sessions tool / Wails face) ────────────────────────

// ManageSessions is the single dispatch face behind the agent's
// manage_sessions tool and the frontend's grouping actions. Action names match
// the tool schema; the args are the same JSON object, so the tool forwards
// them verbatim after target resolution.
func ManageSessions(host ManageSessionsHost, action string, args json.RawMessage) (json.RawMessage, error) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	encode := func(value any) (json.RawMessage, error) {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return raw, nil
	}
	switch strings.TrimSpace(action) {
	case "list":
		result, err := ManageSessionsList(host)
		if err != nil {
			return nil, err
		}
		return encode(result)
	case "rename_session":
		var p struct {
			TopicID     string `json:"topic_id"`
			SessionPath string `json:"session_path"`
			Title       string `json:"title"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
		result, err := host.RenameCollabSession(p.TopicID, p.SessionPath, p.Title)
		if err != nil {
			return nil, err
		}
		host.EmitManageSessionsWriteChanged()
		return encode(map[string]any{"status": "renamed", "result": result})
	case "move_session":
		var p struct {
			TopicID       string `json:"topic_id"`
			SessionPath   string `json:"session_path"`
			Scope         string `json:"scope"`
			WorkspaceRoot string `json:"workspace_root"`
			GroupID       string `json:"group_id"`
			Group         string `json:"group"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
		// The "先摘后 append" is MoveTopicToGroup's single versioned save: the
		// removal from the old group and the append to the new one land in one
		// CAS write, so a failure leaves the session exactly where it was.
		result, err := host.MoveCollabTopicToGroup(p.TopicID, p.SessionPath, p.Scope, p.WorkspaceRoot, p.GroupID, p.Group)
		if err != nil {
			return nil, err
		}
		host.EmitManageSessionsWriteChanged()
		return encode(map[string]any{"status": "moved", "result": result})
	case "reorder_session":
		var p struct {
			TopicID       string `json:"topic_id"`
			GroupID       string `json:"group_id"`
			Index         int    `json:"index"`
			Scope         string `json:"scope"`
			WorkspaceRoot string `json:"workspace_root"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
		result, err := ReorderTopicInGroup(host, p.Scope, p.WorkspaceRoot, p.TopicID, p.GroupID, p.Index)
		if err != nil {
			return nil, err
		}
		return encode(result)
	case "group_create", "group_rename", "group_delete":
		var p struct {
			Kind          string `json:"kind"`
			GroupID       string `json:"group_id"`
			Title         string `json:"title"`
			ParentID      string `json:"parent_id"`
			Cascade       bool   `json:"cascade"`
			Confirm       bool   `json:"confirm"`
			Scope         string `json:"scope"`
			WorkspaceRoot string `json:"workspace_root"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
		kind := strings.TrimSpace(p.Kind)
		if kind == "" {
			kind = groupKindSession
		}
		if kind != groupKindSession && kind != groupKindProject {
			return nil, fmt.Errorf("kind %q is not supported (use %q or %q)", p.Kind, groupKindSession, groupKindProject)
		}
		if kind == groupKindProject {
			switch strings.TrimSpace(action) {
			case "group_create":
				result, err := CreateProjectGroup(host, p.GroupID, p.Title, p.ParentID)
				if err != nil {
					return nil, err
				}
				return encode(result)
			case "group_rename":
				result, err := RenameProjectGroup(host, p.GroupID, p.Title)
				if err != nil {
					return nil, err
				}
				return encode(result)
			default:
				result, err := DeleteProjectGroup(host, p.GroupID, p.Cascade, p.Confirm)
				if err != nil {
					return nil, err
				}
				return encode(result)
			}
		}
		switch strings.TrimSpace(action) {
		case "group_create":
			result, err := CreateSessionGroup(host, p.Scope, p.WorkspaceRoot, p.GroupID, p.Title, p.ParentID)
			if err != nil {
				return nil, err
			}
			return encode(result)
		case "group_rename":
			result, err := RenameSessionGroup(host, p.Scope, p.WorkspaceRoot, p.GroupID, p.Title)
			if err != nil {
				return nil, err
			}
			return encode(result)
		default:
			result, err := DeleteSessionGroup(host, p.Scope, p.WorkspaceRoot, p.GroupID, p.Cascade, p.Confirm)
			if err != nil {
				return nil, err
			}
			return encode(result)
		}
	case "archive":
		// tl1305 ②: the agent face of the desktop Archive button — same
		// TrashTopic path, same manual-restore trash, same active-work gate.
		// Proposal-first: without confirm the call only reports what would move
		// (a disk-level target scan plus the active-work verdict), so a
		// secretary can tell the user before anything leaves the sidebar.
		var p struct {
			TopicID       string `json:"topic_id"`
			SessionPath   string `json:"session_path"`
			Scope         string `json:"scope"`
			WorkspaceRoot string `json:"workspace_root"`
			Confirm       bool   `json:"confirm"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
		topicID := strings.TrimSpace(p.TopicID)
		if topicID == "" {
			return nil, fmt.Errorf("archive needs topic_id — the tool layer resolves it from the session; %q carries none", p.SessionPath)
		}
		if !p.Confirm {
			paths, err := host.TopicTrashSessionPaths(topicID)
			if err != nil {
				return nil, err
			}
			sessions := make([]map[string]string, 0, len(paths))
			for _, path := range paths {
				sessions = append(sessions, map[string]string{
					"sessionPath": path,
					"title":       agent.SessionDirectoryTitle(path),
				})
			}
			out := map[string]any{
				"status":   "dry_run",
				"topicId":  topicID,
				"sessions": sessions,
				// Active work refuses the confirm exactly like the desktop
				// button (errTopicHasActiveWork); reporting it here means the
				// caller can wait instead of failing the confirm.
				"activeWork": host.TopicHasActiveRuntimeWork(topicID),
				"note":       "sessions above move to the manual-restore trash (Trash page); re-run with confirm=true to archive",
			}
			if len(sessions) == 0 {
				out["note"] = "no session files found on disk for this topic — confirming removes only the topic metadata (same as the desktop Archive on an empty topic)"
			}
			return encode(out)
		}
		if err := host.TrashTopic(topicID); err != nil {
			return nil, err
		}
		host.EmitManageSessionsWriteChanged()
		return encode(map[string]any{
			"status":     "archived",
			"topicId":    topicID,
			"restorable": "manual — the sessions sit in the Trash page until restored or purged by the user",
		})
	case "rollback":
		var p struct {
			OpID string `json:"op_id"`
		}
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
		result, err := RollbackManageOperation(host, p.OpID)
		if err != nil {
			return nil, err
		}
		return encode(result)
	case "op_log":
		ops, err := readManageSessionsOps()
		if err != nil {
			return nil, err
		}
		if ops == nil {
			ops = []ManageSessionsOperation{}
		}
		return encode(map[string]any{"operations": ops})
	default:
		return nil, fmt.Errorf("unknown action %q (list, rename_session, move_session, reorder_session, group_create, group_rename, group_delete, rollback, op_log)", action)
	}
}
