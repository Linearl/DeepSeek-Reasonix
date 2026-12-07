package collab

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/sessioncollab"
)

// tl2081 —— ask 审批信留痕的宿主半边（审批桶/自动化桶的数据生产者）。
//
// 控制器半边（internal/control/ask_mail.go）在 ask 到达审批面/被自动策略
// 裁决时调用本文件的 recorder；这里把它落成协作信件库里的一条 kind=approval
// 留痕信（发起）+ 一条裁决记录（collabinbox 视图状态）。信件中心五桶 UI
// 早已接线（task 320 d），本文件只补数据生产侧——零 UI 改动、零新机制。
//
// 收件箱选择（关键设计）：收件人固定为专用审计信箱 ask-audit。审批记录的
// 唯一存在性要求是「信在库里、泵不取走」：
//   - 没有会话认领该 contact → 信件泵（desktop pump 按 contactID Claim）
//     永远不会取走它 → 留痕信不可能被注入任何 agent 上下文，也不触发投递
//     回执链；
//   - 非 sc_ 前缀 → 会话删除清理规则（任务 464 的 deleted() 判据只对 sc_
//     contact 生效）永远不会把它当「已删会话」清掉；保留期（默认 7d）照常
//     管它的年龄。
// 落库后立即结算已读游标（Ack，归属 ask_audit）：无认领者 ⇒ 无 Claim 竞态，
// 结算纯本地；审批留痕是视图不是待办，不应顶未读角标（AC1.1 只要求信在，
// AC1.3 的子态高亮走 Approver/decidedBy）。
// ⚠️ 为什么不用 human:local（803 的本地人身份）：Windows 文件名禁冒号，
// inboxPath("human:local") 会把整封信写进 NTFS 备选数据流（ADS 黑洞），
// History 的 *.inbox.jsonl 扫描永远看不见——本批实测踩中后改定。
//
// 失败边界：写信/结算/裁决任何一步失败都只记 WARN 日志，绝不影响 ask 链路
// （feedback 通知同款约定；控制器半边对 "" mailID 与空 decider 直接跳过）。

// AskApprovalMailbox is the recipient mailbox for ask approval records — a
// dedicated audit contact NO session owns, so the delivery pump can never
// claim (and inject) a record from it. Deliberately not sc_-prefixed (the
// task-464 session-deletion cleanup only ever prunes sc_ contacts) and
// deliberately colon-free (a colon in the contact id would turn the inbox
// file into an NTFS alternate data stream on Windows — a silent black hole).
const AskApprovalMailbox = "ask-audit"

// AskApprovalRecipientTitle is the recipient display fallback the panel shows
// when the directory has no row for the mailbox (task 462 fallback chain:
// live roster name > ToTitle > short id).
const AskApprovalRecipientTitle = "审批留痕"

// AskApprovalKind stamps the record so collabinbox.classify hits the approval
// bucket explicitly (priority 1: 显式 kind 戳 > Approver > 身份 > 兜底).
const AskApprovalKind = "approval"

// askApprovalRecorder is the control.AskApprovalRecorder implementation the
// desktop wires into boot.Options (tl2081). Stateless: every call resolves
// the mail dir and the session's contact fresh.
type askApprovalRecorder struct{}

// AskApprovalMailRecorder returns the tl2081 recorder value for boot.Options
// wiring. The concrete type satisfies the controller's interface structurally,
// so this package does not need to import internal/control.
func AskApprovalMailRecorder() askApprovalRecorder { return askApprovalRecorder{} }

// AskApprovalInitiated delivers one kind=approval record into the local
// human's mailbox and returns its mail id ("" = nothing recorded: session not
// addressable, mail dir unavailable, or delivery failed — all logged).
func (askApprovalRecorder) AskApprovalInitiated(sessionPath string, questions []event.AskQuestion) string {
	sessionPath = strings.TrimSpace(sessionPath)
	contact := agent.SessionContactID(sessionPath)
	if contact == "" {
		// Not an addressable collaboration session — no mailbox identity to
		// attribute the record to. Honest absence, never a guess.
		return ""
	}
	mailDir := config.SessionCollabMailDir()
	if strings.TrimSpace(mailDir) == "" {
		return ""
	}
	at := time.Now()
	store := sessioncollab.NewMailStore(mailDir)
	msg, err := store.Deliver(context.Background(), sessioncollab.MailMessage{
		From:        contact,
		FromSession: sessionPath,
		To:          AskApprovalMailbox,
		ToTitle:     AskApprovalRecipientTitle,
		Approver:    contact, // 待我审 的判定人：发起会话的拍板人（task 225 语义）
		Body:        askApprovalBody(sessionPath, contact, questions, at),
		Delivery:    string(sessioncollab.DeliveryFollowup),
		Kind:        AskApprovalKind,
		At:          at.UnixMilli(),
	})
	if err != nil {
		slog.Warn("ask approval mail: deliver record failed (ask continues)", "err", err)
		return ""
	}
	// Settle the read cursor immediately (owner ask_audit): the record is a
	// view, not an actionable request — it must not hold the unread badge.
	// Race-free by construction: no session claims this mailbox.
	if aerr := store.AckWithOwner(context.Background(), sessioncollab.AckOwnerAskAudit, AskApprovalMailbox, msg.ID); aerr != nil {
		slog.Warn("ask approval mail: settle read cursor failed (record stays, badge may light)", "id", msg.ID, "err", aerr)
	}
	return msg.ID
}

// AskApprovalDecided records the decider (task 320 d「裁决者必须记录」)
// through the same store path the panel's 已裁决 button uses, so a backfill
// and an automatic record converge on one state file.
func (askApprovalRecorder) AskApprovalDecided(mailID, decider string) {
	if strings.TrimSpace(mailID) == "" || strings.TrimSpace(decider) == "" {
		return // the controller never calls with empty values; defensive no-op
	}
	if _, err := InboxStore().Decide(collabInboxCtx(), mailID, decider); err != nil {
		slog.Warn("ask approval mail: record decider failed (ask continues)", "id", mailID, "by", decider, "err", err)
	}
}

// askApprovalBody renders the self-contained record body (AC1.1: ask 标题/
// 选项摘要 + 发起会话 + 时间). Lines are rune-bounded so a chatty ask cannot
// bloat the inbox; the full text lives in the transcript (事件流是权威).
func askApprovalBody(sessionPath, contact string, questions []event.AskQuestion, at time.Time) string {
	var b strings.Builder
	for i, q := range questions {
		if i > 0 {
			b.WriteString("\n")
		}
		header := clipRunes(strings.TrimSpace(q.Header), 60)
		prompt := clipRunes(strings.TrimSpace(q.Prompt), 200)
		if i == 0 {
			if header != "" {
				fmt.Fprintf(&b, "审批 ask：%s", header)
				if prompt != "" {
					fmt.Fprintf(&b, " — %s", prompt)
				}
			} else {
				fmt.Fprintf(&b, "审批 ask：%s", prompt)
			}
			b.WriteString("\n")
		} else {
			fmt.Fprintf(&b, "问题 %d：%s\n", i+1, prompt)
		}
		for j, o := range q.Options {
			line := fmt.Sprintf("  %s. %s", string(rune('A'+j)), clipRunes(strings.TrimSpace(o.Label), 120))
			if desc := clipRunes(strings.TrimSpace(o.Description), 120); desc != "" {
				line += "（" + desc + "）"
			}
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	fmt.Fprintf(&b, "发起: %s（contact %s）\n", clipRunes(sessionPath, 240), contact)
	fmt.Fprintf(&b, "时间: %s\n", at.Format(time.RFC3339))
	b.WriteString("本条为留痕视图：审批动作在会话面板原链路完成，无需回信（tl2081）。")
	return b.String()
}

// clipRunes bounds s to max runes with an ellipsis suffix.
func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
