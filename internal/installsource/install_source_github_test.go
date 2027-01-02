package installsource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/pluginpkg"
)

// TestGitHubPluginPlanMatchesApply pins the approval contract: the plan the
// user approves must describe exactly the capability set apply installs. Both
// phases resolve the source through pluginSource, so convention-discovered
// capabilities (skills/, commands/ — including nested namespaces) appear in
// the plan, not only after installation.
func TestGitHubPluginPlanMatchesApply(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name": "pwf", "version": "1.0.0"}`)
	writeFile(t, filepath.Join(src, "skills", "planner", "SKILL.md"), "---\ndescription: planner\n---\nbody")
	writeFile(t, filepath.Join(src, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan: $ARGUMENTS")
	writeFile(t, filepath.Join(src, "commands", "git", "commit.md"), "---\ndescription: commit\n---\nCommit")

	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return src, "cafe0001", func() {}, nil
	}

	plan := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/pwf",
		"kind":   "plugin",
	})
	if !plan.OK || plan.Status != "planned" || len(plan.Actions) != 1 {
		t.Fatalf("plan response = %+v", plan)
	}
	planned := plan.Actions[0]
	if planned.SkillCount != 1 || planned.CommandCount != 2 {
		t.Fatalf("planned counts = %d skills / %d commands, want 1/2 (plan must see convention dirs)", planned.SkillCount, planned.CommandCount)
	}

	applied := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/pwf",
		"kind":   "plugin",
		"apply":  true,
	})
	if !applied.OK || applied.Status != "done" || len(applied.Actions) != 1 {
		t.Fatalf("apply response = %+v", applied)
	}
	got := applied.Actions[0]
	if got.SkillCount != planned.SkillCount || got.CommandCount != planned.CommandCount ||
		got.HookCount != planned.HookCount || got.ToolCount != planned.ToolCount {
		t.Fatalf("apply counts (%d/%d/%d/%d) diverge from approved plan (%d/%d/%d/%d)",
			got.SkillCount, got.CommandCount, got.HookCount, got.ToolCount,
			planned.SkillCount, planned.CommandCount, planned.HookCount, planned.ToolCount)
	}
}

// TestGitHubClaudeMarketplacePlansAndAppliesRelativePlugins pins the desktop
// workflow reported by users: entering a GitHub marketplace root should plan
// each relative-path plugin, then install all approved entries from one clone.
func TestGitHubClaudeMarketplacePlansAndAppliesRelativePlugins(t *testing.T) {
	marketplaceRoot := t.TempDir()
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name": "legal-tools",
  "owner": {"name": "Legal Team"},
  "plugins": [
    {"name": "beta-legal", "source": "./plugins/beta"},
    {"name": "alpha-legal", "source": "./plugins/alpha"}
  ]
}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha-legal","version":"1.0.0"}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "alpha", "skills", "alpha", "SKILL.md"), "---\ndescription: alpha\n---\nAlpha")
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "beta", ".claude-plugin", "plugin.json"), `{"name":"beta-legal","version":"2.0.0"}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "beta", "commands", "review.md"), "---\ndescription: review\n---\nReview")

	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	tool := tl.(*installSourceTool)
	cloneCalls := 0
	cleanupCalls := 0
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		cloneCalls++
		if source != "https://github.com/acme/legal-tools" {
			t.Fatalf("unexpected extra clone for %q", source)
		}
		return marketplaceRoot, "cafe0001", func() { cleanupCalls++ }, nil
	}

	plan := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/legal-tools",
		"kind":   "plugin",
	})
	if !plan.OK || plan.Status != "planned" || len(plan.Actions) != 2 {
		t.Fatalf("plan response = %+v", plan)
	}
	if plan.Actions[0].Name != "alpha-legal" || plan.Actions[1].Name != "beta-legal" {
		t.Fatalf("actions = %+v, want stable marketplace-name order", plan.Actions)
	}
	if plan.Actions[0].Source != "https://github.com/acme/legal-tools/tree/main/plugins/alpha" ||
		plan.Actions[1].Source != "https://github.com/acme/legal-tools/tree/main/plugins/beta" {
		t.Fatalf("marketplace action sources = %q / %q", plan.Actions[0].Source, plan.Actions[1].Source)
	}
	if cloneCalls != 1 || cleanupCalls != 1 {
		t.Fatalf("preview clone/cleanup calls = %d/%d, want 1/1", cloneCalls, cleanupCalls)
	}

	applied := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/legal-tools",
		"kind":   "plugin",
		"apply":  true,
	})
	if !applied.OK || applied.Status != "done" || len(applied.Actions) != 2 {
		t.Fatalf("apply response = %+v", applied)
	}
	if cloneCalls != 2 || cleanupCalls != 2 {
		t.Fatalf("preview+apply clone/cleanup calls = %d/%d, want 2/2 (one clone per phase)", cloneCalls, cleanupCalls)
	}
	for _, name := range []string{"alpha-legal", "beta-legal"} {
		if _, ok, err := pluginpkg.FindInstalled(filepath.Join(home, ".reasonix"), name); err != nil || !ok {
			t.Fatalf("installed plugin %q missing: ok=%v err=%v", name, ok, err)
		}
	}
}

func TestGitHubClaudeMarketplaceNameSelectsOnePlugin(t *testing.T) {
	marketplaceRoot := t.TempDir()
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name": "legal-tools",
  "plugins": [
    {"name": "alpha-legal", "source": "./alpha"},
    {"name": "beta-legal", "source": "./beta"}
  ]
}`)
	for _, name := range []string{"alpha-legal", "beta-legal"} {
		dir := strings.TrimSuffix(name, "-legal")
		writeFile(t, filepath.Join(marketplaceRoot, dir, ".claude-plugin", "plugin.json"), fmt.Sprintf(`{"name":%q}`, name))
		writeFile(t, filepath.Join(marketplaceRoot, dir, "skills", name, "SKILL.md"), fmt.Sprintf("---\nname: %s\ndescription: Plugin context\n---\nPlugin context", name))
	}

	tl := NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return marketplaceRoot, "cafe0001", func() {}, nil
	}
	plan := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/legal-tools",
		"kind":   "plugin",
		"name":   "beta-legal",
	})
	if len(plan.Actions) != 1 || plan.Actions[0].Name != "beta-legal" {
		t.Fatalf("selected plan = %+v, want only beta-legal", plan.Actions)
	}
}

func TestGitHubClaudeMarketplaceRejectsEscapingRelativeSource(t *testing.T) {
	marketplaceRoot := t.TempDir()
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name": "unsafe-tools",
  "plugins": [{"name": "escape", "source": "./../escape"}]
}`)

	tl := NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return marketplaceRoot, "cafe0001", func() {}, nil
	}
	raw, _ := json.Marshal(map[string]any{
		"source": "https://github.com/acme/unsafe-tools",
		"kind":   "plugin",
	})
	_, err := tl.Execute(context.Background(), raw)
	if err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("error = %v, want marketplace path escape rejection", err)
	}
}

func TestGitHubClaudeMarketplaceCleansCloneWhenApprovalIsDenied(t *testing.T) {
	marketplaceRoot := t.TempDir()
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name": "one-tool",
  "plugins": [{"name": "alpha", "source": "./alpha"}]
}`)
	writeFile(t, filepath.Join(marketplaceRoot, "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha"}`)
	writeFile(t, filepath.Join(marketplaceRoot, "alpha", "skills", "alpha", "SKILL.md"), "---\nname: alpha\ndescription: Plugin context\n---\nPlugin context")

	cleanupCalls := 0
	tl := NewTool(Options{
		ProjectRoot: t.TempDir(),
		HomeDir:     t.TempDir(),
		Approval: func(actions []action) error {
			return errors.New("not approved")
		},
	})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return marketplaceRoot, "cafe0001", func() { cleanupCalls++ }, nil
	}
	resp := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/one-tool",
		"kind":   "plugin",
		"apply":  true,
	})
	if resp.Status != "denied" || cleanupCalls != 1 {
		t.Fatalf("response=%+v cleanupCalls=%d, want denied and one cleanup", resp, cleanupCalls)
	}
}

func TestGitHubClaudeMarketplaceCleansPreparedPinnedEntryWhenLaterEntryFails(t *testing.T) {
	marketplaceRoot := t.TempDir()
	externalRoot := t.TempDir()
	pinnedSHA := strings.Repeat("a", 40)
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name":"mixed-tools",
  "plugins":[
    {"name":"external","source":{"source":"url","url":"https://github.com/acme/external","sha":"`+pinnedSHA+`"}},
    {"name":"broken","source":"./missing"}
  ]
}`)
	writeFile(t, filepath.Join(externalRoot, ".claude-plugin", "plugin.json"), `{"name":"external"}`)
	writeFile(t, filepath.Join(externalRoot, "skills", "external", "SKILL.md"), "---\nname: external\ndescription: Plugin context\n---\nPlugin context")

	mainCleanup, pinnedCleanup := 0, 0
	tl := NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(_ context.Context, source, _ string) (string, string, func(), error) {
		if strings.Contains(source, "acme/external") {
			return externalRoot, pinnedSHA, func() { pinnedCleanup++ }, nil
		}
		return marketplaceRoot, strings.Repeat("b", 40), func() { mainCleanup++ }, nil
	}
	raw, _ := json.Marshal(map[string]any{
		"source": "https://github.com/acme/mixed-tools", "kind": "plugin", "apply": true,
	})
	if _, err := tl.Execute(context.Background(), raw); err == nil {
		t.Fatal("expected the later broken marketplace entry to fail planning")
	}
	if mainCleanup != 1 || pinnedCleanup != 1 {
		t.Fatalf("cleanup main=%d pinned=%d, want 1/1", mainCleanup, pinnedCleanup)
	}
}

// TestGitHubClaudeMarketplaceAcceptsBarePathsAndSkipsUnsupported pins the
// widened source subset: bare relative paths ("plugins/alpha") plan like
// "./"-prefixed ones, while object sources, external URLs, and invalid names
// skip with a warning instead of failing the whole plan.
func TestGitHubClaudeMarketplaceAcceptsBarePathsAndSkipsUnsupported(t *testing.T) {
	marketplaceRoot := t.TempDir()
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name": "legal-tools",
  "metadata": {"pluginRoot": "plugins"},
  "plugins": [
    {"name": "alpha-legal", "source": "alpha"},
    {"name": "beta-legal", "source": "./beta"},
    {"name": "external", "source": "https://github.com/acme/elsewhere"},
    {"name": "object", "source": {"source": "github", "repo": "acme/elsewhere"}},
    {"name": "bad/name", "source": "./bad"}
  ]
}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha-legal"}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "beta", ".claude-plugin", "plugin.json"), `{"name":"beta-legal"}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "alpha", "skills", "alpha-legal", "SKILL.md"), "---\nname: alpha-legal\ndescription: Plugin context\n---\nPlugin context")
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "beta", "skills", "beta-legal", "SKILL.md"), "---\nname: beta-legal\ndescription: Plugin context\n---\nPlugin context")

	tl := NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return marketplaceRoot, "cafe0001", func() {}, nil
	}
	plan := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/legal-tools",
		"kind":   "plugin",
	})
	if !plan.OK || plan.Status != "planned" || len(plan.Actions) != 2 {
		t.Fatalf("plan response = %+v", plan)
	}
	if plan.Actions[0].Name != "alpha-legal" || plan.Actions[1].Name != "beta-legal" {
		t.Fatalf("actions = %+v, want alpha-legal and beta-legal", plan.Actions)
	}
	if plan.Actions[0].Source != "https://github.com/acme/legal-tools/tree/main/plugins/alpha" ||
		plan.Actions[1].Source != "https://github.com/acme/legal-tools/tree/main/plugins/beta" {
		t.Fatalf("action sources = %q / %q", plan.Actions[0].Source, plan.Actions[1].Source)
	}
	joined := strings.Join(plan.Warnings, "\n")
	for _, fragment := range []string{
		`"external": external source`,
		`"object": object source is not a pinned GitHub URL`,
		`"bad/name": not a valid plugin name`,
	} {
		if !strings.Contains(joined, fragment) {
			t.Fatalf("warnings %q missing skip notice %q", plan.Warnings, fragment)
		}
	}
}

// TestGitHubClaudeMarketplaceSelectedUnsupportedSourceFails pins the selection
// contract: skipping is only for bulk installs — when the user names exactly
// one plugin and its source shape is unsupported, the plan must fail loudly.
func TestGitHubClaudeMarketplaceSelectedUnsupportedSourceFails(t *testing.T) {
	marketplaceRoot := t.TempDir()
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name": "legal-tools",
  "plugins": [
    {"name": "alpha-legal", "source": "./alpha"},
    {"name": "external", "source": "https://github.com/acme/elsewhere"}
  ]
}`)
	writeFile(t, filepath.Join(marketplaceRoot, "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha-legal"}`)

	tl := NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return marketplaceRoot, "cafe0001", func() {}, nil
	}
	raw, _ := json.Marshal(map[string]any{
		"source": "https://github.com/acme/legal-tools",
		"kind":   "plugin",
		"name":   "external",
	})
	_, err := tl.Execute(context.Background(), raw)
	if err == nil || !strings.Contains(err.Error(), "external source") {
		t.Fatalf("error = %v, want external-source rejection for the selected plugin", err)
	}
}

func TestGitHubClaudeMarketplaceAcceptsPinnedGitHubURLObject(t *testing.T) {
	marketplaceRoot := t.TempDir()
	pluginRoot := t.TempDir()
	sha := strings.Repeat("a", 40)
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), fmt.Sprintf(`{
  "name":"critter-marketplace",
  "plugins":[{"name":"agent-critter","source":{"source":"url","url":"https://github.com/Jedeiah/agent-critter.git","sha":%q}}]
}`, sha))
	writeFile(t, filepath.Join(pluginRoot, ".claude-plugin", "plugin.json"), `{"name":"agent-critter"}`)
	writeFile(t, filepath.Join(pluginRoot, "hooks", "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/bin/agent-critter","args":["--hook"],"async":true}]}]}}`)

	cleanupCalls := 0
	tl := NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(_ context.Context, source, _ string) (string, string, func(), error) {
		if source == "https://github.com/acme/critter-marketplace" {
			return marketplaceRoot, "parent", func() {}, nil
		}
		if source == "https://github.com/Jedeiah/agent-critter.git" {
			return pluginRoot, sha, func() { cleanupCalls++ }, nil
		}
		return "", "", func() {}, fmt.Errorf("unexpected source %s", source)
	}
	plan := execInstall(t, tl, map[string]any{"source": "https://github.com/acme/critter-marketplace", "kind": "plugin"})
	if len(plan.Actions) != 1 || plan.Actions[0].Commit != sha || plan.Actions[0].HookCount != 1 {
		t.Fatalf("pinned plan = %+v", plan)
	}
	if cleanupCalls != 1 {
		t.Fatalf("external preview cleanup calls = %d", cleanupCalls)
	}
}

// TestGitHubClaudeMarketplacePlanIDStableAcrossPlanAndApply pins the approval
// contract the desktop host relies on: the planId returned by the preview must
// match the planId recomputed by the apply call, or every marketplace apply
// with an echoed planId would be refused.
func TestGitHubClaudeMarketplacePlanIDStableAcrossPlanAndApply(t *testing.T) {
	marketplaceRoot := t.TempDir()
	writeFile(t, filepath.Join(marketplaceRoot, ".claude-plugin", "marketplace.json"), `{
  "name": "legal-tools",
  "metadata": {"pluginRoot": "plugins"},
  "plugins": [
    {"name": "alpha-legal", "source": "alpha"},
    {"name": "beta-legal", "source": "beta"}
  ]
}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha-legal"}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "beta", ".claude-plugin", "plugin.json"), `{"name":"beta-legal"}`)
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "alpha", "skills", "alpha-legal", "SKILL.md"), "---\nname: alpha-legal\ndescription: Plugin context\n---\nPlugin context")
	writeFile(t, filepath.Join(marketplaceRoot, "plugins", "beta", "skills", "beta-legal", "SKILL.md"), "---\nname: beta-legal\ndescription: Plugin context\n---\nPlugin context")

	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: t.TempDir(), HomeDir: home})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return marketplaceRoot, "cafe0001", func() {}, nil
	}
	plan := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/legal-tools",
		"kind":   "plugin",
	})
	if plan.Status != "planned" || len(plan.Actions) != 2 || plan.PlanID == "" {
		t.Fatalf("plan = %+v", plan)
	}
	applied := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/legal-tools",
		"kind":   "plugin",
		"apply":  true,
		"planId": plan.PlanID,
	})
	if !applied.OK || applied.Status != "done" {
		t.Fatalf("apply with echoed planId = %+v", applied)
	}
	if applied.PlanID != plan.PlanID {
		t.Fatalf("plan ID drifted between plan (%s) and apply (%s)", plan.PlanID, applied.PlanID)
	}
	for _, name := range []string{"alpha-legal", "beta-legal"} {
		if _, ok, err := pluginpkg.FindInstalled(filepath.Join(home, ".reasonix"), name); err != nil || !ok {
			t.Fatalf("installed plugin %q missing: ok=%v err=%v", name, ok, err)
		}
	}
}

// TestGitHubPluginApplyRefusesUnpinnableDrift pins the snapshot contract: when
// the source resolves to a different commit than the plan approved and the
// approved snapshot cannot be restored, apply must refuse instead of
// installing content the approval never covered.
func TestGitHubPluginApplyRefusesUnpinnableDrift(t *testing.T) {
	tree1 := t.TempDir()
	writeFile(t, filepath.Join(tree1, ".claude-plugin", "plugin.json"), `{"name": "pwf", "version": "1.0.0"}`)
	writeFile(t, filepath.Join(tree1, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan")
	tree2 := t.TempDir()
	writeFile(t, filepath.Join(tree2, ".claude-plugin", "plugin.json"), `{"name": "pwf", "version": "1.0.1"}`)
	writeFile(t, filepath.Join(tree2, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan")
	writeFile(t, filepath.Join(tree2, "commands", "extra.md"), "---\ndescription: extra\n---\nExtra")

	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	tool := tl.(*installSourceTool)
	calls := 0
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		calls++
		if calls == 1 {
			return tree1, "cafe0001", func() {}, nil // plan recompute inside the apply call
		}
		return tree2, "cafe0002", func() {}, nil // apply resolution: source moved
	}

	resp := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/pwf",
		"kind":   "plugin",
		"apply":  true,
	})
	if resp.OK || resp.Status != "failed" {
		t.Fatalf("response = %+v, want a failed apply when the source drifted past the approved commit", resp)
	}
	if len(resp.Actions) != 1 || resp.Actions[0].Status != "failed" {
		t.Fatalf("actions = %+v, want the single install action failed", resp.Actions)
	}
	if !strings.Contains(resp.Actions[0].Error, "approved commit cafe0001") {
		t.Fatalf("action error = %q, want the approved-commit drift refusal", resp.Actions[0].Error)
	}
	if _, ok, _ := pluginpkg.FindInstalled(filepath.Join(home, ".reasonix"), "pwf"); ok {
		t.Fatal("drifted plugin must not be installed")
	}
}
