package effort

// domain.go — 纯能力映射/投影核（tl2087 自根 app_effort.go 随迁，cut&paste 语义
// 保持）：entry→菜单域、ref→域视图、subagent/default 投影、effort 写目标族。
// 全部无宿主依赖，包内单测直测（domain_test.go）。

import (
	"strings"

	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/internal/config"
	"reasonix/internal/provider"
)

// InfoForEntry is the pure half of the root's effortForTabDirect shell: the
// capability mapping for one resolved provider entry (tl2087 cut&paste).
//
// Task 1161a: the composer menu reads the EffortMenuDomain — the same
// capability mapping the dispatch path validates against, pre-filtered to
// levels that reach the wire. The raw vocabulary and the wire can drift
// (a thinking-locked entry keeps the full depth menu but the runtime drops
// every non-default level with a boot warning), and a level that would
// never be honoured must never render as pickable. Both surfaces the
// composer reads (levels and the labelled options) are filtered from this
// single source, in lockstep with the settings surfaces that already read
// EffortMenuDomain (task 1151).
func InfoForEntry(entry *config.ProviderEntry) EffortInfo {
	cap := config.EffortCapabilityForEntry(entry)
	if !cap.Supported {
		return EffortInfo{Supported: false, Current: "auto", Default: cap.Default, Levels: []string{}}
	}
	levels := cap.Levels
	if levels == nil {
		levels = []string{}
	}
	options := config.ReasoningCapabilityForEntry(entry).Options
	menu, _ := config.EffortMenuDomain(entry)
	if menu != nil {
		levels = menu
		if len(options) > 0 {
			allowed := make(map[string]bool, len(menu))
			for _, level := range menu {
				allowed[strings.ToLower(strings.TrimSpace(level))] = true
			}
			filtered := make([]provider.ReasoningOption, 0, len(options))
			for _, option := range options {
				if allowed[strings.ToLower(strings.TrimSpace(option.ID))] {
					filtered = append(filtered, option)
				}
			}
			options = filtered
		}
	}
	return EffortInfo{Supported: true, Current: config.EffortDisplay(entry), Default: cap.Default, Levels: levels, Options: options, AliasFold: cap.AliasFold}
}

// DomainForRef resolves the effort menu domain for a model ref (task 1151):
// config.EffortMenuDomain over the resolved entry — the same capability
// mapping the dispatch path validates against, pre-filtered to levels that
// reach the wire. An unknown ref yields an empty domain; the editor then
// offers only the inherit option instead of a stale vocabulary. The root
// shell loads the desktop user config and delegates here (tl2087).
func DomainForRef(cfg *config.Config, ref string) EffortDomainView {
	out := EffortDomainView{Levels: []string{}}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = SubagentModelRef(cfg, "")
	}
	if ref == "" {
		return out
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return out
	}
	menu, fold := config.EffortMenuDomain(entry)
	if menu != nil {
		out.Levels = menu
	}
	out.Supported = len(out.Levels) > 0
	out.AliasFold = fold
	return out
}

// SubagentModelRef resolves the model a subagent effort setting applies to.
// explicitRef (a per-profile override or frontmatter model) wins; the chain
// mirrors the dispatch resolution: agent.subagent_model, then the main
// (default) model, then the new-session chat model — the same order the write
// path (setSubagentEffortConfig) validates against. (tl2087 cut&paste from
// root desktopSubagentEffortModelRef.)
func SubagentModelRef(cfg *config.Config, explicitRef string) string {
	if cfg == nil {
		return ""
	}
	ref := strings.TrimSpace(explicitRef)
	if ref == "" {
		ref = strings.TrimSpace(cfg.Agent.SubagentModel)
	}
	if ref == "" {
		ref = strings.TrimSpace(cfg.DefaultModel)
	}
	if ref == "" {
		if resolved, _, ok := cfg.ResolveNewSessionChatModel(); ok {
			ref = resolved
		}
	}
	return ref
}

// SubagentDomain projects the effort menu domain of the model a subagent
// effort setting applies to for the settings views (task 1151). levels is the
// wire-legal menu (composer's "auto" alias included; an empty list means the
// model offers no effort knob); aliasFold is the MiMo identity mark; applies
// reports whether the persisted stored level survives dispatch for this model
// (an empty stored level is auto and always applies). (tl2087 cut&paste from
// root desktopSubagentEffortDomain.)
func SubagentDomain(cfg *config.Config, explicitRef, stored string) (levels []string, aliasFold, applies bool) {
	levels, aliasFold = []string{}, false
	applies = strings.TrimSpace(stored) == ""
	ref := SubagentModelRef(cfg, explicitRef)
	if ref == "" || cfg == nil {
		return levels, aliasFold, applies
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return levels, aliasFold, applies
	}
	menu, fold := config.EffortMenuDomain(entry)
	if menu != nil {
		levels = menu
	}
	aliasFold = fold
	if !applies {
		applies = config.EffortLevelReachesWire(entry, stored)
	}
	return levels, aliasFold, applies
}

// DefaultModelDomain projects the effort menu domain of the default model for
// SettingsView (tl1925 I4-1), using the same config.EffortMenuDomain
// authority as Composer and subagent effort so built-in protocol-default
// connections (empty stored supported_efforts) stay selectable instead of
// disabled. (tl2087 cut&paste from root desktopDefaultModelEffortDomain.)
func DefaultModelDomain(cfg *config.Config) (levels []string, aliasFold bool) {
	levels, aliasFold = []string{}, false
	if cfg == nil {
		return levels, aliasFold
	}
	ref := strings.TrimSpace(cfg.DefaultModel)
	if ref == "" || strings.EqualFold(ref, "auto") {
		if resolved, _, ok := cfg.ResolveNewSessionChatModel(); ok {
			ref = resolved
		}
	}
	if ref == "" {
		return levels, aliasFold
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return levels, aliasFold
	}
	menu, fold := config.EffortMenuDomain(entry)
	if menu != nil {
		levels = menu
	}
	return levels, fold
}

// ProviderTargetNames lists the provider connections an effort write must
// land on: the entry's own name plus, for official-family connections, the
// sibling names sharing the same official kind (the deepseek family split
// shares one effort knob). (tl2087 cut&paste from root providerEffortTargetNames.)
func ProviderTargetNames(cfg *config.Config, entry *config.ProviderEntry) []string {
	if cfg == nil || entry == nil {
		return nil
	}
	out := []string{entry.Name}
	seen := map[string]bool{entry.Name: true}
	kind := settingsview.OfficialProviderKindFromEntry(*entry)
	if kind == "" {
		return out
	}
	var family []string
	switch kind {
	case "deepseek":
		family = []string{"deepseek", "deepseek-flash", "deepseek-pro"}
	}
	for _, name := range family {
		if seen[name] {
			continue
		}
		p, ok := cfg.Provider(name)
		if !ok || settingsview.OfficialProviderKindFromEntry(*p) != kind {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
