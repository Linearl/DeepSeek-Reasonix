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
// shape, so no on/off remains).
// Acceptance (破坏即红对偶用例): a legacy config.toml still carrying
// experimental_compact_model = true/false must decode silently without error,
// preserve neighbouring keys, and drop the retired key on save — while a
// malformed value type must still fail TOML decode.
func TestRetiredExperimentalCompactModelStillDecodes(t *testing.T) {
	for _, val := range []string{"true", "false"} {
		oldCfg := "\n[agent]\nexperimental_compact_model = " + val + "\ncompact_model = \"minimax/minimax-m3\"\n"
		var got Config
		if _, err := toml.Decode(oldCfg, &got); err != nil {
			t.Fatalf("old config with experimental_compact_model = %s failed to parse: %v", val, err)
		}
		want := val == "true"
		if got.Agent.ExperimentalCompactModel != want {
			t.Fatalf("tombstone field got=%v want=%v", got.Agent.ExperimentalCompactModel, want)
		}
		if got.Agent.CompactModel != "minimax/minimax-m3" {
			t.Fatalf("live neighbour key must survive decode untouched, got %q", got.Agent.CompactModel)
		}

		rendered := RenderTOMLForScope(&got, RenderScopeUser)
		if strings.Contains(rendered, "experimental_compact_model") {
			t.Fatalf("retired key rendered back on save:\n%s", rendered)
		}
		if !strings.Contains(rendered, `compact_model = "minimax/minimax-m3"`) {
			t.Fatalf("live neighbour key missing from re-render:\n%s", rendered)
		}
	}

	// Dual check (破坏即红): non-bool value for the retired key must still fail decode.
	var bad Config
	if _, err := toml.Decode("[agent]\nexperimental_compact_model = \"invalid\"\n", &bad); err == nil {
		t.Fatal("malformed experimental_compact_model value must still fail TOML decode")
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
