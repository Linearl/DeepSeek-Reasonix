//go:build windows

package proc

import (
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A launcher (cmd.exe) that spawns a long-lived grandchild (ping) which inherits
// the stdout pipe. os/exec's cmd.Wait waits only for the direct child to exit:
// with StdoutPipe the internal stdout is an *os.File, so Wait starts no copy
// loop and returns as soon as cmd.exe exits — a surviving grandchild holding
// the pipe's write handle does not block Wait. What it does do is linger as an
// orphan and keep any reader of the pipe from reaching EOF (the blocking form
// is a Cmd whose Stdout is not an *os.File: there Wait's internal copy loop
// waits for EOF). So whether KillTree reaped the tree must be proven against
// the grandchild's process directly, not inferred from Wait returning.
func TestKillTreeReapsGrandchildHoldingPipe(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "ping", "-n", "30", "127.0.0.1")
	HideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()

	// Wait unblocking proves nothing about the tree (os/exec waits for the
	// direct child only), so identify the grandchild before the kill and prove
	// its death directly; the Wait check below only proves cmd.exe died, which
	// the bare Process.Kill inside KillTree already guarantees.
	gcPID := locatePingGrandchild(t, uint32(cmd.Process.Pid))

	KillTree(cmd)
	mustReapGrandchild(t, gcPID, "KillTree")

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("cmd.Wait blocked after KillTree — direct child survived")
	}
}

// StartTracked must create a Job Object for the started process, and KillTracked
// must take the whole tracked tree down, including descendants a plain taskkill
// /T would miss. The proof is the grandchild's PID directly: os/exec's cmd.Wait
// waits only for the direct child, so a Wait-unblocks check cannot tell a reaped
// tree from a live orphaned grandchild.
func TestKillTrackedReapsTrackedTree(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "ping", "-n", "30", "127.0.0.1")
	HideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	job, err := StartTracked(cmd)
	if err != nil {
		t.Fatalf("StartTracked: %v", err)
	}
	if job == 0 {
		t.Fatal("StartTracked returned 0 — job object not created")
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()

	// The grandchild joins the job by inheritance (assigned before resume), so
	// FinishTracked's KILL_ON_JOB_CLOSE must reap it; prove that directly.
	gcPID := locatePingGrandchild(t, uint32(cmd.Process.Pid))

	KillTracked(cmd, job)
	mustReapGrandchild(t, gcPID, "KillTracked")

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("cmd.Wait blocked after KillTracked — direct child survived")
	}
}

// locatePingGrandchild polls the live process table until a ping descendant of
// root shows up (cmd.exe execs it asynchronously). Without it the tree-kill
// proof would be vacuous, so a miss is Fatal — never a silent skip.
func locatePingGrandchild(t *testing.T, root uint32) uint32 {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		for _, rec := range descendantRecords(root, processSnapshot(true)) {
			if rec.hasTimes && strings.Contains(rec.exe, "ping") {
				return rec.pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no live ping grandchild of %d appeared within 3s — command chain broke, test precondition invalid", root)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// mustReapGrandchild polls the live table until pid disappears or its image is
// no longer ping (same-pid reuse would carry a new image; the ping has a 30s
// lifetime, so reuse inside this window is implausible — same reasoning as the
// tl2258 guard in tree_poll_windows_test.go). This is the direct death proof:
// cmd.Wait cannot provide it, because it waits for the direct child only.
func mustReapGrandchild(t *testing.T, pid uint32, killer string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		rec, ok := processSnapshot(false)[pid]
		if !ok || !strings.Contains(rec.exe, "ping") {
			t.Logf("grandchild pid %d reaped by %s", pid, killer)
			return
		}
		select {
		case <-deadline:
			t.Fatalf("grandchild pid %d (%s) still alive after %s — tree kill did not reap the grandchild", pid, rec.exe, killer)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// StartTracked creates the child suspended to win the job-assignment race, so it
// must resume it or the process hangs forever. A child that exits with a known
// code proves the resume fired: Wait returns that code instead of timing out.
func TestStartTrackedResumesSuspendedChild(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "exit", "7")
	HideWindow(cmd)
	if _, err := StartTracked(cmd); err != nil {
		t.Fatalf("StartTracked: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 7 {
			t.Fatalf("exit = %v, want exit status 7", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("cmd.Wait blocked — StartTracked left the child suspended")
	}
}
