//go:build !windows && cgo

package tray

import "fyne.io/systray"

func StartDesktopTray(onReady, onExit func()) func() {
	start, end := systray.RunWithExternalLoop(onReady, onExit)
	start()
	return end
}
