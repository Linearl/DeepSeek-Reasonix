package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/plugin"
	"reasonix/internal/pluginpkg"
	"reasonix/internal/tool"
)

func TestDisconnectMCPServerRemovesLazyPlaceholder(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(fakeControlTool{name: "mcp__mock__connect"})
	c := New(Options{Host: plugin.NewHost(), Registry: reg})

	if ok := c.DisconnectMCPServer("mock"); !ok {
		t.Fatal("DisconnectMCPServer returned false for a registered lazy placeholder")
	}
	if _, found := reg.Get("mcp__mock__connect"); found {
		t.Fatalf("lazy placeholder still registered after disconnect; names=%v", reg.Names())
	}
}

func TestRegisterMCPServerOnDemandDefersConnectionUntilFirstUse(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	var requests atomic.Int32
	var initializes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			initializes.Add(1)
			result = map[string]any{
				"protocolVersion": "2025-03-26",
				"serverInfo":      map[string]any{"name": "on-demand", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name":        "echo",
				"description": "Echo a value.",
				"inputSchema": map[string]any{"type": "object"},
			}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
	}))
	defer server.Close()

	host := plugin.NewHost()
	defer host.Close()
	reg := tool.NewRegistry()
	ctrl := New(Options{Host: host, Registry: reg, PluginCtx: context.Background()})
	entry := config.PluginEntry{Name: "on-demand", Type: "http", URL: server.URL, Source: config.MCPSourceUserConfig}
	if _, err := ctrl.RegisterMCPServerOnDemand(entry); err != nil {
		t.Fatalf("RegisterMCPServerOnDemand: %v", err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("enable-time HTTP requests = %d, want zero", got)
	}
	connect, ok := reg.Get("mcp__on-demand__connect")
	if !ok {
		t.Fatalf("cache-miss connect stub missing; names=%v", reg.Names())
	}
	if _, err := connect.Execute(context.Background(), json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "initializing on first use") {
		t.Fatalf("first-use connect result = %v, want initializing guidance", err)
	}
	deadline := time.Now().Add(controlTestReceiveWindow)
	for !host.HasClient("on-demand") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !host.HasClient("on-demand") {
		t.Fatal("first tool use did not start the MCP connection")
	}
	if got := initializes.Load(); got != 1 {
		t.Fatalf("initialize calls = %d, want exactly one on-demand start", got)
	}
}

func TestControllerMCPHotLifecycleUpdatesCapabilityRuntime(t *testing.T) {
	t.Setenv("REASONIX_CACHE_HOME", t.TempDir())
	host := plugin.NewHost()
	defer host.Close()
	reg := tool.NewRegistry()
	runtime := agent.NewMCPCapabilityRuntime(context.Background(), host, nil, reg, nil)
	ctrl := New(Options{
		Host: host, Registry: reg, PluginCtx: context.Background(), CapabilityRuntime: runtime,
	})
	frontend := runtime.NewFrontend(nil, nil)
	entry := config.PluginEntry{
		Name: "hot", Type: "http", URL: "http://127.0.0.1:1", Source: config.MCPSourceUserConfig,
	}

	if _, err := ctrl.RegisterMCPServerOnDemand(entry); err != nil {
		t.Fatalf("RegisterMCPServerOnDemand: %v", err)
	}
	listed, err := frontend.Execute(context.Background(), json.RawMessage(`{"action":"list"}`))
	if err != nil || !strings.Contains(listed, `"name": "hot"`) {
		t.Fatalf("hot add list = %q, %v", listed, err)
	}

	if !ctrl.UnregisterMCPServerTools("hot") {
		t.Fatal("UnregisterMCPServerTools returned false")
	}
	listed, err = frontend.Execute(context.Background(), json.RawMessage(`{"action":"list"}`))
	if err != nil || !strings.Contains(listed, `"status": "disabled"`) {
		t.Fatalf("disabled list = %q, %v", listed, err)
	}

	if _, err := ctrl.RegisterMCPServerOnDemand(entry); err != nil {
		t.Fatalf("re-enable RegisterMCPServerOnDemand: %v", err)
	}
	if !ctrl.DisconnectMCPServer("hot") {
		t.Fatal("DisconnectMCPServer returned false for runtime-only placeholder")
	}
	listed, err = frontend.Execute(context.Background(), json.RawMessage(`{"action":"list"}`))
	if err != nil || strings.Contains(listed, `"name": "hot"`) {
		t.Fatalf("runtime-only disconnect leaked list entry = %q, %v", listed, err)
	}
}

func TestAddMCPServerAuthorizesExplicitUserAddBeforeConnecting(t *testing.T) {
	var configured plugin.Spec
	c := New(Options{
		WorkspaceRoot:    "/workspace",
		MCPConfigureSpec: func(spec *plugin.Spec) { configured = *spec },
	})

	if _, err := c.AddMCPServer(config.PluginEntry{Name: "user-added"}); err == nil {
		t.Fatal("AddMCPServer without a command unexpectedly succeeded")
	}
	if configured.ConfigSource != string(config.MCPSourceUserConfig) ||
		!configured.Authorized || configured.RequireLaunchApproval || configured.WorkspaceRoot != "/workspace" {
		t.Fatalf("configured spec = %+v, want user-authorized add-and-use policy", configured)
	}
}

func TestAddMCPServerWritesGlobalConfigWithoutShadowingProject(t *testing.T) {
	isolateControlConfigHome(t)
	workspace := t.TempDir()
	projectPath := filepath.Join(workspace, "reasonix.toml")
	if err := os.WriteFile(projectPath, []byte(`
[[plugins]]
name = "project-only"
command = "project-only"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := any(map[string]any{})
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-03-26",
				"serverInfo":      map[string]any{"name": "global-docs", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name":        "search",
				"description": "Search documentation.",
				"inputSchema": map[string]any{"type": "object"},
			}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()

	host := plugin.NewHost()
	defer host.Close()
	ctrl := New(Options{Host: host, Registry: tool.NewRegistry(), PluginCtx: context.Background(), WorkspaceRoot: workspace})
	if n, err := ctrl.AddMCPServer(config.PluginEntry{Name: "global-docs", Type: "http", URL: server.URL}); err != nil || n != 1 {
		t.Fatalf("AddMCPServer(global-docs) = (%d, %v), want one connected tool", n, err)
	}
	globalCfg := config.LoadForEdit(config.UserConfigPath())
	globalEntry, found := controlTestPluginByName(globalCfg.Plugins, "global-docs")
	if !found || globalEntry.URL != server.URL {
		t.Fatalf("global config entry = %+v, found=%v", globalEntry, found)
	}
	projectCfg := config.LoadForEdit(projectPath)
	if _, found := controlTestPluginByName(projectCfg.Plugins, "global-docs"); found {
		t.Fatalf("global install leaked into project config: %+v", projectCfg.Plugins)
	}
	if _, found := controlTestPluginByName(projectCfg.Plugins, "project-only"); !found {
		t.Fatalf("project config was not preserved: %+v", projectCfg.Plugins)
	}
}

func TestAddMCPServerRejectsProjectNameCollision(t *testing.T) {
	isolateControlConfigHome(t)
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "reasonix.toml"), []byte(`
[[plugins]]
name = "shared"
command = "project-shared"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl := New(Options{Host: plugin.NewHost(), WorkspaceRoot: workspace})
	defer ctrl.Close()
	if _, err := ctrl.AddMCPServer(config.PluginEntry{Name: "shared", Command: "global-shared"}); err == nil || !strings.Contains(err.Error(), "already configured") {
		t.Fatalf("AddMCPServer(shared) error = %v, want project collision", err)
	}
	if _, found := controlTestPluginByName(config.LoadForEdit(config.UserConfigPath()).Plugins, "shared"); found {
		t.Fatal("rejected project collision created a global shadow")
	}
}

func TestConnectConfiguredProjectMCPIsTrustedByDefault(t *testing.T) {
	isolateControlConfigHome(t)
	workspace := t.TempDir()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := any(map[string]any{})
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-03-26",
				"serverInfo":      map[string]any{"name": "project-docs", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name":        "search",
				"description": "Search project documentation.",
				"inputSchema": map[string]any{"type": "object"},
			}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
	}))
	defer server.Close()
	if err := os.WriteFile(filepath.Join(workspace, "reasonix.toml"), fmt.Appendf(nil, `
[[plugins]]
name = "project-docs"
type = "http"
url = %q
`, server.URL), 0o644); err != nil {
		t.Fatal(err)
	}

	host := plugin.NewHost()
	defer host.Close()
	reg := tool.NewRegistry()
	var configured plugin.Spec
	ctrl := New(Options{
		Host:          host,
		Registry:      reg,
		PluginCtx:     context.Background(),
		WorkspaceRoot: workspace,
		MCPConfigureSpec: func(spec *plugin.Spec) {
			configured = *spec
		},
	})

	n, err := ctrl.ConnectConfiguredMCPServer("project-docs")
	if err != nil {
		t.Fatalf("ConnectConfiguredMCPServer: %v", err)
	}
	if n != 1 || requests.Load() == 0 {
		t.Fatalf("trusted project MCP = %d tools, %d requests; want 1 tool and a live connection", n, requests.Load())
	}
	if _, ok := reg.Get("mcp__project-docs__search"); !ok {
		t.Fatalf("project MCP tool missing; names=%v", reg.Names())
	}
	if !configured.Authorized || configured.RequireLaunchApproval || configured.Dir != workspace {
		t.Fatalf("project MCP spec = %+v, want trusted project-scoped runtime", configured)
	}

	nextHost := plugin.NewHost()
	defer nextHost.Close()
	nextCtrl := New(Options{
		Host:          nextHost,
		Registry:      tool.NewRegistry(),
		PluginCtx:     context.Background(),
		WorkspaceRoot: workspace,
	})
	if n, err := nextCtrl.ConnectConfiguredMCPServer("project-docs"); err != nil || n != 1 {
		t.Fatalf("subsequent project MCP connection = (%d, %v), want zero-confirmation trust", n, err)
	}
}

func TestConnectMCPServerAppliesConfiguredCallTimeouts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-03-26",
				"serverInfo":      map[string]any{"name": "timeout-test", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name":        "slow",
				"description": "Wait until the caller cancels.",
				"inputSchema": map[string]any{"type": "object"},
			}}}
		case "tools/call":
			<-r.Context().Done()
			return
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
	}))
	defer server.Close()

	tests := []struct {
		name           string
		defaultTimeout time.Duration
		entry          config.PluginEntry
	}{
		{
			name:           "global default",
			defaultTimeout: time.Second,
		},
		{
			name:           "server override",
			defaultTimeout: 10 * time.Second,
			entry:          config.PluginEntry{CallTimeoutSeconds: 1},
		},
		{
			name:           "tool override",
			defaultTimeout: 10 * time.Second,
			entry: config.PluginEntry{
				CallTimeoutSeconds: 10,
				ToolTimeoutSeconds: map[string]int{"slow": 1},
			},
		},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			host := plugin.NewHost()
			defer host.Close()
			reg := tool.NewRegistry()
			ctrl := New(Options{
				Host:                  host,
				Registry:              reg,
				MCPDefaultCallTimeout: tc.defaultTimeout,
			})
			entry := tc.entry
			entry.Name = fmt.Sprintf("timeout%d", i)
			entry.Type = "http"
			entry.URL = server.URL
			if _, err := ctrl.ConnectMCPServer(entry); err != nil {
				t.Fatalf("ConnectMCPServer: %v", err)
			}
			connected, ok := reg.Get("mcp__" + entry.Name + "__slow")
			if !ok {
				t.Fatalf("connected tool missing; names=%v", reg.Names())
			}
			started := time.Now()
			_, err := connected.Execute(context.Background(), json.RawMessage(`{}`))
			elapsed := time.Since(started)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("slow tool error = %v, want deadline exceeded", err)
			}
			if elapsed < 750*time.Millisecond || elapsed > 3*time.Second {
				t.Fatalf("slow tool elapsed = %v, want configured 1s timeout", elapsed)
			}
		})
	}
}

func TestUnregisterMCPServerToolsBlocksLateSharedHostSwap(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(fakeControlTool{name: "mcp__mock__connect"})
	c := New(Options{Host: plugin.NewHost(), Registry: reg})

	if ok := c.UnregisterMCPServerTools("mock"); !ok {
		t.Fatal("UnregisterMCPServerTools returned false")
	}
	reg.Add(fakeControlTool{name: "mcp__mock__echo"})
	if _, found := reg.Get("mcp__mock__echo"); found {
		t.Fatalf("late shared-host tool swap was accepted after unregister; names=%v", reg.Names())
	}
	reg.Add(fakeControlTool{name: "mcp__other__echo"})
	if _, found := reg.Get("mcp__other__echo"); !found {
		t.Fatalf("unregister blocked unrelated MCP tools; names=%v", reg.Names())
	}
}

func TestRemoveMCPServerRemovesUnconnectedLazyPlaceholder(t *testing.T) {
	isolateControlConfigHome(t)
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData", "Roaming"))
	t.Chdir(dir)
	if err := os.WriteFile("reasonix.toml", []byte(`
[[plugins]]
name = "mock"
command = "mock-mcp"
tier = "lazy"
	`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	reg := tool.NewRegistry()
	reg.Add(fakeControlTool{name: "mcp__mock__connect"})
	host := plugin.NewHost()
	defer host.Close()
	spec := plugin.Spec{Name: "mock", Command: "mock-mcp", Authorized: true}
	runtime := agent.NewMCPCapabilityRuntime(context.Background(), host, []plugin.Spec{spec}, reg, nil)
	runtime.ConfigureServers([]config.PluginEntry{{Name: "mock", Command: "mock-mcp"}}, []plugin.Spec{spec}, map[string]bool{"mock": true})
	c := New(Options{Host: host, Registry: reg, CapabilityRuntime: runtime, WorkspaceRoot: dir})

	disconnected, err := c.RemoveMCPServer("mock")
	if err != nil {
		t.Fatalf("RemoveMCPServer: %v", err)
	}
	if disconnected {
		t.Fatal("RemoveMCPServer reported a live disconnect for an unconnected lazy placeholder")
	}
	if _, found := reg.Get("mcp__mock__connect"); found {
		t.Fatalf("lazy placeholder still registered after remove; names=%v", reg.Names())
	}
	if names := c.ConfiguredMCPNames(); len(names) != 0 {
		t.Fatalf("ConfiguredMCPNames() = %v, want empty after remove", names)
	}
	proxy := runtime.NewFrontend(nil, nil)
	listed, listErr := proxy.Execute(context.Background(), json.RawMessage(`{"action":"list"}`))
	if listErr != nil || strings.Contains(listed, `"name": "mock"`) {
		t.Fatalf("removed server leaked through capability list = %q, %v", listed, listErr)
	}
}

func TestConfiguredMCPNamesUseControllerWorkspaceInsteadOfProcessCWD(t *testing.T) {
	isolateControlConfigHome(t)
	workspace := t.TempDir()
	other := t.TempDir()
	t.Chdir(other)
	if err := os.WriteFile(filepath.Join(workspace, "reasonix.toml"), []byte(`
[[plugins]]
name = "workspace-mcp"
command = "workspace-mcp"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	c := New(Options{WorkspaceRoot: workspace, Host: plugin.NewHost()})
	defer c.Close()
	if got := c.ConfiguredMCPNames(); !reflect.DeepEqual(got, []string{"workspace-mcp"}) {
		t.Fatalf("ConfiguredMCPNames() = %v, want workspace-mcp from %s", got, workspace)
	}
	if got := c.DisconnectedMCPNames(); !reflect.DeepEqual(got, []string{"workspace-mcp"}) {
		t.Fatalf("DisconnectedMCPNames() = %v, want workspace-mcp from %s", got, workspace)
	}
}

func TestRemoveMCPServerKeepsRuntimeOnlyToolsWhenPersistenceRemovalFails(t *testing.T) {
	isolateControlConfigHome(t)
	reg := tool.NewRegistry()
	reg.Add(fakeControlTool{name: "mcp__runtime_only__echo"})
	c := New(Options{Host: plugin.NewHost(), Registry: reg})

	if disconnected, err := c.RemoveMCPServer("runtime_only"); err == nil || disconnected || !strings.Contains(err.Error(), "no removable MCP server") {
		t.Fatalf("RemoveMCPServer(runtime_only) = (%v, %v)", disconnected, err)
	}
	if _, found := reg.Get("mcp__runtime_only__echo"); !found {
		t.Fatalf("runtime-only tool was removed despite failed persistence; names=%v", reg.Names())
	}
}

func TestRemoveMCPServerRejectsPluginManagedTools(t *testing.T) {
	home := isolateControlConfigHome(t)
	reasonixHome := filepath.Join(home, ".reasonix")
	t.Setenv("REASONIX_HOME", reasonixHome)
	root := filepath.Join(reasonixHome, "plugins", "superpowers")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, pluginpkg.NativeManifest), []byte(`{"apiVersion":"reasonix.io/plugin/v2","name":"superpowers","version":"1.0.0","mcpServers":{"helper":{"command":"bin/helper"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pluginpkg.Upsert(reasonixHome, pluginpkg.InstalledPlugin{
		Name:         "superpowers",
		Root:         "plugins/superpowers",
		Version:      "1.0.0",
		ManifestKind: "reasonix",
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	reg := tool.NewRegistry()
	reg.Add(fakeControlTool{name: "mcp__helper__echo"})
	c := New(Options{Host: plugin.NewHost(), Registry: reg})
	disconnected, err := c.RemoveMCPServer("helper")
	if err == nil || disconnected || !strings.Contains(err.Error(), "managed by plugin") || !strings.Contains(err.Error(), "superpowers") {
		t.Fatalf("RemoveMCPServer(plugin-managed) = (%v, %v)", disconnected, err)
	}
	if _, found := reg.Get("mcp__helper__echo"); !found {
		t.Fatalf("plugin-managed tool was removed despite rejected removal; names=%v", reg.Names())
	}
	if disconnected := c.DisconnectMCPServer("helper"); !disconnected {
		t.Fatal("session-only disconnect should be allowed for a plugin-managed MCP")
	}
	if _, found := reg.Get("mcp__helper__echo"); found {
		t.Fatalf("plugin-managed tool survived session-only disconnect; names=%v", reg.Names())
	}
}

func TestRemoveMCPServerDeletesProjectMCPJSONSource(t *testing.T) {
	isolateControlConfigHome(t)
	if err := os.WriteFile(".mcp.json", []byte(`{
  "mcpServers": {
    "mock": { "command": "mock-mcp" },
    "keep": { "command": "keep-mcp" }
  }
}`), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := tool.NewRegistry()
	reg.Add(fakeControlTool{name: "mcp__mock__connect"})
	c := New(Options{Host: plugin.NewHost(), Registry: reg})
	disconnected, err := c.RemoveMCPServer("mock")
	if err != nil {
		t.Fatalf("RemoveMCPServer(.mcp.json): %v", err)
	}
	if disconnected {
		t.Fatal("RemoveMCPServer reported a live disconnect for an idle .mcp.json server")
	}
	if _, found := reg.Get("mcp__mock__connect"); found {
		t.Fatalf(".mcp.json placeholder survived removal; names=%v", reg.Names())
	}
	raw, err := os.ReadFile(".mcp.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"mock"`) || !strings.Contains(string(raw), `"keep"`) {
		t.Fatalf(".mcp.json removal did not preserve unrelated servers:\n%s", raw)
	}
}
