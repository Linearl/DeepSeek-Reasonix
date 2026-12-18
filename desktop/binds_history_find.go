package main

import (
	"strings"

	desktophistory "reasonix/desktop/internal/desktop/history"
)

// FindHistoryPageForTab only reads an older slice. The caller owns the
// search lifetime and may stop between pages without an ambient scan job.
func (a *App) FindHistoryPageForTab(tabID, cursor, query string) desktophistory.FindPage {
	out := desktophistory.FindPage{Hits: []desktophistory.FindHit{}}
	needle := strings.ToLower(strings.TrimSpace(query))
	pos, err := decodeHistorySliceCursor(cursor)
	if err != nil || pos.Before <= 0 || needle == "" {
		out.Stale = true
		return out
	}
	page := a.HistorySliceForTab(tabID, HistorySliceRequest{Cursor: cursor, Turns: 60})
	if page.Stale || page.Error != "" {
		out.Stale = page.Stale
		if page.Error != "" {
			out.Error = "history unavailable"
		}
		return out
	}
	out.NextCursor, out.HasOlder = page.NextCursor, page.HasOlder
	out.StartTurn, out.EndTurn = page.StartTurn, page.EndTurn
	for _, entry := range page.Entries {
		msg := entry.Message
		record := desktophistory.FindRecord{
			Role:    msg.Role,
			Fields:  []string{msg.Content, msg.SubmitText, msg.Reasoning, msg.Detail, msg.Summary, msg.ToolName, msg.ToolResultError},
			Partial: len(entry.Refs) > 0 || msg.ToolResultArchived,
		}
		for _, call := range msg.ToolCalls {
			record.Fields = append(record.Fields, call.Name, call.Arguments, call.Summary, call.Subject)
			record.Partial = record.Partial || call.ArgumentsArchived
		}
		out.Match(entry.EntryID, entry.Turn, record, needle)
	}
	return out
}
