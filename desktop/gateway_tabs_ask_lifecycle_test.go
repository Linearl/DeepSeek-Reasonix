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
