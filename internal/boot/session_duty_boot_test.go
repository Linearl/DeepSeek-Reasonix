package boot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// tl2450 会话职责 system prompt 注入 boot 侧验收：
//  1. boot 主路径保持会话无关（conversation-agnostic）：即使会话目录里已有
//     已登记职责的 sidecar，boot 组装的 system prompt 也不含职责段——boot
//     组装点没有会话路径可解析（executor 尚不存在），职责段只从两个既有刷新
//     面进入（control 空会话绑定钩子 / memoryReload 重组）。golden 的逐字节
//     基线另由 golden_baseline_test 钉住（本用例是其行为面互补）。
//  2. reload 闭包（resume 归一化 / 维护收尾统一刷新面）：Resume 绑定已登记
//     职责的会话后，重组出的 leading system prompt 恰含一份职责段（验收 A1
//     的 resume 形态）。
//  3. memo 键含路径：同一 controller 换绑另一会话后，职责段跟着换（A 会话的
//     职责不得黏进 B 会话——tl2181 同型黏性陷阱的可执行断言）。
//  4. memo 键含职责内容（验收 A3）：set_session_purpose 改元数据后，下一次
//     刷新点（再次 Resume 重组）即生效，旧值不漂移。
//  5. 破坏即红对偶：闭包删掉职责段应用（ApplySessionDutySection）→ 用例 2/3/4
//     全红；memo 键去掉路径/职责分量 → 用例 3/4 红（memo 命中返回旧 prompt）。

// tl2450Fixture 写最小确定性 config（同 tl2136Fixture 形态）并返回会话目录。
func tl2450Fixture(t *testing.T) (dir, sessionDir string) {
	t.Helper()
	isolateConfigHome(t)
	dir = robustTempDir(t)
	t.Chdir(dir)
	sessionDir = filepath.Join(dir, "sessions")

	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE SYSTEM PROMPT"

[environment]
enabled = false

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)
	return dir, sessionDir
}

func tl2450RegisterDuty(t *testing.T, path, purpose string) {
	t.Helper()
	if _, err := agent.SetSessionPurpose(path, purpose); err != nil {
		t.Fatalf("SetSessionPurpose(%s): %v", path, filepath.Base(path)+": "+err.Error())
	}
}

func tl2450LeadingPrompt(t *testing.T, ctrl *control.Controller) string {
	t.Helper()
	history := ctrl.History()
	if len(history) == 0 || history[0].Role != "system" {
		t.Fatalf("no leading system message: %+v", history)
	}
	return history[0].Content
}

// 验收 1：boot 主路径零注入（会话无关面）。
func TestBootMainPathStaysSessionDutyFree(t *testing.T) {
	_, sessionDir := tl2450Fixture(t)
	registered := filepath.Join(sessionDir, "registered.jsonl")
	tl2450RegisterDuty(t, registered, "已登记职责的会话")

	ctrl, err := Build(context.Background(), Options{SessionDir: sessionDir})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	if prompt := tl2450LeadingPrompt(t, ctrl); strings.Contains(prompt, "<session-duty>") {
		t.Fatalf("boot main path must stay conversation-agnostic (no duty section even with a registered sidecar):\n%.600q", prompt)
	}
}

// 验收 2/3/4：reload 闭包面——Resume 重组注入、换绑换职责、变更下一次刷新点生效。
func TestBootReloadClosureSurfacesSessionDuty(t *testing.T) {
	_, sessionDir := tl2450Fixture(t)
	pathA := filepath.Join(sessionDir, "alpha.jsonl")
	pathB := filepath.Join(sessionDir, "beta.jsonl")
	tl2450RegisterDuty(t, pathA, "甲线职责")
	tl2450RegisterDuty(t, pathB, "乙线职责")

	ctrl, err := Build(context.Background(), Options{SessionDir: sessionDir})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer ctrl.Close()

	// Resume 归一化面（tl1735：每次 Resume 无条件跑 rebuildHostState）→
	// 闭包重组出含职责段的 prompt。空会话形态与桌面群创建会话一致。
	ctrl.Resume(agent.NewSession(""), pathA)
	prompt := tl2450LeadingPrompt(t, ctrl)
	if got := strings.Count(prompt, "<session-duty>"); got != 1 {
		t.Fatalf("after resume the duty section must appear exactly once, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "甲线职责") {
		t.Fatalf("the duty section must carry session A's registered purpose:\n%.600q", prompt)
	}

	// memo 键含路径：换绑 B 会话后职责段跟着换（A 的职责不得黏进 B）。
	ctrl.Resume(agent.NewSession(""), pathB)
	prompt = tl2450LeadingPrompt(t, ctrl)
	if got := strings.Count(prompt, "<session-duty>"); got != 1 {
		t.Fatalf("after rebinding to session B exactly one duty section expected, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "乙线职责") || strings.Contains(prompt, "甲线职责") {
		t.Fatalf("session A's duty leaked into session B (memo must key on the live path):\n%.600q", prompt)
	}

	// 验收 A3：职责变更 → 下一次刷新点生效（快照语义，无实时触发）。
	if _, err := agent.SetSessionPurpose(pathB, "乙线职责改版"); err != nil {
		t.Fatalf("SetSessionPurpose: %v", err)
	}
	before := tl2450LeadingPrompt(t, ctrl)
	if strings.Contains(before, "乙线职责改版") {
		t.Fatalf("metadata write alone must not rewrite the prompt (no mid-flight trigger):\n%.600q", before)
	}
	ctrl.Resume(agent.NewSession(""), pathB)
	prompt = tl2450LeadingPrompt(t, ctrl)
	if !strings.Contains(prompt, "乙线职责改版") || strings.Contains(prompt, "\n目的（purpose）：乙线职责\n") {
		t.Fatalf("duty change must land at the next refresh point, stale value must not linger:\n%.600q", prompt)
	}
}
