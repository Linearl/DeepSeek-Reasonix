package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

type historyAskProvider struct {
	question string
}

func (*historyAskProvider) Name() string { return "ask-history" }

func (p *historyAskProvider) Stream(context.Context, provider.Request) (<-chan provider.Chunk, error) {
	ch := make(chan provider.Chunk, 2)
	if p.question != "" {
		args, err := json.Marshal(map[string]any{"questions": []map[string]any{{
			"header": "Scope", "question": p.question, "options": []map[string]string{{"label": "Blue"}, {"label": "Green"}},
		}}})
		if err != nil {
			return nil, err
		}
		ch <- provider.Chunk{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "ask-one", Name: tool.HostAsk, Arguments: string(args)}}
		p.question = ""
	} else {
		ch <- provider.Chunk{Type: provider.ChunkText, Text: "done"}
	}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func TestTL2498AskHistory(t *testing.T) {
	for _, tc := range []struct {
		mode, question, want string
	}{
		{"human", "Which color?", "Scope: Green"},
		{"cancel", "Which color?", "Unanswered (cancelled)"},
		{"timeout", "Which color?", "Unanswered (timed out)"},
		{"heartbeat", "Which color?", "heartbeat:"},
		{"auto", "Which color?", "decide for yourself"},
		{"refuse", "Delete which file?", "refused, not approved"},
		{"stop", "Delete which file?", "left unanswered"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "questions.jsonl")
			calls := tool.NewRegistry()
			calls.Add(agent.NewAskTool())
			exec := agent.New(&historyAskProvider{tc.question}, calls, agent.NewSession("sys"), agent.Options{}, event.Discard)
			asks := make(chan event.Ask, 2)
			opts := control.Options{SessionDir: dir, SessionPath: path, Executor: exec, Runner: exec, Sink: event.FuncSink(func(e event.Event) {
				if e.Kind == event.AskRequest {
					asks <- e.Ask
				}
			})}
			switch tc.mode {
			case "auto", "refuse", "stop":
				opts.Autopilot = true
				opts.AutopilotMaxRuntime = time.Minute
				opts.AutopilotAskWait = 20 * time.Millisecond
				opts.AutopilotAskTimeoutEnabled = tc.mode == "refuse"
			case "timeout":
				opts.ApprovalTimeout = 20 * time.Millisecond
			}
			c := control.New(opts)
			defer c.Close()
			c.EnableInteractiveApproval()
			s := &Server{ctrl: c}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if tc.mode == "heartbeat" {
				ctx = control.WithHeartbeatTurn(ctx)
			}
			done := make(chan error, 1)
			go func() { done <- exec.Run(ctx, "choose") }()
			if tc.mode == "human" || tc.mode == "cancel" {
				select {
				case a := <-asks:
					var replay event.Ask
					c.ReplayPendingPromptsTo(event.FuncSink(func(e event.Event) {
						if e.Kind == event.AskRequest {
							replay = e.Ask
						}
					}))
					if replay.ID != a.ID || len(replay.Questions) != 1 || replay.Questions[0].Prompt != tc.question || len(replay.Questions[0].Options) != 2 {
						t.Fatal("reconnect lost the original ask")
					}
					if tc.mode == "cancel" {
						cancel()
					} else {
						for _, reply := range []struct {
							value string
							code  int
						}{{"Green", http.StatusNoContent}, {"duplicate", http.StatusConflict}} {
							body := fmt.Sprintf(`{"id":%q,"answers":[{"questionId":"q1","selected":[%q]}]}`, a.ID, reply.value)
							rec := httptest.NewRecorder()
							s.answer(rec, httptest.NewRequest(http.MethodPost, "/answer", strings.NewReader(body)))
							if rec.Code != reply.code {
								t.Fatalf("POST answer got %d, want %d", rec.Code, reply.code)
							}
						}
					}
				case err := <-done:
					t.Fatalf("ask not emitted: %v", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			select {
			case err := <-done:
				if err != nil && tc.mode != "cancel" && tc.mode != "stop" {
					t.Fatal(err)
				}
			case <-time.After(6 * time.Second):
				t.Fatal("ask did not settle")
			}
			if c.PendingPrompt() {
				t.Fatal("settled ask still pending")
			}
			if err := c.SnapshotDurable(); err != nil {
				t.Fatal(err)
			}
			if tc.mode == "heartbeat" && len(asks) != 0 {
				t.Fatal("heartbeat reached a panel")
			}
			var live string
			for _, target := range []string{"/history", "/history?session=" + url.QueryEscape(path)} {
				rec := httptest.NewRecorder()
				s.history(rec, httptest.NewRequest(http.MethodGet, target, nil))
				if rec.Code != http.StatusOK {
					t.Fatalf("GET history: %d %s", rec.Code, rec.Body.String())
				}
				var msgs []historyMessage
				if err := json.Unmarshal(rec.Body.Bytes(), &msgs); err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, m := range msgs {
					if m.Role != "tool" || m.ToolName != tool.HostAsk {
						continue
					}
					n++
					if m.ToolCallID != "ask-one" || strings.Contains(m.Content, "duplicate") || strings.Count(m.Content, tc.question) != 1 || !strings.Contains(m.Content, "Blue") || !strings.Contains(m.Content, "Green") || !strings.Contains(m.Content, tc.want) || strings.Count(m.Content, "[ask]") != 1 {
						t.Errorf("incomplete ask tool result on GET history: %q", m.Content)
					}
					if target == "/history" {
						live = m.Content
					} else if m.Content != live {
						t.Error("durable history differs from live history")
					}
				}
				if n != 1 {
					t.Fatalf("ask tool results = %d, want 1", n)
				}
			}
		})
	}
}
