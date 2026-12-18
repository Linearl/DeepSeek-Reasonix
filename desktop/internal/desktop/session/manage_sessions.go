// manage_sessions.go — manage 会话域类型与操作日志（tl2011 D 批纯移动拆分后余卷；groups 操作与分派器拆出同包文件）。
// 视图类型五件、ManageSessionsOperation、op log append/read、mutateSessionGroups 装配。
// 分层归属=域服务。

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
