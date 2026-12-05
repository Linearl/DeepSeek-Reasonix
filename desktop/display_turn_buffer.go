package main

import (
	"reasonix/internal/event"
	"reasonix/internal/eventwire"
	"reasonix/internal/provider"
	"reasonix/internal/turnevent"
	"strings"
)


func recordHistoryToolDispatch(buffer *displayTurnBuffer, e event.Event) {
	if e.Tool.Partial || strings.TrimSpace(e.Tool.Name) == "" {
		return
	}
	hm := ensureDisplayAssistantForTool(buffer)
	resolvedReadOnly := e.Tool.ReadOnly
	call := HistoryToolCall{
		ID:               e.Tool.ID,
		Name:             e.Tool.Name,
		Arguments:        e.Tool.Args,
		ResolvedName:     e.Tool.ResolvedName,
		CapabilityID:     e.Tool.CapabilityID,
		ResolvedReadOnly: &resolvedReadOnly,
		Subject:          historyToolSubject(e.Tool.Name, e.Tool.Args),
		Summary:          historyToolSummary(e.Tool.Name, e.Tool.Args, ""),
		Diff:             e.Tool.Diff,
		Added:            e.Tool.Added,
		Removed:          e.Tool.Removed,
	}
	replaced := false
	if call.ID != "" {
		for i := range hm.message.ToolCalls {
			if hm.message.ToolCalls[i].ID == call.ID {
				hm.message.ToolCalls[i] = call
				replaced = true
				break
			}
		}
		if buffer.tools == nil {
			buffer.tools = map[string]string{}
		}
		buffer.tools[call.ID] = call.Name
	}
	if !replaced {
		hm.message.ToolCalls = append(hm.message.ToolCalls, call)
	}
}
