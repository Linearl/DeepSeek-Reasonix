package skill_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/skill"
)

// Task 139 / 138: GitHub issue playbooks and the fork guide ship as builtins
// so a user installs nothing for them to appear in the catalog. Task 430
// replaced the reasonix-fork-guide builtin with the user-authored
// ll-fork-guide (fork development discipline quick reference).
func TestGitHubIssueSkillsRegistered(t *testing.T) {
	store := skill.New(skill.Options{HomeDir: t.TempDir()})
	for _, name := range []string{"gh-issue-submit", "gh-issue-triage"} {
		sk, ok := store.Read(name)
		if !ok {
			t.Fatalf("%s must be a builtin", name)
		}
		if sk.Scope != skill.ScopeBuiltin {
			t.Fatalf("%s scope = %s", name, sk.Scope)
		}
		if sk.Description == "" {
			t.Fatalf("%s missing description", name)
		}
		if sk.RunAs != skill.RunInline {
			t.Fatalf("%s runAs = %s", name, sk.RunAs)
		}
	}
	idx := skill.IndexBlock(store.List())
	if !strings.Contains(idx, "gh-issue-submit") || !strings.Contains(idx, "gh-issue-triage") {
		t.Fatal("index missing GitHub issue skill lines")
	}
}

func TestLlForkGuideRegistered(t *testing.T) {
	store := skill.New(skill.Options{HomeDir: t.TempDir()})
	sk, ok := store.Read("ll-fork-guide")
	if !ok {
		t.Fatal("ll-fork-guide must be a builtin")
	}
	if sk.Scope != skill.ScopeBuiltin {
		t.Fatalf("scope = %s", sk.Scope)
	}
	if !strings.Contains(sk.Body, "worktree") {
		t.Fatal("fork guide body missing worktree guidance")
	}
	if !strings.Contains(sk.Body, "FORK.md") {
		t.Fatal("ll-fork-guide body missing FORK.md pointer")
	}
	// The retired name must not come back as a builtin.
	if _, ok := store.Read("reasonix-fork-guide"); ok {
		t.Fatal("reasonix-fork-guide must be retired (replaced by ll-fork-guide)")
	}
	// Distinct from the self-diagnostics guide.
	guide, ok := store.Read("reasonix-guide")
	if !ok {
		t.Fatal("reasonix-guide still required")
	}
	if sk.Body == guide.Body {
		t.Fatal("fork guide must not duplicate reasonix-guide body")
	}
}

// ll-tasklist-management: agent 无内置 tasklist 工具时的操作速查（含
// 外部 agent zcode 参考面）——20261129 用户令封装内置。
func TestLlTasklistManagementRegistered(t *testing.T) {
	store := skill.New(skill.Options{HomeDir: t.TempDir()})
	sk, ok := store.Read("ll-tasklist-management")
	if !ok {
		t.Fatal("ll-tasklist-management must be a builtin")
	}
	if sk.Scope != skill.ScopeBuiltin {
		t.Fatalf("scope = %s", sk.Scope)
	}
	if !strings.Contains(sk.Body, "tl.py") {
		t.Fatal("tasklist skill body missing tl.py usage")
	}
	if !strings.Contains(sk.Body, "verified") {
		t.Fatal("tasklist skill body missing status semantics")
	}
	if !strings.Contains(sk.Body, "外部 agent") {
		t.Fatal("tasklist skill body missing external-agent section")
	}
}

func TestLlUpdateRegistered(t *testing.T) {
	store := skill.New(skill.Options{HomeDir: t.TempDir()})
	sk, ok := store.Read("ll-update")
	if !ok {
		t.Fatal("ll-update must be a builtin")
	}
	if sk.Scope != skill.ScopeBuiltin {
		t.Fatalf("scope = %s", sk.Scope)
	}
	if sk.Description == "" {
		t.Fatal("ll-update missing description")
	}
	if !strings.Contains(sk.Body, "restart_update") {
		t.Fatal("ll-update body missing restart_update guidance")
	}
	if !strings.Contains(sk.Body, "scripts/switch-version.sh") {
		t.Fatal("ll-update body missing switch-version.sh reference")
	}
	// Task 520 enhancement: the skill must also carry the plain-restart face —
	// the boot-settings "restart and continue" action, its switch difference
	// (restart needs only the autonomous-update experiment, the install is not
	// touched), and the taskkill anti-pattern it replaces (the 2026-10-06
	// incident that motivated the action). A missing section here would send
	// the agent back to taskkill + manual launcher start.
	if !strings.Contains(sk.Body, `"action": "restart"`) {
		t.Fatal("ll-update body missing the plain-restart action guidance (task 520)")
	}
	if !strings.Contains(sk.Body, "taskkill") {
		t.Fatal("ll-update body missing the taskkill anti-pattern warning (task 520)")
	}
	if !strings.Contains(sk.Body, "不触碰安装") {
		t.Fatal("ll-update body must state restart touches no install (the switch difference)")
	}
}

// tl1973: ll-memory-distill 记忆蒸馏整理技能内置化——验证内置注册、RunInline、
// 通用化脱敏约束、索引可见性以及 run_skill 按名调用路径。
func TestLlMemoryDistillRegistered(t *testing.T) {
	store := skill.New(skill.Options{HomeDir: t.TempDir()})
	sk, ok := store.Read("ll-memory-distill")
	if !ok {
		t.Fatal("ll-memory-distill must be a builtin")
	}
	if sk.Scope != skill.ScopeBuiltin {
		t.Fatalf("ll-memory-distill scope = %s, want %s", sk.Scope, skill.ScopeBuiltin)
	}
	if sk.Description == "" {
		t.Fatal("ll-memory-distill missing description")
	}
	if sk.RunAs != skill.RunInline {
		t.Fatalf("ll-memory-distill runAs = %s, want %s", sk.RunAs, skill.RunInline)
	}
	if strings.Contains(sk.Description, "distilled 记忆") {
		t.Fatalf("ll-memory-distill description must not contain mixed-language phrase: %q", sk.Description)
	}
	for _, want := range []string{"八步流程", "四数", "质量门", "974", "962"} {
		if !strings.Contains(sk.Body, want) {
			t.Fatalf("ll-memory-distill body missing %q", want)
		}
	}
	for _, forbidden := range []string{"%APPDATA%", "协调线新17", "docs/reasonix/report/"} {
		if strings.Contains(sk.Body, forbidden) || strings.Contains(sk.Description, forbidden) {
			t.Fatalf("ll-memory-distill must be generalized without %q", forbidden)
		}
	}
	idx := skill.IndexBlock(store.List())
	if c := strings.Count(idx, "- ll-memory-distill"); c != 1 {
		t.Fatalf("index lines for ll-memory-distill = %d, want 1", c)
	}
	out, err := skill.NewRunSkillTool(store, nil).Execute(context.Background(), json.RawMessage(`{"name":"ll-memory-distill"}`))
	if err != nil {
		t.Fatalf("run_skill ll-memory-distill failed: %v", err)
	}
	if !strings.Contains(out, "八步流程") {
		t.Fatalf("run_skill output missing workflow body:\n%s", out)
	}
}

// tl1973 破坏即红对偶用例：关闭内置或禁用同名技能时，必须不可读且按名调用报错，
// 证明 ll-memory-distill 确实来自编译期 embed 而非宿主机用户目录泄漏。
func TestLlMemoryDistillHonorsDisabledAndNoDiskLeak(t *testing.T) {
	noBuiltin := skill.New(skill.Options{HomeDir: t.TempDir(), DisableBuiltins: true})
	if _, ok := noBuiltin.Read("ll-memory-distill"); ok {
		t.Fatal("ll-memory-distill must not be readable when DisableBuiltins is true")
	}
	if _, err := skill.NewRunSkillTool(noBuiltin, nil).Execute(context.Background(), json.RawMessage(`{"name":"ll-memory-distill"}`)); err == nil {
		t.Fatal("run_skill ll-memory-distill must fail when DisableBuiltins is true")
	}

	disabled := skill.New(skill.Options{HomeDir: t.TempDir(), DisabledNames: []string{"ll-memory-distill"}})
	if _, ok := disabled.Read("ll-memory-distill"); ok {
		t.Fatal("disabled ll-memory-distill must not be readable")
	}
	for _, s := range disabled.List() {
		if s.Name == "ll-memory-distill" {
			t.Fatal("disabled ll-memory-distill must not appear in List()")
		}
	}
	if _, err := skill.NewRunSkillTool(disabled, nil).Execute(context.Background(), json.RawMessage(`{"name":"ll-memory-distill"}`)); err == nil {
		t.Fatal("run_skill ll-memory-distill must fail when disabled")
	}
}
