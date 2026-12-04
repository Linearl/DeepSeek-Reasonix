package collab

// Task 409 — 群聊式协作视图（多 Agent 协作可视化一期）的 Wails 面。
//
// 一期定位是「只读观察窗」：把已经存在的数据聚合呈现——通讯录（身份目录扫描）、
// 共享忙闲判定（agent.CollabStatusRecords，get_session_status 回答的同一函数）、
// 任务卡（sessioncollab.CardStore，create/update_task_card 落盘的同一批文件）、
// 已投递往来（sessioncollab.MailStore.History）、频道实体自身的读口
// （collabchannel.Store: ListChannels/Messages/FanoutStates，任务 349）。
// 不加新协议、不建第二份存储、没有写入路径（409 正文原则 3 + 4：与 Cue 的
// 差异 = 本任务是用户观察窗，不制造 AI 互聊内容）。
//
// 绑定模式沿 collab_inbox_app.go（任务 320）：每次调用自包含，用完即关，
// 不持有跨调用的文件句柄。

import (
	"context"
	"strings"

	"reasonix/internal/collabchannel"
	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
)

// collabViewSessionCap bounds one overview page: the directory can be large,
// and the panel is a group roster, not an audit export. The status records'
// own order is the scan's newest-first page.
const collabViewSessionCap = 50

// CollabViewCard is the session's current task card (409 内容 2 进度维度：
// 派单 → 执行 → 回执复用任务卡状态机，不新造状态).
type CollabViewCard struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	UpdatedAt int64  `json:"updatedAt"`
}

// CollabViewExchange is the session's most recent delivered mail touching it
// (最近一条往来). Delivered mail only — a queued send is nobody's exchange
// (与 320 契约 ② 同一口径).
type CollabViewExchange struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Preview  string `json:"preview"`
	At       int64  `json:"at"`
	ThreadID string `json:"threadId,omitempty"`
}

// CollabViewSession is one roster row: who, what state, on which task.
// State reuses the get_session_status vocabulary verbatim (running | queued |
// idle | unknown) — the panel and the tool can never disagree about a peer.
type CollabViewSession struct {
	ContactID    string              `json:"contactId"`
	TopicID      string              `json:"topicId,omitempty"`
	Title        string              `json:"title"`
	Purpose      string              `json:"purpose,omitempty"`
	IdentityType string              `json:"identityType,omitempty"`
	State        string              `json:"state"`
	LastActivity int64               `json:"lastActivity"`
	UnreadInbox  int                 `json:"unreadInbox"`
	Card         *CollabViewCard     `json:"card,omitempty"`
	LastExchange *CollabViewExchange `json:"lastExchange,omitempty"`
}

// CollabViewOverview is one overview snapshot. sessions may be empty — an
// empty collaboration directory renders the panel's empty state, never an
// error (409 验收: 空态不劣化现状).
type CollabViewOverview struct {
	Sessions    []CollabViewSession `json:"sessions"`
	GeneratedAt int64               `json:"generatedAt"`
}

// CollabChannelMessageView is one channel line plus its per-recipient
// delivery rows (349: delivered/read are per member and never merged — the
// panel annotates each member's 送达/已读 from these rows).
type CollabChannelMessageView struct {
	ID     string `json:"id"`
	Sender string `json:"sender"`
	Body   string `json:"body"`
	At     int64  `json:"at"`
	// 802: 取消墓碑时间（0=未撤回）。前端把 cancelledAt>0 的行渲染成
	// 「已取消」而不是正文（349 Cancel 语义：墓碑保时间与发送方）。
	CancelledAt int64                     `json:"cancelledAt,omitempty"`
	Fanout      []collabchannel.FanoutRow `json:"fanout,omitempty"`
	// tl1406 发布期路由注记：仅发送返回值携带（历史读零污染）。
	RoutedTo   []string `json:"routedTo,omitempty"`
	Deputyless bool     `json:"deputyless,omitempty"`
}

// CollabChannelReadView is one channel read: the channel header plus its
// recent lines oldest-first.
type CollabChannelReadView struct {
	Channel  collabchannel.Channel      `json:"channel"`
	Messages []CollabChannelMessageView `json:"messages"`
}

// collabViewCardFor picks the session's CURRENT card: contact match first
// (assignee, then initiator), session-path fallback for pre-contact cards;
// among matches an open card (running/pending/blocked) beats a terminal one,
// then the most recently updated wins.
func CardFor(cards []sessioncollab.Card, contactID, sessionPath string) *CollabViewCard {
	rank := func(c sessioncollab.Card) int {
		switch c.Status {
		case sessioncollab.StatusRunning:
			return 0
		case sessioncollab.StatusPending:
			return 1
		case sessioncollab.StatusBlocked:
			return 2
		default:
			return 3
		}
	}
	var best *sessioncollab.Card
	for i := range cards {
		c := cards[i]
		match := (c.Assignee != "" && c.Assignee == contactID) ||
			(c.Initiator != "" && c.Initiator == contactID) ||
			(sessionPath != "" && c.SessionTo == sessionPath)
		if !match {
			continue
		}
		if best == nil || rank(c) < rank(*best) || (rank(c) == rank(*best) && c.UpdatedAt > best.UpdatedAt) {
			best = &cards[i]
		}
	}
	if best == nil {
		return nil
	}
	return &CollabViewCard{ID: best.ID, Title: best.Title, Status: string(best.Status), UpdatedAt: best.UpdatedAt}
}

// collabViewLastExchanges maps every contact to its most recent delivered
// mail row (History is newest-first, so the first hit per contact wins).
// degraded=true（锁繁忙，任务 511）时返回空表：群里少一列「最近往来」可以，
// 用别的会话的信冒充不行。
func LastExchanges() map[string]CollabViewExchange {
	out := map[string]CollabViewExchange{}
	mail := sessioncollab.NewMailStore(config.SessionCollabMailDir())
	rows, degraded := mail.History(context.Background())
	if degraded {
		return out
	}
	for _, hrow := range rows {
		preview := hrow.Mail.Body
		if i := strings.IndexByte(preview, '\n'); i >= 0 {
			preview = preview[:i]
		}
		for _, contact := range []string{hrow.Mail.From, hrow.Mail.To} {
			if contact == "" {
				continue
			}
			if _, ok := out[contact]; ok {
				continue
			}
			out[contact] = CollabViewExchange{
				From:     hrow.Mail.From,
				To:       hrow.Mail.To,
				Preview:  preview,
				At:       hrow.Mail.At,
				ThreadID: hrow.Mail.ThreadID,
			}
		}
	}
	return out
}

// ListCollabChannels answers the panel's channel roster from the 349 entity's
// own read verb — zero view-side reimplementation.
func ListChannels() ([]collabchannel.Channel, error) {
	store, err := collabchannel.Open(config.SessionCollabMailDir())
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return store.ListChannels()
}

// ReadCollabChannel returns one channel's header plus its recent lines with
// per-recipient fan-out rows attached (每成员送达/已读标注). limit <= 0 uses
// 50; hard max 200 (the panel is a chat tail, not an export).
// tl1780: 与 ChannelMessagesForHuman 共用 readCollabChannelView 读主体——
// 本入口固定从头（sinceMs=0）读且不触发 human 已读标记，与原实现逐行等价。
func ReadChannelHead(ref string, limit int) (CollabChannelReadView, error) {
	return ReadChannelView(ref, 0, limit, false)
}
