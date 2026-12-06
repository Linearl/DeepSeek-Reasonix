package desktopremote

import (
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
)

// RemoteTabStateView is the payload on the remote-tab:{id}:state channel.
// State: connecting | ready | reconnecting | serve_down | error.
type RemoteTabStateView struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// remoteTabMeta builds the frontend-facing shape of one remote tab; the
// create and reuse paths share it so both return identical metas. RemoteState
// seeds the surface before any state event arrives this run (restored shells).
func RemoteTabMetaLocked(tab *Tab) tabcore.TabMeta {
	label := tab.HostLabel
	if strings.TrimSpace(tab.Model) != "" {
		label = tab.Model
	}
	ref := tab.Ref
	return tabcore.TabMeta{
		ID:              tab.Id,
		Scope:           "project",
		WorkspaceRoot:   tab.Ref.Workspace,
		WorkspaceName:   RemoteWorkspaceName(tab.Ref.Workspace),
		TopicID:         RemoteTabTopicID(tab),
		TopicTitle:      tab.TopicTitle,
		SessionPath:     tab.Session.Path,
		Label:           label,
		Mode:            "normal",
		Active:          true,
		Cwd:             tab.Ref.Workspace,
		Remote:          &ref,
		RemoteState:     tab.State,
		Ready:           tab.State == "ready",
		Running:         tab.Runtime.Running || tab.Runtime.PendingPrompt || tab.Runtime.BackgroundJobs > 0,
		TurnStartedAt:   tab.Runtime.TurnStartedAt,
		PendingPrompt:   tab.Runtime.PendingPrompt,
		BackgroundJobs:  tab.Runtime.BackgroundJobs,
		CancelRequested: tab.Runtime.CancelRequested,
		Cancellable:     tab.Runtime.Cancellable,
		ReadOnly:        tab.Session.TakenOver,
		TakenOver:       tab.Session.TakenOver,
	}
}

func RemoteTabTopicID(tab *Tab) string {
	if tab == nil {
		return ""
	}
	return tab.Ref.HostID + "\x00" + tab.Ref.Workspace + "\x00" + tab.Session.Name
}
