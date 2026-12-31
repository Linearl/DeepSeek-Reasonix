package builtin

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"reasonix/internal/hook"
	"reasonix/internal/sandbox"
	"reasonix/internal/shellrun"
	"reasonix/internal/tool"
)

func TestTL2456BashFailureGuidance(t *testing.T) {
	for _, child := range []bool{false, true} {
		ctx := hook.WithSubagentContext(t.Context(), child)
		b := bash{sb: sandbox.Spec{Mode: "enforce"}}
		denied := b.appendWriteHints(ctx, "permission denied", errors.New("exit 1"), bashParams{}, true)
		cause := errors.New("timed out")
		out, ex, err := postProcessForeground(ctx, bashParams{}, sandbox.Shell{Kind: sandbox.ShellBash}, shellrun.Result{
			State: tool.ShellStateTimedOut, Err: cause, Combined: "partial",
		})
		if out != "partial" || !errors.Is(err, cause) || ex.State != tool.ShellStateTimedOut {
			t.Fatalf("changed execution result: %q, %+v, %v", out, ex, err)
		}
		for _, tc := range []struct {
			hint   string
			fields []string
		}{
			{denied, []string{"additional_write_dirs", "justification"}},
			{err.Error(), []string{"timeout", "run_in_background", "bash_output"}},
		} {
			if strings.Contains(tc.hint, "parent agent") != child {
				t.Errorf("child=%t: wrong escalation guidance: %s", child, tc.hint)
			}
			for _, field := range tc.fields {
				if strings.Contains(tc.hint, field) == child {
					t.Errorf("child=%t: wrong guidance for %s: %s", child, field, tc.hint)
				}
			}
		}
	}
}

func TestBashForegroundTimeoutConfig(t *testing.T) {
	sh := sandbox.ResolveShell("", "", nil)
	b := bash{shell: sh, timeout: 150 * time.Millisecond}

	start := time.Now()
	out, err := b.Execute(context.Background(), argsJSON(t, map[string]any{"command": longSleepCommand(sh)}))
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected timeout error, got nil (out=%q)", out)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want timeout", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("configured timeout returned too slowly: %v", elapsed)
	}
}

func TestBashExplicitZeroTimeoutDoesNotCapForeground(t *testing.T) {
	sh := sandbox.ResolveShell("", "", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	out, err := (bash{shell: sh, timeout: 0}).Execute(ctx, argsJSON(t, map[string]any{"command": oneSecondCommand(sh)}))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("zero-timeout foreground command failed: %v (out=%q)", err, out)
	}
	if !strings.Contains(out, "done") {
		t.Fatalf("output = %q, want done", out)
	}
	if elapsed < 800*time.Millisecond {
		t.Fatalf("command returned too quickly (%v), so the sleep did not run", elapsed)
	}
}

func TestWorkspacePassesBashTimeout(t *testing.T) {
	sh := sandbox.ResolveShell("", "", nil)
	b := byName(Workspace{Dir: t.TempDir(), BashTimeout: 150 * time.Millisecond}.Tools())["bash"]

	out, err := b.Execute(context.Background(), argsJSON(t, map[string]any{"command": longSleepCommand(sh)}))
	if err == nil {
		t.Fatalf("expected workspace bash timeout, got nil (out=%q)", out)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want timeout", err)
	}
}

func TestNormalizeBashRunErrorAllowsPreservedWaitDelay(t *testing.T) {
	if err := normalizeBashRunError(context.Background(), exec.ErrWaitDelay, true); err != nil {
		t.Fatalf("preserved post-exit WaitDelay should be ignored, got %v", err)
	}
	if err := normalizeBashRunError(context.Background(), exec.ErrWaitDelay, false); !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("ordinary WaitDelay should remain visible, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := normalizeBashRunError(ctx, exec.ErrWaitDelay, true); !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("cancelled WaitDelay should remain visible, got %v", err)
	}
}

func TestEffectiveForegroundTimeout(t *testing.T) {
	b := bash{timeout: 120 * time.Second}
	cases := []struct {
		name   string
		callMS int
		want   time.Duration
	}{
		{"absent keeps host cap", 0, 120 * time.Second},
		{"negative keeps host cap", -5, 120 * time.Second},
		{"explicit value wins", 3000, 3 * time.Second},
		{"max accepted", 600000, 600 * time.Second},
		{"above max clamps to 600s", 9999999, 600 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := b.effectiveForegroundTimeout(c.callMS); got != c.want {
				t.Fatalf("effectiveForegroundTimeout(%d) = %v, want %v", c.callMS, got, c.want)
			}
		})
	}
	if got := (bash{timeout: 0}).effectiveForegroundTimeout(0); got != 0 {
		t.Fatalf("no host cap and no arg must stay no-cap, got %v", got)
	}
}

// tl1978 acceptance 1 (equivalent path): a 150ms host cap would kill the 1s
// command; timeout=600000 overrides it and the command finishes. The literal
// 600s ceiling is pinned by TestEffectiveForegroundTimeout.
func TestBashTimeoutArgOverridesHostCap(t *testing.T) {
	sh := sandbox.ResolveShell("", "", nil)
	b := bash{shell: sh, timeout: 150 * time.Millisecond}

	start := time.Now()
	out, err := b.Execute(context.Background(), argsJSON(t, map[string]any{"command": oneSecondCommand(sh), "timeout": 600000}))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("timeout arg must override the host cap: %v (out=%q)", err, out)
	}
	if !strings.Contains(out, "done") {
		t.Fatalf("output = %q, want done", out)
	}
	if elapsed < 800*time.Millisecond {
		t.Fatalf("command returned too quickly (%v), so the sleep did not run", elapsed)
	}
}

// tl1978 acceptance 2 + 4: the call is killed at the param value, the partial
// output it already produced is returned, and the error points at the
// run_in_background escape hatch. The 8s budget leaves headroom over the
// measured 2.4-3.7s bash cold start on this machine (tl1763) so `echo part1`
// reliably lands before the kill even under load.
func TestBashTimeoutArgKillsAtParamAndKeepsPartialOutput(t *testing.T) {
	sh := sandbox.ResolveShell("", "", nil)
	b := bash{shell: sh, timeout: 120 * time.Second}

	start := time.Now()
	out, err := b.Execute(context.Background(), argsJSON(t, map[string]any{"command": slowOutputCommand(sh), "timeout": 8000}))
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected timeout error, got nil (out=%q)", out)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want timeout", err)
	}
	if !strings.Contains(err.Error(), "run_in_background") {
		t.Fatalf("timeout error must point at run_in_background, got: %v", err)
	}
	if !strings.Contains(out, "part1") {
		t.Fatalf("partial output lost on timeout, out=%q", out)
	}
	if elapsed > 30*time.Second {
		t.Fatalf("kill took too long: %v (a no-param call would have run 120s)", elapsed)
	}
}

func slowOutputCommand(sh sandbox.Shell) string {
	if sh.Kind == sandbox.ShellPowerShell {
		return "Write-Output part1; Start-Sleep -Seconds 30; Write-Output late"
	}
	return "echo part1; sleep 30; echo late"
}

func longSleepCommand(sh sandbox.Shell) string {
	if sh.Kind == sandbox.ShellPowerShell {
		return "Start-Sleep -Seconds 2"
	}
	return "sleep 2"
}

func oneSecondCommand(sh sandbox.Shell) string {
	if sh.Kind == sandbox.ShellPowerShell {
		return "Start-Sleep -Seconds 1; Write-Output done"
	}
	return "sleep 1; printf done"
}

func BenchmarkBashForegroundTimeoutExplicitZero(b *testing.B) {
	bt := bash{timeout: 0}
	ctx := context.Background()
	for b.Loop() {
		runCtx := ctx
		timeout := bt.foregroundTimeout()
		if timeout > 0 {
			b.Fatal("zero-value bash should not create a timeout context")
		}
		if runCtx == nil {
			b.Fatal("nil context")
		}
	}
}

func BenchmarkBashForegroundTimeoutConfiguredCap(b *testing.B) {
	bt := bash{timeout: 120 * time.Second}
	ctx := context.Background()
	for b.Loop() {
		runCtx := ctx
		timeout := bt.foregroundTimeout()
		if timeout > 0 {
			var cancel context.CancelFunc
			runCtx, cancel = context.WithTimeoutCause(ctx, timeout, errors.New("bash foreground timeout"))
			cancel()
		}
		if runCtx == nil {
			b.Fatal("nil context")
		}
	}
}
