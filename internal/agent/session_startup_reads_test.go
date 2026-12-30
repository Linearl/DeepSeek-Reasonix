package agent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/store"
)

func TestTL2598DecoderBytesAndCallerIsolation(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	path := tl2169WriteSchema1Log(t, t.TempDir(), 50, 10, 256)
	logPath := store.SessionEventLog(path)
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	first, err := tl2169DecodeTranscript(t, path, newSessionTranscriptHasher())
	if err != nil {
		t.Fatal(err)
	}
	tl2171WriteCheckpoint(t, path, first.msgs)
	invalidateSessionReplayCache(path)
	invalidateSessionReplayCache(logPath)
	trace := tl2200Capture(t)
	read := func(caller string) *StartupReads {
		t.Helper()
		b := &StartupReads{callpoint: caller, start: time.Now()}
		res, err := loadSessionTranscript(b.readContext(), path, defaultSessionReplayLimits, newSessionTranscriptHasher())
		if err != nil {
			t.Fatal(err)
		}
		tl2171RequireSameMsgsAndDigest(t, res, first, caller)
		b.Finish()
		return b
	}
	cold := read("history_index_reconcile")
	cursor := tl2171ReadCursor(t, logPath)
	invalidateSessionReplayCache(path)
	invalidateSessionReplayCache(logPath)
	disk := read("session_health")
	memory := read("memory_suggestions")
	if cold.full != info.Size() || cold.files != 1 || cold.logSizes != info.Size() {
		t.Fatalf("full read: %+v", cold)
	}
	if disk.cursorHits != 1 || disk.checkpoint != cursor.CheckpointSize || disk.tail != cursor.LogSize-cursor.NextOffset || disk.full != 0 {
		t.Fatalf("checkpoint or tail bytes lost: %+v", disk)
	}
	if memory.memoryHits != 1 || memory.logSizes != info.Size() || memory.files != 0 || memory.full+memory.tail+memory.checkpoint != 0 {
		t.Fatalf("nominal file size charged to memory hit: %+v", memory)
	}
	var logs string
	for _, line := range trace.snapshot() {
		if !strings.Contains(line, "boot: session") {
			continue
		}
		if strings.Contains(line, "conv-tl2169") || strings.Contains(line, "fixture message") {
			t.Fatalf("private data in boot log: %s", line)
		}
		logs += line
	}
	for _, field := range []string{"callpoint=history_index_reconcile", "callpoint=session_health", "callpoint=memory_suggestions",
		"session_key=", "cache=cursor_disk", "start_boot_ms=", "boot_ms=", "elapsed_ms=", "body_streams=", "body_read_bytes=", "byte_scope=instrumented_body_streams"} {
		if !strings.Contains(logs, field) {
			t.Fatalf("missing %s in boot read records: %s", field, logs)
		}
	}
}

func TestTL2598LoadAndRestoreBatch(t *testing.T) {
	path := tl2169WriteSchema1Log(t, t.TempDir(), 8, 1, 128)
	b := &StartupReads{callpoint: "resume_pinned", start: time.Now()}
	if _, err := b.LoadSession(path); err != nil {
		t.Fatal(err)
	}
	if _, err := b.LoadSessionTail(path); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.LoadSessionDisplayMessages(path); err != nil {
		t.Fatal(err)
	}
	b.InspectSessionHealth(path, HealthInspectOptions{})
	if b.loads != 4 || b.full == 0 || b.replays == 0 {
		t.Fatalf("read-path timing disconnected: %+v", b)
	}
}

func TestTL2598ReadCountersIncludePartialAndRecoveryReads(t *testing.T) {
	b := &StartupReads{callpoint: "history_slice", start: time.Now()}
	path := filepath.Join(t.TempDir(), "example.jsonl")
	body := []byte("{\"role\":\"user\",\"content\":\"private\"}\n")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	idx, err := b.ScanSessionDisplayIndex(path)
	if err != nil || idx.MessageCount != 1 || b.scan != int64(len(body)) {
		t.Fatalf("scan: %v %+v", err, b)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	indexed := b.IndexedReader(f)
	if n, err := indexed.ReadAt(make([]byte, len(body)+1), 0); n != len(body) || err != io.EOF {
		t.Fatalf("partial read changed: %d %v", n, err)
	}
	if _, err := io.ReadAll(io.NewSectionReader(indexed, 0, 2)); err != nil || b.indexed != int64(len(body)+2) || b.files != 2 {
		t.Fatalf("indexed read: %v %+v", err, b)
	}
	if _, ok := replayFromTrailingReplace(b.readContext(), path, defaultSessionReplayLimits); ok || b.rescue != int64(len(body)) {
		t.Fatalf("unsuccessful rescue read omitted: %+v", b)
	}
	// Resume at the final newline. Even without another record the decoder
	// must read the available byte before reporting EOF.
	if _, err := replaySessionEventLogTailWithContext(b.readContext(), path, int64(len(body)-1), sessionEventReplay{}, defaultSessionReplayLimits, nil); err != nil || b.tail != 1 || b.files != 4 {
		t.Fatalf("alternate tail: %v %+v", err, b)
	}
	trace := tl2200Capture(t)
	b.Finish()
	if logs := strings.Join(trace.snapshot(), "\n"); !strings.Contains(logs, fmt.Sprintf("body_read_bytes=%d ", 3*len(body)+3)) || strings.Contains(logs, "private") {
		t.Fatalf("incorrect scoped total: %s", logs)
	}
}

func TestTL2598HealthReplayAttributionAndLogLimit(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	path := tl2169WriteSchema1Log(t, t.TempDir(), 2, 1, 64)
	old := startupRestored.Swap(nil)
	t.Cleanup(func() { startupRestored.Store(old) })
	trace := tl2200Capture(t)
	b := &StartupReads{callpoint: "session_health", start: time.Now()}
	alias := filepath.Dir(path) + string(os.PathSeparator) + "." + string(os.PathSeparator) + filepath.Base(path)
	for i := 1; i <= 41; i++ {
		if i == 2 {
			NoteStartupRestoredSessions(map[string]bool{CanonicalSessionPath(path): true})
		}
		if i == 40 {
			NoteStartupRestoredSessions(nil)
		}
		if i%2 == 0 {
			b.InspectSessionHealth(alias, HealthInspectOptions{})
		} else {
			b.InspectSessionHealth(path, HealthInspectOptions{})
		}
	}
	b.Finish()
	var lines []string
	for _, line := range trace.snapshot() {
		if strings.Contains(line, "boot: session") {
			lines = append(lines, line)
		}
	}
	logs := strings.Join(lines, "\n")
	if len(lines) != 33 || b.replays != 41 || strings.Count(logs, "session_key=") != 40 ||
		!strings.Contains(logs, "open_at_restore=unknown") || strings.Count(logs, "open_at_restore=true") != 38 ||
		!strings.Contains(logs, "replay_40.open_at_restore=false") ||
		!strings.Contains(logs, "replay_40.log_mtime_ns=") || strings.Contains(logs, "conv-tl2169") {
		t.Fatalf("lost attribution or exceeded logging cap: %s", logs)
	}
	_, after, _ := strings.Cut(lines[0], "session_key=")
	key, _, _ := strings.Cut(after, " ")
	if key == "" || strings.Count(logs, "session_key="+key+" ") != 40 {
		t.Fatal("equivalent paths split into different session keys")
	}
}
