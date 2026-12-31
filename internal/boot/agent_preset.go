package boot

import (
	"reasonix/internal/agentpreset"
)

// Role vocabulary re-exported for old frontends. Runtime constraints live in
// internal/runtimepolicy; these names only parse compat inputs.

// AgentPreset label constants; light and its aliases fold to standard.
const (
	AgentPresetStandard = string(agentpreset.Standard)
	AgentPresetDelivery = string(agentpreset.Delivery)
)

// Deprecated compat aliases for one-version-old callers.
const (
	AgentPresetBalanced = AgentPresetStandard
	TokenModeFull       = "full"
	TokenModeDelivery   = "delivery"
)

// NormalizeAgentPreset maps free-form and legacy values to the canonical
// role label. Light folds to standard; unknown values return the input
// unchanged so callers can surface an error.
func NormalizeAgentPreset(raw string) string {
	if p, err := agentpreset.Normalize(raw); err == nil {
		return string(p)
	}
	return raw
}

// NormalizeAgentPresetErr is NormalizeAgentPreset reporting parse errors.
func NormalizeAgentPresetErr(raw string) (string, error) {
	p, err := agentpreset.Normalize(raw)
	return string(p), err
}

// NormalizeTokenMode is the deprecated alias that returns legacy tokenMode
// names (full/delivery) for dual-write and older clients.
func NormalizeTokenMode(mode string) string {
	return agentpreset.LegacyTokenMode(agentpreset.FromLegacyTokenMode(mode))
}

// AgentPresetFromTokenMode maps a legacy tokenMode onto a role setting.
func AgentPresetFromTokenMode(mode string) string {
	return string(agentpreset.FromLegacyTokenMode(mode))
}

// TokenModeFromAgentPreset maps a role setting onto the dual-write tokenMode.
func TokenModeFromAgentPreset(preset string) string {
	return agentpreset.LegacyTokenMode(agentpreset.FromLegacyTokenMode(preset))
}

// CoreProviderToolNames is the stable top-level tool surface shared by every
// Agent role setting under identical configuration. Host-control tools
// (ask, update_goal, todo_write, complete_step) are appended when enabled.
// session_hub（tl2179 开关退役后常驻）：the L0 cross-session aggregation
// entry joins the core surface; applyUnifiedProviderToolSurface filters it by
// registry presence, so a registry without the collab block still boots.
// agent（tl2623）：the first-class delegation entry joins the core surface the
// same way — registry-present filtering keeps ablation-off runs booting with
// the historical surface (delegation hides itself when not registered).
func CoreProviderToolNames() []string {
	return []string{
		"bash",
		"bash_output",
		"kill_shell",
		"wait",
		"read_file",
		"view_image",
		"edit_file",
		"write_file",
		"compress",
		"use_capability",
		"web_search",
		"session_hub",
		"agent",
	}
}

// HostControlToolNames are collaboration/contract tools that may appear in the
// provider schema independently of the Agent role setting.
func HostControlToolNames() []string {
	return []string{
		"ask",
		"update_goal",
		"create_goal", // tl1472 双通道创建·模型通道：无目标模式也可立 goal
		"todo_write",
		"complete_step",
		// 任务482（fence 退役）: the former "tool_recovery" host-control entry is
		// withdrawn with the fence — the tool no longer exists to point at.
	}
}

// UnifiedProviderToolNames returns the provider-visible allowlist for a boot
// with host-control tools enabled.
func UnifiedProviderToolNames() []string {
	core := CoreProviderToolNames()
	host := HostControlToolNames()
	out := make([]string, 0, len(core)+len(host))
	out = append(out, core...)
	out = append(out, host...)
	return out
}
