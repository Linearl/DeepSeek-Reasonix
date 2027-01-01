package provider

import "strings"

// HeartbeatReceipt is local execution evidence. Never infer one from a
// model-visible result, which extensions can replace after the call.
type HeartbeatReceipt struct {
	CallID    string `json:"callId"`
	TaskID    string `json:"taskId"`
	CreatedAt int64  `json:"createdAt"`
	Revision  uint64 `json:"revision"`
	Action    string `json:"action"`
	Title     string `json:"title,omitempty"`
	Interval  string `json:"interval,omitempty"`
	Enabled   bool   `json:"enabled"`
}

func (r *HeartbeatReceipt) Confirmed(id, name string, state ToolRunState) *HeartbeatReceipt {
	if r == nil || state != ToolRunCompleted || id != r.CallID || strings.TrimSpace(id) == "" ||
		strings.TrimSpace(r.TaskID) == "" || r.CreatedAt <= 0 || r.Revision == 0 {
		return nil
	}
	switch name {
	case "heartbeat_task_upsert":
		if (r.Action == "created" || r.Action == "updated") && strings.TrimSpace(r.Title) != "" && strings.TrimSpace(r.Interval) != "" {
			return r
		}
	case "heartbeat_task_enable":
		if r.Action == "toggled" {
			return r
		}
	}
	return nil
}
