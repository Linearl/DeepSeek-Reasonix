package main

import (
	"errors"
	"fmt"
	"strings"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/extension/providerext"
)

var errModelSettingsSuperseded = errors.New("model settings changed while building the session")

type modelSettingsSnapshot interface {
	ModelSettingsState() (applied, desired string, err error)
}

func modelSettingsNeedApply(ctrl control.SessionAPI) (bool, error) {
	snapshot, ok := ctrl.(modelSettingsSnapshot)
	if !ok {
		return false, nil
	}
	applied, desired, err := snapshot.ModelSettingsState()
	return applied != desired, err
}











// Preserve a selected model while it is still accessible; a removed selection
// may only fall back to an explicitly available and configured Desktop model.
func resolveModelSettingsRuntime(c *config.Config, model string) (string, error) {
	if providerext.PluginRefOwner(model) != "" {
		return model, nil
	}
	if p, ok := c.ResolveModel(model); ok && modelProviderAccessAllowed(c.Desktop.ProviderAccess, p.Name) && p.Configured() {
		return p.Name + "/" + p.Model, nil
	}
	if ref := resolveNewSessionModel(c); strings.TrimSpace(ref) != "" {
		if p, ok := c.ResolveModel(ref); ok && modelProviderAccessAllowed(c.Desktop.ProviderAccess, p.Name) && p.Configured() {
			return p.Name + "/" + p.Model, nil
		}
	}
	return "", fmt.Errorf("no configured model is available; choose a model in Settings before starting another run")
}



func validateModelSettingsReplacement(ctrl, previous control.SessionAPI) error {
	if stale, err := modelSettingsNeedApply(ctrl); err != nil || stale {
		if ctrl != previous {
			ctrl.Close()
		}
		if err != nil {
			return err
		}
		return errModelSettingsSuperseded
	}
	return nil
}
