// Package provider: ask transcript record family (tl2498) — the durable ask
// question/answer rows and their fallback body renderer, split from
// provider.go on the file-size ratchet.
package provider

import (
	"fmt"
	"strings"
)

// AskRecord is one durable ask transcript row (tl2498): the question and the
// final decision each persist as their own row, correlated by AskID so a
// reloaded transcript can rebuild the ask card. Local display evidence only.
type AskRecord struct {
	// AskID correlates the question and answer rows of one ask — the prompt
	// ask id when a panel registered, else the derived decision id.
	AskID string `json:"askId"`
	// Kind is "question" or "answer".
	Kind      string              `json:"kind"`
	Questions []AskRecordQuestion `json:"questions,omitempty"`
	Answers   []AskRecordAnswer   `json:"answers,omitempty"`
	// Outcome is the final decision face on answer rows: answered / dismissed
	// / unanswered / auto_answered / timeout_refused / timeout_stopped —
	// the prompt-ledger vocabulary.
	Outcome   string `json:"outcome,omitempty"`
	CreatedAt int64  `json:"createdAt,omitempty"`
}

// AskRecordQuestion is one question of an AskRecord, mirroring event.AskQuestion
// in provider-local form.
type AskRecordQuestion struct {
	ID      string            `json:"id,omitempty"`
	Header  string            `json:"header,omitempty"`
	Prompt  string            `json:"prompt"`
	Options []AskRecordOption `json:"options,omitempty"`
	Multi   bool              `json:"multi,omitempty"`
}

// AskRecordOption is one choice of an AskRecordQuestion.
type AskRecordOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AskRecordAnswer is one question's adopted selection on an answer row.
type AskRecordAnswer struct {
	QuestionID string   `json:"questionId,omitempty"`
	Selected   []string `json:"selected,omitempty"`
}

// AskRecordText renders a readable fallback body for an ask transcript row
// (tl2498): history search and generic row renderers see the Q&A content even
// when they ignore the structured payload.
func AskRecordText(rec *AskRecord) string {
	if rec == nil {
		return ""
	}
	var b strings.Builder
	if rec.Kind == "question" {
		for i, q := range rec.Questions {
			fmt.Fprintf(&b, "%d. %s\n", i+1, q.Prompt)
			for j, o := range q.Options {
				fmt.Fprintf(&b, "  %c. %s", 'A'+j, o.Label)
				if o.Description != "" {
					fmt.Fprintf(&b, " (%s)", o.Description)
				}
				b.WriteByte('\n')
			}
		}
		return strings.TrimRight(b.String(), "\n")
	}
	if len(rec.Answers) == 0 {
		return "ask: " + rec.Outcome
	}
	b.WriteString("The user answered:\n")
	pick := make(map[string][]string, len(rec.Answers))
	for _, a := range rec.Answers {
		pick[a.QuestionID] = a.Selected
	}
	if len(rec.Questions) == 0 {
		for _, a := range rec.Answers {
			fmt.Fprintf(&b, "- %s: %s\n", a.QuestionID, strings.Join(a.Selected, ", "))
		}
		return strings.TrimRight(b.String(), "\n")
	}
	for _, q := range rec.Questions {
		label := q.Header
		if label == "" {
			label = q.Prompt
		}
		sel := pick[q.ID]
		if len(sel) == 0 {
			fmt.Fprintf(&b, "- %s: (left unanswered)\n", label)
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", label, strings.Join(sel, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}
