package boot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/extension"
)

// reuseDutyMarker is not part of the duty section regex, so it survives every
// assembly step: its presence in the final prompt proves the reuse branch was
// really exercised (otherwise the strip assertion would pass vacuously).
const reuseDutyMarker = "TL2450-REUSE-MARKER"

// tl2450 boot 侧验收：主路径会话无关零注入 + reload 闭包面注入/换绑/变更生效。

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

// 验收 2/3/4 + A2 新反例（20261224 口径收紧）：reload 闭包按重组来源门控
// 职责段——Resume 归一化面（rebuildHostState(false)）不注入；压缩收尾面
// （withDuty=true 的唯一生产入口）注入。boot 侧经导出 accessor 直接驱动真
// 闭包的两分支（压缩触发机制本体由 control 包 compactFixture e2e 覆盖）。
func TestBootReloadClosureDutyGatedBySource(t *testing.T) {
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

	// A2 反例：Resume 归一化面（tl1735 每次 Resume 无条件跑 rebuildHostState
	// → reload(false)）——已登记职责的会话打开后职责段不得长出。
	ctrl.Resume(agent.NewSession(""), pathA)
	prompt := tl2450LeadingPrompt(t, ctrl)
	if got := strings.Count(prompt, "<session-duty>"); got != 0 {
		t.Fatalf("a non-compaction resume must NOT surface the duty section (A2 red line), got %d:\n%.600q", got, prompt)
	}

	// 对照（压缩面）：withDuty=true 恰一份职责段，内容为 A 的登记职责。
	reload := ctrl.MemorySystemReload()
	if reload == nil {
		t.Fatal("boot must wire MemorySystemReload")
	}
	rebuilt := reload(true)
	if got := strings.Count(rebuilt, "<session-duty>"); got != 1 {
		t.Fatalf("the compaction face must compose the duty section exactly once, got %d:\n%.600q", got, rebuilt)
	}
	if !strings.Contains(rebuilt, "甲线职责") {
		t.Fatalf("the duty section must carry session A's registered purpose:\n%.600q", rebuilt)
	}

	// memo 键含路径：换绑 B 会话后职责段跟着换（A 的职责不得黏进 B）。
	ctrl.Resume(agent.NewSession(""), pathB)
	rebuilt = reload(true)
	if got := strings.Count(rebuilt, "<session-duty>"); got != 1 {
		t.Fatalf("after rebinding to session B exactly one duty section expected, got %d:\n%.600q", got, rebuilt)
	}
	if !strings.Contains(rebuilt, "乙线职责") || strings.Contains(rebuilt, "甲线职责") {
		t.Fatalf("session A's duty leaked into session B (memo must key on the live path):\n%.600q", rebuilt)
	}

	// 验收 A3：职责变更 → 下一次刷新点生效（快照语义，无实时触发）。元数据写
	// 本身不改 prompt（无触发器）；职责 memo 键含每次现读的 section，刷新点
	// 调用即取新值（memo 省的是 memory.Load，不是职责滞后）。
	if _, err := agent.SetSessionPurpose(pathB, "乙线职责改版"); err != nil {
		t.Fatalf("SetSessionPurpose: %v", err)
	}
	if strings.Contains(tl2450LeadingPrompt(t, ctrl), "乙线职责改版") {
		t.Fatalf("metadata write alone must not rewrite the prompt (no mid-flight trigger):\n%.600q", tl2450LeadingPrompt(t, ctrl))
	}
	rebuilt = reload(true)
	if !strings.Contains(rebuilt, "乙线职责改版") || strings.Contains(rebuilt, "\n目的（purpose）：乙线职责\n") {
		t.Fatalf("the refresh point must compose the freshly registered duty, stale value must not linger:\n%.600q", rebuilt)
	}

	// strip-only 面：reload(false) 恒无职责段（非压缩重组的语义）。
	if got := strings.Count(reload(false), "<session-duty>"); got != 0 {
		t.Fatalf("reload(false) is the non-compaction face and must stay duty-free, got %d", got)
	}
}

// 验收 A6 复用不串（破坏即红）：真复用分支（RuntimePlan SubgraphNone 门）下
// 池化 SystemPrompt 恒无职责段（存入即红）；把含 A 职责段的完整 SystemPrompt
// 手工存入池条目再走复用构建，主路径 strip 兜底剥离（取出即红——若有人把
// strip 撤掉或改为存入带职责的 prompt，本用例红）；B 会话（职责 Y）复用路径
// 构建 + 空会话绑定（bind 面 = 新会话启动注入）后含 Y 不含 X。marker 钉住
// 「复用分支真的被走到」，防断言空转。
func TestReuseBranchNeverCarriesSessionDuty(t *testing.T) {
	_, sessionDir := tl2450Fixture(t)
	pathA := filepath.Join(sessionDir, "alpha.jsonl")
	pathB := filepath.Join(sessionDir, "beta.jsonl")
	tl2450RegisterDuty(t, pathA, "甲线职责")
	tl2450RegisterDuty(t, pathB, "乙线职责")

	first, asm, err := BuildWithAssembly(context.Background(), Options{SessionDir: sessionDir})
	if err != nil {
		t.Fatalf("BuildWithAssembly: %v", err)
	}
	if asm == nil || asm.SystemPrompt == "" {
		t.Fatalf("BuildWithAssembly must publish an assembly with a system prompt")
	}
	// 对偶①：职责段存入池 = 红。A 的职责经 bind 面注入 executor session
	// （新会话启动注入），池条目必须仍然干净。
	if strings.Contains(asm.SystemPrompt, "<session-duty>") {
		t.Fatalf("a duty section must never be stored into ReusedAssembly:\n%.600q", asm.SystemPrompt)
	}
	first.SetFreshSessionPath(pathA)
	if prompt := tl2450LeadingPrompt(t, first); !strings.Contains(prompt, "甲线职责") {
		t.Fatalf("the fresh-bind face must surface session A's duty on the reuse-built controller:\n%.600q", prompt)
	}
	first.Close()

	// 对偶②：取出即红——污染池条目（模拟「职责随 base 进池」错误形态）后
	// 走真复用分支，主路径 strip 必须剥离职责段。
	polluted := asm.SystemPrompt + "\n\n" + agent.SessionDutySection(pathA) + "\n" + reuseDutyMarker
	second, _, err := BuildWithAssembly(context.Background(), Options{
		SessionDir: sessionDir,
		RuntimeReload: RuntimeReload{
			PreviousPlan:  &extension.RuntimePlan{Kind: extension.SubgraphNone},
			ReuseAssembly: &ReusedAssembly{SystemPrompt: polluted, ImplicitSkillInvocation: true},
		},
	})
	if err != nil {
		t.Fatalf("BuildWithAssembly (reuse): %v", err)
	}
	prompt := tl2450LeadingPrompt(t, second)
	if !strings.Contains(prompt, reuseDutyMarker) {
		t.Fatalf("the reuse branch must be exercised for this test to pin the strip defense (marker missing):\n%.600q", prompt)
	}
	if strings.Contains(prompt, "<session-duty>") {
		t.Fatalf("a duty section read out of the pool must be stripped at the assembly boundary:\n%.600q", prompt)
	}

	// A6 主断言：B 会话（职责 Y）复用路径构建 + 空会话绑定 → 含 Y 不含 X。
	second.SetFreshSessionPath(pathB)
	prompt = tl2450LeadingPrompt(t, second)
	if got := strings.Count(prompt, "<session-duty>"); got != 1 {
		t.Fatalf("session B must end with exactly one duty section, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "乙线职责") || strings.Contains(prompt, "甲线职责") {
		t.Fatalf("session B built via the reuse path must carry Y and never X:\n%.600q", prompt)
	}
	second.Close()
}
