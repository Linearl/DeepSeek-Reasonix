package serve

import (
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

func historyMessageContent(message provider.Message) string {
	if message.Role == provider.RoleUser {
		return agent.UserMessageText(message)
	}
	return message.Content
}

type historyToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type historyMessage struct {
	CreatedAt        int64                            `json:"createdAt,omitempty"`
	ServerSearch     []provider.ServerSearchCall      `json:"serverSearch,omitempty"`
	ProtocolRecovery *provider.ProtocolRecoveryAction `json:"protocolRecovery,omitempty"`
	Role             string                           `json:"role"`
	Content          string                           `json:"content"`
	Missing          []string                         `json:"missing,omitempty"`
	Reasoning        string                           `json:"reasoning,omitempty"`
	ToolCalls        []historyToolCall                `json:"toolCalls,omitempty"`
	ToolCallID       string                           `json:"toolCallId,omitempty"`
	ToolName         string                           `json:"toolName,omitempty"`
	// AskRecord (tl2498) carries one durable ask question/answer row on a
	// notice row. Additive wire field: readers that ignore it still see the
	// row's content text, and unknown fields never break a JSON reader.
	AskRecord *provider.AskRecord `json:"askRecord,omitempty"`
}

func historyMessages(msgs []provider.Message) []historyMessage {
	out := make([]historyMessage, 0, len(msgs))
	for _, m := range historyWithoutPinnedContextRevisions(msgs) {
		if recovered, handled := finalReadinessHistoryMessage(m); handled {
			out = append(out, recovered...)
			continue
		}
		// Steer messages are surfaced as a notice, not a user message.
		if m.Role == provider.RoleUser {
			if text, handled := agent.ReplaySteerText(m.Content); handled {
				// tl2680: notice face renders the pinned user-authored slash form
				// so the badge extractor sees the original tokens (模型侧展开、
				// 用户侧徽章).
				if display := strings.TrimSpace(m.SteerDisplay); display != "" {
					text = display
				}
				if text != "" {
					out = append(out, historyMessage{Role: "notice", Content: "↪ " + text, CreatedAt: m.CreatedAt})
				}
				continue
			}
		}
		// tl2498: ask rows surface as notice rows (GC's ask rendering reads the
		// tool rows named "ask" and never sees these); stale delta cursors on
		// the shared rendered list reset to full (tl2649 semantics).
		if m.LocalOnly && len(m.AskRecords) > 0 {
			for _, rec := range m.AskRecords {
				out = append(out, askHistoryRow(rec, m.CreatedAt))
			}
			continue
		}
		hm := historyMessage{Role: string(m.Role), Content: historyMessageContent(m), CreatedAt: m.CreatedAt}
		if m.Role == provider.RoleAssistant {
			hm.Reasoning = m.ReasoningContent
			for _, search := range m.ServerSearch {
				search.Raw = nil
				hm.ServerSearch = append(hm.ServerSearch, search)
			}
			if len(m.ToolCalls) > 0 {
				hm.ToolCalls = make([]historyToolCall, len(m.ToolCalls))
				for i, tc := range m.ToolCalls {
					hm.ToolCalls[i] = historyToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments}
				}
			}
		}
		if m.Role == provider.RoleTool {
			hm.ToolCallID = m.ToolCallID
			hm.ToolName = m.Name
		}
		out = append(out, hm)
		for _, rec := range m.AskRecords {
			if rec == nil {
				continue
			}
			out = append(out, askHistoryRow(rec, m.CreatedAt))
		}
	}
	return out
}

// askHistoryRow renders one ask transcript record (tl2498) as its notice row.
func askHistoryRow(rec *provider.AskRecord, createdAt int64) historyMessage {
	return historyMessage{
		Role:      "notice",
		Content:   provider.AskRecordText(rec),
		AskRecord: rec,
		CreatedAt: createdAt,
	}
}
