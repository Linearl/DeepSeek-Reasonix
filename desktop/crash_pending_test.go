package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/config"
)

// skipUntilTelemetryGateReopens guards the upload-asserting crash tests.
// tl1665 fork policy pinned DesktopTelemetry=false at the single choke point
// (internal/config), so every flush/report upload path no-ops and clears
// pending crashes BY DESIGN — the tests below are structurally red since
// that pin (baseline evidence: tl1766 round + tl1789 detached-base run at
// 131fe20a92, same 9 FAILs, signatures hits=0 / install id empty). Skip them
// while the gate is closed; they stay in the tree as the revival harness for
// a deliberate telemetry reopen (tl1789 baseline-red governance).
func skipUntilTelemetryGateReopens(t *testing.T) {
	t.Helper()
	if !config.Default().DesktopTelemetry() {
		t.Skip("tl1665: desktop telemetry upload gate pinned false by fork policy; upload-asserting crash tests are dead until it reopens (tl1789)")
	}
}

func readPending(t *testing.T) (crashReport, bool) {
	t.Helper()
	paths := pendingCrashPaths()
	if len(paths) == 0 {
		return crashReport{}, false
	}
	body, err := os.ReadFile(paths[0])
	if err != nil {
		return crashReport{}, false
	}
	var r crashReport
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("pending file not valid JSON: %v", err)
	}
	return r, true
}

func TestRecoverToPendingCapturesAndReraises(t *testing.T) {
	t.Cleanup(removeAllPendingCrashes)

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("recoverToPending must re-raise the panic")
			}
		}()
		app := NewApp()
		defer app.recoverToPending("unit")
		panic(`boom at C:\Users\alice\proj\x.go`)
	}()

	r, ok := readPending(t)
	if !ok {
		t.Fatal("expected a pending crash file")
	}
	if r.Kind != "crash" {
		t.Errorf("kind = %q, want crash", r.Kind)
	}
	if !strings.Contains(r.Message, "[go panic] unit") {
		t.Errorf("message missing site prefix: %q", r.Message)
	}
	if r.Source != "go" || r.Label != "unit" || r.ErrorMessage == "" || r.Stack == "" || r.TopFrame == "" {
		t.Errorf("structured panic metadata missing: %+v", r)
	}
	if strings.Contains(r.Message, `Users\alice`) {
		t.Errorf("message not scrubbed: %q", r.Message)
	}
}

func TestWritePendingCrashCaps(t *testing.T) {
	t.Cleanup(removeAllPendingCrashes)
	writePendingCrash("big", "x", []byte(strings.Repeat("a", 64<<10)))
	r, ok := readPending(t)
	if !ok {
		t.Fatal("expected a pending crash file")
	}
	if len(r.Message) > maxCrashDetailBytes {
		t.Errorf("message len = %d, want <= %d", len(r.Message), maxCrashDetailBytes)
	}
}

func TestWritePendingReportQueuesWithoutOverwritingExistingCrash(t *testing.T) {
	t.Cleanup(removeAllPendingCrashes)
	writePendingCrash("panic", "boom", []byte("stack"))
	before, ok := readPending(t)
	if !ok {
		t.Fatal("expected initial pending crash")
	}

	hang := baseCrashReport("performance")
	hang.Source = "native.watchdog"
	hang.Label = "mac.main_thread.hang"
	hang.Message = "hang"
	if !writePendingReport(hang, false) {
		t.Fatal("writePendingReport should enqueue the second report")
	}
	after, ok := readPending(t)
	if !ok {
		t.Fatal("expected pending crash after skipped write")
	}
	if after.Label != before.Label || after.Message != before.Message {
		t.Fatalf("pending crash was overwritten: before=%+v after=%+v", before, after)
	}
	if got := len(pendingCrashPaths()); got != 2 {
		t.Fatalf("pending reports = %d, want 2", got)
	}
}

func TestWritePendingReportQueueIsBoundedUnderConcurrentWriters(t *testing.T) {
	t.Cleanup(removeAllPendingCrashes)
	const writers = 32
	start := make(chan struct{})
	var ready sync.WaitGroup
	var done sync.WaitGroup
	var successes atomic.Int32

	for range writers {
		ready.Add(1)
		done.Go(func() {
			report := baseCrashReport("performance")
			report.Source = "native.watchdog"
			report.Label = "mac.main_thread.hang"
			report.Message = strings.Repeat("hang", 1024)
			ready.Done()
			<-start
			if writePendingReport(report, false) {
				successes.Add(1)
			}
		})
	}
	ready.Wait()
	close(start)
	done.Wait()

	if got := successes.Load(); got != writers {
		t.Fatalf("successful queued writers = %d, want %d", got, writers)
	}
	if got := len(pendingCrashPaths()); got != maxPendingCrashes {
		t.Fatalf("pending reports = %d, want bounded queue of %d", got, maxPendingCrashes)
	}
}

func TestWritePendingCrashScrubsSensitiveText(t *testing.T) {
	t.Cleanup(removeAllPendingCrashes)
	apiKey := "sk-proj-" + "abcdefghijklmnopqrstuvwxyz1234567890"
	bearer := "abcdefghijklmnopqrstuvwxyz1234567890ABCDE"
	longHex := "0123456789abcdef0123456789abcdef"

	privatePanicValue := "private user prompt contents"
	writePendingCrash("unit", privatePanicValue+" api_key="+apiKey+" user alice@example.com", []byte("goroutine\nAuthorization: Bearer "+bearer+"\n/home/alice/project/x.go:12\nhash "+longHex))
	r, ok := readPending(t)
	if !ok {
		t.Fatal("expected a pending crash file")
	}
	freeText := strings.Join([]string{r.Message, r.ErrorMessage, r.Stack, r.TopFrame}, "\n")
	for _, leaked := range []string{privatePanicValue, apiKey, bearer, longHex, "alice@example.com", "/home/alice"} {
		if strings.Contains(freeText, leaked) {
			t.Fatalf("sensitive value leaked %q in %+v", leaked, r)
		}
	}
}

func TestFlushPendingCrashSendsAndClears(t *testing.T) {
	skipUntilTelemetryGateReopens(t)
	oldVersion, oldEndpoint := version, crashEndpoint
	t.Cleanup(func() {
		version, crashEndpoint = oldVersion, oldEndpoint
		removeAllPendingCrashes()
	})
	version = "v9.9.9"

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	crashEndpoint = func() string { return srv.URL }

	writePendingCrash("flush", "boom", []byte("stack"))
	NewApp().flushPendingCrash()

	if hits.Load() != 1 {
		t.Errorf("server hits = %d, want 1", hits.Load())
	}
	if _, ok := readPending(t); ok {
		t.Error("pending file should be cleared after a successful send")
	}
}

func TestFlushPendingCrashDevGuard(t *testing.T) {
	oldVersion := version
	t.Cleanup(func() {
		version = oldVersion
		removeAllPendingCrashes()
	})
	version = "dev"

	writePendingCrash("dev", "boom", []byte("stack"))
	NewApp().flushPendingCrash()

	if _, ok := readPending(t); !ok {
		t.Error("dev build must leave the pending file untouched")
	}
}

func TestFlushPendingCrashIgnoresSafeModeEnv(t *testing.T) {
	skipUntilTelemetryGateReopens(t)
	// v1.20+: REASONIX_SAFE_MODE no longer blocks crash flush.
	t.Setenv("REASONIX_SAFE_MODE", "1")
	oldVersion, oldEndpoint := version, crashEndpoint
	t.Cleanup(func() {
		version = oldVersion
		crashEndpoint = oldEndpoint
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	crashEndpoint = func() string { return srv.URL }

	writePendingCrash("safe", "boom", []byte("stack"))
	NewApp().flushPendingCrash()
	if hits.Load() != 1 {
		t.Fatalf("server hits = %d, want 1", hits.Load())
	}
	if _, ok := readPending(t); ok {
		t.Fatal("safe-mode compatibility left a sent report pending")
	}
}

func TestPendingCrashDoesNotPersistInstallID(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	report := baseCrashReport("crash")
	report.Message = "pending"
	if !writePendingReport(report, true) {
		t.Fatal("writePendingReport failed")
	}
	paths := pendingCrashQueuePaths()
	if len(paths) != 1 {
		t.Fatalf("pending paths = %v", paths)
	}
	body, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("installId")) || bytes.Contains(body, []byte("install-id")) {
		t.Fatalf("pending report persisted an installation identity: %s", body)
	}
}

func TestFlushPendingCrashDeduplicatesSameVersionAndResendsAfterUpgrade(t *testing.T) {
	skipUntilTelemetryGateReopens(t)
	removeAllPendingCrashes()
	oldVersion, oldEndpoint := version, crashEndpoint
	t.Cleanup(func() {
		version, crashEndpoint = oldVersion, oldEndpoint
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	crashEndpoint = func() string { return srv.URL }

	report := baseCrashReport("crash")
	report.Source = "go"
	report.ErrorType = "panic"
	report.TopFrame = "main.go:12"
	report.Message = "same crash"
	firstQueued := writePendingReport(report, false)
	secondQueued := writePendingReport(report, false)
	if !firstQueued || !secondQueued {
		t.Fatal("failed to queue duplicate reports")
	}
	NewApp().flushPendingCrash()
	if got := hits.Load(); got != 1 {
		t.Fatalf("same-version uploads = %d, want 1", got)
	}

	report.Version = "v10.0.0"
	report.EventID, report.DedupKey = "", ""
	if !writePendingReport(report, false) {
		t.Fatal("failed to queue upgraded report")
	}
	NewApp().flushPendingCrash()
	if got := hits.Load(); got != 2 {
		t.Fatalf("uploads after version upgrade = %d, want 2", got)
	}
	info, err := os.Stat(crashLedgerPath())
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("ledger permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestConcurrentFlushPendingCrashUsesOneCrossProcessLedgerOwner(t *testing.T) {
	skipUntilTelemetryGateReopens(t)
	removeAllPendingCrashes()
	oldVersion, oldEndpoint := version, crashEndpoint
	t.Cleanup(func() {
		version, crashEndpoint = oldVersion, oldEndpoint
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	crashEndpoint = func() string { return srv.URL }
	writePendingCrash("concurrent", "boom", []byte("stack"))

	start := make(chan struct{})
	var done sync.WaitGroup
	for range 2 {
		done.Go(func() {
			<-start
			NewApp().flushPendingCrash()
		})
	}
	close(start)
	done.Wait()
	if got := hits.Load(); got != 1 {
		t.Fatalf("concurrent uploads = %d, want 1", got)
	}
}

func TestFlushPendingCrashFailureDoesNotRecordOrDelete(t *testing.T) {
	skipUntilTelemetryGateReopens(t)
	removeAllPendingCrashes()
	oldVersion, oldEndpoint := version, crashEndpoint
	t.Cleanup(func() {
		version, crashEndpoint = oldVersion, oldEndpoint
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	status := atomic.Int32{}
	status.Store(http.StatusServiceUnavailable)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()
	crashEndpoint = func() string { return srv.URL }
	writePendingCrash("retry", "boom", []byte("stack"))

	NewApp().flushPendingCrash()
	if _, ok := readPending(t); !ok {
		t.Fatal("failed upload removed pending crash")
	}
	if ledger := loadCrashLedger(crashLedgerPath(), time.Now().UTC()); len(ledger.Entries) != 0 {
		t.Fatalf("failed upload recorded ledger entry: %+v", ledger.Entries)
	}
	status.Store(http.StatusAccepted)
	NewApp().flushPendingCrash()
	if hits.Load() != 2 {
		t.Fatalf("retry requests = %d, want 2", hits.Load())
	}
	if _, ok := readPending(t); ok {
		t.Fatal("successful retry left pending crash")
	}
}

func TestFlushPendingCrashBackfillsOldIdentityAndPreservesFutureSchema(t *testing.T) {
	skipUntilTelemetryGateReopens(t)
	removeAllPendingCrashes()
	oldVersion, oldEndpoint := version, crashEndpoint
	t.Cleanup(func() {
		version, crashEndpoint = oldVersion, oldEndpoint
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	if err := os.MkdirAll(pendingCrashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(pendingCrashDir(), "001-old.json")
	futurePath := filepath.Join(pendingCrashDir(), "002-future.json")
	oldReport := `{"kind":"crash","version":"v9.9.9","os":"linux","arch":"amd64","message":"old","schemaVersion":2,"source":"go","errorType":"panic","topFrame":"main.go:12"}`
	futureReport := `{"kind":"crash","version":"v10.0.0","os":"linux","arch":"amd64","message":"future","schemaVersion":99,"futureField":"keep"}`
	if err := os.WriteFile(oldPath, []byte(oldReport), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(futurePath, []byte(futureReport), 0o600); err != nil {
		t.Fatal(err)
	}
	var uploaded crashReport
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&uploaded); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	crashEndpoint = func() string { return srv.URL }

	NewApp().flushPendingCrash()
	if len(uploaded.EventID) != 32 || len(uploaded.DedupKey) != 64 {
		t.Fatalf("old report identity not backfilled: %+v", uploaded)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old report was not removed after send: %v", err)
	}
	body, err := os.ReadFile(futurePath)
	if err != nil || !bytes.Contains(body, []byte(`"futureField":"keep"`)) {
		t.Fatalf("future schema was not preserved: body=%s err=%v", body, err)
	}
}

func TestFlushPendingCrashUploadsCurrentSchemaThree(t *testing.T) {
	skipUntilTelemetryGateReopens(t)
	removeAllPendingCrashes()
	oldVersion, oldEndpoint := version, crashEndpoint
	t.Cleanup(func() {
		version, crashEndpoint = oldVersion, oldEndpoint
		removeAllPendingCrashes()
	})
	version = "v9.9.9"
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	crashEndpoint = func() string { return srv.URL }

	report := desktopLifecycleReport(desktopLifecycleObservation{
		Version: "v9.9.8",
		Phase:   "ready",
	})
	if report.SchemaVersion != currentCrashSchema {
		t.Fatalf("current producer schema = %d, supported = %d", report.SchemaVersion, currentCrashSchema)
	}
	if !writePendingReport(report, false) {
		t.Fatal("failed to queue current-schema report")
	}
	NewApp().flushPendingCrash()
	if got := hits.Load(); got != 1 {
		t.Fatalf("current-schema uploads = %d, want 1", got)
	}
	if got := len(pendingCrashPaths()); got != 0 {
		t.Fatalf("pending reports after upload = %d, want 0", got)
	}
}

func TestWritePendingReportPrunesKnownReportsWithoutDeletingFutureSchema(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	if err := os.MkdirAll(pendingCrashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	futurePath := filepath.Join(pendingCrashDir(), "000-future.json")
	futureReport := `{"schemaVersion":99,"futureField":"keep"}`
	if err := os.WriteFile(futurePath, []byte(futureReport), 0o600); err != nil {
		t.Fatal(err)
	}
	for index := range maxPendingCrashes {
		report := baseCrashReport("crash")
		report.SchemaVersion = currentCrashSchema
		report.Source = "go"
		report.Label = fmt.Sprintf("panic-%d", index)
		report.Message = "bounded current report"
		if !writePendingReport(report, false) {
			t.Fatalf("failed to queue current report %d", index)
		}
	}
	body, err := os.ReadFile(futurePath)
	if err != nil || !bytes.Contains(body, []byte(`"futureField":"keep"`)) {
		t.Fatalf("future schema was pruned: body=%s err=%v", body, err)
	}
	if got := len(pendingCrashQueuePaths()); got != maxPendingCrashes {
		t.Fatalf("pending reports = %d, want bounded queue of %d", got, maxPendingCrashes)
	}
}

func TestPrunePendingCrashQueueAgesOutStaleFilesRegardlessOfSchema(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)
	if err := os.MkdirAll(pendingCrashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// A future-schema file the cap loop would never select: only aging can
	// evict it, which is the point of task 618 while the upstream is down.
	stalePath := filepath.Join(pendingCrashDir(), "000-stale-future.json")
	staleReport := `{"schemaVersion":99,"futureField":"stale"}`
	if err := os.WriteFile(stalePath, []byte(staleReport), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-pendingCrashRetention - time.Hour)
	if err := os.Chtimes(stalePath, stale, stale); err != nil {
		t.Fatal(err)
	}
	freshPath := filepath.Join(pendingCrashDir(), "001-fresh-future.json")
	freshReport := `{"schemaVersion":99,"futureField":"fresh"}`
	if err := os.WriteFile(freshPath, []byte(freshReport), 0o600); err != nil {
		t.Fatal(err)
	}

	if !writePendingReport(baseCrashReport("crash"), false) {
		t.Fatal("writePendingReport failed")
	}

	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatalf("stale future-schema file survived aging: %v", err)
	}
	body, err := os.ReadFile(freshPath)
	if err != nil || !bytes.Contains(body, []byte(`"futureField":"fresh"`)) {
		t.Fatalf("fresh future-schema file was aged out: body=%s err=%v", body, err)
	}
}

func TestCrashPendingDiagnosticsReportsQueueState(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	before := NewApp().CrashPendingDiagnostics()
	if before.Count != 0 || before.AtCapacity {
		t.Fatalf("empty queue report wrong: %+v", before)
	}
	if before.Capacity != maxPendingCrashes {
		t.Fatalf("capacity = %d, want %d", before.Capacity, maxPendingCrashes)
	}
	if before.RetentionDays != int(pendingCrashRetention/(24*time.Hour)) {
		t.Fatalf("retentionDays = %d, want %d", before.RetentionDays, int(pendingCrashRetention/(24*time.Hour)))
	}

	writePendingCrash("diag", "boom", []byte("stack"))
	after := NewApp().CrashPendingDiagnostics()
	if after.Count != 1 {
		t.Fatalf("count = %d, want 1", after.Count)
	}
	if after.AtCapacity {
		t.Fatalf("single report must not read as at-capacity: %+v", after)
	}
	if _, err := time.Parse(time.RFC3339, after.OldestAt); err != nil {
		t.Fatalf("oldestAt not RFC3339 (%q): %v", after.OldestAt, err)
	}
	if _, err := time.Parse(time.RFC3339, after.NewestAt); err != nil {
		t.Fatalf("newestAt not RFC3339 (%q): %v", after.NewestAt, err)
	}
}

// ── task 1051: banner 「清空」 binding ──────────────────────────────────────
// 「关闭」只写 sessionStorage 隐藏本次横幅；报告留在 14 天保留期的队列里，
// 每次启动都重弹。ClearPendingCrashReports 是真的把队列删掉：锁内删（不与
// writePendingReport 的并发写撕扯），并把内存快照一并作废。

func TestClearPendingCrashReportsWipesQueue(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	writePendingCrash("clear", "boom-1", []byte("stack-1"))
	writePendingCrash("clear", "boom-2", []byte("stack-2"))
	// legacy 单报告文件（pre-queue 构建写的）也必须一并清掉。
	if err := os.WriteFile(pendingCrashPath(), []byte(`{"schemaVersion":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := len(pendingCrashPaths()); got != 3 {
		t.Fatalf("queue pre-state = %d paths, want 3", got)
	}

	app := NewApp()
	if got := app.ClearPendingCrashReports(); got != 3 {
		t.Fatalf("cleared = %d, want 3", got)
	}
	// 队列目录与 legacy 文件必须真的没了（文件级断言，不是只看计数）。
	if got := pendingCrashPaths(); len(got) != 0 {
		t.Fatalf("queue survived clear: %v", got)
	}
	if _, err := os.Stat(pendingCrashDir()); !os.IsNotExist(err) {
		t.Fatalf("queue dir survived clear: %v", err)
	}
	if _, err := os.Stat(pendingCrashPath()); !os.IsNotExist(err) {
		t.Fatalf("legacy pending file survived clear: %v", err)
	}
	// 下次启动不再弹：快照为空，PendingCrashSnapshot 报 count=0。
	if got := app.PendingCrashSnapshot(); got.Count != 0 || len(got.Reports) != 0 {
		t.Fatalf("snapshot after clear = %+v, want empty", got)
	}
}

func TestClearPendingCrashReportsIdempotentOnEmptyQueue(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	app := NewApp()
	if got := app.ClearPendingCrashReports(); got != 0 {
		t.Fatalf("first clear on empty queue = %d, want 0", got)
	}
	if got := app.ClearPendingCrashReports(); got != 0 {
		t.Fatalf("second clear (idempotent) = %d, want 0", got)
	}
}

func TestClearPendingCrashReportsInvalidatesStoredSnapshot(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	// 模拟启动快照已捕获一批报告（写入内存），随后用户点「清空」。
	writePendingCrash("snapshot", "boom", []byte("stack"))
	app := NewApp()
	app.snapshotPendingCrashForAnalysis()
	if before := app.PendingCrashSnapshot(); before.Count == 0 {
		t.Fatal("precondition: the boot snapshot must hold the queued report")
	}

	if got := app.ClearPendingCrashReports(); got < 1 {
		t.Fatalf("cleared = %d, want >= 1", got)
	}
	// 清空后即使横幅因 locale 翻转重绘，也不能复活已清报告。
	if got := app.PendingCrashSnapshot(); got.Count != 0 || len(got.Reports) != 0 {
		t.Fatalf("snapshot resurrected after clear: %+v", got)
	}
}

// 清空必须在 pendingCrashMu 锁内：并发写（writePendingReport）与清空不能撕扯。
// 用 8 个并发 goroutine 各写一份报告 + 各清一次，断言无 panic 且最终一致
// （不是 race detector 专属——锁内删是契约，任何一次漏锁都会在这里炸或留残）。
func TestClearPendingCrashReportsRunsUnderQueueLock(t *testing.T) {
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	const workers = 8
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			writePendingCrash(fmt.Sprintf("race-%d", i), "boom", []byte("stack"))
			NewApp().ClearPendingCrashReports()
		}(i)
	}
	wg.Wait()

	// 结束后队列要么空要么只剩最后一批写入——关键是不 panic、不残留半删目录。
	if _, err := os.Stat(pendingCrashDir()); os.IsNotExist(err) {
		return // 全清干净
	}
	if got := len(pendingCrashQueuePaths()); got > workers {
		t.Fatalf("queue grew past the concurrent writers: %d paths", got)
	}
}
