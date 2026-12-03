package builtin

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"reasonix/internal/proc"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
)

// Windows PATH compensation (tl1976). The bash tool inherits the Reasonix
// process environment verbatim; a process launched by the crash-restart
// launcher may carry a PATH without the Git for Windows coreutils directories,
// and a non-login `bash -c` never sources /etc/profile to add them — so
// grep/head/ls resolve to 127 for the whole process lifetime. This file probes
// the known Git for Windows install locations and prepends the missing
// coreutils directories to the bash tool's subprocess PATH:
//
//   - a stat scan of the same discovery routes the shell inventory uses
//     (PATH-derived git.exe, registry InstallPath, standard install roots);
//   - a shell-level self-check (`bash -c "command -v grep"`) as the
//     confirmation step when no grep.exe is findable anywhere, so the failure
//     state is logged instead of silent (one WARN per process per PATH);
//   - idempotent merging: a directory already on PATH — in any casing, slash
//     style, or trailing-slash spelling — is never appended twice.
//
// Deliberately out of scope: changing shell selection (sandbox.Shell), login
// shell probing on Windows, and repairing a broken inherited PATH (a fragment
// entry like "/cmd" is passed through untouched; probing repairs what is
// missing rather than rewriting what the launcher inherited).

// windowsCoreutilsDirs is a test seam over sandbox.WindowsGitCoreutilsDirs.
var windowsCoreutilsDirs = func() []string {
	return sandbox.WindowsGitCoreutilsDirs(sandbox.WindowsRegistryGitInstallRoots(), exec.LookPath, pathExists)
}

// bashCoreutilsSelfCheck is a test seam over the shell-level grep check. Only
// reached when neither the inherited PATH nor any known install root provides
// grep.exe, so healthy hosts never pay a shell spawn.
var bashCoreutilsSelfCheck = defaultBashCoreutilsSelfCheck

// bashSelfCheckTimeout bounds the confirmatory `bash -c "command -v grep"`:
// a real Git for Windows bash cold start measured 2.4-3.7s under load
// (see sandbox.shellProbeBashTimeout), so 10s keeps ~2.7x headroom.
const bashSelfCheckTimeout = 10 * time.Second

var (
	winCoreMu    sync.Mutex
	winCoreCache = map[string]string{} // inherited PATH -> coreutils dirs to prepend ("" = nothing)
)

// windowsBashCoreutilsPath returns the Git for Windows coreutils directories
// missing from currentPath, joined with the platform PATH separator, or "".
// Results are memoized per inherited PATH so a stable process environment
// probes — and warns — exactly once, while tests injecting different PATH
// values stay independent.
func windowsBashCoreutilsPath(currentPath string) string {
	winCoreMu.Lock()
	defer winCoreMu.Unlock()
	if v, ok := winCoreCache[currentPath]; ok {
		return v
	}
	v := probeWindowsBashCoreutils(currentPath)
	winCoreCache[currentPath] = v
	return v
}

// probeWindowsBashCoreutils classifies the inherited PATH against the known
// Git for Windows install locations and returns what should be prepended.
func probeWindowsBashCoreutils(currentPath string) string {
	if pathProvides(currentPath, "grep.exe") {
		// Coreutils are reachable through the inherited PATH: healthy, silent.
		return ""
	}
	candidates := windowsCoreutilsDirs()
	if len(candidates) == 0 && bashCoreutilsSelfCheck() {
		// The shell itself can still resolve grep (e.g. a POSIX-form PATH entry
		// the Windows-side scan cannot see): healthy, silent.
		return ""
	}
	slog.Warn("bash coreutils unavailable",
		"reason", "PATH lacks Git usr/bin",
		"source", "process env",
		"git_on_path", pathProvides(currentPath, "git.exe"),
		"path_entries", len(filepath.SplitList(currentPath)),
		"repair_candidates", len(candidates),
		"repair_applied", len(candidates) > 0)
	return strings.Join(candidates, string(os.PathListSeparator))
}

// defaultBashCoreutilsSelfCheck runs the authoritative shell-level check the
// stat scan cannot make: `bash -c "command -v grep"` under the resolved bash.
func defaultBashCoreutilsSelfCheck() bool {
	sh := sandbox.ResolveShell("", "", nil)
	if sh.Kind != sandbox.ShellBash {
		return false
	}
	path := sh.Path
	if path == "" {
		path = sh.Kind.String()
	}
	ctx, cancel := context.WithTimeout(context.Background(), bashSelfCheckTimeout)
	defer cancel()
	cmd := proc.CommandContext(ctx, path, "-c", "command -v grep")
	cmd.Env = secrets.ProcessEnv()
	cmd.Stdin = strings.NewReader("")
	proc.HideWindow(cmd)
	out, err := cmd.CombinedOutput()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// pathProvides reports whether name resolves through the given PATH string
// (scanned directly so tests can inject paths without touching the process
// environment used by exec.LookPath).
func pathProvides(pathList, name string) bool {
	for _, part := range filepath.SplitList(pathList) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if isRegularFilePath(filepath.Join(part, name)) {
			return true
		}
	}
	return false
}

// pathExists reports whether any filesystem entry exists at path (the probe
// must accept both directories and the grep.exe file inside them).
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func isRegularFilePath(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// windowsBashPathEnabled reports whether the Windows PATH compensation applies
// (runtime-gated so the decision stays visible in one place).
func windowsBashPathEnabled() bool {
	return runtime.GOOS == "windows"
}
