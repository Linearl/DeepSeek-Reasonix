package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/plannedexit"
)

// ── task 847 → tl2259: 763 复发#2 回归钉 ────────────────────────────────────
// 0911（2026-10-11）装机实测：更新重启后弹「检测到上次运行遗留的崩溃报告(3)」。
// 847/873/876/1002/1530 各以一条豁免收口一种形态；tl2259 把这些豁免统一收编为
// 单一持久化登记表（internal/plannedexit）：一切计划退出先登记再退出，崩溃判定
// 器唯一——只认「无登记的消亡」。
//
// 本文件保持原回归叙事：每种历史形态的用例仍在，只是豁免凭证从 marker peek /
// benign 相位猜测换成 plannedexit 登记（Consume 消费一次即废）。

// plantRegistrationAt plants a planned-exit registration with an explicit
// timestamp so tests can simulate "the previous process registered, then
// died" (the writer side lives in the exiting process; tests write for it).
// The clock seam is injected ONLY for the write and restored immediately —
// the rest of the test body (Consume/Vouch) must judge TTL on the real clock.
func plantRegistrationAt(t *testing.T, at time.Time, pid int, reason string) {
	t.Helper()
	restore := plannedexit.SetDirForTest(filepath.Join(config.MemoryUserDir(), "diagnostics"))
	t.Cleanup(restore)
	if err := plannedexit.SetClockForTest(at); err != nil {
		t.Fatal(err)
	}
	err := plannedexit.RegisterForPID(pid, reason, "tl2259-test")
	if restoreErr := plannedexit.SetClockForTest(time.Time{}); restoreErr != nil {
		t.Fatal(restoreErr)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The consume is one-time: the disposition proves a dead PID's exit was
// planned AND spends the entry — a PID that dies twice cannot be excused
// twice (验收行 3: 登记一次性消费，防残留吞掉后续真崩溃).
func TestPlannedExitConsumeVouchesOnceThenSpends(t *testing.T) {
	isolateDesktopUserDirs(t)
	plantRegistrationAt(t, time.Now().Add(-time.Minute), 4242, plannedexit.ReasonUpdatePublish)

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "shutting_down", PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 0 {
		t.Fatalf("pending reports = %d, want 0 (a registered planned exit must not report)", got)
	}
	// The same PID dying AGAIN in a later boot finds a spent registry — the
	// second death reports (the first disposition consumed the entry).
	removeAllPendingCrashes()
	nextBoot := NewApp()
	nextBoot.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "healthy", PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	nextBoot.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("pending reports = %d, want 1 (the spent entry must not excuse a second death — 一次性消费)", got)
	}
}

// TTL expiry (验收行 3): a registration whose exit never happened expires and
// a real crash after expiry is NOT swallowed.
func TestPlannedExitStaleRegistrationMustNotSwallowRealCrash(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	plantRegistrationAt(t, time.Now().Add(-11*time.Minute), 4242, plannedexit.ReasonWebview2Restart)

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "healthy", PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("pending reports = %d, want 1 (a TTL-expired registration must not excuse a death — 到期失效)", got)
	}
}

// 验收行 2: an unregistered death — any phase, including a running-phase
// (healthy) kill — is a crash and reports. The old task-377 phase guesses
// (shutting_down/healthy benign) are retired with the registry: a phase is a
// guess, a registration is evidence.
func TestUnregisteredKillReportsAnyPhase(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "healthy", PID: 4242, Version: "v1.38.2", Channel: "stable"},
		{Phase: "ready", PID: 4243, Version: "v1.38.2", Channel: "stable"},
		{Phase: "shutting_down", PID: 4244, Version: "v1.38.2", Channel: "stable"},
		{Phase: "wedged", PID: 4245, Version: "v1.38.2", Channel: "stable"},
		{Phase: "something_new", PID: 4246, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 5 {
		t.Fatalf("pending reports = %d, want 5 (无登记强杀必报崩溃 — every phase reports)", got)
	}
}

// The registered mirror of the acceptance above: a quit registration quiets
// the clean()/exit race residue (C-20260920-02) that the old benign-phase
// guess used to excuse.
func TestQuitRegistrationQuietsShutdownRaceResidue(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	plantRegistrationAt(t, time.Now().Add(-time.Minute), 4242, plannedexit.ReasonQuit)

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "shutting_down", PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 0 {
		t.Fatalf("pending reports = %d, want 0 (the quit registration vouches its own race residue)", got)
	}
}

// 修法回归钉（1018 演进 → tl2259 收编）：更新家族登记（publish/switch/updater/
// restart）自证静音各自的 clean()/mid-shutdown/wedged 相位残留；无登记的他人
// PID 残留照写报告。
func TestUpdateFamilyRegistrationSuppressesOwnResidueOnly(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	plantRegistrationAt(t, time.Now().Add(-time.Minute), 4242, plannedexit.ReasonUpdatePublish)

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		// 真实形态：一个进程至多留一条记录（847 的 clean()/mid-shutdown race
		// 残留形态）。登记自证它自己的那一条。
		{Phase: "shutting_down", PID: 4242, Version: "v1.38.2", Channel: "stable"},
		// 控制组：无登记保护的他人 PID 残留照写 1 份报告。
		{Phase: "shutting_down", PID: 9999, Version: "v1.38.2", Channel: "stable"},
		// 一次性消费对照：同一 PID 的第二条残留（合成双记录形态）在登记花掉
		// 后照写——花掉即废，PID 复用的第二次死亡不得被豁免。
		{Phase: "healthy", PID: 4242, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 2 {
		t.Fatalf("pending reports = %d, want 2 (the registration quiets its own first record; the unregistered death and the spent-entry second record report)", got)
	}
	// 处置分布由上面的 summary 日志承载：4242 的首条（登记自证）静音，
	// 9999（无登记）与 4242 的第二条（登记已花掉）各报一份。这里钉 PID 9999
	// 的那份确实在队列。
	saw := false
	for _, path := range pendingCrashPaths() {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var r crashReport
		if err := json.Unmarshal(body, &r); err != nil {
			t.Fatal(err)
		}
		if r.ProcessPID == 9999 {
			saw = true
		}
	}
	if !saw {
		t.Fatal("the unregistered residue must report")
	}
}

// tl2259（替换 task-847 队列 sweep 的回归钉）：队列里的 native.lifecycle 报告
// 全部保留并面呈——登记表语义下源头只为「无登记消亡」写报告（崩溃证据），
// 不存在「已判定非崩溃的积压」可退役；847 时代的 benign 退役面随判定器唯一化
// 一并退役（shutting_down 相位报告是 quit 登记写失败的真异常，必须面呈）。
func TestLifecyclePendingReportsAllSurface(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	plant := func(r crashReport) {
		t.Helper()
		body, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		dir := pendingCrashDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tl2259-plant-"+r.Label+".json"), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shutdown := baseCrashReport("crash")
	shutdown.SchemaVersion = 3
	shutdown.Source = "native.lifecycle"
	shutdown.ExitPhase = "shutting_down"
	shutdown.Label = "desktop.abnormal_exit.v2"
	wedged := shutdown
	wedged.Label = "desktop.abnormal_exit.v2-wedged"
	wedged.ExitPhase = "wedged"
	panicReport := baseCrashReport("crash")
	panicReport.SchemaVersion = 2
	panicReport.Source = "go"
	panicReport.Label = "tl2259-real-panic"
	plant(shutdown)
	plant(wedged)
	plant(panicReport)

	app := NewApp()
	app.snapshotPendingCrashForAnalysis()
	// 全部面呈、全部留队：登记表语义下没有任何 lifecycle 报告可被静默退役。
	if got := pendingReportCount(t); got != 3 {
		t.Fatalf("queue holds %d reports after the snapshot, want 3 (tl2259: nothing sweeps — every queued lifecycle report is crash evidence)", got)
	}
	snap := app.PendingCrashSnapshot()
	if snap.Count != 3 || len(snap.Reports) != 3 {
		t.Fatalf("snapshot = %d/%d, want 3/3 (the shutdown-phase report surfaces too)", snap.Count, len(snap.Reports))
	}
}

// 1018 复发场景端到端钉（验收①）：先清后弹的完整启动时序。tl2259 起，无登记
// wedged 面呈 1 份且只面呈 1 份（水位负责不反复）；同场景真实 panic 照常面呈
// （验收③，不误杀）。
func TestFalseCrashUpdateRestartScenarioEndToEnd(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllCrashesAndMarker(t))

	// The 10-19 shape: a manual restart's watchdog-forced quit left a wedged
	// orphan record (no planned-exit registration, desktop.log zero panic).
	// This is a genuine abnormal death — it reports.
	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		{Phase: "wedged", PID: 15380, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("orphan residue wrote %d reports, want 1 (wedged is crash evidence — task 1018-fix2)", got)
	}
	app.snapshotPendingCrashForAnalysis()
	if got := app.PendingCrashSnapshot(); got.Count != 1 {
		t.Fatalf("orphan-residue relaunch surfaced %d reports, want 1", got.Count)
	}
	// 水位负责「不反复」：同一启动再快照一次不重复面呈。
	app.snapshotPendingCrashForAnalysis()
	if got := app.PendingCrashSnapshot(); got.Count != 0 {
		t.Fatalf("re-snapshot surfaced %d reports, want 0 (the watermark suppresses a repeat)", got.Count)
	}

	// 验收③ control: a real panic report planted in the queue surfaces exactly
	// the same boot — the restored write must not crowd out genuine crash evidence.
	panicReport := baseCrashReport("crash")
	panicReport.SchemaVersion = 2
	panicReport.Source = "go"
	panicReport.Label = "1018-real-panic"
	body, err := json.Marshal(panicReport)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pendingCrashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// 队列文件名是 `<unixnano>-<seq>.json`（writePendingReport）；固定名会排在水位
	// 之下被当成积压，必须用真实时间戳命名才能模拟「本启动新写入的崩溃报告」。
	panicName := strconv.FormatInt(time.Now().UTC().UnixNano(), 10) + "-99999-1.json"
	if err := os.WriteFile(filepath.Join(pendingCrashDir(), panicName), body, 0o600); err != nil {
		t.Fatal(err)
	}
	relaunch := NewApp()
	relaunch.lifecycle.previousRuns = app.lifecycle.previousRuns
	relaunch.recordPreviousRunDiagnostics()
	relaunch.snapshotPendingCrashForAnalysis()
	// 上一次启动面呈过的 wedged 报告被水位压住；本启动新写的 wedged 残留与刚
	// 种入的真实 panic 文件名都高于水位，同为 fresh。此处只钉真实 panic 仍面呈。
	snap := relaunch.PendingCrashSnapshot()
	if snap.Count < 1 {
		t.Fatalf("surfaced %d reports, want the real panic to reach the banner", snap.Count)
	}
	sawPanic := false
	for _, payload := range snap.Reports {
		var parsed frontendCrashPayload
		if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.Label == "1018-real-panic" {
			sawPanic = true
		}
	}
	if !sawPanic {
		t.Fatal("acceptance ③: the real panic must still reach the banner")
	}
}

// 1018 × 1018-fix2 端到端钉（积压面）：wedged 相位是崩溃证据（watchdog 强杀、
// 无其他上报通道），已驻留的 wedged 积压在下一次启动面呈一次——「不反复」由
// 水位（同名文件至多面呈一次）负责。
func TestWedgedLifecycleBacklogSurfacesOnceOnNextBoot(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	wedged := desktopLifecycleReport(desktopLifecycleObservation{
		Version: "v1.38.2", Channel: "stable", Phase: "wedged",
		PID: 15380, DetectedAt: "2026-10-19T01:40:11Z",
	})
	body, err := json.Marshal(wedged)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pendingCrashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pendingCrashDir(), "1792374012977358300-55140-1.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}

	app := NewApp()
	app.snapshotPendingCrashForAnalysis()
	if got := app.PendingCrashSnapshot(); got.Count != 1 {
		t.Fatalf("wedged backlog surfaced %d reports, want 1 (wedged is crash evidence — task 1018-fix2)", got.Count)
	}
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("wedged backlog on disk = %d reports, want 1 (retained for the flush to ship)", got)
	}
	app.snapshotPendingCrashForAnalysis()
	if got := app.PendingCrashSnapshot(); got.Count != 0 {
		t.Fatalf("re-snapshot surfaced %d reports, want 0 (the watermark suppresses a repeat)", got.Count)
	}
	nextBoot := NewApp()
	nextBoot.snapshotPendingCrashForAnalysis()
	if got := nextBoot.PendingCrashSnapshot(); got.Count != 0 {
		t.Fatalf("next boot surfaced %d reports, want 0 (the 10-20 banner must not come back every launch)", got.Count)
	}
}

func removeAllCrashesAndMarker(t *testing.T) func() {
	return func() {
		removeAllPendingCrashes()
		_ = os.Remove(updateRestartMarkerPath())
	}
}

// ── task 873: 847 家族第三形态回归钉（tl2259 收编） ─────────────────────────
// 1706（2026-10-13 17:14 execute）装机走宽限期超时强制路径：强杀退出把记录留
// 在 mid-shutdown 相位（closing_*/waiting_runtime_locks），847 的 marker 豁免
// 检查被 `!lifecycleNoiseBenign` 分支短路——非 benign 相位直接写报告。1756 启动
// 弹「检测到上次运行遗留的崩溃报告(1)」。873 修法 = marker 检查提到相位判定之
// 前；tl2259 收编 = 登记消费是唯一豁免面，天然先于一切相位判定（登记表里已经
// 没有「相位」这个概念）。
func TestUpdateRestartRegistrationVouchesForMidShutdownPhaseResidue(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	plantRegistrationAt(t, time.Now().Add(-time.Minute), 5150, plannedexit.ReasonUpdatePublish)

	app := NewApp()
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		// 真实形态：一个进程至多留一条记录——强杀退出把它留在 mid-shutdown
		// 相位（873 的 closing_*/waiting_runtime_locks 形态）。登记自证它。
		{Phase: "closing_shared_hosts", PID: 5150, Version: "v1.38.2", Channel: "stable"},
		// 控制组：无登记保护的 mid-shutdown 残留照写 1 份报告。
		{Phase: "waiting_runtime_locks", PID: 8642, Version: "v1.38.2", Channel: "stable"},
	}
	app.recordPreviousRunDiagnostics()
	// 登记自证的一条静音 + 无登记的异常相位一条照写 = 1 份。
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("pending reports = %d, want 1 (the registration vouches its own PID; the registrationless mid-shutdown death reports)", got)
	}
	var reportedPID int
	for _, path := range pendingCrashPaths() {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var r crashReport
		if err := json.Unmarshal(body, &r); err != nil {
			t.Fatal(err)
		}
		reportedPID = r.ProcessPID
	}
	if reportedPID != 8642 {
		t.Fatalf("reported PID = %d, want 8642 (the unregistered residue, not a registered one)", reportedPID)
	}
}

// ── task 1002: 847 家族新形态——迟到认领的陈旧 record 不再面呈 ──────────────
// 20261019 1038 / 20261020 1058 装机实锤：一个更早异常死亡（watchdog 强杀）
// 留下的 record 在其自然后继启动时未被认领（Windows 认领竞争落败 / PID 复用
// 判活误真），跨若干次启动后才被某次更新重启的新进程认领——陈旧 record 被写成
// 崩溃报告并面呈，用户在更新后看到即读成「更新崩了」。修法 = consume-pass 时戳：
// 某 record 的最后一次相位写入早于「上一次启动的认领扫描」，则本次启动不是它
// 的直接后继——退役不写报告。tl2259 保持该归属判定，且把 stale 检查提到登记
// 消费之前：迟到的认领不得把属于直接后继的登记消费掉。

// plantConsumePassAt writes a consume-pass stamp at an explicit time so tests
// can simulate an intermediate boot's pass.
func plantConsumePassAt(t *testing.T, at time.Time) {
	t.Helper()
	body, err := json.Marshal(lifecycleConsumePassStamp{
		SchemaVersion: lifecycleConsumePassSchema,
		RunID:         "prior-boot",
		At:            at.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(lifecycleConsumePassPathForRoot(config.MemoryUserDir())), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lifecycleConsumePassPathForRoot(config.MemoryUserDir()), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

// 0911→1038 形态端到端：57 分钟前强杀留下的 wedged record 被 10 分钟前的中间
// 启动过手——退役不写报告；同一次扫描里「上次运行」的直接后继死亡照写——退役
// 只吞陈旧件，不吞真崩溃。tl2259 增补断言：stale 退役不得消费盘上登记。
func TestStaleLifecycleRecordFromIntermediatePassRetired(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllCrashesAndMarker(t))

	priorPass := time.Now().Add(-10 * time.Minute)
	plantConsumePassAt(t, priorPass)
	// The update-restart boot's own registration (the direct successor's
	// evidence) must survive this scan untouched by the stale record's
	// retirement.
	plantRegistrationAt(t, time.Now().Add(-time.Minute), 777, plannedexit.ReasonUpdatePublish)

	app := NewApp()
	app.lifecycle.priorPassAt = priorPass
	app.lifecycle.previousRuns = []desktopLifecycleObservation{
		// The 20261019 shape: an earlier force-kill's record, claimed late.
		{Phase: "wedged", PID: 15380, Version: "v1.38.2", Channel: "stable",
			UpdatedAt: time.Now().Add(-57 * time.Minute).Format(time.RFC3339Nano)},
		// Control: the genuinely previous run's death (its last write is NEWER
		// than the intermediate pass) keeps reporting in the same scan. Its phase
		// is wedged — the 1018-fix2 restored reporting class — so it must report.
		{Phase: "wedged", PID: 9999, Version: "v1.38.2", Channel: "stable",
			UpdatedAt: time.Now().Add(-time.Minute).Format(time.RFC3339Nano)},
	}
	app.recordPreviousRunDiagnostics()
	// stale 件退役不写 + fresh+wedged（无登记）写 1 份——合计恰好 1 份。
	if got := pendingReportCount(t); got != 1 {
		t.Fatalf("pending reports = %d, want 1 (stale record retires silently; the fresh wedged death keeps reporting)", got)
	}
	// 那 1 份必须来自控制组（PID 9999），不能是已退役的 stale 件（PID 15380）。
	var reportedPID int
	for _, path := range pendingCrashPaths() {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var r crashReport
		if err := json.Unmarshal(body, &r); err != nil {
			t.Fatal(err)
		}
		if r.Source != "native.lifecycle" {
			t.Fatalf("unexpected report source %q label %q", r.Source, r.Label)
		}
		reportedPID = r.ProcessPID
	}
	if reportedPID != 9999 {
		t.Fatalf("reported PID = %d, want 9999 (the fresh control, not the retired stale record 15380)", reportedPID)
	}
	// tl2259 增补：本次扫描只处置 stale 件，直接后继（PID 777）的登记必须在盘
	// ——stale 退役消费它 = 下一次启动误报。
	if _, ok := plannedexit.Vouch(777); !ok {
		t.Fatal("the stale record's retirement must not consume the direct successor's registration")
	}
}

// 真崩溃路径零回归：无中间过手（首次安装/长时间关机后首启）时，任何相位的
// record 照写报告——时戳缺失/不可解析同样 fail-open 照写，修复不得吞真崩溃。
func TestDirectSuccessorCrashStillReported(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	reported := func(name string, priorPassAt time.Time, updatedAt string) {
		t.Helper()
		app := NewApp()
		app.lifecycle.priorPassAt = priorPassAt
		app.lifecycle.previousRuns = []desktopLifecycleObservation{
			{Phase: "wedged", PID: 4242, Version: "v1.38.2", Channel: "stable", UpdatedAt: updatedAt},
		}
		app.recordPreviousRunDiagnostics()
		if got := pendingReportCount(t); got != 1 {
			t.Fatalf("%s: pending reports = %d, want 1 (the crash must keep reporting)", name, got)
		}
		removeAllPendingCrashes()
	}

	now := time.Now()
	// No stamp at all: first install or a machine that only ever booted once —
	// the boot IS the direct successor (also covers the overnight-crash boot).
	reported("no prior pass", time.Time{}, now.Add(-time.Hour).Format(time.RFC3339Nano))
	// A prior pass that predates the record's last write: the record was born
	// after that pass, so this boot is the first to see it.
	reported("pass older than record", now.Add(-2*time.Hour), now.Add(-time.Minute).Format(time.RFC3339Nano))
	// Fail-open: an unparseable timestamp can never prove staleness.
	reported("unparseable updatedAt", now.Add(-10*time.Minute), "not-a-time")
	// Fail-open: a record without a timestamp (degenerate writer) reports.
	reported("empty updatedAt", now.Add(-10*time.Minute), "")
}

// 时戳管道回归钉：consumePrevious 先读旧戳（存进 priorPassAt 交给报告面）、
// 后写新戳；戳文件因 schema 不同不被当 lifecycle record 消费。
func TestConsumePassStampRoundTrip(t *testing.T) {
	root := t.TempDir()
	dir := desktopLifecycleDir(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	prior := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	body, err := json.Marshal(lifecycleConsumePassStamp{
		SchemaVersion: lifecycleConsumePassSchema,
		RunID:         "prior-boot",
		At:            prior.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	stampPath := filepath.Join(dir, lifecycleConsumePassFile)
	if err := os.WriteFile(stampPath, body, 0o600); err != nil {
		t.Fatal(err)
	}

	tracker := newDesktopLifecycleTracker(root, "v1.39.0", "stable")
	if err := tracker.start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tracker.clean)
	_ = tracker.consumePrevious(true)

	if tracker.priorPassAt.IsZero() || !tracker.priorPassAt.Equal(prior) {
		t.Fatalf("priorPassAt = %v, want the planted stamp %v", tracker.priorPassAt, prior)
	}
	survived, err := os.ReadFile(stampPath)
	if err != nil {
		t.Fatalf("consume-pass stamp must survive the pass (not consumed as a record): %v", err)
	}
	var stamp lifecycleConsumePassStamp
	if json.Unmarshal(survived, &stamp) != nil || stamp.SchemaVersion != lifecycleConsumePassSchema {
		t.Fatalf("stamp unreadable after the pass: %s", survived)
	}
	at, err := time.Parse(time.RFC3339Nano, stamp.At)
	if err != nil || !at.After(prior) {
		t.Fatalf("stamp after the pass = %q (err=%v), want a time after %v", stamp.At, err, prior)
	}
}
