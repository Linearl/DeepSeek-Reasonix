package tabcore

import "reasonix/internal/control"

func (t *WorkspaceTab) IsClosingForEviction() bool {
	t.SaveMu.Lock()
	defer t.SaveMu.Unlock()
	return t.Closing
}

func (t *WorkspaceTab) EvictionSaveBlocked() bool {
	t.SaveMu.Lock()
	defer t.SaveMu.Unlock()
	return t.Closing || t.Saving || t.SaveFailures != 0
}

func (t *WorkspaceTab) evictionActivity(ctrl control.SessionAPI) string {
	if t.EvictionSaveBlocked() {
		return "save pending or failed"
	}
	if status := ctrl.RuntimeStatus(); status.Running || status.PendingPrompt || status.BackgroundJobs > 0 {
		return "runtime work"
	}
	return ""
}

func (t *WorkspaceTab) IdleEvictionBlocker(ctrl control.SessionAPI) string {
	if reason := t.evictionActivity(ctrl); reason != "" {
		return reason
	}
	if ctrl.SessionHasUnsavedChanges() {
		return "unsaved changes"
	}
	// A large transcript digest may overlap a job start or another save.
	return t.evictionActivity(ctrl)
}

// Guarded by TabEventSink.Mu. A completion can arrive while the eviction
// guard is sampling runtime or persistence, before it knows it must wait.
type idleEvictionWait struct {
	revision uint64
	retry    func()
}

func (s *TabEventSink) IdleEvictionRevision() uint64 {
	if s == nil {
		return 0
	}
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.idleEviction.revision
}

func (s *TabEventSink) DeferIdleEviction(revision uint64, retry func()) {
	if s == nil || retry == nil {
		return
	}
	s.Mu.Lock()
	if s.idleEviction.revision == revision {
		s.idleEviction.retry = retry
		s.Mu.Unlock()
		return
	}
	s.Mu.Unlock()
	retry()
}

func (s *TabEventSink) WakeIdleEviction() {
	if s == nil {
		return
	}
	s.Mu.Lock()
	s.idleEviction.revision++
	retry := s.idleEviction.retry
	s.idleEviction.retry = nil
	s.Mu.Unlock()
	if retry != nil {
		retry()
	}
}
