package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// open_local_path_binds_test.go 承载原 open_local_path_test.go 中面向
// App.OpenLocalPath 绑定壳的拒绝路径用例（tl1942 批次A：壳留 main，测试跟随壳）。

func TestOpenLocalPathRejectsMissingFile(t *testing.T) {
	a := &App{}
	missing := filepath.Join(t.TempDir(), "does-not-exist.md")
	if err := a.OpenLocalPath(missing); err == nil {
		t.Fatal("OpenLocalPath on a missing path succeeded, want error")
	}
}

func TestOpenLocalPathRejectsRelativeAndEmpty(t *testing.T) {
	a := &App{}
	if err := a.OpenLocalPath(""); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("OpenLocalPath(\"\") err = %v, want os.ErrInvalid", err)
	}
	if err := a.OpenLocalPath("relative.md"); err == nil {
		t.Fatal("OpenLocalPath(relative) succeeded, want error")
	}
}

func TestOpenLocalPathRejectsExecutable(t *testing.T) {
	a := &App{}
	dir := t.TempDir()
	script := filepath.Join(dir, "clicked.bat")
	if err := os.WriteFile(script, []byte("@echo off"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenLocalPath(script); err == nil || !strings.Contains(err.Error(), "executable") {
		t.Fatalf("OpenLocalPath(.bat) err = %v, want executable refusal", err)
	}
}
