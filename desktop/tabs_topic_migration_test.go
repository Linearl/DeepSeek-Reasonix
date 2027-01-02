package main

// tabs_topic_migration_test.go — tabs_topic 测试·旧会话迁移与恢复副本卷（tl2665 纯移动拆分，源 tabs_topic_test.go）。
// legacy 会话/恢复副本迁移、迁移标记重扫、v05 事件会话导入与并发迁移无丢失。
// 测试体逐字节搬运零变更。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/desktop/internal/desktop/topic"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"

	desktopremote "reasonix/desktop/internal/desktop/remote"
)

func TestLegacySessionsMigrateIntoGlobalTopics(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	older := writeLegacySession(t, dir, "older.jsonl", "older imported prompt", time.Now().Add(-2*time.Hour))
	newer := writeLegacySession(t, dir, "newer.jsonl", "newer imported prompt", time.Now().Add(-time.Hour))

	app := NewApp()
	nodes := waitForCatalogTopic(t, app, "global", "", legacySessionTopicID(newer))
	if len(nodes) != 1 || nodes[0].Kind != "global_folder" {
		t.Fatalf("project tree = %#v, want global folder", nodes)
	}
	if got := len(nodes[0].Children); got != 2 {
		t.Fatalf("global migrated topics = %d, want 2: %#v", got, nodes[0].Children)
	}
	if got, want := nodes[0].Children[0].TopicID, legacySessionTopicID(newer); got != want {
		t.Fatalf("newest topic first = %q, want %q", got, want)
	}
	if got, want := nodes[0].Children[1].TopicID, legacySessionTopicID(older); got != want {
		t.Fatalf("older topic second = %q, want %q", got, want)
	}

	meta, ok, err := agent.LoadBranchMeta(newer)
	if err != nil || !ok {
		t.Fatalf("load migrated meta: ok=%v err=%v", ok, err)
	}
	if meta.Scope != "global" || meta.WorkspaceRoot != "" || meta.TopicID != legacySessionTopicID(newer) {
		t.Fatalf("migrated meta = %+v", meta)
	}

	nodes = app.ListProjectTree()
	if got := len(nodes[0].Children); got != 2 {
		t.Fatalf("migration should be idempotent, global topics = %d", got)
	}
}

func TestAmbiguousLegacyRecoverySessionsMigrateIntoTopics(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	normal := writeLegacySession(t, dir, "normal.jsonl", "normal imported prompt", time.Now().Add(-2*time.Hour))
	recovery := writeLegacySession(t, dir, "normal-recovery-0123456789abcdef.jsonl", "legacy recovery prompt", time.Now().Add(-time.Hour))
	// Simulate an upgrade from the filename-only classifier: the v1 marker
	// must not prevent the new conservative pass from recovering this history.
	if err := os.WriteFile(filepath.Join(dir, ".topics-migrated"), nil, 0o644); err != nil {
		t.Fatalf("write v1 migration marker: %v", err)
	}

	app := NewApp()
	// Filename recovery folds into the root ordinary row; History keeps the
	// physical recovery file reachable as another saved version.
	app.startSessionCatalog()
	t.Cleanup(func() { app.stopSessionCatalog(time.Second) })
	nodes := waitForCatalogTreeCondition(t, app, "filename recovery folded into one ordinary row", func(nodes []ProjectNode) bool {
		for _, folder := range nodes {
			if folder.Kind != "global_folder" {
				continue
			}
			if len(folder.Children) != 1 {
				return false
			}
			return folder.Children[0].TopicID == legacySessionTopicID(normal)
		}
		return false
	})
	if len(nodes) != 1 || nodes[0].Kind != "global_folder" {
		t.Fatalf("project tree = %#v, want global folder", nodes)
	}
	if got := len(nodes[0].Children); got != 1 {
		t.Fatalf("global ordinary topics = %d, want 1 folded conversation: %#v", got, nodes[0].Children)
	}
	if _, err := os.Stat(recovery); err != nil {
		t.Fatalf("physical recovery file must remain on disk: %v", err)
	}
	if meta, ok, err := agent.LoadBranchMeta(recovery); err != nil {
		t.Fatalf("load recovery meta: %v", err)
	} else if ok && strings.TrimSpace(meta.TopicID) == "" && !agent.LooksLikeRecoveryFilename(recovery) {
		t.Fatal("legacy recovery branch lost both meta topic and filename lineage")
	}
}

func TestUnmodifiedRecoveryCopyDoesNotMigrateIntoTopics(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	parent, recovery, branchMsgs := forkDesktopRecoveryBranch(t, dir, "normal")
	coverDesktopRecoveryParent(t, parent, branchMsgs)

	app := NewApp()
	nodes := waitForCatalogTopic(t, app, "global", "", legacySessionTopicID(parent))
	if len(nodes) != 1 || len(nodes[0].Children) != 1 {
		t.Fatalf("project tree = %#v, want only the covering parent topic", nodes)
	}
	if meta, ok, err := agent.LoadBranchMeta(recovery); err != nil || !ok {
		t.Fatalf("load recovery meta: ok=%v err=%v", ok, err)
	} else if strings.TrimSpace(meta.TopicID) != "" {
		t.Fatalf("parent-covered recovery copy was migrated into topic %q", meta.TopicID)
	}
}

func TestCoveredRecoveryCopyBecomesVisibleAfterMigratedParentDeletion(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	parent, recovery, branchMsgs := forkDesktopRecoveryBranch(t, dir, "parent-delete")
	coverDesktopRecoveryParent(t, parent, branchMsgs)
	app := NewApp()

	waitForCatalogTopic(t, app, "global", "", legacySessionTopicID(parent))
	waitForTopicDirMarker(t, dir, topic.MigrationMarker)
	waitForTopicDirMarker(t, dir, topic.IndexRepairMarker)
	if meta, ok, err := agent.LoadBranchMeta(recovery); err != nil || !ok {
		t.Fatalf("load skipped recovery meta: ok=%v err=%v", ok, err)
	} else if strings.TrimSpace(meta.TopicID) != "" {
		t.Fatalf("covered recovery copy was migrated before parent deletion: %+v", meta)
	}

	if err := app.DeleteSession(parent); err != nil {
		t.Fatalf("DeleteSession parent: %v", err)
	}
	for _, marker := range []string{topic.MigrationMarker, topic.IndexRepairMarker} {
		if _, err := os.Stat(filepath.Join(dir, marker)); !os.IsNotExist(err) {
			t.Fatalf("%s survived live session deletion: %v", marker, err)
		}
	}

	nodes := waitForCatalogTopic(t, app, "global", "", legacySessionTopicID(recovery))
	meta, ok, err := agent.LoadBranchMeta(recovery)
	if err != nil || !ok {
		t.Fatalf("load recovery meta after parent deletion: ok=%v err=%v", ok, err)
	}
	if meta.TopicID != legacySessionTopicID(recovery) {
		t.Fatalf("recovery topic after parent deletion = %q, want %q", meta.TopicID, legacySessionTopicID(recovery))
	}
	for _, root := range nodes {
		for _, node := range root.Children {
			if node.TopicID == meta.TopicID {
				return
			}
		}
	}
	t.Fatalf("project tree after parent deletion = %#v, want recovery topic %q", nodes, meta.TopicID)
}

func TestHistoryMarksLegacyRecoverySessionsAsRecovered(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	recovery := writeLegacySession(t, dir, "desktop-recovery-0123456789abcdef.jsonl", "legacy recovery prompt", time.Now())
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: recovery, Label: "test"})
	defer ctrl.Close()
	app := NewApp()
	app.setTestCtrl(ctrl, "")
	installSessionCatalogForTest(t, app, dir, "global", "")
	sessions := app.ListSessions()
	for _, session := range sessions {
		if filepath.Clean(session.Path) != filepath.Clean(recovery) {
			continue
		}
		if !session.Recovered {
			t.Fatalf("history session recovered flag = false, want true: %+v", session)
		}
		if session.RecoveryCopy {
			t.Fatalf("legacy filename-only recovery was marked safe for bulk cleanup: %+v", session)
		}
		return
	}
	t.Fatalf("history sessions = %#v, want recovery session %q", sessions, recovery)
}

func TestTrashMarksLegacyRecoverySessionsAsRecovered(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	recovery := writeLegacySession(t, dir, "desktop-recovery-0123456789abcdef.jsonl", "legacy recovery prompt", time.Now())
	if err := session.DeleteSessionFile(dir, recovery); err != nil {
		t.Fatalf("delete recovery session: %v", err)
	}
	trashPath := filepath.Join(dir, sessionTrashDir, filepath.Base(recovery), filepath.Base(recovery))

	sessions := NewApp().ListTrashedSessions()
	if len(sessions) != 1 || filepath.Clean(sessions[0].Path) != filepath.Clean(trashPath) {
		t.Fatalf("trashed sessions = %#v, want %q", sessions, trashPath)
	}
	if !sessions[0].Recovered {
		t.Fatalf("trashed recovery session recovered flag = false, want true: %+v", sessions[0])
	}
	if sessions[0].RecoveryCopy {
		t.Fatalf("legacy filename-only recovery was marked safe for bulk purge: %+v", sessions[0])
	}
}

func TestProjectTreeKeepsAmbiguousMigratedRecoveryTopicVisible(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	recovery := writeLegacySession(t, dir, "desktop-recovery-0123456789abcdef.jsonl", "legacy recovery prompt", time.Now().Add(-time.Hour))
	topicID := legacySessionTopicID(recovery)
	if err := agent.SaveBranchMetaPreserveUpdated(recovery, agent.BranchMeta{
		ID:         agent.BranchID(recovery),
		CreatedAt:  time.Now().Add(-2 * time.Hour),
		UpdatedAt:  time.Now().Add(-time.Hour),
		Scope:      "global",
		TopicID:    topicID,
		TopicTitle: "恢复分支",
		Turns:      1,
		Preview:    "legacy recovery prompt",
	}); err != nil {
		t.Fatalf("save migrated recovery meta: %v", err)
	}
	// A v1 repair pass skipped this recovery-named record. The v2 pass must
	// revisit it and restore its existing topic to the sidebar index.
	if err := os.WriteFile(filepath.Join(dir, ".topic-indexes-repaired"), nil, 0o644); err != nil {
		t.Fatalf("write v1 repair marker: %v", err)
	}

	app := NewApp()
	_ = waitForCatalogTopic(t, app, "global", "", topicID)
	nodes := waitForCatalogTreeCondition(t, app, "a repaired ambiguous recovery topic", func(nodes []ProjectNode) bool {
		if len(nodes) == 0 {
			return false
		}
		for _, node := range nodes[0].Children {
			if node.TopicID == topicID {
				return node.TurnsState == "valid" && node.Turns == 1
			}
		}
		return false
	})
	if len(nodes) == 0 {
		t.Fatal("project tree is empty")
	}
	for _, node := range nodes[0].Children {
		if node.TopicID == topicID {
			if node.Turns != 1 {
				t.Fatalf("recovery topic turns = %d, want 1", node.Turns)
			}
			return
		}
	}
	t.Fatalf("ambiguous recovery topic should stay visible: %#v", nodes)
}

func TestTopicMigrationMarkerRescansWhenSessionFileChanges(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	writeLegacySession(t, dir, "first.jsonl", "first legacy prompt", time.Now().Add(-time.Hour))

	// Background catalog reconciliation migrates the legacy session and, with
	// nothing deferred, stamps the one-shot marker. Tree reads never do this I/O.
	app := NewApp()
	firstTopicID := legacySessionTopicID(filepath.Join(dir, "first.jsonl"))
	waitForCatalogTopic(t, app, "global", "", firstTopicID)
	// Catalog publication and the migration marker are written on the same
	// background path but not under one fsync barrier. Wait for the marker
	// explicitly so Windows CI does not observe the topic before the stamp.
	markerPath := filepath.Join(dir, topic.MigrationMarker)
	deadline := time.Now().Add(5 * time.Second)
	var lastMarkerErr error
	for {
		if _, lastMarkerErr = os.Stat(markerPath); lastMarkerErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected migration marker after a complete pass: %v", lastMarkerErr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A CLI-created session added after the marker invalidates the lightweight
	// gate and gets a fresh migration pass.
	time.Sleep(10 * time.Millisecond)
	second := writeLegacySession(t, dir, "second.jsonl", "second legacy prompt", time.Now())
	app.requestSessionCatalogReconcile(dir)
	waitForCatalogTopic(t, app, "global", "", legacySessionTopicID(second))
	meta, ok, err := agent.LoadBranchMeta(second)
	if err != nil {
		t.Fatalf("load second meta: %v", err)
	}
	if !ok || strings.TrimSpace(meta.TopicID) != legacySessionTopicID(second) {
		t.Fatalf("new session after marker should be migrated, got ok=%v meta=%+v", ok, meta)
	}
}

func TestV05LegacyEventSessionsImportIntoGlobalTopic(t *testing.T) {
	home := isolateDesktopUserDirs(t)

	legacyDir := filepath.Join(home, ".reasonix", "sessions")
	destDir := config.SessionDir()
	writeLegacyEventSession(t, legacyDir, "v053-chat.events.jsonl", "hello from v0.53", "hi from v0.53", time.Now().Add(-time.Hour))

	imported, err := agent.MigrateLegacySessions(legacyDir, destDir, config.ProjectSessionDir)
	if err != nil {
		t.Fatalf("migrate legacy sessions: %v", err)
	}
	if imported != 1 {
		t.Fatalf("imported legacy sessions = %d, want 1", imported)
	}
	migratedSession := filepath.Join(destDir, "v053-chat.jsonl")
	if _, err := os.Stat(migratedSession); err != nil {
		t.Fatalf("legacy v0.5 session was not imported to %s: %v", migratedSession, err)
	}

	wantTopicID := legacySessionTopicID(migratedSession)
	migratedTopics := migrateLegacySessionsIntoGlobalTopics(destDir)
	if len(migratedTopics) != 1 || migratedTopics[0] != wantTopicID {
		t.Fatalf("migrated topics = %#v, want imported v0.5 topic %q", migratedTopics, wantTopicID)
	}

	nodes := NewApp().ListProjectTree()
	if len(nodes) != 1 || nodes[0].Kind != "global_folder" {
		t.Fatalf("project tree = %#v, want global folder", nodes)
	}
	if len(nodes[0].Children) != 1 || nodes[0].Children[0].TopicID != wantTopicID {
		t.Fatalf("global topics = %#v, want imported v0.5 topic %q", nodes[0].Children, wantTopicID)
	}
	meta, ok, err := agent.LoadBranchMeta(migratedSession)
	if err != nil || !ok {
		t.Fatalf("load imported v0.5 meta: ok=%v err=%v", ok, err)
	}
	if meta.Scope != "global" || meta.TopicID != wantTopicID {
		t.Fatalf("imported v0.5 meta = %+v", meta)
	}
}

func TestLegacySessionTopicIDsKeepNormalizedNameCollisionsDistinct(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	dotted := writeLegacySession(t, dir, "chat.1.jsonl", "dotted prompt", time.Now().Add(-2*time.Hour))
	underscored := writeLegacySession(t, dir, "chat_1.jsonl", "underscored prompt", time.Now().Add(-time.Hour))

	dottedTopic := legacySessionTopicID(dotted)
	underscoredTopic := legacySessionTopicID(underscored)
	if dottedTopic == underscoredTopic {
		t.Fatalf("normalized legacy topic IDs collided: %q", dottedTopic)
	}

	app := NewApp()
	nodes := waitForCatalogTopic(t, app, "global", "", dottedTopic)
	if len(nodes) != 1 || nodes[0].Kind != "global_folder" {
		t.Fatalf("project tree = %#v, want global folder", nodes)
	}
	if got := len(nodes[0].Children); got != 2 {
		t.Fatalf("global migrated topics = %d, want 2: %#v", got, nodes[0].Children)
	}
	seen := map[string]bool{}
	for _, child := range nodes[0].Children {
		seen[child.TopicID] = true
	}
	if !seen[dottedTopic] || !seen[underscoredTopic] {
		t.Fatalf("global topics = %#v, want %q and %q", nodes[0].Children, dottedTopic, underscoredTopic)
	}
}

func TestDefaultGlobalTabDoesNotWaitForLegacyMigration(t *testing.T) {
	isolateDesktopUserDirs(t)

	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir sessions: %v", err)
	}
	sessionPath := writeLegacySession(t, dir, "legacy-tab.jsonl", "resume this legacy tab", time.Now().Add(-time.Hour))

	tab := &WorkspaceTab{
		ID:            "tab_legacy",
		Scope:         "global",
		WorkspaceRoot: globalTabWorkspaceRoot(),
		Ready:         false,
		DisabledMCP:   map[string]ServerView{},
	}
	app := &App{
		registry:    desktopremote.NewRegistry(),
		tabs:        map[string]*WorkspaceTab{"tab_legacy": tab},
		tabOrder:    []string{"tab_legacy"},
		activeTabID: "tab_legacy",
	}
	app.buildTabController(tab)
	if tab.Ctrl != nil {
		defer tab.Ctrl.Close()
	}

	if tab.TopicID != "" {
		t.Fatalf("blank tab synchronously adopted legacy topic %q", tab.TopicID)
	}
	if tab.Ctrl == nil {
		t.Fatalf("tab controller was not built")
	}
	if tab.Ctrl.SessionPath() == sessionPath {
		t.Fatalf("blank tab synchronously adopted legacy session %q", sessionPath)
	}
	wantTopicID := legacySessionTopicID(sessionPath)
	nodes := waitForCatalogTopic(t, app, "global", "", wantTopicID)
	if len(nodes) != 1 || len(nodes[0].Children) != 1 || nodes[0].Children[0].TopicID != wantTopicID {
		t.Fatalf("legacy history was not eventually indexed: %+v", nodes)
	}
}

func TestLegacyMigrationSkipsProjectScopedSessions(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeLegacySession(t, dir, "scoped.jsonl", "hello", time.Now())
	meta, err := agent.EnsureBranchMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	meta.Scope = "project"
	meta.WorkspaceRoot = filepath.Join(t.TempDir(), "proj")
	meta.TopicID = ""
	if err := agent.SaveBranchMeta(path, meta); err != nil {
		t.Fatal(err)
	}

	migrateLegacySessionsIntoGlobalTopics(dir)

	got, err := agent.EnsureBranchMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Scope != "project" || got.WorkspaceRoot != meta.WorkspaceRoot {
		t.Fatalf("project-scoped legacy session must not be forced into Global: %+v", got)
	}
}

func TestProjectTreeMigratesCLISessionFromProjectDir(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	dir := config.ProjectSessionDir(projectRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessionPath := writeLegacySession(t, dir, "cli-project.jsonl", "cli project prompt", time.Now())
	wantTopicID := legacySessionTopicID(sessionPath)

	app := NewApp()
	nodes := projectNodesFromTree(waitForCatalogTopic(t, app, "project", projectRoot, wantTopicID))
	if len(nodes) != 1 || len(nodes[0].Children) != 1 || nodes[0].Children[0].TopicID != wantTopicID {
		t.Fatalf("project CLI session should appear in project tree, got %#v; want topic %q", nodes, wantTopicID)
	}
}

func TestProjectTreeMigratesNewCLISessionAfterProjectDirMarker(t *testing.T) {
	isolateDesktopUserDirs(t)

	projectRoot := t.TempDir()
	if err := addProject(projectRoot, ""); err != nil {
		t.Fatalf("add project: %v", err)
	}
	dir := config.ProjectSessionDir(projectRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	first := writeLegacySession(t, dir, "first-cli-project.jsonl", "first cli project prompt", time.Now().Add(-time.Hour))
	firstTopicID := legacySessionTopicID(first)

	app := NewApp()
	nodes := projectNodesFromTree(waitForCatalogTopic(t, app, "project", projectRoot, firstTopicID))
	if len(nodes) != 1 || len(nodes[0].Children) != 1 || nodes[0].Children[0].TopicID != firstTopicID {
		t.Fatalf("first project CLI session should appear in project tree, got %#v; want topic %q", nodes, firstTopicID)
	}
	waitForTopicDirMarker(t, dir, topic.MigrationMarker)

	time.Sleep(10 * time.Millisecond)
	second := writeLegacySession(t, dir, "second-cli-project.jsonl", "second cli project prompt", time.Now())
	secondTopicID := legacySessionTopicID(second)

	app.requestSessionCatalogReconcile(dir)
	nodes = waitForCatalogTreeCondition(t, app, "a reconciled newest project CLI session", func(nodes []ProjectNode) bool {
		projects := projectNodesFromTree(nodes)
		return len(projects) == 1 && len(projects[0].Children) == 2 &&
			projects[0].Children[0].TopicID == secondTopicID && projects[0].Children[0].LastActivityAt > 0 &&
			projects[0].Children[1].TopicID == firstTopicID
	})
	nodes = projectNodesFromTree(nodes)
	if len(nodes) != 1 || len(nodes[0].Children) != 2 {
		t.Fatalf("second project CLI session should trigger re-scan, got %#v", nodes)
	}
	if nodes[0].Children[0].TopicID != secondTopicID || nodes[0].Children[1].TopicID != firstTopicID {
		t.Fatalf("project CLI topics = %#v, want newest %q then %q", nodes[0].Children, secondTopicID, firstTopicID)
	}
}

func TestProjectTreeMigratesCLISessionFromGlobalWorkspaceDir(t *testing.T) {
	isolateDesktopUserDirs(t)

	globalRoot := globalWorkspaceRoot()
	dir := desktopSessionDir(globalRoot)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessionPath := writeLegacySession(t, dir, "cli-global.jsonl", "cli global prompt", time.Now())
	if err := agent.SaveBranchMetaPreserveUpdated(sessionPath, agent.BranchMeta{
		CreatedAt:     time.Now().Add(-time.Minute),
		UpdatedAt:     time.Now(),
		Scope:         "global",
		WorkspaceRoot: globalRoot,
	}); err != nil {
		t.Fatal(err)
	}
	wantTopicID := legacySessionTopicID(sessionPath)

	app := NewApp()
	nodes := waitForCatalogTopic(t, app, "global", "", wantTopicID)
	if len(nodes) != 1 || nodes[0].Kind != "global_folder" || len(nodes[0].Children) != 1 || nodes[0].Children[0].TopicID != wantTopicID {
		t.Fatalf("global workspace CLI session should appear in Global, got %#v; want topic %q", nodes, wantTopicID)
	}
}

func TestLegacyMigrationConcurrentRunsHaveNoLostUpdates(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const n = 8
	want := make(map[string]bool, n)
	for i := range n {
		p := writeLegacySession(t, dir, fmt.Sprintf("legacy-%d.jsonl", i), "hi", time.Now())
		want[legacySessionTopicID(p)] = true
	}

	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			migrateLegacySessionsIntoGlobalTopics(dir)
		})
	}
	wg.Wait()

	gotSet := map[string]bool{}
	for _, id := range loadProjectsFile().GlobalTopics {
		gotSet[id] = true
	}
	for id := range want {
		if !gotSet[id] {
			t.Fatalf("concurrent migration lost topic %q; GlobalTopics=%v", id, loadProjectsFile().GlobalTopics)
		}
	}
}
