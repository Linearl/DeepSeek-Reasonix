package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl1954 retired the tl1899 live-compact feature and its switch; tl2041
// retired the decode-only tombstone field itself (window passed). New
// contract (破坏即红对偶用例): a legacy config.toml still carrying
// experimental_live_compact = true/false must decode silently without error
// with the key reported as undecoded (no struct field left — re-adding a
// tombstone field would fail this pin), preserve neighbouring keys, and drop
// the retired key on save. A stale value's type is no longer validated: an
// unknown key accepts any value shape (removed with the field).
func TestRetiredExperimentalLiveCompactStillDecodes(t *testing.T) {
	for _, val := range []string{"true", "false"} {
		oldCfg := "\n[agent]\nexperimental_live_compact = " + val + "\nexperimental_full_access = true\n"
		var got Config
		md, err := toml.Decode(oldCfg, &got)
		if err != nil {
			t.Fatalf("old config with experimental_live_compact = %s failed to parse: %v", val, err)
		}
		if !got.Agent.ExperimentalFullAccess {
			t.Fatal("neighbouring live key must survive decode untouched")
		}
		found := false
		for _, k := range md.Undecoded() {
			if k.String() == "agent.experimental_live_compact" {
				found = true
			}
		}
		if !found {
			t.Fatal("the retired key must be undecoded (tl2041: no tombstone field left)")
		}

		rendered := RenderTOMLForScope(&got, RenderScopeUser)
		if strings.Contains(rendered, "experimental_live_compact") {
			t.Fatalf("retired key rendered back on save:\n%s", rendered)
		}
		if !strings.Contains(rendered, "experimental_full_access = true") {
			t.Fatalf("live neighbour key missing from re-render:\n%s", rendered)
		}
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
