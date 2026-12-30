package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestFailureDiagnosticOpaqueAndSafe(t *testing.T) {
	for _, body := range []string{"", `{}`, `{"model":"anything"}`} {
		d := DiagnoseFailure(&APIError{Status: 400, Body: body, TraceID: "trace_123"})
		if d.Kind != "upstream_reason_missing" || d.Status != 400 || d.TraceID != "trace_123" {
			t.Fatalf("diagnostic=%+v", d)
		}
	}
	e := &APIError{Status: 400, Body: `{"error":{"message":"invalid temperature"},"request":{"reasoning":"private"}}`, TraceID: "https://billing.invalid/private"}
	d := DiagnoseFailure(e)
	b, _ := json.Marshal(d)
	if d.Kind != "request" || strings.Contains(string(b), "private") || strings.Contains(string(b), "billing") {
		t.Fatalf("unsafe diagnostic: %s", b)
	}
	if DiagnoseFailure(nil) != nil {
		t.Fatal("nil error diagnostic")
	}
}

func TestFailureDiagnosticKeepsDisplayAndStableIdentitySeparate(t *testing.T) {
	err := &APIError{Provider: "deepseek-anthropic", ProviderDisplayName: "Deepseek2", Protocol: "openai", Status: 404, RequestPath: "/anthropic/v1/chat/completions"}
	d := DiagnoseFailure(err)
	if d.ProviderID != "deepseek-anthropic" || d.ProviderDisplayName != "Deepseek2" || d.Protocol != "openai" || d.Status != 404 || d.RequestPath != "/anthropic/v1/chat/completions" {
		t.Fatalf("diagnostic = %+v", d)
	}
	if got := err.Error(); got != "Deepseek2 · Chat Completions: status 404" {
		t.Fatalf("display error = %q", got)
	}
}

func TestRequestFailureKeepsDisplayAndStableIdentitySeparate(t *testing.T) {
	cause := errors.New("invalid request URL")
	err := &RequestFailure{
		Identity:  RequestIdentity{Provider: "deepseek-anthropic", DisplayName: "Deepseek2", Protocol: "openai"},
		Operation: "build request",
		Err:       cause,
	}
	d := DiagnoseFailure(err)
	if d.ProviderID != "deepseek-anthropic" || d.ProviderDisplayName != "Deepseek2" || d.Protocol != "openai" {
		t.Fatalf("diagnostic identity = %+v", d)
	}
	if !errors.Is(err, cause) || strings.Contains(err.Error(), "deepseek-anthropic") || !strings.Contains(err.Error(), "Deepseek2 · Chat Completions") {
		t.Fatalf("request error did not preserve cause and display identity: %v", err)
	}
}

func TestFailureDiagnosticDetailUsesOnlySafeOperatorFields(t *testing.T) {
	diagnostic := &FailureDiagnostic{
		ProviderID:          "deepseek-anthropic",
		ProviderDisplayName: "Deepseek2",
		Protocol:            "openai",
		RequestPath:         "/anthropic/v1/chat/completions",
		TraceID:             "trace-secret",
	}
	if got, want := FailureDiagnosticDetail(diagnostic), "Connection ID: deepseek-anthropic\nRequest path: /anthropic/v1/chat/completions"; got != want {
		t.Fatalf("FailureDiagnosticDetail() = %q, want %q", got, want)
	}
}

func TestInterruptedTurnRecoveryOptionalFieldsRemainBackwardCompatible(t *testing.T) {
	type legacyRecovery struct {
		Pending          bool     `json:"pending,omitempty"`
		InterruptedTools []string `json:"interrupted_tools,omitempty"`
	}
	current := InterruptedTurnRecovery{
		TerminalStatus: "failed", FailureDiagnostic: &FailureDiagnostic{Kind: "request", Status: 404},
		Pending: true, InterruptedTools: []string{"bash"},
	}
	raw, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	var legacy legacyRecovery
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatalf("legacy reader rejected optional fields: %v", err)
	}
	if !legacy.Pending || len(legacy.InterruptedTools) != 1 || legacy.InterruptedTools[0] != "bash" {
		t.Fatalf("legacy fields lost: %+v", legacy)
	}
	var old InterruptedTurnRecovery
	if err := json.Unmarshal([]byte(`{"pending":true,"interrupted_tools":["bash"]}`), &old); err != nil {
		t.Fatalf("current reader rejected legacy record: %v", err)
	}
	if old.TerminalStatus != "" || old.FailureDiagnostic != nil || !old.Pending {
		t.Fatalf("legacy defaults changed: %+v", old)
	}
}
func TestSearchStatusStaysOutsideReplay(t *testing.T) {
	raw := json.RawMessage(`{"type":"web_search_call","id":"s","status":"completed","opaque":"proof"}`)
	call := ServerSearchCall{ID: "s", Raw: raw}
	merged := MergeServerSearch(nil, call)
	if merged[0].SourcesStatus != SourcesNotProvided {
		t.Fatal(merged)
	}
	original := []Message{{Role: RoleAssistant, ServerSearch: merged}}
	model := ModelMessages(original)
	if model[0].ServerSearch[0].SourcesStatus != "" || string(model[0].ServerSearch[0].Raw) != string(raw) {
		t.Fatal("presentation contaminated replay")
	}
	if original[0].ServerSearch[0].SourcesStatus != SourcesNotProvided || ProjectionMessages(original)[0].ServerSearch[0].SourcesStatus != SourcesNotProvided {
		t.Fatal("lost stored display status")
	}
	if ServerSearchSourcesStatus(ServerSearchCall{}) != "" {
		t.Fatal("inferred missing from legacy record")
	}
	if ServerSearchSourcesStatus(ServerSearchCall{Raw: json.RawMessage(`{"type":"web_search_tool_result_error"}`)}) != "" {
		t.Fatal("error classified as search success")
	}
	if ServerSearchSourcesStatus(ServerSearchCall{Results: []ServerSearchHit{{URL: "https://example.com"}}}) != SourcesAvailable {
		t.Fatal("valid source missing")
	}
}

// Task 340 (upstream #10778): surfaces branch on the named cancelled kind, not
// error text, so a wrapped cancellation and a real provider failure can never
// be confused - a user stop shows only the interrupted notice, any other
// terminal error keeps its provider failure visible.
func TestFailureKindCancelledCoversWrappedCancellationOnly(t *testing.T) {
	if d := DiagnoseFailure(context.Canceled); d.Kind != FailureKindCancelled {
		t.Fatalf("cancellation kind = %q, want %q", d.Kind, FailureKindCancelled)
	}
	wrapped := fmt.Errorf("stream: %w", context.Canceled)
	if d := DiagnoseFailure(wrapped); d.Kind != FailureKindCancelled {
		t.Fatalf("wrapped cancellation kind = %q, want %q", d.Kind, FailureKindCancelled)
	}
	if d := DiagnoseFailure(&APIError{Status: 402}); d.Kind == FailureKindCancelled {
		t.Fatal("a provider HTTP failure must not classify as cancelled")
	}
	if FailureKindCancelled != "cancelled" {
		t.Fatalf("FailureKindCancelled = %q, wire contract is %q", FailureKindCancelled, "cancelled")
	}
}

// tl2609: ModelUnsupportedReason picks the next step (switch model) for the
// wordings providers actually send when the requested model is not served on
// the connection. It must stay a narrow heuristic: an unrelated "not found"
// (endpoint, file) or a rate limit must not inherit the switch-model step.
func TestModelUnsupportedReasonMatchesProviderWording(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"Unsupported model mimo-v2.5", true},
		{"Unknown model 'gpt-x'", true},
		{"invalid model: abab6.5s-chat", true},
		{"no such model: foo", true},
		{"model not found", true},
		{"model_not_found", true},
		{"The requested model is not a valid model id", true},
		{"The model 'gpt-4-32k' does not exist or you do not have access to it.", true},
		{"Model claude-3-opus has been decommissioned; use claude-sonnet-4.", true},
		{"model: claude-3-5-sonnet-20241022", true},
		{"", false},
		{"   ", false},
		{"Rate limit reached for requests", false},
		{"Invalid URL (POST /v1/chat/completions2)", false},
		{"no available channel for model claude-fable-5 in group default", false},
		{"file /data/x.json not found", false},
		{"This model's maximum context length is 65536 tokens.", false},
		{"Invalid stream parameter: stream_options", false},
		{"Tool 197 function has invalid 'parameters' schema", false},
		{"model: claude-x please check the request", false},
	}
	for _, c := range cases {
		if got := ModelUnsupportedReason(c.text); got != c.want {
			t.Errorf("ModelUnsupportedReason(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}
