package control

import (
	"log/slog"
	"strings"

	"reasonix/internal/sessioninbox"
)

// InboxCancelResult is the authoritative receipt for a cancel+withdraw
// operation. Only IDs in DiscardedItemIDs are safe for a frontend to restore
// into its draft.
type InboxCancelResult struct {
	DiscardedItemIDs []string
	Warning          string
}

// logInboxCancelDecision emits one structured cancel record per discarded
// item (tl1747). Field contract matches the desktop delivery-decision lines
// (delivery_decision / decision_reason / session / topic) plus cancel_source
// for the who-cancelled distribution; session carries the item's CollabMailTo
// (empty for local queue entries). Observation only — the cancel semantics
// are untouched.
func logInboxCancelDecision(cancelSource string, discarded []sessioninbox.InboxItemMeta) {
	for _, item := range discarded {
		slog.Info("session-collab delivery decision",
			"delivery_decision", "cancelled",
			"decision_reason", "inbox_cancel",
			"session", item.CollabMailTo,
			"topic", "",
			"msg_id", item.ID,
			"cancel_source", cancelSource,
			"source", item.Source,
		)
	}
}

// CancelWithInboxItems stops the active turn and discards only the durable
// pending items explicitly owned by the cancelling frontend. Admission is
// paused around the batch deletion so TurnDone cannot race a cancelled item
// into a new provider turn. Unrelated inbox items remain intact.
func (c *Controller) CancelWithInboxItems(ids []string, source string) error {
	_, err := c.CancelWithInboxItemsResult(ids, source)
	return err
}

// CancelWithInboxItemsResult serializes withdrawal against every inbox
// admission path and returns exactly the durable messages that were removed.
// A consumed/running item is intentionally absent from the receipt.
func (c *Controller) CancelWithInboxItemsResult(ids []string, source string) (InboxCancelResult, error) {
	c.inbox.admissionMu.Lock()
	defer c.inbox.admissionMu.Unlock()
	st, err := c.ensureInbox()
	if err != nil {
		c.CancelFrom(CancelSourceInboxDiscard)
		return InboxCancelResult{DiscardedItemIDs: []string{}}, err
	}
	return discardAndCancel(st, ids, source, func() { c.CancelFrom(CancelSourceInboxDiscard) })
}

// CancelWithInboxItemsIfTurn binds the withdrawal and the stop to one turn.
// Queue admission stays serialized as in CancelWithInboxItemsResult. Neither
// the desktop binding lock nor c.mu may cover a store operation or callback.
func (c *Controller) CancelWithInboxItemsIfTurn(turnID, expectedPath string, ids []string, source string, lockBinding func() func()) (InboxCancelResult, error) {
	if turnID == "" || expectedPath == "" || lockBinding == nil {
		return InboxCancelResult{}, ErrInboxSessionChanged
	}
	c.inbox.admissionMu.Lock()
	defer c.inbox.admissionMu.Unlock()
	// The UI can only withdraw items from an already-open queue. Calling
	// ensureInbox here could open and reconcile a different session.
	c.inbox.mu.Lock()
	st := c.inbox.store
	c.inbox.mu.Unlock()
	if st == nil || st.SessionPath() != expectedPath {
		return InboxCancelResult{}, ErrInboxSessionChanged
	}
	release := lockBinding()
	if release == nil {
		return InboxCancelResult{}, ErrInboxSessionChanged
	}
	c.mu.Lock()
	if !c.matchesStopTurnLocked(turnID, expectedPath) {
		c.mu.Unlock()
		release()
		return InboxCancelResult{}, ErrInboxSessionChanged
	}
	target := c.captureCancelLocked(CancelSourceInboxDiscard)
	c.mu.Unlock()
	release()

	// Even a failed discard must stop the captured turn, never its successor.
	cancel := func() {
		c.promptResolveMu.Lock()
		c.signalCancel(target)
		c.promptResolveMu.Unlock()
		c.finishCancel(target.turnID, true, cancelTurnLive)
	}
	return discardAndCancel(st, ids, source, cancel)
}

func discardAndCancel(st *sessioninbox.Store, ids []string, source string, cancel func()) (InboxCancelResult, error) {
	result := InboxCancelResult{DiscardedItemIDs: []string{}}
	wasPaused := st.Snapshot().Paused
	if err := st.SetPaused(true); err != nil {
		cancel()
		return result, err
	}
	discarded, err := st.DiscardPendingItemsOwnedMetasResult(ids, strings.TrimSpace(source))
	if err != nil {
		// Keep the inbox paused for inspection if an item already crossed the
		// admission boundary. Cancellation still stops that in-flight turn.
		cancel()
		return result, err
	}
	result.DiscardedItemIDs = sessioninbox.InboxItemIDs(discarded)
	// tl1747: one structured cancel record per discarded item (cancel_source
	// names the cancelling frontend).
	logInboxCancelDecision(strings.TrimSpace(source), discarded)
	cancel()
	if !wasPaused {
		if err := st.SetPaused(false); err != nil {
			result.Warning = "The turn was stopped, but the message queue remains paused. Review it before resuming."
			return result, nil
		}
	}
	return result, nil
}
