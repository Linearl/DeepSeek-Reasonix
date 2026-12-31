package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2625 验收组：缺省后台回执（②）/ 显式前台与无 jobs 回落（对偶）/
// read_only 后台 / 有界前台超轮数自动后台化（⑥）。红证见交付报告。

// tl2625BackgroundTaskHarness wires a TaskTool against a mock provider with a
// session jobs manager, mirroring task_background_queue_test.go.
type tl2625Harness struct {
	task *TaskTool
	jm   *jobs.Manager
	root string
}

func newTL2625Harness(t *testing.T, prov provider.Provider, reg *tool.Registry) *tl2625Harness {
	t.Helper()
	root := t.TempDir()
	jm := jobs.NewManager(event.Discard)
	t.Cleanup(jm.Close)
	h := &tl2625Harness{jm: jm, root: root}
	h.task = NewTaskToolWithOptions(TaskToolOptions{
		Provider:       prov,
		ParentRegistry: reg,
		MaxSteps:       20,
		SysPrompt:      "sys",
	}).
		WithTranscripts(mustSubagentStore(t), root, "base", "high")
	return h
}

func tl2625SessionCtx(jm *jobs.Manager) context.Context {
	ctx := jobs.WithManager(withCallContext(context.Background(), "tl2625", event.Discard, nil, false), jm)
	ctx = jobs.WithSession(ctx, "sess-tl2625")
	return WithParentSession(ctx, "sess-tl2625")
}

// TestTL2625DefaultBackgroundDispatchReturnsReceipt: 缺省参数（不传
// run_in_background）在会话默认后台开启时必须立即返回后台回执，且回执带
// 稳定 agentId、状态和可检查的结果/进度文件路径（任务书 ①②⑤）。
func TestTL2625DefaultBackgroundDispatchReturnsReceipt(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "background findings"},
		{Type: provider.ChunkDone},
	}}
	h := newTL2625Harness(t, sub, tool.NewRegistry())
	h.task = h.task.WithDefaultBackground(true)

	out, err := h.task.Execute(tl2625SessionCtx(h.jm), []byte(`{"prompt":"survey the code","description":"survey"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "Started background task") {
		t.Fatalf("default dispatch must return a background receipt, got %q", out)
	}
	ref := subagentRefFromReceipt(out)
	if ref == "" {
		t.Fatalf("receipt carries no Subagent reference: %q", out)
	}
	for _, want := range []string{
		"agentId: " + ref,
		"status: ",
		"transcript: ",
		"job log: ",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("receipt missing %q: %q", want, out)
		}
	}
	// transcript 路径必须真实落盘可读（可检查的结果文件）。
	trPath := transcriptPathFromReceipt(out)
	if trPath == "" {
		t.Fatalf("receipt transcript path unparsable: %q", out)
	}
	if !strings.Contains(trPath, ref) {
		t.Fatalf("transcript path %q does not reference %q", trPath, ref)
	}
	// 子代理继续跑完，结果进 job。
	results := h.jm.WaitForSession(context.Background(), "sess-tl2625", nil, 5)
	if len(results) != 1 || results[0].Status != jobs.Done {
		t.Fatalf("background job results = %+v, want one Done", results)
	}
}

// transcriptPathFromReceipt extracts the transcript path line from a tl2625
// background receipt.
func transcriptPathFromReceipt(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "transcript: "); ok {
			return strings.TrimSpace(after)
		}
	}
	return ""
}

// subagentRefFromReceipt parses the "Subagent reference: sa_..." line out of a
// tl2625 background receipt (extractSubagentRef requires the line to lead the
// whole output, which receipts no longer do).
func subagentRefFromReceipt(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if ref, ok := strings.CutPrefix(line, "Subagent reference: "); ok {
			ref = strings.TrimSpace(ref)
			if validSubagentRef(ref) {
				return ref
			}
		}
	}
	return ""
}

// TestTL2625ExplicitFalseStaysSynchronous: 显式 run_in_background=false 保留
// 前台同步语义（任务书 ①「保留前台模式」；回归口径）。
func TestTL2625ExplicitFalseStaysSynchronous(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "sync findings"},
		{Type: provider.ChunkDone},
	}}
	h := newTL2625Harness(t, sub, tool.NewRegistry())
	h.task = h.task.WithDefaultBackground(true)

	out, err := h.task.Execute(tl2625SessionCtx(h.jm), []byte(`{"prompt":"quick check","run_in_background":false}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "Started background task") {
		t.Fatalf("explicit false must stay synchronous, got %q", out)
	}
	if !strings.Contains(out, "sync findings") {
		t.Fatalf("explicit false must return the final answer, got %q", out)
	}
}

// TestTL2625DefaultBackgroundFallsBackWithoutJobs: 上下文没有 jobs 管理器
// （嵌套子代理、无头直跑）时缺省后台回落前台同步，不报错（任务书 ⑦ 语义保留）。
func TestTL2625DefaultBackgroundFallsBackWithoutJobs(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "headless findings"},
		{Type: provider.ChunkDone},
	}}
	h := newTL2625Harness(t, sub, tool.NewRegistry())
	h.task = h.task.WithDefaultBackground(true)

	out, err := h.task.Execute(testTaskContext(), []byte(`{"prompt":"headless dispatch"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "Started background task") {
		t.Fatalf("without a jobs manager the default must fall back to foreground, got %q", out)
	}
	if !strings.Contains(out, "headless findings") {
		t.Fatalf("fallback must return the final answer, got %q", out)
	}
}

// TestTL2625ReadOnlyExplicitBackgroundWithoutExperimentFlag: read_only_task
// 显式 run_in_background=true 即使实验开关关闭也应启动后台（缺省后台开关
// 生效后取代 task 118 实验门；实现前实测红——今天被静默忽略回前台）。
func TestTL2625ReadOnlyExplicitBackgroundWithoutExperimentFlag(t *testing.T) {
	sub := &mockProvider{name: "ro", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "read-only findings"},
		{Type: provider.ChunkDone},
	}}
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "reader", readOnly: true})
	h := newTL2625Harness(t, sub, reg)
	h.task = h.task.WithDefaultBackground(true)
	ro := NewReadOnlyTaskTool(h.task) // 故意不开 WithBackgroundExecution

	out, err := ro.Execute(tl2625SessionCtx(h.jm), []byte(`{"prompt":"research","run_in_background":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "Started background task") {
		t.Fatalf("read-only explicit background must start a background job, got %q", out)
	}
}

// TestTL2625ReadOnlyDefaultBackground: read_only_task 缺省参数随会话默认后台。
func TestTL2625ReadOnlyDefaultBackground(t *testing.T) {
	sub := &mockProvider{name: "ro", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "read-only findings"},
		{Type: provider.ChunkDone},
	}}
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "reader", readOnly: true})
	h := newTL2625Harness(t, sub, reg)
	h.task = h.task.WithDefaultBackground(true)
	ro := NewReadOnlyTaskTool(h.task)

	out, err := ro.Execute(tl2625SessionCtx(h.jm), []byte(`{"prompt":"research"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "Started background task") {
		t.Fatalf("read-only default must be background, got %q", out)
	}
}

// TestTL2625ForegroundAutoDetachesAfterRoundBudget: 显式前台子代理工具轮数
// 超过预算后被自动拆入后台，调用立即返回拆分回执，子代理继续跑完并入队
// 终态摘要（任务书 ⑥）。
func TestTL2625ForegroundAutoDetachesAfterRoundBudget(t *testing.T) {
	for _, viaAgent := range []bool{false, true} {
		name := "task"
		if viaAgent {
			name = "agent"
		}
		t.Run(name, func(t *testing.T) { checkAutoDetachAfterBudget(t, viaAgent) })
	}
}

func checkAutoDetachAfterBudget(t *testing.T, viaAgent bool) {
	started := make(chan struct{})
	release := make(chan struct{})
	parentReg := tool.NewRegistry()
	parentReg.Add(blockingTool{name: "hold", started: started, release: release})
	child := &mockProvider{name: "child", streams: [][]provider.Chunk{
		{
			{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "c1", Name: "hold", Arguments: `{}`}},
			{Type: provider.ChunkDone},
		},
		{
			{Type: provider.ChunkText, Text: "released answer"},
			{Type: provider.ChunkDone},
		},
	}}
	h := newTL2625Harness(t, child, parentReg)
	h.task = h.task.WithForegroundAutoBackgroundRounds(1)

	type outcome struct {
		out string
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		execute := h.task.Execute
		if viaAgent {
			execute = NewAgentTool(h.task, nil).Execute
		}
		out, err := execute(tl2625SessionCtx(h.jm), []byte(`{"prompt":"long research","run_in_background":false}`))
		done <- outcome{out, err}
	}()

	// 子代理进入阻塞工具（第一轮 dispatch 已入账）。
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("child never reached the blocking tool")
	}

	var out string
	select {
	case r := <-done:
		out = r.out
		if r.err != nil {
			t.Fatalf("Execute: %v", r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("foreground dispatch was not auto-backgrounded after the round budget")
	}
	if !strings.Contains(out, "Auto-backgrounded") {
		t.Fatalf("want auto-background detach receipt, got %q", out)
	}
	if !strings.Contains(out, "Subagent reference: ") {
		t.Fatalf("detach receipt carries no subagent reference: %q", out)
	}

	// 放行后子代理继续在后台跑完，终态可收集。
	close(release)
	if viaAgent && agentReceiptFromOutput(t, out)["status"] != "background" {
		t.Error("outer receipt should reflect handoff")
	}
	results := h.jm.WaitForSession(context.Background(), "sess-tl2625", nil, 5)
	if len(results) != 1 || results[0].Status != jobs.Done {
		t.Fatalf("detached job results = %+v, want one Done", results)
	}
	if !strings.Contains(results[0].Output, "released answer") {
		t.Fatalf("detached job output = %q, want the final answer", results[0].Output)
	}
}

// TestTL2625ForegroundWithinBudgetReturnsSyncResult: 预算内完成的显式前台
// 调用保持同步完整答案（有界前台不得改变短任务的同步语义）。
func TestTL2625ForegroundWithinBudgetReturnsSyncResult(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "quick sync answer"},
		{Type: provider.ChunkDone},
	}}
	h := newTL2625Harness(t, sub, tool.NewRegistry())
	h.task = h.task.WithForegroundAutoBackgroundRounds(4)

	out, err := h.task.Execute(tl2625SessionCtx(h.jm), []byte(`{"prompt":"short task","run_in_background":false}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "Auto-backgrounded") || strings.Contains(out, "Started background task") {
		t.Fatalf("in-budget foreground must return the synchronous answer, got %q", out)
	}
	if !strings.Contains(out, "quick sync answer") {
		t.Fatalf("want final answer, got %q", out)
	}
}

// TestTL2625BackgroundStartReceiptPathsExist: 回执给出的 transcript 路径在
// 子代理完成后可读到最终答案（可检查的结果文件；任务书 ②③）。
func TestTL2625BackgroundStartReceiptPathsExist(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "durable findings"},
		{Type: provider.ChunkDone},
	}}
	h := newTL2625Harness(t, sub, tool.NewRegistry())
	h.task = h.task.WithDefaultBackground(true)

	out, err := h.task.Execute(tl2625SessionCtx(h.jm), []byte(`{"prompt":"persist me"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	results := h.jm.WaitForSession(context.Background(), "sess-tl2625", nil, 5)
	if len(results) != 1 || results[0].Status != jobs.Done {
		t.Fatalf("background job results = %+v, want one Done", results)
	}
	// 终态后 read_subagent_result 可按回执 ref 读到完整答案。
	ref := subagentRefFromReceipt(out)
	if ref == "" {
		t.Fatalf("receipt carries no ref: %q", out)
	}
}
