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
