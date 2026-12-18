package session

// manage_sessions_dispatch.go — manage_sessions 动作分派器（tl2011 D 批纯移动拆分，源 manage_sessions.go）。
// ManageSessions(action,args) JSON 分派入口。
// 逐字节搬运零变更；分层归属=域服务。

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
