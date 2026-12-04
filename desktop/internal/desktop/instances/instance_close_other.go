//go:build !windows

package instances

import (
	"os"
	"reasonix/desktop/internal/desktop/procliveness"
	"syscall"
	"time"
)

// Non-Windows graceful close (task 1259 layer 2): SIGTERM is the canonical
// graceful termination request on POSIX — the app can intercept it, flush,
// and exit. Like the Windows face this never escalates to SIGKILL; survivors
// are reported for manual handling.

// InstanceCloseGrace mirrors the Windows seam (test-overridable wait).
var InstanceCloseGrace = 10 * time.Second

const instanceClosePollInterval = 250 * time.Millisecond

func GracefulCloseOtherInstance(pid int) bool {
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return false
	}
	deadline := time.Now().Add(InstanceCloseGrace)
	for {
		if !procliveness.DesktopProcessAlive(pid) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(instanceClosePollInterval)
	}
}
