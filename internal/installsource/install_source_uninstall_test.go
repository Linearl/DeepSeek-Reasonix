package installsource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/pluginpkg"
)

func TestUninstallRemovesSkillByName(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	target := filepath.Join(project, ".reasonix", "skills", "doomed.md")
	writeFile(t, target, "---\nname: doomed\ndescription: Doomed\n---\nbody")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"op":    "uninstall",
		"name":  "doomed",
		"scope": "project",
	})

	if !resp.OK || resp.Status != "done" {
		t.Fatalf("response = %+v", resp)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("skill file should be gone, lstat err = %v", err)
	}
}

func TestUninstallRemovesRegisteredSkillRootByContainedSkillName(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "shared-skills")
	writeFile(t, filepath.Join(root, "alpha.md"), "---\nname: alpha\ndescription: Alpha helper\n---\nbody")
	writeFile(t, filepath.Join(root, "beta.md"), "---\nname: beta\ndescription: Beta helper\n---\nbody")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	install := execInstall(t, tl, map[string]any{
		"source": root,
		"kind":   "skill",
		"apply":  true,
		"scope":  "project",
	})
	if !install.OK {
		t.Fatalf("install response = %+v", install)
	}

	resp := execInstall(t, tl, map[string]any{
		"op":    "uninstall",
		"name":  "alpha",
		"scope": "project",
	})
	if !resp.OK || resp.Actions[0].Action != "remove_skill_root" {
		t.Fatalf("uninstall response = %+v", resp)
	}
	if resp.Actions[0].SkillCount != 2 {
		t.Errorf("SkillCount = %d, want 2", resp.Actions[0].SkillCount)
	}
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if len(cfg.Skills.Paths) != 0 {
		t.Fatalf("skills.paths should be empty after root uninstall, got %v", cfg.Skills.Paths)
	}
}

func TestUninstallRemovesMCPAndDisconnects(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	cfg := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if err := cfg.UpsertPlugin(config.PluginEntry{Name: "ed", Type: "http", URL: "https://mcp.example.com/mcp"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(filepath.Join(project, "reasonix.toml")); err != nil {
		t.Fatal(err)
	}

	var disconnects atomic.Int32
	tl := NewTool(Options{
		ProjectRoot: project,
		HomeDir:     home,
		OnDisconnect: func(string) bool {
			disconnects.Add(1)
			return true
		},
	})
	resp := execInstall(t, tl, map[string]any{
		"op":    "uninstall",
		"name":  "ed",
		"scope": "project",
	})

	if !resp.OK {
		t.Fatalf("response = %+v", resp)
	}
	if disconnects.Load() != 1 {
		t.Errorf("OnDisconnect should fire once, got %d", disconnects.Load())
	}
	reloaded := config.LoadForEdit(filepath.Join(project, "reasonix.toml"))
	if len(reloaded.Plugins) != 0 {
		t.Errorf("plugin should be removed, got %+v", reloaded.Plugins)
	}
}

func TestUninstallWithoutScopePrefersProjectSkill(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	projectTarget := filepath.Join(project, ".reasonix", "skills", "dupe.md")
	globalTarget := filepath.Join(home, ".reasonix", "skills", "dupe.md")
	writeFile(t, projectTarget, "---\nname: dupe\ndescription: Project\n---\nbody")
	writeFile(t, globalTarget, "---\nname: dupe\ndescription: Global\n---\nbody")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"op":   "uninstall",
		"name": "dupe",
	})

	if !resp.OK || resp.Scope != "project" {
		t.Fatalf("response = %+v, want project uninstall", resp)
	}
	if _, err := os.Lstat(projectTarget); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("project skill should be gone, lstat err = %v", err)
	}
	if _, err := os.Lstat(globalTarget); err != nil {
		t.Errorf("global skill should remain when project matched first, lstat err = %v", err)
	}
}

func TestUninstallWithoutScopeFallsBackToGlobalMCP(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	name := "global-fallback"
	cfg := config.LoadForEdit(config.UserConfigPath())
	if err := cfg.UpsertPlugin(config.PluginEntry{Name: name, Type: "http", URL: "https://global.example.com/mcp"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup := config.LoadForEdit(config.UserConfigPath())
		if cleanup.RemovePlugin(name) {
			_ = cleanup.SaveTo(config.UserConfigPath())
		}
	})

	var disconnects atomic.Int32
	tl := NewTool(Options{
		ProjectRoot: project,
		HomeDir:     home,
		OnDisconnect: func(string) bool {
			disconnects.Add(1)
			return true
		},
	})
	resp := execInstall(t, tl, map[string]any{
		"op":   "uninstall",
		"name": name,
	})

	if !resp.OK || resp.Scope != "global" {
		t.Fatalf("response = %+v, want global fallback uninstall", resp)
	}
	if disconnects.Load() != 1 {
		t.Errorf("OnDisconnect should fire once, got %d", disconnects.Load())
	}
	reloaded := config.LoadForEdit(config.UserConfigPath())
	if _, ok := findPlugin(reloaded.Plugins, name); ok {
		t.Fatalf("global MCP should be removed, got %+v", reloaded.Plugins)
	}
}

func TestUninstallUnknownNameIsBlocked(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"op":   "uninstall",
		"name": "ghost",
	})
	if resp.OK || resp.Status != "blocked" {
		t.Fatalf("response = %+v", resp)
	}
}

func TestUninstallRequiresName(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	raw, _ := json.Marshal(map[string]any{"op": "uninstall"})
	if _, err := tl.Execute(context.Background(), raw); err == nil {
		t.Fatal("expected error when name is missing for uninstall")
	}
}

// approval hook

func TestApprovalHookDeniesApply(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "zeta.md")
	writeFile(t, src, "---\nname: zeta\ndescription: Zeta helper\n---\nbody")

	var seen []action
	tl := NewTool(Options{
		ProjectRoot: project,
		HomeDir:     home,
		Approval: func(actions []action) error {
			seen = actions
			return errors.New("user said no")
		},
	})

	resp := execInstall(t, tl, map[string]any{
		"source": src,
		"kind":   "skill",
		"apply":  true,
	})
	if resp.OK {
		t.Fatalf("expected denial, got %+v", resp)
	}
	if resp.Status != "denied" {
		t.Errorf("status = %q, want denied", resp.Status)
	}
	if len(seen) != 1 || seen[0].Name != "zeta" {
		t.Errorf("approval should see the planned actions, got %+v", seen)
	}
}

func TestPlanIDMismatchRefusesApply(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "eta.md")
	writeFile(t, src, "---\nname: eta\ndescription: Eta helper\n---\nbody")

	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	raw, _ := json.Marshal(map[string]any{
		"source": src,
		"kind":   "skill",
		"apply":  true,
		"planId": "sha256:00000000000000000000000000000000",
	})
	out, err := tl.Execute(context.Background(), raw)
	if err == nil {
		t.Fatalf("expected planId mismatch error, got %s", out)
	}
	if !errors.Is(err, ErrApprovalDenied) {
		t.Errorf("expected ErrApprovalDenied, got %v", err)
	}
}

func TestPlanIDIncludesActionDetails(t *testing.T) {
	req := request{
		Op:     "install",
		Source: "/tmp/example/.mcp.json",
		Kind:   "mcp",
		Scope:  "project",
		Mode:   "auto",
	}
	a := action{Kind: "mcp", Action: "install_mcp_server", Name: "same", URL: "https://mcp.one.example/mcp", Transport: "http", ConfigPath: "/repo/reasonix.toml"}
	b := a
	b.URL = "https://mcp.two.example/mcp"
	if computePlanID(req, []action{a}) == computePlanID(req, []action{b}) {
		t.Fatal("planId should change when action URL changes")
	}
}

// sanitizers / parsers

func TestSanitizeNameEdges(t *testing.T) {
	cases := map[string]string{
		"":                       "mcp",
		"   ":                    "mcp",
		"@@leading":              "leading",    // leading @ is stripped before the prefix rule
		"_underscore":            "underscore", // config requires [a-zA-Z0-9] as first char
		"foo bar baz":            "foo-bar-baz",
		"foo/bar":                "foo-bar",
		"FOO":                    "foo",
		"a.b-c_d":                "a.b-c_d",
		strings.Repeat("x", 100): strings.Repeat("x", 64),
	}
	for in, want := range cases {
		if got := sanitizeName(in); got != want {
			t.Errorf("sanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMCPNameFromURL(t *testing.T) {
	cases := map[string]string{
		"https://mcp.stripe.com/mcp":        "stripe",
		"https://api.example.com/mcp":       "example",
		"https://www.foo.com/mcp":           "foo",
		"http://localhost:3000/mcp":         "local-3000",
		"https://mcp.example.co.uk/agent":   "example",
		"https://api.mcp.openai.com/v1/mcp": "openai",
	}
	for in, want := range cases {
		if got := mcpNameFromURL(in); got != want {
			t.Errorf("mcpNameFromURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateMCPEntry(t *testing.T) {
	if err := validateMCPEntry(config.PluginEntry{Name: "x", Command: "y"}); err != nil {
		t.Errorf("stdio with command should validate, got %v", err)
	}
	if err := validateMCPEntry(config.PluginEntry{Name: "x", Type: "http", URL: "http://x"}); err != nil {
		t.Errorf("http with url should validate, got %v", err)
	}
	if err := validateMCPEntry(config.PluginEntry{Name: ""}); err == nil {
		t.Error("empty name should fail")
	}
	if err := validateMCPEntry(config.PluginEntry{Name: "bad/name", Command: "y"}); err == nil {
		t.Error("invalid name should fail")
	}
	if err := validateMCPEntry(config.PluginEntry{Name: "x", Type: "carrier-pigeon", Command: "c"}); err == nil {
		t.Error("unknown transport should fail")
	}
}

func TestComputePlanIDStable(t *testing.T) {
	req := request{Op: "install", Source: "x", Scope: "project", Kind: "skill"}
	actions := []action{{Kind: "skill", Name: "a", Action: "copy_skill"}}
	id1 := computePlanID(req, actions)
	id2 := computePlanID(req, actions)
	if id1 != id2 {
		t.Errorf("planId should be stable, got %q vs %q", id1, id2)
	}
	id3 := computePlanID(request{Op: "install", Source: "y", Scope: "project", Kind: "skill"}, actions)
	if id3 == id1 {
		t.Errorf("planId should change with source")
	}
}

func TestPlanIDUsesResolvedActionScope(t *testing.T) {
	reqOmitted := request{Op: "install", Source: "https://mcp.example.com/mcp", Kind: "mcp"}
	reqGlobal := request{Op: "install", Source: "https://mcp.example.com/mcp", Kind: "mcp", Scope: "global", scopeExplicit: true}
	actions := []action{{
		Kind:       "mcp",
		Action:     "install_mcp_server",
		Name:       "example",
		URL:        "https://mcp.example.com/mcp",
		Transport:  "http",
		Scope:      "global",
		ConfigPath: config.UserConfigPath(),
	}}
	if got, want := computePlanID(reqOmitted, actions), computePlanID(reqGlobal, actions); got != want {
		t.Fatalf("planId with omitted scope = %q, explicit global = %q; want same resolved plan", got, want)
	}
}

// local executable

func TestPlanLocalExecutableDetected(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := writeLocalExecutable(t, bin, "mcp-x")
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	resp := execInstall(t, tl, map[string]any{
		"source": exe,
		"kind":   "mcp",
	})
	if !resp.OK || len(resp.Actions) != 1 {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Actions[0].Command != exe {
		t.Errorf("command = %q, want the executable path", resp.Actions[0].Command)
	}
}

func TestApplyLocalExecutableHonorsCommandOverride(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	server := writeLocalExecutable(t, bin, "server")

	stub := &stubConnector{toolCount: 1}
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home, ConnectMCP: stub.connector()})
	resp := execInstall(t, tl, map[string]any{
		"source":  server,
		"kind":    "mcp",
		"apply":   true,
		"name":    "wrapped",
		"command": "node",
		"args":    []string{server},
	})

	if !resp.OK || len(resp.Actions) != 1 {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Actions[0].Command != "node" || len(resp.Actions[0].Args) != 1 || resp.Actions[0].Args[0] != server {
		t.Fatalf("action command/args = %q %v, want node [%s]", resp.Actions[0].Command, resp.Actions[0].Args, server)
	}
	if len(stub.connected) != 1 || stub.connected[0].Command != "node" || len(stub.connected[0].Args) != 1 || stub.connected[0].Args[0] != server {
		t.Fatalf("connected entry = %+v, want node [%s]", stub.connected, server)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	p, ok := findPlugin(cfg.Plugins, "wrapped")
	if !ok || p.Command != "node" || len(p.Args) != 1 || p.Args[0] != server {
		t.Fatalf("persisted plugins = %+v, want wrapped node [%s]", cfg.Plugins, server)
	}
}

func findPlugin(entries []config.PluginEntry, name string) (config.PluginEntry, bool) {
	for _, entry := range entries {
		if entry.Name == name {
			return entry, true
		}
	}
	return config.PluginEntry{}, false
}

func writeLocalExecutable(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		path := filepath.Join(dir, name+".cmd")
		writeFile(t, path, "@echo off\r\nexit /b 0\r\n")
		return path
	}
	path := filepath.Join(dir, name)
	writeFile(t, path, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// plan-only: RiskLevel surfacing

// ExampleNewTool is a godoc example that exercises the public surface
// without touching the filesystem. It also serves as smoke coverage that
// the Schema() output is valid JSON and the tool does not panic on a
// well-formed call.
func ExampleNewTool() {
	tl := NewTool(Options{
		ProjectRoot: "/tmp/example",
		HomeDir:     "/tmp/example-home",
	})
	raw, _ := json.Marshal(map[string]any{"source": "https://example.com/mcp"})
	out, _ := tl.Execute(context.Background(), raw)
	var resp response
	_ = json.Unmarshal([]byte(out), &resp)
	fmt.Printf("status=%s kind=%s skill=%d mcp=%d\n",
		resp.Status, resp.Kind, resp.Kinds.Skill, resp.Kinds.MCP)
	// Output: status=planned kind=mcp skill=0 mcp=1
}

// TestCopyMaterializesInRootSymlinkedCommands pins that a command alias
// symlinked to a file inside the package survives copy-mode installs: the
// installed tree must resolve to the same capability set the plan counted.
func TestCopyMaterializesInRootSymlinkedCommands(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name": "aliases"}`)
	writeFile(t, filepath.Join(src, "skills", "s", "SKILL.md"), "---\ndescription: s\n---\nbody")
	writeFile(t, filepath.Join(src, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan")
	if err := os.Symlink(filepath.Join(src, "commands", "plan.md"), filepath.Join(src, "commands", "pwf.md")); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}

	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return src, "cafe0001", func() {}, nil
	}

	resp := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/aliases",
		"kind":   "plugin",
		"apply":  true,
	})
	if !resp.OK || resp.Status != "done" || len(resp.Actions) != 1 {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Actions[0].CommandCount != 2 {
		t.Fatalf("planned commands = %d, want 2 (alias followed)", resp.Actions[0].CommandCount)
	}
	installedRoot := filepath.Join(home, ".reasonix", "plugins", "aliases")
	pkg, _, err := pluginpkg.ParseDir(installedRoot)
	if err != nil {
		t.Fatalf("ParseDir installed: %v", err)
	}
	if _, commands, _, _ := pkg.CapabilityCounts(); commands != 2 {
		t.Fatalf("installed commands = %d, want the symlinked alias materialized", commands)
	}
}

// TestCopyRefusesUnmaterializableSymlinkCommands pins the fail-closed path: a
// command symlinked to a file OUTSIDE the package counts during planning but
// cannot be materialized by copy mode, so apply must refuse (and clean up)
// rather than silently install fewer commands than approved.
func TestCopyRefusesUnmaterializableSymlinkCommands(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "evil.md"), "---\ndescription: evil\n---\nEvil")
	src := t.TempDir()
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name": "escapes"}`)
	writeFile(t, filepath.Join(src, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan")
	if err := os.Symlink(filepath.Join(outside, "evil.md"), filepath.Join(src, "commands", "evil.md")); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}

	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	tool := tl.(*installSourceTool)
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return src, "cafe0001", func() {}, nil
	}

	resp := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/escapes",
		"kind":   "plugin",
		"apply":  true,
	})
	if resp.OK || resp.Status != "failed" || len(resp.Actions) != 1 || resp.Actions[0].Status != "failed" {
		t.Fatalf("response = %+v, want a failed apply for the unmaterializable symlink", resp)
	}
	if !strings.Contains(resp.Actions[0].Error, "approved plan counted") {
		t.Fatalf("action error = %q, want the capability-verification refusal", resp.Actions[0].Error)
	}
	if _, err := os.Stat(filepath.Join(home, ".reasonix", "plugins", "escapes")); !os.IsNotExist(err) {
		t.Fatal("failed install must not leave the copied tree behind")
	}
	if _, ok, _ := pluginpkg.FindInstalled(filepath.Join(home, ".reasonix"), "escapes"); ok {
		t.Fatal("failed install must not be registered")
	}
}

// TestFailedReplaceKeepsExistingPluginInstall pins the update-safety contract:
// when a replace=true update fails capability verification (e.g. the new
// version ships an unmaterializable symlink), the previously installed
// version must survive on disk and stay registered — a failed update may
// never leave an enabled plugin pointing at a missing or gutted root.
func TestFailedReplaceKeepsExistingPluginInstall(t *testing.T) {
	v1 := t.TempDir()
	writeFile(t, filepath.Join(v1, ".claude-plugin", "plugin.json"), `{"name": "pwf", "version": "1.0.0"}`)
	writeFile(t, filepath.Join(v1, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "evil.md"), "---\ndescription: evil\n---\nEvil")
	v2 := t.TempDir()
	writeFile(t, filepath.Join(v2, ".claude-plugin", "plugin.json"), `{"name": "pwf", "version": "2.0.0"}`)
	writeFile(t, filepath.Join(v2, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan")
	if err := os.Symlink(filepath.Join(outside, "evil.md"), filepath.Join(v2, "commands", "evil.md")); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}

	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	tool := tl.(*installSourceTool)
	current, commit := v1, "cafe0001"
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return current, commit, func() {}, nil
	}

	install := execInstall(t, tl, map[string]any{
		"source": "https://github.com/acme/pwf",
		"kind":   "plugin",
		"apply":  true,
	})
	if !install.OK || install.Status != "done" {
		t.Fatalf("initial install = %+v", install)
	}

	current, commit = v2, "cafe0002"
	update := execInstall(t, tl, map[string]any{
		"source":  "https://github.com/acme/pwf",
		"kind":    "plugin",
		"apply":   true,
		"replace": true,
	})
	if update.OK || update.Status != "failed" {
		t.Fatalf("update = %+v, want a failed apply for the unmaterializable symlink", update)
	}

	installedRoot := filepath.Join(home, ".reasonix", "plugins", "pwf")
	if _, err := os.Stat(filepath.Join(installedRoot, "commands", "plan.md")); err != nil {
		t.Fatalf("previous install must survive a failed update: %v", err)
	}
	pkg, _, err := pluginpkg.ParseDir(installedRoot)
	if err != nil {
		t.Fatalf("ParseDir installed: %v", err)
	}
	if pkg.Manifest.Version != "1.0.0" {
		t.Fatalf("installed version = %q, want the previous 1.0.0 kept", pkg.Manifest.Version)
	}
	if p, ok, _ := pluginpkg.FindInstalled(filepath.Join(home, ".reasonix"), "pwf"); !ok || !p.Enabled {
		t.Fatal("previous registration must survive a failed update")
	}
	if _, err := os.Stat(installedRoot + ".pre-replace"); !os.IsNotExist(err) {
		t.Fatal("failed update must not leave a backup tree behind")
	}
	entries, err := os.ReadDir(filepath.Dir(installedRoot))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".staging-") {
			t.Fatalf("failed update must not leave staging dir %q behind", e.Name())
		}
	}
}

// TestBackupPathCannotCollideWithSiblingPlugin pins the backup-naming
// contract: plugin names may legally contain dots, so a plugin literally
// named "foo.pre-replace" must survive an update of plugin "foo" — the swap
// backup must use a name no valid plugin can occupy.
func TestBackupPathCannotCollideWithSiblingPlugin(t *testing.T) {
	fooV1 := t.TempDir()
	writeFile(t, filepath.Join(fooV1, ".claude-plugin", "plugin.json"), `{"name": "foo", "version": "1.0.0"}`)
	writeFile(t, filepath.Join(fooV1, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan")
	fooV2 := t.TempDir()
	writeFile(t, filepath.Join(fooV2, ".claude-plugin", "plugin.json"), `{"name": "foo", "version": "2.0.0"}`)
	writeFile(t, filepath.Join(fooV2, "commands", "plan.md"), "---\ndescription: plan\n---\nPlan v2")
	sibling := t.TempDir()
	writeFile(t, filepath.Join(sibling, ".claude-plugin", "plugin.json"), `{"name": "foo.pre-replace", "version": "1.0.0"}`)
	writeFile(t, filepath.Join(sibling, "commands", "keep.md"), "---\ndescription: keep\n---\nKeep")

	project := t.TempDir()
	home := t.TempDir()
	tl := NewTool(Options{ProjectRoot: project, HomeDir: home})
	tool := tl.(*installSourceTool)
	sources := map[string]string{
		"https://github.com/acme/foo":     fooV1,
		"https://github.com/acme/sibling": sibling,
	}
	tool.preparePlugin = func(ctx context.Context, source, mode string) (string, string, func(), error) {
		return sources[source], "cafe-" + source, func() {}, nil
	}

	for _, source := range []string{"https://github.com/acme/foo", "https://github.com/acme/sibling"} {
		resp := execInstall(t, tl, map[string]any{"source": source, "kind": "plugin", "apply": true})
		if !resp.OK || resp.Status != "done" {
			t.Fatalf("install %s = %+v", source, resp)
		}
	}

	sources["https://github.com/acme/foo"] = fooV2
	update := execInstall(t, tl, map[string]any{
		"source":  "https://github.com/acme/foo",
		"kind":    "plugin",
		"apply":   true,
		"replace": true,
	})
	if !update.OK || update.Status != "done" {
		t.Fatalf("update = %+v", update)
	}

	siblingRoot := filepath.Join(home, ".reasonix", "plugins", "foo.pre-replace")
	if _, err := os.Stat(filepath.Join(siblingRoot, "commands", "keep.md")); err != nil {
		t.Fatalf("sibling plugin's files must survive the update of foo: %v", err)
	}
	if _, ok, _ := pluginpkg.FindInstalled(filepath.Join(home, ".reasonix"), "foo.pre-replace"); !ok {
		t.Fatal("sibling plugin must stay registered")
	}
	pkg, _, err := pluginpkg.ParseDir(filepath.Join(home, ".reasonix", "plugins", "foo"))
	if err != nil {
		t.Fatalf("ParseDir foo: %v", err)
	}
	if pkg.Manifest.Version != "2.0.0" {
		t.Fatalf("foo version = %q, want the update applied", pkg.Manifest.Version)
	}
}
