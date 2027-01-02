package history

// tl2498 重建对照面：ask 问答行（provider.AskRecords）在 desktop 水合行转换
// 里提问/回答各自成行（ask_question / ask_answer），带 ask id 关联，ask 卡片
// 可从 transcript 重建。撤 ConvertHistoryMessage 的 ask 展开即红。

import (
	"strings"
	"testing"

	"reasonix/internal/provider"
)

func tl2498Record(kind string) *provider.AskRecord {
	rec := &provider.AskRecord{
		AskID: "ask-1",
		Kind:  kind,
		Questions: []provider.AskRecordQuestion{{
			ID: "q1", Header: "Scope", Prompt: "Which color?",
			Options: []provider.AskRecordOption{{Label: "Blue"}, {Label: "Green", Description: "the pick"}},
		}},
	}
	if kind == "answer" {
		rec.Answers = []provider.AskRecordAnswer{{QuestionID: "q1", Selected: []string{"Green"}}}
		rec.Outcome = "answered"
	}
	return rec
}

func TestTL2498AskRecordsExpandIntoQuestionAndAnswerRows(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: "choose", ID: "u1"},
		{
			Role: provider.RoleAssistant, Content: "let me ask", ID: "a1",
			AskRecords: []*provider.AskRecord{tl2498Record("question"), tl2498Record("answer")},
		},
	}
	rows := MessagesWithPlannerDisplays(msgs, func(s string) string { return s }, nil, nil)
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4 (user + assistant + question + answer): %+v", len(rows), rows)
	}
	q, a := rows[2], rows[3]
	if q.Code != "ask_question" || q.AskRecord == nil || q.AskRecord.Kind != "question" || q.AskRecord.AskID != "ask-1" {
		t.Fatalf("question row = %+v", q)
	}
	if !strings.Contains(q.Content, "Which color?") || !strings.Contains(q.Content, "Green") {
		t.Fatalf("question row content lost the Q&A: %q", q.Content)
	}
	if a.Code != "ask_answer" || a.AskRecord == nil || a.AskRecord.Kind != "answer" || a.AskRecord.AskID != "ask-1" {
		t.Fatalf("answer row = %+v", a)
	}
	if a.AskRecord.Outcome != "answered" || len(a.AskRecord.Answers) != 1 || a.AskRecord.Answers[0].Selected[0] != "Green" {
		t.Fatalf("answer row lost the final answer: %+v", a.AskRecord)
	}
	if !strings.Contains(a.Content, "Green") {
		t.Fatalf("answer row content lost the pick: %q", a.Content)
	}
}

func TestTL2498AskRecordFallbackSentinelRows(t *testing.T) {
	msgs := []provider.Message{
		{
			Role: provider.RoleTool, LocalOnly: true,
			ToolCallID: provider.LocalOnlyToolID, Name: provider.LocalOnlyToolName,
			AskRecords: []*provider.AskRecord{tl2498Record("question")},
		},
	}
	rows := MessagesWithPlannerDisplays(msgs, func(s string) string { return s }, nil, nil)
	if len(rows) != 1 || rows[0].Code != "ask_question" || rows[0].AskRecord == nil {
		t.Fatalf("fallback sentinel row = %+v", rows)
	}
}
