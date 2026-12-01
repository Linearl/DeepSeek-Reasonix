package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
)

// Task 342: the CDP endpoint file is the machine-readable contract between
// the desktop and the verification flow, so its three states are pinned:
// pending (port 0), resolved (positive port), and removed (switch off or
// shutdown). Constructed failures must abort the test — a skipped assert is
// an assert that never ran.
func TestCDPEndpointFileLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, path)

	// Pending: requested but not yet resolved — a visible "pending" marker so
	// tooling can tell "coming up" from "nothing armed".
	writeCDPDebugEndpointFile(0)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("pending write must create the file: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "pending" {
		t.Fatalf("pending marker = %q, want pending", got)
	}

	// Resolved: exactly one loopback:port line.
	writeCDPDebugEndpointFile(41234)
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("resolved write must replace the pending file: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "127.0.0.1:41234" {
		t.Fatalf("endpoint file = %q, want 127.0.0.1:41234", got)
	}

	// Removed: switch off / shutdown must clear the file.
	removeCDPDebugEndpointFile()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("endpoint file must be removed, stat err = %v", err)
	}
}

// The disabled arm is the zero-behaviour contract (铁律 2): no argument.
func TestCDPDebugPortBrowserArgDisabled(t *testing.T) {
	if got := cdpDebugPortBrowserArg(false); got != "" {
		t.Fatalf("disabled switch must return no browser argument, got %q", got)
	}
	if got := cdpDebugPortBrowserArg(true); got != "--remote-debugging-port=0" {
		t.Fatalf("enabled switch must request the random loopback port, got %q", got)
	}
}

// prepareCDPDebugEndpoint with the switch off (default install, no config key)
// must not touch the env channel and must not leave an endpoint file: the
// process environment and the file system are part of the zero-behaviour
// surface (tl1901 验收①④——默认安装/关闭后浏览器参数逐字节不变).
func TestPrepareCDPDebugEndpointOffKeepsEnvClean(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")

	prepareCDPDebugEndpoint()
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != "" {
		t.Fatalf("switch off must not set REASONIX_WEBVIEW2_EXTRA_ARGS, got %q", got)
	}
	if _, err := os.Stat(endpointPath); !os.IsNotExist(err) {
		t.Fatalf("switch off must leave no endpoint file, stat err = %v", err)
	}
}

// Explicit experimental_cdp_debug_port = false must keep env clean and remove
// any stale endpoint file left from a previous armed boot (tl1901 验收④).
func TestPrepareCDPDebugEndpointExplicitFalseClearsStaleFile(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	if err := os.WriteFile(endpointPath, []byte("127.0.0.1:49999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")

	cfgPath := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("[desktop]\nexperimental_cdp_debug_port = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	prepareCDPDebugEndpoint()
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != "" {
		t.Fatalf("explicit false must not set REASONIX_WEBVIEW2_EXTRA_ARGS, got %q", got)
	}
	if _, err := os.Stat(endpointPath); !os.IsNotExist(err) {
		t.Fatalf("explicit false must remove stale endpoint file, stat err = %v", err)
	}
}

// prepareCDPDebugEndpoint with the switch on must arm the env channel and
// pre-write the pending marker (tl1901 验收③⑤——开启/存量手写 true 重启后
// endpoint 文件落盘且保持 loopback-only 随机端口).
func TestPrepareCDPDebugEndpointOnArmsEnvAndPendingFile(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")

	cfgPath := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgBody := "[desktop]\nexperimental_cdp_debug_port = true\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}

	prepareCDPDebugEndpoint()
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != "--remote-debugging-port=0" {
		t.Fatalf("switch on must export --remote-debugging-port=0, got %q", got)
	}
	data, err := os.ReadFile(endpointPath)
	if err != nil {
		t.Fatalf("switch on must pre-write the pending endpoint file: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "pending" {
		t.Fatalf("endpoint file = %q, want pending", got)
	}
}

// cdpDebugEnabledForBoot defaults to false when no config exists at all —
// the default install never arms the endpoint (tl1901 验收①).
func TestCDPDebugEnabledForBootDefaultsOff(t *testing.T) {
	isolateDesktopUserDirs(t)
	if cdpDebugEnabledForBoot() {
		t.Fatal("missing config must read the zero value (endpoint off)")
	}
}

// App setter + two-view readback round-trip (tl1901: ships off, flips true,
// flips back false; both Settings and DesktopStartupSettings agree).
func TestCDPDebugPortAppSetterAndTwoViewReadback(t *testing.T) {
	isolateDesktopUserDirs(t)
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
	if !cdpDebugEnabledForBoot() {
		t.Fatal("cdpDebugEnabledForBoot must see true after SetExperimentalCDPDebugPort(true)")
	}
	if err := app.SetExperimentalCDPDebugPort(false); err != nil {
		t.Fatalf("SetExperimentalCDPDebugPort(false): %v", err)
	}
	if got := app.DesktopStartupSettings().ExperimentalCDPDebugPort; got {
		t.Fatal("DesktopStartupSettings must read ExperimentalCDPDebugPort = false after unset")
	}
	if cdpDebugEnabledForBoot() {
		t.Fatal("cdpDebugEnabledForBoot must see false after SetExperimentalCDPDebugPort(false)")
	}
}
