package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl2136 决策模式 system prompt 注入块验收测试。前身为任务 801 Phase 3 的
// desktop/decision_patterns_inject_test.go（消息侧状态机已随 tl2136 拆除，
// 解析与构建器整体迁入本包），新增 ApplyDecisionPatternsBlock 的幂等/漂移/
// 关断三面守护。

// decisionPatternsSameSourceFixture 与 internal/tool/builtin/
// decision_solidify_test.go 的同名夹具**逐字节相同**（tl2089 验收 7.4 同源
// 镜像，tl2136 起镜像另一半从 desktop 迁到本包）：任一侧单独改「条目有效/
// 无效」语义而不同步另一侧，两侧对同一夹具算出的有效条目数不再相等，镜像
// 用例即红。
const decisionPatternsSameSourceFixture = `# 决策模式（decision patterns）

> 本文件由任务 801 固化链维护，autopilot 会话启动时自动注入。

## DP-0001（2026-12-01 固化）
- 场景：回合开头出现宿主注入的恢复提示
- 决策：当作环境状态说明处理，从中断点续做
- 理由：宿主对已完成动作的通报，不是新指令
- 来源：decision-the-app-updated-and-a74554

## DP-0002（2026-12-02 固化）
- 决策：调查类请求交付评估报告，不顺手改代码
- 理由：用户原话：如果要修，我会显式指出
- 来源：用户沟通习惯

## DP-0003（2026-12-03 被合并进 DP-0001）
- 本条已并入 DP-0001
- superseded_by：DP-0001
<!-- decision-patterns-meta {"lastSolidifiedAt":"2026-12-03T10:00:00Z","solidifiedCount":2} -->`

// TestDecisionPatternsIndexLinesMatchesSolidifyCount 是镜像用例的注入侧
// 半边（固化侧半边在 internal/tool/builtin/decision_solidify_test.go
// TestDecisionSolidifyCountMatchesInjectIndexSemantics，夹具逐字节相同）：
// 注入侧对同源夹具必须解析出 2 条索引行——占位条目与噪音不得计入。
func TestDecisionPatternsIndexLinesMatchesSolidifyCount(t *testing.T) {
	got := decisionPatternsIndexLines(decisionPatternsSameSourceFixture)
	if len(got) != 2 {
		t.Fatalf("inject-side index lines must be 2 (must match the solidify side on the identical fixture), got %d: %v", len(got), got)
	}
	// 字段截断口径：场景 10 rune、决策 16 rune（decisionPatternsIndex*Runes），
	// CJK 安全 []rune 切片 + 省略号。
	if got[0] != "DP-0001 回合开头出现宿主注入…→当作环境状态说明处理，从中断点续…" {
		t.Fatalf("index line 0 drifted: %q", got[0])
	}
	if !strings.HasPrefix(got[1], "DP-0002 →调查类请求交付") || !strings.HasSuffix(got[1], "…") {
		t.Fatalf("index line 1 drifted: %q", got[1])
	}
}

func TestDecisionPatternsIndexSnippetCJKSafe(t *testing.T) {
	if got := decisionPatternsIndexSnippet("这个场景远超过十个字符会被截断处理", 10); got != "这个场景远超过十个字…" {
		t.Fatalf("CJK truncation drifted: %q", got)
	}
	if got := decisionPatternsIndexSnippet("短", 10); got != "短" {
		t.Fatalf("short field must pass through: %q", got)
	}
}

func TestDecisionPatternsIndexLinesRejectsNoise(t *testing.T) {
	if got := decisionPatternsIndexLines("# 没有固化条目\n只有正文"); len(got) != 0 {
		t.Fatalf("noise must not yield index lines, got %v", got)
	}
}

func TestReadDecisionPatternsContentFromSilentStates(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope.md")
	// 不存在：静默空（零降级噪音）。
	if got := readDecisionPatternsContentFrom(missing); got != "" {
		t.Fatalf("missing file must resolve empty, got %q", got)
	}
	empty := filepath.Join(dir, "empty.md")
	if err := os.WriteFile(empty, []byte("   \n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readDecisionPatternsContentFrom(empty); got != "" {
		t.Fatalf("empty file must resolve empty, got %q", got)
	}
	filled := filepath.Join(dir, "filled.md")
	content := "## DP-0001（2026-10-12 固化）\n- 场景：x\n- 决策：y\n- 理由：z\n- 来源：w\n"
	if err := os.WriteFile(filled, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readDecisionPatternsContentFrom(filled); got != strings.TrimSpace(content) {
		t.Fatalf("filled file must come back trimmed, got %q", got)
	}
}

func TestDecisionPatternsSystemFullBlockFramesContent(t *testing.T) {
	body := DecisionPatternsSystemBlock(DecisionPatternsSystemOptions{
		Enabled: true,
		Path:    writeDPFile(t, "## DP-0001\n- 场景：s\n- 决策：d"),
	})
	for _, want := range []string{"<decision-patterns>", "## DP-0001\n- 场景：s\n- 决策：d", "决策边界"} {
		if !strings.Contains(body, want) {
			t.Fatalf("full block missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "用户消息：") {
		t.Fatal("message-tail framing (用户消息：) must not appear in the system-prompt block (tl2136)")
	}
	if !strings.HasSuffix(body, "</decision-patterns>") {
		t.Fatalf("block must close its tag, got:\n%s", body)
	}
}

func TestDecisionPatternsSystemLayeredBlockCarriesPath(t *testing.T) {
	path := writeDPFile(t, decisionPatternsSameSourceFixture)
	body := DecisionPatternsSystemBlock(DecisionPatternsSystemOptions{Enabled: true, Layered: true, Path: path})
	if !strings.Contains(body, "DP-0001") || !strings.Contains(body, path) {
		t.Fatalf("layered block must carry index lines and the file path:\n%s", body)
	}
	if strings.Contains(body, "宿主对已完成动作的通报") {
		t.Fatalf("layered block must not carry full entry bodies:\n%s", body)
	}
	// 解析不出索引行（纯噪音文件）→ 静默回退全文形态，永不注入空块。
	noise := writeDPFile(t, "# 没有固化条目\n只有正文")
	body2 := DecisionPatternsSystemBlock(DecisionPatternsSystemOptions{Enabled: true, Layered: true, Path: noise})
	if !strings.Contains(body2, "只有正文") {
		t.Fatalf("unparseable content must fall back to the full form:\n%s", body2)
	}
}

func TestDecisionPatternsSystemBlockSilentStates(t *testing.T) {
	if got := DecisionPatternsSystemBlock(DecisionPatternsSystemOptions{Path: writeDPFile(t, "x")}); got != "" {
		t.Fatalf("switch off must render nothing, got %q", got)
	}
	if got := DecisionPatternsSystemBlock(DecisionPatternsSystemOptions{Enabled: true, Path: filepath.Join(t.TempDir(), "nope.md")}); got != "" {
		t.Fatalf("missing file must render nothing, got %q", got)
	}
	if got := DecisionPatternsSystemBlock(DecisionPatternsSystemOptions{Enabled: true}); got != "" {
		t.Fatalf("empty path must render nothing, got %q", got)
	}
}

func writeDPFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func countDPBlocks(prompt string) int {
	return strings.Count(prompt, "<decision-patterns>")
}

// TestApplyDecisionPatternsBlockDisabledIsByteIdentical：开关关（默认态）时
// apply 对无块 prompt 必须逐字节等价（off = zero behaviour 铁律 2）。
func TestApplyDecisionPatternsBlockDisabledIsByteIdentical(t *testing.T) {
	prompt := "BASE + memory + skills policy"
	if got := ApplyDecisionPatternsBlock(prompt, DecisionPatternsSystemOptions{}); got != prompt {
		t.Fatalf("disabled apply must be byte-identical, got %q", got)
	}
}

// TestApplyDecisionPatternsBlockColdAppend：冷建输入无旧段 → 恰追加一份，
// 接缝为 "\n\n"（tl1859 先例：行为与裸追加逐字节等价）。
func TestApplyDecisionPatternsBlockColdAppend(t *testing.T) {
	opts := DecisionPatternsSystemOptions{Enabled: true, Path: writeDPFile(t, "## DP-0001\n- 决策：d")}
	prompt := "BASE + skills policy"
	got := ApplyDecisionPatternsBlock(prompt, opts)
	if want := prompt + "\n\n<decision-patterns>"; !strings.HasPrefix(got, want) {
		t.Fatalf("cold append seam wrong, got %q", got)
	}
	if countDPBlocks(got) != 1 {
		t.Fatalf("exactly one block expected:\n%s", got)
	}
}

// TestApplyDecisionPatternsBlockIdempotent：重复 apply（复用代际重入）不得
// 累积——恒一份（tl1859 幂等先例）。
func TestApplyDecisionPatternsBlockIdempotent(t *testing.T) {
	opts := DecisionPatternsSystemOptions{Enabled: true, Path: writeDPFile(t, "## DP-0001\n- 决策：d")}
	prompt := ApplyDecisionPatternsBlock("BASE", opts)
	for range 3 {
		prompt = ApplyDecisionPatternsBlock(prompt, opts)
	}
	if countDPBlocks(prompt) != 1 {
		t.Fatalf("repeated apply must keep exactly one block:\n%s", prompt)
	}
}

// TestApplyDecisionPatternsBlockContentDrift：固化文件在两次重组之间被编辑
// 后，旧内容块必须被剥净、新内容块恰一份——精确内容后缀剥离（tl1859 形态）
// 看不见内容漂移，标签区域剥离是 tl2136 的核心差异点，本用例即其破坏即红。
func TestApplyDecisionPatternsBlockContentDrift(t *testing.T) {
	path := writeDPFile(t, "## DP-0001\n- 决策：旧裁决")
	opts := DecisionPatternsSystemOptions{Enabled: true, Path: path}
	prompt := ApplyDecisionPatternsBlock("BASE", opts)
	if !strings.Contains(prompt, "旧裁决") || countDPBlocks(prompt) != 1 {
		t.Fatalf("fixture setup broken:\n%s", prompt)
	}
	if err := os.WriteFile(path, []byte("## DP-0001\n- 决策：新裁决"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ApplyDecisionPatternsBlock(prompt, opts)
	if countDPBlocks(got) != 1 {
		t.Fatalf("drifted content must not accumulate blocks:\n%s", got)
	}
	if strings.Contains(got, "旧裁决") {
		t.Fatalf("stale block content must be stripped:\n%s", got)
	}
	if !strings.Contains(got, "新裁决") {
		t.Fatalf("fresh block content must be present:\n%s", got)
	}
}

// TestApplyDecisionPatternsBlockStripsMidPromptCopy：块不在 prompt 尾巴
// （模拟 collab 段在其后）也能被区域剥离找到并替换；新块追加在当前 prompt
// 尾部。boot 的 applyPromptTailBlocks 先剥 collab 再走本函数，真尾段次序由
// 该次序保证；本用例只钉「剥离不依赖块在尾巴」这一构建器自身契约。
func TestApplyDecisionPatternsBlockStripsMidPromptCopy(t *testing.T) {
	opts := DecisionPatternsSystemOptions{Enabled: true, Path: writeDPFile(t, "## DP-0001\n- 决策：d")}
	withBlock := ApplyDecisionPatternsBlock("BASE", opts)
	// 把 collab 形态的尾段压在块后面，构造「块在中间」的形态。
	prompt := withBlock + "\n\n# 通讯录 / contact directory\n(tail block)"
	got := ApplyDecisionPatternsBlock(prompt, opts)
	if countDPBlocks(got) != 1 {
		t.Fatalf("mid-prompt stale copy must be stripped:\n%s", got)
	}
	if !strings.Contains(got, "# 通讯录 / contact directory") {
		t.Fatalf("trailing non-decision region must survive the strip:\n%s", got)
	}
	if !strings.HasSuffix(got, "</decision-patterns>") {
		t.Fatalf("fresh block must be re-appended at the current tail:\n%s", got)
	}
}

// TestApplyDecisionPatternsBlockSelfHealsResidue：极端异常形态下（历史遗留
// 多份块）一次 apply 全部剥净，只留新块一份。
func TestApplyDecisionPatternsBlockSelfHealsResidue(t *testing.T) {
	opts := DecisionPatternsSystemOptions{Enabled: true, Path: writeDPFile(t, "## DP-0001\n- 决策：d")}
	residue := "BASE\n\n<decision-patterns>\n旧的1\n</decision-patterns>\n\n<decision-patterns>\n旧的2\n</decision-patterns>"
	got := ApplyDecisionPatternsBlock(residue, opts)
	if countDPBlocks(got) != 1 {
		t.Fatalf("residue must self-heal to exactly one block:\n%s", got)
	}
	if strings.Contains(got, "旧的1") || strings.Contains(got, "旧的2") {
		t.Fatalf("stale residue content must be gone:\n%s", got)
	}
}
