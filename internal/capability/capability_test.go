package capability

import (
	"fmt"
	"strings"
	"testing"

	"reasonix/internal/skill"
	"reasonix/internal/tool"
)

func TestRoutePrefersReviewSkillForReviewRequest(t *testing.T) {
	entries := SkillEntries([]skill.Skill{{
		Name:        "review",
		Description: "review code for bugs",
		Scope:       skill.ScopeBuiltin,
	}}, []tool.ContractEntry{{Name: "run_skill"}})

	decision := Route("帮我看看这段代码有没有问题", entries)
	if len(decision.Candidates) == 0 {
		t.Fatal("Route returned no candidates")
	}
	got := decision.Candidates[0]
	if got.Entry.ID != "skill:review" || got.Policy != AutoUsePrefer {
		t.Fatalf("candidate = %+v, want review/prefer", got)
	}
}

func TestRouteRequiresExplicitSkill(t *testing.T) {
	entries := SkillEntries([]skill.Skill{{
		Name:        "audit",
		Description: "audit something",
		Scope:       skill.ScopeProject,
	}}, []tool.ContractEntry{{Name: "run_skill"}})

	decision := Route("请使用 audit skill 检查一下", entries)
	if len(decision.Candidates) == 0 {
		t.Fatal("Route returned no candidates")
	}
	if got := decision.Candidates[0].Policy; got != AutoUseRequire {
		t.Fatalf("policy = %s, want require", got)
	}
}

func TestRouteRespectsSkillAutoUseMetadata(t *testing.T) {
	entries := SkillEntries([]skill.Skill{
		{
			Name:        "quiet",
			Description: "quiet skill",
			Scope:       skill.ScopeProject,
			Triggers:    []string{"inspect"},
			AutoUse:     "off",
		},
		{
			Name:        "gentle",
			Description: "gentle skill",
			Scope:       skill.ScopeProject,
			Triggers:    []string{"inspect"},
			AutoUse:     "suggest",
		},
	}, []tool.ContractEntry{{Name: "run_skill"}})

	decision := Route("please inspect this", entries)
	if len(decision.Candidates) != 1 {
		t.Fatalf("candidates = %+v, want exactly the suggest skill", decision.Candidates)
	}
	if got := decision.Candidates[0]; got.Entry.ID != "skill:gentle" || got.Policy != AutoUseSuggest {
		t.Fatalf("candidate = %+v, want gentle/suggest", got)
	}
}

func TestRouteKeepsAllStrongCandidatesBeforeSuggestBudget(t *testing.T) {
	entries := make([]Entry, 0, 8)
	for i := range 6 {
		entries = append(entries, Entry{ID: fmt.Sprintf("skill:required-%d", i), Kind: KindSkill, Name: fmt.Sprintf("required-%d", i), AutoUse: AutoUsePrefer, Triggers: []string{"ship"}})
	}
	entries = append(entries,
		Entry{ID: "skill:suggest-a", Kind: KindSkill, Name: "suggest-a", AutoUse: AutoUseSuggest, Triggers: []string{"ship"}},
		Entry{ID: "skill:suggest-b", Kind: KindSkill, Name: "suggest-b", AutoUse: AutoUseSuggest, Triggers: []string{"ship"}},
	)

	decision := Route("ship this", entries)
	if len(decision.Candidates) != 6 {
		t.Fatalf("candidates = %d, want all 6 strong candidates", len(decision.Candidates))
	}
	for _, candidate := range decision.Candidates {
		if candidate.Policy != AutoUsePrefer {
			t.Fatalf("suggest candidate displaced a strong candidate: %+v", candidate)
		}
	}
}

func TestRouteClosedLoopPromotesMatchedBuiltinSkills(t *testing.T) {
	entries := []Entry{
		{ID: "skill:explore", Kind: KindSkill, Name: "explore", Source: string(skill.ScopeBuiltin), AutoUse: AutoUseSuggest, Triggers: []string{"调用链"}},
		{ID: "skill:custom", Kind: KindSkill, Name: "custom", Source: string(skill.ScopeProject), AutoUse: AutoUseSuggest, Triggers: []string{"调用链"}},
	}
	decision := RouteClosedLoop("分析调用链", entries)
	if !decision.ClosedLoop || len(decision.Candidates) != 2 {
		t.Fatalf("delivery decision = %+v", decision)
	}
	if decision.Candidates[0].Entry.ID != "skill:explore" || decision.Candidates[0].Policy != AutoUsePrefer {
		t.Fatalf("built-in candidate was not promoted: %+v", decision.Candidates)
	}
	if decision.Candidates[1].Entry.ID != "skill:custom" || decision.Candidates[1].Policy != AutoUseSuggest {
		t.Fatalf("custom authored policy changed: %+v", decision.Candidates)
	}
}

func TestRoutePrefersGitHubMCPForIssueLookup(t *testing.T) {
	entries := ToolEntries([]tool.ContractEntry{{
		Name:        "mcp__github__search_issues",
		Description: "search GitHub issues",
		ReadOnly:    true,
	}})

	decision := Route("查一下 GitHub issue 里有没有相关反馈", entries)
	if len(decision.Candidates) == 0 {
		t.Fatal("Route returned no candidates")
	}
	got := decision.Candidates[0]
	if got.Entry.ID != "mcp-tool:github/search_issues" || got.Policy != AutoUsePrefer {
		t.Fatalf("candidate = %+v, want github mcp/prefer", got)
	}
}

func TestRouteDoesNotPreferFailedCachedMCPTool(t *testing.T) {
	entries := []Entry{{
		ID:            "mcp-tool:github/search_issues",
		Kind:          KindMCPTool,
		Name:          "github/search_issues",
		Source:        "github",
		Status:        StatusFailed,
		ConnectSource: "mcp",
		ConnectName:   "github",
	}}

	decision := Route("查一下 GitHub issue 里有没有相关反馈", entries)
	if len(decision.Candidates) != 0 {
		t.Fatalf("failed cached MCP tool was still routed: %+v", decision.Candidates)
	}
}

func TestRenderTransientBlockMentionsConnectSource(t *testing.T) {
	// tl2192 换代：建议子句点名的连接工具必须存在于当轮注册表。旧行为
	// （无条件产出 first call connect_tool_source）正是本件要修的幽灵引导。
	// 回归锚=KnownTools 含连接工具时建议照常产出（不误杀现存工具）。
	decision := RouteDecision{
		Candidates: []RouteCandidate{{
			Entry: Entry{
				ID:            "skill:review",
				Kind:          KindSkill,
				Name:          "review",
				Status:        StatusConfigured,
				ConnectSource: "skills",
				ConnectTool:   "connect_tool_source",
			},
			Policy: AutoUsePrefer,
			Reason: "matched",
		}},
		KnownTools: map[string]bool{"connect_tool_source": true},
	}

	block := RenderTransientBlock(decision)
	for _, want := range []string{`<capability-route version="1">`, `source:skills`, `connect_tool_source`} {
		if !strings.Contains(block, want) {
			t.Fatalf("block missing %q:\n%s", want, block)
		}
	}
}

// TestRenderTransientBlockSuppressesRetiredConnectTool is the tl2192
// 破坏即红 guard (direction 1): a suggestion word-list entry pointing at a
// retired tool must not produce a call suggestion in the route block.
func TestRenderTransientBlockSuppressesRetiredConnectTool(t *testing.T) {
	decision := RouteDecision{
		Candidates: []RouteCandidate{{
			Entry: Entry{
				ID:            "skill:review",
				Kind:          KindSkill,
				Name:          "review",
				Status:        StatusConfigured,
				ConnectSource: "skills",
				ConnectTool:   "connect_tool_source",
			},
			Policy: AutoUsePrefer,
			Reason: "matched",
		}},
		// Live registry without the retired tool (production shape since the
		// tool's retirement; judging source docs/TOOL_CONTRACT.md).
		KnownTools: map[string]bool{"use_capability": true, "bash": true},
	}

	block := RenderTransientBlock(decision)
	if strings.Contains(block, "connect_tool_source") {
		t.Fatalf("route block still suggests the retired connect tool:\n%s", block)
	}
	if strings.Contains(block, "source:skills") {
		t.Fatalf("route block still redirects the target into the source: namespace:\n%s", block)
	}
	for _, want := range []string{"skill:review", "(status=configured)"} {
		if !strings.Contains(block, want) {
			t.Fatalf("degraded entry line lost %q:\n%s", want, block)
		}
	}
}

// TestRouteCatalogReconcilesConnectGuidance is the tl2192 build-time guard:
// BuildCatalog must clear connect guidance fields when the connect tool is
// absent from the live registry, and keep them (with ConnectTool resolved)
// when it is present.
func TestRouteCatalogReconcilesConnectGuidance(t *testing.T) {
	skills := []skill.Skill{{Name: "review", Description: "review code", Scope: skill.ScopeBuiltin}}

	// Retired-tool shape: no connect tool in the registry.
	catalog := BuildCatalog(CatalogOptions{
		Skills: skills,
		Tools:  []tool.ContractEntry{{Name: "use_capability"}, {Name: "bash"}},
	})
	var skillEntry *Entry
	for i := range catalog.Entries {
		if catalog.Entries[i].ID == "skill:review" {
			skillEntry = &catalog.Entries[i]
			break
		}
	}
	if skillEntry == nil {
		t.Fatal("skill entry missing from catalog")
	}
	if skillEntry.ConnectSource != "" || skillEntry.ConnectName != "" || skillEntry.ConnectTool != "" {
		t.Fatalf("connect guidance survived reconciliation without a connect tool: %+v", *skillEntry)
	}

	// Legacy shape: a registered connect tool keeps guidance, resolved.
	catalog = BuildCatalog(CatalogOptions{
		Skills: skills,
		Tools:  []tool.ContractEntry{{Name: "use_capability"}, {Name: "connect_tool_source"}},
	})
	for i := range catalog.Entries {
		if catalog.Entries[i].ID == "skill:review" {
			e := catalog.Entries[i]
			if e.ConnectSource != "skills" || e.ConnectTool != "connect_tool_source" {
				t.Fatalf("registered connect tool lost guidance: %+v", e)
			}
			block := RenderTransientBlock(RouteDecision{Candidates: []RouteCandidate{{Entry: e, Policy: AutoUsePrefer, Reason: "matched"}}, KnownTools: map[string]bool{"connect_tool_source": true}})
			if !strings.Contains(block, `first call connect_tool_source with source="skills"`) {
				t.Fatalf("legacy guidance shape not preserved:\n%s", block)
			}
			return
		}
	}
	t.Fatal("skill entry missing from legacy catalog")
}

// TestRenderTransientBlockSuppressesUnregisteredProxyGuidance guards the
// use_capability guidance clause symmetrically: when the proxy tool is
// absent from the live registry the clause is suppressed; when present it
// renders (no false kill).
func TestRenderTransientBlockSuppressesUnregisteredProxyGuidance(t *testing.T) {
	candidate := RouteCandidate{Entry: Entry{
		ID:            "mcp-tool:github/search_issues",
		Kind:          KindMCPTool,
		Name:          "github/search_issues",
		Source:        "github",
		Status:        StatusConfigured,
		ConnectSource: "mcp",
		ConnectName:   "github",
	}, Policy: AutoUsePrefer, Reason: "matched"}

	absent := RenderTransientBlock(RouteDecision{
		Candidates:      []RouteCandidate{candidate},
		ClosedLoop:      true,
		CapabilityProxy: true,
		KnownTools:      map[string]bool{"bash": true},
	})
	if strings.Contains(absent, "use_capability") {
		t.Fatalf("proxy guidance rendered while use_capability is unregistered:\n%s", absent)
	}

	present := RenderTransientBlock(RouteDecision{
		Candidates:      []RouteCandidate{candidate},
		ClosedLoop:      true,
		CapabilityProxy: true,
		KnownTools:      map[string]bool{"use_capability": true},
	})
	if !strings.Contains(present, `call use_capability(action="call", capability_id="mcp-tool:github/search_issues"`) {
		t.Fatalf("existing proxy tool suggestion was falsely killed:\n%s", present)
	}
}

// TestKnownToolsNilKeepsLegacyRender pins the nil-KnownTools compatibility
// behavior: decisions constructed without a host registry still render the
// guidance clauses, so callers that never opt into validation are unaffected.
func TestKnownToolsNilKeepsLegacyRender(t *testing.T) {
	decision := RouteDecision{
		Candidates: []RouteCandidate{{
			Entry: Entry{
				ID:            "mcp-tool:github/search_issues",
				Kind:          KindMCPTool,
				Name:          "github/search_issues",
				Source:        "github",
				Status:        StatusConfigured,
				ConnectSource: "mcp",
				ConnectName:   "github",
				ConnectTool:   "connect_tool_source",
			},
			Policy: AutoUsePrefer,
			Reason: "matched",
		}},
	}
	block := RenderTransientBlock(decision)
	if !strings.Contains(block, "first call") {
		t.Fatalf("nil KnownTools lost legacy guidance clauses:\n%s", block)
	}
}
