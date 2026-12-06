package main

import (
	"testing"

	"reasonix/desktop/internal/desktop/devtools"
	"reasonix/desktop/internal/desktop/remote"
)

// App setter + two-view readback round-trip (tl1901: ships off, flips true,
// flips back false; both Settings and DesktopStartupSettings agree).
func TestCDPDebugPortAppSetterAndTwoViewReadback(t *testing.T) {

	app := &App{registry: desktopremote.NewRegistry()}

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

// tl2061: the port preference round-trips through the App setter and BOTH
// settings views (81/123 two-view lesson — omitting either view's readback
// pins the Local-server input at 0), and out-of-range values reject.
func TestCDPDebugPortPreferenceAppSetterAndTwoViewReadback(t *testing.T) {

	app := &App{registry: desktopremote.NewRegistry()}

	if got := app.Settings().CDPDebugPort; got != 0 {
		t.Fatalf("default Settings must read CDPDebugPort = 0 (random), got %d", got)
	}
	if got := app.DesktopStartupSettings().CDPDebugPort; got != 0 {
		t.Fatalf("default DesktopStartupSettings must read CDPDebugPort = 0 (random), got %d", got)
	}
	if err := app.SetCDPDebugPort(18234); err != nil {
		t.Fatalf("SetCDPDebugPort(18234): %v", err)
	}
	if got := app.Settings().CDPDebugPort; got != 18234 {
		t.Fatalf("Settings must read CDPDebugPort = 18234 after set, got %d", got)
	}
	if got := app.DesktopStartupSettings().CDPDebugPort; got != 18234 {
		t.Fatalf("DesktopStartupSettings must read CDPDebugPort = 18234 after set, got %d", got)
	}
	if got := devtools.CDPDebugPortPreferenceForBoot(); got != 18234 {
		t.Fatalf("CDPDebugPortPreferenceForBoot = %d, want 18234", got)
	}
	if err := app.SetCDPDebugPort(0); err != nil {
		t.Fatalf("SetCDPDebugPort(0): %v", err)
	}
	if got := app.Settings().CDPDebugPort; got != 0 {
		t.Fatalf("Settings must read CDPDebugPort = 0 after reset, got %d", got)
	}
	for _, bad := range []int{-1, 65536, 99999} {
		if err := app.SetCDPDebugPort(bad); err == nil {
			t.Fatalf("SetCDPDebugPort(%d) must reject out-of-range values", bad)
		}
	}
}
