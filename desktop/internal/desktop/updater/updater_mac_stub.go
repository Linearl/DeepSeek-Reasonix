//go:build !darwin

package updater

import (
	"fmt"
	"runtime"
)

func ApplyMac(string, string) error {
	return fmt.Errorf("self-update unsupported on %s", runtime.GOOS)
}

func MaybeRunMacUpdateHandoff([]string) (bool, int) {
	return false, 0
}
