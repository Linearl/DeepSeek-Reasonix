package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/tool"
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

// persistInterruptedToolOnly seeds a crash-leftover artifact: the transcript
// (tool rounds, no assistant prose) is on disk while the meta is stuck at
// running→interrupted with no outcome — exactly what a killed process leaves
// behind before orphan reconciliation runs.
func persistInterruptedToolOnly(t *testing.T, store *SubagentStore, ref string) {
	t.Helper()
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "investigate"})
	toolRound(sess, "c1", "read_file", `{"path":"a.go"}`, "func A() {}")
	toolRound(sess, "c2", "grep", `{"pattern":"TODO"}`, "a.go:3: TODO fix")
	toolRound(sess, "c3", "read_file", `{"path":"b.go"}`, "func B() {}")
	if err := sess.Save(store.sessionPath(ref)); err != nil {
		t.Fatalf("save interrupted transcript: %v", err)
	}
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	meta.Status = SubagentInterrupted
	meta.UpdatedAt = meta.UpdatedAt.Add(-time.Minute)
	if err := store.saveMeta(meta); err != nil {
		t.Fatalf("saveMeta interrupted: %v", err)
	}
}

// tl2044 验收①（破坏即红对偶用例）：interrupted 子代理多轮工具调用无正文 →
// read_subagent_result 必须读到最后工具活动摘要+转录路径。修前 gate 拒绝（红），
// 段3 放宽后放行（绿）。
func TestTL2044ReadResultReturnsToolActivityForInterruptedWithoutProse(t *testing.T) {
	workspace := t.TempDir()
	store := NewSubagentStore(t.TempDir())
	spec := SubagentSpec{
		Kind:          "task",
		Name:          "task",
		WorkspaceRoot: workspace,
		ParentSession: "parent-session",
		SystemPrompt:  "sys",
		Registry:      tool.NewRegistry(),
	}
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	ref := run.Ref
	run.Release()
	persistInterruptedToolOnly(t, store, ref)

	reader := &SubagentResultTool{store: store, workspaceRoot: workspace}
	ctx := WithParentSession(context.Background(), "parent-session")
	got, err := reader.Execute(ctx, json.RawMessage(`{"ref":"`+ref+`"}`))
	if err != nil {
		t.Fatalf("read_subagent_result rejected an interrupted tool-only transcript: %v", err)
	}
	for _, want := range []string{
		"status=interrupted",
		"No final assistant text was produced",
		"- grep({\"pattern\":\"TODO\"}) -> a.go:3: TODO fix",
		"Full transcript persisted at",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("interrupted read missing %q:\n%s", want, got)
		}
	}
}

// tl2044 验收①对偶：终笔落地的 interrupted+cancelled（孤儿对账形态）同样放行，
// 且状态标注为 outcome 语义 cancelled。
func TestTL2044ReadResultReturnsToolActivityForCancelledTerminal(t *testing.T) {
	workspace := t.TempDir()
	store := NewSubagentStore(t.TempDir())
	spec := SubagentSpec{
		Kind:          "task",
		Name:          "task",
		WorkspaceRoot: workspace,
		ParentSession: "parent-session",
		SystemPrompt:  "sys",
		Registry:      tool.NewRegistry(),
	}
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	ref := run.Ref
	run.Release()
	persistInterruptedToolOnly(t, store, ref)
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	meta.Outcome = string(SubagentOutcomeCancelled)
	if err := store.saveMeta(meta); err != nil {
		t.Fatalf("saveMeta cancelled: %v", err)
	}

	reader := &SubagentResultTool{store: store, workspaceRoot: workspace}
	ctx := WithParentSession(context.Background(), "parent-session")
	got, err := reader.Execute(ctx, json.RawMessage(`{"ref":"`+ref+`"}`))
	if err != nil {
		t.Fatalf("read_subagent_result rejected interrupted+cancelled: %v", err)
	}
	if !strings.Contains(got, "status=cancelled") || !strings.Contains(got, "Last tool activity") {
		t.Fatalf("cancelled read missing status/summary markers:\n%s", got)
	}
}

// tl2044 验收③：段3 放行后 running 仍拒绝——转录可能正在被追加。
func TestTL2044ReadResultStillRejectsRunning(t *testing.T) {
	workspace := t.TempDir()
	store := NewSubagentStore(t.TempDir())
	spec := SubagentSpec{
		Kind:          "task",
		Name:          "task",
		WorkspaceRoot: workspace,
		ParentSession: "parent-session",
		SystemPrompt:  "sys",
		Registry:      tool.NewRegistry(),
	}
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	ref := run.Ref
	toolRound(run.Session, "c1", "read_file", "{}", "mid-write data")
	run.Release()

	reader := &SubagentResultTool{store: store, workspaceRoot: workspace}
	ctx := WithParentSession(context.Background(), "parent-session")
	if _, err := reader.Execute(ctx, json.RawMessage(`{"ref":"`+ref+`"}`)); err == nil || !strings.Contains(err.Error(), "still in progress") {
		t.Fatalf("running ref not rejected with in-progress error: err=%v", err)
	}
}

// tl2044：interrupted 但转录空（无可提取产出）→ 明确报错而非空串。
func TestTL2044ReadResultErrorsWhenInterruptedHasNothingToExtract(t *testing.T) {
	workspace := t.TempDir()
	store := NewSubagentStore(t.TempDir())
	spec := SubagentSpec{
		Kind:          "task",
		Name:          "task",
		WorkspaceRoot: workspace,
		ParentSession: "parent-session",
		SystemPrompt:  "sys",
		Registry:      tool.NewRegistry(),
	}
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	ref := run.Ref
	run.Release()
	// 落盘一个只有 system 的空壳转录（无任何可提取活动）。
	if err := NewSession("sys").Save(store.sessionPath(ref)); err != nil {
		t.Fatalf("save shell transcript: %v", err)
	}
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	meta.Status = SubagentInterrupted
	if err := store.saveMeta(meta); err != nil {
		t.Fatalf("saveMeta: %v", err)
	}

	reader := &SubagentResultTool{store: store, workspaceRoot: workspace}
	ctx := WithParentSession(context.Background(), "parent-session")
	if _, err := reader.Execute(ctx, json.RawMessage(`{"ref":"`+ref+`"}`)); err == nil || !strings.Contains(err.Error(), "no recoverable output") {
		t.Fatalf("interrupted empty transcript err = %v, want no-recoverable-output", err)
	}
}

// tl2044 验收②（破坏即红对偶用例）：孤儿对账必须写中断终笔——meta 含
// outcome=cancelled + partialSummary，不再只改 status。
func TestTL2044OrphanReconciliationWritesTerminalOutcomeAndSummary(t *testing.T) {
	sessionDir := t.TempDir()
	store := NewSubagentStore(filepath.Join(sessionDir, "subagents"))
	spec := testSubagentSpec(t, "review")
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	ref := run.Ref
	// 崩溃残留形态：转录已落盘（多轮工具调用无正文），meta 停在 running。
	toolRound(run.Session, "c1", "read_file", `{"path":"a.go"}`, "func A() {}")
	toolRound(run.Session, "c2", "grep", `{"pattern":"TODO"}`, "a.go:3: TODO fix")
	if err := run.Session.Save(store.sessionPath(ref)); err != nil {
		t.Fatalf("save crash-leftover transcript: %v", err)
	}
	run.Release()

	cleaned, err := store.CleanupStaleRunning()
	if err != nil {
		t.Fatalf("CleanupStaleRunning: %v", err)
	}
	if cleaned != 1 {
		t.Fatalf("cleaned = %d, want 1", cleaned)
	}
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	// 破坏即红锚：旧实现只改 status，outcome 与 partialSummary 均空。
	if meta.Status != SubagentInterrupted {
		t.Fatalf("status = %q, want interrupted", meta.Status)
	}
	if meta.Outcome != string(SubagentOutcomeCancelled) {
		t.Fatalf("outcome = %q, want cancelled terminal outcome", meta.Outcome)
	}
	for _, want := range []string{
		"Last tool activity",
		`- grep({"pattern":"TODO"}) -> a.go:3: TODO fix`,
		"Full transcript persisted at",
	} {
		if !strings.Contains(meta.PartialSummary, want) {
			t.Fatalf("partialSummary missing %q:\n%s", want, meta.PartialSummary)
		}
	}
}

// tl2044：孤儿对账时转录不存在（普通 task 派发无 autosave 即被 kill）→
// outcome 终笔照写、partialSummary 留空，对账本身不受阻断。
func TestTL2044OrphanReconciliationWithoutTranscriptKeepsOutcome(t *testing.T) {
	sessionDir := t.TempDir()
	store := NewSubagentStore(filepath.Join(sessionDir, "subagents"))
	spec := testSubagentSpec(t, "review")
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	ref := run.Ref
	if err := store.MarkRunning(run); err != nil {
		t.Fatalf("MarkRunning: %v", err)
	}
	run.Release()

	cleaned, err := store.CleanupStaleRunning()
	if err != nil {
		t.Fatalf("CleanupStaleRunning: %v", err)
	}
	if cleaned != 1 {
		t.Fatalf("cleaned = %d, want 1", cleaned)
	}
	meta, err := store.LoadMeta(ref)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if meta.Status != SubagentInterrupted || meta.Outcome != string(SubagentOutcomeCancelled) {
		t.Fatalf("terminal rewrite = status %q outcome %q, want interrupted+cancelled", meta.Status, meta.Outcome)
	}
	if meta.PartialSummary != "" {
		t.Fatalf("partialSummary = %q without a transcript, want empty", meta.PartialSummary)
	}
}

// tl2044 段6：失败 handback 的 agentId 行追加完整转录落盘路径提示。
func TestTL2044FailureHandbackIdentityLineCarriesTranscriptPath(t *testing.T) {
	store := NewSubagentStore(t.TempDir())
	spec := testSubagentSpec(t, "review")
	run, err := store.PrepareFresh(spec)
	if err != nil {
		t.Fatalf("PrepareFresh: %v", err)
	}
	defer run.Release()
	run.Session.Add(provider.Message{Role: provider.RoleUser, Content: "work"})

	subErr := NewSubagentRunError(run, context.Canceled)
	line := formatSubagentFailureIdentityLine(subErr.Outcome)
	wantPath := store.sessionPath(run.Ref)
	if !strings.Contains(line, "full transcript persisted at "+wantPath) {
		t.Fatalf("identity line missing transcript path %q:\n%s", wantPath, line)
	}
	// cancelled 语义分支同样带路径。
	subErr.Outcome.Status = SubagentOutcomeCancelled
	if line = formatSubagentFailureIdentityLine(subErr.Outcome); !strings.Contains(line, "full transcript persisted at "+wantPath) {
		t.Fatalf("cancelled identity line missing transcript path:\n%s", line)
	}
	// 端到端：FormatSubagentOutcome 的完整输出含该行。
	subErr.Outcome.Status = SubagentOutcomeFailed
	rendered := FormatSubagentOutcome(subErr.Outcome)
	if !strings.Contains(rendered, "agentId: "+run.Ref) || !strings.Contains(rendered, wantPath) {
		t.Fatalf("formatted outcome missing identity/path:\n%s", rendered)
	}
}

// tl2044 段6 对偶：ephemeral run（无 ref）路径提示不出现，原文案保持。
func TestTL2044EphemeralHandbackIdentityLineStaysUnchanged(t *testing.T) {
	line := formatSubagentFailureIdentityLine(SubagentOutcome{AgentID: "call_1"})
	if line != "agentId: call_1 (ephemeral run; no persisted transcript to resume)" {
		t.Fatalf("ephemeral identity line changed: %q", line)
	}
	// persisted outcome 但未填充 TranscriptPath（旧路径构造）→ 不追加空路径。
	line = formatSubagentFailureIdentityLine(SubagentOutcome{AgentID: "sa_x", Ref: "sa_x", Status: SubagentOutcomeFailed})
	if strings.Contains(line, "full transcript persisted at") {
		t.Fatalf("identity line appended an empty transcript path: %q", line)
	}
	if !strings.Contains(line, "non-resumable failure") {
		t.Fatalf("default branch text lost: %q", line)
	}
}
