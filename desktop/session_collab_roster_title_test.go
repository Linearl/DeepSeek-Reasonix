package main

import (
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
)

func TestListAddressableSessionsUsesScopedSidebarTopicTitles(t *testing.T) {
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()
	if err := addProject(projectRoot, "Roster Titles"); err != nil {
		t.Fatal(err)
	}

	const topicID = "topic-shared"
	globalPath := seedSessionFileWithMeta(t, config.SessionDir(), "global.jsonl", func(meta *agent.BranchMeta) {
		meta.TopicID = topicID
		meta.TopicTitle = "Old global sidecar title"
		meta.Scope = "global"
	})
	projectPath := seedSessionFileWithMeta(t, config.ProjectSessionDir(projectRoot), "project.jsonl", func(meta *agent.BranchMeta) {
		meta.TopicID = topicID
		meta.TopicTitle = "Old project sidecar title"
		meta.Scope = "project"
		meta.WorkspaceRoot = projectRoot
	})
	archivedPath := seedSessionFileWithMeta(t, config.ArchiveDir(), "archived-project.jsonl", func(meta *agent.BranchMeta) {
		meta.TopicID = topicID
		meta.TopicTitle = "Old archived sidecar title"
		meta.Scope = "project"
		meta.WorkspaceRoot = projectRoot
	})
	legacyArchivedPath := seedSessionFileWithMeta(t, config.ArchiveDir(), "legacy-archived-project.jsonl", func(meta *agent.BranchMeta) {
		meta.TopicID = topicID
		meta.TopicTitle = "Historical legacy archive title"
		meta.Scope = "project"
	})
	if err := desktopTopicState.SetTitle("", topicID, "Current global title", topicTitleSourceManual); err != nil {
		t.Fatal(err)
	}
	if err := desktopTopicState.SetTitle(projectRoot, topicID, "Current project title", topicTitleSourceManual); err != nil {
		t.Fatal(err)
	}

	rows := NewApp().ListAddressableSessions()
	want := map[string]string{
		globalPath:         "Current global title",
		projectPath:        "Current project title",
		archivedPath:       "Current project title",
		legacyArchivedPath: "Historical legacy archive title",
	}
	for _, row := range rows {
		if title, ok := want[row.SessionPath]; ok {
			if row.Title != title {
				t.Errorf("title for %q = %q, want scoped sidebar title %q", row.SessionPath, row.Title, title)
			}
			if row.SessionPath == archivedPath && !row.Archived {
				t.Errorf("archived session %q was not marked archived", row.SessionPath)
			}
			delete(want, row.SessionPath)
		}
	}
	for path, title := range want {
		t.Errorf("session %q missing; expected title %q", path, title)
	}
}

func TestListAddressableSessionsFallsBackWhenSidebarTopicTitleMissing(t *testing.T) {
	isolateDesktopUserDirs(t)
	path := seedSessionFileWithMeta(t, config.SessionDir(), "fallback.jsonl", func(meta *agent.BranchMeta) {
		meta.TopicID = "topic-without-sidebar-title"
		meta.TopicTitle = "Readable sidecar title"
		meta.Scope = "global"
	})

	for _, row := range NewApp().ListAddressableSessions() {
		if row.SessionPath == path {
			if row.Title != "Readable sidecar title" {
				t.Fatalf("title = %q, want readable sidecar fallback", row.Title)
			}
			return
		}
	}
	t.Fatalf("session %q missing from addressable list", path)
}
