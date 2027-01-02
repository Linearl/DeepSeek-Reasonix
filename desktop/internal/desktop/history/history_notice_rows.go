package history

// 迁移自根 history_host_guidance.go / history_steer.go / final_readiness_history.go
// + app_history.go interruptedTurnHistoryNotice（tl2071，行转换器族整批迁 dhist）。
// 行序语义 LocalOnly→hostGuidance→steer→row 保持原样（tl1347 判例在测，不许变）。

import (
	"fmt"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/i18n"
	"reasonix/internal/injectionvisibility"
	"reasonix/internal/provider"
)

// HostGuidanceRows renders a host-generated guidance message as a notice row — the same
// shape mid-turn steers use (↪ text).
//
// The user has to be able to see why the host interjected: readiness catch-up, the plan
// research gate, finalization nudges, goal redirects, incomplete-read continuations and
// loop corrections all change what the agent is asked to do next, and a transcript that
// silently skips them reads as the host interrupting for no reason (task 172).
//
// The row is a notice rather than a user bubble on purpose: guidance is not something the
// user said, and marking it as user-authored would corrupt turn attribution
// (IsUserAuthoredTurnMessage stays false for every host message).
//
// Internal protocol messages stay out of the transcript entirely — a compaction briefing
// is a machine contract, not conversation. tl2508: which classes hide is an SSOT decision
// (internal/injectionvisibility/rules.json); a broken rules layer fails open to visible.
func HostGuidanceRows(m provider.Message) ([]tabcore.HistoryMessage, bool) {
	if !agent.IsHostGeneratedUserMessage(m) {
		return nil, false
	}
	if injectionvisibility.Default().ActionForInjection(agent.InjectionTypeOf(m)) == injectionvisibility.ActionHidden {
		return nil, false
	}
	// 任务553: the background-job wake turn is labeled, not quoted. Its
	// model-facing body is an English instruction wrapped around a transient
	// summary block — quoting it would leak both; the marker row keeps the
	// auto turn visible and attributable (自动轮的视觉区分).
	if control.IsBackgroundJobWakeTurnContent(m.Content) {
		// tl2146 r2: 透传记录自带的墙钟锚（host 消息与 user 消息同一 run_loop
		// userCreatedAt 写入路径）。零值维持 0——wire omitempty 省略，前端降级
		// 不显示；前端已随件撤掉「重建时刻」兜底（tl2146 用户报障病根），这里
		// 只补有真实时刻的数据半边，持久化与投影零变化。
		return []tabcore.HistoryMessage{{Role: "notice", Content: "↪ " + control.BackgroundWakeTurnMarker, CreatedAt: m.CreatedAt}}, true
	}
	text := strings.TrimSpace(agent.StripTransientUserBlocks(m.Content))
	if text == "" {
		return nil, false
	}
	return []tabcore.HistoryMessage{{Role: "notice", Content: "↪ " + text, CreatedAt: m.CreatedAt}}, true
}

// SteerRows converts a mid-turn steer message into its replay notice row
// (ex root historySteerRows).
func SteerRows(m provider.Message, unapplied bool) ([]tabcore.HistoryMessage, bool) {
	text, isSteer := agent.SteerText(m.Content)
	if !isSteer {
		return nil, false
	}
	// tl2680: an expanded steer persists the model-side composition; the notice
	// face renders the pinned user-authored slash form so the badge extractor
	// sees the original tokens (模型侧展开、用户侧徽章).
	if display := strings.TrimSpace(m.SteerDisplay); display != "" {
		text = display
	} else {
		// tl2508: whether the Auto Guard body hides is an SSOT decision
		// (host_auto_guard, v1=hidden = old ReplaySteerText empty-body drop);
		// folded/visible classes flow into the notice face below.
		if agent.IsHostRecoveryGuidance(text) &&
			injectionvisibility.Default().ActionForInjection(injectionvisibility.IDHostAutoGuard) == injectionvisibility.ActionHidden {
			return nil, true
		}
		// tl1347: mid-turn steer bodies embed the controller's frozen reference
		// preamble ("Referenced context:" + <image>/<file>/<dir>/<resource> XML
		// blocks — the model-side representation of the user's @-references).
		// The user-turn replay path strips it (ReplayUserContent); the
		// steer path never did, so the raw XML leaked into replayed steer
		// bubbles. Same strip here; a reference-only steer then has no visible
		// body and is dropped by the empty guard below.
		if stripped := control.StripReferencedContextPrefix(text); stripped != text {
			text = strings.TrimSpace(stripped)
		}
		if text == "" {
			return nil, true
		}
	}
	if unapplied {
		return []tabcore.HistoryMessage{{
			Role:      "notice",
			Content:   agent.UnappliedSteerNotice(text),
			Code:      event.NoticeCodeUnappliedSteer,
			Level:     "warn",
			MessageID: m.ID,
			CreatedAt: m.CreatedAt,
		}}, true
	}
	// 任务998：steer 行带 CreatedAt（tl2146 r2 缺字段降级不显示）。
	// tl2256 R4：透传源消息 id 与明确 steer 类型——水合页与实时回执/事件按
	// 同一身份收敛；宿主引导不带此字段，不入 steer 身份类。
	return []tabcore.HistoryMessage{{Role: "notice", Content: "↪ " + text, Code: "steer", MessageID: m.ID, CreatedAt: m.CreatedAt}}, true
}

// LocalOnlyRows converts a LocalOnly message into its notice rows
// (ex root historyLocalOnlyRows).
func LocalOnlyRows(m provider.Message) ([]tabcore.HistoryMessage, bool) {
	if !m.LocalOnly {
		return nil, false
	}
	// 任务1047: a LocalOnly recovery-replay message (recordInterruptedDisplay /
	// reasoning replay) carries the interrupted turn's ToolCalls so the
	// transcript keeps showing the tool blocks that ran before the
	// interruption. Every branch below historically returned early, so those
	// calls were silently swallowed — long sessions rendered "N consecutive
	// thinking rounds with no tool execution". The canonical assistant row
	// holding the calls now rides ahead of whatever local-only notice this
	// message also represents.
	rows := historyLocalOnlyToolCallRows(m)
	// ReadPause renders through the frontend's upsertReadPause and only
	// accepts exactly one history row — a leading tool-calls row would make
	// the pause read as the wrong row and drop it. A paused read cannot have
	// executed display calls, so the calls stay swallowed there (status quo).
	if m.ReadPause != nil {
		// tl2146 r2: 各 LocalOnly notice 行透传 m.CreatedAt——恢复记录多数为
		// 本地构造（CreatedAt 零值→omitempty→前端降级不显示），有值的行
		// （持久化恢复链）显示真实时刻。零持久化影响。
		if len(rows) > 0 {
			return append(rows, tabcore.HistoryMessage{Role: "notice", Code: event.TurnOutcomeIncompleteRead, Level: "info", ReadPause: m.ReadPause, CreatedAt: m.CreatedAt}), true
		}
		return []tabcore.HistoryMessage{{Role: "notice", Code: event.TurnOutcomeIncompleteRead, Level: "info", ReadPause: m.ReadPause, CreatedAt: m.CreatedAt}}, true
	}
	if m.ReadCompletion != nil {
		return append(rows, tabcore.HistoryMessage{Role: "notice", Code: "read_completion", Level: "info", Content: "Partial read coverage was accepted for this turn.", Detail: formatReadCompletionDetail(m.ReadCompletion), ReadCompletion: m.ReadCompletion, CreatedAt: m.CreatedAt}), true
	}
	if len(m.ProtocolRecovery) > 0 {
		if r, ok := provider.DecodeProtocolRecovery(m.ProtocolRecovery); ok && r.State == "pending" {
			return append(rows, tabcore.HistoryMessage{Role: "notice", Code: "protocol_recovery", Level: "info", Pending: true, ProtocolRecovery: &provider.ProtocolRecoveryAction{ID: r.ID}, CreatedAt: m.CreatedAt}), true
		}
		return rows, len(rows) > 0
	}
	if recovery := m.FinalReadinessRecovery; recovery != nil && recovery.Pending {
		return append(rows, tabcore.HistoryMessage{
			Role: "notice", Code: event.NoticeCodeFinalReadiness, Level: "info", Pending: true,
			Content: "Task is not complete; continue the remaining work or checks.",
			Readiness: &event.FinalReadiness{
				Attempts: 1,
				Missing:  append([]string(nil), recovery.Missing...),
			},
			CreatedAt: m.CreatedAt,
		}), true
	}
	if steerRows, handled := SteerRows(m, true); handled {
		return append(rows, steerRows...), true
	}
	return rows, len(rows) > 0
}

// historyLocalOnlyToolCallRows converts the display tool calls a LocalOnly
// recovery message carries into the canonical assistant-plus-calls row the
// frontend's item conversion already understands (任务1047). A message with
// no calls contributes nothing; the caller still decides whether its
// surrounding local-only notice is handled on its own.
func historyLocalOnlyToolCallRows(m provider.Message) []tabcore.HistoryMessage {
	if m.Role == provider.RoleAssistant || m.Role == provider.RoleTool {
		// The assistant/tool branches of the normal conversion already render
		// these calls; only foreign-role LocalOnly carriers need the bridge.
		return nil
	}
	converted, visible := historyMessageRow(provider.Message{
		Role:             provider.RoleAssistant,
		ToolCalls:        m.ToolCalls,
		ReasoningContent: m.ReasoningContent,
	}, "", nil, nil, nil)
	if !visible || len(converted.ToolCalls) == 0 {
		return nil
	}
	return []tabcore.HistoryMessage{converted}
}

func formatReadCompletionDetail(r *provider.ReadCompletion) string {
	if r == nil {
		return ""
	}
	parts := make([]string, 0, len(r.Reads))
	for _, read := range r.Reads {
		parts = append(parts, fmt.Sprintf("%s · %s · covered=%v", read.Path, read.Verdict, read.Covered))
	}
	return strings.Join(parts, "\n")
}

// InterruptedTurnNotice builds the interrupted-turn notice row
// (ex root interruptedTurnHistoryNotice). createdAt is the carrier message's
// wall-clock anchor (tl2146 r2): persisted recovery records carry the real
// turn time; zero degrades to "no time row" on the frontend (omitempty),
// never a rebuilt-now stamp.
func InterruptedTurnNotice(recovery *provider.InterruptedTurnRecovery, createdAt int64) tabcore.HistoryMessage {
	if recovery != nil && recovery.TerminalStatus == "failed" {
		diagnostic := recovery.FailureDiagnostic
		message := "The provider request failed. Check the connection settings and try again."
		detail := provider.FailureDiagnosticDetail(diagnostic)
		// Task 340 (upstream #10778): the summary carries the real provider
		// error (status line + scrubbed response-body snippet); without it a
		// reload names only the status class and drops the actual cause.
		if recovery.FailureSummary != "" {
			if detail != "" {
				detail += "\n"
			}
			detail += recovery.FailureSummary
		}
		if diagnostic != nil {
			if statusMessage := i18n.M.ProviderStatusMessage(diagnostic.Status); statusMessage != "" {
				message = statusMessage
			} else if diagnostic.Status > 0 {
				message = fmt.Sprintf("Provider request failed (HTTP %d).", diagnostic.Status)
			}
			label := provider.ProviderDisplayLabel(diagnostic.ProviderID, diagnostic.ProviderDisplayName, diagnostic.Protocol)
			if label != "" {
				message = label + ": " + message
			}
		}
		return tabcore.HistoryMessage{Role: "notice", Level: "warn", Code: event.NoticeCodeProviderRequestFailed, Content: message, Detail: detail, Diagnostic: diagnostic, CreatedAt: createdAt}
	}
	return tabcore.HistoryMessage{
		Role: "notice", Level: "info", Code: event.NoticeCodeCancelledTurn,
		Content:   "This turn was interrupted. Partial output is kept for reference; only completed tool pairs and a bounded recovery summary enter the next model turn. Inspect the workspace before continuing or reverting changes.",
		CreatedAt: createdAt,
	}
}
