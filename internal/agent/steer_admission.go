package agent

// AdmitSteerItem shares the intake gate with closeSteerIntakeIfIdle and
// flushSteerQueue. It reports whether the gate was open. Only then does it
// call commit. A failed commit or duplicate returns a nil loader.
func (a *Agent) AdmitSteerItem(commit func() (string, func() (SteerPayload, error))) bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if !a.steerRunActive {
		return false
	}
	if itemID, load := commit(); load != nil {
		a.queueSteerLocked(itemID, load)
	}
	return true
}

func (a *Agent) queueSteerLocked(itemID string, load func() (SteerPayload, error)) {
	a.steerQueue = append(a.steerQueue, steerEntry{itemID: itemID, load: load})
	a.steerConsumed = false
}
