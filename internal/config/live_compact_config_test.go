package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// tl1899: the live-compact switch (轮末本地切割, experimental_live_compact)
// defaults off (iron rule 2), renders through the full chain (config →
// setter → render table — the 81/123 lost-save lesson), and the package-level
// live read follows the stored value without a restart. 破坏即红对偶:若有人
// 把默认值翻转或把键从固定键集渲染表里删掉,本文件先红。

func TestLiveCompactDefaultsOffAndRenders(t *testing.T) {
	cfg := Default()
	if cfg.Agent.ExperimentalLiveCompact {
		t.Fatalf("experimental_live_compact must default off (iron rule 2)")
	}
	cfg.Agent.ExperimentalLiveCompact = true
	out := RenderTOML(cfg)
	if !strings.Contains(out, "experimental_live_compact = true") {
		t.Fatalf("rendered config missing the live-compact switch:\n%s", out)
	}
	// The risk hint rides the render comment so an on-by-hand user sees the
	// experiment's trade-off next to the switch (实验档纪律: 开关+风险提示文案).
	if !strings.Contains(out, "90% of the window") {
		t.Fatalf("rendered config missing the live-compact risk hint:\n%s", out)
	}
	// Off state renders too (fixed-key-set rule: the key must always render or
	// a settings save drops it and the switch flips back).
	cfg.Agent.ExperimentalLiveCompact = false
	if out := RenderTOML(cfg); !strings.Contains(out, "experimental_live_compact = false") {
		t.Fatalf("off state must still render the key (fixed-key-set rule):\n%s", out)
	}
	// Lab render table registration: the lab page row exists for the switch.
	registered := false
	for _, f := range labFeatureTiers {
		if f.id == "liveCompact" {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatalf("liveCompact missing from the lab feature table")
	}
}

func TestLiveCompactSetterAndLiveRead(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.SaveTo(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	// Off (the shipped default): the live read reports false and the off path
	// is byte-for-byte today's behavior.
	if LiveCompactLive() {
		t.Fatal("switch off: live read must be false")
	}

	// On: persisted, and the next live read sees it without a restart.
	cfg, err = Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := cfg.SetExperimentalLiveCompact(true); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	if !LiveCompactLive() {
		t.Fatal("switch on: live read must follow the stored value")
	}

	// Off again round-trips (the kill-switch contract).
	cfg, err = Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := cfg.SetExperimentalLiveCompact(false); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	if LiveCompactLive() {
		t.Fatal("switch back off: live read must be false again")
	}
}
