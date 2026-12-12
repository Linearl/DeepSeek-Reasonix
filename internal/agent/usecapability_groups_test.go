package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/capability"
	"reasonix/internal/tool"
)

// groupTestFrontend builds a UseCapabilityTool whose catalog carries the
// group layer: the given builtin tools, tagged and joined by the real
// BuildCatalog under CapabilityGroups=true. registry holds the same tools so
// provider-visible filtering behaves like a real boot.
func groupTestFrontend(t *testing.T, toolNames []string) *UseCapabilityTool {
	t.Helper()
	reg := tool.NewRegistry()
	for _, name := range toolNames {
		reg.Add(stubTool{name: name})
	}
	// None of the stubs is a provider-visible core tool: list must render
	// them as catalog entries (real boots mark core tools explicitly).
	reg.SetProviderVisibleTools([]string{})
	catalogFn := func() capability.Catalog {
		entries := make([]tool.ContractEntry, 0, len(toolNames))
		for _, name := range toolNames {
			entries = append(entries, tool.ContractEntry{Name: name, Description: "stub " + name})
		}
		return capability.BuildCatalog(capability.CatalogOptions{Tools: entries})
	}
	return NewUseCapabilityTool(context.Background(), nil, nil, reg, nil, nil, catalogFn)
}

type stubTool struct{ name string }

func (s stubTool) Name() string        { return s.name }
func (s stubTool) Description() string { return "stub " + s.name }
func (s stubTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}
func (s stubTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	return "stub " + s.name, nil
}
func (s stubTool) ReadOnly() bool { return true }

// TestGroupInspectCardSession: inspect tool:group/session returns the served
// group card — since tl2179 (开关退役) exactly one renderer exists
// (inspectGroupCard, reached via the resolveDiscovery intercept): a one-line
// scenario, a member table of only the members registered in this session,
// and the copy-paste call example. Anti-ghost semantics on the served face:
// absent members are left out of the table entirely (absent, not flagged), so
// member_count always equals the table it counts. The card never fabricates
// the shadowed 955 L2 face (per-row registered/action flags, examples array).
func TestGroupInspectCardSession(t *testing.T) {
	frontend := groupTestFrontend(t, []string{"rename_session", "search_sessions"})
	out, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"inspect","capability_id":"tool:group/session"}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Kind     string `json:"kind"`
		Entry    string `json:"entry"`
		Scenario string `json:"scenario"`
		Members  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"members"`
		MemberCount int            `json:"member_count"`
		CallExample map[string]any `json:"call_example"`
		Note        string         `json:"note"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if payload.Kind != "group" {
		t.Fatalf("kind = %q, want group", payload.Kind)
	}
	if payload.Scenario == "" {
		t.Error("scenario line must be present on the group card")
	}
	if len(payload.Members) != 2 || payload.MemberCount != 2 {
		t.Fatalf("member table = %d rows member_count = %d, want 2/2 (only the stubs are registered):\n%s", len(payload.Members), payload.MemberCount, out)
	}
	found := map[string]bool{}
	for _, m := range payload.Members {
		found[m.ID] = true
	}
	if !found["tool:rename_session"] || !found["tool:search_sessions"] {
		t.Errorf("registered members must be listed: %v", found)
	}
	if found["tool:manage_sessions"] {
		t.Error("manage_sessions is NOT registered in this session — the served card must leave absent members out entirely (anti-ghost)")
	}
	if payload.MemberCount != len(payload.Members) {
		t.Errorf("member_count %d must equal the rendered table %d", payload.MemberCount, len(payload.Members))
	}
	if payload.CallExample == nil {
		t.Error("group card must carry the copy-paste call example")
	}
	// session_hub not registered in this stub → no entry key on the card.
	if payload.Entry != "" || strings.Contains(out, `"entry"`) {
		t.Errorf("entry must stay absent without session_hub registered, got %q:\n%s", payload.Entry, out)
	}
	if payload.Note != "" {
		t.Errorf("note must stay empty while members are present, got %q", payload.Note)
	}
	// The shadowed 955 L2 face must never leak onto the served card
	// (call_example's own "action" key is legitimate; the L2-unique keys are
	// the per-row "registered" flag and the "examples" array).
	if strings.Contains(out, `"registered"`) || strings.Contains(out, `"examples"`) {
		t.Errorf("card must not fabricate the retired L2 face (registered/examples keys):\n%s", out)
	}
}

// TestGroupInspectCardIM: the second first-batch card.
func TestGroupInspectCardIM(t *testing.T) {
	frontend := groupTestFrontend(t, []string{"qq", "channel_send"})
	out, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"inspect","capability_id":"tool:group/im"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"tool:qq"`) || !strings.Contains(out, `"tool:channel_send"`) {
		t.Errorf("im card must list qq and channel_send members:\n%s", out)
	}
	if !strings.Contains(out, "QQ") && !strings.Contains(out, "qq") {
		t.Errorf("im card scenario must mention QQ:\n%s", out)
	}
}

// TestGroupInspectDirectoryOnlyGroups: the non-entry groups return the same
// compact directory card as every group since tl2179 (开关退役 — there is no
// second card face anymore): scenario line, only the registered member rows,
// member_count matching the table, the copy-paste call example — and never
// the retired 955 L2 face. A group with no registered member in this session
// says so explicitly with an empty table (anti-ghost on the directory face).
func TestGroupInspectDirectoryOnlyGroups(t *testing.T) {
	frontend := groupTestFrontend(t, []string{"mailbox", "decision_pattern_solidify"})
	for _, tc := range []struct {
		id      string
		members []string
	}{
		{"tool:group/inbox", []string{"tool:mailbox"}},
		{"tool:group/memory", []string{"tool:decision_pattern_solidify"}},
	} {
		out, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"inspect","capability_id":"`+tc.id+`"}`))
		if err != nil {
			t.Fatalf("%s: %v", tc.id, err)
		}
		var raw struct {
			Kind     string `json:"kind"`
			Scenario string `json:"scenario"`
			Members  []struct {
				ID string `json:"id"`
			} `json:"members"`
			MemberCount int            `json:"member_count"`
			CallExample map[string]any `json:"call_example"`
		}
		if err := json.Unmarshal([]byte(out), &raw); err != nil {
			t.Fatalf("%s decode: %v\n%s", tc.id, err, out)
		}
		if raw.Kind != "group" {
			t.Errorf("%s kind = %q, want group", tc.id, raw.Kind)
		}
		if raw.Scenario == "" {
			t.Errorf("%s must carry a scenario line:\n%s", tc.id, out)
		}
		if len(raw.Members) != len(tc.members) || raw.MemberCount != len(tc.members) {
			t.Fatalf("%s member table = %d rows member_count = %d, want %d/%d:\n%s", tc.id, len(raw.Members), raw.MemberCount, len(tc.members), len(tc.members), out)
		}
		for _, m := range raw.Members {
			found := false
			for _, want := range tc.members {
				if m.ID == want {
					found = true
				}
			}
			if !found {
				t.Errorf("%s lists unexpected member %q:\n%s", tc.id, m.ID, out)
			}
		}
		if raw.CallExample == nil {
			t.Errorf("%s must carry the copy-paste call example:\n%s", tc.id, out)
		}
		// The retired L2 face (per-row registered flags, examples array) must
		// never appear on the directory card.
		if strings.Contains(out, `"registered"`) || strings.Contains(out, `"examples"`) {
			t.Errorf("%s must not fabricate the retired L2 card face:\n%s", tc.id, out)
		}
	}
	// Zero-member group in this session: the card stays honest with an empty
	// table, a matching count, and an explicit note — never a fabricated row.
	out, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"inspect","capability_id":"tool:group/im"}`))
	if err != nil {
		t.Fatalf("tool:group/im: %v", err)
	}
	if !strings.Contains(out, "No member of this group is registered") {
		t.Errorf("empty group must say no member is registered:\n%s", out)
	}
	if strings.Contains(out, `"id": "tool:qq"`) {
		t.Errorf("unregistered members must not be fabricated as rows:\n%s", out)
	}
}

// TestGroupInspectUnknownGroupStatesClearly: inspecting a nonexistent group
// id must say so explicitly — not render a ghost card, not a bare unknown-id
// (幽灵根治 on the inspect path; the off-state half died with the tl2179
// switch — the layer is always on).
func TestGroupInspectUnknownGroupStatesClearly(t *testing.T) {
	frontend := groupTestFrontend(t, []string{"rename_session"})
	_, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"inspect","capability_id":"tool:group/nope"}`))
	if err == nil {
		t.Fatal("inspect of an unknown group must fail")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("error must name the unknown-group cause: %v", err)
	}
}

// TestGroupCallRefusedWithInspectGuidance: action=call on a group id is
// refused with the inspect path — groups are documentation, not dispatch
// targets.
func TestGroupCallRefusedWithInspectGuidance(t *testing.T) {
	frontend := groupTestFrontend(t, []string{"rename_session"})
	_, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"call","capability_id":"tool:group/session","arguments":{}}`))
	if err == nil {
		t.Fatal("call on a group id must be refused")
	}
	if !strings.Contains(err.Error(), `action="inspect"`) || !strings.Contains(err.Error(), "tool:group/session") {
		t.Errorf("refusal must give the inspect path: %v", err)
	}
}

// TestListGroupRowsAndMemberTags: list carries the 8 group directory rows
// (with the引导 format in the description) and the Group tag on member tools.
func TestListGroupRowsAndMemberTags(t *testing.T) {
	frontend := groupTestFrontend(t, []string{"rename_session", "qq", "mailbox"})
	out, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"list"}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Capabilities []struct {
			ID          string `json:"id"`
			Kind        string `json:"kind"`
			Group       string `json:"group"`
			Description string `json:"description"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	groupRows := 0
	byID := map[string]string{}
	descByID := map[string]string{}
	for _, c := range payload.Capabilities {
		byID[c.ID] = c.Group
		descByID[c.ID] = c.Description
		if c.Kind == "group" {
			groupRows++
			if !strings.Contains(c.Description, "组卡：inspect "+c.ID) {
				t.Errorf("group row %s missing inspect pointer: %s", c.ID, c.Description)
			}
		}
	}
	if groupRows != 9 {
		t.Fatalf("group rows in list = %d, want 9", groupRows)
	}
	if byID["tool:rename_session"] != "session" {
		t.Errorf("tool:rename_session group tag = %q, want session", byID["tool:rename_session"])
	}
	if byID["tool:qq"] != "im" {
		t.Errorf("tool:qq group tag = %q, want im", byID["tool:qq"])
	}
	if byID["tool:mailbox"] != "inbox" {
		t.Errorf("tool:mailbox group tag = %q, want inbox", byID["tool:mailbox"])
	}
	_ = descByID
}

// TestSearchCarriesGroupAttribution: search hits on group members carry
// group + group_card (scenario 6 of the七场景走查: 全迷路 search 带归属).
func TestSearchCarriesGroupAttribution(t *testing.T) {
	frontend := groupTestFrontend(t, []string{"qq", "weixin", "rename_session"})
	out, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"search","query":"qq","limit":8}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Results []struct {
			CapabilityID string `json:"capability_id"`
			Group        string `json:"group"`
			GroupCard    string `json:"group_card"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	found := false
	for _, r := range payload.Results {
		if r.CapabilityID == "tool:qq" {
			found = true
			if r.Group != "im" || r.GroupCard != "tool:group/im" {
				t.Errorf("tool:qq attribution = %q/%q, want im/tool:group/im", r.Group, r.GroupCard)
			}
		}
	}
	if !found {
		t.Fatalf("search for qq must hit tool:qq:\n%s", out)
	}
}

// TestRouteGroupSuggestionThroughFrontend: end-to-end route block rendering —
// a group trigger yields a capability-route block naming the group card
// (scenario 1/4 path: route 推组 → inspect 组卡).
func TestRouteGroupSuggestionThroughFrontend(t *testing.T) {
	entries := []tool.ContractEntry{{Name: "rename_session", Description: "stub"}}
	cat := capability.BuildCatalog(capability.CatalogOptions{Tools: entries})
	decision := capability.Route("帮我建个任务卡记录一下这次派单", cat.Entries)
	block := capability.RenderTransientBlock(decision)
	if block == "" {
		t.Fatal("route block must render for a group-triggering input")
	}
	if !strings.Contains(block, "tool:group/session") || !strings.Contains(block, "inspect") {
		t.Errorf("route block must name the group card inspect path:\n%s", block)
	}
}
