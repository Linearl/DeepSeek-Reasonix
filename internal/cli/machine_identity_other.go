//go:build !windows

package cli

func isMachineIdentityKeyBusy(error) bool { return false }
