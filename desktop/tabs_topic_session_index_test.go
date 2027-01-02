package main

// tabs_topic_session_index_test.go — tabs_topic 测试·话题会话索引卷（tl2665 纯移动拆分，源 tabs_topic_test.go）。
// 话题会话定位/清理挂起跳过/索引并发写入、建话题双侧栏与重开激活。
// 测试体逐字节搬运零变更。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
)

func TestFindTopicSessionIndexRefreshesWhenMetaChanges(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	topicID := "topic_cache_refresh"
	now := time.Now().UTC()
	first := writeTopicSessionWithPrompt(t, dir, "first.jsonl", topicID, "First", "", "first prompt", now.Add(-time.Hour))

	if got := findTopicSession(dir, topicID); got != first {
		t.Fatalf("first lookup = %q, want %q", got, first)
	}

	second := writeTopicSessionWithPrompt(t, dir, "second.jsonl", topicID, "Second", "", "second prompt", now)
	if got := findTopicSession(dir, topicID); got != second {
		t.Fatalf("lookup after new session = %q, want newer %q", got, second)
	}

	meta, ok, err := agent.LoadBranchMeta(second)
	if err != nil || !ok {
		t.Fatalf("load second meta: ok=%v err=%v", ok, err)
	}
	meta.TopicID = "topic_cache_other"
	meta.UpdatedAt = now.Add(time.Hour)
	if err := agent.SaveBranchMetaPreserveUpdated(second, meta); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(agent.BranchMetaPath(second), future, future); err != nil {
		t.Fatal(err)
	}

	if got := findTopicSession(dir, topicID); got != first {
		t.Fatalf("lookup after retopic = %q, want remaining %q", got, first)
	}
	if got := findTopicSession(dir, "topic_cache_other"); got != second {
		t.Fatalf("lookup for retopic session = %q, want %q", got, second)
	}
}

func TestFindTopicSessionSkipsCleanupPending(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	topicID := "topic_skip_pending"
	now := time.Now().UTC()
	normal := writeTopicSessionWithPrompt(t, dir, "normal.jsonl", topicID, "Normal", "", "normal prompt", now)
	pending := writeTopicSessionWithPrompt(t, dir, "pending.jsonl", topicID, "Pending", "", "pending prompt", now.Add(time.Hour))

	if got := findTopicSession(dir, topicID); got != pending {
		t.Fatalf("pre-marker lookup = %q, want newest pending %q", got, pending)
	}
	if err := agent.MarkCleanupPending(pending, "delete"); err != nil {
		t.Fatal(err)
	}
	if got := findTopicSession(dir, topicID); got != normal {
		t.Fatalf("lookup with cleanup-pending newest = %q, want normal %q", got, normal)
	}
	if err := agent.MarkCleanupPending(normal, "delete"); err != nil {
		t.Fatal(err)
	}
	if got := findTopicSession(dir, topicID); got != "" {
		t.Fatalf("lookup with only cleanup-pending sessions = %q, want empty", got)
	}
}

func TestOpenProjectTabSkipsCleanupPendingTopicSession(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	app := NewApp()
	topic, err := app.CreateTopic("project", projectRoot, "Pending topic")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	dir := desktopSessionDir(projectRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pending := writeTopicSessionWithPrompt(t, dir, "pending-topic.jsonl", topic.ID, "Pending topic", projectRoot, "pending topic prompt", time.Now())
	if err := agent.MarkCleanupPending(pending, "delete"); err != nil {
		t.Fatal(err)
	}
	if got := findTopicSession(dir, topic.ID); got != "" {
		t.Fatalf("topic lookup with only cleanup-pending session = %q, want empty", got)
	}
	if got, _ := app.findTopicSessionForTarget("project", projectRoot, topic.ID); got != "" {
		t.Fatalf("target topic lookup with only cleanup-pending session = %q, want empty", got)
	}

	meta, err := app.OpenProjectTab(projectRoot, topic.ID)
	if err != nil {
		t.Fatalf("open project tab: %v", err)
	}
	tab := waitForTabReady(t, app, meta.ID)
	if got := filepath.Clean(tab.Ctrl.SessionPath()); got == filepath.Clean(pending) {
		t.Fatalf("opened cleanup-pending topic session path %q", got)
	}
	for _, msg := range tab.Ctrl.History() {
		if msg.Content == "pending topic prompt" {
			t.Fatalf("opened cleanup-pending topic history at path %q: %+v", tab.Ctrl.SessionPath(), tab.Ctrl.History())
		}
	}
}

func TestUpdateTopicSessionTitlesUsesTopicIndex(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	topicID := "topic_title_index"
	now := time.Now().UTC()
	valid := writeTopicSessionWithPrompt(t, dir, "valid.jsonl", topicID, "Old", "", "hello", now)
	unpreviewable := filepath.Join(dir, "unpreviewable.jsonl")
	if err := os.WriteFile(unpreviewable, []byte("not-json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := agent.SaveBranchMetaPreserveUpdated(unpreviewable, agent.BranchMeta{
		CreatedAt:  now.Add(-time.Minute),
		UpdatedAt:  now,
		Scope:      "global",
		TopicID:    topicID,
		TopicTitle: "Old",
	}); err != nil {
		t.Fatal(err)
	}

	NewApp().updateTopicSessionTitles(topicID, "Renamed")

	for _, path := range []string{valid, unpreviewable} {
		meta, ok, err := agent.LoadBranchMeta(path)
		if err != nil || !ok {
			t.Fatalf("load meta for %s: ok=%v err=%v", path, ok, err)
		}
		if meta.TopicTitle != "Renamed" {
			t.Fatalf("topic title for %s = %q, want Renamed", path, meta.TopicTitle)
		}
	}
}

func TestEnsureTopicIndexedConcurrentRunsHaveNoLostProjectUpdates(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	const n = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {

		wg.Go(func() {
			<-start
			topicID := fmt.Sprintf("topic_recovered_%02d", i)
			if err := ensureTopicIndexed("project", projectRoot, topicID, fmt.Sprintf("Recovered %02d", i), topicTitleSourceManual); err != nil {
				t.Errorf("ensure topic indexed: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()

	nodes := projectNodesFromTree(NewApp().ListProjectTree())
	if len(nodes) != 1 {
		t.Fatalf("project tree len = %d, want 1: %#v", len(nodes), nodes)
	}
	got := map[string]bool{}
	for _, child := range nodes[0].Children {
		got[child.TopicID] = true
	}
	for i := range n {
		topicID := fmt.Sprintf("topic_recovered_%02d", i)
		if !got[topicID] {
			t.Fatalf("concurrent topic index recovery lost %q; children=%#v", topicID, nodes[0].Children)
		}
		if title := loadTopicTitle(projectRoot, topicID); title == "" {
			t.Fatalf("title index missing %q", topicID)
		}
	}
}

// A freshly created empty session must not hijack the topic from the
// conversation the user actually had: content-bearing sessions outrank
// content-free ones regardless of updatedAt (#7305).
func TestFindTopicSessionPrefersContentOverNewerEmpty(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := robustTempDir(t)
	app := NewApp()
	topic, err := app.CreateTopic("project", projectRoot, "")
	if err != nil {
		t.Fatalf("CreateTopic: %v", err)
	}
	dir := desktopSessionDir(projectRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}

	contentPath := writeTopicSessionWithPrompt(t, dir, "content.jsonl", topic.ID, defaultTopicTitle, projectRoot, "real conversation", time.Now().Add(-time.Hour))

	emptyPath := filepath.Join(dir, "empty.jsonl")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatalf("write empty session: %v", err)
	}
	if err := agent.SaveBranchMetaPreserveUpdated(emptyPath, agent.BranchMeta{
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
		Scope:         "project",
		WorkspaceRoot: projectRoot,
		TopicID:       topic.ID,
		TopicTitle:    defaultTopicTitle,
	}); err != nil {
		t.Fatalf("save empty branch meta: %v", err)
	}

	if got, _ := app.findTopicSessionForTarget("project", projectRoot, topic.ID); got != contentPath {
		t.Fatalf("topic session = %q, want content-bearing %q to outrank newer empty %q", got, contentPath, emptyPath)
	}
	if got, _ := app.findTopicContentSessionForTarget("project", projectRoot, topic.ID); got != contentPath {
		t.Fatalf("content topic session = %q, want %q", got, contentPath)
	}
}

// projectTreeContainsTopic reports whether any node in the sidebar tree, at any
// depth, belongs to topicID.
func projectTreeContainsTopic(nodes []ProjectNode, topicID string) bool {
	for _, node := range nodes {
		if node.TopicID == topicID {
			return true
		}
		if projectTreeContainsTopic(node.Children, topicID) {
			return true
		}
	}
	return false
}

// TestCreateTopicLandsInBothSidebarSources is the task-197 acceptance check for
// "the new session shows up in the left list, and can be reopened": a created
// topic must reach the projects-file index the sidebar renders from AND the
// organization sidecar that mirrors its order, and the rendered tree must carry
// a node for it. A heartbeat topic that misses either source is reachable only
// through its open tab — close the tab and the session is unfindable.
func TestCreateTopicLandsInBothSidebarSources(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()

	for _, tc := range []struct {
		name          string
		scope         string
		workspaceRoot string
	}{
		{name: "global", scope: "global"},
		{name: "project", scope: "project", workspaceRoot: t.TempDir()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta, err := app.CreateTopic(tc.scope, tc.workspaceRoot, "Sidebar landing")
			if err != nil {
				t.Fatalf("CreateTopic(%s): %v", tc.scope, err)
			}
			if !topicIndexedInProjectsFile(tc.workspaceRoot, meta.ID) {
				t.Fatalf("projects-file index for root %q is missing the new topic %q", tc.workspaceRoot, meta.ID)
			}
			organization, ok := loadProjectOrganizationFile()
			if !ok {
				t.Fatal("organization sidecar was not written alongside the projects file")
			}
			if tc.scope == "global" {
				if !containsDesktopString(organization.Global.TopicOrder, meta.ID) {
					t.Fatalf("organization global.topicOrder = %v, want the new topic %q",
						organization.Global.TopicOrder, meta.ID)
				}
			} else {
				found := false
				for _, project := range organization.Projects {
					if sameProjectRoot(project.Root, tc.workspaceRoot) {
						found = containsDesktopString(project.TopicOrder, meta.ID)
					}
				}
				if !found {
					t.Fatalf("organization sidecar has no topicOrder entry for %q in root %q",
						meta.ID, tc.workspaceRoot)
				}
			}
			if !projectTreeContainsTopic(app.ListProjectTree(), meta.ID) {
				t.Fatalf("sidebar tree has no node for topic %q", meta.ID)
			}
		})
	}
}

// tl 1189: a resume click now reaches the backend unconditionally even while a
// turn is running, so the idempotent-reuse contract must hold: reopening a
// session that already has a tab activates that tab in place instead of
// spawning a second surface — the "switch to the existing tab" branch of the
// click contract (the "no tab yet" branch is the plain first open above it).
func TestReopenExistingTopicTabActivatesItInPlace(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := robustTempDir(t)
	app := NewApp()
	app.ctx = context.Background()
	t.Cleanup(func() { app.shutdown(context.Background()) })

	first, err := app.CreateTopic("project", projectRoot, "跳转A")
	if err != nil {
		t.Fatalf("create topic A: %v", err)
	}
	second, err := app.CreateTopic("project", projectRoot, "跳转B")
	if err != nil {
		t.Fatalf("create topic B: %v", err)
	}

	metaA1, err := app.OpenProjectTab(projectRoot, first.ID)
	if err != nil {
		t.Fatalf("open A: %v", err)
	}
	metaB, err := app.OpenProjectTab(projectRoot, second.ID)
	if err != nil {
		t.Fatalf("open B: %v", err)
	}
	if app.activeTabID != metaB.ID {
		t.Fatalf("active tab after opening B = %q, want %q", app.activeTabID, metaB.ID)
	}

	metaA, err := app.OpenProjectTab(projectRoot, first.ID)
	if err != nil {
		t.Fatalf("reopen A: %v", err)
	}
	tabs := app.ListTabs()
	if len(tabs) != 2 {
		t.Fatalf("tabs after reopen = %d, want 2 (reopen reuses the existing surface)", len(tabs))
	}
	if metaA.ID != metaA1.ID {
		t.Fatalf("reopen resolved to a new tab %q, want the existing %q", metaA.ID, metaA1.ID)
	}
	if app.activeTabID != metaA.ID {
		t.Fatalf("active tab after reopen = %q, want the reopened %q", app.activeTabID, metaA.ID)
	}
	activeSeen := 0
	for _, tab := range tabs {
		if tab.Active {
			activeSeen++
			if tab.ID != metaA.ID {
				t.Fatalf("Active flag on tab %q, want reopened tab %q", tab.ID, metaA.ID)
			}
		}
	}
	if activeSeen != 1 {
		t.Fatalf("tabs reporting Active = %d, want exactly 1", activeSeen)
	}
}
