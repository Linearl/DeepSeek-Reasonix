//go:build !linux

package updater

// detectLinuxInstallProfile is a stub on non-Linux platforms; DetectInstallProfile
// never calls it outside the linux build tag, but the shared file references the
// name in comments only. Keep a no-op for documentation parity.
func detectLinuxInstallProfile() InstallProfile {
	return InstallProfile{
		Mode:          InstallModeManual,
		CanSelfUpdate: false,
		ManualReason:  "Linux install detection is unavailable on this platform",
	}
}
