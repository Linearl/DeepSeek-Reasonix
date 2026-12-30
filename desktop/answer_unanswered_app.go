package main

import (
	"fmt"

	"reasonix/internal/control"
)

// AnswerUnansweredAskForTab delivers the user's late answer for an ask that
// ended unanswered (tl2602 B). Binding shell: it only forwards to the
// controller's AnswerUnansweredAsk and returns the queued inbox item id; the
// queue is durable and dispatched at a turn boundary, so a running turn is
// never interrupted. askID is the original prompt id (carried by the
// "ask_unanswered" notice and the unanswered decision receipt), question is
// the receipt's subject line quoted back into the follow-up.
func (a *App) AnswerUnansweredAskForTab(tabID, askID, question, answer string) (string, error) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil {
		tab, _ := a.tabAndCtrlByID(tabID)
		return "", a.workspaceNotReadyErr(tab)
	}
	late, ok := ctrl.(interface {
		AnswerUnansweredAsk(askID, question, answer string) (string, error)
	})
	if !ok {
		return "", fmt.Errorf("this runtime cannot answer an unanswered ask")
	}
	return late.AnswerUnansweredAsk(askID, question, answer)
}
