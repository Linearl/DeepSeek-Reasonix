package main

// session_trash_agent_shells.go — tl1710 宿主面壳（tl2011 波2 S3b：装配体迁
// internal/desktop/session，App 只留 metas 取数+委托；分层归属=绑定壳）。
import (
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
)

// agentTrashList assembles the trash entries the trash_list tool reports.
// It rides the SAME listing chain the Trash page renders (ListTrashedSessions
// → listTrashedSessionBuckets), so the agent's view of the trash cannot drift
// from the user's; hasTurn is probed from the bucket transcript itself with
// the same probe delete_session's impact uses.
func (a *App) agentTrashList() ([]agent.TrashEntry, error) {
	return session.AgentTrashEntriesFromMetas(a.ListTrashedSessions())
}

// agentTrashRestore restores one trashed session through the Trash page's own
// channel (RestoreSession → restoreSession): the destroy/open/cleanup-pending
// guards, the artifact conflict preflight, the topic-index/grouping heal and
// the tree-change broadcast all run — nothing about the restore is re-implemented
// here (task tl1710 件2; non-goal: no file-level bypass of the host).
func (a *App) agentTrashRestore(path string) error {
	return a.RestoreSession(path)
}
