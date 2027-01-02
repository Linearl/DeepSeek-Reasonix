package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

// TestSaveToRoundTrips stages several mutations, persists atomically, and
// re-decodes the file to confirm the changes survived a write/read cycle.
func TestSaveToRoundTrips(t *testing.T) {
	c := Default()
	if err := c.SetDefaultModel("deepseek-pro"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPlannerModel("deepseek-pro"); err != nil {
		t.Fatal(err)
	}
	if err := c.UpsertProvider(ProviderEntry{Name: "local", Kind: "openai", BaseURL: "http://localhost:1234/v1", Model: "llama"}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPermissionMode("deny"); err != nil {
		t.Fatal(err)
	}
	if err := c.AddPermissionRule("allow", "Bash(go test:*)"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetNetwork(NetworkConfig{
		ProxyMode: "custom",
		Proxy: NetworkProxyConfig{
			Type:   "socks5",
			Server: "127.0.0.1",
			Port:   7890,
		},
	}); err != nil {
		t.Fatal(err)
	}
	autoStart := false
	if err := c.UpsertPlugin(PluginEntry{Name: "stripe", Type: "http", URL: "https://mcp.stripe.com", AutoStart: &autoStart}); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "nested", "reasonix.toml")
	if err := c.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	var got Config
	if _, err := toml.DecodeFile(path, &got); err != nil {
		t.Fatalf("saved file does not parse: %v", err)
	}
	if got.DefaultModel != "deepseek-pro" {
		t.Errorf("default_model = %q", got.DefaultModel)
	}
	if got.Agent.PlannerModel != "deepseek-pro" {
		t.Errorf("planner_model = %q", got.Agent.PlannerModel)
	}
	if _, ok := got.Provider("local"); !ok {
		t.Error("added provider 'local' missing after round-trip")
	}
	if got.Permissions.Mode != "deny" {
		t.Errorf("mode = %q", got.Permissions.Mode)
	}
	if len(got.Permissions.Allow) != 1 || got.Permissions.Allow[0] != "Bash(go test:*)" {
		t.Errorf("allow list = %v", got.Permissions.Allow)
	}
	if got.Network.ProxyMode != "custom" || got.Network.Proxy.Server != "127.0.0.1" || got.Network.Proxy.Port != 7890 {
		t.Errorf("network = %+v", got.Network)
	}
	if len(got.Plugins) != 1 || got.Plugins[0].Name != "stripe" {
		t.Errorf("plugins = %+v", got.Plugins)
	}
	if got.Plugins[0].AutoStart == nil || *got.Plugins[0].AutoStart {
		t.Errorf("auto_start should round-trip false, got %+v", got.Plugins[0].AutoStart)
	}
}

func TestRecoveryReviewerSettingsRoundTripThroughUserSave(t *testing.T) {
	isolateUserConfigHome(t)
	c := Default()
	c.Agent.RecoveryModel = "deepseek-pro"
	c.Agent.RecoveryTemperature = 0.25

	path := UserConfigPath()
	if err := c.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	got := LoadForEdit(path)
	if got.Agent.RecoveryModel != "deepseek-pro" || got.Agent.RecoveryTemperature != 0 {
		t.Fatalf("agent recovery settings not preserved: %+v", got.Agent)
	}
}

func TestRetiredAutoGuardKeysAreIgnoredAndRemovedOnSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reasonix.toml")
	if err := os.WriteFile(path, []byte("[desktop]\ndefault_auto_recovery_checkpoint = false\n\n[agent]\nauto_recovery_checkpoint = \"off\"\nrecovery_model = \"deepseek-pro\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := LoadForEdit(path)
	if c.Agent.RecoveryModel != "deepseek-pro" {
		t.Fatalf("unrelated recovery model was not loaded: %+v", c.Agent)
	}
	if err := c.SaveTo(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "default_auto_recovery_checkpoint") || strings.Contains(text, "auto_recovery_checkpoint") {
		t.Fatalf("retired Auto Guard keys survived save:\n%s", text)
	}
	if !strings.Contains(text, `recovery_model = "deepseek-pro"`) {
		t.Fatalf("save removed unrelated recovery model:\n%s", text)
	}
}

func TestSaveToScopesUserAndProjectFiles(t *testing.T) {
	home := isolateUserConfigHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	c := Default()
	c.Desktop.Theme = "dark"
	c.Desktop.ThemeStyle = "graphite"
	c.Desktop.CloseBehavior = "background"

	userPath := UserConfigPath()
	requireTestPathWithin(t, home, userPath)
	if err := c.SaveTo(userPath); err != nil {
		t.Fatalf("SaveTo user config: %v", err)
	}
	userBody, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatalf("read user config: %v", err)
	}
	if !strings.Contains(string(userBody), "[desktop]") {
		t.Fatalf("user config should include desktop preferences:\n%s", userBody)
	}
	if info, err := os.Stat(userPath); err != nil {
		t.Fatalf("stat user config: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("user config mode = %o, want 600", info.Mode().Perm())
	}

	projectPath := filepath.Join(t.TempDir(), "reasonix.toml")
	if err := c.SaveTo(projectPath); err != nil {
		t.Fatalf("SaveTo project config: %v", err)
	}
	projectBody, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read project config: %v", err)
	}
	if strings.Contains(string(projectBody), "[desktop]") ||
		strings.Contains(string(projectBody), "close_behavior") ||
		strings.Contains(string(projectBody), "default_tool_approval_mode") {
		t.Fatalf("project config should not include desktop preferences:\n%s", projectBody)
	}
	if info, err := os.Stat(projectPath); err != nil {
		t.Fatalf("stat project config: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("project config mode = %o, want 644", info.Mode().Perm())
	}
}

func TestLoadForRootKeepsOfficialProviderAliasesDistinct(t *testing.T) {
	isolateUserConfigHome(t)
	root := t.TempDir()
	userPath := UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte(`
config_version = 2
default_model = "deepseek/deepseek-v4-flash"

[desktop]
provider_access = ["deepseek"]

[[providers]]
name = "deepseek"
kind = "openai"
base_url = "https://api.deepseek.com"
models = ["deepseek-v4-flash", "deepseek-v4-pro"]
default = "deepseek-v4-flash"
api_key_env = "USER_DEEPSEEK_KEY"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte(`
[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "PROJECT_DEEPSEEK_KEY"
effort = "max"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadForRoot(root)
	if err != nil {
		t.Fatalf("LoadForRoot: %v", err)
	}
	userProvider, ok := cfg.Provider("deepseek")
	if !ok {
		t.Fatalf("user deepseek provider missing: %+v", cfg.Providers)
	}
	if userProvider.APIKeyEnv != "USER_DEEPSEEK_KEY" {
		t.Fatalf("deepseek provider = %+v, want user provider preserved", userProvider)
	}
	projectProvider, ok := cfg.Provider("deepseek-flash")
	if !ok {
		t.Fatalf("project deepseek-flash provider missing: %+v", cfg.Providers)
	}
	if projectProvider.APIKeyEnv != "PROJECT_DEEPSEEK_KEY" || projectProvider.Effort != "max" {
		t.Fatalf("deepseek-flash provider = %+v, want project provider preserved", projectProvider)
	}
}

func TestLoadForRootKeepsUserProviderOverSameNamedProjectProvider(t *testing.T) {
	isolateUserConfigHome(t)
	root := t.TempDir()
	userPath := UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte(`
[[providers]]
name = "shared"
kind = "openai"
base_url = "https://global.example/v1"
model = "global-model"
api_key_env = "GLOBAL_SHARED_KEY"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte(`
[[providers]]
name = "shared"
kind = "openai"
base_url = "https://project.example/v1"
model = "project-model"
api_key_env = "PROJECT_SHARED_KEY"

[[providers]]
name = "project-only"
kind = "openai"
base_url = "https://project.example/v1"
model = "project-only-model"
api_key_env = "PROJECT_ONLY_KEY"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadForRoot(root)
	if err != nil {
		t.Fatalf("LoadForRoot: %v", err)
	}
	shared, ok := cfg.Provider("shared")
	if !ok {
		t.Fatalf("shared provider missing: %+v", cfg.Providers)
	}
	if shared.BaseURL != "https://global.example/v1" || shared.APIKeyEnv != "GLOBAL_SHARED_KEY" || shared.Model != "global-model" {
		t.Fatalf("shared provider = %+v, want global provider to win over project provider", shared)
	}
	if _, ok := cfg.Provider("project-only"); !ok {
		t.Fatalf("project-only provider missing: %+v", cfg.Providers)
	}
}

func TestMigrateDeprecatedAgentStepLimitsForRootRunsOnce(t *testing.T) {
	isolateUserConfigHome(t)
	root := t.TempDir()
	userPath := UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte(`
[agent]
max_steps = 17
planner_max_steps = 9
temperature = 0.4

[bot]
max_steps = 21
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte(`
default_model = "deepseek-pro"

[agent]
max_steps = 3
planner_max_steps = 4
temperature = 0.8
`), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := MigrateLegacyAgentStepLimitsForRoot(root)
	if err != nil {
		t.Fatalf("MigrateLegacyAgentStepLimitsForRoot: %v", err)
	}
	if !changed {
		t.Fatal("first migration should remove deprecated step-limit keys")
	}

	cfg, err := LoadForRoot(root)
	if err != nil {
		t.Fatalf("LoadForRoot: %v", err)
	}
	if cfg.Agent.MaxSteps != 0 || cfg.Agent.PlannerMaxSteps != 0 {
		t.Fatalf("deprecated agent steps = max:%d planner:%d, want automatic 0/0", cfg.Agent.MaxSteps, cfg.Agent.PlannerMaxSteps)
	}
	if cfg.IgnoredLegacyAgentStepLimits() {
		t.Fatal("migrated config should no longer report legacy step limits")
	}
	if cfg.Agent.Temperature != 0.8 {
		t.Fatalf("agent temperature = %v, want project override to keep working for other agent settings", cfg.Agent.Temperature)
	}
	if cfg.DefaultModel != "deepseek-pro" {
		t.Fatalf("default_model = %q, want project config to keep overriding unrelated fields", cfg.DefaultModel)
	}
	if cfg.Bot.MaxSteps != 21 {
		t.Fatalf("bot.max_steps = %d, want independent bot limit preserved", cfg.Bot.MaxSteps)
	}
	for _, path := range []string{userPath, filepath.Join(root, "reasonix.toml")} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, changed := stripLegacyAgentStepLimitLines(string(raw)); changed {
			t.Fatalf("runtime migration left deprecated [agent] step limits in %s:\n%s", path, raw)
		}
	}
	userRaw, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(userRaw), "[bot]\nmax_steps = 21") {
		t.Fatalf("migration removed independent bot.max_steps:\n%s", userRaw)
	}

	again, err := MigrateLegacyAgentStepLimitsForRoot(root)
	if err != nil {
		t.Fatalf("second migration: %v", err)
	}
	if again {
		t.Fatal("migration notice should be one-shot after deprecated keys are removed")
	}
}

func TestMigrateLegacyRedactToolOutputForRoot(t *testing.T) {
	isolateUserConfigHome(t)
	root := t.TempDir()
	userPath := UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte(`[secrets]
redact_tool_output = true
filter_subprocess_env = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(root, "reasonix.toml")
	if err := os.WriteFile(projectPath, []byte(`[secrets]
redact_tool_output = false
protect_sensitive_files = true
`), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := MigrateLegacyRedactToolOutputForRoot(root)
	if err != nil {
		t.Fatalf("MigrateLegacyRedactToolOutputForRoot: %v", err)
	}
	if !changed {
		t.Fatal("first migration should remove deprecated redact_tool_output keys")
	}
	for _, path := range []string{userPath, projectPath} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "redact_tool_output") {
			t.Fatalf("deprecated redact_tool_output remains in %s:\n%s", path, raw)
		}
	}
	userRaw, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(userRaw), "filter_subprocess_env = true") {
		t.Fatalf("migration removed an active secrets setting:\n%s", userRaw)
	}
	projectRaw, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(projectRaw), "protect_sensitive_files = true") {
		t.Fatalf("migration removed an unrelated project setting:\n%s", projectRaw)
	}

	again, err := MigrateLegacyRedactToolOutputForRoot(root)
	if err != nil {
		t.Fatalf("second migration: %v", err)
	}
	if again {
		t.Fatal("migration should be a no-op after deprecated keys are removed")
	}
}

func TestMigrateLegacyMemoryCompilerForRoot(t *testing.T) {
	isolateUserConfigHome(t)
	root := t.TempDir()
	userPath := UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte(`[agent]
memory_compiler = { enabled = true, verbosity = "compact" }
temperature = 0.4
`), 0o644); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(root, "reasonix.toml")
	if err := os.WriteFile(projectPath, []byte(`[agent]
memory_compiler = { enabled = false }
reasoning_language = "zh"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := MigrateLegacyMemoryCompilerForRoot(root)
	if err != nil {
		t.Fatalf("MigrateLegacyMemoryCompilerForRoot: %v", err)
	}
	if !changed {
		t.Fatal("first migration should remove deprecated memory_compiler keys")
	}
	for _, path := range []string{userPath, projectPath} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "memory_compiler") {
			t.Fatalf("deprecated memory_compiler remains in %s:\n%s", path, raw)
		}
	}
	userRaw, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(userRaw), "temperature = 0.4") {
		t.Fatalf("migration removed an active agent setting:\n%s", userRaw)
	}
	projectRaw, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(projectRaw), `reasoning_language = "zh"`) {
		t.Fatalf("migration removed an unrelated project setting:\n%s", projectRaw)
	}

	again, err := MigrateLegacyMemoryCompilerForRoot(root)
	if err != nil {
		t.Fatalf("second migration: %v", err)
	}
	if again {
		t.Fatal("migration should be a no-op after deprecated keys are removed")
	}
}

func TestRetiredConfigMigrationRequiresConfigFileLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	const original = "[agent]\nmemory_compiler = \"compact\"\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := acquireConfigFileEditLockWithTimeout(path, time.Second)
	if err != nil {
		t.Fatalf("hold config file lock: %v", err)
	}
	defer release()

	previousTimeout := configEditLockTimeout
	configEditLockTimeout = 30 * time.Millisecond
	t.Cleanup(func() { configEditLockTimeout = previousTimeout })

	changed, err := migrateLegacyMemoryCompilerFile(path)
	if err == nil || changed {
		t.Fatalf("migration while file lock held = (%v, %v), want unchanged lock error", changed, err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != original {
		t.Fatalf("blocked migration changed config:\n%s", got)
	}
}

func TestLegacyMCPTierMigrationRequiresConfigFileLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	const original = "[[plugins]]\nname = \"playwright\"\ntier = \"lazy\"\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := acquireConfigFileEditLockWithTimeout(path, time.Second)
	if err != nil {
		t.Fatalf("hold config file lock: %v", err)
	}
	defer release()

	previousTimeout := configEditLockTimeout
	configEditLockTimeout = 30 * time.Millisecond
	t.Cleanup(func() { configEditLockTimeout = previousTimeout })

	err = migrateLegacyMCPTiersFile(path)
	if err == nil {
		t.Fatal("migration succeeded while another process-equivalent config transaction held the file lock")
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != original {
		t.Fatalf("blocked migration changed config:\n%s", got)
	}
}

// TestMigrateLegacyMemoryCompilerKeepsMultilineSystemPrompt reproduces the
// review finding: a multiline system_prompt quoting a `memory_compiler = ...`
// example line must survive the retired-key migration byte-for-byte.
func TestMigrateLegacyMemoryCompilerKeepsMultilineSystemPrompt(t *testing.T) {
	isolateUserConfigHome(t)
	root := t.TempDir()
	userPath := UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := `[agent]
system_prompt = """
You are Reasonix. Historical config example:
memory_compiler = { enabled = true, verbosity = "compact" }
Keep answers short.
"""
temperature = 0.2
`
	if err := os.WriteFile(userPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := MigrateLegacyMemoryCompilerForRoot(root)
	if err != nil {
		t.Fatalf("MigrateLegacyMemoryCompilerForRoot: %v", err)
	}
	if changed {
		t.Fatal("migration must not rewrite a config whose only memory_compiler text lives inside a multiline string")
	}
	raw, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("multiline system_prompt was modified:\n--- got ---\n%s\n--- want ---\n%s", raw, original)
	}
}

// TestStripTOMLKeyLinesPreservesMultilineStrings pins the shared stripper used
// by every retired-config-key migration: lines inside TOML multiline strings
// are never treated as section headers or key assignments, while real retired
// keys outside strings are still removed.
func TestStripTOMLKeyLinesPreservesMultilineStrings(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		section     string
		keys        []string
		wantChanged bool
		wantSame    bool   // raw must round-trip unchanged
		wantKept    string // substring that must survive
		wantGone    string // substring that must be removed
	}{
		{
			name:    "multiline basic string keeps quoted example",
			raw:     "[agent]\nsystem_prompt = \"\"\"\nmemory_compiler = { enabled = true }\n\"\"\"\n",
			section: "agent", keys: []string{"memory_compiler"},
			wantChanged: false, wantSame: true,
		},
		{
			name:    "multiline literal string keeps quoted example",
			raw:     "[agent]\nsystem_prompt = '''\nmemory_compiler = { enabled = true }\n'''\n",
			section: "agent", keys: []string{"memory_compiler"},
			wantChanged: false, wantSame: true,
		},
		{
			name:    "section header inside multiline string does not switch sections",
			raw:     "[agent]\nsystem_prompt = \"\"\"\n[secrets]\nredact_tool_output = true\n\"\"\"\n",
			section: "secrets", keys: []string{"redact_tool_output"},
			wantChanged: false, wantSame: true,
		},
		{
			name:    "real key next to a multiline string is still removed",
			raw:     "[agent]\nsystem_prompt = \"\"\"\nmemory_compiler = { enabled = true }\n\"\"\"\nmemory_compiler = { enabled = true, verbosity = \"compact\" }\n",
			section: "agent", keys: []string{"memory_compiler"},
			wantChanged: true,
			wantKept:    "system_prompt = \"\"\"\nmemory_compiler = { enabled = true }\n\"\"\"",
			wantGone:    "verbosity",
		},
		{
			name:    "single-line triple-quoted value does not open a multiline state",
			raw:     "[agent]\nsystem_prompt = \"\"\"one line\"\"\"\nmax_steps = 40\n",
			section: "agent", keys: []string{"max_steps", "planner_max_steps"},
			wantChanged: true,
			wantKept:    "system_prompt = \"\"\"one line\"\"\"",
			wantGone:    "max_steps",
		},
		{
			name:    "comment containing triple quotes does not open a multiline state",
			raw:     "[plugins]\n# docs say \"\"\" starts a multiline string\ntier = 2\n",
			section: "plugins", keys: []string{"tier"},
			wantChanged: true,
			wantKept:    "# docs say \"\"\" starts a multiline string",
			wantGone:    "tier = 2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := stripTOMLKeyLines(tc.raw, tc.section, tc.keys...)
			if changed != tc.wantChanged {
				t.Fatalf("changed = %v, want %v\n--- got ---\n%s", changed, tc.wantChanged, got)
			}
			if tc.wantSame && got != tc.raw {
				t.Fatalf("content was modified:\n--- got ---\n%s\n--- want ---\n%s", got, tc.raw)
			}
			if tc.wantKept != "" && !strings.Contains(got, tc.wantKept) {
				t.Fatalf("expected content was removed:\n--- got ---\n%s\n--- want kept ---\n%s", got, tc.wantKept)
			}
			if tc.wantGone != "" && strings.Contains(got, tc.wantGone) {
				t.Fatalf("retired key survived:\n--- got ---\n%s\n--- want gone ---\n%s", got, tc.wantGone)
			}
		})
	}
}

func TestLoadForRootReadOnlyIgnoresDeprecatedAgentStepLimitsWithoutRewriting(t *testing.T) {
	isolateUserConfigHome(t)
	root := t.TempDir()
	path := filepath.Join(root, "reasonix.toml")
	original := []byte(`
[agent]
max_steps = 3
planner_max_steps = 4
`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadForRootReadOnly(root)
	if err != nil {
		t.Fatalf("LoadForRootReadOnly: %v", err)
	}
	if cfg.Agent.MaxSteps != 0 || cfg.Agent.PlannerMaxSteps != 0 {
		t.Fatalf("deprecated steps = max:%d planner:%d, want automatic 0/0", cfg.Agent.MaxSteps, cfg.Agent.PlannerMaxSteps)
	}
	if !cfg.IgnoredLegacyAgentStepLimits() {
		t.Fatal("read-only load should report ignored deprecated step limits")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, original) {
		t.Fatalf("read-only load rewrote config:\n%s", raw)
	}
}
