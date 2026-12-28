package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTlPyScriptPath(t *testing.T) {
	home, appdata, isolated := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", appdata)
	t.Setenv("XDG_CONFIG_HOME", appdata)
	t.Setenv("REASONIX_HOME", isolated)
	rel := filepath.Join("skills", "ll-tasklist-management", "tl.py")
	legacy := filepath.Join(appdata, "reasonix", rel)
	if runtime.GOOS == "darwin" {
		legacy = filepath.Join(home, "Library", "Application Support", "reasonix", rel)
	}
	writeScript := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeScript(legacy)
	override := filepath.Join(home, "override.py")
	t.Setenv("REASONIX_TL_PY", " "+override+" ")
	if got := tlPyScriptPath(); got != override {
		t.Fatalf("explicit override: got %q, want %q", got, override)
	}
	t.Setenv("REASONIX_TL_PY", "")
	if got, want := tlPyScriptPath(), filepath.Join(isolated, rel); got != want {
		t.Fatalf("isolated home must not use an existing legacy script: got %q, want %q", got, want)
	}
	t.Setenv("REASONIX_HOME", "")
	if got := tlPyScriptPath(); got != legacy {
		t.Fatalf("OS config install: got %q, want %q", got, legacy)
	}
	if runtime.GOOS != "windows" {
		current := filepath.Join(home, ".reasonix", rel)
		writeScript(current)
		if got := tlPyScriptPath(); got != current {
			t.Fatalf("current install: got %q, want %q", got, current)
		}
	}
}
