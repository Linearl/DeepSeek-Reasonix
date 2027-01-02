package hook

import (
	"context"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/sandbox"
)

func TestWindowsPOSIXShellInvocationPreservesQuotedScript(t *testing.T) {
	command := `sh -c '[ -n "${CLAUDE_PLUGIN_ROOT:-}" ] || { echo "plugin root missing" >&2; exit 1; }'`
	wantShell := `C:\Program Files\Git\bin\bash.exe`
	gotShell, gotArgs, matched, err := windowsPOSIXShellInvocationWith(command, func() (string, error) {
		return wantShell, nil
	})
	if err != nil || !matched {
		t.Fatalf("explicit sh command matched=%v err=%v", matched, err)
	}
	if gotShell != wantShell {
		t.Fatalf("shell = %q, want %q", gotShell, wantShell)
	}
	wantArgs := []string{"-c", `[ -n "${CLAUDE_PLUGIN_ROOT:-}" ] || { echo "plugin root missing" >&2; exit 1; }`}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("args = %#v, want %#v", gotArgs, wantArgs)
	}
}

func TestWindowsPOSIXShellInvocationRejectsMissingBashClearly(t *testing.T) {
	_, _, matched, err := windowsPOSIXShellInvocationWith(`bash -lc 'printf ok'`, func() (string, error) {
		return "", missingWindowsHookBashError()
	})
	if !matched || err == nil || !strings.Contains(err.Error(), "Git Bash") {
		t.Fatalf("missing Bash matched=%v err=%v", matched, err)
	}
	called := false
	_, _, matched, err = windowsPOSIXShellInvocationWith(`node hook.mjs`, func() (string, error) {
		called = true
		return "", nil
	})
	if matched || err != nil || called {
		t.Fatalf("non-shell command matched=%v err=%v resolver_called=%v", matched, err, called)
	}
}

func TestWindowsPOSIXShellExecFormUsesDiscoveredBash(t *testing.T) {
	wantShell := `C:\Program Files\Git\bin\bash.exe`
	wantArgs := []string{"-lc", `printf "%s" "$HOOK_TEST_MARKER"`}
	gotShell, gotArgs, matched, err := windowsPOSIXShellArgvInvocationWith("sh", wantArgs, func() (string, error) {
		return wantShell, nil
	})
	if err != nil || !matched || gotShell != wantShell || !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("exec-form sh = shell %q args %#v matched=%v err=%v", gotShell, gotArgs, matched, err)
	}
}

func TestWindowsBatchCommandLinePreservesQuotedPluginPath(t *testing.T) {
	command := `"C:\Users\Test User\AppData\Roaming\reasonix\plugins\superpowers/hooks/run-hook.cmd" session-start`
	got, ok := windowsBatchCommandLine(command)
	if !ok {
		t.Fatal("quoted plugin batch command was not recognized")
	}
	want := `cmd.exe /d /s /c ""C:\Users\Test User\AppData\Roaming\reasonix\plugins\superpowers\hooks\run-hook.cmd" session-start"`
	if got != want {
		t.Fatalf("batch command line = %q, want %q", got, want)
	}
}

func TestWindowsBatchCommandLinePreservesArgumentText(t *testing.T) {
	command := `"C:\plugins\hook.cmd" plain "argument with spaces" caret^ escaped`
	got, ok := windowsBatchCommandLine(command)
	if !ok {
		t.Fatal("quoted batch command was not recognized")
	}
	want := `cmd.exe /d /s /c ""C:\plugins\hook.cmd" plain "argument with spaces" caret^ escaped"`
	if got != want {
		t.Fatalf("batch argument text changed: got %q, want %q", got, want)
	}
}

func TestWindowsBatchArgvCommandLineSupportsNativePluginHooks(t *testing.T) {
	got, ok := windowsBatchArgvCommandLine(
		`C:\Program Files\Reasonix\plugins\example/hooks/run-hook.cmd`,
		[]string{"session-start", "argument with spaces"},
	)
	if !ok {
		t.Fatal("native plugin batch command was not recognized")
	}
	want := `cmd.exe /d /s /c ""C:\Program Files\Reasonix\plugins\example\hooks\run-hook.cmd" session-start "argument with spaces""`
	if got != want {
		t.Fatalf("batch argv command line = %q, want %q", got, want)
	}
}

func TestWindowsBatchArgvCommandLineRejectsCmdExpansionSyntax(t *testing.T) {
	for _, arg := range []string{`%PATH%`, `!HOOK_MODE!`, `embedded"quote`} {
		if got, ok := windowsBatchArgvCommandLine(`C:\plugins\hook.cmd`, []string{arg}); ok {
			t.Errorf("argv argument %q unexpectedly matched as %q", arg, got)
		}
	}
}

func TestWindowsBatchCommandLineLeavesOtherShellContractsAlone(t *testing.T) {
	commands := []string{
		`"C:\plugins\hook.cmd" session-start && echo chained`,
		`C:\plugins\hook.cmd session-start`,
		`powershell -File "C:\plugins\hook.ps1"`,
		`node "C:\plugins\hook.js"`,
		`echo hook.cmd`,
	}
	for _, command := range commands {
		if got, ok := windowsBatchCommandLine(command); ok {
			t.Errorf("windowsBatchCommandLine(%q) unexpectedly matched as %q", command, got)
		}
	}
}

func TestWindowsCmdCommandLinePreservesCompoundShellScript(t *testing.T) {
	command := `"C:\plugins\hook.cmd" "argument with spaces" && echo "chained" | findstr chained`
	want := `cmd.exe /d /s /c ""C:\plugins\hook.cmd" "argument with spaces" && echo "chained" | findstr chained"`
	if got := windowsCmdCommandLine(command); got != want {
		t.Fatalf("cmd command line = %q, want %q", got, want)
	}
}

func TestWindowsPOSIXShellPreservesExplicitInterpreterPaths(t *testing.T) {
	called := false
	resolve := func() (string, error) {
		called = true
		return `C:\Program Files\Git\bin\bash.exe`, nil
	}
	command := `"C:\Custom MSYS2\usr\bin\bash.exe" -c 'printf ok'`
	if _, _, matched, err := windowsPOSIXShellInvocationWith(command, resolve); matched || err != nil || called {
		t.Fatalf("explicit shell command matched=%v err=%v resolver_called=%v", matched, err, called)
	}
	if _, _, matched, err := windowsPOSIXShellArgvInvocationWith(`C:\Custom\bin\bash.exe`, []string{"-c", "printf ok"}, resolve); matched || err != nil || called {
		t.Fatalf("explicit shell argv matched=%v err=%v resolver_called=%v", matched, err, called)
	}
}

func TestHasCommandStringFlagParsesBashOptions(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "short", args: []string{"-c", "printf ok"}, want: true},
		{name: "short cluster", args: []string{"-lc", "printf ok"}, want: true},
		{name: "long option containing c", args: []string{"--norc", "script.sh"}, want: false},
		{name: "inline set option operand", args: []string{"-oc", "script.sh"}, want: false},
		{name: "shopt before command", args: []string{"-O", "extglob", "-c", "printf ok"}, want: true},
		{name: "set option before command", args: []string{"-o", "pipefail", "-c", "printf ok"}, want: true},
		{name: "rcfile before command", args: []string{"--rcfile", "custom.bashrc", "-c", "printf ok"}, want: true},
		{name: "option terminator", args: []string{"--", "-c", "printf ok"}, want: false},
		{name: "missing command string", args: []string{"-c"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasCommandStringFlag(tt.args); got != tt.want {
				t.Fatalf("hasCommandStringFlag(%q) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestDefaultSpawnerUsesGitBashForExplicitShOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("exercises Git for Windows Bash discovery")
	}
	r := DefaultSpawner(context.Background(), SpawnInput{
		Command: `sh -c 'printf "%s" "$HOOK_TEST_MARKER"'`,
		Timeout: realSpawnTimeout,
		Env:     map[string]string{"HOOK_TEST_MARKER": "git-bash-ok"},
	})
	if r.ExitCode != 0 || r.Stdout != "git-bash-ok" {
		t.Fatalf("explicit sh hook did not run through Git Bash: %+v", r)
	}
}

func TestDecodeHookOutputRecoversGB18030WindowsErrors(t *testing.T) {
	want := `'sh' 不是内部或外部命令，也不是可运行的程序`
	raw := fileencoding.Encode(want, fileencoding.GB18030)
	if got := decodeHookOutput(raw, false); got != want {
		t.Fatalf("decoded hook stderr = %q, want %q", got, want)
	}
	utf8Text := "Error: Cannot find module 'hook.mjs'\nNode.js v24"
	if got := decodeHookOutput([]byte(utf8Text), false); got != utf8Text {
		t.Fatalf("UTF-8 hook stderr changed: %q", got)
	}
}

func TestDecodeHookOutputPreservesTruncatedUTF8Prefix(t *testing.T) {
	raw := []byte("中文")[:5]
	if got, want := decodeHookOutput(raw, true), "中"; got != want {
		t.Fatalf("truncated UTF-8 output = %q, want %q", got, want)
	}
}

func TestDefaultSpawner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	ctx := context.Background()
	// exit 0 with stdout
	r := DefaultSpawner(ctx, SpawnInput{Command: "printf hi", Timeout: realSpawnTimeout})
	if r.ExitCode != 0 || r.Stdout != "hi" {
		t.Errorf("expected exit 0 / hi, got code=%d out=%q err=%v", r.ExitCode, r.Stdout, r.SpawnErr)
	}
	// exit 2 (block verdict on a gating event)
	r = DefaultSpawner(ctx, SpawnInput{Command: "exit 2", Timeout: realSpawnTimeout})
	if r.ExitCode != 2 {
		t.Errorf("expected exit 2, got %d", r.ExitCode)
	}
	// stdin is delivered as the payload
	r = DefaultSpawner(ctx, SpawnInput{Command: "cat", Stdin: "payload-here", Timeout: realSpawnTimeout})
	if r.Stdout != "payload-here" {
		t.Errorf("stdin not delivered: %q", r.Stdout)
	}
	// timeout kills the command
	r = DefaultSpawner(ctx, SpawnInput{Command: "sleep 5", Timeout: 100 * time.Millisecond})
	if !r.TimedOut {
		t.Errorf("expected timeout, got %+v", r)
	}
}

func TestDefaultSpawnerExplicitShellPreservesCompoundScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows shell selection is covered by windows_batch_test.go")
	}
	r := DefaultSpawner(context.Background(), SpawnInput{
		Command: `printf '%s' "$HOOK_TEST_MARKER" && printf '%s' '|done'`,
		Mode:    ExecutionShell,
		Shell:   "bash",
		Env:     map[string]string{"HOOK_TEST_MARKER": "shell"},
		Timeout: realSpawnTimeout,
	})
	if r.ExitCode != 0 || r.Stdout != "shell|done" {
		t.Fatalf("explicit shell-form hook failed: %+v", r)
	}
}

func TestPowerShellCommandEncodesScriptWithoutQuoteReparsing(t *testing.T) {
	command := `Write-Output "a && 'b'"; $value = "C:\Program Files\hook"`
	cmd := powerShellCommand(context.Background(), "powershell", command)
	if got, want := cmd.Args[:4], []string{"powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("PowerShell argv prefix = %#v, want %#v", got, want)
	}
	decoded, err := decodePowerShellCommandForTest(cmd.Args[4])
	if err != nil {
		t.Fatal(err)
	}
	if got, want := decoded, sandbox.PowerShellUTF8Script(command); got != want {
		t.Fatalf("decoded command = %q, want %q", got, want)
	}
	if strings.Contains(cmd.Args[4], command) {
		t.Fatalf("raw script leaked into Windows command-line quoting: %#v", cmd.Args)
	}
}

func TestDefaultSpawnerOutputCap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	// Emit more than the cap; expect truncation flagged and bounded capture.
	r := DefaultSpawner(context.Background(), SpawnInput{
		Command: "yes x | head -c 400000",
		Timeout: realSpawnTimeout,
	})
	if !r.Truncated {
		t.Error("oversized output should be flagged truncated")
	}
	if len(r.Stdout) > outputCapBytes {
		t.Errorf("captured output %d exceeds cap %d", len(r.Stdout), outputCapBytes)
	}
}

// TestWellFormedNodeEvalKeepsShellSemantics pins the execution contract for
// commands that never needed repair: hook commands are documented to run
// through the shell, and existing user hooks may rely on shell expansion.
// A well-formed node -e stdin-hook command must therefore keep $VAR expansion
// on POSIX — only repaired commands (whose broken quoting means they never
// worked through a shell) may take the direct-exec path.
func TestWellFormedNodeEvalKeepsShellSemantics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cmd does not perform POSIX $ expansion; Windows intentionally direct-execs recognized node evals")
	}
	requireNode(t)
	command := `node -e "const payload = JSON.parse(require('fs').readFileSync(0, 'utf8')); console.log('$HOOK_TEST_MARKER' + payload.toolName)"`
	if got := NormalizeCommand(command); got != command {
		t.Fatalf("well-formed command was rewritten: %q", got)
	}
	r := DefaultSpawner(context.Background(), SpawnInput{
		Command: command,
		Stdin:   `{"toolName":"bash"}`,
		Timeout: realSpawnTimeout,
		Env:     map[string]string{"HOOK_TEST_MARKER": "expanded-"},
	})
	if r.ExitCode != 0 {
		t.Fatalf("spawn failed: %+v", r)
	}
	if r.Stdout != "expanded-bash" {
		t.Fatalf("stdout = %q, want %q — $VAR expansion was lost (command bypassed the shell)", r.Stdout, "expanded-bash")
	}
}
