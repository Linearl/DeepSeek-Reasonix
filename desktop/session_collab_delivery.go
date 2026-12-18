package main

// session_collab_delivery.go — 协作投递泵投递内层面（tl2011 D 批纯移动拆分，源 session_collab.go）。
// drain/applyPendingPurges、deliverToTarget/deliverOne、回执、verifyHop、发方通知/静音、降级打点、死信可达性（任务548 P0-2）。
// 方法体逐字节搬运零变更。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"log/slog"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/appstate"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/secrets"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
)

// applyPendingPurposes stamps purpose + contact_id onto sessions whose topic
// was created with a purpose but had no transcript yet. This is the second half
// of "create a session in a group": the first half cannot know the file path.
func (p *sessionCollabPump) applyPendingPurposes() {
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewPendingPurposeStore(mailDir)
	pending := store.List()
	if len(pending) == 0 {
		return
	}
	a := p.app
	a.mu.Lock()
	type topicTab struct {
		topicID string
		path    string
	}
	var candidates []topicTab
	for _, tab := range a.tabs {
		if tab == nil || tab.Removed || tab.Ctrl == nil {
			continue
		}
		topicID := strings.TrimSpace(tab.TopicID)
		path := strings.TrimSpace(tab.Ctrl.SessionPath())
		if topicID == "" || path == "" {
			continue
		}
		candidates = append(candidates, topicTab{topicID: topicID, path: path})
	}
	a.mu.Unlock()

	for _, c := range candidates {
		purpose, ok := pending[c.topicID]
		if !ok {
			continue
		}
		if _, err := agent.SetSessionPurpose(c.path, purpose); err != nil {
			log.Printf("[session-collab] stamp purpose on %s: %v", c.path, err)
			continue
		}
		if err := store.Clear(c.topicID); err != nil {
			log.Printf("[session-collab] clear pending purpose %s: %v", c.topicID, err)
		}
	}
}

func (p *sessionCollabPump) drain(respectBackoff bool) SessionCollabDrainResult {
	p.applyPendingPurposes()
	// Task 224 redo (user ruling): when experimental_collab_background_delivery
	// is on, the host pump does NOT stand up sessions or deliver — no new tab
	// ever appears in the tab bar. Messages stay in MailStore and are consumed
	// exclusively by the agent's drain_inbox tool. Visibility: mailbox only
	// (drain_inbox / get_session_status unreadInbox). Backpressure: none needed
	// — the pump skips entirely, so there is no deliverOne retry loop.
	if collabBackgroundDelivery() {
		return SessionCollabDrainResult{}
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return SessionCollabDrainResult{}
	}
	mail := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	pendingContacts := mail.PendingContacts()

	// Deliverability is not "is there a visible tab": a session whose runtime is
	// alive with no tab (detached) can take work exactly like an open one, and a
	// session with neither is opened so the work can land. Only if the open fails
	// does the message wait — never the other way round.
	covered := map[string]bool{}
	var result SessionCollabDrainResult
	now := time.Now()

	for _, target := range p.app.sessionCollabLiveTargets(pendingContacts) {
		covered[target.contactID] = true
		if respectBackoff && !p.contactRetryDue(target.contactID, now) {
			continue
		}
		delivered, refused, err := p.deliverToTarget(target)
		if err != nil {
			// Task 485 P2: a failed pass used to retry every pump tick (4-5s),
			// each attempt logging a WARN — the 2026-10-05 lease leak turned
			// that into 568 refused lines in half an hour. Back the contact
			// off (doubling, capped); a settled delivery resets it.
			p.deferContactRetry(target.contactID, now)
			// tl1747: the contact-level retry moment gets its structured record.
			logContactRetryFailed(p, target.contactID, target.topicID, "contact_pass_failed")
		} else {
			// tl1747: a success that closes an active failure chain is the
			// numerator of the retry success rate — one record per recovered
			// chain, carrying the failed-pass count it recovered from.
			if prev := p.contactRetryFailures(target.contactID); prev > 0 {
				logContactRetryRecovered(target.contactID, target.topicID, prev)
			}
			p.resetContactRetry(target.contactID)
		}
		result.Delivered += delivered
		result.Refused += refused
		if delivered == 0 && refused == 0 && err == nil {
			continue
		}
		entry := SessionCollabDrainTarget{
			TabID:     target.tabID,
			ContactID: target.contactID,
			Delivered: delivered,
			Refused:   refused,
		}
		if target.detached {
			entry.TabID = target.tabID + " (detached)"
		}
		if err != nil {
			entry.Error = err.Error()
			log.Printf("[session-collab] target %s contact %s: %v", entry.TabID, target.contactID, err)
		}
		result.Targets = append(result.Targets, entry)
	}

	// Nothing running for this contact: stand the session up so the next pass
	// can deliver. An open failure is logged, not acked, so the message stays.
	roster := p.app.collabRosterIndex()
	for _, contact := range pendingContacts {
		if covered[contact] {
			continue
		}
		if respectBackoff && !p.contactRetryDue(contact, now) {
			continue
		}
		id, ok := roster[contact]
		if !ok || id.Archived || strings.TrimSpace(id.SessionPath) == "" {
			continue
		}
		// 任务1206（开轮仲裁 SSOT）：补位前问仲裁层——「可开轮?谁负责」。
		// 责任方已在（可见 tab/detached/构建在飞）则让位，下一 pass 的 live
		// targets 自然接管；租约在他处不空转撞锁；认领竞争失败（桥/恢复链
		// 已在拉起）即短路——887 的「桥+drain 同窗双开」由此收口。时机未变：
		// 仍是同一循环、同一 backoff、同一 pass。
		release, gate := p.app.wakeStandUpGate(id.SessionPath, wakeClaimantDrain)
		if !gate.Granted {
			p.app.recordWakeOutcome(appstate.WakeLedgerEntry{
				SessionPath: id.SessionPath,
				ContactID:   contact,
				Claimant:    string(wakeClaimantDrain),
				Outcome:     gate.Outcome,
				Reason:      gate.Reason,
				At:          now,
			})
			continue
		}
		// Open the session so the next pass can deliver. When
		// experimental_collab_background_delivery is on, drain() already
		// returned early above — this path only runs with the switch off.
		// Task 264: with session_collab_background on, the stand-up builds a
		// DETACHED runtime (no tab in the bar — the user's final ruling);
		// delivery semantics are unchanged, the next pass lands through the
		// detached branch. Off keeps the baseline: open + auto-activate.
		open := p.app.OpenTopicSession
		if collabOpenDetached() {
			open = p.app.OpenTopicSessionDetached
		}
		if _, err := open(id.Scope, id.Workspace, id.TopicID, id.SessionPath); err != nil {
			// codeql[go/clear-text-logging] the flagged chain only carries the
			// provider env-var NAME from config validation errors, never the
			// key value; RedactError also strips any provider-echoed key text.
			p.deferContactRetry(contact, now)
			// tl1747: the stand-up failure also arms the contact's backoff, so
			// it counts as a retrying failure too (decision_reason distinguishes
			// it from a failed delivery pass).
			logContactRetryFailed(p, contact, "", "session_open_failed")
			p.app.recordWakeOutcome(appstate.WakeLedgerEntry{
				SessionPath: id.SessionPath,
				ContactID:   contact,
				Claimant:    string(wakeClaimantDrain),
				Outcome:     wakeFailed,
				Reason:      secrets.RedactError(err),
				At:          now,
			})
			release()
			log.Printf("[session-collab] cannot open session for contact %s (%s): %v", contact, id.Title, secrets.RedactError(err))
			continue
		}
		p.app.recordWakeOutcome(appstate.WakeLedgerEntry{
			SessionPath: id.SessionPath,
			ContactID:   contact,
			Claimant:    string(wakeClaimantDrain),
			Outcome:     wakeOpened,
			At:          now,
		})
		release()
		log.Printf("[session-collab] opened session %q to accept a message for contact %s (background=%v)", id.Title, contact, collabOpenDetached())
	}
	return result
}

// sessionCollabTarget is one place mail can land: a visible tab, or a detached
// runtime that outlived its tab. Reasonix's model is that closing a tab does not
// necessarily stop the work — detachedSessions holds exactly those runtimes, so
// collaboration must be able to reach them without opening a tab.
type sessionCollabTarget struct {
	tabID     string
	contactID string
	// detached marks a target with no visible tab: the controller is reached
	// through the runtime, not through inboxCtrl(tabID).
	detached bool
	// activeTab marks the currently focused tab. A followup queued into it is
	// invisible in the transcript until the turn finishes, so delivery prefers
	// a mid-turn steer.
	activeTab bool
	// topicID (task 1022) is the conversation this target's controller is
	// bound to. The cascade routeAsk screen reads it to tell a
	// heartbeat/守护线 topic (never a legal ask-responder target) from a
	// human one; empty means "unknown" and fails closed in the control layer.
	topicID string
	ctrl    control.SessionAPI
}

// deliverToTarget hands every pending message to the target and acks only what
// is settled. A delivery failure is NOT acked, so the next pass retries it, and
// the sender is told once. Acking a message before it is in the target's inbox
// would make delivery at-most-once — the failure mode where a user's task
// disappears with nothing but a local log line.
func (p *sessionCollabPump) deliverToTarget(target sessionCollabTarget) (delivered, refused int, err error) {
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return 0, 0, nil
	}
	mail := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	// tl1340: resolve the gate ONCE per target pass — roster and rosters are
	// snapshots; every message in this pass is judged against the same
	// policy inputs (determinism within a pass).
	gateOn := collabAdmissionGateEnabled()
	var admit func(sessioncollab.MailMessage) sessioncollab.AdmissionDecision
	var allow, deny []string
	var roster map[string]sessioncollab.Identity
	if gateOn {
		allow, deny = collabAdmissionLists()
		roster = p.app.collabRosterIndex()
		admit = func(msg sessioncollab.MailMessage) sessioncollab.AdmissionDecision {
			return resolveCollabAdmissionDecision(msg, roster, allow, deny)
		}
	}
	return runCollabDelivery(mail, target.contactID, collabDelivery{
		Enqueue: func(msg sessioncollab.MailMessage, body string, forceFollowup bool) (bool, error) {
			return p.deliverOne(target, msg, body, forceFollowup)
		},
		Notify: p.notifySenderOnce,
		// 任务894：无需行动回执（steer 降级等）走 UI 通知层，不注入模型。
		NotifySilent: p.silenceSenderNotice,
		DeriveHop:    p.verifyHop,
		Render:       sessionCollabDeliveryText,
		// 任务585: a settled 570 receipt proves a prior pass handed this message
		// over already — re-claiming it after a restart must not re-inject it.
		SettledReceipt: func(msg sessioncollab.MailMessage) string {
			if r, ok := mail.DeliveryReceipt(msg.ID); ok && sessioncollab.DeliveryReceiptSettled(r.Outcome) {
				return r.Outcome
			}
			return ""
		},
		// 任务 570 c1: every settle outcome lands in the receipt store, so the
		// sender can query the truth by message id instead of trusting the
		// "queued" green light.
		RecordReceipt: p.recordDeliveryReceipt,
		// Task 225: a settled delivery binds the target's approval prompts to
		// this sender for the grant window — the task-source registration the
		// cascade delegate resolves later.
		OnDelivered: func(msg sessioncollab.MailMessage) { registerCascadeGrant(msg.To, msg.From) },
		// tl1340: the admission code gate + structured decision log ride the
		// experimental_collab_admission_gate switch; admit=nil/observ=false
		// keeps the legacy path byte-identical.
		Admit:      admit,
		Observ:     gateOn,
		TopicLabel: target.topicID,
	})
}

// recordDeliveryReceipt persists one message's settle outcome (任务 570 c1).
// Best-effort: a receipt failure never changes the delivery decision — the
// message itself is already settled or still pending at this point, and the
// pump logs the loss so it is not silent.
func (p *sessionCollabPump) recordDeliveryReceipt(msg sessioncollab.MailMessage, outcome, detail string) {
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	if err := store.RecordDeliveryReceipt(context.Background(), sessioncollab.DeliveryReceipt{
		MessageID: msg.ID,
		From:      msg.From,
		To:        msg.To,
		Delivery:  msg.Delivery,
		Outcome:   outcome,
		Detail:    detail,
	}); err != nil {
		log.Printf("[session-collab] delivery receipt for %s (%s): %v", msg.ID, outcome, err)
	}
}

// inboxDispatchExhausted surfaces the 任务579 controller-side retry exhaustion
// (runtime unpublished, bounded 5/15/45s budget spent) as a 任务570 delivery
// receipt — get_message_status can then answer the sender truthfully instead
// of the queued_followup green light standing forever. The idle-turn bridge
// records the same outcome from its own budget; the latest write wins.
// Best-effort: the item itself stays queued in the inbox, never dropped.
func (a *App) inboxDispatchExhausted(info control.InboxDispatchExhausted) {
	if info.CollabMsgID == "" {
		return // local queue entry: no mail message to answer
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	detail := fmt.Sprintf("目标空闲开轮尝试 %d 次未成功（%v）；消息仍保留在目标会话收件箱队列，未丢失，可人工重试", info.Attempts, info.Err)
	if err := store.RecordDeliveryReceipt(context.Background(), sessioncollab.DeliveryReceipt{
		MessageID: info.CollabMsgID,
		From:      strings.TrimPrefix(info.Source, "collab:"),
		To:        info.CollabMailTo,
		Outcome:   sessioncollab.ReceiptOpenRetryExhausted,
		Detail:    detail,
		Attempts:  info.Attempts,
	}); err != nil {
		log.Printf("[session-collab] dispatch exhaustion receipt for %s: %v", info.CollabMsgID, err)
	}
	// tl1340 ③: the queued_followup → exhausted moment gets its structured
	// decision record (why this message will not move, and for whom).
	// tl1747: exhaustion is one of the three counted reliability outcomes, so
	// the record no longer rides the admission gate switch; retry_cap names
	// the controller's bounded budget (5/15/45s = 3 retries).
	lastErr := ""
	if info.Err != nil {
		lastErr = info.Err.Error()
	}
	logDeliveryDecision(slog.LevelWarn, "degraded", "open_retry_exhausted", info.CollabMailTo, "",
		"msg_id", info.CollabMsgID,
		"source", info.Source,
		"item_id", info.ItemID,
		"attempts", info.Attempts,
		"retry_cap", control.InboxRuntimeRetryAttempts,
		"err", lastErr)
}

// verifyHop derives the chain depth from the thread the message answers instead
// of trusting the number the sender typed. A reply that names a parent thread
// gets parent.Hop+1 — mechanically, so a relay cannot declare itself a first
// hop. A message that claims to be a reply but carries no resolvable parent is
// refused, because its depth is unverifiable.
//
// Residual, stated plainly: a sender that fabricates a brand-new thread (no
// parent) legitimately starts a new chain at hop 0. That is a new conversation,
// not a hidden relay, but it does mean the ceiling bounds *threaded* chains
// rather than every possible message.
func (p *sessionCollabPump) verifyHop(msg sessioncollab.MailMessage) (int, error) {
	isReply := msg.ThreadID != "" && msg.ThreadID != msg.ID
	if !isReply {
		if msg.Hop > 0 {
			// Claiming depth without a parent to derive it from.
			return 0, fmt.Errorf("hop=%d claimed but threadId does not name a parent", msg.Hop)
		}
		return 0, nil
	}
	if strings.TrimSpace(msg.From) == "" {
		return 0, fmt.Errorf("reply has no sender to resolve thread %s", msg.ThreadID)
	}
	mailDir := config.SessionCollabMailDir()
	// Task 194 + 156.B: the predicates (thread must live in the sender's own mailbox,
	// and must have been opened by the peer being answered) live in sessioncollab so the
	// tool layer and this pump cannot drift apart.
	parent, _, perr := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit()).ResolveReplyParent(msg)
	if perr != nil {
		return 0, perr
	}
	derived := parent.Hop + 1
	if derived > sessionCollabHopLimit() {
		return derived, errSessionCollabHopExhausted
	}
	return derived, nil
}

// notifySenderOnce writes a status note back to the sender's mailbox at most
// once per (message, kind), so a target that stays unavailable for hours does
// not turn into a mail flood while still never being silent.
func (p *sessionCollabPump) notifySenderOnce(msg sessioncollab.MailMessage, kind, note string) {
	if strings.TrimSpace(msg.From) == "" {
		return
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	if !store.MarkNotified(msg.From, msg.ID+":"+kind) {
		log.Printf("[session-collab] %s notice for %s already sent", kind, msg.ID)
		return
	}
	log.Printf("[session-collab] %s for message %s from %s", kind, msg.ID, msg.From)
	// 任务548 P0-2（死信可达）：状态通知必须走「新链形态」——不拷回原消息的
	// Hop/ThreadID。历史形态把 Hop+ThreadID 原样拷回且 From 留空，通知自身在
	// 发送方的泵会被 verifyHop 二次拒收（threadId 非空 ⇒ 视为 reply，而 reply
	// 无 From ⇒ "reply has no sender"；threadId 为空而 hop>0 ⇒ "claimed but
	// no parent"）——2026-10-06 事故里四封拒收通知全数如此，派活方对「消息
	// 被拒」永久失聪。新链形态（Hop=0、threadId 留空、From=目标 contact）
	// isReply=false 且 hop=0，必过溯源门；原 messageId 与拒因已在正文里。
	// 代价：同步 wait 不再按 threadId 提前命中状态通知，会等满超时后在本通知
	// 落邮箱时读到——换来的是死信信号在一切拒收场景下可达。
	if _, err := store.Deliver(context.Background(), sessioncollab.MailMessage{
		From:    msg.To, // 目标会话（泵所在方）是通知的真实来源
		To:      msg.From,
		Body:    note,
		Hop:     0,
		ReplyTo: "",
		Kind:    "system", // 任务461 P8 ②：平台状态通知自动已读，不顶未读数
	}); err != nil {
		log.Printf("[session-collab] %s notice to %s failed: %v", kind, msg.From, err)
	}
}

// silenceSenderNotice (任务894) 是无需行动回执的降级通道：通知对人必须仍
// 可见（静默 ≠ 不可见），但绝不成为独立的模型消息（这正是本任务要省掉的
// 轮次成本）。可见面按可达性排序：
//  1. 570 回执存储——同一结算点已写入，get_message_status(messageId) 按 id
//     可查，跨进程/跨机器通用（talk_to_session 返回值就带 messageId）；
//  2. Notice 事件——发送方是本窗口存活会话时，打进它所在 tab 的事件通道
//     （UI 通知层，人可见、模型不可见）；
//  3. 日志行。
//
// 反向守卫（漏行动拦截）：需行动结局走到这里是调用点分级错误——静默会吞掉
// 发送方的行动信号，所以大声记日志并回退到注入通道（notifySenderOnce），
// 宁可多一个轮次也不丢行动。
func (p *sessionCollabPump) silenceSenderNotice(msg sessioncollab.MailMessage, kind, outcome, text string) {
	if sessioncollab.ReceiptNeedsAction(outcome) {
		log.Printf("[session-collab] WARN misrouted %s notice for %s (outcome=%s): action-needed tier must inject — falling back to the sender mailbox channel", kind, msg.ID, outcome)
		p.notifySenderOnce(msg, kind, text)
		return
	}
	log.Printf("[session-collab] %s for message %s settled without sender action — UI notice layer only (no model injection)", kind, msg.ID)
	if p.app == nil {
		return
	}
	for _, t := range p.app.sessionCollabLiveTargets(nil) {
		if t.contactID != msg.From || t.tabID == "" {
			continue
		}
		p.app.noticeCodeForTab(t.tabID, event.LevelInfo, event.NoticeCodeCollabDeliverySilent, text)
		return
	}
	// 发送方不在本窗口（另一进程/机器，或已关闭）：本侧的义务只有日志与
	// 570 回执——发送方按 messageId 用 get_message_status 查终态。
}

// deliverOne hands one message to the target. It reports whether a steer
// actually injected, so the caller can tell the sender when it degraded. A
// detached target is reached through its controller — there is no visible tab
// to address by id. forceFollowup (tl1340) is the admission gate's inferred
// verdict: the message lands as a queued follow-up regardless of its delivery
// mode — no mid-turn steer is attempted.
func (p *sessionCollabPump) deliverOne(target sessionCollabTarget, msg sessioncollab.MailMessage, body string, forceFollowup bool) (bool, error) {
	// Task 309: the idempotency key defaults to content-based (from, thread,
	// body) — a retried send mints a fresh msg.ID but must dedup onto the
	// original delivery, and the pump's own redelivery of the same mail lands
	// on the same key too. The store still rejects differing content under
	// one key. [agent] session_collab_mail_idempotent_default=false restores
	// the per-message key (no content dedup).
	idem := "collab:" + msg.ID
	if config.SessionCollabMailIdempotentEnabled() {
		sum := sha256.Sum256([]byte(msg.From + "\x00" + msg.ThreadID + "\x00" + strings.TrimSpace(msg.Body)))
		idem = "collab:" + msg.From + ":" + msg.ThreadID + ":" + hex.EncodeToString(sum[:8])
	}
	// Task 221: stamp the sender into the envelope Source so the drain-time
	// merge can group by sender structurally ("collab:<contactID>") instead of
	// parsing the rendered header text.
	source := "collab:" + msg.From
	if target.detached {
		if target.ctrl == nil {
			return false, fmt.Errorf("detached runtime has no controller")
		}
		if msg.Delivery != string(sessioncollab.DeliverySteer) || forceFollowup {
			_, err := p.app.enqueueInboxWithControllerSource(target.tabID, target.ctrl, sessioninbox.IntentFollowup, body, body, nil, idem, false, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
			return false, collabAdmissionErr(err)
		}
		receipt, err := p.app.enqueueInboxWithControllerSource(target.tabID, target.ctrl, sessioninbox.IntentSteer, body, body, nil, idem, true, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
		if err != nil {
			return false, collabAdmissionErr(err)
		}
		steered := sessionCollabReceiptSteered(receipt.Disposition)
		if !steered {
			log.Printf("[session-collab] steer degraded to follow-up for %s (disposition=%s)", msg.To, receipt.Disposition)
			p.logSteerDegraded(target, msg, receipt.Disposition)
		}
		return steered, nil
	}
	// A followup queued into a tab that is already running a turn is invisible
	// in the transcript until that turn finishes — and the user sees nothing.
	// When the target is the currently active tab, steer it mid-turn so the
	// message is rendered immediately. The existing steer path already falls
	// back to a queued follow-up when the target cannot take a steer, so this
	// degrades safely.
	ctrl, ctrlErr := p.app.inboxCtrl(target.tabID)
	if ctrlErr != nil {
		return false, ctrlErr
	}
	if forceFollowup || (msg.Delivery != string(sessioncollab.DeliverySteer) && !target.activeTab) {
		_, err := p.app.enqueueInboxWithControllerSource(target.tabID, ctrl, sessioninbox.IntentFollowup, body, body, nil, idem, false, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
		return false, collabAdmissionErr(err)
	}
	receipt, err := p.app.enqueueInboxWithControllerSource(target.tabID, ctrl, sessioninbox.IntentSteer, body, body, nil, idem, true, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
	if err != nil {
		// Steer rejected: fall back to a queued follow-up so the message is not lost.
		if msg.Delivery != string(sessioncollab.DeliverySteer) {
			_, ferr := p.app.enqueueInboxWithControllerSource(target.tabID, ctrl, sessioninbox.IntentFollowup, body, body, nil, idem, false, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
			if ferr != nil {
				return false, collabAdmissionErr(ferr)
			}
			return false, nil
		}
		return false, collabAdmissionErr(err)
	}
	steered := sessionCollabReceiptSteered(receipt.Disposition)
	if !steered {
		log.Printf("[session-collab] steer degraded to follow-up for %s (disposition=%s)", msg.To, receipt.Disposition)
		p.logSteerDegraded(target, msg, receipt.Disposition)
	}
	return steered, nil
}

// logSteerDegraded is the tl1340 structured record for an admission that
// degraded from a steer to a queued follow-up inside deliverOne (disposition
// detail lives here; the caller's degraded record names the outcome class).
// Gate-off pump passes emit nothing new.
func (p *sessionCollabPump) logSteerDegraded(target sessionCollabTarget, msg sessioncollab.MailMessage, disposition string) {
	if !collabAdmissionGateEnabled() {
		return
	}
	logDeliveryDecision(slog.LevelWarn, "degraded", "steer_admission_degraded", target.contactID, target.topicID,
		"msg_id", msg.ID, "from", msg.From, "disposition", disposition)
}
