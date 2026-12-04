package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// external_opener_binds_test.go 承载原 external_opener_test.go 中面向 App
// 方法与 SaveLocalPathAs 复制逻辑的测试（tl1942 批次A：绑定壳与保存逻辑留
// main，纯 opener 域测试随 internal/desktop/open）。

func TestSetPreferredExternalOpenerRejectsRendererCommands(t *testing.T) {
	app := NewApp()
	for _, id := range []string{"", "../../bin/sh", "vscode; rm -rf /"} {
		if err := app.SetPreferredExternalOpener(id); err == nil {
			t.Fatalf("SetPreferredExternalOpener(%q) unexpectedly succeeded", id)
		}
	}
}

func TestExternalOpenerWorkspaceCapabilityUsesTheTabDirectoryNotScope(t *testing.T) {
	projectRoot := t.TempDir()
	globalRoot := t.TempDir()
	missingRoot := filepath.Join(t.TempDir(), "missing")
	fileRoot := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(fileRoot, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}

	app := NewApp()
	app.tabs = map[string]*WorkspaceTab{
		"project": {ID: "project", Scope: "project", WorkspaceRoot: projectRoot},
		"global":  {ID: "global", Scope: "global", WorkspaceRoot: globalRoot},
		"missing": {ID: "missing", Scope: "project", WorkspaceRoot: missingRoot},
		"file":    {ID: "file", Scope: "global", WorkspaceRoot: fileRoot},
		"empty":   {ID: "empty", Scope: "global"},
	}

	for _, tabID := range []string{"project", "global"} {
		if _, err := app.externalOpenerWorkspacePathForTab(tabID); err != nil {
			t.Errorf("externalOpenerWorkspacePathForTab(%q) = %v, want available", tabID, err)
		}
	}
	for _, tabID := range []string{"missing", "file", "empty", "unknown"} {
		if _, err := app.externalOpenerWorkspacePathForTab(tabID); err == nil {
			t.Errorf("externalOpenerWorkspacePathForTab(%q) succeeded, want unavailable", tabID)
		}
	}
}

func TestExternalOpenersForGlobalTabReportsWorkspaceCapability(t *testing.T) {
	app := NewApp()
	app.tabs = map[string]*WorkspaceTab{
		"global": {ID: "global", Scope: "global", WorkspaceRoot: t.TempDir()},
	}
	view := app.ExternalOpenersForTab("global")
	if !view.WorkspaceOpenable {
		t.Fatal("ExternalOpenersForTab(global) workspaceOpenable = false, want true")
	}
	if view.Openers == nil {
		t.Fatal("ExternalOpenersForTab(global) openers = nil, want a Wails-safe array")
	}
	unavailable := app.ExternalOpenersForTab("unknown")
	if unavailable.WorkspaceOpenable || unavailable.Openers == nil {
		t.Fatalf("ExternalOpenersForTab(unknown) = %+v, want unavailable with an empty Wails-safe array", unavailable)
	}
}

func TestLocalSaveDestinationIsSourceDetectsFilesystemAliases(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "Readme.md")
	if err := os.WriteFile(source, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}

	hardLink := filepath.Join(dir, "readme-hardlink.md")
	if err := os.Link(source, hardLink); err != nil {
		t.Fatalf("create hard link: %v", err)
	}
	if same, err := localSaveDestinationIsSource(info, hardLink); err != nil || !same {
		t.Fatalf("hard-link alias = (%v, %v), want (true, nil)", same, err)
	}

	symlink := filepath.Join(dir, "readme-symlink.md")
	if err := os.Symlink(source, symlink); err == nil {
		if same, err := localSaveDestinationIsSource(info, symlink); err != nil || !same {
			t.Fatalf("symlink alias = (%v, %v), want (true, nil)", same, err)
		}
	}

	missing := filepath.Join(dir, "new-copy.md")
	if same, err := localSaveDestinationIsSource(info, missing); err != nil || same {
		t.Fatalf("missing destination = (%v, %v), want (false, nil)", same, err)
	}
}

func TestCopyLocalPathAsRejectsAliasWithoutChangingSource(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.md")
	alias := filepath.Join(dir, "alias.md")
	content := []byte("source content")
	if err := os.WriteFile(source, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(source, alias); err != nil {
		t.Fatalf("create hard link: %v", err)
	}
	if err := copyLocalPathAs(source, alias); err == nil {
		t.Fatal("copyLocalPathAs(alias) succeeded, want same-source error")
	}
	if got, err := os.ReadFile(source); err != nil || !reflect.DeepEqual(got, content) {
		t.Fatalf("source after rejected alias copy = (%q, %v), want original content", got, err)
	}
}

func TestCopyLocalPathAsReplacesDestinationWithoutChangingSource(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.md")
	target := filepath.Join(dir, "target.md")
	sourceContent := []byte("source content")
	if err := os.WriteFile(source, sourceContent, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old destination"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyLocalPathAs(source, target); err != nil {
		t.Fatalf("copyLocalPathAs = %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || !reflect.DeepEqual(got, sourceContent) {
		t.Fatalf("destination after copy = (%q, %v), want source content", got, err)
	}
	if got, err := os.ReadFile(source); err != nil || !reflect.DeepEqual(got, sourceContent) {
		t.Fatalf("source after copy = (%q, %v), want unchanged source", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".target.md.reasonix-copy-") {
			t.Fatalf("temporary copy was not cleaned up: %s", entry.Name())
		}
	}
}
