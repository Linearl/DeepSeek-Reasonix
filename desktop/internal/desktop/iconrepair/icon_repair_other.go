//go:build !darwin && !windows

package iconrepair

// Linux package installs refresh the system icon and desktop caches from the
// package post-install script. Portable archives do not own desktop launchers.
func RepairDesktopIconIntegration() error { return nil }
