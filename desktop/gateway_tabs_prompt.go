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

// tabActionDecisionRequest is the approve/deny body. requestId is the
// prompt id the GC read off the tab's event stream (approval_request /
// ask_request ItemID — plain per-controller integers, hence the per-tab
// scoping of every key below).
type tabActionDecisionRequest struct {
	RequestID string `json:"requestId"`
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
	decision := tabPassThroughDecision{
		action: "approve", tabID: tabID, requestID: strings.TrimSpace(req.RequestID),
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
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if tab == nil {
		return codedTabActionError(http.StatusNotFound, "tab_not_found", "no such tab")
	}
	if ctrl == nil {
		return codedTabActionError(http.StatusConflict, "workspace_starting", "the tab's controller is not ready")
	}
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" && len(req.Answers) == 0 {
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
		return codedTabActionError(http.StatusBadRequest, "missing_input", "requestId is required with structured answers")
	}
	questions := pendingAskQuestionsFor(ctrl, requestID)
	if questions == nil {
		// tl2516 reconcile: a decided ask has no live questions — compare the
		// retry against the adopted ledger answers before any conflict.
		if resp, handled := a.reconcileDecidedAnswer(ctrl, requestID, req.Answers); handled {
			return resp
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
	action    string // approve | deny | answer
	tabID     string
	requestID string
	deviceID  string
	answer    control.PromptAnswer
	summary   string // one-line human summary for the audit trace
}

// resolveTabPassThrough runs one decision through the idempotency cache and
// the controller's exact boundary, then records the audit trace on success.
func (a *App) resolveTabPassThrough(d tabPassThroughDecision) servepool.TabBridgeResponse {
	tab, ctrl := a.tabAndCtrlByID(d.tabID)
	if tab == nil {
		return codedTabActionError(http.StatusNotFound, "tab_not_found", "no such tab")
	}
	if ctrl == nil {
		return codedTabActionError(http.StatusConflict, "workspace_starting", "the tab's controller is not ready")
	}

	// Idempotency first (and before any controller read): a retry replays the
	// recorded verdict, a cross-action reuse of the requestId is a conflict.
	if replay, verdict := a.gatewayDecisionIdem().replay(d.tabID, d.requestID, d.action); replay {
		if verdict != nil {
			return *verdict
		}
	}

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
	var identity *control.PromptIdentity
	for _, id := range exactor.PendingPromptIdentities() {
		if id.PromptID == d.requestID {
			found := id
			identity = &found
			break
		}
	}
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
	if identity.Kind != wanted {
		return codedTabActionError(http.StatusConflict, "kind_mismatch",
			fmt.Sprintf("request %q is a pending %s, not a %s", d.requestID, identity.Kind, wantSummary))
	}
	if err := exactor.ResolvePromptExact(*identity, d.answer); err != nil {
		return codedTabActionError(http.StatusConflict, tabPassThroughErrorCode(err), err.Error())
	}

	body := map[string]any{
		"status":    "answered",
		"action":    d.action,
		"requestId": d.requestID,
	}
	if d.action != "answer" {
		decision := "approved"
		if d.action == "deny" {
			decision = "denied"
		}
		body["status"] = "decided"
		body["decision"] = decision
	}
	a.gatewayDecisionIdem().record(d.tabID, d.requestID, d.action, body)

	// Audit trace (tl2081-style channel): best-effort, never fails the action.
	sessionPath := ""
	a.mu.RLock()
	if t := a.tabs[d.tabID]; t != nil && a.tabs[t.ID] == t {
		sessionPath = t.SessionPath
	}
	a.mu.RUnlock()
	if trace := a.gatewayPassThroughTrace; trace != nil {
		trace(sessionPath, d.action, d.requestID, d.deviceID, d.summary)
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
// made, keyed per tab + requestId (prompt ids are per-controller integer
// counters, so the tab scope is part of the key). A retry replays the
// recorded success body with idempotent:true; the same requestId under a
// different action is a coded conflict. Bounded FIFO: past the cap the
// oldest entries fall off — retries are a transport-retry window, not a
// permanent ledger (the controller's own WasResolved tombstones stay the
// durable backstop).
type gatewayDecisionIdem struct {
	mu      sync.Mutex
	entries map[string]gatewayDecisionEntry
	order   []string
}

type gatewayDecisionEntry struct {
	action string
	body   map[string]any
}

// gatewayDecisionIdemCap bounds the cache; ~a session's worth of prompts.
const gatewayDecisionIdemCap = 512

// gatewayDecisionIdem lazily builds the app's cache (tests construct App{}
// bare, so no constructor owns the field — the tabFanoutHubPtr pattern).
func (a *App) gatewayDecisionIdem() *gatewayDecisionIdem {
	if c := a.gatewayDecisionIdemPtr.Load(); c != nil {
		return c
	}
	c := &gatewayDecisionIdem{entries: map[string]gatewayDecisionEntry{}}
	if a.gatewayDecisionIdemPtr.CompareAndSwap(nil, c) {
		return c
	}
	return a.gatewayDecisionIdemPtr.Load()
}

func idempotencyKeyFor(tabID, requestID string) string {
	return tabID + "\x00" + requestID
}

// replay looks up a prior decision for (tab, requestId). Same action →
// (true, 200 replay) — the recorded body re-served with the idempotent
// marker; different action → (true, 409 conflict) — this requestId is spent
// on another action; miss → (false, nil). Non-nil verdict means the caller
// MUST return it without executing the decision again.
func (c *gatewayDecisionIdem) replay(tabID, requestID, action string) (bool, *servepool.TabBridgeResponse) {
	c.mu.Lock()
	entry, ok := c.entries[idempotencyKeyFor(tabID, requestID)]
	c.mu.Unlock()
	if !ok {
		return false, nil
	}
	if entry.action != action {
		resp := codedTabActionError(http.StatusConflict, "already_decided",
			fmt.Sprintf("request %q was already decided by %s", requestID, entry.action))
		return true, &resp
	}
	body := make(map[string]any, len(entry.body)+1)
	for k, v := range entry.body {
		body[k] = v
	}
	body["idempotent"] = true
	return true, &servepool.TabBridgeResponse{Payload: body}
}

// record stores one decided action's success body (200 semantics) for later
// replays. Failures never reach record (only success paths call it).
func (c *gatewayDecisionIdem) record(tabID, requestID, action string, body map[string]any) {
	key := idempotencyKeyFor(tabID, requestID)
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
	c.entries[key] = gatewayDecisionEntry{action: action, body: body}
}
