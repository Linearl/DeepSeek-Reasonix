package iostate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// withTempSink injects a temp-dir sink and resets every package var afterwards
// (the counters are process-wide; the iostate tests are the only ones in the
// package but still restore, per the manifest/anchor hygiene this fork keeps).
func withTempSink(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "diagnostics", "io-slow-state.json")
	SetStatePath(path)
	t.Cleanup(func() {
		SetStatePath("")
		canonicalTimeouts.Store(0)
		lockWaits.Store(0)
		lockWaitMaxMs.Store(0)
		gitRootTimeouts.Store(0)
		lastPersistAtMs.Store(0)
		lastEventAt.Store("")
	})
	return path
}

func readDiskState(t *testing.T, path string) diskState {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read sink: %v", err)
	}
	var st diskState
	if json.Unmarshal(body, &st) != nil {
		t.Fatalf("unmarshal sink: %v", err)
	}
	return st
}

// 验收 S2 主用例：事件计数 → 落盘 → 下一进程 ConsumePreviousRun 读出并重置。
// 每个事件前重置节流窗口：本用例验证的是「落盘→消费」语义，不是限流（限流
// 有专门用例）；窗口不重置的话只有首个事件落盘，读数天然滞后。
func TestNoteEventsPersistAndConsumeResets(t *testing.T) {
	path := withTempSink(t)

	lastPersistAtMs.Store(0)
	NoteCanonicalTimeout()
	lastPersistAtMs.Store(0)
	NoteCanonicalTimeout()
	lastPersistAtMs.Store(0)
	NoteLockWait(1500 * time.Millisecond)
	lastPersistAtMs.Store(0)
	NoteLockWait(800 * time.Millisecond)
	lastPersistAtMs.Store(0)
	NoteGitRootTimeout() // tl1986：第三计数器走同一条「计数→落盘→消费」链路
	lastPersistAtMs.Store(0)
	NoteGitRootTimeout()

	snap := CurrentSnapshot()
	if snap.CanonicalTimeouts != 2 || snap.LockWaits != 2 || snap.LockWaitMaxMs != 1500 || snap.GitRootTimeouts != 2 {
		t.Fatalf("in-memory snapshot wrong: %+v", snap)
	}

	st := readDiskState(t, path)
	if st.CanonicalTimeouts != 2 || st.LockWaits != 2 || st.LockWaitMaxMs != 1500 || st.GitRootTimeouts != 2 {
		t.Fatalf("disk state wrong: %+v", st)
	}
	if st.SchemaVersion != schemaVersion {
		t.Fatalf("schema version = %d, want %d", st.SchemaVersion, schemaVersion)
	}
	if st.LastEventAt == "" {
		t.Fatalf("lastEventAt must be stamped")
	}

	got := ConsumePreviousRun()
	if got.CanonicalTimeouts != 2 || got.LockWaits != 2 || got.LockWaitMaxMs != 1500 || got.GitRootTimeouts != 2 {
		t.Fatalf("consume returned wrong: %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("consume must remove the sink file, err=%v", err)
	}
	if again := ConsumePreviousRun(); again != (Snapshot{}) {
		t.Fatalf("second consume must be zero, got %+v", again)
	}
}

// 对偶（破坏即红）：持久化节流必须放行首个事件——如果限流把首个事件也吞掉，
// crash 后的留痕文件永远建立不起来，steer② 落空。
func TestFirstEventPersistsImmediately(t *testing.T) {
	path := withTempSink(t)
	lastPersistAtMs.Store(0) // fresh window: first event must write
	NoteCanonicalTimeout()
	if st := readDiskState(t, path); st.CanonicalTimeouts != 1 {
		t.Fatalf("first event must persist immediately, disk=%+v", st)
	}
}

// 对偶（破坏即红，tl1986）：git-root 超时事件同契约——限流不得吞首事件。
// 任务书原文「超时事件必须立写（限流不吞首事件，同 tl1977 既有契约）」；
// 若第三计数器被接进限流以外的路径或被限流吞掉首写，本钉转红。
func TestGitRootTimeoutFirstEventPersistsImmediately(t *testing.T) {
	path := withTempSink(t)
	lastPersistAtMs.Store(0) // fresh window: first event must write
	NoteGitRootTimeout()
	if st := readDiskState(t, path); st.GitRootTimeouts != 1 {
		t.Fatalf("first git-root timeout must persist immediately, disk=%+v", st)
	}
}

// 限流语义：窗口内的新事件只进内存不写盘，窗口过后才落盘——风暴不得变成写风暴。
func TestThrottleSkipsWritesInsideWindow(t *testing.T) {
	path := withTempSink(t)
	lastPersistAtMs.Store(time.Now().UnixMilli()) // inside a fresh window
	NoteCanonicalTimeout()
	NoteLockWait(300 * time.Millisecond)
	NoteGitRootTimeout()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("events inside the throttle window must not write, err=%v", err)
	}
	// memory counters stay exact (the file may lag, the aggregates may not)
	if snap := CurrentSnapshot(); snap.CanonicalTimeouts != 1 || snap.LockWaits != 1 || snap.LockWaitMaxMs != 300 || snap.GitRootTimeouts != 1 {
		t.Fatalf("throttle must not lose in-memory counts: %+v", snap)
	}
	lastPersistAtMs.Store(0)
	NoteLockWait(100 * time.Millisecond)
	if st := readDiskState(t, path); st.LockWaits != 2 || st.LockWaitMaxMs != 300 || st.GitRootTimeouts != 1 {
		t.Fatalf("post-window persist must flush accumulated counts, disk=%+v", st)
	}
}

// 无 sink（未注入路径）= 纯内存：Note 不落盘、Consume 返回零值。
func TestNoSinkIsMemoryOnly(t *testing.T) {
	SetStatePath("")
	t.Cleanup(func() {
		canonicalTimeouts.Store(0)
		lockWaits.Store(0)
		lockWaitMaxMs.Store(0)
		gitRootTimeouts.Store(0)
	})
	NoteCanonicalTimeout()
	NoteGitRootTimeout()
	if snap := CurrentSnapshot(); snap.CanonicalTimeouts != 1 || snap.GitRootTimeouts != 1 {
		t.Fatalf("counters must work memory-only: %+v", snap)
	}
	if got := ConsumePreviousRun(); got != (Snapshot{}) {
		t.Fatalf("consume without sink must be zero, got %+v", got)
	}
}

// 未知 schema 或坏 JSON：消费返回零值且**不删除**文件（新写手的证据不被旧读手吃掉）。
func TestConsumePreservesUnknownSchema(t *testing.T) {
	path := withTempSink(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schemaVersion":99,"canonicalTimeouts":7}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ConsumePreviousRun(); got != (Snapshot{}) {
		t.Fatalf("unknown schema must read zero, got %+v", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("unknown-schema file must be preserved for a newer reader: %v", err)
	}
	// 坏 JSON 同语义
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ConsumePreviousRun(); got != (Snapshot{}) {
		t.Fatalf("corrupt file must read zero, got %+v", got)
	}
}
