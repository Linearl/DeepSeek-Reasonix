package agent

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2103 load 级验收矩阵（验收标准 2/5 对应件）：
//
//	#      验收项                                                                                        钉
//	T1     收敛验证（验收2）：中断轮损坏文件 load 一次 → repair 一次（+1 占位）→ Save 落盘修复 →          TestTL2103RepairConvergesAfterSave
//	      再 load 无 repair（grep 同文件 repair 次数=1）；normalizedDirty 清零
//	T2     熔断（验收5 破坏即红）：同一损坏文件进程内连续 load×3，repair 日志恰 1 条 INFO +               TestTL2103RepeatRepairStormBreakered
//	      1 条 WARN——不收敛形态有测试断言，重复风暴被截断
//	T3     root cause 破坏即红：host-origin 裸形态文件（tl2103 活体损坏）load 后零 repair、               TestTL2103HostShapeFileLoadsClean
//	      零 normalizedDirty——migrate 误判回归即红
//
// 破坏即红对偶语义：T1 守「save 侧持久化收敛」不回退（repairPending 禁用/删除即红）；
// T2 守熔断在位（删 memo 即红：日志条数回到 N）；T3 守 host 跳过（revert preview.go 即红）。

// tl2103InterruptedFile writes the interrupted-turn damage to a real session
// file: the last assistant turn carries a dangling tool call (no result), the
// shape NormalizeSession repairs by fabricating the placeholder tool result
// (+1 message, the 1499→1500 incident form).
func tl2103InterruptedFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: "", ToolCalls: []provider.ToolCall{{ID: "call1", Name: "read_file", Arguments: "{}"}}},
	}
	if err := writeSessionMessages(path, msgs); err != nil {
		t.Fatal(err)
	}
	return path
}

func countRepairLines(log string) int { return strings.Count(log, "transcript repaired on load") }
func countBreakerWarns(log string) int {
	return strings.Count(log, "non-convergence guard tripped")
}

func TestTL2103RepairConvergesAfterSave(t *testing.T) {
	path := tl2103InterruptedFile(t)
	buf, restore := tl1651TestCapture(t, slog.LevelInfo)
	defer restore()

	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sess.normalizedDirty {
		t.Fatal("fixture broken: interrupted turn was not repaired on load")
	}
	if got := countRepairLines(buf.String()); got != 1 {
		t.Fatalf("first load must log exactly one repair line, got %d:\n%s", got, buf.String())
	}
	buf.Reset()

	// Save persists the repair (repairPending forces the full rewrite that
	// lands the placeholder in the transcript).
	if err := sess.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}
	sess2, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if sess2.normalizedDirty {
		t.Fatal("repair did not converge: the saved transcript still needs repair on the next load (tl2103 acceptance 2)")
	}
	if got := countRepairLines(buf.String()); got != 0 {
		t.Fatalf("second load must not repair, got %d lines:\n%s", got, buf.String())
	}
}

func TestTL2103RepeatRepairStormBreakered(t *testing.T) {
	path := tl2103InterruptedFile(t)
	buf, restore := tl1651TestCapture(t, slog.LevelInfo)
	defer restore()

	for i := 0; i < 3; i++ {
		if _, err := LoadSession(path); err != nil {
			t.Fatal(err)
		}
	}
	if got := countRepairLines(buf.String()); got != 1 {
		t.Fatalf("three loads of the same damage must log exactly one repair line, got %d:\n%s", got, buf.String())
	}
	if got := countBreakerWarns(buf.String()); got != 1 {
		t.Fatalf("the non-convergence WARN must fire exactly once, got %d:\n%s", got, buf.String())
	}
}

func TestTL2103HostShapeFileLoadsClean(t *testing.T) {
	path := filepath.Join(t.TempDir(), "host.jsonl")
	// The live incident shape on disk: host-origin raw-less wrapped guidance
	// among normal turns (origin survives the checkpoint round trip).
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: "answer"},
		tl2103HostGuidanceShape(),
		{Role: provider.RoleUser, Content: "next"},
	}
	if err := writeSessionMessages(path, msgs); err != nil {
		t.Fatal(err)
	}
	buf, restore := tl1651TestCapture(t, slog.LevelInfo)
	defer restore()

	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if sess.normalizedDirty {
		t.Fatal("host-origin raw-less guidance must not flag the session repaired (tl2103 root cause regressed)")
	}
	if got := countRepairLines(buf.String()); got != 0 {
		t.Fatalf("host-shape file must load without any repair line, got %d:\n%s", got, buf.String())
	}
	// The raw-less host message keeps its display contract via the preview
	// fallback.
	if got := UserMessageText(sess.Messages[3]); got == "" {
		t.Fatal("host guidance display text must survive via the transient-stripped preview fallback")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
