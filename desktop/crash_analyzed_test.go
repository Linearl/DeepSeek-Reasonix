package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ── tl2431: the analyzed-list markers ───────────────────────────────────────
// The incident shape (fork issue #132): the same eventId was analyzed twice
// (first report + analysisReplay) and read as two separate incidents. These
// tests pin the consumption record: marker written ONLY on a successful
// analysis submission, repeat runs log a greppable notice, the list ages out
// on the 14-day retention, 「清空」 wipes it with the queue, and a corrupt
// list fails open WITHOUT blocking the analysis entry. The queue files
// themselves are never touched by any of this (non-goal: 不删现场).

const (
	tl2431EventID  = "d63a5947feedface0000000000000000000000000000000000000097ff48"
	tl2431DedupKey = "5f1b2c3d4e5f607172737475767778797a7b7c7d7e7f80818283848586878889"
)

// tl2431ReplayPayload builds the analysisReplay detail the startup banner
// hands to StartCrashAnalysis: the ORIGINAL event's identity rides along, so
// every replay of the same queued report carries the same key.
func tl2431ReplayPayload(t *testing.T, eventID, dedupKey string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"schemaVersion":  2,
		"kind":           "crash",
		"source":         "go",
		"message":        "[go panic] boom",
		"errorType":      "runtime.errorString",
		"errorMessage":   "boom",
		"analysisReplay": true,
		"eventId":        eventID,
		"dedupKey":       dedupKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// tl2431DriveCrashAnalysis runs the one-click flow hermetically (same seam
// stubs as the crash_analysis_test.go family) and returns the analyzed-list
// path. submitErr injects a submit failure for the no-marker-on-failure case.
func tl2431DriveCrashAnalysis(t *testing.T, detail string, submitErr error) string {
	t.Helper()
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	app.runtimeEvents.EmitFn = func(context.Context, string, ...any) {}
	app.mu.Lock()
	app.tabs["tab-user"] = &WorkspaceTab{ID: "tab-user", Scope: "global",
		TopicID: "topic-user", TopicTitle: "user work", Ctrl: &heartbeatExecuteTaskCtrlStub{}, Ready: true}
	app.tabOrder = []string{"tab-user"}
	app.activeTabID = "tab-user"
	app.mu.Unlock()

	sourceDir := t.TempDir()
	origSource, origGh, origSubmit := crashAnalysisSourceDir, crashAnalysisGhAuth, crashAnalysisSubmit
	crashAnalysisSourceDir = func() string { return sourceDir }
	crashAnalysisGhAuth = func() (bool, string) { return true, "" }
	crashAnalysisSubmit = func(a *App, tabID, instruction string) error { return submitErr }
	t.Cleanup(func() {
		crashAnalysisSourceDir, crashAnalysisGhAuth, crashAnalysisSubmit = origSource, origGh, origSubmit
	})

	globalDir := desktopSessionDir(globalWorkspaceRoot())
	analysisPath, err := createEmptySessionFile(globalDir, "analysis")
	if err != nil {
		t.Fatal(err)
	}
	analysisCtrl := &crashAnalysisNamedCtrlStub{sessionPath: analysisPath, sessionDir: globalDir}
	tabIDCh := publishControllerAndStealActivation(t, app, analysisCtrl, "tab-user")
	origWait := crashAnalysisControllerWaitTimeout
	crashAnalysisControllerWaitTimeout = 10 * time.Second
	t.Cleanup(func() { crashAnalysisControllerWaitTimeout = origWait })

	_, startErr := app.StartCrashAnalysis("crash", detail)
	if submitErr != nil {
		if startErr == nil {
			t.Fatal("StartCrashAnalysis: want the injected submit failure")
		}
		return ""
	}
	if startErr != nil {
		t.Fatalf("StartCrashAnalysis: %v", startErr)
	}
	<-tabIDCh
	return crashAnalyzedPath()
}

// tl2431CaptureSlog redirects the default logger into a buffer for the
// repeat-analysis / fail-open assertions.
func tl2431CaptureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	handler := slog.NewTextHandler(&buf, nil)
	oldDefault := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(oldDefault) })
	return &buf
}

// 破坏即红（标记丢失即红）：a successful one-click analysis must leave the
// eventId in diagnostics/crash-analyzed.json. Lose this write and the whole
// repeat-analysis protection is dead.
func TestCrashAnalysisSuccessRecordsAnalyzedMarker(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	path := tl2431DriveCrashAnalysis(t, tl2431ReplayPayload(t, tl2431EventID, tl2431DedupKey), nil)

	list := loadCrashAnalyzed(path, time.Now())
	at, ok := list.Entries[tl2431EventID]
	if !ok {
		t.Fatalf("analyzed marker missing eventId %s; entries = %v", tl2431EventID, list.Entries)
	}
	if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
		t.Fatalf("marker timestamp %q unparseable: %v", at, err)
	}
}

// The failure direction: every pre-submit failure (clone, gh, session open,
// submit) returns before the marker write — a failed analysis must not read
// as consumed evidence.
func TestCrashAnalysisFailureWritesNoMarker(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	path := tl2431DriveCrashAnalysis(t, tl2431ReplayPayload(t, tl2431EventID, tl2431DedupKey), errors.New("submit refused"))

	list := loadCrashAnalyzed(path, time.Now())
	if len(list.Entries) != 0 {
		t.Fatalf("failed analysis must not write markers, got entries = %v", list.Entries)
	}
}

// 破坏即红（重复分析防护断言）：a second analysis of the same eventId logs the
// repeat-analysis notice carrying the eventId and the prior timestamp, and the
// marker's timestamp is refreshed (rerun = same key, newer time).
func TestCrashAnalysisRepeatNoticeAndMarkerRefresh(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	// Plant a marker from an earlier run, an hour old — deterministic, unlike
	// two back-to-back time.Now calls on a coarse clock.
	path := crashAnalyzedPath()
	priorAt := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	if err := saveCrashAnalyzed(path, crashAnalyzedList{Version: crashAnalyzedVersion,
		Entries: map[string]string{tl2431EventID: priorAt}}); err != nil {
		t.Fatal(err)
	}

	buf := tl2431CaptureSlog(t)
	tl2431DriveCrashAnalysis(t, tl2431ReplayPayload(t, tl2431EventID, tl2431DedupKey), nil)

	out := buf.String()
	for _, want := range []string{"crash-analysis: repeat analysis", "eventId=" + tl2431EventID, "priorAt=" + priorAt} {
		if !strings.Contains(out, want) {
			t.Fatalf("repeat run log missing %q:\n%s", want, out)
		}
	}

	refreshed := loadCrashAnalyzed(path, time.Now()).Entries[tl2431EventID]
	at, err := time.Parse(time.RFC3339Nano, refreshed)
	if err != nil {
		t.Fatalf("refreshed marker %q unparseable: %v", refreshed, err)
	}
	oldAt, _ := time.Parse(time.RFC3339Nano, priorAt)
	if !at.After(oldAt) {
		t.Fatalf("rerun must refresh the marker timestamp: %v not after %v", at, oldAt)
	}
}

// The entry must stay usable when the list is garbage: fail-open to
// "unanalyzed" + a greppable Warn, and the next successful analysis overwrites
// the corrupt file with a valid marker (the corrupt list never blocks a run).
func TestCrashAnalysisCorruptListFailsOpenAndRecovers(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	path := crashAnalyzedPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	buf := tl2431CaptureSlog(t)

	list := loadCrashAnalyzed(path, time.Now())
	if len(list.Entries) != 0 {
		t.Fatalf("corrupt list must fail open to empty, got %v", list.Entries)
	}
	if !strings.Contains(buf.String(), "analyzed list unreadable") {
		t.Fatalf("corrupt list must warn, log:\n%s", buf.String())
	}

	// The analysis entry itself is unblocked: the flow succeeds and the
	// corrupt file is replaced by a valid marker for this run.
	tl2431DriveCrashAnalysis(t, tl2431ReplayPayload(t, tl2431EventID, tl2431DedupKey), nil)
	recovered := loadCrashAnalyzed(path, time.Now())
	if _, ok := recovered.Entries[tl2431EventID]; !ok {
		t.Fatalf("post-corruption analysis must write a fresh marker, entries = %v", recovered.Entries)
	}
}

// Retention alignment: entries past pendingCrashRetention (14 days) and
// unparseable timestamps drop on load; a missing file reads as empty silently
// (the normal first-boot shape).
func TestCrashAnalysisAnalyzedListAgeOut(t *testing.T) {
	isolateDesktopUserDirs(t)
	path := crashAnalyzedPath()
	now := time.Now()

	fresh := now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	stale := now.Add(-pendingCrashRetention - time.Hour).UTC().Format(time.RFC3339Nano)
	body, err := json.Marshal(crashAnalyzedList{Version: crashAnalyzedVersion, Entries: map[string]string{
		"fresh":  fresh,
		"stale":  stale,
		"broken": "not-a-time",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	list := loadCrashAnalyzed(path, now)
	if len(list.Entries) != 1 || list.Entries["fresh"] != fresh {
		t.Fatalf("age-out kept %v, want only the fresh entry", list.Entries)
	}

	// Absent file: silent empty, no warn noise on every first boot.
	_ = os.Remove(path)
	buf := tl2431CaptureSlog(t)
	if got := loadCrashAnalyzed(path, now); len(got.Entries) != 0 {
		t.Fatalf("absent list must read empty, got %v", got.Entries)
	}
	if strings.Contains(buf.String(), "analyzed list unreadable") {
		t.Fatalf("absent list is the normal first-boot shape and must not warn:\n%s", buf.String())
	}
}

// Cap policy: overflow evicts the OLDEST entries (upload-ledger direction).
func TestCrashAnalysisAnalyzedListCapEvictsOldest(t *testing.T) {
	isolateDesktopUserDirs(t)
	path := crashAnalyzedPath()
	now := time.Now()

	entries := make(map[string]string, maxCrashAnalyzed+2)
	for i := 0; i < maxCrashAnalyzed+2; i++ {
		entries[fmt.Sprintf("key%03d", i)] = now.Add(-time.Duration(maxCrashAnalyzed+2-i) * time.Minute).UTC().Format(time.RFC3339Nano)
	}
	if err := saveCrashAnalyzed(path, crashAnalyzedList{Version: crashAnalyzedVersion, Entries: entries}); err != nil {
		t.Fatal(err)
	}
	list := loadCrashAnalyzed(path, now)
	if len(list.Entries) != maxCrashAnalyzed {
		t.Fatalf("cap kept %d entries, want %d", len(list.Entries), maxCrashAnalyzed)
	}
	// key000/key001 are the oldest two — they must be the evictions.
	if _, ok := list.Entries["key000"]; ok {
		t.Fatal("oldest entry key000 survived the cap eviction")
	}
	if _, ok := list.Entries["key001"]; ok {
		t.Fatal("second-oldest entry key001 survived the cap eviction")
	}
	if _, ok := list.Entries[fmt.Sprintf("key%03d", maxCrashAnalyzed+1)]; !ok {
		t.Fatal("newest entry was evicted instead of the oldest")
	}
}

// 清空联动: wiping the queue via the banner's 「清空」 must take the analyzed
// list with it in the same batch — dangling markers whose evidence is gone
// are exactly the stale state this task refuses to keep.
func TestCrashAnalysisClearQueueAlsoClearsList(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	if err := saveCrashAnalyzed(crashAnalyzedPath(), crashAnalyzedList{Version: crashAnalyzedVersion,
		Entries: map[string]string{tl2431EventID: time.Now().UTC().Format(time.RFC3339Nano)}}); err != nil {
		t.Fatal(err)
	}
	writePendingCrash("tl2431-clear", "boom", []byte("stack"))

	app := NewApp()
	if cleared := app.ClearPendingCrashReports(); cleared != 1 {
		t.Fatalf("ClearPendingCrashReports cleared %d reports, want 1", cleared)
	}
	if _, err := os.Stat(crashAnalyzedPath()); !os.IsNotExist(err) {
		t.Fatalf("analyzed list must be wiped with the queue, stat err = %v", err)
	}
}

// The startup read model carries the live analyzed keys so the banner can
// paint the「已分析」face — and the queue file itself must survive (the
// marker is a consumption record, never a deletion).
func TestCrashAnalysisSnapshotCarriesAnalyzedKeysAndKeepsQueue(t *testing.T) {
	isolateDesktopUserDirs(t)
	removeAllPendingCrashes()
	t.Cleanup(removeAllPendingCrashes)

	// Plant the queued report carrying the original identity (the replay
	// payload's source of truth on disk).
	report := baseCrashReport("crash")
	report.SchemaVersion = 2
	report.Source = "go"
	report.Label = "tl2431"
	report.Message = "[go panic] boom"
	report.EventID = tl2431EventID
	report.DedupKey = tl2431DedupKey
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	queuePath := filepath.Join(pendingCrashDir(), "tl2431-queued.json")
	if err := os.MkdirAll(pendingCrashDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(queuePath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveCrashAnalyzed(crashAnalyzedPath(), crashAnalyzedList{Version: crashAnalyzedVersion,
		Entries: map[string]string{tl2431EventID: time.Now().UTC().Format(time.RFC3339Nano)}}); err != nil {
		t.Fatal(err)
	}

	app := NewApp()
	app.snapshotPendingCrashForAnalysis()
	snap := app.PendingCrashSnapshot()
	if snap.Count != 1 || len(snap.Reports) != 1 {
		t.Fatalf("snapshot count=%d reports=%d, want 1/1", snap.Count, len(snap.Reports))
	}
	found := false
	for _, key := range snap.AnalyzedKeys {
		if key == tl2431EventID {
			found = true
		}
	}
	if !found {
		t.Fatalf("snapshot analyzedKeys = %v, want it to carry the queued report's eventId", snap.AnalyzedKeys)
	}
	if _, err := os.Stat(queuePath); err != nil {
		t.Fatalf("snapshot must not consume the queue file (不删现场), stat err = %v", err)
	}
}

// Key identity: eventId wins, dedupKey is the fallback, an identity-less
// report (never produced post-ensureCrashIdentity, but a producer bug must
// not panic the entry) yields "" and skips both marker and notice.
func TestCrashAnalysisKeyPrefersEventID(t *testing.T) {
	if got := crashAnalyzedKey(crashReport{EventID: "evt", DedupKey: "ded"}); got != "evt" {
		t.Fatalf("key = %q, want the eventId", got)
	}
	if got := crashAnalyzedKey(crashReport{DedupKey: "ded"}); got != "ded" {
		t.Fatalf("key = %q, want the dedupKey fallback", got)
	}
	if got := crashAnalyzedKey(crashReport{EventID: "  "}); got != "" {
		t.Fatalf("key = %q, want empty for a blank identity", got)
	}
}
