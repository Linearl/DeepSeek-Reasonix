package agent

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
)

// tl2132（tl885 同族复发）：大会话切 tab 加载 60s 超时。成因链实证：
// 每回合 turn-end / 每次导航的 listing 投影更新
// （control.controller.go snapshotWithDurability → agent
// UpdateSessionListingProjectionIfCurrent）在 save-path 排他锁内做
// O(全部消息) 的全量转录解码做 CAS 对账（session_listing_projection_update.go
// 的 loadSessionDisplayMessagesUnlocked，msgs 返回值被丢弃）——2042 条现场
// 实测单次 ≈819ms。写方连环持锁 ×8+（save.go:370 每 wait≥250ms 一条
// "save-path lock waited"），读方（LoadSession/LoadSessionTail）在同一把
// 互斥锁上排队饿死 → 前端 60s 超时。
//
// 修向（失败模式总纲①双真相源 + ⑥治标复发转源头）：对账保留，但从
// 「全量解码重算 digest」换成「台账读 digest+revision」——save 路径在同一
// save-path 锁窗内已把 transcript digest 原子写进台账
// （recordSessionContentRevision，save.go），锁内读台账=锁内磁盘身份；
// 无台账 digest 的 legacy 会话保底走原解码路径。单次持锁从 O(N) 解码降到
// O(1) sidecar 读（~850ms → ~10ms 量级），连环持锁源头消灭。
//
// 本文件三条断言（破坏即红）：
//  1. TestTl2132ProjectionChainHoldsSavePathLockBounded —— 连环 8 次投影
//     更新的锁内总耗时有上界（修前 = 8×全量解码，红；修后 ≈ 8×台账读，绿）；
//  2. TestTl2132ReaderSurvivesProjectionChain —— 连环投影更新期间读方在
//     上界内完成（读方饿死护栏，保留语义）；
//  3. TestTl2132ProjectionChainLegacyFallback —— 无台账 legacy 会话保持
//     解码对账语义（放行/拒绝行为与修前一致）。

// buildTl2132LargeSession writes a plain schema-1 transcript with msgs
// messages of payload bytes each, records its content digest into the CAS
// ledger (revision 1) and returns the matching persisted state.
// The caller keeps growing the payload until one full decode costs at least
// the floor in measureTl2132Decode's user, so the red/green thresholds hold
// on fast machines too (a decode-bound assertion must actually be
// decode-bound).
func buildTl2132LargeSession(t *testing.T, dir string, msgs int, payload int) (string, PersistedState) {
	t.Helper()
	path := filepath.Join(dir, "20260927-020815.856309600-collab.jsonl")
	rows := make([]provider.Message, 0, msgs)
	for i := 0; i < msgs; i++ {
		role := provider.RoleUser
		if i%2 == 1 {
			role = provider.RoleAssistant
		}
		rows = append(rows, provider.Message{
			Role:    role,
			Content: strings.Repeat("tl2132-payload-", i%8) + strings.Repeat("x", payload),
		})
	}
	writeSessionFile(t, path, rows)
	// Decode once to learn the content identity, then record it in the CAS
	// ledger the way a real save does (recordSessionContentRevision), and
	// hand the caller the ledger-backed persisted state.
	_, decoded, _, err := LoadSessionDisplayMessages(path)
	if err != nil {
		t.Fatalf("load built session: %v", err)
	}
	if err := SaveBranchMeta(path, BranchMeta{ID: BranchID(path), Revision: 1, ContentDigest: decoded.DigestHex}); err != nil {
		t.Fatalf("seed ledger: %v", err)
	}
	return path, PersistedState{
		Digest:    decoded.Digest,
		DigestHex: decoded.DigestHex,
		Revision:  1,
		// Known-by-construction: the ledger above names exactly this digest.
		RevisionKnown: true,
	}
}

// measureTl2132Decode returns the cost of one full transcript decode — the
// exact work the pre-fix projection CAS paid inside the exclusive save-path
// lock on every call.
func measureTl2132Decode(t *testing.T, path string) time.Duration {
	t.Helper()
	start := time.Now()
	if _, _, _, err := LoadSessionDisplayMessages(path); err != nil {
		t.Fatalf("calibration decode: %v", err)
	}
	return time.Since(start)
}

// TestTl2132ProjectionChainHoldsSavePathLockBounded 是写放大源头验收：
// 8 次连环投影更新（活跃 collab 线 turn-end 的现场形态）在 save-path 锁内的
// 总耗时有上界。上界自适应：单次全量解码耗时 D 由本机实测，阈值 = D + 500ms
// ——修前每次投影更新锁内付一份 D，8 次连环 ≈ 8D，远超阈值（红）；修后
// CAS 走台账读，8 次连环 ≈ 8×O(1)，远低于阈值（绿）。
func TestTl2132ProjectionChainHoldsSavePathLockBounded(t *testing.T) {
	dir := t.TempDir()
	msgs, payload := 1200, 4096
	var path string
	var state PersistedState
	var decode time.Duration
	for attempt := 0; attempt < 4; attempt++ {
		path, state = buildTl2132LargeSession(t, dir, msgs, payload)
		decode = measureTl2132Decode(t, path)
		if decode >= 150*time.Millisecond {
			break
		}
		// Machine too fast for the payload: grow until one decode is
		// unambiguously decode-bound (the assertion must be able to fail
		// against the pre-fix behavior).
		msgs *= 2
		payload *= 2
	}
	if decode < 150*time.Millisecond {
		t.Fatalf("calibration: full decode = %v after growth, want >= 150ms to keep the chain assertion decode-bound", decode)
	}

	chainStart := time.Now()
	const chain = 8
	for i := 0; i < chain; i++ {
		applied, err := UpdateSessionListingProjectionIfCurrent(path, "", "tl2132 preview", 1021, false, state)
		if err != nil {
			t.Fatalf("chained projection update %d: %v", i, err)
		}
		if !applied {
			t.Fatalf("chained projection update %d declined; state=%+v", i, state)
		}
	}
	chainElapsed := time.Since(chainStart)

	// Pre-fix: chain ≈ 8×decode ≫ decode+500ms (decode >= 150ms ⇒ 8x >= 1.2s
	// vs threshold >= 650ms). Post-fix: chain ≈ 8 ledger reads, well under.
	budget := decode + 500*time.Millisecond
	if chainElapsed > budget {
		t.Fatalf("projection chain of %d held the save path for %v; want <= %v (one decode %v + slack). Each call is paying a full transcript decode inside the exclusive lock — the tl2132 write amplification source",
			chain, chainElapsed, budget, decode)
	}
}

// TestTl2132ReaderSurvivesProjectionChain 是读方饿死护栏：连环投影更新
// （后台 goroutine，模拟活跃 collab 线逐回合持锁）期间，读方
// LoadSessionDisplayMessages 必须在上界内完成。修前读方排在 8×decode 的
// 连环持锁后面（现场 60s 超时形态）；修后连环持锁 ≈ 8×O(1)，读方只付自己
// 的一次解码。
func TestTl2132ReaderSurvivesProjectionChain(t *testing.T) {
	dir := t.TempDir()
	msgs, payload := 1200, 4096
	var path string
	var state PersistedState
	var decode time.Duration
	for attempt := 0; attempt < 4; attempt++ {
		path, state = buildTl2132LargeSession(t, dir, msgs, payload)
		decode = measureTl2132Decode(t, path)
		if decode >= 150*time.Millisecond {
			break
		}
		msgs *= 2
		payload *= 2
	}
	if decode < 150*time.Millisecond {
		t.Fatalf("calibration: full decode = %v after growth, want >= 150ms", decode)
	}

	done := make(chan error, 1)
	go func() {
		const chain = 8
		for i := 0; i < chain; i++ {
			if _, err := UpdateSessionListingProjectionIfCurrent(path, "", "tl2132 preview", 1021, false, state); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()

	// Head start: let the chain grab the lock first so the reader lands
	// mid-chain the way the incident's hydrate did.
	time.Sleep(25 * time.Millisecond)
	readStart := time.Now()
	if _, _, _, err := LoadSessionDisplayMessages(path); err != nil {
		t.Fatalf("reader failed during projection chain: %v", err)
	}
	readElapsed := time.Since(readStart)
	if err := <-done; err != nil {
		t.Fatalf("projection chain: %v", err)
	}

	// Pre-fix the reader queues behind ~8×decode of chained exclusive holds
	// (its own decode is one more D): 9D vs threshold 2D+1s — red once
	// D >= 143ms. Post-fix the chain holds the lock for ~8×ledger reads, so
	// the reader pays roughly its own decode.
	budget := 2*decode + time.Second
	if readElapsed > budget {
		t.Fatalf("reader waited %v behind the projection chain; want <= %v (2×decode %v + slack). The reader starved on chained exclusive holds — the tl2132 load-timeout shape",
			readElapsed, budget, decode)
	}
}

// TestTl2132ProjectionChainLegacyFallback 钉住 legacy 兜底语义：无台账
// digest 的会话（RevisionKnown=false）走解码对账，匹配则放行——与修前行为
// 一致，台账读替换不得改变 legacy 会话的投影发布。
func TestTl2132ProjectionChainLegacyFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "20260101-000000-deepseek-chat.jsonl")
	writeSessionFile(t, path, []provider.Message{{Role: provider.RoleUser, Content: "legacy question"}})
	if err := SaveBranchMeta(path, BranchMeta{ID: BranchID(path)}); err != nil {
		t.Fatal(err)
	}
	_, state, _, err := LoadSessionDisplayMessages(path)
	if err != nil || state.RevisionKnown {
		t.Fatalf("legacy state = %+v err=%v, want RevisionKnown=false", state, err)
	}
	applied, err := UpdateSessionListingProjectionIfCurrent(path, "", "legacy question", 1, false, state)
	if err != nil || !applied {
		t.Fatalf("legacy projection applied=%v err=%v, want applied", applied, err)
	}
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok || meta.Preview != "legacy question" {
		t.Fatalf("legacy meta not published: ok=%v err=%v meta=%+v", ok, err, meta)
	}
}
