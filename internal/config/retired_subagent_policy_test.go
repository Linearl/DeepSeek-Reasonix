package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl1933 retired the three-tier sub-agent delegation policy (light/balanced/
// aggressive) and its experimental_subagent_policy lab switch (constitution
// subtraction-first ruling: delegation guidance lives in TaskTool.Description()
// and hard concurrency/budget guardrails stay independent). tl2041 retired the
// experimental_subagent_policy tombstone field itself (window passed); the
// subagent_policy string tombstone stays for now (non-experimental key, not in
// this batch). Acceptance: an old config.toml carrying subagent_policy =
// "aggressive" and/or experimental_subagent_policy = true|false must decode
// cleanly with zero errors — subagent_policy into its surviving tombstone,
// experimental_subagent_policy reported as undecoded (no struct field left;
// re-adding a tombstone field would fail this pin) —, preserve every
// neighboring live key, never render either retired key back, and drop both
// keys cleanly on the next save.
func TestRetiredSubagentPolicyStillDecodesAndNeverRenders(t *testing.T) {
	oldCfg := `
[agent]
subagent_policy = "aggressive"
experimental_subagent_policy = true
experimental_full_access = true
max_subagent_concurrency = 8
`
	var got Config
	md, err := toml.Decode(oldCfg, &got)
	if err != nil {
		t.Fatalf("old config with retired subagent_policy keys failed to parse: %v", err)
	}
	if got.Agent.SubagentPolicy != "aggressive" {
		t.Fatalf("SubagentPolicy tombstone = %q, want %q", got.Agent.SubagentPolicy, "aggressive")
	}
	undecoded := map[string]bool{}
	for _, k := range md.Undecoded() {
		undecoded[k.String()] = true
	}
	if !undecoded["agent.experimental_subagent_policy"] {
		t.Fatalf("the retired lab switch must be undecoded (tl2041: no tombstone field left), got %v", undecoded)
	}
	if undecoded["agent.subagent_policy"] {
		t.Fatal("the string tombstone subagent_policy still decodes (kept out of the tl2041 batch)")
	}
	if !got.Agent.ExperimentalFullAccess || got.Agent.MaxSubagentConcurrency != 8 {
		t.Fatal("neighbouring live keys must survive decode untouched")
	}

	for _, scope := range []RenderScope{RenderScopeUser, RenderScopeProject} {
		rendered := RenderTOMLForScope(&got, scope)
		if strings.Contains(rendered, "subagent_policy") {
			t.Fatalf("scope %v rendered retired subagent_policy key back:\n%s", scope, rendered)
		}
		if strings.Contains(rendered, "experimental_subagent_policy") {
			t.Fatalf("scope %v rendered retired experimental_subagent_policy key back:\n%s", scope, rendered)
		}
	}
	renderedUser := RenderTOMLForScope(&got, RenderScopeUser)
	if !strings.Contains(renderedUser, "experimental_full_access = true") || !strings.Contains(renderedUser, "max_subagent_concurrency = 8") {
		t.Fatalf("live neighbour keys missing from re-render:\n%s", renderedUser)
	}
}

// End-to-end load + save compatibility: old config.toml carrying both retired
// keys loads through LoadForEdit without error and SaveTo drops both lines.
func TestRetiredSubagentPolicyLoadAndSaveDropsKeys(t *testing.T) {
	home := isolateUserConfigHome(t)
	path := UserConfigPath()
	requireTestPathWithin(t, home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := "[agent]\nsubagent_policy = \"aggressive\"\nexperimental_subagent_policy = false\nmax_subagent_concurrency = 8\n"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := LoadForEdit(path)
	if cfg.Agent.MaxSubagentConcurrency != 8 {
		t.Fatalf("live key max_subagent_concurrency = %d, want 8", cfg.Agent.MaxSubagentConcurrency)
	}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "subagent_policy") {
		t.Fatalf("save must drop retired subagent_policy keys:\n%s", text)
	}
	if !strings.Contains(text, "max_subagent_concurrency = 8") {
		t.Fatalf("save must preserve live max_subagent_concurrency key:\n%s", text)
	}
}
