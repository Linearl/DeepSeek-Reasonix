package builtin

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// swapWindowsPathSeams points the Windows PATH compensation at injected
// discovery results for one test and restores the previous seams afterwards.
func swapWindowsPathSeams(t *testing.T, dirs func() []string, selfCheck func() bool) {
	t.Helper()
	prevDirs, prevCheck := windowsCoreutilsDirs, bashCoreutilsSelfCheck
	windowsCoreutilsDirs = dirs
	if selfCheck != nil {
		bashCoreutilsSelfCheck = selfCheck
	}
	t.Cleanup(func() {
		windowsCoreutilsDirs = prevDirs
		bashCoreutilsSelfCheck = prevCheck
	})
}

// captureSlogWarnings collects slog Warn records for one test.
func captureSlogWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// stubGrepInstall builds a fake Git for Windows install tree with grep.exe in
// both coreutils directories and returns their paths (usr\bin first).
func stubGrepInstall(t *testing.T) (string, string) {
	t.Helper()
	usrBin := filepath.Join(t.TempDir(), "Git", "usr", "bin")
	mingwBin := filepath.Join(t.TempDir(), "Git", "mingw64", "bin")
	for _, dir := range []string{usrBin, mingwBin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "grep.exe"), []byte("stub"), 0o644); err != nil {
			t.Fatalf("write grep stub: %v", err)
		}
	}
	return usrBin, mingwBin
}

// inheritedPathWithoutGit returns a Windows PATH that lacks any Git directory;
// the unique filler keeps the per-PATH probe cache from leaking across tests.
func inheritedPathWithoutGit(t *testing.T) string {
	t.Helper()
	return strings.Join([]string{
		`C:\Windows\System32`,
		`C:\Windows`,
		`C:\Program Files\dotnet`,
		`C:\nonexistent-tl1976-` + t.Name(),
	}, string(os.PathListSeparator))
}

func envPath(t *testing.T, env []string) string {
	t.Helper()
	for _, kv := range env {
		if key, value, ok := strings.Cut(kv, "="); ok && strings.EqualFold(key, "PATH") {
			return value
		}
	}
	t.Fatalf("env has no PATH entry: %v", env)
	return ""
}

func TestBashCommandEnvWindowsMergesCoreutils(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH compensation is Windows-only (listed platform skip)")
	}
	usrBin, mingwBin := stubGrepInstall(t)
	swapWindowsPathSeams(t, func() []string { return []string{usrBin, mingwBin} }, nil)
	inherited := inheritedPathWithoutGit(t)
	t.Setenv("PATH", inherited)
	t.Setenv("REASONIX_TEST_WINPATH_KEEP", "kept")

	env := bashCommandEnv(context.Background())
	got := envPath(t, env)
	parts := strings.Split(got, string(os.PathListSeparator))
	if len(parts) < 2 || parts[0] != usrBin || parts[1] != mingwBin {
		t.Fatalf("coreutils dirs must be prepended in probe order, got %q", got)
	}
	if !strings.Contains(got, `C:\Windows\System32`) {
		t.Fatalf("inherited entries must survive the merge, got %q", got)
	}
	if strings.Count(got, usrBin) != 1 {
		t.Fatalf("probed dir must appear exactly once, got %q", got)
	}
	envJoined := strings.Join(env, "\n")
	if !strings.Contains(envJoined, "REASONIX_TEST_WINPATH_KEEP=kept") {
		t.Fatalf("non-PATH env keys must be preserved:\n%s", envJoined)
	}
}

// 破坏即红①：PATH 含残片条目（`/cmd:` 形态）时不崩、探测回退照常并入。
func TestBashCommandEnvWindowsToleratesPathFragment(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH compensation is Windows-only (listed platform skip)")
	}
	usrBin, _ := stubGrepInstall(t)
	swapWindowsPathSeams(t, func() []string { return []string{usrBin} }, func() bool { return false })
	fragmented := inheritedPathWithoutGit(t) + string(os.PathListSeparator) + "/cmd"
	t.Setenv("PATH", fragmented)

	env := bashCommandEnv(context.Background()) // must not panic
	got := envPath(t, env)
	if !strings.Contains(got, usrBin) {
		t.Fatalf("fallback probe must still repair a fragmented PATH, got %q", got)
	}
	if !strings.Contains(got, "/cmd") {
		t.Fatalf("inherited entries are passed through untouched, got %q", got)
	}
}

// 破坏即红②：无任何 Git 安装时不误加路径、WARN 恰一条、env 原样照常。
func TestBashCommandEnvWindowsNoGitAddsNothingWarnsOnce(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH compensation is Windows-only (listed platform skip)")
	}
	swapWindowsPathSeams(t, func() []string { return nil }, func() bool { return false })
	warns := captureSlogWarnings(t)
	inherited := inheritedPathWithoutGit(t)
	t.Setenv("PATH", inherited)

	env := bashCommandEnv(context.Background())
	if got := envPath(t, env); got != inherited {
		t.Fatalf("without any Git install the PATH must stay untouched:\n got %q\nwant %q", got, inherited)
	}
	if n := strings.Count(warns.String(), "bash coreutils unavailable"); n != 1 {
		t.Fatalf("expected exactly one WARN, got %d:\n%s", n, warns.String())
	}
}

// 破坏即红③：回退探测幂等——已在 PATH 的目录（含大小写/斜杠拼写差）不重复追加。
func TestBashCommandEnvWindowsProbeIdempotent(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH compensation is Windows-only (listed platform skip)")
	}
	dir := t.TempDir()
	usrBin := filepath.Join(dir, "Git", "usr", "bin")
	if err := os.MkdirAll(usrBin, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(usrBin, "grep.exe"), []byte("stub"), 0o644); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	// The probe reports canonical spelling; the inherited PATH uses the same
	// directory with different case and a trailing slash.
	swapWindowsPathSeams(t, func() []string { return []string{usrBin} }, func() bool { return false })
	inherited := `C:\Windows\System32;` + strings.ToLower(usrBin) + string(os.PathListSeparator) + `;c:\nonexistent-tl1976-idem`
	t.Setenv("PATH", inherited)

	env := bashCommandEnv(context.Background())
	got := envPath(t, env)
	if got != inherited {
		t.Fatalf("probe must be idempotent against an already-present dir:\n got %q\nwant %q", got, inherited)
	}
	if n := strings.Count(strings.ToLower(got), strings.ToLower(usrBin)); n != 1 {
		t.Fatalf("coreutils dir must appear exactly once, got %d in %q", n, got)
	}
}

func TestProbeWindowsBashCoreutilsSelfCheckSilentHealthy(t *testing.T) {
	swapWindowsPathSeams(t, func() []string { return nil }, func() bool { return true })
	warns := captureSlogWarnings(t)
	if got := probeWindowsBashCoreutils(`C:\Windows\System32`); got != "" {
		t.Fatalf("self-check pass must add nothing, got %q", got)
	}
	if warns.Len() != 0 {
		t.Fatalf("healthy self-check must stay silent, got:\n%s", warns.String())
	}
}

func TestMergePathListsWindowsNormalization(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PATH normalization dedupe is Windows-only (listed platform skip)")
	}
	sep := string(os.PathListSeparator)
	got := mergePathLists(`C:\A\bin`+sep+`C:\B`, `c:\a\bin\`+sep+`C:\C`+sep+`C:\B`)
	want := strings.Join([]string{`C:\A\bin`, `C:\B`, `C:\C`}, sep)
	if got != want {
		t.Fatalf("mergePathLists = %q, want %q", got, want)
	}
}

func TestPathProvides(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "grep.exe"), []byte("stub"), 0o644); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	sep := string(os.PathListSeparator)
	if !pathProvides(`C:\nowhere`+sep+dir, "grep.exe") {
		t.Fatalf("pathProvides should find grep.exe in %s", dir)
	}
	if pathProvides(`C:\nowhere`, "grep.exe") {
		t.Fatalf("pathProvides must not find grep.exe in an absent dir")
	}
	if pathProvides(dir, "head.exe") {
		t.Fatalf("pathProvides must not invent entries")
	}
}

// tl1976 acceptance 1 (real machine): with a PATH stripped of every Git
// directory, the probe must find the host's actual Git for Windows coreutils
// directories and prepend them — no seams, real discovery.
func TestBashCommandEnvWindowsRealInstallRepair(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH compensation is Windows-only (listed platform skip)")
	}
	inherited := inheritedPathWithoutGit(t)
	t.Setenv("PATH", inherited)

	env := bashCommandEnv(context.Background())
	got := envPath(t, env)
	if got == inherited {
		t.Fatalf("real-install repair added nothing; is Git for Windows installed on this host?")
	}
	if !strings.Contains(strings.ToLower(got), `git\usr\bin`) {
		t.Fatalf("repaired PATH must contain a Git usr\bin directory, got %q", got)
	}
	if !strings.Contains(got, `C:\Windows\System32`) {
		t.Fatalf("inherited entries must survive, got %q", got)
	}
}
