package agent

import (
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2044 段1：latestSubagentPartialAnswer 扩数据源——最后 N 条工具调用+工具结果
// 摘要投影；正文空时降级；纯读口零新增落盘。

// toolRound appends one assistant tool-call round plus its tool-result message,
// the transcript shape of a forensic-style subagent mid-loop.
func toolRound(sess *Session, callID, name, args, result string) {
	sess.Add(provider.Message{
		Role:      provider.RoleAssistant,
		ToolCalls: []provider.ToolCall{{ID: callID, Name: name, Arguments: args}},
	})
	sess.Add(provider.Message{Role: provider.RoleTool, ToolCallID: callID, Name: name, Content: result})
}

func TestTL2044PartialAnswerFallsBackToToolActivityWhenNoProse(t *testing.T) {
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "research"})
	toolRound(sess, "c1", "read_file", `{"path":"a.go"}`, "func A() {}")
	toolRound(sess, "c2", "grep", `{"pattern":"TODO"}`, "a.go:3: TODO fix")
	toolRound(sess, "c3", "read_file", `{"path":"b.go"}`, "func B() {}")
	toolRound(sess, "c4", "read_file", `{"path":"c.go"}`, "func C() {}")

	got := latestSubagentPartialAnswer(sess, 0, `C:\store\sa_x.jsonl`)
	if got == "" {
		t.Fatal("empty fallback for a tool-only transcript, want tool-activity summary")
	}
	// 破坏即红锚：旧实现此处返回 ""。
	for _, want := range []string{
		"No final assistant text was produced",
		"- grep({\"pattern\":\"TODO\"}) -> a.go:3: TODO fix",
		"- read_file({\"path\":\"c.go\"}) -> func C() {}",
		`Full transcript persisted at C:\store\sa_x.jsonl`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("tool-activity summary missing %q:\n%s", want, got)
		}
	}
	// N=3：最新 3 条 call（c2/c3/c4），最旧的 c1 不入投影。
	if strings.Contains(got, "func A() {}") {
		t.Fatalf("oldest call c1 leaked past the N=3 window:\n%s", got)
	}
	// 最新优先：c4 行先于 c2 行出现。
	if strings.Index(got, "c.go") > strings.Index(got, "TODO fix") {
		t.Fatalf("summary not ordered most-recent-first:\n%s", got)
	}
}

func TestTL2044PartialAnswerKeepsProsePriorityOverToolActivity(t *testing.T) {
	sess := NewSession("sys")
	toolRound(sess, "c1", "read_file", "{}", "data")
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "conclusion text"})
	got := latestSubagentPartialAnswer(sess, 0, "")
	if got != "conclusion text" {
		t.Fatalf("prose-priority broken: got %q", got)
	}
}

func TestTL2044PartialAnswerKeepsLocalOnlyInterruptedTurn(t *testing.T) {
	sess := NewSession("sys")
	sess.Add(provider.Message{
		Role:            provider.RoleUser,
		Content:         "streamed text",
		LocalOnly:       true,
		InterruptedTurn: &provider.InterruptedTurnRecovery{},
	})
	got := latestSubagentPartialAnswer(sess, 0, "")
	if got != "streamed text" {
		t.Fatalf("LocalOnly interrupted-turn recovery broken: got %q", got)
	}
}

func TestTL2044ToolActivityEmptyWhenNoToolCalls(t *testing.T) {
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "prompt only"})
	if got := latestSubagentPartialAnswer(sess, 0, "C:\\store\\sa_x.jsonl"); got != "" {
		t.Fatalf("want empty summary for a transcript with no tool activity, got %q", got)
	}
}

func TestTL2044ToolActivityBoundsLongArgsAndResults(t *testing.T) {
	sess := NewSession("sys")
	long := strings.Repeat("x", 5000)
	toolRound(sess, "c1", "exec", `{"cmd":"`+long+`"}`, long)
	got := latestSubagentPartialAnswer(sess, 0, "")
	if len(got) > subagentPartialToolArgMaxBytes+subagentPartialToolResultMaxBytes+512 {
		t.Fatalf("projection not bounded: %d bytes\n%s", len(got), got)
	}
	if !strings.Contains(got, "…") {
		t.Fatalf("long arg/result not ellipsized:\n%s", got)
	}
}
