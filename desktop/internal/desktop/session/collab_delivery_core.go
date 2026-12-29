package session

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"reasonix/internal/control"

	"reasonix/internal/agent"
	"reasonix/internal/collabinbox"
	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"

	"reasonix/internal/boot"
)

// collab_delivery_core.go — 会话协作投递纯核（tl2011 波C1 迁移自根
// session_collab.go/session_collab_admission.go；分层归属=域服务）。
// 形态实况=草案②修正：CollabDelivery 已是完备注入体（11 个 func 字段，
// B 批 bot BridgeDeps 同款），RunCollabDelivery 零 App 依赖——迁出=投递核+
// 文本族+retry 退避状态机+admission 纯判定面+config 读面+lock sidecar 回收。
// pump 生命周期（Start/Stop/loop/drain/deliverToTarget/deliverOne 等持
// p.app 17 seam 的方法）、创建/删除编排 6 App 方法、roster 扫描 10 AppM
// 为宿主件三类（Locked 编排/扫描壳/绑定方法）留 main——铁律归宿，G 批
// 随消费面走。tl1340/894/570/585/225/485/224/264 注释随符号走。

// CollabRetryDelay is the wait after the failures-th consecutive failed pass
// (failures >= 1): 5s, 10s, 20s, ... capped at 5 minutes. Pure so the
// schedule is pinned by a table test.
func CollabRetryDelay(failures int) time.Duration {
	if failures <= 1 {
		return CollabRetryBackoffBase
	}
	d := CollabRetryBackoffBase
	for i := 1; i < failures; i++ {
		d *= 2
		if d >= CollabRetryBackoffMax {
			return CollabRetryBackoffMax
		}
	}
	return d
}

// CollabRetryState is one contact's consecutive-failure chain: the count
// drives the doubling schedule, notBefore gates the next pump pass.
type CollabRetryState struct {
	Failures  int
	NotBefore time.Time
}

// SyncCollabInboxMergeMode arms the drain merge for a successful pass read.
// A failed reload must leave the previously armed mode untouched.
func SyncCollabInboxMergeMode(cfg *config.Config) {
	if cfg != nil {
		control.SetCollabInboxMergeMode(cfg.Agent.CollabInboxMerge)
	}
}

// CollabBackgroundDelivery resolves the task-224 gate: when the experimental
// background-delivery switch is on, collab delivery opens the target tab
// inactive so the woken conversation runs without stealing focus, and the
// host pump skips MailStore entirely (drain_inbox becomes the sole consumer).
// minor-1 (audit-2): this gate MUST be the same resolution the boot
// registration used. A live config.Load() here let an ON→OFF flip without a
// restart resume the pump under a still-registered drain_inbox, reopening the
// M-a double-consume race on the read-only Claim cursor. It now reads the
// boot-published snapshot; an unreadable config resolved to false at boot and
// stays false for the process lifetime.
func CollabBackgroundDelivery() bool {
	return boot.CollabDrainInboxGate()
}

// CollabOpenDetachedFromConfig is the task-264 pure branch (two-mode test).
// On: pump stand-ups build a detached runtime instead of a visible tab.
// Unlike the 224 gate this is a live panel setting — it is read per drain
// pass so a settings flip applies without a restart, and it never changes
// delivery semantics (only where the runtime lands).
func CollabOpenDetachedFromConfig(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	return cfg.Agent.SessionCollabBackground
}

func CollabOpenDetached() bool {
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	return CollabOpenDetachedFromConfig(cfg)
}

// CollabDelivery is the injectable seam for one tab's delivery pass, so the
// loss path (a failing target) is testable without a live desktop.
type CollabDelivery struct {
	// enqueue hands one rendered message to the target. steered reports whether
	// a steer actually injected; err means the target could not take it.
	// forceFollowup (tl1340) is the admission gate's inferred verdict: the
	// message must land as a queued follow-up, never a mid-turn steer.
	Enqueue func(msg sessioncollab.MailMessage, body string, forceFollowup bool) (steered bool, err error)
	// notify writes a status note back to the sender (once per key).
	Notify func(msg sessioncollab.MailMessage, kind, text string)
	// notifySilent (任务894) is the 无需行动 tier's demoted channel: a settle
	// notice whose outcome needs no sender action (steer degraded to a queued
	// follow-up) must stay visible to the human WITHOUT becoming an independent
	// model message — it surfaces as a UI notice + the 570 receipt, never in
	// the sender's context. Nil falls back to notify (legacy wiring keeps the
	// injected behavior). The production wiring fail-safes an action-needed
	// outcome arriving here back into the injected channel (漏行动拦截).
	NotifySilent func(msg sessioncollab.MailMessage, kind, outcome, text string)
	// deriveHop returns the chain depth derived from the thread, or an error
	// when provenance cannot be verified.
	DeriveHop func(msg sessioncollab.MailMessage) (int, error)
	// onDelivered (task 225) registers the task-source grant for a settled
	// delivery: target ← sender, so the target's approvals can cascade back.
	OnDelivered func(msg sessioncollab.MailMessage)
	// render builds the text the target reads.
	Render func(msg sessioncollab.MailMessage, effectiveHop int) string
	// recordReceipt (任务 570 c1) persists one message's settle outcome so the
	// sender can query it by id (get_message_status). Nil (tests, direct
	// construction) skips recording — the delivery contract itself is unchanged
	// without it.
	RecordReceipt func(msg sessioncollab.MailMessage, outcome, detail string)
	// settledReceipt (任务585) returns the prior SETTLED outcome for this
	// message from the 570 receipt store, or "" when none exists. The pump then
	// acks and skips: the mail cursor can lose an ack in an update-restart
	// window (write-authority revocation racing the pump's Ack), and once the
	// target consumed + deleted the queue item, a re-claim would enqueue the
	// processed message all over. A settled receipt only exists after an
	// enqueue/steer actually succeeded, so the skip can never drop an
	// undelivered message. Empty return keeps the legacy behavior.
	SettledReceipt func(msg sessioncollab.MailMessage) string
	// admit (tl1340) is the admission code gate: nil keeps the legacy path
	// byte-identical. Non-nil, every claimed message is judged by the policy
	// table BEFORE any semantic step — explicit keeps its delivery intent,
	// inferred is forced to a queued follow-up, ignore settles terminally
	// without injection. The gate never reads the message body for anything
	// but the structural @-mention check (trust boundary: content does not
	// change permissions).
	Admit func(msg sessioncollab.MailMessage) sessioncollab.AdmissionDecision
	// RefreshAdmission updates Admit and Observ together, returning whether
	// the policy changed. An unstable read leaves this batch pending.
	// Nil retains a caller's fixed policy.
	RefreshAdmission func(*CollabDelivery) (bool, error)
	// observ (tl1340) turns on the structured decision log. It rides the same
	// switch as admit; false emits nothing beyond today's log lines.
	Observ bool
	// topicLabel is the target topic id for the decision records' topic field
	// (session is RunCollabDelivery's contactID — the mail coordinate).
	TopicLabel string
}

// notice routes one settle notice by the action tier of the outcome it
// accompanies (任务894：分级判定在回执生成点). 需行动 outcomes keep the
// force-injection notify — the sender's model must see them. 无需行动
// outcomes go to notifySilent (UI 通知层 + 570 回执, 绝不注入模型). A wiring
// without the silent seam falls back to notify so legacy harnesses keep
// today's behavior.
func (d CollabDelivery) notice(msg sessioncollab.MailMessage, kind, outcome, text string) {
	if sessioncollab.ReceiptNeedsAction(outcome) {
		if d.Notify != nil {
			d.Notify(msg, kind, text)
		}
		return
	}
	if d.NotifySilent != nil {
		d.NotifySilent(msg, kind, outcome, text)
		return
	}
	if d.Notify != nil {
		d.Notify(msg, kind, text)
	}
}

// A policy refusal settles without a sender notice. Retrying cannot
// change the decision and a notice could trigger a retry loop.
func (d CollabDelivery) admission(msg sessioncollab.MailMessage, contactID string) sessioncollab.AdmissionDecision {
	if d.Admit == nil {
		return sessioncollab.AdmissionDecision{}
	}
	dec := d.Admit(msg)
	if dec.Verdict == sessioncollab.AdmissionIgnore {
		if d.RecordReceipt != nil {
			d.RecordReceipt(msg, sessioncollab.ReceiptIgnoredAdmission, "admission policy: "+dec.Rule)
		}
		if d.Observ {
			LogAdmissionDecision(slog.LevelWarn, "skipped", "policy_ignore", contactID, d.TopicLabel, msg.ID, dec)
		}
	}
	return dec
}

// RunCollabDelivery is the whole delivery contract in one place: claim without
// consuming, derive the hop, hand over, ack exactly what settled, and report
// anything that did not. Every exit path either acks a message or leaves it for
// the next pass — there is no branch that silently drops it.
func RunCollabDelivery(mail *sessioncollab.MailStore, contactID string, d CollabDelivery) (delivered, refused int, err error) {
	pending, rejected, claimErr := mail.Claim(context.Background(), contactID)
	if claimErr != nil {
		return 0, 0, claimErr
	}

	var acked []string
	var firstErr error
	note := func(e error) {
		if firstErr == nil {
			firstErr = e
		}
	}
	refresh := func() (bool, error) {
		if d.RefreshAdmission == nil {
			return false, nil
		}
		return d.RefreshAdmission(&d)
	}

	// Rejected and already-settled rows need only the log switch. A racing
	// settings edit must not prevent their acknowledgements.
	if len(rejected) > 0 {
		if _, err := refresh(); err != nil {
			d.Observ = false
		}
	}
	for _, msg := range rejected {
		d.recordRejectedHop(msg, contactID)
		acked = append(acked, msg.ID)
		refused++
	}

	for _, msg := range pending {
		if d.SettledReceipt != nil {
			if outcome := d.SettledReceipt(msg); outcome != "" {
				// 任务585: a prior pass already settled this message — the mail
				// cursor lost its ack (update-restart window), but the delivery
				// itself happened. Re-handing a processed message to the target
				// is the repeat-injection the user explicitly ruled out
				// ("已经发过的，不需要重入队列"); settle it quietly instead.
				// Silent on purpose (任务461 P10① precedent): a failure notice
				// would feed retry loops, and nothing failed here.
				log.Printf("[session-collab] skipping re-delivery of %s: already settled by a prior pass (%s)", msg.ID, outcome)
				if _, err := refresh(); err == nil && d.Observ {
					LogDeliveryDecision(slog.LevelInfo, "skipped", "already_settled:"+outcome, contactID, d.TopicLabel, "msg_id", msg.ID, "from", msg.From)
				}
				acked = append(acked, msg.ID)
				delivered++
				continue
			}
		}
		// tl1340: the admission code gate judges BEFORE any semantic step —
		// a policy-ignored message never reaches provenance verification, and
		// the model layer only ever receives an already-decided message.
		// d.Admit == nil keeps the legacy order byte-identical.
		if _, err := refresh(); err != nil {
			note(err)
			break
		}
		dec := d.admission(msg, contactID)
		if dec.Verdict == sessioncollab.AdmissionIgnore {
			acked = append(acked, msg.ID)
			refused++
			continue
		}
		effectiveHop, verr := d.DeriveHop(msg)
		if verr != nil {
			d.recordHopVerificationFailure(msg, contactID, verr)
			acked = append(acked, msg.ID)
			refused++
			continue
		}
		// Parent lookup and rendering can outlive the policy used above.
		// Check all mail here, including a new thread with no parent.
		body := d.Render(msg, effectiveHop)
		changed, refreshErr := refresh()
		if refreshErr != nil {
			note(refreshErr)
			break
		}
		if changed {
			dec = d.admission(msg, contactID)
			if dec.Verdict == sessioncollab.AdmissionIgnore {
				acked = append(acked, msg.ID)
				refused++
				continue
			}
		}
		duplicate, derr := d.enqueueAdmitted(msg, contactID, body, dec)
		if derr != nil {
			note(derr)
			continue
		}
		acked = append(acked, msg.ID)
		delivered++
		// Task 225: a settled delivery binds the target's approvals to this
		// sender for the grant window.
		if !duplicate && d.OnDelivered != nil {
			d.OnDelivered(msg)
		}
	}

	// 任务1017 批C-E：泵的结算留下归属方（「已读未开工」现场归因）。
	if aerr := mail.AckWithOwner(context.Background(), sessioncollab.AckOwnerPump, contactID, acked...); aerr != nil {
		note(aerr)
	}
	return delivered, refused, firstErr
}

func (d *CollabDelivery) recordRejectedHop(msg sessioncollab.MailMessage, contactID string) {
	// Invalid hop or bounded mailbox: the sender must learn why, and the message is settled.
	// 需行动结局（refused）：保留注入通道（任务894 分级后不变）。
	d.notice(msg, "refused_hop", sessioncollab.ReceiptRefusedHop, SessionCollabRefusedHopText(msg))
	if d.RecordReceipt != nil {
		detail := "collaboration chain hop limit reached"
		if !sessioncollab.ValidHop(msg.Hop) {
			detail = sessioncollab.ErrInvalidHop.Error()
		}
		d.RecordReceipt(msg, sessioncollab.ReceiptRefusedHop, detail)
	}
	if d.Observ {
		// tl1340: every skip leaves a searchable trail (no log blind spots).
		LogDeliveryDecision(slog.LevelWarn, "skipped", "refused_hop", contactID, d.TopicLabel, "msg_id", msg.ID, "from", msg.From)
	}
}

func (d *CollabDelivery) recordHopVerificationFailure(msg sessioncollab.MailMessage, contactID string, verr error) {
	// Task 213: the refusal must name its real cause. An exhausted
	// chain is not a provenance failure, and a cross-wired thread is
	// not the same mistake as an unknown one — one catch-all text sent
	// senders hunting for a threadId bug that does not exist.
	// 需行动结局（refused_*，kind 即 570 outcome 词值）：保留注入通道。
	kind, text := SessionCollabRefusalText(msg, verr)
	d.notice(msg, kind, kind, text)
	if d.RecordReceipt != nil {
		// 任务 570 c1: a refusal is terminal — the sender must be able
		// to see it by id, not only as a note that landed unread.
		d.RecordReceipt(msg, kind, verr.Error())
	}
	if d.Observ {
		LogDeliveryDecision(slog.LevelWarn, "skipped", kind, contactID, d.TopicLabel, "msg_id", msg.ID, "from", msg.From, "err", verr.Error())
	}
}

// enqueueAdmitted reports a duplicate separately. It counts as delivered,
// but only a fresh handoff can grant the sender approval rights.
func (d *CollabDelivery) enqueueAdmitted(msg sessioncollab.MailMessage, contactID, body string, dec sessioncollab.AdmissionDecision) (duplicate bool, err error) {
	forceFollowup := dec.Verdict == sessioncollab.AdmissionInferred
	if d.Admit != nil {
		// tl1340: the model layer only receives the policy REFERENCE —
		// version + rule count + this message's verdict. The rules
		// themselves live solely in the table (anti-dual-source-of-truth).
		body = AdmissionPolicyReference(dec) + "\n" + body
	}
	steered, derr := d.Enqueue(msg, body, forceFollowup)
	if derr != nil {
		// 判定放决策点：既识别 deliverOne 包装后的 sentinel，也兜住任何
		// 直接漏出的原始冲突（生产两条路径同语义，测试夹具亦可直注）。
		if errors.Is(derr, ErrCollabDuplicateDelivery) || errors.Is(derr, sessioninbox.ErrIdempotencyConflict) {
			// 任务461 P10①：重发的同内容已在目标收件箱——静默结算（ack），
			// 不给发送方任何「失败」通知：通知会喂养重试循环（实测每
			// 5-6s 一次 conflict 重投风暴）。
			if d.RecordReceipt != nil {
				d.RecordReceipt(msg, sessioncollab.ReceiptQueuedFollowup, "duplicate: target inbox already holds identical content (idempotent resend)")
			}
			if d.Observ {
				LogDeliveryDecision(slog.LevelInfo, "skipped", "duplicate_idempotent", contactID, d.TopicLabel, "msg_id", msg.ID, "from", msg.From)
			}
			return true, nil
		}
		// Not acked: retried next pass. The sender hears about it once.
		// 需行动结局（failed_retrying 未送达）：保留注入通道。
		d.notice(msg, "delivery_failed", sessioncollab.ReceiptFailedRetrying, SessionCollabDeliveryFailedText(msg, derr))
		if d.RecordReceipt != nil {
			// 任务 570 c1: a failed pass is NOT terminal — the receipt says
			// so (failed_retrying) and a later success overwrites it.
			d.RecordReceipt(msg, sessioncollab.ReceiptFailedRetrying, derr.Error())
		}
		// tl1747: this record is one of the three counted reliability
		// outcomes, so it no longer rides the admission gate switch —
		// gate-off passes emit it too (observation only; the retry
		// semantics around it are untouched).
		LogDeliveryDecision(slog.LevelWarn, "failed_retrying", "enqueue_error", contactID, d.TopicLabel, "msg_id", msg.ID, "from", msg.From, "err", derr.Error())
		return false, derr
	}
	d.recordEnqueued(msg, contactID, dec, steered, forceFollowup)
	return false, nil
}

func (d *CollabDelivery) recordEnqueued(msg sessioncollab.MailMessage, contactID string, dec sessioncollab.AdmissionDecision, steered, forceFollowup bool) {
	if d.RecordReceipt != nil {
		// 任务 570 c1: the settle outcome. steered=true means the steer
		// actually injected mid-turn; false means it landed as a queued
		// follow-up (normal for delivery=followup, a degradation for steer).
		// tl1340: a gate-forced follow-up names the policy cell in the
		// receipt detail, so get_message_status answers WHY the steer mode
		// did not inject.
		if steered {
			d.RecordReceipt(msg, sessioncollab.ReceiptInjected, "")
		} else if forceFollowup {
			d.RecordReceipt(msg, sessioncollab.ReceiptQueuedFollowup, "admission policy: "+dec.Rule)
		} else {
			d.RecordReceipt(msg, sessioncollab.ReceiptQueuedFollowup, "")
		}
	}
	if d.Observ {
		// tl1340 ①: the injection success record names its trigger. A
		// degraded steer is NOT re-recorded here — deliverOne's
		// logSteerDegraded already emitted the structured record with the
		// admission disposition (one event, one decision record).
		if steered {
			LogAdmissionDecision(slog.LevelInfo, "injected", "delivery_steer", contactID, d.TopicLabel, msg.ID, dec, "from", msg.From)
		} else if forceFollowup {
			// The gate forced the queue: report the policy as the trigger.
			LogAdmissionDecision(slog.LevelInfo, "queued", "admission_inferred_forced_followup", contactID, d.TopicLabel, msg.ID, dec, "from", msg.From)
		} else if msg.Delivery != string(sessioncollab.DeliverySteer) {
			LogDeliveryDecision(slog.LevelInfo, "queued", "delivery_followup", contactID, d.TopicLabel, "msg_id", msg.ID, "from", msg.From)
		}
	}
	if !steered && msg.Delivery == string(sessioncollab.DeliverySteer) && !forceFollowup {
		// 任务894：steer 降级 = queued_followup，属无需行动侧——消息已在
		// 目标持久队列、空闲开轮桥接管，发送方无需做任何事。通知降级到
		// UI 通知层 + 570 回执（get_message_status 可查），不再作为独立
		// 消息注入发送方模型（省一个纯空转轮次）。
		// tl1340：门控强制 followup（inferred）不发本通知——降级原因是
		// 策略判定而非「目标不可注入」，回执 detail 已带策略出处，通知
		// 文案的旧理由会误导发送方去重试（重试不改变判定）。
		d.notice(msg, "steer_degraded", sessioncollab.ReceiptQueuedFollowup, SessionCollabSteerDegradedText(msg))
	}
}

func SessionCollabRefusedHopText(msg sessioncollab.MailMessage) string {
	if !sessioncollab.ValidHop(msg.Hop) {
		return invalidHopText(msg)
	}
	return "跨会话消息被拒绝并丢弃：该信箱已达 hop 上限。（messageId=" + msg.ID + "）"
}

func invalidHopText(msg sessioncollab.MailMessage) string {
	return "跨会话消息被拒绝并丢弃：hop 数值无效，请检查消息及父消息的 hop。（messageId=" + msg.ID + "）"
}

// SessionCollabRefusalText preserves distinct outcomes for malformed hops,
// bounded mailboxes and invalid thread references.
func SessionCollabRefusalText(msg sessioncollab.MailMessage, cause error) (string, string) {
	switch {
	case errors.Is(cause, sessioncollab.ErrInvalidHop):
		return "refused_hop", invalidHopText(msg)
	case errors.Is(cause, sessioncollab.ErrHopLimit):
		return "refused_hop", SessionCollabRefusedHopText(msg)
	case errors.Is(cause, sessioncollab.ErrReplyThreadCrossWired):
		return "refused_cross_wire", SessionCollabCrossWiredText(msg, cause)
	default:
		return "refused_provenance", SessionCollabBadProvenanceText(msg, cause)
	}
}

// SessionCollabCrossWiredText is distinct from the provenance text on purpose:
// the sender did resolve a thread, but it belongs to another peer, so "pass
// the id you received" alone would not tell them which of their ids is wrong.
func SessionCollabCrossWiredText(msg sessioncollab.MailMessage, cause error) string {
	return "跨会话消息被拒绝并丢弃：它的 threadId 串线到另一条链（" + cause.Error() +
		"）。请改用本次收到的那条入向消息的 threadId 回信，或省略 threadId 另起新链，不要复用其他对端的链。（messageId=" + msg.ID + "）"
}

func SessionCollabBadProvenanceText(msg sessioncollab.MailMessage, cause error) string {
	return "跨会话消息被拒绝并丢弃：无法核实它的链路来源（" + cause.Error() +
		"）。当你回复某条消息时，请把收到的 threadId 原样传回。（messageId=" + msg.ID + "）"
}

func SessionCollabDeliveryFailedText(msg sessioncollab.MailMessage, cause error) string {
	return "跨会话消息投递失败，将自动重试：目标会话当前不可用（" + cause.Error() +
		"）。消息仍在队列中，不会丢失。（messageId=" + msg.ID + "）"
}

// CollabAdmissionErr classifies one enqueue outcome. An idempotency conflict
// under the pump's content key means the target inbox ALREADY admitted this
// content — the stored envelope differs only by per-copy metadata (the fresh
// msg id of the resend), not by intent. Treating it as a failure made the
// pump leave the mail unacked (re-claimed every pass) and sent the sender a
// "投递失败" note whose retry fed the loop — the 5-6s conflict storm of
// 任务461 P10. A duplicate is settled silently instead.
func CollabAdmissionErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sessioninbox.ErrIdempotencyConflict) {
		log.Printf("[session-collab] duplicate delivery deduped at inbox admission (idempotency conflict treated as already-delivered)")
		return ErrCollabDuplicateDelivery
	}
	return err
}

// SessionCollabSteerDegradedText 描述与实现一致的降级后果（任务579④：旧文案
// 「目标会在下一轮处理」是虚假承诺——目标空闲时不会再有「下一轮」，只有空闲
// 开轮桥会开轮）。现在如实说明：目标空闲后自动开轮（空闲窗口 45s + 至多一个
// 4s 泵周期），结局可按 messageId 用 get_message_status 查询。
func SessionCollabSteerDegradedText(msg sessioncollab.MailMessage) string {
	return "你发送的 steer 未能注入目标会话当轮（目标不可注入），已自动降级为排队 follow-up。" +
		"目标空闲后会自动开轮处理（约 1 分钟内）；若多次开轮失败会转为 open_retry_exhausted 状态，消息不会丢失。" +
		"可用 get_message_status 按 messageId 查询最终结局。（messageId=" + msg.ID + "）"
}

// SessionCollabReceiptSteered reports whether the admission actually injected
// mid-turn guidance rather than queueing it for later.
func SessionCollabReceiptSteered(disposition string) bool {
	switch disposition {
	case "started", "steer_accepted":
		return true
	default:
		return false
	}
}

// SessionCollabDeliveryText is what the target session actually reads. It has
// to carry the reply address and the thread id, or an async exchange cannot
// close its loop and a synchronous sender cannot match its answer.
// effectiveHop is the depth derived from the thread, not the sender's claim.
//
// Session titles change automatically (auto-title), so the recipient must be
// able to verify the message landed correctly by ID, not by title. Both sides
// are always included so the receiving session can confirm it is the intended
// target and the sender's identity is unambiguous.
func SessionCollabDeliveryText(msg sessioncollab.MailMessage, effectiveHop int) string {
	var b strings.Builder
	// tl1566: a channel fan-out copy carries the group-source stamp (task 349
	// note①) — it must NOT be indistinguishable from a direct send. The old
	// head read 「[跨会话消息] 来自 contact_id=human:local」 for a group
	// delivery, and the trailer then steered the reply into a private
	// talk_to_session exchange: the AI answered in its own transcript while
	// the group waited (20261112 用户实测 15:16). The subtype tag keeps the
	// 「跨会话消息」 marker family intact ON PURPOSE: four mechanism consumers
	// key off that prefix (runtimepolicy stripCollabEnvelope envelope
	// stripping, agent collab status events, unfiled system-prompt
	// classification, the frontend transcript-card detector collabMessage.ts)
	// — a brand-new tag would silently exempt channel copies from all four.
	if msg.Channel != "" {
		// The channel name rides BEFORE the standard contact_id header so the
		// transcript card parser (frontend collabMessage.ts COLLAB_HEADER_RE,
		// anchored on 「来自 contact_id=… → 发至 contact_id=…」) keeps parsing
		// channel copies without a second header shape.
		b.WriteString("[跨会话消息·群聊] 群聊：")
		b.WriteString(msg.Channel)
		b.WriteString("，来自 contact_id=")
	} else {
		b.WriteString("[跨会话消息]")
		// Both sides are always printed, even when empty: a silent omission of
		// From loses the sender identity and, with it, the reply address (the
		// ReplyTo is the same value). The recipient must be able to see the
		// shape of the conversation, not infer it from absence.
		b.WriteString(" 来自 contact_id=")
	}
	fromLabel := msg.From
	if fromLabel == "" {
		fromLabel = "(未登记)"
	}
	toLabel := msg.To
	if toLabel == "" {
		toLabel = "(未知)"
	}
	b.WriteString(fromLabel)
	b.WriteString(" → 发至 contact_id=")
	b.WriteString(toLabel)
	if effectiveHop > 0 {
		b.WriteString(" (hop=")
		b.WriteString(strconv.Itoa(effectiveHop))
		b.WriteString(")")
	}
	// 任务866/1553: the send timestamp rides the head line — storage metadata,
	// the injected text and the UI card carried no time at all, so the
	// recipient could not tell a fresh message from one that waited overnight.
	// Same shape as the current-time block (agent.CollabSentTimeText renders it
	// for the drain path too, so the two delivery faces cannot drift).
	if sent := agent.CollabSentTimeText(msg.At); sent != "" {
		b.WriteString("，发送于 ")
		b.WriteString(sent)
	}
	b.WriteString("\n\n")
	b.WriteString(msg.Body)
	b.WriteString("\n\n---\n")
	if msg.CardID != "" {
		b.WriteString("关联任务卡片：" + msg.CardID + "\n")
	}
	if msg.Hop > 0 || msg.From != "" {
		if msg.ID != "" {
			if msg.Channel != "" {
				// tl1566: a fan-out id (chf_…) is a mailbox delivery id, not a
				// talk_to_session thread — calling it a thread invites the
				// recipient to set thread_id on a reply that must go through
				// channel_send (which has no thread parameter). Label it as
				// what it is.
				b.WriteString("投递编号：" + msg.ID + "\n")
			} else {
				b.WriteString("会话线程：threadId=" + msg.ID + "\n")
			}
		}
	}
	writeCollabReplyGuidance(&b, msg, effectiveHop)
	return b.String()
}

func writeCollabReplyGuidance(b *strings.Builder, msg sessioncollab.MailMessage, effectiveHop int) {
	// tl1566: the group-source stamp changes the reply contract — the reply
	// goes back to the channel via channel_send, not into a private
	// talk_to_session exchange. This branch must stay FIRST so a channel copy
	// can never fall through to the direct-mail guidance below (the direct
	// paths and their wording are byte-frozen by the negative-pin test).
	if msg.Channel != "" {
		b.WriteString("回复方式：完成后用 channel_send 工具把回信发到群聊 " + msg.Channel +
			"（回信落在该频道历史里，成员可见；不要用 talk_to_session 回到发件人个人对话——那是私聊通道，群聊里看不到）。" +
			"如需确保发件人收到投递，可在回信开头 @ 其 contact_id（群聊按 @ 路由投递）。")
		// G3 效果层尾注：结论必须回到群聊这个事实面，不允许只留在本会话转录里。
		// 长内容走文档/附件引用（引用格式见 tl1565 的格式定义；路径引用当前即可用）。
		b.WriteString("\n效果要求：完成工作后请把简短结论发回群聊；内容较多时写成文档、将文档路径或附件引用发到群聊，不要只把结论留在本会话里。")
		if msg.RequireReply {
			b.WriteString("\n⚠ 发件人要求回信（require_reply）：完成本信的工作后，必须按上面的回复方式回信；无法完成也请回信说明，不要只在本会话里写下结论。")
		}
	} else if msg.ReplyTo != "" {
		b.WriteString("回复方式：完成后用 talk_to_session 回信到 contact_id=" + msg.ReplyTo +
			sessioncollab.ReplyHopHint(effectiveHop))
		if msg.ID != "" {
			b.WriteString("，并把 thread_id 设为 " + msg.ID + "（发起方可能正在同步等待；hop 由系统按 thread 派生核对，自报值无效）")
		}
		b.WriteString("。")
		// Task 173: a demanded reply is stated as a requirement, not a hint —
		// 156.D's text guidance stays for optional replies.
		if msg.RequireReply {
			b.WriteString("\n⚠ 发件人要求回信（require_reply）：完成本信的工作后，必须按上面的回复方式回信；无法完成也请回信说明，不要只在本会话里写下结论。")
		}
	} else if sessioncollab.ReadReceiptNotice(msg) && msg.From != "" {
		b.WriteString("系统回执来自 contact_id=" + msg.From + "，无需回复。")
	} else if msg.From != "" {
		// 任务 1058：a system-identity sender that stamps its mail as explicitly
		// one-way (e.g. the feedback-inbox notification, which is a collect-only
		// system entry point — nobody is on the other end of a reply) must NOT
		// be given a "reply to the sender" instruction just because its contact_id
		// happens to be registered. Before this fix, such a message read
		// 「回信到 contact_id=...」 at the bottom while the body itself said
		// 「无需回复」 — a contradiction that burned a recipient turn on a
		// pointless talk_to_session call that could never be answered (tl 1058:
		// 20261022 意见箱线实测). The sender already declared no reply is needed;
		// honor that declaration instead of inventing a reply path.
		if agent.FeedbackInboxOneWay(msg.Body) {
			b.WriteString("这是一条单向通知：发送方已声明无需回信（系统通知类发件方，非可对话会话）。如需跟进，请改走该发件方对应的业务流程（例如意见箱走 submit_feedback 对应的处理线程），不要试图回信——本消息的回信通道不可用。")
		} else {
			// Task 487: an empty ReplyTo with a registered From is a system
			// message with a reply path, not an
			// unregistered sender. The old catch-all called the sender "未登记"
			// right under a header that printed its contact_id, and sent the
			// recipient chasing a remediation that had already happened. The
			// sender IS addressable: fall back to From as the reply address.
			b.WriteString("回复方式：完成后用 talk_to_session 回信到 contact_id=" + msg.From +
				sessioncollab.ReplyHopHint(effectiveHop) +
				"。（发送方未指定专用回信地址，回信到其登记的 contact_id 即可。）")
		}
	} else {
		// Task 156.D: the old wording ("请先让发送方登记") told the *recipient*
		// to fix something only the sender can do. State the fact and what the
		// recipient can actually do. Task 487: this branch is now reachable
		// only when From is empty too, so 「未登记」 is finally true here.
		b.WriteString("这是一条单向通知：发送方未登记 contact_id，本消息无法回信。如需联系发送方，请在发送方所在会话中让它先调用一次 talk_to_session（首次发信会自动登记身份）。")
	}
}

// ReclaimStaleCollabLockSidecarsAtBoot reclaims both collab lock sidecars
// (aggregate index + mail transport) once at pump start. Extracted from Start
// so tests can exercise the reclaim without a running pump loop.
func ReclaimStaleCollabLockSidecarsAtBoot() {
	mailDir := config.SessionCollabMailDir()
	if strings.TrimSpace(mailDir) == "" {
		return
	}
	collabinbox.ReclaimStaleHolderSidecarAtBoot(mailDir)
	sessioncollab.ReclaimStaleMailHolderSidecarAtBoot(mailDir)
}

const (
	CollabRetryBackoffBase = 5 * time.Second
	CollabRetryBackoffMax  = 5 * time.Minute
)

// ErrCollabDuplicateDelivery marks an admission the target inbox already
// holds under the same content key — a resend (任务461 P10①). From the
// sender's perspective it is SUCCESS: nothing new is added and nothing failed.
var ErrCollabDuplicateDelivery = errors.New("collab mail resend: target inbox already holds identical content (idempotent duplicate)")

// CollabAdmissionGateFromConfig is the pure branch (M3 test pattern): nil
// config or the switch off both keep the gate closed.
func CollabAdmissionGateFromConfig(cfg *config.Config) bool {
	return cfg != nil && cfg.Agent.ExperimentalCollabAdmissionGate
}

// CollabAdmissionListsFromConfig is the pure branch of the roster lookup.
func CollabAdmissionListsFromConfig(cfg *config.Config) (allow, deny []string) {
	if cfg == nil {
		return nil, nil
	}
	return cfg.Agent.CollabAdmissionAllow, cfg.Agent.CollabAdmissionDeny
}

// ResolveCollabAdmissionSource maps a mail message to its policy source class.
// The roster answers with the sender's task-348 identity; a structural one-way
// stamp overrides to system (the sender declared itself non-conversational).
// A roster miss is unknown — never guessed.
func ResolveCollabAdmissionSource(msg sessioncollab.MailMessage, roster map[string]sessioncollab.Identity) sessioncollab.AdmissionSource {
	oneWay := agent.FeedbackInboxOneWay(msg.Body)
	identityType := ""
	if id, ok := roster[msg.From]; ok {
		identityType = id.IdentityType
	}
	return sessioncollab.AdmissionSourceFromIdentity(identityType, oneWay)
}

// ResolveCollabAdmissionDecision is the full per-message gate evaluation:
// resolve the three dimensions and walk the table once. Pure with respect to
// the message — the roster/lists snapshots are captured per delivery pass by
// the caller.
func ResolveCollabAdmissionDecision(msg sessioncollab.MailMessage, roster map[string]sessioncollab.Identity, allow, deny []string) sessioncollab.AdmissionDecision {
	source := ResolveCollabAdmissionSource(msg, roster)
	list := sessioncollab.AdmissionClassifyList(allow, deny, msg.From)
	mentioned := sessioncollab.AdmissionMentioned(msg.Body, msg.To, RosterTitle(roster, msg.To))
	return sessioncollab.AdmissionDecide(source, list, mentioned)
}

// RosterTitle answers the recipient's topic title for @-detection (naming the
// session by its human-visible title is addressing too).
func RosterTitle(roster map[string]sessioncollab.Identity, contactID string) string {
	if id, ok := roster[contactID]; ok {
		return id.Title
	}
	return ""
}

// LogDeliveryDecision emits one structured decision record. The four task
// fields always lead so a log reader can grep
// `delivery_decision=skipped session=sc_x`; extra key/values ride after.
func LogDeliveryDecision(level slog.Level, decision, reason, session, topic string, kv ...any) {
	args := make([]any, 0, 8+len(kv))
	args = append(args,
		"delivery_decision", decision,
		"decision_reason", reason,
		"session", session,
		"topic", topic,
	)
	args = append(args, kv...)
	slog.Default().Log(context.Background(), level, "session-collab delivery decision", args...)
}

// LogAdmissionDecision emits the decision record enriched with the policy
// coordinates (the gate's own trails: who was judged by which cell).
func LogAdmissionDecision(level slog.Level, decision, reason, session, topic, msgID string, dec sessioncollab.AdmissionDecision, kv ...any) {
	args := append([]any{
		"msg_id", msgID,
		"admission_verdict", string(dec.Verdict),
		"admission_source", string(dec.Source),
		"admission_list", string(dec.List),
		"admission_mention", dec.Mention,
		"admission_rule", dec.Rule,
		"admission_policy", sessioncollab.AdmissionPolicyVersion,
	}, kv...)
	LogDeliveryDecision(level, decision, reason, session, topic, args...)
}

// AdmissionPolicyReference renders the one-line policy citation prepended to
// the delivery text when the gate is on. It REFERENCES the table (version +
// rule count + this message's verdict) and never re-enumerates the rules —
// the table is the single criterion; the model layer only receives the
// already-decided result.
func AdmissionPolicyReference(dec sessioncollab.AdmissionDecision) string {
	mention := "否"
	if dec.Mention {
		mention = "是"
	}
	return "[准入] 策略表 " + sessioncollab.AdmissionPolicyVersion +
		"（" + strconv.Itoa(sessioncollab.AdmissionRuleCount) + " 规则）判定=" + string(dec.Verdict) +
		"（来源=" + string(dec.Source) +
		" 名单=" + string(dec.List) +
		" @提及=" + mention +
		"）"
}

// collabAdmissionStalePendingThreshold is the retention-WARN ceiling (④): a
// mail message still pending (claimed every pass by the pump's read, never
// acked = never consumed) after this long is stranded delivery — the WARN
// makes it searchable by session instead of discoverable only by diffing
// mailbox files. Fixed constant, not a config knob: the value bounds a
// diagnostic surface, and a second config key would be a mechanism to
// maintain for a number nobody has asked to tune.
const collabAdmissionStalePendingThreshold = 30 * time.Minute
