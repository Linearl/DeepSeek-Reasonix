package main

import (
	"errors"
	"strings"

	"reasonix/internal/control"
)

// bound command surface (frontend → controller)
// Each method guards on a nil controller so a pre-startup or failed-build call is
// a no-op, never a panic.



var errEmptyTurnInput = errors.New("message cannot be empty")

func validateTurnInput(input string) error {
	if strings.TrimSpace(input) == "" {
		return errEmptyTurnInput
	}
	return nil
}

























// InvocationRequest is the Wails-bound form of a composer invocation entity.
type InvocationRequest struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Offset int    `json:"offset"`
}

func controlInvocationRequests(invocations []InvocationRequest) []control.InvocationRequest {
	out := make([]control.InvocationRequest, 0, len(invocations))
	for _, invocation := range invocations {
		out = append(out, control.InvocationRequest{
			Name: invocation.Name, Kind: invocation.Kind, Offset: invocation.Offset,
		})
	}
	return out
}



func validateInvocationTurnInput(input string, invocations []InvocationRequest) error {
	// A skill-only turn legitimately has no explicit task: the resolved
	// invocation content becomes the provider input. Without an invocation,
	// keep the same empty-input protection as every other submit path.
	if len(invocations) > 0 {
		return nil
	}
	return validateTurnInput(input)
}















// controllerFamilyForLog names the controller family for degradation logs
// WITHOUT deriving any value from the controller: tl1999 (CodeQL
// go/clear-text-logging #347) — the whole controller object graph counts as
// sensitive-carrying for that query (CleartextLoggingCustomizations.qll
// StructPasswordFieldSource + the "tainted write taints the entire struct"
// propagation step), and fmt.Sprintf taints through regardless of the %T
// verb, so even a type-name-only reference poisons the logging call. The
// no-binding type switch below produces string LITERALS only; nothing flows
// from ctrl into the result.
//
// Diagnostic tradeoff vs the old fmt.Sprintf("%T", ctrl): the exact dynamic
// type name is gone. Operationally the loss is nil — the standard
// *control.Controller implements CancelStop (internal/control/
// stop_escalation.go) and never reaches this fallback, so the actionable
// distinction is exactly the three families kept here.
func controllerFamilyForLog(ctrl control.SessionAPI) string {
	switch ctrl.(type) {
	case nil:
		return "session_api_nil"
	case *control.Controller:
		return "control_controller"
	default:
		return "session_api_other"
	}
}

// CancelTabResult reports what a session-level stop actually did, so the
// frontend can distinguish "cancelled here", "another process owns the turn"
// and "nothing was running" instead of showing a blanket failure.
type CancelTabResult struct {
	TabID          string `json:"tabId"`
	Cancelled      bool   `json:"cancelled"`
	OwnerElsewhere bool   `json:"ownerElsewhere"`
	NoRunningTurn  bool   `json:"noRunningTurn"`
}











// activeMCPRuntime snapshots the complete target of a Wails MCP action in one
// critical section. MCP operations may outlive a frontend tab switch; carrying
// the invoking workspace root prevents config/authorization reads from drifting to the
// newly active tab while controller calls still target the original runtime.
// mcpAppsSandboxAvailable reports whether Desktop may declare the Apps
// capability profile for newly acquired shared hosts.
