package main

import (
	"context"

	"reasonix/internal/agent"
)

// SubagentSendReceiptView is the whitelisted delivery outcome for one
// subagent mailbox send (task 616 / tl1950). Disposition is one of:
//
//	steered            — the running sub-agent admitted the message mid-turn;
//	resumed_background — the terminal sub-agent was woken in the background
//	                     with its full history (jobId + executionId populated);
//	queued             — the handle was live but admission lost the terminal
//	                     race; the message stays pending for a later resume;
//	parked             — no live session controller was open; message stays
//	                     pending on disk;
//	disabled           — experimental_subagent_messaging is off (nothing written).
//
// Not-found, malformed, and stopping-race requests surface as errors, matching
// the other subagents_app bindings.
type SubagentSendReceiptView struct {
	MessageID   string `json:"messageId"`
	Disposition string `json:"disposition"`
	JobID       string `json:"jobId,omitempty"`
	ExecutionID string `json:"executionId,omitempty"`
	Ref         string `json:"ref,omitempty"`
}

type subagentMessageDeliverer interface {
	DeliverSubagentMessage(ctx context.Context, ref, from, summary, text string) (agent.SubagentDeliveryReceipt, bool, error)
}





// tl1447ContinueSummary / tl1447ContinueText 是「继续」续轮的固定载荷：发进
// 静默子代理的信箱（活性处置通道，非用户消息面），运行中即 steer 注入运行
// 轮（子代理下个工具间隙收到），已停靠则排队等下次 continue_from 续轮送达。
const (
	tl1447ContinueSummary = "continue"
	// 载荷面向子代理模型（不是 UI 文案）：给一次自救机会——继续推进；确实
	// 卡死就报状态与阻塞点，让调用方拿到可处置的信息。
	tl1447ContinueText = "[heartbeat-continue] Continue the current task from where it stopped. " +
		"If you are genuinely stuck, reply with your current status, the last action, and the exact blocker."
)


