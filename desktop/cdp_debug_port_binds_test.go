package main

import (
	"testing"

	"reasonix/desktop/internal/desktop/devtools"
)

// App setter + two-view readback round-trip (tl1901: ships off, flips true,
// flips back false; both Settings and DesktopStartupSettings agree).
func TestCDPDebugPortAppSetterAndTwoViewReadback(t *testing.T) {

	app := &App{}

	if got := app.DesktopStartupSettings().ExperimentalCDPDebugPort; got {
		t.Fatal("default DesktopStartupSettings must read ExperimentalCDPDebugPort = false")
	}
	if err := app.SetExperimentalCDPDebugPort(true); err != nil {
		t.Fatalf("SetExperimentalCDPDebugPort(true): %v", err)
	}
	if got := app.DesktopStartupSettings().ExperimentalCDPDebugPort; !got {
		t.Fatal("DesktopStartupSettings must read ExperimentalCDPDebugPort = true after set")
	}
	if !devtools.CDPDebugEnabledForBoot() {
		t.Fatal("CDPDebugEnabledForBoot must see true after SetExperimentalCDPDebugPort(true)")
	}
	if err := app.SetExperimentalCDPDebugPort(false); err != nil {
		t.Fatalf("SetExperimentalCDPDebugPort(false): %v", err)
	}
	if got := app.DesktopStartupSettings().ExperimentalCDPDebugPort; got {
		t.Fatal("DesktopStartupSettings must read ExperimentalCDPDebugPort = false after unset")
	}
	if devtools.CDPDebugEnabledForBoot() {
		t.Fatal("CDPDebugEnabledForBoot must see false after SetExperimentalCDPDebugPort(false)")
	}
}
