package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl1933 retired the three-tier sub-agent delegation policy. Acceptance:
//  1. Legacy session .meta files still carrying "subagent_policy" must decode
//     cleanly (tombstone field) and drop the retired key on the next save.
//  2. Historical transcripts that still contain a <subagent-policy> transient
//     block continue to strip cleanly before previews/titles/display.
//  3. TaskTool.Description() carries the consolidated single-sentence guidance
//     ("shared reading surface" + "independent domains in parallel") as the sole
//     source of truth.
func TestRetiredSubagentPolicyBranchMetaCompatAndDropOnSave(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "session-legacy.jsonl")
	metaPath := BranchMetaPath(sessionPath)
	rawMeta := `{"id":"session-legacy","model":"test-model","subagent_policy":"aggressive","tool_approval_mode":"ask"}`
	if err := os.WriteFile(metaPath, []byte(rawMeta), 0o644); err != nil {
		t.Fatalf("write legacy meta: %v", err)
	}

	// Direct JSON decode with DisallowUnknownFields must succeed (tombstone field present).
	dec := json.NewDecoder(strings.NewReader(rawMeta))
	dec.DisallowUnknownFields()
	var decoded BranchMeta
	if err := dec.Decode(&decoded); err != nil {
		t.Fatalf("legacy .meta with subagent_policy must decode strictly without error: %v", err)
	}
	if decoded.SubagentPolicy != "aggressive" {
		t.Fatalf("decoded tombstone SubagentPolicy = %q, want %q", decoded.SubagentPolicy, "aggressive")
	}

	// LoadBranchMeta succeeds and preserves neighbouring fields.
	loaded, ok, err := LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		t.Fatalf("LoadBranchMeta: ok=%v err=%v", ok, err)
	}
	if loaded.Model != "test-model" || loaded.ToolApprovalMode != "ask" {
		t.Fatalf("neighbour fields corrupted on load: %+v", loaded)
	}

	// Next save drops the retired subagent_policy key automatically.
	if err := UpdateBranchMeta(sessionPath, true, func(m *BranchMeta) error {
		m.CustomTitle = "kept-title"
		return nil
	}); err != nil {
		t.Fatalf("UpdateBranchMeta: %v", err)
	}
	after, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("read saved meta: %v", err)
	}
	if strings.Contains(string(after), "subagent_policy") {
		t.Fatalf("saved .meta must drop retired subagent_policy key:\n%s", after)
	}
	if !strings.Contains(string(after), `"custom_title": "kept-title"`) {
		t.Fatalf("saved .meta lost live update:\n%s", after)
	}
}

func TestStripTransientUserBlocksStillStripsHistoricalSubagentPolicy(t *testing.T) {
	content := "<subagent-policy>balanced\nDelegation guidance for this turn:\n- Delegate ...\n</subagent-policy>\n\nuser question"
	stripped := StripTransientUserBlocks(content)
	if strings.Contains(stripped, "subagent-policy") || strings.Contains(stripped, "Delegation guidance") {
		t.Fatalf("historical <subagent-policy> leaked into stripped text: %q", stripped)
	}
	if strings.TrimSpace(stripped) != "user question" {
		t.Fatalf("user text lost after stripping historical block: %q", stripped)
	}
}

func TestTaskToolDescriptionIncludesConsolidatedDelegationGuidance(t *testing.T) {
	desc := (&TaskTool{}).Description()
	for _, want := range []string{
		"share a reading surface",
		"independent domains in parallel",
	} {
		if !strings.Contains(desc, want) {
			t.Fatalf("TaskTool.Description() missing %q:\n%s", want, desc)
		}
	}
}
