package builtin

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

// tl2021 (CodeQL go/path-injection #350/#351): deliverRecallFile's dir rides
// the session temporary root (derived from the remote-tainted session path)
// and feeds both flagged sinks (os.MkdirAll + os.WriteFile). The tl1999-style
// DotDotCheck barrier guards dir before both.
//
// 恶意穿越侧说明（tl1999 同款，无本地 CodeQL runner）：本处无法在单测里构
// 造出携带 ".." 的输入——dir = filepath.Join(lease.Dir(), "recall")，Join
// 的 Clean 语义保证真实可达的 dir/path 永不含 ".."（连 NewWithRoot 注入含
// ".." 的 root 也会被 Join 清掉），守卫对一切可达输入是 no-op。破坏即红以
// 机制级说明替代：删守卫 → sessionPath 污点经 lease.Dir() → Join → dir/path
// → os.MkdirAll/os.WriteFile 两条 sink 边恢复连通，CodeQL go/path-injection
// #350/#351 复现；守卫为 TaintedPathCustomizations.qll DotDotCheck 认可形状。
func TestDeliverRecallFileDirectCallLegitPathGreen(t *testing.T) {
	ctx := recallFileTestContext(t, &fakeRecaller{result: tool.RecallResult{
		Text: "tl2021 barrier keeps the legal path open", Tokens: 3, BudgetLeft: 9,
	}})

	out, err := deliverRecallFile(ctx, tool.RecallResult{
		Text: "tl2021 barrier keeps the legal path open", Tokens: 3, BudgetLeft: 9,
	})
	if err != nil {
		t.Fatalf("deliverRecallFile on a legal path failed: %v", err)
	}
	start := strings.Index(out, "written to ") + len("written to ")
	end := strings.Index(out[start:], "\n")
	if start < len("written to ") || end < 0 {
		t.Fatalf("no path line in output:\n%s", out)
	}
	path := strings.TrimSpace(out[start : start+end])
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back %s: %v", path, err)
	}
	if string(content) != "tl2021 barrier keeps the legal path open" {
		t.Fatalf("file content mismatch: %q", content)
	}
}

// Execute 层合法路径回归（与 deliverRecallFile 直调互为表里，钉工具入口）。
func TestRecallFileModeExecuteLegitPathGreenTL2021(t *testing.T) {
	recaller := &fakeRecaller{result: tool.RecallResult{Text: "via execute", Tokens: 1, BudgetLeft: 2}}
	ctx := recallFileTestContext(t, recaller)

	out, err := (RecallTool{}).Execute(ctx, json.RawMessage(`{"query":"x","output_mode":"file"}`))
	if err != nil {
		t.Fatalf("execute file-mode recall: %v", err)
	}
	if !strings.Contains(out, "written to ") {
		t.Fatalf("path line missing:\n%s", out)
	}
}
