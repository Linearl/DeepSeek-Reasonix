package control

// tl2498 验收①②：破坏即红双钉（提问一钉 + 回答一钉，落盘缺失回潮即红）+
// 重建对照钉（会话重启后 transcript 重建的 ask 问答行与活会话逐条相等）。
// 落盘形态 = provider.AskRecord（工具结果同族 agent 消息），provider 面零变化。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

type tl2498AskProvider struct {
	question string
}

func (*tl2498AskProvider) Name() string { return "tl2498-ask" }

func (p *tl2498AskProvider) Stream(context.Context, provider.Request) (<-chan provider.Chunk, error) {
	ch := make(chan provider.Chunk, 2)
	if p.question != "" {
		args, _ := json.Marshal(map[string]any{"questions": []map[string]any{{
			"header": "Scope", "question": p.question, "options": []map[string]string{{"label": "Blue"}, {"label": "Green"}},
		}}})
		ch <- provider.Chunk{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "ask-one", Name: tool.HostAsk, Arguments: string(args)}}
		p.question = ""
	} else {
		ch <- provider.Chunk{Type: provider.ChunkText, Text: "done"}
	}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

// tl2498AskRows extracts the persisted ask transcript rows (question/answer)
// from a session transcript, in order.
func tl2498AskRows(msgs []provider.Message) []*provider.AskRecord {
	var out []*provider.AskRecord
	for _, m := range msgs {
		out = append(out, m.AskRecords...)
	}
	return out
}

func TestTL2498AskRowsPersistQuestionAndAnswer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ask-rows.jsonl")
	calls := tool.NewRegistry()
	calls.Add(agent.NewAskTool())
	exec := agent.New(&tl2498AskProvider{question: "Which color?"}, calls, agent.NewSession("sys"), agent.Options{}, event.Discard)
	asks := make(chan event.Ask, 1)
	c := New(Options{
		SessionDir: dir, SessionPath: path, Executor: exec, Runner: exec,
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.AskRequest {
				asks <- e.Ask
			}
		}),
	})
	defer c.Close()
	c.EnableInteractiveApproval()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- exec.Run(ctx, "choose") }()
	ask := waitForValue(t, "ask not emitted", asks)
	c.AnswerQuestion(ask.ID, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"Green"}}})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := c.SnapshotDurable(); err != nil {
		t.Fatal(err)
	}

	// ── 提问一钉 ────────────────────────────────────────────────────────
	// 落盘缺失回潮（question 行不写）即红。
	live := tl2498AskRows(exec.Session().Messages)
	if len(live) != 2 {
		t.Fatalf("live ask rows = %d, want 2 (question + answer)", len(live))
	}
	q := live[0]
	if q.Kind != "question" || q.AskID != ask.ID {
		t.Fatalf("question row = kind %q askID %q, want question/%q", q.Kind, q.AskID, ask.ID)
	}
	if len(q.Questions) != 1 || q.Questions[0].Prompt != "Which color?" {
		t.Fatalf("question row lost the question: %+v", q.Questions)
	}

	// ── 回答一钉 ────────────────────────────────────────────────────────
	// 落盘缺失回潮（answer 行不写）即红。
	a := live[1]
	if a.Kind != "answer" || a.AskID != ask.ID {
		t.Fatalf("answer row = kind %q askID %q, want answer/%q", a.Kind, a.AskID, ask.ID)
	}
	if a.Outcome != "answered" || len(a.Answers) != 1 || a.Answers[0].QuestionID != "q1" ||
		len(a.Answers[0].Selected) != 1 || a.Answers[0].Selected[0] != "Green" {
		t.Fatalf("answer row lost the final answer: %+v", a)
	}

	// ── 重建对照钉 ──────────────────────────────────────────────────────
	// 会话重启（LoadSession 读回落盘文件）后 transcript 重建的 ask 问答行
	// 与活会话逐条相等，且问答俱在。
	reloaded, err := agent.LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt := tl2498AskRows(reloaded.Messages)
	if !reflect.DeepEqual(live, rebuilt) {
		t.Fatalf("rebuilt ask rows differ from live rows:\nlive    = %#v\nrebuilt = %#v", live, rebuilt)
	}
	if len(rebuilt) != 2 || rebuilt[0].Kind != "question" || rebuilt[1].Kind != "answer" {
		t.Fatalf("rebuilt transcript lost the ask Q&A: %#v", rebuilt)
	}
}
