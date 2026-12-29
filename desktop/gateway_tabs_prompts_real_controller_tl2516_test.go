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

// tl2516 桌面侧全链（真实控制器）：快照读真实待办 → 逐题作答逐题一致 → 对账
// 拿权威终态 → 电脑先处理后手机不可覆盖 → 超时后明示未知不可复活。迟到重试
// 不能让已处理请求复活；快照失败不编码成空集。

// tl2516AskWriter/Scripted 与 tl2387 同形（写工具触发审批）。
type tl2516Scripted struct {
	mu    sync.Mutex
	turns [][]provider.Chunk
	call  int
}

func (s *tl2516Scripted) Name() string { return "tl2516-desktop-scripted" }

func (s *tl2516Scripted) Stream(_ context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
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

type tl2516Writer struct {
	mu    sync.Mutex
	calls int
}

func (w *tl2516Writer) Name() string        { return "write_file" }
func (w *tl2516Writer) Description() string { return "tl2516 counting writer" }
func (w *tl2516Writer) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)
}
func (w *tl2516Writer) ReadOnly() bool { return false }
func (w *tl2516Writer) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls++
	return "ok", nil
}
func (w *tl2516Writer) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

// tl2516AskTab 挂真实控制器的问答标签：脚本回合让 ask 工具问出两道题（生产
// 链路：ask 工具 → 控制器 Asker → AskRequest 卡片 → 网关逐题作答 → 工具结果）。
type tl2516AskTab struct {
	tab   *WorkspaceTab
	ctrl  *control.Controller
	cards chan event.Event
	dones chan event.Event
}

func newTl2516AskTab(t *testing.T, app *App, tabID string) *tl2516AskTab {
	t.Helper()
	root := t.TempDir()
	fixture := &tl2516AskTab{
		cards: make(chan event.Event, 4),
		dones: make(chan event.Event, 4),
	}
	askArgs := `{"questions":[` +
		`{"header":"迁移","question":"选哪条迁移路线？","options":[{"label":"影子表"},{"label":"双写"}]},` +
		`{"header":"范围","question":"带上哪些模块？","multiSelect":true,"options":[{"label":"网关"},{"label":"桌面"},{"label":"手机"}]}` +
		`]}`
	prov := &tl2516Scripted{turns: [][]provider.Chunk{
		{
			{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "ask-1", Name: "ask", Arguments: askArgs}},
			{Type: provider.ChunkDone},
		},
		{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}},
	}}
	reg := tool.NewRegistry()
	reg.Add(&agent.AskTool{})
	ag := agent.New(prov, reg, agent.NewSession(""), agent.Options{}, event.Discard)
	fixture.ctrl = control.New(control.Options{
		Runner:   ag,
		Executor: ag,
		Sink: event.FuncSink(func(e event.Event) {
			switch e.Kind {
			case event.AskRequest:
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
	// 生产提交形态：经准入发 TurnID，身份栅栏有号。
	fixture.ctrl.SubmitUserTurn("tl2516 ask", "tl2516 ask")
	return fixture
}

func (f *tl2516AskTab) awaitCard(t *testing.T) event.Event {
	t.Helper()
	select {
	case e := <-f.cards:
		return e
	case <-time.After(30 * time.Second):
		t.Fatalf("tab %s: timed out waiting for the ask card", f.tab.ID)
		return event.Event{}
	}
}

// tl2516ApprovalTab 与 newTl2387Tab 同形（写动作审批面）。
func newTl2516ApprovalTab(t *testing.T, app *App, tabID string, timeout time.Duration) (*WorkspaceTab, *control.Controller, *tl2516Writer, chan event.Event, chan event.Event) {
	t.Helper()
	root := t.TempDir()
	writer := &tl2516Writer{}
	cards := make(chan event.Event, 4)
	dones := make(chan event.Event, 4)
	reg := tool.NewRegistry()
	reg.Add(writer)
	prov := &tl2516Scripted{turns: [][]provider.Chunk{
		{
			{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "w1", Name: "write_file", Arguments: `{"path":"tl2516.txt"}`}},
			{Type: provider.ChunkDone},
		},
		{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}},
	}}
	ag := agent.New(prov, reg, agent.NewSession(""), agent.Options{}, event.Discard)
	ctrl := control.New(control.Options{
		Runner:   ag,
		Executor: ag,
		Policy:   permission.New("ask", nil, nil, nil),
		Sink: event.FuncSink(func(e event.Event) {
			switch e.Kind {
			case event.ApprovalRequest:
				select {
				case cards <- e:
				default:
				}
			case event.TurnDone:
				select {
				case dones <- e:
				default:
				}
			}
		}),
		SessionDir:      root,
		SessionPath:     filepath.Join(root, "session.jsonl"),
		ApprovalTimeout: timeout,
	})
	t.Cleanup(func() { ctrl.Cancel(); ctrl.Close() })
	ctrl.EnableInteractiveApproval()
	tab := &WorkspaceTab{ID: tabID, Scope: "global", DisabledMCP: map[string]ServerView{}}
	app.mu.Lock()
	app.tabs[tab.ID] = tab
	app.tabOrder = append(app.tabOrder, tab.ID)
	tab.Ctrl = ctrl
	app.mu.Unlock()
	// 生产提交形态：经准入发 TurnID，身份栅栏有号。
	ctrl.SubmitUserTurn("tl2516 edit", "tl2516 edit")
	return tab, ctrl, writer, cards, dones
}

func tl2516Payload(t *testing.T, resp servepool.TabBridgeResponse, what string) map[string]any {
	t.Helper()
	if resp.Code != "" || resp.Payload == nil {
		t.Fatalf("%s = %+v, want a success payload", what, resp)
	}
	raw, err := json.Marshal(resp.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s payload = %T, not object-shaped", what, resp.Payload)
	}
	return m
}

// 全链A：断线重连式问答恢复——快照读出真实两题（含单选/多选/选项/限制），
// 手机逐题给不同答案，控制器采纳的逐题答案与提交逐题一致；对账拿权威终态；
// 同答案重试=权威回执；不同答案=冲突不可覆盖。
func TestGatewayTabPromptsAskFullChainTL2516(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	fixture := newTl2516AskTab(t, app, "tl2516-ask")
	card := fixture.awaitCard(t)
	if len(card.Ask.Questions) != 2 || card.Ask.Questions[0].ID == "" || card.Ask.Questions[1].ID == "" {
		t.Fatalf("ask card questions = %+v, want two id-bearing questions", card.Ask.Questions)
	}
	q0, q1 := card.Ask.Questions[0].ID, card.Ask.Questions[1].ID
	if card.Ask.Questions[1].Multi != true {
		t.Fatalf("card q1 = %+v, want multiSelect", card.Ask.Questions[1])
	}

	// 1) 快照：真实待办（不是布尔提示），两题带选项与单多选限制。
	snap := tl2516Payload(t, app.gatewayTabPrompts(fixture.tab.ID), "ask snapshot")
	if snap["status"] != "complete" {
		t.Fatalf("snapshot = %+v, want complete", snap["status"])
	}
	raw, _ := json.Marshal(snap["requests"])
	var entries []servepool.TabPromptEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Kind != "ask" || !entries[0].DetailAvailable || len(entries[0].Questions) != 2 {
		t.Fatalf("snapshot entries = %+v", entries)
	}
	if entries[0].RequestID != card.Ask.ID {
		t.Fatalf("snapshot requestId = %s, want %s", entries[0].RequestID, card.Ask.ID)
	}
	if got := entries[0].Questions[1].Multi; !got {
		t.Fatalf("snapshot q1 multi = %+v", entries[0].Questions[1])
	}

	// 2) 逐题结构化作答：两题不同答案（恢复复制同文必红）。
	body := []byte(`{"requestId":"` + card.Ask.ID + `","answers":[
		{"questionId":"` + q0 + `","selected":["双写"]},
		{"questionId":"` + q1 + `","selected":["网关","手机"]}
	]}`)
	resp := app.gatewayTabAction(fixture.tab.ID, "answer", "dev-pixel", body)
	payload := tl2516Payload(t, resp, "structured answer")
	if payload["status"] != "answered" {
		t.Fatalf("answer payload = %+v", payload)
	}

	// 3) 对账=权威终态：控制器采纳的逐题答案与提交逐题一致（台账是 Ask 等待
	// 者实际收到的批次）。
	detail := tl2516Payload(t, app.gatewayTabPromptDetail(fixture.tab.ID, card.Ask.ID), "answered detail")
	if entries[0].TurnID == "" || detail["turnId"] != entries[0].TurnID {
		t.Fatalf("ask receipt lost the original turn: %+v", detail)
	}
	var stale map[string]any
	if err := json.Unmarshal(body, &stale); err != nil {
		t.Fatal(err)
	}
	stale["expectedTurnId"] = "another-turn"
	wantCoded(t, app.gatewayTabAction(fixture.tab.ID, "answer", "dev-pixel", tl2520Body(t, stale)), 409, "turn_changed", "old ask receipt")
	if detail["state"] != "resolved" || detail["outcome"] != "answered" || detail["decision"] != "answered" {
		t.Fatalf("answered detail = %+v", detail)
	}
	adopted := map[string][]string{}
	for _, raw := range detail["answers"].([]any) {
		m, _ := raw.(map[string]any)
		id, _ := m["questionId"].(string)
		sels, _ := m["selected"].([]any)
		vals := make([]string, 0, len(sels))
		for _, s := range sels {
			vals = append(vals, s.(string))
		}
		adopted[id] = vals
	}
	if sel := adopted[q0]; len(sel) != 1 || sel[0] != "双写" {
		t.Fatalf("adopted q0 = %+v, want [双写]", sel)
	}
	if sel := adopted[q1]; len(sel) != 2 || sel[0] != "网关" || sel[1] != "手机" {
		t.Fatalf("adopted q1 = %+v, want [网关 手机]", sel)
	}

	// 4) 同答案重试=权威回执，不二次执行（回合已收束，无第二次 ask 可挂）。
	retry := tl2516Payload(t, app.gatewayTabAction(fixture.tab.ID, "answer", "dev-pixel", body), "same retry")
	if retry["status"] != "answered" || retry["idempotent"] != true {
		t.Fatalf("same retry = %+v, want idempotent replay", retry)
	}

	// 5) 不同答案=409 不可覆盖。
	diff := app.gatewayTabAction(fixture.tab.ID, "answer", "dev-pixel", []byte(`{"requestId":"`+card.Ask.ID+`","answers":[
		{"questionId":"`+q0+`","selected":["影子表"]},
		{"questionId":"`+q1+`","selected":["网关"]}
	]}`))
	if diff.Status != 409 || diff.Code != "already_decided" {
		t.Fatalf("different retry = %+v, want 409 already_decided", diff)
	}

	// 6) 回合收束：ask 工具结果回流，脚本第二回合跑完。
	done := <-fixture.dones
	if done.Err != nil {
		t.Fatalf("turn err = %v", done.Err)
	}
}

// 全链B：电脑先处理（桌面卡片路径拒绝），手机迟到——同款动作按台账拿权威终态
// 回执（零台账缓存命中，纯台账对账），相反动作=already_decided 不可覆盖，模拟
// 动作零次执行。
func TestGatewayTabPromptsDesktopFirstReconcileTL2516(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	tab, ctrl, writer, cards, dones := newTl2516ApprovalTab(t, app, "tl2516-approval", 0)
	card := <-cards

	// 桌面卡片路径：Wails 绑定 ResolvePromptForTab（与桌面按钮同入口）拒绝。
	identities := ctrl.PendingPromptIdentities()
	if len(identities) != 1 {
		t.Fatalf("pending identities = %+v, want 1", identities)
	}
	err := app.ResolvePromptForTab(tab.ID, card.Approval.ID, identities[0].TurnID, identities[0].RuntimeEpoch, string(control.PromptApproval),
		PromptAnswerView{Allow: false, Feedback: "电脑端先拒了"})
	if err != nil {
		t.Fatalf("desktop deny err = %v", err)
	}

	// 手机迟到重试：同款 deny → 权威终态回执（网关幂等缓存没记过桌面路径的决定，
	// 这条回执只能来自台账）；approve 相反 → already_decided。
	denyRetry := tl2516Payload(t, app.gatewayTabAction(tab.ID, "deny", "dev-pixel", []byte(`{"requestId":"`+card.Approval.ID+`"}`)), "deny retry")
	if denyRetry["status"] != "decided" || denyRetry["decision"] != "denied" {
		t.Fatalf("deny retry payload = %+v, want authoritative denied", denyRetry)
	}
	if denyRetry["source"] != "controller" {
		t.Fatalf("deny retry = %+v, want source=controller (桌面路径不经网关缓存)", denyRetry)
	}
	approveRetry := app.gatewayTabAction(tab.ID, "approve", "dev-pixel", []byte(`{"requestId":"`+card.Approval.ID+`"}`))
	if approveRetry.Status != 409 || approveRetry.Code != "already_decided" {
		t.Fatalf("approve retry = %+v, want 409 already_decided (手机不能再次决定)", approveRetry)
	}

	// 终局：拒绝采纳，模拟动作零次。
	done := <-dones
	if done.Err != nil {
		t.Fatalf("turn err = %v", done.Err)
	}
	if got := writer.count(); got != 0 {
		t.Fatalf("writer executions = %d, want 0", got)
	}
	// 对账 GET 面同一结论。
	detail := tl2516Payload(t, app.gatewayTabPromptDetail(tab.ID, card.Approval.ID), "denied detail")
	if identities[0].TurnID == "" || detail["turnId"] != identities[0].TurnID {
		t.Fatalf("approval receipt lost the original turn: %+v", detail)
	}
	if detail["state"] != "resolved" || detail["outcome"] != "deny" || detail["decision"] != "denied" {
		t.Fatalf("denied detail = %+v", detail)
	}
}

// 全链C：审批超时——超时不是决议，快照回落为空集（complete+空数组），对账明示
// unknown，手机再答不可复活（no_pending_request），模拟动作零次。
func TestGatewayTabPromptsTimeoutUnknownTL2516(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	tab, _, writer, cards, dones := newTl2516ApprovalTab(t, app, "tl2516-timeout", 30*time.Millisecond)
	card := <-cards
	done := <-dones
	_ = done

	// 快照回落空集（等待中的请求已消失）。
	snap := tl2516Payload(t, app.gatewayTabPrompts(tab.ID), "timeout snapshot")
	if snap["status"] != "complete" {
		t.Fatalf("timeout snapshot = %+v, want complete", snap["status"])
	}
	if raw, _ := json.Marshal(snap["requests"]); raw != nil && string(raw) != "[]" && string(raw) != "null" {
		t.Fatalf("timeout snapshot requests = %s, want empty", raw)
	}
	// 对账明示 unknown（终态不可考，不代猜）。
	detail := tl2516Payload(t, app.gatewayTabPromptDetail(tab.ID, card.Approval.ID), "timeout detail")
	if detail["state"] != "unknown" {
		t.Fatalf("timeout detail = %+v, want unknown", detail["state"])
	}
	// 手机再答不可复活。
	retry := app.gatewayTabAction(tab.ID, "approve", "dev-pixel", []byte(`{"requestId":"`+card.Approval.ID+`"}`))
	if retry.Status != 409 || retry.Code != "no_pending_request" {
		t.Fatalf("timeout retry = %+v, want 409 no_pending_request (不可复活)", retry)
	}
	_ = dones
	if got := writer.count(); got != 0 {
		t.Fatalf("writer executions = %d, want 0 (超时不得执行动作)", got)
	}
}
