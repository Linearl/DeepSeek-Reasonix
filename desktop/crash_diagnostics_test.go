package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/internal/repair"
)

func TestParseWebView2ProcessFailure(t *testing.T) {
	kind, ok := parseWebView2ProcessFailure("windows | WebVie2wProcess failed with kind 6")
	if !ok || kind != 6 {
		t.Fatalf("kind=%d ok=%v", kind, ok)
	}
	if _, ok := parseWebView2ProcessFailure("unrelated failure"); ok {
		t.Fatal("unrelated log message matched WebView2 failure")
	}
}

func TestWebView2ProcessFailureReportIsStructured(t *testing.T) {
	report := webView2ProcessFailureReportWithContext(2, 3, "132.0.2957.140")
	if report.Source != "web.runtime.fallback" || report.Label != "windows.webview2.process_failed" {
		t.Fatalf("report = %+v", report)
	}
	if report.FingerprintHint != "web.runtime.webview2.render_process_unresponsive.unknown.unknown" {
		t.Fatalf("fingerprint hint = %q", report.FingerprintHint)
	}
	for _, want := range []string{"runtime version: 132.0.2957.140", "same-process occurrence: 3", "exit code: unavailable"} {
		if !strings.Contains(report.Message, want) {
			t.Fatalf("report message missing %q: %s", want, report.Message)
		}
	}
}

func TestWebView2FailureTrackerDeduplicatesSessionBursts(t *testing.T) {
	var tracker webView2FailureTracker
	base := time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)
	if occurrence, report := tracker.observe(2, base); occurrence != 1 || !report {
		t.Fatalf("first observation = (%d, %v)", occurrence, report)
	}
	if occurrence, report := tracker.observe(2, base.Add(time.Minute)); occurrence != 2 || report {
		t.Fatalf("burst observation = (%d, %v)", occurrence, report)
	}
	if occurrence, report := tracker.observe(2, base.Add(webView2FailureReportCooldown)); occurrence != 3 || !report {
		t.Fatalf("post-cooldown observation = (%d, %v)", occurrence, report)
	}
	if occurrence, report := tracker.observe(6, base.Add(time.Minute)); occurrence != 1 || !report {
		t.Fatalf("different kind observation = (%d, %v)", occurrence, report)
	}
}

func TestWebView2NativeFailureClassification(t *testing.T) {
	tests := []struct {
		name     string
		event    webView2NativeEvent
		kind     string
		outcome  string
		recovery string
	}{
		// tl1530 C 档: kind=0 always gets the restart flow (a browser process
		// cannot be reloaded in place), so the report names it "restart"
		// instead of the misleading not_applicable.
		{name: "browser fatal", event: webView2NativeEvent{Kind: 0, ReasonAvailable: true, Reason: 3}, kind: "crash", outcome: "fatal_app_exit", recovery: webView2RecoveryBrowserRestart},
		{name: "renderer recovered", event: webView2NativeEvent{Kind: 1, Recovery: webView2RecoverySucceeded}, kind: "performance", outcome: "recovered", recovery: webView2RecoverySucceeded},
		{name: "renderer recovery failed", event: webView2NativeEvent{Kind: 2, Recovery: webView2RecoveryFailed}, kind: "exception", outcome: "recovery_failed", recovery: webView2RecoveryFailed},
		// tl1589: the three subdivided failure paths inherit reload_failed's
		// escalation semantics — each reports as exception/recovery_failed and
		// keeps its own name in the recovery field.
		{name: "renderer reload call error", event: webView2NativeEvent{Kind: 2, Recovery: webView2RecoveryReloadError}, kind: "exception", outcome: "recovery_failed", recovery: webView2RecoveryReloadError},
		{name: "renderer reload window timeout", event: webView2NativeEvent{Kind: 1, Recovery: webView2RecoveryReloadTimeout}, kind: "exception", outcome: "recovery_failed", recovery: webView2RecoveryReloadTimeout},
		{name: "renderer reload nav failed", event: webView2NativeEvent{Kind: 2, Recovery: webView2RecoveryNavFailed}, kind: "exception", outcome: "recovery_failed", recovery: webView2RecoveryNavFailed},
		{name: "gpu degraded", event: webView2NativeEvent{Kind: 6}, kind: "performance", outcome: "degraded", recovery: webView2RecoveryNotApplicable},
		// A browser exit code of 0x40010004 (DBG_TERMINATE_PROCESS) is the
		// kernel's "someone called TerminateProcess on it" verdict, i.e. a
		// system shutdown/logoff or an external killer, not a WebView2 crash.
		// Task 1041: these must stay out of the crash bucket so real browser
		// crashes are not diluted.
		{name: "browser terminated externally", event: webView2NativeEvent{Kind: 0, ReasonAvailable: true, Reason: 0, ExitCode: exitCodeTerminatedExternally, ExitCodeAvailable: true}, kind: "performance", outcome: "terminated_externally", recovery: webView2RecoveryBrowserRestart},
		{name: "browser access violation", event: webView2NativeEvent{Kind: 0, ReasonAvailable: true, Reason: 3, ExitCode: -1073741819, ExitCodeAvailable: true}, kind: "crash", outcome: "fatal_app_exit", recovery: webView2RecoveryBrowserRestart},
		{name: "browser stack buffer overrun", event: webView2NativeEvent{Kind: 0, ReasonAvailable: true, Reason: 3, ExitCode: -1073740791, ExitCodeAvailable: true}, kind: "crash", outcome: "fatal_app_exit", recovery: webView2RecoveryBrowserRestart},
		// Renderer terminations never carry the browser-kill code's meaning:
		// the helper only reclassifies browser (kind 0) events.
		{name: "renderer with external code stays classified", event: webView2NativeEvent{Kind: 1, ExitCode: exitCodeTerminatedExternally, ExitCodeAvailable: true, Recovery: webView2RecoverySucceeded}, kind: "performance", outcome: "recovered", recovery: webView2RecoverySucceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, outcome := webView2NativeFailureReport(tt.event, "132.0.1", true)
			if report.Kind != tt.kind || outcome != tt.outcome || report.WebRuntime == nil || report.WebRuntime.Recovery != tt.recovery {
				t.Fatalf("report=%+v diagnostic=%+v outcome=%q", report, report.WebRuntime, outcome)
			}
		})
	}
}

// Task 1041: exit-code semantics must survive into the report itself, so a
// triager never has to hand-decode 1073807364 to learn "this was not a crash".
func TestWebView2ExternallyTerminatedBrowserIsClassifiedInTheReport(t *testing.T) {
	report, outcome := webView2NativeFailureReport(webView2NativeEvent{
		Kind:              0,
		Reason:            0,
		ReasonAvailable:   true,
		ExitCode:          exitCodeTerminatedExternally,
		ExitCodeAvailable: true,
	}, "155.0.4283.62", false)

	if report.Kind != "performance" || outcome != "terminated_externally" {
		t.Fatalf("kind=%q outcome=%q: a shutdown kill must not be reported as a crash", report.Kind, outcome)
	}
	if report.WebRuntime.ExitCodeClass != "terminated_externally" {
		t.Fatalf("exit code class = %q", report.WebRuntime.ExitCodeClass)
	}
	if report.WebRuntime.ExitCode == nil || int64(*report.WebRuntime.ExitCode) != exitCodeTerminatedExternally {
		t.Fatalf("raw exit code = %v, keep it for forensics", report.WebRuntime.ExitCode)
	}
	for _, want := range []string{"exit code: 1073807364", "exit code class: terminated_externally"} {
		if !strings.Contains(report.Message, want) {
			t.Fatalf("report message missing %q: %s", want, report.Message)
		}
	}
	// Fingerprint still separates this bucket from genuine browser crashes.
	if report.FingerprintHint != "web.runtime.webview2.browser_process_exited.unexpected.1073807364" {
		t.Fatalf("fingerprint = %q", report.FingerprintHint)
	}
}

// Task 1041: an unknown exit code must stay a crash. Reclassifying on a guess
// would trade telemetry pollution for silently lost real crashes.
func TestWebView2UnknownBrowserExitCodeStaysACrash(t *testing.T) {
	for _, code := range []int32{0, 1, -1073741819 /* STATUS_ACCESS_VIOLATION */, -1073740791 /* STATUS_STACK_BUFFER_OVERRUN */, 0x40010006} {
		event := webView2NativeEvent{Kind: 0, ReasonAvailable: true, Reason: 3, ExitCode: code, ExitCodeAvailable: true}
		report, outcome := webView2NativeFailureReport(event, "155.0.4283.62", false)
		if report.Kind != "crash" || outcome != "fatal_app_exit" {
			t.Fatalf("exit code %#x classified as kind=%q outcome=%q", code, report.Kind, outcome)
		}
		if report.WebRuntime.ExitCodeClass != "" {
			t.Fatalf("exit code %#x must not claim a class, got %q", code, report.WebRuntime.ExitCodeClass)
		}
	}
	// Without an observed exit code there is no evidence of external
	// termination, so the crash classification is unchanged.
	report, outcome := webView2NativeFailureReport(webView2NativeEvent{Kind: 0, ReasonAvailable: true, Reason: 3}, "155.0.4283.62", false)
	if report.Kind != "crash" || outcome != "fatal_app_exit" {
		t.Fatalf("exit-code-less browser failure = kind=%q outcome=%q", report.Kind, outcome)
	}
}

func TestWebView2ExitCodeClassLineIsNeverEmpty(t *testing.T) {
	if got := exitCodeClassLine(""); got != "unknown" {
		t.Fatalf("empty class = %q", got)
	}
	if got := exitCodeClassLine("terminated_externally"); got != "terminated_externally" {
		t.Fatalf("class = %q", got)
	}
}

func TestWebView2NativeFailureSanitizesModuleAndFingerprint(t *testing.T) {
	report, _ := webView2NativeFailureReport(webView2NativeEvent{
		Kind:                2,
		Reason:              1,
		ReasonAvailable:     true,
		ExitCode:            259,
		ExitCodeAvailable:   true,
		FailureSourceModule: `C:\Users\alice\Security Suite\inject.dll`,
		Recovery:            webView2RecoveryFailed,
	}, "", false)
	if got := report.WebRuntime.FailureSourceModule; got != "inject.dll" {
		t.Fatalf("failure source module = %q", got)
	}
	if strings.Contains(report.Message, `C:\Users`) || strings.Contains(report.FingerprintHint, "259") {
		t.Fatalf("report leaked a path or fingerprinted STILL_ACTIVE: %+v", report)
	}
	// tl1589: renderer fingerprints name the recovery path (here the legacy
	// reload_failed value), while STILL_ACTIVE stays excluded from the tail.
	if report.FingerprintHint != "web.runtime.webview2.render_process_unresponsive.unresponsive.reload_failed.unknown" {
		t.Fatalf("fingerprint = %q", report.FingerprintHint)
	}
}

// tl1589 (issue #93): the three renderer recovery failure paths must be
// attributable from a single telemetry payload — the recovery field names the
// exact path and the fingerprint varies with it, so each path groups (and
// triages) separately. The issue instance's shape
// (render_process_unresponsive.unresponsive.<path>.unknown) pins the segment
// order; browser fingerprints keep the recovery-less shape.
func TestWebView2RendererRecoveryPathsAreAttributable(t *testing.T) {
	event := webView2NativeEvent{
		Kind:              2,
		Reason:            1,
		ReasonAvailable:   true,
		ExitCode:          exitCodeStillActive,
		ExitCodeAvailable: true,
	}
	fingerprints := make(map[string]string, 3)
	for _, recovery := range []string{webView2RecoveryReloadError, webView2RecoveryReloadTimeout, webView2RecoveryNavFailed} {
		event.Recovery = recovery
		report, outcome := webView2NativeFailureReport(event, "157.0.4341.57", false)
		if report.WebRuntime == nil || report.WebRuntime.Recovery != recovery {
			t.Fatalf("path %q: report recovery = %v, want the path named verbatim", recovery, report.WebRuntime)
		}
		if report.Kind != "exception" || outcome != "recovery_failed" {
			t.Fatalf("path %q: kind=%q outcome=%q, want exception/recovery_failed (escalation semantics of the reload_failed they replace)", recovery, report.Kind, outcome)
		}
		want := "web.runtime.webview2.render_process_unresponsive.unresponsive." + recovery + ".unknown"
		if report.FingerprintHint != want {
			t.Fatalf("path %q: fingerprint = %q, want %q", recovery, report.FingerprintHint, want)
		}
		fingerprints[recovery] = report.FingerprintHint
	}
	if len(fingerprints) != 3 {
		t.Fatalf("collected %d distinct path pins, want 3", len(fingerprints))
	}

	// The exited form (kind 1) carries the same attribution dimension.
	exited, outcome := webView2NativeFailureReport(webView2NativeEvent{
		Kind: 1, Recovery: webView2RecoveryReloadTimeout,
	}, "157.0.4341.57", false)
	if exited.FingerprintHint != "web.runtime.webview2.render_process_exited.unknown.reload_timeout.unknown" {
		t.Fatalf("exited fingerprint = %q", exited.FingerprintHint)
	}
	if exited.Kind != "exception" || outcome != "recovery_failed" {
		t.Fatalf("exited kind=%q outcome=%q, want exception/recovery_failed", exited.Kind, outcome)
	}

	// A renderer failure without recovery knowledge still fingerprints (the
	// segment normalizes to not_applicable instead of vanishing).
	bare, _ := webView2NativeFailureReport(webView2NativeEvent{Kind: 2}, "", false)
	if bare.FingerprintHint != "web.runtime.webview2.render_process_unresponsive.unknown.not_applicable.unknown" {
		t.Fatalf("bare renderer fingerprint = %q", bare.FingerprintHint)
	}

	// Browser fingerprints keep the old shape (recovery is constant there —
	// an extra segment would churn every existing browser fingerprint).
	browser, _ := webView2NativeFailureReport(webView2NativeEvent{
		Kind: 0, Reason: 3, ReasonAvailable: true, ExitCode: -1073741819, ExitCodeAvailable: true,
	}, "157.0.4341.57", false)
	if browser.FingerprintHint != "web.runtime.webview2.browser_process_exited.crashed.-1073741819" {
		t.Fatalf("browser fingerprint = %q, want the recovery-less shape", browser.FingerprintHint)
	}
}

func TestWebKitNativeFailureClassification(t *testing.T) {
	context := webRuntimeContext{Engine: "webkitgtk", RuntimeVersion: "2.42.5", GPUMode: "on_demand"}
	recovered, outcome, failure := webKitNativeFailureReport(webKitNativeEvent{reason: 0, recovery: webKitRecoverySucceeded, runtimeContext: context})
	if recovered.Kind != "performance" || outcome != "recovered" || failure != "webkitgtk.web_process.crashed" {
		t.Fatalf("recovered report=%+v outcome=%q failure=%q", recovered, outcome, failure)
	}
	if recovered.WebRuntime == nil || recovered.WebRuntime.Engine != "webkitgtk" || recovered.WebRuntime.GPUMode != "on_demand" {
		t.Fatalf("runtime diagnostic=%+v", recovered.WebRuntime)
	}
	failed, outcome, _ := webKitNativeFailureReport(webKitNativeEvent{reason: 1, recovery: webKitRecoveryFailed, runtimeContext: context})
	if failed.Kind != "exception" || outcome != "recovery_failed" || failed.WebRuntime.Reason != "out_of_memory" {
		t.Fatalf("failed report=%+v outcome=%q", failed, outcome)
	}
	degraded, outcome, _ := webKitNativeFailureReport(webKitNativeEvent{reason: 99, recovery: webKitRecoveryNotApplicable, runtimeContext: context})
	if degraded.Kind != "performance" || outcome != "degraded" || degraded.WebRuntime.Reason != "unknown" {
		t.Fatalf("degraded report=%+v outcome=%q", degraded, outcome)
	}
}

// tl2206 C退役①（P10/FL5）：TestWebKitObserverReloadIsAbnormalPathOnly 整测退役。
// 被测对象 webkit_diagnostics_linux.c 已被 tl2161 有意删除（webkit_diagnostics_linux.go
// 注释证实「tl2161 已删」，观察器退化为 webkit_diagnostics_linux.go 的 no-op 形态），
// 测试读源码文本断言的契约对象已消亡——os.ReadFile err 即 Fatal，Linux/Windows
// 每轮必红（CI desktop-go 腿硬红墙+desktop-windows 腿同红）。linux 侧观察器真身
// 在 internal/desktop/webview 包（tl2201 调研 T1 换代选项 B：应由该包测试承载，
// 本仓该包无对应 fixture——按 C 级整测退役处置，fork-integrity 锚零引用
// （grep WebKitObserverReload 全仓非测试面零命中实证 20261213）。

func TestPreviousRunReportUsesOnlyBoundedLifecycleContext(t *testing.T) {
	report := previousRunReport(repair.PreviousRunObservation{
		Abnormal:       true,
		Phase:          "healthy",
		Version:        "v2",
		InstallProfile: "installer",
		UpdateFrom:     "v1",
		UpdateTo:       "v2",
		UptimeBucket:   "m_2_10",
	})
	if report.Source != "native.lifecycle.legacy" || report.Label != "desktop.legacy_abnormal_exit" {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(report.Message, "uptime bucket: m_2_10") {
		t.Fatalf("message missing bounded uptime: %q", report.Message)
	}
}

func TestDesktopLifecycleReportUsesCurrentLifecycleNamespace(t *testing.T) {
	report := desktopLifecycleReport(desktopLifecycleObservation{
		Version: "v1.23.0", Channel: "stable", Phase: "healthy",
		StartedAt: "2026-08-10T01:00:00Z", UpdatedAt: "2026-08-10T02:00:00Z",
	})
	if report.Source != "native.lifecycle" || report.Label != "desktop.abnormal_exit.v2" {
		t.Fatalf("report = %+v", report)
	}
	if report.FingerprintHint != "desktop.abnormal_exit.v2."+runtime.GOOS+".healthy" {
		t.Fatalf("fingerprint = %q", report.FingerprintHint)
	}
}

// Task 736 (issue #39): the report body must carry the three attribution
// fields — occurredAt = actual death moment (launcher-observed), the dead
// process's PID, and the exit phase — so a crash report from the same run
// closes the attribution loop. Without launcher evidence occurredAt falls
// back to the discovery moment and says so in the message.
func TestDesktopLifecycleReportCarriesAttributionFields(t *testing.T) {
	observed := desktopLifecycleReport(desktopLifecycleObservation{
		Version: "v1.23.0", Channel: "stable", Phase: "healthy",
		StartedAt: "2026-08-10T01:00:00Z", UpdatedAt: "2026-08-10T02:00:00Z",
		PID: 4242, DetectedAt: "2026-10-10T10:00:00Z",
		DeathAt: "2026-10-10T09:30:00.123456789Z", ExitCode: -1,
	})
	if observed.ProcessPID != 4242 || observed.ExitPhase != "healthy" {
		t.Fatalf("attribution fields = pid=%d phase=%q", observed.ProcessPID, observed.ExitPhase)
	}
	if observed.OccurredAt != "2026-10-10T09:30:00.123456789Z" {
		t.Fatalf("occurredAt = %q, want the launcher-observed death moment", observed.OccurredAt)
	}
	for _, want := range []string{"pid: 4242", "death observed: 2026-10-10T09:30:00.123456789Z (launcher, exit code -1)", "discovered at: 2026-10-10T10:00:00Z"} {
		if !strings.Contains(observed.Message, want) {
			t.Fatalf("message missing %q in %q", want, observed.Message)
		}
	}
	body, err := json.Marshal(observed)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"processPid":4242`, `"exitPhase":"healthy"`, `"occurredAt":"2026-10-10T09:30:00.123456789Z"`} {
		if !strings.Contains(string(body), key) {
			t.Fatalf("payload missing %s in %s", key, body)
		}
	}

	without := desktopLifecycleReport(desktopLifecycleObservation{
		Version: "v1.23.0", Phase: "wedged", PID: 4243,
		DetectedAt: "2026-10-10T10:00:00Z",
	})
	if without.OccurredAt != "2026-10-10T10:00:00Z" {
		t.Fatalf("fallback occurredAt = %q, want the discovery moment", without.OccurredAt)
	}
	if strings.Contains(without.Message, "death observed") {
		t.Fatalf("fallback message claims launcher evidence: %q", without.Message)
	}
	if !strings.Contains(without.Message, "discovered at: 2026-10-10T10:00:00Z") {
		t.Fatalf("fallback message misses the discovery bound: %q", without.Message)
	}
}

// Task 1027 (issue #60): the abnormal_exit.v2 payload must name the teardown
// stage the watchdog was waiting on — enumerated (closing_tab:<id> collapses
// to closing_tab for bounded remote aggregation), with the explicit "unknown"
// when a wedged record predates the wedge-point field, and no field at all
// for a non-wedged exit (no noise).
func TestDesktopLifecycleReportCarriesWedgePoint(t *testing.T) {
	wedged := desktopLifecycleReport(desktopLifecycleObservation{
		Version: "v1.38.2", Channel: "stable", Phase: "wedged", PID: 15380,
		DetectedAt: "2026-10-19T01:40:11Z", WedgePoint: "closing_tab:webview-abc",
	})
	if wedged.WedgePoint != "closing_tab" {
		t.Fatalf("wedgePoint = %q, want the enumerated stage closing_tab", wedged.WedgePoint)
	}
	if !strings.Contains(wedged.Message, "wedge point: closing_tab (shutdown watchdog forced exit)") {
		t.Fatalf("message missing the wedge point line: %q", wedged.Message)
	}
	body, err := json.Marshal(wedged)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"wedgePoint":"closing_tab"`) {
		t.Fatalf("payload missing wedgePoint in %s", body)
	}

	// A wedged record WITHOUT a wedge point (pre-1027 on-disk residue)
	// reports the explicit unknown — never a missing field.
	unknown := desktopLifecycleReport(desktopLifecycleObservation{
		Phase: "wedged", PID: 15381, DetectedAt: "2026-10-19T01:40:11Z",
	})
	if unknown.WedgePoint != "unknown" {
		t.Fatalf("wedgePoint = %q, want the explicit unknown for a wedge-point-less wedged record", unknown.WedgePoint)
	}
	if !strings.Contains(unknown.Message, "wedge point: unknown") {
		t.Fatalf("message missing the unknown wedge point: %q", unknown.Message)
	}

	// A non-wedged exit has no wedge point: the wire field stays absent.
	clean := desktopLifecycleReport(desktopLifecycleObservation{
		Phase: "healthy", PID: 15382, DetectedAt: "2026-10-19T01:40:11Z",
	})
	if clean.WedgePoint != "" {
		t.Fatalf("wedgePoint = %q, want empty for a non-wedged exit", clean.WedgePoint)
	}
	if strings.Contains(clean.Message, "wedge point") {
		t.Fatalf("non-wedged message leaks a wedge point line: %q", clean.Message)
	}
	cleanBody, err := json.Marshal(clean)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cleanBody), "wedgePoint") {
		t.Fatalf("non-wedged payload carries a wedgePoint field: %s", cleanBody)
	}
}

// Task 1027 (issue #60, merge-adapt assertion): the report-surface wedge point
// must survive the FULL disposition path — a wedged record flows through
// recordPreviousRunDiagnostics (abnormal_phase, task 1018-fix2 restored the
// write) into writePendingReport, and the ON-DISK pending report carries the
// enumerated wedge point in both the payload field and the message line. The
// builder-level test above covers the shape; this one covers the wiring.
func TestWedgedResidueWritesPendingReportCarryingWedgePoint(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "wedged", Version: "v1", Channel: "stable", PID: 4242, WedgePoint: "closing_tab:webview-abc"},
	}
	app.recordPreviousRunDiagnostics()

	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("pending reports = %d, want 1 (wedged residue must be reported — task 1018-fix2)", got)
	}
	entries, err := os.ReadDir(pendingCrashDir())
	if err != nil {
		t.Fatal(err)
	}
	var body []byte
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		body, err = os.ReadFile(filepath.Join(pendingCrashDir(), entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	if len(body) == 0 {
		t.Fatal("no pending report body read from the crash-pending queue")
	}
	var report crashReport
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatalf("unmarshal pending report: %v (body %s)", err, body)
	}
	if report.WedgePoint != "closing_tab" {
		t.Fatalf("pending report wedgePoint = %q, want the enumerated stage closing_tab (never the raw tab ID)", report.WedgePoint)
	}
	if !strings.Contains(report.Message, "wedge point: closing_tab") {
		t.Fatalf("pending report message missing the wedge point line: %q", report.Message)
	}
	removeAllPendingCrashes()
}

func TestCapturePreviousFatalCrashQueuesAndRemovesRawDump(t *testing.T) {
	resetFatalCrashArtifacts(t)
	const crashedPID = 424242
	raw := "fatal error: concurrent map writes\n\ngoroutine 1 [running]:\nmain.run()\n\t/home/alice/project/main.go:12\n"
	path := fatalCrashPathForPID(crashedPID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	capturePreviousFatalCrash()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("raw fatal dump was not removed: %v", err)
	}
	report, ok := readPending(t)
	if !ok || report.Label != "go.fatal" || report.Source != "go.runtime" {
		t.Fatalf("queued report = %+v ok=%v", report, ok)
	}
	if strings.Contains(report.Stack, "/home/alice") {
		t.Fatalf("fatal stack leaked home path: %q", report.Stack)
	}
}

func TestSanitizeFatalRuntimeDumpRemovesPanicValue(t *testing.T) {
	got := sanitizeFatalRuntimeDump("panic: private prompt text\n\ngoroutine 1 [running]:\nmain.run()\n\t/home/alice/project/main.go:12\n")
	if strings.Contains(got, "private prompt text") || strings.Contains(got, "/home/alice") {
		t.Fatalf("fatal dump leaked user-controlled text: %q", got)
	}
	if !strings.Contains(got, "panic: [redacted panic value]") || !strings.Contains(got, "main.go:12") {
		t.Fatalf("fatal dump lost diagnostic structure: %q", got)
	}
}

func TestCapturePreviousFatalCrashSkipsRuntimeDuplicateOfStructuredPanic(t *testing.T) {
	resetFatalCrashArtifacts(t)
	const crashedPID = 424243
	path := fatalCrashPathForPID(crashedPID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("panic: duplicate\n\ngoroutine 1 [running]:\nmain.run()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	markFatalCrashCoveredForPID(crashedPID)
	capturePreviousFatalCrash()
	if _, ok := readPending(t); ok {
		t.Fatal("runtime duplicate was queued despite structured panic marker")
	}
}

func TestCapturePreviousFatalCrashDoesNotTouchLiveOwner(t *testing.T) {
	resetFatalCrashArtifacts(t)
	const livePID = 424244
	path := fatalCrashPathForPID(livePID)
	raw := []byte("fatal error: still being written\n\ngoroutine 1 [running]:\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	oldProcessAlive := fatalCrashProcessAlive
	fatalCrashProcessAlive = func(pid int) bool { return pid == livePID }
	t.Cleanup(func() { fatalCrashProcessAlive = oldProcessAlive })

	capturePreviousFatalCrash()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("live owner's fatal file was removed: %v", err)
	}
	if string(got) != string(raw) {
		t.Fatalf("live owner's fatal file changed: got %q want %q", got, raw)
	}
	if _, ok := readPending(t); ok {
		t.Fatal("live owner's partial fatal output was queued")
	}
}

func TestCapturePreviousFatalCrashKeepsEmptyLegacyFile(t *testing.T) {
	resetFatalCrashArtifacts(t)
	if err := os.MkdirAll(filepath.Dir(legacyFatalCrashPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyFatalCrashPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	capturePreviousFatalCrash()

	if _, err := os.Stat(legacyFatalCrashPath()); err != nil {
		t.Fatalf("empty legacy fatal file may belong to a live older process: %v", err)
	}
}

func TestCapturePreviousFatalCrashMigratesLegacyDump(t *testing.T) {
	resetFatalCrashArtifacts(t)
	raw := "fatal error: legacy crash\n\ngoroutine 1 [running]:\nmain.run()\n\t/home/alice/project/main.go:12\n"
	if err := os.MkdirAll(filepath.Dir(legacyFatalCrashPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyFatalCrashPath(), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	capturePreviousFatalCrash()

	if _, err := os.Stat(legacyFatalCrashPath()); !os.IsNotExist(err) {
		t.Fatalf("captured legacy fatal dump was not removed: %v", err)
	}
	report, ok := readPending(t)
	if !ok || report.Label != "go.fatal" || report.Source != "go.runtime" {
		t.Fatalf("legacy fatal dump was not migrated: report=%+v ok=%v", report, ok)
	}
}

func TestAwaitWindowRestoreRequiresNativeConfirmation(t *testing.T) {
	ticks := make(chan time.Time)
	deadline := make(chan time.Time, 1)
	deadline <- time.Now()

	if awaitWindowRestoreConfirmation(func() bool { return false }, ticks, deadline) {
		t.Fatal("an enqueued show request without native confirmation was treated as restored")
	}
}

func TestAwaitWindowRestoreAcceptsConfirmationAfterTick(t *testing.T) {
	ticks := make(chan time.Time, 1)
	deadline := make(chan time.Time)
	var confirmed atomic.Bool
	result := make(chan bool, 1)
	go func() {
		result <- awaitWindowRestoreConfirmation(confirmed.Load, ticks, deadline)
	}()

	confirmed.Store(true)
	ticks <- time.Now()
	if !<-result {
		t.Fatal("native window confirmation was not accepted")
	}
}

func TestSupersededWindowRestoreDoesNotRemoveLatestJournal(t *testing.T) {
	path := windowRestoreStatePath()
	_ = os.Remove(path)
	t.Cleanup(func() { _ = os.Remove(path) })
	oldSequence := windowRestoreSequence.Load()
	t.Cleanup(func() { windowRestoreSequence.Store(oldSequence) })

	latest := windowRestoreState{
		SchemaVersion: windowRestoreStateVersion,
		PID:           os.Getpid(),
		AttemptID:     2,
		Source:        "tray",
		StartedAt:     "2026-07-24T08:01:00Z",
	}
	if !writeWindowRestoreState(latest) {
		t.Fatal("write latest window restore state")
	}
	windowRestoreSequence.Store(latest.AttemptID)

	NewApp().completeWindowRestoreAttempt(1, windowRestoreState{AttemptID: 1}, true)

	got, err := readWindowRestoreState()
	if err != nil {
		t.Fatalf("latest journal was removed by superseded attempt: %v", err)
	}
	if got != latest {
		t.Fatalf("latest journal changed: got %+v want %+v", got, latest)
	}
}

func resetFatalCrashArtifacts(t *testing.T) {
	t.Helper()
	oldProcessAlive := fatalCrashProcessAlive
	fatalCrashProcessAlive = func(int) bool { return false }
	removeAllPendingCrashes()
	_ = os.Remove(legacyFatalCrashPath())
	_ = os.Remove(legacyFatalCrashCoveredPath())
	_ = os.RemoveAll(fatalCrashDir())
	t.Cleanup(func() {
		removeAllPendingCrashes()
		_ = os.Remove(legacyFatalCrashPath())
		_ = os.Remove(legacyFatalCrashCoveredPath())
		_ = os.RemoveAll(fatalCrashDir())
		fatalCrashProcessAlive = oldProcessAlive
	})
}

func TestWindowRestoreFailureReportSeparatesTimeoutAndSource(t *testing.T) {
	report := windowRestoreFailureReport("timeout", "second_instance", "2026-07-24T08:00:00Z")
	platform := appstats.MetricBucket(runtime.GOOS)
	if report.Label != platform+".window_restore.timeout" || report.TopFrame != platform+".window_restore.second_instance" {
		t.Fatalf("report = %+v", report)
	}
}

// #132: a restore timeout report must carry the site evidence that separates
// the three hypotheses (blocked message loop / dropped PostMessage / re-hide
// race). Without it the report arrives but no one can act on it.
func TestWindowRestoreFailureReportCarriesTimeoutDiagnostics(t *testing.T) {
	diagnostics := "\n--- timeout diagnostics ---\nmain thread probe: hung\nmain window hwnd: 0x1234\nis window visible: false"
	report := windowRestoreFailureReportWithDiagnostics("timeout", "tray", "2026-07-24T08:00:00Z", diagnostics)
	if !strings.Contains(report.Message, "--- timeout diagnostics ---") {
		t.Fatalf("timeout report lost the diagnostics section: %q", report.Message)
	}
	if !strings.Contains(report.Message, "main thread probe: hung") {
		t.Fatalf("timeout report lost the main thread probe line: %q", report.Message)
	}
	// The report identity must stay unchanged: the fingerprint drives dedup, so
	// adding evidence must not fork a new issue fingerprint.
	platform := appstats.MetricBucket(runtime.GOOS)
	if report.Label != platform+".window_restore.timeout" || report.FingerprintHint != platform+".window_restore.timeout.tray" {
		t.Fatalf("diagnostics changed the report identity: %+v", report)
	}
	// Without a sample the older call form stays byte-compatible (no trailing
	// empty section).
	plain := windowRestoreFailureReport("timeout", "tray", "2026-07-24T08:00:00Z")
	if strings.Contains(plain.Message, "--- timeout diagnostics ---") {
		t.Fatalf("empty sample should not add a diagnostics section: %q", plain.Message)
	}
}

func TestWindowRestoreTimeoutDiagnosticsVariant(t *testing.T) {
	old := windowRestoreDiagnosticSample
	t.Cleanup(func() { windowRestoreDiagnosticSample = old })

	windowRestoreDiagnosticSample = func() string { return "" }
	if got := windowRestoreTimeoutDiagnostics(7); got != "" {
		t.Fatalf("empty sample rendered a section: %q", got)
	}

	windowRestoreDiagnosticSample = func() string { return "main thread probe: responsive" }
	got := windowRestoreTimeoutDiagnostics(7)
	if !strings.Contains(got, "attempt: 7") || !strings.Contains(got, "main thread probe: responsive") {
		t.Fatalf("diagnostics section missing attempt or sample: %q", got)
	}
}

func TestWriteWindowRestoreStateCreatesReadableJournal(t *testing.T) {
	path := windowRestoreStatePath()
	_ = os.Remove(path)
	t.Cleanup(func() { _ = os.Remove(path) })

	want := windowRestoreState{
		SchemaVersion: windowRestoreStateVersion,
		PID:           os.Getpid(),
		Source:        "tray",
		StartedAt:     "2026-07-24T08:00:00Z",
	}
	if !writeWindowRestoreState(want) {
		t.Fatal("writeWindowRestoreState returned false")
	}
	got, err := readWindowRestoreState()
	if err != nil {
		t.Fatalf("readWindowRestoreState: %v", err)
	}
	if got != want {
		t.Fatalf("journal = %+v, want %+v", got, want)
	}
}
