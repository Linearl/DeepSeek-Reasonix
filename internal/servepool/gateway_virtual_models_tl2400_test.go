package servepool

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/config"
)

// tl2400: the virtual-project GET /p/<id>/models shares serve.BuildModelsView
// (tl2377 single implementation), so the Hidden provider filter must hold here
// without a second filter copy — this test pins the gateway face end to end.

// writeVirtualHiddenConfigTL2400 mirrors the serve-side tl2400 fixture: one
// visible loopback provider, one hidden+configured loopback provider (env key
// set), one hidden+unconfigured official-host provider (env unset).
func writeVirtualHiddenConfigTL2400(t *testing.T) {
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

// TestTL2400GatewayVirtualModelsHidesHiddenProviders asserts the gateway's
// virtual /models JSON carries only the visible provider's model: both hidden
// providers (configured and unconfigured) stay out of the response.
func TestTL2400GatewayVirtualModelsHidesHiddenProviders(t *testing.T) {
	writeVirtualHiddenConfigTL2400(t)
	ts := newVirtualModelsGatewayTL2377(t)

	resp, body := authedGetTL2377(t, ts.URL+"/p/global/models")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual models = %d (%s), want 200", resp.StatusCode, body)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	entries := modelsMapTL2377(t, raw)
	if _, ok := entries["live/live-chat"]; !ok {
		t.Fatalf("live/live-chat missing from virtual models: %v", entries)
	}
	for _, banned := range []string{"hidden-live/hid-chat", "ghost/ghost-chat"} {
		if _, ok := entries[banned]; ok {
			t.Fatalf("hidden provider ref %q present in virtual /models JSON (tl2400 regression)", banned)
		}
	}
	if len(entries) != 1 {
		t.Fatalf("virtual /models returned %d entries, want exactly 1 (live)", len(entries))
	}
}
