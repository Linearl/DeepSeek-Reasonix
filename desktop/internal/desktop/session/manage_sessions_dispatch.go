package session

// manage_sessions_dispatch.go — manage_sessions 动作分派器（tl2011 D 批纯移动拆分，源 manage_sessions.go）。
// ManageSessions(action,args) JSON 分派入口。
// 逐字节搬运零变更；分层归属=域服务。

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
	"strings"

	"reasonix/internal/agent"
)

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
