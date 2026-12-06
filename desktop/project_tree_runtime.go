package main

import (
	"reasonix/desktop/internal/desktop/appstate"
	"time"

)

// noteActivityStatus refreshes a tab's activity timestamp on every status
// event, even an unchanged one: the TTL watchdog measures silence, not how
// long a status has been displayed, so a long but active turn is never reaped.
func noteProjectTreeActivity(s *appstate.ProjectTreeRuntimeState, tabID string) {
	s.SetActivityAt(tabID, time.Now())
	// Runtime snapshots, not silence, determine whether work remains active.
}

func syncRuntimeWorkspaceRootSpelling(tab *WorkspaceTab, projects []desktopProject) bool {
	if tab == nil || tab.Scope != "project" {
		return false
	}
	i := projectIndexByRoot(projects, tab.WorkspaceRoot)
	if i < 0 || tab.WorkspaceRoot == projects[i].Root {
		return false
	}
	tab.WorkspaceRoot = projects[i].Root
	return true
}





func cloneRuntimeTopics(topics []ProjectRuntimeTopic) []ProjectRuntimeTopic {
	var cloneNode func(ProjectNode) ProjectNode
	cloneNode = func(node ProjectNode) ProjectNode {
		next := node
		next.Children = make([]ProjectNode, len(node.Children))
		for i, child := range node.Children {
			next.Children[i] = cloneNode(child)
		}
		if node.Remote != nil {
			remote := *node.Remote
			next.Remote = &remote
		}
		return next
	}
	result := make([]ProjectRuntimeTopic, len(topics))
	for i, topic := range topics {
		result[i] = topic
		result[i].Node = cloneNode(topic.Node)
	}
	return result
}



















const (
	// topicActivityStatusTTL bounds how long a live spinner status may go
	// without any turn event before it is treated as orphaned. A flat TTL is
	// used instead of a per-session P99: turn durations are not tracked
	// per session in this package, and simplicity wins (#8528/#8555/#8859).
	topicActivityStatusTTL = 10 * time.Minute
)

// liveTopicActivityStatus reports statuses that must be terminated by a
// TurnDone event; if that event is lost the spinner would run forever.
// waiting_confirmation is excluded: it waits on the user, not on turn events.
func liveTopicActivityStatus(status string) bool {
	switch status {
	case topicStatusThinking, topicStatusStreaming:
		return true
	}
	return false
}






