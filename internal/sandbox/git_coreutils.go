package sandbox

import (
	"path/filepath"
	"strings"
)

// WindowsGitCoreutilsDirs returns the existing Git for Windows coreutils
// directories (`<install>\usr\bin`, `<install>\mingw64\bin`) in the same
// discovery priority the shell inventory uses (PATH-derived first, then the
// Git for Windows registry InstallPath, then standard install roots). Only
// directories that actually exist and ship grep.exe are returned, so a caller
// can merge them into a subprocess PATH without re-verifying (tl1976: the
// bash tool's Windows PATH compensation).
//
// registryRoots, lookPath, and exists are injected so the discovery table is
// deterministically testable on any host; production passes
// WindowsRegistryGitInstallRoots(), exec.LookPath, and a path stat. exists
// reports plain existence for both the candidate directory and the grep.exe
// inside it (file or directory — the grep check is what disqualifies a stale
// install root with a partial uninstall).
func WindowsGitCoreutilsDirs(registryRoots []string, lookPath func(string) (string, error), exists func(string) bool) []string {
	var out []string
	seen := map[string]bool{}
	push := func(dir string) {
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		key := strings.ToLower(dir)
		if seen[key] {
			return
		}
		if !exists(dir) || !exists(filepath.Join(dir, "grep.exe")) {
			return
		}
		seen[key] = true
		out = append(out, dir)
	}
	// 1. Derive the install root from a git.exe / git-bash.exe that IS on PATH.
	//    Git for Windows keeps the launcher in <root>\cmd, <root>\bin,
	//    <root>\mingw64\bin, or the root itself (portable layouts), so walk the
	//    binary's directory and its first two ancestors — the same budget
	//    bashCandidatesFromGitBinary uses for bash.exe.
	for _, name := range []string{"git.exe", "git", "git-bash.exe"} {
		if bin, err := lookPath(name); err == nil {
			pushCoreutilsAround(push, bin)
		}
	}
	// 2. Git for Windows registry InstallPath (HKLM and HKCU, native + WOW64).
	for _, root := range registryRoots {
		push(filepath.Join(root, "usr", "bin"))
		push(filepath.Join(root, "mingw64", "bin"))
	}
	// 3. Standard install roots: Program Files, per-user Programs, and the
	//    fixed layouts Scoop and Chocolatey use.
	for _, root := range windowsStandardGitRoots() {
		push(filepath.Join(root, "usr", "bin"))
		push(filepath.Join(root, "mingw64", "bin"))
	}
	return out
}

// pushCoreutilsAround offers the coreutils directories around one located Git
// binary: the binary's own directory when it already is a bin directory
// (usr\bin or mingw64\bin layouts), then usr\bin and mingw64\bin under the
// directory and its first two ancestors.
func pushCoreutilsAround(push func(string), bin string) {
	dir := pathDir(bin)
	for range 3 {
		if dir == "" || dir == "." {
			break
		}
		if strings.EqualFold(pathBase(dir), "bin") {
			push(dir)
		}
		push(filepath.Join(dir, "usr", "bin"))
		push(filepath.Join(dir, "mingw64", "bin"))
		next := pathDir(dir)
		if next == dir {
			break
		}
		dir = next
	}
}

// WindowsRegistryGitInstallRoots exposes the Git for Windows registry
// InstallPath discovery (HKLM and HKCU, native + WOW64) for consumers outside
// this package. Empty off Windows.
func WindowsRegistryGitInstallRoots() []string {
	return windowsRegistryGitRoots()
}
