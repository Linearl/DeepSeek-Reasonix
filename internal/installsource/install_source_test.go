package installsource

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/skill"
	"reasonix/internal/testenv"
	"reasonix/internal/tool"
)

func TestMain(m *testing.M) {
	testenv.RunWithIsolatedUserState(m)
}

func TestPluginGitCommandDisablesLineEndingConversion(t *testing.T) {
	cmd := pluginGitCommand(context.Background(), "clone", "https://example.test/repo.git")
	joined := strings.Join(cmd.Args, " ")
	if !strings.Contains(joined, "-c core.autocrlf=false clone") {
		t.Fatalf("plugin git command does not preserve approved source bytes: %v", cmd.Args)
	}
}

// shared helpers

// execInstall marshals args, calls Execute, and unmarshals the response.
// Failures in Execute bubble up as t.Fatal; the response is returned so the
// caller can assert on the JSON shape.
func execInstall(t *testing.T, tl tool.Tool, args map[string]any) response {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tl.Execute(context.Background(), raw)
	if err != nil {
		t.Fatalf("Execute error: %v\nout=%s", err, out)
	}
	var resp response
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("response JSON %q: %v", out, err)
	}
	return resp
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func registeredRoots(actions []action) []string {
	var roots []string
	for _, a := range actions {
		if a.Action == "register_skill_root" {
			roots = append(roots, a.Source)
		}
	}
	return roots
}

// stubConnector returns a ConnectMCP closure that records every entry and
// returns the configured tool count + Disconnect. disconnectCalls counts
// rollback invocations so tests can assert on ghost-install behavior.
type stubConnector struct {
	connected       []config.PluginEntry
	toolCount       int
	failOnName      string
	disconnectCalls *atomic.Int32
}

func (s *stubConnector) connector() MCPConnector {
	return func(e config.PluginEntry) (MCPConnectResult, error) {
		if e.Name == s.failOnName {
			return MCPConnectResult{}, errors.New("connect refused: " + e.Name)
		}
		s.connected = append(s.connected, e)
		return MCPConnectResult{
			ToolCount: s.toolCount,
			Disconnect: func() {
				if s.disconnectCalls != nil {
					s.disconnectCalls.Add(1)
				}
			},
		}, nil
	}
}

// apply: skill paths

func TestApplyLocalSkillRootRegistersPath(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "shared-skills")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "alpha.md"), "---\nname: alpha\ndescription: Alpha helper\n---\nDo alpha work.")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": root,
		"kind":   "skill",
		"apply":  true,
		"scope":  "project",
	})

	if !resp.OK || resp.Status != "done" {
		t.Fatalf("response = %+v", resp)
	}
	if len(resp.Actions) != 1 || resp.Actions[0].Action != "register_skill_root" {
		t.Fatalf("actions = %+v", resp.Actions)
	}
	if resp.PlanID == "" {
		t.Error("PlanID should be populated on apply")
	}
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if len(cfg.Skills.Paths) != 1 || cfg.Skills.Paths[0] != root {
		t.Fatalf("skills.paths = %v, want %q", cfg.Skills.Paths, root)
	}
	st := skill.New(skill.Options{HomeDir: home, ProjectRoot: project, CustomPaths: cfg.SkillCustomPaths(), DisableBuiltins: true})
	if _, ok := st.Read("alpha"); !ok {
		t.Fatal("alpha should be discoverable after registering the skill root")
	}
}

func TestApplyLocalCodexPluginPackage(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "superpowers")
	writeFile(t, filepath.Join(src, ".codex-plugin", "plugin.json"), `{
  "name": "superpowers",
  "version": "6.1.0",
  "description": "Planning workflows",
  "skills": "./skills/"
}`)
	writeFile(t, filepath.Join(src, "skills", "using-superpowers", "SKILL.md"), "---\nname: using-superpowers\ndescription: Use skills\n---\nUse skills.")
	writeFile(t, filepath.Join(src, "hooks", "session-start-codex"), "#!/usr/bin/env bash\necho ok\n")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	planned := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "plugin",
	})
	if planned.Kind != "plugin" || planned.Kinds.Plugin != 1 {
		t.Fatalf("planned = %+v, want one plugin action", planned)
	}
	if planned.Actions[0].Name != "superpowers" || planned.Actions[0].SkillCount != 1 || planned.Actions[0].HookCount != 1 {
		t.Fatalf("plugin action = %+v", planned.Actions[0])
	}

	done := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "plugin",
		"apply":  true,
	})
	if !done.OK || done.Status != "done" {
		t.Fatalf("apply response = %+v", done)
	}
	statePath := filepath.Join(home, ".reasonix", "plugin-packages.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("state file missing: %v", err)
	}
	if !strings.Contains(string(raw), `"name": "superpowers"`) || !strings.Contains(string(raw), `"manifestKind": "codex"`) {
		t.Fatalf("state file = %s", raw)
	}
	if _, err := os.Stat(filepath.Join(home, ".reasonix", "plugins", "superpowers", ".codex-plugin", "plugin.json")); err != nil {
		t.Fatalf("installed plugin missing: %v", err)
	}
}

func TestApplyLocalClaudePluginPackage(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "ui-ux-pro-max")
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{
  "name": "ui-ux-pro-max",
  "version": "2.6.2",
  "description": "UI/UX design intelligence",
  "skills": "./.claude/skills/"
}`)
	writeFile(t, filepath.Join(src, ".claude", "skills", "ui-ux-pro-max", "SKILL.md"), "---\nname: ui-ux-pro-max\ndescription: UI design helper\n---\nUse design rules.")
	writeFile(t, filepath.Join(src, "CLAUDE.md"), "Use the bundled UI workflow.")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	planned := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "plugin",
	})
	if planned.Kind != "plugin" || planned.Kinds.Plugin != 1 {
		t.Fatalf("planned = %+v, want one plugin action", planned)
	}
	if planned.Actions[0].Name != "ui-ux-pro-max" || planned.Actions[0].ManifestKind != "claude" || planned.Actions[0].SkillCount != 1 || planned.Actions[0].HookCount != 0 {
		t.Fatalf("plugin action = %+v", planned.Actions[0])
	}

	done := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "plugin",
		"apply":  true,
	})
	if !done.OK || done.Status != "done" {
		t.Fatalf("apply response = %+v", done)
	}
	statePath := filepath.Join(home, ".reasonix", "plugin-packages.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("state file missing: %v", err)
	}
	if !strings.Contains(string(raw), `"name": "ui-ux-pro-max"`) || !strings.Contains(string(raw), `"manifestKind": "claude"`) {
		t.Fatalf("state file = %s", raw)
	}
	if _, err := os.Stat(filepath.Join(home, ".reasonix", "plugins", "ui-ux-pro-max", ".claude-plugin", "plugin.json")); err != nil {
		t.Fatalf("installed plugin missing: %v", err)
	}
}

func TestApplyCopiedPluginPreservesExecutableHookCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable bits are not available on Windows")
	}
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "executable-plugin")
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name":"executable-plugin"}`)
	writeFile(t, filepath.Join(src, "hooks", "hooks.json"), `{
  "hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/bin/hook","args":["--hook"]}]}]}
}`)
	hookPath := filepath.Join(src, "bin", "hook")
	writeFile(t, hookPath, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(hookPath, 0o755); err != nil {
		t.Fatal(err)
	}

	resp := execInstall(t, NewTool(Options{ProjectRoot: project, HomeDir: home}), map[string]any{
		"source": src, "kind": "plugin", "apply": true,
	})
	if !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	installed := filepath.Join(home, ".reasonix", "plugins", "executable-plugin", "bin", "hook")
	info, err := os.Stat(installed)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed hook mode = %o, want executable", info.Mode().Perm())
	}
}

func TestPlanClaudeCompatibilityReportsAgentsHooksAndMCP(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "claude-compat")
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name":"claude-compat"}`)
	writeFile(t, filepath.Join(src, "agents", "reviewer.md"), "---\ndescription: Review work\ntools: [Read, Grep]\n---\nReview carefully.")
	writeFile(t, filepath.Join(src, "hooks", "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/bin/critter","args":["--hook"],"async":true}]}]}}`)
	writeFile(t, filepath.Join(src, ".mcp.json"), `{"mcpServers":{"法律检索":{"command":"uvx","args":["legal-search"]}}}`)

	planned := execInstall(t, NewTool(Options{ProjectRoot: project, HomeDir: home}), map[string]any{"source": src, "kind": "plugin"})
	if len(planned.Actions) != 1 {
		t.Fatalf("actions = %+v", planned.Actions)
	}
	a := planned.Actions[0]
	// A Stop hook is imported best-effort, but Reasonix's Stop hook is
	// observation-only and can't block the turn the way Claude's contract
	// does, so this must report "partial" rather than silently claiming full
	// compatibility for semantics it doesn't honor.
	if a.AgentCount != 1 || a.HookCount != 1 || a.ToolCount != 1 || a.Compatibility != "partial" {
		t.Fatalf("compatibility action = %+v", a)
	}
	if len(a.SkippedCapabilities) != 1 || a.SkippedCapabilities[0].Capability != "hooks" ||
		!strings.Contains(a.SkippedCapabilities[0].Reason, "cannot block the turn") {
		t.Fatalf("skipped capabilities = %+v, want a Stop-hook cannot-block warning", a.SkippedCapabilities)
	}
	if a.RiskLevel != RiskHigh {
		t.Fatalf("risk = %s, want high", a.RiskLevel)
	}
	if !slices.Contains(a.MappedCapabilities, "agents") || !slices.Contains(a.MappedCapabilities, "hooks") || !slices.Contains(a.MappedCapabilities, "mcp") {
		t.Fatalf("mapped capabilities = %v", a.MappedCapabilities)
	}
}

func TestPlanClaudePluginWithNoMappedCapabilitiesIsBlocked(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name":"empty-claude"}`)
	resp := execInstall(t, NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()}), map[string]any{"source": src, "kind": "plugin"})
	if resp.OK || resp.Status != "blocked" || !strings.Contains(resp.Error, "no compatible capabilities") {
		t.Fatalf("response = %+v", resp)
	}
}

func TestApplyLocalSkillFileCopiesToProject(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "beta.md")
	writeFile(t, src, "---\nname: beta\ndescription: Beta helper\n---\nDo beta work.")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "skill",
		"apply":  true,
		"scope":  "project",
	})

	if !resp.OK || resp.Actions[0].Action != "copy_skill" {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Actions[0].RiskLevel != RiskLow {
		t.Errorf("copy of a single file should be RiskLow, got %q", resp.Actions[0].RiskLevel)
	}
	target := filepath.Join(project, ".reasonix", "skills", "beta", "SKILL.md")
	if raw, err := os.ReadFile(target); err != nil || !strings.Contains(string(raw), "Beta helper") {
		t.Fatalf("copied skill = %q err=%v", raw, err)
	}
	if resp.Actions[0].CanonicalPath != target || !resp.Actions[0].Discoverable || !resp.Actions[0].Indexed {
		t.Fatalf("skill verification fields = %+v, want canonical/discoverable/indexed", resp.Actions[0])
	}
}

func TestApplyLocalSkillFileDoesNotShadowFlatCompatInstall(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	existing := filepath.Join(project, ".reasonix", "skills", "beta.md")
	writeFile(t, existing, "---\nname: beta\ndescription: Existing beta\n---\nold")
	src := filepath.Join(t.TempDir(), "beta.md")
	writeFile(t, src, "---\nname: beta\ndescription: New beta\n---\nnew")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "skill",
		"apply":  true,
		"scope":  "project",
	})

	if resp.OK {
		t.Fatalf("canonical install should not shadow existing flat skill, got %+v", resp)
	}
	if !strings.Contains(resp.Actions[0].Error, "already exists") {
		t.Fatalf("error = %q, want duplicate guard", resp.Actions[0].Error)
	}
}

func TestApplyLocalSKILLFileCopiesSiblingResources(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	srcDir := filepath.Join(t.TempDir(), "frontend-design")
	writeFile(t, filepath.Join(srcDir, "SKILL.md"), "---\nname: frontend-design\ndescription: Frontend helper\n---\nSee references/style.md")
	writeFile(t, filepath.Join(srcDir, "references", "style.md"), "# Style\n\nUse crisp layouts.")
	writeFile(t, filepath.Join(srcDir, "scripts", "lint.sh"), "#!/bin/sh\nexit 0\n")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": filepath.Join(srcDir, "SKILL.md"),
		"kind":   "skill",
		"apply":  true,
		"scope":  "project",
	})

	if !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Actions[0].RiskLevel != RiskMedium {
		t.Fatalf("directory package copy should be RiskMedium, got %q", resp.Actions[0].RiskLevel)
	}
	target := filepath.Join(project, ".reasonix", "skills", "frontend-design", "SKILL.md")
	if resp.Actions[0].CanonicalPath != target {
		t.Fatalf("canonicalPath = %q, want %q", resp.Actions[0].CanonicalPath, target)
	}
	if _, err := os.Stat(filepath.Join(project, ".reasonix", "skills", "frontend-design", "references", "style.md")); err != nil {
		t.Fatalf("reference file should be copied with SKILL.md source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, ".reasonix", "skills", "frontend-design", "scripts", "lint.sh")); err != nil {
		t.Fatalf("script file should be copied with SKILL.md source: %v", err)
	}
	st := skill.New(skill.Options{HomeDir: home, ProjectRoot: project, DisableBuiltins: true})
	sk, ok := st.Read("frontend-design")
	if !ok || !strings.Contains(sk.Body, "Use crisp layouts.") {
		t.Fatalf("installed skill should load copied reference, ok=%v body=%q", ok, sk.Body)
	}
}

func TestApplyLocalSkillLinkMode(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(project, "local-skills", "gamma.md")
	writeFile(t, src, "---\nname: gamma\ndescription: Gamma helper\n---\nDo gamma work.")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "skill",
		"apply":  true,
		"scope":  "project",
		"mode":   "link",
	})

	if !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	if resp.Actions[0].Action != "link_skill" {
		t.Fatalf("action = %q, want link_skill", resp.Actions[0].Action)
	}
	if resp.Actions[0].RiskLevel != RiskMedium && resp.Actions[0].RiskLevel != RiskHigh {
		t.Errorf("link mode should be at least RiskMedium, got %q", resp.Actions[0].RiskLevel)
	}
	target := filepath.Join(project, ".reasonix", "skills", "gamma", "SKILL.md")
	if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("target should be a symlink: lstat err=%v mode=%v", err, fi.Mode())
	}
}

func TestPlanNestedSkillRootRegistersContainingRoots(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "skill-pack")
	writeFile(t, filepath.Join(root, "top.md"), "---\nname: top\ndescription: Top helper\n---\nbody")
	writeFile(t, filepath.Join(root, "superpower", "tool-a", "SKILL.md"), "---\nname: tool-a\ndescription: Tool A\n---\nbody")
	writeFile(t, filepath.Join(root, "superpower", "tool-b", "SKILL.md"), "---\nname: tool-b\ndescription: Tool B\n---\nbody")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": root,
		"kind":   "skill",
		"apply":  true,
		"scope":  "project",
	})

	if !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	if len(resp.Actions) != 2 {
		t.Fatalf("actions = %+v, want root and nested containing-root registrations", resp.Actions)
	}
	registered := map[string][]string{}
	for _, a := range resp.Actions {
		registered[a.Source] = a.Skills
		if !a.Discoverable || !a.Indexed {
			t.Fatalf("registered action should be verified: %+v", a)
		}
	}
	if got := strings.Join(registered[root], ","); got != "top" {
		t.Fatalf("root skills = %q, want top", got)
	}
	if got := strings.Join(registered[filepath.Join(root, "superpower")], ","); got != "tool-a,tool-b" {
		t.Fatalf("nested skills = %q, want tool-a,tool-b", got)
	}
	st := skill.New(skill.Options{HomeDir: home, ProjectRoot: project, CustomPaths: registeredRoots(resp.Actions), DisableBuiltins: true})
	for _, name := range []string{"top", "tool-a", "tool-b"} {
		if _, ok := st.Read(name); !ok {
			t.Fatalf("%s should be discoverable after registering containing roots", name)
		}
	}
}

func TestPlanNestedSkillRootRespectsDepthLimit(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "deep-pack")
	writeFile(t, filepath.Join(root, "one", "two", "three", "deep", "SKILL.md"), "---\nname: deep\ndescription: Deep helper\n---\nbody")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	raw, _ := json.Marshal(map[string]any{
		"source": root,
		"kind":   "skill",
	})
	out, err := tl.Execute(context.Background(), raw)
	if err == nil {
		t.Fatalf("expected no manifest within depth limit, got %s", out)
	}
	if !errors.Is(err, ErrManifestMissing) {
		t.Fatalf("error = %v, want ErrManifestMissing", err)
	}
}

func TestApplyLinkSkillRejectsEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("absolute path semantics differ on Windows")
	}
	project := t.TempDir()
	home := t.TempDir()

	// Synthesize a candidate that points at /etc/passwd by calling the
	// private helper directly. The link check runs before any disk write.
	if isLinkTargetSafe("/etc/passwd", home, project) {
		t.Fatal("/etc/passwd should be considered unsafe")
	}
	if !isLinkTargetSafe("./local-skill.md", home, project) {
		t.Fatal("relative link target should be safe")
	}
	if !isLinkTargetSafe(filepath.Join(project, "skills/x.md"), home, project) {
		t.Fatal("link under project root should be safe")
	}

	src := filepath.Join(t.TempDir(), "escape.md")
	writeFile(t, src, "---\nname: escape\ndescription: Escape helper\n---\nbody")
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "skill",
		"apply":  true,
		"mode":   "link",
	})
	if resp.OK {
		t.Fatalf("unsafe link should fail, got %+v", resp)
	}
	if !strings.Contains(resp.Actions[0].Error, ErrUnsafeLinkTarget.Error()) {
		t.Errorf("error = %q, want ErrUnsafeLinkTarget", resp.Actions[0].Error)
	}
}

func TestParseSkillContentStrictAllowsMissingDescription(t *testing.T) {
	// strict=false lets us install a raw SKILL.md that lacks a description.
	// The model should still be told the description is empty so the
	// Skills index entry is honest.
	cand, err := parseSkillContent("---\nname: raw\n---\nBody without desc", "raw", "in-memory", false)
	if err != nil {
		t.Fatalf("strict=false should accept missing description: %v", err)
	}
	if cand.Description != "" {
		t.Errorf("description should be empty, got %q", cand.Description)
	}
	if cand.Name != "raw" {
		t.Errorf("name = %q, want raw", cand.Name)
	}

	if _, err := parseSkillContent("---\nname: strict\n---\nbody", "strict", "in-memory", true); err == nil {
		t.Fatal("strict=true should reject missing description")
	}
}

func TestParseSkillContentRejectsMalformedFrontmatter(t *testing.T) {
	_, err := parseSkillContent("---\nname: [broken\n---\nbody", "broken", "in-memory", true)
	if err == nil {
		t.Fatal("malformed frontmatter should fail")
	}
	if !strings.Contains(err.Error(), "invalid YAML") || !strings.Contains(strings.ToLower(err.Error()), "line") {
		t.Fatalf("error = %v, want invalid YAML with location", err)
	}
}

func TestApplyStrictFalseWarnsWhenDescriptionMissing(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "raw.md")
	writeFile(t, src, "---\nname: raw\n---\nBody without desc")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "skill",
		"apply":  true,
		"strict": false,
	})

	if !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	if !resp.Actions[0].Discoverable || !resp.Actions[0].Indexed {
		t.Fatalf("raw skill should still be discoverable/indexed with placeholder: %+v", resp.Actions[0])
	}
	found := false
	for _, warning := range append(resp.Warnings, resp.Actions[0].Warnings...) {
		if strings.Contains(warning, "no description") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("warnings = %v action warnings = %v, want missing description warning", resp.Warnings, resp.Actions[0].Warnings)
	}
}

// plan / apply: MCP paths

func TestLinkRiskIsMedium(t *testing.T) {
	if level, _ := skillActionRisk("link", skillCandidate{SourcePath: "x"}); level != RiskMedium {
		t.Errorf("link mode should be RiskMedium, got %q", level)
	}
	if level, _ := skillActionRisk("copy", skillCandidate{SourcePath: "x"}); level != RiskLow {
		t.Errorf("copy mode should be RiskLow, got %q", level)
	}
}

func TestEagerTierEscalatesRisk(t *testing.T) {
	level, _ := mcpActionRisk(config.PluginEntry{Name: "x", Tier: "eager", URL: "http://x"}, nil)
	if level != RiskHigh {
		t.Errorf("eager tier should escalate to RiskHigh, got %q", level)
	}
}

// helpers
