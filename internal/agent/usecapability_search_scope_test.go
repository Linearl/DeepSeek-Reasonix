package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/capability"
	"reasonix/internal/plugin"
	"reasonix/internal/tool"
)

func TestSearchScopeAllowlistBeforeLimit(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(stubTool{"grep"})
	const allowed = "mcp-tool:team/grep"
	cat := capability.Catalog{Entries: []capability.Entry{
		{ID: "tool:grep", Name: "grep", Kind: capability.KindTool, ReadOnly: true},
		{ID: "mcp-tool:other/grep", Name: "other/grep", Kind: capability.KindMCPTool, ReadOnly: true},
		{ID: allowed, Name: "team/grep", Kind: capability.KindMCPTool, ReadOnly: true, Status: capability.StatusConfigured},
	}}
	parent := NewUseCapabilityTool(t.Context(), nil, nil, reg, nil, nil, func() capability.Catalog { return cat })
	reg.Add(parent)
	sub := ReadOnlySubagentToolRegistry(reg, []string{allowed})
	proxy, ok := sub.Get("use_capability")
	if !ok {
		t.Fatal("restricted frontend missing")
	}
	raw := json.RawMessage(`{"action":"search","query":"grep","limit":1}`)
	check := func(out string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Results []capabilitySearchResult `json:"results"`
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil || len(payload.Results) != 1 ||
			payload.Results[0].CapabilityID != allowed || strings.Contains(out, "tool:grep") || strings.Contains(out, "other/grep") {
			t.Fatalf("authorized hit lost at limit 1: %s (%v)", out, err)
		}
	}
	check(proxy.Execute(t.Context(), raw))
	resolved, err := proxy.(tool.CallResolver).ResolveCall(t.Context(), raw)
	check(resolved.Result, err)
	if !resolved.ReadOnly || !resolved.SkipExecute || resolved.Target != nil {
		t.Fatalf("unexpected discovery shape: %+v", resolved)
	}
	check(runRoleToolProbe(t, sub, Options{ReadOnlyExecution: true}, string(raw)), nil)
	if hits := searchBuiltinHits(t, parent, "grep"); len(hits) != 3 || hits[0].CapabilityID != "tool:grep" {
		t.Fatalf("filter affected parent: %+v", hits)
	}
	if _, err := proxy.(tool.CallResolver).ResolveCall(t.Context(), json.RawMessage(`{"action":"call","capability_id":"tool:grep"}`)); err == nil {
		t.Fatal("restricted execution unexpectedly allowed a native tool")
	}
}

func TestSearchScopeRoleAndDepth(t *testing.T) {
	reg := tool.NewRegistry()
	for _, name := range []string{"grep", "read_file"} {
		reg.Add(fakeTool{name: name, readOnly: true})
	}
	for _, name := range []string{"write_file", "task", "send_message", "talk_to_session"} {
		reg.Add(fakeTool{name: name})
	}
	reg.Add(NewSessionHubTool(SessionHubTargets{Send: fakeTool{name: "talk_to_session"}}))
	cat := capability.BuildCatalog(capability.CatalogOptions{Tools: reg.AllContractEntries()})
	reg.Add(NewUseCapabilityTool(t.Context(), nil, nil, reg, nil, nil, func() capability.Catalog { return cat }))
	for _, tc := range []struct {
		name   string
		reg    *tool.Registry
		hidden []string
	}{
		{"read-only", ReadOnlySubagentToolRegistry(reg, nil), []string{"write_file", "task", "send_message", "session_hub"}},
		{"planner", PlannerToolRegistry(reg), []string{"write_file", "task", "send_message", "session_hub"}},
		{"depth limit", SubagentToolRegistryForDepth(reg, nil, 1, 1), []string{"task", "send_message"}},
		{"depth available", SubagentToolRegistryForDepth(reg, nil, 1, 2), []string{"send_message"}},
		{"explicit proxy", SubagentToolRegistry(reg, []string{"use_capability", "grep"}), []string{"write_file", "task", "send_message", "read_file", "session_hub"}},
		{"parent", reg, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy, ok := tc.reg.Get("use_capability")
			if !ok {
				t.Fatal("missing frontend")
			}
			for _, query := range []string{"grep", "read_file", "write_file", "task", "send_message", "session_hub"} {
				hits := searchBuiltinHits(t, proxy, query)
				present := len(hits) > 0 && hits[0].CapabilityID == "tool:"+query
				if present == slices.Contains(tc.hidden, query) {
					t.Errorf("%s: unexpected visibility %+v", query, hits)
				}
				for _, hit := range hits {
					if slices.Contains(tc.hidden, hit.Name) {
						t.Errorf("%s: inherited a forbidden result %+v", query, hit)
					}
				}
			}
			if slices.Contains(tc.hidden, "session_hub") {
				for _, q := range []string{"talk_to_session", "给别的会话发消息"} {
					if hits := searchBuiltinHits(t, proxy, q); len(hits) != 0 {
						t.Errorf("hidden hub leaked for %q: %+v", q, hits)
					}
				}
			}
		})
	}
}

func TestSearchScopeExternalStatusAndOrder(t *testing.T) {
	reg := tool.NewRegistry()
	cat := capability.Catalog{Entries: []capability.Entry{
		{ID: "mcp-server:grep", Name: "grep", Kind: capability.KindMCPServer, Status: capability.StatusDisabled},
		{ID: "mcp-tool:a/grep", Name: "grep", Kind: capability.KindMCPTool, Status: capability.StatusFailed},
		{ID: "mcp-tool:b/grep", Name: "grep", Kind: capability.KindMCPTool, Status: capability.StatusDisabled},
		{ID: "mcp-tool:z/grep", Name: "z/grep", Kind: capability.KindMCPTool, Status: capability.StatusConfigured, ReadOnly: true},
		{ID: "mcp-tool:c/grep", Name: "c/grep", Kind: capability.KindMCPTool, Status: capability.StatusReady, Destructive: true},
		{ID: "mcp-tool:d/grep", Name: "d/grep", Kind: capability.KindMCPTool, Status: capability.StatusReady},
	}}
	reg.Add(NewUseCapabilityTool(t.Context(), nil, nil, reg, nil, nil, func() capability.Catalog { return cat }))
	for _, tc := range []struct {
		reg  *tool.Registry
		want []string
	}{
		{reg, []string{"c/grep", "d/grep", "z/grep"}},
		{PlannerToolRegistry(reg), []string{"d/grep", "z/grep"}},
		{ReadOnlySubagentToolRegistry(reg, nil), []string{"z/grep"}},
	} {
		proxy, ok := tc.reg.Get("use_capability")
		if !ok {
			t.Fatal("missing frontend")
		}
		hits := searchBuiltinHits(t, proxy, "grep")
		var names []string
		for _, hit := range hits {
			names = append(names, hit.Name)
		}
		if !slices.Equal(names, tc.want) {
			t.Errorf("got %v, want %v", names, tc.want)
		}
	}
}

func TestSearchScopeChildGroupAndWrapper(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "bash"})
	reg.Add(fakeTool{name: "create_worktree"})
	reg.Add(fakeTool{name: "inspect_worktree_merge", readOnly: true})
	cat := capability.BuildCatalog(capability.CatalogOptions{Tools: reg.AllContractEntries()})
	parent := NewUseCapabilityTool(t.Context(), nil, nil, reg, nil, nil, func() capability.Catalog { return cat })
	reg.Add(parent)
	sub := ReadOnlySubagentToolRegistry(reg, nil)
	proxy, ok := sub.Get("use_capability")
	if !ok {
		t.Fatal("missing child frontend")
	}
	hits := searchBuiltinHits(t, proxy, "tool:group/worktree")
	if len(hits) == 0 || hits[0].Kind != string(capability.KindGroup) ||
		strings.Contains(hits[0].Description, "create_worktree") || !strings.Contains(hits[0].Description, "inspect_worktree_merge") {
		t.Fatalf("unexpected child group: %+v", hits)
	}
	if got := searchBuiltinHits(t, proxy, "bash"); len(got) != 0 {
		t.Fatalf("the parent bash is not the child's read-only wrapper: %+v", got)
	}
	hits = searchBuiltinHits(t, parent, "tool:group/worktree")
	if len(hits) == 0 || !strings.Contains(hits[0].Description, "create_worktree") {
		t.Fatalf("child changed the parent group: %+v", hits)
	}
}

func TestSearchScopeRuntimeSwitchWithStaleCatalog(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	cat := capability.Catalog{Entries: []capability.Entry{
		{ID: "mcp-server:demo", Name: "demo", Kind: capability.KindMCPServer, Status: capability.StatusConfigured},
		{ID: "mcp-tool:demo/lookup", Name: "demo/lookup", Kind: capability.KindMCPTool, Status: capability.StatusConfigured},
	}}
	runtime := NewMCPCapabilityRuntime(t.Context(), nil, []plugin.Spec{{Name: "demo", Authorized: true}}, tool.NewRegistry(), func() capability.Catalog { return cat })
	proxy := runtime.NewFrontend(nil, nil)
	for _, enabled := range []bool{true, false, true} {
		if !runtime.SetServerEnabled("demo", enabled) {
			t.Fatal("missing runtime server")
		}
		hits := searchBuiltinHits(t, proxy, "demo")
		if enabled && len(hits) != 2 || !enabled && len(hits) != 0 {
			t.Errorf("enabled=%t: %+v", enabled, hits)
		}
	}
}

func TestSearchScopeFrontedBeforeSameNameSkill(t *testing.T) {
	reg := tool.NewRegistry()
	send := stubTool{"talk_to_session"}
	reg.Add(send)
	reg.Add(NewSessionHubTool(SessionHubTargets{Send: send}))
	cat := capability.BuildCatalog(capability.CatalogOptions{Tools: reg.AllContractEntries()})
	cat.Entries = append(cat.Entries, capability.Entry{ID: "skill:talk_to_session", Name: "talk_to_session", Kind: capability.KindSkill})
	proxy := NewUseCapabilityTool(t.Context(), nil, nil, reg, nil, nil, func() capability.Catalog { return cat })
	hits := searchBuiltinHits(t, proxy, "talk_to_session")
	if len(hits) < 2 || hits[0].CapabilityID != "tool:session_hub" || hits[1].CapabilityID != "skill:talk_to_session" {
		t.Fatalf("legacy navigation lost to skill: %+v", hits)
	}
	hits = searchBuiltinHits(t, proxy, "skill:talk_to_session")
	if len(hits) == 0 || hits[0].CapabilityID != "skill:talk_to_session" {
		t.Fatalf("explicit skill ID should remain first: %+v", hits)
	}
}
