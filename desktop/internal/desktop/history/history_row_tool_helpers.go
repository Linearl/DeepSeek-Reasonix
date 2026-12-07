package history

// 迁移自根 app_history_tools.go 四助手 + history_helpers_wrappers.go 真源面
// （tl2071，行转换器族整批迁 dhist）。共用纯助手真源在 tabcore（tl2010e），
// 本文件直接调 tabcore 导出面，不再过 main 侧壳。

import (
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/provider"
)

// ToolCall builds the transcript row's tool call (ex root historyToolCall).
func ToolCall(tc provider.ToolCall, args string, result provider.Message) tabcore.HistoryToolCall {
	call := tabcore.HistoryToolCall{
		ID:               tc.ID,
		Name:             tc.Name,
		ResolvedName:     tc.ResolvedName,
		CapabilityID:     tc.CapabilityID,
		ResolvedReadOnly: tc.ResolvedReadOnly,
		Subject:          tabcore.HistoryToolSubject(tc.Name, args),
		Summary:          tabcore.HistoryToolSummary(tc.Name, args, result.Content),
		Diff:             tc.Diff,
		Added:            tc.Added,
		Removed:          tc.Removed,
	}
	if tc.Name == "todo_write" {
		call.Arguments = args
		return call
	}
	if tc.ID == "" {
		call.Arguments = args
		return call
	}
	if args != "" {
		call.ArgumentsArchived = true
	}
	return call
}

// ToolResultsByID indexes tool result messages by their call ID
// (ex root historyToolResultsByID).
func ToolResultsByID(msgs []provider.Message) map[string]provider.Message {
	out := map[string]provider.Message{}
	for _, msg := range msgs {
		if msg.Role != provider.RoleTool || msg.ToolCallID == "" {
			continue
		}
		out[msg.ToolCallID] = msg
	}
	return out
}

// ToolResultContent decides the display face of one tool result
// (ex root historyToolResultContent).
func ToolResultContent(content string, canArchive bool) (display string, archived bool, errPreview string) {
	if content == "" {
		return "", false, ""
	}
	if !canArchive {
		if tabcore.HistoryToolResultFailed(content) {
			return content, false, content
		}
		return content, false, ""
	}
	if tabcore.HistoryToolResultFailed(content) {
		display = tabcore.ClipHistoryToolPreview(strings.TrimSpace(content))
		return display, display != content, display
	}
	return "", true, ""
}

// TodoArgsWithCompleteSteps replays todo_write/complete_step calls into the
// args snapshot each successful todo_write should render
// (ex root historyTodoArgsWithCompleteSteps).
func TodoArgsWithCompleteSteps(msgs []provider.Message) map[string]string {
	successful := tabcore.SuccessfulHistoryToolCallIDs(msgs)
	state := tabcore.NewHistoryTodoArgsState(successful)
	for _, m := range msgs {
		state.Consume(m)
	}
	return state.Out
}
