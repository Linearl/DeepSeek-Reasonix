package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/sessiontemp"
	"reasonix/internal/tool"
)

// fakeRecaller 返回固定内容与记账读数，供 file 模式交付面测试。
type fakeRecaller struct {
	result tool.RecallResult
	got    tool.RecallRequest
}

func (f *fakeRecaller) RecallContext(_ context.Context, req tool.RecallRequest) (tool.RecallResult, error) {
	f.got = req
	return f.result, nil
}

func recallFileTestContext(t *testing.T, recaller *fakeRecaller) context.Context {
	t.Helper()
	m := sessiontemp.NewWithRoot(t.TempDir())
	m.Retain() // 控制器持有语义：Acquire 需要 owner
	t.Cleanup(m.Release)
	return sessiontemp.WithManager(tool.WithContextRecaller(context.Background(), recaller), m)
}

// file 模式：召回内容写进会话私有临时目录、只返回路径与记账，文件内容可读回。
func TestRecallFileModeWritesSessionTempFile(t *testing.T) {
	recaller := &fakeRecaller{result: tool.RecallResult{
		Text: "folded content about zephyrblade", Tokens: 42, BudgetLeft: 1000,
	}}
	ctx := recallFileTestContext(t, recaller)

	out, err := (RecallTool{}).Execute(ctx, json.RawMessage(`{"query":"zephyrblade","output_mode":"file"}`))
	if err != nil {
		t.Fatalf("file-mode recall: %v", err)
	}
	if recaller.got.OutputMode != "file" {
		t.Fatalf("output_mode not forwarded: %q", recaller.got.OutputMode)
	}
	start := strings.Index(out, "written to ") + len("written to ")
	end := strings.Index(out[start:], "\n")
	if end < 0 {
		t.Fatalf("no path line in output:\n%s", out)
	}
	path := strings.TrimSpace(out[start : start+end])
	if !filepath.IsAbs(path) {
		t.Fatalf("path not absolute: %q", path)
	}
	if !strings.Contains(out, "42 tokens metered") || !strings.Contains(out, "1000 left") {
		t.Fatalf("accounting footer missing:\n%s", out)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back %s: %v", path, err)
	}
	if string(content) != "folded content about zephyrblade" {
		t.Fatalf("file content mismatch: %q", content)
	}
	// 同目录命名唯一：连续两次写不互相覆盖。
	if _, err := (RecallTool{}).Execute(ctx, json.RawMessage(`{"query":"zephyrblade","output_mode":"file"}`)); err != nil {
		t.Fatalf("second file-mode recall: %v", err)
	}
}

// 无会话临时目录上下文（纯 ctx 直调）：诚实报错，不落主机公共临时目录。
func TestRecallFileModeWithoutSessionTempFails(t *testing.T) {
	recaller := &fakeRecaller{result: tool.RecallResult{Text: "x"}}
	ctx := tool.WithContextRecaller(context.Background(), recaller)
	_, err := (RecallTool{}).Execute(ctx, json.RawMessage(`{"query":"x","output_mode":"file"}`))
	if err == nil || !strings.Contains(err.Error(), "session temporary directory") {
		t.Fatalf("want session-temp absence error, got %v", err)
	}
}

// 未知 output_mode 拒绝；inline 默认行为不变（不写文件、直接返回渲染内容）。
func TestRecallFileModeUnknownModeAndInlineDefault(t *testing.T) {
	recaller := &fakeRecaller{result: tool.RecallResult{Text: "inline body", Tokens: 3, BudgetLeft: 9}}
	ctx := recallFileTestContext(t, recaller)

	if _, err := (RecallTool{}).Execute(ctx, json.RawMessage(`{"query":"x","output_mode":"pipe"}`)); err == nil || !strings.Contains(err.Error(), "unknown output_mode") {
		t.Fatalf("want unknown-mode refusal, got %v", err)
	}

	out, err := (RecallTool{}).Execute(ctx, json.RawMessage(`{"query":"x"}`))
	if err != nil {
		t.Fatalf("inline recall: %v", err)
	}
	if !strings.Contains(out, "inline body") {
		t.Fatalf("inline output lost content:\n%s", out)
	}
	if strings.Contains(out, "written to") {
		t.Fatalf("inline output must not write a file:\n%s", out)
	}
}
