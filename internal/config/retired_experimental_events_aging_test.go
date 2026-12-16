package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl2279 转正批 tombstone 兼容验证（tl2041 先例口径）：experimental_events_
// aging_scan / _archive 两键随 aging lane 转正自 struct 退役。存量手写 toml
// （true/false 皆然）必须：①加载不阻断（无报错）②两键以 deprecated 口径
// 告警（WARN hint 可见，而非降级为 unknown-key 口径）③渲染面恒不回写
// （fixed-key-set 下次保存清行）。告警面断言用 task321 的捕获套件（task 321
// 语义面：deprecated 键一次性 WARN、不双报 unknown）。
func TestRetiredEventsAgingKeysLoadWithoutError(t *testing.T) {
	resetUnknownKeyWarnDedupeForTest()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	legacy := filepath.Join(home, "config.toml")
	content := `# legacy config carrying the retired tl2059 aging switches
default_model = "test-model"

experimental_events_aging_scan = true
experimental_events_aging_archive = true
`
	if err := os.WriteFile(legacy, []byte(content), 0o644); err != nil {
		t.Fatalf("write legacy toml: %v", err)
	}

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	cfg, err := Load()
	if err != nil {
		t.Fatalf("legacy toml with retired aging keys must load without error (tombstone contract): %v", err)
	}
	if cfg == nil {
		t.Fatal("load returned nil config")
	}
	// deprecated 清单承接（tl2041 先例）：两键必须在册且以 deprecated 口径
	// 告警——清单漏登记时存量键会降级为 unknown-key 告警（口径降级=登记
	// 缺失，即红）。
	for _, key := range []string{
		"experimental_events_aging_scan",
		"experimental_events_aging_archive",
	} {
		if _, ok := deprecatedConfigKeys[key]; !ok {
			t.Fatalf("retired key %q missing from deprecatedConfigKeys (stale keys must be carried by the deprecated list, tl2041 precedent)", key)
		}
	}
	out := logs.String()
	for _, key := range []string{"experimental_events_aging_scan", "experimental_events_aging_archive"} {
		if !strings.Contains(out, "deprecated key") || !strings.Contains(out, key) {
			t.Fatalf("expected deprecated-key warn carrying %q, got:\n%s", key, out)
		}
	}
	if strings.Contains(out, "unknown key") {
		t.Fatalf("retired aging keys must not double-report as unknown, got:\n%s", out)
	}
	// 渲染面：键消亡后 fixed-key-set 渲染恒不回写——下次保存清行。
	rendered := RenderTOML(cfg)
	if strings.Contains(rendered, "experimental_events_aging") {
		t.Fatalf("retired aging switch rendered back on save (tombstone must stay dropped):\n%s", rendered)
	}
}
