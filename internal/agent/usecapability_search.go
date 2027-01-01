package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"reasonix/internal/capability"
	"reasonix/internal/plugin"
	"reasonix/internal/tool"
)

type capabilitySearchResult struct {
	CapabilityID string   `json:"capability_id"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Status       string   `json:"status,omitempty"`
	ReadOnly     bool     `json:"read_only"`
	Arguments    []string `json:"argument_names,omitempty"`
	// Task 955 group attribution: the group a hit belongs to ("" when
	// untagged or the group layer is off), plus the group card id to
	// inspect next. Mechanism-layer — never derived from description text.
	// Task 953 (group surface on): hits inside a disclosed group additionally
	// carry the group id and a copyable call hint so the model never has to
	// guess the envelope shape.
	Group             string   `json:"group,omitempty"`
	GroupID           string   `json:"group_id,omitempty"`
	GroupCard         string   `json:"group_card,omitempty"`
	CallHint          string   `json:"call_hint,omitempty"`
	RequiredArguments []string `json:"required_arguments,omitempty"`
	OfferCondition    string   `json:"offer_condition,omitempty"`
	score             int
}

// searchCapabilities ranks the in-memory catalog and schema cache only. It is
// deliberately incapable of starting an MCP server or issuing tools/list.
// Segment timing rides slog.Debug (task 660) so a slow search can be
// decomposed in the field without changing results.
func (t *UseCapabilityTool) searchCapabilities(ctx context.Context, query string, limit int) (string, int, error) {
	started := time.Now()
	if limit == 0 {
		limit = 5
	}
	query = strings.TrimSpace(query)
	queryNorm := normalizeSearchText(query)
	queryTokens := strings.Fields(queryNorm)
	allowed, restricted := ctx.Value(searchAllowlistKey{}).(map[string]bool)
	targets := t.builtinSearchTargets(query, queryNorm)
	cat := t.currentCatalog()
	catalogMs := time.Since(started).Milliseconds()

	mcpStarted := time.Now()
	mcpSchemas := t.mcpSearchSchemaIndex()
	mcpIndexMs := time.Since(mcpStarted).Milliseconds()

	contractsStarted := time.Now()
	skillContracts := t.skillContractIndex()
	skillIndexMs := time.Since(contractsStarted).Milliseconds()

	scanStarted := time.Now()
	scored := 0
	results := make([]capabilitySearchResult, 0, len(cat.Entries))
	for _, entry := range cat.Entries {
		if queryNorm == "" {
			break
		}
		if (restricted && !allowed[entry.ID]) || !t.searchEntryVisible(&entry) {
			continue
		}
		match, score, ok := matchBuiltinSearchTarget(entry, query, targets)
		if !ok {
			continue
		}
		arguments, schemaText, available := t.capabilitySchemaSearchData(entry, match.action, mcpSchemas, skillContracts)
		if !available {
			continue
		}
		if score == 0 {
			document := strings.Join([]string{entry.ID, entry.Name, entry.Source, entry.ToolName, entry.Description, schemaText}, " ")
			score = capabilitySearchScore(entry, document, queryNorm, queryTokens)
		}
		if score == 0 {
			continue
		}
		scored++
		result := capabilitySearchResult{
			CapabilityID: entry.ID,
			Kind:         string(entry.Kind),
			Name:         entry.Name,
			Description:  truncateSearchDescription(entry.Description),
			Status:       string(entry.Status),
			ReadOnly:     entry.ReadOnly,
			Arguments:    arguments,
			score:        score,
		}
		if entry.Kind == capability.KindGroup {
			result.Group = entry.Name
			result.GroupCard = entry.ID
		} else if entry.Group != "" {
			result.Group = entry.Group
			result.GroupCard = capability.GroupID(entry.Group)
		}
		if match.purpose != "" {
			result.Description = match.purpose
		}
		if match.action != "" {
			if err := t.describeSearchAction(&result, match, query); err != nil {
				return "", 0, err
			}
		}
		results = append(results, result)
	}
	scanMs := time.Since(scanStarted).Milliseconds()

	marshalStarted := time.Now()
	sort.Slice(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].CapabilityID < results[j].CapabilityID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	for i := range results {
		t.attachSearchGroup(&results[i])
	}
	note := "Local catalog search only; no MCP process, network request, or tools/list call was made. Inspect one exact capability_id before calling when its argument contract is unfamiliar."
	note += " Group cards use inspect tool:group/<name>. Replace placeholders in call_hint with real values and check offer_condition before calling."
	payload := struct {
		Query   string                   `json:"query"`
		Results []capabilitySearchResult `json:"results"`
		Note    string                   `json:"note"`
	}{
		Query:   query,
		Results: results,
		Note:    note,
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	slog.Debug("agent: use_capability search segment timing",
		"query", query,
		"catalog_entries", len(cat.Entries),
		"catalog_ms", catalogMs,
		"mcp_index_ms", mcpIndexMs,
		"skill_index_ms", skillIndexMs,
		"scan_ms", scanMs,
		"scored", scored,
		"marshal_ms", time.Since(marshalStarted).Milliseconds(),
		"total_ms", time.Since(started).Milliseconds(),
	)
	return string(b), len(results), err
}

// Only render hints for returned tools. For an unspecified action or an
// unknown contract, inspect is a valid next step and avoids guessing a call.
func (t *UseCapabilityTool) attachSearchGroup(hit *capabilitySearchResult) {
	if hit.Kind != string(capability.KindTool) {
		return
	}
	group, ok := groupForTool(hit.Name)
	if !ok {
		return
	}
	hit.GroupID = capability.GroupID(group.Key)
	if hit.Group == "" {
		hit.Group = group.Title
		hit.GroupCard = "inspect " + hit.GroupID
	}
	if hit.CallHint != "" {
		return
	}
	hit.CallHint = fmt.Sprintf(`{"action":"inspect","capability_id":%q}`, hit.CapabilityID)
	if slices.Contains(hit.Arguments, "action") {
		return
	}
	if target, ok := t.registry.Get(hit.Name); ok {
		if example := minimalValidExample(target); example != "" {
			hit.CallHint = fmt.Sprintf(`{"action":"call","capability_id":%q,"arguments":%s}`, hit.CapabilityID, example)
		}
	}
}

// skillContractIndex resolves every skill argument contract with ONE provider
// round trip (task 660). Scoring used to call capabilityArgumentContract per
// catalog entry before the score check, and each call re-ran the skill store's
// full disk scan — a 216-skill root turned one local search into ~217 scans.
// The walk order matches capabilityArgumentContract so the same provider wins;
// a provider without batch support falls back to the legacy per-entry lookup.
func (t *UseCapabilityTool) skillContractIndex() map[string]tool.CapabilityArgumentContract {
	if t.registry == nil {
		return nil
	}
	for _, name := range []string{"run_skill", "read_only_skill", "read_skill"} {
		target, ok := t.registry.Get(name)
		if !ok {
			continue
		}
		if indexer, ok := target.(tool.CapabilityArgumentIndexer); ok {
			return indexer.CapabilityArgumentsIndex()
		}
		if _, ok := target.(tool.CapabilityArgumentProvider); ok {
			return nil
		}
	}
	return nil
}

func capabilitySearchScore(entry capability.Entry, document, queryNorm string, queryTokens []string) int {
	id := normalizeSearchText(entry.ID)
	name := normalizeSearchText(entry.Name)
	doc := normalizeSearchText(document)
	score := 0
	switch {
	case id == queryNorm:
		score += 10000
	case name == queryNorm:
		score += 8000
	case strings.Contains(id, queryNorm):
		score += 3000
	case strings.Contains(name, queryNorm):
		score += 2000
	case strings.Contains(doc, queryNorm):
		score += 1000
	}
	for _, token := range queryTokens {
		if token == "" {
			continue
		}
		switch {
		case strings.Contains(id, token):
			score += 300
		case strings.Contains(name, token):
			score += 200
		case strings.Contains(doc, token):
			score += 80
		}
	}
	return score
}

func (t *UseCapabilityTool) capabilitySchemaSearchData(entry capability.Entry, action string, mcpSchemas map[string]plugin.CachedTool, skillContracts map[string]tool.CapabilityArgumentContract) ([]string, string, bool) {
	var schema json.RawMessage
	if entry.Kind == capability.KindTool {
		if t.registry == nil {
			return nil, "", false
		}
		name := registryToolNameForEntry(entry)
		target, ok := t.registry.Get(name)
		if !ok || entry.ID != "tool:"+name {
			return nil, "", false
		}
		schema = target.Schema()
	} else if entry.Kind == capability.KindMCPTool {
		server, raw, err := parseMCPCapabilityID(entry.ID)
		if err == nil {
			if cached, ok := mcpSchemas[server+"\x00"+raw]; ok {
				schema = cached.Schema
			}
		}
	} else if strings.HasPrefix(entry.ID, "skill:") {
		if skillContracts != nil {
			if contract, ok := skillContracts[strings.TrimPrefix(entry.ID, "skill:")]; ok {
				schema = contract.Schema
			}
		} else if contract, ok := t.capabilityArgumentContract(entry.ID); ok {
			schema = contract.Schema
		}
	}
	names, text, actions := schemaSearchData(schema)
	return names, text, action == "" || slices.Contains(actions, any(action))
}

// mcpSearchSchemaIndex takes one local snapshot per search. The old per-entry
// localMCPTool path deep-copied the whole runtime catalog for every MCP tool,
// making a large 88KB catalog quadratic even though discovery is local-only.
func (t *UseCapabilityTool) mcpSearchSchemaIndex() map[string]plugin.CachedTool {
	index := map[string]plugin.CachedTool{}
	add := func(server string, tools []plugin.CachedTool) {
		for _, cached := range tools {
			key := server + "\x00" + cached.Name
			if _, exists := index[key]; !exists {
				index[key] = cached
			}
		}
	}
	if t.runtime != nil {
		_, cached, _, _, live := t.runtime.CapabilityCatalogState()
		for server, tools := range live {
			add(server, tools)
		}
		for server, tools := range cached {
			add(server, tools)
		}
	} else {
		for server, tools := range t.ensureState().snapshotLiveTools() {
			add(server, tools)
		}
		if t.host != nil {
			for _, spec := range t.specs {
				if live, ok := t.host.CachedTools(spec.Name); ok {
					add(spec.Name, snapshotMCPTools(live))
				}
			}
		}
	}
	if t.registry != nil {
		for _, name := range t.registry.AllNames() {
			target, ok := t.registry.Get(name)
			if !ok {
				continue
			}
			metadata, ok := target.(tool.MCPMetadata)
			if !ok {
				continue
			}
			add(metadata.MCPServerName(), []plugin.CachedTool{{
				Name: metadata.MCPRawToolName(), Description: target.Description(),
				Schema: target.Schema(), ReadOnly: target.ReadOnly(),
			}})
		}
	}
	for _, spec := range t.specs {
		if cached, ok := plugin.LoadCachedSchemaForSpecProfile(spec, t.hostProfileFor()); ok {
			add(spec.Name, cached.Tools)
		}
	}
	return index
}

func schemaSearchData(raw json.RawMessage) ([]string, string, []any) {
	var root struct {
		Properties map[string]struct {
			Enum        []any  `json:"enum"`
			Description string `json:"description"`
		} `json:"properties"`
	}
	if json.Unmarshal(raw, &root) != nil || len(root.Properties) == 0 {
		return nil, "", nil
	}
	names := make([]string, 0, len(root.Properties))
	parts := make([]string, 0, len(root.Properties))
	for name := range root.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		property := root.Properties[name]
		parts = append(parts, name+" "+property.Description)
	}
	return names, strings.Join(parts, " "), root.Properties["action"].Enum
}

func (t *UseCapabilityTool) capabilityArgumentContract(id string) (tool.CapabilityArgumentContract, bool) {
	if t.registry == nil {
		return tool.CapabilityArgumentContract{}, false
	}
	for _, name := range []string{"run_skill", "read_only_skill", "read_skill"} {
		target, ok := t.registry.Get(name)
		if !ok {
			continue
		}
		provider, ok := target.(tool.CapabilityArgumentProvider)
		if !ok {
			continue
		}
		if contract, ok := provider.CapabilityArguments(id); ok {
			return contract, true
		}
	}
	return tool.CapabilityArgumentContract{}, false
}

// localMCPTools returns live/shared-host metadata first, then the already
// registered adapter, then disk/schema cache metadata. It performs no remote
// calls and never starts a server.
func (t *UseCapabilityTool) localMCPTools(server string) ([]plugin.CachedTool, string) {
	if t.runtime != nil {
		_, cached, _, _, live := t.runtime.CapabilityCatalogState()
		if tools := live[server]; len(tools) > 0 {
			return cloneCachedTools(tools), "shared_host"
		}
		if tools := cached[server]; len(tools) > 0 {
			return cloneCachedTools(tools), "disk_cache"
		}
	} else if tools := t.ensureState().snapshotLiveTools()[server]; len(tools) > 0 {
		return cloneCachedTools(tools), "shared_host"
	} else if t.host != nil {
		if live, ok := t.host.CachedTools(server); ok && len(live) > 0 {
			cached := snapshotMCPTools(live)
			t.ensureState().setLiveTools(server, cached)
			return cloneCachedTools(cached), "shared_host"
		}
	}
	if t.registry != nil {
		var registered []plugin.CachedTool
		for _, name := range t.registry.AllNames() {
			target, ok := t.registry.Get(name)
			if !ok {
				continue
			}
			metadata, ok := target.(tool.MCPMetadata)
			if !ok || metadata.MCPServerName() != server {
				continue
			}
			registered = append(registered, plugin.CachedTool{
				Name:        metadata.MCPRawToolName(),
				Description: target.Description(),
				Schema:      target.Schema(),
				ReadOnly:    target.ReadOnly(),
			})
		}
		if len(registered) > 0 {
			sort.Slice(registered, func(i, j int) bool { return registered[i].Name < registered[j].Name })
			return registered, "shared_host"
		}
	}
	if spec, ok := t.specFor(server); ok {
		if cached, ok := plugin.LoadCachedSchemaForSpecProfile(spec, t.hostProfileFor()); ok && len(cached.Tools) > 0 {
			return cloneCachedTools(cached.Tools), "disk_cache"
		}
	}
	return nil, ""
}

func (t *UseCapabilityTool) localMCPTool(server, raw string) (plugin.CachedTool, string, bool) {
	tools, source := t.localMCPTools(server)
	for _, candidate := range tools {
		if candidate.Name == raw {
			return candidate, source, true
		}
	}
	return plugin.CachedTool{}, source, false
}

func normalizeSearchText(value string) string {
	var b strings.Builder
	var previous rune
	for i, r := range value {
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(previous) || unicode.IsDigit(previous)) {
			b.WriteByte(' ')
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteByte(' ')
		}
		previous = r
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func truncateSearchDescription(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 240 {
		return value
	}
	cut := 237
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut] + "..."
}
