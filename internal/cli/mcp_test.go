package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

import (
	"reasonix/internal/config"
	"reasonix/internal/mcpregistry"
	"reasonix/internal/plugin"
)

func stubMCPReadinessProbe(t *testing.T) {
	t.Helper()
	previous := mcpProbeForInstall
	mcpProbeForInstall = func(entry config.PluginEntry) (plugin.MCPInstallResult, error) {
		return plugin.ReadyInstallResult(entry.Name, 3), nil
	}
	t.Cleanup(func() { mcpProbeForInstall = previous })
}

func TestMCPGetOpenDesignStyleInstall(t *testing.T) {
	isolateCLIConfigHome(t)
	stubMCPReadinessProbe(t)

	addOut := captureStdout(t, func() {
		if rc := Run([]string{
			"mcp", "add", "open-design",
			"--env", "OD_DAEMON_URL=http://127.0.0.1:7456",
			"--env", "OPEN_DESIGN_TOKEN=placeholder-value",
			"node", "open-design-mcp.js", "--stdio",
		}, "test-version"); rc != 0 {
			t.Fatalf("mcp add rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(addOut, `added MCP server "open-design"`) {
		t.Fatalf("mcp add output = %q", addOut)
	}

	getOut := captureStdout(t, func() {
		if rc := Run([]string{"mcp", "get", "open-design"}, "test-version"); rc != 0 {
			t.Fatalf("mcp get rc = %d, want 0", rc)
		}
	})
	for _, want := range []string{
		"name: open-design",
		"type: stdio",
		"command: node",
		"args: open-design-mcp.js",
		"      --stdio",
		"OD_DAEMON_URL=http://127.0.0.1:7456",
		"OPEN_DESIGN_TOKEN=<redacted>",
	} {
		if !strings.Contains(getOut, want) {
			t.Fatalf("mcp get output missing %q:\n%s", want, getOut)
		}
	}
	if strings.Contains(getOut, "placeholder-value") {
		t.Fatalf("mcp get leaked sensitive env value:\n%s", getOut)
	}
}

func TestMCPGetMissingServerFails(t *testing.T) {
	isolateCLIConfigHome(t)

	errOut := captureStderr(t, func() {
		if rc := Run([]string{"mcp", "get", "open-design"}, "test-version"); rc != 1 {
			t.Fatalf("mcp get missing rc = %d, want 1", rc)
		}
	})
	if !strings.Contains(errOut, `no MCP server named "open-design"`) {
		t.Fatalf("mcp get missing stderr = %q", errOut)
	}
}

func TestMCPDisablePersistsProjectWorkspaceActivation(t *testing.T) {
	isolateCLIConfigHome(t)
	workspace := mcpCLIWorkspaceRoot()
	if err := os.WriteFile(filepath.Join(workspace, "reasonix.toml"), []byte(`
[[plugins]]
name = "project-mcp"
command = "project-mcp"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	captureStdout(t, func() {
		if rc := mcpEnableCLI([]string{"project-mcp"}, false); rc != 0 {
			t.Fatalf("mcp disable rc = %d, want 0", rc)
		}
	})
	cfg, err := config.LoadForRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	entry := cfg.Plugins[0]
	enabled, err := config.DefaultMCPActivationStore().IsEnabled(entry, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if enabled {
		t.Fatal("project MCP remained enabled after CLI disable")
	}
	scope, _, source, owner := config.ActivationIdentity(entry, workspace)
	if _, found, err := config.DefaultMCPActivationStore().Lookup(scope, "", source, owner, entry.Name); err != nil {
		t.Fatal(err)
	} else if found {
		t.Fatal("project MCP activation was incorrectly stored under an empty workspace fingerprint")
	}
}

func TestPersistCLIInstalledMCPAlwaysWritesGlobalConfig(t *testing.T) {
	isolateCLIConfigHome(t)
	workspace := mcpCLIWorkspaceRoot()
	projectPath := filepath.Join(workspace, "reasonix.toml")
	if err := os.WriteFile(projectPath, []byte(`
[[plugins]]
name = "project-mcp"
command = "project-mcp"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := persistCLIInstalledMCP(workspace, config.PluginEntry{
		Name: "global-mcp", Command: "global-mcp",
	}); err != nil {
		t.Fatal(err)
	}

	userCfg := config.LoadForEdit(config.UserConfigPath())
	if entry, ok := findCLIPlugin(userCfg.Plugins, "global-mcp"); !ok || entry.Command != "global-mcp" {
		t.Fatalf("global config entry = %+v, found=%v", entry, ok)
	}
	projectCfg := config.LoadForEdit(projectPath)
	if _, ok := findCLIPlugin(projectCfg.Plugins, "global-mcp"); ok {
		t.Fatalf("CLI-installed global MCP leaked into project config: %+v", projectCfg.Plugins)
	}
}

func findCLIPlugin(entries []config.PluginEntry, name string) (config.PluginEntry, bool) {
	for _, entry := range entries {
		if entry.Name == name {
			return entry, true
		}
	}
	return config.PluginEntry{}, false
}

func TestMCPUpdateProbesCandidateWithoutRewritingConfig(t *testing.T) {
	isolateCLIConfigHome(t)
	stubMCPReadinessProbe(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	entry := config.PluginEntry{Name: "chrome", Command: "npx", Args: []string{"-y", "chrome-devtools-mcp@latest"}}
	if err := cfg.UpsertPlugin(entry); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if rc := mcpUpdateCLI([]string{"chrome"}); rc != 0 {
			t.Fatalf("mcp update rc = %d", rc)
		}
	})
	if !strings.Contains(out, "candidate handshake passed with 3 tools") {
		t.Fatalf("mcp update output = %q", out)
	}
	after, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Plugins) != 1 || !reflect.DeepEqual(after.Plugins[0].Args, entry.Args) {
		t.Fatalf("candidate verification unexpectedly rewrote config: %+v", after.Plugins)
	}
}

func TestMCPBrowseAndInstallOfficialRegistryEntry(t *testing.T) {
	isolateCLIConfigHome(t)
	stubMCPReadinessProbe(t)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"servers": []any{map[string]any{"server": map[string]any{
			"name": "io.example/demo", "title": "Demo MCP", "version": "1.0.0",
			"remotes": []any{map[string]any{"type": "streamable-http", "url": "https://mcp.example.test/mcp"}},
		}}}})
	}))
	defer registry.Close()
	client := mcpregistry.New("")
	client.BaseURL = registry.URL

	browseOut := captureStdout(t, func() {
		if rc := mcpBrowseWithClient([]string{"demo", "--limit", "5"}, client); rc != 0 {
			t.Fatalf("mcp browse rc = %d", rc)
		}
	})
	for _, want := range []string{"io.example/demo", "1.0.0", "http", "Demo MCP"} {
		if !strings.Contains(browseOut, want) {
			t.Fatalf("mcp browse output missing %q: %s", want, browseOut)
		}
	}

	installOut := captureStdout(t, func() {
		if rc := mcpInstallWithClient([]string{"io.example/demo", "--as", "demo-market"}, client); rc != 0 {
			t.Fatalf("mcp install rc = %d", rc)
		}
	})
	if !strings.Contains(installOut, `installed MCP Registry server "io.example/demo" as "demo-market"`) {
		t.Fatalf("mcp install output = %q", installOut)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Plugins) != 1 || cfg.Plugins[0].Name != "demo-market" || cfg.Plugins[0].Type != "http" || cfg.Plugins[0].URL != "https://mcp.example.test/mcp" {
		t.Fatalf("installed plugins = %+v", cfg.Plugins)
	}
}

func TestMCPGetRedactsRemoteAuthMaterial(t *testing.T) {
	isolateCLIConfigHome(t)
	stubMCPReadinessProbe(t)

	_ = captureStdout(t, func() {
		if rc := Run([]string{
			"mcp", "add", "stripe",
			"--http", "https://mcp.example.test/mcp?access_token=abc&key=xyz&workspace=main",
			"--header", "Authorization=Bearer abc",
		}, "test-version"); rc != 0 {
			t.Fatalf("mcp add remote rc = %d, want 0", rc)
		}
	})

	getOut := captureStdout(t, func() {
		if rc := Run([]string{"mcp", "get", "stripe"}, "test-version"); rc != 0 {
			t.Fatalf("mcp get remote rc = %d, want 0", rc)
		}
	})
	for _, want := range []string{
		"type: http",
		"workspace=main",
		"access_token=%3Credacted%3E",
		"key=%3Credacted%3E",
		"Authorization=<redacted>",
	} {
		if !strings.Contains(getOut, want) {
			t.Fatalf("mcp get remote output missing %q:\n%s", want, getOut)
		}
	}
	if strings.Contains(getOut, "Bearer abc") || strings.Contains(getOut, "access_token=abc") || strings.Contains(getOut, "key=xyz") {
		t.Fatalf("mcp get leaked remote auth material:\n%s", getOut)
	}
}
