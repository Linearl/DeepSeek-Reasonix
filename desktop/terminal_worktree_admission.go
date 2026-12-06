package main



func (m *terminalManager) hasRunningForTabs(tabIDs map[string]struct{}) bool {
	if m == nil || len(tabIDs) == 0 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, session := range m.sessions {
		if session == nil || !session.view.Running {
			continue
		}
		if _, ok := tabIDs[session.tabID]; ok {
			return true
		}
	}
	return false
}
