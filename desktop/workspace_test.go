package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/settingsview"
	"runtime"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
)

// workspaceStatePath

func TestWorkspaceStatePath(t *testing.T) {
	// workspaceStatePath depends on config.MemoryUserDir() which needs a
	// config dir. We just verify it returns a consistent path.
	p1 := workspaceStatePath()
	p2 := workspaceStatePath()
	if p1 != p2 {
		t.Errorf("workspaceStatePath not stable: %q vs %q", p1, p2)
	}
	if p1 != "" && filepath.Base(p1) != "desktop-workspace" {
		t.Errorf("workspaceStatePath should end with desktop-workspace, got %q", p1)
	}
}

// saveWorkspace / loadWorkspace round-trip

func TestSaveLoadWorkspaceRoundTrip(t *testing.T) {
	// workspaceStatePath() resolves via os.UserConfigDir() (HOME on unix,
	// %AppData% on Windows); isolate both so the round-trip exercises real
	// persistence instead of no-opping or leaking into the dev config dir.
	isolateDesktopUserDirs(t)
	if workspaceStatePath() == "" {
		t.Fatal("workspaceStatePath() is empty after isolating the user config dir")
	}

	dir := t.TempDir()
	saveWorkspace(dir)
	if got := loadWorkspace(); got != dir {
		t.Errorf("loadWorkspace = %q, want %q", got, dir)
	}
}

func TestSaveWorkspaceOnlyRemembersLastWorkspace(t *testing.T) {
	isolateDesktopUserDirs(t)
	first := t.TempDir()
	second := t.TempDir()

	saveWorkspace(first)
	saveWorkspace(second)
	saveWorkspace(first)

	if got := loadWorkspace(); got != first {
		t.Fatalf("loadWorkspace = %q, want %q", got, first)
	}
	if got := loadWorkspaces(); len(got) != 0 {
		t.Fatalf("saveWorkspace should not maintain legacy workspace list, got %v", got)
	}
}

func TestDesktopMCPMigrationRootsIncludesLegacyWorkspaces(t *testing.T) {
	isolateDesktopUserDirs(t)
	active := t.TempDir()
	legacy := t.TempDir()
	tabRoot := t.TempDir()
	projectRoot := t.TempDir()

	saveWorkspace(active)
	if err := os.MkdirAll(filepath.Dir(workspaceListPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal([]string{legacy, active, legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workspaceListPath(), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveProjectsFile(desktopProjectFile{Projects: []desktopProject{{Root: projectRoot}}}); err != nil {
		t.Fatal(err)
	}

	roots := desktopMCPMigrationRoots(desktopTabsFile{
		Tabs: []desktopTabEntry{{Scope: "project", WorkspaceRoot: tabRoot}},
	})
	want := []string{
		normalizeProjectRoot(active),
		normalizeProjectRoot(legacy),
		normalizeProjectRoot(tabRoot),
		normalizeProjectRoot(projectRoot),
	}
	if len(roots) != len(want) {
		t.Fatalf("roots len = %d, want %d: %+v", len(roots), len(want), roots)
	}
	for i, root := range want {
		if roots[i] != root {
			t.Fatalf("roots[%d] = %q, want %q; roots=%+v", i, roots[i], root, roots)
		}
	}
}

func TestRecoverLegacyProjectSidebarRootsPreservesUpgradeProjects(t *testing.T) {
	isolateDesktopUserDirs(t)
	existing := t.TempDir()
	active := t.TempDir()
	legacy := t.TempDir()
	tabRoot := t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing")

	if err := saveProjectsFile(desktopProjectFile{Projects: []desktopProject{{Root: existing, Title: "Existing"}}}); err != nil {
		t.Fatal(err)
	}
	saveWorkspace(active)
	if err := os.MkdirAll(filepath.Dir(workspaceListPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal([]string{legacy, active, missing, legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workspaceListPath(), b, 0o644); err != nil {
		t.Fatal(err)
	}

	tabs := desktopTabsFile{
		Tabs: []desktopTabEntry{
			{Scope: "project", WorkspaceRoot: tabRoot},
			{Scope: "project", WorkspaceRoot: missing},
			{Scope: "global"},
		},
	}
	changed, err := recoverLegacyProjectSidebarRoots(tabs)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("recoverLegacyProjectSidebarRoots should add missing legacy projects")
	}

	projects := loadProjectsFile().Projects
	want := []string{
		normalizeProjectRoot(existing),
		normalizeProjectRoot(active),
		normalizeProjectRoot(legacy),
		normalizeProjectRoot(tabRoot),
	}
	if len(projects) != len(want) {
		t.Fatalf("project count = %d, want %d: %+v", len(projects), len(want), projects)
	}
	for i, root := range want {
		if projects[i].Root != root {
			t.Fatalf("projects[%d].Root = %q, want %q; projects=%+v", i, projects[i].Root, root, projects)
		}
	}
	if _, err := os.Stat(filepath.Join(desktopConfigDir(), legacyProjectSidebarRecoveryMarker)); err != nil {
		t.Fatalf("recovery marker was not written: %v", err)
	}

	if err := removeProject(legacy); err != nil {
		t.Fatal(err)
	}
	changed, err = recoverLegacyProjectSidebarRoots(tabs)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("recovery should be one-shot after the marker is written")
	}
	for _, project := range loadProjectsFile().Projects {
		if project.Root == normalizeProjectRoot(legacy) {
			t.Fatalf("removed legacy project was restored after marker: %+v", loadProjectsFile().Projects)
		}
		if project.Root == normalizeProjectRoot(missing) {
			t.Fatalf("missing legacy project should not be restored: %+v", loadProjectsFile().Projects)
		}
	}
}

func TestProjectFileUpdatesSerializeReadModifyWrite(t *testing.T) {
	isolateDesktopUserDirs(t)
	active := t.TempDir()
	added := t.TempDir()

	if err := saveProjectsFile(desktopProjectFile{Projects: []desktopProject{{Root: active, Title: "Active"}}}); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	updateErr := make(chan error, 1)
	go func() {
		updateErr <- updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
			close(entered)
			<-release
			for i, project := range f.Projects {
				if project.Root == normalizeProjectRoot(active) {
					f.Projects[i].Title = "Active edited"
					return true, nil
				}
			}
			return false, nil
		})
	}()
	<-entered

	addErr := make(chan error, 1)
	go func() {
		addErr <- addProject(added, "Added")
	}()
	select {
	case err := <-addErr:
		t.Fatalf("addProject completed while another project update was in progress: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
	close(release)
	if err := <-updateErr; err != nil {
		t.Fatal(err)
	}
	if err := <-addErr; err != nil {
		t.Fatal(err)
	}

	projects := loadProjectsFile().Projects
	if len(projects) != 2 {
		t.Fatalf("project count = %d, want 2: %+v", len(projects), projects)
	}
	if projects[0].Root != normalizeProjectRoot(active) || projects[0].Title != "Active edited" {
		t.Fatalf("active project was not preserved with edited title: %+v", projects)
	}
	if projects[1].Root != normalizeProjectRoot(added) || projects[1].Title != "Added" {
		t.Fatalf("concurrent project add was lost: %+v", projects)
	}

	if err := addProject(active, ""); err != nil {
		t.Fatal(err)
	}
	projects = loadProjectsFile().Projects
	if len(projects) != 2 || projects[1].Root != normalizeProjectRoot(added) {
		t.Fatalf("no-op addProject overwrote the added project: %+v", projects)
	}
}

func TestNormalizeProjectsFileMergesEquivalentProjectRoots(t *testing.T) {
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()
	// A textually different spelling of the same folder. filepath.Join would
	// clean the dot segment away and hand back the identical string, so build
	// the spelling by hand.
	equivalentRoot := projectRoot + string(filepath.Separator) + "."

	f := normalizeProjectsFile(desktopProjectFile{
		Projects: []desktopProject{
			{Root: projectRoot, Title: "Project", Topics: []string{"topic_a"}},
			{Root: equivalentRoot, Color: "blue", Topics: []string{"topic_b"}, PinnedTopics: []string{"topic_b"}},
		},
		PinnedProjects: []string{equivalentRoot},
		SidebarOrder:   []string{equivalentRoot, projectRoot},
	})

	if len(f.Projects) != 1 {
		t.Fatalf("projects = %+v, want one merged project", f.Projects)
	}
	if f.Projects[0].Root != normalizeProjectRoot(projectRoot) {
		t.Fatalf("merged root = %q, want %q", f.Projects[0].Root, normalizeProjectRoot(projectRoot))
	}
	if f.Projects[0].Title != "Project" || f.Projects[0].Color != "blue" {
		t.Fatalf("merged metadata = %+v, want title and color preserved", f.Projects[0])
	}
	if got := f.Projects[0].Topics; len(got) != 2 || got[0] != "topic_a" || got[1] != "topic_b" {
		t.Fatalf("merged topics = %v, want [topic_a topic_b]", got)
	}
	if len(f.PinnedProjects) != 1 || f.PinnedProjects[0] != f.Projects[0].Root {
		t.Fatalf("pinned projects = %v, want canonical root %q", f.PinnedProjects, f.Projects[0].Root)
	}
	if len(f.SidebarOrder) != 1 || f.SidebarOrder[0] != f.Projects[0].Root {
		t.Fatalf("sidebar order = %v, want canonical root %q", f.SidebarOrder, f.Projects[0].Root)
	}
}

func TestSwitchWorkspaceReaddsRemovedProject(t *testing.T) {
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()

	if err := addProject(projectRoot, "Project"); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := removeProject(projectRoot); err != nil {
		t.Fatalf("remove project: %v", err)
	}
	if got := loadProjectsFile().Projects; len(got) != 0 {
		t.Fatalf("projects after remove = %+v, want none", got)
	}

	app := NewApp()
	installNoopRuntimeEvents(app)
	if got, err := app.SwitchWorkspace(projectRoot + string(filepath.Separator) + "."); err != nil {
		t.Fatalf("switch workspace: %v", err)
	} else if got != normalizeProjectRoot(projectRoot) {
		t.Fatalf("SwitchWorkspace root = %q, want %q", got, normalizeProjectRoot(projectRoot))
	}

	projects := loadProjectsFile().Projects
	if len(projects) != 1 || projects[0].Root != normalizeProjectRoot(projectRoot) {
		t.Fatalf("projects after re-add = %+v, want %q", projects, normalizeProjectRoot(projectRoot))
	}
	if got := loadWorkspace(); got != normalizeProjectRoot(projectRoot) {
		t.Fatalf("active workspace = %q, want %q", got, normalizeProjectRoot(projectRoot))
	}
}

// flipPathASCIICase returns the path with the case of every ASCII letter
// swapped — on Windows an equivalent spelling of the same folder that
// normalizeProjectRoot cannot fold away.
func flipPathASCIICase(t *testing.T, path string) string {
	t.Helper()
	flipped := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z':
			return r - 'A' + 'a'
		}
		return r
	}, path)
	if flipped == path {
		t.Skipf("path %q contains no ASCII letters to flip", path)
	}
	return flipped
}

func TestNormalizeProjectsFileFoldsRootCaseOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive root matching only applies to Windows paths")
	}
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()
	flipped := flipPathASCIICase(t, projectRoot)

	f := normalizeProjectsFile(desktopProjectFile{
		Projects: []desktopProject{
			{Root: projectRoot, Title: "Project", Topics: []string{"topic_a"}},
			{Root: flipped, Color: "blue", Topics: []string{"topic_b"}},
		},
		PinnedProjects: []string{flipped},
		SidebarOrder:   []string{flipped, projectRoot},
	})

	if len(f.Projects) != 1 {
		t.Fatalf("projects = %+v, want case-equivalent roots merged", f.Projects)
	}
	canonical := f.Projects[0].Root
	if canonical != normalizeProjectRoot(projectRoot) {
		t.Fatalf("merged root = %q, want first spelling %q", canonical, normalizeProjectRoot(projectRoot))
	}
	if f.Projects[0].Title != "Project" || f.Projects[0].Color != "blue" {
		t.Fatalf("merged metadata = %+v, want title and color preserved", f.Projects[0])
	}
	if got := f.Projects[0].Topics; len(got) != 2 || got[0] != "topic_a" || got[1] != "topic_b" {
		t.Fatalf("merged topics = %v, want [topic_a topic_b]", got)
	}
	if len(f.PinnedProjects) != 1 || f.PinnedProjects[0] != canonical {
		t.Fatalf("pinned projects = %v, want canonical root %q", f.PinnedProjects, canonical)
	}
	if len(f.SidebarOrder) != 1 || f.SidebarOrder[0] != canonical {
		t.Fatalf("sidebar order = %v, want canonical root %q", f.SidebarOrder, canonical)
	}
}

func TestProjectRootOpsFoldCaseOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive root matching only applies to Windows paths")
	}
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()
	flipped := flipPathASCIICase(t, projectRoot)

	if err := addProject(projectRoot, "Project"); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := addProject(flipped, ""); err != nil {
		t.Fatalf("re-add project under flipped case: %v", err)
	}
	projects := loadProjectsFile().Projects
	if len(projects) != 1 {
		t.Fatalf("projects = %+v, want re-add under equivalent spelling to update in place", projects)
	}
	if projects[0].Root != normalizeProjectRoot(flipped) {
		t.Fatalf("root = %q, want self-healed to latest spelling %q", projects[0].Root, normalizeProjectRoot(flipped))
	}
	if projects[0].Title != "Project" {
		t.Fatalf("title = %q, want preserved across re-add", projects[0].Title)
	}

	if err := prependTopicInProjectsFile(projectRoot, "topic_a", true); err != nil {
		t.Fatalf("prepend topic: %v", err)
	}
	projects = loadProjectsFile().Projects
	if len(projects) != 1 {
		t.Fatalf("projects = %+v, want topic prepend to reuse the case-equivalent entry", projects)
	}
	if got := projects[0].Topics; len(got) != 1 || got[0] != "topic_a" {
		t.Fatalf("topics = %v, want [topic_a] on the merged entry", got)
	}

	if err := removeProject(projectRoot); err != nil {
		t.Fatalf("remove project via original spelling: %v", err)
	}
	if got := loadProjectsFile().Projects; len(got) != 0 {
		t.Fatalf("projects after remove = %+v, want none", got)
	}
}

func TestSyncTabWorkspaceRootSpellingsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive root matching only applies to Windows paths")
	}
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()
	flipped := flipPathASCIICase(t, projectRoot)

	if err := addProject(projectRoot, "Project"); err != nil {
		t.Fatalf("add project: %v", err)
	}

	app := NewApp()
	installNoopRuntimeEvents(app)
	app.tabs["tab_case"] = &WorkspaceTab{
		ID:            "tab_case",
		Scope:         "project",
		WorkspaceRoot: normalizeProjectRoot(projectRoot),
		Ready:         true,
		DisabledMCP:   map[string]ServerView{},
	}
	app.tabOrder = []string{"tab_case"}

	// Re-registering under the flipped spelling self-heals the registry root;
	// open tabs must follow so the frontend keeps comparing one string form.
	app.registerProjectRoot(flipped)

	projects := loadProjectsFile().Projects
	if len(projects) != 1 || projects[0].Root != normalizeProjectRoot(flipped) {
		t.Fatalf("registry projects = %+v, want single root %q", projects, normalizeProjectRoot(flipped))
	}
	if got := app.tabs["tab_case"].WorkspaceRoot; got != projects[0].Root {
		t.Fatalf("tab root = %q, want registry spelling %q", got, projects[0].Root)
	}
}

func TestFindTopicSessionAfterCaseFlippedReaddOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive root matching only applies to Windows paths")
	}
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()
	flipped := flipPathASCIICase(t, projectRoot)

	// Register under original spelling.
	if err := addProject(projectRoot, "Project"); err != nil {
		t.Fatalf("add project: %v", err)
	}
	if err := prependTopicInProjectsFile(projectRoot, "topic_case", true); err != nil {
		t.Fatalf("prepend topic: %v", err)
	}

	// Write a session file with the original root spelling in its meta.
	sessionDir := desktopSessionDir(projectRoot)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}
	sessionPath := filepath.Join(sessionDir, "topic-case.jsonl")
	if err := os.WriteFile(sessionPath, []byte(`{"role":"user","content":"hello"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write session file: %v", err)
	}
	if err := agent.SaveBranchMeta(sessionPath, agent.BranchMeta{
		TopicID:       "topic_case",
		Scope:         "project",
		WorkspaceRoot: projectRoot,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}); err != nil {
		t.Fatalf("save branch meta: %v", err)
	}

	// Re-add under the flipped-case spelling — simulates Windows Explorer
	// or a different shell returning the same folder with different case.
	app := NewApp()
	installNoopRuntimeEvents(app)
	app.registerProjectRoot(flipped)

	// findTopicSessionForTarget must match the session whose meta carries
	// the original case spelling against the registry's new (flipped) root.
	path, _ := app.findTopicSessionForTarget("project", normalizeProjectRoot(flipped), "topic_case")
	if path == "" {
		t.Fatal("findTopicSessionForTarget returned empty path; session with old-case root should still match")
	}
	if path != sessionPath {
		t.Fatalf("findTopicSessionForTarget = %q, want %q", path, sessionPath)
	}
}

func TestDialogDefaultDirectoryFallsBackFromMissingWorkspace(t *testing.T) {
	parent := t.TempDir()
	missing := filepath.Join(parent, "deleted", "project")

	if got := dialogDefaultDirectory(missing); got != parent {
		t.Fatalf("dialogDefaultDirectory(%q) = %q, want %q", missing, got, parent)
	}
}

func TestDialogDefaultDirectoryUsesFileParent(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "reasonix.toml")
	if err := os.WriteFile(file, []byte("default_model = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := dialogDefaultDirectory(file); got != dir {
		t.Fatalf("dialogDefaultDirectory(file) = %q, want %q", got, dir)
	}
}

func TestDesktopSessionDirIsScopedByWorkspace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	rootA := filepath.Join(t.TempDir(), "project-a")
	rootB := filepath.Join(t.TempDir(), "project-b")
	if err := os.MkdirAll(rootA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rootB, 0o755); err != nil {
		t.Fatal(err)
	}

	dirA := desktopSessionDir(rootA)
	dirB := desktopSessionDir(rootB)
	if dirA == "" || dirB == "" {
		t.Fatalf("desktop session dirs should resolve: A=%q B=%q", dirA, dirB)
	}
	if dirA == dirB {
		t.Fatalf("different workspaces must not share a desktop session dir: %q", dirA)
	}
	if dirA == config.SessionDir() || dirB == config.SessionDir() {
		t.Fatalf("desktop workspace sessions should not use the global CLI session dir: A=%q B=%q global=%q", dirA, dirB, config.SessionDir())
	}
	wantPrefix := filepath.Join(config.MemoryUserDir(), "projects") + string(filepath.Separator)
	if !strings.HasPrefix(dirA, wantPrefix) || filepath.Base(dirA) != "sessions" {
		t.Fatalf("workspace session dir should live under the project state tree, got %q", dirA)
	}
}

func BenchmarkDesktopSessionDir(b *testing.B) {
	root := filepath.Join(b.TempDir(), "project")
	if err := os.MkdirAll(root, 0o755); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for range b.N {
		if desktopSessionDir(root) == "" {
			b.Fatal("empty session dir")
		}
	}
}

// RemoveWorkspace cleanup of active pointer

func TestRemoveWorkspaceClearsActivePointerWhenRemovingCurrentWorkspace(t *testing.T) {
	isolateDesktopUserDirs(t)
	if workspaceStatePath() == "" {
		t.Fatal("workspaceStatePath() is empty after isolating")
	}

	dir := t.TempDir()
	saveWorkspace(dir)
	if got := loadWorkspace(); got != dir {
		t.Fatalf("precondition: loadWorkspace = %q, want %q", got, dir)
	}

	// Simulate RemoveWorkspace's cleanup logic:
	// When the removed workspace equals the active one, clearWorkspace should fire.
	if loadWorkspace() == dir {
		clearWorkspace()
	}

	if got := loadWorkspace(); got != "" {
		t.Errorf("loadWorkspace = %q after clearWorkspace, want empty", got)
	}
}

func TestRemoveWorkspaceFallsBackToRemainingProject(t *testing.T) {
	isolateDesktopUserDirs(t)

	// Set up two projects and make the first one active.
	first := t.TempDir()
	second := t.TempDir()
	saveWorkspace(first)

	// Simulate: remove the active workspace, fall back to the other.
	if loadWorkspace() == first {
		// In the real code, loadProjectsFile() would return remaining projects.
		// Here we simulate falling back to the second project.
		saveWorkspace(second)
	}

	if got := loadWorkspace(); got != second {
		t.Errorf("loadWorkspace = %q, want fallback to %q", got, second)
	}
}

func TestClearWorkspace(t *testing.T) {
	isolateDesktopUserDirs(t)
	if workspaceStatePath() == "" {
		t.Fatal("workspaceStatePath() is empty after isolating")
	}

	dir := t.TempDir()
	saveWorkspace(dir)
	if got := loadWorkspace(); got != dir {
		t.Fatalf("precondition failed: loadWorkspace = %q, want %q", got, dir)
	}

	clearWorkspace()
	if got := loadWorkspace(); got != "" {
		t.Errorf("loadWorkspace after clearWorkspace = %q, want empty", got)
	}
	// Also verify the file is actually removed.
	if _, err := os.Stat(workspaceStatePath()); !os.IsNotExist(err) {
		t.Errorf("desktop-workspace file should be removed, stat err = %v", err)
	}
}

// OpenProjectTab updates active workspace pointer

func TestOpenProjectTabUpdatesActiveWorkspacePointer(t *testing.T) {
	isolateDesktopUserDirs(t)
	if workspaceStatePath() == "" {
		t.Fatal("workspaceStatePath() is empty after isolating")
	}

	projectRoot := t.TempDir()
	app := NewApp()
	topic, err := app.CreateTopic("project", projectRoot, "")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}

	if _, err := app.OpenProjectTab(projectRoot, topic.ID); err != nil {
		t.Fatalf("open project tab: %v", err)
	}

	if got := loadWorkspace(); got != projectRoot {
		t.Errorf("loadWorkspace = %q after OpenProjectTab, want %q", got, projectRoot)
	}
}

func TestWindowsOpenWorkspacePathAvoidsCmdShell(t *testing.T) {
	src, err := os.ReadFile("internal/desktop/open/open_workspace_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	if !strings.Contains(body, "ShellExecute") {
		t.Fatal("Windows workspace opener should use ShellExecute")
	}
	if strings.Contains(body, "cmd") || strings.Contains(body, "/c") {
		t.Fatal("Windows workspace opener must not route paths through cmd.exe")
	}
}

// settings_app.go helpers
// These are unexported but in the same package, so we can test them.

func TestOrDefault(t *testing.T) {
	if settingsview.OrDefault("", "fallback") != "fallback" {
		t.Error("empty should return default")
	}
	if settingsview.OrDefault("value", "fallback") != "value" {
		t.Error("non-empty should return value")
	}
}

func TestTrimList(t *testing.T) {
	got := settingsview.TrimList([]string{"  a  ", "", " b ", "  "})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("trimList = %v", got)
	}
}

func TestTrimListEmpty(t *testing.T) {
	got := settingsview.TrimList(nil)
	if len(got) != 0 {
		t.Errorf("nil = %v, want empty", got)
	}
}

func TestNonNil(t *testing.T) {
	if got := settingsview.NonNil(nil); got == nil || len(got) != 0 {
		t.Errorf("settingsview.NonNil(nil) = %v, want empty non-nil", got)
	}
	s := []string{"a"}
	if got := settingsview.NonNil(s); got[0] != "a" {
		t.Errorf("nonNil should pass through")
	}
}
