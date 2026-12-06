package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"reasonix/desktop/internal/desktop/settingsview"
	"sort"
	"strings"

	"reasonix/internal/config"
)

type providerRemovalPlan struct {
	config      *config.Config
	root        string
	fingerprint string
	targets     []string
	fallbackRef string
}







// isAtomicCustomProviderGroup identifies custom provider families that are
// represented by one settings card but persisted as multiple routes.
// Keep this allowlist narrow: RemoveProviderAccesses intentionally rejects
// arbitrary custom-provider batches so callers cannot accidentally delete
// unrelated endpoints in one operation.
func isAtomicCustomProviderGroup(c *config.Config, names []string) bool {
	if c == nil || len(names) < 2 {
		return false
	}
	group := ""
	for _, name := range names {
		current := customProviderGroupKey(name)
		if current == "" || (group != "" && current != group) {
			return false
		}
		p, ok := c.Provider(name)
		if !ok || settingsview.IsOfficialBuiltInProvider(*p) {
			return false
		}
		group = current
	}
	return group != ""
}

func customProviderGroupKey(name string) string {
	switch strings.TrimSpace(name) {
	case "opencode-go", "opencode-go-anthropic", "opencode-go-responses",
		"opencode-go-deepseek-anthropic", "opencode-go-deepseek-responses":
		return "opencode-go"
	default:
		return ""
	}
}

func validateOfficialProviderRemoval(c *config.Config, names []string) error {
	officialKind := ""
	for _, name := range names {
		p, ok := c.Provider(name)
		if !ok {
			return fmt.Errorf("remove provider access: provider %q not found", name)
		}
		kind := settingsview.OfficialProviderKindFromEntry(*p)
		if kind == "" {
			return fmt.Errorf("remove provider access: provider %q is no longer an official provider", name)
		}
		if officialKind != "" && kind != officialKind {
			return fmt.Errorf("remove provider access: providers do not belong to one official group")
		}
		officialKind = kind
	}
	return nil
}

func lockProviderRemovalState() (func(), error) {
	unlockConfig := config.LockUserConfigEdits()
	unlockCredentials, err := config.LockUserCredentialEdits()
	if err != nil {
		unlockConfig()
		return nil, err
	}
	return func() {
		unlockCredentials()
		unlockConfig()
	}, nil
}



// providerRemovalStateFingerprint covers every config or credential-store
// value used to classify a removal, choose its fallback, and resolve model
// references. The keyed digest remains process-local and contains no raw secret.
func providerRemovalStateFingerprint(c *config.Config, credentialsRevision string) string {
	h := hmac.New(sha256.New, settingsview.ProviderStateFingerprintKey)
	write := func(value string) {
		_, _ = fmt.Fprintf(h, "%d:", len(value))
		_, _ = h.Write([]byte(value))
	}
	write("provider-removal-state-v3")
	write(credentialsRevision)
	write(c.DefaultModel)
	write(c.Agent.PlannerModel)
	write(c.Agent.VisionModel)
	write(c.Agent.GuardianModel)
	write(c.Agent.RecoveryModel)
	write(c.Agent.SubagentModel)
	write(c.Bot.Model)
	write(c.Bot.QQ.Model)
	write(c.Bot.Dingtalk.Model)
	for i := range c.Bot.Routes {
		write(c.Bot.Routes[i].Model)
	}
	for i := range c.Bot.Connections {
		write(c.Bot.Connections[i].Model)
	}
	for _, name := range c.Desktop.ProviderAccess {
		write(name)
	}
	skills := make([]string, 0, len(c.Agent.SubagentModels))
	for skill := range c.Agent.SubagentModels {
		skills = append(skills, skill)
	}
	sort.Strings(skills)
	for _, skill := range skills {
		write(skill)
		write(c.Agent.SubagentModels[skill])
	}
	for i := range c.Providers {
		p := &c.Providers[i]
		write(p.Name)
		write(p.Kind)
		write(p.BaseURL)
		write(p.APIKeyEnv)
		write(fmt.Sprintf("%t", p.Configured()))
		write(p.Model)
		write(p.Default)
		for _, model := range p.Models {
			write(model)
		}
	}
	return string(h.Sum(nil))
}

func officialProviderRemovalTargets(names []string) []string {
	targets := append([]string(nil), names...)
	for _, name := range names {
		switch canonical := config.CanonicalDesktopOfficialProviderName(name); canonical {
		case "deepseek":
			targets = append(targets, canonical, "deepseek-flash", "deepseek-pro")
		default:
			targets = append(targets, canonical)
		}
	}
	return settingsview.UniqueNonEmptyStrings(targets)
}

func providerAccessFallbackRef(c *config.Config, names []string) string {
	removed := settingsview.ProviderAccessSet(names)
	for _, candidate := range c.Desktop.ProviderAccess {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || removed[candidate] {
			continue
		}
		p, ok := c.Provider(candidate)
		if ok && p.Configured() && len(p.ModelList()) > 0 {
			return p.Name + "/" + p.DefaultModel()
		}
	}
	return ""
}

func providerRefMatchesAny(c *config.Config, ref string, names []string) bool {
	for _, name := range names {
		if settingsview.DesktopModelRefsProvider(c, ref, name) {
			return true
		}
	}
	return false
}

func retargetProviderReferences(c *config.Config, names []string, fallbackRef string) {
	fallbackRef = strings.TrimSpace(fallbackRef)
	if providerRefMatchesAny(c, c.DefaultModel, names) {
		c.DefaultModel = fallbackRef
	}
	if providerRefMatchesAny(c, c.Agent.PlannerModel, names) {
		c.Agent.PlannerModel = fallbackRef
	}
	if providerRefMatchesAny(c, c.Agent.VisionModel, names) {
		c.Agent.VisionModel = ""
	}
	if providerRefMatchesAny(c, c.Agent.GuardianModel, names) {
		c.Agent.GuardianModel = fallbackRef
	}
	if providerRefMatchesAny(c, c.Agent.RecoveryModel, names) {
		c.Agent.RecoveryModel = fallbackRef
	}
	if providerRefMatchesAny(c, c.Agent.SubagentModel, names) {
		c.Agent.SubagentModel = fallbackRef
	}
	for skill, ref := range c.Agent.SubagentModels {
		if providerRefMatchesAny(c, ref, names) {
			if fallbackRef == "" {
				delete(c.Agent.SubagentModels, skill)
			} else {
				c.Agent.SubagentModels[skill] = fallbackRef
			}
		}
	}
	if providerRefMatchesAny(c, c.Bot.Model, names) {
		c.Bot.Model = fallbackRef
	}
	if providerRefMatchesAny(c, c.Bot.QQ.Model, names) {
		c.Bot.QQ.Model = fallbackRef
	}
	if providerRefMatchesAny(c, c.Bot.Dingtalk.Model, names) {
		c.Bot.Dingtalk.Model = fallbackRef
	}
	for i := range c.Bot.Routes {
		if providerRefMatchesAny(c, c.Bot.Routes[i].Model, names) {
			c.Bot.Routes[i].Model = fallbackRef
		}
	}
	for i := range c.Bot.Connections {
		if providerRefMatchesAny(c, c.Bot.Connections[i].Model, names) {
			c.Bot.Connections[i].Model = fallbackRef
		}
	}
}



func validateProviderRemovalFingerprint(fresh *config.Config, planned string) error {
	if providerRemovalStateFingerprint(fresh, settingsview.ProviderCredentialsRevision()) != planned {
		return fmt.Errorf("provider configuration or credentials changed while removing access; retry")
	}
	return nil
}










