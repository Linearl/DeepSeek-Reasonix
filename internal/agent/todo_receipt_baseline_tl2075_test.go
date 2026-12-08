package agent

// tl2075：todos 折叠复发根治（修法甲 写侧基线统一 + 配套护栏）。根因是
// 「当前列表基线」的双真相源分叉：写侧校验用 ctx 基线（ledger 优先 →
// canonical 兜底），回执落账用 ledger 基线（每回合清零且无播种）——压缩后
// 恢复姿势的「回合首条 ops 写」校验成功但回执重放失败，静默落成空 Todos
// 回执，setTodoState(空) 清掉 canonical、tl1682 合成事件把显式空表发给前
// 端 → 面板 sealed「上一回合列表」。以下用例按调研报告 §破坏即红用例设计
// 钉死四条验收（去护栏/去兜底该组用例必红）：
//
// ① T1 主用例：回合首条 ops 写，回执/canonical/合成事件三面全保真；
// ② 展开失败（状态在脚下移动的残余形态）不清 canonical、不发合成空表；
// ③ 对偶保护：显式全量 {"todos":[]} 清空不受护栏影响；
// ④ 单真相源对账：回执面（live canonical）= 转写面（rebuildTodoState）。

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
)

// seedSevenStepPlan builds the cross-turn canonical list a post-compaction
// session would carry: a seeded plan with stable ids, two steps already
// completed (the shape the folding regression kept destroying).
func seedSevenStepPlan() []evidence.TodoItem {
	statuses := []string{"completed", "completed", "in_progress", "pending", "pending", "pending", "pending"}
	items := make([]evidence.TodoItem, 0, len(statuses))
	for i, st := range statuses {
		items = append(items, evidence.TodoItem{
			Content: "tl2075 plan step",
			Status:  st,
			Level:   0,
			StepID:  fmt.Sprintf("plan_step_%02d", i+1),
			PlanID:  "plan-tl2075",
		})
	}
	return items
}

// tl2075PlanStepID renders the zero-padded step id ("plan_step_03").
func tl2075PlanStepID(n int) string {
	return fmt.Sprintf("plan_step_%02d", n)
}

func todoWritePlan(id, args string) *toolCallPlan {
	return &toolCallPlan{
		call:         provider.ToolCall{ID: id, Name: "todo_write", Arguments: args},
		tool:         fakeTool{name: "todo_write", readOnly: true},
		evidenceName: "todo_write",
		evidenceArgs: json.RawMessage(args),
	}
}

func syntheticTodoEvents(sink *ebmSink) []event.Event {
	var out []event.Event
	for _, e := range sink.notices {
		if e.Kind == event.ToolDispatch && e.Tool.Name == "todo_write" && strings.HasPrefix(e.Tool.ID, "host-advance-") {
			out = append(out, e)
		}
	}
	return out
}

func countTodosInArgs(args string) int {
	var p struct {
		Todos []evidence.TodoItem `json:"todos"`
	}
	if json.Unmarshal([]byte(args), &p) != nil {
		return -1
	}
	return len(p.Todos)
}

// 验收①（T1 主用例）：新回合首条 todo_write 为 ops 形态（压缩后恢复姿势），
// ledger 尚无任何回执。回执必须携带完整 7 项、目标步已翻转；canonical 保持
// 7 项更新版；tl1682 合成事件携带全量 7 项而非显式空表。基线上三处全部退
// 化（回执空 → canonical 清空 → 合成 {"todos":[]}），该用例必红。
func TestOpsWriteFirstOfTurnKeepsCanonicalList(t *testing.T) {
	sink := &ebmSink{}
	a := &Agent{svc: agentServices{sink: sink}, task: taskRuntime{ledger: evidence.NewLedger()}}
	a.SeedTodoState(seedSevenStepPlan())

	ops := `{"plan_id":"plan-tl2075","ops":[{"op":"replace","step_id":"plan_step_03","item":{"content":"tl2075 plan step","status":"completed"}}]}`
	rec := a.recordToolReceipts(todoWritePlan("c1", ops), "Todos updated: 7 total", nil, nil)

	if len(rec.Todos) != 7 {
		t.Fatalf("ops receipt todos = %d items, want the full 7-item list the tool acked (the T1 empty-receipt degradation)", len(rec.Todos))
	}
	if rec.Todos[2].StepID != tl2075PlanStepID(3) || rec.Todos[2].Status != "completed" {
		t.Fatalf("targeted step not flipped in the receipt: %+v", rec.Todos[2])
	}
	if rec.Todos[0].Status != "completed" || rec.Todos[6].Status != "pending" {
		t.Fatalf("receipt list drifted from the baseline shape: %+v", rec.Todos)
	}

	canonical := a.CanonicalTodoState()
	if len(canonical) != 7 {
		t.Fatalf("canonical list = %d items, want 7 — the ops receipt must not clear the cross-turn list", len(canonical))
	}
	if canonical[2].Status != "completed" {
		t.Fatalf("canonical targeted step = %+v, want completed", canonical[2])
	}

	events := syntheticTodoEvents(sink)
	if len(events) != 1 {
		t.Fatalf("synthetic todo events = %d, want exactly the tl1682 full-list pair", len(events))
	}
	if got := countTodosInArgs(events[0].Tool.Args); got != 7 {
		t.Fatalf("synthetic event todos = %d, want 7 — an explicit empty list seals the frontend dock: %s", got, events[0].Tool.Args)
	}
}

// 验收②（展开失败不清 canonical）：ops 指向基线里不存在的 step（「状态在
// 脚下移动」的残余退化形态，修法甲后唯一可达的退化路径）。护栏必须拦截：
// 不 setTodoState(空)、不发 tl1682 合成事件——空表会被前端判为显式清空。
// 基线上该形态静默清空 canonical 并发合成空表，该用例必红。
func TestDegenerateOpsWriteDoesNotClearCanonicalOrPanel(t *testing.T) {
	sink := &ebmSink{}
	a := &Agent{svc: agentServices{sink: sink}, task: taskRuntime{ledger: evidence.NewLedger()}}
	seed := seedSevenStepPlan()
	a.SeedTodoState(seed)

	ops := `{"ops":[{"op":"replace","step_id":"plan_step_99","item":{"content":"ghost step","status":"completed"}}]}`
	rec := a.recordToolReceipts(todoWritePlan("c1", ops), "Todos updated: 7 total", nil, nil)

	if len(rec.Todos) != 0 {
		t.Fatalf("an unappliable ops receipt must not invent a list: %+v", rec.Todos)
	}
	canonical := a.CanonicalTodoState()
	if len(canonical) != len(seed) {
		t.Fatalf("degenerate ops write cleared or replaced the canonical list: %+v", canonical)
	}
	if canonical[2].Status != "in_progress" {
		t.Fatalf("degenerate ops write mutated the canonical list: %+v", canonical[2])
	}
	if events := syntheticTodoEvents(sink); len(events) != 0 {
		t.Fatalf("degenerate ops write emitted a synthetic todo event (an empty one reads as an explicit clear): %+v", events)
	}
	if a.turn.deliveryCriteriaEstablished {
		t.Fatalf("a degenerate receipt must not establish delivery criteria")
	}
}

// 验收③（对偶保护）：显式全量 {"todos":[]} 清空不走 ops 分支，必须保持
// 既有清空语义——护栏不得把真实的显式清空一并拦掉。
func TestExplicitFullListClearStillClearsCanonical(t *testing.T) {
	sink := &ebmSink{}
	a := &Agent{svc: agentServices{sink: sink}, task: taskRuntime{ledger: evidence.NewLedger()}}
	a.SeedTodoState(seedSevenStepPlan())

	rec := a.recordToolReceipts(todoWritePlan("c1", `{"todos":[]}`), "Todos updated: 0 total", nil, nil)
	if len(rec.Todos) != 0 {
		t.Fatalf("explicit clear receipt changed: %+v", rec.Todos)
	}
	if got := a.CanonicalTodoState(); len(got) != 0 {
		t.Fatalf("explicit full-list clear must keep clearing the canonical state, got %+v", got)
	}
	if events := syntheticTodoEvents(sink); len(events) != 0 {
		t.Fatalf("an explicit clear rides its own raw args; it must not synthesize a full-list event: %+v", events)
	}
}

// 验收④（单真相源对账）：ops 写后，live 回执面（recordToolReceipts 落下的
// canonical）与转写面（rebuildTodoState 从「上一回合全量写 + 本回合 ops 写」
// 重放）语义一致——回执面=转写面，重启/回滚不产生第二个真相。
func TestOpsReceiptFaceMatchesTranscriptRebuildFace(t *testing.T) {
	a := &Agent{svc: agentServices{sink: &ebmSink{}}, task: taskRuntime{ledger: evidence.NewLedger()}}
	seed := seedSevenStepPlan()
	a.SeedTodoState(seed)

	ops := `{"plan_id":"plan-tl2075","ops":[{"op":"replace","step_id":"plan_step_03","item":{"content":"tl2075 plan step","status":"completed"}}]}`
	if rec := a.recordToolReceipts(todoWritePlan("c1", ops), "Todos updated: 7 total", nil, nil); len(rec.Todos) != 7 {
		t.Fatalf("precondition: ops receipt must expand to the full list, got %+v", rec.Todos)
	}
	live := a.CanonicalTodoState()

	full, err := json.Marshal(map[string]any{"plan_id": "plan-tl2075", "todos": seed})
	if err != nil {
		t.Fatalf("marshal full write: %v", err)
	}
	msgs := []provider.Message{
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "t0", Name: "todo_write", Arguments: string(full)}}},
		{Role: provider.RoleTool, ToolCallID: "t0", Content: "Todos updated: 7 total"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "c1", Name: "todo_write", Arguments: ops}}},
		{Role: provider.RoleTool, ToolCallID: "c1", Content: "Todos updated: 7 total"},
	}
	a.rebuildTodoState(msgs)
	rebuilt := a.CanonicalTodoState()

	if len(rebuilt) != len(live) {
		t.Fatalf("rebuild face = %d items, live receipt face = %d items — the two truth sources diverged", len(rebuilt), len(live))
	}
	for i := range rebuilt {
		if !reflect.DeepEqual(rebuilt[i], live[i]) {
			t.Fatalf("item %d diverged: rebuilt=%+v live=%+v", i, rebuilt[i], live[i])
		}
	}
}
