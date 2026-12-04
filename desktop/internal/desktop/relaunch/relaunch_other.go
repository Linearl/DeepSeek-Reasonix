//go:build !windows

package relaunch

import "os/exec"

// RelaunchCreationFlags is unused off Windows; see relaunch_windows.go.
const RelaunchCreationFlags = 0

// DetachedRelaunchFallbackFlags is unused off Windows.
const DetachedRelaunchFallbackFlags = 0

func ConfigureDetachedRelaunch(cmd *exec.Cmd, creationFlags uint32) {
	_ = cmd
	_ = creationFlags
}
