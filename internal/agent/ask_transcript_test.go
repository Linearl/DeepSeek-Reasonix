package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"reasonix/internal/event"
)

func TestTL2498AskTranscriptFields(t *testing.T) {
	const input = `{"new_evidence":"private-evidence","questions":[
        {"header":"Scope","question":"Which modules?","multiSelect":true,"options":[{"label":"Core","description":"use token=synthetic-private-value"},{"label":"UI"}]},
        {"question":"Pick a color?","options":[{"label":"Blue"},{"label":"Green"}]},
        {"header":"Note","question":"Any notes?","options":[{"label":"Skip"},{"label":"Enter"}]}
    ]}`
	asker := fixedAsker{answers: []event.AskAnswer{
		{QuestionID: "q3", Selected: []string{"custom password=example-private-value"}},
		{QuestionID: "q1", Selected: []string{"UI", "Core"}},
	}}
	ctx := withCallContext(context.Background(), "private-call-id", event.Discard, asker, false)
	out, err := NewAskTool().Execute(ctx, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[ask]", "Which modules?", "Pick a color?", "Any notes?", "Scope: UI, Core", "Blue", "Green", "left unanswered", "Note: custom", "decision_id: dec-"} {
		if strings.Count(out, want) != 1 {
			t.Errorf("ask record must contain %q exactly once", want)
		}
	}
	for _, field := range []string{"private-call-id", "private-evidence", "synthetic-private-value", "example-private-value", "new_evidence"} {
		if strings.Contains(out, field) {
			t.Error("ask record copied private fields")
		}
	}
}

type failingAsk struct{ err error }

func (f failingAsk) Ask(context.Context, []event.AskQuestion) ([]event.AskAnswer, error) {
	return nil, f.err
}

func TestTL2498AskTranscriptErrors(t *testing.T) {
	const input = `{"questions":[{"header":"Scope","question":"Which modules?","options":[{"label":"Core"},{"label":"UI"}]}]}`
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, errors.New("transport diagnostic")} {
		ctx := withCallContext(context.Background(), "call", event.Discard, failingAsk{cause}, false)
		out, err := NewAskTool().Execute(ctx, []byte(input))
		if !errors.Is(err, cause) || !strings.Contains(out, "Which modules?") || !strings.Contains(out, "Core") || !strings.Contains(out, "UI") || !strings.Contains(out, "Unanswered") || strings.Contains(out, "decision_id:") || strings.Contains(out, "transport diagnostic") {
			t.Errorf("ask failed without the unanswered record for %v", cause)
		}
	}
}
