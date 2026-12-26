package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// tl2516 桌面桥三面：快照桥实现、answer v2 逐题作答、对账 GET 面+决议重试。
// 破坏即红：恢复若仍复制同文到各题/仅按标签匹配，「两题不同答案逐题一致」与
// 「跨标签同号零副作用」必红；对账若退回裸 409（不查台账）电脑先处理件必红。

// tl2516PromptStub 在 tl2222p3 stub 之上补快照/对账两个面。
type tl2516PromptStub struct {
	tl2222p3PromptStub
	approvals map[string]tl2516ApprovalDetail
	ledger    map[string]control.PromptFinalDecision
	tombstone map[string]bool
}

type tl2516ApprovalDetail struct {
	tool    string
	subject string
	kind    string
}

func (s *tl2516PromptStub) PendingApprovalDetail(promptID string) (tool, subject, approvalKind string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, hit := s.approvals[promptID]
	if !hit {
		return "", "", "", false
	}
	return d.tool, d.subject, d.kind, true
}

func (s *tl2516PromptStub) FinalPromptDecision(promptID string) (control.PromptFinalDecision, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dec, ok := s.ledger[promptID]
	return dec, ok
}

func (s *tl2516PromptStub) PromptWasResolved(promptID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tombstone[promptID]
}

// RuntimeStatus shadows the promoted (nil-interface) SessionAPI method so the
// snapshot's TurnEventSeq read stays a zero-value no-op on the stub.
func (s *tl2516PromptStub) RuntimeStatus() control.RuntimeStatus { return control.RuntimeStatus{} }

// tl2516ResolvedTombstoneStub 只有墓碑没有台账行（resolved_unknown 面）。
type tl2516ResolvedTombstoneStub struct {
	tl2222p3PromptStub
	tombstoned bool
}

func (s *tl2516ResolvedTombstoneStub) PromptWasResolved(string) bool { return s.tombstoned }
func (s *tl2516ResolvedTombstoneStub) FinalPromptDecision(string) (control.PromptFinalDecision, bool) {
	return control.PromptFinalDecision{}, false
}
func (s *tl2516ResolvedTombstoneStub) RuntimeStatus() control.RuntimeStatus {
	return control.RuntimeStatus{}
}

// newTl2516Fixture wires an app+tab with any stub controller and a trace recorder.
func newTl2516Fixture(t *testing.T, ctrl control.SessionAPI) (*App, *WorkspaceTab) {
	t.Helper()
	app, tab := newTabsBridgeFixtureTL2222(t)
	app.mu.Lock()
	tab.Ctrl = ctrl
	tab.SessionPath = "C:/ws/tl2516/sess-1.jsonl"
	app.mu.Unlock()
	app.gatewayPassThroughTrace = func(string, string, string, string, string) {}
	return app, tab
}

func tl2516Decode(t *testing.T, resp servepool.TabBridgeResponse) map[string]any {
	t.Helper()
	if resp.Code != "" || resp.Payload == nil {
		t.Fatalf("resp = %+v, want success payload", resp)
	}
	if payload, ok := resp.Payload.(map[string]any); ok {
		return payload
	}
	// Typed payloads go through the same JSON round-trip the gateway wire does.
	raw, err := json.Marshal(resp.Payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("payload %T not object-shaped: %v", resp.Payload, err)
	}
	return m
}

func tl2516Entries(t *testing.T, payload map[string]any) []servepool.TabPromptEntry {
	t.Helper()
	raw, err := json.Marshal(payload["requests"])
	if err != nil {
		t.Fatal(err)
	}
	var entries []servepool.TabPromptEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

// 快照·complete：一个审批+一个两题问答+一个 plan，逐字段核 requestId/kind/
// turnId/审批摘要/题目 id+选项+单多选；plan 类只显状态（无详情类型）。
func TestTl2516SnapshotCompleteAndStatusOnly(t *testing.T) {
	stub := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{
			identities: []control.PromptIdentity{
				{PromptID: "7", TurnID: "turn-3", RuntimeEpoch: "e", Kind: control.PromptApproval},
				{PromptID: "12", TurnID: "turn-4", RuntimeEpoch: "e", Kind: control.PromptAsk},
				{PromptID: "13", TurnID: "turn-4", RuntimeEpoch: "e", Kind: control.PromptPlan},
			},
			asks: map[string][]event.AskQuestion{
				"12": {
					{ID: "route", Header: "迁移", Prompt: "选哪条路线？", Options: []event.AskOption{{Label: "影子表", Description: "慢但稳"}, {Label: "双写"}}},
					{ID: "modules", Header: "范围", Prompt: "带哪些模块？", Multi: true, Options: []event.AskOption{{Label: "网关"}, {Label: "桌面"}}},
				},
			},
		},
		approvals: map[string]tl2516ApprovalDetail{
			"7": {tool: "write_file", subject: "tl2516.txt", kind: "tool"},
		},
	}
	app, tab := newTl2516Fixture(t, stub)
	payload := tl2516Decode(t, app.gatewayTabPrompts(tab.ID))
	if payload["status"] != "complete" {
		t.Fatalf("snapshot status = %+v, want complete", payload["status"])
	}
	entries := tl2516Entries(t, payload)
	if len(entries) != 3 {
		t.Fatalf("requests = %d, want 3", len(entries))
	}
	byID := map[string]servepool.TabPromptEntry{}
	for _, e := range entries {
		byID[e.RequestID] = e
		if e.Status != "pending" {
			t.Fatalf("entry %s status = %s, want pending", e.RequestID, e.Status)
		}
	}
	approval := byID["7"]
	if approval.Kind != "approval" || approval.TurnID != "turn-3" || !approval.DetailAvailable {
		t.Fatalf("approval entry = %+v", approval)
	}
	if approval.Tool != "write_file" || approval.Subject != "tl2516.txt" || approval.ApprovalKind != "tool" {
		t.Fatalf("approval detail = %+v, want write_file/tl2516.txt/tool", approval)
	}
	ask := byID["12"]
	if ask.Kind != "ask" || !ask.DetailAvailable || len(ask.Questions) != 2 {
		t.Fatalf("ask entry = %+v", ask)
	}
	q0, q1 := ask.Questions[0], ask.Questions[1]
	if q0.ID != "route" || q0.Multi || len(q0.Options) != 2 || q0.Options[0].Label != "影子表" || q0.Options[0].Description != "慢但稳" {
		t.Fatalf("q0 = %+v", q0)
	}
	if !q0.AllowText {
		t.Fatalf("q0 allowText = %+v, want constant true", q0.AllowText)
	}
	if q1.ID != "modules" || !q1.Multi || len(q1.Options) != 2 {
		t.Fatalf("q1 = %+v", q1)
	}
	plan := byID["13"]
	if plan.Kind != "plan" || plan.DetailAvailable {
		t.Fatalf("plan entry = %+v, want status-only (无详情类型只显示状态)", plan)
	}
}

// 快照·partial：问答详情读失败 → 该项降级状态行、整体 partial 且带说明；身份
// 集合原子，partial 不等于「其余为空」。
func TestTl2516SnapshotPartialDetail(t *testing.T) {
	stub := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{
			identities: []control.PromptIdentity{
				{PromptID: "12", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
				{PromptID: "14", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
			},
			asks: map[string][]event.AskQuestion{"12": {{ID: "q1"}}},
		},
	}
	app, tab := newTl2516Fixture(t, stub)
	payload := tl2516Decode(t, app.gatewayTabPrompts(tab.ID))
	if payload["status"] != "partial" {
		t.Fatalf("status = %+v, want partial", payload["status"])
	}
	if note, _ := payload["note"].(string); note == "" {
		t.Fatalf("note = %+v, want a gap note", payload["note"])
	}
	entries := tl2516Entries(t, payload)
	if len(entries) != 2 {
		t.Fatalf("requests = %d, want both entries (partial 不能读成空集)", len(entries))
	}
	for _, e := range entries {
		if e.RequestID == "14" && e.DetailAvailable {
			t.Fatalf("entry 14 = %+v, want status-only", e)
		}
	}
}

// 快照·空与错误：无待办=complete+空数组（显式空集）；无标签=404；控制器未就绪
// =409 workspace_starting；快照失败绝不能编码成 200 空集。
func TestTl2516SnapshotEmptyAndErrors(t *testing.T) {
	app, tab := newTl2516Fixture(t, &tl2516PromptStub{})
	payload := tl2516Decode(t, app.gatewayTabPrompts(tab.ID))
	if payload["status"] != "complete" {
		t.Fatalf("empty snapshot status = %+v", payload["status"])
	}
	entries := tl2516Entries(t, payload)
	if len(entries) != 0 {
		t.Fatalf("empty requests = %+v", entries)
	}
	wantCoded(t, app.gatewayTabPrompts("no-such-tab"), http.StatusNotFound, "tab_not_found", "unknown tab")
	app2, tab2 := newTl2516Fixture(t, &tl2516PromptStub{})
	app2.mu.Lock()
	tab2.Ctrl = nil
	app2.mu.Unlock()
	wantCoded(t, app2.gatewayTabPrompts(tab2.ID), http.StatusConflict, "workspace_starting", "controller not ready")
}

// 逐题作答·正例：单选、多选、自由文本分别往返；两题不同答案，控制器恰好收到
// 逐题一致的两份答案（恢复逐题复制同文时必红）。
func TestTl2516StructuredAnswerPerQuestion(t *testing.T) {
	stub := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{
			identities: []control.PromptIdentity{
				{PromptID: "12", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
			},
			asks: map[string][]event.AskQuestion{
				"12": {
					{ID: "route", Options: []event.AskOption{{Label: "影子表"}, {Label: "双写"}}},
					{ID: "modules", Multi: true, Options: []event.AskOption{{Label: "网关"}, {Label: "桌面"}, {Label: "手机"}}},
					{ID: "notes"},
				},
			},
		},
	}
	app, tab := newTl2516Fixture(t, stub)
	body := []byte(`{"requestId":"12","answers":[
		{"questionId":"route","selected":["双写"]},
		{"questionId":"modules","selected":["网关","手机"]},
		{"questionId":"notes","text":"先只迁订单库"}
	]}`)
	resp := app.gatewayTabAction(tab.ID, "answer", "dev-1", body)
	payload := mustOK(t, resp, "structured answer")
	if payload["status"] != "answered" || payload["requestId"] != "12" {
		t.Fatalf("payload = %+v", payload)
	}
	_, answer := stub.lastAnswer()
	if len(answer.Questions) != 3 {
		t.Fatalf("answer questions = %+v, want 3", answer.Questions)
	}
	got := map[string][]string{}
	for _, q := range answer.Questions {
		got[q.QuestionID] = q.Selected
	}
	if sel := got["route"]; len(sel) != 1 || sel[0] != "双写" {
		t.Fatalf("route = %+v, want [双写]", sel)
	}
	if sel := got["modules"]; len(sel) != 2 || sel[0] != "网关" || sel[1] != "手机" {
		t.Fatalf("modules = %+v, want [网关 手机]", sel)
	}
	if sel := got["notes"]; len(sel) != 1 || sel[0] != "先只迁订单库" {
		t.Fatalf("notes = %+v, want the free text", sel)
	}
}

// 逐题作答·反例：漏题/重复题号/未知题号（跨标签同号落此）/越界选项/单选多值/
// 空 answers/双臂/无臂——全部 400 且控制器零副作用（错误请求不得部分生效）。
func TestTl2516StructuredAnswerInvalidZeroEffect(t *testing.T) {
	stub := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{
			identities: []control.PromptIdentity{
				{PromptID: "12", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
			},
			asks: map[string][]event.AskQuestion{
				"12": {
					{ID: "route", Options: []event.AskOption{{Label: "影子表"}, {Label: "双写"}}},
					{ID: "modules", Multi: true, Options: []event.AskOption{{Label: "网关"}, {Label: "桌面"}}},
				},
			},
		},
	}
	cases := []struct {
		name string
		body string
	}{
		{"missing_question", `{"requestId":"12","answers":[{"questionId":"route","selected":["双写"]}]}`},
		{"duplicate_question", `{"requestId":"12","answers":[{"questionId":"route","selected":["双写"]},{"questionId":"route","selected":["影子表"]}]}`},
		{"unknown_question_cross_tab", `{"requestId":"12","answers":[{"questionId":"route","selected":["双写"]},{"questionId":"modules","selected":["网关"]},{"questionId":"9999","text":"x"}]}`},
		{"out_of_options", `{"requestId":"12","answers":[{"questionId":"route","selected":["双写"]},{"questionId":"modules","selected":["越界项"]}]}`},
		{"single_multi_values", `{"requestId":"12","answers":[{"questionId":"route","selected":["影子表","双写"]},{"questionId":"modules","selected":["网关"]}]}`},
		{"empty_answers", `{"requestId":"12","answers":[]}`},
		{"both_arms", `{"requestId":"12","answers":[{"questionId":"route","selected":["双写"],"text":"又写字"},{"questionId":"modules","selected":["网关"]}]}`},
		{"no_arm", `{"requestId":"12","answers":[{"questionId":"route"},{"questionId":"modules","selected":["网关"]}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, tab := newTl2516Fixture(t, stub)
			resp := app.gatewayTabAction(tab.ID, "answer", "", []byte(tc.body))
			if resp.Code == "" || resp.Status != http.StatusBadRequest {
				t.Fatalf("%s resp = %+v, want coded 400", tc.name, resp)
			}
			if stub.resolveCount() != 0 {
				t.Fatalf("%s executed a resolve — 错误请求不得部分生效", tc.name)
			}
		})
	}
}

// 逐题作答·单题 text 臂保留：恰好一题时 text 仍映射到该题；多题时 text=400
// （ambiguous_answer，多题必须逐题提交）。
func TestTl2516TextArmSingleQuestionOnly(t *testing.T) {
	single := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{identities: []control.PromptIdentity{
			{PromptID: "9", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
		},
			asks: map[string][]event.AskQuestion{"9": {{ID: "q1"}}}},
	}
	app, tab := newTl2516Fixture(t, single)
	resp := app.gatewayTabAction(tab.ID, "answer", "", []byte(`{"text":"继续"}`))
	mustOK(t, resp, "single-question text arm")
	if _, answer := single.lastAnswer(); answer.Questions[0].QuestionID != "q1" || answer.Questions[0].Selected[0] != "继续" {
		t.Fatalf("text arm answer = %+v", answer.Questions)
	}

	multi := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{identities: []control.PromptIdentity{
			{PromptID: "12", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
		},
			asks: map[string][]event.AskQuestion{
				"12": {{ID: "q1"}, {ID: "q2"}}},
		},
	}
	app2, tab2 := newTl2516Fixture(t, multi)
	wantCoded(t, app2.gatewayTabAction(tab2.ID, "answer", "", []byte(`{"text":"一句话答两题"}`)),
		http.StatusBadRequest, "ambiguous_answer", "text on a multi-question ask")
	if multi.resolveCount() != 0 {
		t.Fatal("ambiguous text arm executed a resolve")
	}
}

// 对账·pending：对账返回 pending+详情；未知请求=诚实 409。
func TestTl2516DetailPending(t *testing.T) {
	stub := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{identities: []control.PromptIdentity{
			{PromptID: "12", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
		},
			asks: map[string][]event.AskQuestion{"12": {{ID: "q1", Options: []event.AskOption{{Label: "A"}}}}}},
	}
	app, tab := newTl2516Fixture(t, stub)
	payload := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, "12"))
	if payload["state"] != "pending" || payload["requestId"] != "12" {
		t.Fatalf("detail = %+v", payload)
	}
	// Unknown id on a live tab: an honest state-bearing answer, not an error.
	unknownPayload := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, "999"))
	if unknownPayload["state"] != "unknown" {
		t.Fatalf("unknown-id detail = %+v, want state unknown", unknownPayload)
	}
}

// 对账·电脑先处理：桌面决议后（身份清空+台账有行），手机重试同款动作=权威终态
// 回执（200，零二次执行）；相反动作=409 already_decided——手机不能再次决定。
func TestTl2516ReconcileAfterDesktopDecision(t *testing.T) {
	stub := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{identities: []control.PromptIdentity{
			{PromptID: "7", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptApproval},
		}},
		ledger: map[string]control.PromptFinalDecision{
			"7": {PromptID: "7", Kind: control.PromptApproval, Outcome: "deny", Allow: false, DecidedAtUnix: 1700000000},
		},
	}
	app, tab := newTl2516Fixture(t, stub)
	stub.mu.Lock()
	stub.identities = nil // 桌面已处理：待办集合清空
	stub.mu.Unlock()

	samePayload := tl2516Decode(t, app.gatewayTabAction(tab.ID, "deny", "dev-2", []byte(`{"requestId":"7","reason":"晚到的重试"}`)))
	if samePayload["status"] != "decided" || samePayload["decision"] != "denied" {
		t.Fatalf("same-action retry payload = %+v, want the authoritative denied final", samePayload)
	}
	if samePayload["source"] != "controller" {
		t.Fatalf("retry payload = %+v, want source=controller", samePayload)
	}
	if stub.resolveCount() != 0 {
		t.Fatalf("reconcile executed a resolve; count = %d (手机不能再次决定)", stub.resolveCount())
	}

	cross := app.gatewayTabAction(tab.ID, "approve", "dev-2", []byte(`{"requestId":"7"}`))
	if cross.Status != http.StatusConflict || cross.Code != "already_decided" {
		t.Fatalf("opposite retry = %+v, want 409 already_decided", cross)
	}
	if stub.resolveCount() != 0 {
		t.Fatal("opposite retry executed a resolve")
	}
}

// 对账·已答问题重试：相同答案=200 权威回执；不同答案=409 且零二次执行。
func TestTl2516AnswerReconcileContent(t *testing.T) {
	stub := &tl2516PromptStub{
		tl2222p3PromptStub: tl2222p3PromptStub{identities: []control.PromptIdentity{
			{PromptID: "12", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk},
		}},
		ledger: map[string]control.PromptFinalDecision{
			"12": {PromptID: "12", Kind: control.PromptAsk, Outcome: "answered",
				Answers:       []event.AskAnswer{{QuestionID: "route", Selected: []string{"双写"}}},
				DecidedAtUnix: 1700000000},
		},
	}
	stub.mu.Lock()
	stub.identities = nil
	stub.mu.Unlock()
	app, tab := newTl2516Fixture(t, stub)

	samePayload := tl2516Decode(t, app.gatewayTabAction(tab.ID, "answer", "", []byte(`{"requestId":"12","answers":[{"questionId":"route","selected":["双写"]}]}`)))
	if samePayload["status"] != "answered" || samePayload["source"] != "controller" {
		t.Fatalf("same-answer retry = %+v", samePayload)
	}
	diff := app.gatewayTabAction(tab.ID, "answer", "", []byte(`{"requestId":"12","answers":[{"questionId":"route","selected":["影子表"]}]}`))
	if diff.Status != http.StatusConflict || diff.Code != "already_decided" {
		t.Fatalf("different-answer retry = %+v, want 409 already_decided", diff)
	}
	if stub.resolveCount() != 0 {
		t.Fatal("answer reconcile executed a resolve")
	}
}

// 对账·终态不可考：墓碑在而台账无行=already_resolved（终局未知明示）；无墓碑
// 无台账=诚实 no_pending_request（取消/超时/从未存在同臂，不代猜）。
func TestTl2516ReconcileUnknownArms(t *testing.T) {
	tomb := &tl2516ResolvedTombstoneStub{tombstoned: true}
	app, tab := newTl2516Fixture(t, tomb)
	resp := app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"7"}`))
	if resp.Status != http.StatusConflict || resp.Code != "already_resolved" {
		t.Fatalf("tombstone-only retry = %+v, want 409 already_resolved", resp)
	}
	if resp.Message == "" {
		t.Fatal("already_resolved must carry an outcome-unknown message")
	}

	app2, tab2 := newTl2516Fixture(t, &tl2516PromptStub{})
	wantCoded(t, app2.gatewayTabAction(tab2.ID, "approve", "", []byte(`{"requestId":"404"}`)),
		http.StatusConflict, "no_pending_request", "no tombstone no ledger")
}

// 对账·GET 面：resolved（权威终局含 outcome/decision/decidedAt）、resolved_unknown、
// unknown 三态逐态核。
func TestTl2516DetailResolvedStates(t *testing.T) {
	ledger := &tl2516PromptStub{
		ledger: map[string]control.PromptFinalDecision{
			"7": {PromptID: "7", Kind: control.PromptApproval, Outcome: "allow_once", Allow: true, DecidedAtUnix: 1700000000},
		},
	}
	ledger.mu.Lock()
	ledger.identities = nil
	ledger.mu.Unlock()
	app, tab := newTl2516Fixture(t, ledger)
	payload := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, "7"))
	if payload["state"] != "resolved" || payload["outcome"] != "allow_once" || payload["decision"] != "approved" {
		t.Fatalf("resolved detail = %+v", payload)
	}
	if payload["decidedAtUnix"].(float64) != 1700000000 {
		t.Fatalf("decidedAtUnix = %+v", payload["decidedAtUnix"])
	}

	app2, tab2 := newTl2516Fixture(t, &tl2516ResolvedTombstoneStub{tombstoned: true})
	payload2 := tl2516Decode(t, app2.gatewayTabPromptDetail(tab2.ID, "8"))
	if payload2["state"] != "resolved_unknown" {
		t.Fatalf("resolved_unknown detail = %+v", payload2)
	}

	app3, tab3 := newTl2516Fixture(t, &tl2516PromptStub{})
	payload3 := tl2516Decode(t, app3.gatewayTabPromptDetail(tab3.ID, "999"))
	if payload3["state"] != "unknown" {
		t.Fatalf("unknown detail = %+v", payload3)
	}
}
