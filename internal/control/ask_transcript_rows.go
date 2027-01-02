package control

// tl2498 durable ask history: the ask question and the final answer each
// persist as their own transcript row (provider.AskRecord), correlated by ask
// id, written at the prompt-ledger decision choke points.

import (
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// recordAskTranscriptRows persists the ask question row and the final answer
// row (各自成行), both stamped with the same ask id — the prompt ask id when
// the ask registered a panel, else the derived decision id so the pair joins.
func (c *Controller) recordAskTranscriptRows(askID string, questions []event.AskQuestion, outcome string, answers []event.AskAnswer) {
	if c == nil || c.executor == nil {
		return
	}
	id := askID
	if id == "" {
		id = agent.DecisionIDForQuestions(questions)
	}
	if id == "" {
		return
	}
	now := time.Now().UnixMilli()
	c.executor.Session().AddAskRecord(&provider.AskRecord{
		AskID:     id,
		Kind:      "question",
		Questions: askRecordQuestions(questions),
		CreatedAt: now,
	})
	// The answer row echoes the questions so each row stands alone for
	// history search and generic readers; the ask id still correlates the
	// pair for the card rebuild.
	c.executor.Session().AddAskRecord(&provider.AskRecord{
		AskID:     id,
		Kind:      "answer",
		Questions: askRecordQuestions(questions),
		Answers:   askRecordAnswers(answers),
		Outcome:   outcome,
		CreatedAt: now,
	})
}

func askRecordQuestions(questions []event.AskQuestion) []provider.AskRecordQuestion {
	if len(questions) == 0 {
		return nil
	}
	out := make([]provider.AskRecordQuestion, 0, len(questions))
	for _, q := range questions {
		rq := provider.AskRecordQuestion{
			ID:     q.ID,
			Header: q.Header,
			Prompt: q.Prompt,
			Multi:  q.Multi,
		}
		for _, o := range q.Options {
			rq.Options = append(rq.Options, provider.AskRecordOption{Label: o.Label, Description: o.Description})
		}
		out = append(out, rq)
	}
	return out
}

func askRecordAnswers(answers []event.AskAnswer) []provider.AskRecordAnswer {
	if len(answers) == 0 {
		return nil
	}
	out := make([]provider.AskRecordAnswer, 0, len(answers))
	for _, a := range answers {
		out = append(out, provider.AskRecordAnswer{
			QuestionID: a.QuestionID,
			Selected:   append([]string(nil), a.Selected...),
		})
	}
	return out
}
