package agent

// tl2169 读侧流式解码一期（拍板 A）：治重复的验收测试面。
//
// 本文件承载两部分：
//  1. 基线实测（前置基线，验收①「先量后改」）：现代 schema-1 事件日志的
//     重复 load 是否命中任何既有缓存。调研（tl2165）结论是 P18-R1 的
//     cachedSessionLoadResult 只服务 schema-2 图缓存 state，而 tl1227 单路径化
//     之后 schema-1 重放从不产出 state，缓存结构性永不命中——基线测试把它
//     钉成可证伪断言，改后依旧成立（它描述的是既有缓存的行为，不是新缓存）。
//  2. fixture 工具：手工构造 schema-1 事件日志（replace 首行 + append 续行），
//     与真实 writer 的 wire 形态逐字段一致（sessionEventWireRecord 的 json tag）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2169EventRecord mirrors the schema-1 wire record exactly as the writer
// emits it (sessionEventWireRecord json tags) so replay cannot tell the
// fixture apart from a real log.
type tl2169EventRecord struct {
	SchemaVersion int             `json:"schema_version"`
	Type          string          `json:"type"`
	Revision      int64           `json:"revision,omitempty"`
	MessageIndex  int             `json:"message_index,omitempty"`
	Messages      json.RawMessage `json:"messages,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
}

// tl2169WriteSchema1Log writes a schema-1 event log: one replace record
// carrying seedCount messages, then appendCount append records of one message
// each. Every message carries ~msgBytes of content so the fixture reaches a
// measurable decode size. Returns the session path (the .events.jsonl sibling
// is derived by store.SessionEventLog, exactly like production).
func tl2169WriteSchema1Log(t *testing.T, dir string, seedCount, appendCount, msgBytes int) string {
	t.Helper()
	sessionPath := filepath.Join(dir, "conv-tl2169.jsonl")
	logPath := store.SessionEventLog(sessionPath)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("create event log: %v", err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	base := time.UnixMilli(1765400000000)
	write := func(rec tl2169EventRecord) {
		t.Helper()
		if err := enc.Encode(rec); err != nil {
			t.Fatalf("encode event record: %v", err)
		}
	}
	msg := func(i int) provider.Message {
		filler := fmt.Sprintf("%0*d", msgBytes, i)
		return provider.Message{
			Role:    provider.RoleUser,
			Content: fmt.Sprintf("tl2169 fixture message %d %s", i, filler[:msgBytes-len(fmt.Sprintf("tl2169 fixture message %d ", i))-1]),
		}
	}
	seed := make([]provider.Message, 0, seedCount)
	for i := 0; i < seedCount; i++ {
		seed = append(seed, msg(i))
	}
	seedJSON, err := json.Marshal(seed)
	if err != nil {
		t.Fatalf("marshal seed: %v", err)
	}
	write(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeReplace, Revision: 1, Messages: seedJSON, CreatedAt: base})
	for i := 0; i < appendCount; i++ {
		one, err := json.Marshal([]provider.Message{msg(seedCount + i)})
		if err != nil {
			t.Fatalf("marshal append %d: %v", i, err)
		}
		write(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeAppend, Revision: int64(2 + i), MessageIndex: seedCount + i, Messages: one, CreatedAt: base.Add(time.Duration(i+1) * time.Second)})
	}
	if err := f.Sync(); err != nil {
		t.Fatalf("sync event log: %v", err)
	}
	return sessionPath
}

// tl2169AppendTurns appends n single-message append records with correct
// MessageIndex continuation — the same bytes a live writer appends after the
// given existingCount messages. Caller is responsible for mtime moving forward
// (a real writer always does; this helper relies on the size growth contract).
func tl2169AppendTurns(t *testing.T, sessionPath string, existingCount, n, msgBytes int) {
	t.Helper()
	logPath := store.SessionEventLog(sessionPath)
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open event log for append: %v", err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	base := time.UnixMilli(1765400000000)
	for i := 0; i < n; i++ {
		filler := fmt.Sprintf("%0*d", msgBytes, existingCount+i)
		m := provider.Message{
			Role:    provider.RoleAssistant,
			Content: fmt.Sprintf("tl2169 appended message %d %s", existingCount+i, filler[:msgBytes-len(fmt.Sprintf("tl2169 appended message %d ", existingCount+i))-1]),
		}
		one, err := json.Marshal([]provider.Message{m})
		if err != nil {
			t.Fatalf("marshal appended message: %v", err)
		}
		if err := enc.Encode(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeAppend, Revision: int64(1000 + i), MessageIndex: existingCount + i, Messages: one, CreatedAt: base.Add(time.Duration(existingCount+i) * time.Second)}); err != nil {
			t.Fatalf("encode appended record: %v", err)
		}
	}
	if err := f.Sync(); err != nil {
		t.Fatalf("sync appended records: %v", err)
	}
}

// tl2169DecodeTranscript runs the read dispatcher once and returns the result
// with sub-timings. It is the same entry every reader funnels into
// (loadSessionTranscriptMode), minus the save-path lock and normalization
// layers, so the decode sub-phase reading is apples-to-apples.
func tl2169DecodeTranscript(t *testing.T, sessionPath string, hasher *sessionTranscriptHasher) (sessionLoadResult, error) {
	t.Helper()
	return loadSessionTranscript(context.Background(), sessionPath, defaultSessionReplayLimits, hasher)
}

// tl2169RequireSameTranscript asserts byte-level equivalence of two decode
// results: message bytes (JSON), per-message times, and the transcript digest
// the hasher accumulated. This is the 正确性逐字节断言 the task pins for every
// cached/incremental path: a cache may only save work, never change bytes.
func tl2169RequireSameTranscript(t *testing.T, got, want sessionLoadResult, label string) {
	t.Helper()
	gotJSON, err := json.Marshal(got.msgs)
	if err != nil {
		t.Fatalf("%s: marshal got msgs: %v", label, err)
	}
	wantJSON, err := json.Marshal(want.msgs)
	if err != nil {
		t.Fatalf("%s: marshal want msgs: %v", label, err)
	}
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("%s: decoded transcript bytes diverge (got %d msgs / %d bytes, want %d msgs / %d bytes)", label, len(got.msgs), len(gotJSON), len(want.msgs), len(wantJSON))
	}
	if len(got.times) != len(want.times) {
		t.Fatalf("%s: times length diverge: got %d want %d", label, len(got.times), len(want.times))
	}
	for i := range want.times {
		if !got.times[i].Equal(want.times[i]) {
			t.Fatalf("%s: times[%d] diverge: got %v want %v", label, i, got.times[i], want.times[i])
		}
	}
	if got.damaged != want.damaged {
		t.Fatalf("%s: damaged flag diverge: got %v want %v", label, got.damaged, want.damaged)
	}
	gotDigest, gotErr := digestSessionMessages(got.msgs)
	wantDigest, wantErr := digestSessionMessages(want.msgs)
	if (gotErr == nil) != (wantErr == nil) {
		t.Fatalf("%s: digest error diverge: got %v want %v", label, gotErr, wantErr)
	}
	if gotErr == nil && !bytes.Equal(gotDigest[:], wantDigest[:]) {
		t.Fatalf("%s: transcript digest diverge", label)
	}
}

// TestTL2169BaselineSchema1RepeatedLoadsNeverHitAnyCache is the 前置基线
// (acceptance ①): three consecutive loads of one unchanged schema-1 log must
// show zero hits in BOTH existing caches. P18-R1's cachedSessionLoadResult can
// only serve a schema-2 graph state, and nothing seeds that cache on the
// schema-1 read path since tl1227 — so every reload pays a full replay. The
// test logs per-reload decode timings as the baseline reading for the report.
func TestTL2169BaselineSchema1RepeatedLoadsNeverHitAnyCache(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 400, 100, 256)

	p18HitsBefore, _ := SessionEventLogLoadCacheStats()
	graphHitsBefore, _, _ := SessionGraphCacheStats()
	var decodeMs []int64
	for i := 0; i < 3; i++ {
		hasher := newSessionTranscriptHasher()
		res, err := tl2169DecodeTranscript(t, sessionPath, hasher)
		if err != nil {
			t.Fatalf("load %d: %v", i, err)
		}
		if want := 400 + 100; len(res.msgs) != want {
			t.Fatalf("load %d: decoded %d msgs, want %d", i, len(res.msgs), want)
		}
		if !res.fromEvents {
			// schema-1 native replay is the fromEvents path; the checkpoint
			// fallback would mean the fixture is not a native log.
			t.Fatalf("load %d: unexpected checkpoint fallback (fixture must be a native schema-1 log)", i)
		}
		decodeMs = append(decodeMs, res.timings.decode.Milliseconds())
	}
	p18HitsAfter, _ := SessionEventLogLoadCacheStats()
	graphHitsAfter, _, _ := SessionGraphCacheStats()
	if p18HitsAfter != p18HitsBefore {
		t.Fatalf("P18 load cache hits moved %d -> %d on a schema-1 log: baseline premise broken (cache CAN hit?)", p18HitsBefore, p18HitsAfter)
	}
	if graphHitsAfter != graphHitsBefore {
		t.Fatalf("graph cache hits moved %d -> %d on a schema-1 log: baseline premise broken", graphHitsBefore, graphHitsAfter)
	}
	t.Logf("tl2169 baseline: 3 loads of one unchanged schema-1 log, decode_ms per load = %v, P18 hits=%d graph hits=%d (both structurally never hit)",
		decodeMs, p18HitsAfter, graphHitsAfter)
}

// tl2169ReplayStats snapshots the tl2169 replay-cache counters for delta
// assertions (the counters are global; every assertion here is before/after).
type tl2169ReplayStats struct {
	hitsFull, hitsResumed, seeds, missNoEntry, missShrunk, missRewrote, missDirty, missFullErr uint64
}

func tl2169ReplayStatsNow() tl2169ReplayStats {
	hf, hr, s, mne, ms, mrw, md, mfe := SessionReplayCacheStats()
	return tl2169ReplayStats{hf, hr, s, mne, ms, mrw, md, mfe}
}

func (a tl2169ReplayStats) sub(b tl2169ReplayStats) tl2169ReplayStats {
	return tl2169ReplayStats{
		a.hitsFull - b.hitsFull, a.hitsResumed - b.hitsResumed, a.seeds - b.seeds,
		a.missNoEntry - b.missNoEntry, a.missShrunk - b.missShrunk, a.missRewrote - b.missRewrote,
		a.missDirty - b.missDirty, a.missFullErr - b.missFullErr,
	}
}

// TestTL2169ReplayCacheServesRepeatLoadsByteIdenticalNearZeroDecode: after one
// seeding load, repeated loads of an unchanged log serve from the cache with
// byte-identical transcripts and a decode sub-phase collapsed to the copy cost.
func TestTL2169ReplayCacheServesRepeatLoadsByteIdenticalNearZeroDecode(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 4000, 0, 8192)

	statsBefore := tl2169ReplayStatsNow()
	first, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("seed load: %v", err)
	}
	seedDecode := first.timings.decode

	var hitDecodes []int64
	for i := 0; i < 2; i++ {
		res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
		if err != nil {
			t.Fatalf("hit load %d: %v", i, err)
		}
		tl2169RequireSameTranscript(t, res, first, fmt.Sprintf("hit load %d", i))
		hitDecodes = append(hitDecodes, res.timings.decode.Milliseconds())
	}
	d := tl2169ReplayStatsNow().sub(statsBefore)
	if d.seeds < 1 || d.hitsFull < 2 || d.hitsResumed != 0 || d.missNoEntry != 1 {
		t.Fatalf("counter shape after seed+2 loads: %+v (want seeds>=1, hitsFull>=2, no resumed, exactly the seed miss)", d)
	}
	if seedDecode.Milliseconds() <= 0 {
		t.Logf("seed decode below timer resolution (%v); ratio assertion skipped, counters already prove the fast path", seedDecode)
		return
	}
	for i, ms := range hitDecodes {
		if ms*3 >= seedDecode.Milliseconds() {
			t.Fatalf("hit load %d decode %dms not under a third of seed decode %dms — repeat load still pays decode", i, ms, seedDecode.Milliseconds())
		}
	}
	t.Logf("tl2169 repeat-load collapse: seed decode %dms -> hit decodes %v (same bytes, same digest)", seedDecode.Milliseconds(), hitDecodes)
}

// TestTL2169ReplayCacheResumesGrownLogFromCheckpoint: after the cache holds a
// clean replay, appending real writer-shaped records must serve the next load
// from the cached offset — byte-identical to a full replay of the grown file,
// at delta-only decode cost.
func TestTL2169ReplayCacheResumesGrownLogFromCheckpoint(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 4000, 0, 8192)

	first, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("seed load: %v", err)
	}
	seedDecode := first.timings.decode
	tl2169AppendTurns(t, sessionPath, 4000, 3, 4096)

	before := tl2169ReplayStatsNow()
	resumed, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("resumed load: %v", err)
	}
	d := tl2169ReplayStatsNow().sub(before)
	if d.hitsResumed < 1 {
		t.Fatalf("grown log did not resume: %+v", d)
	}
	if len(resumed.msgs) != 4003 {
		t.Fatalf("resumed transcript %d msgs, want 4003", len(resumed.msgs))
	}
	// 破坏即红对偶：与关掉缓存的全量重放逐字节等价——拆掉续放/失效判定，
	// 或者续放语义漂移，这里都红。
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	full, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("full replay: %v", err)
	}
	tl2169RequireSameTranscript(t, resumed, full, "resumed vs full replay")
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	if seedDecode.Milliseconds() > 0 && resumed.timings.decode.Milliseconds()*3 >= seedDecode.Milliseconds() {
		t.Fatalf("resumed decode %dms not under a third of seed decode %dms — delta decode paid full price",
			resumed.timings.decode.Milliseconds(), seedDecode.Milliseconds())
	}
	t.Logf("tl2169 resume: seed %dms -> resumed %dms for +3 records on a 4000-record log (bytes identical to full replay)",
		seedDecode.Milliseconds(), resumed.timings.decode.Milliseconds())
}

// TestTL2169ReplayCacheInvalidatesOnRealChange: shrinking (rotation/rewrite)
// and same-size rewrites are 真变化 and must re-read from scratch — a stale
// cached transcript here would be data loss on every rotated session.
func TestTL2169ReplayCacheInvalidatesOnRealChange(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 4000, 0, 8192)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}

	logPath := store.SessionEventLog(sessionPath)
	// 真变化①：轮转/重写压缩——日志缩小为新内容。
	smallSeed, err := json.Marshal([]provider.Message{{Role: provider.RoleUser, Content: "tl2169 rotated small transcript"}})
	if err != nil {
		t.Fatalf("marshal small seed: %v", err)
	}
	smallBytes, err := json.Marshal(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeReplace,
		Revision: 7, Messages: smallSeed, CreatedAt: time.UnixMilli(1765400900000)})
	if err != nil {
		t.Fatalf("marshal small record: %v", err)
	}
	if err := os.WriteFile(logPath, append(smallBytes, '\n'), 0o600); err != nil {
		t.Fatalf("rewrite smaller: %v", err)
	}
	before := tl2169ReplayStatsNow()
	shrunk, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load after shrink: %v", err)
	}
	if d := tl2169ReplayStatsNow().sub(before); d.missShrunk < 1 {
		t.Fatalf("shrink did not count as a real-change miss: %+v", d)
	}
	if len(shrunk.msgs) != 1 || shrunk.msgs[0].Content != "tl2169 rotated small transcript" {
		t.Fatalf("load after shrink served stale/garbled transcript: %d msgs", len(shrunk.msgs))
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	full, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("full replay after shrink: %v", err)
	}
	tl2169RequireSameTranscript(t, shrunk, full, "after shrink")
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")

	// 真变化②：同尺寸改写（内容不同、尺寸不变、mtime 前移）——同尺寸命中判定
	// 必须看见 mtime 变化并重读。拆掉同尺寸 mtime 判定即红（计数归零且内容
	// 断言吃到旧字节）。
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat log: %v", err)
	}
	rewriteSeed, err := json.Marshal([]provider.Message{{Role: provider.RoleUser, Content: "tl2169 rewritten"}})
	if err != nil {
		t.Fatalf("marshal rewrite seed: %v", err)
	}
	sameShape, err := json.Marshal(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeReplace,
		Revision: 8, Messages: rewriteSeed, CreatedAt: time.UnixMilli(1765400950000)})
	if err != nil {
		t.Fatalf("marshal same-size record: %v", err)
	}
	sameShape = append(append([]byte(nil), sameShape...), '\n')
	if int64(len(sameShape)) < info.Size() {
		pad := make([]byte, info.Size()-int64(len(sameShape)))
		for i := range pad {
			pad[i] = ' '
		}
		sameShape = append(sameShape[:len(sameShape)-1], append(pad, '\n')...)
	}
	if int64(len(sameShape)) != info.Size() {
		t.Fatalf("same-size fixture construction failed: %d vs %d", len(sameShape), info.Size())
	}
	if err := os.WriteFile(logPath, sameShape, 0o600); err != nil {
		t.Fatalf("same-size rewrite: %v", err)
	}
	if err := os.Chtimes(logPath, info.ModTime().Add(2*time.Second), info.ModTime().Add(2*time.Second)); err != nil {
		t.Fatalf("bump mtime: %v", err)
	}
	before = tl2169ReplayStatsNow()
	rewritten, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load after same-size rewrite: %v", err)
	}
	if d := tl2169ReplayStatsNow().sub(before); d.missRewrote < 1 {
		t.Fatalf("same-size rewrite did not count as a real-change miss: %+v", d)
	}
	if len(rewritten.msgs) != 1 || rewritten.msgs[0].Content != "tl2169 rewritten" {
		t.Fatalf("load after same-size rewrite served stale/garbled transcript: %d msgs first=%q", len(rewritten.msgs), rewritten.msgs[0].Content)
	}
}

// TestTL2169ReplayCacheTornTailFallsBackAndRecovers: a torn tail under the
// resume path must produce the exact damaged result a full replay produces,
// never poison the cache, and resume again once the tail heals.
func TestTL2169ReplayCacheTornTailFallsBackAndRecovers(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 2000, 0, 2048)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	logPath := store.SessionEventLog(sessionPath)
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open for torn append: %v", err)
	}
	if _, err := f.WriteString(`{"schema_version":1,"type":"append","message_index":2000,"messages":[{"role":"user","cont`); err != nil {
		t.Fatalf("write torn tail: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close torn append: %v", err)
	}
	before := tl2169ReplayStatsNow()
	torn, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("torn load: %v", err)
	}
	if d := tl2169ReplayStatsNow().sub(before); d.missDirty < 1 {
		t.Fatalf("torn delta did not fall back: %+v", d)
	}
	if !torn.damaged {
		t.Fatal("torn load must report damaged")
	}
	if len(torn.msgs) != 2000 {
		t.Fatalf("torn transcript %d msgs, want the 2000 clean prefix", len(torn.msgs))
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	full, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("full replay of torn log: %v", err)
	}
	tl2169RequireSameTranscript(t, torn, full, "torn: resumed fallback vs full replay")
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")

	// 撕尾修复（写侧 heal 的 truncate+续写形态）后必须恢复续放。断点取直接
	// 全量重放的 lastGoodEnd（sessionLoadResult 不带字节偏移）。
	tornReplay, err := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("direct replay for heal offset: %v", err)
	}
	if err := os.Truncate(logPath, tornReplay.lastGoodEnd+1); err != nil { // +1 keeps the writer's trailing newline
		t.Fatalf("heal truncate: %v", err)
	}
	tl2169AppendTurns(t, sessionPath, 2000, 2, 2048)
	before = tl2169ReplayStatsNow()
	healed, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("healed load: %v", err)
	}
	if d := tl2169ReplayStatsNow().sub(before); d.hitsResumed < 1 {
		t.Fatalf("healed log did not resume: %+v", d)
	}
	if len(healed.msgs) != 2002 || healed.damaged {
		t.Fatalf("healed transcript %d msgs damaged=%v, want 2002 undamaged", len(healed.msgs), healed.damaged)
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	fullHealed, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("full replay of healed log: %v", err)
	}
	tl2169RequireSameTranscript(t, healed, fullHealed, "healed: resumed vs full replay")
}

// TestTL2169ReplayCacheInvalidatedWithGraph: the host-side close/delete/compact
// invalidation (InvalidateSessionGraph) must drop the replay cache too, so a
// closed session cannot keep a decoded transcript pinned.
func TestTL2169ReplayCacheInvalidatedWithGraph(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 500, 0, 512)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	before := tl2169ReplayStatsNow()
	InvalidateSessionGraph(sessionPath)
	res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load after invalidate: %v", err)
	}
	d := tl2169ReplayStatsNow().sub(before)
	if d.missNoEntry < 1 || d.hitsFull != 0 {
		t.Fatalf("load after invalidate must be a fresh miss, got %+v", d)
	}
	if len(res.msgs) != 500 {
		t.Fatalf("post-invalidate transcript %d msgs, want 500", len(res.msgs))
	}
}
