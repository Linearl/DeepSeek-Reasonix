package control

import (
	"log/slog"
	"strings"

	"reasonix/internal/event"
)

// tl2081 —— ask 审批信留痕（协作中心信件「审批」桶的数据生产者）。
//
// 背景契约（task 320 d + 225 + tl2081 body）：审批桶/自动化桶的留痕 UI
// （decidedBy 徽章 / 待我审高亮 / 已裁决按钮）在信件中心早已接线，但数据
// 生产者不存在——ask 链路从不写 MailStore。本文件补生产侧的控制器半边：
// 每次 ask 真正到达审批面（面板发出）或被自动策略裁决时，通过宿主注入的
// AskApprovalRecorder 写一条 kind=approval 留痕信 + 一条裁决记录。
//
// 边界（tl2081 non-goals 的代码面承诺）：
//   - 信件只是留痕视图，绝不驱动审批流——recorder 的任何失败只记日志，
//     绝不影响 ask 链路本身（feedback 通知同款约定）。
//   - 事件流是权威（ask 决策的 transcript/decision trail 不变），信件是
//     视图补充；两通道并存。
//   - recorder 为 nil（CLI/serve 未接线宿主）时全部调用为 no-op——零行为
//     变化，零新依赖。
//
// 每次 Controller.Ask 调用至多写一封发起信（局部 ensure 幂等）：级联委托
// （task 225）先记发起，委托失败回落本地面板时不会重复写信；心跳立即拒绝
// （task 1062）自成一段。注意：task-1084 高风险预授权发生在 agent.AskTool
// 内部（控制器之前），该路径本批次不写信——ask 从未到达审批面，留痕缺口
// 如实登记在交付报告。

// AskApprovalRecorder is the host-injected sink that turns ask chain events
// into approval-bucket mail (tl2081). The desktop wires an implementation
// over the shared mail directory; nil keeps every call a no-op so CLI/serve
// hosts keep their exact baseline behavior.
type AskApprovalRecorder interface {
	// AskApprovalInitiated records that an ask surfaced for approval. The
	// returned mail id correlates the later AskApprovalDecided call; "" means
	// nothing was recorded (recorder off / session not addressable) and the
	// controller must skip the decided call.
	AskApprovalInitiated(sessionPath string, questions []event.AskQuestion) (mailID string)
	// AskApprovalDecided records who decided. decider comes from the
	// AskDecider* vocabulary below — never empty (the inbox Decide API
	// rejects an empty decider, which would leave the entry pending forever).
	AskApprovalDecided(mailID, decider string)
}

// AskDecider* — the decidedBy vocabulary (AC1.2: human vs auto policies must
// stay distinguishable; task 320 d 「裁决者必须记录」). The inbox Entry badge
// renders the string verbatim, so each id is one grep-able token.
const (
	// AskDeciderHuman — the user answered (picked, dismissed, or typed) on
	// the panel. Same value the panel's 已裁决 button backfills
	// (MarkCollabMailDecided(id, "human")).
	AskDeciderHuman = "human"
	// AskDeciderAutopilotAutoDecide — task 806/844/849: a reversible ask
	// under autopilot expired untouched (or hover-budget exhausted) and the
	// run answered "decide for yourself" on the user's behalf.
	AskDeciderAutopilotAutoDecide = "autopilot:auto-decide"
	// AskDeciderAutopilotTimeoutRefusal — task 477: a high-risk ask under
	// autopilot expired unanswered and the run answered an explicit refusal
	// (the conservative branch of the timeout).
	AskDeciderAutopilotTimeoutRefusal = "autopilot:timeout-refusal"
	// AskDeciderAutopilotTimeoutStop — task 109 B4: a high-risk ask under
	// autopilot expired unanswered and the run stopped (terminal, no answer).
	AskDeciderAutopilotTimeoutStop = "autopilot:timeout-stop"
	// AskDeciderHeartbeatRefusal — task 1062: an ask on a heartbeat-driven
	// turn was refused immediately (no panel, zero wait).
	AskDeciderHeartbeatRefusal = "heartbeat:refusal"
	// AskDeciderCancelled — the turn (or its wait context) ended before any
	// decision: the ask died unanswered. Recorded so the entry never sits in
	// 待我审 forever.
	AskDeciderCancelled = "cancelled"
	// AskDeciderCascadePrefix — task 225: the ask was forwarded to the task
	// source and THAT session's Ask channel answered. Full value is
	// AskDeciderCascadePrefix + source contact id.
	AskDeciderCascadePrefix = "cascade:"
)

// recordAskApprovalInitiated writes the one initiated record for this Ask
// call. Best-effort by contract: a panic or failure degrades to "" (no mail)
// with a WARN trail and never breaks the ask chain.
func (c *Controller) recordAskApprovalInitiated(sessionPath string, questions []event.AskQuestion) (mailID string) {
	if c.askApproval == nil {
		return ""
	}
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("ask approval mail: recorder panicked on initiate (ask continues)", "recover", r)
			mailID = ""
		}
	}()
	mailID = c.askApproval.AskApprovalInitiated(sessionPath, questions)
	return mailID
}

// recordAskApprovalDecided records the decider for a mail this Ask call
// wrote. mailID == "" (recorder off / initiate failed) or an empty decider is
// an honest no-op — the inbox's Decide API rejects an empty decider, so a
// blind call could only fail; skipping keeps the ask chain untouched.
func (c *Controller) recordAskApprovalDecided(mailID, decider string) {
	if c.askApproval == nil || strings.TrimSpace(mailID) == "" || strings.TrimSpace(decider) == "" {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("ask approval mail: recorder panicked on decide (ask continues)", "recover", r)
		}
	}()
	c.askApproval.AskApprovalDecided(mailID, decider)
}
