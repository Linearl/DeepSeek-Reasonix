package control

import (
	"fmt"
	"log"
	"strings"

	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
)

// tl2602 B — an ask that died on a cancel leaves an answerable trace.
//
// When the turn is cancelled while an attended ask waits (stop press, remote
// stop, a new submission interrupting the turn, the tl1288 heal), the ask tool
// returns "ask: context canceled" and nothing survives: the panel is gone,
// the replay snapshot dropped the prompt, and the user never learns a question
// was pending. This file leaves one durable row behind and gives it a way to
// answer late.
//
// "Back to the original call" cannot be literal: the turn already ended and
// its tool result is on disk. Rewriting a persisted message would also force a
// context-sidecar rebuild (the 941K-token lesson), so this is additive only.
// A late answer enters the SAME session as a user-side follow-up that quotes
// the original question; the model picks it up on its next turn. While a turn
// is running the follow-up stays queued — the inbox dispatcher only admits it
// at a turn boundary, so a late answer never interrupts a live turn.

// askUnansweredOutcome is the decision-receipt outcome for this row. The
// receipt carries only a bounded summary (the DecisionReceipt contract: labels
// and outcome, never free-form content), so the question's options stay in the
// original ask tool call the model can still read.
const askUnansweredOutcome = "unanswered"

// askUnansweredNoticeCode names the live notice so the frontend can render its
// late-answer affordance from a stable id instead of matching prose.
const askUnansweredNoticeCode = "ask_unanswered"

// askLateAnswerSource is the inbox source token for a late answer.
const askLateAnswerSource = "ask_late_answer"

// recordUnansweredAsk leaves the durable row (receipt + live notice) for an
// ask that ended without an answer because its turn was cancelled. cause names
// what cancelled it for the transcript. Never fails the ask: every write is
// best-effort, the same contract recordAskDecisionReceipt follows.
func (c *Controller) recordUnansweredAsk(id, turnID string, questions []event.AskQuestion, cause error) {
	if c == nil || strings.TrimSpace(id) == "" || len(questions) == 0 {
		return
	}
	subject := clipUTF8(pendingCardSummaryForAsk(questions), 240)
	c.addAskDecisionReceipt(id, subject, askUnansweredOutcome)
	c.recordPromptFinalDecision(id, turnID, PromptAsk, askUnansweredOutcome, false, nil)
	causeText := "cancelled"
	if cause != nil {
		causeText = cause.Error()
	}
	log.Printf("[ask-panel] ask ended unanswered; left an answerable trace (tl2602 B) turn=%s item=%s questions=%d cause=%s",
		turnID, id, len(questions), causeText)
	c.sink.Emit(event.Event{
		Kind:   event.Notice,
		Level:  event.LevelWarn,
		Code:   askUnansweredNoticeCode,
		ItemID: id,
		TurnID: turnID,
		Text:   "ask — the question went unanswered because the turn was cancelled; you can still answer it",
		Detail: "the panel closed with the turn (stop / remote stop / a new message interrupting it / a self-heal). Answer it from this row: the answer is delivered to this session as a follow-up that quotes the question, and the assistant picks it up on its next turn (tl2602 B)",
	})
}

// AnswerUnansweredAsk delivers the user's late answer for an ask that ended
// unanswered. It queues ONE follow-up into this session's inbox — a user-side
// message that quotes the question and names the pick — and returns the inbox
// item id. The queue is durable and dispatched at a turn boundary: a running
// turn is never interrupted (the dispatcher's busy gate holds the item until
// the turn ends). answer is free text because the original options are no
// longer on a panel — the user types the choice, or anything else they want to
// add. Idempotency is keyed on the ask id, so a double-click yields one item.
func (c *Controller) AnswerUnansweredAsk(askID, question, answer string) (itemID string, err error) {
	if c == nil {
		return "", fmt.Errorf("controller is nil")
	}
	askID = strings.TrimSpace(askID)
	question = strings.TrimSpace(question)
	answer = strings.TrimSpace(answer)
	if askID == "" || answer == "" {
		return "", fmt.Errorf("an ask id and an answer are required")
	}
	body := askLateAnswerText(question, answer)
	rec, err := c.TryEnqueueFollowup(InboxRequest{
		Intent:      sessioninbox.IntentFollowup,
		Display:     body,
		Raw:         body,
		Submit:      body,
		Source:      askLateAnswerSource,
		Idempotency: "ask-late-answer:" + askID,
	})
	if err != nil {
		return "", err
	}
	log.Printf("[ask-panel] late answer queued for an unanswered ask (tl2602 B) ask=%s item=%s idempotent=%v", askID, rec.ItemID, rec.Idempotent)
	return rec.ItemID, nil
}

// askLateAnswerText renders the follow-up: it names itself as a late answer and
// quotes the question so the model binds it to the original ask without having
// to search, then carries the user's words verbatim.
func askLateAnswerText(question, answer string) string {
	var b strings.Builder
	b.WriteString("[补答 · 这是对之前一个未作答提问的迟到回答 / a late answer to an earlier unanswered question]\n")
	if question != "" {
		b.WriteString("原问题：")
		b.WriteString(clipUTF8(question, 400))
		b.WriteString("\n")
	}
	b.WriteString("用户的回答：")
	b.WriteString(answer)
	return b.String()
}
