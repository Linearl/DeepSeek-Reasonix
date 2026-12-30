package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// RequestIdentity keeps the stable connection key separate from the
// user-editable label and the selected wire protocol.
type RequestIdentity struct {
	Provider    string
	DisplayName string
	Protocol    string
}

// RequestFailure preserves connection identity for failures that happen before
// an HTTP status exists, while retaining the original error for classification.
type RequestFailure struct {
	Identity  RequestIdentity
	Operation string
	Err       error
}

func (e *RequestFailure) Error() string {
	return fmt.Sprintf("%s: %s: %v", ProviderDisplayLabel(e.Identity.Provider, e.Identity.DisplayName, e.Identity.Protocol), e.Operation, e.Err)
}

func (e *RequestFailure) Unwrap() error { return e.Err }

func ProtocolDisplayName(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "openai":
		return "Chat Completions"
	case "anthropic":
		return "Anthropic Messages"
	case "responses":
		return "Responses"
	case "dashscope-responses":
		return "DashScope Responses"
	default:
		return strings.TrimSpace(kind)
	}
}

func ProviderDisplayLabel(providerID, displayName, protocol string) string {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = strings.TrimSpace(providerID)
	}
	protocolName := ProtocolDisplayName(protocol)
	if name == "" {
		return protocolName
	}
	if protocolName == "" {
		return name
	}
	return name + " · " + protocolName
}

// FailureKindCancelled classifies a context cancellation: the caller stopped
// the request, so no provider failure exists to report. Surfaces check this
// kind instead of matching error text so a wrapped cancellation and a real
// provider failure can never be confused (task 340, upstream #10778).
const FailureKindCancelled = "cancelled"

// FailureDiagnostic contains safe classification only, never response bodies.
type FailureDiagnostic struct {
	Kind                string `json:"kind"`
	Status              int    `json:"status,omitempty"`
	TraceID             string `json:"traceId,omitempty"`
	ProviderID          string `json:"providerId,omitempty"`
	ProviderDisplayName string `json:"providerDisplayName,omitempty"`
	Protocol            string `json:"protocol,omitempty"`
	RequestPath         string `json:"requestPath,omitempty"`
}

// FailureDiagnosticDetail renders the safe operator fields shared by live and
// persisted failure notices. It intentionally excludes display identity and
// any request query or credentials.
func FailureDiagnosticDetail(d *FailureDiagnostic) string {
	if d == nil {
		return ""
	}
	detail := ""
	if d.ProviderID != "" {
		detail = "Connection ID: " + d.ProviderID
	}
	if d.RequestPath != "" {
		if detail != "" {
			detail += "\n"
		}
		detail += "Request path: " + d.RequestPath
	}
	return detail
}

func DiagnoseFailure(err error) *FailureDiagnostic {
	if err == nil {
		return nil
	}
	d := &FailureDiagnostic{Kind: "unknown"}
	var request *RequestFailure
	if errors.As(err, &request) {
		d.ProviderID = request.Identity.Provider
		d.ProviderDisplayName = request.Identity.DisplayName
		d.Protocol = request.Identity.Protocol
	}
	var quota *QuotaError
	if errors.As(err, &quota) {
		d.ProviderID = quota.Provider
		d.ProviderDisplayName = quota.ProviderDisplayName
		d.Protocol = quota.Protocol
	}
	var api *APIError
	if errors.As(err, &api) {
		d.Status = api.Status
		d.ProviderID = api.Provider
		d.ProviderDisplayName = api.ProviderDisplayName
		d.Protocol = api.Protocol
		if len(api.RequestPath) <= 512 && strings.HasPrefix(api.RequestPath, "/") {
			d.RequestPath = api.RequestPath
		}
		// Trace identifiers are opaque tokens, not arbitrary header text.
		if len(api.TraceID) <= 128 && strings.IndexFunc(api.TraceID, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.:", r))
		}) < 0 {
			d.TraceID = api.TraceID
		}
	}
	switch {
	case errors.Is(err, context.Canceled):
		d.Kind = FailureKindCancelled
	case AsRecoveryWaitExhausted(err) != nil:
		d.Kind = "recovery_wait_exhausted"
	case AsQuotaError(err) != nil:
		d.Kind = "quota"
		d.Status = AsQuotaError(err).Status
	case errors.As(err, new(*AuthError)):
		d.Kind = "auth"
		var auth *AuthError
		if errors.As(err, &auth) {
			d.Status = auth.Status
			d.ProviderID = auth.Provider
			d.ProviderDisplayName = auth.ProviderDisplayName
			d.Protocol = auth.Protocol
		}
	case AsContextLimitError(err) != nil || AsOutputLimitError(err) != nil:
		d.Kind = "limit"
	case AsReasoningReplayError(err) != nil:
		d.Kind = "protocol"
	case IsOpaqueBadRequest(err):
		d.Kind = "upstream_reason_missing"
	case AsRetryBudgetExhausted(err) != nil:
		// 任务1056: the terminal face of a budget-gated retry loop (wall-clock
		// or attempt cap spent) — classified BEFORE the generic "temporary"
		// retryable check so a caller can distinguish "the provider is
		// reachable but unreachable for N attempts" from "this one attempt
		// transiently failed" without parsing error text.
		d.Kind = "retry_budget_exhausted"
	case ClassifyRecovery(err).Retryable:
		d.Kind = "temporary"
	case api != nil && api.Status >= 400 && api.Status < 500:
		d.Kind = "request"
	}
	return d
}

// IsOpaqueBadRequest deliberately recognizes only empty/model-only 400 bodies.
// An unknown structured error may carry a useful reason and must not be guessed.
func IsOpaqueBadRequest(err error) bool {
	var api *APIError
	if !errors.As(err, &api) || api.Status != 400 {
		return false
	}
	if strings.TrimSpace(api.Body) == "" {
		return true
	}
	var object map[string]json.RawMessage
	if json.Unmarshal([]byte(api.Body), &object) != nil || object == nil {
		return false
	}
	for key := range object {
		if key != "model" {
			return false
		}
	}
	return true
}

// modelUnsupportedLead lists the phrasings that put the verdict before the
// word "model" ("Unsupported model mimo-v2.5"); everything else is the
// "model … <verdict>" shape, where a quoted model id sits between the two and
// only a pattern can bridge it ("The model 'gpt-x' does not exist").
var modelUnsupportedLead = []string{
	"unsupported model",
	"unknown model",
	"invalid model",
	"no such model",
	"model not found",
	"model_not_found",
	"is not a valid model",
}

// modelUnsupportedTail is anchored on "model" so an unrelated "not found"
// (endpoint, file) or "not supported" (a tool the model lacks) cannot inherit
// the meaning; the lazy window stops at the sentence end.
var modelUnsupportedTail = regexp.MustCompile(`(?i)\bmodels?\b[^.\n]{0,160}?\b(does not exist|not exist|not found|not supported|not available|no access|have access|decommissioned|deprecated|retired)\b`)

// modelOnlyMessage is Anthropic's whole not-found body for a model id: the
// message is just "model: <id>" with the verdict left to the error type, so
// the entire message has to be that shape — anything longer is a different
// complaint that happens to start with "model:".
var modelOnlyMessage = regexp.MustCompile(`^\s*models?\s*:\s*\S+\s*$`)

// ModelUnsupportedReason reports whether a server error message says the
// requested model is not served on this route — unsupported, not found,
// decommissioned, no access. It is a text heuristic over the server's own
// wording, so callers must still show that wording verbatim; it only selects
// the next step (switch model) and never replaces the reason.
func ModelUnsupportedReason(reason string) bool {
	if strings.TrimSpace(reason) == "" {
		return false
	}
	lower := strings.ToLower(reason)
	for _, phrase := range modelUnsupportedLead {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return modelUnsupportedTail.MatchString(lower) || modelOnlyMessage.MatchString(lower)
}
