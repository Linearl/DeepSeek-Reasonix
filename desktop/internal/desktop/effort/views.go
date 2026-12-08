// Package effort holds the effort domain: the reasoning-depth capability
// mapping, the bounded tab effort read machine (cache/stale-serve/timeout),
// and the effort switch state machine (fast paths, async rebuild coalescing,
// fallback rebuild orchestration). Host-facing effects (tab state, locks,
// controller install, wails events) stay behind the FetchHost/SwitchHost
// ports; the root App keeps binding shells that only delegate (tl2087).
//
// Wire types keep their historical names (EffortInfo/EffortDomainView) so the
// bridge contract surfaces are unchanged; the root carries `=` alias shims
// (settingsview_shims.go precedent, tl2058 S2).
package effort

import "reasonix/internal/provider"

// EffortInfo is the effort control state for one tab (the EffortForTab /
// Effort binding payload). Source: root app_model.go pre-tl2087; name kept so
// the generated bridge models and the frontend contract surfaces stay stable.
type EffortInfo struct {
	Options   []provider.ReasoningOption `json:"options,omitempty"`
	Supported bool                       `json:"supported"`
	Current   string                     `json:"current"`
	Default   string                     `json:"default"`
	Levels    []string                   `json:"levels"`
	// AliasFold carries the MiMo identity mark (task effortfix2): display
	// surfaces fold the four honest tiers only for this family — never by
	// sniffing the vocabulary's shape.
	AliasFold bool `json:"aliasFold,omitempty"`
}

// EffortDomainView is the effort menu domain of one model reference
// (task 1151): what the subagent-profile editor may offer while that model is
// picked. An empty ref resolves the inherit chain (agent.subagent_model, then
// the main model) — the same domain the global agent.subagent_effort row
// renders, so both surfaces stay in lockstep.
type EffortDomainView struct {
	Supported bool     `json:"supported"`
	Levels    []string `json:"levels"`
	AliasFold bool     `json:"aliasFold,omitempty"`
}
