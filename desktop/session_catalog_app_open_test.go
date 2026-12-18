package main

// session_catalog_app_open_test.go — 打开路径/续读 retarget/全局文件夹测试（tl2011 D 批纯移动拆分，源 session_catalog_app_test.go）。
// ContinuePathForOpen、分页投影、retarget 控制器桩、OpenTopicTab、TL1655 全局文件夹两件。
// 逐字节搬运零变更；install/reconcile 两个 helper 留原文件同包共用。

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/history"
	"reasonix/internal/provider"
	"reasonix/internal/sessioncatalog"
)

func TestContinuePathForOpenFollowsCoveringLeafFromParent(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir(globalWorkspaceRoot())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	q := provider.Message{Role: provider.RoleUser, Content: "question"}
	a := provider.Message{Role: provider.RoleAssistant, Content: "answer"}
	next := provider.Message{Role: provider.RoleUser, Content: "next"}
	done := provider.Message{Role: provider.RoleAssistant, Content: "done"}
	save := func(path, topic string, messages ...provider.Message) {
		t.Helper()
		session := agent.NewSession("sys")
		for _, message := range messages {
			session.Add(message)
		}
		if err := session.Save(path); err != nil {
			t.Fatal(err)
		}
		if err := agent.SaveBranchMetaPreserveUpdated(path, agent.BranchMeta{
			ID: agent.BranchID(path), Scope: "global", TopicID: topic, TopicTitle: "Upgraded",
		}); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(dir, "root.jsonl")
	leaf := filepath.Join(dir, "leaf.jsonl")
	save(root, "conversation", q, a)
	save(leaf, "legacy-leaf-topic", q, a, next, done)
	if err := agent.SaveBranchMetaPreserveUpdated(leaf, agent.BranchMeta{
		ID: "leaf", Scope: "global", TopicID: "legacy-leaf-topic",
		Recovered: true, ParentID: "root", RecoveryDepth: 1,
	}); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	installSessionCatalogForTest(t, app, dir, "global", "")
	if got := app.continuePathForOpen(root); got != leaf {
		t.Fatalf("continue parent = %q, want covering leaf %q", got, leaf)
	}
	if got := app.continuePathForOpen(leaf); got != "" {
		t.Fatalf("continue leaf = %q, want keep", got)
	}
}

func TestListProjectTopicsUsesAvailableProjectionBeforeEveryGlobalDirectoryIsScanned(t *testing.T) {
	isolateDesktopUserDirs(t)
	legacy := config.SessionDir()
	global := desktopSessionDir(globalWorkspaceRoot())
	for _, dir := range []string{legacy, global} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.GlobalTopics = []string{"topic-keep"}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveTopicTitles("", map[string]string{"topic-keep": "Previous chat"}); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	catalog, err := sessioncatalog.Open(context.Background(), sessioncatalog.Options{InMemory: true, DisableRepair: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app.sessionCatalog.CompareAndSwap(catalog, nil)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = catalog.Close(ctx)
	})
	app.sessionCatalog.Store(catalog)
	if err := catalog.ReconcileDirectory(context.Background(), sessioncatalog.DirectoryTarget{Path: legacy, Scope: "global"}); err != nil {
		t.Fatal(err)
	}

	page, err := app.ListProjectTopics(ProjectTopicPageRequest{Scope: "global", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].TopicID != "topic-keep" || page.Items[0].Label != "Previous chat" {
		t.Fatalf("topics after only one global dir scanned = %#v, want merged metadata", page.Items)
	}
	if page.Complete || page.ReadyDirectories != 1 || page.PendingDirectories != 1 {
		t.Fatalf("partial directory completeness = %+v", page)
	}
}

func TestListProjectTopicsPaginatesMetadataWhileCatalogIsPartiallyAvailable(t *testing.T) {
	isolateDesktopUserDirs(t)
	legacy := config.SessionDir()
	global := desktopSessionDir(globalWorkspaceRoot())
	for _, dir := range []string{legacy, global} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		f.GlobalTopics = []string{"topic-a", "topic-b", "topic-c"}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveTopicTitles("", map[string]string{
		"topic-a": "A", "topic-b": "B", "topic-c": "C",
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveTopicCreatedAts("", map[string]int64{
		"topic-a": 100, "topic-b": 200, "topic-c": 300,
	}); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	catalog, err := sessioncatalog.Open(context.Background(), sessioncatalog.Options{InMemory: true, DisableRepair: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app.sessionCatalog.CompareAndSwap(catalog, nil)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = catalog.Close(ctx)
	})
	app.sessionCatalog.Store(catalog)
	if err := catalog.ReconcileDirectory(context.Background(), sessioncatalog.DirectoryTarget{Path: legacy, Scope: "global"}); err != nil {
		t.Fatal(err)
	}

	first, err := app.ListProjectTopics(ProjectTopicPageRequest{Scope: "global", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || first.Items[0].TopicID != "topic-c" || first.Items[1].TopicID != "topic-b" {
		t.Fatalf("first page topics = %#v", first.Items)
	}
	if first.NextCursor == "" {
		t.Fatal("first page omitted metadata continuation cursor")
	}
	second, err := app.ListProjectTopics(ProjectTopicPageRequest{Scope: "global", Limit: 2, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 1 || second.Items[0].TopicID != "topic-a" {
		t.Fatalf("second page topics = %#v", second.Items)
	}
	if second.NextCursor != "" {
		t.Fatalf("second page next cursor = %q, want empty", second.NextCursor)
	}
}

func TestAuthoritativeBotStylePersistIndexesSessionImmediately(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := t.TempDir()
	if err := addProject(root, "Bot project"); err != nil {
		t.Fatal(err)
	}
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	catalog, err := sessioncatalog.Open(context.Background(), sessioncatalog.Options{InMemory: true, DisableRepair: true})
	if err != nil {
		t.Fatal(err)
	}
	app.sessionCatalog.Store(catalog)
	history.RegisterSessionPersistObserver(desktopSessionCatalogPersistObserverKey, desktopSessionCatalogPersistObserver{app: app})
	t.Cleanup(func() {
		history.RegisterSessionPersistObserver(desktopSessionCatalogPersistObserverKey, nil)
		app.sessionCatalog.CompareAndSwap(catalog, nil)
		_ = catalog.Close(context.Background())
	})

	path := filepath.Join(dir, "bot-session.jsonl")
	if err := agent.SaveBranchMetaPreserveUpdated(path, agent.BranchMeta{
		ID: agent.BranchID(path), Scope: "project", WorkspaceRoot: root,
		TopicID: "bot-topic", TopicTitle: "Bot conversation",
	}); err != nil {
		t.Fatal(err)
	}
	session := agent.NewSession("system")
	session.SetPersistObserver(history.PersistObserver())
	session.Add(provider.Message{Role: provider.RoleUser, Content: "hello from bot"})
	if err := session.Save(path); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		page, listErr := app.ListProjectTopics(ProjectTopicPageRequest{Scope: "project", WorkspaceRoot: root, Limit: 50})
		if listErr == nil && len(page.Items) == 1 && page.Items[0].TopicID == "bot-topic" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("authoritative bot-style persist did not enter the project catalog immediately")
}

type retargetRuntimeController struct {
	stubSessionAPI
	status control.RuntimeStatus
	path   string
	// Task 263 fix 2: records the recovery-pause clear the auto-resume issues
	// so tests can pin the single-channel hand-off.
	inboxPausedCalls []bool
}

func (c *retargetRuntimeController) RuntimeStatus() control.RuntimeStatus { return c.status }
func (c *retargetRuntimeController) SessionPath() string                  { return c.path }
func (c *retargetRuntimeController) PlanMode() bool                       { return false }
func (c *retargetRuntimeController) AutoApproveTools() bool               { return false }
func (c *retargetRuntimeController) Goal() string                         { return "" }
func (c *retargetRuntimeController) GoalStatus() string                   { return "" }
func (c *retargetRuntimeController) ToolApprovalMode() string             { return control.ToolApprovalAsk }
func (c *retargetRuntimeController) SetInboxPaused(paused bool) error {
	c.inboxPausedCalls = append(c.inboxPausedCalls, paused)
	return nil
}

// Task 300: the auto-resume now clears the recovery pause via the passive
// form (unpause without dispatching pending work) — recording into the same
// slice keeps the single-channel hand-off assertion in one place.
func (c *retargetRuntimeController) SetInboxPausedPassive(paused bool) error {
	c.inboxPausedCalls = append(c.inboxPausedCalls, paused)
	return nil
}

func TestRetargetOpenTabsSkipsRunningSessions(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir(globalWorkspaceRoot())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	q := provider.Message{Role: provider.RoleUser, Content: "question"}
	a := provider.Message{Role: provider.RoleAssistant, Content: "answer"}
	save := func(path, topic string, messages ...provider.Message) {
		t.Helper()
		session := agent.NewSession("sys")
		for _, message := range messages {
			session.Add(message)
		}
		if err := session.Save(path); err != nil {
			t.Fatal(err)
		}
		if err := agent.SaveBranchMetaPreserveUpdated(path, agent.BranchMeta{
			ID: agent.BranchID(path), Scope: "global", TopicID: topic, TopicTitle: "Upgraded",
		}); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(dir, "root.jsonl")
	leaf := filepath.Join(dir, "leaf.jsonl")
	save(root, "conversation", q, a)
	save(leaf, "legacy-leaf-topic", q, a,
		provider.Message{Role: provider.RoleUser, Content: "next"},
		provider.Message{Role: provider.RoleAssistant, Content: "done"})
	if err := agent.SaveBranchMetaPreserveUpdated(leaf, agent.BranchMeta{
		ID: "leaf", Scope: "global", TopicID: "legacy-leaf-topic",
		Recovered: true, ParentID: "root", RecoveryDepth: 1,
	}); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	installSessionCatalogForTest(t, app, dir, "global", "")
	idle := &WorkspaceTab{ID: "idle", Scope: "global", SessionPath: root}
	running := &WorkspaceTab{
		ID: "running", Scope: "global", SessionPath: root,
		Ctrl: &retargetRuntimeController{status: control.RuntimeStatus{Running: true}, path: root},
	}
	app.tabs = map[string]*WorkspaceTab{"idle": idle, "running": running}

	app.retargetOpenTabsToContinuations()
	if idle.SessionPath != leaf {
		t.Fatalf("idle tab path = %q, want covering leaf %q", idle.SessionPath, leaf)
	}
	if running.SessionPath != root {
		t.Fatalf("running tab path = %q, want original parent %q", running.SessionPath, root)
	}
}

func TestOpenTopicTabKeepsRunningParentInsteadOfCoveringLeaf(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir(globalWorkspaceRoot())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	q := provider.Message{Role: provider.RoleUser, Content: "question"}
	a := provider.Message{Role: provider.RoleAssistant, Content: "answer"}
	save := func(path, topic string, messages ...provider.Message) {
		t.Helper()
		session := agent.NewSession("sys")
		for _, message := range messages {
			session.Add(message)
		}
		if err := session.Save(path); err != nil {
			t.Fatal(err)
		}
		if err := agent.SaveBranchMetaPreserveUpdated(path, agent.BranchMeta{
			ID: agent.BranchID(path), Scope: "global", TopicID: topic, TopicTitle: "Upgraded",
		}); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(dir, "root.jsonl")
	leaf := filepath.Join(dir, "leaf.jsonl")
	save(root, "conversation", q, a)
	save(leaf, "legacy-leaf-topic", q, a,
		provider.Message{Role: provider.RoleUser, Content: "next"},
		provider.Message{Role: provider.RoleAssistant, Content: "done"})
	if err := agent.SaveBranchMetaPreserveUpdated(leaf, agent.BranchMeta{
		ID: "leaf", Scope: "global", TopicID: "legacy-leaf-topic",
		Recovered: true, ParentID: "root", RecoveryDepth: 1,
	}); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	installSessionCatalogForTest(t, app, dir, "global", "")
	running := &WorkspaceTab{
		ID: "running", Scope: "global", TopicID: "conversation", SessionPath: root,
		Ctrl: &retargetRuntimeController{status: control.RuntimeStatus{Running: true}, path: root},
	}
	app.tabs = map[string]*WorkspaceTab{"running": running}

	_, resolved := app.resolveOpenTopicSessionPath("global", "", root)
	if resolved != root {
		t.Fatalf("resolve running open = %q, want parent %q", resolved, root)
	}

	meta, err := app.openTopicTab("global", "", "conversation", root)
	if err != nil {
		t.Fatal(err)
	}
	if running.SessionPath != root {
		t.Fatalf("running tab path = %q, want parent %q", running.SessionPath, root)
	}
	if meta.ID != "running" || meta.SessionPath != root {
		t.Fatalf("open meta = %+v, want focused running parent", meta)
	}

	idle := &WorkspaceTab{ID: "idle", Scope: "global", TopicID: "conversation", SessionPath: root}
	app.tabs = map[string]*WorkspaceTab{"idle": idle}
	_, idleResolved := app.resolveOpenTopicSessionPath("global", "", root)
	if idleResolved != leaf {
		t.Fatalf("resolve idle open = %q, want covering leaf %q", idleResolved, leaf)
	}
}

// tl1655 regression pins: the Global folder is generated unconditionally in
// GetProjectTreeSnapshot. The pre-tl1655 three-way condition (GlobalTitle set,
// or GlobalTopics populated, or zero projects) dropped the node exactly when a
// fresh machine gained its first real project, breaking the Global entry point
// in the sidebar.
func globalFolderNodeInTree(nodes []ProjectNode) *ProjectNode {
	for i := range nodes {
		if nodes[i].Kind == "global_folder" {
			return &nodes[i]
		}
	}
	return nil
}

func TestProjectTreeSnapshotGlobalFolderUnconditionalTL1655(t *testing.T) {
	states := []struct {
		name      string
		wantLabel string
		setup     func(t *testing.T)
	}{
		{
			name:      "fresh install zero projects (pre-fix condition 3)",
			wantLabel: "Global",
			setup:     func(t *testing.T) {},
		},
		{
			name:      "first real project, global never customized (tl1655 breakage state)",
			wantLabel: "Global",
			setup: func(t *testing.T) {
				if err := addProject(t.TempDir(), "First Project"); err != nil {
					t.Fatalf("add project: %v", err)
				}
			},
		},
		{
			name:      "global title and topics populated (pre-fix conditions 1+2)",
			wantLabel: "我的全局",
			setup: func(t *testing.T) {
				if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
					f.GlobalTitle = "我的全局"
					f.GlobalTopics = []string{"topic_global_a", "topic_global_b"}
					return true, nil
				}); err != nil {
					t.Fatalf("seed global metadata: %v", err)
				}
			},
		},
	}
	for _, state := range states {
		t.Run(state.name, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			state.setup(t)
			snapshot := NewApp().GetProjectTreeSnapshot()
			global := globalFolderNodeInTree(snapshot.Projects)
			if global == nil {
				t.Fatalf("snapshot projects = %#v, want the Global folder present in state %q", snapshot.Projects, state.name)
			}
			if global.Label != state.wantLabel {
				t.Fatalf("global label = %q, want %q", global.Label, state.wantLabel)
			}
			if global.Root != globalWorkspaceRoot() {
				t.Fatalf("global root = %q, want %q", global.Root, globalWorkspaceRoot())
			}
			// The compatibility wrapper must share the one generation point —
			// no separate re-synthesis path is allowed to drift.
			nodes := NewApp().ListProjectTree()
			if globalFolderNodeInTree(nodes) == nil {
				t.Fatalf("ListProjectTree = %#v, want the Global folder present in state %q", nodes, state.name)
			}
		})
	}
}

// tl1655 user recipe, step by step: a chat created under Global on a fresh
// machine, then the first real project appears. Before the fix the second step
// dropped the Global folder and the chat lost its sidebar entry.
func TestProjectTreeGlobalFolderSurvivesFirstProjectWithGlobalChatTL1655(t *testing.T) {
	isolateDesktopUserDirs(t)
	topicID := "topic_global_first_chat"
	if err := indexNewTopicForSidebar("", topicID); err != nil {
		t.Fatalf("register global chat: %v", err)
	}
	if err := addProject(t.TempDir(), "First Project"); err != nil {
		t.Fatalf("add project: %v", err)
	}
	snapshot := NewApp().GetProjectTreeSnapshot()
	if globalFolderNodeInTree(snapshot.Projects) == nil {
		t.Fatalf("snapshot projects = %#v, want the Global folder to survive the first project", snapshot.Projects)
	}
	nodes := NewApp().ListProjectTree()
	global := globalFolderNodeInTree(nodes)
	if global == nil {
		t.Fatalf("project tree = %#v, want the Global folder present", nodes)
	}
	reachable := false
	for _, child := range global.Children {
		if child.TopicID == topicID {
			reachable = true
		}
	}
	if !reachable {
		t.Fatalf("global children = %#v, want the pre-existing Global chat %q reachable", global.Children, topicID)
	}
}
