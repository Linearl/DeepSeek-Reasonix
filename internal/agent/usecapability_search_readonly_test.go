package agent

// tl2453: read-only subagents and the planner must be able to run
// use_capability discovery actions (list/search/inspect) against their
// role-scoped catalog, while every write-shaped or malformed search stays
// blocked. These tests pin the readOnlyExecutionBlock search branch
// (agent.go) and the restricted-proxy leak guard for search results.
//
// 破坏即红: reverting the "search" case in readOnlyExecutionBlock turns
// TestReadOnlyExecutionAllowsSearchDiscoveryPerRole red on the ro and plan
// paths (the two reported repro paths); weakening the three-condition guard
// turns TestReadOnlyExecutionBlocksPseudoSearchShapes red.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/capability"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// searchReadonlyCatalog is the discovery fixture: one native reader whose id
// ranks first for the query "grep", one decoy reader, mirroring the eval
// report's probe (report 20261223, roles.<role>.probes).
func searchReadonlyCatalog() capability.Catalog {
	return capability.Catalog{Entries: []capability.Entry{
		{ID: "tool:grep", Kind: capability.KindTool, Name: "grep", ToolName: "grep", Description: "search file contents with a regex", ReadOnly: true},
		{ID: "tool:read_file", Kind: capability.KindTool, Name: "read_file", ToolName: "read_file", Description: "read one file", ReadOnly: true},
	}}
}

func newSearchReadonlyParentRegistry() *tool.Registry {
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "grep", readOnly: true})
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	reg.Add(fakeTool{name: "write_file", readOnly: false})
	reg.Add(NewUseCapabilityTool(context.Background(), nil, nil, reg, capability.NewLedger(), nil, searchReadonlyCatalog))
	return reg
}

// runRoleToolProbe runs one use_capability call through a full agent loop with
// a scripted model and returns the tool-result message the NEXT provider
// request carries — the acceptance contract checks the tool return the model
// actually sees, not the process exit code (report 20261223 repro shape).
func runRoleToolProbe(t *testing.T, reg *tool.Registry, opts Options, args string) string {
	t.Helper()
	probe := testutil.NewMock("role-probe",
		testutil.Turn{ToolCalls: []provider.ToolCall{{ID: "p1", Name: "use_capability", Arguments: args}}},
		testutil.Turn{Text: "done"},
	)
	a := New(probe, reg, NewSession("sys"), opts, event.Discard)
	if err := a.Run(context.Background(), "inspect available tools"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	rs := probe.Requests()
	if len(rs) < 2 {
		t.Fatalf("provider requests = %d, want tool round + final", len(rs))
	}
	for _, m := range rs[1].Messages {
		if m.Role == provider.RoleTool {
			return m.Content
		}
	}
	t.Fatal("no tool result message in the follow-up request")
	return ""
}

// TestReadOnlyExecutionAllowsSearchDiscoveryPerRole is the 12-combo matrix:
// four roles (normal, rw subagent, ro subagent, planner) x three discovery
// actions, each verified through the simulated model's follow-up request.
// Every role's catalog can see grep, so every search's first hit must be
// tool:grep.
func TestReadOnlyExecutionAllowsSearchDiscoveryPerRole(t *testing.T) {
	parent := newSearchReadonlyParentRegistry()
	roles := []struct {
		name string
		reg  *tool.Registry
		opts Options
	}{
		{"normal", parent, Options{}},
		{"rw", SubagentToolRegistryForDepth(parent, nil, 1, 1), Options{}},
		{"ro", ReadOnlySubagentToolRegistryForDepth(parent, nil, 1, 1), Options{ReadOnlyExecution: true}},
		{"plan", PlannerToolRegistry(parent), Options{ReadOnlyExecution: true}},
	}
	for _, role := range roles {
		t.Run(role.name+"/search", func(t *testing.T) {
			out := runRoleToolProbe(t, role.reg, role.opts, `{"action":"search","query":"grep"}`)
			if strings.Contains(out, "unknown dynamic capability action") || strings.Contains(out, "blocked") {
				t.Fatalf("search was rejected:\n%s", out)
			}
			var payload struct {
				Results []struct {
					CapabilityID string `json:"capability_id"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(out), &payload); err != nil {
				t.Fatalf("search output is not a JSON payload:\n%s", out)
			}
			if len(payload.Results) == 0 || payload.Results[0].CapabilityID != "tool:grep" {
				t.Fatalf("first search hit = %+v, want tool:grep", payload.Results)
			}
		})
		t.Run(role.name+"/inspect", func(t *testing.T) {
			out := runRoleToolProbe(t, role.reg, role.opts, `{"action":"inspect","capability_id":"tool:grep"}`)
			if strings.Contains(out, "blocked") || !strings.Contains(out, "tool:grep") {
				t.Fatalf("inspect outcome:\n%s", out)
			}
		})
		t.Run(role.name+"/list", func(t *testing.T) {
			out := runRoleToolProbe(t, role.reg, role.opts, `{"action":"list","kind":"tool","limit":1}`)
			if strings.Contains(out, "blocked") {
				t.Fatalf("list outcome:\n%s", out)
			}
		})
	}
}

// TestReadOnlyExecutionBlocksPseudoSearchShapes is the reverse pin: a resolved
// search that misses any of the three conditions (ReadOnly, SkipExecute,
// nil Target) stays blocked with zero target side effects. Matching the action
// name alone must never pass the gate.
func TestReadOnlyExecutionBlocksPseudoSearchShapes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		needsTarget bool
		mutate      func(*tool.ResolvedCall, tool.Tool)
	}{
		{name: "missing readonly flag", mutate: func(rc *tool.ResolvedCall, _ tool.Tool) { rc.ReadOnly = false }},
		{name: "requires execution", needsTarget: true, mutate: func(rc *tool.ResolvedCall, _ tool.Tool) { rc.SkipExecute = false }},
		{name: "carries execution target", needsTarget: true, mutate: func(rc *tool.ResolvedCall, target tool.Tool) {
			rc.Target = target
			rc.TargetName = target.Name()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			target := readOnlyBoundaryTarget{name: "mcp__test__writer", readOnly: false, calls: &calls}
			resolved := tool.ResolvedCall{ProxyAction: "search", SkipExecute: true, ReadOnly: true}
			tc.mutate(&resolved, target)
			out := executeReadOnlyBoundaryCall(t, resolved)
			if !out.blocked || !strings.Contains(out.output, "read-only agent") {
				t.Fatalf("pseudo search outcome = %+v, want block", out)
			}
			if calls != 0 {
				t.Fatalf("target Execute calls = %d, want 0", calls)
			}
		})
	}
}

// TestReadOnlyExecutionStillBlocksUnknownProxyAction keeps the default branch
// honest: adding search to the discovery case must not soften the rejection of
// actions that never existed.
func TestReadOnlyExecutionStillBlocksUnknownProxyAction(t *testing.T) {
	out := executeReadOnlyBoundaryCall(t, tool.ResolvedCall{ProxyAction: "export", SkipExecute: true, ReadOnly: true})
	if !out.blocked || !strings.Contains(out.output, "unknown dynamic capability action") {
		t.Fatalf("unknown action outcome = %+v, want block", out)
	}
}

// TestRestrictedProxySearchDoesNotLeakOutsideAllowlist pins the leak half of
// the acceptance: a subagent whose explicit allowlist names only an MCP server
// must not see tool:grep in search results, even though the unrestricted
// catalog can rank it.
func TestRestrictedProxySearchDoesNotLeakOutsideAllowlist(t *testing.T) {
	parent := newSearchReadonlyParentRegistry()
	ro := ReadOnlySubagentToolRegistryForDepth(parent, []string{"mcp-server:teamsrv"}, 1, 1)
	proxy, ok := ro.Get("use_capability")
	if !ok {
		t.Fatal("restricted capability proxy missing from the allowlisted registry")
	}
	if _, ok := proxy.(*restrictedCapabilityProxy); !ok {
		t.Fatalf("proxy = %T, want restrictedCapabilityProxy", proxy)
	}
	out := runRoleToolProbe(t, ro, Options{ReadOnlyExecution: true}, `{"action":"search","query":"grep"}`)
	if strings.Contains(out, "tool:grep") {
		t.Fatalf("search leaked a capability outside the allowlist:\n%s", out)
	}
	var payload struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("search output is not a JSON payload:\n%s", out)
	}
	if len(payload.Results) != 0 {
		t.Fatalf("filtered search results = %v, want empty", payload.Results)
	}
}

// TestRestrictedProxyAbsentWithoutMCPAllowlist pins the fail-closed sibling:
// an allowlist without any MCP entry installs no proxy at all, so discovery
// cannot become a side channel around the profile boundary.
func TestRestrictedProxyAbsentWithoutMCPAllowlist(t *testing.T) {
	ro := ReadOnlySubagentToolRegistryForDepth(newSearchReadonlyParentRegistry(), []string{"read_file"}, 1, 1)
	if _, ok := ro.Get("use_capability"); ok {
		t.Fatal("use_capability installed for an allowlist without MCP entries")
	}
}
