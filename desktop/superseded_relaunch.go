package main

import (
	"log/slog"
	"os"
	"reasonix/desktop/internal/desktop/relaunch"
)

func maybeRelaunchPrimaryIfSuperseded(launch desktopLaunchOptions) bool {
	if launch.RemoteWindowTicket != "" {
		return false
	}
	return maybeRelaunchIfSuperseded()
}

func maybeRelaunchIfSuperseded() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if !relaunch.SupersededDesktopNeedsRelaunch(exe) {
		return false
	}
	if err := relaunch.RelaunchThroughLauncher(); err != nil {
		slog.Error("desktop: relaunch superseded version", "err", err)
		return false
	}
	return true
}
