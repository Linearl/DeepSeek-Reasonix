package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/topic"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
)

type runtimeStatusSessionController struct {
	stubSessionAPI
	status control.RuntimeStatus
}

func (c *runtimeStatusSessionController) RuntimeStatus() control.RuntimeStatus {
	return c.status
}

// SessionPath overrides the embedded nil control.SessionAPI: tl1266 的受理链
// 前置实体校验（sessionEntityAdmissionErrForTab → tabSessionDisconnected →
// currentSessionPath）会读 Ctrl.SessionPath()，内嵌接口为 nil 时该调用 panic。
// 空路径 = 「尚未绑定会话路径」，断开判定按存在处理，受理链继续走到本测试
// 真正要钉的 readiness 拒绝。
func (c *runtimeStatusSessionController) SessionPath() string { return "" }

func waitForTabReady(t *testing.T, app *App, tabID string) *WorkspaceTab {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.RLock()
		tab := app.tabs[tabID]
		ready := tab != nil && tab.Ready
		startupErr := ""
		if tab != nil {
			startupErr = tab.StartupErr
		}
		app.mu.RUnlock()
		if tab == nil {
			t.Fatalf("tab %q was not found", tabID)
		}
		if ready {
			if startupErr != "" {
				t.Fatalf("tab %q startup error: %s", tabID, startupErr)
			}
			if tab.Ctrl != nil {
				t.Cleanup(func() { tab.Ctrl.Close() })
			}
			return tab
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("tab %q was not ready before timeout", tabID)
	return nil
}

func waitForTopicDirMarker(t *testing.T, dir, marker string) {
	t.Helper()
	markerPath := filepath.Join(dir, marker)
	deadline := time.Now().Add(5 * time.Second)
	var last error
	for {
		if _, last = os.Stat(markerPath); last == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %s after migration: %v", marker, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// projectNodesFromTree selects the project-kind nodes from a project tree.
// tl1655 includes the Global folder node unconditionally (first-run sidebar
// fix), so position-based access to project entries drifted — every tree
// assertion below filters through this selector instead of assuming
// nodes[0] is the project (tl1789 基线红治理, 同机制全量整改).
func projectNodesFromTree(nodes []ProjectNode) []ProjectNode {
	out := make([]ProjectNode, 0, len(nodes))
	for _, n := range nodes {
		if n.Kind == "project" {
			out = append(out, n)
		}
	}
	return out
}

func waitForCatalogTopic(t *testing.T, app *App, scope, workspaceRoot, topicID string) []ProjectNode {
	t.Helper()
	app.startSessionCatalog()
	t.Cleanup(func() { app.stopSessionCatalog(time.Second) })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		nodes := app.ListProjectTree()
		for _, folder := range nodes {
			if scope == "project" && (!sameProjectRoot(folder.Root, workspaceRoot) || folder.Kind != "project") {
				continue
			}
			if scope != "project" && folder.Kind != "global_folder" {
				continue
			}
			for _, topic := range folder.Children {
				if topic.TopicID == topicID {
					return nodes
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("catalog topic %q did not become visible", topicID)
	return nil
}

func waitForCatalogTreeCondition(t *testing.T, app *App, description string, matches func([]ProjectNode) bool) []ProjectNode {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var nodes []ProjectNode
	for time.Now().Before(deadline) {
		nodes = app.ListProjectTree()
		if matches(nodes) {
			return nodes
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("catalog did not reach %s: %#v", description, nodes)
	return nil
}

func writeTopicSession(t *testing.T, dir, name, topicID, topicTitle, workspaceRoot string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(`{"role":"user","content":"hello"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}
	if err := agent.SaveBranchMeta(path, agent.BranchMeta{
		CreatedAt:     time.Now().Add(-time.Minute),
		UpdatedAt:     time.Now(),
		Scope:         "project",
		WorkspaceRoot: workspaceRoot,
		TopicID:       topicID,
		TopicTitle:    topicTitle,
	}); err != nil {
		t.Fatalf("save branch meta: %v", err)
	}
	return path
}

func writeTopicSessionWithPrompt(t *testing.T, dir, name, topicID, topicTitle, workspaceRoot, prompt string, updatedAt time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(`{"role":"user","content":`+strconv.Quote(prompt)+`}`+"\n"), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}
	scope := "global"
	if strings.TrimSpace(workspaceRoot) != "" {
		scope = "project"
	}
	if err := agent.SaveBranchMetaPreserveUpdated(path, agent.BranchMeta{
		CreatedAt:     updatedAt.Add(-time.Minute),
		UpdatedAt:     updatedAt,
		Scope:         scope,
		WorkspaceRoot: workspaceRoot,
		TopicID:       topicID,
		TopicTitle:    topicTitle,
	}); err != nil {
		t.Fatalf("save branch meta: %v", err)
	}
	return path
}

func writeLegacySession(t *testing.T, dir, name, prompt string, modTime time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(`{"role":"user","content":`+strconv.Quote(prompt)+`}`+"\n"), 0o644); err != nil {
		t.Fatalf("write legacy session: %v", err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes legacy session: %v", err)
	}
	return path
}

func writeLegacyEventSession(t *testing.T, dir, name, prompt, reply string, modTime time.Time) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir legacy sessions: %v", err)
	}
	path := filepath.Join(dir, name)
	body := `{"type":"user.message","id":1,"ts":"t","turn":0,"text":` + strconv.Quote(prompt) + `}` + "\n" +
		`{"type":"model.final","id":2,"ts":"t","turn":0,"content":` + strconv.Quote(reply) + `,"toolCalls":[],"usage":{},"costUsd":0}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write legacy event session: %v", err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes legacy event session: %v", err)
	}
	return path
}

func TestTopicMetadataUpdatesPreserveExistingEntriesWhenTimedReadSlotsFull(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	if err := saveTopicTitles(projectRoot, map[string]string{"old": "Old"}); err != nil {
		t.Fatalf("save old title: %v", err)
	}
	if err := saveTopicTitleSources(projectRoot, map[string]string{"old": topicTitleSourceManual}); err != nil {
		t.Fatalf("save old source: %v", err)
	}
	if err := saveTopicCreatedAts(projectRoot, map[string]int64{"old": 100}); err != nil {
		t.Fatalf("save old created-at: %v", err)
	}

	release := occupyReadFileWithTimeoutSlots(t)
	if err := setTopicTitleWithSource(projectRoot, "new", "New", topicTitleSourceAuto); err != nil {
		t.Fatalf("setTopicTitleWithSource: %v", err)
	}
	if err := setTopicCreatedAt(projectRoot, "new", 200); err != nil {
		t.Fatalf("setTopicCreatedAt: %v", err)
	}
	release()

	titles := loadTopicTitles(projectRoot)
	if got := titles["old"]; got != "Old" {
		t.Fatalf("old title = %q, want Old (all titles: %v)", got, titles)
	}
	if got := titles["new"]; got != "New" {
		t.Fatalf("new title = %q, want New (all titles: %v)", got, titles)
	}
	sources := loadTopicTitleSources(projectRoot)
	if got := sources["old"]; got != topicTitleSourceManual {
		t.Fatalf("old source = %q, want %q (all sources: %v)", got, topicTitleSourceManual, sources)
	}
	if got := sources["new"]; got != topicTitleSourceAuto {
		t.Fatalf("new source = %q, want %q (all sources: %v)", got, topicTitleSourceAuto, sources)
	}
	created := loadTopicCreatedAts(projectRoot)
	if got := created["old"]; got != 100 {
		t.Fatalf("old created-at = %d, want 100 (all created: %v)", got, created)
	}
	if got := created["new"]; got != 200 {
		t.Fatalf("new created-at = %d, want 200 (all created: %v)", got, created)
	}
}

func TestDeleteTopicKeepsSessionHistory(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	topicID := "topic_keep_history"
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := setTopicTitle(projectRoot, topicID, "Keep history"); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	sessionPath := writeTopicSession(t, dir, "keep.jsonl", topicID, "Keep history", projectRoot)

	if err := NewApp().DeleteTopic(topicID); err != nil {
		t.Fatalf("delete topic: %v", err)
	}
	if _, err := os.Stat(sessionPath); err != nil {
		t.Fatalf("delete topic should keep session history: %v", err)
	}
	if got := loadTopicTitle(projectRoot, topicID); got != "" {
		t.Fatalf("topic title should be removed, got %q", got)
	}
}

func TestSetTopicPinnedOrdersProjectTopics(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	// tl1331 G10: 布景走注册收点——树渲染只认注册面（Topics ∪ PinnedTopics），
	// 裸标题（title-only 未注册）不再产生渲染行（那是 G9 泄露形态）。标题表
	// 只负责行标签。
	if err := registerTopic("project", projectRoot, topicRegisterOpts{EnsureProject: true}, "topic_a", "topic_b"); err != nil {
		t.Fatalf("register topics: %v", err)
	}
	if err := setTopicTitle(projectRoot, "topic_a", "Alpha"); err != nil {
		t.Fatalf("set topic a title: %v", err)
	}
	if err := setTopicTitle(projectRoot, "topic_b", "Beta"); err != nil {
		t.Fatalf("set topic b title: %v", err)
	}
	app := NewApp()
	nodes := app.ListProjectTree()
	// tl1655 tree composition includes the Global folder node; select the
	// project node by kind instead of assuming nodes[0] (tl1789: an unguarded
	// nodes[0].Children[0] panicked on the Global node's empty children).
	projectNode := func() ProjectNode {
		for _, n := range nodes {
			if n.Kind == "project" {
				return n
			}
		}
		t.Fatalf("project tree = %#v, want one project node", nodes)
		return ProjectNode{}
	}
	if got := []string{projectNode().Children[0].TopicID, projectNode().Children[1].TopicID}; got[0] != "topic_a" || got[1] != "topic_b" {
		t.Fatalf("initial topic order = %v, want [topic_a topic_b]", got)
	}

	if err := app.SetTopicPinned("topic_b", true); err != nil {
		t.Fatalf("pin topic: %v", err)
	}
	nodes = app.ListProjectTree()
	if got := []string{projectNode().Children[0].TopicID, projectNode().Children[1].TopicID}; got[0] != "topic_b" || got[1] != "topic_a" {
		t.Fatalf("pinned topic order = %v, want [topic_b topic_a]", got)
	}
	if !projectNode().Children[0].Pinned {
		t.Fatalf("pinned topic should expose pinned=true")
	}

	if err := app.SetTopicPinned("topic_b", false); err != nil {
		t.Fatalf("unpin topic: %v", err)
	}
	nodes = app.ListProjectTree()
	if projectNode().Children[0].Pinned || projectNode().Children[1].Pinned {
		t.Fatalf("unpin should clear pinned flags: %#v", projectNode().Children)
	}
}

func TestSetProjectPinnedOrdersProjectFolders(t *testing.T) {
	isolateDesktopUserDirs(t)

	first := t.TempDir()
	second := t.TempDir()
	third := t.TempDir()
	if err := addProject(first, "First"); err != nil {
		t.Fatalf("add first project: %v", err)
	}
	if err := addProject(second, "Second"); err != nil {
		t.Fatalf("add second project: %v", err)
	}
	if err := addProject(third, "Third"); err != nil {
		t.Fatalf("add third project: %v", err)
	}

	app := NewApp()
	if err := app.ReorderProjects([]string{third, first, second}); err != nil {
		t.Fatalf("ReorderProjects: %v", err)
	}
	if err := app.SetProjectPinned(second, true); err != nil {
		t.Fatalf("pin project: %v", err)
	}
	nodes := projectNodesFromTree(app.ListProjectTree())
	if got := []string{nodes[0].Root, nodes[1].Root, nodes[2].Root}; got[0] != second || got[1] != third || got[2] != first {
		t.Fatalf("pinned project order = %v, want %v", got, []string{second, third, first})
	}
	if !nodes[0].Pinned {
		t.Fatalf("pinned project should expose pinned=true")
	}

	if err := app.SetProjectPinned(second, false); err != nil {
		t.Fatalf("unpin project: %v", err)
	}
	nodes = projectNodesFromTree(app.ListProjectTree())
	if got := []string{nodes[0].Root, nodes[1].Root, nodes[2].Root}; got[0] != third || got[1] != first || got[2] != second {
		t.Fatalf("unpinned project order = %v, want %v", got, []string{third, first, second})
	}
	if nodes[0].Pinned || nodes[1].Pinned || nodes[2].Pinned {
		t.Fatalf("unpin should clear pinned flags: %#v", nodes)
	}
}

func TestDeleteTopicClearsPinnedTopic(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := setTopicTitle(projectRoot, "topic_pinned_delete", "Pinned"); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	app := NewApp()
	if err := app.SetTopicPinned("topic_pinned_delete", true); err != nil {
		t.Fatalf("pin topic: %v", err)
	}
	if err := app.DeleteTopic("topic_pinned_delete"); err != nil {
		t.Fatalf("delete topic: %v", err)
	}
	projects := loadProjectsFile().Projects
	if len(projects) != 1 {
		t.Fatalf("projects len = %d, want 1", len(projects))
	}
	if got := projects[0].PinnedTopics; len(got) != 0 {
		t.Fatalf("pinned topics after delete = %v, want empty", got)
	}
}

func assertTopicFullyDeleted(t *testing.T, projectRoot, topicID string) {
	t.Helper()
	if got := loadTopicTitle(projectRoot, topicID); got != "" {
		t.Fatalf("topic title = %q, want deleted", got)
	}
	if got := loadTopicTitleSources(projectRoot); got[topicID] != "" {
		t.Fatalf("title source = %q, want deleted (all sources: %v)", got[topicID], got)
	}
	if got := loadTopicCreatedAts(projectRoot); got[topicID] != 0 {
		t.Fatalf("created-at = %d, want deleted (all created: %v)", got[topicID], got)
	}
	if got := loadTopicAutoTitleMeta(projectRoot); got != nil {
		if meta, ok := got[topicID]; ok {
			t.Fatalf("auto-title meta = %+v, want deleted (all auto-title meta: %v)", meta, got)
		}
	}
	f := loadProjectsFile()
	i := projectIndexByRoot(f.Projects, projectRoot)
	if i < 0 {
		t.Fatalf("projects = %#v, want entry for %q", f.Projects, projectRoot)
	}
	if containsDesktopString(f.Projects[i].Topics, topicID) {
		t.Fatalf("project topics = %#v, %q should be removed", f.Projects[i].Topics, topicID)
	}
	if !containsDesktopString(f.DeletedTopics, topicID) {
		t.Fatalf("deletedTopics = %#v, want tombstone for %q", f.DeletedTopics, topicID)
	}
}

func TestDeleteTopicRetryAfterPartialFailureCompletesCleanup(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	seedLegacyTopicBridge(t, projectRoot)
	topicID := "topic_partial_delete"
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := setTopicTitle(projectRoot, topicID, "Doomed"); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	if err := setTopicCreatedAt(projectRoot, topicID, 4242); err != nil {
		t.Fatalf("set created-at: %v", err)
	}
	if err := prependTopicInProjectsFile(projectRoot, topicID, false); err != nil {
		t.Fatalf("index topic: %v", err)
	}

	// Block the legacy source mirror while the title locator is still intact.
	sourcesPath := topicTitleSourcesPath(projectRoot)
	backupPath := sourcesPath + ".bak"
	if err := os.Rename(sourcesPath, backupPath); err != nil {
		t.Fatalf("stash title sources: %v", err)
	}
	if err := os.Mkdir(sourcesPath, 0o755); err != nil {
		t.Fatalf("block title sources: %v", err)
	}

	app := NewApp()
	if err := app.DeleteTopic(topicID); err == nil {
		t.Fatalf("delete with failing title-sources load should report an error")
	}
	if got := loadTopicTitle(projectRoot, topicID); got != "Doomed" {
		t.Fatalf("failed attempt must keep the title as the root locator, got %q", got)
	}

	// Heal the fault and retry: the retry must finish the remaining cleanup
	// instead of treating a partially-deleted topic as an already-finished
	// deletion.
	if err := os.Remove(sourcesPath); err != nil {
		t.Fatalf("unblock title sources: %v", err)
	}
	if err := os.Rename(backupPath, sourcesPath); err != nil {
		t.Fatalf("restore title sources: %v", err)
	}
	if err := app.DeleteTopic(topicID); err != nil {
		t.Fatalf("retry delete: %v", err)
	}
	assertTopicFullyDeleted(t, projectRoot, topicID)
}

func TestDeleteTopicWithoutTitleEntryStillRemovesIndexAndTombstones(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	topicID := "topic_leftover_delete"
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := setTopicTitle(projectRoot, topicID, "Doomed"); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	if err := setTopicCreatedAt(projectRoot, topicID, 4242); err != nil {
		t.Fatalf("set created-at: %v", err)
	}
	if err := prependTopicInProjectsFile(projectRoot, topicID, false); err != nil {
		t.Fatalf("index topic: %v", err)
	}
	// Strip just the title entry to mimic an interrupted earlier deletion:
	// sources, created-at, and the sidebar index survived it.
	titles, err := loadTopicTitlesForUpdate(projectRoot)
	if err != nil {
		t.Fatalf("load titles: %v", err)
	}
	delete(titles, topicID)
	if err := saveTopicTitles(projectRoot, titles); err != nil {
		t.Fatalf("save titles: %v", err)
	}

	if err := NewApp().DeleteTopic(topicID); err != nil {
		t.Fatalf("delete topic: %v", err)
	}
	assertTopicFullyDeleted(t, projectRoot, topicID)
}

func TestDeleteTopicTitleOnlyRetryAfterSourceFailureCompletesCleanup(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	seedLegacyTopicBridge(t, projectRoot)
	topicID := "topic_title_only_delete"
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	// Without a sidebar index, the title is the retry's only locator.
	if err := setTopicTitle(projectRoot, topicID, "Doomed"); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	if err := setTopicCreatedAt(projectRoot, topicID, 4242); err != nil {
		t.Fatalf("set created-at: %v", err)
	}

	sourcesPath := topicTitleSourcesPath(projectRoot)
	backupPath := sourcesPath + ".bak"
	if err := os.Rename(sourcesPath, backupPath); err != nil {
		t.Fatalf("stash title sources: %v", err)
	}
	if err := os.Mkdir(sourcesPath, 0o755); err != nil {
		t.Fatalf("block title sources: %v", err)
	}

	app := NewApp()
	if err := app.DeleteTopic(topicID); err == nil {
		t.Fatalf("delete with failing title-sources load should report an error")
	}
	if got := loadTopicTitle(projectRoot, topicID); got != "Doomed" {
		t.Fatalf("failed attempt must keep the title as the root locator, got %q", got)
	}

	if err := os.Remove(sourcesPath); err != nil {
		t.Fatalf("unblock title sources: %v", err)
	}
	if err := os.Rename(backupPath, sourcesPath); err != nil {
		t.Fatalf("restore title sources: %v", err)
	}
	if err := app.DeleteTopic(topicID); err != nil {
		t.Fatalf("retry delete: %v", err)
	}
	assertTopicFullyDeleted(t, projectRoot, topicID)
}

func TestDeleteTopicTitleOnlyRetryAfterSecondaryMetadataFailureCompletesCleanup(t *testing.T) {
	tests := []struct {
		name string
		path func(string) string
	}{
		{name: "created-at", path: topic.CreatedAtsPath},
		{name: "auto-title-meta", path: topic.AutoTitleMetaPath},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateDesktopUserDirs(t)

			projectRoot := t.TempDir()
			seedLegacyTopicBridge(t, projectRoot)
			topicID := "topic_title_only_" + strings.ReplaceAll(tt.name, "-", "_")
			if err := addProject(projectRoot, ""); err != nil {
				t.Fatalf("add project: %v", err)
			}
			if err := setTopicTitle(projectRoot, topicID, "Doomed"); err != nil {
				t.Fatalf("set topic title: %v", err)
			}
			if err := setTopicCreatedAt(projectRoot, topicID, 4242); err != nil {
				t.Fatalf("set created-at: %v", err)
			}
			if err := recordTopicAutoTitleMeta(projectRoot, topicID, autoTopicTitleProposal{
				Stage: 1, UserTurns: 1, BasisHash: "review-basis",
			}); err != nil {
				t.Fatalf("record auto-title meta: %v", err)
			}

			blockedPath := tt.path(projectRoot)
			backupPath := blockedPath + ".bak"
			if err := os.Rename(blockedPath, backupPath); err != nil {
				t.Fatalf("stash %s: %v", tt.name, err)
			}
			if err := os.Mkdir(blockedPath, 0o755); err != nil {
				t.Fatalf("block %s: %v", tt.name, err)
			}

			app := NewApp()
			if err := app.DeleteTopic(topicID); err == nil {
				t.Fatalf("delete with failing %s cleanup should report an error", tt.name)
			}
			if got := loadTopicTitle(projectRoot, topicID); got != "Doomed" {
				t.Fatalf("failed attempt must keep the title as the root locator, got %q", got)
			}

			if err := os.Remove(blockedPath); err != nil {
				t.Fatalf("unblock %s: %v", tt.name, err)
			}
			if err := os.Rename(backupPath, blockedPath); err != nil {
				t.Fatalf("restore %s: %v", tt.name, err)
			}
			if err := app.DeleteTopic(topicID); err != nil {
				t.Fatalf("retry delete after %s failure: %v", tt.name, err)
			}
			assertTopicFullyDeleted(t, projectRoot, topicID)
		})
	}
}

func TestDeleteTopicIgnoresUnrelatedProjectMetadataDamage(t *testing.T) {
	isolateDesktopUserDirs(t)

	// The broken project is added first so the cleanup sweep meets it before
	// reaching the target root.
	brokenRoot := t.TempDir()
	targetRoot := t.TempDir()
	seedLegacyTopicBridge(t, brokenRoot)
	topicID := "topic_target_delete"
	if err := addProject(brokenRoot, ""); err != nil {
		t.Fatalf("add broken project: %v", err)
	}
	if err := addProject(targetRoot, ""); err != nil {
		t.Fatalf("add target project: %v", err)
	}
	if err := setTopicTitle(brokenRoot, "topic_unrelated", "Unrelated"); err != nil {
		t.Fatalf("set unrelated topic title: %v", err)
	}
	if err := setTopicTitle(targetRoot, topicID, "Doomed"); err != nil {
		t.Fatalf("set topic title: %v", err)
	}
	if err := setTopicCreatedAt(targetRoot, topicID, 4242); err != nil {
		t.Fatalf("set created-at: %v", err)
	}
	if err := prependTopicInProjectsFile(targetRoot, topicID, false); err != nil {
		t.Fatalf("index topic: %v", err)
	}

	// Unrelated unreadable legacy metadata must not abort target deletion.
	for _, path := range []string{topicTitlesPath(brokenRoot), topicTitleSourcesPath(brokenRoot)} {
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove %s: %v", path, err)
		}
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatalf("block %s: %v", path, err)
		}
	}

	if err := NewApp().DeleteTopic(topicID); err != nil {
		t.Fatalf("delete topic with unrelated broken project: %v", err)
	}
	assertTopicFullyDeleted(t, targetRoot, topicID)

	f := loadProjectsFile()
	if i := projectIndexByRoot(f.Projects, brokenRoot); i < 0 {
		t.Fatalf("projects = %#v, want entry for broken root", f.Projects)
	}
	if containsDesktopString(f.DeletedTopics, "topic_unrelated") {
		t.Fatalf("deletedTopics = %#v, unrelated topic must not be tombstoned", f.DeletedTopics)
	}
}

func TestRenameProjectUpdatesSidebarTitle(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := NewApp().RenameProject(projectRoot, "Client API"); err != nil {
		t.Fatalf("rename project: %v", err)
	}

	nodes := projectNodesFromTree(NewApp().ListProjectTree())
	if len(nodes) != 1 {
		t.Fatalf("project tree len = %d, want 1", len(nodes))
	}
	if got := nodes[0].Label; got != "Client API" {
		t.Fatalf("project label = %q, want Client API", got)
	}

	if err := NewApp().RenameProject(projectRoot, ""); err != nil {
		t.Fatalf("clear project title: %v", err)
	}
	nodes = projectNodesFromTree(NewApp().ListProjectTree())
	if got, want := nodes[0].Label, filepath.Base(projectRoot); got != want {
		t.Fatalf("cleared project label = %q, want %q", got, want)
	}
}

func TestListWorkspacesUsesProjectRegistryTitles(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	if err := addProject(projectRoot, "Client API"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	workspaces := NewApp().ListWorkspaces()
	if len(workspaces) != 1 {
		t.Fatalf("workspaces len = %d, want 1: %+v", len(workspaces), workspaces)
	}
	if got := workspaces[0].Path; got != projectRoot {
		t.Fatalf("workspace path = %q, want %q", got, projectRoot)
	}
	if got := workspaces[0].Name; got != "Client API" {
		t.Fatalf("workspace name = %q, want Client API", got)
	}
}

func TestListWorkspacesMigratesLegacyWorkspaceList(t *testing.T) {
	isolateDesktopUserDirs(t)

	legacyRoot := t.TempDir()
	rememberWorkspace(legacyRoot)

	workspaces := NewApp().ListWorkspaces()
	if len(workspaces) != 1 {
		t.Fatalf("workspaces len = %d, want 1: %+v", len(workspaces), workspaces)
	}
	if got := workspaces[0].Path; got != legacyRoot {
		t.Fatalf("workspace path = %q, want %q", got, legacyRoot)
	}
	projects := loadProjectsFile().Projects
	if len(projects) != 1 || projects[0].Root != legacyRoot {
		t.Fatalf("legacy workspace was not migrated into projects: %+v", projects)
	}
}

func TestProjectTreeRepairsIndexedGlobalTopicsAfterMigrationMarker(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	if err := addProject(t.TempDir(), "Existing project"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	sessionPath := writeLegacySession(t, dir, "desktop-legacy.jsonl", "who are you", time.Now().Add(-time.Hour))
	topicID := "legacy_desktop-legacy_1234"
	if err := agent.SaveBranchMetaPreserveUpdated(sessionPath, agent.BranchMeta{
		ID:         agent.BranchID(sessionPath),
		CreatedAt:  time.Now().Add(-2 * time.Hour),
		UpdatedAt:  time.Now().Add(-time.Hour),
		Scope:      "global",
		TopicID:    topicID,
		TopicTitle: "你是谁",
		Turns:      1,
		Preview:    "who are you",
	}); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	markTopicMigrationDone(dir)

	repaired := migrateLegacySessionsIntoGlobalTopics(dir)
	if len(repaired) != 1 || repaired[0] != topicID {
		t.Fatalf("repaired topics = %#v, want %q", repaired, topicID)
	}

	nodes := NewApp().ListProjectTree()
	var global *ProjectNode
	for i := range nodes {
		if nodes[i].Kind == "global_folder" {
			global = &nodes[i]
			break
		}
	}
	if global == nil {
		t.Fatalf("project tree = %#v, want repaired Global folder", nodes)
	}
	if len(global.Children) != 1 || global.Children[0].TopicID != topicID || global.Children[0].Label != "你是谁" {
		t.Fatalf("global children = %#v, want repaired topic %q with preserved title", global.Children, topicID)
	}
	f := loadProjectsFile()
	if !containsDesktopString(f.GlobalTopics, topicID) {
		t.Fatalf("globalTopics = %#v, want %q", f.GlobalTopics, topicID)
	}
	if got := loadTopicTitle("", topicID); got != "你是谁" {
		t.Fatalf("global topic title = %q, want 你是谁", got)
	}
}

func TestDeletedRepairedGlobalTopicIsNotAutoRestored(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	if err := addProject(t.TempDir(), "Existing project"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	sessionPath := writeLegacySession(t, dir, "desktop-delete.jsonl", "delete repaired topic", time.Now().Add(-time.Hour))
	topicID := "legacy_desktop-delete_1234"
	if err := agent.SaveBranchMetaPreserveUpdated(sessionPath, agent.BranchMeta{
		ID:         agent.BranchID(sessionPath),
		CreatedAt:  time.Now().Add(-2 * time.Hour),
		UpdatedAt:  time.Now().Add(-time.Hour),
		Scope:      "global",
		TopicID:    topicID,
		TopicTitle: "临时 Global",
		Turns:      1,
		Preview:    "delete repaired topic",
	}); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	markTopicMigrationDone(dir)
	if repaired := migrateLegacySessionsIntoGlobalTopics(dir); len(repaired) != 1 || repaired[0] != topicID {
		t.Fatalf("initial repaired topics = %#v, want %q", repaired, topicID)
	}
	if err := NewApp().DeleteTopic(topicID); err != nil {
		t.Fatalf("delete repaired topic: %v", err)
	}

	time.Sleep(10 * time.Millisecond)
	later := time.Now()
	if err := os.Chtimes(sessionPath, later, later); err != nil {
		t.Fatalf("touch session after delete: %v", err)
	}
	if repaired := migrateLegacySessionsIntoGlobalTopics(dir); len(repaired) != 0 {
		t.Fatalf("deleted repaired topic was restored: %#v", repaired)
	}
	f := loadProjectsFile()
	if containsDesktopString(f.GlobalTopics, topicID) {
		t.Fatalf("globalTopics = %#v, deleted topic %q should stay removed", f.GlobalTopics, topicID)
	}
	if got := loadTopicTitle("", topicID); got != "" {
		t.Fatalf("global topic title = %q, want deleted", got)
	}
	if !containsDesktopString(f.DeletedTopics, topicID) {
		t.Fatalf("deletedTopics = %#v, want tombstone for %q", f.DeletedTopics, topicID)
	}
}

func TestRepairRescanKeepsIndexedTopicsUntouched(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	if err := addProject(t.TempDir(), "Existing project"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	writeIndexedSession := func(name, topicID, title string, at time.Time) string {
		p := writeLegacySession(t, dir, name, "prompt "+title, at)
		if err := agent.SaveBranchMetaPreserveUpdated(p, agent.BranchMeta{
			ID:         agent.BranchID(p),
			CreatedAt:  at.Add(-time.Hour),
			UpdatedAt:  at,
			Scope:      "global",
			TopicID:    topicID,
			TopicTitle: title,
			Turns:      1,
			Preview:    "prompt " + title,
		}); err != nil {
			t.Fatalf("save meta %s: %v", name, err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
		return p
	}
	now := time.Now()
	olderPath := writeIndexedSession("older.jsonl", "legacy_older_000000000001", "旧话题", now.Add(-3*time.Hour))
	writeIndexedSession("newer.jsonl", "legacy_newer_000000000002", "新话题", now.Add(-time.Hour))
	markTopicMigrationDone(dir)

	// First pass repairs both missing topics.
	if repaired := migrateLegacySessionsIntoGlobalTopics(dir); len(repaired) != 2 {
		t.Fatalf("initial repaired topics = %#v, want 2 entries", repaired)
	}
	before := loadProjectsFile()
	projPath := filepath.Join(desktopConfigDir(), desktopProjectsFile)
	statBefore, err := os.Stat(projPath)
	if err != nil {
		t.Fatalf("stat projects file: %v", err)
	}

	// Ordinary session activity invalidates the repair marker; the rescan must
	// not reorder the indexed topics, rewrite the projects file, or report the
	// already-visible topics as repaired (the callers bind blank Global tabs
	// to repaired[0]).
	time.Sleep(10 * time.Millisecond)
	later := time.Now()
	if err := os.Chtimes(olderPath, later, later); err != nil {
		t.Fatalf("touch session: %v", err)
	}
	if repaired := migrateLegacySessionsIntoGlobalTopics(dir); len(repaired) != 0 {
		t.Fatalf("steady-state rescan reported repairs: %#v", repaired)
	}
	after := loadProjectsFile()
	if !slices.Equal(before.GlobalTopics, after.GlobalTopics) {
		t.Fatalf("rescan reordered globalTopics: before=%v after=%v", before.GlobalTopics, after.GlobalTopics)
	}
	statAfter, err := os.Stat(projPath)
	if err != nil {
		t.Fatalf("stat projects file: %v", err)
	}
	if !statAfter.ModTime().Equal(statBefore.ModTime()) {
		t.Fatalf("steady-state rescan rewrote the projects file")
	}
}

func TestBatchPrependRespectsTombstoneWrittenAfterScanSnapshot(t *testing.T) {
	isolateDesktopUserDirs(t)

	topicID := "legacy_race_000000000001"
	// Simulate a DeleteTopic landing between a repair scan's DeletedTopics
	// snapshot and its batch write: the tombstone exists by the time the
	// prepend runs, so the batch must drop the topic instead of resurrecting it.
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.DeletedTopics = prependUniqueString(f.DeletedTopics, topicID)
		return true, nil
	}); err != nil {
		t.Fatalf("seed tombstone: %v", err)
	}
	if err := prependTopicsInProjectsFile("", []string{topicID, "legacy_live_000000000002"}, false); err != nil {
		t.Fatalf("batch prepend: %v", err)
	}
	f := loadProjectsFile()
	if containsDesktopString(f.GlobalTopics, topicID) {
		t.Fatalf("globalTopics = %#v, tombstoned topic %q must not be batch-prepended", f.GlobalTopics, topicID)
	}
	if !containsDesktopString(f.GlobalTopics, "legacy_live_000000000002") {
		t.Fatalf("globalTopics = %#v, live topic should still be prepended", f.GlobalTopics)
	}
	if !containsDesktopString(f.DeletedTopics, topicID) {
		t.Fatalf("deletedTopics = %#v, tombstone should survive a batch prepend", f.DeletedTopics)
	}

	// Intentional single-topic writes (create/restore/tab indexing) clear the
	// tombstone and bring the topic back in the same projects-file transaction.
	if err := prependTopicInProjectsFile("", topicID, false); err != nil {
		t.Fatalf("single prepend: %v", err)
	}
	f = loadProjectsFile()
	if !containsDesktopString(f.GlobalTopics, topicID) {
		t.Fatalf("globalTopics = %#v, single prepend should restore %q", f.GlobalTopics, topicID)
	}
	if containsDesktopString(f.DeletedTopics, topicID) {
		t.Fatalf("deletedTopics = %#v, single prepend should clear the tombstone", f.DeletedTopics)
	}
}

func TestTombstonedTitleOnlyTopicStaysHiddenInProjectTree(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	if err := addProject(t.TempDir(), "Existing project"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	// Control (tl1331 G10 语义反转): a title-only topic that is NOT in the
	// registered list must NOT render anymore — the title table lost its
	// shadow-SSOT role, so a Global rendering requires registration. A
	// registered topic keeps rendering; its title still comes from the title
	// table.
	controlID := "topic_control_visible"
	if err := setTopicTitle("", controlID, "正常话题"); err != nil {
		t.Fatalf("set control title: %v", err)
	}
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.GlobalTopics = prependUniqueString(f.GlobalTopics, controlID)
		return true, nil
	}); err != nil {
		t.Fatalf("register control topic: %v", err)
	}
	// Title-only and NOT registered: pre-tl1331 the title map expanded the
	// feed and leaked it into Global; now it must stay hidden.
	titleOnlyID := "topic_title_only_unregistered"
	if err := setTopicTitle("", titleOnlyID, "仅标题未注册"); err != nil {
		t.Fatalf("set title-only title: %v", err)
	}
	// Race product: DeleteTopic landed, but a stale whole-map save wrote the
	// topic's title back — tombstoned, absent from GlobalTopics, title present.
	tombstonedID := "legacy_raced_000000000009"
	if err := setTopicTitle("", tombstonedID, "被删除的话题"); err != nil {
		t.Fatalf("set stale title: %v", err)
	}
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.DeletedTopics = prependUniqueString(f.DeletedTopics, tombstonedID)
		return true, nil
	}); err != nil {
		t.Fatalf("seed tombstone: %v", err)
	}

	nodes := NewApp().ListProjectTree()
	var global *ProjectNode
	for i := range nodes {
		if nodes[i].Kind == "global_folder" {
			global = &nodes[i]
			break
		}
	}
	if global == nil {
		t.Fatalf("project tree = %#v, want Global folder", nodes)
	}
	seen := map[string]bool{}
	for _, c := range global.Children {
		seen[c.TopicID] = true
	}
	if seen[tombstonedID] {
		t.Fatalf("global children = %#v, tombstoned title-only topic %q must stay hidden", global.Children, tombstonedID)
	}
	if seen[titleOnlyID] {
		t.Fatalf("global children = %#v, unregistered title-only topic %q must stay hidden (G10: title table no longer expands the feed)", global.Children, titleOnlyID)
	}
	if !seen[controlID] {
		t.Fatalf("global children = %#v, registered topic %q should still render", global.Children, controlID)
	}
}

func TestRepairPassPrunesStaleTitleOfDeletedTopic(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	if err := addProject(t.TempDir(), "Existing project"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	// Stale race product on disk: tombstoned topic whose title lingers in the
	// global title map. The next repair pass that saves the whole map must
	// prune it instead of persisting it again.
	tombstonedID := "legacy_raced_000000000010"
	if err := setTopicTitle("", tombstonedID, "被删除的话题"); err != nil {
		t.Fatalf("set stale title: %v", err)
	}
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.DeletedTopics = prependUniqueString(f.DeletedTopics, tombstonedID)
		return true, nil
	}); err != nil {
		t.Fatalf("seed tombstone: %v", err)
	}

	sessionPath := writeLegacySession(t, dir, "desktop-prune.jsonl", "needs repair", time.Now().Add(-time.Hour))
	repairID := "legacy_desktop-prune_1234"
	if err := agent.SaveBranchMetaPreserveUpdated(sessionPath, agent.BranchMeta{
		ID:         agent.BranchID(sessionPath),
		CreatedAt:  time.Now().Add(-2 * time.Hour),
		UpdatedAt:  time.Now().Add(-time.Hour),
		Scope:      "global",
		TopicID:    repairID,
		TopicTitle: "待修复话题",
		Turns:      1,
		Preview:    "needs repair",
	}); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	markTopicMigrationDone(dir)

	if repaired := migrateLegacySessionsIntoGlobalTopics(dir); len(repaired) != 1 || repaired[0] != repairID {
		t.Fatalf("repaired topics = %#v, want %q", repaired, repairID)
	}
	if got := loadTopicTitle("", tombstonedID); got != "" {
		t.Fatalf("stale title = %q, repair save should prune the tombstoned entry", got)
	}
	if got := loadTopicTitle("", repairID); got != "待修复话题" {
		t.Fatalf("repaired title = %q, want 待修复话题", got)
	}
	f := loadProjectsFile()
	if containsDesktopString(f.GlobalTopics, tombstonedID) {
		t.Fatalf("globalTopics = %#v, tombstoned topic must stay out", f.GlobalTopics)
	}
	if !containsDesktopString(f.GlobalTopics, repairID) {
		t.Fatalf("globalTopics = %#v, want repaired topic %q", f.GlobalTopics, repairID)
	}
}

func TestTopicMigrationDefersEmptyLegacySession(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	// An empty legacy session (no user turns) is not migratable yet but could gain
	// content later, so the pass must NOT mark the dir done — otherwise the gate
	// would hide it forever.
	if err := os.WriteFile(filepath.Join(dir, "empty.jsonl"), nil, 0o644); err != nil {
		t.Fatalf("write empty session: %v", err)
	}

	NewApp().ListProjectTree()
	if _, err := os.Stat(filepath.Join(dir, topic.MigrationMarker)); err == nil {
		t.Fatal("an empty legacy session must defer marking, but the dir was marked done")
	}
}
