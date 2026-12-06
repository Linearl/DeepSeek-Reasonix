package main

import (
	"context"

	"reasonix/internal/control"
)

// ExtensionActionView is the JSON twin of control.ExtensionActionView for the
// desktop frontend: one handshake-declared extension UI action. Description
// carries the control view's Label — the protocol declares a single
// human-readable label per action, so the frontend shows it as the action's
// description line. Slash is the public invocation name, "/<plugin>:<action>".
type ExtensionActionView struct {
	Plugin      string `json:"plugin"`
	Action      string `json:"action"`
	Slash       string `json:"slash"`
	Description string `json:"description,omitempty"`
}

// extensionFormSubmitter is the slice of *control.Controller that delivers a
// form surface's values back to the owning sidecar. control.SessionAPI does
// not expose SubmitExtensionForm yet (stage 8a added it to the concrete
// controller only; the Capabilities port carries just ExtensionActions and
// InvokeExtensionAction), so the desktop binding asserts it locally, mirroring
// cancelJobForController's CancelJob assertion. If the port grows the method,
// this alias can go away.
type extensionFormSubmitter interface {
	SubmitExtensionForm(ctx context.Context, pluginID, surfaceID string, values map[string]any) error
}

// extensionActionsForCtrl maps the control port's action views to their JSON
// twins. Nil controller → empty, so the palette simply shows no extension
// group while a tab's runtime is still starting.
func extensionActionsForCtrl(ctrl control.SessionAPI) []ExtensionActionView {
	out := []ExtensionActionView{}
	if ctrl == nil {
		return out
	}
	for _, action := range ctrl.ExtensionActions() {
		out = append(out, ExtensionActionView{
			Plugin:      action.PluginID,
			Action:      action.ActionID,
			Slash:       action.Slash,
			Description: action.Label,
		})
	}
	return out
}








