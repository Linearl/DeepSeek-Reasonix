//go:build darwin && cgo

package sysquit

/*
#cgo darwin LDFLAGS: -framework Cocoa
void installReasonixSystemQuitHook(void);
*/
import "C"

import "sync"

var installSystemQuitHookOnce sync.Once

func InstallSystemQuitHook() {
	installSystemQuitHookOnce.Do(func() {
		C.installReasonixSystemQuitHook()
	})
}

//export ReasonixMarkSystemQuit
func ReasonixMarkSystemQuit() {
	MarkSystemQuitRequested()
}
