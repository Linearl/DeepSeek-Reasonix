package agent

import (
	"encoding/json"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/taskcontract"
	"reasonix/internal/tool"
)

// recordToolReceipts files the turn-scoped evidence for one executed call:
// always the model-visible call for audit, plus the real target's attributes
// for mutation/read classification when a proxy resolved elsewhere.
func (a *Agent) finalizeObservedToolReceipts(plan *toolCallPlan, result string, execution *tool.ShellExecution, err error) evidence.Receipt {
	a.observeAfterMutation(plan)
	plan.mutationAfterDone = true
	return a.recordToolReceipts(plan, result, execution, err)
}

// emitTodoResultPreview flips the todo_write card to done the moment the call
// executes without publishing a second terminal result. Batch ToolResult
// events still wait for the whole provider batch and remain the only terminal
// events observed by append-only sinks.
func (a *Agent) emitTodoResultPreview(call provider.ToolCall, output string) {
	if a == nil || a.svc.sink == nil {
		return
	}
	a.svc.sink.Emit(event.Event{
		Kind: event.ToolResultPreview,
		Tool: event.Tool{ID: call.ID, Name: call.Name, Args: call.Arguments, ReadOnly: true, Output: output},
	})
}

func (a *Agent) recordToolReceipts(plan *toolCallPlan, result string, execution *tool.ShellExecution, err error) evidence.Receipt {
	if a.task.ledger == nil {
		return evidence.Receipt{}
	}
	call := plan.call
	args := json.RawMessage(call.Arguments)
	// The session floor in force at write time is a fact of the write: it
	// rides the receipt so the per-turn contract replay re-derives the same
	// floor obligations even after the floor changes.
	floorStamp := a.turn.constraints.PolicyFloor.String()
	if floorStamp == taskcontract.PolicyFloorNone.String() {
		floorStamp = ""
	}
	// Every receipt carries the operation it belongs to, so a later citation
	// resolves an ID the host issued instead of a command string the model
	// retyped, and a repeated failure is attributable to one intended change.
	operationID := plan.operationID()
	switch {
	case call.Name == "complete_step":
		rec := evidence.ReceiptFromToolCall(call.Name, args, err == nil, plan.readOnly)
		a.stampReceiptDeliveryScope(&rec)
		rec.PolicyFloor = floorStamp
		rec.OperationID = operationID
		rec = a.task.ledger.Record(rec)
		a.commitToolReceipt(rec)
		if err == nil {
			a.advanceCanonicalTodo(rec.Step)
		}
		return rec
	case plan.evidenceName != call.Name:
		proxy := evidence.ReceiptFromToolCall(call.Name, args, err == nil, true)
		proxy.ToolCallID = call.ID
		a.task.ledger.Record(proxy)
		rec := evidence.ReceiptFromToolCall(plan.evidenceName, plan.evidenceArgs, err == nil, plan.readOnly)
		rec.ToolCallID = call.ID
		rec.Mutation = plan.effects.ContentMutation
		a.stampReceiptDeliveryScope(&rec)
		rec.PolicyFloor = floorStamp
		decorateExecutionReceipt(&rec, result, execution)
		rec.OperationID = operationID
		rec = a.task.ledger.Record(rec)
		a.commitToolReceipt(rec)
		a.recordOperationOutcome(plan, rec, err)
		return rec
	default:
		rec := evidence.ReceiptFromToolCall(call.Name, args, err == nil, plan.tool.ReadOnly())
		// A named-path write that reached the disk stays a write when tool.after
		// reports it failed: the extension rules on content, not on what landed.
		// Task 906 (upstream #12528/PR12614): ranClean is the tool's own Execute
		// outcome, recorded before the extension rewrote the result.
		if rec.Write && plan.ranClean {
			rec.Success = true
		}
		rec.ToolCallID = call.ID
		rec.Mutation = plan.effects.ContentMutation
		a.stampReceiptDeliveryScope(&rec)
		rec.PolicyFloor = floorStamp
		decorateExecutionReceipt(&rec, result, execution)
		rec.OperationID = operationID
		// tl2075 (修法甲, write-side baseline unification): an ops-form
		// todo_write was validated by the tool against todoBaseline(ctx) — the
		// turn ledger's latest list when this turn has one, else the canonical
		// session state. Ledger.Record replays ops against
		// latestTodoBaseline(receipts) ONLY, and a fresh turn's ledger is empty
		// by design (per-turn reset, no re-seeding), so a post-compaction
		// recovery write — the turn's FIRST todo_write, in ops form — acked
		// successfully, then failed to expand at receipt time and landed as an
		// empty list. That empty receipt cleared the canonical state and its
		// synthetic event sealed the frontend dock (the tl2075 fold).
		// Pre-expand against the same baseline Execute used, before recording;
		// Record keeps its same-turn fast path (ExpandTodoOpsReceipt skips a
		// receipt that already carries the full list).
		if call.Name == "todo_write" && len(rec.Todos) == 0 && todoWriteArgsUseOps(args) {
			rec = evidence.ExpandTodoOpsReceipt(rec, a.todoWriteReceiptBaseline())
		}
		rec = a.task.ledger.Record(rec)
		a.commitToolReceipt(rec)
		a.recordOperationOutcome(plan, rec, err)
		if err == nil && call.Name == "todo_write" {
			// tl2075 guardrail: an ops-form write whose receipt STILL carries no
			// list after both expansions must not touch the canonical state or
			// the live panel. setTodoState([]) would clear the cross-turn list,
			// and the tl1682 synthetic event would carry an explicit
			// {"todos":[]} — which the frontend reads as an authoritative clear
			// and seals the dock. The honest face here is "no recorded list",
			// never an invented one; the miss is already WARNed in
			// ExpandTodoOpsReceipt (修法丙). An explicit full-list {"todos":[]}
			// clear keeps its existing face: it does not take the ops branch.
			opsForm := todoWriteArgsUseOps(args)
			if !opsForm || len(rec.Todos) > 0 {
				a.captureTodoCancelBaseline()
				a.setTodoState(rec.Todos)
			}
			if len(rec.Todos) > 0 {
				a.turn.deliveryCriteriaEstablished = true
			}
			a.emitTodoResultPreview(call, result)
			// tl1682: an ops-based write never carries the resulting full list in
			// its raw args ({"ops":[...]}) — the frontend panel parses only the
			// {"todos":[...]} shape, so without a synthetic full-list event the
			// live projection resolves empty and the dock panel collapses the
			// whole list (kernel canonical included) into the sealed
			// "previous turn" fold. advanceCanonicalTodo already emits the same
			// synthetic pair for host-advanced completions; an expanded ops write
			// is the same "the host owns the full state transition" family.
			// tl2075: gated on the expansion having actually produced the list —
			// a degenerate ops receipt must not emit an authoritative empty one.
			if opsForm && len(rec.Todos) > 0 {
				a.emitTodoState(rec.Todos, 0)
			}
		}
		return rec
	}
}

// todoWriteArgsUseOps reports whether a todo_write call's raw args carry an
// incremental ops payload without a todos array — the shape the frontend panel
// cannot expand on its own (the expansion needs the host baseline). A parse
// failure or a full-list write (including an explicit {"todos":[]} clear)
// returns false: those keep their existing event faces.
func todoWriteArgsUseOps(args json.RawMessage) bool {
	var p struct {
		Todos *[]json.RawMessage `json:"todos"`
		Ops   []json.RawMessage  `json:"ops"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return false
	}
	return p.Todos == nil && len(p.Ops) > 0
}
