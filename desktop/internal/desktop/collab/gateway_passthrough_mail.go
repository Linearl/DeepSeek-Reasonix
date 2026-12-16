package collab

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
)

// tl2222p3 —— 网关透传审批/作答的留痕半边（tl2081 同款通道）。
//
// GC 端经 POST /tabs/<id>/approve|deny|answer 替桌面点批准/拒绝/作答时，
// 桌面桥在本文件落一条 kind=approval 留痕信（ask-audit 专用信箱），协作中心
// 审批桶由此可见「这单裁决来自哪个设备」——桌面点击与网关透传在留痕视图里
// 同库同桶，事件流仍是权威（tl2081 既定边界）。
//
// 边界（继承 tl2081 契约）：信件只是留痕视图——本文件任何失败只记 WARN，
// 绝不影响透传动作链；桥侧对 recorder 为 nil 时整个调用为 no-op。落库即
// 结算（AckWithOwner=ask_audit），并以 gateway:<设备id> 记裁决者，条目不占
// 未读角标、不进 待我审 池。

// GatewayPassthroughDeciderPrefix stamps the decider vocabulary for
// gateway pass-through records: gateway, or gateway:<device-id> when the
// transport carried one (tl2219 header). Same shape as the cascade: prefix.
const GatewayPassthroughDeciderPrefix = "gateway"

// GatewayPassThroughMail delivers one audit record for a gateway
// pass-through decision into the ask-audit mailbox and settles it decided
// (decider = gateway:<device>). Best-effort by contract: every failure logs
// a WARN and returns silently — the action chain must never depend on the
// trace.
func GatewayPassThroughMail(sessionPath, action, requestID, deviceID, summary string) {
	sessionPath = strings.TrimSpace(sessionPath)
	mailDir := sessioncollabMailDirForPassthrough()
	if sessionPath == "" || mailDir == "" {
		// Not an addressable collaboration session / no mail dir — honest
		// absence, never a guess (AskApprovalInitiated 同款判据).
		return
	}
	contact := agent.SessionContactID(sessionPath)
	if contact == "" {
		contact = GatewayPassthroughDeciderPrefix
	}
	at := time.Now()
	store := sessioncollab.NewMailStore(mailDir)
	msg, err := store.Deliver(context.Background(), sessioncollab.MailMessage{
		From:        contact,
		FromSession: sessionPath,
		To:          AskApprovalMailbox,
		ToTitle:     AskApprovalRecipientTitle,
		Approver:    contact, // 待我审 判定人=发起会话（裁决随后落，不占池）
		Body:        gatewayPassThroughBody(sessionPath, action, requestID, deviceID, summary, at),
		Delivery:    string(sessioncollab.DeliveryFollowup),
		Kind:        AskApprovalKind,
		At:          at.UnixMilli(),
	})
	if err != nil {
		slog.Warn("gateway pass-through mail: deliver record failed (action continues)", "err", err)
		return
	}
	// 落库即结算 + 裁决者记录：留痕是视图不是待办（tl2081 同款）。
	if aerr := store.AckWithOwner(context.Background(), sessioncollab.AckOwnerAskAudit, AskApprovalMailbox, msg.ID); aerr != nil {
		slog.Warn("gateway pass-through mail: settle read cursor failed (record stays, badge may light)", "id", msg.ID, "err", aerr)
	}
	decider := GatewayPassthroughDeciderPrefix
	if device := strings.TrimSpace(deviceID); device != "" {
		decider = GatewayPassthroughDeciderPrefix + ":" + device
	}
	if _, derr := InboxStore().Decide(collabInboxCtx(), msg.ID, decider); derr != nil {
		slog.Warn("gateway pass-through mail: record decider failed (record stays)", "id", msg.ID, "by", decider, "err", derr)
	}
}

// gatewayPassThroughBody renders the self-contained record body. Lines are
// rune-bounded like askApprovalBody; the full context lives in the
// transcript and the gateway access log (事件流是权威).
func gatewayPassThroughBody(sessionPath, action, requestID, deviceID, summary string, at time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "网关透传：%s（请求 %s）\n", clipRunes(strings.TrimSpace(action), 40), clipRunes(strings.TrimSpace(requestID), 60))
	if s := strings.TrimSpace(summary); s != "" {
		fmt.Fprintf(&b, "摘要: %s\n", clipRunes(s, 200))
	}
	if d := strings.TrimSpace(deviceID); d != "" {
		fmt.Fprintf(&b, "设备: %s\n", clipRunes(d, 80))
	} else {
		b.WriteString("设备: unknown\n")
	}
	fmt.Fprintf(&b, "会话: %s\n", clipRunes(sessionPath, 240))
	fmt.Fprintf(&b, "时间: %s\n", at.Format(time.RFC3339))
	b.WriteString("本条为留痕视图：裁决经网关等效桌面操作完成（tl2222 阶段 3）。")
	return b.String()
}

// sessioncollabMailDirForPassthrough resolves the shared mail dir (the
// task-19 single delivery root every collab surface reads).
func sessioncollabMailDirForPassthrough() string {
	return config.SessionCollabMailDir()
}
