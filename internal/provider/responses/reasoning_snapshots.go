package responses

import (
	"context"
	"encoding/json"
	"reasonix/internal/provider"
)

type responseReasoningSnapshots struct{ items []json.RawMessage }

// isCompletedReasoningItem reports whether raw is a server-issued reasoning
// item whose stream segment finished. Any item the server itself marked done
// is safe to store: replaying the server's own output shape is the wire
// contract (tl2500). provider.IsReplayableResponsesReasoning additionally
// demands encrypted content, text content, or a non-empty summary — its
// empty-shell reject is what pushed an official-endpoint turn onto the
// synthesized reasoning item whose missing summary field OpenAI rejects with
// "input[N].summary".
func isCompletedReasoningItem(raw json.RawMessage) bool {
	var header struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &header) != nil || header.Type != "reasoning" {
		return false
	}
	return header.Status != "in_progress" && header.Status != "incomplete"
}

func (s *responseReasoningSnapshots) capture(ev sseEvent) {
	var candidates []json.RawMessage
	if ev.Type == "response.output_item.done" && ev.Item != nil {
		candidates = append(candidates, ev.Item.Raw)
	}
	if ev.Type == "response.completed" && ev.Response != nil {
		candidates = append(candidates, ev.Response.Output...)
	}
	for _, item := range candidates {
		if provider.IsReplayableResponsesReasoning(item) || isCompletedReasoningItem(item) {
			s.items = provider.UpsertResponsesItem(s.items, item)
		}
	}
}
func (s *responseReasoningSnapshots) emit(ctx context.Context, out chan<- provider.Chunk) bool {
	for _, item := range s.items {
		if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkResponsesItem, ResponsesItem: item}) {
			return false
		}
	}
	return true
}
func (s *responseReasoningSnapshots) metadata() (string, string) {
	var item sseItem
	_ = json.Unmarshal(s.items[len(s.items)-1], &item)
	return item.ID, item.Status
}

// appendReasoningItems replays the stored server-issued reasoning items into
// the next request's input verbatim and reports whether any item was replayed
// (the caller then skips its synthesized fallback). A stored empty-shell item
// (completed but with no content/summary/encrypted payload — the shape
// summary-less models emit) is only replayed when the endpoint does not
// require the summary field: on summary-required endpoints the shell lacks
// the required summary key, so the caller's synthesized item (which carries
// summary for those vendors) is the wire-legal replay. The shell stays stored
// for endpoints that accept the server's own shape (tl2500).
func appendReasoningItems(input []map[string]any, items []json.RawMessage, summary bool) ([]map[string]any, bool) {
	found := false
	for _, raw := range items {
		replayable := provider.IsReplayableResponsesReasoning(raw) || (!summary && isCompletedReasoningItem(raw))
		if replayable {
			var item map[string]any
			if json.Unmarshal(raw, &item) == nil {
				input = append(input, item)
				found = true
			}
		}
	}
	return input, found
}

func terminalResponseID(event sseEvent) string {
	if event.Type == "response.completed" && event.Response != nil {
		return event.Response.ID
	}
	return ""
}
func emitTerminalResponseUsage(ctx context.Context, out chan<- provider.Chunk, event sseEvent) bool {
	if event.Response != nil {

		usage := usageFromResponse(event.Response)
		provider.ApplyRequestAttemptCount(ctx, usage)
		if event.Type == "response.incomplete" {
			switch event.Response.IncompleteDetails.Reason {
			case "max_output_tokens":
				usage.FinishReason = "length"
			case "content_filter":
				usage.FinishReason = "content_filter"
			default:
				usage.FinishReason = "incomplete"
			}
		} else if event.Type == "response.completed" && usage.FinishReason == "" {
			// A completed response finished normally (stop). Preserve any
			// vendor-specific reason already set by usageFromResponse.
			usage.FinishReason = "stop"
		}
		// Preserve a terminal finish reason even when the provider reports zero
		// usage, so reasoning-only completion is not mistaken for an empty reply.
		if usage.TotalTokens > 0 || usage.FinishReason != "" {

			if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkUsage, Usage: usage}) {
				return false
			}
		}
	}

	return true
}
