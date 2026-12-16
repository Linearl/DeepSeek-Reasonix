package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"reasonix/internal/plannedexit"
)

// ── tl1530 (issue #85) → tl2259: WebView2 受控重启双 crash 误报回归钉 ────────
// 装机实锤：一次 WebView2 browser 崩溃出两条报表——第 1 条 fatal_app_exit
// （web.runtime.native，真实）+ 第 2 条 abnormal_exit（native.lifecycle，误报）。
// 误报根因：requestRestart 是计划内退出，但启动期 disposition switch 只豁免
// update marker 与 shutting_down/healthy，webview2_restarting 落 default 被
// 写成 abnormal_exit。
//
// tl2259 收编：requestRestart 在退出前登记 plannedexit.ReasonWebview2Restart
// （替代 sink 恒存在的论证不变——触发恢复的 browser crash 报表在 requestRestart
// 上游必然先落盘）；disposition 消费该登记即豁免。tl1530 的 phase 门（豁免不
// 外溢到其他相位）由登记的一次性消费等价实现：登记 = 退出前写入，进程死后
// 不可能有第二条残留，登记花掉即废。relaunch 失败的回滚（Unregister）取代旧
// phase 门防「进程活着、残留登记豁免其后的真死亡」。
//
// C 档顺手（保留）：kind=0 实际执行 restart，报表 recovery 恒报 not_applicable
// 属语义误导，改为 restart。

// plantWebView2RestartRegistration plants the planned-exit registration for a
// simulated WebView2 recovery relaunch (the writer side lives in the exiting
// process; tests write for it).
func plantWebView2RestartRegistration(t *testing.T, pid int, at time.Time) {
	t.Helper()
	plantRegistrationAt(t, at, pid, plannedexit.ReasonWebview2Restart)
}

// 验收①主钉：计划内 webview2 重启的残留不再产生 abnormal_exit 误报。
func TestWebView2PlannedRestartResidueNotReported(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	plantWebView2RestartRegistration(t, 4242, time.Now().Add(-time.Minute))

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: webview2RestartingPhase, PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 0 {
		t.Fatalf("planned webview2 restart residue wrote %d reports, want 0 (tl1530/tl2259: a planned exit must not double-report one fault)", got)
	}
}

// 验收①fail-open 反向钉：phase 在场但登记缺失（登记写失败 / 旧构建无登记面）
// 时，webview2_restarting 残留照写报告——豁免只在证据齐时生效，修复不得吞掉
// 证据不足的真崩溃。
func TestWebView2RestartingResidueWithoutRegistrationStillReported(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: webview2RestartingPhase, PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("registration-less webview2_restarting residue wrote %d reports, want 1 (fail-closed: no vouch evidence keeps the report)", got)
	}
}

// 验收①端到端（issue #85 原始形态）：触发恢复的 fatal browser 报表已在队列，
// 计划内残留不再加报第二条 → 队列里恰好一份、且是那份真实报表。这也钉住
// 「替代 sink 恒存在」——豁免生效时上游报表必然已落盘。
func TestWebView2PlannedRestartSingleReportEndToEnd(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	plantWebView2RestartRegistration(t, 4242, time.Now().Add(-time.Minute))

	// The issue-#85 first report: the real fatal browser crash, written by the
	// dying process BEFORE requestRestart marked the phase and quit.
	fatal, outcome := webView2NativeFailureReport(webView2NativeEvent{
		Kind: 0, Reason: 3, ReasonAvailable: true, ExitCode: -1073741819, ExitCodeAvailable: true,
	}, "155.0.4283.62", false)
	if outcome != "fatal_app_exit" {
		t.Fatalf("fixture outcome = %q, want fatal_app_exit", outcome)
	}
	body, err := json.Marshal(fatal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pendingCrashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// 队列文件名是 `<unixnano>-<seq>.json`；固定名会排在水位之下被当成积压，
	// 必须用真实时间戳命名才能模拟「本启动新写入的崩溃报告」。
	freshName := strconv.FormatInt(time.Now().UTC().UnixNano(), 10) + "-85001-1.json"
	if err := os.WriteFile(filepath.Join(pendingCrashDir(), freshName), body, 0o600); err != nil {
		t.Fatal(err)
	}

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: webview2RestartingPhase, PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	app.snapshotPendingCrashForAnalysis()
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("queue holds %d reports, want exactly 1 (the real fatal browser report — no second abnormal_exit for the same fault)", got)
	}
	snap := app.PendingCrashSnapshot()
	if snap.Count != 1 {
		t.Fatalf("surfaced %d reports, want 1", snap.Count)
	}
	var parsed frontendCrashPayload
	if err := json.Unmarshal([]byte(snap.Reports[0]), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Label != "windows.webview2.process_failed" {
		t.Fatalf("surfaced label = %q, want the real fatal browser report (not desktop.abnormal_exit.v2)", parsed.Label)
	}
}

// 验收②豁免判据钉（tl2259 收编）：PID 交叉与 TTL 判据由 plannedexit 单元测试
// 锁死（internal/plannedexit）；desktop 侧只钉映射面——登记命中必须豁免
// webview2_restarting 残留（TestWebView2PlannedRestartResidueNotReported）且
// 消费一次即废（TestPlannedExitConsumeVouchesOnceThenSpends）。journal 本体
// 保留为重启守卫（automaticRestartAllowed）与指引面，不再承载崩溃豁免。

// 验收①反向钉（tl2259 等价语义）：登记一次性消费——同 PID 的第二条残留不得被
// 已花掉的登记豁免。tl1530 的 phase 门在登记架构下的等价物：登记只豁免一次
// （进程死后只可能有一条残留），花掉即废，wedged/starting 照写报告。
func TestWebView2VouchDoesNotExcuseSecondResidue(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	plantWebView2RestartRegistration(t, 4242, time.Now().Add(-time.Minute))

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		// The planned handoff's own residue: consumed, quieted.
		{Phase: webview2RestartingPhase, PID: 4242, Version: "v1.38.2", Channel: "stable"},
		// A second residue of the same PID (synthetic double-record shape):
		// the spent registration must not excuse it.
		{Phase: "wedged", PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("second residue after a spent registration wrote %d/2 reports, want 1 (一次性消费：登记花掉即废)", got)
	}
}

// 验收③C 档语义修正钉：kind=0 实际执行 restart，报表 recovery 必须如实命名；
// renderer 相位不受影响（空 recovery 仍 not_applicable、成功 reload 仍原名）。
func TestWebView2BrowserFailureReportsRestartRecovery(t *testing.T) {
	report, outcome := webView2NativeFailureReport(webView2NativeEvent{
		Kind: 0, Reason: 3, ReasonAvailable: true, ExitCode: -1073741819, ExitCodeAvailable: true,
	}, "155.0.4283.62", false)
	if report.WebRuntime == nil || report.WebRuntime.Recovery != webView2RecoveryBrowserRestart {
		recovery := "<nil>"
		if report.WebRuntime != nil {
			recovery = report.WebRuntime.Recovery
		}
		t.Fatalf("browser report recovery = %q, want %q (tl1530 C 档: the restart actually executed must not read as not_applicable)", recovery, webView2RecoveryBrowserRestart)
	}
	if outcome != "fatal_app_exit" {
		t.Fatalf("outcome = %q, want fatal_app_exit (the semantic fix must not touch the classification)", outcome)
	}
	// The externally-terminated kill (issue #63 shape) gets the same honest
	// naming — the restart flow is what the state machine would answer with.
	external, _ := webView2NativeFailureReport(webView2NativeEvent{
		Kind: 0, Reason: 0, ReasonAvailable: true, ExitCode: exitCodeTerminatedExternally, ExitCodeAvailable: true,
	}, "155.0.4283.62", false)
	if external.WebRuntime.Recovery != webView2RecoveryBrowserRestart {
		t.Fatalf("terminated-externally recovery = %q, want %q", external.WebRuntime.Recovery, webView2RecoveryBrowserRestart)
	}
	// Renderer scope control: the reload vocabulary stays untouched there.
	rendererEmpty, _ := webView2NativeFailureReport(webView2NativeEvent{Kind: 1}, "155.0.4283.62", false)
	if rendererEmpty.WebRuntime.Recovery != webView2RecoveryNotApplicable {
		t.Fatalf("renderer empty-recovery = %q, want %q (scope control)", rendererEmpty.WebRuntime.Recovery, webView2RecoveryNotApplicable)
	}
	rendererReload, _ := webView2NativeFailureReport(webView2NativeEvent{Kind: 1, Recovery: webView2RecoverySucceeded}, "155.0.4283.62", false)
	if rendererReload.WebRuntime.Recovery != webView2RecoverySucceeded {
		t.Fatalf("renderer reload-succeeded = %q, want %q (scope control)", rendererReload.WebRuntime.Recovery, webView2RecoverySucceeded)
	}
}
