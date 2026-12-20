package control

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// tl2387 时序3（先超时再晚答）与时序4（断线重连后重复应答）。
// 核心口径：超时保守拒绝后晚到的人工应答不得复活请求；重放不得产生第二个终局。

// 时序3：自动审批超时保守拒绝后，晚到的人工应答不得复活请求。
func TestTl2387TimeoutThenLateAnswer(t *testing.T) {
	for _, face := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ask", tl2387TimeoutAskLateAnswer},
		{"approval", tl2387TimeoutApprovalLateApprove},
		{"write_access", tl2387TimeoutWriteAccessLateApprove},
	} {
		for rep := 1; rep <= tl2387Reps; rep++ {
			t.Run(fmt.Sprintf("%s/rep%d", face.name, rep), face.run)
		}
	}
}

// 时序3·普通问答：受控超时后 Ask 以超时错误收束、面板逐卡关闭一次；晚答被拒。
func tl2387TimeoutAskLateAnswer(t *testing.T) {
	turn := startTl2387AskTurn(t, 150*time.Millisecond)
	request := turn.awaitRequest(t)

	if err := tl2387AwaitAskResult(t, turn); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ask waiter err = %v, want deadline exceeded（超时保守收束）", err)
	}
	if late := tl2387Answer(turn.c, request.Ask.ID, "迟到的话"); late.ok || late.code != "no_pending_request" {
		t.Fatalf("late answer receipt = %+v, want no_pending_request", late)
	}
	select {
	case answers := <-turn.got:
		t.Fatalf("late answer revived the ask: %+v", answers)
	default:
	}
	tl2387AssertFinality(t, turn.log, turn.c, 0, 1)
}

// 时序3·动作审批：超时保守拒绝→写零次、只读探针继续（可继续其他工作）；
// 晚到的「批准」不得让被拒动作执行。
func tl2387TimeoutApprovalLateApprove(t *testing.T) {
	turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
		tl2387ToolCallTurn("w1", "write_file", `{"path":"timeout.txt"}`),
		tl2387ToolCallTurn("r1", "tl2387_read_probe", `{"path":"README.md"}`),
		tl2387TextTurn("done"),
	}, 150*time.Millisecond)
	request := turn.awaitRequest(t)

	if err := turn.awaitDone(t); err != nil {
		t.Fatalf("turn err = %v, want clean completion after conservative timeout", err)
	}
	if got := turn.writer.count(); got != 0 {
		t.Fatalf("writer executions = %d, want 0（超时保守拒绝该动作）", got)
	}
	if got := turn.reader.count(); got != 1 {
		t.Fatalf("reader executions = %d, want 1（超时后可继续其他工作）", got)
	}

	// 晚答两向都不得复活：批准（危险向）与拒绝都拿诚实码。
	if late := tl2387Approve(turn.c, request.ItemID); late.ok || late.code != "no_pending_request" {
		t.Fatalf("late approve receipt = %+v, want no_pending_request", late)
	}
	if late := tl2387Deny(turn.c, request.ItemID, "迟到的拒绝"); late.ok || late.code != "no_pending_request" {
		t.Fatalf("late deny receipt = %+v, want no_pending_request", late)
	}
	if turn.writer.count() != 0 {
		t.Fatal("late approve resurrected the timed-out action")
	}
	tl2387AssertFinality(t, turn.log, turn.c, 0, 1)
}

// 时序3·写权限：超时→预检以 DeadlineExceeded 收束、不扩权；晚批不得扩权。
func tl2387TimeoutWriteAccessLateApprove(t *testing.T) {
	turn := startTl2387WriteAccessTurn(t, 150*time.Millisecond)
	request := turn.awaitRequest(t)

	select {
	case dec := <-turn.decision:
		if dec.allow || !errors.Is(dec.err, context.DeadlineExceeded) {
			t.Fatalf("write decision = %+v, want timeout without grant", dec)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the write-access decision")
	}
	select {
	case <-turn.resumed:
	case <-time.After(15 * time.Second):
		t.Fatal("turn body did not continue after the timeout")
	}
	if late := tl2387Approve(turn.c, request.ItemID); late.ok || late.code != "no_pending_request" {
		t.Fatalf("late approve receipt = %+v, want no_pending_request", late)
	}
	if missing := turn.grantMissing(); missing != 1 {
		t.Fatal("late approve granted the timed-out directory")
	}
	tl2387AssertFinality(t, turn.log, turn.c, 0, 1)
}

// 时序4：断线重连后重复应答——同一 requestId 的重放不得产生第二个终局。
func TestTl2387ReplayAfterReconnect(t *testing.T) {
	for _, face := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ask", tl2387ReplayAsk},
		{"approval", tl2387ReplayApproval},
		{"write_access", tl2387ReplayWriteAccess},
	} {
		for rep := 1; rep <= tl2387Reps; rep++ {
			t.Run(fmt.Sprintf("%s/rep%d", face.name, rep), face.run)
		}
	}
}

// 时序4·普通问答：采纳一次后重放被拒；回合终局后完整身份重放走回合栅栏。
func tl2387ReplayAsk(t *testing.T) {
	turn := startTl2387AskTurn(t, 0)
	request := turn.awaitRequest(t)
	// 断线前的客户端缓存：完整原身份（含 TurnID），重连后原样重放。
	var cachedIdentity PromptIdentity
	for _, id := range turn.c.PendingPromptIdentities() {
		if id.PromptID == request.Ask.ID {
			cachedIdentity = id
		}
	}

	if receipt := tl2387Answer(turn.c, request.Ask.ID, "唯一答案"); !receipt.ok {
		t.Fatalf("first answer receipt = %+v, want adopted", receipt)
	}
	if err := tl2387AwaitAskResult(t, turn); err != nil {
		t.Fatalf("ask waiter err = %v", err)
	}
	select { // 先取走第一批答案，随后的「无第二批」检查才有意义
	case <-turn.got:
	default:
	}

	// 「重连」后的重放（回合已终局）：查找段查无=no_pending_request。
	if replay := tl2387Answer(turn.c, request.Ask.ID, "重连后的重放"); replay.ok || replay.code != "no_pending_request" {
		t.Fatalf("replay receipt = %+v, want no_pending_request", replay)
	}
	// 完整身份重放：回合终局后 ActiveTurnID 为空 → 回合栅栏=stale turn（桥面
	// 码 turn_ended）；回合仍活时同形重放=already_resolved（时序4·审批面钉死）。
	err := turn.c.ResolvePromptExact(cachedIdentity, PromptAnswer{Questions: []event.AskAnswer{{QuestionID: "q1", Selected: []string{"重放"}}}})
	if !errors.Is(err, ErrPromptStaleTurn) && !errors.Is(err, ErrPromptAlreadyResolved) {
		t.Fatalf("direct replay err = %v, want ErrPromptStaleTurn/ErrPromptAlreadyResolved", err)
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)
	select {
	case answers := <-turn.got:
		t.Fatalf("replay produced a second answer batch: %+v", answers)
	default:
	}
}

// 时序4·动作审批：拒绝采纳一次后重放被拒；用带闸门的只读探针构造「回合仍活」
// 的确定性窗口钉 already_resolved 臂。
func tl2387ReplayApproval(t *testing.T) {
	turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
		tl2387ToolCallTurn("w1", "write_file", `{"path":"once.txt"}`),
		tl2387ToolCallTurn("r1", "tl2387_read_probe", `{"path":"README.md"}`),
		tl2387TextTurn("done"),
	}, 0)
	turn.reader.gate = make(chan struct{})
	request := turn.awaitRequest(t)
	var cachedIdentity PromptIdentity
	for _, id := range turn.c.PendingPromptIdentities() {
		if id.PromptID == request.ItemID {
			cachedIdentity = id
		}
	}

	if receipt := tl2387Deny(turn.c, request.ItemID, "只此一次的拒绝"); !receipt.ok {
		t.Fatalf("deny receipt = %+v, want adopted", receipt)
	}

	// 回合仍在续跑窗口（只读探针被闸住）：查找段查无身份=no_pending_request。
	if replay := tl2387Deny(turn.c, request.ItemID, "重放拒绝"); replay.ok || replay.code != "no_pending_request" {
		t.Fatalf("replay deny receipt = %+v, want no_pending_request", replay)
	}
	// 完整身份重放：回合仍活 → tombstone=already_resolved（跨动作同样拒绝）。
	if err := turn.c.ResolvePromptExact(cachedIdentity, PromptAnswer{Allow: true}); !errors.Is(err, ErrPromptAlreadyResolved) {
		t.Fatalf("cross-action replay err = %v, want ErrPromptAlreadyResolved", err)
	}

	close(turn.reader.gate) // 放行续跑，回合收尾
	if err := turn.awaitDone(t); err != nil {
		t.Fatalf("turn err = %v", err)
	}
	if turn.writer.count() != 0 {
		t.Fatal("replay executed the denied action")
	}
	if got := turn.reader.count(); got != 1 {
		t.Fatalf("reader executions = %d, want 1（重放不得触发额外动作）", got)
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)
}

// 时序4·写权限：拒绝采纳一次后重放被拒，授权集不扩。
func tl2387ReplayWriteAccess(t *testing.T) {
	turn := startTl2387WriteAccessTurn(t, 0)
	request := turn.awaitRequest(t)

	if receipt := tl2387Deny(turn.c, request.ItemID, "拒绝"); !receipt.ok {
		t.Fatalf("deny receipt = %+v, want adopted", receipt)
	}
	select {
	case dec := <-turn.decision:
		if dec.allow || dec.err != nil {
			t.Fatalf("write decision = %+v, want deny", dec)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the write-access decision")
	}

	if replay := tl2387Approve(turn.c, request.ItemID); replay.ok || replay.code != "no_pending_request" {
		t.Fatalf("replay approve receipt = %+v, want no_pending_request", replay)
	}
	if missing := turn.grantMissing(); missing != 1 {
		t.Fatal("replay granted the denied directory")
	}
	tl2387AssertFinality(t, turn.log, turn.c, 1, 0)
}
