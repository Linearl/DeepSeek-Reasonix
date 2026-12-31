package boot

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/config"
)

// tl2624：委派策略段必须随核心策略进入主 system prompt（含用户自定义 base
// prompt 的会话——与 UserDecisionPolicy 同款约束，自定义人格不得剥离），
// 且排序在工作实务段之后、todo 节奏段之前。
func TestBuildAppendsDelegationPolicyToSystemPrompt(t *testing.T) {
	dir := robustTempDir(t)
	t.Chdir(dir)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)

	ctrl, err := Build(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	sys := systemMessage(ctrl.History())
	for _, want := range []string{
		"Delegation:",
		"multi-file investigations",
		"delegation benefit, not task weight",
		"do not run the same search yourself",
		"single-file or single-step",
		"the deliverable is your assessment",
	} {
		if !strings.Contains(sys, want) {
			t.Fatalf("delegation policy missing %q from system prompt:\n%s", want, sys)
		}
	}
	if i, j, k := strings.Index(sys, config.WorkPracticePolicy), strings.Index(sys, config.DelegationPolicy), strings.Index(sys, config.TodoUpdatePolicy); i < 0 || j < 0 || k < 0 || i > j || j > k {
		t.Fatal("policy order must be work-practice < delegation < todo-update")
	}
}
