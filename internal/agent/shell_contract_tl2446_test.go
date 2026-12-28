package agent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2446 验收三件套：门禁形态 deny+改写、警告形态放行+提醒、普通管道绝不拦截。
// 三个 e2e 用例只依赖既有 API，修前即可编译实跑（红先证据）。

// TestGatePipeViewerDeniedWithRewriteTl2446 验收②：门禁判定形态——验证器经
// 管道把退出码让给末段 viewer（tail/head/grep/less/tee）→ deny 且附可复制
// 改写建议（pipefail 形态，退出码取首个非零段）。
func TestGatePipeViewerDeniedWithRewriteTl2446(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "bash", readOnly: false})
	prov := &scriptedProvider{name: "p", turns: [][]provider.Chunk{
		{toolCallChunk("m1", "bash", `{"command":"go test ./... | tail -5"}`), {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "ok"}, {Type: provider.ChunkDone}},
	}}
	a := New(prov, reg, NewSession(""), Options{}, event.Discard)
	if err := a.Run(withNoClosedLoop(context.Background()), "test"); err != nil {
		t.Fatal(err)
	}
	got := toolResultByID(a.sess.conversation, "m1")
	if strings.Contains(got, "bash done") {
		t.Fatalf("gate pipe-viewer command was executed: %q", got)
	}
	if !strings.Contains(got, "pipefail") {
		t.Fatalf("gate deny lacks a copyable pipefail rewrite suggestion: %q", got)
	}
}

func TestVitestPipeViewerDeniedWithRewriteTl2446(t *testing.T) {
	var calls int32
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "bash", readOnly: false, calls: &calls})
	prov := &scriptedProvider{name: "p", turns: [][]provider.Chunk{
		{toolCallChunk("m1", "bash", `{"command":"npx vitest run src/lib/foo.test.ts 2>&1 | tail -40"}`), {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "ok"}, {Type: provider.ChunkDone}},
	}}
	a := New(prov, reg, NewSession(""), Options{}, event.Discard)
	if err := a.Run(withNoClosedLoop(context.Background()), "test"); err != nil {
		t.Fatal(err)
	}
	got := toolResultByID(a.sess.conversation, "m1")
	if atomic.LoadInt32(&calls) != 0 || strings.Contains(got, "bash done") {
		t.Fatalf("Vitest pipe-viewer command was executed (%d calls): %q", atomic.LoadInt32(&calls), got)
	}
	if !strings.Contains(got, "pipefail") {
		t.Fatalf("Vitest pipe-viewer deny lacks a correction suggestion: %q", got)
	}
}

// TestInlineInterpreterPipePassesWithExitAdvisoryTl2446 验收③：警告形态——
// 内联解释器接管道（python -c … | wc -l）→ 放行执行，结果附一行含
// 「退出码=末段」语义的醒目 warning。
func TestInlineInterpreterPipePassesWithExitAdvisoryTl2446(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "bash", readOnly: false})
	prov := &scriptedProvider{name: "p", turns: [][]provider.Chunk{
		{toolCallChunk("m1", "bash", `{"command":"python3 -c 'print(1)' | wc -l"}`), {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "ok"}, {Type: provider.ChunkDone}},
	}}
	a := New(prov, reg, NewSession(""), Options{}, event.Discard)
	if err := a.Run(withNoClosedLoop(context.Background()), "test"); err != nil {
		t.Fatal(err)
	}
	got := toolResultByID(a.sess.conversation, "m1")
	if !strings.Contains(got, "bash done") {
		t.Fatalf("interpreter pipe must not be blocked: %q", got)
	}
	if !strings.Contains(got, "退出码=末段") {
		t.Fatalf("executed pipe result lacks the exit-status advisory: %q", got)
	}
}

// TestPlainPipeCommandNeverBlockedTl2446 验收①（破坏即红对偶）：普通管道
// ls | grep foo 必须放行，绝不拦截。
func TestPlainPipeCommandNeverBlockedTl2446(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "bash", readOnly: false})
	prov := &scriptedProvider{name: "p", turns: [][]provider.Chunk{
		{toolCallChunk("m1", "bash", `{"command":"ls | grep foo"}`), {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "ok"}, {Type: provider.ChunkDone}},
	}}
	a := New(prov, reg, NewSession(""), Options{}, event.Discard)
	if err := a.Run(withNoClosedLoop(context.Background()), "test"); err != nil {
		t.Fatal(err)
	}
	got := toolResultByID(a.sess.conversation, "m1")
	if !strings.Contains(got, "bash done") {
		t.Fatalf("plain pipe command must execute: %q", got)
	}
	if strings.Contains(got, "blocked:") {
		t.Fatalf("plain pipe command must never be blocked: %q", got)
	}
}
