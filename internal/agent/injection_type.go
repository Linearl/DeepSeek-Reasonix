package agent

import (
	"reasonix/internal/injectionvisibility"
	"reasonix/internal/provider"
)

// tl2508：注入类型识别端——只归类，不写可见性判断（动作一律读
// internal/injectionvisibility/rules.json SSOT）；产生端注入保持原样（non-goal）。

// InjectionTypeOf classifies a persisted provider message into its
// injection-visibility SSOT id (internal/injectionvisibility/rules.json).
// Empty string means not a host injection — regular user/assistant traffic.
//
// Steer is checked first: a steer is user-authored guidance injected mid-turn
// (its own SSOT class, action visible), while everything else below is
// host-authored.
func InjectionTypeOf(m provider.Message) string {
	if m.Role != provider.RoleUser {
		return ""
	}
	if _, isSteer := SteerText(m.Content); isSteer {
		return injectionvisibility.IDSteer
	}
	if !IsHostGeneratedUserMessage(m) {
		return ""
	}
	if IsPinnedContextRevision(m) {
		return injectionvisibility.IDPinnedContextRevision
	}
	if IsCompactionBriefingInstruction(UserMessageText(m)) {
		return injectionvisibility.IDCompactionBriefing
	}
	return injectionvisibility.IDHostGuidance
}
