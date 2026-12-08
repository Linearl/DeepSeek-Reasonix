package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"reasonix/internal/collabchannel"
	"reasonix/internal/config"
	"reasonix/internal/tool"
)

// Task 349: the three channel tools (查看频道 / 获取消息 / 发送消息 — the
// 0928 拍板 tool set, names kept short per task 174). They share the channel
// entity over the mailbox root: sending PUBLISHES to the channel's SQLite log
// and expands to per-member single sends through the task-309 MailStore —
// there is no second delivery channel.

// channelSpawn kicks the background fan-out drain after a publish. It is a
// package seam so tests capture the job instead of racing the production
// goroutine (and its 2-5s member pacing).
var channelSpawn = func(job func()) { go job() }

// channelDrainTimeout bounds one background fan-out pass (a large channel at
// 2-5s per member stays well inside this).
const channelDrainTimeout = 10 * time.Minute

func channelStore(cfg SessionCollabConfig) (*collabchannel.Store, error) {
	mailDir := cfg.MailDir
	if mailDir == "" {
		mailDir = config.SessionCollabMailDir()
	}
	if strings.TrimSpace(mailDir) == "" {
		return nil, fmt.Errorf("collabchannel: no mail directory configured")
	}
	store, err := collabchannel.Open(mailDir)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// advanceChannelReadOnDrain is the tl1563 consume-side read advance for
// drain_inbox (口径：进入上下文 且 回合运行中 — a tool call only runs inside
// a turn, so consuming mail into the tool result IS "in context while the
// member's turn is running"). Best-effort by contract: failures are logged
// and never fail the drain, mirroring the task 309 SendReadReceipt calls
// beside which it runs. deliveryIDs are mailbox ids (fanout chf_ ids for
// channel fan-out copies); direct-session mail ids match no fanout row and
// move zero rows, so callers may pass every taken id without pre-filtering.
func advanceChannelReadOnDrain(mailDir, member string, deliveryIDs []string) {
	if strings.TrimSpace(member) == "" || len(deliveryIDs) == 0 {
		return
	}
	store, err := collabchannel.Open(mailDir)
	if err != nil {
		log.Printf("[session-collab] channel read advance: open store: %v", err)
		return
	}
	defer store.Close()
	if _, err := store.MarkReadByDelivery(member, deliveryIDs); err != nil {
		log.Printf("[session-collab] channel read advance: mark read for %s: %v", member, err)
	}
}

// ── channel_list (查看频道) ────────────────────────────────────────────────

type channelListTool struct{ cfg SessionCollabConfig }

// NewChannelListTool builds the channel directory reader.
func NewChannelListTool(cfg SessionCollabConfig) tool.Tool { return channelListTool{cfg: cfg} }

func (channelListTool) Name() string { return "channel_list" }

func (channelListTool) Description() string {
	return "List the chat channels this session can see (task 349): name, topic, members and message count for each. Channels are virtual addresses — send with channel_send, read history with channel_read. Read-only. Experimental."
}

func (channelListTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer","description":"Max channels to return (default 50, max 200)."}},"required":[]}`)
}

func (channelListTool) ReadOnly() bool { return true }

func (t channelListTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Limit int `json:"limit"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &p)
	}
	store, err := channelStore(t.cfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	channels, err := store.ListChannels()
	if err != nil {
		return "", err
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	truncated := len(channels) > limit
	if truncated {
		channels = channels[:limit]
	}
	out, _ := json.Marshal(map[string]any{
		"returned":  len(channels),
		"truncated": truncated,
		"channels":  channels,
	})
	return string(out), nil
}

// ── channel_read (获取消息) ────────────────────────────────────────────────

type channelReadTool struct{ cfg SessionCollabConfig }

// NewChannelReadTool builds the channel history reader (marks the caller's
// own per-recipient read rows as a side effect — consumption, not mutation
// of anyone else's state, hence ReadOnly=false like drain_inbox).
func NewChannelReadTool(cfg SessionCollabConfig) tool.Tool { return channelReadTool{cfg: cfg} }

func (channelReadTool) Name() string { return "channel_read" }

func (channelReadTool) Description() string {
	return "Read a chat channel's message history (task 349), chronological, limit default 50 / hard max 500 (optional since = ms epoch). Reading marks the returned messages as read FOR THE CALLING SESSION ONLY — read state is per member and never touches anyone else's. Channel messages are the pub/sub log; the same text is also fanned into each member's session mailbox as a followup. Experimental."
}

func (channelReadTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"channel":{"type":"string","description":"Channel name or id."},"limit":{"type":"integer","description":"Max messages (default 50, hard max 500)."},"since":{"type":"integer","description":"Only messages at/after this ms epoch."}},"required":["channel"]}`)
}

func (channelReadTool) ReadOnly() bool { return false }

func (t channelReadTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Channel string `json:"channel"`
		Limit   int    `json:"limit"`
		Since   int64  `json:"since"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Channel) == "" {
		return "", fmt.Errorf("channel_read: channel is required")
	}
	store, err := channelStore(t.cfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	msgs, err := store.Messages(p.Channel, p.Since, p.Limit)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	marked := 0
	if viewer := t.cfg.currentContactID(); viewer != "" && len(ids) > 0 {
		// Per-recipient read: rows keyed (message, member=viewer) — a member
		// who was not fanned this message simply marks nothing.
		if n, err := store.MarkRead(p.Channel, viewer, ids); err == nil {
			marked = n
		}
	}
	out, _ := json.Marshal(map[string]any{
		"channel":    p.Channel,
		"returned":   len(msgs),
		"markedRead": marked,
		"messages":   msgs,
	})
	return string(out), nil
}

// ── channel_send (发送消息) ────────────────────────────────────────────────

type channelSendTool struct{ cfg SessionCollabConfig }

// NewChannelSendTool builds the publish half (pub/sub write + queued fan-out).
func NewChannelSendTool(cfg SessionCollabConfig) tool.Tool { return channelSendTool{cfg: cfg} }

func (channelSendTool) Name() string { return "channel_send" }

func (channelSendTool) Description() string {
	return "Send a message to a chat channel (task 349): the message lands in the channel's SQLite history AND is queued for delivery through the session mailbox (task 309 — no separate broadcast channel), paced 2-5s apart under the channel's hourly message cap. Delivery routing (tl1406): an explicit @-mention delivers to the @'d members only (@<contact_id> as shown by channel_list — display names do not resolve on this tool); without a mention the message routes to the channel's deputy manager alone; a human-owned channel with no deputy delivers to NOTHING (members still see the line in channel history) and the reply carries deputyless=true. Returns the message id, how many members the message was queued for (queuedFor) and the deputyless flag; delivery continues in the background. The sending session is never a recipient of its own message (it already has the line in channel history). Experimental."
}

func (channelSendTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"channel":{"type":"string","description":"Channel name or id."},"message":{"type":"string","description":"Message body."}},"required":["channel","message"]}`)
}

func (channelSendTool) ReadOnly() bool { return false }

func (t channelSendTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Channel string `json:"channel"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Channel) == "" || strings.TrimSpace(p.Message) == "" {
		return "", fmt.Errorf("channel_send: channel and message are required")
	}
	sender := t.cfg.currentContactID()
	if sender == "" {
		return "", fmt.Errorf("channel_send: no session identity — call from a registered session")
	}
	store, err := channelStore(t.cfg)
	if err != nil {
		return "", err
	}
	msg, err := store.Publish(p.Channel, sender, p.Message)
	if err != nil {
		_ = store.Close()
		return "", err
	}
	_ = store.Close()
	// tl1406：queuedFor 如实上报路由结果（msg.RoutedTo），不再是「全员-自己」
	// 的群发口径——有副管理员的未 @ 消息报 1，无副管理员的 human 群报 0 并带
	// deputyless=true（调用方可据此向用户转述「没人收到，成员仍可查历史」）。
	queued := len(msg.RoutedTo)
	mailDir := t.cfg.MailDir
	if mailDir == "" {
		mailDir = config.SessionCollabMailDir()
	}
	// Background fan-out: its own store instance (the tool's handle is closed
	// above), serialized with other drains by the instance mutex + SQLite.
	channelSpawn(func() {
		drain, err := collabchannel.Open(mailDir)
		if err != nil {
			return
		}
		defer drain.Close()
		ctx, cancel := context.WithTimeout(context.Background(), channelDrainTimeout)
		defer cancel()
		_, _ = drain.DrainFanout(ctx)
	})
	out, _ := json.Marshal(map[string]any{
		"channel":    p.Channel,
		"messageId":  msg.ID,
		"queuedFor":  queued,
		"deputyless": msg.Deputyless,
		"at":         msg.At,
		"note":       "fan-out paced in the background (2-5s per member, delivery=followup, hourly cap enforced); deputyless=true means nobody was queued (un-@ on a human group with no deputy — history still readable)",
	})
	return string(out), nil
}

// ── channel_cancel (取消消息) ──────────────────────────────────────────────

type channelCancelTool struct{ cfg SessionCollabConfig }

// NewChannelCancelTool builds the retract half: tombstone the channel log and
// stop every not-yet-delivered copy (本段增量, 20261002 派单工具集).
func NewChannelCancelTool(cfg SessionCollabConfig) tool.Tool { return channelCancelTool{cfg: cfg} }

func (channelCancelTool) Name() string { return "channel_cancel" }

func (channelCancelTool) Description() string {
	return "Cancel a message YOU previously sent to a chat channel (task 349): the channel history is marked cancelled (later channel_read / md exports show it as cancelled) and every not-yet-delivered copy is stopped before it reaches that member's mailbox. Copies already delivered into other members' mailboxes cannot be retracted — the mailbox belongs to the recipient; the tool reports how many were stopped vs already delivered. Only the original sender can cancel. Experimental."
}

func (channelCancelTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"channel":{"type":"string","description":"Channel name or id."},"messageId":{"type":"string","description":"The channel message id (chm_…) to cancel."}},"required":["channel","messageId"]}`)
}

func (channelCancelTool) ReadOnly() bool { return false }

func (t channelCancelTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Channel   string `json:"channel"`
		MessageID string `json:"messageId"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Channel) == "" || strings.TrimSpace(p.MessageID) == "" {
		return "", fmt.Errorf("channel_cancel: channel and messageId are required")
	}
	caller := t.cfg.currentContactID()
	if caller == "" {
		return "", fmt.Errorf("channel_cancel: no session identity — call from a registered session")
	}
	store, err := channelStore(t.cfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	res, err := store.Cancel(p.Channel, p.MessageID, caller)
	if err != nil {
		return "", err
	}
	out, _ := json.Marshal(map[string]any{
		"channel":          p.Channel,
		"messageId":        res.MessageID,
		"cancelledAt":      res.CancelledAt,
		"cancelledQueued":  res.CancelledQueued,
		"alreadyDelivered": res.AlreadyDelivered,
		"alreadyCancelled": res.AlreadyCancelled,
		"note":             "pending fan-out stopped and history tombstoned; copies already delivered to member mailboxes are not retracted",
	})
	return string(out), nil
}

// ── channel_invite (拉人进群, tl1721) ─────────────────────────────────────

type channelInviteTool struct{ cfg SessionCollabConfig }

// NewChannelInviteTool builds the membership-grow half (任务 856 ⑤ 的工具面
// 缺口): desktop 桥 ChannelInvite 与本工具走同一个 Store.Invite → requireManager
// 判断（owner OR deputy）——ChannelInvite 权限同源，desktop 有而 agent 无
// 的载体缺口由本工具补齐（有权限无工具 → 权限+工具两面齐）。
func NewChannelInviteTool(cfg SessionCollabConfig) tool.Tool { return channelInviteTool{cfg: cfg} }

func (channelInviteTool) Name() string { return "channel_invite" }

func (channelInviteTool) Description() string {
	return "Invite one or more sessions into a chat channel (tl1721, the agent-side half of the desktop invite). Permission is the same ChannelInvite the desktop uses: only the channel OWNER or the appointed DEPUTY manager may invite — an ordinary member is refused (ErrNotOwner). Contacts are session contact ids as shown by channel_list memberDetails; inviting the human is not possible here (the human joins from the desktop UI). Idempotent per contact: members already in the channel stay. Returns the updated channel roster. Experimental."
}

func (channelInviteTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"channel":{"type":"string","description":"Channel name or id."},"contacts":{"type":"array","items":{"type":"string"},"description":"Session contact ids to invite (see channel_list memberDetails)."}},"required":["channel","contacts"]}`)
}

func (channelInviteTool) ReadOnly() bool { return false }

func (t channelInviteTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Channel  string   `json:"channel"`
		Contacts []string `json:"contacts"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Channel) == "" {
		return "", fmt.Errorf("channel_invite: channel is required")
	}
	trimmed := make([]string, 0, len(p.Contacts))
	for _, c := range p.Contacts {
		if c = strings.TrimSpace(c); c != "" {
			trimmed = append(trimmed, c)
		}
	}
	if len(trimmed) == 0 {
		return "", fmt.Errorf("channel_invite: contacts is required (session contact ids)")
	}
	caller := t.cfg.currentContactID()
	if caller == "" {
		return "", fmt.Errorf("channel_invite: no session identity — call from a registered session")
	}
	// 副管理员拉人先例（856 ⑤）同样只拉会话：human:local 的行类型是 human，
	// 本工具按 MemberTypeSession 插行，把 human 拉成会话是类型污染——拒绝并
	// 指明正确入口（错误文案给的下一步已存在：human 从桌面 UI 入群）。
	for _, c := range trimmed {
		if c == collabchannel.HumanLocal {
			return "", fmt.Errorf("channel_invite: %s is the human — the human joins channels from the desktop UI, not through this tool", collabchannel.HumanLocal)
		}
	}
	store, err := channelStore(t.cfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	// 权限同源：Store.Invite 内 requireManager（owner OR deputy）——与 desktop
	// 桥 ChannelInvite 完全同一判断面，普通成员在这里被 ErrNotOwner 拒绝。
	if err := store.Invite(p.Channel, caller, trimmed...); err != nil {
		return "", err
	}
	updated, err := store.Channel(p.Channel)
	if err != nil {
		return "", err
	}
	out, _ := json.Marshal(map[string]any{
		"channel":  updated.ID,
		"name":     updated.Name,
		"invited":  trimmed,
		"members":  updated.Members,
		"deputyId": updated.DeputyID,
		"note":     "invited as session members (idempotent); permission = ChannelInvite (owner or deputy, same check as the desktop panel)",
	})
	return string(out), nil
}

// ── channel_create (tl2099 方案①: the deputy founds a group) ─────────────

type channelCreateTool struct{ cfg SessionCollabConfig }

// NewChannelCreateTool builds the agent-side founding entry (tl2099): a
// deputy-manager Agent may create a new group on its own. The human is the
// fixed owner of every agent-founded group (方案② 零新权限模型) and the group
// starts human-muted (方案③ 建群默认免扰开 — the human still sees everything
// on open).
func NewChannelCreateTool(cfg SessionCollabConfig) tool.Tool { return channelCreateTool{cfg: cfg} }

func (channelCreateTool) Name() string { return "channel_create" }

func (channelCreateTool) Description() string {
	return "Create a new chat channel as a deputy manager (tl2099): eligibility = you must CURRENTLY be the deputy of at least one human-owned channel (channel_list deputyId) — anyone else is refused. The new group is founded with the human (human:local) as its OWNER (they can open and read the full history), you as the DEPUTY by default (or the member you name in deputy), and human notifications muted by default (the human opens the group to read; un-muting is the human's drawer switch). Members are the session contact ids you list (you are always added); the deputy must be one of them. After creation you can re-assign the deputy with channel_set_deputy and coordinate work there with channel_send/channel_read. Experimental."
}

func (channelCreateTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","description":"Channel name (unique)."},"topic":{"type":"string","description":"Optional topic."},"members":{"type":"array","items":{"type":"string"},"description":"Session contact ids to add as members (you are always added yourself)."},"deputy":{"type":"string","description":"Session contact id to appoint as deputy (must be in members; default = yourself)."},"hourlyLimit":{"type":"integer","description":"Hourly message cap (default 30)."}},"required":["name"]}`)
}

func (channelCreateTool) ReadOnly() bool { return false }

func (t channelCreateTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Name        string   `json:"name"`
		Topic       string   `json:"topic"`
		Members     []string `json:"members"`
		Deputy      string   `json:"deputy"`
		HourlyLimit int      `json:"hourlyLimit"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Name) == "" {
		return "", fmt.Errorf("channel_create: name is required")
	}
	caller := t.cfg.currentContactID()
	if caller == "" {
		return "", fmt.Errorf("channel_create: no session identity — call from a registered session")
	}
	if caller == collabchannel.HumanLocal {
		return "", fmt.Errorf("channel_create: %s founds groups from the desktop UI, not through this tool", collabchannel.HumanLocal)
	}
	store, err := channelStore(t.cfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	// 方案① 建群资格（入口校验，测试钉死）：调用者当前是某 human 群的副
	// 管理员才可建群；否则给出已存在的下一步（human 群主在详情抽屉任命）。
	eligible, err := store.ContactIsDeputyOfHumanChannel(caller)
	if err != nil {
		return "", err
	}
	if !eligible {
		return "", fmt.Errorf("channel_create: %s is not the deputy of any human-owned channel — group founding needs that credential; ask the human owner to appoint you in a channel's detail drawer (设为副管理员) first", caller)
	}
	trimmed := make([]string, 0, len(p.Members))
	for _, m := range p.Members {
		if m = strings.TrimSpace(m); m != "" && m != collabchannel.HumanLocal {
			trimmed = append(trimmed, m)
		}
	}
	// 方案②：deputy=入参（缺省=建群者自任，Store 落默认）；派他必须是群内
	// 会话成员（Store 校验，错误文案给出已存在的下一步）。
	created, err := store.CreateChannelAsDeputy(p.Name, p.Topic, p.HourlyLimit, caller, p.Deputy, trimmed...)
	if err != nil {
		return "", err
	}
	out, _ := json.Marshal(map[string]any{
		"channel":    created.ID,
		"name":       created.Name,
		"ownerId":    created.OwnerID,
		"deputyId":   created.DeputyID,
		"members":    created.Members,
		"humanMuted": created.HumanMuted,
		"note":       "founded with the human as owner and you as deputy (default self-appointment); human notifications start muted — the human can read everything by opening the group",
	})
	return string(out), nil
}

// ── channel_set_deputy (tl2099 方案②: the deputy assigns the deputy seat) ─

type channelSetDeputyTool struct{ cfg SessionCollabConfig }

// NewChannelSetDeputyTool exposes the deputy-assignment calling surface to
// sessions (tl2099 方案②: SetDeputy 无 actor 校验，只需暴露调用面 — the user
// ruling keeps the zero-new-permission model: the store check (human-owned
// channel, target is a session member) is the whole gate; WHO calls carries no
// extra credential).
func NewChannelSetDeputyTool(cfg SessionCollabConfig) tool.Tool {
	return channelSetDeputyTool{cfg: cfg}
}

func (channelSetDeputyTool) Name() string { return "channel_set_deputy" }

func (channelSetDeputyTool) Description() string {
	return "Appoint the deputy manager of a human-owned chat channel (tl2099 方案②): replaces the current deputy (re-appointment = replacement, same as the desktop panel). The target must be a session MEMBER of that channel (never the human, never the owner); the channel must be human-owned (agent-founded groups qualify — the human is their owner). No caller credential is required by design (zero new permission model): coordinate with your human before re-assigning someone else's group. The deputy gains the invite permission. Experimental."
}

func (channelSetDeputyTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"channel":{"type":"string","description":"Channel name or id."},"contact":{"type":"string","description":"Session contact id to appoint as deputy (must be a session member of the channel)."}},"required":["channel","contact"]}`)
}

func (channelSetDeputyTool) ReadOnly() bool { return false }

func (t channelSetDeputyTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Channel string `json:"channel"`
		Contact string `json:"contact"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Channel) == "" {
		return "", fmt.Errorf("channel_set_deputy: channel is required")
	}
	if strings.TrimSpace(p.Contact) == "" {
		return "", fmt.Errorf("channel_set_deputy: contact is required (a session member of the channel)")
	}
	if p.Contact == collabchannel.HumanLocal {
		return "", fmt.Errorf("channel_set_deputy: %s cannot be the deputy (deputies are conversations)", collabchannel.HumanLocal)
	}
	store, err := channelStore(t.cfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	updated, err := store.SetDeputy(p.Channel, p.Contact)
	if err != nil {
		return "", err
	}
	out, _ := json.Marshal(map[string]any{
		"channel":  updated.ID,
		"name":     updated.Name,
		"deputyId": updated.DeputyID,
		"note":     "deputy appointed (re-appointment replaces the previous one); the deputy carries the invite permission",
	})
	return string(out), nil
}
