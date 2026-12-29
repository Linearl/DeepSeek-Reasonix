package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// Gateway pass-through for approval and ask cards (tl2222 stage 3,
// tl2222p3): POST /tabs/<id>/approve|deny|answer map onto the exact
// controller decision boundary (ResolvePromptExact) — the same entry the
// desktop card buttons drive — so a GC-side decision IS the desktop
// decision, not a parallel channel. Hard semantics (task book):
//
//   - fail-closed: an unknown/expired requestId, a stale turn, or a stale
//     runtime answers a coded 409, never a silent no-op (the legacy
//     Approve/AnswerQuestion bridges drop unknown ids silently — exactly the
//     shape a remote pass-through must not have).
//   - idempotent: a requestId this bridge already decided replays the
//     recorded success (200, idempotent:true) without re-executing. The same
//     requestId under a DIFFERENT action is a 409 (already_decided), not a
//     replay.
//   - audited: every successful pass-through writes one trace record through
//     the tl2081-style collab mail channel (best-effort; a trace failure
//     never fails the action).
//   - the remote-open marker is deliberately untouched: these actions act on
//     an existing session's pending face and must not grab or clear tab
//     ownership (task book: 来源标记不适用审批/回答).

// Unlike an omitted field from an older client, an explicit null or empty
// string must never switch off a target check.
type promptExpectation struct {
	value   string
	present bool
}

func (e *promptExpectation) UnmarshalJSON(data []byte) error {
	if e.present || string(data) == "null" {
		return errors.New("prompt expectation must be a single string")
	}
	e.present = true
	return json.Unmarshal(data, &e.value)
}

type promptExpectations struct {
	ExpectedBindVersion promptExpectation `json:"expectedBindVersion"`
	ExpectedSessionPath promptExpectation `json:"expectedSessionPath"`
	ExpectedTurnID      promptExpectation `json:"expectedTurnId"`
}

type tabPromptTarget struct {
	tab                      *WorkspaceTab
	ctrl                     control.SessionAPI
	bindVersion, sessionPath string
}

// Read the named tab only. A stale remote decision must never recover a
// controller, switch to the active tab, or read its path in a second lookup.
func capturePromptTarget(a *App, tabID string, expect promptExpectations) (tabPromptTarget, *servepool.TabBridgeResponse) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[tabID]
	if tab == nil || tab.Removed || tab.ID != tabID {
		resp := codedTabActionError(http.StatusNotFound, "tab_not_found", "no such tab")
		return tabPromptTarget{}, &resp
	}
	target := tabPromptTarget{tab, tab.Ctrl, tabBindVersion(tab.SessionGeneration), tab.SessionPath}
	if expect.ExpectedBindVersion.present && expect.ExpectedBindVersion.value != target.bindVersion ||
		expect.ExpectedSessionPath.present && expect.ExpectedSessionPath.value != target.sessionPath {
		resp := codedTabActionError(http.StatusConflict, "bind_conflict", "prompt binding changed")
		return tabPromptTarget{}, &resp
	}
	if target.ctrl == nil {
		resp := codedTabActionError(http.StatusConflict, "workspace_starting", "the tab's controller is not ready")
		return tabPromptTarget{}, &resp
	}
	return target, nil
}

func (e promptExpectations) turnChanged(turnID string) bool {
	return e.ExpectedTurnID.present && (turnID == "" || turnID != e.ExpectedTurnID.value)
}

// Reads call controller accessors outside App.mu. Drop a stale snapshot or
// receipt if the binding changed during that read.
func (target tabPromptTarget) checkedRead(a *App, tabID string, resp servepool.TabBridgeResponse) servepool.TabBridgeResponse {
	current, failure := capturePromptTarget(a, tabID, promptExpectations{})
	if failure != nil || target != current {
		return codedTabActionError(http.StatusConflict, "bind_conflict", "prompt binding changed during the read")
	}
	return resp
}

func promptTurnConflict() servepool.TabBridgeResponse {
	return codedTabActionError(http.StatusConflict, "turn_changed", "cannot confirm the original prompt turn")
}

// tabActionDecisionRequest is the approve/deny body. requestId is the
// prompt id the GC read off the tab's event stream (approval_request /
// ask_request ItemID — plain per-controller integers, hence the per-tab
// scoping of every key below).
type tabActionDecisionRequest struct {
	promptExpectations
	RequestID string `json:"requestId"`
	// Reject broader grants instead of silently translating one to allow-once.
	Session bool   `json:"session"`
	Persist bool   `json:"persist"`
	Scope   string `json:"scope"`
	// Reason is the deny arm's optional user-typed feedback (tl1480: it rides
	// the approval reply into the tool_result refusal). approve ignores it.
	Reason string `json:"reason"`
}

// tabActionAnswerRequest is the answer body. tl2516: answers submits
// STRUCTURED per-question answers (questionId + selected option labels, or a
// free text per question) — the batch is validated against the pending ask's
// REAL question set (missing/duplicate/unknown ids, out-of-option labels,
// single/multi arity) before anything touches the controller, so an invalid
// request can never partially apply. text stays the single-question
// custom-answer arm; a multi-question ask with bare text is a 400
// (ambiguous_answer), never a same-text-to-every-question copy.
type tabActionAnswerRequest struct {
	promptExpectations
	Text      string                `json:"text"`
	RequestID string                `json:"requestId"`
	Answers   []tabActionAnswerItem `json:"answers"`
}

// tabActionApprove answers a pending approval with allow (allow-once scope —
// the desktop card's 批准 button semantics; session/persist grants stay a
// desktop-side gesture on purpose).
func tabActionApprove(a *App, tabID, deviceID string, body []byte) servepool.TabBridgeResponse {
	req, resp := decodeTabActionBody[tabActionDecisionRequest](body)
	if resp != nil {
		return *resp
	}
	if strings.TrimSpace(req.RequestID) == "" {
		return codedTabActionError(http.StatusBadRequest, "missing_input", "requestId is required")
	}
	if req.Session || req.Persist || req.Scope != "" && req.Scope != "once" && req.Scope != "allow_once" {
		return codedTabActionError(http.StatusBadRequest, "unsupported_scope", "only allow-once is available through the gateway")
	}
	decision := tabPassThroughDecision{
		action: "approve", tabID: tabID, requestID: strings.TrimSpace(req.RequestID),
		expect:   req.promptExpectations,
		deviceID: deviceID,
		answer:   control.PromptAnswer{Allow: true},
		summary:  "approval approved via gateway",
	}
	return a.resolveTabPassThrough(decision)
}

// tabActionDeny answers a pending approval with deny; the optional reason is
// the tl1480 feedback arm (it reaches the model as the refusal text).
func tabActionDeny(a *App, tabID, deviceID string, body []byte) servepool.TabBridgeResponse {
	req, resp := decodeTabActionBody[tabActionDecisionRequest](body)
	if resp != nil {
		return *resp
	}
	if strings.TrimSpace(req.RequestID) == "" {
		return codedTabActionError(http.StatusBadRequest, "missing_input", "requestId is required")
	}
	decision := tabPassThroughDecision{
		action: "deny", tabID: tabID, requestID: strings.TrimSpace(req.RequestID),
		expect:   req.promptExpectations,
		deviceID: deviceID,
		// The controller clamps the feedback length itself (tl1480 arm); the
		// gateway only trims. A blank reason is the pure deny.
		answer:  control.PromptAnswer{Allow: false, Feedback: strings.TrimSpace(req.Reason)},
		summary: "approval denied via gateway",
	}
	return a.resolveTabPassThrough(decision)
}

// tabActionAnswer answers a pending ask. tl2516: the structured arm submits
// per-question answers validated against the live question set (zero effect on
// any validation failure); the text arm survives for exactly-one-question asks
// (the ask card's custom-answer mapping) and is a coded 400 on multi-question
// asks — a remote client must never broadcast one text over several questions.
func tabActionAnswer(a *App, tabID, deviceID string, body []byte) servepool.TabBridgeResponse {
	req, resp := decodeTabActionBody[tabActionAnswerRequest](body)
	if resp != nil {
		return *resp
	}
	text := strings.TrimSpace(req.Text)
	if text == "" && len(req.Answers) == 0 {
		return codedTabActionError(http.StatusBadRequest, "missing_input", "text or answers is required")
	}
	target, resp := capturePromptTarget(a, tabID, req.promptExpectations)
	if resp != nil {
		return *resp
	}
	ctrl := target.ctrl
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" && len(req.Answers) == 0 && req.promptExpectations == (promptExpectations{}) {
		// Resolve THE pending ask; several pending asks make the target
		// ambiguous and the answer must not guess.
		askID, ambiguous := solePendingAskID(ctrl)
		if ambiguous {
			return codedTabActionError(http.StatusConflict, "ambiguous_request",
				"several asks are pending; pass requestId to pick one")
		}
		if askID == "" {
			return codedTabActionError(http.StatusConflict, "no_pending_request", "no pending ask on this tab")
		}
		requestID = askID
	}
	if requestID == "" {
		return codedTabActionError(http.StatusBadRequest, "missing_input", "requestId is required for this answer")
	}
	// A replacement turn can carry entirely different questions. Report the
	// stale target before validating an old answer against that new form.
	if reader, ok := ctrl.(promptSnapshotReader); ok && req.ExpectedTurnID.present {
		if id := pendingPromptIdentity(reader, requestID); id != nil && req.turnChanged(id.TurnID) {
			return promptTurnConflict()
		}
	}
	questions := pendingAskQuestionsFor(ctrl, requestID)
	if questions == nil {
		// tl2516 reconcile: a decided ask has no live questions — compare the
		// retry against the adopted ledger answers before any conflict.
		if resp, handled := a.reconcileDecidedAnswer(ctrl, requestID, req); handled {
			return target.checkedRead(a, tabID, resp)
		}
		return codedTabActionError(http.StatusConflict, "kind_mismatch",
			fmt.Sprintf("request %q is not a pending ask", requestID))
	}
	var answers []event.AskAnswer
	if len(req.Answers) > 0 {
		answers, resp = validateStructuredAnswers(questions, req.Answers)
		if resp != nil {
			return *resp
		}
	} else {
		// Single-question text arm (multi-question text is rejected above via
		// the explicit answers requirement — no same-text broadcast).
		if len(questions) != 1 {
			return codedTabActionError(http.StatusBadRequest, "ambiguous_answer",
				fmt.Sprintf("request %q carries %d questions; submit per-question answers", requestID, len(questions)))
		}
		answers = []event.AskAnswer{{QuestionID: questions[0].ID, Selected: []string{text}}}
	}
	var headers []string
	for _, q := range questions {
		if h := strings.TrimSpace(q.Header); h != "" {
			headers = append(headers, h)
		} else if p := strings.TrimSpace(q.Prompt); p != "" {
			headers = append(headers, p)
		}
	}
	summary := "ask answered via gateway"
	if len(headers) > 0 {
		summary = "ask answered via gateway: " + clipRunesForGateway(strings.Join(headers, " · "), 120)
	}
	decision := tabPassThroughDecision{
		action: "answer", tabID: tabID, requestID: requestID,
		expect: req.promptExpectations, questionTarget: &target,
		deviceID: deviceID,
		answer:   control.PromptAnswer{Questions: answers},
		summary:  summary,
	}
	return a.resolveTabPassThrough(decision)
}

// ---- shared pass-through resolution ----

// tabPassThroughDecision is one resolved pass-through intent ready for the
// exact decision boundary.
type tabPassThroughDecision struct {
	expect         promptExpectations
	questionTarget *tabPromptTarget
	action         string // approve | deny | answer
	tabID          string
	requestID      string
	deviceID       string
	answer         control.PromptAnswer
	summary        string // one-line human summary for the audit trace
}

// resolveTabPassThrough runs one decision through the idempotency cache and
// the controller's exact boundary, then records the audit trace on success.
func (a *App) resolveTabPassThrough(d tabPassThroughDecision) servepool.TabBridgeResponse {
	// Keep rebuild, publication and teardown out of the check-to-resolve
	// window. Controller callbacks must run without App.mu held.
	var trace func()
	unlock := a.lockRuntimeMutation("gateway-prompt")
	defer func() {
		unlock()
		if trace != nil {
			trace()
		}
	}()
	target, failure := capturePromptTarget(a, d.tabID, d.expect)
	if failure != nil {
		return *failure
	}
	if d.questionTarget != nil && *d.questionTarget != target {
		return codedTabActionError(http.StatusConflict, "bind_conflict", "prompt controller changed during question validation")
	}
	ctrl := target.ctrl

	wanted := control.PromptApproval
	wantSummary := "approval"
	if d.action == "answer" {
		wanted = control.PromptAsk
		wantSummary = "ask"
	}
	exactor, ok := ctrl.(interface {
		PendingPromptIdentities() []control.PromptIdentity
		ResolvePromptExact(control.PromptIdentity, control.PromptAnswer) error
	})
	if !ok {
		return codedTabActionError(http.StatusServiceUnavailable, "prompt_resolve_unsupported",
			"this runtime cannot resolve exact prompts")
	}
	identity := pendingPromptIdentity(exactor, d.requestID)
	if identity == nil {
		// tl2516 reconcile: ledger row = authoritative final (same retry replays,
		// opposite/different retry = coded conflict with the final); bare tombstone
		// = resolved_unknown; full miss falls through to no_pending_request.
		if resp, handled := a.reconcileDecidedRequest(ctrl, d); handled {
			return resp
		}
		return codedTabActionError(http.StatusConflict, "no_pending_request",
			fmt.Sprintf("no pending request %q on this tab", d.requestID))
	}
	if d.expect.turnChanged(identity.TurnID) {
		return promptTurnConflict()
	}
	if identity.Kind != wanted {
		return codedTabActionError(http.StatusConflict, "kind_mismatch",
			fmt.Sprintf("request %q is a pending %s, not a %s", d.requestID, identity.Kind, wantSummary))
	}
	key := gatewayDecisionKey{d.tabID, target.bindVersion, target.sessionPath, *identity}
	if verdict := a.gatewayDecisionIdem().replay(key, d); verdict != nil {
		return *verdict
	}
	if err := exactor.ResolvePromptExact(*identity, d.answer); err != nil {
		return codedTabActionError(http.StatusConflict, tabPassThroughErrorCode(err), err.Error())
	}

	body := map[string]any{
		"status":      "answered",
		"action":      d.action,
		"requestId":   d.requestID,
		"tabId":       d.tabID,
		"bindVersion": target.bindVersion,
		"sessionPath": target.sessionPath,
		"turnId":      identity.TurnID,
	}
	if d.action != "answer" {
		decision := "approved"
		if d.action == "deny" {
			decision = "denied"
		}
		body["status"] = "decided"
		body["decision"] = decision
	}
	a.gatewayDecisionIdem().record(key, d, body)

	// Audit trace (tl2081-style channel): best-effort, never fails the action.
	if audit := a.gatewayPassThroughTrace; audit != nil {
		trace = func() { audit(target.sessionPath, d.action, d.requestID, d.deviceID, d.summary) }
	}
	slog.Info("desktop: gateway pass-through decision", "tab", d.tabID, "action", d.action,
		"request", d.requestID, "device", d.deviceID)
	return servepool.TabBridgeResponse{Payload: body}
}

// tabPassThroughErrorCode maps the exact boundary's sentinel errors onto the
// coded 409 family. The turn fence (ErrPromptStaleTurn) is the task book's
// 「回合已结束拒绝透传」; everything else stays an honest coded conflict.
func tabPassThroughErrorCode(err error) string {
	switch {
	case errors.Is(err, control.ErrPromptStaleTurn):
		return "turn_ended"
	case errors.Is(err, control.ErrPromptStaleRuntime):
		return "stale_runtime"
	case errors.Is(err, control.ErrPromptAlreadyResolved):
		return "already_resolved"
	case errors.Is(err, control.ErrPromptNotPending):
		return "no_pending_request"
	default:
		return "resolve_failed"
	}
}

func pendingPromptIdentity(reader promptSnapshotReader, requestID string) *control.PromptIdentity {
	for _, id := range reader.PendingPromptIdentities() {
		if id.PromptID == requestID {
			return &id
		}
	}
	return nil
}

// solePendingAskID reports the pending ask's id when EXACTLY ONE is live.
// ambiguous=true when several asks are pending (the caller answers 409
// instead of guessing); id="" with ambiguous=false means none are pending.
func solePendingAskID(ctrl control.SessionAPI) (id string, ambiguous bool) {
	owner, ok := ctrl.(interface {
		PendingPromptIdentities() []control.PromptIdentity
	})
	if !ok {
		return "", false
	}
	found := ""
	for _, identity := range owner.PendingPromptIdentities() {
		if identity.Kind != control.PromptAsk {
			continue
		}
		if found != "" {
			return "", true
		}
		found = identity.PromptID
	}
	return found, false
}

// pendingAskQuestionsFor snapshots a live ask's questions through the
// controller's narrow accessor; nil when the id is not a pending ask.
func pendingAskQuestionsFor(ctrl control.SessionAPI, requestID string) []event.AskQuestion {
	askQ, ok := ctrl.(interface {
		PendingAskQuestions(string) []event.AskQuestion
	})
	if !ok {
		return nil
	}
	qs := askQ.PendingAskQuestions(requestID)
	if len(qs) == 0 {
		return nil
	}
	return qs
}

// decodeTabActionBody parses an action body into T. A malformed body answers
// 400 invalid_body (the coded family's shape error); a nil/empty body is
// fine — fields validate at the action level.
func decodeTabActionBody[T any](body []byte) (T, *servepool.TabBridgeResponse) {
	var req T
	if len(body) == 0 {
		return req, nil
	}
	if err := json.Unmarshal(body, &req); err != nil {
		resp := codedTabActionError(http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return req, &resp
	}
	return req, nil
}

// codedTabActionError builds the coded family's bridge response (the
// gateway renders {"error","code"} at the response's status).
func codedTabActionError(status int, code, message string) servepool.TabBridgeResponse {
	return servepool.TabBridgeResponse{Status: status, Code: code, Message: message}
}

// clipRunesForGateway bounds s to max runes with an ellipsis suffix (the
// tl2081 body-budget rule).
func clipRunesForGateway(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// ---- idempotency cache ----

// gatewayDecisionIdem remembers the pass-through decisions THIS process
// made, keyed by the full binding and immutable prompt identity. A retry replays the
// recorded success body with idempotent:true; the same requestId under a
// different action is a coded conflict. Bounded FIFO: past the cap the
// oldest entries fall off — retries are a transport-retry window, not a
// permanent ledger (the controller's own WasResolved tombstones stay the
// durable backstop).
type gatewayDecisionIdem struct {
	mu      sync.Mutex
	entries map[gatewayDecisionKey]gatewayDecisionEntry
	order   []gatewayDecisionKey
}

type gatewayDecisionKey struct {
	tabID, bindVersion, sessionPath string
	identity                        control.PromptIdentity
}

type gatewayDecisionEntry struct {
	action  string
	answers []event.AskAnswer
	body    map[string]any
}

// gatewayDecisionIdemCap bounds the cache; ~a session's worth of prompts.
const gatewayDecisionIdemCap = 512

// gatewayDecisionIdem lazily builds the app's cache (tests construct App{}
// bare, so no constructor owns the field — the tabFanoutHubPtr pattern).
func (a *App) gatewayDecisionIdem() *gatewayDecisionIdem {
	if c := a.gatewayDecisionIdemPtr.Load(); c != nil {
		return c
	}
	c := &gatewayDecisionIdem{entries: map[gatewayDecisionKey]gatewayDecisionEntry{}}
	if a.gatewayDecisionIdemPtr.CompareAndSwap(nil, c) {
		return c
	}
	return a.gatewayDecisionIdemPtr.Load()
}

// Only a still-visible, matching identity may use this cache. Once the
// prompt leaves the pending set, its controller ledger owns reconciliation.
func (c *gatewayDecisionIdem) replay(key gatewayDecisionKey, d tabPassThroughDecision) *servepool.TabBridgeResponse {
	c.mu.Lock()
	entry, ok := c.entries[key]
	c.mu.Unlock()
	if !ok {
		return nil
	}
	if entry.action != d.action || d.action == "answer" && !answersEqual(entry.answers, d.answer.Questions) {
		resp := codedTabActionError(http.StatusConflict, "already_decided",
			fmt.Sprintf("request %q was already decided by %s", d.requestID, entry.action))
		return &resp
	}
	body := make(map[string]any, len(entry.body)+1)
	for k, v := range entry.body {
		body[k] = v
	}
	body["idempotent"] = true
	return &servepool.TabBridgeResponse{Payload: body}
}

// record stores one decided action's success body (200 semantics) for later
// replays. Failures never reach record (only success paths call it).
func (c *gatewayDecisionIdem) record(key gatewayDecisionKey, d tabPassThroughDecision, body map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
		if len(c.order) > gatewayDecisionIdemCap {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.entries, oldest)
		}
	}
	c.entries[key] = gatewayDecisionEntry{action: d.action, answers: d.answer.Questions, body: body}
}
