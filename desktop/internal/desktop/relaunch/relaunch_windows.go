package relaunch

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// RelaunchCreationFlags detaches the relaunch from this process's fate:
// CREATE_BREAKAWAY_FROM_JOB keeps the launcher alive when an installer-placed
// job object tears down the exiting desktop's process tree, and the
// process-group / console flags stop the child from inheriting ours.
const RelaunchCreationFlags = windows.CREATE_BREAKAWAY_FROM_JOB |
	windows.CREATE_NEW_PROCESS_GROUP |
	windows.DETACHED_PROCESS

// ConfigureDetachedRelaunch applies the breakaway flags. Jobs that forbid
// breakaway make CreateProcess fail outright, so the caller must retry with
// DetachedRelaunchFallbackFlags rather than losing the relaunch.
const DetachedRelaunchFallbackFlags = windows.CREATE_NEW_PROCESS_GROUP |
	windows.DETACHED_PROCESS

func ConfigureDetachedRelaunch(cmd *exec.Cmd, creationFlags uint32) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: creationFlags,
		HideWindow:    true,
	}
}
