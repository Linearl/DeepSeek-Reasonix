package agent

// tl2176 CodeQL go/path-injection×7 校验拒绝对偶测试。
//
// 六处 barrier（replaySessionEventLogForRead / replayFullAndMaybeSeed /
// sessionReplayPrefixCachePut / cachedSessionReplayResult /
// replaySessionEventLogTailWithContext / readSessionEventLogBytesAt）的破坏
// 即红对偶：同一物理日志用「含 .. 的穿越拼法」访问时必须走校验拒绝分支——
//
//   - 读侧缓存面：结果与全量重放逐字节等价（回退=既有 miss 路径），且零
//     播种/零续放（缓存正确性零变化：真实绝对路径行为不变，穿越拼法不进
//     缓存）；
//   - 前缀缓存面：Put 拒绝（refusals+1、puts+0）、cachedSessionReplayResult
//     普通 miss（ok=false）且不丢合法条目；
//   - tail replay / 头指纹读：与不可读日志同形的硬错误，调用方（前缀缓存）
//     本就把错误折进全量重放 miss。
//
// barrier 形态 = 仓内既有 recipe（tl1999 #342 / tl2021 #348-351 / tl2052
// #353-354：对流入 sink 的变量本身做 strings.Contains ".." if-guard）。拆掉
// 任一 guard，本文件对应测试即红（穿越拼法会被 os.Stat/os.Open 接受并播种/
// 服务缓存）。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/store"
)

// tl2176TraversalLogPath returns the session's event log spelled with a
// literal ".." segment that resolves to the SAME physical file — the
// traversal-shaped input the barriers must refuse even though os-level
// resolution would happily open it.
func tl2176TraversalLogPath(t *testing.T, sessionPath string) string {
	t.Helper()
	dir := filepath.Dir(sessionPath)
	// filepath.Join/filepath.Clean would RESOLVE the ".." segment away, so
	// assemble the spelling by raw concatenation: it must keep the literal
	// DotDot segment while still naming the same physical file.
	sep := string(filepath.Separator)
	traversalSession := strings.Join([]string{dir, "..", filepath.Base(dir), filepath.Base(sessionPath)}, sep)
	logPath := store.SessionEventLog(traversalSession)
	if !strings.Contains(logPath, "..") {
		t.Fatalf("fixture bug: traversal spelling lost the DotDot segment: %q", logPath)
	}
	return logPath
}

// tl2176SeedFixture writes one schema-1 log (3 seed + 2 appended messages)
// and returns the canonical session path plus the oracle full replay over its
// canonical log path.
func tl2176SeedFixture(t *testing.T) (string, sessionEventReplay) {
	t.Helper()
	sessionPath := tl2169WriteSchema1Log(t, t.TempDir(), 3, 2, 128)
	logPath := store.SessionEventLog(sessionPath)
	replay, err := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("oracle full replay: %v", err)
	}
	if len(replay.msgs) != 5 || replay.damaged {
		t.Fatalf("oracle replay unexpected shape: msgs=%d damaged=%v", len(replay.msgs), replay.damaged)
	}
	return sessionPath, replay
}

// tl2176RequireSameReplayMsgs pins byte equivalence of two replays' messages.
func tl2176RequireSameReplayMsgs(t *testing.T, got, want sessionEventReplay, label string) {
	t.Helper()
	gotJSON, err := json.Marshal(got.msgs)
	if err != nil {
		t.Fatalf("%s: marshal got msgs: %v", label, err)
	}
	wantJSON, err := json.Marshal(want.msgs)
	if err != nil {
		t.Fatalf("%s: marshal want msgs: %v", label, err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("%s: transcript bytes diverge from the full replay", label)
	}
}

// TestTL2176ReplayReadBarrierTraversalLogPathFallsBackToFullReplay pins the
// replay-cache read entry (session_replay_cache.go barriers at the old
// os.Stat :214/:261): a traversal-shaped log path is served by the ordinary
// full replay (byte-identical) and never seeds or resumes from the cache.
func TestTL2176ReplayReadBarrierTraversalLogPathFallsBackToFullReplay(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	sessionPath, oracle := tl2176SeedFixture(t)
	traversalLog := tl2176TraversalLogPath(t, sessionPath)

	hitsFullBefore, hitsResumedBefore, seedsBefore, _, _, _, _, _ := SessionReplayCacheStats()
	got, err := replaySessionEventLogForRead(context.Background(), traversalLog, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("traversal-shaped log path must fall back to the full replay, got error: %v", err)
	}
	tl2176RequireSameReplayMsgs(t, got, oracle, "traversal-shaped read")

	hitsFullAfter, hitsResumedAfter, seedsAfter, _, _, _, _, _ := SessionReplayCacheStats()
	if seedsAfter != seedsBefore {
		t.Fatalf("barrier must not seed the cache: seeds %d -> %d", seedsBefore, seedsAfter)
	}
	if hitsResumedAfter != hitsResumedBefore {
		t.Fatalf("barrier must not resume from the cache: resumed %d -> %d", hitsResumedBefore, hitsResumedAfter)
	}
	if hitsFullAfter != hitsFullBefore {
		t.Fatalf("barrier must not serve a cache hit: hits %d -> %d", hitsFullBefore, hitsFullAfter)
	}
}

// TestTL2176ReplayFullAndMaybeSeedSkipsTraversalPath pins the seeding-tail
// barrier (old os.Stat :303): the plain full replay comes back untouched and
// nothing enters the cache under a traversal-shaped path.
func TestTL2176ReplayFullAndMaybeSeedSkipsTraversalPath(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	sessionPath, oracle := tl2176SeedFixture(t)
	traversalLog := tl2176TraversalLogPath(t, sessionPath)

	_, seedsBefore, _, _, _, _, _, _ := SessionReplayCacheStats()
	got, err := replayFullAndMaybeSeed(context.Background(), "tl2176-key", traversalLog, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("traversal-shaped full replay must still replay fully, got error: %v", err)
	}
	tl2176RequireSameReplayMsgs(t, got, oracle, "traversal-shaped full+seed")

	_, seedsAfter, _, _, _, _, _, _ := SessionReplayCacheStats()
	if seedsAfter != seedsBefore {
		t.Fatalf("traversal-shaped path must not seed the cache: seeds %d -> %d", seedsBefore, seedsAfter)
	}
}

// TestTL2176PrefixCachePutRefusesTraversalPath pins the Put barrier (old
// os.Stat :126): refusal counter moves, nothing is stored under the key the
// traversal spelling canonicalizes to.
func TestTL2176PrefixCachePutRefusesTraversalPath(t *testing.T) {
	t.Setenv("REASONIX_REPLAY_PREFIX_CACHE", "1")
	sessionPath, base := tl2176SeedFixture(t)
	canonicalLog := store.SessionEventLog(sessionPath)
	traversalLog := tl2176TraversalLogPath(t, sessionPath)

	_, _, _, putsBefore, _, refusalsBefore := SessionReplayPrefixCacheStats()
	sessionReplayPrefixCachePut(traversalLog, base, newSessionTranscriptHasher())
	_, _, _, putsAfter, _, refusalsAfter := SessionReplayPrefixCacheStats()
	if putsAfter != putsBefore {
		t.Fatalf("traversal-shaped Put must not store: puts %d -> %d", putsBefore, putsAfter)
	}
	if refusalsAfter != refusalsBefore+1 {
		t.Fatalf("traversal-shaped Put must classify as a refusal: refusals %d -> %d", refusalsBefore, refusalsAfter)
	}
	if sessionReplayPrefixCacheGet(canonicalLog) != nil {
		t.Fatal("refusal must leave the canonical key unseeded")
	}
}

// TestTL2176CachedSessionReplayResultMissesTraversalPathButKeepsEntry pins
// the lookup barrier (old os.Stat :228): the traversal spelling is an honest
// miss (caller falls back to the full replay) and must NOT drop the
// legitimately cached canonical entry.
func TestTL2176CachedSessionReplayResultMissesTraversalPathButKeepsEntry(t *testing.T) {
	t.Setenv("REASONIX_REPLAY_PREFIX_CACHE", "1")
	sessionPath, base := tl2176SeedFixture(t)
	canonicalLog := store.SessionEventLog(sessionPath)
	traversalLog := tl2176TraversalLogPath(t, sessionPath)

	sessionReplayPrefixCachePut(canonicalLog, base, newSessionTranscriptHasher())
	if sessionReplayPrefixCacheGet(canonicalLog) == nil {
		t.Fatal("fixture bug: canonical entry not seeded")
	}
	if _, ok := cachedSessionReplayResult(context.Background(), sessionPath, traversalLog, newSessionTranscriptHasher()); ok {
		t.Fatal("traversal-shaped logPath must miss (ok=false), not serve the cache")
	}
	if sessionReplayPrefixCacheGet(canonicalLog) == nil {
		t.Fatal("the miss barrier must not drop the legitimate canonical entry")
	}
}

// TestTL2176TailReplayRejectsTraversalPath pins the tail-replay barrier (old
// os.Open :865): a traversal-shaped path returns the hard error shape any
// unreadable log produces; the prefix-cache caller folds it into the full
// replay miss.
func TestTL2176TailReplayRejectsTraversalPath(t *testing.T) {
	sessionPath, _ := tl2176SeedFixture(t)
	traversalLog := tl2176TraversalLogPath(t, sessionPath)

	res, err := replaySessionEventLogTailWithContext(context.Background(), traversalLog, 1, sessionEventReplay{}, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if err == nil {
		t.Fatal("traversal-shaped tail replay must be refused with an error")
	}
	if res.lastGoodEnd != 0 || len(res.msgs) != 0 {
		t.Fatalf("refused tail replay must return an empty replay, got %+v", res)
	}
}

// TestTL2176ReadSessionEventLogBytesAtRejectsTraversalPath pins the head-probe
// read barrier (old os.Open :950): zero bytes read plus an error — both
// callers (Put, head probe) already treat that as their honest refusal/miss.
func TestTL2176ReadSessionEventLogBytesAtRejectsTraversalPath(t *testing.T) {
	sessionPath, _ := tl2176SeedFixture(t)
	traversalLog := tl2176TraversalLogPath(t, sessionPath)

	n, err := readSessionEventLogBytesAt(traversalLog, make([]byte, 16))
	if err == nil {
		t.Fatal("traversal-shaped probe read must be refused with an error")
	}
	if n != 0 {
		t.Fatalf("refused probe read must return zero bytes, got %d", n)
	}
}
