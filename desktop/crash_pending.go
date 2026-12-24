package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"
)

// crash_pending.go captures Go-side panics to disk and ships them on the next
// launch. Frontend crashes are click-to-send, but an unrecovered Go panic kills the
// process before the user can react, so the whole agent/provider/tool layer would
// otherwise never surface a single report. The resend is gated on the same
// desktop.telemetry opt-out as the launch ping.

const (
	pendingCrashFile      = "crash-pending.json" // legacy single-report path
	pendingCrashQueueDir  = "crash-pending"
	maxPendingCrashes     = 10
	currentCrashSchema    = 3
	crashLedgerFile       = "crash-upload-ledger-v1.json"
	maxCrashLedger        = 512
	crashLedgerRetention  = 180 * 24 * time.Hour
	pendingCrashRetention = 14 * 24 * time.Hour
)

var (
	pendingCrashMu       sync.Mutex
	pendingCrashSequence atomic.Uint64
)

func pendingCrashPath() string {
	return filepath.Join(config.MemoryUserDir(), pendingCrashFile)
}

func pendingCrashDir() string {
	return filepath.Join(config.MemoryUserDir(), pendingCrashQueueDir)
}

// recoverToPending records a panicking goroutine to the pending-crash file and
// re-raises, so the process still crashes exactly as before — the stack is now
// shipped next launch instead of lost.
func (a *App) recoverToPending(site string) {
	r := recover()
	if r == nil {
		return
	}
	writePendingCrash(site, r, debug.Stack())
	panic(r)
}

func writePendingCrash(site string, r any, stack []byte) {
	stackText := string(stack)
	msg := sanitizeCrashText(fmt.Sprintf("[go panic] %s\n\n%s", site, stackText), maxCrashDetailBytes)
	report := baseCrashReport("crash")
	report.SchemaVersion = 2
	report.Source = "go"
	report.Label = sanitizeCrashField(site, 64)
	report.ErrorType = sanitizeCrashField(fmt.Sprintf("%T", r), 128)
	report.ErrorMessage = sanitizeCrashText("Go panic captured at "+site+".", maxCrashFieldBytes)
	report.Stack = sanitizeCrashText(stackText, maxCrashStackBytes)
	report.TopFrame = topFrameFromStack(report.Stack)
	report.Message = msg
	if writePendingReport(report, true) {
		markFatalCrashCovered()
	}
}

func writePendingReport(report crashReport, overwrite bool) bool {
	_ = overwrite // retained for source compatibility; the queue never overwrites.
	if ensureCrashIdentity(&report) != nil {
		return false
	}
	body, err := json.Marshal(report)
	if err != nil {
		return false
	}
	dir := pendingCrashDir()
	if os.MkdirAll(dir, 0o700) != nil {
		return false
	}
	pendingCrashMu.Lock()
	defer pendingCrashMu.Unlock()
	name := strconv.FormatInt(time.Now().UTC().UnixNano(), 10) + "-" +
		strconv.Itoa(os.Getpid()) + "-" +
		strconv.FormatUint(pendingCrashSequence.Add(1), 10) + ".json"
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	n, err := f.Write(body)
	closeErr := f.Close()
	if err != nil || closeErr != nil || n != len(body) {
		_ = os.Remove(path)
		return false
	}
	return prunePendingCrashQueue(path)
}

func prunePendingCrashQueue(writtenPath string) bool {
	paths := ageOutPendingCrashes(pendingCrashQueuePaths())
	for len(paths) > maxPendingCrashes {
		victim := -1
		for index, candidate := range paths {
			body, err := os.ReadFile(candidate)
			var header struct {
				SchemaVersion int `json:"schemaVersion"`
			}
			if err != nil || json.Unmarshal(body, &header) != nil || header.SchemaVersion <= currentCrashSchema {
				victim = index
				break
			}
		}
		if victim < 0 {
			break
		}
		_ = os.Remove(paths[victim])
		paths = append(paths[:victim], paths[victim+1:]...)
	}
	_, err := os.Stat(writtenPath)
	return err == nil
}

// ageOutPendingCrashes removes queue files older than pendingCrashRetention and
// returns the survivors (task 618). Without this the queue could only shrink via
// the schema-based cap loop above, which never selects future-schema victims —
// so while the upstream endpoint is down, files a preview build wrote would sit
// on disk forever. Aging applies regardless of schema; a file written within the
// window is never touched.
func ageOutPendingCrashes(paths []string) []string {
	if len(paths) == 0 {
		return paths
	}
	cutoff := time.Now().Add(-pendingCrashRetention)
	kept := paths[:0]
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(path)
			continue
		}
		kept = append(kept, path)
	}
	return kept
}

type crashUploadLedger struct {
	Version int               `json:"version"`
	Entries map[string]string `json:"entries"`
}

func crashLedgerPath() string {
	return filepath.Join(config.MemoryUserDir(), "diagnostics", crashLedgerFile)
}

func crashLedgerKey(report crashReport) string {
	return report.Version + ":" + report.DedupKey
}

func loadCrashLedger(path string, now time.Time) crashUploadLedger {
	ledger := crashUploadLedger{Version: 1, Entries: map[string]string{}}
	body, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(body, &ledger) != nil || ledger.Version != 1 || ledger.Entries == nil {
		return crashUploadLedger{Version: 1, Entries: map[string]string{}}
	}
	cutoff := now.Add(-crashLedgerRetention)
	for key, value := range ledger.Entries {
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil || at.Before(cutoff) {
			delete(ledger.Entries, key)
		}
	}
	return ledger
}

func saveCrashLedger(path string, ledger crashUploadLedger) error {
	if len(ledger.Entries) > maxCrashLedger {
		type row struct{ key, at string }
		rows := make([]row, 0, len(ledger.Entries))
		for key, at := range ledger.Entries {
			rows = append(rows, row{key: key, at: at})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].at > rows[j].at })
		for _, item := range rows[maxCrashLedger:] {
			delete(ledger.Entries, item.key)
		}
	}
	body, err := json.Marshal(ledger)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, body, 0o600)
}

func pendingCrashQueuePaths() []string {
	entries, err := os.ReadDir(pendingCrashDir())
	if err != nil {
		return nil
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
			paths = append(paths, filepath.Join(pendingCrashDir(), entry.Name()))
		}
	}
	sort.Strings(paths)
	return paths
}

func pendingCrashPaths() []string {
	paths := make([]string, 0, maxPendingCrashes+1)
	if _, err := os.Stat(pendingCrashPath()); err == nil {
		paths = append(paths, pendingCrashPath())
	}
	return append(paths, pendingCrashQueuePaths()...)
}

func removeAllPendingCrashes() {
	pendingCrashMu.Lock()
	removeAllPendingCrashesLocked()
	pendingCrashMu.Unlock()
}

// removeAllPendingCrashesLocked is removeAllPendingCrashes' body; the exported
// ClearPendingCrashReports binding and the telemetry-off flush drop both run it
// under pendingCrashMu so a clear can never race a concurrent queue write
// (task 1051). Do not call it without the lock held.
func removeAllPendingCrashesLocked() {
	_ = os.Remove(pendingCrashPath())
	_ = os.RemoveAll(pendingCrashDir())
	_ = os.Remove(fatalCrashCoveredPath())
	_ = os.Remove(crashLedgerPath())
	_ = os.Remove(crashLedgerPath() + ".lock")
	// Task 763: the watermark names files this call just wiped; a stale mark
	// could never suppress a fresh report (new names sort higher), but a reset
	// keeps "no queue = nothing seen" literally true.
	_ = os.Remove(crashPromptWatermarkPath())
	// tl2431: the analyzed list is a consumption record FOR the queue — with
	// the evidence gone the markers are dangling state. Wipe it in the same
	// batch so「清空」really starts from zero (age-out alone would leave the
	// list holding keys whose reports no longer exist).
	_ = os.Remove(crashAnalyzedPath())
}

// ClearPendingCrashReports is the pending-crash banner's 「清空」 action (task
// 1051). The banner's 「关闭」 only hides it for the current run
// (sessionStorage), so a report inside the 14-day retention window re-surfaced
// on every launch; the user asked to be able to dismiss the batch for good.
// It wipes the queue (dir + legacy file) for real, under pendingCrashMu, so a
// fresh crash written concurrently is either kept (written after the wipe) or
// deliberately discarded (written before it) — never half-deleted. Idempotent:
// clearing an empty queue returns 0. Returns the number of reports dropped.
func (a *App) ClearPendingCrashReports() int {
	paths := pendingCrashPaths()
	pendingCrashMu.Lock()
	removeAllPendingCrashesLocked()
	pendingCrashMu.Unlock()
	// The snapshot handed to the frontend banner this run is in-memory only;
	// without this the banner could re-paint the very reports just wiped (a
	// later locale flip re-renders visibleReport).
	a.crashAnalysisMu.Lock()
	a.pendingCrashReports = nil
	a.pendingCrashSnapshotTaken = true
	a.crashAnalysisMu.Unlock()
	if len(paths) > 0 {
		slog.Info("desktop: pending crash reports cleared from the startup banner", "cleared", len(paths))
	}
	return len(paths)
}

// CrashPendingDiagnosticsReport is the diagnostics-settings view of the local
// crash-pending queue (task 618). AtCapacity means the queue hit its cap — with
// a healthy upstream that is a coincidence, but an upstream outage keeps it
// pinned there, so the UI uses it as the "uploads are failing" hint.
type CrashPendingDiagnosticsReport struct {
	Count         int    `json:"count"`
	Capacity      int    `json:"capacity"`
	RetentionDays int    `json:"retentionDays"`
	OldestAt      string `json:"oldestAt,omitempty"`
	NewestAt      string `json:"newestAt,omitempty"`
	AtCapacity    bool   `json:"atCapacity"`
}

// CrashPendingDiagnostics reports the local pending-crash queue state for the
// diagnostics settings page. Read-only: nothing here mutates the queue.
func (a *App) CrashPendingDiagnostics() CrashPendingDiagnosticsReport {
	report := CrashPendingDiagnosticsReport{
		Count:         len(pendingCrashPaths()),
		Capacity:      maxPendingCrashes,
		RetentionDays: int(pendingCrashRetention / (24 * time.Hour)),
		AtCapacity:    false,
	}
	var oldest, newest time.Time
	for _, path := range pendingCrashQueuePaths() {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if oldest.IsZero() || info.ModTime().Before(oldest) {
			oldest = info.ModTime()
		}
		if newest.IsZero() || info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	if !oldest.IsZero() {
		report.OldestAt = oldest.UTC().Format(time.RFC3339)
		report.NewestAt = newest.UTC().Format(time.RFC3339)
	}
	report.AtCapacity = report.Count >= maxPendingCrashes
	return report
}

// goSafe/goRemoteTabSafe (tl1942 batch C) moved to
// internal/desktop/procutil as procutil.GoSafe/procutil.GoRemoteTabSafe; call
// sites pass a.panicSink (= writePendingCrash) so goroutine launches no longer
// route through the crash hub. Semantics preserved: record then re-raise.
// recoverToPending stays for the function-level defer sites that recover their
// own body.

// flushPendingCrash drains a Go panic captured on a prior run and POSTs it, then
// clears it. Runs at launch alongside the ping; honours the telemetry opt-out by
// dropping the file unsent.
//
// tl2262: with no configured crash endpoint (the fork default — the upstream
// crash.reasonix.io is NXDOMAIN) the flush SHIPS NOTHING and KEEPS the queue:
// the reports stay archived for the one-click analysis channel and the
// diagnostics page, stale files age out on the 14-day retention, and the old
// "telemetry off ⇒ wipe the queue" branch only applies once an endpoint is
// configured (the pre-tl2262 semantics, unchanged).
func (a *App) flushPendingCrash() {
	if version == "dev" {
		return
	}
	paths := pendingCrashPaths()
	if len(paths) == 0 {
		return
	}
	if crashEndpoint() == "" {
		// Fail-closed: archive, age out stale files, send nothing — no DNS, no
		// upload-failed Warn. Runs under the queue lock like the write path's
		// prune so an aging pass can never race a concurrent queue write.
		pendingCrashMu.Lock()
		ageOutPendingCrashes(paths)
		pendingCrashMu.Unlock()
		return
	}
	cfg, err := config.Load()
	if err != nil {
		return
	}
	if !cfg.DesktopTelemetry() {
		removeAllPendingCrashes()
		return
	}
	c, err := httpClient()
	if err != nil {
		return
	}
	lockContext, cancel := context.WithTimeout(a.bootContext(), 3*time.Second)
	defer cancel()
	ledgerPath := crashLedgerPath()
	if os.MkdirAll(filepath.Dir(ledgerPath), 0o700) != nil {
		return
	}
	release, err := filelock.AcquireWithExternalTimeout(lockContext, ledgerPath+".lock", 2*time.Second)
	if err != nil {
		return
	}
	defer release()
	ledger := loadCrashLedger(ledgerPath, time.Now().UTC())
	for _, path := range paths {
		body, readErr := readFileUTF8(path)
		if readErr != nil {
			continue
		}
		var r crashReport
		if json.Unmarshal(body, &r) != nil {
			_ = os.Remove(path)
			continue
		}
		if r.SchemaVersion > currentCrashSchema {
			continue
		}
		identityChanged := r.EventID == "" || r.DedupKey == ""
		if ensureCrashIdentity(&r) != nil {
			break
		}
		if identityChanged {
			updated, marshalErr := json.Marshal(r)
			if marshalErr != nil || fileutil.AtomicWriteFile(path, updated, 0o600) != nil {
				break
			}
		}
		key := crashLedgerKey(r)
		if _, alreadySent := ledger.Entries[key]; alreadySent {
			_ = os.Remove(path)
			continue
		}
		if postCrashReport(a.bootContext(), c, crashEndpoint(), r) != nil {
			break
		}
		ledger.Entries[key] = time.Now().UTC().Format(time.RFC3339Nano)
		if saveCrashLedger(ledgerPath, ledger) != nil {
			break
		}
		_ = os.Remove(path)
	}
	_ = os.Remove(pendingCrashDir())
}

// ── task 663 gap ④: pending-crash analysis entry ────────────────────────────
// A Go panic kills the process, so the crash overlay and the "rotate the tab"
// pipeline can never run for a real crash — the report only exists as a
// pending queue file for the NEXT launch. Until now that launch shipped it
// silently (telemetry) or dropped it (telemetry off). snapshotPendingCrashFor
// Analysis captures the queue BEFORE flushPendingCrash runs, and
// PendingCrashSnapshot exposes the copy so the frontend can offer one-click
// analysis of the previous run's panic at startup instead of silent shipping.

// maxPendingCrashAnalysisReports caps the snapshot the frontend is offered:
// analyzing the newest handful covers the actionable case; the queue cap is 10.
const maxPendingCrashAnalysisReports = 3

// PendingCrashSnapshotReport is the startup read model for the analysis entry.
// Reports are the payload JSONs (schema-2 frontend shape, newest first) ready
// to hand to StartCrashAnalysis verbatim.
type PendingCrashSnapshotReport struct {
	Count   int      `json:"count"`
	Reports []string `json:"reports,omitempty"`
	// tl2431: live (post-age-out) keys of already-analyzed reports — eventId,
	// falling back to dedupKey (crashAnalyzedKey). The banner checks the newest
	// payload's identity against this list to paint the「已分析 · 再次分析」
	// face; re-analysis stays allowed, this only makes it visually distinct.
	AnalyzedKeys []string `json:"analyzedKeys,omitempty"`
}

// pendingReportToAnalysisPayload maps a queued crashReport into the analysis
// payload JSON that StartCrashAnalysis parses structurally. Queued reports may
// carry any schema ≤ currentCrashSchema (writePendingCrash writes 2, the
// startup/webview diagnostic writers write 3); the source schema is preserved
// when in range and normalized to 2 otherwise.
//
// Issue #45 (task 878): the payload keeps the ORIGINAL report's identity —
// version/eventId/dedupKey plus the source schemaVersion — and is marked
// analysisReplay. The analysis therefore reads the true source ("a schema-3
// report written by version X on date Y") instead of a payload re-stamped with
// the current run's version, a regenerated eventId, and a schema downgraded to
// 2; and the marker lets postCrashReport refuse any path that would upload the
// replay back into the crash statistics.
func pendingReportToAnalysisPayload(r crashReport) (string, error) {
	schema := r.SchemaVersion
	if schema < 2 || schema > currentCrashSchema {
		schema = 2
	}
	payload := frontendCrashPayload{
		SchemaVersion:   schema,
		Kind:            r.Kind,
		Source:          r.Source,
		Label:           r.Label,
		Message:         r.Message,
		ErrorType:       r.ErrorType,
		ErrorMessage:    r.ErrorMessage,
		Stack:           r.Stack,
		ComponentStack:  r.ComponentStack,
		TopFrame:        r.TopFrame,
		FingerprintHint: r.FingerprintHint,
		TestMock:        r.TestMock,
		BuildCommit:     r.BuildCommit,
		Channel:         r.Channel,
		Language:        r.Language,
		View:            r.View,
		Breadcrumbs:     r.Breadcrumbs,
		OccurredAt:      r.OccurredAt,
		Version:         r.Version,
		EventID:         r.EventID,
		DedupKey:        r.DedupKey,
		AnalysisReplay:  true,
		AnalysisOf:      r.EventID,
	}
	if _, ok := normalizeReportKind(payload.Kind); !ok {
		payload.Kind = "crash"
	}
	if payload.Source == "" {
		payload.Source = "go"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// pendingReportPromptWorthy mirrors task 804: only reports the user must act
// on reach the startup analysis banner. WebView2 frame/GPU/utility subprocess
// failures (kind=performance, outcome=degraded — the diagnostics layer's
// default classification) are routinely self-healed by the runtime and must
// not present as "上次运行崩溃". The queue itself is untouched: the report
// still flushes (telemetry) and stays queryable via CrashPendingDiagnostics —
// this gate lives ONLY on the prompt surface (snapshotPendingCrashForAnalysis
// and the un-snapshotted fallback in PendingCrashSnapshot).
func pendingReportPromptWorthy(r crashReport) bool {
	if r.Kind != "performance" {
		return true
	}
	if r.WebRuntime == nil {
		// performance without web-runtime context is not the WebView2
		// degraded family this task targets; keep it surfaced (fail-open for
		// unknown producers, fail-closed was never the goal here).
		return true
	}
	return false
}

// pendingCrashAnalysisPayloads reads the queue newest-first and returns the
// schema-2 analysis payloads for up to maxPendingCrashAnalysisReports reports.
// Files beyond the current schema are skipped (flushPendingCrash skips them
// too); unreadable or unparseable files are skipped, never fatal.
// promptOnly filters out reports that must not reach the startup banner
// (task 804); pass false for diagnostics/analysis surfaces that must see the
// full queue.
func pendingCrashAnalysisPayloads(paths []string, promptOnly bool) []string {
	out := make([]string, 0, maxPendingCrashAnalysisReports)
	for i := len(paths) - 1; i >= 0 && len(out) < maxPendingCrashAnalysisReports; i-- {
		body, err := readFileUTF8(paths[i])
		if err != nil {
			continue
		}
		var r crashReport
		if json.Unmarshal(body, &r) != nil || r.SchemaVersion > currentCrashSchema {
			continue
		}
		if promptOnly && !pendingReportPromptWorthy(r) {
			continue
		}
		payload, err := pendingReportToAnalysisPayload(r)
		if err != nil {
			continue
		}
		out = append(out, payload)
	}
	return out
}

// ── task 763: seen-watermark for the startup analysis entry ─────────────────
// 21.5 装机实测（2026-10-11 03:08 更新重启）：上游 crash 端点 10-08 起 503，
// crash-pending 队列积压无法清空，而本入口只要 count>0 就弹「上次运行崩溃」
// ——于是每次启动（含每次更新重启）都重弹积压旧报告，更新重启被用户读成
// 「被误判为崩溃」。实证：03:08 重启本身全链干净（旧进程 shutdown teardown
// complete、lifecycle 记录已清、本次重启零新报告），弹的全是 10-08~10-10 积压。
//
// 修法：启动快照只面呈「比上次已面呈更新」的报告（文件名水位）；积压旧报告
// 不再重弹，但仍在上传（flushPendingCrash 不变）与设置页诊断
// （CrashPendingDiagnostics 不变）可见。真崩溃写入新文件 > 水位 → 照常弹。
// 失败方向：水位读不到 = 全部面呈（与旧行为一致）；水位写不进 = 下次重弹
// （吵而不丢）。

// crashPromptWatermarkFile records the newest queue filename the analysis
// entry has already surfaced. Queue filenames are time-sortable
// (UnixNano-pid-seq), so "name > watermark" is the fresh-evidence test.
const crashPromptWatermarkFile = "crash-prompt-watermark.json"

type crashPromptWatermark struct {
	NewestSeen string `json:"newestSeen"`
}

func crashPromptWatermarkPath() string {
	return filepath.Join(config.MemoryUserDir(), "diagnostics", crashPromptWatermarkFile)
}

// loadCrashPromptWatermark returns the newest already-surfaced queue filename,
// "" when none (first boot) or on any read failure — both fail open to the
// old surface-everything behavior. tl2431: the corrupt-file Warn now carries
// the file name (归因打点), and a non-absence read error warns too — absence
// is the normal first-boot shape and stays silent.
func loadCrashPromptWatermark() string {
	body, err := os.ReadFile(crashPromptWatermarkPath())
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("desktop: crash prompt watermark read failed; surfacing the whole queue",
				"path", crashPromptWatermarkFile, "err", err)
		}
		return ""
	}
	var mark crashPromptWatermark
	if json.Unmarshal(body, &mark) != nil {
		slog.Warn("desktop: crash prompt watermark unreadable; surfacing the whole queue",
			"path", crashPromptWatermarkFile)
		return ""
	}
	return mark.NewestSeen
}

// saveCrashPromptWatermark records the newest surfaced queue filename.
// Best-effort: a failure means the next launch re-surfaces the same reports —
// noisy, never lossy — so it only warns. tl2431: the warns carry the file name
// so a failing write is attributable from desktop.log alone.
func saveCrashPromptWatermark(newestSeen string) {
	if newestSeen == "" {
		return
	}
	body, err := json.Marshal(crashPromptWatermark{NewestSeen: newestSeen})
	if err != nil {
		slog.Warn("desktop: crash prompt watermark marshal failed", "path", crashPromptWatermarkFile, "err", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(crashPromptWatermarkPath()), 0o700); err != nil {
		slog.Warn("desktop: crash prompt watermark write failed", "path", crashPromptWatermarkFile, "err", err)
		return
	}
	if err := fileutil.AtomicWriteFile(crashPromptWatermarkPath(), body, 0o600); err != nil {
		slog.Warn("desktop: crash prompt watermark write failed", "path", crashPromptWatermarkFile, "err", err)
	}
}

// freshPendingCrashPathsForPrompt splits the queue into reports the analysis
// entry has not surfaced yet. The legacy single crash-pending.json (written by
// pre-queue builds) predates the naming scheme and always counts as fresh —
// at most one file of unexamined evidence.
func freshPendingCrashPathsForPrompt(paths []string, seen string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if filepath.Base(path) == pendingCrashFile || filepath.Base(path) > seen {
			out = append(out, path)
		}
	}
	return out
}

// newestPendingCrashQueueName returns the lexically newest queue-dir filename
// (the watermark advance target), "" when the queue holds only the legacy file.
func newestPendingCrashQueueName(paths []string) string {
	newest := ""
	for _, path := range paths {
		name := filepath.Base(path)
		if name == pendingCrashFile {
			continue
		}
		if name > newest {
			newest = name
		}
	}
	return newest
}

// ── task 847 sweep, retired by tl2259 ───────────────────────────────────────
// The sweepBenignLifecyclePendingReports / benignLifecyclePendingReport pair
// existed because the crash SOURCE used to misjudge planned exits from phase
// shapes (task 377 benign list) and a same-boot misjudgment would otherwise be
// re-surfaced by the snapshot below (763 复发#2). tl2259 made the source
// judgment registration-based: the disposition only writes a lifecycle report
// for an UNREGISTERED death — crash evidence by definition — so there is no
// "already-judged non-crash" family left to sweep, and retiring
// shutting_down/healthy reports would kill the new evidence class (a quit
// registration lost to a write failure is a real anomaly worth prompting on).
// The 377-era backlog is two months past its watermark + flush horizon.

// snapshotPendingCrashForAnalysis captures the pending queue into memory.
// Called from startup BEFORE flushPendingCrash: the flush ships (telemetry on)
// or drops (telemetry off) the files either way, and the analysis entry must
// survive both. Task 763: only reports newer than the seen-watermark are
// surfaced; a snapshot with nothing fresh still counts as taken, so the
// frontend fallback cannot resurrect the suppressed backlog.
func (a *App) snapshotPendingCrashForAnalysis() {
	a.crashAnalysisMu.Lock()
	a.pendingCrashSnapshotTaken = true
	a.crashAnalysisMu.Unlock()

	paths := pendingCrashPaths()
	if len(paths) == 0 {
		return
	}
	// Task 847's sweep retired with tl2259: every queued native.lifecycle
	// report is now written only for an unregistered death (crash evidence),
	// so nothing here may be swept — the watermark below owns the surfacing.
	fresh := freshPendingCrashPathsForPrompt(paths, loadCrashPromptWatermark())
	payloads := pendingCrashAnalysisPayloads(fresh, true)
	a.crashAnalysisMu.Lock()
	a.pendingCrashReports = payloads
	a.crashAnalysisMu.Unlock()
	saveCrashPromptWatermark(newestPendingCrashQueueName(paths))
}

// PendingCrashSnapshot reports the boot-time snapshot. Count/Reports carry the
// FRESH evidence only (task 763): the frontend banner keys off count>0, so
// counting the suppressed backlog here would re-surface it every launch. The
// full queue stays visible via CrashPendingDiagnostics. When this process
// never snapshotted (dev flows, tests, or a report written after boot), it
// falls back to reading the live queue — today's behavior, unfiltered.
func (a *App) PendingCrashSnapshot() PendingCrashSnapshotReport {
	a.crashAnalysisMu.Lock()
	stored := a.pendingCrashReports
	snapshotted := a.pendingCrashSnapshotTaken
	a.crashAnalysisMu.Unlock()
	if !snapshotted {
		stored = pendingCrashAnalysisPayloads(pendingCrashPaths(), true)
	}
	// tl2431: read at call time (not snapshot time) so an analysis that
	// happened mid-run is reflected on the next banner paint too.
	return PendingCrashSnapshotReport{
		Count:        len(stored),
		Reports:      stored,
		AnalyzedKeys: crashAnalyzedKeys(),
	}
}
