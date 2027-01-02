package serve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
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

// TestTL2498AskRowsGCHistoryDelta pins the GC read face (tl2498 验收③): a
// session whose transcript carries the persisted ask rows must read without
// degradation over both history endpoints GC uses. The ask tool row GC's ask
// rendering (tl2497) consumes stays byte-intact; the new ask rows ride the
// same rendered list the incremental prefix chain hashes, so a fresh cursor
// gets a delta and a stale one resets to the full list (tl2649 semantics)
// instead of failing.
func TestTL2498AskRowsGCHistoryDelta(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ask-gc.jsonl")
	calls := tool.NewRegistry()
	calls.Add(agent.NewAskTool())
	exec := agent.New(&historyAskProvider{question: "Which color?"}, calls, agent.NewSession("sys"), agent.Options{}, event.Discard)
	asks := make(chan event.Ask, 1)
	opts := control.Options{SessionDir: dir, SessionPath: path, Executor: exec, Runner: exec, Sink: event.FuncSink(func(e event.Event) {
		if e.Kind == event.AskRequest {
			asks <- e.Ask
		}
	})}
	c := control.New(opts)
	defer c.Close()
	c.EnableInteractiveApproval()
	s := &Server{ctrl: c}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- exec.Run(ctx, "choose") }()
	ask := waitForAsk(t, asks)
	answered(t, s, ask.ID, "Green")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := c.SnapshotDurable(); err != nil {
		t.Fatal(err)
	}

	// Full read: the ask tool row GC's ask rendering reads is intact, and the
	// persisted ask rows surface as notice rows with the structured payload.
	rec := httptest.NewRecorder()
	s.history(rec, httptest.NewRequest(http.MethodGet, "/history", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET history: %d %s", rec.Code, rec.Body.String())
	}
	cursor := rec.Header().Get("X-History-Cursor")
	if cursor == "" {
		t.Fatal("full history response carries no X-History-Cursor")
	}
	var msgs []historyMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &msgs); err != nil {
		t.Fatal(err)
	}
	toolRows, questionRows, answerRows := 0, 0, 0
	for _, m := range msgs {
		if m.Role == "tool" && m.ToolName == tool.HostAsk {
			toolRows++
			if !strings.Contains(m.Content, "[ask]") || !strings.Contains(m.Content, "Which color?") || !strings.Contains(m.Content, "Green") {
				t.Errorf("ask tool row degraded for GC: %q", m.Content)
			}
			continue
		}
		if m.AskRecord == nil {
			continue
		}
		if m.Role != "notice" || m.AskRecord.AskID != ask.ID {
			t.Fatalf("ask row shape degraded: %+v", m)
		}
		if m.AskRecord.Kind == "question" {
			questionRows++
			if !strings.Contains(m.Content, "Which color?") {
				t.Errorf("question row content lost the question: %q", m.Content)
			}
		}
		if m.AskRecord.Kind == "answer" {
			answerRows++
			if m.AskRecord.Outcome != "answered" || !strings.Contains(m.Content, "Green") {
				t.Errorf("answer row degraded: %+v %q", m.AskRecord, m.Content)
			}
		}
	}
	if toolRows != 1 || questionRows != 1 || answerRows != 1 {
		t.Fatalf("history rows = tool %d question %d answer %d, want 1 each", toolRows, questionRows, answerRows)
	}

	// Delta with the server-issued cursor: exact prefix match, no reset.
	_, n, hexDigest := parseHistoryCursor(t, cursor)
	rec = httptest.NewRecorder()
	s.history(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/history?since=%d&prefix=%s", n, hexDigest), nil))
	env := decodeHistoryDelta(t, rec)
	if env.Reset || env.Head != n || len(env.Messages) != 0 {
		t.Fatalf("delta at head = reset %v head %d messages %d, want no reset, no new items", env.Reset, env.Head, len(env.Messages))
	}
	if env.Cursor != cursor {
		t.Fatalf("delta cursor = %q, want %q", env.Cursor, cursor)
	}

	// Delta from the chain seed: the whole rendered list — including the ask
	// rows — arrives item-identical to the full array response.
	seed := sha256.Sum256([]byte("reasonix-history-cursor-v1"))
	rec = httptest.NewRecorder()
	s.history(rec, httptest.NewRequest(http.MethodGet, "/history?since=0&prefix="+hex.EncodeToString(seed[:]), nil))
	env = decodeHistoryDelta(t, rec)
	if env.Reset || env.Head != len(msgs) || len(env.Messages) != len(msgs) {
		t.Fatalf("delta from seed = reset %v head %d messages %d, want the full %d-item tail", env.Reset, env.Head, len(env.Messages), len(msgs))
	}
	var deltaMsgs []historyMessage
	for _, raw := range env.Messages {
		var m historyMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		deltaMsgs = append(deltaMsgs, m)
	}
	if !reflect.DeepEqual(msgs, deltaMsgs) {
		t.Fatal("delta items differ from the full array response")
	}

	// Stale prefix: the tl2649 semantics answer reset:true with the full list —
	// never an error, never a silent drop.
	rec = httptest.NewRecorder()
	s.history(rec, httptest.NewRequest(http.MethodGet, "/history?since=0&prefix="+strings.Repeat("0", 64), nil))
	env = decodeHistoryDelta(t, rec)
	if !env.Reset || len(env.Messages) != len(msgs) {
		t.Fatalf("stale prefix = reset %v messages %d, want a full-list reset", env.Reset, len(env.Messages))
	}
}

func waitForAsk(t *testing.T, asks <-chan event.Ask) event.Ask {
	t.Helper()
	select {
	case a := <-asks:
		return a
	case <-time.After(5 * time.Second):
		t.Fatal("ask not emitted")
		return event.Ask{}
	}
}

func answered(t *testing.T, s *Server, id, pick string) {
	t.Helper()
	body := fmt.Sprintf(`{"id":%q,"answers":[{"questionId":"q1","selected":[%q]}]}`, id, pick)
	rec := httptest.NewRecorder()
	s.answer(rec, httptest.NewRequest(http.MethodPost, "/answer", strings.NewReader(body)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST answer got %d %s", rec.Code, rec.Body.String())
	}
}

func parseHistoryCursor(t *testing.T, cursor string) (string, int, string) {
	t.Helper()
	parts := strings.Split(cursor, ":")
	if len(parts) != 3 {
		t.Fatalf("cursor %q want v1:<n>:<hex>", cursor)
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	return parts[0], n, parts[2]
}

func decodeHistoryDelta(t *testing.T, rec *httptest.ResponseRecorder) historyDeltaEnvelope {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("history delta: %d %s", rec.Code, rec.Body.String())
	}
	var env historyDeltaEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	return env
}
