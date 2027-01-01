// Command reasonix-desktop is the Wails shell around the Reasonix kernel: a native
// window hosting a webview frontend, with the Go-side control.Controller bound
// directly to the UI (no HTTP hop — bindings in, runtime events out). It lives in
// a nested module (reasonix/desktop) so the CGO/WebKit desktop build never touches
// the CLI's CGO_ENABLED=0 single-static-binary guarantee, while still importing
// the same internal/* kernel.
package main

import (
	"embed"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/applog"
	"reasonix/desktop/internal/desktop/boot"
	"reasonix/desktop/internal/desktop/devtools"
	"reasonix/desktop/internal/desktop/instances"
	"reasonix/desktop/internal/desktop/remote"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/desktop/internal/desktop/updater"
	"reasonix/desktop/internal/desktop/webview"
	"reasonix/desktop/internal/desktop/window"
	goruntime "runtime"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	// Blank imports wire compile-time built-ins into their registries, exactly as
	// cmd/reasonix does — boot.Build resolves providers/tools from these registries.
	"reasonix/internal/config"
	"reasonix/internal/homemigrate"
	"reasonix/internal/iostate"
	"reasonix/internal/plannedexit"
	_ "reasonix/internal/provider/anthropic"
	_ "reasonix/internal/provider/openai"
	_ "reasonix/internal/provider/responses"
	"reasonix/internal/skill"
	_ "reasonix/internal/tool/builtin"
)

// assets embeds the built frontend. `all:` so dotfiles (e.g. the dist .gitkeep
// that keeps this directive compilable before the first `pnpm build`) are
// included. A real run requires `pnpm build` (or `wails build`) to populate dist.
//
//go:embed all:frontend/dist
var assets embed.FS

// version is injected at build time via `wails build -ldflags "-X main.Version=..."`,
// mirroring cmd/reasonix/main.go. The auto-updater reads it (App.Version) to compare
// against the published theme.Manifest; an un-injected dev build stays "dev" and never
// prompts to update.
var version = "dev"

// buildTime is stamped by the build script (-X main.buildTime=...). The Settings >
// Updates page shows it under the version so a restart-and-update can be confirmed
// at a glance instead of inferred from behaviour (2026-09-15).
var buildTime = "unknown"

// channel records the build's release line, injected via
// `-X main.channel=preview`. Default "stable" tracks the public release;
// "preview" tracks the opt-in test line. Legacy "canary" builds are treated as
// preview for compatibility.
var channel = "stable"

// macSelfUpdate is injected as "true" only for Developer ID signed + notarized
// macOS release builds. Local/ad-hoc macOS builds keep the manual download path.
var macSelfUpdate = "false"

const (
	disableWebview2GPUEnv       = "REASONIX_DISABLE_WEBVIEW2_GPU"
	legacyDisableWebview2GPUEnv = "REASONIX_DESKTOP_DISABLE_WEBVIEW2_GPU"
	linuxDRIRenderNodeGlob      = "/dev/dri/renderD*"
)

func macSelfUpdateAllowed() bool {
	switch strings.ToLower(strings.TrimSpace(macSelfUpdate)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func windowsWebview2GPUDisabled() bool {
	for _, key := range []string{disableWebview2GPUEnv, legacyDisableWebview2GPUEnv} {
		if raw, ok := os.LookupEnv(key); ok {
			switch strings.ToLower(strings.TrimSpace(raw)) {
			case "1", "true", "yes", "on":
				return true
			case "0", "false", "no", "off", "":
				return false
			}
		}
	}
	return channel == "preview" || channel == "canary"
}

func linuxWebviewGpuPolicy(pattern string) linux.WebviewGpuPolicy {
	if linuxRendererCompatibilityMode() {
		return linux.WebviewGpuPolicyNever
	}
	matches, err := filepath.Glob(pattern)
	if err == nil {
		for _, path := range matches {
			f, err := os.OpenFile(path, os.O_RDWR, 0)
			if err == nil {
				_ = f.Close()
				return linux.WebviewGpuPolicyOnDemand
			}
		}
	}
	return linux.WebviewGpuPolicyNever
}

func preparePrimaryDesktopRuntime(app *App) {
	// Recovery remains active when optional diagnostics telemetry is disabled.
	installWebView2ProcessObserver(app)
	prepareDesktopDiagnostics(app)
	capturePendingUpdateHealthIdentity(app)
	// Task 342 / tl1901: the CDP debug endpoint must be decided before the
	// WebView2 browser environment is created (it happens inside wails.Run
	// when the window builds). Conditional arm — the [desktop]
	// experimental_cdp_debug_port switch ships off (zero behaviour), so by
	// default this is a no-op that only clears any stale endpoint file. The
	// resolved port lands in the endpoint file so the five-step CDP
	// verification flow can connect without guessing.
	devtools.PrepareCDPDebugEndpoint()
}

// sandboxWebviewUserDataPath returns the WebView2 user-data folder for
// REASONIX_HOME-sandboxed runs (tests / tl 1181 cold-start measurement): the
// go-webview2 default is a process-global %APPDATA% folder that two concurrent
// instances fight over. Empty string keeps the built-in default untouched.
func sandboxWebviewUserDataPath() string {
	home := strings.TrimSpace(os.Getenv("REASONIX_HOME"))
	if home == "" {
		return ""
	}
	return filepath.Join(home, "webview2")
}

// tl1980 metrics 趋势：进程级累计观测计数按节流落 logs/metrics/trend.jsonl
// （60s 最小间隔 + 回合收口触发；best-effort，装不上不连累主路径）。
func installDesktopTrendLog() {
	tabcore.AppTurnTraceHub.SetTrendLog(applog.NewTrendLog(applog.TrendLogPath()))
	tabcore.TrendVersion = version
	tabcore.TrendHydrateCounters = boot.HydrateTrendCounters
}

func main() {
	// tl 1163: the main-chain milestone origin — everything before this line
	// (Go runtime init, package inits) is what main_enter hides from the
	// boot:summary marks list. Pure计时，零行为。
	boot.BootTimelineNoteMark("main_enter")
	launchClock := boot.StartDesktopTiming()
	// 任务 846：home 指针文件应用 + 迁移期双开拒绝。必须发生在日志装配之前
	// （logs\desktop 也随 home 走），且在任何路径相关子系统解析 home 之前。
	// 缺省零行为：没有 home-pointer.json 时 ApplyHomePointerEnv 不动任何东西，
	// 与引入本段之前逐字节一致；显式 REASONIX_HOME 依旧优先（测试/CI 契约）。
	// 风险 4（单实例双开）：任一进程的迁移互斥锁存活时，第二实例直接退出
	// （exit 3）——此刻 home 树可能正处于 copy 中途，带病启动会读写两份 home。
	if homemigrate.MigrationInProgress() {
		fmt.Fprintln(os.Stderr, "reasonix-desktop: a home migration is in progress; refusing to start a second instance (task 846)")
		// tl2259: exit 3 is a PLANNED refusal, not a crash. Without the
		// registration the launcher watchdog would record death evidence and
		// burn its one restart on a process that will refuse again, and the
		// next boot would surface a crash report for it.
		if err := plannedexit.Register(plannedexit.ReasonMigrationRefused, ""); err != nil {
			println("reasonix-desktop: register planned migration refusal:", err.Error())
		}
		os.Exit(3)
	}
	if status, detail := config.ApplyHomePointerEnv(); status != config.HomePointerStatusNone {
		// Applied/fallback/env_override 都值得一行日志；none 保持静默（零行为）。
		slog.Info("desktop: home pointer applied", "status", string(status), "detail", detail)
	}
	// tl1977 steer②: IO slow-state sink under the applied home. The boot
	// summary consumes it (read + reset) and surfaces the previous run's
	// canonical-timeout / lock-wait / git-root-timeout aggregate as prev_io_*
	// attrs — after an IO-storm crash the next boot names the storm in its
	// summary line.
	iostate.SetStatePath(filepath.Join(config.MemoryUserDir(), "diagnostics", "io-slow-state.json"))
	// Rolling file logging first: every later goroutine, http.Server, and
	// slog line lands in logs\desktop\desktop.log instead of a console the
	// GUI subsystem does not have (fd=2 writes are lost on Windows GUI).
	applog.InstallDesktopLogging()
	installDesktopTrendLog()
	// tl1977 steer③: pin this boot's provenance into the log before anything
	// else happens — launch mode (update-restart marker present) plus the
	// previous abnormal exit's PID/code/class read-only from the launcher's
	// death record (never consumed here; lifecycle owns consumption).
	logBootLaunchContext()
	slog.Info("boot: timing origin", "origin", launchClock.Source, "origin_epoch_ms", launchClock.StartMS,
		"origin_to_boot_init_ms", boot.BootTimelineStartedAt.UnixMilli()-launchClock.StartMS)
	prepareLinuxRendererCompatibilityEnvironment()
	// Detached macOS self-update child: wait for the old PID, hold the shared
	// repair mutation lock, then swap the .app bundle. Must run before Wails.
	if handled, exitCode := updater.MaybeRunMacUpdateHandoff(os.Args[1:]); handled {
		// tl2259: the detached self-update child's exit is planned work, not a
		// crash — register before exiting (any exit code).
		if err := plannedexit.Register(plannedexit.ReasonMacUpdateHandoff, strconv.Itoa(exitCode)); err != nil {
			println("reasonix-desktop: register planned mac update handoff:", err.Error())
		}
		os.Exit(exitCode)
	}
	capturePreviousFatalCrash()
	installFatalCrashOutput()
	// Task 1018 ②: every voluntary exit from here on (superseded relaunch,
	// refused remote window, normal shutdown) removes its own sink stub — a
	// voluntary exit never carries dump content, so the stub would only litter
	// the next boot's scan surface. The os.Exit paths (update install, zoom
	// relaunch, shutdown watchdog) skip defers by design; their header-only
	// stubs keep being cleaned by the next boot's scan, which never misreads
	// them as crash evidence (task 377).
	defer removeOwnFatalCrashSink()
	// Task 188: register WER LocalDumps early so native/OOM deaths — the class
	// debug.SetCrashOutput cannot see — still leave a minidump behind. Best
	// effort; logs and continues.
	installWERLocalDumps()
	// Task 188: deliberate-crash acceptance — both crash channels above must be
	// armed first. Unset in production; a no-op on empty.
	runCrashTest(crashTestMode())

	launch := parseDesktopLaunchArgs(os.Args[1:])
	if maybeRelaunchPrimaryIfSuperseded(launch) {
		return
	}

	app := NewApp()
	title := "Reasonix"
	singleInstance := instances.SingleInstanceLock(app.secondInstanceLaunch)
	appMenu := app.createAppMenu()
	dragAndDrop := &options.DragAndDrop{EnableFileDrop: true}
	bindings := []any{app}
	remoteWindow := launch.RemoteWindowTicket != ""

	if remoteWindow {
		// A remote web child window: a second Reasonix process that hosts the
		// SSH Serve page for one remote host. It deliberately skips local
		// runtimes (tabs, tray, heartbeat, providers) and exposes no Wails
		// bindings, local menus, or file drops, so it can never act as a second
		// local app. Its single-instance identity is per owner and host, so one
		// Desktop reuses its window while a restarted Desktop cannot adopt an
		// unregistered survivor from the prior process.
		if launch.RemoteWindowHostKey == "" || !isRemoteWindowOwnerID(launch.RemoteWindowOwnerID) || launch.RemoteWindowParentPID <= 0 {
			println("Error: remote window ticket requires valid host and owner identities")
			return
		}
		app.RemoteWindowTicket = launch.RemoteWindowTicket
		app.RemoteWindowHostKey = launch.RemoteWindowHostKey
		app.RemoteWindowOwnerID = launch.RemoteWindowOwnerID
		app.RemoteWindowParentPID = launch.RemoteWindowParentPID
		singleInstance = instances.RemoteWindowSingleInstanceLock(app.RemoteWindowHostKey, app.RemoteWindowOwnerID, app.secondInstanceRemoteWindow)
		appMenu = nil
		dragAndDrop = &options.DragAndDrop{DisableWebViewDrop: true}
		bindings = nil
	} else {
		preparePrimaryDesktopRuntime(app)
		defer app.releaseDesktopDiagnosticsOwnership()
	}

	width, height := window.InitialDesktopWindowSize(remoteWindow)
	zoomFactor := window.InitialDesktopZoomFactor()
	boot.SetIdentity(version, channel)

	// On Linux, cover JavaScriptCore's lazy signal-handler installation window.
	// Other platforms provide a no-op implementation.
	webview.ScheduleWebKitSignalHandlerRepair()

	// tl 1163: everything after this point (window creation, WebView2
	// environment, frontend page load) hides inside wails.Run until the
	// OnStartup callback fires — the pre_wails_done → startup_cb gap IS the
	// WebView2 cold-start segment the 941ms baseline could not attribute.
	boot.BootTimelineNoteMark("pre_wails_done")
	err := wails.Run(&options.App{
		Title:     title,
		Width:     width,
		Height:    height,
		Frameless: window.DesktopWindowFrameless(goruntime.GOOS, remoteWindow),
		Logger:    newCrashCaptureLogger(app),
		MinWidth:  760,
		MinHeight: 480,
		// Match the dark UI shell so the initial webview background doesn't flash
		// white before CSS loads — particularly visible on WebKitGTK.
		BackgroundColour: &options.RGBA{R: 26, G: 26, B: 46, A: 255},
		AssetServer: &assetserver.Options{
			Assets: assets,
			Middleware: assetserver.ChainMiddleware(
				app.remoteWindowAssetMiddleware(),
				app.jsProfilingMiddleware(),
				desktopremote.RemoteMarkdownImageMiddleware(),
				app.workspaceMediaMiddleware(),
				themeAssetMiddleware(),
			),
		},
		OnStartup:          app.startup,
		OnDomReady:         app.domReady,
		OnBeforeClose:      app.beforeClose,
		OnShutdown:         app.shutdown,
		Bind:               bindings,
		SingleInstanceLock: singleInstance,

		// Start hidden — domReady positions and shows the window after restoring
		// geometry, so the user never sees the default size/position flash.
		StartHidden: true,

		// Native application menu (File > Settings, Edit, Window).
		Menu: appMenu,

		// Native OS file drops: the webview withholds dropped files' paths from the
		// HTML drop event, so the frontend (composer) reads them via runtime.OnFileDrop
		// against the --wails-drop-target element instead.
		DragAndDrop: dragAndDrop,

		// per-platform adaptation (see desktop/README.md for the rationale)
		Mac: &mac.Options{
			// Inset traffic-lights over a frameless-feeling header; the frontend
			// leaves a drag region at the top (CSS --wails-draggable).
			TitleBar: mac.TitleBarHiddenInset(),
			// Follow the OS appearance so the title bar matches light/dark system
			// preference instead of being locked to dark.
			Appearance: mac.DefaultAppearance,
		},
		Windows: &windows.Options{
			// Follow the OS theme so the title bar matches light/dark system
			// preference instead of being locked to dark.
			Theme:                windows.SystemDefault,
			ZoomFactor:           zoomFactor,
			WebviewGpuIsDisabled: windowsWebview2GPUDisabled(),
			// tl 1181 定位测量（仅 REASONIX_HOME 显式设置时生效）：go-webview2
			// 缺省把 WebView2 用户数据目录放在全局 %APPDATA%\reasonix-desktop.exe\
			// EBWebView（见 cdp_debug_port_windows.go 注释），不随 home 走——
			// 测量沙箱实例与用户真实实例会争用同一目录锁，wails.Run 早期即失败
			// 退出。REASONIX_HOME 已是测试/CI 的 home 隔离约定（config.ReasonixHomeDir
			// 同源），此处把 WebView2 数据目录一并收进沙箱；生产（env 未设）
			// 返回空串，dataPath 走 go-webview2 既有缺省，逐字节不变。
			WebviewUserDataPath: sandboxWebviewUserDataPath(),
		},
		Linux: &linux.Options{
			ProgramName: "Reasonix",
			// WebKitGTK GPU compositing is inconsistent across distros/drivers and
			// is the one real cross-platform rough edge for a Go+webview stack:
			// "always" can yield blank or flickering webviews on some setups, so
			// we let the webview decide on demand when a render node is usable, and
			// disable acceleration when remote/software-rendered sessions cannot
			// access /dev/dri.
			WebviewGpuPolicy: linuxWebviewGpuPolicy(linuxDRIRenderNodeGlob),
		},
	})
	if err != nil {
		println("Error:", err.Error())
	}
}

// desktopLaunchOptions captures legacy argv that old installers/shortcuts may
// still pass. Fields are accepted and ignored so migration never crashes on
// unknown product switches.
type desktopLaunchOptions struct {
	// LegacySafeModeArg is true when --safe-mode was present. v1.20+ ignores it.
	LegacySafeModeArg bool
	// RemoteWindowTicket is the one-shot ticket name for an SSH remote web
	// window child process. The URL and Serve token never appear in argv.
	RemoteWindowTicket string
	// RemoteWindowHostKey is the non-secret per-host digest that derives the
	// child window's single-instance identity and validates the ticket.
	RemoteWindowHostKey string
	// RemoteWindowOwnerID scopes same-host reuse to the primary Desktop process
	// that spawned the child. RemoteWindowParentPID lets the child close when
	// that owner and its loopback SSH tunnel disappear.
	RemoteWindowOwnerID   string
	RemoteWindowParentPID int
}

func parseDesktopLaunchArgs(args []string) desktopLaunchOptions {
	var out desktopLaunchOptions
	for _, arg := range args {
		switch {
		case arg == "--safe-mode" || arg == "-safe-mode":
			out.LegacySafeModeArg = true
		case arg == "launch" || arg == "--detach":
			// Legacy launch tokens from old shortcuts. They produce no behavior.
		case strings.HasPrefix(arg, remoteWindowTicketArgPrefix):
			out.RemoteWindowTicket = strings.TrimPrefix(arg, remoteWindowTicketArgPrefix)
		case strings.HasPrefix(arg, remoteWindowHostArgPrefix):
			out.RemoteWindowHostKey = strings.TrimPrefix(arg, remoteWindowHostArgPrefix)
		case strings.HasPrefix(arg, remoteWindowOwnerArgPrefix):
			out.RemoteWindowOwnerID = strings.TrimPrefix(arg, remoteWindowOwnerArgPrefix)
		case strings.HasPrefix(arg, remoteWindowParentArgPrefix):
			out.RemoteWindowParentPID, _ = strconv.Atoi(strings.TrimPrefix(arg, remoteWindowParentArgPrefix))
		}
	}
	return out
}

// tl1942 批次A：updater 包的 macOS 自更标志注入（读 ldflags 变量 macSelfUpdate，
// -X 目标必须留在 main 包）。init 保证先于任何 updater 调用。
func init() {
	skill.UsageVersion = version
	updater.MacSelfUpdateAllowed = macSelfUpdateAllowed
	// tl2161：macOS 更新事务 fromVersion 注入（同上模式）。
	updater.CurrentVersion = version
}
