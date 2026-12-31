//go:build windows

package cli

import (
	"errors"

	"golang.org/x/sys/windows"
)

func isMachineIdentityKeyBusy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_USER_MAPPED_FILE)
}
