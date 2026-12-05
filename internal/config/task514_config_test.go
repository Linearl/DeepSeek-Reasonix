package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// Task 514: the task-369 selection quick-actions switch could never stay on —
// the render table emitted `experimental_selection_actions` under [desktop]
// while the field lives on the Agent struct (81/123 lost-save lesson).
// tl2053 B2（用户图6「所有选项常开」）：该键随「输入与选区」页整页移除退役——
// 划选悬浮卡恒开。retired 对偶钉：手写存量行 decode 后必须落在 Undecoded
// （重加墓碑字段即红），渲染面不再输出（fixed-key-set 下次保存掉行），
// deprecated 清单承接可见性。
func TestRetiredSelectionActionsSaveDropLines(t *testing.T) {
	oldCfg := `
[agent]
experimental_selection_actions = true
`
	var got Config
	md, err := toml.Decode(oldCfg, &got)
	if err != nil {
		t.Fatalf("config with the retired selection-actions key does not parse: %v", err)
	}
	undecoded := map[string]bool{}
	for _, k := range md.Undecoded() {
		undecoded[k.String()] = true
	}
	if !undecoded["agent.experimental_selection_actions"] {
		t.Fatalf("retired key agent.experimental_selection_actions must be undecoded (tl2053 B2: no struct field left), got %v", undecoded)
	}
	if hint, ok := deprecatedConfigKeys["agent.experimental_selection_actions"]; !ok || !strings.Contains(hint, "tl2053 B2") {
		t.Fatalf("retired key must carry a tl2053 B2 deprecated hint (got %q, %v)", hint, ok)
	}
	rendered := RenderTOMLForScope(&got, RenderScopeUser)
	if strings.Contains(rendered, "experimental_selection_actions") {
		t.Fatalf("retired key must not render back on save (fixed-key-set drops the line):\n%s", rendered)
	}

	// Save-drop round trip through the real load path.
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	path := UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(oldCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := LoadForEdit(path)
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "experimental_selection_actions") {
		t.Fatalf("retired key survived the load+save cycle (must be dropped):\n%s", saved)
	}
}
