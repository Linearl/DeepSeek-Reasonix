package history

import (
	"encoding/json"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/eventwire"
	"reasonix/internal/provider"
)

func TestConversationTaskArchivedReceipt(t *testing.T) {
	const name = "heartbeat_task_upsert"
	receipt := &provider.HeartbeatReceipt{
		CallID: "c", TaskID: "task", CreatedAt: 42, Revision: 1, Title: "周报", Interval: "30m", Action: "created",
	}
	m := provider.Message{Role: provider.RoleTool, Name: name, ToolCallID: "c", ToolRunState: provider.ToolRunCompleted, HeartbeatReceipt: receipt, Content: "real result"}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var restored provider.Message
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	row, ok := historyMessageRow(restored, restored.Content, nil, nil, nil)
	if !ok || !row.ToolResultArchived || row.Content != "" || row.HeartbeatReceipt == nil || *row.HeartbeatReceipt != *receipt {
		t.Fatalf("archive lost display-only metadata: %+v", row)
	}
	live := eventwire.ToWire(event.Event{Kind: event.ToolResult, Tool: event.Tool{ID: "c", Name: name, RunState: m.ToolRunState, HeartbeatReceipt: receipt}})
	if live.Tool == nil || live.Tool.HeartbeatReceipt == nil || *live.Tool.HeartbeatReceipt != *row.HeartbeatReceipt {
		t.Fatalf("live wire and history differ: %+v", live.Tool)
	}
	for _, state := range []provider.ToolRunState{"", provider.ToolRunUnknown, provider.ToolRunCancelled, provider.ToolRunNotStarted, provider.ToolRunFailed, provider.ToolRunRunning, provider.ToolRunUserConfirmed} {
		m.ToolRunState = state
		row, _ := historyMessageRow(m, m.Content, nil, nil, nil)
		if row.HeartbeatReceipt != nil {
			t.Fatalf("non-success state accepted: %q", state)
		}
	}
	m.ToolRunState = provider.ToolRunCompleted
	for _, bad := range []struct{ name, id string }{{name, ""}, {name, "other"}, {"heartbeat_task_list", "c"}, {"heartbeat_task_enable", "c"}, {"bash", "c"}} {
		m.Name, m.ToolCallID = bad.name, bad.id
		row, _ := historyMessageRow(m, m.Content, nil, nil, nil)
		if row.HeartbeatReceipt != nil {
			t.Fatalf("unpaired result accepted: %+v", bad)
		}
	}
	m = restored
	m.HeartbeatReceipt = nil
	m.Content = string(data)
	if row, _ := historyMessageRow(m, m.Content, nil, nil, nil); row.HeartbeatReceipt != nil {
		t.Fatal("tool output forged a receipt")
	}
}
