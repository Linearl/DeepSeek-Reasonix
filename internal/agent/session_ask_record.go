package agent

// tl2498: AddAskRecord — durable ask question/answer rows, split from
// session.go on the file-size ratchet. Attach semantics mirror
// AddDecisionReceipt: newest assistant message, else a LocalOnly sentinel.

import "reasonix/internal/provider"

// AddAskRecord persists one display-only ask transcript row (tl2498): the ask
// question and the final answer each become their own row, correlated by
// AskID. The record attaches to the newest assistant message like
// AddDecisionReceipt does — keeping it off the message stream preserves the
// assistant/tool-result adjacency that session normalization and older readers
// require — and the row converters expand each record into its own row. The
// LocalOnly fallback sentinel keeps the record display-safe when no assistant
// message exists yet: older readers drop the unmatched tool record instead of
// replaying it to a model, so the provider-visible transcript stays
// byte-for-byte unchanged.
func (s *Session) AddAskRecord(rec *provider.AskRecord) {
	if s == nil || rec == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	//nolint:modernize // slices.Backward yields element copies; this body writes through the index.
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if IsUserAuthoredTurnMessage(s.Messages[i]) {
			break
		}
		if s.Messages[i].Role != provider.RoleAssistant || s.Messages[i].LocalOnly {
			continue
		}
		records := append([]*provider.AskRecord(nil), s.Messages[i].AskRecords...)
		s.Messages[i].AskRecords = append(records, rec)
		// A mid-turn snapshot may already contain this assistant message. Force
		// the next save to replace it instead of treating the later tool result
		// as the only append-only change.
		s.rewriteVersion++
		s.version++
		return
	}
	s.Messages = append(s.Messages, provider.Message{
		Role:       provider.RoleTool,
		ToolCallID: provider.LocalOnlyToolID,
		Name:       provider.LocalOnlyToolName,
		LocalOnly:  true,
		AskRecords: []*provider.AskRecord{rec},
	})
	s.version++
}
