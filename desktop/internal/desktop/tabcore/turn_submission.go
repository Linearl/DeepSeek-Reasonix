package tabcore

// tryBeginTurn reserves the tab until its TurnDone has finished fan-out. The
// controller clears RuntimeStatus().Running before it emits TurnDone, so the
// controller status alone leaves a window where a new turn can inherit the old
// turn's forwarder or have its replacement cleared by the old completion.
func (s *TabEventSink) TryBeginTurn(submissionID ...string) bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Turn.inFlight {
		return false
	}
	s.Turn = turnSubmissionState{inFlight: true, submissionID: FirstSubmissionID(submissionID)}
	return true
}

func (s *TabEventSink) CancelTurnStart() {
	s.Mu.Lock()
	s.Turn = turnSubmissionState{}
	s.Mu.Unlock()
}

// clearInFlightIfHeld releases a held turn reservation and reports whether it
// did, returning the reserved submissionID for observability (任务922, 886
// 机制①). Distinct from cancelTurnStart, which clears unconditionally: the
// residue self-heal must log only when it actually found and removed a
// stranded reservation.
func (s *TabEventSink) clearInFlightIfHeld() (bool, string) {
	if s == nil {
		return false, ""
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if !s.Turn.inFlight {
		return false, ""
	}
	submissionID := s.Turn.submissionID
	s.Turn = turnSubmissionState{}
	return true, submissionID
}

func (s *TabEventSink) SubmissionIDSnapshot() string {
	if s == nil {
		return ""
	}
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.Turn.submissionID
}
