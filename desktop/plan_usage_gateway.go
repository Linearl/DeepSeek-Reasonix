package main

import (
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/planusage"
	"reasonix/internal/servepool"
)

func configurePlanGateway(gw *servepool.Gateway, token string, settings servepoolSettings) {
	if !settings.Enabled || settings.DenyPlanUsage || strings.TrimSpace(token) == "" {
		gw.SetPlanUsage(nil)
		return
	}
	options := planusage.Options{
		TTL:               time.Duration(min(max(settings.PlanUsageTTLSeconds, 0), 600)) * time.Second,
		RequestsPerMinute: settings.PlanUsagePerMinute,
	}
	gw.SetPlanUsage(planusage.New(token, options, gatewayPlanSources))
}

// Resolve user-global entries only. An open project's reasonix.toml must not
// select the endpoint or name a secret to send to a provider.
func gatewayPlanSources() ([]planusage.Source, error) {
	cfg, err := config.LoadUserConfigReadOnly()
	if err != nil {
		return nil, err
	}
	resolver := config.NewCredentialResolverForRoot("")
	return collectPlanSources(cfg.Providers, func(name string) string {
		if key := strings.TrimSpace(os.Getenv(name)); key != "" {
			return key
		}
		return strings.TrimSpace(resolver.ResolveGlobalFirst(name).Value)
	}), nil
}

func collectPlanSources(entries []config.ProviderEntry, resolve func(string) string) []planusage.Source {
	sources := make([]planusage.Source, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		target, ok := planUsageTargetForEntry(e)
		// Plain API and Coding Plan share the Anthropic route. Only the
		// gateway enumerates plans; the desktop card may query either product.
		if !ok || target.family != planFamilyZhipu || target.product != "coding" {
			continue
		}
		if target.endpoint != planusage.CnEndpoint && target.endpoint != planusage.GlobalEndpoint {
			continue
		}
		route, err := url.Parse(config.ProviderEffectiveRequestURL(e))
		if err != nil || !hostIs(target.endpoint, route.Hostname()) ||
			strings.HasPrefix(strings.ToLower(path.Clean(route.Path))+"/", "/api/paas/") {
			continue
		}
		sources = append(sources, planusage.Source{
			Identity: e.Name + "\x00" + target.keyEnv,
			Endpoint: target.endpoint,
			Key:      resolve(target.keyEnv),
		})
	}
	return sources
}
