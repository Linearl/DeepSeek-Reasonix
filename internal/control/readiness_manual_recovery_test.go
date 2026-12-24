package control

import (
	"context"
	"errors"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func manualReadinessController(t *testing.T, turns [][]provider.Chunk) (*Controller, *scriptedTurns) {
	t.Helper()
	reg := tool.NewRegistry()
	reg.Add(minimalFakeTool{name: "write_file"})
	reg.Add(minimalFakeTool{name: "read_file", readOnly: true})
	if todoWrite, ok := tool.LookupBuiltin("todo_write"); ok {
		reg.Add(todoWrite)
	}
	prov := &scriptedTurns{turns: turns}
	executor := agent.New(prov, reg, agent.NewSession("stable-system-prefix"), agent.Options{}, event.Discard)
	c := New(Options{Runner: executor, Executor: executor, Sink: event.Discard})
	t.Cleanup(c.Close)
	return c, prov
}

func syntheticUserTurnCount(messages []provider.Message) int {
	count := 0
	for _, message := range messages {
		if message.Role == provider.RoleUser && IsSyntheticUserMessage(message.Content) {
			count++
		}
	}
	return count
}

func TestStandardStopsAfterOneVisibleTurn(t *testing.T) {
	c, prov := manualReadinessController(t, [][]provider.Chunk{
		textTurn("已完成学习说明。下一步可以由你决定。"),
		textTurn("不应被隐藏续跑消费"),
	})
	if err := c.SetQualityFloor(QualityFloorStandard); err != nil {
		t.Fatalf("SetQualityFloor: %v", err)
	}

	if err := newTurnOrchestrator(c).runGoalLoopWithRawDisplay(context.Background(), "学习并解释当前内容", "学习并解释当前内容", ""); err != nil {
		t.Fatalf("standard turn returned %v", err)
	}
	if prov.call != 1 {
		t.Fatalf("provider calls = %d, want one visible turn", prov.call)
	}
	if got := syntheticUserTurnCount(c.executor.Session().Snapshot()); got != 0 {
		t.Fatalf("synthetic user turns = %d, want zero", got)
	}
}

// tl2462 常开收口换代（原 TestStandardStartLeftoverTodoContinuesViaStopReview，
// tl1460 语义更新版本）：Standard 流续跑恒开后审查层对普通会话永久让位
// （runStopReviewContinuations 恒 nil，两引擎绝不交错）——剩余 todo 的轮末
// 有界续跑改由 StandardFlow 引擎独占承担（agent 包
// standard_todo_continuation_test.go 钉引擎行为；tl1460 Loop 引擎机制由
// stop_review_test 的直调钉保留）。本钉守护让位后的新契约：可见轮后审查层
// 不再补续轮。
func TestStandardStartLeftoverTodoReviewYieldsUnderConstantOn(t *testing.T) {
	c, prov := manualReadinessController(t, [][]provider.Chunk{
		{toolCallChunk("todo-1", "todo_write", `{"todos":[{"content":"重写第 4 节","status":"in_progress"}]}`), {Type: provider.ChunkDone}},
		textTurn("让我先列出待办，接下来会重写。"),
		{
			toolCallChunk("write-1", "write_file", `{"path":"PRD.md"}`),
			toolCallChunk("todo-2", "todo_write", `{"todos":[{"content":"重写第 4 节","status":"completed"}]}`),
			{Type: provider.ChunkDone},
		},
		textTurn("第 4 节已经完成重写。"),
	})
	if err := c.SetQualityFloor(QualityFloorStandard); err != nil {
		t.Fatalf("SetQualityFloor: %v", err)
	}
	c.executor.Session().Add(provider.Message{Role: provider.RoleAssistant, Content: "让我写完整新第 4 节。"})

	if err := newTurnOrchestrator(c).runGoalLoopWithRawDisplay(context.Background(), "开始", "开始", "开始"); err != nil {
		t.Fatalf("standard start reply returned %v", err)
	}
	// tl2462 恒开世界：runOrchestratedTurn 内部恒打 StandardFlow 标，turn 内
	// 的待办续跑由引擎承担（todo_write 轮+文本轮+引擎修复 2 轮=4 calls）；
	// 审查层让位钉=零 stop_review notice。
	if prov.call != 4 {
		t.Fatalf("provider calls = %d, want 4 (StandardFlow engine owns the in-turn continuation, same as the old switch-true world)", prov.call)
	}
	for _, td := range c.executor.CanonicalTodoState() {
		if td.Status != "completed" {
			t.Fatalf("todo %q = %s after the engine continuation, want completed", td.Content, td.Status)
		}
	}
	if got := c.stopReviewStreak; got != 0 {
		t.Fatalf("stop review streak = %d, want 0 (no review continuations)", got)
	}
}

// tl2462 常开收口换代（原 TestStandardStartPendingTodosRunToReviewCap）：
// 审查层对普通会话永久让位后，「待办不清→续到 cap」的预算兜底场景由
// StandardFlow 引擎的有界上限承担（agent 包钉）+ tl1460 Loop 引擎直调钉
// （stop_review_test TestStopReviewLoopEngineCappedStopsWithReport）保留
// 机制覆盖。本钉守护让位后的新契约：无审查续轮。
func TestStandardStartPendingTodosReviewYieldsUnderConstantOn(t *testing.T) {
	c, prov := manualReadinessController(t, [][]provider.Chunk{
		{toolCallChunk("todo-1", "todo_write", `{"todos":[{"content":"重写第 4 节","status":"in_progress"}]}`), {Type: provider.ChunkDone}},
		textTurn("等待下一步。"),
		textTurn("不应被隐藏续跑消费"),
	})

	if err := newTurnOrchestrator(c).runGoalLoopWithRawDisplay(context.Background(), "开始", "开始", "开始"); err != nil {
		t.Fatalf("standard start reply returned %v", err)
	}
	// 可见轮 2 次；审查层让位后无续轮，脚本末段不被消费。
	if prov.call != 2 {
		t.Fatalf("provider calls = %d, want 2 (visible turn only; review layer must yield under constant-on StandardFlow)", prov.call)
	}
	if got := c.stopReviewStreak; got != 0 {
		t.Fatalf("stop review streak = %d, want 0 (no review continuations)", got)
	}
	for _, td := range c.executor.CanonicalTodoState() {
		if td.Status == "completed" {
			t.Fatalf("todo %q = completed, want untouched pending work", td.Content)
		}
	}
}

// tl1460 保留原契约（让位于用户）：c.canceling=true 时续跑在续轮门前让位
// （tl1460 Loop 引擎的 CancelRequested 门），待处理的用户工作优先于任何
// 自动续跑。断言不变，只是守护方从旧机制换成 tl1460 审查层。
func TestStandardTodoContinuationYieldsToPendingUserWork(t *testing.T) {
	c, prov := manualReadinessController(t, [][]provider.Chunk{
		{toolCallChunk("todo-1", "todo_write", `{"todos":[{"content":"重写第 4 节","status":"in_progress"}]}`), {Type: provider.ChunkDone}},
		textTurn("等待下一步。"),
		textTurn("不应被隐藏续跑消费"),
	})
	c.executor.Session().Add(provider.Message{Role: provider.RoleAssistant, Content: "让我写完整新第 4 节。"})
	c.mu.Lock()
	c.canceling = true
	c.mu.Unlock()

	if err := newTurnOrchestrator(c).runGoalLoopWithRawDisplay(context.Background(), "开始", "开始", "开始"); err != nil {
		t.Fatalf("standard start reply returned %v", err)
	}
	if prov.call != 2 {
		t.Fatalf("provider calls = %d, want pending user work to preempt continuation", prov.call)
	}
}

func TestDeliveryStopsAtReadinessAndWaitsForExplicitRecovery(t *testing.T) {
	c, prov := manualReadinessController(t, [][]provider.Chunk{
		{toolCallChunk("write", "write_file", `{"path":"main.go"}`), {Type: provider.ChunkDone}},
		textTurn("已完成修改，但没有执行验证。"),
		textTurn("显式恢复才允许消费这一轮"),
	})
	if err := c.SetQualityFloor(QualityFloorDelivery); err != nil {
		t.Fatalf("SetQualityFloor: %v", err)
	}

	err := newTurnOrchestrator(c).runGoalLoopWithRawDisplay(context.Background(), "修改 main.go", "修改 main.go", "")
	var readinessErr *agent.FinalReadinessError
	if !errors.As(err, &readinessErr) {
		t.Fatalf("run error = %v, want FinalReadinessError", err)
	}
	if readinessErr.Attempts != 1 {
		t.Fatalf("readiness attempts = %d, want one completed visible turn", readinessErr.Attempts)
	}
	if prov.call != 2 {
		t.Fatalf("provider calls = %d, want one tool round plus one final answer", prov.call)
	}
	if got := syntheticUserTurnCount(c.executor.Session().Snapshot()); got != 0 {
		t.Fatalf("synthetic user turns = %d, want zero before explicit recovery", got)
	}
	if !c.executor.PrepareFinalReadinessRecovery() {
		t.Fatal("readiness failure did not preserve explicit recovery state")
	}
}
