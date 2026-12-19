package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/provider"
)

// tl2377 缺口B: the /models entries carry a per-model effort menu domain.
// These tests pin the project-level face; the virtual-project face is pinned
// in internal/servepool (gateway_virtual_models_tl2377_test.go) against the
// same BuildModelsView single implementation. The JSON keys mirror the
// desktop EffortDomainView contract (supported/levels/aliasFold, task 1151) —
// the raw-key assertions below are the 破坏即红 pair for field removal.

// writeTL2377MixedEffortConfig writes a config with one effort-capable
// provider (declared supported_efforts) and one effort-incapable provider
// (explicit reasoning_protocol = "none" — EffortCapabilityForEntry's early
// empty return), so both faces of the effort domain are observable.
func writeTL2377MixedEffortConfig(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfgPath := config.UserConfigPath()
	if cfgPath == "" {
		t.Fatal("user config path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `default_model = "capable/deep-chat"

[[providers]]
name = "capable"
kind = "openai"
base_url = "http://127.0.0.1:1/v1"
models = ["deep-chat"]
default = "deep-chat"
supported_efforts = ["low", "high"]

[[providers]]
name = "plain"
kind = "openai"
base_url = "http://127.0.0.1:3/v1"
reasoning_protocol = "none"
models = ["bare-chat"]
default = "bare-chat"
`
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fetchTL2377Models starts a project-level serve against the current
// REASONIX_HOME config and returns the decoded /models body.
func fetchTL2377Models(t *testing.T, modelRef string) map[string]any {
	t.Helper()
	bc := NewBroadcaster()
	ctrl := control.New(control.Options{
		Sink:     bc,
		Label:    "plain-session-label",
		ModelRef: modelRef,
	})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("models status = %d, want 200", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode models: %v", err)
	}
	return body
}

// modelsByRef indexes the decoded /models entries by ref.
func modelsByRef(t *testing.T, body map[string]any) map[string]map[string]any {
	t.Helper()
	raw, ok := body["models"].([]any)
	if !ok {
		t.Fatalf("models key missing or not an array: %v", body["models"])
	}
	out := make(map[string]map[string]any, len(raw))
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("model entry not an object: %v", item)
		}
		ref, _ := entry["ref"].(string)
		out[ref] = entry
	}
	return out
}

// TestTL2377ServeModelsEffortRawKeys is the 破坏即红 pair for effort field
// removal: every /models entry MUST carry an "effort" object whose "levels"
// is a present (non-null) array and whose "supported" is a bool. Removing the
// field, renaming a key, or emitting null flips this red.
func TestTL2377ServeModelsEffortRawKeys(t *testing.T) {
	writeServeModelConfig(t)
	body := fetchTL2377Models(t, "default/shared-chat")
	entries := modelsByRef(t, body)
	if len(entries) == 0 {
		t.Fatal("models list is empty under a real config")
	}
	for ref, entry := range entries {
		effort, ok := entry["effort"].(map[string]any)
		if !ok {
			t.Fatalf("entry %q has no effort object (keys %v): the effort field contract broke", ref, entry)
		}
		if _, ok := effort["supported"].(bool); !ok {
			t.Fatalf("entry %q effort.supported missing or not a bool: %v", ref, effort)
		}
		levels, ok := effort["levels"].([]any)
		if !ok {
			t.Fatalf("entry %q effort.levels missing or null (want a present array): %v", ref, effort)
		}
		if len(levels) == 0 {
			continue // effort-incapable entries legitimately carry []
		}
		if levels[0] != "auto" {
			t.Fatalf("entry %q effort.levels[0] = %v, want the composer \"auto\" alias first", ref, levels[0])
		}
	}
}

// TestTL2377ServeModelsEffortMatchesConfigTruth pins 候选档与 config 真源一致:
// each capable entry's levels equal config.EffortMenuDomain over
// config.ResolveModel(ref) — the same task-1151 source the desktop per-ref
// picker reads — with supported=true; the incapable entry reports
// supported=false with an empty (but present) levels array.
func TestTL2377ServeModelsEffortMatchesConfigTruth(t *testing.T) {
	writeTL2377MixedEffortConfig(t)
	body := fetchTL2377Models(t, "capable/deep-chat")
	entries := modelsByRef(t, body)

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"capable/deep-chat", "plain/bare-chat"} {
		entry, ok := entries[ref]
		if !ok {
			t.Fatalf("ref %q missing from models: %v", ref, entries)
		}
		wantMenu, wantFold := func() ([]string, bool) {
			e, ok := cfg.ResolveModel(ref)
			if !ok {
				t.Fatalf("config cannot resolve %q", ref)
			}
			return config.EffortMenuDomain(e)
		}()
		rawEffort, _ := entry["effort"].(map[string]any)
		if rawEffort == nil {
			t.Fatalf("ref %q has no effort object", ref)
		}
		gotSupported, _ := rawEffort["supported"].(bool)
		gotLevelsAny, ok := rawEffort["levels"].([]any)
		if !ok {
			t.Fatalf("ref %q effort.levels missing or null", ref)
		}
		gotLevels := make([]string, 0, len(gotLevelsAny))
		for _, level := range gotLevelsAny {
			s, _ := level.(string)
			gotLevels = append(gotLevels, s)
		}
		wantSupported := len(wantMenu) > 0
		if gotSupported != wantSupported {
			t.Fatalf("ref %q effort.supported = %v, want %v (config truth menu %v)", ref, gotSupported, wantSupported, wantMenu)
		}
		if !slices.Equal(gotLevels, wantMenu) {
			t.Fatalf("ref %q effort.levels = %v, want config truth %v", ref, gotLevels, wantMenu)
		}
		if wantSupported && len(gotLevels) == 0 {
			t.Fatalf("ref %q is effort-capable but its candidate list is empty", ref)
		}
		if wantFold {
			t.Fatalf("unexpected aliasFold on %q in this fixture", ref)
		}
	}
}

// TestTL2377ServeModelsExtensionEntryEffortEmptyDomain pins the virtual-safe
// degradation for ProviderCatalog extension refs: a plain config cannot
// resolve plugin/<plugin>/<provider>/<model>, so the entry reports the empty
// effort domain (supported=false, present empty array) — mirroring the
// desktop DomainForRef unknown-ref behavior, not a fabricated vocabulary.
func TestTL2377ServeModelsExtensionEntryEffortEmptyDomain(t *testing.T) {
	writeServeModelConfig(t)
	bc := NewBroadcaster()
	ref := "plugin/demo/cloud/extension-chat"
	ctrl := control.New(control.Options{
		Sink:     bc,
		Label:    "extension-chat",
		ModelRef: ref,
		ProviderResolver: &provider.StaticResolver{Descriptors: []provider.Descriptor{{
			Ref: ref, Model: "extension-chat", DisplayName: "Extension Chat",
		}},
		},
	})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	entry, ok := modelsByRef(t, body)[ref]
	if !ok {
		t.Fatalf("extension ref %q missing from models", ref)
	}
	effort, ok := entry["effort"].(map[string]any)
	if !ok {
		t.Fatalf("extension entry has no effort object: %v", entry)
	}
	if supported, _ := effort["supported"].(bool); supported {
		t.Fatalf("extension entry effort.supported = true, want false (unresolvable ref)")
	}
	levels, ok := effort["levels"].([]any)
	if !ok || len(levels) != 0 {
		t.Fatalf("extension entry effort.levels = %v, want a present empty array", effort["levels"])
	}
}
