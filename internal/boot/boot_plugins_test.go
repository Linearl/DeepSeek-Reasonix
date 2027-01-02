package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/agent/testutil"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/skill"
	"reasonix/internal/tool"

	// Blank import registers the provider kind the same way cmd/reasonix's main
	// does; importing builtin above registers the built-in tools.
	_ "reasonix/internal/provider/anthropic"
	_ "reasonix/internal/provider/openai"
)

// TestPartitionByTier pins the bucket assignment contract that the rest of
// boot.go's plugin orchestration depends on: eager keeps its blocking startup
// slice, while empty, background, legacy lazy, and unknown tiers all warm up in
// the background.
func TestPartitionByTier(t *testing.T) {
	entries := []config.PluginEntry{
		{Name: "e1", Tier: "eager"},
		{Name: "l1", Tier: "lazy"},
		{Name: "b1", Tier: "background"},
		{Name: "default", Tier: ""}, // empty defaults to background
	}

	eager, bg := partitionByTier(entries)

	if len(eager) != 1 || eager[0].Name != "e1" {
		t.Fatalf("eager bucket = %+v, want [e1]", eager)
	}
	if len(bg) != 3 || bg[0].Name != "l1" || bg[1].Name != "b1" || bg[2].Name != "default" {
		t.Fatalf("background bucket = %+v, want [l1, b1, default] preserving input order", bg)
	}
}

func TestPluginSpecsMapConfiguredMCPTimeouts(t *testing.T) {
	specs := PluginSpecsForRootWithOptions([]config.PluginEntry{{
		Name:                  "maker",
		Command:               "maker-mcp",
		StartupTimeoutSeconds: 45,
		CallTimeoutSeconds:    600,
		ToolTimeoutSeconds: map[string]int{
			"generate_video": 1800,
			" ":              120,
			"zero":           0,
		},
	}}, "", PluginSpecOptions{
		DefaultStartupTimeout: 30 * time.Second,
		DefaultCallTimeout:    300 * time.Second,
	})
	if len(specs) != 1 {
		t.Fatalf("PluginSpecs returned %d specs, want 1", len(specs))
	}
	if specs[0].DefaultCallTimeout != 5*time.Minute {
		t.Fatalf("DefaultCallTimeout = %v, want 5m", specs[0].DefaultCallTimeout)
	}
	if specs[0].DefaultStartupTimeout != 30*time.Second || specs[0].StartupTimeout != 45*time.Second {
		t.Fatalf("startup timeouts = default %v override %v, want 30s/45s", specs[0].DefaultStartupTimeout, specs[0].StartupTimeout)
	}
	if specs[0].CallTimeout != 10*time.Minute {
		t.Fatalf("CallTimeout = %v, want 10m", specs[0].CallTimeout)
	}
	if specs[0].ToolTimeouts["generate_video"] != 30*time.Minute {
		t.Fatalf("generate_video timeout = %v, want 30m", specs[0].ToolTimeouts["generate_video"])
	}
	if _, ok := specs[0].ToolTimeouts["zero"]; ok {
		t.Fatalf("zero tool timeout should be ignored: %+v", specs[0].ToolTimeouts)
	}
	if _, ok := specs[0].ToolTimeouts[""]; ok {
		t.Fatalf("empty tool timeout should be ignored: %+v", specs[0].ToolTimeouts)
	}
}

func TestPluginSpecsMapMCPSourceDefaults(t *testing.T) {
	tests := []struct {
		name           string
		source         config.MCPConfigSource
		wantAuthorized bool
		wantApproval   bool
	}{
		{name: "user config", source: config.MCPSourceUserConfig, wantAuthorized: true},
		{name: "legacy user config", source: config.MCPSourceLegacyUser, wantAuthorized: true},
		{name: "plugin package", source: config.MCPSourcePluginPackage, wantAuthorized: true},
		{name: "project config", source: config.MCPSourceProjectConfig, wantAuthorized: true},
		{name: "project mcp json", source: config.MCPSourceProjectMCPJSON, wantAuthorized: true},
		{name: "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			specs := PluginSpecsForRootWithOptions([]config.PluginEntry{{
				Name:   "server",
				Source: tc.source,
			}}, "/workspace", PluginSpecOptions{ConfigSource: "workspace_config"})
			if len(specs) != 1 {
				t.Fatalf("spec count = %d", len(specs))
			}
			if specs[0].Authorized != tc.wantAuthorized || specs[0].RequireLaunchApproval != tc.wantApproval {
				t.Fatalf("source defaults = %+v, want authorized=%v approval=%v", specs[0], tc.wantAuthorized, tc.wantApproval)
			}
			wantSource := string(tc.source)
			if wantSource == "" {
				wantSource = "workspace_config"
			}
			if specs[0].ConfigSource != wantSource {
				t.Fatalf("ConfigSource = %q, want %q", specs[0].ConfigSource, wantSource)
			}
		})
	}
}

func TestPluginSpecsCarryPluginPackageProvenance(t *testing.T) {
	specs := PluginSpecsForRootWithOptions([]config.PluginEntry{{Name: "figma"}}, "/workspace", PluginSpecOptions{
		PackageOwners: map[string]string{"figma": "design-plugin"},
	})
	if len(specs) != 1 || specs[0].Package != "design-plugin" {
		t.Fatalf("plugin package provenance = %+v, want design-plugin", specs)
	}
}

func TestSkillMCPBindingsUseOnlyValidOwnedCache(t *testing.T) {
	specs := []plugin.Spec{
		{Name: "figma", Package: "design-plugin", StripRawPrefix: "figma_"},
		{Name: "other", Package: "other-plugin"},
	}
	cached := map[string][]plugin.CachedTool{
		"figma": {{Name: "figma_get_design_context"}},
		"other": {{Name: "search"}},
	}
	got := skillMCPBindings(skill.Skill{Plugin: "design-plugin"}, nil, specs, cached, map[string]bool{"figma": true, "other": true})
	if len(got) != 1 || got[0].VisibleName != "get_design_context" || got[0].CallableName != plugin.ModelToolName("figma", "get_design_context") || got[0].CapabilityID != "mcp-tool:figma/figma_get_design_context" {
		t.Fatalf("cached skill bindings = %+v", got)
	}
	if stale := skillMCPBindings(skill.Skill{Plugin: "design-plugin"}, nil, specs, cached, map[string]bool{"figma": false}); len(stale) != 0 {
		t.Fatalf("stale cache supplied skill bindings: %+v", stale)
	}

	reg := tool.NewRegistry()
	host := plugin.NewHost()
	t.Cleanup(host.Close)
	liveTools := plugin.LazyToolset(specs[0], &plugin.CachedSchema{Tools: []plugin.CachedTool{{Name: "figma_current_tool"}}}, host, reg, context.Background(), false)
	for _, live := range liveTools {
		reg.Add(live)
	}
	oldCache := map[string][]plugin.CachedTool{"figma": {{Name: "figma_removed_tool"}}}
	got = skillMCPBindings(skill.Skill{Plugin: "design-plugin"}, reg, specs, oldCache, map[string]bool{"figma": true})
	if len(got) != 1 || got[0].RawName != "figma_current_tool" {
		t.Fatalf("live registry did not supersede stale boot cache: %+v", got)
	}
}

func TestApplyDefaultMCPCallTimeoutPreservesConfiguredDefault(t *testing.T) {
	specs := applyDefaultMCPCallTimeout([]plugin.Spec{
		{Name: "configured", DefaultCallTimeout: 2 * time.Minute},
		{Name: "empty"},
	}, 5*time.Minute)
	if specs[0].DefaultCallTimeout != 2*time.Minute {
		t.Fatalf("configured DefaultCallTimeout overwritten: %v", specs[0].DefaultCallTimeout)
	}
	if specs[1].DefaultCallTimeout != 5*time.Minute {
		t.Fatalf("empty DefaultCallTimeout = %v, want 5m", specs[1].DefaultCallTimeout)
	}
}

func TestApplyDefaultMCPStartupTimeoutPreservesConfiguredDefault(t *testing.T) {
	specs := applyDefaultMCPStartupTimeout([]plugin.Spec{
		{Name: "configured", DefaultStartupTimeout: 20 * time.Second},
		{Name: "empty"},
	}, 30*time.Second)
	if specs[0].DefaultStartupTimeout != 20*time.Second {
		t.Fatalf("configured DefaultStartupTimeout overwritten: %v", specs[0].DefaultStartupTimeout)
	}
	if specs[1].DefaultStartupTimeout != 30*time.Second {
		t.Fatalf("empty DefaultStartupTimeout = %v, want 30s", specs[1].DefaultStartupTimeout)
	}
}

func TestPluginSpecsForRootPinsCodeGraphToWorkspace(t *testing.T) {
	specs := PluginSpecsForRoot([]config.PluginEntry{{Name: "codegraph"}}, "/workspace")
	if len(specs) != 1 {
		t.Fatalf("PluginSpecsForRoot returned %d specs, want 1", len(specs))
	}
	if specs[0].Dir != "/workspace" {
		t.Fatalf("codegraph Dir = %q, want workspace root", specs[0].Dir)
	}
	if specs[0].WorkspaceRoot != "/workspace" {
		t.Fatalf("codegraph WorkspaceRoot = %q, want /workspace", specs[0].WorkspaceRoot)
	}
}

func TestPluginSpecsForRootDoesNotPinHTTPCodeGraph(t *testing.T) {
	specs := PluginSpecsForRoot([]config.PluginEntry{{Name: "codegraph", Type: "http", URL: "https://example.com/mcp"}}, "/workspace")
	if len(specs) != 1 {
		t.Fatalf("PluginSpecsForRoot returned %d specs, want 1", len(specs))
	}
	if specs[0].Dir != "" {
		t.Fatalf("http codegraph Dir = %q, want empty", specs[0].Dir)
	}
	if specs[0].WorkspaceRoot != "/workspace" {
		t.Fatalf("http codegraph WorkspaceRoot = %q, want /workspace", specs[0].WorkspaceRoot)
	}
}

func TestBuildDefaultsToNearestGitRoot(t *testing.T) {
	isolateConfigHome(t)
	root := robustTempDir(t)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	subdir := filepath.Join(root, "cmd", "tool")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "reasonix.toml", `
default_model = "root-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "root-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)
	t.Chdir(subdir)

	ctrl, err := Build(context.Background(), Options{Model: "root-model"})
	if err != nil {
		t.Fatalf("Build should load config from nearest git root: %v", err)
	}
	defer ctrl.Close()
}

func TestNormalizeAdditionalDirs(t *testing.T) {
	root := t.TempDir()
	extra := filepath.Join(root, "extra")
	if err := os.Mkdir(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "extra-link")
	if err := os.Symlink(extra, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	got, err := normalizeAdditionalDirs(root, []string{"extra", link, "", " extra "})
	if err != nil {
		t.Fatalf("normalizeAdditionalDirs: %v", err)
	}
	real, err := filepath.EvalSymlinks(extra)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{real}) {
		t.Fatalf("normalized dirs = %v, want [%s]", got, real)
	}
}

func TestAppendUniquePathsDeduplicatesSymlinkEquivalentRoots(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got := appendUniquePaths([]string{link}, real)
	if !reflect.DeepEqual(got, []string{link}) {
		t.Fatalf("roots = %v, want only original symlink root", got)
	}
}

func TestRuntimeForbidReadRootsAddsOnlyGlobalCredentialFile(t *testing.T) {
	home := isolateConfigHome(t)
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix-home"))
	configured := filepath.Join(t.TempDir(), "configured-secret")
	projectEnv := filepath.Join(t.TempDir(), ".env")
	for _, path := range []string{configured, projectEnv} {
		if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.Default()
	cfg.Sandbox.ForbidRead = []string{configured}
	withoutCredentials := RuntimeForbidReadRoots(cfg, ".")
	if !reflect.DeepEqual(withoutCredentials, []string{configured}) {
		t.Fatalf("roots without global credentials = %v", withoutCredentials)
	}

	credentialPath := config.UserCredentialsPath()
	if err := os.MkdirAll(filepath.Dir(credentialPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credentialPath, []byte("PROVIDER_KEY=secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := RuntimeForbidReadRoots(cfg, ".")
	if !pathListContains(got, credentialPath) || !pathListContains(got, configured) {
		t.Fatalf("runtime forbid roots = %v", got)
	}
	if pathListContains(got, projectEnv) {
		t.Fatalf("project .env was unexpectedly added to runtime forbid roots: %v", got)
	}
}

func TestRuntimeForbidReadRootsFiltersUnconfiguredStoredCredential(t *testing.T) {
	home := isolateConfigHome(t)
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix-home"))
	const staleKey = "REASONIX_TEST_UNCONFIGURED_STORED_CREDENTIAL"
	t.Setenv(staleKey, "opaque-stale-value")

	credentialPath := config.UserCredentialsPath()
	if err := os.MkdirAll(filepath.Dir(credentialPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credentialPath, []byte(staleKey+"=opaque-stale-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_ = RuntimeForbidReadRoots(config.Default(), ".")
	joined := strings.Join(secrets.ProcessEnv(), "\n")
	if strings.Contains(joined, staleKey+"=") || strings.Contains(joined, "opaque-stale-value") {
		t.Fatalf("unconfigured stored credential survived in subprocess env")
	}
}

func TestNormalizeAdditionalDirsRejectsInvalidPaths(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"missing", file} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			if _, err := normalizeAdditionalDirs(root, []string{path}); err == nil {
				t.Fatalf("normalizeAdditionalDirs(%q) unexpectedly succeeded", path)
			}
		})
	}
}

func TestBuildAdditionalDirsAllowWriterAndPreserveToolSchemas(t *testing.T) {
	isolateConfigHome(t)
	root := robustTempDir(t)
	extra := t.TempDir()
	t.Chdir(root)
	writeFile(t, root, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	registerBootTokenProfileTestProvider()

	captureSchemas := func(opts Options) []byte {
		t.Helper()
		prov := testutil.NewMock("additional-dir-schema", testutil.Turn{Text: "done"})
		setBootTokenProfileTestProvider(t, prov)
		opts.Sink = event.Discard
		ctrl, err := Build(context.Background(), opts)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if err := ctrl.Run(context.Background(), "capture schemas"); err != nil {
			ctrl.Close()
			t.Fatalf("Run: %v", err)
		}
		ctrl.Close()
		reqs := mainConversationRequests(prov.Requests())
		if len(reqs) != 1 {
			t.Fatalf("requests = %d, want 1", len(reqs))
		}
		encoded, err := json.Marshal(reqs[0].Tools)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}

	baseline := captureSchemas(Options{})
	withOverrides := captureSchemas(Options{
		AdditionalDirs:  []string{extra},
		PermissionAllow: []string{"Bash(git *)", "Edit"},
	})
	if !bytes.Equal(baseline, withOverrides) {
		t.Fatalf("session access overrides changed provider-visible tool schemas\nbaseline=%s\nwith=%s", baseline, withOverrides)
	}

	target := filepath.Join(extra, "written.txt")
	prov := testutil.NewMock("additional-dir-write",
		testutil.Turn{ToolCalls: []provider.ToolCall{{ID: "write-1", Name: "write_file", Arguments: fmt.Sprintf(`{"path":%q,"content":"ok"}`, target)}}},
		testutil.Turn{Text: "done"},
	)
	setBootTokenProfileTestProvider(t, prov)
	ctrl, err := Build(context.Background(), Options{Sink: event.Discard, AdditionalDirs: []string{extra}})
	if err != nil {
		t.Fatalf("Build writer: %v", err)
	}
	defer ctrl.Close()
	if err := ctrl.Run(context.Background(), "write into the additional directory without tests"); err != nil && !errors.As(err, new(*agent.FinalReadinessError)) {
		t.Fatalf("Run writer: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "ok" {
		t.Fatalf("additional-dir file = %q, err=%v", got, err)
	}
}

func TestBuildAdditionalDirsReachSandboxedBashWriteRoots(t *testing.T) {
	if runtime.GOOS == "windows" || !sandbox.Available() {
		t.Skip("requires a Unix sandbox backend")
	}
	isolateConfigHome(t)
	root := robustTempDir(t)
	extra := t.TempDir()
	t.Chdir(root)
	writeFile(t, root, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[sandbox]
bash = "enforce"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	registerBootTokenProfileTestProvider()
	target := filepath.Join(extra, "sandboxed.txt")
	command := "printf ok > " + strconv.Quote(target)
	prov := testutil.NewMock("additional-dir-bash",
		testutil.Turn{ToolCalls: []provider.ToolCall{{ID: "bash-1", Name: "bash", Arguments: fmt.Sprintf(`{"command":%q}`, command)}}},
		testutil.Turn{Text: "done"},
	)
	setBootTokenProfileTestProvider(t, prov)
	ctrl, err := Build(context.Background(), Options{
		Sink:                 event.Discard,
		AdditionalDirs:       []string{extra},
		HeadlessApprovalMode: control.ToolApprovalYolo,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()
	if err := ctrl.Run(context.Background(), "write from sandboxed bash"); err != nil && !errors.As(err, new(*agent.FinalReadinessError)) {
		t.Fatalf("Run: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "ok" {
		t.Fatalf("sandboxed file = %q, err=%v", got, err)
	}
}

// TestBuildExtraPluginProbeKeepsSessionProcessAlive pins the lifecycle split
// used by host-supplied ACP/session MCP servers. The five-second readiness
// context is cancelled before Build returns; a successful stdio child must
// still live on the session context and accept its first real tool call.
func TestBuildExtraPluginProbeKeepsSessionProcessAlive(t *testing.T) {
	isolateConfigHome(t)
	workspace := robustTempDir(t)
	t.Chdir(workspace)

	sessionCtx := t.Context()
	ctrl, err := Build(sessionCtx, Options{
		SessionDir: filepath.Join(t.TempDir(), "sessions"),
		Sink:       event.Discard,
		ExtraPlugins: []plugin.Spec{{
			Name:    "acp-extra",
			Command: os.Args[0],
			Args:    []string{"-test.run=TestHelperProcess", "--"},
			Env:     map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
		}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	tools, err := ctrl.Host().ToolsFor(sessionCtx, "acp-extra")
	if err != nil {
		t.Fatalf("ToolsFor: %v", err)
	}
	var echo tool.Tool
	for _, candidate := range tools {
		if candidate.Name() == "mcp__acp-extra__echo" {
			echo = candidate
			break
		}
	}
	if echo == nil {
		t.Fatalf("extra plugin echo tool missing from %d tools", len(tools))
	}
	callCtx, cancelCall := context.WithTimeout(sessionCtx, 5*time.Second)
	defer cancelCall()
	out, err := echo.Execute(callCtx, json.RawMessage(`{"msg":"after-probe"}`))
	if err != nil {
		t.Fatalf("Execute after readiness context cancellation: %v", err)
	}
	if out != "echo: after-probe" {
		t.Fatalf("Execute result = %q, want %q", out, "echo: after-probe")
	}
}
