package turnevent

import (
	"time"

	"reasonix/internal/boottrace"
	"reasonix/internal/event"
)

func (l *Ledger) Append(e event.Event, status event.TurnStatus) (event.Event, bool, error) {
	if l == nil {
		return e, true, nil
	}
	// Observe only a live, successfully recorded queue entry. Keep the log
	// callback outside l.mu. Begin, replay and void returns are not receipts.
	var submission string
	if e.Kind == event.TurnStatusChanged && e.Status == event.TurnQueued {
		defer func() {
			if submission != "" {
				boottrace.NoteQueued(submission, time.Now())
			}
		}()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	stamped, ok, err := l.appendLocked(e, status)
	if err == nil && ok && stamped.Kind == event.TurnStatusChanged && stamped.Status == event.TurnQueued &&
		stamped.TurnID != "" && l.path != "" && l.active != "" {
		submission = l.routing.submissionID
	}
	return stamped, ok, err
}
