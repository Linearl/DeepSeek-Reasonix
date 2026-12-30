package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// tl2573：对话本地链接目标解析的逐态测试。旧探针（ResolveOpenablePathForTab）
// 把缺失/越界/无根/禁止打开全部压成空串，前端无法区分「文件不存在」与
// 「暂时无法确认」；新面必须逐态可区分，且旧面契约不变（见下方回归）。
func TestResolveLocalLinkTargetForTab(t *testing.T) {
	projectRoot := robustTempDir(t)
	if err := os.MkdirAll(filepath.Join(projectRoot, "docs", "task"), 0o755); err != nil {
		t.Fatal(err)
	}
	docFile := filepath.Join(projectRoot, "docs", "task", "notes.md")
	if err := os.WriteFile(docFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyFile := filepath.Join(projectRoot, "docs", "task", "empty.md")
	if err := os.WriteFile(emptyFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	exeFile := filepath.Join(projectRoot, "docs", "task", "run.bat")
	if err := os.WriteFile(exeFile, []byte("echo hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	outsideRoot := robustTempDir(t)
	outsideFile := filepath.Join(outsideRoot, "elsewhere.md")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}

	newApp := func(root string) *App {
		app := NewApp()
		if root != noTabAtAll {
			app.tabs = map[string]*WorkspaceTab{
				"t": {ID: "t", Scope: "project", WorkspaceRoot: root},
			}
			app.activeTabID = "t"
		}
		return app
	}

	cases := []struct {
		name       string
		tabID      string
		root       string
		path       string
		wantStatus string
		wantPath   string
		wantDir    bool
		wantOpen   bool
	}{
		{name: "absolute existing file", tabID: "t", root: projectRoot, path: docFile, wantStatus: "exists", wantPath: docFile, wantOpen: true},
		{name: "absolute existing directory is not openable-as-file but exists", tabID: "t", root: projectRoot, path: filepath.Join(projectRoot, "docs"), wantStatus: "exists", wantPath: filepath.Join(projectRoot, "docs"), wantDir: true, wantOpen: true},
		{name: "zero-byte file counts as existing", tabID: "t", root: projectRoot, path: emptyFile, wantStatus: "exists", wantPath: emptyFile, wantOpen: true},
		{name: "executable target exists but is not openable", tabID: "t", root: projectRoot, path: exeFile, wantStatus: "exists", wantPath: exeFile, wantOpen: false},
		{name: "absolute missing file is missing, not blank", tabID: "t", root: projectRoot, path: filepath.Join(projectRoot, "docs", "ghost.md"), wantStatus: "missing", wantPath: filepath.Join(projectRoot, "docs", "ghost.md")},
		{name: "absolute outside any workspace still resolves", tabID: "t", root: projectRoot, path: outsideFile, wantStatus: "exists", wantPath: outsideFile, wantOpen: true},
		{name: "relative existing resolves against project root", tabID: "t", root: projectRoot, path: filepath.Join("docs", "task", "notes.md"), wantStatus: "exists", wantPath: docFile, wantOpen: true},
		{name: "relative missing is missing with the resolved absolute path", tabID: "t", root: projectRoot, path: filepath.Join("docs", "task", "ghost.md"), wantStatus: "missing", wantPath: filepath.Join(projectRoot, "docs", "task", "ghost.md")},
		{name: "relative escaping the project root is outside", tabID: "t", root: projectRoot, path: filepath.Join("..", filepath.Base(outsideRoot), "elsewhere.md"), wantStatus: "outside"},
		{name: "relative in a global tab has no root", tabID: "t", root: "", path: filepath.Join("docs", "task", "notes.md"), wantStatus: "no-root"},
		{name: "relative with unknown tab has no root", tabID: "ghost-tab", root: projectRoot, path: "docs/task/notes.md", wantStatus: "no-root"},
		{name: "empty path is invalid", tabID: "t", root: projectRoot, path: "   ", wantStatus: "invalid"},
		{name: "unsafe syntax is invalid", tabID: "t", root: projectRoot, path: filepath.Join(projectRoot, "docs", "task", "notes.md") + ":stream", wantStatus: "invalid"},
		{name: "drive-relative garbage is invalid", tabID: "t", root: projectRoot, path: "C:not-absolute", wantStatus: "invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tc.root
			if tc.tabID == "ghost-tab" {
				root = noTabAtAll
			}
			app := newApp(root)
			got := app.ResolveLocalLinkTargetForTab(tc.tabID, tc.path)
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (path=%q tab=%q)", got.Status, tc.wantStatus, tc.path, tc.tabID)
			}
			if got.Path != tc.wantPath {
				t.Fatalf("path = %q, want %q", got.Path, tc.wantPath)
			}
			if got.IsDir != tc.wantDir {
				t.Fatalf("isDir = %v, want %v", got.IsDir, tc.wantDir)
			}
			if got.Openable != tc.wantOpen {
				t.Fatalf("openable = %v, want %v", got.Openable, tc.wantOpen)
			}
		})
	}
}

// 「空返回 ≠ 不存在」破坏即红：missing 必须带解析后的绝对路径，且与 no-root /
// outside / invalid 互不混淆。把其中任一状态压成 missing 或空串都会让本用例红。
func TestResolveLocalLinkTargetForTab_DistinguishesBlankFromMissing(t *testing.T) {
	projectRoot := robustTempDir(t)
	app := NewApp()
	app.tabs = map[string]*WorkspaceTab{"t": {ID: "t", Scope: "project", WorkspaceRoot: projectRoot}}
	app.activeTabID = "t"

	missing := app.ResolveLocalLinkTargetForTab("t", filepath.Join("docs", "ghost.md"))
	if missing.Status != "missing" || missing.Path == "" {
		t.Fatalf("missing relative target must carry status=missing and the resolved path, got %+v", missing)
	}
	noRoot := app.ResolveLocalLinkTargetForTab("t", "")
	if noRoot.Status != "invalid" || noRoot.Path != "" {
		t.Fatalf("blank target must be invalid with no path, got %+v", noRoot)
	}
	globalApp := NewApp()
	globalApp.tabs = map[string]*WorkspaceTab{"g": {ID: "g", Scope: "global", WorkspaceRoot: ""}}
	globalApp.activeTabID = "g"
	noRootRel := globalApp.ResolveLocalLinkTargetForTab("g", "docs/ghost.md")
	if noRootRel.Status != "no-root" {
		t.Fatalf("relative target in a global tab must be no-root (never guessed against cwd), got %+v", noRootRel)
	}
}

// 非 IsNotExist 的 stat 失败（文件名含非法字符 → ERROR_INVALID_NAME 等）必须落到
// unknown，绝不能报成 missing。denied 分支（ERROR_ACCESS_DENIED）无免权限的稳定
// 构造，仅由代码路径保证，列入未验项。
func TestResolveLocalLinkTargetForTab_UnknownStatErrorIsNotMissing(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("构造依赖 Windows 文件名语义")
	}
	app := NewApp()
	systemDir := os.Getenv("SystemRoot")
	if systemDir == "" {
		t.Skip("no SystemRoot")
	}
	got := app.ResolveLocalLinkTargetForTab("t", filepath.Join(systemDir, "not-a-dir<"))
	if got.Status != "unknown" {
		t.Fatalf("a non-NotExist stat failure must be unknown, got %+v", got)
	}
}

// 旧调用契约不变：两个旧探针仍返回 (path, err) 形态，且判定面与新面同源。
func TestResolveOpenablePathForTab_StillSharesResolution(t *testing.T) {
	projectRoot := robustTempDir(t)
	if err := os.MkdirAll(filepath.Join(projectRoot, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	docFile := filepath.Join(projectRoot, "docs", "notes.md")
	if err := os.WriteFile(docFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	exeFile := filepath.Join(projectRoot, "docs", "run.bat")
	if err := os.WriteFile(exeFile, []byte("echo hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	app.tabs = map[string]*WorkspaceTab{"t": {ID: "t", Scope: "project", WorkspaceRoot: projectRoot}}
	app.activeTabID = "t"

	got, err := app.ResolveOpenablePathForTab("t", filepath.Join("docs", "notes.md"))
	if err != nil || got != docFile {
		t.Fatalf("openable probe = (%q, %v), want (%q, nil)", got, err, docFile)
	}
	got, err = app.ResolveRevealablePathForTab("t", exeFile)
	if err != nil || got != exeFile {
		t.Fatalf("reveal probe = (%q, %v), want (%q, nil)", got, err, exeFile)
	}
	got, err = app.ResolveOpenablePathForTab("t", filepath.Join("docs", "run.bat"))
	if err != nil || got != "" {
		t.Fatalf("openable probe on executable = (%q, %v), want (\"\", nil)", got, err)
	}
	got, err = app.ResolveOpenablePathForTab("t", filepath.Join("docs", "ghost.md"))
	if err != nil || got != "" {
		t.Fatalf("openable probe on missing = (%q, %v), want (\"\", nil)", got, err)
	}
}
