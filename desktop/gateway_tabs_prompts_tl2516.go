package main

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// tl2516 桌面桥三面：待处理快照、按请求对账、answer 逐题结构化校验。快照读
// 控制器真实待办集合，对账读 tl2516 终态台账——电脑先处理后手机按台账拿权威
// 终态，不能再次决定；取消/超时无台账行，对账明示不可考，不代猜。

// promptSnapshotReader/Detail 是桥消费的窄接口（生产控制器全量实现；stub 测试
// 按需实现）。
type promptSnapshotReader interface {
	PendingPromptIdentities() []control.PromptIdentity
}

type promptApprovalDetailReader interface {
	PendingApprovalDetail(promptID string) (tool, subject, approvalKind string, ok bool)
}

type promptAskReader interface {
	PendingAskQuestions(promptID string) []event.AskQuestion
}

type promptAskTimerReader interface {
	PendingAskTimer(identity control.PromptIdentity) (control.AskTimerSnapshot, bool)
}

type promptLedgerReader interface {
	FinalPromptDecision(promptID string) (control.PromptFinalDecision, bool)
}

type promptTombstoneReader interface {
	PromptWasResolved(promptID string) bool
}

// gatewayTabPrompts builds the GET /tabs/<id>/prompts snapshot payload. The
// pending SET comes from the controller's atomic identity scan; per-request
// detail is best-effort — a failed detail read demotes that entry to
// status-only and flips the snapshot to partial (never an empty-set success).
func (a *App) gatewayTabPrompts(tabID string) servepool.TabBridgeResponse {
	target, failure := capturePromptTarget(a, tabID, promptExpectations{})
	if failure != nil {
		return *failure
	}
	ctrl := target.ctrl
	reader, ok := ctrl.(promptSnapshotReader)
	if !ok {
		return codedTabActionError(http.StatusServiceUnavailable, "prompt_snapshot_unsupported",
			"this runtime cannot report pending prompts")
	}
	identities := reader.PendingPromptIdentities()
	status := servepool.TabPromptStatusComplete
	var notes []string
	entries := make([]servepool.TabPromptEntry, 0, len(identities))
	approvalDetail, hasApprovalDetail := ctrl.(promptApprovalDetailReader)
	askDetail, hasAskDetail := ctrl.(promptAskReader)
	for _, identity := range identities {
		entry := servepool.TabPromptEntry{
			RequestID: identity.PromptID,
			Kind:      string(identity.Kind),
			TurnID:    identity.TurnID,
			Status:    "pending",
		}
		switch identity.Kind {
		case control.PromptApproval:
			if !hasApprovalDetail {
				notes = append(notes, fmt.Sprintf("request %s: approval detail unavailable", identity.PromptID))
				status = servepool.TabPromptStatusPartial
				break
			}
			tool, subject, kind, found := approvalDetail.PendingApprovalDetail(identity.PromptID)
			if !found {
				notes = append(notes, fmt.Sprintf("request %s: approval detail unreadable", identity.PromptID))
				status = servepool.TabPromptStatusPartial
				break
			}
			entry.DetailAvailable = true
			entry.Tool = tool
			entry.Subject = subject
			entry.ApprovalKind = kind
		case control.PromptAsk:
			if !hasAskDetail {
				notes = append(notes, fmt.Sprintf("request %s: ask detail unavailable", identity.PromptID))
				status = servepool.TabPromptStatusPartial
				break
			}
			qs := askDetail.PendingAskQuestions(identity.PromptID)
			if len(qs) == 0 {
				notes = append(notes, fmt.Sprintf("request %s: ask detail unreadable", identity.PromptID))
				status = servepool.TabPromptStatusPartial
				break
			}
			entry.DetailAvailable = true
			entry.Questions = snapshotQuestions(qs)
		default:
			// plan/recovery/mcp have no remote detail surface by design —
			// status-only entries here are the contract, not a gap.
		}
		entries = append(entries, entry)
	}
	if entries == nil {
		entries = []servepool.TabPromptEntry{}
	}
	snap := servepool.TabPromptsSnapshot{
		BindVersion: target.bindVersion,
		SessionPath: target.sessionPath,
		TabID:       tabID,
		Status:      status,
		Requests:    entries,
	}
	// New/old basis is best-effort: runtimes without a RuntimeStatus simply
	// omit the sequence (the interleaving contract leans on frame order).
	if seq, ok := ctrl.(interface{ RuntimeStatus() control.RuntimeStatus }); ok {
		snap.TurnEventSeq = seq.RuntimeStatus().TurnEventSeq
	}
	if len(notes) > 0 {
		snap.Note = strings.Join(notes, "; ")
	}
	if timerReader, ok := ctrl.(promptAskTimerReader); ok {
		for i, identity := range identities {
			if i >= len(entries) || identity.Kind != control.PromptAsk || !entries[i].DetailAvailable {
				continue
			}
			entries[i].AskTimer = readPendingAskTimer(timerReader, identity)
		}
	}
	return target.checkedRead(a, tabID, servepool.TabBridgeResponse{Payload: snap})
}

func readPendingAskTimer(reader promptAskTimerReader, identity control.PromptIdentity) *servepool.TabPromptAskTimer {
	snapshot, ok := reader.PendingAskTimer(identity)
	if !ok || snapshot.Revision == 0 {
		return nil
	}
	timer := &servepool.TabPromptAskTimer{State: snapshot.State, Revision: snapshot.Revision}
	switch snapshot.State {
	case "running":
		if snapshot.RemainingMs <= 0 {
			return nil
		}
		timer.RemainingMs = snapshot.RemainingMs
	case "paused":
		if snapshot.RemainingMs != 0 {
			return nil
		}
	default:
		return nil
	}
	return timer
}

// snapshotQuestions maps live ask questions onto the wire shape.
func snapshotQuestions(qs []event.AskQuestion) []servepool.TabPromptQuestion {
	out := make([]servepool.TabPromptQuestion, 0, len(qs))
	for _, q := range qs {
		wq := servepool.TabPromptQuestion{
			ID:        q.ID,
			Header:    q.Header,
			Prompt:    q.Prompt,
			AllowText: true, // the desktop card's custom-answer arm is always offered
		}
		if q.Multi {
			wq.Multi = true
		}
		for _, opt := range q.Options {
			wq.Options = append(wq.Options, servepool.TabPromptOption{Label: opt.Label, Description: opt.Description})
		}
		out = append(out, wq)
	}
	return out
}

// gatewayTabPromptDetail builds the GET /tabs/<id>/prompts/<requestId> body:
// pending detail, the authoritative final (ledger), resolved_unknown, or an
// honest unknown — never a guess.
func (a *App) gatewayTabPromptDetail(tabID, requestID string) servepool.TabBridgeResponse {
	target, failure := capturePromptTarget(a, tabID, promptExpectations{})
	if failure != nil {
		return *failure
	}
	ctrl := target.ctrl
	requestID = strings.TrimSpace(requestID)
	resp := servepool.TabPromptDetailResponse{
		BindVersion: target.bindVersion,
		SessionPath: target.sessionPath,
		TabID:       tabID,
		RequestID:   requestID,
	}
	if reader, ok := ctrl.(promptSnapshotReader); ok {
		for _, identity := range reader.PendingPromptIdentities() {
			if identity.PromptID != requestID {
				continue
			}
			resp.State = "pending"
			resp.Kind = string(identity.Kind)
			resp.TurnID = identity.TurnID
			fillPendingDetail(ctrl, identity.Kind, requestID, &resp)
			if identity.Kind == control.PromptAsk && resp.DetailAvailable {
				if timerReader, ok := ctrl.(promptAskTimerReader); ok {
					resp.AskTimer = readPendingAskTimer(timerReader, identity)
				}
			}
			return target.checkedRead(a, tabID, servepool.TabBridgeResponse{Payload: resp})
		}
	}
	if ledger, ok := ctrl.(promptLedgerReader); ok {
		if dec, found := ledger.FinalPromptDecision(requestID); found {
			resp.State = "resolved"
			resp.TurnID = dec.TurnID
			resp.Kind = string(dec.Kind)
			resp.Outcome = dec.Outcome
			resp.Decision = decisionFaceFor(dec)
			resp.Answers = wireAnswers(dec.Answers)
			resp.DecidedAtUnix = dec.DecidedAtUnix
			return target.checkedRead(a, tabID, servepool.TabBridgeResponse{Payload: resp})
		}
	}
	if tomb, ok := ctrl.(promptTombstoneReader); ok && tomb.PromptWasResolved(requestID) {
		resp.State = "resolved_unknown"
		resp.Note = "the request was resolved earlier; its outcome is not retrievable from this runtime"
		return target.checkedRead(a, tabID, servepool.TabBridgeResponse{Payload: resp})
	}
	resp.State = "unknown"
	resp.Note = "the request is not pending and no authoritative final exists (cancelled, timed out, turn ended, restart, or never existed)"
	return target.checkedRead(a, tabID, servepool.TabBridgeResponse{Payload: resp})
}

// fillPendingDetail copies the snapshot detail arms onto a pending reconcile view.
func fillPendingDetail(ctrl control.SessionAPI, kind control.PromptKind, requestID string, resp *servepool.TabPromptDetailResponse) {
	switch kind {
	case control.PromptApproval:
		approval, ok := ctrl.(promptApprovalDetailReader)
		if !ok {
			return
		}
		tool, subject, approvalKind, found := approval.PendingApprovalDetail(requestID)
		if !found {
			return
		}
		resp.DetailAvailable = true
		resp.Tool = tool
		resp.Subject = subject
		resp.ApprovalKind = approvalKind
	case control.PromptAsk:
		askDetail, ok := ctrl.(promptAskReader)
		if !ok {
			return
		}
		qs := askDetail.PendingAskQuestions(requestID)
		if len(qs) == 0 {
			return
		}
		resp.DetailAvailable = true
		resp.Questions = snapshotQuestions(qs)
	}
}

// decisionFaceFor renders the client-facing decision word for a ledger row.
func decisionFaceFor(dec control.PromptFinalDecision) string {
	switch {
	case dec.Kind == control.PromptAsk:
		return dec.Outcome // answered | dismissed
	case strings.HasPrefix(dec.Outcome, "allow"):
		return "approved"
	case dec.Outcome == "deny":
		return "denied"
	default:
		return dec.Outcome
	}
}

// wireAnswers renders adopted answers for the reconcile wire (nil-safe).
func wireAnswers(answers []event.AskAnswer) []map[string]any {
	if len(answers) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(answers))
	for _, a := range answers {
		out = append(out, map[string]any{"questionId": a.QuestionID, "selected": a.Selected})
	}
	return out
}

// tabActionAnswerItem is one question's answer in the structured arm.
type tabActionAnswerItem struct {
	QuestionID string   `json:"questionId"`
	Selected   []string `json:"selected"` // option labels (option questions)
	Text       string   `json:"text"`     // free-text arm (custom answer / text questions)
}

// validateStructuredAnswers maps a structured submission onto the pending ask's
// REAL questions. Every failure is a coded 400 with the controller untouched —
// an invalid request must never partially apply. The built batch follows the
// pending ask's own question order (deterministic model-side formatting).
func validateStructuredAnswers(questions []event.AskQuestion, items []tabActionAnswerItem) ([]event.AskAnswer, *servepool.TabBridgeResponse) {
	byID := make(map[string]event.AskQuestion, len(questions))
	for _, q := range questions {
		byID[q.ID] = q
	}
	seen := make(map[string]bool, len(items))
	answers := make([]event.AskAnswer, len(questions))
	filled := make(map[string]bool, len(questions))
	for _, item := range items {
		id := strings.TrimSpace(item.QuestionID)
		q, ok := byID[id]
		if !ok {
			return nil, codedTabActionErrorPtr(http.StatusBadRequest, "unknown_question",
				fmt.Sprintf("no such question %q on this ask", item.QuestionID))
		}
		if seen[id] {
			return nil, codedTabActionErrorPtr(http.StatusBadRequest, "duplicate_question",
				fmt.Sprintf("question %q appears more than once", id))
		}
		seen[id] = true
		hasSelected := len(item.Selected) > 0
		text := strings.TrimSpace(item.Text)
		if hasSelected && text != "" {
			return nil, codedTabActionErrorPtr(http.StatusBadRequest, "conflicting_answer",
				fmt.Sprintf("question %q: give selected or text, not both", id))
		}
		if !hasSelected && text == "" {
			return nil, codedTabActionErrorPtr(http.StatusBadRequest, "missing_answer",
				fmt.Sprintf("question %q carries no selection or text", id))
		}
		switch {
		case len(q.Options) == 0 && hasSelected:
			return nil, codedTabActionErrorPtr(http.StatusBadRequest, "text_required",
				fmt.Sprintf("question %q is a free-text question; send text", id))
		case len(q.Options) == 0:
			answers[indexOfQuestion(questions, id)] = event.AskAnswer{QuestionID: id, Selected: []string{text}}
		case hasSelected:
			if !q.Multi && len(item.Selected) != 1 {
				return nil, codedTabActionErrorPtr(http.StatusBadRequest, "invalid_arity",
					fmt.Sprintf("question %q takes exactly one selection", id))
			}
			if q.Multi && len(item.Selected) > len(q.Options) {
				return nil, codedTabActionErrorPtr(http.StatusBadRequest, "invalid_arity",
					fmt.Sprintf("question %q takes at most %d selections", id, len(q.Options)))
			}
			for _, label := range item.Selected {
				if !optionLabelKnown(q, label) {
					return nil, codedTabActionErrorPtr(http.StatusBadRequest, "invalid_option",
						fmt.Sprintf("question %q has no option %q", id, label))
				}
			}
			answers[indexOfQuestion(questions, id)] = event.AskAnswer{QuestionID: id, Selected: append([]string(nil), item.Selected...)}
		default:
			// Custom text on an option question: the desktop card's custom-answer
			// arm (an explicit free answer overriding the option set).
			answers[indexOfQuestion(questions, id)] = event.AskAnswer{QuestionID: id, Selected: []string{text}}
		}
		filled[id] = true
	}
	for _, q := range questions {
		if !filled[q.ID] {
			return nil, codedTabActionErrorPtr(http.StatusBadRequest, "missing_question",
				fmt.Sprintf("question %q of this ask was not answered", q.ID))
		}
	}
	return answers, nil
}

func optionLabelKnown(q event.AskQuestion, label string) bool {
	for _, opt := range q.Options {
		if opt.Label == label {
			return true
		}
	}
	return false
}

func indexOfQuestion(questions []event.AskQuestion, id string) int {
	for i, q := range questions {
		if q.ID == id {
			return i
		}
	}
	return -1
}

// codedTabActionErrorPtr is the pointer-returning twin of codedTabActionError
// for validation chains.
func codedTabActionErrorPtr(status int, code, message string) *servepool.TabBridgeResponse {
	resp := codedTabActionError(status, code, message)
	return &resp
}

// answersEqual compares a retry's submitted answers against the adopted ledger
// answers: same question set, same selections per question (order-insensitive).
func answersEqual(adopted, submitted []event.AskAnswer) bool {
	if len(adopted) != len(submitted) {
		return false
	}
	norm := make(map[string][]string, len(adopted))
	for _, a := range adopted {
		norm[a.QuestionID] = sortedCopy(a.Selected)
	}
	for _, a := range submitted {
		want, ok := norm[a.QuestionID]
		if !ok {
			return false
		}
		got := sortedCopy(a.Selected)
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
	}
	return true
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

// reconcileDecidedAnswer is the answer-action arm of the reconcile contract,
// consulted BEFORE the live-questions read: a decided ask has no questions left
// to validate against, so the retry is compared against the adopted ledger
// answers directly. Same content replays the final; different content is a
// conflict carrying the final; a bare tombstone is resolved_unknown.
func (a *App) reconcileDecidedAnswer(ctrl control.SessionAPI, requestID string, req tabActionAnswerRequest) (servepool.TabBridgeResponse, bool) {
	if ledger, ok := ctrl.(promptLedgerReader); ok {
		if dec, found := ledger.FinalPromptDecision(requestID); found {
			if req.turnChanged(dec.TurnID) {
				return promptTurnConflict(), true
			}
			if dec.Kind != control.PromptAsk {
				resp := codedTabActionError(http.StatusConflict, "kind_mismatch",
					fmt.Sprintf("request %q was decided as a %s (%s)", requestID, dec.Kind, dec.Outcome))
				return resp, true
			}
			items := req.Answers
			if len(items) == 0 && len(dec.Answers) == 1 {
				items = []tabActionAnswerItem{{QuestionID: dec.Answers[0].QuestionID, Text: req.Text}}
			}
			if len(items) > 0 && rawItemsMatchAnswers(dec.Answers, items) {
				body := map[string]any{
					"status": "answered", "action": "answer", "requestId": requestID,
					"answers": wireAnswers(dec.Answers), "idempotent": true, "source": "controller",
				}
				return servepool.TabBridgeResponse{Payload: body}, true
			}
			resp := codedTabActionError(http.StatusConflict, "already_decided",
				fmt.Sprintf("request %q was answered with different content (%s); the adopted answers stand", requestID, clipRunesForGateway(adoptedAnswersDigest(dec.Answers), 120)))
			return resp, true
		}
	}
	if tomb, ok := ctrl.(promptTombstoneReader); ok && tomb.PromptWasResolved(requestID) {
		resp := codedTabActionError(http.StatusConflict, "already_resolved",
			fmt.Sprintf("request %q was resolved earlier; its outcome is not retrievable from this runtime", requestID))
		return resp, true
	}
	return servepool.TabBridgeResponse{}, false
}

// rawItemsMatchAnswers compares a structured retry against the adopted ledger
// answers: same question set, each question answered once, same selections
// (order-insensitive; a text arm maps to a single selection).
func rawItemsMatchAnswers(adopted []event.AskAnswer, items []tabActionAnswerItem) bool {
	if len(adopted) == 0 {
		return len(items) == 0
	}
	byID := make(map[string][]string, len(adopted))
	for _, a := range adopted {
		byID[a.QuestionID] = sortedCopy(a.Selected)
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.QuestionID)
		want, ok := byID[id]
		if !ok || seen[id] {
			return false
		}
		seen[id] = true
		got := append([]string(nil), item.Selected...)
		if text := strings.TrimSpace(item.Text); text != "" {
			if len(got) > 0 {
				return false
			}
			got = []string{text}
		}
		if len(got) != len(want) {
			return false
		}
		got = sortedCopy(got)
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
	}
	return len(seen) == len(byID)
}

// reconcileDecidedRequest answers a decision whose prompt left the pending set:
// same retry replays the authoritative final (ledger), an opposite/different
// retry is a coded conflict carrying the final, a bare tombstone is an honest
// resolved_unknown, and a miss falls through to the caller's no_pending_request.
func (a *App) reconcileDecidedRequest(ctrl control.SessionAPI, d tabPassThroughDecision) (servepool.TabBridgeResponse, bool) {
	if ledger, ok := ctrl.(promptLedgerReader); ok {
		if dec, found := ledger.FinalPromptDecision(d.requestID); found {
			if d.expect.turnChanged(dec.TurnID) {
				return promptTurnConflict(), true
			}
			wanted := control.PromptApproval
			if d.action == "answer" {
				wanted = control.PromptAsk
			}
			if dec.Kind != wanted {
				resp := codedTabActionError(http.StatusConflict, "kind_mismatch",
					fmt.Sprintf("request %q was decided as a %s (%s)", d.requestID, dec.Kind, dec.Outcome))
				return resp, true
			}
			if d.action == "answer" {
				if answersEqual(dec.Answers, d.answer.Questions) {
					body := map[string]any{
						"status": "answered", "action": "answer", "requestId": d.requestID,
						"answers": wireAnswers(dec.Answers), "idempotent": true, "source": "controller",
					}
					return servepool.TabBridgeResponse{Payload: body}, true
				}
				resp := codedTabActionError(http.StatusConflict, "already_decided",
					fmt.Sprintf("request %q was answered with different content (%s); the adopted answers stand", d.requestID, clipRunesForGateway(adoptedAnswersDigest(dec.Answers), 120)))
				return resp, true
			}
			approved := strings.HasPrefix(dec.Outcome, "allow")
			if (d.action == "approve") == approved {
				body := map[string]any{
					"status": "decided", "action": d.action, "requestId": d.requestID,
					"outcome": dec.Outcome, "idempotent": true, "source": "controller",
				}
				if approved {
					body["decision"] = "approved"
				} else {
					body["decision"] = "denied"
				}
				return servepool.TabBridgeResponse{Payload: body}, true
			}
			resp := codedTabActionError(http.StatusConflict, "already_decided",
				fmt.Sprintf("request %q was already decided: %s", d.requestID, adoptedDecisionDigest(dec)))
			return resp, true
		}
	}
	if tomb, ok := ctrl.(promptTombstoneReader); ok && tomb.PromptWasResolved(d.requestID) {
		resp := codedTabActionError(http.StatusConflict, "already_resolved",
			fmt.Sprintf("request %q was resolved earlier; its outcome is not retrievable from this runtime", d.requestID))
		return resp, true
	}
	return servepool.TabBridgeResponse{}, false
}

// adoptedAnswersDigest renders the adopted answers compactly for conflict text.
func adoptedAnswersDigest(answers []event.AskAnswer) string {
	parts := make([]string, 0, len(answers))
	for _, a := range answers {
		parts = append(parts, a.QuestionID+"="+strings.Join(a.Selected, "|"))
	}
	return strings.Join(parts, ", ")
}

// adoptedDecisionDigest renders an approval decision compactly.
func adoptedDecisionDigest(dec control.PromptFinalDecision) string {
	if strings.HasPrefix(dec.Outcome, "allow") {
		return "approved (" + dec.Outcome + ")"
	}
	return "denied (" + dec.Outcome + ")"
}
