package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// stubCoreutilsRoot builds a fake Git for Windows install tree whose coreutils
// directories contain grep.exe. Directories listed in skip are left absent.
func stubCoreutilsRoot(t *testing.T, root string, skip ...string) (usrBin, mingwBin string) {
	t.Helper()
	usrBin = filepath.Join(root, "usr", "bin")
	mingwBin = filepath.Join(root, "mingw64", "bin")
	for _, dir := range []string{usrBin, mingwBin} {
		// skip names the coreutils flavor ("usr", "mingw64"), not the shared
		// leaf "bin".
		if slices.Contains(skip, filepath.Base(filepath.Dir(dir))) {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "grep.exe"), []byte("stub"), 0o644); err != nil {
			t.Fatalf("write grep stub: %v", err)
		}
	}
	return usrBin, mingwBin
}

// pathExistsOnDisk mirrors the production callback: plain existence for both
// directories and the grep.exe file inside them.
func pathExistsOnDisk(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// clearStandardRootEnv empties every env var windowsStandardGitRoots reads so
// tests asserting exact outputs never pick up the real machine's Git install.
func clearStandardRootEnv(t *testing.T) {
	t.Helper()
	for _, env := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)", "LOCALAPPDATA", "ProgramData", "USERPROFILE"} {
		t.Setenv(env, "")
	}
}

func TestWindowsGitCoreutilsDirsFromGitBinary(t *testing.T) {
	clearStandardRootEnv(t)
	root := t.TempDir()
	usrBin, mingwBin := stubCoreutilsRoot(t, root)
	lookPath := func(name string) (string, error) {
		if name == "git.exe" {
			return filepath.Join(root, "cmd", "git.exe"), nil
		}
		return "", os.ErrNotExist
	}
	got := WindowsGitCoreutilsDirs(nil, lookPath, pathExistsOnDisk)
	want := []string{usrBin, mingwBin}
	if !slices.Equal(got, want) {
		t.Fatalf("WindowsGitCoreutilsDirs = %v, want %v", got, want)
	}
}

func TestWindowsGitCoreutilsDirsBinaryInBin(t *testing.T) {
	clearStandardRootEnv(t)
	root := t.TempDir()
	usrBin, _ := stubCoreutilsRoot(t, root)
	// A binary living directly in usr\bin maps that directory back as a candidate.
	lookPath := func(string) (string, error) { return filepath.Join(usrBin, "git.exe"), nil }
	got := WindowsGitCoreutilsDirs(nil, lookPath, pathExistsOnDisk)
	if !slices.Contains(got, usrBin) {
		t.Fatalf("a bin-directory binary must map its own dir, got %v", got)
	}
}

func TestWindowsGitCoreutilsDirsRegistryRoots(t *testing.T) {
	clearStandardRootEnv(t)
	root := t.TempDir()
	usrBin, mingwBin := stubCoreutilsRoot(t, root)
	got := WindowsGitCoreutilsDirs([]string{root}, func(string) (string, error) { return "", os.ErrNotExist }, pathExistsOnDisk)
	want := []string{usrBin, mingwBin}
	if !slices.Equal(got, want) {
		t.Fatalf("WindowsGitCoreutilsDirs = %v, want %v", got, want)
	}
}

func TestWindowsGitCoreutilsDirsStandardRoots(t *testing.T) {
	// windowsStandardGitRoots probes <ProgramFiles>\Git, so the stub install
	// tree must live one "Git" level below the injected env value.
	programFiles := t.TempDir()
	usrBin, mingwBin := stubCoreutilsRoot(t, filepath.Join(programFiles, "Git"))
	t.Setenv("ProgramFiles", programFiles)
	t.Setenv("ProgramW6432", "")
	t.Setenv("ProgramFiles(x86)", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("ProgramData", "")
	t.Setenv("USERPROFILE", "")
	got := WindowsGitCoreutilsDirs(nil, func(string) (string, error) { return "", os.ErrNotExist }, pathExistsOnDisk)
	want := []string{usrBin, mingwBin}
	if !slices.Equal(got, want) {
		t.Fatalf("WindowsGitCoreutilsDirs = %v, want %v", got, want)
	}
}

func TestWindowsGitCoreutilsDirsFiltersPartialInstalls(t *testing.T) {
	programFiles := t.TempDir()
	usrBin, _ := stubCoreutilsRoot(t, filepath.Join(programFiles, "Git"), "mingw64") // mingw64\bin absent entirely
	stale := filepath.Join(t.TempDir(), "stale")                                     // exists but ships no grep.exe
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Setenv("ProgramFiles", programFiles)
	t.Setenv("ProgramW6432", "")
	t.Setenv("ProgramFiles(x86)", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("ProgramData", "")
	t.Setenv("USERPROFILE", "")
	got := WindowsGitCoreutilsDirs([]string{stale}, func(string) (string, error) { return "", os.ErrNotExist }, pathExistsOnDisk)
	want := []string{usrBin}
	if !slices.Equal(got, want) {
		t.Fatalf("partial installs must be filtered, got %v want %v", got, want)
	}
}

func TestWindowsGitCoreutilsDirsDedupesRoutes(t *testing.T) {
	clearStandardRootEnv(t)
	root := t.TempDir()
	usrBin, mingwBin := stubCoreutilsRoot(t, root)
	// The same install is reachable through both the PATH-derived git.exe and
	// the registry root; each directory must appear exactly once.
	lookPath := func(name string) (string, error) {
		if name == "git" {
			return filepath.Join(root, "cmd", "git"), nil
		}
		return "", os.ErrNotExist
	}
	got := WindowsGitCoreutilsDirs([]string{root}, lookPath, pathExistsOnDisk)
	want := []string{usrBin, mingwBin}
	if !slices.Equal(got, want) {
		t.Fatalf("routes must dedupe, got %v want %v", got, want)
	}
}
