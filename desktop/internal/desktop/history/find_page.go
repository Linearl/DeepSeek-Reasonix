package history

import (
	"strings"
	"unicode/utf8"

	"reasonix/desktop/internal/desktop/tabcore"
)

// FindPage is a bounded set of display-record matches. It contains neither
// the complete records nor binary attachments, and is never stored on disk.
type FindPage struct {
	Hits       []FindHit `json:"hits"`
	NextCursor string    `json:"nextCursor"`
	HasOlder   bool      `json:"hasOlder"`
	Stale      bool      `json:"stale"`
	Partial    bool      `json:"partial"`
	Error      string    `json:"error,omitempty"`
	StartTurn  int       `json:"startTurn"`
	EndTurn    int       `json:"endTurn"`
}

type FindHit struct {
	EntryID string `json:"entryId"`
	Turn    int    `json:"turn"`
	Snippet string `json:"snippet"`
}

// Match consumes one display record. A field represented by a preview can
// still match, but cannot prove absence. Do not resolve references on scan.
func (p *FindPage) Match(id string, turn int, msg tabcore.HistoryMessage, needle string, hasRefs bool) {
	if needle == "" || msg.Role == "system" {
		return
	}
	if turn < 1 || id == "" {
		p.Partial = true
		return
	}
	p.Partial = p.Partial || hasRefs || msg.ToolResultArchived
	fields := []string{msg.Content, msg.SubmitText, msg.Reasoning, msg.Detail, msg.Summary, msg.ToolName, msg.ToolResultError}
	for _, call := range msg.ToolCalls {
		fields = append(fields, call.Name, call.Arguments, call.Summary, call.Subject)
		p.Partial = p.Partial || call.ArgumentsArchived
	}
	for _, field := range fields {
		if field == "" {
			continue
		}
		lower := strings.ToLower(field)
		if strings.Contains(lower, ";base64,") {
			p.Partial = true
			continue
		}
		at := strings.Index(lower, needle)
		if at < 0 {
			continue
		}
		// Case folding can change UTF-8 byte widths. Count characters in the
		// folded prefix and slice the original so the preview keeps its casing.
		before := utf8.RuneCountInString(lower[:at])
		text := []rune(field)
		start := max(0, before-48)
		end := min(len(text), start+160)
		p.Hits = append(p.Hits, FindHit{EntryID: id, Turn: turn, Snippet: string(text[start:end])})
		return
	}
}
