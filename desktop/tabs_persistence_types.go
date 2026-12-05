package main


func persistedDesktopTabEntry(tab *WorkspaceTab) desktopTabEntry {
	return desktopTabEntry{
		ID:                tab.ID,
		Scope:             tab.Scope,
		WorkspaceRoot:     tab.WorkspaceRoot,
		TopicID:           tab.TopicID,
		SessionPath:       tab.currentSessionPath(),
		ReadOnly:          tab.ReadOnly,
		TakeoverSpectator: tab.Takeover.Spectator,
		Model:             tab.model,
		Effort:            cloneStringPtr(tab.effort),
		AgentPreset:       currentTabAgentPreset(tab),
		TokenMode:         currentTabTokenMode(tab),
		QualityFloor:      tab.qualityFloor,
		Mode:              persistedTabMode(currentTabMode(tab)),
		Goal:              persistedTabGoal(tab),
		ToolApprovalMode:  persistedToolApprovalMode(currentTabToolApprovalMode(tab)),
		// tab.autopilot is gate-filtered at every write site (task 325), so
		// the persisted flag is already yolo-consistent; restore re-gates
		// anyway (X4 断点 C, task 465).
		Autopilot:   tab.autopilot,
		PinnedFiles: tab.pendingLegacyPinnedFilesForPersistence(),
	}
}
