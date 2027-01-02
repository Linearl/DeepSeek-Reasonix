package history

// 迁移自根 app_history_convert.go（tl2071，行转换器族整批迁 dhist）；分层归属=域服务。
// 类型面：HistoryMessage/HistoryToolCall 真源在 tabcore；plannerDisplayTurn 真源在
// session。HistoryPage/HistorySliceRequest/HistorySlice 真源留根（history_slice.go，
// 手术件本体），故 historyPageFromProviderMessages 及其 page-cut 助手留根未随迁。

import (
	"strings"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// MessagesWithPlannerDisplays converts a provider transcript into the canonical
// desktop transcript rows (ex root historyMessagesWithPlannerDisplays).
func MessagesWithPlannerDisplays(msgs []provider.Message, resolveUserContent func(string) string, plannerTurns []session.PlannerDisplayTurn, checkpointTurns map[int]int) []tabcore.HistoryMessage {
	replayedTodoArgs := TodoArgsWithCompleteSteps(msgs)
	toolResults := ToolResultsByID(msgs)
	return MessagesWithPlannerDisplaysAndLookups(msgs, resolveUserContent, plannerTurns, checkpointTurns, replayedTodoArgs, toolResults)
}

// HistoryMessageConvertState carries the cross-message state of a provider→
// HistoryMessage conversion pass: the planner-display queue (consumed in order
// per user-text hash) and the canonical-turn suppression a planner interrupt
// notice arms. Keeping it explicit lets the windowed history slice API convert
// one message at a time with exactly the same semantics as a full pass.
type HistoryMessageConvertState struct {
	plannerByUserHash     map[string][]session.PlannerDisplayTurn
	suppressCanonicalTurn bool
}

func NewHistoryMessageConvertState(plannerTurns []session.PlannerDisplayTurn) *HistoryMessageConvertState {
	return &HistoryMessageConvertState{plannerByUserHash: plannerTurnsByUserHash(plannerTurns)}
}

// PlannerQueuesEmpty reports whether no planner display is pending for any
// user-text hash.（tl2071 根侧 primeHistoryPlannerState 空队列判据读点——
// 原 len(state.plannerByUserHash)==0，字段不出包。）
func (state *HistoryMessageConvertState) PlannerQueuesEmpty() bool {
	return len(state.plannerByUserHash) == 0
}

// MessagesWithPlannerDisplaysAndLookups is MessagesWithPlannerDisplays with
// caller-supplied lookups (ex root historyMessagesWithPlannerDisplaysAndLookups;
// the windowed slice API passes its own bounded-window lookups).
func MessagesWithPlannerDisplaysAndLookups(
	msgs []provider.Message,
	resolveUserContent func(string) string,
	plannerTurns []session.PlannerDisplayTurn,
	checkpointTurns map[int]int,
	replayedTodoArgs map[string]string,
	toolResults map[string]provider.Message,
) []tabcore.HistoryMessage {
	out := make([]tabcore.HistoryMessage, 0, len(msgs))
	state := NewHistoryMessageConvertState(plannerTurns)
	for index, m := range msgs {
		out = append(out, state.ConvertHistoryMessage(index, m, resolveUserContent, checkpointTurns, replayedTodoArgs, toolResults)...)
	}
	return out
}

// convertHistoryMessage converts one provider message into its 0..n history
// rows. index is the message's position in the coordinate system of
// checkpointTurns (window-relative for the legacy full-pass callers, absolute
// for the windowed slice API).
func (state *HistoryMessageConvertState) ConvertHistoryMessage(
	index int,
	m provider.Message,
	resolveUserContent func(string) string,
	checkpointTurns map[int]int,
	replayedTodoArgs map[string]string,
	toolResults map[string]provider.Message,
) []tabcore.HistoryMessage {
	var out []tabcore.HistoryMessage
	if m.DecisionReceipt != nil {
		// tl2146 r2: notice 行透传记录自带墙钟锚——零值 wire omitempty 省略，
		// 前端降级不显示（重建时刻兜底已随件撤除），持久化与投影零变化。
		return append(out, tabcore.HistoryMessage{
			Role:            "notice",
			Code:            event.NoticeCodeDecisionReceipt,
			Level:           "info",
			DecisionReceipt: tabcore.CloneDecisionReceipt(m.DecisionReceipt),
			CreatedAt:       m.CreatedAt,
		})
	}
	if m.LocalOnly && len(m.AskRecords) > 0 {
		// tl2498 fallback sentinel: no assistant message to attach to — the
		// records still expand into their own rows here.
		for _, rec := range m.AskRecords {
			out = append(out, askRecordRow(rec, m.CreatedAt))
		}
		return out
	}
	if rows, handled := LocalOnlyRows(m); handled {
		return append(out, rows...)
	}
	if state.suppressCanonicalTurn {
		if !agent.IsUserAuthoredTurnMessage(m) {
			// Host guidance keeps its notice row even inside a suppressed canonical
			// turn; every other non-authored message stays hidden here.
			if rows, handled := HostGuidanceRows(m); handled {
				return append(out, rows...)
			}
			return out
		}
		state.suppressCanonicalTurn = false
	}
	content := m.Content
	var checkpointTurn *int
	if m.Role == provider.RoleUser {
		// Mid-turn steer messages surface as a notice (matching the live
		// Steer event look) rather than a user bubble or filtered synthetic
		// (#4044); check the raw m.Content, not the trimmed display form.
		if rows, handled := SteerRows(m, false); handled {
			return append(out, rows...)
		}
		// Host guidance reaches the transcript as a notice row (task 172); internal
		// protocol messages keep falling through to the filter below.
		if rows, handled := HostGuidanceRows(m); handled {
			return append(out, rows...)
		}
		content = UserDisplayContent(m, resolveUserContent)
		if agent.IsHostGeneratedUserMessage(m) {
			return out
		}
		if turn, ok := checkpointTurns[index]; ok {
			turnCopy := turn
			checkpointTurn = &turnCopy
		}
	}
	hm, visible := historyMessageRow(m, content, checkpointTurn, replayedTodoArgs, toolResults)
	if visible {
		out = append(out, hm)
	}
	// tl2498: attached ask question/answer records expand into their own rows
	// (各自成行), before the decision-receipt audit rows the same message may
	// also carry.
	for _, rec := range m.AskRecords {
		if rec == nil {
			continue
		}
		out = append(out, askRecordRow(rec, m.CreatedAt))
	}
	for _, receipt := range m.DecisionReceipts {
		if receipt == nil {
			continue
		}
		out = append(out, tabcore.HistoryMessage{
			Role:            "notice",
			Code:            event.NoticeCodeDecisionReceipt,
			Level:           "info",
			DecisionReceipt: tabcore.CloneDecisionReceipt(receipt),
			CreatedAt:       m.CreatedAt,
		})
	}
	if m.LocalOnly && m.InterruptedTurn != nil {
		out = append(out, InterruptedTurnNotice(m.InterruptedTurn, m.CreatedAt))
	}
	if m.Role == provider.RoleUser {
		key := session.MessageDisplayKey(agent.UserMessageText(m))
		if turns := state.plannerByUserHash[key]; len(turns) > 0 {
			out = append(out, tabcore.CloneHistoryMessages(turns[0].Messages)...)
			state.suppressCanonicalTurn = plannerDisplaySuppressesCanonical(turns[0])
			state.plannerByUserHash[key] = turns[1:]
		}
	}
	return out
}

// consumeHistoryPlannerState advances only the cross-message planner state.
// Windowed pages call it for the prefix they do not render, so repeated user
// text and a planner interrupt at a page boundary behave exactly as one full
// conversion pass. Keep the early returns in lock-step with
// convertHistoryMessage: those rows never reach the planner attachment at its
// tail.
func (state *HistoryMessageConvertState) ConsumeHistoryPlannerState(m provider.Message, resolveUserContent func(string) string) {
	if m.DecisionReceipt != nil {
		return
	}
	if m.LocalOnly && len(m.AskRecords) > 0 {
		return
	}
	if m.LocalOnly {
		if _, isSteer := agent.SteerText(m.Content); isSteer {
			return
		}
	}
	if state.suppressCanonicalTurn {
		if !agent.IsUserAuthoredTurnMessage(m) {
			return
		}
		state.suppressCanonicalTurn = false
	}
	if m.Role != provider.RoleUser {
		return
	}
	if agent.IsHostGeneratedUserMessage(m) {
		return
	}
	key := session.MessageDisplayKey(agent.UserMessageText(m))
	if turns := state.plannerByUserHash[key]; len(turns) > 0 {
		state.suppressCanonicalTurn = plannerDisplaySuppressesCanonical(turns[0])
		state.plannerByUserHash[key] = turns[1:]
	}
}

// askRecordRow renders one ask transcript record (tl2498) as its notice row.
func askRecordRow(rec *provider.AskRecord, createdAt int64) tabcore.HistoryMessage {
	code := "ask_answer"
	if rec.Kind == "question" {
		code = "ask_question"
	}
	return tabcore.HistoryMessage{
		Role:      "notice",
		Code:      code,
		Level:     "info",
		Content:   provider.AskRecordText(rec),
		AskRecord: cloneAskRecord(rec),
		CreatedAt: createdAt,
	}
}

// cloneAskRecord deep-copies a persisted ask transcript row (tl2498) so the
// windowed slice callers can hand out rows without aliasing the session copy.
func cloneAskRecord(in *provider.AskRecord) *provider.AskRecord {
	if in == nil {
		return nil
	}
	out := *in
	if in.Questions != nil {
		out.Questions = make([]provider.AskRecordQuestion, len(in.Questions))
		copy(out.Questions, in.Questions)
		for i := range out.Questions {
			if in.Questions[i].Options != nil {
				out.Questions[i].Options = append([]provider.AskRecordOption(nil), in.Questions[i].Options...)
			}
		}
	}
	if in.Answers != nil {
		out.Answers = make([]provider.AskRecordAnswer, len(in.Answers))
		for i := range in.Answers {
			out.Answers[i] = provider.AskRecordAnswer{
				QuestionID: in.Answers[i].QuestionID,
				Selected:   append([]string(nil), in.Answers[i].Selected...),
			}
		}
	}
	return &out
}

func plannerDisplaySuppressesCanonical(turn session.PlannerDisplayTurn) bool {
	for _, message := range turn.Messages {
		if message.Role == "notice" && message.Code == event.NoticeCodeCancelledTurn {
			return true
		}
	}
	return false
}

func plannerTurnsByUserHash(turns []session.PlannerDisplayTurn) map[string][]session.PlannerDisplayTurn {
	out := map[string][]session.PlannerDisplayTurn{}
	for _, turn := range turns {
		if strings.TrimSpace(turn.UserHash) == "" || len(turn.Messages) == 0 {
			continue
		}
		out[turn.UserHash] = append(out[turn.UserHash], turn)
	}
	return out
}

// historyMessageRow builds the canonical transcript row for one provider
// message and reports whether the row is visible in the desktop transcript.
func historyMessageRow(m provider.Message, content string, checkpointTurn *int, replayedTodoArgs map[string]string, toolResults map[string]provider.Message) (tabcore.HistoryMessage, bool) {
	reasoning := ""
	if m.Role == provider.RoleAssistant || m.LocalOnly {
		reasoning = m.ReasoningContent
	}
	displayRole := string(m.Role)
	if m.LocalOnly {
		displayRole = "assistant"
	}
	// tl2256: durable message identity passthrough. One provider message maps
	// to exactly one canonical row here, so MessageID stays 1:1 (steer /
	// host-guidance faces return earlier and keep their notice routing).
	hm := tabcore.HistoryMessage{Role: displayRole, Content: content, MessageID: m.ID, CheckpointTurn: checkpointTurn, CreatedAt: m.CreatedAt, Reasoning: reasoning, WorkDurationMs: m.WorkDurationMs}
	if m.Role == provider.RoleAssistant && len(m.MemoryCitations) > 0 {
		hm.MemoryCitations = append([]provider.MemoryCitation(nil), m.MemoryCitations...)
	}
	if m.Role == provider.RoleUser && content != m.Content {
		replay := ReplayUserContent(m.Content)
		if agent.ContainsMemoryCompilerExecution(m.Content) {
			// Never expose the compiler contract itself. A safely unwrapped
			// slash invocation is useful display metadata, though: it lets the
			// frontend restore the selected skill/subagent in history and trash.
			if strings.HasPrefix(strings.TrimSpace(replay), "/") && replay != content {
				hm.SubmitText = replay
			}
		} else if replay != content {
			hm.SubmitText = replay
		}
	}
	hm.ServerSearch = ServerSearch(m.ServerSearch)
	if (m.Role == provider.RoleAssistant || m.LocalOnly) && len(m.ToolCalls) > 0 {
		hm.ToolCalls = make([]tabcore.HistoryToolCall, len(m.ToolCalls))
		for i, tc := range m.ToolCalls {
			args := tc.Arguments
			if tc.Name == "todo_write" {
				if replayed, ok := replayedTodoArgs[tc.ID]; ok {
					args = replayed
				}
			}
			hm.ToolCalls[i] = ToolCall(tc, args, toolResults[tc.ID])
		}
	}
	if m.Role == provider.RoleTool && !m.LocalOnly {
		hm.ToolCallID = m.ToolCallID
		hm.ToolName = m.Name
		hm.Content, hm.ToolResultArchived, hm.ToolResultError = ToolResultContent(m.Content, m.ToolCallID != "")
		hm.HeartbeatReceipt = m.HeartbeatReceipt.Confirmed(m.ToolCallID, m.Name, m.ToolRunState)
		hm.Execution = m.ToolExecution
	}
	hasVisibleLocalContent := strings.TrimSpace(hm.Content) != "" || strings.TrimSpace(hm.Reasoning) != "" || len(hm.ToolCalls) > 0 || (!m.LocalOnly && m.Role == provider.RoleTool)
	return hm, !m.LocalOnly || hasVisibleLocalContent
}
