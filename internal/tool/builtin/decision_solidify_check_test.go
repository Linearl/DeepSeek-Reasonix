package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDecisionSolidifyCheckFlagsSameTopicEntries 覆盖 check 动作的核心行为：
// 同一件事被固化两次时，必须报出疑似同题对。
func TestDecisionSolidifyCheckFlagsSameTopicEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	body := `# 决策模式（decision patterns）

## DP-0001（2026-12-08 固化）
- 场景：给 tasklist 里的件标状态、关单时
- 决策：用户说关闭就标 verified，说取消才标 cancelled
- 理由：用户 2026-10-06 纠正
- 来源：关闭-verified口径-20261006

## DP-0002（2026-12-08 固化）
- 场景：给 tasklist 里的件标状态、关单的时候
- 决策：用户说关闭就标 verified，说取消才是 cancelled
- 理由：同一件事被固化两次
- 来源：关闭-verified口径-20261006

## DP-0003（2026-12-08 固化）
- 场景：估算某项变更会多付多少 token 时
- 决策：先定位变更点在请求前缀中的位置
- 理由：用户 2026-12-08 纠正
- 来源：前缀缓存失效面-20261208
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	out, err := tl.Execute(context.Background(), writeArgs("check"))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	var res decisionPatternCheckResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("check output must be JSON: %v\n%s", err, out)
	}
	if res.TotalEntries != 3 {
		t.Fatalf("totalEntries must be 3, got %d", res.TotalEntries)
	}
	found := false
	for _, p := range res.SuspectPairs {
		if (p.A == "DP-0001" && p.B == "DP-0002") || (p.A == "DP-0002" && p.B == "DP-0001") {
			found = true
		}
	}
	if !found {
		t.Fatalf("DP-0001/DP-0002 must be flagged as same-topic, got %+v", res.SuspectPairs)
	}
	// 不相关的条目不该被牵连进来。
	for _, p := range res.SuspectPairs {
		if strings.Contains(p.A, "0003") || strings.Contains(p.B, "0003") {
			t.Fatalf("DP-0003 is unrelated and must not be flagged: %+v", p)
		}
	}
}

// TestDecisionSolidifyCheckIsReadOnly 是 check 动作的对偶用例：它是只读的，
// 不得改写文档。破坏即红 —— 若 check 顺手写了文件，此用例必须失败。
func TestDecisionSolidifyCheckIsReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	body := `# 决策模式（decision patterns）

## DP-0001（2026-12-08 固化）
- 场景：给 tasklist 里的件标状态、关单时
- 决策：用户说关闭就标 verified
- 理由：用户 2026-10-06 纠正
- 来源：关闭-verified口径-20261006

## DP-0002（2026-12-08 固化）
- 场景：给 tasklist 里的件标状态、关单的时候
- 决策：用户说关闭就标 verified
- 理由：同一件事被固化两次
- 来源：关闭-verified口径-20261006
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	if _, err := tl.Execute(context.Background(), writeArgs("check")); err != nil {
		t.Fatalf("check: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("check must not rewrite the file:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// TestDecisionSolidifyCheckDistinctEntriesNotFlagged 验证判据不误伤：两条主题
// 不同但用词相近的条目不应被判为同题。
func TestDecisionSolidifyCheckDistinctEntriesNotFlagged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decision-patterns.md")
	body := `# 决策模式（decision patterns）

## DP-0001（2026-12-08 固化）
- 场景：用户凭经验质疑既有结论时
- 决策：不辩解，立即派活核实并回四选一结论
- 理由：用户第一直觉常来自现场
- 来源：决策六条判据-20261005

## DP-0002（2026-12-08 固化）
- 场景：向用户解释技术问题、机制原理时
- 决策：专业解释之外额外再给一段通俗版
- 理由：用户 2026-10-10 指令原话
- 来源：技术解释双轨-20261010
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	tl := NewDecisionSolidifyTool(fakeSolidifySource{}, path, 5, false)
	out, err := tl.Execute(context.Background(), writeArgs("check"))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	var res decisionPatternCheckResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("check output must be JSON: %v", err)
	}
	if len(res.SuspectPairs) != 0 {
		t.Fatalf("distinct entries must not be flagged, got %+v", res.SuspectPairs)
	}
}
