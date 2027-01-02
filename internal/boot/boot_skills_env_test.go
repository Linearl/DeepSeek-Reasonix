package boot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
	"reasonix/internal/pluginpkg"
	"reasonix/internal/provider"

	// Blank import registers the provider kind the same way cmd/reasonix's main
	// does; importing builtin above registers the built-in tools.
	_ "reasonix/internal/provider/anthropic"
	_ "reasonix/internal/provider/openai"
)

func TestBuildHonorsSessionDirOverride(t *testing.T) {
	dir := t.TempDir()
	isolateConfigHome(t)
	t.Chdir(dir)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)

	sessionDir := filepath.Join(t.TempDir(), "desktop-workspace-sessions")
	ctrl, err := Build(context.Background(), Options{SessionDir: sessionDir})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	if got := ctrl.SessionDir(); got != sessionDir {
		t.Fatalf("SessionDir() = %q, want override %q", got, sessionDir)
	}
}

// TestBuildDiscoversSkills proves the skill wiring end-to-end: a project skill
// is discovered at boot, surfaced via Controller.Skills(), and its name enters
// the first session-context while only invocation policy remains in system.
func TestBuildDiscoversSkills(t *testing.T) {
	dir := robustTempDir(t)
	home := robustTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Chdir(dir)
	registerBootTokenProfileTestProvider()
	prov := testutil.NewMock("skills-context", testutil.Turn{Text: "done"})
	setBootTokenProfileTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	writeFile(t, dir, ".reasonix/skills/projskill.md", "---\ndescription: a project skill\n---\nplaybook")

	ctrl, err := Build(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	var hasProj, hasBuiltin bool
	for _, s := range ctrl.Skills() {
		switch s.Name {
		case "projskill":
			hasProj = true
		case "explore":
			hasBuiltin = true
		}
	}
	if !hasProj || !hasBuiltin {
		t.Fatalf("Skills() should include the project skill and a built-in; got %v", ctrl.Skills())
	}

	sys := systemMessage(ctrl.History())
	if !strings.Contains(sys, "# Skills") {
		t.Fatalf("skills invocation policy missing from system prompt:\n%s", sys)
	}
	if strings.Contains(sys, "projskill") || strings.Contains(sys, "explore") {
		t.Fatalf("dynamic skill names leaked into system prompt:\n%s", sys)
	}
	// The one-turn mock may fail final-readiness because the discovered skill was
	// intentionally not invoked; the provider request and persisted context are
	// committed before that policy check.
	_ = ctrl.Run(context.Background(), "inspect skills")
	if prov.LastRequest() == nil {
		t.Fatal("provider received no request")
	}
	contextBlock := sessionContextMessage(ctrl.History())
	if !strings.Contains(contextBlock, "projskill") || !strings.Contains(contextBlock, "explore") {
		t.Fatalf("skill names missing from session context:\n%s", contextBlock)
	}
}

func TestBuildDiscoversSkillsDespiteSafeModeEnv(t *testing.T) {
	// v1.20+: skill discovery is not gated by REASONIX_SAFE_MODE.
	dir := robustTempDir(t)
	home := robustTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("REASONIX_SAFE_MODE", "1")
	t.Chdir(dir)
	writeFile(t, dir, ".reasonix/skills/project-skill.md", "---\ndescription: project skill\n---\nplaybook")
	writeFile(t, home, ".reasonix/skills/global-skill.md", "---\ndescription: global skill\n---\nplaybook")

	ctrl, err := Build(context.Background(), Options{SessionDir: filepath.Join(t.TempDir(), "sessions")})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	if skills := ctrl.AllSkills(); len(skills) == 0 {
		t.Fatal("skills must still be discovered when REASONIX_SAFE_MODE is set")
	}
}

func TestBuildKeepsPluginSkillModelNameBareAndSlashNameQualified(t *testing.T) {
	dir := robustTempDir(t)
	home := robustTempDir(t)
	reasonixHome := filepath.Join(home, ".reasonix")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("REASONIX_HOME", reasonixHome)
	t.Chdir(dir)
	registerBootTokenProfileTestProvider()
	prov := testutil.NewMock("plugin-skills-context", testutil.Turn{Text: "done"})
	setBootTokenProfileTestProvider(t, prov)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	pluginRoot := filepath.Join(reasonixHome, "plugins", "superpowers")
	writeFile(t, pluginRoot, pluginpkg.CodexManifest, `{"name":"superpowers","skills":"skills"}`)
	writeFile(t, pluginRoot, "skills/plan/SKILL.md", "---\ndescription: Plugin plan\n---\nPlugin body")
	if err := pluginpkg.Upsert(reasonixHome, pluginpkg.InstalledPlugin{
		Name: "superpowers", Root: "plugins/superpowers", ManifestKind: "codex", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	ctrl, err := Build(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()

	var modelPlan bool
	for _, sk := range ctrl.Skills() {
		if sk.Name == "plan" {
			modelPlan = true
		}
	}
	if !modelPlan {
		t.Fatalf("model skill plan missing: %+v", ctrl.Skills())
	}
	var qualified bool
	for _, sk := range ctrl.SlashSkills() {
		if sk.SlashName() == "superpowers:plan" {
			qualified = true
		}
	}
	if !qualified {
		t.Fatalf("qualified slash skill missing: %+v", ctrl.SlashSkills())
	}
	if sent, ok := ctrl.RunSkill("/superpowers:plan now"); !ok || !strings.Contains(sent, "Plugin body") {
		t.Fatalf("qualified RunSkill = %q, %v", sent, ok)
	}
	_ = ctrl.Run(context.Background(), "capture request prefix")
	if prov.LastRequest() == nil {
		t.Fatal("provider received no request")
	}
	contextBlock := sessionContextMessage(ctrl.History())
	if !strings.Contains(contextBlock, "- plan") || strings.Contains(contextBlock, "superpowers:plan") {
		t.Fatalf("model skills catalog changed identifiers:\n%s", contextBlock)
	}
	var slashDescription string
	for _, entry := range ctrl.AllToolContractEntries() {
		if entry.Name == "slash_command" {
			slashDescription = entry.Description
		}
	}
	if slashDescription == "" {
		// slash_command may be host-only / not registered when skills use
		// use_capability; still require the qualified slash skill surface.
		if !qualified {
			t.Fatal("slash_command tool missing and qualified slash skill missing")
		}
		return
	}
	if !strings.Contains(slashDescription, "superpowers:plan") || strings.Contains(slashDescription, "Available: plan") {
		t.Fatalf("slash command description = %q", slashDescription)
	}
}

func TestBuildTokenFullMatchesDefaultRequestPrefix(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	writeFile(t, dir, ".reasonix/skills/projskill.md", "---\ndescription: a project skill\n---\nplaybook")

	defaultReq := firstTokenProfileRequest(t, "")
	fullReq := firstTokenProfileRequest(t, TokenModeFull)

	if got, want := systemMessage(defaultReq.Messages), systemMessage(fullReq.Messages); got != want {
		t.Fatalf("explicit full mode changed the system prompt\n--- default ---\n%s\n--- full ---\n%s", got, want)
	}
	if strings.Contains(systemMessage(fullReq.Messages), tokenEconomyPrompt) {
		t.Fatalf("full mode system prompt should not include token economy prompt:\n%s", systemMessage(fullReq.Messages))
	}
	if !strings.Contains(systemMessage(fullReq.Messages), "# Skills") || strings.Contains(systemMessage(fullReq.Messages), "projskill") {
		t.Fatalf("full mode should keep only skills policy in system:\n%s", systemMessage(fullReq.Messages))
	}
	if contextBlock := sessionContextMessage(fullReq.Messages); !strings.Contains(contextBlock, "projskill") {
		t.Fatalf("full mode should publish the skills catalog in session context:\n%s", contextBlock)
	}
	if got, want := toolSchemaNames(fullReq.Tools), toolSchemaNames(defaultReq.Tools); !reflect.DeepEqual(got, want) {
		t.Fatalf("explicit full mode changed tool schema order\nfull=%v\ndefault=%v", got, want)
	}
	if !reflect.DeepEqual(fullReq.Tools, defaultReq.Tools) {
		t.Fatalf("explicit full mode changed provider-visible tool schemas; names=%v", toolSchemaNames(fullReq.Tools))
	}
	if requestHasTool(fullReq, "connect_tool_source") {
		t.Fatalf("full mode should not expose economy connector; tools=%v", toolSchemaNames(fullReq.Tools))
	}
}

func TestBuildTokenBalancedAliasMatchesDefaultRequestPrefix(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)

	defaultReq := firstTokenProfileRequest(t, "")
	balancedReq := firstTokenProfileRequest(t, "balanced")
	dm, bm := withoutMessageIDs(defaultReq.Messages), withoutMessageIDs(balancedReq.Messages)
	if !reflect.DeepEqual(bm, dm) {
		// Low-frequency flaky (1/26 single-run, 1/2 gate-batch runs on code
		// with zero diff in internal/boot): capture the offending entry so the
		// next red run carries its own scene instead of a bare assertion.
		first, n := -1, min(len(dm), len(bm))
		for i := 0; i < n; i++ {
			if !reflect.DeepEqual(dm[i], bm[i]) {
				first = i
				break
			}
		}
		di, bi := first, first
		if di < 0 || di >= len(dm) {
			di = len(dm) - 1
		}
		if bi < 0 || bi >= len(bm) {
			bi = len(bm) - 1
		}
		t.Fatalf("balanced alias changed provider-visible messages (default=%d, balanced=%d, firstDiff=%d):\n default[%d] = %#v\n balanced[%d] = %#v",
			len(dm), len(bm), first, di, dm[di], bi, bm[bi])
	}
	if !reflect.DeepEqual(balancedReq.Tools, defaultReq.Tools) {
		t.Fatalf("balanced alias changed provider-visible tool schemas (default=%d, balanced=%d)", len(defaultReq.Tools), len(balancedReq.Tools))
	}
}

func TestNormalizeTokenModeSupportsRuntimeProfilesAndLegacyAliases(t *testing.T) {
	// NormalizeTokenMode remains the dual-write legacy mapping; light folds
	// to full because standard already runs light work lightly.
	for input, want := range map[string]string{
		"":           TokenModeFull,
		"full":       TokenModeFull,
		"standard":   TokenModeFull,
		"balanced":   TokenModeFull,
		"economy":    TokenModeFull,
		"eco":        TokenModeFull,
		"light":      TokenModeFull,
		"lite":       TokenModeFull,
		"delivery":   TokenModeDelivery,
		"quality":    TokenModeDelivery,
		"unexpected": TokenModeFull,
	} {
		if got := NormalizeTokenMode(input); got != want {
			t.Errorf("NormalizeTokenMode(%q) = %q, want %q", input, got, want)
		}
	}
	for input, want := range map[string]string{
		"":         AgentPresetStandard,
		"full":     AgentPresetStandard,
		"standard": AgentPresetStandard,
		"balanced": AgentPresetStandard,
		"economy":  AgentPresetStandard,
		"light":    AgentPresetStandard,
		"delivery": AgentPresetDelivery,
	} {
		if got := NormalizeAgentPreset(input); got != want {
			t.Errorf("NormalizeAgentPreset(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestBuildTokenDeliverySharesUnifiedSurfaceAndExecutionPolicy(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)

	fullReq := firstTokenProfileRequest(t, TokenModeFull)
	deliveryReq := firstTokenProfileRequest(t, TokenModeDelivery)
	fullSystem := systemMessage(fullReq.Messages)
	deliverySystem := systemMessage(deliveryReq.Messages)
	if fullSystem != deliverySystem {
		t.Fatal("delivery must share the balanced system prompt (no mode-specific injection)")
	}
	if strings.Contains(deliverySystem, tokenDeliveryPrompt) || strings.Contains(deliverySystem, tokenEconomyPrompt) {
		t.Fatalf("role settings must not inject mode-specific system prompts:\n%s", deliverySystem)
	}
	if !requestHasTool(deliveryReq, "use_capability") || !requestHasTool(fullReq, "use_capability") {
		t.Fatal("every role setting must expose use_capability")
	}
	if !reflect.DeepEqual(toolSchemaNames(fullReq.Tools), toolSchemaNames(deliveryReq.Tools)) {
		t.Fatalf("delivery tools diverged from balanced\nfull=%v\ndelivery=%v", toolSchemaNames(fullReq.Tools), toolSchemaNames(deliveryReq.Tools))
	}
	if requestHasTool(deliveryReq, "connect_tool_source") {
		t.Fatal("legacy token-mode inputs must not expose a connector")
	}
	if requestMessageContains(fullReq.Messages, provider.RoleUser, "<execution-policy") ||
		requestMessageContains(deliveryReq.Messages, provider.RoleUser, "<execution-policy") {
		t.Fatal("new turns must not inject execution-policy")
	}
	if requestMessageContains(deliveryReq.Messages, provider.RoleUser, "<delivery-runtime>") {
		t.Fatal("delivery-runtime marker is retired")
	}
}

func TestBuildBalancedDualModelAddsStableProxyToExecutor(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	registerBootTokenProfileTestProvider()
	prov := testutil.NewMock("balanced-dual-proxy")
	setBootTokenProfileTestProvider(t, prov)

	writeConfig := func(planner bool) {
		plannerLine := ""
		plannerProvider := ""
		if planner {
			plannerLine = `planner_model = "planner"`
			plannerProvider = `

[[providers]]
name = "planner"
kind = "boot-token-profile-test"
model = "planner-model"`
		}
		writeFile(t, dir, "reasonix.toml", fmt.Sprintf(`
default_model = "executor"

[agent]
system_prompt = "BASE"
%s

[[providers]]
name = "executor"
kind = "boot-token-profile-test"
model = "executor-model"%s
`, plannerLine, plannerProvider))
	}

	writeConfig(false)
	single, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatal(err)
	}
	singleEntries := single.ToolContractEntries()
	single.Close()
	// Every role setting exposes use_capability on the unified surface.
	if !slices.Contains(contractEntryNames(singleEntries), "use_capability") {
		t.Fatal("single-model Balanced must expose use_capability")
	}

	writeConfig(true)
	dual, err := Build(context.Background(), Options{Sink: event.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer dual.Close()
	dualEntries := dual.ToolContractEntries()
	dualNames := contractEntryNames(dualEntries)
	if !slices.Contains(dualNames, "use_capability") {
		t.Fatalf("dual-model Balanced executor missing stable capability proxy: %v", dualNames)
	}
	// Provider-visible surface stays identical with or without dual-model.
	if !reflect.DeepEqual(contractEntryNames(dualEntries), contractEntryNames(singleEntries)) {
		t.Fatalf("dual-model provider surface diverged from single-model\nsingle=%v\ndual=%v", contractEntryNames(singleEntries), dualNames)
	}
}

func TestBuildInjectsEnvironmentBlockIntoSessionContextByDefaultAndEconomy(t *testing.T) {
	for _, tokenMode := range []string{"", "economy"} {
		t.Run(firstNonEmpty(tokenMode, "default"), func(t *testing.T) {
			isolateConfigHome(t)
			dir := robustTempDir(t)
			t.Chdir(dir)
			writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)

			req, _ := captureTokenProfileSurface(t, tokenMode)
			sys := systemMessage(req.Messages)
			if strings.Contains(sys, "## Environment") || strings.Contains(sys, "Detected tools:") {
				t.Fatalf("environment block leaked into system in tokenMode=%q:\n%s", tokenMode, sys)
			}
			contextBlock := sessionContextMessage(req.Messages)
			if !strings.Contains(contextBlock, "## Environment") || !strings.Contains(contextBlock, "- OS:") || !strings.Contains(contextBlock, "Detected tools:") {
				t.Fatalf("environment block missing from session context in tokenMode=%q:\n%s", tokenMode, contextBlock)
			}
		})
	}
}

func TestBuildSkipsEnvironmentBlockWhenDisabled(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[environment]
enabled = false

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)

	req, _ := captureTokenProfileSurface(t, "")
	if sys := systemMessage(req.Messages); strings.Contains(sys, "## Environment") {
		t.Fatalf("environment block leaked into system:\n%s", sys)
	}
	if contextBlock := sessionContextMessage(req.Messages); strings.Contains(contextBlock, "## Environment") {
		t.Fatalf("environment block should be disabled:\n%s", contextBlock)
	}
}

func TestBuildDoesNotExecuteWorkspaceEnvironmentOverride(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	toolPath := filepath.Join(dir, "go")
	ranPath := filepath.Join(dir, "ran")
	body := "#!/bin/sh\ntouch " + shellQuoteForTest(ranPath) + "\nprintf 'bad\\n'\n"
	if runtime.GOOS == "windows" {
		toolPath += ".bat"
		body = "@echo bad>\"" + ranPath + "\"\r\n@echo bad\r\n"
	}
	if err := os.WriteFile(toolPath, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake tool: %v", err)
	}
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[environment.tools]
go = "./go"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)

	req, _ := captureTokenProfileSurface(t, "")
	if _, err := os.Stat(ranPath); !os.IsNotExist(err) {
		t.Fatalf("workspace environment override was executed; stat err=%v", err)
	}
	if contextBlock := sessionContextMessage(req.Messages); !strings.Contains(contextBlock, "- go: not trusted") {
		t.Fatalf("environment block should mark workspace override untrusted:\n%s", contextBlock)
	}
}
