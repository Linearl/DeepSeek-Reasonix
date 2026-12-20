package agent

// tl2171 R1 回归面：nil hasher 读路径 × 已发布 cursor——包165（1.38.3-20261220-1031）
// 装机启动必崩的复现钉（crash-fatal/69940.log）。*sessionTranscriptHasher 全部方法
// 容忍 nil 接收者，只读调用方按契约传 nil；触碰它只能走方法、禁直访字段。

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/store"
)

// tl2171R1SessionWithPublishedCursor drives a session into the exact on-disk
// state the crash needs — checkpoint base + a valid cursor sidecar — then
// drops the in-memory replay cache (the restart shape). reference is a
// hasher-backed load taken while the cursor is on disk.
func tl2171R1SessionWithPublishedCursor(t *testing.T) (sessionPath, logPath string, reference sessionLoadResult) {
	t.Helper()
	dir := t.TempDir()
	sessionPath = tl2169WriteSchema1Log(t, dir, 50, 10, 256)
	logPath = store.SessionEventLog(sessionPath)

	first, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load #1: %v", err)
	}
	tl2171WriteCheckpoint(t, sessionPath, first.msgs)

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	reference, err = tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load #2 (publishes cursor): %v", err)
	}
	cursorPath := store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))
	if _, statErr := os.Stat(cursorPath); statErr != nil {
		t.Fatalf("fixture precondition: cursor must be on disk (stat err=%v)", statErr)
	}

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	return sessionPath, logPath, reference
}

// TestTL2171R1NilHasherCursorResumeServesWithoutPanic is the break-red twin
// of the fix: restore the direct hasher.err field access and this panics with
// a nil pointer dereference at the 69940.log stack top. A nil-hasher read
// must still be served by the disk cursor, byte-identical to a hasher-backed
// load.
func TestTL2171R1NilHasherCursorResumeServesWithoutPanic(t *testing.T) {
	_, logPath, reference := tl2171R1SessionWithPublishedCursor(t)

	before := tl2171StatsNow()
	res, err := replaySessionEventLogForRead(context.Background(), logPath, defaultSessionReplayLimits, nil)
	if err != nil {
		t.Fatalf("nil-hasher read: %v", err)
	}
	if got := tl2171StatsNow().sub(before); got.cursorHits != 1 {
		t.Fatalf("nil-hasher read must still be served by the disk cursor: hits delta=%d", got.cursorHits)
	}
	gotJSON, err := json.Marshal(res.msgs)
	if err != nil {
		t.Fatalf("marshal got msgs: %v", err)
	}
	wantJSON, err := json.Marshal(reference.msgs)
	if err != nil {
		t.Fatalf("marshal want msgs: %v", err)
	}
	if !bytesEqual(gotJSON, wantJSON) {
		t.Fatalf("nil-hasher cursor resume diverges (got %d msgs/%d bytes, want %d msgs/%d bytes)",
			len(res.msgs), len(gotJSON), len(reference.msgs), len(wantJSON))
	}
}

// TestTL2171R1UserMessageReadDoesNotPanicAfterCursorPublished walks the
// production stack from the crash report end to end (AppliedSteerReceiptTexts
// → LoadSessionUserMessages → nil-hasher read), cold and warm. The warm read
// lands on the in-memory entry the nil-hasher path seeded (empty hasher
// state); a hasher-backed load on top of it must rebuild the transcript
// digest rather than come up empty — the CAS red line on the path the fix
// opens.
func TestTL2171R1UserMessageReadDoesNotPanicAfterCursorPublished(t *testing.T) {
	sessionPath, logPath, reference := tl2171R1SessionWithPublishedCursor(t)

	// 冷读（cursor 在、内存缓存空）= 崩溃现场形态。
	_ = AppliedSteerReceiptTexts(sessionPath)
	cold, err := LoadSessionUserMessages(sessionPath)
	if err != nil {
		t.Fatalf("cold nil-hasher read: %v", err)
	}
	if len(cold) == 0 {
		t.Fatalf("fixture must yield user messages")
	}
	// 再读两次：内存条目现为 nil-hasher 播种（hasherState 为空）。
	_ = AppliedSteerReceiptTexts(sessionPath)
	warm, err := LoadSessionUserMessages(sessionPath)
	if err != nil {
		t.Fatalf("warm nil-hasher read: %v", err)
	}
	if len(warm) != len(cold) {
		t.Fatalf("warm read lost messages: got %d want %d", len(warm), len(cold))
	}

	// 带真 hasher 的读叠在 nil-hasher 播种的条目上：摘要必须等于全量重放。
	hasher := newSessionTranscriptHasher()
	got, err := tl2169DecodeTranscript(t, sessionPath, hasher)
	if err != nil {
		t.Fatalf("hasher-backed read after nil-hasher seed: %v", err)
	}
	gotDigest, gotOK := hasher.sum()
	if !gotOK {
		t.Fatalf("hasher-backed read must leave a usable transcript digest")
	}
	fullHasher := newSessionTranscriptHasher()
	if _, err := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, fullHasher); err != nil {
		t.Fatalf("full replay for digest reference: %v", err)
	}
	fullDigest, fullOK := fullHasher.sum()
	if !fullOK || gotDigest != fullDigest {
		t.Fatalf("transcript digest diverges from a full replay after a nil-hasher seed (CAS red line)")
	}
	if len(got.msgs) != len(reference.msgs) {
		t.Fatalf("hasher-backed read diverges: got %d msgs want %d", len(got.msgs), len(reference.msgs))
	}
}

// TestTL2171R1SessionExportDoesNotPanicAfterCursorPublished covers the second
// nil-hasher production entry (session_export_v1.go ExportSessionSchemaOne →
// loadSessionTranscript(..., nil)): the crash report only surfaced the first
// one, and both funnel into the same choke point.
func TestTL2171R1SessionExportDoesNotPanicAfterCursorPublished(t *testing.T) {
	sessionPath, _, reference := tl2171R1SessionWithPublishedCursor(t)

	dst := filepath.Join(t.TempDir(), "export.jsonl")
	if err := ExportSessionSchemaOne(sessionPath, dst); err != nil {
		t.Fatalf("export with a published cursor: %v", err)
	}
	exported, err := tl2169DecodeTranscript(t, dst, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("read back export: %v", err)
	}
	// 夹具无 canonical 摘要可剥：导出必须与源转录逐字节一致。
	tl2171RequireSameMsgsAndDigest(t, exported, reference, "export after cursor")
}

// TestTL2171R1HasherFailedIsNilSafe pins the accessor the fix relies on: a nil
// hasher is a legitimate production shape and must report "not failed".
func TestTL2171R1HasherFailedIsNilSafe(t *testing.T) {
	var nilHasher *sessionTranscriptHasher
	if nilHasher.failed() {
		t.Fatalf("nil hasher must not report failure")
	}
	fresh := newSessionTranscriptHasher()
	if fresh.failed() {
		t.Fatalf("fresh hasher must not report failure")
	}
	fresh.err = errors.New("boom")
	if !fresh.failed() {
		t.Fatalf("hasher with err must report failure")
	}
}
