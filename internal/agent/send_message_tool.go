package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
)

// SendMessageTool is the parent-side half of the running-subagent message
// channel (task 616): it persists one message in the target sub-agent's
// mailbox (subagents/<ref>.mailbox/) and, when the sub-agent is running,
// hands the item to its steer queue for injection at the next tool-round gap.
// Delivery is three-state and never drops the message:
//
//	steered — the running sub-agent admitted the item mid-turn;
//	queued  — the handle was live but admission lost the terminal race, the
//	          message stays pending and a later continue_from delivers it;
//	parked  — the sub-agent is not running; the message stays in its mailbox
//	          for a later continue_from (and the user sees it in the panel).
//
// The tool is registered only when experimental_subagent_messaging is on, and
// sub-agents never inherit it (subagentAlwaysHiddenTools).
type SendMessageTool struct {
	mailboxes *subagentmailbox.Hub
	task      *TaskTool
}

// NewSendMessageTool wires the parent-side sender to the session's mailbox
// hub. A nil hub keeps the tool constructible but refuses sends (the boot
// path only registers the tool when the switch is on).
func NewSendMessageTool(mailboxes *subagentmailbox.Hub) *SendMessageTool {
	return &SendMessageTool{mailboxes: mailboxes}
}

// WithTaskTool attaches the session's TaskTool so messages targeting a
// terminal sub-agent wake and resume it in the background through the unified
// DeliverOrWake primitive (tl1950).
func (t *SendMessageTool) WithTaskTool(task *TaskTool) *SendMessageTool {
	if t != nil {
		t.task = task
	}
	return t
}

func (*SendMessageTool) Name() string { return tool.HostSendMessage }

func (*SendMessageTool) Description() string {
	return "Send a message to a sub-agent you spawned with task, read_only_task, parallel_tasks, or fleet (the sa_... reference from its result). If the sub-agent is currently running, the message is injected at its next tool-round gap (steered). If the sub-agent has already ended (completed, failed, or interrupted), it is automatically woken and resumed in the background with its full prior conversation history (resumed_background), and you will be notified when it finishes. Use this to follow up with an existing sub-agent instead of spawning a blank replacement."
}

func (*SendMessageTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"to":{"type":"string","description":"The sa_... Subagent reference of the target sub-agent."},"summary":{"type":"string","description":"Short label (3-7 words) shown to the user while the message waits."},"message":{"type":"string","description":"Full message text. For a running sub-agent this is mid-turn guidance; for an ended sub-agent this wakes it in the background as the next turn with its full prior history."}},"required":["to","message"]}`)
}

// ReadOnly is false: the conservative classification (matching task) keeps
// the messaging send out of parallel read-only dispatches, even though it
// only writes inside the session's own subagents directory.
func (*SendMessageTool) ReadOnly() bool { return false }

// PlanModeSafe reports true (tl1950): the parent model may message or wake an
// existing sub-agent while in Plan mode; DeliverOrWake strictly narrows any
// woken sub-agent to read-only tools when Plan mode is active.
func (*SendMessageTool) PlanModeSafe() bool { return true }

func (t *SendMessageTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p struct {
		To      string `json:"to"`
		Summary string `json:"summary"`
		Message string `json:"message"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	p.To = strings.TrimSpace(p.To)
	p.Message = strings.TrimSpace(p.Message)
	if p.To == "" {
		return "", fmt.Errorf("to is required (the sa_... subagent reference)")
	}
	if p.Message == "" {
		return "", fmt.Errorf("message is required")
	}
	if t == nil || (t.mailboxes == nil && t.task == nil) {
		return "", fmt.Errorf("send_message is not available in this session (experimental_subagent_messaging is off)")
	}
	if t.task != nil {
		receipt, err := t.task.DeliverOrWake(ctx, SubagentWakeRequest{
			Ref:     p.To,
			From:    subagentmailbox.FromParent,
			Summary: p.Summary,
			Message: p.Message,
		})
		if err != nil {
			return "", err
		}
		return SendMessageDeliveryText(receipt), nil
	}
	receipt, err := t.mailboxes.Deliver(p.To, subagentmailbox.FromParent, p.Summary, p.Message)
	if err != nil {
		return "", err
	}
	return SendMessageReceiptText(p.To, receipt), nil
}

// SendMessageDeliveryText renders the unified DeliverOrWake receipt for the
// parent model, including resumed_background with its background job ID.
func SendMessageDeliveryText(receipt SubagentDeliveryReceipt) string {
	switch receipt.Disposition {
	case subagentmailbox.DispositionResumedBackground:
		if receipt.JobID != "" {
			return fmt.Sprintf("Sub-agent %s was woken to resume in the background (resumed_background, job %q). It carries its full prior conversation history; collect its result with wait or wait for the completion notification.", receipt.Ref, receipt.JobID)
		}
		return fmt.Sprintf("Sub-agent %s was woken to resume in the background (resumed_background). It carries its full prior conversation history; you will be notified when it finishes.", receipt.Ref)
	default:
		return SendMessageReceiptText(receipt.Ref, subagentmailbox.Receipt{
			Entry:       subagentmailbox.Entry{ID: receipt.MessageID},
			Disposition: receipt.Disposition,
		})
	}
}

// SendMessageReceiptText renders the three-state delivery receipt the parent
// model sees. The wording names the next action for queued and parked
// outcomes (continue_from), which exist today.
func SendMessageReceiptText(ref string, receipt subagentmailbox.Receipt) string {
	switch receipt.Disposition {
	case subagentmailbox.DispositionSteered:
		return fmt.Sprintf("Message delivered to sub-agent %s (steered): the sub-agent consumes it at its next tool-round gap as guidance for its current task.", ref)
	case subagentmailbox.DispositionQueued:
		return fmt.Sprintf("Sub-agent %s is finishing its run, so the message is persisted in its mailbox (queued, id %s). It is delivered automatically if this transcript is continued with continue_from=%s; otherwise the user can read it in the task panel.", ref, receipt.Entry.ID, ref)
	case subagentmailbox.DispositionParked:
		return fmt.Sprintf("Sub-agent %s is not running (ended or unknown), so the message is persisted in its mailbox (parked, id %s). To deliver it, continue that transcript with continue_from=%s; the user can also read it in the task panel.", ref, receipt.Entry.ID, ref)
	default:
		return fmt.Sprintf("Message for sub-agent %s was persisted (disposition %s).", ref, receipt.Disposition)
	}
}
