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

// tl2516 控制层终态台账：用户/执行面决议（含桌面卡片与网关两条路径）必须留下
// 可按 requestId 回查的权威终态；取消/超时不是决议，台账不得记录。破坏即红：
// 摘掉两处台账接线，FinalPromptDecision 全查空，本文件转红。

// startTl2516AskTurn 是 tl2387AskTurn 的自定义题目版：真实 agent 循环 + 真实
// 等待，回合体内 c.Ask 挂起等人工作答。
func startTl2516AskTurn(t *testing.T, questions []event.AskQuestion) *tl2387AskTurn {
	t.Helper()
	root := t.TempDir()
	turn := &tl2387AskTurn{
		log:      &tl2387EventLog{},
		requests: make(chan event.Event, 8),
		results:  make(chan error, 1),
		got:      make(chan []event.AskAnswer, 1),
	}
	turn.c = New(Options{
		Sink:            tl2387CardFeeder(turn.requests, event.AskRequest)(turn.log.sink()),
		SessionDir:      root,
		SessionPath:     root + "/session.jsonl",
		ApprovalTimeout: 0,
	})
	t.Cleanup(func() { turn.c.Cancel(); waitIdle(t, turn.c); turn.c.Close() })
	turn.c.runGuarded(func(ctx context.Context) error {
		answers, err := turn.c.Ask(ctx, questions)
		if err == nil {
			turn.got <- answers
		}
		turn.results <- err
		return err
	})
	return turn
}

// tl2516TwoQuestions 是验收 2 的两道题夹具：单选 + 多选，题目 ID 不同。
func tl2516TwoQuestions() []event.AskQuestion {
	return []event.AskQuestion{
		{ID: "route", Header: "迁移", Prompt: "选哪条迁移路线？", Options: []event.AskOption{{Label: "影子表"}, {Label: "双写"}}},
		{ID: "modules", Header: "范围", Prompt: "带上哪些模块？", Multi: true, Options: []event.AskOption{{Label: "网关"}, {Label: "桌面"}, {Label: "手机"}}},
	}
}

// 时序A：两道题给不同答案，控制器恰好收到逐题一致的两份答案（验收 2 正例）。
// 恢复路径若把同一 text 复制到各题，此测试必红。
func TestTl2516AskLedgerRecordsPerQuestionAnswers(t *testing.T) {
	for rep := 1; rep <= 3; rep++ {
		t.Run(fmt.Sprintf("rep%d", rep), func(t *testing.T) {
			turn := startTl2516AskTurn(t, tl2516TwoQuestions())
			request := turn.awaitRequest(t)

			answers := []event.AskAnswer{
				{QuestionID: "route", Selected: []string{"双写"}},
				{QuestionID: "modules", Selected: []string{"网关", "手机"}},
			}
			if err := turn.c.AnswerQuestionChecked(request.Ask.ID, answers); err != nil {
				t.Fatalf("answer err = %v, want adopted", err)
			}
			select {
			case got := <-turn.got:
				if len(got) != 2 {
					t.Fatalf("ask answers = %+v, want exactly 2", got)
				}
				byID := map[string][]string{}
				for _, a := range got {
					byID[a.QuestionID] = a.Selected
				}
				if got := byID["route"]; len(got) != 1 || got[0] != "双写" {
					t.Fatalf("route answer = %+v, want [双写]", got)
				}
				if got := byID["modules"]; len(got) != 2 {
					t.Fatalf("modules answer = %+v, want 2 selections", got)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("timed out waiting for the ask to return")
			}

			dec, ok := turn.c.FinalPromptDecision(request.Ask.ID)
			if !ok {
				t.Fatal("FinalPromptDecision miss after an adopted answer（台账漏记）")
			}
			if dec.Kind != PromptAsk || dec.Outcome != "answered" {
				t.Fatalf("decision = %+v, want ask/answered", dec)
			}
			if len(dec.Answers) != 2 {
				t.Fatalf("ledger answers = %+v, want both questions", dec.Answers)
			}
			byID := map[string][]string{}
			for _, a := range dec.Answers {
				byID[a.QuestionID] = a.Selected
			}
			if got := byID["route"]; len(got) != 1 || got[0] != "双写" {
				t.Fatalf("ledger route = %+v, want [双写]", got)
			}
			if got := byID["modules"]; len(got) != 2 || got[0] != "网关" || got[1] != "手机" {
				t.Fatalf("ledger modules = %+v, want [网关 手机]", got)
			}
			if dec.DecidedAtUnix <= 0 {
				t.Fatalf("decidedAtUnix = %d, want stamped", dec.DecidedAtUnix)
			}
		})
	}
}

// 时序B：免选收场（dismiss）也留台账（outcome=dismissed），已答问题重试按权威
// 终态回执而不是裸 409。
func TestTl2516AskLedgerRecordsDismissal(t *testing.T) {
	turn := startTl2516AskTurn(t, tl2516TwoQuestions())
	request := turn.awaitRequest(t)

	if err := turn.c.AnswerQuestionChecked(request.Ask.ID, emptyAskAnswers(turn.c.pendingAskQuestions(request.Ask.ID))); err != nil {
		t.Fatalf("dismiss err = %v", err)
	}
	select {
	case err := <-turn.results:
		// Dismiss is the "skip and continue chat" arm: an active turn is
		// cancelled (#6869), so the Ask waiter reports context.Canceled —
		// documented existing semantics, not a ledger failure.
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("ask waiter err = %v, want nil or context.Canceled on dismiss", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the dismissed ask")
	}
	dec, ok := turn.c.FinalPromptDecision(request.Ask.ID)
	if !ok {
		t.Fatal("FinalPromptDecision miss after dismissal")
	}
	// tl2602 起取消未答的 ask 记 unanswered（留痕可补答）；dismiss 空选择同样
	// 是「回合取消且没有回答」，按 tl2602 语义记 unanswered，不再是 dismissed。
	if dec.Outcome != "unanswered" || len(dec.Answers) != 0 {
		t.Fatalf("dismiss decision = %+v, want unanswered with no selections", dec)
	}
}

// 时序C：审批批准/拒绝各留台账；桌面卡片路径（ApproveChecked）与网关精确边界
// （ResolvePromptExact）两条决议路径都要可见（电脑先处理后手机按台账回执）。
func TestTl2516ApprovalLedgerBothDecisionPaths(t *testing.T) {
	t.Run("exact_boundary_allow", func(t *testing.T) {
		turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
			tl2387ToolCallTurn("w1", "write_file", `{"path":"tl2516.txt"}`),
			tl2387TextTurn("done"),
		}, 0)
		request := turn.awaitRequest(t)
		if err := turn.c.ResolvePromptExact(PromptIdentity{
			PromptID: request.ItemID, TurnID: turnIDOf(t, turn.c), RuntimeEpoch: epochOf(t, turn.c), Kind: PromptApproval,
		}, PromptAnswer{Allow: true}); err != nil {
			t.Fatalf("exact approve err = %v", err)
		}
		dec, ok := turn.c.FinalPromptDecision(request.ItemID)
		if !ok {
			t.Fatal("FinalPromptDecision miss after exact-boundary approve")
		}
		if dec.Outcome != "allow_once" || !dec.Allow {
			t.Fatalf("decision = %+v, want allow_once", dec)
		}
	})
	t.Run("desktop_card_deny", func(t *testing.T) {
		turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
			tl2387ToolCallTurn("w1", "write_file", `{"path":"tl2516.txt"}`),
			tl2387TextTurn("done"),
		}, 0)
		request := turn.awaitRequest(t)
		if err := turn.c.ResolveApprovalWithFeedback(request.ItemID, false, scopeFromApprove(false, false, false), "不要写"); err != nil {
			t.Fatalf("desktop deny err = %v", err)
		}
		dec, ok := turn.c.FinalPromptDecision(request.ItemID)
		if !ok {
			t.Fatal("FinalPromptDecision miss after desktop-card deny")
		}
		if dec.Outcome != "deny" || dec.Allow {
			t.Fatalf("decision = %+v, want deny", dec)
		}
	})
	t.Run("session_scope_allow", func(t *testing.T) {
		turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
			tl2387ToolCallTurn("w1", "write_file", `{"path":"tl2516.txt"}`),
			tl2387TextTurn("done"),
		}, 0)
		request := turn.awaitRequest(t)
		if err := turn.c.ResolveApprovalWithFeedback(request.ItemID, true, scopeFromApprove(true, true, false), ""); err != nil {
			t.Fatalf("session approve err = %v", err)
		}
		dec, ok := turn.c.FinalPromptDecision(request.ItemID)
		if !ok {
			t.Fatal("FinalPromptDecision miss after session approve")
		}
		if dec.Outcome != "allow_session" {
			t.Fatalf("decision = %+v, want allow_session", dec)
		}
	})
}

// 时序D：取消不是决议——取消后台账不得伪造终局（上层据此报「终态不可考」）。
func TestTl2516CancelLeavesNoLedgerRecord(t *testing.T) {
	turn := startTl2516AskTurn(t, tl2516TwoQuestions())
	request := turn.awaitRequest(t)
	turn.c.cancelOwnedPrompt(request.Ask.ID)
	if _, ok := turn.c.FinalPromptDecision(request.Ask.ID); ok {
		t.Fatal("cancel recorded a final decision — 取消不是决议，不得伪造终局")
	}
}

// 时序E：审批超时不是决议——超时后台账为空（明示未知），且重答不得复活。
func TestTl2516TimeoutLeavesNoLedgerRecord(t *testing.T) {
	turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
		tl2387ToolCallTurn("w1", "write_file", `{"path":"tl2516.txt"}`),
		tl2387TextTurn("done"),
	}, 30*time.Millisecond)
	request := turn.awaitRequest(t)
	if err := turn.awaitDone(t); err != nil {
		t.Fatalf("turn err = %v, want timeout-terminated completion", err)
	}
	if _, ok := turn.c.FinalPromptDecision(request.ItemID); ok {
		t.Fatal("timeout recorded a final decision — 超时不是决议")
	}
}

// 时序F：同时相反决定——approve 与 deny 竞态，恰好一次生效，台账只记胜者。
// 时序敏感件按偶发口径 ×3。
func TestTl2516ConcurrentOppositeDecisionsExactlyOnce(t *testing.T) {
	for rep := 1; rep <= 3; rep++ {
		t.Run(fmt.Sprintf("rep%d", rep), func(t *testing.T) {
			turn := startTl2387ApprovalTurn(t, [][]provider.Chunk{
				tl2387ToolCallTurn("w1", "write_file", `{"path":"tl2516.txt"}`),
				tl2387TextTurn("done"),
			}, 0)
			request := turn.awaitRequest(t)
			identity := PromptIdentity{
				PromptID: request.ItemID, TurnID: turnIDOf(t, turn.c), RuntimeEpoch: epochOf(t, turn.c), Kind: PromptApproval,
			}
			errCh := make(chan error, 2)
			go func() { errCh <- turn.c.ResolvePromptExact(identity, PromptAnswer{Allow: true}) }()
			go func() { errCh <- turn.c.ResolvePromptExact(identity, PromptAnswer{Allow: false, Feedback: "opposite"}) }()
			okCount, conflict := 0, 0
			for i := 0; i < 2; i++ {
				err := <-errCh
				switch {
				case err == nil:
					okCount++
				case errors.Is(err, ErrPromptAlreadyResolved):
					conflict++
				default:
					t.Fatalf("unexpected resolve err = %v", err)
				}
			}
			if okCount != 1 || conflict != 1 {
				t.Fatalf("ok=%d conflict=%d, want exactly one winner（同时相反决定至多一次生效）", okCount, conflict)
			}
			dec, ok := turn.c.FinalPromptDecision(request.ItemID)
			if !ok {
				t.Fatal("winner left no ledger record")
			}
			if rep == 1 {
				t.Logf("rep1 winner outcome=%s", dec.Outcome)
			}
			turn.awaitDone(t)
			if got := turn.writer.count(); got > 1 {
				t.Fatalf("writer executions = %d, want at most 1", got)
			}
		})
	}
}

// turnIDOf/epochOf read the controller's current turn/epoch (identity-fence source).
func turnIDOf(t *testing.T, c *Controller) string {
	t.Helper()
	turnID, _, _, _ := c.turnEventRuntimeStatus()
	return turnID
}

func epochOf(t *testing.T, c *Controller) string {
	t.Helper()
	return c.promptRuntimeEpoch
}
