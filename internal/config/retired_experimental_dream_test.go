package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl1453 retired the dream/distill memory-curation tools (constitution Q1);
// tl2041 retired the decode-only tombstone fields themselves (window passed:
// the save-drops-line mechanism has been verified for weeks). New contract: a
// user config still carrying experimental_dream — in either the [agent]
// section or the old [desktop] mirror spelling — must load cleanly with the
// key reported as undecoded (no struct field left to receive it; re-adding a
// tombstone field would fail this pin), keep every other key intact, and
// never render the key back on save (go_mem_limit_mb / tl1286 precedent).
func TestRetiredExperimentalDreamStillDecodes(t *testing.T) {
	oldCfg := `
[agent]
experimental_dream = true
experimental_full_access = true

[desktop]
experimental_dream = true
`
	var got Config
	md, err := toml.Decode(oldCfg, &got)
	if err != nil {
		t.Fatalf("old config with the retired key does not parse: %v", err)
	}
	if !got.Agent.ExperimentalFullAccess {
		t.Fatal("a neighbouring live key must survive the decode untouched")
	}
	undecoded := map[string]bool{}
	for _, k := range md.Undecoded() {
		undecoded[k.String()] = true
	}
	if !undecoded["agent.experimental_dream"] || !undecoded["desktop.experimental_dream"] {
		t.Fatalf("both retired spellings must be undecoded (tl2041: no tombstone field left; got %v)", undecoded)
	}

	rendered := RenderTOMLForScope(&got, RenderScopeUser)
	if strings.Contains(rendered, "experimental_dream") {
		t.Fatalf("retired key rendered back on save:\n%s", rendered)
	}
	if !strings.Contains(rendered, "experimental_full_access = true") {
		t.Fatalf("live neighbour key missing from the re-render:\n%s", rendered)
	}
}

// The retired key is inert end to end: the real load path must not fail, and a
// save must drop the line (deprecated-key warnings carry the leftover in the
// meantime — config_key_warn).
func TestRetiredExperimentalDreamLoadAndSaveDropsKey(t *testing.T) {
	home := isolateUserConfigHome(t)
	path := UserConfigPath()
	requireTestPathWithin(t, home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[agent]\nexperimental_dream = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := LoadForEdit(path)
	if err := cfg.SaveTo(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "experimental_dream") {
		t.Fatalf("save must drop the retired key (fixed-key-set render):\n%s", raw)
	}
}
