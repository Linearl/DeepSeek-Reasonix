package builtin

import (
	"context"
	"strings"

	"reasonix/internal/provider"
)

type heartbeatReceiptKey struct{}

// Only the builtins below can fill the per-call slot. A tool with the same
// name, a replayed text fragment or a tool.after rewrite cannot fill it.
func WithHeartbeatReceipt(ctx context.Context, call provider.ToolCall) (context.Context, *provider.HeartbeatReceipt) {
	if call.ID == "" || (call.Name != "heartbeat_task_upsert" && call.Name != "heartbeat_task_enable") {
		return ctx, nil
	}
	receipt := &provider.HeartbeatReceipt{CallID: call.ID}
	return context.WithValue(ctx, heartbeatReceiptKey{}, receipt), receipt
}

func recordHeartbeatUpsert(ctx context.Context, result HeartbeatUpsertResult) {
	receipt, _ := ctx.Value(heartbeatReceiptKey{}).(*provider.HeartbeatReceipt)
	if receipt == nil {
		return
	}
	title := []rune(strings.TrimSpace(result.Title))
	if len(title) > 160 {
		title = append(title[:159], '…')
	}
	receipt.TaskID, receipt.CreatedAt, receipt.Revision = result.TaskID, result.CreatedAt, result.Revision
	receipt.Title, receipt.Interval, receipt.Enabled = string(title), result.Interval, result.Enabled
	receipt.Action = "updated"
	if result.Created {
		receipt.Action = "created"
	}
}

func recordHeartbeatToggle(ctx context.Context, result HeartbeatSetEnabledResult) {
	receipt, _ := ctx.Value(heartbeatReceiptKey{}).(*provider.HeartbeatReceipt)
	if receipt != nil {
		receipt.TaskID, receipt.CreatedAt, receipt.Revision = result.TaskID, result.CreatedAt, result.Revision
		receipt.Action, receipt.Enabled = "toggled", result.Enabled
	}
}
