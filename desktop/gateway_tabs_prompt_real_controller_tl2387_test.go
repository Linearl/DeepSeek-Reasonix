package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/permission"
	"reasonix/internal/provider"
	"reasonix/internal/servepool"
	"reasonix/internal/tool"
)

// tl2387 桌面侧全链：POST /tabs/<id>/deny|approve → gatewayTabAction 注册表 →
// resolveTabPassThrough（幂等缓存+身份查找+Kind 校验）→ 真实控制器 ResolvePromptExact。
// 时序矩阵 ×3 偶发口径在 internal/control 的 approval_final_decision_*_tl2387_test.go。

// tl2387Scripted 按脚本吐模型补全（与控制包 scriptedTurns 同形）。
type tl2387Scripted struct {
	mu    sync.Mutex
	turns [][]provider.Chunk
	call  int
}

func (s *tl2387Scripted) Name() string { return "tl2387-desktop-scripted" }

func (s *tl2387Scripted) Stream(_ context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	s.mu.Lock()
	i := s.call
	if i >= len(s.turns) {
		i = len(s.turns) - 1
	}
	s.call++
	chunks := s.turns[i]
	s.mu.Unlock()
	ch := make(chan provider.Chunk, len(chunks))
	for _, c := range chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

// tl2387Writer 是模拟动作计数器（写面，需审批）。
type tl2387Writer struct {
	mu    sync.Mutex
	calls int
}

func (w *tl2387Writer) Name() string        { return "write_file" }
func (w *tl2387Writer) Description() string { return "tl2387 counting writer" }
func (w *tl2387Writer) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)
}
func (w *tl2387Writer) ReadOnly() bool { return false }
func (w *tl2387Writer) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls++
	return "ok", nil
}
func (w *tl2387Writer) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

// tl2387Tab 是一个挂真实控制器的桌面标签夹具：脚本回合 + 卡片/TurnDone 通道。
type tl2387Tab struct {
	tab    *WorkspaceTab
	ctrl   *control.Controller
	writer *tl2387Writer
	cards  chan event.Event
	dones  chan event.Event
}

func newTl2387Tab(t *testing.T, app *App, tabID string) *tl2387Tab {
	t.Helper()
	root := t.TempDir()
	fixture := &tl2387Tab{
		writer: &tl2387Writer{},
		cards:  make(chan event.Event, 4),
		dones:  make(chan event.Event, 4),
	}
	reg := tool.NewRegistry()
	reg.Add(fixture.writer)
	prov := &tl2387Scripted{turns: [][]provider.Chunk{
		{
			{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "w1", Name: "write_file", Arguments: `{"path":"tl2387.txt"}`}},
			{Type: provider.ChunkDone},
		},
		{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}},
	}}
	ag := agent.New(prov, reg, agent.NewSession(""), agent.Options{}, event.Discard)
	fixture.ctrl = control.New(control.Options{
		Runner:   ag,
		Executor: ag,
		Policy:   permission.New("ask", nil, nil, nil),
		Sink: event.FuncSink(func(e event.Event) {
			switch e.Kind {
			case event.ApprovalRequest:
				select {
				case fixture.cards <- e:
				default:
				}
			case event.TurnDone:
				select {
				case fixture.dones <- e:
				default:
				}
			}
		}),
		SessionDir:  root,
		SessionPath: filepath.Join(root, "session.jsonl"),
	})
	t.Cleanup(func() { fixture.ctrl.Cancel(); fixture.ctrl.Close() })
	fixture.ctrl.EnableInteractiveApproval()

	fixture.tab = &WorkspaceTab{ID: tabID, Scope: "global", DisabledMCP: map[string]ServerView{}}
	app.mu.Lock()
	app.tabs[fixture.tab.ID] = fixture.tab
	app.tabOrder = append(app.tabOrder, fixture.tab.ID)
	fixture.tab.Ctrl = fixture.ctrl
	app.mu.Unlock()
	return fixture
}

func (f *tl2387Tab) awaitCard(t *testing.T) event.Event {
	t.Helper()
	select {
	case e := <-f.cards:
		return e
	case <-time.After(30 * time.Second):
		t.Fatalf("tab %s: timed out waiting for the approval card", f.tab.ID)
		return event.Event{}
	}
}

func (f *tl2387Tab) awaitTurnDone(t *testing.T) event.Event {
	t.Helper()
	select {
	case e := <-f.dones:
		return e
	case <-time.After(30 * time.Second):
		t.Fatalf("tab %s: timed out waiting for turn_done", f.tab.ID)
		return event.Event{}
	}
}

func tl2387Payload(t *testing.T, resp servepool.TabBridgeResponse, what string) map[string]any {
	t.Helper()
	if resp.Code != "" || resp.Payload == nil {
		t.Fatalf("%s = %+v, want a success payload", what, resp)
	}
	payload, ok := resp.Payload.(map[string]any)
	if !ok {
		t.Fatalf("%s payload = %T, want map", what, resp.Payload)
	}
	return payload
}

// 全链验收：拒 A 零执行、批 B 正常执行、重放走幂等缓存、跨标签错用 id 诚实 409。
func TestGatewayTabDenyRealControllerChainTL2387(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	tabA := newTl2387Tab(t, app, "tl2387-tab-a")
	tabB := newTl2387Tab(t, app, "tl2387-tab-b")

	// 生产提交形态：SubmitUserTurn（经准入，账本发 TurnID，身份栅栏有号）。
	tabA.ctrl.SubmitUserTurn("tl2387 edit", "tl2387 edit")
	tabB.ctrl.SubmitUserTurn("tl2387 edit", "tl2387 edit")
	cardA := tabA.awaitCard(t)
	cardB := tabB.awaitCard(t)

	// 1) 拒 A：回执 decided/denied，requestId 原样回显。
	respA := app.gatewayTabAction(tabA.tab.ID, "deny", "dev-a", []byte(`{"requestId":"`+cardA.Approval.ID+`","reason":"不要写"}`))
	payloadA := tl2387Payload(t, respA, "deny A")
	if payloadA["status"] != "decided" || payloadA["decision"] != "denied" || payloadA["requestId"] != cardA.Approval.ID {
		t.Fatalf("deny A payload = %+v, want decided/denied with the echoed requestId", payloadA)
	}

	// 2) 跨标签错用：B 上不存在的 requestId 去批 → 诚实 409，零副作用。
	// （requestId 是每控制器独立整数计数器，只在 tabId 作用域内有意义；A 的
	// 数字 id 在 B 上命中 B 自己的同号请求属设计契约而非漏洞。）
	wrongTab := app.gatewayTabAction(tabB.tab.ID, "approve", "dev-b", []byte(`{"requestId":"9999"}`))
	if wrongTab.Code == "" || wrongTab.Status != 409 {
		t.Fatalf("cross-tab approve with unknown id = %+v, want coded 409", wrongTab)
	}
	if got := tabB.writer.count(); got != 0 {
		t.Fatalf("rejected cross-tab call executed an action: %d", got)
	}

	// 3) 批 B：B 标签同类请求不受 A 的拒绝影响，独立走完整链路。
	respB := app.gatewayTabAction(tabB.tab.ID, "approve", "dev-b", []byte(`{"requestId":"`+cardB.Approval.ID+`"}`))
	payloadB := tl2387Payload(t, respB, "approve B")
	if payloadB["status"] != "decided" || payloadB["decision"] != "approved" {
		t.Fatalf("approve B payload = %+v, want decided/approved", payloadB)
	}

	// 4) 断线重连式重放 A 的拒绝：幂等缓存回放（idempotent:true），不触控制器。
	replayA := app.gatewayTabAction(tabA.tab.ID, "deny", "dev-a", []byte(`{"requestId":"`+cardA.Approval.ID+`"}`))
	payloadReplay := tl2387Payload(t, replayA, "deny A replay")
	if payloadReplay["idempotent"] != true {
		t.Fatalf("replay payload = %+v, want idempotent:true", payloadReplay)
	}

	// 5) 两端终局：A 拒绝后回合干净收束且模拟动作零次；B 批准后动作恰好一次。
	doneA := tabA.awaitTurnDone(t)
	if doneA.Err != nil {
		t.Fatalf("tab A turn err = %v, want clean completion after deny", doneA.Err)
	}
	doneB := tabB.awaitTurnDone(t)
	if doneB.Err != nil {
		t.Fatalf("tab B turn err = %v", doneB.Err)
	}
	if got := tabA.writer.count(); got != 0 {
		t.Fatalf("tab A writer executions = %d, want 0（成功采纳人工拒绝时模拟动作零次）", got)
	}
	if got := tabB.writer.count(); got != 1 {
		t.Fatalf("tab B writer executions = %d, want 1", got)
	}
}
