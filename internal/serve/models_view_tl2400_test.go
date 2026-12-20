package serve

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/config"
)

// tl2400: BuildModelsView keeps Hidden providers ("out of every picker",
// ProviderEntry.Hidden) out of the /models view feeding the serve and servepool
// pickers; the virtual face is pinned in servepool's tl2400 test, same single implementation.

// writeTL2400HiddenPickerConfig writes a config with three providers:
//   - live:         not hidden, loopback base (configured)      → must appear
//   - hidden-live:  hidden=true, loopback base + env key (configured) → filtered
//   - ghost:        hidden=true, official-host base, env unset (unconfigured) → filtered
//
// The official host (api.openai.com) forces RequiresAPIKey, and the env var is
// never set, so ghost is genuinely unconfigured — not merely loopback-lenient.
func writeTL2400HiddenPickerConfig(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("TL2400_TEST_KEY", "k")
	cfgPath := config.UserConfigPath()
	if cfgPath == "" {
		t.Fatal("user config path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `default_model = "live/live-chat"

[[providers]]
name = "live"
kind = "openai"
base_url = "http://127.0.0.1:1/v1"
models = ["live-chat"]
default = "live-chat"

[[providers]]
name = "hidden-live"
kind = "openai"
base_url = "http://127.0.0.1:2/v1"
models = ["hid-chat"]
default = "hid-chat"
hidden = true
api_key_env = "TL2400_TEST_KEY"

[[providers]]
name = "ghost"
kind = "openai"
base_url = "https://api.openai.com/v1"
models = ["ghost-chat"]
default = "ghost-chat"
hidden = true
api_key_env = "TL2400_MISSING_KEY"
`
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// loadTL2400Config loads the fixture config; construction failure is fatal,
// never a silent skip.
func loadTL2400Config(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// tl2400HiddenRefs asserts exactly which refs the view must contain: the live
// provider's model present, both hidden providers' models absent.
func assertTL2400PickerRefs(t *testing.T, view *ModelsView) {
	t.Helper()
	got := make(map[string]bool)
	for _, m := range view.Models {
		got[m.Ref] = true
	}
	if !got["live/live-chat"] {
		t.Fatalf("live/live-chat missing from view (backward-compat state broken): %v", view.Models)
	}
	for _, banned := range []string{"hidden-live/hid-chat", "ghost/ghost-chat"} {
		if got[banned] {
			t.Fatalf("hidden provider ref %q leaked into the /models view (tl2400 regression)", banned)
		}
	}
	if len(view.Models) != 1 {
		t.Fatalf("view has %d entries, want exactly 1 (live): refs %v", len(view.Models), view.Models)
	}
}

// TestTL2400ModelsViewFiltersHiddenProviders covers the five-state matrix over
// the pure builder: hidden+configured filtered, hidden+unconfigured filtered,
// visible+configured kept, hidden-default-false kept (backward compat), and
// mixed live+hidden producing only the live entry.
func TestTL2400ModelsViewFiltersHiddenProviders(t *testing.T) {
	writeTL2400HiddenPickerConfig(t)
	cfg := loadTL2400Config(t)
	if len(cfg.Providers) != 3 {
		t.Fatalf("fixture loaded %d providers, want 3", len(cfg.Providers))
	}
	view := BuildModelsView(cfg, "", "", nil)
	assertTL2400PickerRefs(t, view)
}

// TestTL2400ServeModelsEndpointHidesHiddenProviders is the endpoint-level face:
// GET /models on a project-level serve must not carry any hidden provider's
// model in the JSON body — GC consumes this wire shape directly.
func TestTL2400ServeModelsEndpointHidesHiddenProviders(t *testing.T) {
	writeTL2400HiddenPickerConfig(t)
	body := fetchTL2377Models(t, "live/live-chat")
	entries := modelsByRef(t, body)
	if _, ok := entries["live/live-chat"]; !ok {
		t.Fatalf("live/live-chat missing from /models response: %v", entries)
	}
	for _, banned := range []string{"hidden-live/hid-chat", "ghost/ghost-chat"} {
		if _, ok := entries[banned]; ok {
			t.Fatalf("hidden provider ref %q present in /models JSON (tl2400 regression)", banned)
		}
	}
	if len(entries) != 1 {
		t.Fatalf("/models returned %d entries, want exactly 1 (live)", len(entries))
	}
}
