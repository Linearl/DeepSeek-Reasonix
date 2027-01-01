package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func (a *Agent) emitBatchToolResult(c provider.ToolCall, o toolOutcome, duration, started int64, parallel bool, batchStart time.Time) error {
	t, _, ambiguous := a.svc.tools.ResolveCall(c.Name)
	ok := t != nil && len(ambiguous) == 0
	readOnly := ok && t.ReadOnly()
	if c.ResolvedReadOnly != nil {
		readOnly = *c.ResolvedReadOnly
	}
	tr := event.Tool{
		RunState:     outcomeRunState(o),
		ID:           c.ID,
		Name:         c.Name,
		Args:         c.Arguments,
		ResolvedName: c.ResolvedName,
		CapabilityID: c.CapabilityID,
		Output:       o.output,
		Err:          o.errMsg,
		ReadOnly:     readOnly,
		Truncated:    o.truncated,
		DurationMs:   duration,
		Execution:    toEventShellExecution(o.execution, duration),
	}
	tr.HeartbeatReceipt = o.heartbeatReceipt.Confirmed(c.ID, c.Name, tr.RunState)
	applySafetyMeta(&tr, c.Name)
	if o.diagnostic != nil {
		tr.Diagnostic, _ = json.Marshal(o.diagnostic)
	}
	if o.subagentOutcome != nil {
		tr.SubagentRef = o.subagentOutcome.Ref
		tr.SubagentStatus = string(o.subagentOutcome.Status)
		tr.SubagentErrorCode = o.subagentOutcome.ErrorCode
		tr.SubagentRetryable = o.subagentOutcome.Retryable
	} else if isSubagentToolCall(c) {
		if outcome, ok := ParseSubagentOutcome(o.output); ok {
			tr.SubagentRef = outcome.Ref
			tr.SubagentStatus = string(outcome.Status)
			tr.SubagentErrorCode = outcome.ErrorCode
			tr.SubagentRetryable = outcome.Retryable
		}
	}
	if started > 0 {
		tr.StartedAt = started
		tr.EndedAt = started + duration
		if mutation := o.workspaceMutation; mutation != nil {
			tr.WorkspaceMutation = true
			tr.WorkspacePaths = append([]string(nil), mutation.Paths...)
			tr.WorkspaceAllPaths = mutation.AllPaths
		}
	}
	if err := event.EmitChecked(a.svc.sink, event.Event{Kind: event.ToolResult, Tool: tr}); err != nil {
		return err
	}
	if o.truncated && o.truncMsg != "" {
		a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: o.truncMsg})
	}
	a.recordToolExecutionAudit(readOnly, parallel, started, duration, batchStart, o)
	return nil
}

func isSubagentToolName(name string) bool {
	switch name {
	// tl2623: agent joins the delegation audit set — same subagent-spawning
	// class as the task pair it routes to.
	case "agent", "task", "read_only_task", "run_skill", "read_only_skill", "explore", "research", "review", "security_review", "security-review", "parallel_tasks", "fleet":
		return true
	default:
		return false
	}
}

func isSubagentToolCall(call provider.ToolCall) bool {
	return isSubagentToolName(call.Name) || strings.HasPrefix(strings.TrimSpace(call.CapabilityID), "skill:")
}

func (a *Agent) recordToolExecutionAudit(readOnly, parallel bool, startedAt, durationMs int64, batchStart time.Time, o toolOutcome) {
	if a == nil || a.capabilityAudit == nil || startedAt <= 0 {
		return
	}
	queueMs := max(startedAt-batchStart.UnixMilli(), 0)
	rawBytes := len(o.output)
	if o.rawOutput != "" {
		rawBytes = len(o.rawOutput)
	}
	a.capabilityAudit.RecordToolExecution(readOnly, parallel, queueMs, durationMs, rawBytes, len(o.output))
}

func (a *Agent) storeBatchToolResult(ctx context.Context, call provider.ToolCall, o toolOutcome) {
	if o.executed && o.errMsg == "" && !o.blocked {
		a.retireWrittenSource(o.evidenceSource)
		// Task 603: the read-back window rides a completed write only — the
		// tool files it after its write succeeded, and the agent records it
		// here as fresh read evidence for the file's new content version.
		// Recorded after the write receipt, its ledger sequence lands past the
		// write, and past this batch's frozen boundary: the model can cite it
		// from the next provider round on, never inside the batch that
		// produced it.
		//
		// tl2250: a bash backfill additionally requires that the model actually
		// saw the whole stdout — when the result was truncated on its way to
		// the history, the "read" proves nothing and files nothing.
		if obs := o.readBackObs; obs != nil && obs.Path != "" && a.task.ledger != nil && !(call.Name == "bash" && o.truncated) {
			start, hashes, has := obs.EvidenceWindow()
			if has {
				window := tool.ReadWindow{StartLine: start, Lines: make([]string, len(hashes))}
				a.recordModelTextObservation(tool.ModelTextObservation{
					Path:       obs.Path,
					StartLine:  start,
					LineHashes: hashes,
					Version:    tool.WindowDigest(obs.Path, window),
					Snapshot:   obs.Snapshot,
					WindowOnly: obs.WindowOnly,
				}, call.ID)
			}
		}
	}
	state := outcomeRunState(o)
	// 任务1029③: 源头侧大小上限——tool 结果写入历史时按该工具的分层预算
	// （tl1561：关键 100K/常规 40K/流式 8K，toolOutputBudgetBytes）封顶（与
	// 任务1010 单图 8KiB 估算封顶同族的安全侧口径，复用既有的
	// truncateToolOutputFor 工具感知策略）。低于上限的字节级原样直通；超限
	// 结果保留工具感知的头部预览，完整原件进 RawContent 供本地翻页。这是
	// duplicate/recovery 路径既有先例的推广：不设源头闸，一次 587K 字符的
	// 巨 tool 结果（1029 取证样本）就足以把会话顶过物理窗口。
	// tl1561: this layer's own truncation (receipt/self-heal appends can push an
	// already-bounded body back over the cap, and the unbounded passthrough path
	// lands here) archives the original so the marker keeps a readable path. The
	// execute layer already archives when it truncates, and its bounded output
	// stays under the cap here, so double-archiving is not introduced. The cap
	// follows the tool's tier so a critical-tier tool is never second-trimmed at
	// 40K after surviving its 100K budget.
	var archivePath string
	tierBudget := toolOutputBudgetBytes(call.Name)
	if len(o.output) > tierBudget {
		src := o.output
		if o.rawOutput != "" {
			src = o.rawOutput
		}
		archivePath = a.archiveTruncatedToolOutput(call.Name, call.ID, src)
	}
	visible, truncNotice := truncateToolOutputArchived(o.output, call.Name, call.ID, archivePath)
	if truncNotice != "" {
		slog.Warn("agent: oversized tool result capped at history write (任务1029③)",
			"tool", call.Name, "bytes", len(o.output), "cap", tierBudget)
		a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: truncNotice})
	}
	msg := provider.Message{Role: provider.RoleTool, Content: visible, Images: o.images, VisionSummary: o.visionSummary, ToolCallID: call.ID, Name: call.Name, ToolRunState: state, ToolExecution: toProviderToolExecution(o.execution)}
	msg.HeartbeatReceipt = o.heartbeatReceipt.Confirmed(call.ID, call.Name, state)
	// 执行层未留原件时（不走 boundProviderVisibleResult 的直通路径），封顶在
	// 历史里截掉的部分以 RawContent 本地留存——provider 边界会剥掉它，只有
	// 本地翻页（session:tool_result）读得到。
	if truncNotice != "" && o.rawOutput == "" {
		msg.RawContent = o.output
	}
	if o.diagnostic != nil {
		msg.ToolDiagnostic, _ = json.Marshal(o.diagnostic)
		if o.diagnostic.Code == tool.WriteTargetAbsent && a.task.ledger != nil {
			a.task.ledger.RecordTextObservation(evidence.TextObservation{Path: o.diagnostic.Path, Absent: true})
		}
	}
	if o.rawOutput != "" && o.rawOutput != o.output {
		msg.RawContent = o.rawOutput
	}
	if env, ok := a.finalizedReadEnvelope(ctx, call, o); ok {
		if env.HasMore {
			msg.ToolDiagnostic, _ = json.Marshal(tool.OperationDiagnostic{Code: tool.ReadPartial, Path: env.Source.CanonicalPath, OperationID: call.ID, ActualSnapshot: env.Source.Snapshot, RequiredRanges: env.DeliveredRanges, Recovery: "continue with the next window only if the task requires more coverage"})
		}
		if raw, err := json.Marshal(env); err == nil {
			msg.ReadResult = raw
		}
		a.observeReadShadow(env, o.readActiveMillis)
		a.rememberReadDelivery(call.ID, o.output, env)
		args, _ := parseReadFileArgs([]byte(call.Arguments))
		// Rollback may retain the rest for optional recovery, but ordinary
		// partial windows still provide exact evidence for visible local edits.
		if a.readPipelineActive() || (o.rawOutput != "" && !args.fullRead()) {
			if observer, ok := tReadObserver(a, call); ok {
				if observed, ok := observer.ObserveModelText(json.RawMessage(call.Arguments), o.output); ok {
					if len(env.DeliveredRanges) == 0 {
						observed.LineHashes = nil
					} else {
						count := env.DeliveredRanges[0].Lines()
						observed.LineHashes = observed.LineHashes[:min(count, len(observed.LineHashes))]
					}
					observed.Snapshot = env.Source.Snapshot
					a.recordModelTextObservation(observed, call.ID)
				}
			}
		}
	} else if a.readPipelineActive() && (o.errMsg != "" || o.blocked) {
		a.observeFailedRead(call, o)
	}
	// tl1669: the tool result is a canonical write → it queues behind an
	// in-flight compaction instead of burning the pass's commit CAS. The tool
	// goroutine parks here; the turn resumes once the pass settles (US1).
	a.appendTurnMessage(ctx, msg)
}

// Guard interventions revise only results that have not yet reached a model.
func (a *Agent) storeBatchGuardResults(ctx context.Context, calls []provider.ToolCall, results []string) {
	// tl1669: the guard rewrite mutates tool results IN PLACE and bumps the
	// transcript version — it is a canonical write and queues behind an
	// in-flight compaction exactly like the tool results it rewrites.
	a.awaitCompactionSettle(ctx)
	a.sess.conversation.updateBatchGuardResults(calls, results)
}
