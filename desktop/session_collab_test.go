package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/collabchannel"
	"reasonix/internal/runtimepolicy"
	"reasonix/internal/sessioncollab"
)

// appendRawLine writes a line straight into a mailbox file, standing in for a
// sender that wrote a record the validation path would have rejected.
func appendRawLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line + "\n")
	return err
}

// newCollabTestMail builds an isolated mailbox and returns a delivery harness
// whose enqueue always succeeds unless failFor matches the message body.
func newCollabTestMail(t *testing.T) (*sessioncollab.MailStore, string) {
	t.Helper()
	dir := t.TempDir()
	return sessioncollab.NewMailStore(filepath.Join(dir, "mail")), "sc_target"
}

func collabTestDelivery(t *testing.T, mail *sessioncollab.MailStore, fail func(sessioncollab.MailMessage) error) (collabDelivery, *[]string, *[]string, *[]string) {
	t.Helper()
	deliveredBodies := &[]string{}
	notices := &[]string{}
	silentNotices := &[]string{}
	d := collabDelivery{
		Enqueue: func(msg sessioncollab.MailMessage, body string, forceFollowup bool) (bool, error) {
			if fail != nil {
				if err := fail(msg); err != nil {
					return false, err
				}
			}
			*deliveredBodies = append(*deliveredBodies, body)
			return false, nil
		},
		Notify: func(msg sessioncollab.MailMessage, kind, text string) {
			_ = kind
			// Route notices through the real store so the "sender is told" claim
			// is verified against the sender's actual inbox.
			if strings.TrimSpace(msg.From) != "" {
				_, _ = mail.Deliver(context.Background(), sessioncollab.MailMessage{
					To: msg.From, Body: text, Hop: msg.Hop, ThreadID: msg.ThreadID,
				})
			}
			*notices = append(*notices, text)
		},
		// 任务894：无需行动侧通道只记账，不落发送方信箱——夹具必须能区分
		// 「注入了」与「只进了 UI 层」，两个切片的断言才有意义。
		NotifySilent: func(msg sessioncollab.MailMessage, kind, outcome, text string) {
			_ = kind
			_ = outcome
			*silentNotices = append(*silentNotices, text)
		},
		DeriveHop: func(sessioncollab.MailMessage) (int, error) { return 0, nil },
		Render:    func(msg sessioncollab.MailMessage, hop int) string { return msg.Body },
	}
	return d, deliveredBodies, notices, silentNotices
}

// The audit's F1: a claim that consumed the cursor before delivery lost every
// message that failed afterwards. A failed delivery must stay pending.
func TestDeliveryFailureDoesNotLoseMessage(t *testing.T) {
	mail, target := newCollabTestMail(t)
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{From: "sc_from", To: target, Body: "first"}); err != nil {
		t.Fatal(err)
	}
	d, _, notices, _ := collabTestDelivery(t, mail, func(sessioncollab.MailMessage) error {
		return errors.New("workspace not ready")
	})
	delivered, refused, err := runCollabDelivery(mail, target, d)
	if delivered != 0 || refused != 0 {
		t.Fatalf("nothing should have settled: %d/%d", delivered, refused)
	}
	if err == nil {
		t.Fatal("the failure must surface to the caller, not only to the log")
	}
	if len(*notices) != 1 {
		t.Fatalf("the sender must be told once, got %d notices", len(*notices))
	}
	pending, _, claimErr := mail.Claim(context.Background(), target)
	if claimErr != nil || len(pending) != 1 {
		t.Fatalf("the message must still be pending for retry, got %d (%v)", len(pending), claimErr)
	}
}

// The retry must actually deliver, and only then settle the message.
func TestDeliveryRetrySucceedsAfterTransientFailure(t *testing.T) {
	mail, target := newCollabTestMail(t)
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{From: "sc_from", To: target, Body: "first"}); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	d, bodies, _, _ := collabTestDelivery(t, mail, func(sessioncollab.MailMessage) error {
		attempts++
		if attempts == 1 {
			return errors.New("workspace not ready")
		}
		return nil
	})
	if _, _, err := runCollabDelivery(mail, target, d); err == nil {
		t.Fatal("first pass must report the failure")
	}
	delivered, refused, err := runCollabDelivery(mail, target, d)
	if err != nil || delivered != 1 || refused != 0 {
		t.Fatalf("retry must deliver: %d/%d (%v)", delivered, refused, err)
	}
	if len(*bodies) != 1 {
		t.Fatalf("exactly one delivery expected, got %d", len(*bodies))
	}
	after, _, _ := mail.Claim(context.Background(), target)
	if len(after) != 0 {
		t.Fatalf("settled message must not be re-offered, got %d", len(after))
	}
}

// A batch is per-message: one bad message must not block or drop its siblings.
func TestOneFailedMessageDoesNotBlockTheRest(t *testing.T) {
	mail, target := newCollabTestMail(t)
	for _, body := range []string{"ok-1", "bad", "ok-2"} {
		if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{From: "sc_from", To: target, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	d, bodies, _, _ := collabTestDelivery(t, mail, func(msg sessioncollab.MailMessage) error {
		if msg.Body == "bad" {
			return errors.New("workspace not ready")
		}
		return nil
	})
	delivered, _, err := runCollabDelivery(mail, target, d)
	if err == nil {
		t.Fatal("the failing message must surface")
	}
	if delivered != 2 || len(*bodies) != 2 {
		t.Fatalf("the two good messages must land: delivered=%d bodies=%v", delivered, *bodies)
	}
	pending, _, _ := mail.Claim(context.Background(), target)
	if len(pending) != 1 || pending[0].Body != "bad" {
		t.Fatalf("only the failed message should remain pending, got %+v", pending)
	}
}

// A hop-exhausted message is reported to its sender and settled, so it cannot
// be re-reported forever.
func TestHopExhaustedIsReportedAndSettled(t *testing.T) {
	mail, target := newCollabTestMail(t)
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{From: "sc_from", To: target, Body: "ok"}); err != nil {
		t.Fatal(err)
	}
	d, bodies, notices, _ := collabTestDelivery(t, mail, nil)
	// Force the over-limit record the way a lying relay would.
	raw := mail.InboxPath(target)
	if err := appendRawLine(raw, `{"id":"msg_deep","fromContactId":"sc_from","toContactId":"`+target+
		`","body":"too-deep","hop":6}`); err != nil {
		t.Fatal(err)
	}
	delivered, refused, err := runCollabDelivery(mail, target, d)
	if err != nil {
		t.Fatal(err)
	}
	if delivered != 1 || refused != 1 {
		t.Fatalf("want 1 delivered + 1 refused, got %d/%d", delivered, refused)
	}
	if len(*bodies) != 1 || (*bodies)[0] != "ok" {
		t.Fatalf("only the in-limit message may reach the target: %v", *bodies)
	}
	if len(*notices) != 1 {
		t.Fatalf("the sender must be told, got %d notices", len(*notices))
	}
	// Both are settled, so a second pass is quiet.
	again, _, _ := mail.Claim(context.Background(), target)
	if len(again) != 0 {
		t.Fatalf("settled messages must not reappear: %+v", again)
	}
}

// A steer that cannot inject must be reported as degraded, and the message is
// still delivered as a queued follow-up. 任务894: 降级属无需行动侧——通知降级
// 到静默通道（UI 通知层+570 回执），注入通道（发送方模型）零消息。
func TestDegradedSteerIsReportedSilently(t *testing.T) {
	mail, target := newCollabTestMail(t)
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{
		From: "sc_from", To: target, Body: "urgent", Delivery: string(sessioncollab.DeliverySteer),
	}); err != nil {
		t.Fatal(err)
	}
	d, bodies, notices, silentNotices := collabTestDelivery(t, mail, nil)
	delivered, _, err := runCollabDelivery(mail, target, d)
	if err != nil || delivered != 1 {
		t.Fatalf("degraded steer is still a delivery: %d (%v)", delivered, err)
	}
	if len(*bodies) != 1 {
		t.Fatalf("the body must still reach the target: %v", *bodies)
	}
	if len(*notices) != 0 {
		t.Fatalf("降级回执不得再注入发送方模型（任务894 无需行动静默化），got %d injected notices: %v", len(*notices), *notices)
	}
	if len(*silentNotices) != 1 {
		t.Fatalf("降级必须仍对人可见（静默通道恰好一条），got %d: %v", len(*silentNotices), *silentNotices)
	}
}

// Provenance failure is a refusal, not a delivery: a reply that cannot name a
// parent is settled and reported rather than handed over.
func TestUnverifiableProvenanceIsRefusedAndReported(t *testing.T) {
	mail, target := newCollabTestMail(t)
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{
		From: "sc_from", To: target, Body: "relay", ThreadID: "msg_ghost",
	}); err != nil {
		t.Fatal(err)
	}
	d, bodies, notices, _ := collabTestDelivery(t, mail, nil)
	d.DeriveHop = func(sessioncollab.MailMessage) (int, error) {
		return 0, errors.New("thread not in sender's mailbox")
	}
	delivered, refused, err := runCollabDelivery(mail, target, d)
	if err != nil {
		t.Fatal(err)
	}
	if delivered != 0 || refused != 1 {
		t.Fatalf("want 0 delivered + 1 refused, got %d/%d", delivered, refused)
	}
	if len(*bodies) != 0 {
		t.Fatal("an unverifiable message must not reach the target")
	}
	if len(*notices) != 1 {
		t.Fatalf("the sender must be told, got %d", len(*notices))
	}
}

// The delivery text must carry both sides of the conversation so the recipient
// can verify it landed on the right session by ID, not by a title that may have
// been auto-renamed since (user feedback 2026-09-17 #3).
func TestSessionCollabDeliveryTextCarriesBothIDs(t *testing.T) {
	msg := sessioncollab.MailMessage{
		ID:   "msg_1",
		From: "sc_alice",
		To:   "sc_bob",
		Body: "please review the PR",
	}
	text := sessionCollabDeliveryText(msg, 0)
	if !strings.Contains(text, "contact_id=sc_alice") {
		t.Fatalf("delivery text must carry the sender id: %s", text)
	}
	if !strings.Contains(text, "contact_id=sc_bob") {
		t.Fatalf("delivery text must carry the recipient id: %s", text)
	}
	if !strings.Contains(text, "please review the PR") {
		t.Fatalf("delivery text must carry the body: %s", text)
	}
	if strings.Contains(text, "hop=") {
		t.Fatalf("hop 0 should not print a hop token: %s", text)
	}
}

// A hop of 0 must not force the recipient into a reply loop.
func TestSessionCollabDeliveryTextWithoutReplyAddress(t *testing.T) {
	msg := sessioncollab.MailMessage{ID: "msg_1", From: "sc_alice", To: "sc_bob", ReplyTo: "sc_alice", Body: "n"}
	text := sessionCollabDeliveryText(msg, 0)
	if strings.Contains(text, "无需回复") {
		t.Fatalf("a message with a ReplyTo must not be labelled one-way: %s", text)
	}
}

// Task 213: a deriveHop failure is classified by cause, so the sender hears
// the real reason. An exhausted chain must never wear the provenance text —
// the old catch-all sent senders hunting for a threadId bug that did not
// exist — and a cross-wired thread is its own kind, distinct from an unknown
// one.
func TestDeriveHopRefusalsAreClassifiedByCause(t *testing.T) {
	mail, target := newCollabTestMail(t)
	cases := []struct {
		name     string
		cause    error
		wantKind string
		wantIn   string
		notIn    string
	}{
		{
			name:     "invalid hop is distinct from a policy limit",
			cause:    sessioncollab.ErrInvalidHop,
			wantKind: "refused_hop",
			wantIn:   "hop 数值无效",
			notIn:    "无法核实",
		},
		{
			name:     "the store's hop ceiling is a hop refusal too",
			cause:    fmt.Errorf("%w (max 5): hop=6", sessioncollab.ErrHopLimit),
			wantKind: "refused_hop",
			wantIn:   "已达 hop 上限",
			notIn:    "无法核实",
		},
		{
			name:     "cross-wired thread is its own kind",
			cause:    fmt.Errorf("%w: thread msg_p was opened by sc_other, not sc_from", sessioncollab.ErrReplyThreadCrossWired),
			wantKind: "refused_cross_wire",
			wantIn:   "串线",
			notIn:    "无法核实",
		},
		{
			name:     "unknown thread stays a provenance refusal",
			cause:    fmt.Errorf("%w: msg_ghost is not in sc_from's mailbox", sessioncollab.ErrReplyThreadUnknown),
			wantKind: "refused_provenance",
			wantIn:   "无法核实",
			notIn:    "已达 hop 上限",
		},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{
				From: "sc_from", To: target, Body: fmt.Sprintf("reply-%d", i), ThreadID: "msg_parent",
			}); err != nil {
				t.Fatal(err)
			}
			var kind, text string
			d := collabDelivery{
				Enqueue: func(sessioncollab.MailMessage, string, bool) (bool, error) {
					t.Fatal("a refused message must not reach the target")
					return false, nil
				},
				Notify:    func(msg sessioncollab.MailMessage, k, note string) { kind, text = k, note },
				DeriveHop: func(sessioncollab.MailMessage) (int, error) { return 0, tc.cause },
				Render:    func(msg sessioncollab.MailMessage, hop int) string { return msg.Body },
			}
			delivered, refused, err := runCollabDelivery(mail, target, d)
			if err != nil {
				t.Fatal(err)
			}
			if delivered != 0 || refused != 1 {
				t.Fatalf("want 0 delivered + 1 refused, got %d/%d", delivered, refused)
			}
			if kind != tc.wantKind {
				t.Fatalf("notice kind must be %s, got %s (%s)", tc.wantKind, kind, text)
			}
			if !strings.Contains(text, tc.wantIn) {
				t.Fatalf("notice must say %q: %s", tc.wantIn, text)
			}
			if strings.Contains(text, tc.notIn) {
				t.Fatalf("notice must not carry the wrong cause %q: %s", tc.notIn, text)
			}
			if !strings.Contains(text, "messageId=") {
				t.Fatalf("notice must keep the message id: %s", text)
			}
		})
	}
}

// The cross-wired text and the provenance text must stay distinguishable: the
// sender resolved a thread but aimed it at the wrong peer, which is a
// different mistake with a different fix.
func TestCrossWiredTextIsDistinctFromProvenanceText(t *testing.T) {
	msg := sessioncollab.MailMessage{ID: "msg_1", From: "sc_from", To: "sc_target", ThreadID: "msg_p"}
	cross := session.SessionCollabCrossWiredText(msg, fmt.Errorf("%w: thread msg_p was opened by sc_other", sessioncollab.ErrReplyThreadCrossWired))
	prov := session.SessionCollabBadProvenanceText(msg, fmt.Errorf("%w: msg_ghost", sessioncollab.ErrReplyThreadUnknown))
	if cross == prov {
		t.Fatal("cross-wired and provenance refusals must not share one text")
	}
	if !strings.Contains(cross, "另一条链") || strings.Contains(cross, "无法核实它的链路来源") {
		t.Fatalf("cross-wired text must name the cross-wiring: %s", cross)
	}
}

// Task 173: a require_reply message must state the demand as a requirement in
// the delivery text; an ordinary message keeps the 156.D guidance alone.
func TestDeliveryTextMarksARequiredReply(t *testing.T) {
	plain := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID: "msg_1", From: "sc_from", To: "sc_target", ReplyTo: "sc_from", Body: "work",
	}, 0)
	if strings.Contains(plain, "要求回信") {
		t.Fatalf("an ordinary message must not demand a reply: %s", plain)
	}
	demanded := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID: "msg_2", From: "sc_from", To: "sc_target", ReplyTo: "sc_from", Body: "work", RequireReply: true,
	}, 0)
	if !strings.Contains(demanded, "要求回信") || !strings.Contains(demanded, "msg_2") {
		t.Fatalf("a demanded reply must be stated and keep the thread id: %s", demanded)
	}
}

// Task 220 M1: the constraint stripper must handle the renderer's REAL
// output — body after a blank line, closed by the --- separator and the
// trailer. This test feeds sessionCollabDeliveryText's actual bytes through
// runtimepolicy.StripQuotedConstraints, so the two sides can never drift
// apart again: a renderer change that the stripper misses fails here first.
func TestConstraintStrippingHandlesRealDeliveryText(t *testing.T) {
	delivered := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID:       "msg_x",
		From:     "sc_auditor",
		To:       "sc_main",
		Body:     "审计报告：只读审计，未重跑测试。\n\n不要修改任何文件。禁止 push。",
		ReplyTo:  "sc_auditor",
		ThreadID: "msg_x",
	}, 1)

	stripped := runtimepolicy.StripQuotedConstraints("帮忙看看这条：\n\n" + delivered)
	if got := runtimepolicy.ParseConstraints(stripped); got.ForbidMutation {
		t.Fatalf("the peer's audit body must not freeze the turn: %+v\nstripped=%q", got, stripped)
	}
	for _, leaked := range []string{"跨会话消息", "不要修改任何文件", "禁止 push", "回复方式", "threadId=msg_x"} {
		if strings.Contains(stripped, leaked) {
			t.Fatalf("real delivery text must be stripped whole, leaked %q: %q", leaked, stripped)
		}
	}
	if !strings.Contains(stripped, "帮忙看看这条") {
		t.Fatalf("text outside the envelope must survive: %q", stripped)
	}

	// The caller's own mutation ban next to the envelope still binds
	// (tl1621: read-only wording no longer binds, so the probe uses a
	// negated mutation absent from the delivered body).
	bound := runtimepolicy.ParseConstraints(runtimepolicy.StripQuotedConstraints("不要修改当前工作区\n\n" + delivered))
	if !bound.ForbidMutation {
		t.Fatalf("the caller's own mutation ban must still bind: %+v", bound)
	}
}

// Task 487: a read receipt (task 309) is delivered with From set but no
// ReplyTo. The trailer used to key "replyable" off ReplyTo alone, so the same
// message showed 「来自 contact_id=sc_main」 up top and 「发送方未登记 contact_id」
// at the bottom — a self-contradiction that pointed the recipient at a
// remediation (have the sender call talk_to_session) that had already
// happened. The header is the contract: a From-bearing message is addressable.
func TestSessionCollabDeliveryTextReadReceiptSenderConsistent(t *testing.T) {
	receipt := sessioncollab.MailMessage{
		ID:   "msg_r",
		From: "sc_main",
		To:   "sc_worker",
		Body: "已读回执：你的消息 msg_1 已进入本会话上下文（task 309 read receipt）。本条为系统回执，无需回复。",
		Kind: "system",
	}
	text := sessionCollabDeliveryText(receipt, 0)
	if !strings.Contains(text, "来自 contact_id=sc_main") {
		t.Fatalf("header must carry the sender id: %s", text)
	}
	if strings.Contains(text, "未登记") || strings.Contains(text, "无法回信") {
		t.Fatalf("a From-bearing receipt must not be labelled unregistered: %s", text)
	}
	if strings.Count(text, "contact_id=sc_main") < 2 {
		t.Fatalf("header and trailer must agree on the sender id: %s", text)
	}
	if !strings.Contains(text, "无需回复") || strings.Contains(text, "回信到 contact_id=") {
		t.Fatalf("receipt asks for a reply: %s", text)
	}

	// The truly unregistered case keeps the one-way notice — the remediation
	// text is only true there.
	oneway := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID: "msg_2", To: "sc_worker", Body: "notice",
	}, 0)
	if !strings.Contains(oneway, "未登记") || !strings.Contains(oneway, "无法回信") {
		t.Fatalf("an empty From must keep the one-way notice: %s", oneway)
	}
}

// 任务 1058：发件人已在正文里声明「本条为通知，无需回信」的系统发件方
// （如意见箱 feedback_inbox 通知），模板不得再按「无 ReplyTo + 有 From」的
// 普通回退逻辑给它拼一条「回信到 contact_id=...」——那是自相矛盾：正文说不
// 用回信，脚注却给了一个回信地址，收信方按地址回信才发现根本没人接（20261022
// 意见箱线实测：地址 sc_feedback_inbox 从不在通讯录，talk_to_session 报
// not found）。普通 From 消息（无此声明）不受影响，仍走原回退指示。
func TestDeliveryTextOneWayNoticeOverridesReplyFallback(t *testing.T) {
	// feedback 通知形态：From 已登记（真实铸造地址），但正文自带单向声明戳。
	oneWay := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID:   "msg_1058",
		From: "sc_minted_inbox_addr", // 真实铸造地址（不再是幽灵 sc_feedback_inbox）
		To:   "sc_worker",
		Body: "[意见箱] 新反馈（bug）：示例标题\nmd: feedback-x.md\n" + agent.FeedbackInboxOneWayNotice,
	}, 0)
	if strings.Contains(oneWay, "回信到 contact_id=") {
		t.Fatalf("a body that declares 无需回信 must NOT get a reply-address fallback: %s", oneWay)
	}
	if !strings.Contains(oneWay, "单向通知") || !strings.Contains(oneWay, "无需回信") {
		t.Fatalf("the one-way trailer must name the no-reply state: %s", oneWay)
	}

	// 对照：普通 From 消息（无声明戳）仍走原回退指示，回归不被误伤。
	ordinary := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID:   "msg_ordinary",
		From: "sc_main",
		To:   "sc_worker",
		Body: "普通系统消息",
	}, 0)
	if !strings.Contains(ordinary, "回信到 contact_id=sc_main") {
		t.Fatalf("an ordinary registered sender must keep the reply fallback: %s", ordinary)
	}
}

// ── tl1566：群聊投递注入头（与 internal/agent/drain_inbox_tool_test.go 镜像）──

// tl1566 同形状 token 钉——与 internal/agent/drain_inbox_tool_test.go 的
// channelGuidanceTokens 镜像：两面（sessionCollabDeliveryText /
// drainInboxRenderText）共用同一清单防漂移，改动必须两边同步。
var channelGuidanceTokens = []string{
	"[跨会话消息·群聊]",
	"群聊：调研组",
	"channel_send",
	"回复方式：完成后用 channel_send 工具把回信发到群聊 调研组",
	"@ 其 contact_id",
	"效果要求",
	"附件引用",
	"投递编号：chf_",
}

// tl1566 验收1（desktop pump 面）：群聊 fan-out 件的注入文本必须带群聊来源 +
// channel_send 回群聊引导 + 效果层尾注；严禁出现 talk_to_session 引导（G2
// 回信引导指向错误的负钉——20261112 用户实测 15:16 AI 被引回对话正是此面）。
func TestSessionCollabDeliveryTextChannelFanoutGuidesChannelReply(t *testing.T) {
	text := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID:      "chf_fffd34282aaa2d73",
		From:    "human:local",
		To:      "sc_worker",
		Body:    "帮我确认下构建状态",
		Channel: "调研组",
	}, 0)
	for _, tok := range channelGuidanceTokens {
		if !strings.Contains(text, tok) {
			t.Fatalf("channel fan-out text must carry %q:\n%s", tok, text)
		}
	}
	if strings.Contains(text, "回复方式：完成后用 talk_to_session") {
		t.Fatalf("a group copy must NOT steer the reply into a private talk_to_session exchange:\n%s", text)
	}
	if strings.Contains(text, "会话线程") {
		t.Fatalf("a fan-out id is not a thread — must be labeled 投递编号:\n%s", text)
	}

	// RequireReply 防御位：fan-out 件今天不带该戳，但一旦带上必须照常渲染
	// 索回信要求（与直接件同句式）。
	demanded := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID: "chf_d", From: "sc_peer", To: "sc_worker", Body: "b",
		Channel: "调研组", RequireReply: true,
	}, 0)
	if !strings.Contains(demanded, "require_reply") {
		t.Fatalf("a demanded channel reply must keep the require_reply line:\n%s", demanded)
	}
}

// tl1566 验收1 负钉（desktop pump 面）：直接跨会话消息形态逐字节不变——头部
// 标签、threadId 行、talk_to_session 回信引导全部保持原字节。
func TestSessionCollabDeliveryTextDirectMailBytesUnchanged(t *testing.T) {
	text := sessionCollabDeliveryText(sessioncollab.MailMessage{
		ID:      "msg_1",
		From:    "sc_alice",
		To:      "sc_bob",
		ReplyTo: "sc_alice",
		Body:    "please review",
	}, 0)
	want := "[跨会话消息] 来自 contact_id=sc_alice → 发至 contact_id=sc_bob\n" +
		"\nplease review\n\n---\n" +
		"会话线程：threadId=msg_1\n" +
		"回复方式：完成后用 talk_to_session 回信到 contact_id=sc_alice，hop 传 1，并把 thread_id 设为 msg_1" +
		"（发起方可能正在同步等待；hop 由系统按 thread 派生核对，自报值无效）。"
	if text != want {
		t.Fatalf("direct-mail delivery bytes are frozen (tl1566 negative pin):\ngot:  %q\nwant: %q", text, want)
	}
}

// tl1566 验收3（机制级端到端，desktop 面）：群聊 Publish → DrainFanout 落箱 →
// pump 渲染面 sessionCollabDeliveryText 读出的注入文本带群聊地址与
// channel_send 回信引导。回信侧落库（chm_）由 collabchannel 包自测承载。
func TestSessionCollabChannelFanoutDeliveryTextEndToEnd(t *testing.T) {
	mailDir := filepath.Join(t.TempDir(), "mail")
	store, err := collabchannel.Open(mailDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateChannel("调研组", "", 0, "sc_me"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish("调研组", "human:local", "帮我确认下构建状态"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DrainFanout(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()

	pending, err := sessioncollab.NewMailStore(mailDir).Peek("sc_me")
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("want exactly one fanned-out copy in the mailbox, got %d", len(pending))
	}
	msg := pending[0]
	if msg.From != "human:local" || !strings.HasPrefix(msg.ID, "chf_") || msg.Channel != "调研组" {
		t.Fatalf("fan-out provenance missing: id=%s from=%s channel=%q", msg.ID, msg.From, msg.Channel)
	}
	text := sessionCollabDeliveryText(msg, msg.Hop)
	for _, tok := range channelGuidanceTokens {
		if !strings.Contains(text, tok) {
			t.Fatalf("injected fan-out text must carry %q:\n%s", tok, text)
		}
	}
	if strings.Contains(text, "回复方式：完成后用 talk_to_session") {
		t.Fatalf("injected fan-out text must not steer into a private reply:\n%s", text)
	}
}
