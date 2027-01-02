package control

import (
	"strings"
	"sync"
	"time"

	"reasonix/internal/event"
)

// tl2516 final-decision ledger: one reconcilable row per adopted approve /
// deny / answer / dismiss (the tl2387 one-final-state read model), written at
// the decision choke points only. Bounded FIFO; durable history is tl2498's job.

// promptLedgerCap bounds the ledger; ~a session's worth of prompts.
const promptLedgerCap = 512

// PromptFinalDecision is one adopted decision. Outcome follows the receipt
// vocabulary: approval deny / allow_once / allow_session / allow_persistent /
// allow_project / plan actions; ask answered / dismissed / unanswered or a
// policy outcome (auto_answered / timeout_refused / timeout_stopped).
type PromptFinalDecision struct {
	PromptID      string
	TurnID        string
	Kind          PromptKind
	Outcome       string
	Allow         bool              // approval arm: the adopted allow/deny face
	Answers       []event.AskAnswer // ask arm: the adopted per-question answers
	DecidedAtUnix int64
}

// promptLedgerState owns the bounded FIFO behind its own lock; writers run
// under promptResolveMu (the choke points serialize there), readers do not.
type promptLedgerState struct {
	mu      sync.Mutex
	entries map[string]PromptFinalDecision
	order   []string
}

func (l *promptLedgerState) record(dec PromptFinalDecision) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.entries == nil {
		l.entries = map[string]PromptFinalDecision{}
	}
	key := dec.PromptID
	if _, exists := l.entries[key]; !exists {
		l.order = append(l.order, key)
		if len(l.order) > promptLedgerCap {
			oldest := l.order[0]
			l.order = l.order[1:]
			delete(l.entries, oldest)
		}
	}
	l.entries[key] = dec
}

func (l *promptLedgerState) lookup(promptID string) (PromptFinalDecision, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	dec, ok := l.entries[promptID]
	return dec, ok
}

// recordPromptFinalDecision is the ledger write behind the choke points; it
// never fails (or alters) the decision it records.
func (c *Controller) recordPromptFinalDecision(promptID, turnID string, kind PromptKind, outcome string, allow bool, answers []event.AskAnswer) {
	if c == nil || promptID == "" || outcome == "" {
		return
	}
	c.promptLedger.record(PromptFinalDecision{
		PromptID:      promptID,
		TurnID:        turnID,
		Kind:          kind,
		Outcome:       outcome,
		Allow:         allow,
		Answers:       answers,
		DecidedAtUnix: time.Now().Unix(),
	})
}

// FinalPromptDecision returns the authoritative final state of a decided
// prompt (tl2516 reconcile arm). ok=false = no record: still pending, or ended
// without a user/executed decision — the caller answers "cannot confirm".
func (c *Controller) FinalPromptDecision(promptID string) (PromptFinalDecision, bool) {
	if c == nil {
		return PromptFinalDecision{}, false
	}
	return c.promptLedger.lookup(promptID)
}

// PromptWasResolved reports the promptOwner tombstone (resolved through the
// exact boundary). A tombstone without a ledger row means "resolved, outcome
// content not retrievable" — the honest resolved_unknown arm.
func (c *Controller) PromptWasResolved(promptID string) bool {
	if c == nil {
		return false
	}
	return c.promptOwner.WasResolved(promptID)
}

// promptFinalKind maps the approval-side pending kind label onto the identity
// PromptKind (the vocabularies already meet in registerOwnedPrompt).
func promptFinalKind(approvalKind string) PromptKind {
	switch approvalKind {
	case "plan":
		return PromptPlan
	case "recovery":
		return PromptRecovery
	default:
		return PromptApproval
	}
}

// recordApprovalFinalDecision is the approval-family write, called from
// recordDecisionReceipt — the choke point every approval decision funnels
// through. allow outcomes share the "allow" prefix by construction.
func (c *Controller) recordApprovalFinalDecision(pending pendingApproval, outcome string) {
	if c == nil || pending.id == "" || outcome == "" {
		return
	}
	c.recordPromptFinalDecision(pending.id, pending.turnID, promptFinalKind(pending.kind), outcome, strings.HasPrefix(outcome, "allow"), nil)
}

// recordAskFinalDecision records replies delivered to the waiter. A live
// skip cancels the turn and the waiter records one unanswered row instead.
// tl2498: the same choke point writes the durable ask question/answer rows —
// the ledger above is the in-memory read model, the transcript rows are its
// durable history.
func (c *Controller) recordAskFinalDecision(promptID, turnID string, questions []event.AskQuestion, answers []event.AskAnswer) {
	if c == nil || promptID == "" {
		return
	}
	outcome := "answered"
	adopted := answers
	if !askAnswersHaveSelection(answers) {
		outcome = "dismissed"
		// A dismissal adopted no content: the empty-selection placeholders are
		// bookkeeping, not answers — keep the row content-free so a reconcile
		// reply never renders phantom selections.
		adopted = nil
	}
	c.recordPromptFinalDecision(promptID, turnID, PromptAsk, outcome, false, adopted)
	c.recordAskTranscriptRows(promptID, questions, outcome, adopted)
}
