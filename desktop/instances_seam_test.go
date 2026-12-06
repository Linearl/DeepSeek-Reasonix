package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/instances"
	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/installlayout"
)

// instances_seam_test.go 承载原 instances_test.go 的 SwitchToVersion 接缝测试
// （tl1942 批次A：接缝变量 versionSwitch* 属 main 包 version_switch.go，
// 故测试归位根包；纯 instances 域测试仍在 internal/desktop/instances）。

// TestSwitchToVersionInstanceSweepWiring drives the switch with stubbed
// seams: two other instances detected, user confirms, the first closes, the
// second refuses — the switch must still complete and the refusal must reach
// the unclosed notice path.
func TestSwitchToVersionInstanceSweepWiring(t *testing.T) {
	t.Cleanup(func() {
		versionSwitchOtherInstances = instances.ScanOtherVersionInstances
		versionSwitchConfirmClose = func(ctx context.Context, others []installlayout.OccupiedProcess, target string) bool {
			return instances.ConfirmCloseOtherInstances(ctx, others, target)
		}
		versionSwitchCloseOtherInstance = instances.GracefulCloseOtherInstance
	})
	fakeVersionedConfig(t, true)
	fakeInstallRoot(t, []string{"v1.38.3-20261029-0900", "v1.38.3-20261024-2200", "v1.38.3-20261026-1130"}, "v1.38.3-20261024-2200")
	launched := make(chan string, 1)
	quit := make(chan struct{})
	versionSwitchStartLauncher = func(launcherPath string, exitingPID int) error {
		launched <- filepath.Dir(launcherPath)
		return nil
	}
	versionSwitchQuit = func(a *App) { close(quit) }

	versionSwitchOtherInstances = func(installRoot, target string) []installlayout.OccupiedProcess {
		return []installlayout.OccupiedProcess{
			{PID: 62960, Version: "v1.38.3-20261024-2200"},
			{PID: 71000, Version: "v1.38.3-20261026-1130"},
		}
	}
	var confirmArgs struct {
		others []installlayout.OccupiedProcess
		target string
	}
	versionSwitchConfirmClose = func(ctx context.Context, others []installlayout.OccupiedProcess, target string) bool {
		confirmArgs.others = others
		confirmArgs.target = target
		return true
	}
	var closedPIDs []int
	versionSwitchCloseOtherInstance = func(pid int) bool {
		closedPIDs = append(closedPIDs, pid)
		return pid == 62960 // the second instance refuses
	}

	app := &App{registry: desktopremote.NewRegistry()}
	if err := app.SwitchToVersion("v1.38.3-20261029-0900"); err != nil {
		t.Fatal(err)
	}
	<-launched
	<-quit

	if len(confirmArgs.others) != 2 || confirmArgs.target != "v1.38.3-20261029-0900" {
		t.Fatalf("confirm saw others=%v target=%q", confirmArgs.others, confirmArgs.target)
	}
	if strings.Join(intStrings(closedPIDs), ",") != "62960,71000" {
		t.Fatalf("close attempts = %v want 62960,71000 (oldest version first)", closedPIDs)
	}
	// The switch itself completed despite the refusing instance.
	root := versionSwitchRootForTest()
	ptr, err := installlayout.ReadCurrent(root)
	if err != nil {
		t.Fatal(err)
	}
	if ptr.ActiveVersion != "v1.38.3-20261029-0900" {
		t.Fatalf("pointer not moved after instance sweep: %+v", ptr)
	}
}

// TestSwitchToVersionDeclineKeepsInstances runs the sweep with the user
// declining: no close attempt, switch proceeds.
func TestSwitchToVersionDeclineKeepsInstances(t *testing.T) {
	t.Cleanup(func() {
		versionSwitchOtherInstances = instances.ScanOtherVersionInstances
		versionSwitchConfirmClose = func(ctx context.Context, others []installlayout.OccupiedProcess, target string) bool {
			return instances.ConfirmCloseOtherInstances(ctx, others, target)
		}
		versionSwitchCloseOtherInstance = instances.GracefulCloseOtherInstance
	})
	fakeVersionedConfig(t, true)
	fakeInstallRoot(t, []string{"v1.38.3-20261029-0900", "v1.38.3-20261024-2200"}, "v1.38.3-20261024-2200")
	quit := make(chan struct{})
	versionSwitchStartLauncher = func(launcherPath string, exitingPID int) error { return nil }
	versionSwitchQuit = func(a *App) { close(quit) }
	versionSwitchOtherInstances = func(installRoot, target string) []installlayout.OccupiedProcess {
		return []installlayout.OccupiedProcess{{PID: 62960, Version: "v1.38.3-20261024-2200"}}
	}
	versionSwitchConfirmClose = func(ctx context.Context, others []installlayout.OccupiedProcess, target string) bool { return false }
	closesAttempted := 0
	versionSwitchCloseOtherInstance = func(pid int) bool {
		closesAttempted++
		return true
	}
	app := &App{registry: desktopremote.NewRegistry()}
	if err := app.SwitchToVersion("v1.38.3-20261029-0900"); err != nil {
		t.Fatal(err)
	}
	<-quit
	if closesAttempted != 0 {
		t.Fatalf("decline must not attempt closes, got %d", closesAttempted)
	}
}

// TestSwitchToVersionNoInstancesSkipsConfirm guards the common path: no other
// instances, no dialog, no close attempts.
func TestSwitchToVersionNoInstancesSkipsConfirm(t *testing.T) {
	t.Cleanup(func() {
		versionSwitchOtherInstances = instances.ScanOtherVersionInstances
		versionSwitchConfirmClose = func(ctx context.Context, others []installlayout.OccupiedProcess, target string) bool {
			return instances.ConfirmCloseOtherInstances(ctx, others, target)
		}
		versionSwitchCloseOtherInstance = instances.GracefulCloseOtherInstance
	})
	fakeVersionedConfig(t, true)
	fakeInstallRoot(t, []string{"v1.38.3-20261029-0900", "v1.38.3-20261024-2200"}, "v1.38.3-20261024-2200")
	quit := make(chan struct{})
	versionSwitchStartLauncher = func(launcherPath string, exitingPID int) error { return nil }
	versionSwitchQuit = func(a *App) { close(quit) }
	versionSwitchOtherInstances = func(installRoot, target string) []installlayout.OccupiedProcess { return nil }
	confirmAsked := false
	versionSwitchConfirmClose = func(ctx context.Context, others []installlayout.OccupiedProcess, target string) bool {
		confirmAsked = true
		return true
	}
	app := &App{registry: desktopremote.NewRegistry()}
	if err := app.SwitchToVersion("v1.38.3-20261029-0900"); err != nil {
		t.Fatal(err)
	}
	<-quit
	if confirmAsked {
		t.Fatalf("no instances must skip the confirm dialog")
	}
}

func intStrings(in []int) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		out = append(out, fmt.Sprintf("%d", v))
	}
	return out
}
