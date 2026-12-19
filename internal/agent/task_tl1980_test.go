package agent

// tl1980 模块 3：子代理派发 trace link 行测试——复用既有 mock provider 派发
// 面（TestTaskToolInjectsWorkspaceContextIntoSubagentPrompt 同构），断言
// 派发恰好落一行 relation=subagent 的 link（删/改判即红）。

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func TestTaskDispatchEmitsSubagentTraceLink(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "answer"},
		{Type: provider.ChunkDone},
	}}
	task := NewTaskTool(sub, nil, tool.NewRegistry(), 20, 0, 0, 0, 0.0, "", "sys", nil, 0, "", "", nil).
		WithTranscripts(NewSubagentStore(t.TempDir()), t.TempDir(), "base-model", "base-effort")

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	if _, err := task.Execute(testTaskContext(), []byte(`{"prompt":"inspect project"}`)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	slog.SetDefault(prev)

	links := []string{}
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, `msg="desktop: turn trace link"`) {
			links = append(links, line)
		}
	}
	if len(links) != 1 {
		t.Fatalf("link 行数=%d want 1:\n%s", len(links), buf.String())
	}
	line := links[0]
	for _, want := range []string{"feature=turn-trace", "relation=subagent", "trace_id="} {
		if !strings.Contains(line, want) {
			t.Fatalf("link 行缺 %q:\n%s", want, line)
		}
	}
}
