package servepool

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/serve"
)

// tl2377 缺口A+B: the gateway answers GET /p/<id>/models for virtual
// projects (GC 代理模式模型菜单) with the SAME wire shape as a project-level
// serve /models — both are assembled by the serve.BuildModelsView single
// implementation, and every entry carries the per-model effort domain
// (desktop EffortDomainView keys: supported/levels/aliasFold). The 501
// unknown-tail test is the 破坏即红对偶 of the whitelist expansion.

// writeVirtualModelsConfigTL2377 redirects REASONIX_HOME at a temp config
// with one effort-capable provider (declared supported_efforts) and one
// effort-incapable provider (explicit reasoning_protocol = "none"), so both
// effort faces are observable through the gateway route.
func writeVirtualModelsConfigTL2377(t *testing.T) {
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
	body := `default_model = "default/shared-chat"

[[providers]]
name = "default"
kind = "openai"
base_url = "http://127.0.0.1:1/v1"
models = ["shared-chat"]
default = "shared-chat"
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

func newVirtualModelsGatewayTL2377(t *testing.T) *httptest.Server {
	t.Helper()
	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	g := NewGateway(m, "secret")
	g.SetVirtualSource("global", VirtualSource{})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts
}

func authedGetTL2377(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 256*1024)
	n, _ := resp.Body.Read(buf)
	return resp, string(buf[:n])
}

// TestTL2377GatewayVirtualModelsSameShapeAsProjectLevel is 验收1: the virtual
// GET /p/global/models answers 200 with a non-empty body structurally
// identical to a project-level serve /models under the same config — same
// top-level keys (current/label/default/models), and the models arrays equal
// element-wise. The project-level controller is pointed at the config's
// default model with a label that names no model, which is exactly the
// active-mark context the virtual route derives from cfg.DefaultModel, so
// even the active/default marks must agree.
func TestTL2377GatewayVirtualModelsSameShapeAsProjectLevel(t *testing.T) {
	writeVirtualModelsConfigTL2377(t)
	ts := newVirtualModelsGatewayTL2377(t)

	// Project-level serve on the same config: ModelRef = the config default,
	// label names no model (the bare-label fallback must stay out of play).
	bc := serve.NewBroadcaster()
	ctrl := control.New(control.Options{
		Sink:     bc,
		Label:    "plain-session-label",
		ModelRef: "default/shared-chat",
	})
	srv := httptest.NewServer(serve.New(ctrl, bc, config.ServeConfig{}).Handler())
	t.Cleanup(srv.Close)

	resp, body := authedGetTL2377(t, ts.URL+"/p/global/models")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual models = %d (%s), want 200", resp.StatusCode, body)
	}
	var virtual map[string]any
	if err := json.Unmarshal([]byte(body), &virtual); err != nil {
		t.Fatalf("virtual models decode: %v (%s)", err, body)
	}
	resp2, err := http.Get(srv.URL + "/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("project models = %d, want 200", resp2.StatusCode)
	}
	var project map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&project); err != nil {
		t.Fatalf("project models decode: %v", err)
	}

	// Top-level keys: identical sets, exactly the four contract keys.
	virtualKeys := sortedKeysTL2377(virtual)
	projectKeys := sortedKeysTL2377(project)
	if !slices.Equal(virtualKeys, projectKeys) {
		t.Fatalf("top-level keys differ: virtual %v vs project %v", virtualKeys, projectKeys)
	}
	if !slices.Equal(virtualKeys, []string{"current", "default", "label", "models"}) {
		t.Fatalf("top-level keys = %v, want [current default label models]", virtualKeys)
	}
	if virtual["current"] != project["current"] || virtual["current"] != "default/shared-chat" {
		t.Fatalf("current differs or wrong: virtual %v vs project %v", virtual["current"], project["current"])
	}
	if virtual["default"] != project["default"] || virtual["default"] != "default/shared-chat" {
		t.Fatalf("default differs or wrong: virtual %v vs project %v", virtual["default"], project["default"])
	}
	if label, ok := virtual["label"].(string); !ok || label != "" {
		t.Fatalf("virtual label = %v, want the present-but-empty string (no controller bound)", virtual["label"])
	}

	// Models arrays: non-empty and equal element-wise (map by ref, DeepEqual).
	virtualModels := modelsMapTL2377(t, virtual)
	projectModels := modelsMapTL2377(t, project)
	if len(virtualModels) == 0 {
		t.Fatal("virtual models list is empty under a real config")
	}
	if len(virtualModels) != len(projectModels) {
		t.Fatalf("models length differs: virtual %d vs project %d", len(virtualModels), len(projectModels))
	}
	for ref, vEntry := range virtualModels {
		pEntry, ok := projectModels[ref]
		if !ok {
			t.Fatalf("ref %q present in virtual response but missing from project response", ref)
		}
		if !reflect.DeepEqual(vEntry, pEntry) {
			t.Fatalf("entry %q differs:\nvirtual: %v\nproject: %v", ref, vEntry, pEntry)
		}
	}
}

// TestTL2377GatewayVirtualModelsEffortCandidates is 验收2: the effort-capable
// model exposes a non-empty candidate list equal to the config.EffortMenuDomain
// truth (the composer "auto" alias first); the effort-incapable model reports
// supported=false with a present empty array. The raw-key assertions double as
// the 破坏即红 pair for effort field removal on the gateway face.
func TestTL2377GatewayVirtualModelsEffortCandidates(t *testing.T) {
	writeVirtualModelsConfigTL2377(t)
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

	// Capable entry: effort object present, supported=true, levels equal to
	// the config truth and non-empty with "auto" first.
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	capableEntry, ok := entries["default/shared-chat"]
	if !ok {
		t.Fatalf("capable ref missing from virtual models: %v", entries)
	}
	capableEffort, ok := capableEntry["effort"].(map[string]any)
	if !ok {
		t.Fatalf("capable entry has no effort object (keys %v): effort field contract broke", capableEntry)
	}
	if supported, _ := capableEffort["supported"].(bool); !supported {
		t.Fatalf("capable entry effort.supported = %v, want true", capableEffort["supported"])
	}
	wantMenu, _ := effortMenuTruthTL2377(t, cfg, "default/shared-chat")
	gotLevels := levelsTL2377(t, capableEffort)
	if len(gotLevels) == 0 {
		t.Fatalf("capable entry effort.levels empty, want config truth %v", wantMenu)
	}
	if !slices.Equal(gotLevels, wantMenu) {
		t.Fatalf("capable entry effort.levels = %v, want config truth %v", gotLevels, wantMenu)
	}
	if gotLevels[0] != "auto" {
		t.Fatalf("capable entry effort.levels[0] = %v, want the composer \"auto\" alias first", gotLevels[0])
	}

	// Incapable entry: supported=false with a present, non-null empty array.
	plainEntry, ok := entries["plain/bare-chat"]
	if !ok {
		t.Fatalf("incapable ref missing from virtual models: %v", entries)
	}
	plainEffort, ok := plainEntry["effort"].(map[string]any)
	if !ok {
		t.Fatalf("incapable entry has no effort object (keys %v): effort field contract broke", plainEntry)
	}
	if supported, _ := plainEffort["supported"].(bool); supported {
		t.Fatalf("incapable entry effort.supported = true, want false")
	}
	if got := levelsTL2377(t, plainEffort); len(got) != 0 {
		t.Fatalf("incapable entry effort.levels = %v, want an empty array", got)
	}
}

// TestTL2377GatewayVirtualModelsUnknownTailStill501 is the 破坏即红对偶 of the
// whitelist expansion: a virtual tail outside the supported routes must keep
// the explicit 501 with the support list (which now names GET /models), so
// removing the models route from the switch flips the 200 tests above red
// while unknown routes still degrade exactly as before.
func TestTL2377GatewayVirtualModelsUnknownTailStill501(t *testing.T) {
	writeVirtualModelsConfigTL2377(t)
	ts := newVirtualModelsGatewayTL2377(t)

	resp, body := authedGetTL2377(t, ts.URL+"/p/global/definitely-not-a-route")
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("virtual unknown route = %d (%s), want 501", resp.StatusCode, body)
	}
	if !strings.Contains(body, "virtual project supports") {
		t.Fatalf("virtual unknown route body = %s, want the explicit support list", body)
	}
	if !strings.Contains(body, "GET /models") {
		t.Fatalf("support list %q does not mention GET /models", body)
	}
}

// effortMenuTruthTL2377 resolves a ref through the config truth chain
// (config.EffortMenuDomain over config.ResolveModel).
func effortMenuTruthTL2377(t *testing.T, cfg *config.Config, ref string) ([]string, bool) {
	t.Helper()
	e, ok := cfg.ResolveModel(ref)
	if !ok {
		t.Fatalf("config cannot resolve %q", ref)
	}
	return config.EffortMenuDomain(e)
}

func sortedKeysTL2377(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func modelsMapTL2377(t *testing.T, body map[string]any) map[string]map[string]any {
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

func levelsTL2377(t *testing.T, effort map[string]any) []string {
	t.Helper()
	raw, ok := effort["levels"].([]any)
	if !ok {
		t.Fatalf("effort.levels missing or null (want a present array): %v", effort)
	}
	out := make([]string, 0, len(raw))
	for _, level := range raw {
		s, _ := level.(string)
		out = append(out, s)
	}
	return out
}
