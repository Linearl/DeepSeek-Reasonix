package devtools

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/applog"
	"strconv"
	"strings"
	"time"

	"reasonix/internal/config"
)

// Task 342: WebView2 CDP (Chrome DevTools Protocol) debug endpoint.
//
// The WebView2 browser environment is created exactly once per process with a
// fixed argument list, so the endpoint cannot be toggled live: the [desktop]
// experimental_cdp_debug_port switch is read once at desktop boot and a flip
// applies on the next restart (the Local-server settings section communicates
// this with the restart banner).
//
// tl1901（用户 20261130 四拍 / 宪法判据 D13）：开关恢复——tl1741 撤开关让
// endpoint 无条件常开，把本机可利用的攻击面摊给了每个用户；恢复后的正确默认
// 是关（ships off，铁律 2），归位「设置 → 本地服务」页。开启时安全姿态不变。
//
// Security posture (user ruling 2026-09-27, plan B "完整产品化"):
//   - ships OFF: with the zero value no browser argument is appended, no
//     endpoint file is written, and the process behaves byte-for-byte like a
//     build without the feature (关时不 setenv、不写 endpoint 文件);
//   - when ON the browser receives `--remote-debugging-port=0` by default:
//     Chromium picks a free ephemeral port (random, so the classic fixed 9222
//     collision is impossible) and binds it to loopback (127.0.0.1) only,
//     which is not reachable from other machines. A token/credential layer is
//     not part of the WebView2 CDP surface, so the posture rests on default
//     off + loopback-only + random port (ruling recorded in the task-342
//     body). tl2061 adds the [desktop] cdp_debug_port preference: 1-65535
//     pins the loopback port across restarts (an occupied port falls back to
//     the random posture with a WARN log); the binding address never changes.
//   - the resolved endpoint is written to
//     <REASONIX_HOME>/logs/desktop/cdp-endpoint.txt so tooling can read the
//     actual port instead of guessing; the file is removed on shutdown.
//
// The remote web child windows (app.RemoteWindowTicket) never enable the
// endpoint: they are single-purpose surfaces with no bindings.

const (
	// cdpEndpointFileEnv is the optional override for the endpoint file
	// location. Set by tests and the CDP verification harness; production
	// always uses the desktop log directory.
	cdpEndpointFileEnv = "REASONIX_CDP_ENDPOINT_FILE"

	// cdpEndpointFileName is the file written next to desktop.log when the
	// endpoint is live. `127.0.0.1:<port>` on a single line.
	cdpEndpointFileName = "cdp-endpoint.txt"
)

// cdpArmedFixedPort carries the fixed port THIS boot armed with (tl2061): set
// by PrepareCDPDebugEndpoint before the WebView2 browser environment is
// created, consumed by PublishCDPDebugEndpoint in the same process as the
// direct-probe discovery channel. 0 = random posture (no probe target).
var cdpArmedFixedPort int

// cdpDebugPortBrowserArg returns the WebView2 browser argument that enables
// the CDP debug endpoint, or "" when the switch is off (zero behaviour).
// port 0 requests the shipped random loopback posture; 1-65535 pins the port
// (tl2061). The extra environment channel (REASONIX_WEBVIEW2_EXTRA_ARGS) is
// appended separately by the vendored loader, so an operator can always widen
// the local debug surface by hand without this switch.
func cdpDebugPortBrowserArg(enabled bool, port int) string {
	if !enabled {
		return ""
	}
	return "--remote-debugging-port=" + strconv.Itoa(port)
}

// NormalizeCDPDebugPortPreference clamps a raw config value into the valid
// preference domain: 0 (random, the default) or 1-65535 (fixed). Out-of-range
// hand-written toml values (the setter rejects them, a hand edit does not)
// read as 0 — the shipped random posture — never as a bogus browser argument.
func NormalizeCDPDebugPortPreference(raw int) int {
	if raw < 0 || raw > 65535 {
		return 0
	}
	return raw
}

// CDPDebugPortPreferenceForBoot reads the tl2061 [desktop] cdp_debug_port
// preference from the user-global config (never project files — same trust
// rule as CDPDebugEnabledForBoot). Any load error keeps the zero behaviour:
// 0 = random ephemeral loopback port.
func CDPDebugPortPreferenceForBoot() int {
	cfg, err := config.LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return 0
	}
	return NormalizeCDPDebugPortPreference(cfg.Desktop.CDPDebugPort)
}

// cdpFixedPortBindable pre-checks that 127.0.0.1:<port> can still be bound
// before handing the port to Chromium (tl2061 occupied-port behaviour). The
// check closes its listener immediately — the bind window between this probe
// and the browser environment creation is a documented, narrow race; the
// publish-side probe catches the residual case (the endpoint file then stays
// truthful instead of lying about a port nothing serves).
func cdpFixedPortBindable(port int) bool {
	listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}

// CDPFixedPortServing probes the fixed CDP endpoint directly over HTTP
// (tl2061): GET /json/version is the same handshake the verification flow
// uses, so a positive probe is end-to-end evidence the browser debug server
// is live on that port. This is the fixed-port discovery channel that works
// regardless of where the WebView2 runtime put the DevToolsActivePort file.
func CDPFixedPortServing(port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// PrepareCDPDebugEndpoint arms the task-342 endpoint for this boot:
//
//  1. decide from the user-global config (default off — a load failure keeps
//     every earlier behaviour; never project files: an untrusted checkout must
//     not be able to open a debug port in a trusted desktop);
//  2. when on, resolve the tl2061 port preference: 0 = random loopback port
//     (shipped posture, zero migration); 1-65535 = fixed loopback port, but
//     only when it is still bindable — an occupied port falls back to the
//     random posture with a WARN log (startup never blocks on the debug
//     endpoint);
//  3. when off, touch nothing: no env var, no endpoint file (byte-for-byte
//     the pre-task-342 baseline);
//  4. pre-write the pending marker (port 0 removes any stale endpoint line)
//     so a port from a previous boot can never be mistaken for a live one
//     (armed path only — off writes nothing and removes any stale file).
//
// The remote web child path never reaches here (preparePrimaryDesktopRuntime
// is skipped for remoteWindowTicket processes).
func PrepareCDPDebugEndpoint() {
	cdpArmedFixedPort = 0
	enabled := CDPDebugEnabledForBoot()
	if !enabled {
		RemoveCDPDebugEndpointFile()
		clearStaleWebView2DebugPortFiles()
		return
	}
	// tl2061 验收⑤前置：清掉上一次 boot 留下的 DevToolsActivePort——浏览器
	// 调试服务器启动时会重建该文件，上一次 boot 的残留值（那个进程多半已经
	// 死了）一旦被本轮 publish 读到，endpoint 文件就会写进一个没人监听的
	// 假端口（装机实证：沙箱 boot 读到 %APPDATA% 里下午生产实例的陈旧值
	// 50263 并抢先落盘）。必须在武装时清，publish 才只可能读到本 boot 的
	// 浏览器亲口写下的端口。
	clearStaleWebView2DebugPortFiles()
	port := 0
	if pref := CDPDebugPortPreferenceForBoot(); pref > 0 {
		if cdpFixedPortBindable(pref) {
			port = pref
			cdpArmedFixedPort = pref
		} else {
			slog.Warn("desktop: CDP fixed debug port occupied; falling back to random port (set a free port or free it)", "port", pref)
		}
	}
	arg := cdpDebugPortBrowserArg(true, port)
	if current := strings.TrimSpace(os.Getenv("REASONIX_WEBVIEW2_EXTRA_ARGS")); current != "" {
		arg = current + " " + arg
	}
	os.Setenv("REASONIX_WEBVIEW2_EXTRA_ARGS", arg)
	writeCDPDebugEndpointFile(0)
	if port > 0 {
		slog.Info("desktop: CDP debug endpoint armed (loopback, fixed port)", "port", port, "file", cdpDebugEndpointFile())
		return
	}
	slog.Info("desktop: CDP debug endpoint armed (loopback, random port)", "file", cdpDebugEndpointFile())
}

// cdpDebugEndpointFile returns the path the resolved endpoint is written to.
// Empty when the log directory cannot be resolved.
func cdpDebugEndpointFile() string {
	if custom := strings.TrimSpace(os.Getenv(cdpEndpointFileEnv)); custom != "" {
		return custom
	}
	if home := config.MemoryUserDir(); home != "" {
		return filepath.Join(home, applog.DesktopLogDirName, applog.DesktopLogSubDir, cdpEndpointFileName)
	}
	return ""
}

// writeCDPDebugEndpointFile records `127.0.0.1:<port>` (or "off") for tooling.
// Best effort: a failed write must never block startup.
func writeCDPDebugEndpointFile(port int) {
	path := cdpDebugEndpointFile()
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if port <= 0 {
		// Pending: requested, but the browser child has not reported the
		// resolved port yet. A visible marker beats a missing file — tooling
		// can distinguish "endpoint coming up" from "nothing was armed".
		_ = os.WriteFile(path, []byte("pending\n"), 0o600)
		return
	}
	_ = os.WriteFile(path, []byte("127.0.0.1:"+strconv.Itoa(port)+"\n"), 0o600)
}

// RemoveCDPDebugEndpointFile clears the endpoint file on shutdown so a stale
// port can never be mistaken for a live one. Best effort.
func RemoveCDPDebugEndpointFile() {
	if path := cdpDebugEndpointFile(); path != "" {
		_ = os.Remove(path)
	}
}

// CDPDebugEnabledForBoot reports whether THIS process should enable the CDP
// debug endpoint. It reads the user-global config only (never project files:
// an untrusted checkout must not be able to open a debug port in a trusted
// desktop) and defaults to false on any load error — a failed config load can
// never silently open a local attack surface.
func CDPDebugEnabledForBoot() bool {
	cfg, err := config.LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Desktop.ExperimentalCDPDebugPort
}
