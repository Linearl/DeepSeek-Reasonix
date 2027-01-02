package boot

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"

	// Blank import registers the provider kind the same way cmd/reasonix's main
	// does; importing builtin above registers the built-in tools.
	_ "reasonix/internal/provider/anthropic"
	_ "reasonix/internal/provider/openai"
)

func TestRememberPermissionRuleUsesWorkspaceRoot(t *testing.T) {
	home := robustTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))

	cwd := robustTempDir(t)
	workspace := robustTempDir(t)
	t.Chdir(cwd)
	writeFile(t, cwd, "reasonix.toml", `
[permissions]
allow = ["Bash(cwd*)"]
`)
	writeFile(t, workspace, "reasonix.toml", `
[permissions]
allow = ["Bash(workspace*)"]
`)

	const rule = "Bash(go test ./...)"
	rememberPermissionRule(workspace, rule)

	cwdCfg := config.LoadForEdit(filepath.Join(cwd, "reasonix.toml"))
	if hasPermissionRule(cwdCfg.Permissions.Allow, rule) {
		t.Fatalf("remembered rule was written to cwd config: %v", cwdCfg.Permissions.Allow)
	}
	workspaceCfg := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	if !hasPermissionRule(workspaceCfg.Permissions.Allow, rule) {
		t.Fatalf("remembered rule missing from workspace config: %v", workspaceCfg.Permissions.Allow)
	}
}

func TestRememberPermissionRulePreservesPermissionPolicyAndComments(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", `
[permissions]
# Keep this rationale with the policy.
mode = "deny"
allow = ["Bash(existing)"] # Keep this allow rationale.
ask = ["Edit(*.env)"]
deny = ["Bash(rm:*)"]
future_policy = "keep"

[desktop]
legacy_preference = "keep"
`)

	const rule = "Edit(src/app.go)"
	result := rememberPermissionRule(workspace, rule)
	if result.Err != nil || !result.Saved {
		t.Fatalf("remember result = %+v, want saved without error", result)
	}

	path := filepath.Join(workspace, "reasonix.toml")
	got := config.LoadForEdit(path)
	if got.Permissions.Mode != "deny" {
		t.Errorf("permissions.mode = %q, want deny", got.Permissions.Mode)
	}
	if !reflect.DeepEqual(got.Permissions.Ask, []string{"Edit(*.env)"}) {
		t.Errorf("permissions.ask = %v, want existing ask policy", got.Permissions.Ask)
	}
	if !reflect.DeepEqual(got.Permissions.Deny, []string{"Bash(rm:*)"}) {
		t.Errorf("permissions.deny = %v, want existing deny policy", got.Permissions.Deny)
	}
	if !hasPermissionRule(got.Permissions.Allow, "Bash(existing)") || !hasPermissionRule(got.Permissions.Allow, rule) {
		t.Errorf("permissions.allow = %v, want existing and remembered rules", got.Permissions.Allow)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, want := range []string{
		"# Keep this rationale with the policy.",
		"# Keep this allow rationale.",
		`future_policy = "keep"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("permissions content %q was not preserved:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "[desktop]\nlegacy_preference = \"keep\"") {
		t.Errorf("unrelated section was not preserved:\n%s", body)
	}
}

func TestRememberPermissionRuleIgnoresTOMLExampleInMultilineSystemPrompt(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", `[agent]
system_prompt = """
Example only:
[permissions]
allow = ["Bash(example)"]
"""

[permissions]
mode = "ask"
allow = ["Bash(existing)"]
deny = ["Bash(rm:*)"]
`)

	const rule = "Edit(src/app.go)"
	result := rememberPermissionRule(workspace, rule)
	if result.Err != nil || !result.Saved {
		t.Fatalf("remember result = %+v, want saved without error", result)
	}

	path := filepath.Join(workspace, "reasonix.toml")
	got, err := config.LoadForEditReadOnlyStrict(path)
	if err != nil {
		t.Fatalf("updated config does not parse: %v", err)
	}
	if !reflect.DeepEqual(got.Permissions.Allow, []string{"Bash(existing)", rule}) {
		t.Fatalf("permissions.allow = %v", got.Permissions.Allow)
	}
	if !strings.Contains(got.Agent.SystemPrompt, "[permissions]\nallow = [\"Bash(example)\"]") {
		t.Fatalf("system prompt example changed: %q", got.Agent.SystemPrompt)
	}
}

func TestRememberPermissionRuleRejectsMalformedConfigWithoutWriting(t *testing.T) {
	workspace := robustTempDir(t)
	path := filepath.Join(workspace, "reasonix.toml")
	original := []byte("[permissions]\nmode = \"deny\"\nallow = [\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}

	result := rememberPermissionRule(workspace, "Edit(src/app.go)")
	if result.Err == nil || result.Saved {
		t.Fatalf("remember result = %+v, want parse error without save", result)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("malformed config changed:\ngot:\n%s\nwant:\n%s", got, original)
	}
}

func TestRememberPermissionRuleSerializesConcurrentWriters(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", "[permissions]\nallow = []\n")

	const writers = 32
	start := make(chan struct{})
	results := make(chan control.RememberResult, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start
			results <- rememberPermissionRule(workspace, fmt.Sprintf("Edit(file-%02d)", n))
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	for result := range results {
		if result.Err != nil || !result.Saved {
			t.Errorf("remember result = %+v, want saved without error", result)
		}
	}

	got := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	for i := range writers {
		rule := fmt.Sprintf("Edit(file-%02d)", i)
		if !hasPermissionRule(got.Permissions.Allow, rule) {
			t.Errorf("permissions.allow missing %q: %v", rule, got.Permissions.Allow)
		}
	}
}

func TestRememberPermissionRuleSerializesCrossProcessWriters(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", "[permissions]\nallow = []\n")
	readyDir := robustTempDir(t)
	startPath := filepath.Join(readyDir, "start")

	const workers = 4
	const rulesPerWorker = 8
	commands := make([]*exec.Cmd, 0, workers)
	outputs := make([]bytes.Buffer, workers)
	for worker := range workers {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRememberPermissionRuleProcessHelper$")
		cmd.Stdout = &outputs[worker]
		cmd.Stderr = &outputs[worker]
		cmd.Env = append(os.Environ(),
			"REASONIX_PERMISSION_HELPER=1",
			"REASONIX_PERMISSION_WORKSPACE="+workspace,
			"REASONIX_PERMISSION_READY_DIR="+readyDir,
			"REASONIX_PERMISSION_START="+startPath,
			fmt.Sprintf("REASONIX_PERMISSION_WORKER=%d", worker),
			fmt.Sprintf("REASONIX_PERMISSION_RULES=%d", rulesPerWorker),
		)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		commands = append(commands, cmd)
	}
	t.Cleanup(func() {
		for _, cmd := range commands {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_, _ = cmd.Process.Wait()
			}
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for worker := 0; worker < workers; {
		if _, err := os.Stat(filepath.Join(readyDir, fmt.Sprintf("ready-%d", worker))); err == nil {
			worker++
			continue
		}
		if time.Now().After(deadline) {
			t.Fatal("permission helper processes did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(startPath, []byte("start"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("permission helper failed: %v\n%s", err, outputs[i].String())
		}
	}

	got := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	for worker := range workers {
		for n := range rulesPerWorker {
			rule := fmt.Sprintf("Edit(process-%d-file-%02d)", worker, n)
			if !hasPermissionRule(got.Permissions.Allow, rule) {
				t.Errorf("permissions.allow missing %q: %v", rule, got.Permissions.Allow)
			}
		}
	}
}

func TestRememberPermissionRuleCreatesWorkspaceConfigOverUserConfig(t *testing.T) {
	home := robustTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))

	workspace := robustTempDir(t)
	userConfig := config.UserConfigPath()
	writeFile(t, filepath.Dir(userConfig), filepath.Base(userConfig), `
[permissions]
allow = ["Bash(user)"]
`)

	const rule = "Edit(src/app.go)"
	res := rememberPermissionRule(workspace, rule)
	if !res.Saved || res.Path != filepath.Join(workspace, "reasonix.toml") {
		t.Fatalf("remember result = %+v, want saved to workspace config", res)
	}

	userCfg := config.LoadForEdit(userConfig)
	if hasPermissionRule(userCfg.Permissions.Allow, rule) {
		t.Fatalf("workspace rule was written to user config: %v", userCfg.Permissions.Allow)
	}
	workspaceCfg := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	if !hasPermissionRule(workspaceCfg.Permissions.Allow, rule) {
		t.Fatalf("workspace rule missing from project config: %v", workspaceCfg.Permissions.Allow)
	}
}

func TestRememberPermissionRuleEmptyRootUsesSourcePath(t *testing.T) {
	home := robustTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))

	cwd := robustTempDir(t)
	t.Chdir(cwd)
	userConfig := config.UserConfigPath()
	writeFile(t, filepath.Dir(userConfig), filepath.Base(userConfig), `
[permissions]
allow = ["Bash(user*)"]
`)

	const rule = "Bash(go env)"
	res := rememberPermissionRule("", rule)
	if !res.Saved || res.Path != userConfig {
		t.Fatalf("remember result = %+v, want saved to user source config", res)
	}

	userCfg := config.LoadForEdit(userConfig)
	if !hasPermissionRule(userCfg.Permissions.Allow, rule) {
		t.Fatalf("empty root should remember into SourcePath config: %v", userCfg.Permissions.Allow)
	}
	if _, err := os.Stat(filepath.Join(cwd, "reasonix.toml")); !os.IsNotExist(err) {
		t.Fatalf("empty root should not create cwd config when SourcePath exists, err=%v", err)
	}
}

func TestRememberPermissionRuleSkipsRuleCoveredByExistingAllow(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", `
[permissions]
allow = ["Bash(go test:*)"]
`)

	res := rememberPermissionRule(workspace, "Bash(go test ./...)")
	if res.Saved || res.CoveredBy != "Bash(go test:*)" {
		t.Fatalf("remember result = %+v, want already covered", res)
	}
	cfg := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	if len(cfg.Permissions.Allow) != 1 || cfg.Permissions.Allow[0] != "Bash(go test:*)" {
		t.Fatalf("allow rules = %v, want only existing prefix", cfg.Permissions.Allow)
	}
}

func TestRememberDynamicBashLiteralIsNotCoveredByBroadRule(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", `
[permissions]
allow = ["Bash(git*)"]
`)

	const literal = "Bash=git status $(touch /tmp/reasonix-dynamic-approval)"
	res := rememberPermissionRule(workspace, literal)
	if !res.Saved || res.CoveredBy != "" || res.Err != nil {
		t.Fatalf("remember dynamic literal = %+v, want newly saved rule", res)
	}
	cfg := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	if !hasPermissionRule(cfg.Permissions.Allow, "Bash(git*)") || !hasPermissionRule(cfg.Permissions.Allow, literal) {
		t.Fatalf("allow rules = %v, want broad rule and dynamic literal", cfg.Permissions.Allow)
	}

	res = rememberPermissionRule(workspace, literal)
	if res.Saved || res.CoveredBy != literal || res.Err != nil {
		t.Fatalf("remember duplicate dynamic literal = %+v, want exact deduplication", res)
	}
	cfg = config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	count := 0
	for _, rule := range cfg.Permissions.Allow {
		if rule == literal {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("dynamic literal count = %d in %v, want 1", count, cfg.Permissions.Allow)
	}
}

func TestRememberPermissionRulePrunesNarrowRulesWhenSavingBroaderRule(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", `
[permissions]
allow = ["Bash(go test ./...)", "Bash(go build ./...)"]
`)

	res := rememberPermissionRule(workspace, "Bash(go test:*)")
	if !res.Saved || res.CoveredBy != "" {
		t.Fatalf("remember result = %+v, want saved broader rule", res)
	}
	cfg := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	if hasPermissionRule(cfg.Permissions.Allow, "Bash(go test ./...)") {
		t.Fatalf("narrow go test rule should be pruned: %v", cfg.Permissions.Allow)
	}
	if !hasPermissionRule(cfg.Permissions.Allow, "Bash(go build ./...)") || !hasPermissionRule(cfg.Permissions.Allow, "Bash(go test:*)") {
		t.Fatalf("allow rules = %v, want unrelated exact plus prefix", cfg.Permissions.Allow)
	}
}

func TestRememberPlanModeReadOnlyCommandUsesWorkspaceRoot(t *testing.T) {
	home := robustTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))

	cwd := robustTempDir(t)
	workspace := robustTempDir(t)
	t.Chdir(cwd)
	writeFile(t, cwd, "reasonix.toml", `
[agent]
plan_mode_read_only_commands = ["cwd query"]
`)
	writeFile(t, workspace, "reasonix.toml", `
[agent]
plan_mode_read_only_commands = ["workspace query"]
`)

	res := rememberPlanModeReadOnlyCommand(workspace, "gh issue view")
	if !res.Saved || res.Path != filepath.Join(workspace, "reasonix.toml") {
		t.Fatalf("remember result = %+v, want saved to workspace config", res)
	}

	cwdCfg := config.LoadForEdit(filepath.Join(cwd, "reasonix.toml"))
	if hasPlanModeReadOnlyCommand(cwdCfg.Agent.PlanModeReadOnlyCommands, "gh issue view") {
		t.Fatalf("remembered command was written to cwd config: %v", cwdCfg.Agent.PlanModeReadOnlyCommands)
	}
	workspaceCfg := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	if !hasPlanModeReadOnlyCommand(workspaceCfg.Agent.PlanModeReadOnlyCommands, "gh issue view") {
		t.Fatalf("remembered command missing from workspace config: %v", workspaceCfg.Agent.PlanModeReadOnlyCommands)
	}
}

func TestRememberPlanModeReadOnlyCommandSkipsCoveredPrefix(t *testing.T) {
	workspace := robustTempDir(t)
	writeFile(t, workspace, "reasonix.toml", `
[agent]
plan_mode_read_only_commands = ["gh issue view"]
`)

	res := rememberPlanModeReadOnlyCommand(workspace, "gh issue view 5867")
	if res.Saved || res.CoveredBy != "gh issue view" {
		t.Fatalf("remember result = %+v, want already covered", res)
	}
	cfg := config.LoadForEdit(filepath.Join(workspace, "reasonix.toml"))
	if len(cfg.Agent.PlanModeReadOnlyCommands) != 1 || cfg.Agent.PlanModeReadOnlyCommands[0] != "gh issue view" {
		t.Fatalf("plan-mode read-only commands = %v, want only existing prefix", cfg.Agent.PlanModeReadOnlyCommands)
	}
}
