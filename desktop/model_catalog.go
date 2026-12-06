package main

import (
	"strings"

	"reasonix/internal/config"
)







// pickerProviderVisible reports whether a configured connection may appear in
// the model picker. Three states, three different rules (tl1654 round 3):
//
//   - 已删 (the config has no section for it): the connection never reaches
//     this loop. The loader no longer materializes a provider the user deleted
//     — a stale provider_access entry or a historical model ref used to bring
//     it back, which is how the deleted "MiMo API" group kept reappearing in
//     the picker.
//   - hidden (the section is there, hidden = true): the user parked the
//     connection on purpose. Its section stays and its refs keep resolving;
//     only the picker entry is dropped (task 279).
//   - a live section: visible when the access list grants it and its
//     credential is present.
func pickerProviderVisible(cfg *config.Config, p *config.ProviderEntry) bool {
	if cfg == nil || p == nil {
		return false
	}
	if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, p.Name) {
		return false
	}
	if !p.Configured() {
		return false
	}
	if p.Hidden {
		return false
	}
	return true
}



// configuredModelInfo projects the same per-model overrides and capability
// resolver used by settings, without guessing capabilities for unknown models.
func configuredModelInfo(cfg *config.Config, name, model string, current bool) ModelInfo {
	info := ModelInfo{Ref: name + "/" + model, Provider: name, Model: model, Current: current}
	// tl1547 (A1): carry the connection's display label so every surface that
	// holds only a ref (session-header trigger, sidebar hover) can show the
	// same name the settings panel does — display only; Provider stays the
	// stable routing identity.
	if p, ok := cfg.Provider(name); ok && p != nil {
		info.ProviderLabel = strings.TrimSpace(p.DisplayName)
	}
	if entry, ok := cfg.ResolveModel(info.Ref); ok {
		// tl1594: entry.DisplayName is the CONNECTION's display label (settings
		// displayName — it rides the ResolveModel copy of the provider entry).
		// ModelInfo.DisplayName is the per-model display tier (frontend
		// modelRefLabel.ts contract); stamping the connection label here made
		// every model under a renamed custom endpoint read as the endpoint name
		// in the switcher entries. The connection label lives on
		// info.ProviderLabel above; entries fall back to the bare model id.
		info.ContextWindow = entry.ContextWindow
		capability := config.NewModelCapabilityResolver().Resolve(entry)
		info.Vision = string(capability.State) == "supported"
	}
	return info
}
