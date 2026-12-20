package serve

import (
	"strings"

	"reasonix/internal/config"
	"reasonix/internal/provider"
)

// models_view.go holds the /models response assembly extracted as a single
// implementation (tl2377). The project-level GET /models (Server.models) and
// the gateway's virtual-project GET /p/<id>/models (internal/servepool) must
// stay wire-identical — GC's proxy mode consumes both through the same client
// code — so the builder lives here once and servepool imports it. A second
// copy would be a double truth source (SSOT 红线, tl2377 任务书).

// ModelEntryEffort is the per-model effort menu domain carried on every
// ModelEntry (tl2377 缺口B). The JSON keys mirror the desktop EffortDomainView
// wire contract (desktop/internal/desktop/effort/views.go, task 1151:
// supported / levels / aliasFold) — no new vocabulary. The desktop is a
// separate Go module, so the shape cannot be shared as a Go type; the key
// parity is pinned by tests (TestTL2377ServeModelsEffortRawKeys,
// gateway_virtual_models_tl2377_test.go). Levels is the config.EffortMenuDomain
// wire-legal menu: a level the dispatch path would drop never renders as
// pickable (task 1161a principle). An effort-incapable model reports
// supported=false with a present, non-null, empty levels array — the shape
// consumers rely on to hide the knob.
type ModelEntryEffort struct {
	Supported bool     `json:"supported"`
	Levels    []string `json:"levels"`
	AliasFold bool     `json:"aliasFold,omitempty"`
}

// ModelEntry is one row of the /models response. tl2377: exported because the
// servepool gateway consumes the builder below; the field set and JSON keys
// are the historical project-level wire contract (ref/provider/model/kind/
// active/default) plus the tl2377 effort domain.
type ModelEntry struct {
	Ref      string           `json:"ref"`
	Provider string           `json:"provider"`
	Model    string           `json:"model"`
	Kind     string           `json:"kind,omitempty"`
	Active   bool             `json:"active,omitempty"`
	Default  bool             `json:"default,omitempty"`
	Effort   ModelEntryEffort `json:"effort"`
}

// ModelsView is the /models response body, identical at the project level
// (Server.models) and the virtual-project level (tl2377).
type ModelsView struct {
	Current string       `json:"current"`
	Label   string       `json:"label"`
	Default string       `json:"default"`
	Models  []ModelEntry `json:"models"`
}

// BuildModelsView assembles the /models response from an already-loaded
// config plus the caller's active-model context. Pure: no IO, no locking —
// callers own config loading and controller access.
//
// current/label drive the active marks exactly as the project-level endpoint
// has always computed them: an entry is active when its ref (or bare provider
// name) matches current, or when the controller runs on a bare label that
// names exactly one model. catalog merges the controller-generation
// ProviderCatalog descriptors (plugin/<plugin>/<provider>/<model> refs); pass
// nil when no controller exists — the virtual-project route does, resolving
// its active/default context from cfg.DefaultModel instead (task 书 tl2377:
// "active 判定用 config DefaultModel"; pinned by
// TestTL2377GatewayVirtualModelsSameShapeAsProjectLevel's virtual-side
// assertions).
//
// Every entry's effort domain comes from config.EffortMenuDomain over
// cfg.ResolveModel(ref) — the same task-1151 truth source the desktop per-ref
// picker (DomainForRef) reads. Extension refs a plain config cannot resolve
// yield the empty domain, mirroring DomainForRef's unknown-ref behavior.
func BuildModelsView(cfg *config.Config, current, label string, catalog []provider.Descriptor) *ModelsView {
	view := &ModelsView{Current: current, Label: label, Default: cfg.DefaultModel}
	// First pass collects each configured provider's model list once and the
	// duplicate-model-name counts the bare-label active fallback needs.
	configured := make([]struct {
		entry  *config.ProviderEntry
		models []string
	}, 0, len(cfg.Providers))
	modelCounts := make(map[string]int)
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		// tl2400: Hidden = "out of every picker" (ProviderEntry.Hidden), and this
		// view feeds the serve/servepool model pickers — a disabled provider
		// stays out even when configured, matching the desktop filter.
		if !p.Configured() || p.Hidden {
			continue
		}
		models := p.ChatModelList()
		if len(models) == 0 {
			models = p.ModelList()
		}
		configured = append(configured, struct {
			entry  *config.ProviderEntry
			models []string
		}{entry: p, models: models})
		for _, model := range models {
			modelCounts[model]++
		}
	}
	seen := make(map[string]struct{})
	for _, pm := range configured {
		for _, model := range pm.models {
			ref := pm.entry.Name + "/" + model
			seen[ref] = struct{}{}
			active := ref == current || pm.entry.Name == current
			if !active && current == label && model == label {
				if modelCounts[model] == 1 {
					active = true
				} else {
					active = ref == cfg.DefaultModel
				}
			}
			view.Models = append(view.Models, ModelEntry{
				Ref:      ref,
				Provider: pm.entry.Name,
				Model:    model,
				Kind:     pm.entry.Kind,
				Active:   active,
				Default:  ref == cfg.DefaultModel || pm.entry.Name == cfg.DefaultModel,
				Effort:   effortDomainForRef(cfg, ref),
			})
		}
	}
	// ProviderCatalog is the controller-generation's authoritative merged view.
	// Add descriptors not already represented by configured providers; this is
	// where plugin/<plugin>/<provider>/<model> refs enter the Serve picker.
	for _, d := range catalog {
		ref := strings.TrimSpace(d.Ref)
		if ref == "" {
			continue
		}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		parts := strings.Split(ref, "/")
		if len(parts) < 4 || parts[0] != "plugin" {
			// ProviderCatalog also contains the config-backed base. Configured
			// base refs were handled above; do not resurrect unconfigured ones.
			continue
		}
		providerName := strings.Join(parts[:3], "/")
		model := strings.TrimSpace(d.Model)
		if model == "" {
			model = parts[len(parts)-1]
		}
		view.Models = append(view.Models, ModelEntry{
			Ref:      ref,
			Provider: providerName,
			Model:    model,
			Kind:     "extension",
			Active:   ref == current,
			Effort:   effortDomainForRef(cfg, ref),
		})
	}
	if view.Models == nil {
		view.Models = []ModelEntry{}
	}
	return view
}

// effortDomainForRef resolves one model ref's effort menu domain from the
// config — config.EffortMenuDomain over cfg.ResolveModel(ref), the same
// task-1151 truth source the desktop's DomainForRef reads (unknown/unresolvable
// refs degrade to the empty domain there too; the resolution rules stay
// config's, not ours to fork). Levels is never nil: consumers treat a null
// levels array as a schema violation.
func effortDomainForRef(cfg *config.Config, ref string) ModelEntryEffort {
	out := ModelEntryEffort{Levels: []string{}}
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
