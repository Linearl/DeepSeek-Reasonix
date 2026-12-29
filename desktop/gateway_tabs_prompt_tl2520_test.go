package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

func tl2520Body(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestGatewayPromptBindingTL2520(t *testing.T) {
	for _, action := range []string{"approve", "deny", "answer"} {
		t.Run(action, func(t *testing.T) {
			id := control.PromptIdentity{PromptID: "7", TurnID: "turn-1", Kind: control.PromptApproval}
			if action == "answer" {
				id.Kind = control.PromptAsk
			}
			stub := &tl2516PromptStub{tl2222p3PromptStub: tl2222p3PromptStub{
				identities: []control.PromptIdentity{id},
				asks:       map[string][]event.AskQuestion{"7": {{ID: "q"}}},
			}}
			app, tab := newTl2516Fixture(t, stub)
			traces := 0
			app.gatewayPassThroughTrace = func(string, string, string, string, string) { traces++ }
			snap := tl2516Decode(t, app.gatewayTabPrompts(tab.ID))
			rows := tl2516Entries(t, snap)
			detail := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, id.PromptID))
			if snap["bindVersion"] != tabBindVersion(tab.SessionGeneration) || snap["sessionPath"] != tab.SessionPath ||
				len(rows) != 1 || rows[0].TurnID != id.TurnID || detail["turnId"] != id.TurnID ||
				detail["bindVersion"] != snap["bindVersion"] || detail["sessionPath"] != snap["sessionPath"] {
				t.Fatalf("incorrect prompt target: snapshot=%v detail=%v", snap, detail)
			}
			fields := map[string]any{"requestId": id.PromptID, "expectedBindVersion": snap["bindVersion"],
				"expectedSessionPath": snap["sessionPath"], "expectedTurnId": id.TurnID}
			if action == "answer" {
				fields["answers"] = []tabActionAnswerItem{{QuestionID: "q", Text: "exact"}}
			}
			submit := func() servepool.TabBridgeResponse {
				return app.gatewayTabAction(tab.ID, action, "phone", tl2520Body(t, fields))
			}
			for _, field := range []string{"expectedBindVersion", "expectedSessionPath", "expectedTurnId"} {
				original := fields[field]
				fields[field] = "stale"
				code := "bind_conflict"
				if field == "expectedTurnId" {
					code = "turn_changed"
				}
				wantCoded(t, submit(), http.StatusConflict, code, field)
				fields[field] = original
			}
			if traces != 0 || stub.resolveCount() != 0 {
				t.Fatal("stale request reached the controller or trace")
			}
			mustOK(t, submit(), "matching prompt")
			got, answer := stub.lastAnswer()
			if got != id || answer.Session || answer.Persist || answer.Allow != (action == "approve") ||
				action == "answer" && !answersEqual(answer.Questions, []event.AskAnswer{{QuestionID: "q", Selected: []string{"exact"}}}) {
				t.Fatalf("wrong decision: %+v %+v", got, answer)
			}
			// Simulate a controller rebuild reusing the tab, path and request
			// number. Neither a stale retry nor a new action may replay turn-1.
			id.TurnID = "turn-2"
			next := &tl2516PromptStub{tl2222p3PromptStub: tl2222p3PromptStub{
				identities: []control.PromptIdentity{id}, asks: stub.asks,
			}}
			app.mu.Lock()
			tab.Ctrl = next
			app.mu.Unlock()
			wantCoded(t, submit(), http.StatusConflict, "turn_changed", "old receipt")
			if next.resolveCount() != 0 || traces != 1 {
				t.Fatal("old receipt touched the next prompt")
			}
			fields["expectedTurnId"] = id.TurnID
			mustOK(t, submit(), "new prompt with reused number")
			if next.resolveCount() != 1 || traces != 2 {
				t.Fatal("cached receipt hid the new prompt")
			}
			app.mu.Lock()
			tab.SessionGeneration++
			app.mu.Unlock()
			wantCoded(t, submit(), http.StatusConflict, "bind_conflict", "same-path rotation after success")
			if next.resolveCount() != 1 || traces != 2 {
				t.Fatal("rotation replayed an old success")
			}
		})
	}
}

func TestGatewayPromptAnswerRebuildTL2520(t *testing.T) {
	id := control.PromptIdentity{PromptID: "7", TurnID: "t", Kind: control.PromptAsk}
	old := &tl2222p3PromptStub{identities: []control.PromptIdentity{id}, asks: map[string][]event.AskQuestion{"7": {{ID: "q"}}}}
	next := &tl2222p3PromptStub{identities: []control.PromptIdentity{id}, asks: old.asks}
	app, tab, traces := newPromptFixture(t, old)
	// Rotate after validation and just before the mutation barrier. Even
	// identical wire fields cannot transfer a validated answer to a new Ctrl.
	app.runtimeMutationBeforeLockHook = func(operation string) {
		if operation == "gateway-prompt" {
			app.mu.Lock()
			tab.Ctrl = next
			app.mu.Unlock()
		}
	}
	resp := app.gatewayTabAction(tab.ID, "answer", "phone", []byte(`{"requestId":"7","expectedTurnId":"t","text":"yes"}`))
	wantCoded(t, resp, http.StatusConflict, "bind_conflict", "rebuild while answering")
	if old.resolveCount()+next.resolveCount()+len(*traces) != 0 {
		t.Fatal("rebuild applied an answer or wrote a success trace")
	}
}

func TestGatewayPromptRejectsUnsupportedGrantTL2520(t *testing.T) {
	stub := &tl2222p3PromptStub{identities: []control.PromptIdentity{{PromptID: "7", TurnID: "t", Kind: control.PromptApproval}}}
	app, tab, traces := newPromptFixture(t, stub)
	for _, raw := range []string{
		`{"requestId":"7","session":true}`,
		`{"requestId":"7","persist":true}`,
		`{"requestId":"7","scope":"always"}`,
	} {
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "phone", []byte(raw)), http.StatusBadRequest, "unsupported_scope", raw)
	}
	for _, raw := range []string{
		`{"requestId":"7","expectedTurnId":null}`,
		`{"requestId":"7","expectedTurnId":"stale","expectedTurnId":"t"}`,
	} {
		wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "phone", []byte(raw)), http.StatusBadRequest, "invalid_body", raw)
	}
	if stub.resolveCount()+len(*traces) != 0 {
		t.Fatal("invalid grant or binding reached the controller")
	}
}

func TestGatewayOppositeDecisionsTL2520(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	tab, ctrl, writer, cards, dones := newTl2516ApprovalTab(t, app, "tl2520-race", 0)
	select {
	case <-cards:
	case <-time.After(30 * time.Second):
		t.Fatal("approval never arrived")
	}
	ids := ctrl.PendingPromptIdentities()
	if len(ids) != 1 || ids[0].TurnID == "" {
		t.Fatalf("pending = %+v", ids)
	}
	id := ids[0]
	fields := map[string]any{"requestId": id.PromptID, "expectedTurnId": id.TurnID,
		"expectedBindVersion": tabBindVersion(tab.SessionGeneration), "expectedSessionPath": tab.SessionPath}
	body := tl2520Body(t, fields)
	start := make(chan struct{})
	desktop := make(chan error, 1)
	phone := make(chan servepool.TabBridgeResponse, 1)
	go func() {
		<-start
		desktop <- app.ResolvePromptForTab(tab.ID, id.PromptID, id.TurnID, id.RuntimeEpoch, string(id.Kind), PromptAnswerView{Allow: false})
	}()
	go func() {
		<-start
		phone <- app.gatewayTabAction(tab.ID, "approve", "phone", body)
	}()
	close(start)
	pcErr, mobile := <-desktop, <-phone
	select {
	case done := <-dones:
		if done.Err != nil {
			t.Fatal(done.Err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("turn did not finish")
	}
	final := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, id.PromptID))
	if final["state"] != "resolved" || final["turnId"] != id.TurnID {
		t.Fatalf("lost final decision: %+v", final)
	}
	if pcErr == nil {
		if mobile.Status != http.StatusConflict || final["decision"] != "denied" || writer.count() != 0 {
			t.Fatalf("desktop deny lost: mobile=%+v final=%v count=%d", mobile, final, writer.count())
		}
	} else {
		mustOK(t, mobile, "phone approval")
		retry := mustOK(t, app.gatewayTabAction(tab.ID, "approve", "phone", body), "lost receipt")
		if retry["idempotent"] != true || final["outcome"] != "allow_once" || writer.count() != 1 {
			t.Fatalf("phone approval not applied once: retry=%v final=%v count=%d", retry, final, writer.count())
		}
	}
	fields["expectedTurnId"] = "later"
	wantCoded(t, app.gatewayTabAction(tab.ID, "approve", "phone", tl2520Body(t, fields)), http.StatusConflict, "turn_changed", "different turn")
}
