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

// tl2516 验收1 的真实控制器形态：断线窗口里同一标签同时挂一条审批 + 一条问答
// （问答排在审批后面），重连后快照把两项都读出来；快照之后桌面处理其中一项，
// 迟到的重试不能让它复活；快照失败不能编码成空集。

// tl2516MixedTab：脚本回合先触发写审批，同时后台 goroutine 直接 c.Ask 排队
// （与控制包 tl2387BlockedAskAnsweredBehindFrontPrompt 同形），两项同时待决。
type tl2516MixedTab struct {
	tab    *WorkspaceTab
	ctrl   *control.Controller
	writer *tl2516Writer
	cards  chan event.Event // ApprovalRequest
	asks   chan event.Event // AskRequest
	dones  chan event.Event
	askGot chan []event.AskAnswer
	once   sync.Once
}

func newTl2516MixedTab(t *testing.T, app *App, tabID string) *tl2516MixedTab {
	t.Helper()
	root := t.TempDir()
	f := &tl2516MixedTab{
		writer: &tl2516Writer{},
		cards:  make(chan event.Event, 4),
		asks:   make(chan event.Event, 4),
		dones:  make(chan event.Event, 4),
		askGot: make(chan []event.AskAnswer, 1),
	}
	reg := tool.NewRegistry()
	reg.Add(f.writer)
	reg.Add(&agent.AskTool{})
	prov := &tl2516Scripted{turns: [][]provider.Chunk{
		{
			{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: "w1", Name: "write_file", Arguments: `{"path":"tl2516-mixed.txt"}`}},
			{Type: provider.ChunkDone},
		},
		{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}},
	}}
	ag := agent.New(prov, reg, agent.NewSession(""), agent.Options{}, event.Discard)
	f.ctrl = control.New(control.Options{
		Runner:   ag,
		Executor: ag,
		Policy:   permission.New("ask", nil, nil, nil),
		Sink: event.FuncSink(func(e event.Event) {
			switch e.Kind {
			case event.ApprovalRequest:
				select {
				case f.cards <- e:
				default:
				}
			case event.AskRequest:
				select {
				case f.asks <- e:
				default:
				}
			case event.TurnDone:
				select {
				case f.dones <- e:
				default:
				}
			}
		}),
		SessionDir:  root,
		SessionPath: filepath.Join(root, "session.jsonl"),
	})
	t.Cleanup(func() { f.ctrl.Cancel(); f.ctrl.Close() })
	f.ctrl.EnableInteractiveApproval()
	f.tab = &WorkspaceTab{ID: tabID, Scope: "global", DisabledMCP: map[string]ServerView{}}
	app.mu.Lock()
	app.tabs[f.tab.ID] = f.tab
	app.tabOrder = append(app.tabOrder, f.tab.ID)
	f.tab.Ctrl = f.ctrl
	app.mu.Unlock()
	// 排队问答：等审批卡面先出现再 Ask——问答排在审批后面（卡在审查锁后），
	// 身份先可见、卡后到（与控制包时序2夹具同形）。
	go func() {
		questions := []event.AskQuestion{
			{ID: "route", Header: "迁移", Prompt: "选哪条迁移路线？", Options: []event.AskOption{{Label: "影子表"}, {Label: "双写"}}},
		}
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			approvalFront := false
			for _, id := range f.ctrl.PendingPromptIdentities() {
				if id.Kind == control.PromptApproval {
					approvalFront = true
				}
			}
			if approvalFront {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		answers, err := f.ctrl.Ask(context.Background(), questions)
		if err == nil {
			f.askGot <- answers
		}
	}()
	f.ctrl.SubmitUserTurn("tl2516 mixed", "tl2516 mixed")
	return f
}

func (f *tl2516MixedTab) awaitAny(t *testing.T, what string) event.Event {
	t.Helper()
	select {
	case e := <-f.cards:
		return e
	case e := <-f.asks:
		return e
	case <-time.After(30 * time.Second):
		t.Fatalf("tab %s: timed out waiting for %s card", f.tab.ID, what)
		return event.Event{}
	}
}

// 断线窗口验收：审批+问答同标签同现 → 快照两项全读出 → 桌面拒绝审批 → 手机
// 迟到批审=already_decided（不可复活）→ 手机逐题答问成功 → 对账两态齐全。
func TestGatewayTabPromptsMixedTabRecoveryTL2516(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	f := newTl2516MixedTab(t, app, "tl2516-mixed")

	// 1) 审批卡先到；问答排在审批后面（卡在审查锁后），身份先可见、卡后到。
	card := f.awaitAny(t, "approval")
	if card.Kind != event.ApprovalRequest {
		t.Fatalf("first card = %+v, want the approval request", card.Kind)
	}
	approvalID := card.Approval.ID
	var askID string
	deadline := time.Now().Add(15 * time.Second)
	for {
		for _, id := range f.ctrl.PendingPromptIdentities() {
			if id.Kind == control.PromptAsk {
				askID = id.PromptID
			}
		}
		if askID != "" || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if askID == "" {
		t.Fatal("queued ask never became visible while the approval held the review lock")
	}

	// 2) 快照：两项都在，身份/类型齐备。
	snap := tl2516Payload(t, app.gatewayTabPrompts(f.tab.ID), "mixed snapshot")
	if snap["status"] != "complete" {
		t.Fatalf("snapshot = %+v, want complete", snap["status"])
	}
	raw, _ := json.Marshal(snap["requests"])
	var entries []servepool.TabPromptEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("snapshot entries = %+v, want both approval and ask", entries)
	}
	byID := map[string]servepool.TabPromptEntry{}
	for _, e := range entries {
		byID[e.RequestID] = e
	}
	if byID[approvalID].Kind != "approval" || byID[askID].Kind != "ask" {
		t.Fatalf("snapshot kinds = %+v", entries)
	}

	// 3) 桌面先处理审批（卡片路径拒绝）；拒绝后排队的问答带卡上前。
	identities := f.ctrl.PendingPromptIdentities()
	var approvalIdentity control.PromptIdentity
	for _, id := range identities {
		if id.PromptID == approvalID {
			approvalIdentity = id
		}
	}
	if approvalIdentity.PromptID == "" {
		t.Fatalf("approval identity gone: %+v", identities)
	}
	if err := app.ResolvePromptForTab(f.tab.ID, approvalID, approvalIdentity.TurnID, approvalIdentity.RuntimeEpoch, string(control.PromptApproval),
		PromptAnswerView{Allow: false, Feedback: "桌面先拒"}); err != nil {
		t.Fatalf("desktop deny err = %v", err)
	}
	askCard := f.awaitAny(t, "queued ask")
	if askCard.Kind != event.AskRequest || askCard.Ask.ID != askID {
		t.Fatalf("queued ask card = %+v, want ask %q", askCard.Kind, askID)
	}

	// 4) 快照后桌面已处理的那项：手机迟到批审不可复活。
	retry := app.gatewayTabAction(f.tab.ID, "approve", "dev-pixel", []byte(`{"requestId":"`+approvalID+`"}`))
	if retry.Status != 409 || retry.Code != "already_decided" {
		t.Fatalf("late approve = %+v, want 409 already_decided", retry)
	}

	// 5) 手机逐题答问（仍在待办）→ 问答收束。
	ans := app.gatewayTabAction(f.tab.ID, "answer", "dev-pixel", []byte(`{"requestId":"`+askID+`","answers":[{"questionId":"route","selected":["双写"]}]}`))
	ansPayload := tl2516Payload(t, ans, "mixed ask answer")
	if ansPayload["status"] != "answered" {
		t.Fatalf("ask answer payload = %+v", ansPayload)
	}

	// 6) 对账两态：审批=resolved(denied)，问答=resolved(answered)。
	d1 := tl2516Payload(t, app.gatewayTabPromptDetail(f.tab.ID, approvalID), "approval detail")
	if d1["state"] != "resolved" || d1["decision"] != "denied" {
		t.Fatalf("approval detail = %+v", d1)
	}
	d2 := tl2516Payload(t, app.gatewayTabPromptDetail(f.tab.ID, askID), "ask detail")
	if d2["state"] != "resolved" || d2["decision"] != "answered" {
		t.Fatalf("ask detail = %+v", d2)
	}

	// 7) 终局：拒绝采纳（动作零次），问答逐题一致回流，回合收束。
	done := <-f.dones
	if done.Err != nil {
		t.Fatalf("turn err = %v", done.Err)
	}
	if got := f.writer.count(); got != 0 {
		t.Fatalf("writer executions = %d, want 0", got)
	}
	select {
	case got := <-f.askGot:
		if len(got) != 1 || got[0].QuestionID != "route" || got[0].Selected[0] != "双写" {
			t.Fatalf("ask answers = %+v", got)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the queued ask to return")
	}
}
