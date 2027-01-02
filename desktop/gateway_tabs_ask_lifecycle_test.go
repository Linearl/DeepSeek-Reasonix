package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTL995DesktopAndGatewayShareAskDecision(t *testing.T) {
	for _, first := range []string{"desktop", "gateway"} {
		t.Run(first, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			app := NewApp()
			app.gatewayPassThroughTrace = func(string, string, string, string, string) {}
			f := newTl2516AskTab(t, app, "ask-test")
			card := f.awaitCard(t)
			ids := f.ctrl.PendingPromptIdentities()
			if len(ids) != 1 || ids[0].PromptID != card.Ask.ID || ids[0].TurnID == "" {
				t.Fatal("missing ask identity")
			}
			id := ids[0]
			gateway := func(choice string) []byte {
				return fmt.Appendf(nil, `{"requestId":%q,"answers":[{"questionId":"q1","selected":[%q]},{"questionId":"q2","selected":["网关","手机"]}]}`, id.PromptID, choice)
			}
			picks := []QuestionAnswer{{QuestionID: "q1", Selected: []string{"双写"}}, {QuestionID: "q2", Selected: []string{"网关", "手机"}}}
			if first == "desktop" {
				if err := app.ResolvePromptForTab(f.tab.ID, id.PromptID, id.TurnID, id.RuntimeEpoch, string(id.Kind), PromptAnswerView{Questions: picks}); err != nil {
					t.Fatal(err)
				}
			} else {
				tl2516Payload(t, app.gatewayTabAction(f.tab.ID, "answer", "", gateway("双写")), "answer")
				picks[0].Selected = []string{"影子表"}
				if err := app.AnswerPromptForTab(f.tab.ID, id.TurnID, id.PromptID, picks); err == nil {
					t.Fatal("late desktop reply reported as accepted")
				}
			}
			select {
			case done := <-f.dones:
				if done.Err != nil {
					t.Fatal(done.Err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("answered ask did not finish")
			}
			again := tl2516Payload(t, app.gatewayTabAction(f.tab.ID, "answer", "", gateway("双写")), "same retry")
			if again["status"] != "answered" || again["idempotent"] != true {
				t.Fatalf("retry = %+v", again)
			}
			wantCoded(t, app.gatewayTabAction(f.tab.ID, "answer", "", gateway("影子表")), http.StatusConflict, "already_decided", "opposite retry")
			d, ok := f.ctrl.FinalPromptDecision(id.PromptID)
			if !ok || d.Outcome != "answered" || d.TurnID != id.TurnID || len(d.Answers) != 2 || strings.Join(d.Answers[0].Selected, ",") != "双写" || strings.Join(d.Answers[1].Selected, ",") != "网关,手机" {
				t.Fatalf("final decision: %+v", d)
			}
			if f.ctrl.PendingPrompt() || len(f.cards) > 0 {
				t.Fatal("ask reopened after a retry")
			}
			result := app.ToolResultForTab(f.tab.ID, "ask-1")
			if result == nil || strings.Count(result.Output, "选哪条迁移路线？") != 1 || !strings.Contains(result.Output, "迁移: 双写") || !strings.Contains(result.Output, "范围: 网关, 手机") || strings.Contains(result.Output, "迁移: 影子表") {
				t.Fatal("desktop history does not match the adopted answers")
			}
		})
	}
}

// TestTL995CancelAndRerouteSyncGatewayState (issue #150 验收②): RX 端取消/重
// 路由后 GC 端（网关快照 + 对账面）状态同步——取消后快照清空、对账面给
// resolved/unanswered；跟随（reattach）后 ask 仍在快照且仍可从网关作答；绑定
// 失效的过期作答被拒且不杀死 ask（tl2645 回执绑定语义不回退）。
func TestTL995CancelAndRerouteSyncGatewayState(t *testing.T) {
	t.Run("rx cancel syncs gc state", func(t *testing.T) {
		isolateDesktopUserDirs(t)
		app := NewApp()
		app.gatewayPassThroughTrace = func(string, string, string, string, string) {}
		f := newTl2516AskTab(t, app, "ask-cancel")
		f.awaitCard(t)
		ids := f.ctrl.PendingPromptIdentities()
		if len(ids) != 1 {
			t.Fatal("missing ask identity")
		}
		id := ids[0]
		f.ctrl.Cancel()
		select {
		case <-f.dones:
		case <-time.After(15 * time.Second):
			t.Fatal("turn did not end after RX cancel")
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			if entries := tl2516Entries(t, tl2516Decode(t, app.gatewayTabPrompts(f.tab.ID))); len(entries) == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("GC snapshot still lists the cancelled ask")
			}
			time.Sleep(5 * time.Millisecond)
		}
		detail := tl2516Decode(t, app.gatewayTabPromptDetail(f.tab.ID, id.PromptID))
		if detail["state"] != "resolved" || detail["outcome"] != "unanswered" {
			t.Fatalf("GC detail after RX cancel = %+v, want resolved/unanswered", detail)
		}
	})
	t.Run("reroute follow keeps gc view and answerable", func(t *testing.T) {
		isolateDesktopUserDirs(t)
		app := NewApp()
		app.gatewayPassThroughTrace = func(string, string, string, string, string) {}
		f := newTl2516AskTab(t, app, "ask-follow")
		f.awaitCard(t)
		id := f.ctrl.PendingPromptIdentities()[0]
		f.ctrl.NotifyAskReattached(id.PromptID)
		entries := tl2516Entries(t, tl2516Decode(t, app.gatewayTabPrompts(f.tab.ID)))
		if len(entries) != 1 || entries[0].RequestID != id.PromptID || entries[0].Status != "pending" {
			t.Fatalf("GC snapshot after follow = %+v, want the ask still pending", entries)
		}
		payload := fmt.Appendf(nil, `{"requestId":%q,"answers":[{"questionId":"q1","selected":["双写"]},{"questionId":"q2","selected":["网关"]}]}`, id.PromptID)
		got := tl2516Payload(t, app.gatewayTabAction(f.tab.ID, "answer", "", payload), "answer after follow")
		if got["status"] != "answered" {
			t.Fatalf("gateway answer after follow = %+v", got)
		}
		select {
		case <-f.dones:
		case <-time.After(15 * time.Second):
			t.Fatal("answered ask did not finish the turn")
		}
		detail := tl2516Decode(t, app.gatewayTabPromptDetail(f.tab.ID, id.PromptID))
		if detail["state"] != "resolved" || detail["outcome"] != "answered" {
			t.Fatalf("GC detail after follow answer = %+v, want resolved/answered", detail)
		}
	})
	t.Run("stale binding answer refused and ask survives", func(t *testing.T) {
		isolateDesktopUserDirs(t)
		app := NewApp()
		app.gatewayPassThroughTrace = func(string, string, string, string, string) {}
		f := newTl2516AskTab(t, app, "ask-stale")
		f.awaitCard(t)
		id := f.ctrl.PendingPromptIdentities()[0]
		picks := []QuestionAnswer{{QuestionID: "q1", Selected: []string{"双写"}}, {QuestionID: "q2", Selected: []string{"网关"}}}
		if err := app.AnswerPromptForTab(f.tab.ID, "wrong-turn", id.PromptID, picks); err == nil {
			t.Fatal("stale-turn answer reported as accepted")
		}
		entries := tl2516Entries(t, tl2516Decode(t, app.gatewayTabPrompts(f.tab.ID)))
		if len(entries) != 1 || entries[0].RequestID != id.PromptID {
			t.Fatalf("GC snapshot after refused answer = %+v, want the ask still pending", entries)
		}
		got := tl2516Payload(t, app.gatewayTabAction(f.tab.ID, "answer", "", fmt.Appendf(nil,
			`{"requestId":%q,"answers":[{"questionId":"q1","selected":["双写"]},{"questionId":"q2","selected":["网关"]}]}`, id.PromptID)), "correct binding")
		if got["status"] != "answered" {
			t.Fatalf("gateway answer with the captured binding = %+v", got)
		}
	})
}
