package main

// workspace_git_changes_test.go — workspace 测试·git 变更扫描卷（tl2665 纯移动拆分，源 workspace_test.go）。
// porcelain Z 解析、git status/分支/子目录/未跟踪目录、变更详情边界与 checkpoint 回退。
// 测试体逐字节搬运零变更。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/checkpoint"
	"reasonix/internal/control"
)

func TestParseGitStatusPorcelainZ(t *testing.T) {
	raw := []byte(" M changed.go\x00?? new.txt\x00R  renamed.go\x00old.go\x00")
	got := parseGitStatusPorcelainZ(raw)
	if len(got) != 3 {
		t.Fatalf("entries = %d, want 3: %+v", len(got), got)
	}
	if got[0].Path != "changed.go" || got[0].Status != "M" {
		t.Fatalf("modified entry = %+v", got[0])
	}
	if got[1].Path != "new.txt" || got[1].Status != "??" {
		t.Fatalf("untracked entry = %+v", got[1])
	}
	if got[2].Path != "renamed.go" || got[2].OldPath != "old.go" || got[2].Status != "R" {
		t.Fatalf("rename entry = %+v", got[2])
	}
}

func TestWorkspaceChangesNonGitDirectory(t *testing.T) {
	orig, _ := os.Getwd()
	defer os.Chdir(orig)

	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	got := (&App{}).WorkspaceChanges("")
	if got.GitAvailable {
		t.Fatal("non-git directory should mark git unavailable")
	}
	if len(got.Files) != 0 {
		t.Fatalf("files = %+v, want none", got.Files)
	}
}

func TestWorkspaceChangesUsesRequestedTabCheckpoints(t *testing.T) {
	workspace := t.TempDir()
	sessionDir := t.TempDir()
	sessionA := filepath.Join(sessionDir, "a.jsonl")
	sessionB := filepath.Join(sessionDir, "b.jsonl")
	content := "old"
	afterExists := true
	now := time.Now()

	for _, tc := range []struct {
		session       string
		path          string
		prompt        string
		schemaVersion int
		afterExisted  *bool
		afterSHA256   string
	}{
		{sessionA, "a.txt", "edit a", checkpoint.SchemaV2, &afterExists, checkpoint.Digest([]byte("new"))},
		{sessionB, "b.txt", "edit b", 0, nil, ""},
	} {
		ckptDir := strings.TrimSuffix(tc.session, ".jsonl") + ".ckpt"
		if err := os.MkdirAll(ckptDir, 0o755); err != nil {
			t.Fatal(err)
		}
		seedCheckpoint(t, ckptDir, checkpoint.Checkpoint{
			SchemaVersion: tc.schemaVersion,
			Turn:          0,
			Time:          now,
			Prompt:        tc.prompt,
			Files: []checkpoint.FileSnap{{
				Path: tc.path, Content: &content,
				AfterExisted: tc.afterExisted, AfterSHA256: tc.afterSHA256,
			}},
		})
	}

	ctrlA := control.New(control.Options{SessionDir: sessionDir, SessionPath: sessionA, Label: "a"})
	ctrlB := control.New(control.Options{SessionDir: sessionDir, SessionPath: sessionB, Label: "b"})
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"a": {ID: "a", Scope: "project", WorkspaceRoot: workspace, Ctrl: ctrlA, Ready: true},
			"b": {ID: "b", Scope: "project", WorkspaceRoot: workspace, Ctrl: ctrlB, Ready: true},
		},
		activeTabID: "a",
	}

	got := app.WorkspaceChanges("b")
	byPath := map[string]WorkspaceChangeView{}
	for _, file := range got.Files {
		byPath[file.Path] = file
	}
	if _, ok := byPath["a.txt"]; ok {
		t.Fatalf("requested tab b included active tab a changes: %+v", got.Files)
	}
	if byPath["b.txt"].LatestPrompt != "edit b" {
		t.Fatalf("requested tab b changes = %+v, want b.txt from tab b", got.Files)
	}
	if byPath["b.txt"].CanSessionRevert {
		t.Fatalf("legacy checkpoint must not enable destructive one-click revert: %+v", byPath["b.txt"])
	}
	gotA := app.WorkspaceChanges("a")
	if len(gotA.Files) != 1 || !gotA.Files[0].CanSessionRevert {
		t.Fatalf("verified v2 checkpoint should enable session revert: %+v", gotA.Files)
	}
}

func TestWorkspaceChangesGitStatus(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	orig, _ := os.Getwd()
	defer os.Chdir(orig)

	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	runGit(t, "init")
	runGit(t, "checkout", "-b", "feature/test")
	if err := os.WriteFile("tracked.txt", []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, "add", "tracked.txt")
	if err := os.WriteFile("tracked.txt", []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("untracked.txt", []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := (&App{}).WorkspaceChanges("")
	if !got.GitAvailable {
		t.Fatalf("git unavailable: %s", got.GitErr)
	}
	if got.GitBranch != "feature/test" {
		t.Fatalf("git branch = %q, want feature/test", got.GitBranch)
	}
	byPath := map[string]WorkspaceChangeView{}
	for _, file := range got.Files {
		byPath[file.Path] = file
	}
	if byPath["tracked.txt"].GitStatus == "" {
		t.Fatalf("tracked.txt missing git status: %+v", got.Files)
	}
	if byPath["untracked.txt"].GitStatus != "??" {
		t.Fatalf("untracked.txt = %+v", byPath["untracked.txt"])
	}
}

func TestWorkspaceChangesGitStatusFromRepoSubdirectory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	orig, _ := os.Getwd()
	defer os.Chdir(orig)

	repo := t.TempDir()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	runGit(t, "init")
	if err := os.MkdirAll("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("sub", "tracked.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, "add", filepath.Join("sub", "tracked.txt"))
	if err := os.WriteFile(filepath.Join("sub", "tracked.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("sub", "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("outside.txt", []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Join(repo, "sub")); err != nil {
		t.Fatal(err)
	}

	got := (&App{}).WorkspaceChanges("")
	if !got.GitAvailable {
		t.Fatalf("git unavailable: %s", got.GitErr)
	}
	byPath := map[string]WorkspaceChangeView{}
	for _, file := range got.Files {
		byPath[file.Path] = file
	}
	if byPath["tracked.txt"].GitStatus == "" {
		t.Fatalf("tracked.txt missing git status: %+v", got.Files)
	}
	if byPath["untracked.txt"].GitStatus != "??" {
		t.Fatalf("untracked.txt = %+v", byPath["untracked.txt"])
	}
	if _, ok := byPath["sub/tracked.txt"]; ok {
		t.Fatalf("git status path should be workspace-relative, got %+v", got.Files)
	}
	if _, ok := byPath["outside.txt"]; ok {
		t.Fatalf("changes outside the opened workspace should be hidden: %+v", got.Files)
	}
}

func TestWorkspaceChangesUntrackedDirectoryListsFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	orig, _ := os.Getwd()
	defer os.Chdir(orig)

	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	runGit(t, "init")
	if err := os.MkdirAll(filepath.Join("newdir", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("newdir", "nested", "file.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := (&App{}).WorkspaceChanges("")
	byPath := map[string]WorkspaceChangeView{}
	for _, file := range got.Files {
		byPath[file.Path] = file
	}
	if byPath["newdir/"].GitStatus != "" {
		t.Fatalf("directory should not be listed as a changed file: %+v", got.Files)
	}
	if byPath["newdir/nested/file.txt"].GitStatus != "??" {
		t.Fatalf("untracked file missing from directory: %+v", got.Files)
	}
}

func TestWorkspaceChangesGitBranchDetachedHead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	orig, _ := os.Getwd()
	defer os.Chdir(orig)

	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	runGit(t, "init")
	runGit(t, "config", "user.email", "test@example.com")
	runGit(t, "config", "user.name", "Test User")
	if err := os.WriteFile("tracked.txt", []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, "add", "tracked.txt")
	runGit(t, "commit", "-m", "init")
	short := gitOutput(t, "rev-parse", "--short", "HEAD")
	runGit(t, "checkout", "--detach", "HEAD")

	got := (&App{}).WorkspaceChanges("")
	if !got.GitAvailable {
		t.Fatalf("git unavailable: %s", got.GitErr)
	}
	if got.GitBranch != "@"+short {
		t.Fatalf("git branch = %q, want @%s", got.GitBranch, short)
	}
}

func TestWorkspaceChangeDetailIncludesStagedAndUnstagedChanges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitIn(t, repo, "init")
	runGitIn(t, repo, "config", "user.email", "test@example.com")
	runGitIn(t, repo, "config", "user.name", "Test User")
	path := filepath.Join(repo, "tracked.txt")
	if err := os.WriteFile(path, []byte("v1\nkeep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, repo, "add", "tracked.txt")
	runGitIn(t, repo, "commit", "-m", "initial")
	if err := os.WriteFile(path, []byte("v2\nkeep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, repo, "add", "tracked.txt")
	if err := os.WriteFile(path, []byte("v3\nkeep\nnew\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := &App{tabs: map[string]*WorkspaceTab{"tab": {ID: "tab", WorkspaceRoot: repo}}}
	detail, err := app.WorkspaceChangeDetail("tab", "tracked.txt")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Source != "git" || detail.Diff == nil {
		t.Fatalf("detail = %+v, want git patch", detail)
	}
	if !strings.Contains(*detail.Diff, "-v1") || !strings.Contains(*detail.Diff, "+v3") || strings.Contains(*detail.Diff, "+v2") {
		t.Fatalf("patch should describe HEAD to current worktree, got:\n%s", *detail.Diff)
	}
	if detail.Added != 2 || detail.Removed != 1 {
		t.Fatalf("tallies = +%d/-%d, want +2/-1", detail.Added, detail.Removed)
	}
}

func TestWorkspaceChangeDetailSynthesizesUntrackedFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitIn(t, repo, "init")
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &App{tabs: map[string]*WorkspaceTab{"tab": {ID: "tab", WorkspaceRoot: repo}}}
	detail, err := app.WorkspaceChangeDetail("tab", "new.txt")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Source != "git" || detail.Diff == nil || !strings.Contains(*detail.Diff, "+one") {
		t.Fatalf("untracked detail = %+v", detail)
	}
	if detail.Added != 2 || detail.Removed != 0 {
		t.Fatalf("untracked tallies = +%d/-%d, want +2/-0", detail.Added, detail.Removed)
	}
}

func TestWorkspaceChangeDetailBoundsTrackedPatch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitIn(t, repo, "init")
	runGitIn(t, repo, "config", "user.email", "test@example.com")
	runGitIn(t, repo, "config", "user.name", "Test User")
	path := filepath.Join(repo, "large.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("a", tabcore.WorkspaceChangeDetailLimit+128)), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, repo, "add", "large.txt")
	runGitIn(t, repo, "commit", "-m", "initial")
	if err := os.WriteFile(path, []byte(strings.Repeat("b", tabcore.WorkspaceChangeDetailLimit+128)), 0o644); err != nil {
		t.Fatal(err)
	}

	app := &App{tabs: map[string]*WorkspaceTab{"tab": {ID: "tab", WorkspaceRoot: repo}}}
	detail, err := app.WorkspaceChangeDetail("tab", "large.txt")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Source != "git" || !detail.Truncated || detail.Diff != nil {
		t.Fatalf("large tracked detail = %+v, want bounded git result", detail)
	}
}

func TestWorkspaceChangeDetailBoundsUntrackedFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitIn(t, repo, "init")
	if err := os.WriteFile(filepath.Join(repo, "large.txt"), []byte(strings.Repeat("x", tabcore.WorkspaceChangeDetailLimit+1)), 0o644); err != nil {
		t.Fatal(err)
	}

	app := &App{tabs: map[string]*WorkspaceTab{"tab": {ID: "tab", WorkspaceRoot: repo}}}
	detail, err := app.WorkspaceChangeDetail("tab", "large.txt")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Source != "git" || !detail.Truncated || detail.Diff != nil {
		t.Fatalf("large untracked detail = %+v, want bounded git result", detail)
	}
}

func TestWorkspaceChangeDetailBoundsCheckpointSnapshot(t *testing.T) {
	workspace := t.TempDir()
	sessionDir := t.TempDir()
	sessionPath := filepath.Join(sessionDir, "session.jsonl")
	checkpointDir := strings.TrimSuffix(sessionPath, ".jsonl") + ".ckpt"
	if err := os.MkdirAll(checkpointDir, 0o755); err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat("before", tabcore.WorkspaceChangeDetailLimit/6+1)
	seedCheckpoint(t, checkpointDir, checkpoint.Checkpoint{
		Turn:  0,
		Time:  time.Now(),
		Files: []checkpoint.FileSnap{{Path: filepath.Join(workspace, "large.txt"), Content: &original}},
	})
	if err := os.WriteFile(filepath.Join(workspace, "large.txt"), []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl := control.New(control.Options{
		SessionDir: sessionDir, SessionPath: sessionPath, WorkspaceRoot: workspace, Label: "session",
	})
	app := &App{tabs: map[string]*WorkspaceTab{"tab": {ID: "tab", WorkspaceRoot: workspace, Ctrl: ctrl}}}
	detail, err := app.WorkspaceChangeDetail("tab", "large.txt")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Source != "session" || !detail.Truncated || detail.Diff != nil {
		t.Fatalf("large checkpoint detail = %+v, want bounded session result", detail)
	}
}

func TestWorkspaceChangeDetailFallsBackToRequestedTabCheckpoint(t *testing.T) {
	workspace := t.TempDir()
	sessionDir := t.TempDir()
	sessionPath := filepath.Join(sessionDir, "session.jsonl")
	checkpointDir := strings.TrimSuffix(sessionPath, ".jsonl") + ".ckpt"
	if err := os.MkdirAll(checkpointDir, 0o755); err != nil {
		t.Fatal(err)
	}
	original := "before\n"
	seedCheckpoint(t, checkpointDir, checkpoint.Checkpoint{
		Turn:  0,
		Time:  time.Now(),
		Files: []checkpoint.FileSnap{{Path: filepath.Join(workspace, "file.txt"), Content: &original}},
	})
	if err := os.WriteFile(filepath.Join(workspace, "file.txt"), []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl := control.New(control.Options{
		SessionDir: sessionDir, SessionPath: sessionPath, WorkspaceRoot: workspace, Label: "session",
	})
	app := &App{tabs: map[string]*WorkspaceTab{"tab": {ID: "tab", WorkspaceRoot: workspace, Ctrl: ctrl}}}
	detail, err := app.WorkspaceChangeDetail("tab", "file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Source != "session" || detail.Diff == nil || !strings.Contains(*detail.Diff, "-before") || !strings.Contains(*detail.Diff, "+after") {
		t.Fatalf("checkpoint detail = %+v", detail)
	}
	if _, err := app.WorkspaceChangeDetail("tab", "../outside.txt"); err == nil {
		t.Fatal("WorkspaceChangeDetail accepted a path outside the workspace")
	}
}
