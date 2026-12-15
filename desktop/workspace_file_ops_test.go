package main

import (
	"errors"
	"os"
	"path/filepath"
	ws "reasonix/desktop/internal/desktop/workspace"
	"strings"
	"testing"

	"reasonix/internal/control"
)

func newFileOpsTestApp(t *testing.T) (*App, string) {
	t.Helper()
	root := robustTempDir(t)
	app := &App{tabs: map[string]*WorkspaceTab{
		"tab": {ID: "tab", Scope: "project", WorkspaceRoot: root},
	}}
	return app, root
}

func writeFileOpsFixture(t *testing.T, root, rel string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRenameWorkspaceEntryForTab(t *testing.T) {
	app, root := newFileOpsTestApp(t)
	old := writeFileOpsFixture(t, root, "notes/old-name.txt")

	newRel, err := app.RenameWorkspaceEntryForTab("tab", "notes/old-name.txt", "new-name.txt")
	if err != nil {
		t.Fatalf("RenameWorkspaceEntryForTab: %v", err)
	}
	if newRel != "notes/new-name.txt" {
		t.Fatalf("new rel = %q, want notes/new-name.txt", newRel)
	}
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatalf("old path still present: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "notes", "new-name.txt")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}

	// Trailing-slash dir paths from the panel tree rename the directory.
	if err := os.MkdirAll(filepath.Join(root, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := app.RenameWorkspaceEntryForTab("tab", "folder/", "renamed"); err != nil {
		t.Fatalf("dir rename: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "renamed")); err != nil {
		t.Fatalf("renamed dir missing: %v", err)
	}

	// Case-only rename on case-insensitive filesystems, plain duplicate on
	// case-sensitive ones: either way the result must exist under the new
	// spelling when the target spelling was free.
	if _, err := app.RenameWorkspaceEntryForTab("tab", "notes/new-name.txt", "OTHER.txt"); err != nil {
		t.Fatalf("case rename: %v", err)
	}
}

func TestRenameWorkspaceEntryRejections(t *testing.T) {
	app, root := newFileOpsTestApp(t)
	writeFileOpsFixture(t, root, "a.txt")
	writeFileOpsFixture(t, root, "b.txt")

	cases := []struct {
		label string
		rel   string
		name  string
	}{
		{"empty name", "a.txt", "  "},
		{"dot name", "a.txt", "."},
		{"dotdot name", "a.txt", ".."},
		{"separator", "a.txt", `sub\x`},
		{"unix separator", "a.txt", "sub/x"},
		{"collision", "a.txt", "b.txt"},
		{"missing source", "gone.txt", "x.txt"},
		{"path escape", "../outside.txt", "x.txt"},
	}
	for _, tc := range cases {
		if _, err := app.RenameWorkspaceEntryForTab("tab", tc.rel, tc.name); err == nil {
			t.Fatalf("%s: rename accepted", tc.label)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("rejected rename damaged the source: %v", err)
	}
}

func TestTrashWorkspaceEntriesForTabGoesThroughPlatformTrash(t *testing.T) {
	app, root := newFileOpsTestApp(t)
	fileA := writeFileOpsFixture(t, root, "a.txt")
	dirB := filepath.Join(root, "sub")
	writeFileOpsFixture(t, root, "sub/b.txt")

	var platformCalls [][]string
	previous := ws.WorkspaceTrashPlatform
	ws.WorkspaceTrashPlatform = func(paths []string) error {
		clone := append([]string(nil), paths...)
		platformCalls = append(platformCalls, clone)
		return nil
	}
	t.Cleanup(func() { ws.WorkspaceTrashPlatform = previous })

	res := app.TrashWorkspaceEntriesForTab("tab", []string{"a.txt", "sub/", "missing.txt"})
	if len(platformCalls) != 1 {
		t.Fatalf("platform trash calls = %d, want exactly one batch call", len(platformCalls))
	}
	wantPaths := []string{fileA, dirB}
	if len(platformCalls[0]) != len(wantPaths) {
		t.Fatalf("batch paths = %v, want %v", platformCalls[0], wantPaths)
	}
	for i, want := range wantPaths {
		if platformCalls[0][i] != want {
			t.Fatalf("batch path[%d] = %q, want %q", i, platformCalls[0][i], want)
		}
	}
	if len(res.Succeeded) != 2 || len(res.Failed) != 1 || res.Failed[0].Path != "missing.txt" {
		t.Fatalf("result = %+v, want two succeeded and missing.txt failed", res)
	}
	// The spy does not delete: entries must still be on disk, proving the
	// panel trash path performs no self-managed removal.
	if _, err := os.Lstat(fileA); err != nil {
		t.Fatalf("trash path removed the file outside the platform API: %v", err)
	}
	if _, err := os.Lstat(dirB); err != nil {
		t.Fatalf("trash path removed the dir outside the platform API: %v", err)
	}
}

func TestTrashWorkspaceEntriesReportsPlatformFailurePerEntry(t *testing.T) {
	app, root := newFileOpsTestApp(t)
	writeFileOpsFixture(t, root, "a.txt")
	previous := ws.WorkspaceTrashPlatform
	ws.WorkspaceTrashPlatform = func([]string) error { return errors.New("platform refused") }
	t.Cleanup(func() { ws.WorkspaceTrashPlatform = previous })

	res := app.TrashWorkspaceEntriesForTab("tab", []string{"a.txt"})
	if len(res.Succeeded) != 0 || len(res.Failed) != 1 || res.Failed[0].Path != "a.txt" {
		t.Fatalf("result = %+v, want a.txt failed", res)
	}
	if !strings.Contains(res.Failed[0].Err, "platform refused") {
		t.Fatalf("failure detail lost: %+v", res.Failed[0])
	}
}

func TestDeleteWorkspaceEntriesPermanentForTab(t *testing.T) {
	app, root := newFileOpsTestApp(t)
	fileA := writeFileOpsFixture(t, root, "a.txt")
	dirB := filepath.Join(root, "sub")
	writeFileOpsFixture(t, root, "sub/deep/b.txt")

	res := app.DeleteWorkspaceEntriesPermanentForTab("tab", []string{"a.txt", "sub/", "missing.txt"})
	if len(res.Succeeded) != 2 || len(res.Failed) != 1 {
		t.Fatalf("result = %+v, want two succeeded one failed", res)
	}
	if _, err := os.Lstat(fileA); !os.IsNotExist(err) {
		t.Fatalf("permanent delete left a.txt: %v", err)
	}
	if _, err := os.Lstat(dirB); !os.IsNotExist(err) {
		t.Fatalf("permanent delete left dir: %v", err)
	}
}

func TestWorkspaceEntryOpsRejectExternalFolderRef(t *testing.T) {
	external := filepath.Join(robustTempDir(t), "external")
	if err := os.MkdirAll(filepath.Join(external, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctrl := &control.Controller{}
	token, _, err := ctrl.RegisterExternalFolderRef(external)
	if err != nil {
		t.Fatalf("RegisterExternalFolderRef: %v", err)
	}
	app := &App{tabs: map[string]*WorkspaceTab{
		"tab": {ID: "tab", Scope: "project", WorkspaceRoot: robustTempDir(t), Ctrl: ctrl},
	}}

	rel := token + "/src/keep.txt"
	if _, err := app.RenameWorkspaceEntryForTab("tab", rel, "moved.txt"); err == nil {
		t.Fatal("rename accepted an external folder ref")
	}
	if res := app.TrashWorkspaceEntriesForTab("tab", []string{rel}); len(res.Failed) != 1 {
		t.Fatalf("trash accepted an external folder ref: %+v", res)
	}
	if res := app.DeleteWorkspaceEntriesPermanentForTab("tab", []string{rel}); len(res.Failed) != 1 {
		t.Fatalf("permanent delete accepted an external folder ref: %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(external, "src")); err != nil {
		t.Fatalf("external folder was damaged: %v", err)
	}
}

// TestTrashPlatformFilesUseNativeTrashAPI pins the task-855 iron rule at the
// source level: the platform trash files implement recycle-bin deletion via
// the OS APIs (SHFileOperationW / trashItemAtURL / gio trash) and never fall
// back to direct removal.
func TestTrashPlatformFilesUseNativeTrashAPI(t *testing.T) {
	markers := map[string][]string{
		// tl2066 预存红随件：trash 平台族已整迁 internal/desktop/workspace（tl2013 W1），
		// 守卫路径随迁（855 铁律钉面不变）。
		"internal/desktop/workspace/workspace_trash_windows.go": {"SHFileOperationW", "fofAllowUndo"},
		"internal/desktop/workspace/workspace_trash_darwin.m":   {"trashItemAtURL"},
		"internal/desktop/workspace/workspace_trash_linux.go":   {"gio", "trash"},
	}
	for name, wants := range markers {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		text := string(body)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s lost the native trash marker %q", name, want)
			}
		}
		for _, ban := range []string{"os.RemoveAll", "os.Remove(", "os.Rename("} {
			if strings.Contains(text, ban) {
				t.Fatalf("%s must not self-delete via %s", name, ban)
			}
		}
	}
}

// tl2214 R2 break-to-red: @D:\ (and @D:\1.workspace\ , a pasted absolute
// directory outside the workspace root) must return a non-empty directory
// listing from ListDirForTab instead of the empty slice the workspace-only
// branch produced (workspacePathForBase rejects out-of-root absolute paths with
// os.ErrPermission and the caller swallowed the error to []DirEntry{}). Remove
// the externalDirListPath/listExternalDirEntries wiring in ListDirForTab and
// every assertion below goes red — the R2 定案 case is "查询失败静默吞+路径
// 解析落空" (candidate ①+③), not candidate ②.
func TestListDirForTabExternalAbsolutePathReturnsDirectoryListing(t *testing.T) {
	// A real directory outside any workspace root, shaped like the user's
	// @D:\1.workspace\ case: drive-anchored absolute, trailing separator.
	outside := robustTempDir(t)
	for _, name := range []string{"alpha.txt", "beta.md", "Gamma"} {
		if err := os.WriteFile(filepath.Join(outside, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Noise the panel rule must hide (same as the workspace tree).
	if err := os.WriteFile(filepath.Join(outside, "Thumbs.db"), []byte("noise"), 0o644); err != nil {
		t.Fatal(err)
	}

	app, _ := newFileOpsTestApp(t)

	// The trailing-separator form the @D:\ / @D:\1.workspace\ family lands in.
	withSep := outside + string(filepath.Separator)
	for _, rel := range []string{withSep, outside} {
		got := app.ListDirForTab("tab", rel)
		if len(got) == 0 {
			t.Fatalf("ListDirForTab(%q) = empty, want the external directory's entries (tl2214 R2 break-to-red)", rel)
		}
		seen := map[string]bool{}
		for _, e := range got {
			seen[e.Name] = true
			// Picked entries must carry the real absolute path so the resolve
			// side (outsideRootPathRef) accepts the same shape on submit.
			if e.Path == "" {
				t.Errorf("ListDirForTab(%q) entry %q has empty Path, want the absolute location", rel, e.Name)
			}
		}
		for _, want := range []string{"alpha.txt", "beta.md", "Gamma", "sub"} {
			if !seen[want] {
				t.Errorf("ListDirForTab(%q) missing %q, got %v", rel, want, seen)
			}
		}
		if seen["Thumbs.db"] {
			t.Errorf("ListDirForTab(%q) must hide panel noise Thumbs.db, got %v", rel, seen)
		}
	}

	// Windows drive-root form (the literal @D:\ case): only exercised where a
	// drive root exists and is listable; the temp-dir case above is the
	// portable stand-in and already proves the mechanism.
	if drives := listableDriveRoots(); len(drives) > 0 {
		got := app.ListDirForTab("tab", drives[0]+string(filepath.Separator))
		if len(got) == 0 {
			t.Fatalf("ListDirForTab(%q) = empty, want the drive-root listing (tl2214 R2 break-to-red)", drives[0])
		}
		if len(got) > maxDirListEntries {
			t.Fatalf("ListDirForTab(%q) = %d entries, want ≤ %d (③A 口径)", drives[0], len(got), maxDirListEntries)
		}
	}

	// ④ zero-change guard: a bare name keeps the existing workspace-only
	// search (SearchFileRefsForTab), never the external listing.
	got := app.SearchFileRefsForTab("tab", "alpha")
	for _, e := range got {
		if strings.HasPrefix(e.Path, outside) {
			t.Fatalf("bare-name search leaked an external listing: %+v", e)
		}
	}
}

// ④ 维持现状 guard: @foo (bare name, no path shape) must not trip the external
// listing branch. externalDirListPath is the single shape gate both surfaces
// consult; if it starts accepting bare names this test goes red.
func TestExternalDirListPathRejectsBareNamesAndWorkspaceRelative(t *testing.T) {
	for _, tok := range []string{"foo", "my-file.txt", "docs/README.md", "", "D:", `\srv\share`, "//srv/share"} {
		if got := externalDirListPath(tok); got != "" {
			t.Errorf("externalDirListPath(%q) = %q, want empty (④ bare/relative/UNC must not list externally)", tok, got)
		}
	}
	for _, tok := range []string{`D:\`, `D:/`, `C:\dir\sub`, `C:/dir/sub`} {
		if got := externalDirListPath(tok); got == "" {
			t.Errorf("externalDirListPath(%q) = empty, want a cleaned absolute location", tok)
		}
	}
}

// jsonLogPath renders a filesystem path the way the capture handler's JSON
// encoder does (every backslash escaped), so a Windows path can be matched
// against the captured log text.
func jsonLogPath(path string) string {
	return strings.ReplaceAll(filepath.Clean(path), `\`, `\\`)
}

// tl2214 R2 observability. The 0820 board pass could not tell which side was
// broken because desktop.log had zero "ref" hits: the external branch carried
// no log line, so "empty @-menu" and "branch never reached" looked identical.
// Both outcomes must now leave a "@ref" line in the default slog — success with
// path and count, failure with the path — so an empty menu is explainable from
// the log. Remove either slog call in ListDirForTab and the matching assertion
// goes red.
func TestListDirForTabExternalAbsolutePathEmitsRefLog(t *testing.T) {
	outside := robustTempDir(t)
	if err := os.WriteFile(filepath.Join(outside, "alpha.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, _ := newFileOpsTestApp(t)

	logs := captureSlog(t)
	if got := app.ListDirForTab("tab", outside); len(got) == 0 {
		t.Fatalf("ListDirForTab(%q) = empty, want the external directory's entries", outside)
	}
	if out := logs.String(); !strings.Contains(out, "desktop: @ref external dir listed") || !strings.Contains(out, jsonLogPath(outside)) {
		t.Fatalf("successful external listing left no \"@ref external dir listed\" line for %q; log:\n%s", outside, out)
	}

	missing := filepath.Join(outside, "no-such-dir")
	logs.Reset()
	if got := app.ListDirForTab("tab", missing); len(got) != 0 {
		t.Fatalf("ListDirForTab(%q) = %d entries, want none for a missing directory", missing, len(got))
	}
	if out := logs.String(); !strings.Contains(out, "desktop: @ref external dir list failed") || !strings.Contains(out, jsonLogPath(missing)) {
		t.Fatalf("failed external listing left no \"@ref external dir list failed\" line for %q; log:\n%s", missing, out)
	}
}

// listableDriveRoots returns drive-root paths that currently exist and are
// readable, for the drive-root sub-case of the break-to-red test. Empty on
// machines without a readable drive root; the temp-dir case still covers the
// mechanism.
func listableDriveRoots() []string {
	var out []string
	for _, d := range []string{"C:\\", "D:\\", "E:\\"} {
		if es, err := os.ReadDir(d); err == nil && len(es) > 0 {
			out = append(out, strings.TrimRight(d, string(filepath.Separator)))
		}
	}
	return out
}
