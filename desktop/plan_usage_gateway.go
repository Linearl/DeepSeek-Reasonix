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
		// tl2656: the gateway enumerates every plan-capable family the desktop
		// adapters already parse — GLM coding plans plus kimi, minimax and
		// mimo. planusage owns transport and anonymity; these parsers own the
		// wire shapes.
		FamilyParsers: gatewayPlanFamilyParsers(),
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
		if !ok {
			continue
		}
		var family string
		switch target.family {
		case planFamilyZhipu:
			// Plain API and Coding Plan share the Anthropic route. Only the
			// gateway enumerates plans; the desktop card may query either product.
			if target.product != "coding" ||
				(target.endpoint != planusage.CnEndpoint && target.endpoint != planusage.GlobalEndpoint) {
				continue
			}
			family = planFamilyZhipu
		case planFamilyKimi, planFamilyMinimax, planFamilyMimo:
			// tl2656: kimi (kimi-coding-plan only — decided at target
			// resolution), minimax (coding_plan/remains CN/Global) and mimo
			// (the three token-plan hosts) join the gateway list. Their target
			// resolution is already host-allow-listed; there is no
			// plain/coding product split on their quota hosts.
			family = target.family
		default:
			// opencode-go and anything else keep their own surfaces.
			continue
		}
		// The entry's real traffic route must point at the same official host
		// the quota endpoint lives on: a relay entry's credential is not this
		// provider's account, and its key must not reach the quota host.
		route, err := url.Parse(config.ProviderEffectiveRequestURL(e))
		if err != nil || !hostIs(target.endpoint, route.Hostname()) {
			continue
		}
		// Zhipu-only guard: a coding-plan preset re-pointed at the plain paas
		// route is not a gateway plan account (the other families have no
		// plain/coding route split on their quota host).
		if family == planFamilyZhipu && strings.HasPrefix(strings.ToLower(path.Clean(route.Path))+"/", "/api/paas/") {
			continue
		}
		sources = append(sources, planusage.Source{
			Identity: e.Name + "\x00" + target.keyEnv,
			Endpoint: target.endpoint,
			Key:      resolve(target.keyEnv),
			Family:   family,
		})
	}
	return sources
}

// gatewayPlanFamilyParsers registers the non-zhipu wire parsers. The endpoint
// allow-lists are the same constants planUsageTargetForEntry resolves, so a
// source built by collectPlanSources always matches exactly.
func gatewayPlanFamilyParsers() map[string]planusage.FamilyParser {
	adapt := func(parse func([]byte) ([]PlanUsageWindow, string, error)) func([]byte) ([]planusage.Window, string) {
		return func(body []byte) ([]planusage.Window, string) {
			windows, note, err := parse(body)
			if err != nil {
				// Undecodable body — shared parse_error code, retried with
				// backoff like the zhipu parse path.
				return nil, "parse_error"
			}
			if note != "" {
				// Deterministic provider refusal (minimax base_resp) — the
				// same business-error code the zhipu success:false maps to.
				return nil, "upstream_unavailable"
			}
			out := make([]planusage.Window, 0, len(windows))
			for _, w := range windows {
				out = append(out, gatewayPlanusageWindow(w))
			}
			return out, ""
		}
	}
	return map[string]planusage.FamilyParser{
		planFamilyKimi: {
			Endpoints: []string{kimiUsageEndpoint},
			Alias:     "kimi",
			Parse:     adapt(parseKimiPlanUsage),
		},
		planFamilyMinimax: {
			Endpoints: []string{minimaxCnUsageEndpoint, minimaxGlobalUsageEndpoint},
			Alias:     "minimax",
			Parse:     adapt(parseMinimaxPlanUsage),
		},
		planFamilyMimo: {
			Endpoints: []string{mimoCnTokenPlanEndpoint, mimoSgpTokenPlanEndpoint, mimoAmsTokenPlanEndpoint},
			Alias:     "mimo",
			Parse:     adapt(parseMimoTokenPlanUsage),
		},
	}
}

// gatewayPlanusageWindow converts one desktop card window to the gateway wire.
// The card windows are percent-based (used share 0-100 + RFC3339 reset), the
// gateway adds the remaining share and the fixed five-hour/weekly durations.
// These families never carry a used/remaining/total triple with a pinned unit
// on this wire, so "amounts" stays unknown — the same partial semantics GLM
// shows for its missing fields (tl2656 keeps the grades uniform).
func gatewayPlanusageWindow(w PlanUsageWindow) planusage.Window {
	out := planusage.Window{Kind: w.Window, Unknown: []string{}}
	switch w.Window {
	case planWindowFiveHour:
		v := 18000
		out.DurationSeconds = &v
	case planWindowWeekly:
		v := 604800
		out.DurationSeconds = &v
	}
	if w.Percent != nil {
		pct := clampPercent(*w.Percent)
		left := 100 - pct
		out.UsedPercent, out.RemainingPercent = &pct, &left
	}
	if w.ResetsAt != "" {
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(w.ResetsAt)); err == nil {
			utc := at.UTC()
			out.ResetAt = &utc
		}
	}
	if out.UsedPercent == nil {
		out.Unknown = append(out.Unknown, "percentage")
	}
	if out.ResetAt == nil {
		out.Unknown = append(out.Unknown, "reset")
	}
	out.Unknown = append(out.Unknown, "amounts")
	return out
}
