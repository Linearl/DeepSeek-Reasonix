package agent

// tl2178（工具面合并三组）：channel 七件合并为单入口
// channel(action=list|read|send|cancel|invite|create|set_deputy)。
//
// 实现形态照 mailbox 三合一先例（mailbox_tool.go，task 689 / tl1768）：
//   - 旧 struct（channel_tools.go 里的 channelListTool 等）仍是唯一实现代码
//     路径——聚合件按 action 剥壳转发，合并后的 schema 永远不会漂移出测试
//     钉住的行为；
//   - 旧名七件过渡期保留为弃用别名转发器（boot 注册别名而非旧 struct），
//     转发到 channel 对应 action 并在返回 JSON 内注入 deprecated/useInstead
//     淡化提示（JSON 内而不是追加文本，保证结果仍是一段可解析 JSON）；
//   - 注册表解析不受影响：存量转录经 use_capability 的 tool:<旧名> 直调走
//     别名转发器可达、行为等价；catalog 撤出（prompt 过滤，list/search/
//     route/inspect 不再单独曝光）走 capability.FrontedTools() 同一撤出点
//     （tl2179 fronted 同机制，BuildCatalog 零改动）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/tool"
)

// NewChannelTool builds the merged channel entry (tl2178). Exported for tests.
func NewChannelTool(cfg SessionCollabConfig) tool.Tool { return channelTool{cfg: cfg} }

type channelTool struct{ cfg SessionCollabConfig }

func (channelTool) Name() string { return tool.HostChannel }

// ReadOnly=false as the union of the family: list is read-only but read marks
// the caller's own rows consumed and the rest mutate — one tool, so the
// conservative face wins (the old family behaved the same way per-tool).
func (channelTool) ReadOnly() bool { return false }

func (channelTool) Description() string {
	return "Single entry for the chat channels (tl2178, the seven former channel tools are merged here), routed by `action`. action=list — the channels this session can see: name, topic, members, message count (the former channel_list). action=read — a channel's message history, chronological, limit default 50 / hard max 500, optional since (ms epoch); reading marks the returned messages as read FOR THE CALLING SESSION ONLY — read state is per member and never touches anyone else's (the former channel_read). action=send — send a message: lands in the channel's SQLite history AND fans out through the session mailbox (no separate broadcast channel), paced 2-5s apart under the hourly cap; an @<contact_id> mention delivers to the @'d members only, without one it routes to the channel's deputy manager alone (a human-owned deputyless group delivers to NOTHING and replies deputyless=true); the sending session is never a recipient of its own message (the former channel_send). action=cancel — cancel a message YOU previously sent: history is tombstoned and every not-yet-delivered copy is stopped; copies already delivered into other members' mailboxes cannot be retracted (the former channel_cancel). action=invite — invite session contact ids (owner or deputy only, same permission as the desktop panel; the human joins from the desktop UI) (the former channel_invite). action=create — found a new group as a deputy manager: eligibility = you are CURRENTLY the deputy of some human-owned channel; the human is the fixed owner and starts muted (the former channel_create). action=set_deputy — appoint the deputy of a human-owned channel (replacement, target must be a session member; zero new permission model) (the former channel_set_deputy). The old names channel_list / channel_read / channel_send / channel_cancel / channel_invite / channel_create / channel_set_deputy still work as deprecated aliases that forward here; new calls should use channel. Experimental."
}

func (channelTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["list","read","send","cancel","invite","create","set_deputy"],"description":"list: directory of visible channels. read: message history (marks the caller's rows read). send: publish + mailbox fan-out. cancel: retract YOUR message (undelivered copies stopped). invite: add session members (owner/deputy). create: found a group (deputy credential). set_deputy: appoint the deputy (replacement)."},"channel":{"type":"string","description":"read/send/cancel/invite/set_deputy: channel name or id."},"limit":{"type":"integer","description":"list: max channels (default 50, max 200). read: max messages (default 50, hard max 500)."},"since":{"type":"integer","description":"read only: only messages at/after this ms epoch."},"message":{"type":"string","description":"send only: message body."},"messageId":{"type":"string","description":"cancel only: the channel message id (chm_…) to cancel."},"contacts":{"type":"array","items":{"type":"string"},"description":"invite only: session contact ids to invite (see channel list memberDetails)."},"name":{"type":"string","description":"create only: channel name (unique)."},"topic":{"type":"string","description":"create only: optional topic."},"members":{"type":"array","items":{"type":"string"},"description":"create only: session contact ids to add as members (you are always added)."},"deputy":{"type":"string","description":"create only: deputy contact id (must be in members; default = yourself)."},"contact":{"type":"string","description":"set_deputy only: session contact id to appoint as deputy (must be a session member)."},"hourlyLimit":{"type":"integer","description":"create only: hourly message cap (default 30)."}},"required":["action"]}`)
}

func (t channelTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	raw := map[string]json.RawMessage{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &raw); err != nil {
			return "", fmt.Errorf("invalid args: %w", err)
		}
	}
	action := strings.ToLower(strings.TrimSpace(unquoteChannelString(raw["action"])))
	delete(raw, "action")
	rest, err := json.Marshal(raw)
	if err != nil {
		return "", err
	}
	switch action {
	case "list":
		return channelListTool{cfg: t.cfg}.Execute(ctx, rest)
	case "read":
		return channelReadTool{cfg: t.cfg}.Execute(ctx, rest)
	case "send":
		return channelSendTool{cfg: t.cfg}.Execute(ctx, rest)
	case "cancel":
		return channelCancelTool{cfg: t.cfg}.Execute(ctx, rest)
	case "invite":
		return channelInviteTool{cfg: t.cfg}.Execute(ctx, rest)
	case "create":
		return channelCreateTool{cfg: t.cfg}.Execute(ctx, rest)
	case "set_deputy":
		return channelSetDeputyTool{cfg: t.cfg}.Execute(ctx, rest)
	case "":
		return "", fmt.Errorf("action is required (list|read|send|cancel|invite|create|set_deputy)")
	default:
		return "", fmt.Errorf("unknown action %q (list|read|send|cancel|invite|create|set_deputy)", action)
	}
}

// stampChannelDeprecated injects the deprecation hint INSIDE the JSON object
// (mailbox task-689 stampDeprecated pattern): the result must stay one
// parseable JSON payload. A payload that fails to parse is returned unchanged.
func stampChannelDeprecated(out string, action string) string {
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return out
	}
	payload["deprecated"] = true
	payload["useInstead"] = "channel(action=" + action + ")"
	payload["deprecationNote"] = "this tool name is a deprecated alias (tl2178) — call channel(action=" + action + ") instead; the old name will be removed after the transition window"
	b, err := json.Marshal(payload)
	if err != nil {
		return out
	}
	return string(b)
}

func unquoteChannelString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// mergeChannelArgs rebuilds a tool's original args under a fixed channel
// action, so a deprecated alias forwards without re-parsing the payload it
// does not understand.
func mergeChannelArgs(action string, args json.RawMessage) (json.RawMessage, error) {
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
// boot 注册的是这七个转发器；旧 struct 构造器（NewChannelListTool 等）保留给
// 测试与直调（174/task-689 先例），它们的 Execute 仍是唯一实现代码路径。转发
// 器经 channel 转发：行为等价 + JSON 内淡化提示。

type channelAliasTool struct {
	name   string
	action string
	cfg    SessionCollabConfig
	schema func() json.RawMessage
}

func (t channelAliasTool) Name() string { return t.name }

func (t channelAliasTool) Description() string {
	return "Deprecated alias (tl2178): forwards to channel(action=" + t.action + ") — the same chat-channel operation over the same store. The result carries a deprecated marker naming the replacement. Call channel(action=" + t.action + ") instead; this name will be removed after the transition window. Experimental."
}

// Schema stays the old tool's schema: existing callers' arg shapes keep
// validating unchanged during the transition window.
func (t channelAliasTool) Schema() json.RawMessage { return t.schema() }

func (t channelAliasTool) ReadOnly() bool {
	// The alias presents the same ReadOnly face as the old tool it replaces
	// (list was read-only; everything else mutates).
	return t.action == "list"
}

func (t channelAliasTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	merged, err := mergeChannelArgs(t.action, args)
	if err != nil {
		return "", err
	}
	out, err := channelTool{cfg: t.cfg}.Execute(ctx, merged)
	if err != nil {
		return "", err
	}
	return stampChannelDeprecated(out, t.action), nil
}

// NewChannelListAliasTool builds the deprecated channel_list forwarder.
func NewChannelListAliasTool(cfg SessionCollabConfig) tool.Tool {
	return channelAliasTool{name: "channel_list", action: "list", cfg: cfg, schema: channelListTool{}.Schema}
}

// NewChannelReadAliasTool builds the deprecated channel_read forwarder.
func NewChannelReadAliasTool(cfg SessionCollabConfig) tool.Tool {
	return channelAliasTool{name: "channel_read", action: "read", cfg: cfg, schema: channelReadTool{}.Schema}
}

// NewChannelSendAliasTool builds the deprecated channel_send forwarder.
func NewChannelSendAliasTool(cfg SessionCollabConfig) tool.Tool {
	return channelAliasTool{name: "channel_send", action: "send", cfg: cfg, schema: channelSendTool{}.Schema}
}

// NewChannelCancelAliasTool builds the deprecated channel_cancel forwarder.
func NewChannelCancelAliasTool(cfg SessionCollabConfig) tool.Tool {
	return channelAliasTool{name: "channel_cancel", action: "cancel", cfg: cfg, schema: channelCancelTool{}.Schema}
}

// NewChannelInviteAliasTool builds the deprecated channel_invite forwarder.
func NewChannelInviteAliasTool(cfg SessionCollabConfig) tool.Tool {
	return channelAliasTool{name: "channel_invite", action: "invite", cfg: cfg, schema: channelInviteTool{}.Schema}
}

// NewChannelCreateAliasTool builds the deprecated channel_create forwarder.
func NewChannelCreateAliasTool(cfg SessionCollabConfig) tool.Tool {
	return channelAliasTool{name: "channel_create", action: "create", cfg: cfg, schema: channelCreateTool{}.Schema}
}

// NewChannelSetDeputyAliasTool builds the deprecated channel_set_deputy forwarder.
func NewChannelSetDeputyAliasTool(cfg SessionCollabConfig) tool.Tool {
	return channelAliasTool{name: "channel_set_deputy", action: "set_deputy", cfg: cfg, schema: channelSetDeputyTool{}.Schema}
}
