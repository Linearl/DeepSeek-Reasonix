package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl1954 retired the tl1899 live-compact feature and its switch.
// Acceptance (破坏即红对偶用例): a legacy config.toml still carrying
// experimental_live_compact = true/false must decode silently without error,
// preserve neighbouring keys, and drop the retired key on save — while a
// malformed value type must still fail TOML decode.
func TestRetiredExperimentalLiveCompactStillDecodes(t *testing.T) {
	for _, val := range []string{"true", "false"} {
		oldCfg := "\n[agent]\nexperimental_live_compact = " + val + "\nexperimental_full_access = true\n"
		var got Config
		if _, err := toml.Decode(oldCfg, &got); err != nil {
			t.Fatalf("old config with experimental_live_compact = %s failed to parse: %v", val, err)
		}
		want := val == "true"
		if got.Agent.ExperimentalLiveCompact != want {
			t.Fatalf("tombstone field got=%v want=%v", got.Agent.ExperimentalLiveCompact, want)
		}
		if !got.Agent.ExperimentalFullAccess {
			t.Fatal("neighbouring live key must survive decode untouched")
		}

		rendered := RenderTOMLForScope(&got, RenderScopeUser)
		if strings.Contains(rendered, "experimental_live_compact") {
			t.Fatalf("retired key rendered back on save:\n%s", rendered)
		}
		if !strings.Contains(rendered, "experimental_full_access = true") {
			t.Fatalf("live neighbour key missing from re-render:\n%s", rendered)
		}
	}

	// Dual check (破坏即红): non-bool value for the retired key must still fail decode.
	var bad Config
	if _, err := toml.Decode("[agent]\nexperimental_live_compact = \"invalid\"\n", &bad); err == nil {
		t.Fatal("malformed experimental_live_compact value must still fail TOML decode")
	}
}

func TestRetiredExperimentalLiveCompactLoadAndSaveDropsKey(t *testing.T) {
	home := isolateUserConfigHome(t)
	path := UserConfigPath()
	requireTestPathWithin(t, home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[agent]\nexperimental_live_compact = true\n"), 0o644); err != nil {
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
	if strings.Contains(string(raw), "experimental_live_compact") {
		t.Fatalf("save must drop the retired key (fixed-key-set render):\n%s", raw)
	}
}
