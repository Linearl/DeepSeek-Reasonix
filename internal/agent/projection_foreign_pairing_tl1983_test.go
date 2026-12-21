package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl1983 双 lineage 投影校验源锚定（验收矩阵见 docs/reasonix/handoff/包137-交付-tl1983-20261203.md）。
//
// 现场（20261203 13:21 desktop.log.5 实锤）：同进程同 writer 内，state 的 covered
// 前缀封在磁盘 canonical lineage（800 条，covered=783）上，而读路径 conversation
// 已换成 279 条的 tab 活视图 lineage——校验拿 279 当 canonical 判
// covered_count_overflow 假失效。本组测试钉两条对偶语义：
//
//   - 锚定面：指纹语料证明外来配对 → 判 foreign_transcript_pairing、不销毁
//     state/盘上 sidecar、不把外来 fold 当 stale 服务（破坏即红：移除
//     projectionInvalidReason 里的锚定分支或 foreignTranscriptPairing 返回值，
//     T1/T2/T7 必红——verdict 退回 overflow / serve 退回外来 fold 拼接）；
//   - 对偶控制面：真截断进 covered 区（rewind/cancel/diet 退役语义）必须保持
//     overflow 判定与失效退役（破坏即红：锚定过度外溢到真前缀时 T3 必红；
//     无语料 fail-closed 退化时 T4 必红）。

// tl1983LineageA 是磁盘 canonical lineage（主会话）：system + 11 条 alpha 轮次。
func tl1983LineageA() []provider.Message {
	msgs := []provider.Message{{Role: provider.RoleSystem, Content: "system"}}
	for i := 1; i <= 11; i++ {
		if i%2 == 1 {
			msgs = append(msgs, provider.Message{Role: provider.RoleUser, Content: "alpha-turn"})
		} else {
			msgs = append(msgs, provider.Message{Role: provider.RoleAssistant, Content: "alpha-reply"})
		}
	}
	return msgs
}

// tl1983LineageB 是 tab 活视图 lineage：04:54 slash 折叠后从占位符起家、随轮次
// 追加——slot 1 起内容与 lineage A 完全分歧，且更短（279 vs 800 的测试缩小版）。
func tl1983LineageB() []provider.Message {
	return []provider.Message{
		{Role: provider.RoleSystem, Content: "system"},
		{Role: provider.RoleUser, Content: "[compacted] beta-turn-1"},
		{Role: provider.RoleAssistant, Content: "beta-reply-2"},
		{Role: provider.RoleUser, Content: "beta-turn-3"},
		{Role: provider.RoleAssistant, Content: "beta-reply-4"},
		{Role: provider.RoleUser, Content: "beta-turn-5"},
		{Role: provider.RoleAssistant, Content: "beta-reply-6"},
	}
}

// tl1983SealedState 以 tl1651 全量逐消息语料封一个 v4 sidecar（覆盖 covered 条）。
func tl1983SealedState(msgs []provider.Message, covered int) CompactionState {
	return CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		TranscriptVersion: 97,
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: "system"},
				{Role: provider.RoleUser, Content: "[compacted context]"},
			},
			TranscriptVersion:    97,
			ProjectionVersion:    1,
			CoveredCount:         covered,
			CoveredPrefixHash:    coveredPrefixHash(msgs, covered),
			CoveredMessageHashes: coveredMessageFingerprints(msgs, covered),
		},
	}
}

// TestTL1983ForeignPairingVerdictNotCoveredOverflow: tab×disk 双 lineage 错配
// （covered=12 封在 lineage A 上，配对 lineage B 的 7 条）判
// foreign_transcript_pairing，不再产出假 covered_count_overflow（验收1）。
func TestTL1983ForeignPairingVerdictNotCoveredOverflow(t *testing.T) {
	lineageA := tl1983LineageA()
	lineageB := tl1983LineageB()
	if got := projectionInvalidReason(tl1983SealedState(lineageA, len(lineageA)), lineageB); got != projectionFailForeignPairing {
		t.Fatalf("verdict = %q, want %q（锚定后外来配对不再假报 overflow）", got, projectionFailForeignPairing)
	}
	if got := projectionContentValid(tl1983SealedState(lineageA, len(lineageA)), lineageB); got {
		t.Fatal("foreign pairing must stay content-invalid（布尔语义不变，仅标签换真）")
	}
}

// TestTL1983ForeignPairingServesLiveTranscriptNotForeignFold: agent 级验收1——
// 错配配对下 wire 视图必须是本绑定真转录（lineage B 全量），不是外来 fold 拼接；
// state 与盘上 sidecar 一字节不动（ Own lineage 的读路径还拥有它）。
func TestTL1983ForeignPairingServesLiveTranscriptNotForeignFold(t *testing.T) {
	lineageA := tl1983LineageA()
	lineageB := tl1983LineageB()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	sealed := tl1983SealedState(lineageA, len(lineageA))
	if err := SaveCompactionState(path, sealed); err != nil {
		t.Fatalf("SaveCompactionState: %v", err)
	}
	sessB := NewSession("system")
	for _, m := range lineageB {
		if m.Role != provider.RoleSystem {
			sessB.Add(m)
		}
	}
	a := New(nil, tool.NewRegistry(), sessB, Options{
		SessionPath: path,
		WorkspaceID: "workspace",
		ModelRef:    "provider/model",
	}, event.Discard)
	a.sess.compactionMu.Lock()
	a.sess.compactionState = sealed
	a.sess.compactionMu.Unlock()

	visible := a.modelVisibleMessages()
	if len(visible) != len(lineageB) {
		t.Fatalf("visible messages = %d, want %d（本绑定真转录，非外来 fold）", len(visible), len(lineageB))
	}
	for i := range lineageB {
		if visible[i].Content != lineageB[i].Content {
			t.Fatalf("visible[%d] = %q, want live-lineage %q（外来 fold 不得拼接上 wire）", i, visible[i].Content, lineageB[i].Content)
		}
	}
	// state 未被销毁：body、covered、语料都还在。
	a.sess.compactionMu.Lock()
	got := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if len(got.Projection.Messages) == 0 || got.Projection.CoveredCount != len(lineageA) || len(got.Projection.CoveredMessageHashes) == 0 {
		t.Fatal("foreign pairing must not destroy the installed state（Own lineage 仍拥有它）")
	}
	// 盘上 sidecar 未被删改。
	persisted, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("LoadCompactionState after foreign pairing: ok=%v err=%v（盘上 sidecar 必须原样保留）", ok, err)
	}
	if persisted.Projection.CoveredCount != len(lineageA) || len(persisted.Projection.CoveredMessageHashes) == 0 {
		t.Fatal("persisted sidecar must stay untouched (covered + corpus intact)")
	}
}

// TestTL1983GenuineTruncationStillRetires: 对偶控制——msgs 是 sealed lineage 的
// 真前缀（逐字节相同）时判定保持 covered_count_overflow，InvalidateProjectionIfStale
// 照常退役（rewind/cancel/diet-retire 语义零变化，验收2 的一半）。
func TestTL1983GenuineTruncationStillRetires(t *testing.T) {
	lineageA := tl1983LineageA()
	truncated := append([]provider.Message(nil), lineageA[:5]...)
	sealed := tl1983SealedState(lineageA, len(lineageA))
	if got := projectionInvalidReason(sealed, truncated); got != projectionFailCoveredOverflow {
		t.Fatalf("verdict = %q, want %q（真截断不判外来配对）", got, projectionFailCoveredOverflow)
	}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := SaveCompactionState(path, sealed); err != nil {
		t.Fatalf("SaveCompactionState: %v", err)
	}
	sess := NewSession("system")
	for _, m := range truncated {
		if m.Role != provider.RoleSystem {
			sess.Add(m)
		}
	}
	a := New(nil, tool.NewRegistry(), sess, Options{
		SessionPath: path,
		WorkspaceID: "workspace",
		ModelRef:    "provider/model",
	}, event.Discard)
	a.sess.compactionMu.Lock()
	a.sess.compactionState = sealed
	a.sess.compactionMu.Unlock()
	a.InvalidateProjectionIfStale()
	a.sess.compactionMu.Lock()
	cleared := len(a.sess.compactionState.Projection.Messages) == 0
	a.sess.compactionMu.Unlock()
	if !cleared {
		t.Fatal("genuine truncation must still invalidate the fold（退役语义保持）")
	}
	if _, ok, _ := LoadCompactionState(path); ok {
		t.Fatal("genuine truncation must still retire the disk sidecar")
	}
}

// TestTL1983ForeignProofFailClosedWithoutCorpus: 旧 sidecar 无逐消息语料时无法
// 证明外来配对——fail-closed 回历史 overflow 判定（保守方向）。
func TestTL1983ForeignProofFailClosedWithoutCorpus(t *testing.T) {
	lineageA := tl1983LineageA()
	lineageB := tl1983LineageB()
	sealed := tl1983SealedState(lineageA, len(lineageA))
	sealed.Projection.CoveredMessageHashes = nil
	if got := projectionInvalidReason(sealed, lineageB); got != projectionFailCoveredOverflow {
		t.Fatalf("verdict = %q, want %q（无语料 fail-closed）", got, projectionFailCoveredOverflow)
	}
}

// TestTL1983ForeignProofIgnoresSystemOnlyOverlap: overlap 只剩 system 槽位时
// 无从证明（system 刷新车道不算证据）——即便 system 内容已漂移也 fail-closed。
func TestTL1983ForeignProofIgnoresSystemOnlyOverlap(t *testing.T) {
	lineageA := tl1983LineageA()
	refreshedSystemOnly := []provider.Message{{Role: provider.RoleSystem, Content: "system v2 (refreshed)"}}
	sealed := tl1983SealedState(lineageA, len(lineageA))
	if got := projectionInvalidReason(sealed, refreshedSystemOnly); got != projectionFailCoveredOverflow {
		t.Fatalf("verdict = %q, want %q（纯 system overlap 不可证明，fail-closed）", got, projectionFailCoveredOverflow)
	}
}

// TestTL1983HashMismatchLaneUnaffected: covered ≤ len(msgs) 的内容漂移仍走
// hash_mismatch（tl1785 修复漂移保留语义 / tl1938 迁移车道不受锚定影响）。
func TestTL1983HashMismatchLaneUnaffected(t *testing.T) {
	lineageA := tl1983LineageA()
	grown := append([]provider.Message(nil), lineageA...)
	grown[2].Content = "alpha-reply edited"
	grown = append(grown,
		provider.Message{Role: provider.RoleUser, Content: "beta-extend-1"},
		provider.Message{Role: provider.RoleAssistant, Content: "beta-extend-2"},
	)
	sealed := tl1983SealedState(lineageA, len(lineageA))
	if got := projectionInvalidReason(sealed, grown); got != projectionFailHashMismatch {
		t.Fatalf("verdict = %q, want %q（hash_mismatch 车道不受新标签影响）", got, projectionFailHashMismatch)
	}
}

// TestTL1983ForeignPairingFallbackWarnNotContentMismatch: 验收4 的日志面——
// 错配配对的 fallback 观测判 foreign_transcript_pairing，不再产出
// covered_count>canonical 的 content_mismatch 行，且不武装超窗 diet。
func TestTL1983ForeignPairingFallbackWarnNotContentMismatch(t *testing.T) {
	buf := captureSlog(t)
	lineageA := tl1983LineageA()
	lineageB := tl1983LineageB()
	sessB := NewSession("system")
	for _, m := range lineageB {
		if m.Role != provider.RoleSystem {
			sessB.Add(m)
		}
	}
	a := New(&denseTokenizerProvider{window: 20_000}, tool.NewRegistry(), sessB,
		Options{ContextWindow: 20_000, CompactRatio: 0.8}, event.Discard)
	sealed := tl1983SealedState(lineageA, len(lineageA))
	a.sess.compactionMu.Lock()
	sealed.PromptCacheKey = a.currentPromptCacheKeyLocked()
	a.sess.compactionState = sealed
	a.sess.compactionMu.Unlock()
	// 预占重建/ diet 单飞闩：本测试钉 WARN 面，不放后台 goroutine 竞争断言。
	a.sess.staleRebuildArmed.Store(true)
	a.sess.dietCoord.pending.Store(true)

	a.observeProjectionFallback(100)

	out := buf.String()
	if !strings.Contains(out, "reason=foreign_transcript_pairing") {
		t.Fatalf("fallback warn must carry the pairing label, got:\n%s", out)
	}
	if strings.Contains(out, "reason=content_mismatch") {
		t.Fatalf("foreign pairing must not be reported as content_mismatch, got:\n%s", out)
	}
	if strings.Contains(out, "fail_detail=covered_count_overflow") {
		t.Fatalf("foreign pairing must not carry the fake overflow fail_detail, got:\n%s", out)
	}
	if strings.Contains(out, "overflow diet armed") {
		t.Fatalf("foreign pairing must not arm the overflow diet, got:\n%s", out)
	}
}
