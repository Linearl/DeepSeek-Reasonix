package control

import (
	"strings"
	"testing"

	"reasonix/internal/i18n"
	"reasonix/internal/provider"
)

// tl2609: on the request-shaped statuses (400/404/422) the server's own
// message must lead and the status-keyed category line must step back to a
// supplement. The regression being pinned: MiMo answered a retired model with
// `{"error":{"code":"400","message":"Unsupported model mimo-v2.5"}}` and the
// UI showed "Malformed request (HTTP 400): … This is likely a bug — please
// report it", folding the real cause into the details and sending the user to
// file a bug when the fix is switching models.
func TestExplainRequestBodyLeadsWithServerMessage(t *testing.T) {
	mimo := explainError(&provider.APIError{
		Provider: "mimo-token-plan-cn", ProviderDisplayName: "mimo-token-plan-cn", Protocol: "openai",
		Status:  400,
		Body:    `{"error":{"code":"400","message":"Unsupported model mimo-v2.5"}}`,
		TraceID: "trace-abc-123",
	})
	for _, want := range []string{"Unsupported model mimo-v2.5", i18n.M.ProviderErrModelUnsupported, "Trace ID: trace-abc-123"} {
		if !strings.Contains(mimo.Error(), want) {
			t.Errorf("400 unsupported model = %q, want it to contain %q", mimo.Error(), want)
		}
	}
	if strings.Contains(mimo.Error(), i18n.M.ProviderErrBadRequest) {
		t.Errorf("an unsupported model must drop the generic 400 category line: %q", mimo.Error())
	}
	if strings.Contains(mimo.Error(), "likely a bug") {
		t.Errorf("an unsupported model must not be presented as a Reasonix bug: %q", mimo.Error())
	}
	if head, step := strings.Index(mimo.Error(), "Unsupported model"), strings.Index(mimo.Error(), i18n.M.ProviderErrModelUnsupported); head < 0 || step < head {
		t.Errorf("the server message must lead and the switch-model step follow: %q", mimo.Error())
	}

	// OpenAI answers a nonexistent model with 404 + code model_not_found; the
	// endpoint category would send the user to fix the base URL.
	openAI404 := explainError(&provider.APIError{
		Provider: "oai", Status: 404,
		Body: `{"error":{"message":"The model 'gpt-4-32k' does not exist or you do not have access to it.","type":"invalid_request_error","code":"model_not_found"}}`,
	})
	if !strings.Contains(openAI404.Error(), "does not exist") || !strings.Contains(openAI404.Error(), i18n.M.ProviderErrModelUnsupported) {
		t.Errorf("404 model_not_found = %q, want the server reason plus the switch-model step", openAI404.Error())
	}
	if strings.Contains(openAI404.Error(), i18n.M.ProviderErrNotFound) {
		t.Errorf("a model-shaped 404 must drop the endpoint category line: %q", openAI404.Error())
	}

	// MiniMax wraps the same failure in its base_resp envelope.
	miniMax := explainError(&provider.APIError{
		Provider: "minimax-cn", Status: 400,
		Body: `{"base_resp":{"status_code":2013,"status_msg":"invalid model: abab6.5s-chat"}}`,
	})
	if !strings.Contains(miniMax.Error(), "invalid model: abab6.5s-chat") || !strings.Contains(miniMax.Error(), i18n.M.ProviderErrModelUnsupported) {
		t.Errorf("MiniMax base_resp invalid model = %q, want the status_msg plus the switch-model step", miniMax.Error())
	}

	// A readable body that is not about the model keeps the category line —
	// but as the supplement, under the server's reason.
	temperature := explainError(&provider.APIError{
		Provider: "glm", Status: 400,
		Body: `{"error":{"message":"Invalid type for field 'temperature': expected number"}}`,
	})
	if !strings.Contains(temperature.Error(), "Invalid type for field 'temperature'") || !strings.Contains(temperature.Error(), i18n.M.ProviderErrBadRequest) {
		t.Errorf("400 with a plain body = %q, want the server reason and the 400 category", temperature.Error())
	}
	if head, cat := strings.Index(temperature.Error(), "Invalid type for field"), strings.Index(temperature.Error(), i18n.M.ProviderErrBadRequest); head < 0 || cat < head {
		t.Errorf("the server reason must lead with the category as supplement: %q", temperature.Error())
	}
}

// tl2609 acceptance: when the server body is unreadable — empty, non-JSON,
// JSON without a message field — the generic category copy stays in front, and
// every displayed body is clamped so no unbounded dump reaches the UI.
func TestExplainRequestUnreadableBodyFallsBackToCategory(t *testing.T) {
	empty := explainError(&provider.APIError{Provider: "relay", Status: 400})
	if !strings.Contains(empty.Error(), i18n.M.ProviderErrReasonMissing) {
		t.Errorf("400 with an empty body = %q, want the generic reason-missing copy", empty.Error())
	}

	nonJSON := explainError(&provider.APIError{Provider: "relay", Status: 400, Body: "GatewayError: upstream protocol violation — " + strings.Repeat("x", 2000)})
	if !strings.Contains(nonJSON.Error(), i18n.M.ProviderErrBadRequest) || !strings.Contains(nonJSON.Error(), "GatewayError") {
		t.Errorf("400 with a non-JSON body = %q, want the category copy plus the clamped body", nonJSON.Error())
	}
	if cat, body := strings.Index(nonJSON.Error(), i18n.M.ProviderErrBadRequest), strings.Index(nonJSON.Error(), "GatewayError"); body < cat {
		t.Errorf("an unreadable body must stay behind the category copy: %q", nonJSON.Error())
	}
	if strings.Contains(nonJSON.Error(), strings.Repeat("x", 801)) {
		t.Errorf("the raw body must be clamped: %q", nonJSON.Error())
	}

	noMessage := explainError(&provider.APIError{Provider: "relay", Status: 422, Body: `{"error":{"code":"1261","param":"tools[0]"}}`})
	if !strings.Contains(noMessage.Error(), i18n.M.ProviderErrUnprocessable) || !strings.Contains(noMessage.Error(), "1261") {
		t.Errorf("422 without a message field = %q, want the category copy plus the raw diagnostic", noMessage.Error())
	}
	if cat, body := strings.Index(noMessage.Error(), i18n.M.ProviderErrUnprocessable), strings.Index(noMessage.Error(), "1261"); body < cat {
		t.Errorf("a body without a message field must stay behind the category copy: %q", noMessage.Error())
	}

	// An oversized but readable message is promoted truncated — no unclamped
	// dump, no crash, and the tail of the original never appears.
	oversized := explainError(&provider.APIError{Provider: "relay", Status: 400, Body: `{"error":{"message":"` + strings.Repeat("a", 5000) + `END"}}`})
	if !strings.Contains(oversized.Error(), strings.Repeat("a", 800)+"…") {
		t.Errorf("an oversized message must be clamped to 800 runes: %q", oversized.Error())
	}
	if strings.Contains(oversized.Error(), strings.Repeat("a", 801)) || strings.Contains(oversized.Error(), "END") {
		t.Errorf("the oversized message leaked past the clamp: %q", oversized.Error())
	}
}

func TestProviderStructuredReasonReadsServerMessageField(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"empty", "", ""},
		{"non-JSON", "upstream exploded", ""},
		{"openai shape", `{"error":{"message":"Unsupported model mimo-v2.5","code":"400"}}`, "Unsupported model mimo-v2.5"},
		{"minimax envelope", `{"base_resp":{"status_code":2013,"status_msg":"invalid model"}}`, "invalid model"},
		{"whitespace-only message", `{"error":{"message":"   "}}`, ""},
		{"message is trimmed", `{"error":{"message":"  padded  "}}`, "padded"},
		{"json without message", `{"error":{"code":"1261"}}`, ""},
		{"message wins over status_msg", `{"error":{"message":"m"},"base_resp":{"status_msg":"s"}}`, "m"},
	}
	for _, c := range cases {
		if got := providerStructuredReason(c.body); got != c.want {
			t.Errorf("%s: providerStructuredReason(%q) = %q, want %q", c.name, c.body, got, c.want)
		}
	}
	if got := providerStructuredReason(`{"error":{"message":"` + strings.Repeat("a", 900) + `"}}`); got != strings.Repeat("a", 800)+"…" {
		t.Errorf("an oversized message must clamp to 800 runes + ellipsis, got %d runes", len([]rune(got)))
	}
}
