package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl2002 retired the task-707 compact-model lab switch (常驻化: the cold
// target is an always-visible model preference; the dispatch keys on request
// shape, so no on/off remains); tl2041 retired the decode-only tombstone
// field itself (window passed). New contract (破坏即红对偶用例): a legacy
// config.toml still carrying experimental_compact_model = true/false must
// decode silently without error with the key reported as undecoded (no struct
// field left — re-adding a tombstone field would fail this pin), preserve the
// live compact_model target, and drop the retired key on save. A stale
// value's type is no longer validated: an unknown key accepts any value shape
// (removed with the field).
func TestRetiredExperimentalCompactModelStillDecodes(t *testing.T) {
	for _, val := range []string{"true", "false"} {
		oldCfg := "\n[agent]\nexperimental_compact_model = " + val + "\ncompact_model = \"minimax/minimax-m3\"\n"
		var got Config
		md, err := toml.Decode(oldCfg, &got)
		if err != nil {
			t.Fatalf("old config with experimental_compact_model = %s failed to parse: %v", val, err)
		}
		if got.Agent.CompactModel != "minimax/minimax-m3" {
			t.Fatalf("live neighbour key must survive decode untouched, got %q", got.Agent.CompactModel)
		}
		found := false
		for _, k := range md.Undecoded() {
			if k.String() == "agent.experimental_compact_model" {
				found = true
			}
		}
		if !found {
			t.Fatal("the retired key must be undecoded (tl2041: no tombstone field left)")
		}

		rendered := RenderTOMLForScope(&got, RenderScopeUser)
		if strings.Contains(rendered, "experimental_compact_model") {
			t.Fatalf("retired key rendered back on save:\n%s", rendered)
		}
		if !strings.Contains(rendered, `compact_model = "minimax/minimax-m3"`) {
			t.Fatalf("live neighbour key missing from re-render:\n%s", rendered)
		}
	}
}

func TestRetiredExperimentalCompactModelLoadAndSaveDropsKey(t *testing.T) {
	home := isolateUserConfigHome(t)
	path := UserConfigPath()
	requireTestPathWithin(t, home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[agent]\nexperimental_compact_model = true\ncompact_model = \"minimax/minimax-m3\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := LoadForEdit(path)
	if cfg.CompactModelLive() != "minimax/minimax-m3" {
		t.Fatalf("old config target must stay live through the retired switch, got %q", cfg.CompactModelLive())
	}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "experimental_compact_model") {
		t.Fatalf("save must drop the retired key (fixed-key-set render):\n%s", raw)
	}
	if !strings.Contains(string(raw), `compact_model = "minimax/minimax-m3"`) {
		t.Fatalf("save must keep the live target:\n%s", raw)
	}
}
