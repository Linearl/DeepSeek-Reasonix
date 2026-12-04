package relaunch

import (
	"os"

	"reasonix/internal/installlayout"
)

// supersededDesktopNeedsRelaunch reports whether this executable is a retained
// versions/<old>/ desktop after current.json already points at a newer version.
func SupersededDesktopNeedsRelaunch(exe string) bool {
	if os.Getenv("REASONIX_DEV") != "" {
		return false
	}
	active, err := installlayout.IsActiveDesktopExecutable(exe)
	return err == nil && !active
}
