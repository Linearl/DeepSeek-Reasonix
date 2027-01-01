package main

import "reasonix/internal/skill"

func (a *App) SkillUsage() (skill.UsageReport, error) {
	return skill.ReadUsage(a.activeWorkspaceRoot())
}
