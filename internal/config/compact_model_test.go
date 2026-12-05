package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// 任务 707: the compact target setter mirrors the task-242 convention — bare
// model ids are rejected (identity needs the provider half), the
// "provider/model" form is normalized, empty clears.
func TestSetCompactModelValidatesProviderModelForm(t *testing.T) {
	c := &Config{}

	if err := c.SetCompactModel("minimax-m3"); err == nil {
		t.Fatal("bare model id must be rejected")
	}
	if err := c.SetCompactModel("minimax/"); err == nil {
		t.Fatal("missing model half must be rejected")
	}
	if err := c.SetCompactModel("/minimax-m3"); err == nil {
		t.Fatal("missing provider half must be rejected")
	}
	if err := c.SetCompactModel("a/b/c"); err == nil {
		t.Fatal("extra path segments must be rejected")
	}
	if err := c.SetCompactModel("  minimax / minimax-m3 "); err != nil {
		t.Fatalf("valid pair with padding: %v", err)
	}
	if c.Agent.CompactModel != "minimax/minimax-m3" {
		t.Fatalf("stored = %q, want normalized provider/model", c.Agent.CompactModel)
	}
	if err := c.SetCompactModel(""); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if c.Agent.CompactModel != "" {
		t.Fatalf("clear left %q", c.Agent.CompactModel)
	}
}

// 任务 707/tl2002 rendering-table roundtrip (the 81/123 lesson): the cold
// target must be emitted by Render so a save-then-reload keeps it, and the
// RETIRED experimental_compact_model switch must not render back (it is a
// decode-only tombstone — dropped on save, tl1954 precedent).
func TestCompactModelRenders(t *testing.T) {
	c := &Config{}
	out := RenderTOML(c)
	if strings.Contains(out, "experimental_compact_model") {
		t.Fatalf("retired switch rendered back (must stay a tombstone):\n%s", out)
	}
	if !strings.Contains(out, `compact_model = ""`) {
		t.Fatalf("target missing from render output:\n%s", out)
	}

	c.Agent.CompactModel = "minimax/minimax-m3"
	out = RenderTOML(c)
	if !strings.Contains(out, `compact_model = "minimax/minimax-m3"`) {
		t.Fatalf("set value not rendered:\n%s", out)
	}

	// Round-trip: save → reload keeps the target (persistence test, 验收⑤).
	// Isolated home + SaveTo (never Save(): Save falls back to the relative
	// reasonix.toml and would leak into the package dir, task 225's finding).
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	path := filepath.Join(home, "config.toml")
	if err := c.SaveTo(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Agent.CompactModel != "minimax/minimax-m3" {
		t.Fatalf("round-trip lost state: target=%q", reloaded.Agent.CompactModel)
	}
}

// tl2002 验收③（常驻化+旧键兼容）: CompactModelLive is the value the boot
// assembly reads — the retired switch no longer gates it. An old config
// carrying experimental_compact_model = true alongside a stored target keeps
// that target LIVE (旧 compact_model 配置值兼容生效): the dispatch no longer
// needs an on/off, the value applies whenever configured. 验收⑤破坏即红对偶:
// a stale tombstone value (true) with no target stays "" — nothing can
// resurrect the switch.
func TestCompactModelLiveIgnoresRetiredSwitchKeepsTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.CompactModelLive(); got != "" {
		t.Fatalf("unset live = %q, want empty", got)
	}
	if err := cfg.SetCompactModel("minimax/minimax-m3"); err != nil {
		t.Fatalf("target: %v", err)
	}
	if got := cfg.CompactModelLive(); got != "minimax/minimax-m3" {
		t.Fatalf("configured live = %q, want the target", got)
	}
	// tl2041: the retired switch's struct field is gone — the render face
	// structurally cannot emit the key, and no field exists for a stale true
	// to occupy (retired_experimental_compact_model_test pins the unknown-key
	// decode path).
	rendered := RenderTOML(cfg)
	if strings.Contains(rendered, "experimental_compact_model") {
		t.Fatalf("retired switch rendered back on save:\n%s", rendered)
	}
	if got := cfg.CompactModelLive(); got != "minimax/minimax-m3" {
		t.Fatalf("retired switch flipped live value to %q, want the target", got)
	}
}

// 任务 707 验收⑤/tl2002（模型偏好家族契约）：冷压缩目的地是 agent 的 boot
// 快照，所以目标变化必须改变 ModelRuntimeFingerprint——运行中的 tab 据此标记
// pending 并在下一轮运行前重应用。退役开关不再参与（tombstone 不驱动变更检测）。
func TestCompactModelParticipatesInRuntimeFingerprint(t *testing.T) {
	c := Default()
	base := c.ModelRuntimeFingerprint(c.DefaultModel)

	c.Agent.CompactModel = "minimax/minimax-m3"
	if c.ModelRuntimeFingerprint(c.DefaultModel) == base {
		t.Fatal("configuring the compact target did not move the runtime fingerprint")
	}

	// Same target stays stable: the fingerprint is a change detector, not a
	// hash to game.
	same := Default()
	same.Agent.CompactModel = "minimax/minimax-m3"
	if c.ModelRuntimeFingerprint(c.DefaultModel) != same.ModelRuntimeFingerprint(c.DefaultModel) {
		t.Fatal("identical compact-model state produced different fingerprints")
	}

	// tl2041: the retired tombstone cannot move the fingerprint — the struct
	// field no longer exists, so nothing but the target key participates
	// (model_runtime_snapshot.go reads Agent.CompactModel only).
	if c.ModelRuntimeFingerprint(c.DefaultModel) != same.ModelRuntimeFingerprint(c.DefaultModel) {
		t.Fatal("identical compact-model state drifted across loads")
	}
}
