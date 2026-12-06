//go:build windows

package devtools

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// PublishCDPDebugEndpoint resolves the actual debug port of the WebView2
// browser and writes it to the endpoint file (task 342).
//
// With `--remote-debugging-port=0` Chromium picks a free ephemeral port,
// binds it to loopback, and records the resolved port in the
// `DevToolsActivePort` file at the root of its user-data folder (first line:
// port, second line: the browser target path). That file is the canonical,
// race-free discovery channel — scraping process command lines is useless
// here because child processes only echo the literal `=0` we passed in.
//
// DevToolsActivePort appears shortly after the browser environment finishes
// creating, so discovery polls for a bounded 20 seconds and then gives up:
// the endpoint file keeps saying "pending", which the verification flow
// treats as "endpoint did not come up". Best effort end to end — no failure
// here may block or crash the desktop.
//
// tl2061 adds a second discovery channel for the fixed-port posture: when
// this boot armed a fixed port (cdpArmedFixedPort set by Prepare), the poll
// also probes http://127.0.0.1:<port>/json/version directly, so the endpoint
// file converges to the truth even when the DevToolsActivePort file lives in
// a folder this discovery cannot resolve. A DevToolsActivePort port that
// disagrees with the requested fixed port is logged (the file wins — it is
// the browser's own word about where the server actually listens).
func PublishCDPDebugEndpoint() {
	fixed := cdpArmedFixedPort
	go func() {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if port := findWebView2DebugPort(); port > 0 {
				if fixed > 0 && port != fixed {
					slog.Warn("desktop: CDP debug endpoint port mismatch (DevToolsActivePort wins)", "requested", fixed, "actual", port)
				}
				writeCDPDebugEndpointFile(port)
				slog.Info("desktop: CDP debug endpoint ready", "endpoint", "127.0.0.1:"+strconv.Itoa(port))
				return
			}
			if fixed > 0 && CDPFixedPortServing(fixed) {
				writeCDPDebugEndpointFile(fixed)
				slog.Info("desktop: CDP debug endpoint ready (fixed port verified via /json/version)", "endpoint", "127.0.0.1:"+strconv.Itoa(fixed))
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		slog.Warn("desktop: CDP debug endpoint did not report a port in time")
	}()
}

// findWebView2DebugPort reads the resolved port from the WebView2 browser's
// DevToolsActivePort file inside the user-data folder. Chromium's embedded
// (non-headless) remote debugging binds to loopback only, which together
// with the ephemeral port is the security posture of this switch. Returns 0
// when the file is not there (yet). tl2061: every known user-data root is
// probed (the sandboxed and the derived one); Prepare cleared the previous
// boot's copies at arm time, so any file this reader finds was written by
// THIS boot's browser — the endpoint file contract (pending pre-write per
// armed boot, publish resolve within the poll window) stays honest.
func findWebView2DebugPort() int {
	for _, dir := range webView2UserDataDirs() {
		for _, candidate := range []string{
			// The WebView2 runtime puts the browser data in an EBWebView
			// subfolder of the user-data folder it was given.
			filepath.Join(dir, "EBWebView", "DevToolsActivePort"),
			// ...and tolerate a runtime that writes it straight into the
			// given folder (observed shape across WebView2 versions).
			filepath.Join(dir, "DevToolsActivePort"),
		} {
			data, err := os.ReadFile(candidate)
			if err != nil {
				continue
			}
			// First line = port; second = the browser target path.
			for i := 0; i < len(data); i++ {
				if data[i] == '\n' || data[i] == '\r' {
					data = data[:i]
					break
				}
			}
			port, err := strconv.Atoi(string(data))
			if err != nil || port <= 0 || port > 65535 {
				continue
			}
			return port
		}
	}
	return 0
}

// clearStaleWebView2DebugPortFiles removes DevToolsActivePort files left by a
// previous boot in every known user-data root (tl2061: the stale-值 poison fix —
// the browser overwrites the file when its debug server starts, but until then
// the previous boot's value is a lie about a process that is usually dead;
// 装机实证: a sandboxed boot read %APPDATA%'s stale 50263 from a dead
// production instance and publish wrote it before the real browser reported).
// Called from PrepareCDPDebugEndpoint on both the armed and the off path, so
// publish can only ever read a file the current boot's browser wrote.
// Cross-instance note: deleting the file can only ever disturb another
// instance's publish within its 20s poll window — the browser recreates the
// file on debug-server start, so the next poll converges again.
func clearStaleWebView2DebugPortFiles() {
	for _, dir := range webView2UserDataDirs() {
		for _, candidate := range []string{
			filepath.Join(dir, "EBWebView", "DevToolsActivePort"),
			filepath.Join(dir, "DevToolsActivePort"),
		} {
			_ = os.Remove(candidate)
		}
	}
}

// webView2UserDataDirs mirrors every user-data folder shape desktop/main.go
// and the vendored go-webview2 loader can produce (tl2061 pending-flaw fix —
// the old hardcode only matched one shape, so sandboxed runs and dev-named
// binaries never resolved and the endpoint file stayed "pending" forever):
//
//   - REASONIX_HOME set (tests / tl1181 measurement sandbox): main.go
//     sandboxWebviewUserDataPath passes <home>/webview2 to windows.Options
//     WebviewUserDataPath;
//   - otherwise go-webview2 derives the folder as
//     %APPDATA%\<running exe file name> (pkg/edge/chromium.go — dataPath
//     fallback via GetModuleFileName). The running name, not a hardcoded
//     "reasonix-desktop.exe": wails dev builds a -dev binary whose browser
//     data lands in its own folder.
//
// The WebView2 runtime then creates an EBWebView subfolder inside whichever
// folder it was given (findWebView2DebugPort probes both layouts).
func webView2UserDataDirs() []string {
	var dirs []string
	if home := strings.TrimSpace(os.Getenv("REASONIX_HOME")); home != "" {
		dirs = append(dirs, filepath.Join(home, "webview2"))
	}
	appdata := os.Getenv("APPDATA")
	if appdata != "" {
		name := "reasonix-desktop.exe"
		if exe, err := os.Executable(); err == nil && filepath.Base(exe) != "" {
			name = filepath.Base(exe)
		}
		dirs = append(dirs, filepath.Join(appdata, name))
	}
	return dirs
}
