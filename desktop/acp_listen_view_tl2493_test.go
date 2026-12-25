package main

import (
	"testing"

	"reasonix/desktop/internal/desktop/remote"
)

// tl2493: the resident ACP listener's SAVED config rides BOTH settings views
// (81/123 two-view lesson). Before this projection the snapshot carried no
// experimentalACPListen at all — the Local-services ACP card could not show
// the persisted switch on first frame and had to rely on the runtime
// ACPListenStatus query alone. enabled = config intent (pill echo); running =
// whether THIS process hosts the listener (ACPListenStatus, kept separate —
// a config flip needs a restart and must never read as "listening").
func TestACPListenConfigRidesBothSettingsViews(t *testing.T) {
	app := &App{registry: desktopremote.NewRegistry()}

	if got := app.Settings().ExperimentalACPListen; got {
		t.Fatal("default Settings must read ExperimentalACPListen = false")
	}
	if got := app.DesktopStartupSettings().ExperimentalACPListen; got {
		t.Fatal("default DesktopStartupSettings must read ExperimentalACPListen = false")
	}
	if err := app.SetExperimentalACPListen(true); err != nil {
		t.Fatalf("SetExperimentalACPListen(true): %v", err)
	}
	if got := app.Settings().ExperimentalACPListen; !got {
		t.Fatal("Settings must read ExperimentalACPListen = true after set (pill echo source)")
	}
	if got := app.DesktopStartupSettings().ExperimentalACPListen; !got {
		t.Fatal("DesktopStartupSettings must read ExperimentalACPListen = true after set (two-view lesson)")
	}
	if err := app.SetACPListenPort(8791); err != nil {
		t.Fatalf("SetACPListenPort(8791): %v", err)
	}
	if got := app.Settings().ACPListenPort; got != 8791 {
		t.Fatalf("Settings must read ACPListenPort = 8791 after set, got %d", got)
	}
	if got := app.DesktopStartupSettings().ACPListenPort; got != 8791 {
		t.Fatalf("DesktopStartupSettings must read ACPListenPort = 8791 after set, got %d", got)
	}
	if err := app.SetExperimentalACPListen(false); err != nil {
		t.Fatalf("SetExperimentalACPListen(false): %v", err)
	}
	if got := app.Settings().ExperimentalACPListen; got {
		t.Fatal("Settings must read ExperimentalACPListen = false after unset")
	}
}
