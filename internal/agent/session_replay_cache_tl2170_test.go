package agent

// tl2170 缩水版②：tl2132 R2 已交付的 hasherState O(1) 摘要恢复接线到
// tl2169 replay cache 层。装机读数（线B 报告缺口A）：命中路径固定成本
// 100~190ms，其中 hasher.addAll 逐条重喂（修前 session_replay_cache.go
// 纯命中分支）是大头——现场 2650 条会话「re-hashing ≈ 解码同价」
// （save_persist_state.go tl2132R2 注释），而 tl2169 缓存条目没有采集态
// 字段，每次命中都逐条重喂。
//
// 本文件钉两面：
//  1. 破坏即红（校准耗时形态断言，同 tl2132r2 自适应校准先例）：直测同规模
//     addAll 与拷贝成本做自校准，命中路径预算卡在两者之间——摘掉 O(1) 恢复
//     （回逐条 addAll 热路径）必红；固定成本回潮无法静默。
//  2. 基准读数口（验收③，tl2200 打点件未滚合期的临时 grep 形态自证）：
//     BenchmarkTL2170HitPath 以现场形态（~2650 条）给改前/改后对照读数。
//
// 等价性对偶（恢复态与全量重放累积逐位一致）见同文件 TestTL2170ReplayCache*
// 系列：命中、续放预喂、续放后再命中三条路都不得让摘要漂移。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2170WriteSingleReplaceLog writes a schema-1 event log holding exactly one
// replace record that carries msgs — the calibrated transcript, byte-shaped
// like a real writer's seed record.
func tl2170WriteSingleReplaceLog(t *testing.T, dir string, msgs []provider.Message) string {
	t.Helper()
	sessionPath := filepath.Join(dir, "conv-tl2170.jsonl")
	logPath := store.SessionEventLog(sessionPath)
	seedJSON, err := json.Marshal(msgs)
	if err != nil {
		t.Fatalf("marshal calibrated seed: %v", err)
	}
	rec, err := json.Marshal(tl2169EventRecord{
		SchemaVersion: sessionEventSchemaVersion,
		Type:          sessionEventTypeReplace,
		Revision:      1,
		Messages:      seedJSON,
		CreatedAt:     time.UnixMilli(1765400000000),
	})
	if err != nil {
		t.Fatalf("marshal replace record: %v", err)
	}
	if err := os.WriteFile(logPath, append(rec, '\n'), 0o600); err != nil {
		t.Fatalf("write calibrated log: %v", err)
	}
	return sessionPath
}

// tl2170BuildTranscript builds count messages of msgBytes payload each — the
// hit-path cost scales with both, so the calibration grows them together.
func tl2170BuildTranscript(count, msgBytes int) []provider.Message {
	msgs := make([]provider.Message, count)
	for i := range msgs {
		msgs[i] = provider.Message{
			Role:    provider.RoleAssistant,
			Content: fmt.Sprintf("tl2170 calibration message %d %s", i, strings.Repeat("x", msgBytes)),
		}
	}
	return msgs
}

// tl2170MinAddAllCost returns the cheapest-of-runs addAll cost over msgs.
func tl2170MinAddAllCost(msgs []provider.Message, runs int) time.Duration {
	best := time.Duration(1 << 62)
	for i := 0; i < runs; i++ {
		h := newSessionTranscriptHasher()
		start := time.Now()
		h.addAll(msgs)
		if d := time.Since(start); d < best {
			best = d
		}
	}
	return best
}

// tl2170CalibrateAddAll builds a transcript big enough that one addAll pass
// costs >= minCost on this machine (doubling until it does). The 破坏即红
// budget splits this measured cost, so the assertion adapts to any machine
// the way the tl2132r2 bounded-load test calibrates on a full replay.
func tl2170CalibrateAddAll(t *testing.T, minCost time.Duration) []provider.Message {
	t.Helper()
	count, msgBytes := 2650, 1024 // 现场形态起点（~2650 条 collab 会话）
	for attempt := 0; attempt < 5; attempt++ {
		msgs := tl2170BuildTranscript(count, msgBytes)
		if got := tl2170MinAddAllCost(msgs, 3); got >= minCost {
			t.Logf("tl2170 calibration: %d msgs x %dB, addAll min-of-3 = %v (>= %v)", count, msgBytes, got, minCost)
			return msgs
		}
		count *= 2
		msgBytes *= 2
	}
	t.Fatalf("calibration: addAll never reached %v after payload growth — machine too fast for the fixed-cost discriminator", minCost)
	return nil
}

// TestTL2170ReplayCacheHitPathMustNotRefeedMessages 是破坏即红主测（校准耗时
// 形态断言）：纯命中路径的解码段预算 = 拷贝成本 + 直测 addAll 成本的一半。
// 修后（O(1) 恢复）命中 ≈ 拷贝 + ε，余量 ≥ addAll/2；修前（逐条重喂）命中
// ≈ 拷贝 + addAll，必超预算——「摘 hasherState 接线→固定成本回潮」在这里红，
// 与装机读数（命中固定成本 100~190ms、addAll 占大头）同机制同量级。
func TestTL2170ReplayCacheHitPathMustNotRefeedMessages(t *testing.T) {
	msgs := tl2170CalibrateAddAll(t, 80*time.Millisecond)
	addCost := tl2170MinAddAllCost(msgs, 3)
	dir := t.TempDir()
	sessionPath := tl2170WriteSingleReplaceLog(t, dir, msgs)

	// Seed: one full replay stores the clean replay (and, post-fix, the
	// captured digest state).
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	entry := sessionReplayCacheLookup(sessionGraphCacheKey(store.SessionEventLog(sessionPath)))
	if entry == nil {
		t.Fatal("seed load stored no replay-cache entry — the hit path cannot even engage")
	}
	copyCost := time.Duration(1 << 62)
	for i := 0; i < 3; i++ {
		start := time.Now()
		copyTranscript(entry.msgs, entry.times)
		if d := time.Since(start); d < copyCost {
			copyCost = d
		}
	}
	// Hit runs: min-of-3 damps scheduler jitter; the decode sub-phase wraps
	// exactly the cache-serve work (copy + digest resume/refeed).
	hitBest := time.Duration(1 << 62)
	var hitReadings []time.Duration
	for i := 0; i < 3; i++ {
		res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
		if err != nil {
			t.Fatalf("hit load %d: %v", i, err)
		}
		if len(res.msgs) != len(msgs) {
			t.Fatalf("hit load %d decoded %d msgs, want %d", i, len(res.msgs), len(msgs))
		}
		hitReadings = append(hitReadings, res.timings.decode)
		if res.timings.decode < hitBest {
			hitBest = res.timings.decode
		}
	}
	budget := copyCost + addCost/2
	if hitBest >= budget {
		t.Fatalf("hit decode %v (readings %v) >= copy %v + addAll/2 (%v/2) = %v — the hit path re-feeds every message per load (tl2170 O(1) digest restore removed?)",
			hitBest, hitReadings, copyCost, addCost, budget)
	}
	t.Logf("tl2170 hit path: min %v (all %v) vs budget %v = copy %v + addAll %v/2 — O(1) digest restore holds",
		hitBest, hitReadings, budget, copyCost, addCost)
}

// BenchmarkTL2170HitPath 是验收③的读数口（tl2200 打点未滚合期的临时自证
// 形态）：现场形态（~2650 条 x 1KB）种子一次，循环纯命中。改前每次命中含
// 逐条 addAll 重喂（装机读数 100~190ms 固定成本），改后为 O(copy)+O(1)。
func BenchmarkTL2170HitPath(b *testing.B) {
	msgs := tl2170BuildTranscript(2650, 1024)
	dir := b.TempDir()
	sessionPath := tl2170WriteSingleReplaceLog2(dir, msgs)
	if _, err := loadSessionTranscript(context.Background(), sessionPath, defaultSessionReplayLimits, newSessionTranscriptHasher()); err != nil {
		b.Fatalf("seed load: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := loadSessionTranscript(context.Background(), sessionPath, defaultSessionReplayLimits, newSessionTranscriptHasher())
		if err != nil {
			b.Fatalf("hit load: %v", err)
		}
		if len(res.msgs) != len(msgs) {
			b.Fatalf("hit load decoded %d msgs, want %d", len(res.msgs), len(msgs))
		}
	}
}

// tl2170WriteSingleReplaceLog2 is the *testing.T-free form for benchmarks.
func tl2170WriteSingleReplaceLog2(dir string, msgs []provider.Message) string {
	sessionPath := filepath.Join(dir, "conv-tl2170-bench.jsonl")
	logPath := store.SessionEventLog(sessionPath)
	seedJSON, err := json.Marshal(msgs)
	if err != nil {
		panic(err)
	}
	rec, err := json.Marshal(tl2169EventRecord{
		SchemaVersion: sessionEventSchemaVersion,
		Type:          sessionEventTypeReplace,
		Revision:      1,
		Messages:      seedJSON,
		CreatedAt:     time.UnixMilli(1765400000000),
	})
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(logPath, append(rec, '\n'), 0o600); err != nil {
		panic(err)
	}
	return sessionPath
}

// tl2170RequireDigestStateEquals 断言两个 hasher 的累积摘要逐位一致——O(1)
// 恢复的正确性契约：恢复态必须与全量重放的累积完全相同（哈希随解码顺路完成
// 的那份），任何漂移在此红。
func tl2170RequireDigestStateEquals(t *testing.T, got, want *sessionTranscriptHasher, label string) {
	t.Helper()
	gotDigest, gotOK := got.sum()
	wantDigest, wantOK := want.sum()
	if gotOK != wantOK {
		t.Fatalf("%s: digest availability diverge: got ok=%v want ok=%v", label, gotOK, wantOK)
	}
	if wantOK && gotDigest != wantDigest {
		t.Fatalf("%s: accumulated digest state diverges from the full-replay accumulation (O(1) restore broken?)", label)
	}
}

// TestTL2170ReplayCacheHitRestoresDigestStateByteIdentical 钉纯命中路的
// 恢复语义：种子后条目必须携带采集态（拆采集即红），命中结果的转录与摘要
// 累积都必须与关缓存的全量重放逐位一致（拆恢复、恢复到错误态都在此红）。
func TestTL2170ReplayCacheHitRestoresDigestStateByteIdentical(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 400, 0, 512)

	// Seed: one clean full replay stores the entry — with the captured
	// digest state.
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	entry := sessionReplayCacheLookup(sessionGraphCacheKey(store.SessionEventLog(sessionPath)))
	if entry == nil {
		t.Fatal("seed load stored no replay-cache entry")
	}
	if len(entry.hasherState) == 0 {
		t.Fatal("tl2169 entry stored no hasherState — the O(1) digest restore cannot engage (capture wiring missing)")
	}

	// Full-replay reference with the cache off (the byte contract the cache
	// must never change).
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	fullHasher := newSessionTranscriptHasher()
	full, err := tl2169DecodeTranscript(t, sessionPath, fullHasher)
	if err != nil {
		t.Fatalf("full replay: %v", err)
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")

	// Hit with the restore engaged: transcript bytes AND the accumulated
	// digest must both match the full replay exactly.
	hitHasher := newSessionTranscriptHasher()
	hit, err := tl2169DecodeTranscript(t, sessionPath, hitHasher)
	if err != nil {
		t.Fatalf("hit load: %v", err)
	}
	tl2169RequireSameTranscript(t, hit, full, "hit vs full replay")
	tl2170RequireDigestStateEquals(t, hitHasher, fullHasher, "hit")
}

// TestTL2170ReplayCacheResumePrefeedAndStoreDigestState 钉续放路的恢复语义
// 两端：预喂从采集态恢复（不再逐条重喂前缀），续放成功回存的条目必须携带
// 扩展转录的采集态，其后的纯命中再次与全量重放逐位一致——续放采集错位
// （只喂了前缀/只喂了尾部/丢了 replace rehash）都在此红。
func TestTL2170ReplayCacheResumePrefeedAndStoreDigestState(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 400, 0, 512)

	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	entry := sessionReplayCacheLookup(sessionGraphCacheKey(store.SessionEventLog(sessionPath)))
	if entry == nil || len(entry.hasherState) == 0 {
		t.Fatal("seed entry missing or carries no hasherState (capture wiring missing)")
	}
	tl2169AppendTurns(t, sessionPath, 400, 3, 512)

	// Resumed load: the prefix digest must come from the restored state, the
	// result must match a full replay of the grown log byte-for-byte.
	resumedHasher := newSessionTranscriptHasher()
	resumed, err := tl2169DecodeTranscript(t, sessionPath, resumedHasher)
	if err != nil {
		t.Fatalf("resumed load: %v", err)
	}
	if len(resumed.msgs) != 403 {
		t.Fatalf("resumed transcript %d msgs, want 403", len(resumed.msgs))
	}
	// The resume store published the extended digest state.
	entry = sessionReplayCacheLookup(sessionGraphCacheKey(store.SessionEventLog(sessionPath)))
	if entry == nil || len(entry.hasherState) == 0 {
		t.Fatal("resume store dropped or never captured the extended hasherState")
	}

	// Full-replay reference for the grown log.
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	fullHasher := newSessionTranscriptHasher()
	full, err := tl2169DecodeTranscript(t, sessionPath, fullHasher)
	if err != nil {
		t.Fatalf("full replay of grown log: %v", err)
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	tl2169RequireSameTranscript(t, resumed, full, "resumed vs full replay")
	tl2170RequireDigestStateEquals(t, resumedHasher, fullHasher, "resumed")

	// The follow-up pure hit serves from the resume-published state and must
	// again match the full replay exactly (both transcript and digest).
	hitHasher := newSessionTranscriptHasher()
	hit, err := tl2169DecodeTranscript(t, sessionPath, hitHasher)
	if err != nil {
		t.Fatalf("post-resume hit: %v", err)
	}
	tl2169RequireSameTranscript(t, hit, full, "post-resume hit vs full replay")
	tl2170RequireDigestStateEquals(t, hitHasher, fullHasher, "post-resume hit")
}
