package main

// session_context_baseline_shells.go — tl2033 绑定壳（tl2011 波2 S3b：实现迁包）。
import "reasonix/desktop/internal/desktop/session"

// SessionContextBaselineView is the wire shape of one session's persisted
// context_baseline record. SampledAtMs is unix ms (0 = the record predates a
// stamped write, which the persist chain never produces today).
type SessionContextBaselineView = session.SessionContextBaselineView

// GetSessionContextBaseline answers the sidebar hover card for ONE session
// path — a per-path read like GetSessionPurpose.
func (a *App) GetSessionContextBaseline(sessionPath string) (*SessionContextBaselineView, error) {
	return session.GetSessionContextBaseline(sessionPath)
}
