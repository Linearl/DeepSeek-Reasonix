package boot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/control"
)

// tl2136 决策模式 system prompt 注入块 boot 侧验收：
//  1. 新会话 boot 组装的 system prompt 含块（验收 1，golden 另行钉基线）；
//  2. 开关关（默认态）零注入——prompt 与引入前逐字节同构（off = zero
//     behaviour，铁律 2 守护）；
//  3. 旧会话核心路径（验收 2 boot 半边）：无块旧会话触发一次重组
//     （memoryReload 闭包——压缩后由控制器调用的缓存重置点）后，块从固化
//     文件现读现拼长出，无需重启。control 包的压缩 e2e（decision_patterns_
//     compact_tl2136_test.go）补全「真压缩流」的另一半。
//  4. 破坏即红（验收 4）：boot 组装路径删掉动态追加点 → 本文件 1/3 两条红；
//     collab 尾段次序守护同时钉住 applyPromptTailBlocks 的剥离次序。

const tl2136DPContent = "## DP-0001（2026-12-09 固化）\n- 场景：宿主通报应用已更新\n- 决策：从中断点续做，不重做已完成动作\n"

// tl2136Fixture 写最小确定性 config（同 writeRuntimeFixture 形态）+ 决策模式
// 固化文件。dpContent 为空则不写文件（旧会话形态：固化文件尚不存在）。
// alwaysSwitch 控制 experimental_decision_patterns 门（fixture 级，非产品默认）。
func tl2136Fixture(t *testing.T, dpContent string, alwaysSwitch bool) string {
	t.Helper()
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)

	agentBlock := ""
	if alwaysSwitch {
		agentBlock = "\n[agent]\nsystem_prompt = \"BASE SYSTEM PROMPT\"\nexperimental_decision_patterns = true\ndecision_pattern_file_path = \"decision-patterns.md\"\n"
	} else {
		agentBlock = "\n[agent]\nsystem_prompt = \"BASE SYSTEM PROMPT\"\n"
	}
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"
`+agentBlock+`
[environment]
enabled = false

[[providers]]
name = "test-model"
kind = "openai"
base_url = "https://example.invalid"
model = "x"
api_key_env = "REASONIX_TEST_KEY_UNSET"
`)
	if dpContent != "" {
		writeFile(t, dir, "decision-patterns.md", dpContent)
	}
	return dir
}

func tl2136Build(t *testing.T) *control.Controller {
	t.Helper()
	ctrl, err := Build(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	t.Cleanup(ctrl.Close)
	return ctrl
}

func tl2136CountBlocks(prompt string) int {
	return strings.Count(prompt, "<decision-patterns>")
}

// 验收 1：新会话 boot 组装的 system prompt 含决策模式块，恰一份；块在
// collab 尾段之前（applyPromptTailBlocks 次序守护：collab 恒为真尾段，
// tl1859 精确后缀剥离依赖该不变量）。
func TestBootSystemPromptCarriesDecisionPatternsBlock(t *testing.T) {
	tl2136Fixture(t, tl2136DPContent, true)
	ctrl := tl2136Build(t)
	prompt := systemMessage(ctrl.History())
	if prompt == "" {
		t.Fatal("Build composed an empty system prompt")
	}
	if got := tl2136CountBlocks(prompt); got != 1 {
		t.Fatalf("decision-patterns block count = %d, want 1:\n%.400q", got, prompt)
	}
	if !strings.Contains(prompt, "宿主通报应用已更新") {
		t.Fatalf("block must carry the solidified file content:\n%.600q", prompt)
	}
	dpEnd := strings.LastIndex(prompt, "</decision-patterns>")
	collabStart := strings.LastIndex(prompt, "# 通讯录 / contact directory")
	if dpEnd < 0 || collabStart < 0 {
		t.Fatalf("both tail blocks must be present:\n%.600q", prompt)
	}
	if dpEnd > collabStart {
		t.Fatalf("collab block must stay the prompt tail (decision block sits above it):\n%.600q", prompt)
	}
}

// 验收 2（boot 半边）：无块旧会话——boot 时固化文件不存在，prompt 无块；
// 文件出现后走一次 memoryReload（压缩后控制器调用的重组点），块现读现拼
// 长出，恰一份。全程无需重启（方案 B 拍板第 3 点）。
func TestMemoryReloadSurfacesDecisionPatternsBlockForOldSessions(t *testing.T) {
	tl2136Fixture(t, "", true) // 旧会话形态：开关开但固化文件尚未固化出内容
	ctrl := tl2136Build(t)
	prompt := systemMessage(ctrl.History())
	if got := tl2136CountBlocks(prompt); got != 0 {
		t.Fatalf("old session must boot without the block, got %d:\n%.400q", got, prompt)
	}

	// 用户侧固化链随后产出文件（tl2136 非目标：不改固化链本身）。
	if err := os.WriteFile(filepath.Join(mustCwd(t), "decision-patterns.md"), []byte(tl2136DPContent), 0o644); err != nil {
		t.Fatal(err)
	}

	reload := ctrl.MemorySystemReload()
	if reload == nil {
		t.Fatal("boot must wire MemorySystemReload")
	}
	rebuilt := reload(false)
	if rebuilt == "" {
		t.Fatal("memoryReload returned an empty prompt")
	}
	if got := tl2136CountBlocks(rebuilt); got != 1 {
		t.Fatalf("after one reload the block must appear exactly once, got %d:\n%.600q", got, rebuilt)
	}
	if !strings.Contains(rebuilt, "宿主通报应用已更新") {
		t.Fatalf("reload must read the solidified file fresh:\n%.600q", rebuilt)
	}
	// 同构硬要求（tl1741/tl2136）：重组产物与 boot 主路径同构——通讯录段仍在。
	if !strings.Contains(rebuilt, "# 通讯录 / contact directory") {
		t.Fatalf("reload output must stay isomorphic with boot (collab tail present):\n%.600q", rebuilt)
	}
}

// 验收 2 守护（off 态）：开关关时 memoryReload 也不得拼块——重组与 boot 同门。
func TestMemoryReloadObeysSwitchOff(t *testing.T) {
	tl2136Fixture(t, tl2136DPContent, false)
	ctrl := tl2136Build(t)
	if got := tl2136CountBlocks(systemMessage(ctrl.History())); got != 0 {
		t.Fatalf("switch-off boot must not inject, got %d blocks:\n%.400q", got, systemMessage(ctrl.History()))
	}
	reload := ctrl.MemorySystemReload()
	if reload == nil {
		t.Fatal("boot must wire MemorySystemReload")
	}
	if got := tl2136CountBlocks(reload(false)); got != 0 {
		t.Fatalf("switch-off reload must not inject, got %d blocks:\n%.600q", got, reload(false))
	}
}

func mustCwd(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("resolve cwd: %v", err)
	}
	return dir
}
