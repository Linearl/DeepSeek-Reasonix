package installsource

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/config"
)

func TestPlanLocalMCPJSON(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	mcpPath := filepath.Join(t.TempDir(), ".mcp.json")
	writeFile(t, mcpPath, `{
  "mcpServers": {
    "fs": { "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."] },
    "remote": {
      "type": "http",
      "url": "https://mcp.example.com/mcp",
      "headers": { "Authorization": "Bearer ${TOKEN}" },
      "default_tools_approval_mode": "writes",
      "tools": { "wipe": { "approval_mode": "prompt" } },
      "approvals_reviewer": "auto_review"
    }
  }
}`)

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": mcpPath,
		"kind":   "mcp",
	})

	if !resp.OK || resp.Status != "planned" {
		t.Fatalf("response = %+v", resp)
	}
	if len(resp.Actions) != 2 {
		t.Fatalf("actions = %+v", resp.Actions)
	}
	if resp.Actions[0].Name != "fs" || resp.Actions[0].Transport != "stdio" {
		t.Fatalf("first action = %+v", resp.Actions[0])
	}
	if resp.Actions[1].Name != "remote" || resp.Actions[1].Transport != "http" {
		t.Fatalf("second action = %+v", resp.Actions[1])
	}
	for _, action := range resp.Actions {
		if action.Scope != "global" || action.ConfigPath != config.UserConfigPath() {
			t.Fatalf("local .mcp.json outside project action scope/path = %q %q, want global %q", action.Scope, action.ConfigPath, config.UserConfigPath())
		}
	}
	if resp.Kinds.MCP != 2 {
		t.Errorf("Kinds.MCP = %d, want 2", resp.Kinds.MCP)
	}
}

func TestPlanProjectMCPJSONDefaultsProject(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	mcpPath := filepath.Join(project, ".mcp.json")
	writeFile(t, mcpPath, `{
  "mcpServers": {
    "projectfs": { "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "."] }
  }
}`)

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": mcpPath,
		"kind":   "mcp",
	})

	if !resp.OK || len(resp.Actions) != 1 {
		t.Fatalf("response = %+v", resp)
	}
	wantPath := filepath.Join(project, "reasonix.toml")
	if resp.Scope != "project" || resp.Actions[0].Scope != "project" || resp.Actions[0].ConfigPath != wantPath {
		t.Fatalf("project .mcp.json scope/path = response %q action %q path %q, want project %q", resp.Scope, resp.Actions[0].Scope, resp.Actions[0].ConfigPath, wantPath)
	}
}

func TestPlanMCPJSONUnknownTierProducesWarning(t *testing.T) {
	entries, warnings, err := parseMCPJSON([]byte(`{
  "mcpServers": {
    "x": { "command": "node", "tier": "absurd" }
  }
}`))
	if err != nil {
		t.Fatalf("parseMCPJSON: %v", err)
	}
	if len(entries) != 1 || entries[0].Tier != "background" {
		t.Fatalf("entries = %+v", entries)
	}
	found := false
	for _, w := range warnings {
		if strings.Contains(w, "absurd") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected warning about unknown tier, got %v", warnings)
	}
}

func TestPlanMCPJSONDefaultTierIsBackground(t *testing.T) {
	entries, warnings, err := parseMCPJSON([]byte(`{
  "mcpServers": {
    "x": { "command": "node" }
  }
}`))
	if err != nil {
		t.Fatalf("parseMCPJSON: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if len(entries) != 1 || entries[0].Tier != "background" {
		t.Fatalf("entries = %+v, want default tier background", entries)
	}
}

func TestPlanMCPJSONIgnoresRetiredApprovalPolicy(t *testing.T) {
	entries, warnings, err := parseMCPJSON([]byte(`{
  "mcpServers": {
    "admin": {
      "command": "admin-mcp",
      "startup_timeout_seconds": 30,
      "call_timeout_seconds": 45,
      "tool_timeout_seconds": {"wipe": 120},
      "trusted_read_only_tools": ["status"],
      "default_tools_approval_mode": "writes",
      "tools": {"wipe": {"approval_mode": "prompt"}, "external": {"enabled": false}},
      "approvals_reviewer": "auto_review"
    }
  }
}`))
	if err != nil || len(warnings) != 0 || len(entries) != 1 {
		t.Fatalf("parseMCPJSON: entries=%+v warnings=%v err=%v", entries, warnings, err)
	}
	got := entries[0]
	if got.StartupTimeoutSeconds != 30 || got.CallTimeoutSeconds != 45 || got.ToolTimeoutSeconds["wipe"] != 120 {
		t.Fatalf("MCP timeout config was dropped: %+v", got)
	}
}

func TestNormalizeTierDefaultBackgroundUnknownBackground(t *testing.T) {
	if got, ok := normalizeTier(""); got != "background" || !ok {
		t.Fatalf("normalizeTier(empty) = %q, %v; want background, true", got, ok)
	}
	if got, ok := normalizeTier("absurd"); got != "background" || ok {
		t.Fatalf("normalizeTier(absurd) = %q, %v; want background, false", got, ok)
	}
}

func TestPlanMCPJSONSplitsPastedCommandLine(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	mcpPath := filepath.Join(t.TempDir(), ".mcp.json")
	writeFile(t, mcpPath, `{
  "mcpServers": {
    "playwright": { "command": "npx -y @playwright/mcp" }
  }
}`)

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": mcpPath,
		"kind":   "mcp",
	})

	if !resp.OK || len(resp.Actions) != 1 {
		t.Fatalf("response = %+v", resp)
	}
	a := resp.Actions[0]
	if a.Command != "npx" || len(a.Args) != 2 || a.Args[0] != "-y" || a.Args[1] != "@playwright/mcp" {
		t.Fatalf("action command/args = %q %v, want npx [-y @playwright/mcp]", a.Command, a.Args)
	}
	found := false
	for _, warning := range resp.Warnings {
		if strings.Contains(warning, "split a pasted MCP command line") {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %v, want split warning", resp.Warnings)
	}
}

func TestPlanMCPJSONRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"empty", `{"mcpServers": {}}`},
		{"stdio no command", `{"mcpServers": {"x": {"type": "stdio"}}}`},
		{"http no url", `{"mcpServers": {"x": {"type": "http"}}}`},
		{"unknown transport", `{"mcpServers": {"x": {"type": "smoke", "command": "c"}}}`},
		{"invalid name", `{"mcpServers": {"bad/name": {"command": "c"}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := parseMCPJSON([]byte(tc.body)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestApplyRemoteMCPURLConnectsAndPersists(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	stub := &stubConnector{toolCount: 3}
	tl := NewTool(Options{
		ProjectRoot: project,
		HomeDir:     home,
		ConnectMCP:  stub.connector(),
	})

	resp := execInstall(t, tl, map[string]any{
		"source":  "https://mcp.example.com/mcp",
		"kind":    "mcp",
		"apply":   true,
		"scope":   "project",
		"name":    "example",
		"headers": map[string]string{"Authorization": "Bearer ${TOKEN}"},
	})

	if !resp.OK || resp.Status != "done" || resp.Actions[0].ToolCount != 3 {
		t.Fatalf("response = %+v", resp)
	}
	if len(stub.connected) != 1 || stub.connected[0].Name != "example" {
		t.Fatalf("connected = %+v", stub.connected)
	}
	if stub.connected[0].Source != config.MCPSourceProjectConfig {
		t.Fatalf("project install live source = %q, want %q", stub.connected[0].Source, config.MCPSourceProjectConfig)
	}
	if resp.Actions[0].RiskLevel != RiskHigh {
		t.Errorf("auth headers should produce RiskHigh, got %q", resp.Actions[0].RiskLevel)
	}
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if len(cfg.Plugins) != 1 || cfg.Plugins[0].Headers["Authorization"] != "Bearer ${TOKEN}" {
		t.Fatalf("plugins = %+v", cfg.Plugins)
	}
}

func TestApplyRemoteMCPURLDefaultsGlobal(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	stub := &stubConnector{toolCount: 1}
	tl := NewTool(Options{
		ProjectRoot: project,
		HomeDir:     home,
		ConnectMCP:  stub.connector(),
	})

	resp := execInstall(t, tl, map[string]any{
		"source": "https://global.example.com/mcp",
		"kind":   "mcp",
		"apply":  true,
		"name":   "global-default",
	})

	if !resp.OK || resp.Scope != "global" || resp.Actions[0].ConfigPath != config.UserConfigPath() {
		t.Fatalf("response = %+v, want global user config %q", resp, config.UserConfigPath())
	}
	userCfg := config.LoadForEdit(config.UserConfigPath())
	if p, ok := findPlugin(userCfg.Plugins, "global-default"); !ok || p.URL != "https://global.example.com/mcp" {
		t.Fatalf("global config plugins = %+v, want global-default", userCfg.Plugins)
	}
	if len(stub.connected) != 1 || stub.connected[0].Source != config.MCPSourceUserConfig {
		t.Fatalf("global install live source = %+v, want source %q", stub.connected, config.MCPSourceUserConfig)
	}
	projectCfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if _, ok := findPlugin(projectCfg.Plugins, "global-default"); ok {
		t.Fatalf("project config should not receive default-global MCP: %+v", projectCfg.Plugins)
	}
}

func TestApplyMCPRejectsDuplicateByDefault(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	// Seed an existing entry the same way the first install would have.
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if err := cfg.UpsertPlugin(config.PluginEntry{Name: "dup", Command: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(filepath.Join(project, "reasonix.toml")); err != nil {
		t.Fatal(err)
	}

	stub := &stubConnector{toolCount: 1, failOnName: "dup"}
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home, ConnectMCP: stub.connector()})

	resp := execInstall(t, tl, map[string]any{
		"source": "https://mcp.example.com/mcp",
		"kind":   "mcp",
		"apply":  true,
		"name":   "dup",
		"scope":  "project",
	})

	if resp.OK {
		t.Fatalf("expected duplicate rejection, got %+v", resp)
	}
	if !strings.Contains(resp.Actions[0].Error, "already exists") {
		t.Errorf("expected ErrAlreadyExists text, got %q", resp.Actions[0].Error)
	}
}

func TestApplyMCPReplaceOverwritesExisting(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if err := cfg.UpsertPlugin(config.PluginEntry{Name: "editable", Command: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(filepath.Join(project, "reasonix.toml")); err != nil {
		t.Fatal(err)
	}

	stub := &stubConnector{toolCount: 1}
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home, ConnectMCP: stub.connector()})

	resp := execInstall(t, tl, map[string]any{
		"source":  "https://mcp.example.com/mcp",
		"kind":    "mcp",
		"apply":   true,
		"replace": true,
		"name":    "editable",
		"scope":   "project",
	})

	if !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	reloaded := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if reloaded.Plugins[0].Command != "" || reloaded.Plugins[0].URL != "https://mcp.example.com/mcp" {
		t.Errorf("replace did not update entry: %+v", reloaded.Plugins[0])
	}
}

func TestApplyMCPReplaceDisconnectsLiveServerBeforeConnect(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if err := cfg.UpsertPlugin(config.PluginEntry{Name: "live", Command: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(filepath.Join(project, "reasonix.toml")); err != nil {
		t.Fatal(err)
	}

	var liveConnected atomic.Bool
	liveConnected.Store(true)
	var disconnects atomic.Int32
	var connects atomic.Int32
	tl := NewTool(Options{
		ProjectRoot: project,
		HomeDir:     home,
		ConnectMCP: func(e config.PluginEntry) (MCPConnectResult, error) {
			if e.Name == "live" && liveConnected.Load() {
				return MCPConnectResult{}, errors.New(`server "live" is already connected`)
			}
			liveConnected.Store(true)
			connects.Add(1)
			return MCPConnectResult{ToolCount: 1, Disconnect: func() { liveConnected.Store(false) }}, nil
		},
		OnDisconnect: func(name string) bool {
			if name != "live" || !liveConnected.Load() {
				return false
			}
			liveConnected.Store(false)
			disconnects.Add(1)
			return true
		},
	})

	resp := execInstall(t, tl, map[string]any{
		"source":  "https://mcp.example.com/mcp",
		"kind":    "mcp",
		"apply":   true,
		"replace": true,
		"name":    "live",
		"scope":   "project",
	})

	if !resp.OK {
		t.Fatalf("replace should reconnect after disconnecting old live server: %+v", resp)
	}
	if disconnects.Load() != 1 || connects.Load() != 1 || !liveConnected.Load() {
		t.Fatalf("disconnects=%d connects=%d live=%v", disconnects.Load(), connects.Load(), liveConnected.Load())
	}
}

func TestApplyMCPRollsBackOnSaveFailure(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	configPath := filepath.Join(project, "reasonix.toml")
	if err := os.WriteFile(configPath, []byte("# valid before connect\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var disconnects atomic.Int32
	stub := &stubConnector{toolCount: 2, disconnectCalls: &disconnects}
	tl := NewTool(Options{
		ProjectRoot: project,
		HomeDir:     home,
		ConnectMCP: func(entry config.PluginEntry) (MCPConnectResult, error) {
			result, err := stub.connector()(entry)
			if err != nil {
				return result, err
			}
			// Simulate an external destructive change after the live connection
			// succeeds but before the strict commit-time reload.
			if err := os.Remove(configPath); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(configPath, 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(configPath, "blocker"), "x")
			return result, nil
		},
		OnDisconnect: func(string) bool {
			disconnects.Add(1)
			return true
		},
	})

	resp := execInstall(t, tl, map[string]any{
		"source": "https://mcp.example.com/mcp",
		"kind":   "mcp",
		"apply":  true,
		"name":   "ghost",
		"scope":  "project",
	})

	if resp.OK {
		t.Fatalf("expected failure, got %+v", resp)
	}
	if got := disconnects.Load(); got != 1 {
		t.Errorf("rollback expected to call the new connection Disconnect once, got %d", got)
	}
}

func TestApplyConnectFailureDoesNotPersist(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	stub := &stubConnector{failOnName: "broken"}
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home, ConnectMCP: stub.connector()})

	resp := execInstall(t, tl, map[string]any{
		"source": "https://mcp.example.com/mcp",
		"kind":   "mcp",
		"apply":  true,
		"name":   "broken",
		"scope":  "project",
	})

	if resp.OK {
		t.Fatalf("expected connect failure, got %+v", resp)
	}
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if len(cfg.Plugins) != 0 {
		t.Errorf("no plugin should be persisted on connect failure, got %+v", cfg.Plugins)
	}
}

func TestPackageActionUsesNpx(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": "@example/mcp-pkg",
		"kind":   "mcp",
	})

	if !resp.OK || len(resp.Actions) != 1 {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Actions[0].Command != "npx" {
		t.Errorf("command = %q, want npx", resp.Actions[0].Command)
	}
	if len(resp.Actions[0].Args) != 2 || resp.Actions[0].Args[0] != "-y" || resp.Actions[0].Args[1] != "@example/mcp-pkg" {
		t.Errorf("args = %v, want [-y @example/mcp-pkg]", resp.Actions[0].Args)
	}
	if resp.Actions[0].Scope != "global" || resp.Actions[0].ConfigPath != config.UserConfigPath() {
		t.Errorf("scope/path = %q %q, want global %q", resp.Actions[0].Scope, resp.Actions[0].ConfigPath, config.UserConfigPath())
	}
}
