package control

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/permission"
	"reasonix/internal/provider"
	"reasonix/internal/turnevent"
)

// tl2387 边界两组：旧卡晚答撞新卡（身份栅栏三连）与账本落盘失败（诚实冲突、
// 回合取消、另一标签隔离）。

// 边界A：旧卡晚答撞新卡——回合栅栏/运行时栅栏拦下旧身份，新卡不受扰。
func TestTl2387StaleCardLateAnswerVersusNewCard(t *testing.T) {
	for rep := 1; rep <= tl2387Reps; rep++ {
		t.Run(fmt.Sprintf("rep%d", rep), func(t *testing.T) {
			root := t.TempDir()
			log := &tl2387EventLog{}
			requests := make(chan event.Event, 8)
			c := New(Options{
				Policy:      permission.New("ask", nil, nil, nil),
				Sink:        tl2387CardFeeder(requests, event.ApprovalRequest)(log.sink()),
				SessionDir:  root,
				SessionPath: filepath.Join(root, "session.jsonl"),
			})
			t.Cleanup(func() { c.Cancel(); waitIdle(t, c); c.Close() })
			c.EnableInteractiveApproval()

			// 回合 1：审批卡挂起 → 取消回合（旧卡经批量收口离开 pending）。
			turn1Err := make(chan error, 1)
			c.runGuarded(func(ctx context.Context) error {
				_, _, _, err := c.requestApprovalWithReason(ctx, "bash", "tl2387 old card", nil, "tl2387")
				turn1Err <- err
				return err
			})
			old := waitForValue(t, "turn-1 approval card", requests)
			c.Cancel()
			if err := <-turn1Err; !errors.Is(err, context.Canceled) {
				t.Fatalf("turn-1 err = %v, want context cancellation", err)
			}
			waitIdle(t, c)

			// 回合 2：新卡（新 TurnID、新 requestId）。
			turn2Err := make(chan error, 1)
			c.runGuarded(func(ctx context.Context) error {
				_, _, _, err := c.requestApprovalWithReason(ctx, "bash", "tl2387 new card", nil, "tl2387")
				turn2Err <- err
				return err
			})
			fresh := waitForValue(t, "turn-2 approval card", requests)
			if fresh.ItemID == old.ItemID {
				t.Fatalf("new card reused the old requestId %q", old.ItemID)
			}

			// 攻击1：旧卡整身份晚批 → 回合栅栏先行拦下（回合已结束拒绝透传）。
			oldIdentity := PromptIdentity{PromptID: old.ItemID, TurnID: old.TurnID, Kind: PromptApproval}
			if err := c.ResolvePromptExact(oldIdentity, PromptAnswer{Allow: true}); !errors.Is(err, ErrPromptStaleTurn) {
				t.Fatalf("old-card late approve err = %v, want ErrPromptStaleTurn", err)
			}
			// 攻击2：新卡 requestId 配旧 TurnID（混装）→ 栅栏拒绝，新卡完好。
			mixed := PromptIdentity{PromptID: fresh.ItemID, TurnID: old.TurnID, Kind: PromptApproval}
			if err := c.ResolvePromptExact(mixed, PromptAnswer{Allow: false}); !errors.Is(err, ErrPromptStaleTurn) {
				t.Fatalf("mixed-identity deny err = %v, want ErrPromptStaleTurn", err)
			}
			stillPending := false
			for _, id := range c.PendingPromptIdentities() {
				if id.PromptID == fresh.ItemID && id.TurnID == fresh.TurnID {
					stillPending = true
				}
			}
			if !stillPending {
				t.Fatal("the new card did not survive the stale-card late answer")
			}
			// 攻击3：运行时纪元换新后的旧纪元身份 → 运行时栅栏拒绝。
			c.SetTurnEventRoutingMetadata("tl2387-epoch-B", "")
			staleRuntime := PromptIdentity{PromptID: fresh.ItemID, TurnID: fresh.TurnID, RuntimeEpoch: "", Kind: PromptApproval}
			if err := c.ResolvePromptExact(staleRuntime, PromptAnswer{Allow: true}); !errors.Is(err, ErrPromptStaleRuntime) {
				t.Fatalf("stale-runtime late answer err = %v, want ErrPromptStaleRuntime", err)
			}
			c.SetTurnEventRoutingMetadata("", "")

			// 正主应答：新卡按真实身份拒绝，恰好一次；两张卡只有一个人工终局。
			var freshIdentity PromptIdentity
			for _, id := range c.PendingPromptIdentities() {
				if id.PromptID == fresh.ItemID {
					freshIdentity = id
				}
			}
			if err := c.ResolvePromptExact(freshIdentity, PromptAnswer{Allow: false, Feedback: "新卡的拒绝"}); err != nil {
				t.Fatalf("new-card deny: %v", err)
			}
			if err := <-turn2Err; err != nil {
				t.Fatalf("turn-2 err = %v, want clean deny adoption", err)
			}
			if got := log.countKind(event.PromptAnswered); got != 1 {
				t.Fatalf("PromptAnswered = %d, want 1（两张卡只有新卡一个人工终局）", got)
			}
			// 纯 Cancel() 走 promptOwner.CancelAll+clearAll 批量收口（cancel.go
			// cancelTurnLocked），按设计不发逐卡 PromptClosed——面板由回合终局统一收口；
			// 逐卡关闭（PromptClosed=1）在超时路径已钉，旧卡收口由身份查无+晚答被拒证明。
			if got := log.countKind(event.PromptClosed); got != 0 {
				t.Fatalf("PromptClosed = %d, want 0（取消路径=批量收口，无逐卡关闭事件）", got)
			}
			if left := c.PendingPromptIdentities(); len(left) != 0 {
				t.Fatalf("pending identities left: %+v", left)
			}
			waitIdle(t, c)
		})
	}
}

// 边界B：账本落盘失败——决策回执诚实冲突、回合取消、等待者无答案、另一标签隔离。
func TestTl2387LedgerFailureCodedRejectionAndIsolation(t *testing.T) {
	for rep := 1; rep <= tl2387Reps; rep++ {
		t.Run(fmt.Sprintf("rep%d", rep), func(t *testing.T) {
			root := t.TempDir()
			log := &tl2387EventLog{}
			requests := make(chan event.Event, 8)
			c := New(Options{
				Policy:      permission.New("ask", nil, nil, nil),
				Sink:        tl2387CardFeeder(requests, event.ApprovalRequest)(log.sink()),
				SessionDir:  root,
				SessionPath: filepath.Join(root, "session.jsonl"),
			})
			t.Cleanup(func() { c.Cancel(); waitIdle(t, c); c.Close() })
			c.EnableInteractiveApproval()

			waiterErr := make(chan error, 1)
			answered := make(chan bool, 1)
			c.runGuarded(func(ctx context.Context) error {
				allow, _, _, err := c.requestApprovalWithReason(ctx, "bash", "tl2387 ledger failure", nil, "tl2387")
				answered <- allow
				waiterErr <- err
				return err
			})
			request := waitForValue(t, "approval card", requests)

			// 账本落盘失败（与 prompt_ledger_failure_test.go 同一断路手法）。
			blockPromptTestLedger(t, c, root)
			receipt := tl2387Deny(c, request.ItemID, "账本坏了也要诚实")
			if receipt.ok || receipt.code != "resolve_failed" {
				t.Fatalf("ledger-failure deny receipt = %+v, want resolve_failed（不得伪装成功、不得吞掉）", receipt)
			}

			// 回合取消、等待者无答案地醒来、身份集合清空、后续应答被拒。
			if err := waitForValue(t, "cancelled waiter error", waiterErr); !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter err = %v, want context cancellation without an answer", err)
			}
			if allow := <-answered; allow {
				t.Fatal("waiter reported allow after a failed resolution")
			}
			if left := c.PendingPromptIdentities(); len(left) != 0 {
				t.Fatalf("pending identities left after ledger failure: %+v", left)
			}
			if again := tl2387Deny(c, request.ItemID, "再试一次"); again.ok {
				t.Fatal("post-failure answer was accepted")
			}
			if got := log.countKind(event.PromptAnswered); got != 0 {
				t.Fatalf("PromptAnswered = %d, want 0（落盘失败不是人工终局）", got)
			}
			if err := c.turnEventLedgerError(); !errors.Is(err, turnevent.ErrTurnLedgerUnavailable) {
				t.Fatalf("ledger error = %v, want storage failure", err)
			}
			waitIdle(t, c)

			// 另一标签（另一控制器、另一会话目录）同类请求不受影响。
			other := startTl2387ApprovalTurn(t, [][]provider.Chunk{
				tl2387ToolCallTurn("w1", "write_file", `{"path":"other-tab.txt"}`),
				tl2387TextTurn("done"),
			}, 0)
			otherReq := other.awaitRequest(t)
			if receipt := tl2387Deny(other.c, otherReq.ItemID, "另一个标签的拒绝"); !receipt.ok {
				t.Fatalf("other-tab deny receipt = %+v, want adopted（另一标签同类请求必须不受影响）", receipt)
			}
			if err := other.awaitDone(t); err != nil {
				t.Fatalf("other-tab turn err = %v", err)
			}
			if got := other.writer.count(); got != 0 {
				t.Fatalf("other-tab writer executions = %d, want 0", got)
			}
		})
	}
}
