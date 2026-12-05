package main

func persistedDesktopTabEntry(tab *WorkspaceTab) desktopTabEntry {
	return desktopTabEntry{
		ID:                tab.ID,
		Scope:             tab.Scope,
		WorkspaceRoot:     tab.WorkspaceRoot,
		TopicID:           tab.TopicID,
		SessionPath:       tabCurrentSessionPath(tab),
		ReadOnly:          tab.ReadOnly,
		TakeoverSpectator: tab.Takeover.Spectator,
		Model:             tab.Model,
		Effort:            cloneStringPtr(tab.Effort),
		AgentPreset:       currentTabAgentPreset(tab),
		TokenMode:         currentTabTokenMode(tab),
		QualityFloor:      tab.QualityFloor,
		Mode:              persistedTabMode(currentTabMode(tab)),
		Goal:              persistedTabGoal(tab),
		ToolApprovalMode:  persistedToolApprovalMode(currentTabToolApprovalMode(tab)),
		// tab.Autopilot is gate-filtered at every write site (task 325), so
		// the persisted flag is already yolo-consistent; restore re-gates
		// anyway (X4 断点 C, task 465).
		Autopilot:   tab.Autopilot,
		PinnedFiles: tab.PendingLegacyPinnedFilesForPersistence(),
	}
}
