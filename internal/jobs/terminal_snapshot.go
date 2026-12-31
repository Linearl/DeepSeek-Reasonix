package jobs

// tl2625 — non-consuming terminal reads and artifact path lookup for the
// bounded-foreground collect and the sub-agent start receipts.

// JobArtifactPathForSession returns the on-disk artifact log path for one
// session-owned job, "" when the id is unknown or no artifact file exists
// (tl2625: sub-agent start receipts surface it so the parent can read the live
// output and the final answer directly from disk).
func (m *Manager) JobArtifactPathForSession(parentSession, id string) string {
	j := m.get(parentSession, id)
	if j == nil {
		return ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.artifactPath
}

// TerminalOutputForSession reports whether one session-owned job reached its
// terminal state and, when it has, returns its full final output (result text
// or the persisted artifact contents) without consuming any incremental read
// cursor (tl2625: the bounded-foreground collect reads through this instead of
// OutputForSession so a detached job's bash_output stream stays intact).
// ok is false when the id is unknown; done is false while the job still runs.
func (m *Manager) TerminalOutputForSession(parentSession, id string) (done bool, st Status, output string, ok bool) {
	j := m.get(parentSession, id)
	if j == nil {
		return false, "", "", false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	select {
	case <-j.done:
	default:
		return false, j.status, "", true
	}
	st = j.status
	output = j.result
	if output == "" && j.artifactPath != "" {
		output = j.readArtifactAllLocked()
	}
	if output == "" {
		output = string(j.tail)
	}
	return true, st, output, true
}
