package responses

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/provider"
)

func ioReadAll(r *http.Request) ([]byte, error) {
	return io.ReadAll(r.Body)
}

// tl2500: OpenAI's official Responses endpoint rejects a synthesized input
// reasoning item without a `summary` field ("Missing required parameter:
// 'input[2].summary'"). The item the server itself emitted during the stream
// is the shape it accepts, so the round trip must replay it verbatim.
// Mode is forced stateless because that is the full replay path
// (previous_response_id lost after restart, compaction, retry).
//
// Three server shapes are covered:
//   - "shell":   "summary":[] — the documented shape for models without summaries
//   - "text":    summary carries summary_text entries
//   - "nosummary": no `summary` key at all — a defensive shape; the provider
//     must still preserve the server item verbatim instead of falling back to
//     a synthesized reasoning item built from the delta text.

type reasoningSummaryShape int

const (
	summaryShapeShell reasoningSummaryShape = iota
	summaryShapeText
	summaryShapeNone
)

func openAIReasoningStreamEvents(shape reasoningSummaryShape, summaryText string) []string {
	return openAIReasoningStreamEventsIDs(shape, summaryText, "rs_1", "call_1")
}

func openAIReasoningStreamEventsIDs(shape reasoningSummaryShape, summaryText, reasoningID, callID string) []string {
	summaryField := ""
	switch shape {
	case summaryShapeShell:
		summaryField = `"summary":[],`
	case summaryShapeText:
		summaryField = `"summary":[{"type":"summary_text","text":` + jsonQuote(summaryText) + `}],`
	case summaryShapeNone:
		summaryField = ""
	}
	return []string{
		`{"type":"response.output_item.added","item":{"id":"` + reasoningID + `","type":"reasoning","status":"in_progress","summary":[]}}`,
		`{"type":"response.reasoning_summary_text.delta","item_id":"` + reasoningID + `","content_index":0,"delta":"hidden think"}`,
		`{"type":"response.output_item.done","item":{"id":"` + reasoningID + `","type":"reasoning","status":"completed",` + summaryField + `"content":null}}`,
		`{"type":"response.output_item.added","item":{"id":"fc_` + callID + `","type":"function_call","status":"in_progress","call_id":"` + callID + `","name":"lookup"}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"fc_` + callID + `","delta":"{}"}`,
		`{"type":"response.output_item.done","item":{"id":"fc_` + callID + `","type":"function_call","status":"completed","call_id":"` + callID + `","name":"lookup","arguments":"{}"}}`,
		`{"type":"response.completed","response":{"id":"resp_1","output":[{"id":"` + reasoningID + `","type":"reasoning","status":"completed",` + summaryField + `"content":null},{"id":"fc_` + callID + `","type":"function_call","status":"completed","call_id":"` + callID + `","name":"lookup","arguments":"{}"}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
	}
}

func jsonQuote(text string) string {
	encoded, _ := json.Marshal(text)
	return string(encoded)
}

func writeCompletedResponse(w http.ResponseWriter) {
	writeEvents(w, `{"type":"response.completed","response":{"id":"resp_2","output":[],"usage":{"input_tokens":12,"output_tokens":3,"total_tokens":15}}}`)
}

func collectOpenAIReasoningTurn(t *testing.T, url string) ([]json.RawMessage, string, []provider.ToolCall) {
	t.Helper()
	p := New(Config{Name: "openai", APIKey: "key", BaseURL: url, Model: "gpt-6-luna", Mode: "stateless"})
	chunks := collect(t, p, provider.Request{Messages: []provider.Message{{Role: provider.RoleUser, Content: "hi"}}})
	var items []json.RawMessage
	var toolCalls []provider.ToolCall
	var reasoning strings.Builder
	for _, chunk := range chunks {
		switch chunk.Type {
		case provider.ChunkResponsesItem:
			items = append(items, chunk.ResponsesItem)
		case provider.ChunkToolCall:
			if chunk.ToolCall != nil && chunk.ToolCall.Name != "" {
				toolCalls = append(toolCalls, *chunk.ToolCall)
			}
		case provider.ChunkReasoning:
			reasoning.WriteString(chunk.Text)
		}
	}
	if len(items) == 0 {
		t.Fatalf("no reasoning item replayed from stream")
	}
	return items, reasoning.String(), toolCalls
}

// TestOpenAIResponsesReasoningSummaryShellRoundTrip is the reproduction case
// for the documented server shape: the reasoning item carries an empty
// `summary` array, and the next request must carry that same item — the
// `summary` key present — or api.openai.com rejects the request with a 400.
func TestOpenAIResponsesReasoningSummaryShellRoundTrip(t *testing.T) {
	var mu sync.Mutex
	secondBody := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen := secondBody != ""
		mu.Unlock()
		if seen {
			raw, _ := ioReadAll(r)
			mu.Lock()
			secondBody = string(raw)
			mu.Unlock()
			writeCompletedResponse(w)
			return
		}
		writeEvents(w, openAIReasoningStreamEvents(summaryShapeShell, "")...)
	}))
	defer server.Close()

	items, reasoning, toolCalls := collectOpenAIReasoningTurn(t, server.URL)
	mu.Lock()
	secondBody = "pending"
	mu.Unlock()
	_ = collect(t, New(Config{Name: "openai", APIKey: "key", BaseURL: server.URL, Model: "gpt-6-luna", Mode: "stateless"}), provider.Request{Messages: []provider.Message{
		{Role: provider.RoleUser, Content: "hi"},
		{Role: provider.RoleAssistant, Content: "", ReasoningContent: reasoning, ReasoningID: "rs_1", ReasoningStatus: "completed", ResponsesItems: items, ToolCalls: toolCalls},
		{Role: provider.RoleTool, ToolCallID: "call_1", Content: "result"},
	}})

	mu.Lock()
	body := secondBody
	mu.Unlock()
	if body == "pending" || body == "" {
		t.Fatalf("second request never reached the server")
	}
	var payload struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("second request body: %v\n%s", err, body)
	}
	found := 0
	for _, item := range payload.Input {
		var header struct {
			Type    string           `json:"type"`
			ID      string           `json:"id"`
			Status  string           `json:"status"`
			Summary *json.RawMessage `json:"summary"`
		}
		if json.Unmarshal(item, &header) != nil || header.Type != "reasoning" {
			continue
		}
		found++
		if header.Summary == nil {
			t.Fatalf("reasoning item in next request lost the summary field (OpenAI rejects with input[N].summary 400): %s", item)
		}
		if header.ID != "rs_1" || header.Status != "completed" {
			t.Fatalf("reasoning item round trip altered id/status: %s", item)
		}
	}
	if found != 1 {
		t.Fatalf("expected exactly one reasoning item in next request, got %d\n%s", found, body)
	}
}

// Acceptance round-trip assertion: a reasoning item whose summary list carries
// text must reach the next request's input verbatim — not dropped, not
// altered, and without a second synthesized reasoning copy.
func TestOpenAIResponsesReasoningSummaryValueRoundTrip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeEvents(w, openAIReasoningStreamEvents(summaryShapeText, "step one: parse input")...)
	}))
	defer server.Close()

	items, _, _ := collectOpenAIReasoningTurn(t, server.URL)
	input := messagesToInput([]provider.Message{
		{Role: provider.RoleUser, Content: "hi"},
		{Role: provider.RoleAssistant, Content: "answer", ReasoningContent: "hidden think", ReasoningID: "rs_1", ReasoningStatus: "completed", ResponsesItems: items},
	}, false, false, false)
	encoded, _ := json.Marshal(input)
	count := 0
	for _, item := range input {
		if item["type"] != "reasoning" {
			continue
		}
		count++
		summaryField, _ := item["summary"].([]any)
		if len(summaryField) != 1 {
			t.Fatalf("summary list not preserved verbatim: %v", item["summary"])
		}
		first, _ := summaryField[0].(map[string]any)
		if first["type"] != "summary_text" || first["text"] != "step one: parse input" {
			t.Fatalf("summary text altered: %v", first)
		}
		if item["id"] != "rs_1" || item["status"] != "completed" {
			t.Fatalf("id/status altered: %v", item)
		}
	}
	if count != 1 {
		t.Fatalf("reasoning item count=%d replay=%s", count, encoded)
	}
	if strings.Count(string(encoded), `"type":"reasoning"`) != 1 {
		t.Fatalf("synthesized reasoning copy duplicated the provider item: %s", encoded)
	}
}

// Acceptance: the official OpenAI host must be classified as a vendor whose
// Responses endpoint requires the summary field, and the synthesized fallback
// for histories without raw reasoning items must then produce a summary.
func TestOpenAIVendorSummaryRequiredFallbackForSynthesizedReasoning(t *testing.T) {
	if got := DetectVendor("https://api.openai.com/v1"); got != "openai" {
		t.Fatalf("DetectVendor = %q, want openai", got)
	}
	caps := capabilitiesFor(DetectVendor("https://api.openai.com/v1"))
	if !caps.summaryRequired {
		t.Fatalf("capabilitiesFor(openai).summaryRequired = false, want true")
	}
	input := messagesToInput([]provider.Message{
		{Role: provider.RoleUser, Content: "hi"},
		{Role: provider.RoleAssistant, Content: "answer", ReasoningContent: "hidden think", ReasoningID: "rs_1", ReasoningStatus: "completed"},
	}, false, false, caps.summaryRequired)
	count := 0
	for _, rawItem := range input {
		// Normalize through JSON: synthesized items hold native Go values
		// ([]map[string]string), replayed items hold decoded []any.
		encoded, _ := json.Marshal(rawItem)
		var item map[string]any
		_ = json.Unmarshal(encoded, &item)
		if item["type"] != "reasoning" {
			continue
		}
		count++
		summaryField, _ := item["summary"].([]any)
		if len(summaryField) != 1 {
			t.Fatalf("synthesized reasoning item missing summary for openai vendor: %v", item)
		}
		first, _ := summaryField[0].(map[string]any)
		if first["type"] != "summary_text" || first["text"] != "hidden think" {
			t.Fatalf("synthesized summary altered: %v", first)
		}
		if item["id"] != "rs_1" || item["status"] != "completed" {
			t.Fatalf("synthesized item lost id/status: %v", item)
		}
	}
	if count != 1 {
		t.Fatalf("expected one synthesized reasoning item, got %d", count)
	}
	// A legacy no-raw history on a vendor that does not demand summary keeps
	// the old shape (no summary field) — the capability stays vendor-scoped.
	plain := messagesToInput([]provider.Message{
		{Role: provider.RoleAssistant, Content: "answer", ReasoningContent: "hidden think"},
	}, false, false, false)
	for _, rawItem := range plain {
		encoded, _ := json.Marshal(rawItem)
		var item map[string]any
		_ = json.Unmarshal(encoded, &item)
		if item["type"] != "reasoning" {
			continue
		}
		if _, ok := item["summary"]; ok {
			t.Fatalf("summary leaked to a vendor that does not require it: %v", item)
		}
	}
}

// On a summary-required endpoint a stored empty-shell reasoning item (no
// summary key) is NOT replayed — the shell lacks the required field — and the
// synthesized item carries the summary instead.
func TestSummaryRequiredEndpointFallsBackToSynthesizedItemForEmptyShell(t *testing.T) {
	shell := json.RawMessage(`{"id":"rs_1","type":"reasoning","status":"completed","content":null}`)
	input := messagesToInput([]provider.Message{
		{Role: provider.RoleAssistant, Content: "answer", ReasoningContent: "hidden think", ReasoningID: "rs_1", ReasoningStatus: "completed", ResponsesItems: []json.RawMessage{shell}},
	}, false, false, true)
	count := 0
	for _, rawItem := range input {
		encoded, _ := json.Marshal(rawItem)
		var item map[string]any
		_ = json.Unmarshal(encoded, &item)
		if item["type"] != "reasoning" {
			continue
		}
		count++
		if item["id"] != "rs_1" || item["status"] != "completed" {
			t.Fatalf("synthesized item lost id/status: %v", item)
		}
		summaryField, _ := item["summary"].([]any)
		if len(summaryField) != 1 {
			t.Fatalf("empty-shell replay must fall back to a summary-carrying item on summary-required endpoints: %v", item)
		}
		content, _ := item["content"].([]any)
		if len(content) != 1 {
			t.Fatalf("synthesized item lost reasoning content: %v", item)
		}
	}
	if count != 1 {
		t.Fatalf("expected one reasoning item, got %d", count)
	}
}

// Defensive shape: a server that emits the reasoning item with no `summary`
// key at all must still have that exact item replayed — a fallback to the
// synthesized reasoning item (built from the delta text, content form) would
// diverge from the server's own item and is what produced the tl2500 400.
func TestOpenAIResponsesReasoningItemRoundTripsVerbatimWithoutSummaryKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeEvents(w, openAIReasoningStreamEvents(summaryShapeNone, "")...)
	}))
	defer server.Close()

	items, _, _ := collectOpenAIReasoningTurn(t, server.URL)
	input := messagesToInput([]provider.Message{
		{Role: provider.RoleUser, Content: "hi"},
		{Role: provider.RoleAssistant, Content: "answer", ReasoningContent: "hidden think", ReasoningID: "rs_1", ReasoningStatus: "completed", ResponsesItems: items},
	}, false, false, false)
	count := 0
	for _, item := range input {
		if item["type"] != "reasoning" {
			continue
		}
		count++
		if item["id"] != "rs_1" || item["status"] != "completed" {
			t.Fatalf("reasoning item not replayed verbatim: %v", item)
		}
		if _, hasContent := item["content"]; hasContent {
			if contentList, ok := item["content"].([]any); ok && len(contentList) > 0 {
				t.Fatalf("synthesized reasoning content diverged from the server item: %v", item)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected the server reasoning item to be replayed once, got %d", count)
	}
}

// Acceptance-1 equivalent (no live key): a three-turn tool loop against a
// mock of the official stream shape — every turn's request must carry the
// previous turns' reasoning items legally (server shape preserved, no
// synthesized summary-less item), which is what api.openai.com rejects with
// input[N].summary. Turn N reuses the accumulated history through a fresh
// client instance, the restart/compaction replay path.
func TestOpenAIResponsesThreeTurnLoopNeverDropsReasoningItems(t *testing.T) {
	var mu sync.Mutex
	turn := 0
	requests := map[int]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := ioReadAll(r)
		mu.Lock()
		n := turn
		turn++
		mu.Unlock()
		requests[n] = string(raw)
		id := fmt.Sprintf("rs_%d", n)
		writeEvents(w, openAIReasoningStreamEventsIDs(summaryShapeText, "turn think", id, fmt.Sprintf("call_%d", n))...)
	}))
	defer server.Close()

	messages := []provider.Message{{Role: provider.RoleUser, Content: "hi"}}
	for i := 0; i < 3; i++ {
		// Fresh client per turn models restart / tab reload: no
		// previous_response_id, full-history replay through messagesToInput.
		p := New(Config{Name: "openai", APIKey: "key", BaseURL: server.URL, Model: "gpt-6-luna", Mode: "stateless"})
		chunks := collect(t, p, provider.Request{Messages: messages})
		var items []json.RawMessage
		var calls []provider.ToolCall
		var reasoning strings.Builder
		for _, chunk := range chunks {
			switch chunk.Type {
			case provider.ChunkResponsesItem:
				items = append(items, chunk.ResponsesItem)
			case provider.ChunkToolCall:
				if chunk.ToolCall != nil && chunk.ToolCall.Name != "" {
					calls = append(calls, *chunk.ToolCall)
				}
			case provider.ChunkReasoning:
				reasoning.WriteString(chunk.Text)
			}
		}
		if len(items) == 0 {
			t.Fatalf("turn %d: no reasoning item captured", i)
		}
		messages = append(messages, provider.Message{
			Role: provider.RoleAssistant, Content: "answer", ReasoningContent: reasoning.String(),
			ReasoningID: fmt.Sprintf("rs_%d", i), ReasoningStatus: "completed", ResponsesItems: items, ToolCalls: calls,
		}, provider.Message{Role: provider.RoleTool, ToolCallID: fmt.Sprintf("call_%d", i), Content: "result"})
	}

	// Turn n's request replays the n accumulated server reasoning items: all
	// verbatim (rs_0..rs_{n-1}, completed, summary intact) and never a
	// synthesized summary-less copy.
	for n := 1; n < 3; n++ {
		body := requests[n]
		var payload struct {
			Input []json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Fatalf("turn %d body: %v", n, err)
		}
		seen := map[string]bool{}
		for _, item := range payload.Input {
			var header struct {
				Type   string `json:"type"`
				ID     string `json:"id"`
				Status string `json:"status"`
			}
			if json.Unmarshal(item, &header) != nil || header.Type != "reasoning" {
				continue
			}
			seen[header.ID] = true
			if header.Status != "completed" {
				t.Fatalf("turn %d: reasoning item altered: %s", n, item)
			}
			if !strings.Contains(string(item), `"summary"`) {
				t.Fatalf("turn %d: reasoning item lost the summary field (official endpoint 400): %s", n, item)
			}
		}
		for i := 0; i < n; i++ {
			if !seen[fmt.Sprintf("rs_%d", i)] {
				t.Fatalf("turn %d: reasoning item rs_%d missing from replay\n%s", n, i, body)
			}
		}
		if len(seen) != n {
			t.Fatalf("turn %d: unexpected reasoning item count %d\n%s", n, len(seen), body)
		}
	}
}
