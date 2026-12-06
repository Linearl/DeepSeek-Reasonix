package devtools

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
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
	RemoveCDPDebugEndpointFile()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("endpoint file must be removed, stat err = %v", err)
	}
}

// The disabled arm is the zero-behaviour contract (铁律 2): no argument.
// tl2061: port 0 keeps the random loopback posture; 1-65535 pins the port.
func TestCDPDebugPortBrowserArgDisabled(t *testing.T) {
	if got := cdpDebugPortBrowserArg(false, 0); got != "" {
		t.Fatalf("disabled switch must return no browser argument, got %q", got)
	}
	if got := cdpDebugPortBrowserArg(true, 0); got != "--remote-debugging-port=0" {
		t.Fatalf("enabled switch must request the random loopback port, got %q", got)
	}
	if got := cdpDebugPortBrowserArg(true, 18234); got != "--remote-debugging-port=18234" {
		t.Fatalf("enabled switch must pass the fixed loopback port verbatim, got %q", got)
	}
}

// tl2061: the port preference normalizes into 0 / 1-65535 — out-of-range
// hand-written toml values read as 0 (random), never as a bogus argument.
func TestNormalizeCDPDebugPortPreference(t *testing.T) {
	for raw, want := range map[int]int{
		0: 0, 1: 1, 18234: 18234, 65535: 65535,
		-1: 0, 65536: 0, 999999: 0,
	} {
		if got := NormalizeCDPDebugPortPreference(raw); got != want {
			t.Fatalf("NormalizeCDPDebugPortPreference(%d) = %d, want %d", raw, got, want)
		}
	}
}

// tl2061 钉②：填 0（显式或缺省）→ 随机端口姿态回归（现行为逐字节不变）。
func TestPrepareCDPDebugEndpointExplicitZeroKeepsRandomPort(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")
	writeUserConfig(t, "[desktop]\nexperimental_cdp_debug_port = true\ncdp_debug_port = 0\n")

	PrepareCDPDebugEndpoint()
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != "--remote-debugging-port=0" {
		t.Fatalf("cdp_debug_port = 0 must keep --remote-debugging-port=0, got %q", got)
	}
	if cdpArmedFixedPort != 0 {
		t.Fatalf("cdp_debug_port = 0 must not arm a fixed probe port, got %d", cdpArmedFixedPort)
	}
}

// tl2061 钉①：固定端口未被占用 → 启动传固定端口 + 记住探测目标。
func TestPrepareCDPDebugEndpointFixedPortArmsFixedArg(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")
	free := freeLoopbackPort(t)
	writeUserConfig(t, fmt.Sprintf("[desktop]\nexperimental_cdp_debug_port = true\ncdp_debug_port = %d\n", free))

	PrepareCDPDebugEndpoint()
	want := fmt.Sprintf("--remote-debugging-port=%d", free)
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != want {
		t.Fatalf("fixed port must arm %q, got %q", want, got)
	}
	if cdpArmedFixedPort != free {
		t.Fatalf("fixed port must arm the probe target, got %d want %d", cdpArmedFixedPort, free)
	}
	data, err := os.ReadFile(endpointPath)
	if err != nil {
		t.Fatalf("fixed-port arm must still pre-write the pending marker: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "pending" {
		t.Fatalf("endpoint file = %q, want pending until publish resolves", got)
	}
}

// tl2061 钉③：固定端口被占用 → 回退随机端口 + 不设探测目标（WARN 日志的
// 可观测分支——行为确定性由本钉固化，日志文案 grep 锚 = "falling back to random"）。
func TestPrepareCDPDebugEndpointOccupiedFixedPortFallsBackToRandom(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")
	occupied := freeLoopbackPort(t)
	blocker, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(occupied))
	if err != nil {
		t.Fatalf("test setup: cannot occupy the port: %v", err)
	}
	defer blocker.Close()
	writeUserConfig(t, fmt.Sprintf("[desktop]\nexperimental_cdp_debug_port = true\ncdp_debug_port = %d\n", occupied))

	PrepareCDPDebugEndpoint()
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != "--remote-debugging-port=0" {
		t.Fatalf("occupied fixed port must fall back to --remote-debugging-port=0, got %q", got)
	}
	if cdpArmedFixedPort != 0 {
		t.Fatalf("occupied fixed port must not arm a probe target, got %d", cdpArmedFixedPort)
	}
}

// tl2061 钉④：越界手写值按 0（随机）处理，浏览器参数恒合法。
func TestPrepareCDPDebugEndpointOutOfRangePortReadsAsRandom(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")
	writeUserConfig(t, "[desktop]\nexperimental_cdp_debug_port = true\ncdp_debug_port = 70000\n")

	PrepareCDPDebugEndpoint()
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != "--remote-debugging-port=0" {
		t.Fatalf("out-of-range port must read as random, got %q", got)
	}
}

// tl2061: the fixed-port probe answers true only for a live HTTP endpoint.
func TestCDPFixedPortServing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			t.Errorf("probe path = %q, want /json/version", r.URL.Path)
		}
		fmt.Fprintln(w, "{}")
	}))
	defer srv.Close()
	serving := strings.TrimPrefix(strings.TrimPrefix(srv.URL, "http://"), "127.0.0.1:")
	port, err := strconv.Atoi(serving)
	if err != nil {
		t.Fatalf("test setup: bad httptest addr %q: %v", srv.URL, err)
	}
	if !CDPFixedPortServing(port) {
		t.Fatal("live /json/version endpoint must probe true")
	}
	if CDPFixedPortServing(1) {
		t.Fatal("port 1 (nothing listens) must probe false")
	}
	if CDPFixedPortServing(0) || CDPFixedPortServing(-5) || CDPFixedPortServing(65536) {
		t.Fatal("out-of-domain ports must probe false without dialing")
	}
}

// tl2061 钉⑤（陈旧值中毒修复，装机实证形态）：上一次 boot 的
// DevToolsActivePort 残留值在武装时必须被清——publish 只可能读到本轮
// 浏览器亲口写下的端口。破坏即红：去掉 Prepare 里的 clear 调用，残留
// 文件存活本钉即红。
func TestPrepareCDPDebugEndpointClearsStaleDevToolsActivePort(t *testing.T) {
	home := isolateDesktopUserDirs(t)
	// 沙箱根与实现同源：main.go sandboxWebviewUserDataPath = <REASONIX_HOME>/webview2。
	reasonixHome := os.Getenv("REASONIX_HOME")
	stale := []string{
		filepath.Join(reasonixHome, "webview2", "EBWebView", "DevToolsActivePort"),
		filepath.Join(reasonixHome, "webview2", "DevToolsActivePort"),
	}
	if appdata := os.Getenv("AppData"); appdata != "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatalf("test setup: %v", err)
		}
		stale = append(stale,
			filepath.Join(appdata, filepath.Base(exe), "EBWebView", "DevToolsActivePort"),
			filepath.Join(appdata, filepath.Base(exe), "DevToolsActivePort"),
		)
	}
	for _, path := range stale {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("59999\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(cdpEndpointFileEnv, filepath.Join(home, "cdp-endpoint.txt"))
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")
	writeUserConfig(t, "[desktop]\nexperimental_cdp_debug_port = true\n")

	PrepareCDPDebugEndpoint()
	for _, path := range stale {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("stale DevToolsActivePort must be cleared at arm time: %s (stat err = %v)", path, err)
		}
	}
}

// freeLoopbackPort reserves an ephemeral port and releases it for the test
// subject to bind (the classic :0 trick; the release→rebind race is a test-only
// flake risk Windows tolerates in practice).
func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("test setup: cannot reserve a free port: %v", err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// writeUserConfig isolates the user-global config file for one test case
// (PrepareCDPDebugEndpoint reads it once per boot; the desktop tests treat
// that file as the boot input).
func writeUserConfig(t *testing.T, body string) {
	t.Helper()
	cfgPath := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// PrepareCDPDebugEndpoint with the switch off (default install, no config key)
// must not touch the env channel and must not leave an endpoint file: the
// process environment and the file system are part of the zero-behaviour
// surface (tl1901 验收①④——默认安装/关闭后浏览器参数逐字节不变).
func TestPrepareCDPDebugEndpointOffKeepsEnvClean(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := t.TempDir()
	endpointPath := filepath.Join(dir, "cdp-endpoint.txt")
	t.Setenv(cdpEndpointFileEnv, endpointPath)
	t.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", "")

	PrepareCDPDebugEndpoint()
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

	PrepareCDPDebugEndpoint()
	if got := os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS"); got != "" {
		t.Fatalf("explicit false must not set REASONIX_WEBVIEW2_EXTRA_ARGS, got %q", got)
	}
	if _, err := os.Stat(endpointPath); !os.IsNotExist(err) {
		t.Fatalf("explicit false must remove stale endpoint file, stat err = %v", err)
	}
}

// PrepareCDPDebugEndpoint with the switch on must arm the env channel and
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

	PrepareCDPDebugEndpoint()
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

// CDPDebugEnabledForBoot defaults to false when no config exists at all —
// the default install never arms the endpoint (tl1901 验收①).
func TestCDPDebugEnabledForBootDefaultsOff(t *testing.T) {
	isolateDesktopUserDirs(t)
	if CDPDebugEnabledForBoot() {
		t.Fatal("missing config must read the zero value (endpoint off)")
	}
}
