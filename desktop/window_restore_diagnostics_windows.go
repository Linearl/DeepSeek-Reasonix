//go:build windows

package main

import (
	"fmt"
	"time"

	"reasonix/desktop/internal/desktop/procliveness"
)

var (
	isWindowVisibleProc = user32DLL.NewProc("IsWindowVisible")
	isIconicProc        = user32DLL.NewProc("IsIconic")
)

func windowRestoreDiagnosticsSupported() bool { return true }

func windowRestoreOwnerAlive(pid int) bool {
	return procliveness.DesktopProcessAlive(pid)
}

func windowRestoreConfirmed() bool {
	hwnd := currentProcessTopLevelWindow()
	if hwnd == 0 {
		return false
	}
	visible, _, _ := isWindowVisibleProc.Call(hwnd)
	iconic, _, _ := isIconicProc.Call(hwnd)
	return visible != 0 && iconic == 0
}

func init() {
	// #132: a restore timeout previously arrived with no site evidence, so a
	// reader could not tell a blocked message loop (H1) from a dropped
	// PostMessage (H2) from a re-hide race (H3). Sample both at the timeout.
	windowRestoreDiagnosticSample = sampleWindowRestoreTimeoutWindows
}

// sampleWindowRestoreTimeoutWindows collects the evidence a restore timeout
// report needs to be actionable (#132, suggestion 1): the UI message-loop
// probe, the main window handle, and the visibility/iconic/confirmed triple
// read from that handle. Every field is read-only — no side effects, no new
// mechanism.
func sampleWindowRestoreTimeoutWindows() string {
	probeStart := time.Now()
	probe := probeWindowsMainThread()
	probeElapsed := time.Since(probeStart)

	hwnd := currentProcessTopLevelWindow()
	hwndText := "none (no current-process top-level wailsWindow)"
	visibleText, iconicText, confirmedText := "n/a", "n/a", "false"
	if hwnd != 0 {
		visible, _, _ := isWindowVisibleProc.Call(hwnd)
		iconic, _, _ := isIconicProc.Call(hwnd)
		hwndText = fmt.Sprintf("0x%x", hwnd)
		visibleText = fmt.Sprintf("%v", visible != 0)
		iconicText = fmt.Sprintf("%v", iconic != 0)
		confirmedText = fmt.Sprintf("%v", visible != 0 && iconic == 0)
	}
	return fmt.Sprintf(`main thread probe: %s (took %s)
main window hwnd: %s
is window visible: %s
is window iconic: %s
restore confirmed: %s`,
		probe.describe(), probeElapsed.Round(time.Millisecond), hwndText, visibleText, iconicText, confirmedText)
}
