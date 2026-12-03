package builtin

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/internal/jobs"
	"reasonix/internal/sandbox"
	"reasonix/internal/shellparse"
	"reasonix/internal/shellrun"
	"reasonix/internal/tool"

	"mvdan.cc/sh/v3/syntax"
)

// Timeout migration (tl1982): when a foreground bash call's timeout budget
// elapses and a background-job manager is available, the still-running process
// is adopted into the standard background lifecycle instead of being killed —
// the caller gets a zcode-shaped message with the effective timeout and the
// job ID, the turn unblocks immediately, and output/completion flow through
// the same bash_output / notification channels as an explicit
// run_in_background job. Explicit run_in_background semantics are untouched;
// when no budget or no manager is available the pre-existing kill-at-timeout
// path applies (tl1978).
//
// The adopted process runs under a detached context from launch: a tool-call
// context that ends with the turn must not kill a process that migrated to the
// background. During the foreground window cancellation is bridged explicitly
// (so a user stop still kills a foreground command); after adoption nothing
// cancels it — kill_shell reaches it through the job's context closure. This
// is what clears both the foreground deadline and the parent turn abort.

// runForegroundLifecycle dispatches between the direct foreground run (no
// budget or no job manager: kill at the timeout as before) and the migrating
// run (budget elapses while the process lives: adopt into a background job).
func (b bash) runForegroundLifecycle(ctx context.Context, p bashParams, sh sandbox.Shell, argv []string, wrapped bool, cmdEnv []string) (string, *tool.ShellExecution, error) {
	budget := b.effectiveForegroundTimeout(p.Timeout)
	_, hasJobs := jobs.FromContext(ctx)
	if p.RunInBackground || budget <= 0 || !hasJobs {
		return b.runForegroundDetailed(ctx, p, sh, argv, wrapped, cmdEnv)
	}
	return b.runForegroundMigrating(ctx, p, sh, argv, wrapped, cmdEnv, budget)
}

// liveProgress forwards run output to the caller's progress channel until the
// command migrates. After adoption the tool call has returned, so live
// progress stops; the job buffer carries everything from then on — the full
// combined output is written into it when the process exits.
type liveProgress struct {
	emit func(string)
	live atomic.Bool
}

func (l *liveProgress) write(chunk string) {
	if l.emit != nil && l.live.Load() {
		l.emit(chunk)
	}
}

func (b bash) runForegroundMigrating(ctx context.Context, p bashParams, sh sandbox.Shell, argv []string, wrapped bool, cmdEnv []string, budget time.Duration) (string, *tool.ShellExecution, error) {
	fgCtx, fgCancel := context.WithCancel(context.WithoutCancel(ctx))
	// adopted marks the handoff of fgCancel to the background job closure: once
	// the job owns the kill bridge, returning without calling it is correct.
	adopted := false
	defer func() {
		if !adopted {
			fgCancel() // completed/cancelled paths: no job owns the process
		}
	}()
	flight := make(chan shellrun.Result, 1)

	progress := &liveProgress{}
	if emit, ok := tool.ProgressFrom(ctx); ok {
		progress.emit = emit
	}
	progress.live.Store(true)

	go func() {
		flight <- b.foregroundRunWithProgress(fgCtx, p, sh, argv, wrapped, cmdEnv, 0, progress)
	}()

	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case res := <-flight:
		return postProcessForeground(ctx, p, sh, res)
	case <-ctx.Done():
		// Caller cancelled while foreground (user stop / session teardown):
		// kill via the bridge and classify exactly as the direct path does.
		fgCancel()
		res := <-flight
		return postProcessForeground(ctx, p, sh, res)
	case <-timer.C:
		// Budget elapsed with the process still running: adopt.
		progress.live.Store(false)
		adopted = true
		return b.migrateToBackground(ctx, p, sh, flight, fgCancel, budget)
	}
}

// foregroundRunWithProgress is foregroundRun with a migration-aware progress
// wrapper standing in for the ctx-extracted emitter.
func (b bash) foregroundRunWithProgress(ctx context.Context, p bashParams, sh sandbox.Shell, argv []string, wrapped bool, cmdEnv []string, timeout time.Duration, progress *liveProgress) shellrun.Result {
	var progressFn func(string)
	if progress != nil {
		progressFn = progress.write
	}
	track := shouldTrackShellProcess(wrapped, sh, p.Command, p.PreserveBackgroundProcesses)
	return shellrun.RunForeground(ctx, shellrun.Request{
		Argv:              argv,
		Dir:               b.workDir,
		Env:               cmdEnv,
		Timeout:           timeout,
		WaitDelay:         bashWaitDelay,
		CommandPreview:    commandPreview(p.Command),
		ShellKind:         sh.Kind.String(),
		ShellPath:         sh.Path,
		Source:            "bash_tool",
		Track:             track,
		PreserveWaitDelay: p.PreserveBackgroundProcesses,
		Progress:          progressFn,
	})
}

// migrateToBackground registers the still-running foreground process as a
// standard bash background job and returns the zcode-shaped message. The job
// closure waits for the process to end naturally and kills it through the
// foreground cancel bridge when the job itself is killed.
func (b bash) migrateToBackground(ctx context.Context, p bashParams, sh sandbox.Shell, flight <-chan shellrun.Result, fgCancel context.CancelFunc, budget time.Duration) (string, *tool.ShellExecution, error) {
	jm, _ := jobs.FromContext(ctx)
	session := jobs.SessionFromContext(ctx)
	job := jm.StartForSessionDetail(session, "bash", commandPreview(p.Command), strings.TrimSpace(p.Command), func(jobCtx context.Context, out io.Writer) (string, error) {
		var res shellrun.Result
		select {
		case res = <-flight:
		case <-jobCtx.Done():
			// kill_shell / teardown: the job context reaches the detached
			// process through the foreground cancel bridge.
			fgCancel()
			res = <-flight
		}
		// Reap group stragglers exactly like the explicit background path,
		// then hand the model everything the command produced before and
		// after the migration (bounded by shellrun's 10 MiB collector).
		if res.State == tool.ShellStateCancelled || res.State == tool.ShellStateTimedOut || jobCtx.Err() != nil {
			reapShellProcess(res.Cmd, res.Tracked)
		} else if shouldReapAfterRun(jobCtx, sh, p.Command, p.PreserveBackgroundProcesses) {
			reapShellProcess(res.Cmd, res.Tracked)
		}
		if res.Combined != "" {
			io.WriteString(out, res.Combined)
		}
		return "", res.Err
	})

	seconds := int(math.Round(budget.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	msg := fmt.Sprintf("Command did not complete within its %ds timeout and was moved to the background (ID: %s). You will be notified when it completes; read new output with bash_output(job_id=%q), or stop it with kill_shell(job_id=%q).", seconds, job.ID, job.ID, job.ID)
	if cwd := changesDirectoryNote(p.Command, b.workDir); cwd != "" {
		msg += fmt.Sprintf("\nSession cwd remains %s; directory changes made by the backgrounded command do not apply to subsequent commands.", cwd)
	}

	ex := shellrun.DescriptorFromShell(sh)
	ex.State = tool.ShellStateBackgroundStarted
	ex.MutationRisk = tool.ShellMutationUnknown
	return msg, ex, nil
}

// changesDirectoryNote returns the session cwd when the command mutates the
// shell working directory (so the migration message can carry zcode's cwd
// note), "" otherwise. Only POSIX-syntax commands are analyzed: the bash tool
// resolves to PowerShell on hosts without bash, where a cd inside one command
// has no cross-command effect anyway.
func changesDirectoryNote(command, workDir string) string {
	if !commandChangesDirectory(command) {
		return ""
	}
	if workDir != "" {
		return workDir
	}
	if cwd, err := os.Getwd(); err == nil {
		return cwd
	}
	return "(unknown)"
}

// commandChangesDirectory reports whether the command contains a cd/pushd/
// popd/chdir call, so the migration message can warn that the backgrounded
// command's directory changes do not write back to the session.
func commandChangesDirectory(command string) bool {
	file, err := shellparse.ParseBash(command)
	if err != nil {
		return false
	}
	changes := false
	syntax.Walk(file, func(node syntax.Node) bool {
		call, ok := node.(*syntax.CallExpr)
		if !ok {
			return true
		}
		name, ok := staticShellCallName(call)
		if !ok {
			return true
		}
		switch name {
		case "cd", "pushd", "popd", "chdir":
			changes = true
		}
		return !changes
	})
	return changes
}
