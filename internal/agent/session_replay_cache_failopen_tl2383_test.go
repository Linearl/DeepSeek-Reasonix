package agent

// tl2383 验收面：panic 注入（每点位 × nil/真 hasher：降级全量重放 + CAS 复位
// + 响亮日志 + 计数）与状态×实参形态矩阵（S1–S8 × nil/真 = 16 格）；复位
// 证伪力来自 append-only 日志（无 replace rehash 可借道）。tl2171 R1 回归不动。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/fileutil"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2383WriteAppendOnlyLog writes an append-only schema-1 log (NO leading
// replace): a half-accumulated hasher the boundary failed to reset would
// poison the full-replay digest — the CAS assertions' falsifying power.
func tl2383WriteAppendOnlyLog(t testing.TB, dir string, n int) string {
	t.Helper()
	sessionPath := filepath.Join(dir, "conv-tl2383-appendonly.jsonl")
	logPath := store.SessionEventLog(sessionPath)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("create event log: %v", err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	base := time.UnixMilli(1765400000000)
	for i := 0; i < n; i++ {
		m := provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("tl2383 append-only message %d padded content for the cas reset proof", i)}
		one, err := json.Marshal([]provider.Message{m})
		if err != nil {
			t.Fatalf("marshal append: %v", err)
		}
		if err := enc.Encode(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeAppend, Revision: int64(1 + i), MessageIndex: i, Messages: one, CreatedAt: base.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatalf("encode append record: %v", err)
		}
	}
	if err := f.Sync(); err != nil {
		t.Fatalf("sync event log: %v", err)
	}
	return sessionPath
}

// tl2383PublishedCursorAppendOnly drives an append-only session into the S4
// disk state (checkpoint base + valid cursor) and drops the in-memory cache —
// the restart shape, on a log whose full replay carries no replace rehash.
func tl2383PublishedCursorAppendOnly(t *testing.T, dir string) (sessionPath, logPath string, reference sessionLoadResult) {
	t.Helper()
	sessionPath = tl2383WriteAppendOnlyLog(t, dir, 30)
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

// tl2383InstallHook installs the panic seam at one named point (restore on
// cleanup).
func tl2383InstallHook(t *testing.T, point string) {
	t.Helper()
	prev := sessionReplayCachePanicHook
	sessionReplayCachePanicHook = func(p string) {
		if p == point {
			panic("tl2383 injected panic at " + point)
		}
	}
	t.Cleanup(func() { sessionReplayCachePanicHook = prev })
}

// tl2383FullReplayReference is the direct full replay the degraded result must
// match byte for byte (the data truth source, no cache in between).
func tl2383FullReplayReference(t *testing.T, logPath string) sessionEventReplay {
	t.Helper()
	ref, err := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("full-replay reference: %v", err)
	}
	return ref
}

// tl2383RequireDegradedFullReplay asserts the complete fail-open contract on
// one injected-panic read: no error, msgs byte-identical to the direct full
// replay, the caller hasher's accumulation equal to the full-replay digest
// (CAS red line — proves the reset; nil hasher skips it), the panic counter
// +1, and the loud ERROR line carrying boundary point + path + panic value.
func tl2383RequireDegradedFullReplay(t *testing.T, logPath string, hasher *sessionTranscriptHasher, panicsBefore uint64, buf *tl2200LogBuf, boundary string) sessionEventReplay {
	t.Helper()
	ref := tl2383FullReplayReference(t, logPath)
	res, err := replaySessionEventLogForRead(context.Background(), logPath, defaultSessionReplayLimits, hasher)
	if err != nil {
		t.Fatalf("injected panic must degrade, not fail: %v", err)
	}
	gotJSON, err := json.Marshal(res.msgs)
	if err != nil {
		t.Fatalf("marshal got msgs: %v", err)
	}
	wantJSON, err := json.Marshal(ref.msgs)
	if err != nil {
		t.Fatalf("marshal reference msgs: %v", err)
	}
	if !bytesEqual(gotJSON, wantJSON) {
		t.Fatalf("degraded read diverges from the full replay (got %d msgs/%d bytes, want %d msgs/%d bytes)",
			len(res.msgs), len(gotJSON), len(ref.msgs), len(wantJSON))
	}
	if hasher != nil {
		gotDigest, ok := hasher.sum()
		wantDigest, wantErr := digestSessionMessages(ref.msgs)
		if !ok || wantErr != nil || !bytesEqual(gotDigest[:], wantDigest[:]) {
			t.Fatalf("hasher accumulation diverges from the full-replay digest after the panic (CAS red line: the half state must be reset, not resumed)")
		}
	}
	if got := SessionReplayCachePanics(); got != panicsBefore+1 {
		t.Fatalf("panic counter delta = %d, want exactly +1 (before %d)", got-panicsBefore, panicsBefore)
	}
	found := false
	for _, ln := range buf.snapshot() {
		if strings.Contains(ln, "cache: read panic") &&
			strings.Contains(ln, logPath) &&
			strings.Contains(ln, "tl2383 injected panic") &&
			strings.Contains(ln, "point="+boundary) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("no ERROR line for the recovered panic (boundary=%s path=%s) — fail-open must stay loud", boundary, logPath)
	}
	return res
}

// tl2383InjectedShape enumerates the caller hasher shapes every injection test
// runs over (nil = the read-only production contract shape).
var tl2383InjectedShapes = []struct {
	name      string
	nilHasher bool
}{
	{name: "nil_hasher", nilHasher: true},
	{name: "real_hasher", nilHasher: false},
}

// C.1 wrapper_entry: the panic fires before the decision body touches anything.
func TestTL2383PanicAtWrapperEntryDegradesToFullReplay(t *testing.T) {
	for _, shape := range tl2383InjectedShapes {
		t.Run(shape.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := store.SessionEventLog(tl2383WriteAppendOnlyLog(t, dir, 30))
			tl2383InstallHook(t, "wrapper_entry")
			buf := tl2200Capture(t)
			before := SessionReplayCachePanics()
			var hasher *sessionTranscriptHasher
			if !shape.nilHasher {
				hasher = newSessionTranscriptHasher()
			}
			tl2383RequireDegradedFullReplay(t, logPath, hasher, before, buf, "wrapper_read")
		})
	}
}

// C.1 cursor_after_restore: the pkg-165 seam, AFTER the cursor has restored
// digest state into the caller's hasher — the degraded full replay must
// accumulate from a RESET hasher, not on top of the half state.
func TestTL2383PanicInCursorResumeAfterDigestRestoreDegrades(t *testing.T) {
	for _, shape := range tl2383InjectedShapes {
		t.Run(shape.name, func(t *testing.T) {
			_, logPath, _ := tl2383PublishedCursorAppendOnly(t, t.TempDir())
			tl2383InstallHook(t, "cursor_after_restore")
			buf := tl2200Capture(t)
			before := SessionReplayCachePanics()
			var hasher *sessionTranscriptHasher
			if !shape.nilHasher {
				hasher = newSessionTranscriptHasher()
			}
			tl2383RequireDegradedFullReplay(t, logPath, hasher, before, buf, "wrapper_read")
		})
	}
}

// C.1 prefix_after_hasher: the tl2132 R2 door (extend branch — a seeded
// prefix's lastGoodEnd sits one newline short of the file size), same
// contract, same degrade-to-miss + reset.
func TestTL2383PrefixCachePanicDegradesToHonestMiss(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2383WriteAppendOnlyLog(t, dir, 30)
	logPath := store.SessionEventLog(sessionPath)
	ref := tl2383FullReplayReference(t, logPath)

	seedHasher := newSessionTranscriptHasher()
	seedRes, err := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, seedHasher)
	if err != nil {
		t.Fatalf("seed replay: %v", err)
	}
	sessionReplayPrefixCachePut(logPath, seedRes, seedHasher)

	// 本层读门只在 tl2169 关闭时可达（禁用态回退层）。
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	tl2383InstallHook(t, "prefix_after_hasher")
	buf := tl2200Capture(t)
	before := SessionReplayCachePanics()
	hasher := newSessionTranscriptHasher()
	out, ok := cachedSessionReplayResult(context.Background(), sessionPath, logPath, hasher)
	if ok {
		t.Fatalf("prefix-cache panic must degrade to the honest miss (ok=false), got a served result with %d msgs", len(out.msgs))
	}
	if len(out.msgs) != 0 {
		t.Fatalf("miss degradation must return the zero result, got %d msgs", len(out.msgs))
	}
	if got := SessionReplayCachePanics(); got != before+1 {
		t.Fatalf("panic counter delta = %d, want exactly +1", got-before)
	}
	found := false
	for _, ln := range buf.snapshot() {
		if strings.Contains(ln, "cache: read panic") && strings.Contains(ln, logPath) &&
			strings.Contains(ln, "tl2383 injected panic") && strings.Contains(ln, "point=prefix_cache_read") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("no ERROR line for the prefix-cache panic — fail-open must stay loud")
	}
	// 复位后的调用方 hasher 从零累积：直连全量重放后摘要必须 == 参考（CAS；
	// 复位缺失时 extend 已 restoreState 的完整态叠加全量，摘要必错）。
	if _, err := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, hasher); err != nil {
		t.Fatalf("full replay on the reset hasher: %v", err)
	}
	gotDigest, ok := hasher.sum()
	wantDigest, wantErr := digestSessionMessages(ref.msgs)
	if !ok || wantErr != nil || !bytesEqual(gotDigest[:], wantDigest[:]) {
		t.Fatalf("hasher after the miss degradation must accumulate from zero (digest diverges)")
	}
}

// C.1 崩溃注入通道：CrashInjection panic（fileutil.Crash 对回调 panic 的包装）
// 必须穿透 fail-open 边界解包上抛——进程崩溃模拟不是缓存缺陷，durability
// 注入通道与 fail-open 通道分离（机制修复实锤：修复前 sentinel 在读路径内的
// cursor 发布 atomic-write 边界触发后被本边界吞掉，「crash did not fire」）。
func TestTL2383CrashInjectionPanicPropagatesThroughBoundary(t *testing.T) {
	dir := t.TempDir()
	logPath := store.SessionEventLog(tl2383WriteAppendOnlyLog(t, dir, 30))
	prev := sessionReplayCachePanicHook
	sessionReplayCachePanicHook = func(point string) {
		if point == "wrapper_entry" {
			panic(fileutil.CrashInjection{Op: "atomic-write", Path: logPath, Inner: crashSentinel{1}})
		}
	}
	t.Cleanup(func() { sessionReplayCachePanicHook = prev })
	defer func() {
		if r := recover(); r != nil {
			// 边界解包重抛：传播出去的是 sentinel 原值（crashAt 的 sentinel
			// 断言因此保持有效）。
			if _, ok := r.(crashSentinel); !ok {
				t.Fatalf("propagated panic is %T (%v), want the unwrapped crashSentinel", r, r)
			}
			return
		}
		t.Fatalf("CrashInjection panic must propagate through the fail-open boundary (got a normal return = the boundary degraded a simulated crash)")
	}()
	_, _ = replaySessionEventLogForRead(context.Background(), logPath, defaultSessionReplayLimits, nil)
}

// C.1 降级全量重放自身的错误如实上抛（数据真相源不在 fail-open 范围内）。
func TestTL2383DegradedFullReplayErrorSurfaces(t *testing.T) {
	dir := t.TempDir()
	logPath := store.SessionEventLog(tl2383WriteAppendOnlyLog(t, dir, 30))
	tl2383InstallHook(t, "wrapper_entry")
	// 注入 panic 后降级全量重放，但日志文件已被删除：降级路径的诚实错误
	// 必须原样上抛，不得被 fail-open 吞掉。
	if err := os.Remove(logPath); err != nil {
		t.Fatalf("remove log: %v", err)
	}
	_, err := replaySessionEventLogForRead(context.Background(), logPath, defaultSessionReplayLimits, nil)
	if err == nil {
		t.Fatalf("a real error from the degraded full replay must surface (data truth source is not fail-open)")
	}
	if got := SessionReplayCachePanics(); got == 0 {
		t.Fatalf("panic counter must still record the boundary panic")
	}
}

// tl2383MatrixStates enumerates the eight cache/cursor state rows; each setup
// leaves the on-disk/in-memory state EXACTLY at the row's shape and returns
// the log path the matrix read targets.
func tl2383MatrixStates() []struct {
	name  string
	setup func(t *testing.T) string
} {
	return []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{"S1_cold_no_cache_no_cursor", func(t *testing.T) string {
			return store.SessionEventLog(tl2169WriteSchema1Log(t, t.TempDir(), 50, 10, 256))
		}},
		{"S2_inmemory_hit_bytes_stable", func(t *testing.T) string {
			sessionPath := tl2169WriteSchema1Log(t, t.TempDir(), 50, 10, 256)
			logPath := store.SessionEventLog(sessionPath)
			if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
				t.Fatalf("seeding load: %v", err)
			}
			// 失效磁盘 cursor：保证矩阵读只能落在内存纯命中分支。
			if err := os.Remove(store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))); err != nil && !os.IsNotExist(err) {
				t.Fatalf("remove cursor: %v", err)
			}
			return logPath
		}},
		{"S3_inmemory_resume_grown", func(t *testing.T) string {
			sessionPath := tl2169WriteSchema1Log(t, t.TempDir(), 50, 10, 256)
			if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
				t.Fatalf("seeding load: %v", err)
			}
			tl2169AppendTurns(t, sessionPath, 60, 3, 256)
			return store.SessionEventLog(sessionPath)
		}},
		{"S4_inmemory_miss_cursor_valid_pkg165_shape", func(t *testing.T) string {
			_, logPath, _ := tl2171R1SessionWithPublishedCursor(t)
			return logPath
		}},
		{"S5_cursor_stale_log_grew", func(t *testing.T) string {
			sessionPath, logPath, _ := tl2383PublishedCursorAppendOnly(t, t.TempDir())
			tl2169AppendTurns(t, sessionPath, 30, 5, 128)
			return logPath
		}},
		{"S6_cursor_json_corrupt", func(t *testing.T) string {
			_, logPath, _ := tl2383PublishedCursorAppendOnly(t, t.TempDir())
			cursorPath := store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))
			raw, err := os.ReadFile(cursorPath)
			if err != nil {
				t.Fatalf("read cursor: %v", err)
			}
			if err := os.WriteFile(cursorPath, raw[:len(raw)/2], 0o600); err != nil {
				t.Fatalf("write corrupted cursor: %v", err)
			}
			return logPath
		}},
		{"S7_dirty_tail_after_cursor", func(t *testing.T) string {
			_, logPath, _ := tl2383PublishedCursorAppendOnly(t, t.TempDir())
			// 撕尾：半个 JSON 行（TestTL2171CursorFallbackDirtyTail 同款构造）。
			f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				t.Fatalf("open log for torn tail: %v", err)
			}
			if _, err := f.WriteString(`{"schema_version":1,"type":"appe`); err != nil {
				t.Fatalf("write torn tail: %v", err)
			}
			if err := f.Close(); err != nil {
				t.Fatalf("close log: %v", err)
			}
			return logPath
		}},
		{"S8_replay_cache_disabled", func(t *testing.T) string {
			sessionPath := tl2169WriteSchema1Log(t, t.TempDir(), 50, 10, 256)
			logPath := store.SessionEventLog(sessionPath)
			t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
			// 前缀缓存读门在 tl2169 关闭态可达：清掉本路径条目，让 S8 落在
			// 「开关关 → 直连全量重放」的回退形态上。
			sessionReplayPrefixCacheDrop(logPath)
			return logPath
		}},
	}
}

// C.2 状态×实参形态矩阵：S1–S8 × nil/真 hasher 全组合，每格断言不 panic +
// msgs 与直接全量重放逐字节一致（真 hasher 列另加摘要相等）。S4×nil 即装机
// 崩溃的那一格。
func TestTL2383ReadMatrixStateByHasherShape(t *testing.T) {
	for _, st := range tl2383MatrixStates() {
		for _, shape := range tl2383InjectedShapes {
			t.Run(st.name+"/"+shape.name, func(t *testing.T) {
				logPath := st.setup(t)
				// 参考直接全量重放（无缓存介面）；构造完成后文件不再变动，
				// 两读之间字节稳定。
				ref := tl2383FullReplayReference(t, logPath)
				var hasher *sessionTranscriptHasher
				if !shape.nilHasher {
					hasher = newSessionTranscriptHasher()
				}
				res, err := replaySessionEventLogForRead(context.Background(), logPath, defaultSessionReplayLimits, hasher)
				if err != nil {
					t.Fatalf("matrix read must not error: %v", err)
				}
				gotJSON, err := json.Marshal(res.msgs)
				if err != nil {
					t.Fatalf("marshal got msgs: %v", err)
				}
				wantJSON, err := json.Marshal(ref.msgs)
				if err != nil {
					t.Fatalf("marshal reference msgs: %v", err)
				}
				if !bytesEqual(gotJSON, wantJSON) {
					t.Fatalf("%s/%s: msgs diverge from the full replay (got %d msgs, want %d)",
						st.name, shape.name, len(res.msgs), len(ref.msgs))
				}
				if hasher != nil {
					gotDigest, ok := hasher.sum()
					wantDigest, wantErr := digestSessionMessages(ref.msgs)
					if !ok || wantErr != nil || !bytesEqual(gotDigest[:], wantDigest[:]) {
						t.Fatalf("%s/%s: transcript digest diverges from the full replay (CAS red line)",
							st.name, shape.name)
					}
				}
				if st.name == "S7_dirty_tail_after_cursor" && !res.damaged {
					t.Fatalf("S7 must keep the damaged flag visible (损坏可见性不变)")
				}
			})
		}
	}
}
