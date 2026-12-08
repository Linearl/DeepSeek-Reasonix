// Collab 群聊/收件箱/视图的 main 侧绑定面（tl2009 批次B）。
//
// 实现本体在 internal/desktop/collab（channel/cancel/inbox/view 四组 +
// identity 扫描缓存）；本文件只留：wails 绑定壳（§4.0 形态，签名零变更）、
// 触 App 状态的宿主面（collabInboxViewer / collabViewCards /
// GetCollabViewOverview 装配 / 信件到达观察者）、wails 模型类型别名。

package main

import (
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/collab"
	"reasonix/internal/agent"
	"reasonix/internal/collabchannel"
	"reasonix/internal/collabinbox"
	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
)

// ── 类型别名：wails 绑定面模型名保持不变 ──────────────────────────────────

type CollabViewCard = collab.CollabViewCard

type CollabViewExchange = collab.CollabViewExchange

type CollabViewSession = collab.CollabViewSession

type CollabViewOverview = collab.CollabViewOverview

type CollabChannelMessageView = collab.CollabChannelMessageView

type CollabChannelReadView = collab.CollabChannelReadView

type CollabInboxCleanResult = collab.CleanResult

// collinboxSnapshot pins the wire type name for the Wails bindings.
type collinboxSnapshot = collabinbox.Snapshot

// ── Channel 人类面（task 803/802/856）────────────────────────────────────

func (a *App) ChannelCreateForHuman(name, topic string, hourlyLimit int) (collabchannel.Channel, error) {
	return collab.CreateForHuman(name, topic, hourlyLimit)
}

func (a *App) ChannelJoinHuman(ref string) (collabchannel.Channel, error) {
	return collab.JoinHuman(ref)
}

func (a *App) ChannelLeaveHuman(ref string) error {
	return collab.LeaveHuman(ref)
}

func (a *App) ChannelDissolveForHuman(ref string) error {
	return collab.DissolveForHuman(ref)
}

func (a *App) ChannelClearHistoryForHuman(ref string) (collabchannel.ClearResult, error) {
	return collab.ClearHistoryForHuman(ref)
}

func (a *App) ChannelRestoreHistoryForHuman(ref string) (collabchannel.Channel, error) {
	return collab.RestoreHistoryForHuman(ref)
}

func (a *App) ChannelSendFromHuman(ref, body string) (collabchannel.Message, error) {
	names := humanMentionNames(a.ListAddressableSessions())
	return collab.SendFromHuman(ref, body, names)
}

func (a *App) ChannelInvite(ref string, contactIDs []string) (collabchannel.Channel, error) {
	return collab.Invite(ref, contactIDs)
}

func (a *App) ChannelSetDeputy(ref, contactID string) (collabchannel.Channel, error) {
	return collab.SetDeputy(ref, contactID)
}

// ChannelSetHumanMuted flips the human do-not-disturb switch (tl2099 方案③):
// agent-founded groups start muted; this is the human's drawer toggle to
// un-mute (notifications back) or re-mute. Mute gates notifications only —
// the human keeps full visibility (open and read unchanged).
func (a *App) ChannelSetHumanMuted(ref string, muted bool) (collabchannel.Channel, error) {
	return collab.SetHumanMuted(ref, muted)
}

func (a *App) ChannelRemoveMember(ref, contactID string) (collabchannel.Channel, error) {
	return collab.RemoveMember(ref, contactID)
}

func (a *App) ChannelMessagesForHuman(ref string, sinceMs int64, limit int) (CollabChannelReadView, error) {
	return collab.ReadChannelView(ref, sinceMs, limit, true)
}

func (a *App) ChannelCancelFromHuman(ref, messageID string) (collabchannel.CancelResult, error) {
	return collab.CancelFromHuman(ref, messageID)
}

func (a *App) ListCollabChannels() ([]collabchannel.Channel, error) {
	return collab.ListChannels()
}

func (a *App) ReadCollabChannel(ref string, limit int) (CollabChannelReadView, error) {
	return collab.ReadChannelView(ref, 0, limit, false)
}

// humanMentionNames builds the @-alias map for the human send face (tl1406):
// roster title/purpose per contact — the same needles the composer inserts
// ("@<directoryTitle> ", directoryTitle = title || purpose || contact id) and
// the bubble renderer highlights — plus bilingual self-tokens for human:local
// ("@我"/"@You", mirroring collabGroup.chat.you; self-routing is moot anyway
// since the sender is never fanned). Roster rows without a ContactID (the
// human is not in the directory) are skipped; the resolver never widens the
// recipient set beyond current roster members, so stale rows are inert.
func humanMentionNames(rows []AddressableSessionView) map[string][]string {
	names := map[string][]string{collabchannel.HumanLocal: {"我", "You"}}
	for _, row := range rows {
		if row.ContactID == "" {
			continue
		}
		var aliases []string
		if row.Title != "" {
			aliases = append(aliases, row.Title)
		}
		if row.Purpose != "" {
			aliases = append(aliases, row.Purpose)
		}
		if len(aliases) > 0 {
			names[row.ContactID] = aliases
		}
	}
	return names
}

// ── Inbox 面板（task 320/461/511/600/856/1696）───────────────────────────

// collabInboxViewer is the calling window's own contact id — it drives the
// approval sub-states (待我审 / 我发起的). No active session → "" and those
// sub-states simply stay false (honest absence, never a guess).
func (a *App) collabInboxViewer() string {
	if a == nil {
		return ""
	}
	if tab := a.activeTab(); tab != nil && tab.SessionPath != "" {
		return agent.SessionContactID(tab.SessionPath)
	}
	return ""
}

func (a *App) ListCollabMail(bucket, from, to, state string, limit int, includeDismissed bool, order string) (collabinbox.Snapshot, error) {
	return collab.ListMail(bucket, from, to, state, limit, includeDismissed, order, a.collabInboxViewer())
}

func (a *App) ListCollabMailChains(bucket string, limit int) (collabinbox.ChainSnapshot, error) {
	return collab.ListMailChains(bucket, limit, a.collabInboxViewer())
}

func (a *App) ReadCollabMail(id string) (collabinbox.MailDetail, error) {
	return collab.ReadMail(id, a.collabInboxViewer())
}

func (a *App) CountUnreadCollabMail() (int64, error) {
	return collab.CountUnread()
}

func (a *App) DismissCollabMail(ids []string) (collinboxSnapshot, error) {
	return collab.Dismiss(ids)
}

func (a *App) UndismissCollabMail(ids []string) (collinboxSnapshot, error) {
	return collab.Undismiss(ids)
}

func (a *App) MarkCollabMailRead(ids []string) (collinboxSnapshot, error) {
	return collab.MarkRead(ids)
}

func (a *App) MarkCollabMailDecided(messageID, by string) (collinboxSnapshot, error) {
	return collab.Decide(messageID, by)
}

func (a *App) SetCollabMailRetention(retention string) (collinboxSnapshot, error) {
	return collab.SetRetention(retention)
}

func (a *App) SetCollabMailCleanupRule(rule string) (collinboxSnapshot, error) {
	return collab.SetCleanupRule(rule)
}

func (a *App) CleanCollabMailNow() (CollabInboxCleanResult, error) {
	return collab.CleanNow(a.collabInboxViewer())
}

func (a *App) ListCollabDirectChains(limit int) (collabinbox.DirectChainSnapshot, error) {
	return collab.ListDirectChains(limit)
}

func (a *App) ReadCollabDirectChain(pairID string, limit int) (collabinbox.DirectChainReadView, error) {
	return collab.ReadDirectChain(pairID, limit)
}

func (a *App) DeleteCollabMail(ids []string) (collinboxSnapshot, error) {
	return collab.Delete(ids)
}

func (a *App) ClearAllCollabMail() (CollabInboxCleanResult, error) {
	return collab.ClearAll()
}

func (a *App) ListCollabSentMail(limit int) (collabinbox.SentDispatchSnapshot, error) {
	return collab.ListSentMail(limit)
}

// ── View 总览（task 409）────────────────────────────────────────────────

// collabViewStatusOverride is the test seam for the in-process probe — nil in
// production, where the overview always answers from a.collabSessionStatus
// (the same walk OnSessionStatus wires into boot). A bare test App owns no
// controllers, so without the seam every row would honestly read unknown and
// the running/queued/idle mapping could only be pinned agent-side.
var collabViewStatusOverride func(contactID string) (running bool, lastTurnAtMS int64, pending int, known bool)

// collabViewSessionCap bounds one overview page: the directory can be large,
// and the panel is a group roster, not an audit export. The status records'
// own order is the scan's newest-first page.
const collabViewSessionCap = 50

// GetCollabViewOverview aggregates the roster (409 内容 1): live
// directory sessions × shared status judgement × current task card × last
// exchange. All read-only, all existing data sources.
func (a *App) GetCollabViewOverview() (CollabViewOverview, error) {
	out := CollabViewOverview{
		Sessions:    []CollabViewSession{},
		GeneratedAt: time.Now().UnixMilli(),
	}

	// One directory walk for the descriptive fields (purpose / identity type);
	// the status records below re-walk it for the shared judgement — two cheap
	// metadata scans, and the state NEVER comes from this file's own logic.
	// 任务 600：直接复用收件箱面的 30s TTL 扫描缓存，群聊视图的轮询不再
	// 额外打穿全目录（单次扫描实测可达秒级，两个面板各扫各的会把轮询成本翻倍）。
	identities := collab.ScanIdentityDirectoryCached()
	byContact := make(map[string]sessioncollab.Identity, len(identities))
	for _, id := range identities {
		if id.Archived {
			continue
		}
		if id.ContactID != "" {
			byContact[id.ContactID] = id
		}
	}

	status := a.collabSessionStatus
	if collabViewStatusOverride != nil {
		status = collabViewStatusOverride
	}
	cfg := agent.SessionCollabConfig{
		SessionDir:    config.SessionDir(),
		MailDir:       config.SessionCollabMailDir(),
		SessionStatus: status,
	}
	records, _, _ := agent.CollabStatusRecords(cfg, nil)

	cards := a.collabViewCards()
	exchanges := collab.LastExchanges()

	for _, record := range records {
		if len(out.Sessions) >= collabViewSessionCap {
			break
		}
		contactID, _ := record["contactId"].(string)
		row := CollabViewSession{
			ContactID:   contactID,
			State:       "unknown",
			UnreadInbox: 0,
		}
		row.Title, _ = record["title"].(string)
		row.TopicID, _ = record["topicId"].(string)
		row.State, _ = record["state"].(string)
		row.LastActivity, _ = record["lastActivity"].(int64)
		row.UnreadInbox, _ = record["unreadInbox"].(int)
		if id, ok := byContact[contactID]; ok {
			row.Purpose = id.Purpose
			row.IdentityType = id.IdentityType
			row.Card = collab.CardFor(cards, contactID, id.SessionPath)
		}
		if ex, ok := exchanges[contactID]; ok {
			exCopy := ex
			row.LastExchange = &exCopy
		}
		out.Sessions = append(out.Sessions, row)
	}
	return out, nil
}

// collabViewCards lists the task cards under every workspace root this App
// can see through its live controllers (honest scope: a runtime this process
// cannot see may have cards under roots not listed here — those sessions
// report state=unknown anyway). Newest-updated first (CardStore's order).
func (a *App) collabViewCards() []sessioncollab.Card {
	seen := map[string]bool{}
	var out []sessioncollab.Card
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.ctrl == nil {
			continue
		}
		root, ok := safeControllerWorkspaceRoot(target.ctrl)
		if !ok || strings.TrimSpace(root) == "" || seen[root] {
			continue
		}
		seen[root] = true
		cards, err := sessioncollab.NewCardStore(root).List()
		if err != nil {
			continue
		}
		out = append(out, cards...)
	}
	return out
}
