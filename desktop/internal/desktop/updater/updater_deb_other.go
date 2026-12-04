//go:build !linux

package updater

import "fmt"

var (
	ErrUpdateAuthFailed    = fmt.Errorf("update: authorization failed")
	ErrUpdateCacheMismatch = fmt.Errorf("update: cached artifact does not match current install mode")
)

func ApplyDebLinux(packagePath, signaturePath string, onPhase func(phase string)) error {
	return fmt.Errorf("update: deb install is only supported on Linux")
}

func IsAuthCancelled(err error) bool {
	return false
}

func EnsureDebCacheMatchesProfile(meta *CachedUpdate, profile InstallProfile) error {
	if profile.Mode == InstallModeDeb {
		return fmt.Errorf("update: deb install is only supported on Linux")
	}
	return nil
}
