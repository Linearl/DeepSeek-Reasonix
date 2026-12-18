package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

import (
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/contracts"
	"reasonix/internal/control"
)

func TestChdirTo(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	if rc := chdirTo(""); rc != 0 {
		t.Fatalf(`chdirTo("") = %d, want 0`, rc)
	}
	if cwd, _ := os.Getwd(); cwd != orig {
		t.Fatalf(`chdirTo("") moved cwd to %q`, cwd)
	}

	tmp := t.TempDir()
	// Restore CWD before TempDir's RemoveAll runs (LIFO ordering): Windows can't
	// delete a directory that is still the process working directory.
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if rc := chdirTo(tmp); rc != 0 {
		t.Fatalf("chdirTo(tmp) = %d, want 0", rc)
	}
	got, _ := filepath.EvalSymlinks(mustGetwd(t))
	want, _ := filepath.EvalSymlinks(tmp)
	if got != want {
		t.Fatalf("cwd = %q, want %q", got, want)
	}

	if rc := chdirTo(filepath.Join(tmp, "does-not-exist")); rc != 2 {
		t.Fatalf("chdirTo(missing) = %d, want 2", rc)
	}
}

func TestModelForResumePathUsesStoredModelWhenAvailable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	session := agent.NewSession("sys")
	session.Add(contracts.Message{Role: contracts.RoleUser, Content: "hello"})
	if err := session.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := agent.SetBranchModelPreserveUpdated(path, "saved/model"); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DefaultModel: "default/model",
		Providers: []config.ProviderEntry{
			{Name: "default", Kind: "openai", BaseURL: "https://default.invalid/v1", Model: "model"},
			{Name: "saved", Kind: "openai", BaseURL: "https://saved.invalid/v1", Model: "model"},
		},
	}

	if got := modelForResumePath("", path, cfg); got != "saved/model" {
		t.Fatalf("modelForResumePath = %q, want saved/model", got)
	}
	if got := modelForResumePath("explicit/model", path, cfg); got != "explicit/model" {
		t.Fatalf("explicit model was overwritten: %q", got)
	}
	if got := modelForResumePath("", filepath.Join(dir, "missing.jsonl"), cfg); got != "" {
		t.Fatalf("missing session model = %q, want empty fallback", got)
	}
	cfg.Providers = cfg.Providers[:1]
	if got := modelForResumePath("", path, cfg); got != "" {
		t.Fatalf("unknown stored model = %q, want empty fallback", got)
	}
}

func TestLoadResumableSessionRejectsCleanupPending(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pending.jsonl")
	saveTestSession(t, path, "pending prompt")
	if err := agent.MarkCleanupPending(path, "delete"); err != nil {
		t.Fatal(err)
	}

	if _, err := loadResumableSession(path); err == nil || !strings.Contains(err.Error(), "pending cleanup") {
		t.Fatalf("loadResumableSession cleanup-pending error = %v, want pending cleanup", err)
	}
}

func TestRunResumeRejectsCleanupPending(t *testing.T) {
	isolateCLIConfigHome(t)

	path := filepath.Join(t.TempDir(), "pending-run.jsonl")
	saveTestSession(t, path, "pending prompt")
	if err := agent.MarkCleanupPending(path, "delete"); err != nil {
		t.Fatal(err)
	}

	errOut := captureStderr(t, func() {
		if rc := runAgent([]string{"--resume", path, "continue task"}, "dev"); rc != 1 {
			t.Fatalf("run --resume cleanup-pending rc = %d, want 1", rc)
		}
	})
	if !strings.Contains(errOut, "pending cleanup") {
		t.Fatalf("run --resume cleanup-pending stderr = %q, want pending cleanup", errOut)
	}
}

func TestServeResumeRejectsCleanupPending(t *testing.T) {
	isolateCLIConfigHome(t)

	path := filepath.Join(t.TempDir(), "pending-serve.jsonl")
	saveTestSession(t, path, "pending prompt")
	if err := agent.MarkCleanupPending(path, "delete"); err != nil {
		t.Fatal(err)
	}

	errOut := captureStderr(t, func() {
		if rc := runServe([]string{"--resume", path, "--addr", "127.0.0.1:0"}); rc != 1 {
			t.Fatalf("serve --resume cleanup-pending rc = %d, want 1", rc)
		}
	})
	if !strings.Contains(errOut, "pending cleanup") {
		t.Fatalf("serve --resume cleanup-pending stderr = %q, want pending cleanup", errOut)
	}
}

func TestServeRejectsUnknownAuthMode(t *testing.T) {
	isolateCLIConfigHome(t)

	errOut := captureStderr(t, func() {
		if rc := runServe([]string{"--auth", "tokne", "--addr", "127.0.0.1:0"}); rc != 1 {
			t.Fatalf("serve --auth tokne rc = %d, want 1", rc)
		}
	})
	if !strings.Contains(errOut, "auth mode must be none, token, or password") {
		t.Fatalf("serve --auth tokne stderr = %q, want auth mode validation", errOut)
	}
}

func TestServePasswordAuthRequiresPasswordMaterial(t *testing.T) {
	isolateCLIConfigHome(t)

	errOut := captureStderr(t, func() {
		if rc := runServe([]string{"--auth", "password", "--addr", "127.0.0.1:0"}); rc != 1 {
			t.Fatalf("serve --auth password without password rc = %d, want 1", rc)
		}
	})
	if !strings.Contains(errOut, "auth mode password requires --password or serve.password_hash") {
		t.Fatalf("serve --auth password stderr = %q, want password material validation", errOut)
	}
}

func TestReserveNativeScrollbackFrameWritesOnlyNewlines(t *testing.T) {
	var b bytes.Buffer
	reserveNativeScrollbackFrame(&b, 3)
	if got := b.String(); got != "\n\n\n" {
		t.Fatalf("reserveNativeScrollbackFrame wrote %q, want only three newlines", got)
	}

	reserveNativeScrollbackFrame(&b, 0)
	if got := b.String(); got != "\n\n\n" {
		t.Fatalf("reserveNativeScrollbackFrame(0) changed output to %q", got)
	}
}

func TestPrepareNativeScrollbackClearsBeforeFrame(t *testing.T) {
	var b bytes.Buffer
	prepareNativeScrollback(&b, 2)
	if got, want := b.String(), "\x1B[3J\x1B[2J\x1B[H\n\n"; got != want {
		t.Fatalf("prepareNativeScrollback wrote %q, want %q", got, want)
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return cwd
}

func isolateCLIConfigHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Keep tests on the default-path code path while preventing a caller's
	// higher-priority REASONIX_HOME from escaping this temporary home.
	t.Setenv("REASONIX_HOME", "")
	if err := os.Unsetenv("REASONIX_HOME"); err != nil {
		t.Fatalf("unset REASONIX_HOME: %v", err)
	}
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	t.Chdir(t.TempDir())
	return home
}

func TestIsolateCLIConfigHomeOverridesExistingReasonixHome(t *testing.T) {
	externalHome := t.TempDir()
	t.Setenv("REASONIX_HOME", externalHome)

	home := isolateCLIConfigHome(t)

	got := config.UserConfigPath()
	rel, err := filepath.Rel(home, got)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("UserConfigPath() = %q, outside isolated home %q", got, home)
	}
}

func TestMCPMigrationWaitsForCLIWorkspace(t *testing.T) {
	isolateCLIConfigHome(t)
	cwd := mustGetwd(t)
	if err := os.WriteFile(filepath.Join(cwd, "reasonix.toml"), []byte(`
[[plugins]]
name = "cwd-project"
command = "cwd-project-bin"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	migrateLegacyConfigForCLI()
	if cfg := config.LoadForEdit(config.UserConfigPath()); hasPluginNamed(cfg, "cwd-project") {
		t.Fatalf("early CLI legacy migration imported the cwd project plugin: %+v", cfg.Plugins)
	}

	migrateMCPConfigForCLIWorkspace()
	if cfg := config.LoadForEdit(config.UserConfigPath()); !hasPluginNamed(cfg, "cwd-project") {
		t.Fatalf("workspace-aware CLI migration did not import project plugin: %+v", cfg.Plugins)
	}
}

func hasPluginNamed(cfg *config.Config, name string) bool {
	if cfg == nil {
		return false
	}
	for _, plugin := range cfg.Plugins {
		if plugin.Name == name {
			return true
		}
	}
	return false
}

func TestMetadataCommandsDoNotProbeTerminalTheme(t *testing.T) {
	defer func(prev func() (terminalRGB, bool)) { terminalProbe = prev }(terminalProbe)
	terminalProbe = func() (terminalRGB, bool) {
		t.Fatal("metadata command should not query terminal background")
		return terminalRGB{}, false
	}

	out := captureStdout(t, func() {
		if rc := Run([]string{"version"}, "test-version"); rc != 0 {
			t.Fatalf("version rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "reasonix test-version") {
		t.Fatalf("version output = %q", out)
	}

	out = captureStdout(t, func() {
		if rc := Run([]string{"help"}, "test-version"); rc != 0 {
			t.Fatalf("help rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "Usage:") && !strings.Contains(out, "用法：") {
		t.Fatalf("help output missing usage:\n%s", out)
	}
	if !strings.Contains(out, "reasonix run [--model NAME] [--max-steps N] [-c|--continue] [--resume PATH] [--copy] [--output-format FORMAT] <task>") {
		t.Fatalf("help output missing run resume flags:\n%s", out)
	}
}

func TestRunDispatchesACPLongFlagAlias(t *testing.T) {
	out, errOut := captureCLIOutput(t, func() {
		if rc := Run([]string{"--acp", "-h"}, "test-version"); rc != 0 {
			t.Fatalf("Run --acp -h rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "Usage of acp:") {
		t.Fatalf("--acp should dispatch to the ACP command, got stdout:\n%s", out)
	}
	if errOut != "" {
		t.Fatalf("--acp help wrote stderr: %q", errOut)
	}
	if strings.Contains(out, "unknown command") {
		t.Fatalf("--acp should not be treated as an unknown command:\n%s", out)
	}
}

func TestRunDefaultsToInteractiveSession(t *testing.T) {
	isolateCLIConfigHome(t)

	prev := runInteractiveSession
	prevInteractive := cliIsInteractive
	t.Cleanup(func() {
		runInteractiveSession = prev
		cliIsInteractive = prevInteractive
	})
	cliIsInteractive = func() bool { return true }

	var gotArgs []string
	runInteractiveSession = func(args []string, _ string) int {
		gotArgs = append([]string(nil), args...)
		return 17
	}

	if rc := Run(nil, "test-version"); rc != 17 {
		t.Fatalf("Run(nil) rc = %d, want 17", rc)
	}
	if gotArgs != nil {
		t.Fatalf("interactive args = %#v, want nil", gotArgs)
	}
}

func TestRunDispatchesProfileFlagToInteractiveSession(t *testing.T) {
	isolateCLIConfigHome(t)

	prev := runInteractiveSession
	prevInteractive := cliIsInteractive
	t.Cleanup(func() {
		runInteractiveSession = prev
		cliIsInteractive = prevInteractive
	})
	cliIsInteractive = func() bool { return true }

	var gotArgs []string
	runInteractiveSession = func(args []string, _ string) int {
		gotArgs = append([]string(nil), args...)
		return 17
	}

	if rc := Run([]string{"--profile", "delivery"}, "test-version"); rc != 17 {
		t.Fatalf("Run --profile delivery rc = %d, want 17 (interactive session dispatch)", rc)
	}
	want := []string{"--profile", "delivery"}
	if !reflect.DeepEqual(gotArgs, want) {
		t.Fatalf("interactive args = %#v, want %#v", gotArgs, want)
	}
}

func TestRunNoArgsNonInteractivePrintsUsage(t *testing.T) {
	isolateCLIConfigHome(t)

	prev := runInteractiveSession
	prevInteractive := cliIsInteractive
	t.Cleanup(func() {
		runInteractiveSession = prev
		cliIsInteractive = prevInteractive
	})
	cliIsInteractive = func() bool { return false }
	runInteractiveSession = func(args []string, _ string) int {
		t.Fatalf("non-interactive no-arg Run should not start session with %#v", args)
		return 99
	}

	out := captureStdout(t, func() {
		if rc := Run(nil, "test-version"); rc != 0 {
			t.Fatalf("Run(nil) rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "reasonix —") || !strings.Contains(out, "reasonix run") {
		t.Fatalf("non-interactive no-arg Run should print usage, got:\n%s", out)
	}
}

func TestRunRoutesBareInteractiveFlagsToSession(t *testing.T) {
	isolateCLIConfigHome(t)

	prev := runInteractiveSession
	t.Cleanup(func() { runInteractiveSession = prev })

	for _, args := range [][]string{
		{"--continue"},
		{"--continue=true"},
		{"-c"},
		{"-c=true"},
		{"--resume=true"},
		{"-r=true"},
		{"--yolo=true"},
		{"--dangerously-skip-permissions=true"},
		{"--permission-mode=plan"},
		{"--effort=max"},
	} {
		var gotArgs []string
		runInteractiveSession = func(args []string, _ string) int {
			gotArgs = append([]string(nil), args...)
			return 23
		}

		if rc := Run(args, "test-version"); rc != 23 {
			t.Fatalf("Run(%#v) rc = %d, want 23", args, rc)
		}
		if !reflect.DeepEqual(gotArgs, args) {
			t.Fatalf("interactive args = %#v, want %#v", gotArgs, args)
		}
	}
}

func TestRunReportsFlagParseErrors(t *testing.T) {
	isolateCLIConfigHome(t)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "run unknown flag", args: []string{"run", "--unknown"}, want: "unknown flag: --unknown"},
		{name: "run invalid value", args: []string{"run", "--max-steps=invalid"}, want: "invalid argument \"invalid\" for \"--max-steps\" flag"},
		{name: "run missing value", args: []string{"run", "--model"}, want: "flag needs an argument: --model"},
		{name: "chat unknown flag", args: []string{"chat", "--unknown"}, want: "unknown flag: --unknown"},
		{name: "serve unknown flag", args: []string{"serve", "--unknown"}, want: "flag provided but not defined: -unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr := captureStderr(t, func() {
				if rc := Run(tt.args, "test-version"); rc != 2 {
					t.Fatalf("Run(%q) rc = %d, want 2", tt.args, rc)
				}
			})
			if !strings.Contains(stderr, tt.want) {
				t.Fatalf("Run(%q) stderr = %q, want %q", tt.args, stderr, tt.want)
			}
			if strings.Contains(stderr, "Usage of") {
				t.Fatalf("Run(%q) should print a concise error, got:\n%s", tt.args, stderr)
			}
		})
	}
}

func TestSubcommandHelpReturnsSuccess(t *testing.T) {
	isolateCLIConfigHome(t)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "run", args: []string{"run", "--help"}, want: "Usage of run:"},
		{name: "chat", args: []string{"chat", "--help"}, want: "Usage of reasonix:"},
		{name: "serve", args: []string{"serve", "--help"}, want: "Usage of serve:"},
		{name: "upgrade", args: []string{"upgrade", "--help"}, want: "Usage of upgrade:"},
		{name: "remote connect", args: []string{"remote", "connect", "--help"}, want: "Usage of remote connect:"},
		{name: "remote add before name", args: []string{"remote", "add", "--help"}, want: remoteAddUsage},
		{name: "remote add before target", args: []string{"remote", "add", "box", "--help"}, want: remoteAddUsage},
		{name: "remote serve before action", args: []string{"remote", "serve", "--help"}, want: remoteServeUsage},
		{name: "remote serve before name", args: []string{"remote", "serve", "start", "--help"}, want: remoteServeUsage},
		{name: "subagent create", args: []string{"subagent", "create", "--help"}, want: subagentUsageText},
		{name: "subagent edit", args: []string{"subagent", "edit", "--help"}, want: subagentUsageText},
		{name: "subagent delete", args: []string{"subagent", "delete", "--help"}, want: subagentUsageText},
		{name: "subagent try", args: []string{"subagent", "try", "--help"}, want: subagentUsageText},
		{name: "subagent run", args: []string{"subagent", "run", "--help"}, want: subagentUsageText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr := captureCLIOutput(t, func() {
				if rc := Run(tt.args, "test-version"); rc != 0 {
					t.Fatalf("Run(%q) rc = %d, want 0", tt.args, rc)
				}
			})
			if !strings.Contains(stdout, tt.want) {
				t.Fatalf("Run(%q) help missing %q:\n%s", tt.args, tt.want, stdout)
			}
			if stderr != "" {
				t.Fatalf("Run(%q) help wrote stderr: %q", tt.args, stderr)
			}
			if strings.Contains(stdout, "help requested") {
				t.Fatalf("Run(%q) reported help as an error:\n%s", tt.args, stdout)
			}
		})
	}
}

func TestRunPrintAliasDispatchesRunFlags(t *testing.T) {
	isolateCLIConfigHome(t)
	out, errOut := captureCLIOutput(t, func() {
		if rc := Run([]string{"-p", "-h"}, "test-version"); rc != 0 {
			t.Fatalf("Run(-p -h) rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "Usage of run:") {
		t.Fatalf("-p should dispatch to one-shot run flags, got:\n%s", out)
	}
	if errOut != "" {
		t.Fatalf("-p help wrote stderr: %q", errOut)
	}
}

// TestRunPrintFlagAfterLeadingFlagsDispatchesRun covers `reasonix --model X -p`:
// a print flag trailing other top-level flags must still route to `run --print`,
// not into the interactive session parser (which has no -p and returns 2).
func TestRunPrintFlagAfterLeadingFlagsDispatchesRun(t *testing.T) {
	isolateCLIConfigHome(t)
	prev := runInteractiveSession
	t.Cleanup(func() { runInteractiveSession = prev })
	runInteractiveSession = func([]string, string) int {
		t.Fatal("print flag after leading flags must not route to the interactive session")
		return 0
	}
	out, errOut := captureCLIOutput(t, func() {
		if rc := Run([]string{"--model", "x", "-p", "-h"}, "test-version"); rc != 0 {
			t.Fatalf("Run(--model x -p -h) rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "Usage of run:") {
		t.Fatalf("--model x -p should dispatch to one-shot run flags, got:\n%s", out)
	}
	if errOut != "" {
		t.Fatalf("--model x -p help wrote stderr: %q", errOut)
	}
}

func TestParsePermissionModeClaudeAliases(t *testing.T) {
	tests := map[string]cliPermissionMode{
		"ask":               {approval: control.ToolApprovalAsk},
		"manual":            {approval: control.ToolApprovalAsk},
		"acceptEdits":       {approval: control.ToolApprovalAsk, allow: []string{"write_file", "edit_file", "multi_edit", "move_file", "notebook_edit", "delete_range", "delete_symbol"}},
		"dontAsk":           {approval: control.ToolApprovalDontAsk},
		"plan":              {approval: control.ToolApprovalAsk, plan: true},
		"bypassPermissions": {approval: control.ToolApprovalYolo},
	}
	for input, want := range tests {
		got, err := parsePermissionMode(input)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("parsePermissionMode(%q) = (%+v, %v), want %+v", input, got, err, want)
		}
	}
}

func TestResolveRunPermissionModeRequiresExplicitAuto(t *testing.T) {
	if got, err := resolveRunPermissionMode("ask", false, false); err != nil || got != "ask" {
		t.Fatalf("default run permission mode = (%q, %v), want ask", got, err)
	}
	if got, err := resolveRunPermissionMode("ask", true, false); err != nil || got != "auto" {
		t.Fatalf("-y run permission mode = (%q, %v), want auto", got, err)
	}
	if got, err := resolveRunPermissionMode("dontAsk", true, true); err == nil || got != "" {
		t.Fatalf("combined permission flags = (%q, %v), want conflict", got, err)
	}
}

func TestRunKeepsChatAndCodeCompatibilityAliases(t *testing.T) {
	isolateCLIConfigHome(t)

	prev := runInteractiveSession
	t.Cleanup(func() { runInteractiveSession = prev })

	var calls [][]string
	runInteractiveSession = func(args []string, _ string) int {
		calls = append(calls, append([]string(nil), args...))
		return 0
	}

	if rc := Run([]string{"chat", "--resume"}, "test-version"); rc != 0 {
		t.Fatalf("Run(chat --resume) rc = %d, want 0", rc)
	}
	if rc := Run([]string{"code", "--continue"}, "test-version"); rc != 0 {
		t.Fatalf("Run(code --continue) rc = %d, want 0", rc)
	}

	want := [][]string{{"--resume"}, {"--continue"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("interactive calls = %#v, want %#v", calls, want)
	}
}

func TestRunMigratesLegacyConfigBeforeConfigOnlyCommands(t *testing.T) {
	isolateCLIConfigHome(t)
	legacyPath := filepath.Join(filepath.Dir(config.UserConfigPath()), "reasonix.toml")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(`
default_model = "deepseek-flash"

[[plugins]]
name = "legacy-cli"
command = "legacy-bin"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if rc := Run([]string{"mcp", "list"}, "test-version"); rc != 0 {
			t.Fatalf("mcp list rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "legacy-cli") {
		t.Fatalf("mcp list should include migrated legacy config:\n%s", out)
	}

	body, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read migrated user config: %v", err)
	}
	for _, want := range []string{`config_version = 9`, `[desktop]`, `name    = "legacy-cli"`} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("migrated config missing %q:\n%s", want, body)
		}
	}
}

func TestRunAppliesUserConfigUpgradesOnStartup(t *testing.T) {
	isolateCLIConfigHome(t)
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("config_version = 2\ndefault_model = \"deepseek-flash\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	captureStdout(t, func() {
		if rc := Run([]string{"mcp", "list"}, "test-version"); rc != 0 {
			t.Fatalf("mcp list rc = %d, want 0", rc)
		}
	})

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read upgraded user config: %v", err)
	}
	if !strings.Contains(string(body), "config_version = 9") {
		t.Fatalf("CLI startup should apply user config upgrades:\n%s", body)
	}
}

func TestRunMetadataCommandsDoNotMigrateLegacyConfig(t *testing.T) {
	isolateCLIConfigHome(t)
	legacyPath := filepath.Join(filepath.Dir(config.UserConfigPath()), "reasonix.toml")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(`default_model = "deepseek-flash"`), 0o644); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if rc := Run([]string{"version"}, "test-version"); rc != 0 {
			t.Fatalf("version rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "reasonix test-version") {
		t.Fatalf("version output = %q", out)
	}
	if _, err := os.Stat(config.UserConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("version should not migrate legacy config, stat err=%v", err)
	}
}

func TestParseRuntimeProfile(t *testing.T) {
	for input, want := range map[string]string{
		"": "standard", "balanced": "standard", "standard": "standard", "full": "standard",
		"economy": "standard", "light": "standard", "lite": "standard", "eco": "standard",
		"delivery": "delivery", "deliver": "delivery", "quality": "delivery",
	} {
		got, err := parseRuntimeProfile(input)
		if err != nil || got != want {
			t.Errorf("parseRuntimeProfile(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	if _, err := parseRuntimeProfile("fast"); err == nil {
		t.Fatal("unknown profile should fail")
	}
}
