package main

import (
	"errors"
	"net/http"
	"sync"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// tl2222p3 desktop-side tests: the approve/deny/answer pass-through actions
// over a stub controller (the REAL controller chain is pinned in
// internal/control/gateway_passthrough_tl2222p3_test.go; the collab trace's
// store half is pinned in internal/desktop/collab). Contract points:
// every decision rides ResolvePromptExact (fail-closed coded 409 family),
// requestId replays are idempotent (no second resolve), cross-action reuse
// of a requestId conflicts, and every success writes exactly one audit
// trace — remove the trace call or the idempotency cache and the matching
// test goes red (破坏即红).

// tl2222p3PromptStub is a controller stub exposing just the exact-decision
// surface the bridge consumes.
type tl2222p3PromptStub struct {
	stubSessionAPI
	mu         sync.Mutex
	identities []control.PromptIdentity
	asks       map[string][]event.AskQuestion
	resolveErr error
	resolved   []control.PromptIdentity
	answers    []control.PromptAnswer
}

func (s *tl2222p3PromptStub) PendingPromptIdentities() []control.PromptIdentity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]control.PromptIdentity(nil), s.identities...)
}

func (s *tl2222p3PromptStub) ResolvePromptExact(identity control.PromptIdentity, answer control.PromptAnswer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolved = append(s.resolved, identity)
	s.answers = append(s.answers, answer)
	return s.resolveErr
}

func (s *tl2222p3PromptStub) PendingAskQuestions(promptID string) []event.AskQuestion {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asks[promptID]
}

func (s *tl2222p3PromptStub) resolveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.resolved)
}

func (s *tl2222p3PromptStub) lastAnswer() (control.PromptIdentity, control.PromptAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.answers) == 0 {
		return control.PromptIdentity{}, control.PromptAnswer{}
	}
	return s.resolved[len(s.resolved)-1], s.answers[len(s.answers)-1]
}

// newPromptFixture gives an app+tab with the stub controller and a trace
// recorder wired, returning the recorder's captured entries.
func newPromptFixture(t *testing.T, stub *tl2222p3PromptStub) (*App, *WorkspaceTab, *[]string) {
	t.Helper()
	app, tab := newTabsBridgeFixtureTL2222(t)
	app.mu.Lock()
	tab.Ctrl = stub
	tab.SessionPath = "C:/ws/tl2222p3/sess-1.jsonl"
	app.mu.Unlock()
	var mu sync.Mutex
	traces := &[]string{}
	app.gatewayPassThroughTrace = func(sessionPath, action, requestID, deviceID, summary string) {
		mu.Lock()
		defer mu.Unlock()
		*traces = append(*traces, sessionPath+"\x00"+action+"\x00"+requestID+"\x00"+deviceID+"\x00"+summary)
	}
	return app, tab, traces
}

func traceCount(traces *[]string) int {
	return len(*traces)
}

func mustOK(t *testing.T, resp servepool.TabBridgeResponse, what string) map[string]any {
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

func wantCoded(t *testing.T, resp servepool.TabBridgeResponse, status int, code, what string) {
	t.Helper()
	if resp.Status != status || resp.Code != code {
		t.Fatalf("%s = %+v, want %d %s", what, resp, status, code)
	}
}

// TestGatewayApproveEquivalentTL2222p3 (验收: GC approve 待决审批=等效桌面批
// 准): the approve action resolves through the EXACT boundary with allow-once
// semantics, answers the decided receipt, and writes one audit trace carrying
// the session/device/request. The remote-open marker is untouched.
func TestGatewayApproveEquivalentTL2222p3(t *testing.T) {
	stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{{
		PromptID: "7", TurnID: "turn-3", RuntimeEpoch: "epoch-1", Kind: control.PromptApproval,
	}}}
	app, tab, traces := newPromptFixture(t, stub)
	app.mu.Lock()
	tab.RemoteOpenedBy = "gateway:dev-1"
	app.mu.Unlock()

	resp := app.gatewayTabAction(tab.ID, "approve", "dev-pixel", []byte(`{"requestId":"7"}`))
	payload := mustOK(t, resp, "approve")
	if payload["status"] != "decided" || payload["decision"] != "approved" || payload["requestId"] != "7" {
		t.Fatalf("approve payload = %+v, want decided/approved/7", payload)
	}
	id, answer := stub.lastAnswer()
	if id.PromptID != "7" || answer.Allow != true || answer.Session || answer.Persist {
		t.Fatalf("stub saw identity=%+v answer=%+v, want prompt 7 allow-once", id, answer)
	}
	if traceCount(traces) != 1 {
		t.Fatalf("traces = %d, want exactly 1 (破坏即红: 摘信件留痕此断言红)", traceCount(traces))
	}
	app.mu.RLock()
	marker := tab.RemoteOpenedBy
	app.mu.RUnlock()
	if marker != "gateway:dev-1" {
		t.Fatalf("remote-open marker changed to %q — 审批/回答不碰来源标记", marker)
	}
}

// TestGatewayDenyCarriesReasonTL2222p3 (验收: GC deny=等效桌面拒绝): the typed
// reason rides the deny feedback (the tl1480 arm the desktop card uses).
func TestGatewayDenyCarriesReasonTL2222p3(t *testing.T) {
	stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{{
		PromptID: "8", TurnID: "turn-3", RuntimeEpoch: "epoch-1", Kind: control.PromptApproval,
	}}}
	app, tab, _ := newPromptFixture(t, stub)
	resp := app.gatewayTabAction(tab.ID, "deny", "dev-2", []byte(`{"requestId":"8","reason":"不要动那个目录"}`))
	payload := mustOK(t, resp, "deny")
	if payload["status"] != "decided" || payload["decision"] != "denied" {
		t.Fatalf("deny payload = %+v", payload)
	}
	_, answer := stub.lastAnswer()
	if answer.Allow != false || answer.Feedback != "不要动那个目录" {
		t.Fatalf("deny answer = %+v, want allow=false with the reason as feedback", answer)
	}
}

// TestGatewayAnswerEquivalentTL2222p3 (验收: GC answer Ask=等效桌面作答): the
// text keys to the REAL question ids (a fabricated id would read as
// "(left unanswered)" on the model side) and the payload reports answered.
func TestGatewayAnswerEquivalentTL2222p3(t *testing.T) {
	stub := &tl2222p3PromptStub{
		identities: []control.PromptIdentity{{
			PromptID: "12", TurnID: "turn-4", RuntimeEpoch: "epoch-2", Kind: control.PromptAsk,
		}},
		asks: map[string][]event.AskQuestion{
			"12": {{ID: "q1", Header: "数据库", Prompt: "选哪条迁移路线？"}},
		},
	}
	app, tab, traces := newPromptFixture(t, stub)
	resp := app.gatewayTabAction(tab.ID, "answer", "dev-3", []byte(`{"text":"走影子表双写"}`))
	payload := mustOK(t, resp, "answer")
	if payload["status"] != "answered" || payload["requestId"] != "12" {
		t.Fatalf("answer payload = %+v", payload)
	}
	_, answer := stub.lastAnswer()
	if len(answer.Questions) != 1 || answer.Questions[0].QuestionID != "q1" || len(answer.Questions[0].Selected) != 1 || answer.Questions[0].Selected[0] != "走影子表双写" {
		t.Fatalf("answer questions = %+v, want the text on the real question id", answer.Questions)
	}
	if traceCount(traces) != 1 {
		t.Fatalf("answer traces = %d, want 1", traceCount(traces))
	}
}

// TestGatewayAnswerSolePendingAskTL2222p3: an answer without requestId
// resolves THE one pending ask; with several it refuses to guess
// (ambiguous_request) and with none it answers no_pending_request.
func TestGatewayAnswerSolePendingAskTL2222p3(t *testing.T) {
	askID := func(id string) control.PromptIdentity {
		return control.PromptIdentity{PromptID: id, TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk}
	}
	askQs := func(id string) map[string][]event.AskQuestion {
		return map[string][]event.AskQuestion{id: {{ID: "q-" + id}}}
	}

	// Sole ask: no requestId needed.
	stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{askID("21")}, asks: askQs("21")}
	app, tab, _ := newPromptFixture(t, stub)
	resp := app.gatewayTabAction(tab.ID, "answer", "", []byte(`{"text":"继续"}`))
	mustOK(t, resp, "sole-ask answer")
	if id, _ := stub.lastAnswer(); id.PromptID != "21" {
		t.Fatalf("sole-ask answer hit %q, want 21", id.PromptID)
	}

	// Two pending asks: ambiguity is a coded conflict, never a guess.
	stub2 := &tl2222p3PromptStub{identities: []control.PromptIdentity{askID("21"), askID("22")}, asks: askQs("21")}
	app2, tab2, _ := newPromptFixture(t, stub2)
	wantCoded(t, app2.gatewayTabAction(tab2.ID, "answer", "", []byte(`{"text":"继续"}`)),
		http.StatusConflict, "ambiguous_request", "two-ask answer without requestId")

	// No pending ask at all: honest no_pending_request.
	stub3 := &tl2222p3PromptStub{}
	app3, tab3, _ := newPromptFixture(t, stub3)
	wantCoded(t, app3.gatewayTabAction(tab3.ID, "answer", "", []byte(`{"text":"继续"}`)),
		http.StatusConflict, "no_pending_request", "answer with nothing pending")
}

// TestGatewayRequestIdIdempotentTL2222p3 (破坏即红: 摘幂等键 → 第二次会再次
// resolve，计数变 2 此断言红): a retried approve replays the recorded success
// (200, idempotent:true) WITHOUT re-executing; the same requestId under a
// different action is a coded conflict, not a replay.
func TestGatewayRequestIdIdempotentTL2222p3(t *testing.T) {
	stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{{
		PromptID: "7", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptApproval,
	}}}
	app, tab, _ := newPromptFixture(t, stub)

	first := app.gatewayTabAction(tab.ID, "approve", "dev-1", []byte(`{"requestId":"7"}`))
	mustOK(t, first, "first approve")
	replay := app.gatewayTabAction(tab.ID, "approve", "dev-1", []byte(`{"requestId":"7"}`))
	payload := mustOK(t, replay, "approve replay")
	if payload["idempotent"] != true {
		t.Fatalf("replay payload = %+v, want idempotent:true", payload)
	}
	if stub.resolveCount() != 1 {
		t.Fatalf("resolve count = %d after retry, want 1 (幂等=不二次执行)", stub.resolveCount())
	}
	// Cross-action reuse of the same requestId: spent.
	wantCoded(t, app.gatewayTabAction(tab.ID, "deny", "dev-1", []byte(`{"requestId":"7"}`)),
		http.StatusConflict, "already_decided", "deny after approve on the same requestId")
	if stub.resolveCount() != 1 {
		t.Fatalf("conflict path executed a resolve; count = %d", stub.resolveCount())
	}
}

// TestGatewayPassThroughFailClosedTL2222p3 (验收: 无待决面/回合已结束=409 诚实
// 错误): the coded 409 family — unknown requestId, kind mismatch both ways,
// stale turn, stale runtime, raced already_resolved, missing inputs, unknown
// tab, controller-less tab.
func TestGatewayPassThroughFailClosedTL2222p3(t *testing.T) {
	approvalID := control.PromptIdentity{PromptID: "7", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptApproval}
	askID := control.PromptIdentity{PromptID: "9", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptAsk}

	t.Run("no_pending_request", func(t *testing.T) {
		stub := &tl2222p3PromptStub{}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"404"}`)),
			http.StatusConflict, "no_pending_request", "unknown requestId")
	})
	t.Run("kind_mismatch approve-on-ask", func(t *testing.T) {
		stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{askID}}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"9"}`)),
			http.StatusConflict, "kind_mismatch", "approve on an ask id")
	})
	t.Run("kind_mismatch answer-on-approval", func(t *testing.T) {
		stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{approvalID}}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "answer", "", []byte(`{"text":"x","requestId":"7"}`)),
			http.StatusConflict, "kind_mismatch", "answer on an approval id")
	})
	t.Run("turn_ended", func(t *testing.T) {
		stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{approvalID}, resolveErr: control.ErrPromptStaleTurn}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"7"}`)),
			http.StatusConflict, "turn_ended", "stale turn")
	})
	t.Run("stale_runtime", func(t *testing.T) {
		stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{approvalID}, resolveErr: control.ErrPromptStaleRuntime}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"7"}`)),
			http.StatusConflict, "stale_runtime", "stale runtime")
	})
	t.Run("already_resolved", func(t *testing.T) {
		stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{approvalID}, resolveErr: control.ErrPromptAlreadyResolved}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"7"}`)),
			http.StatusConflict, "already_resolved", "raced with the desktop user's click")
	})
	t.Run("resolve_failed", func(t *testing.T) {
		stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{approvalID}, resolveErr: errors.New("ledger io")}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"7"}`)),
			http.StatusConflict, "resolve_failed", "uncoded resolve error")
	})
	t.Run("missing_input", func(t *testing.T) {
		stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{approvalID}}
		app, tab, _ := newPromptFixture(t, stub)
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{}`)),
			http.StatusBadRequest, "missing_input", "approve without requestId")
		wantCoded(t, app.gatewayTabAction(tab.ID, "deny", "", []byte(`{"reason":"x"}`)),
			http.StatusBadRequest, "missing_input", "deny without requestId")
		wantCoded(t, app.gatewayTabAction(tab.ID, "answer", "", []byte(`{"text":"  "}`)),
			http.StatusBadRequest, "missing_input", "answer with blank text")
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "", []byte(`{bad json`)),
			http.StatusBadRequest, "invalid_body", "malformed body")
	})
	t.Run("tab_and_controller", func(t *testing.T) {
		app, _, _ := newPromptFixture(t, &tl2222p3PromptStub{})
		wantCoded(t, app.gatewayTabAction("no-such-tab", "approve", "", []byte(`{"requestId":"1"}`)),
			http.StatusNotFound, "tab_not_found", "unknown tab")
		app2, tab2, _ := newPromptFixture(t, &tl2222p3PromptStub{})
		app2.mu.Lock()
		tab2.Ctrl = nil
		app2.mu.Unlock()
		wantCoded(t, app2.gatewayTabAction(tab2.ID, "approve", "", []byte(`{"requestId":"1"}`)),
			http.StatusConflict, "workspace_starting", "controller not ready")
	})
}

// TestGatewayTraceFailsOpenTL2222p3: a panicking/absent trace sink never
// breaks the decision chain — the tl2081 boundary (trace is a view).
func TestGatewayTraceFailsOpenTL2222p3(t *testing.T) {
	stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{{
		PromptID: "7", TurnID: "t", RuntimeEpoch: "e", Kind: control.PromptApproval,
	}}}
	app, tab, _ := newPromptFixture(t, stub)
	// Remove the trace sink entirely (install never ran): the approve must
	// still succeed.
	app.gatewayPassThroughTrace = nil
	resp := app.gatewayTabAction(tab.ID, "approve", "", []byte(`{"requestId":"7"}`))
	mustOK(t, resp, "approve without trace sink")
}
