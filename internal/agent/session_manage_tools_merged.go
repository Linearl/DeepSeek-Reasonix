package agent

// tl2178（工具面合并三组）：rename 三件合并为单入口
// rename(action=session|topic|self)。
//
// 形态决策 D1（交付报告「决策待裁」节）：独立聚合件，不并入 manage_sessions
// ——①注册门语义：rename_session/rename_topic 挂 OnRenameSession 宿主回调，
// manage_sessions 挂 OnManageSessions，是两个宿主能力面；硬并会把 rename 面
// 的注册门改挂到 OnManageSessions（host 有 OnRenameSession 无 OnManageSessions
// 的场合 rename 面消失=行为破坏）。②set_session_title 是 host-bound 自改面
// （绑当前会话、subagent 拒绝），manage_sessions 无对应 action 且语义不同。
// ③mailbox 三合一（task 689）先例=独立聚合件+旧名别名，不硬塞既有件。
//
// 实现形态照 mailbox 先例：旧 struct（session_manage_tools.go 的
// renameSessionTool/renameTopicTool、sessiontool 的 setSessionTitleTool）仍是
// 唯一实现代码路径——聚合件按 action 剥壳转发。旧名三件过渡期保留为弃用别名
// 转发器：JSON 结果注入 deprecated 提示（mailbox stampDeprecated 同款）；
// set_session_title 返回纯文本（非 JSON），别名保持文本原样（行为 byte 级
// 等价），deprecated 标注走别名描述。
//
// self 子面的委托对象是 boot 构造的 sessiontool.NewSetSessionTitleTool 实例
// （tool.Tool 接口传参——sessiontool 不能反向 import agent，title.go 已依赖
// agent.SubagentDepth，聚合件放 agent 包以避免循环）。注册门保持旧门：boot
// 在 OnRenameSession!=nil 时注册 session/topic 两别名；rename 聚合件恒注册
// （self 面跟 set_session_title 一样无条件可用；session/topic 在宿主无回调
// 时调用拒绝，与旧工具 nil 回调拒绝面等价）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/tool"
)

// NewRenameTool builds the merged rename entry (tl2178). self is the host-bound
// current-session title writer (sessiontool.NewSetSessionTitleTool instance;
// nil = the self action refuses, same face as an unregistered set_session_title).
func NewRenameTool(cfg SessionCollabConfig, rename RenameSessionFunc, self tool.Tool) tool.Tool {
	return renameTool{cfg: cfg, rename: rename, self: self}
}

type renameTool struct {
	cfg    SessionCollabConfig
	rename RenameSessionFunc
	self   tool.Tool
}

func (renameTool) Name() string { return tool.HostRename }

func (renameTool) ReadOnly() bool { return false }

func (renameTool) Description() string {
	return "Single entry for renaming sessions (tl2178, the three former rename tools are merged here), routed by `action`. action=session — rename a session by contact_id, topic_id or exact title; the new title propagates to every listing surface (sidebar, search, contact directory); metadata only, safe while the session runs (the former rename_session). action=topic — rename by topic_id OR contact_id only (never a display name); ID-stable: a rename never changes the contact_id or topic_id, so cross-session references keep addressing the same session; returns previous and new title (the former rename_topic). action=self — set or clear the CURRENT conversation's saved title (empty string falls back to the topic title / first-message preview); the host binds the current session, so this cannot rename other sessions, and only the parent conversation may rename itself (the former set_session_title). All three touch metadata or the host title index, never the transcript. The old names rename_session / rename_topic / set_session_title still work as deprecated aliases that forward here; new calls should use rename. Experimental."
}

func (renameTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["session","topic","self"],"description":"session: rename by contact_id/topic_id/exact title (target+title). topic: rename by topic_id or contact_id (ID-stable). self: set/clear the current conversation's title (title; empty clears)."},"target":{"type":"string","description":"action=session: contact_id, topic_id, or exact title of the session to rename."},"topic_id":{"type":"string","description":"action=topic: topic_id of the session to rename (pass this OR contact_id)."},"contact_id":{"type":"string","description":"action=topic: contact_id of the session to rename (pass this OR topic_id)."},"title":{"type":"string","description":"session/topic: the new display title (non-empty). self: short title for the current conversation; empty clears the explicit title."}},"required":["action"]}`)
}

func (t renameTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	raw := map[string]json.RawMessage{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &raw); err != nil {
			return "", fmt.Errorf("invalid args: %w", err)
		}
	}
	action := strings.ToLower(strings.TrimSpace(unquoteRenameString(raw["action"])))
	delete(raw, "action")
	rest, err := json.Marshal(raw)
	if err != nil {
		return "", err
	}
	switch action {
	case "session":
		if t.rename == nil {
			return "", fmt.Errorf("rename(action=session): this host cannot rename sessions")
		}
		return renameSessionTool{cfg: t.cfg, rename: t.rename}.Execute(ctx, rest)
	case "topic":
		if t.rename == nil {
			return "", fmt.Errorf("rename(action=topic): this host cannot rename sessions")
		}
		return renameTopicTool{cfg: t.cfg, rename: t.rename}.Execute(ctx, rest)
	case "self":
		if t.self == nil {
			return "", fmt.Errorf("rename(action=self): the current-session title face is not registered in this session")
		}
		return t.self.Execute(ctx, rest)
	case "":
		return "", fmt.Errorf("action is required (session|topic|self)")
	default:
		return "", fmt.Errorf("unknown action %q (session|topic|self)", action)
	}
}

// stampRenameDeprecated injects the deprecation hint INSIDE the JSON object
// (mailbox task-689 stampDeprecated pattern). A payload that fails to parse
// (the self action returns plain text) is returned unchanged — behavior stays
// byte-equivalent for text results.
func stampRenameDeprecated(out string, action string) string {
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return out
	}
	payload["deprecated"] = true
	payload["useInstead"] = "rename(action=" + action + ")"
	payload["deprecationNote"] = "this tool name is a deprecated alias (tl2178) — call rename(action=" + action + ") instead; the old name will be removed after the transition window"
	b, err := json.Marshal(payload)
	if err != nil {
		return out
	}
	return string(b)
}

func unquoteRenameString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// mergeRenameArgs rebuilds a tool's original args under a fixed rename action,
// so a deprecated alias forwards without re-parsing the payload it does not
// understand.
func mergeRenameArgs(action string, args json.RawMessage) (json.RawMessage, error) {
	raw := map[string]json.RawMessage{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &raw); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
	}
	raw["action"], _ = json.Marshal(action)
	return json.Marshal(raw)
}

// —— 过渡期转发器（铁律：旧名不得静默破坏）——
//
// boot 注册的是这三个转发器；旧 struct 构造器（NewRenameSessionTool /
// NewRenameTopicTool / sessiontool.NewSetSessionTitleTool）保留给测试与直调
// （174/task-689 先例），它们的 Execute 仍是唯一实现代码路径。转发器经 rename
// 转发：行为等价 + JSON 内淡化提示（self 文本结果原样）。

type renameSessionAliasTool struct {
	cfg    SessionCollabConfig
	rename RenameSessionFunc
}

func (renameSessionAliasTool) Name() string { return "rename_session" }

func (renameSessionAliasTool) Description() string {
	return "Deprecated alias (tl2178): forwards to rename(action=session) — the same rename by contact_id, topic_id or exact title, propagating to every listing surface. The result carries a deprecated marker naming the replacement. Call rename(action=session) instead; this name will be removed after the transition window. Experimental."
}

// Schema stays the old tool's schema: existing callers' arg shapes keep
// validating unchanged during the transition window.
func (renameSessionAliasTool) Schema() json.RawMessage { return renameSessionTool{}.Schema() }

func (renameSessionAliasTool) ReadOnly() bool { return false }

func (t renameSessionAliasTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	merged, err := mergeRenameArgs("session", args)
	if err != nil {
		return "", err
	}
	out, err := renameTool{cfg: t.cfg, rename: t.rename}.Execute(ctx, merged)
	if err != nil {
		return "", err
	}
	return stampRenameDeprecated(out, "session"), nil
}

type renameTopicAliasTool struct {
	cfg    SessionCollabConfig
	rename RenameSessionFunc
}

func (renameTopicAliasTool) Name() string { return "rename_topic" }

func (renameTopicAliasTool) Description() string {
	return "Deprecated alias (tl2178): forwards to rename(action=topic) — the same ID-stable rename by topic_id or contact_id (a rename never re-addresses the session). The result carries a deprecated marker naming the replacement. Call rename(action=topic) instead; this name will be removed after the transition window. Experimental."
}

func (renameTopicAliasTool) Schema() json.RawMessage { return renameTopicTool{}.Schema() }

func (renameTopicAliasTool) ReadOnly() bool { return false }

func (t renameTopicAliasTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	merged, err := mergeRenameArgs("topic", args)
	if err != nil {
		return "", err
	}
	out, err := renameTool{cfg: t.cfg, rename: t.rename}.Execute(ctx, merged)
	if err != nil {
		return "", err
	}
	return stampRenameDeprecated(out, "topic"), nil
}

// NewRenameSessionAliasTool builds the deprecated rename_session forwarder.
func NewRenameSessionAliasTool(cfg SessionCollabConfig, rename RenameSessionFunc) tool.Tool {
	return renameSessionAliasTool{cfg: cfg, rename: rename}
}

// NewRenameTopicAliasTool builds the deprecated rename_topic forwarder.
func NewRenameTopicAliasTool(cfg SessionCollabConfig, rename RenameSessionFunc) tool.Tool {
	return renameTopicAliasTool{cfg: cfg, rename: rename}
}

type setSessionTitleAliasTool struct {
	self tool.Tool
}

func (setSessionTitleAliasTool) Name() string { return "set_session_title" }

func (setSessionTitleAliasTool) Description() string {
	return "Deprecated alias (tl2178): forwards to rename(action=self) — the same host-bound title writer for the current conversation (empty title falls back to the topic title or first-message preview; only the parent conversation can rename itself). The old name will be removed after the transition window; call rename(action=self) instead. Experimental."
}

func (setSessionTitleAliasTool) Schema() json.RawMessage { return renameSelfSchema() }

func (setSessionTitleAliasTool) ReadOnly() bool { return false }

// Execute forwards through rename(action=self). The self action returns plain
// text and the deprecation note lives in this alias's description, so the
// result text stays byte-identical to the old tool (no injection). The alias
// carries only the bound tool — the self action touches no collab state, so
// the forwarder can register wherever the old set_session_title registered
// (before the collab block exists).
func (t setSessionTitleAliasTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	merged, err := mergeRenameArgs("self", args)
	if err != nil {
		return "", err
	}
	return renameTool{self: t.self}.Execute(ctx, merged)
}

// NewSetSessionTitleAliasTool builds the deprecated set_session_title
// forwarder. self is the sessiontool.NewSetSessionTitleTool instance boot
// already constructed (tool.Tool interface — sessiontool cannot import agent).
func NewSetSessionTitleAliasTool(self tool.Tool) tool.Tool {
	return setSessionTitleAliasTool{self: self}
}

// renameSelfSchema is the old set_session_title schema, verbatim: existing
// callers' arg shapes keep validating unchanged during the transition window.
func renameSelfSchema() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "title": {
      "type": "string",
      "maxLength": 120,
      "description": "Short title for the current conversation. Empty clears the explicit session title."
    }
  },
  "required": ["title"]
}`)
}
