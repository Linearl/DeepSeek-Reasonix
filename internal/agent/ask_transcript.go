package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"reasonix/internal/event"
	"reasonix/internal/secrets"
)

// Keep the record on the original tool result, including the detail carried
// alongside a tool error. Never copy raw arguments, new evidence or routing data.
func askTranscript(qs []event.AskQuestion, result string) string {
	var b strings.Builder
	b.WriteString("[ask]\n")
	for i, q := range qs {
		fmt.Fprintf(&b, "%d. %s\n", i+1, q.Prompt)
		for j, opt := range q.Options {
			fmt.Fprintf(&b, "  %c. %s", 'A'+j, opt.Label)
			if opt.Description != "" {
				fmt.Fprintf(&b, " (%s)", opt.Description)
			}
			b.WriteByte('\n')
		}
	}
	b.WriteByte('\n')
	b.WriteString(result)
	return secrets.Redact(b.String())
}

func unansweredAskResult(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "Unanswered (cancelled)"
	case errors.Is(err, context.DeadlineExceeded):
		return "Unanswered (timed out)"
	default:
		return "Unanswered"
	}
}
