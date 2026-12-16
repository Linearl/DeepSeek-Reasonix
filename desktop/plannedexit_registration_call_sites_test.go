package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/plannedexit"
)

// ── tl2259 破坏即红：登记调用点存在性门禁 ────────────────────────────────────
// 每条计划退出路径必须在退出前 Register。行为级零误报用例（登记 → 豁免）在
// lifecycle_false_crash_regression_test.go / lifecycle_residue_disposition_test.go
// / lifecycle_webview2_restart_regression_test.go；本文件是它们的对偶：
// 删掉任一登记调用，对应断言必红（静态存在性 = 最低成本的行为前置条件）。
// 重量级路径（publish/switch/updater/zoom/migration/mac）走真进程退出，行为级
// 不可在进程内测试——静态断言 + plannedexit 单元语义共同构成两道门。
func TestPlannedExitRegistrationCallSitesPresent(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		reason string // plannedexit.Reason* 常量名
	}{
		{"update publish restart", "restart_update.go", "ReasonUpdatePublish"},
		{"restart_update tool restart action", "restart_update.go", "ReasonRestartActive"},
		{"version switch", "version_switch.go", "ReasonVersionSwitch"},
		{"updater deb install", "updater_app.go", "ReasonUpdater"},
		{"updater portable install", "updater_app.go", "ReasonUpdater"},
		{"webview2 recovery restart", "webview2_recovery.go", "ReasonWebview2Restart"},
		{"normal quit (shutdown complete)", "shutdown.go", "ReasonQuit"},
		{"zoom factor restart", "internal/desktop/window/zoom_factor.go", "ReasonZoomRestart"},
		{"home migration refusal (exit 3)", "main.go", "ReasonMigrationRefused"},
		{"macOS self-update handoff", "main.go", "ReasonMacUpdateHandoff"},
		{"linux renderer compatibility restart", "linux_renderer_recovery.go", "ReasonLinuxRenderer"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(".", tc.file))
			if err != nil {
				t.Fatalf("read %s: %v", tc.file, err)
			}
			call := "plannedexit.Register(plannedexit." + tc.reason
			if !strings.Contains(string(body), call) {
				t.Fatalf("%s: the planned-exit registration call is GONE (looked for %q in %s) — "+
					"this path's exit will be reported as a crash again; restore "+
					"plannedexit.Register(%s, ...) before the exit point", tc.name, call, tc.file, tc.reason)
			}
		})
	}
}

// 行为级（quit 面的验收行 1）：正常 teardown 完成必须登记 quit——这是
// completeDesktopShutdown 里真实 Register 调用的行为断言（ wedged 强杀与
// panic 都发生在该行之前、拿不到登记，无法在进程内模拟 os.Exit，由上面的
// 静态门禁与调用顺序保证）。
func TestQuitShutdownRegistersPlannedExit(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	tracker := newDesktopLifecycleTracker(config.MemoryUserDir(), "v0-test", "test")
	if err := tracker.start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tracker.clean)
	oldExit, oldTimeout := shutdownExit, shutdownWatchdogTimeout
	t.Cleanup(func() { shutdownExit, shutdownWatchdogTimeout = oldExit, oldTimeout })
	shutdownWatchdogTimeout = time.Hour
	shutdownExit = func(code int) { t.Errorf("watchdog fired on a fast body: code=%d", code) }

	completeDesktopShutdown(tracker, func() {})

	entry, ok := plannedexit.Vouch(os.Getpid())
	if !ok {
		t.Fatal("a completed shutdown must register the planned quit exit")
	}
	if entry.Reason != plannedexit.ReasonQuit {
		t.Fatalf("quit registration reason = %q, want %q", entry.Reason, plannedexit.ReasonQuit)
	}
}

// The webview2 rollback is part of the registration's contract: a relaunch
// failure leaves the process ALIVE, so the leftover entry must be withdrawn
// or it would excuse the process's own later real death within the TTL.
func TestPlannedExitWebview2RollbackCallSitePresent(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(".", "webview2_recovery.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "plannedexit.Unregister(plannedexit.ReasonWebview2Restart)") {
		t.Fatal("the webview2 relaunch-failure rollback (Unregister) is GONE — a failed relaunch would leave a live process with a spent-looking registration")
	}
}

// The launcher side must vouch through the registry (peek, not consume): the
// old marker peek is retired; guard its absence and the replacement's presence.
func TestLauncherVouchGoesThroughPlannedExitRegistry(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "internal", "desktoplauncher", "watchdog.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "plannedexit.Vouch(") {
		t.Fatal("the launcher watchdog no longer vouches through the planned-exit registry — planned handoffs would be recorded as deaths again")
	}
	if strings.Contains(string(body), "update-restart-marker.json") {
		t.Fatal("the retired update-restart-marker peek resurfaced in the launcher watchdog — tl2259 collapsed all vouches into one registry")
	}
}

// The disposition must consume (one-time), not peek: consumption is what
// keeps a spent entry from excusing a later real death of a reused PID.
func TestDispositionConsumesTheRegistry(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(".", "startup_diagnostics.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "plannedexit.Consume(") {
		t.Fatal("the residue disposition no longer consumes the planned-exit registry — registrations would pile up and excuse later crashes")
	}
	for _, retired := range []string{"lifecycleNoiseBenign", "updateRestartMarkerFreshForLifecycle", "webView2RestartingResidueVouched"} {
		if strings.Contains(string(body), retired+"(") {
			t.Fatalf("retired exemption %s resurfaced in the disposition — tl2259 collapsed all vouches into one registry", retired)
		}
	}
	_ = plannedexit.ReasonQuit // keep the import honest if cases evolve
}
