package agent

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2042 投影重建状态保全验收测试族。
//
// 锁定三件事（任务书 A/B/C）：
//  1. 防刷额度（A/C 测试1）：带 SpentTokens 的 recall 账本跨「丢弃重建」保持——
//     重建（body 丢弃后对同一 canonical 重折）不得把每代额度清零重发；破坏即红=
//     无继承时重建后账本为 fresh（spent=0），断言必红；
//  2. 降级可见（B/C 测试2）：重建安装的新投影丢了 FoldRangeRecords 且旧 state
//     有 → 日志含 fold_ranges_degraded（旧记录条数+会话路径）；破坏即红=无打点
//     时断言必红；
//  3. 对偶守卫：真增长折叠（covered 变化）仍按设计发新额度（继承不得变成无条件
//     携带）；记录被正常继承时不打降级日志（打点不得误报）。

// captureDefaultLogTL2042 swaps the default slog logger for a text-handler
// buffer and returns a reader. Restored via t.Cleanup.
func captureDefaultLogTL2042(t *testing.T) func() string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() string { return buf.String() }
}

// gatedRecorderTL2042 behaves like the 813 recorder provider but blocks the
// FIRST summarizer call until the test releases it, so the test can mutate
// session state deterministically between the rebuild episode's round start
// and its commit.
type gatedRecorderTL2042 struct {
	mu       sync.Mutex
	requests int
	gated    bool
	entered  chan struct{}
	release  chan struct{}
}

func (p *gatedRecorderTL2042) Name() string { return "gated-tl2042" }

func (p *gatedRecorderTL2042) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return provider.ContextBudgetPolicy{
		WindowMode: provider.ContextWindowShared, AutoOutputTokens: 8192,
		MaxOutputTokens: 8192, LimitMode: provider.OutputLimitOmitWhenSafe,
	}
}

func (p *gatedRecorderTL2042) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	p.requests++
	gate := !p.gated
	p.gated = true
	p.mu.Unlock()
	if gate {
		close(p.entered)
		<-p.release
	}
	ch := make(chan provider.Chunk, 2)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: "digest of the folded prefix"}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

// 测试1（刷额度复现+破坏即红）：真实折叠 → 有机 recall 记账 → body 丢弃（
// hash_mismatch fail-closed 的 preflight.go 形态：账本与 Generation 幸存）→
// 对同一 canonical 重建 → 断言账本未重置。tl2042 之前重建 commit 落全新
// state（无 Recall，Generation+1）→ 模型拿 fresh allowance，本测试红；
// 修复后同代重折（covered 复现 → covered prefix hash 相同）继承花费。
func TestTL2042RebuildPreservesRecallSpend(t *testing.T) {
	a := agentOverForceWindow(t, &fakeProvider{reply: "digest"}, foldableSessionOverForce(6), 6000)
	ctx := context.Background()
	if err := prepareContext(ctx, a, CompactionTriggerPressure); err != nil {
		t.Fatalf("first fold: %v", err)
	}
	a.sess.compactionMu.Lock()
	covered1 := a.sess.compactionState.Projection.CoveredCount
	a.sess.compactionMu.Unlock()
	if covered1 <= 0 {
		t.Fatalf("fixture: first fold installed nothing (covered=%d)", covered1)
	}

	// 有机记账：recall 惰性建账（tl2042 起同时盖上 covered hash 锚）。
	res, err := a.RecallContext(ctx, tool.RecallRequest{Positions: []int{1}})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	a.sess.compactionMu.Lock()
	spentBefore := a.sess.compactionState.Recall.SpentTokens
	a.sess.compactionMu.Unlock()
	if spentBefore <= 0 || spentBefore != res.Tokens {
		t.Fatalf("fixture: ledger not charged (spent=%d res.Tokens=%d)", spentBefore, res.Tokens)
	}

	// 丢弃投影体（保留账本与 Generation）——即 preflight 首载校验失败路径
	// st.Projection = ContextProjection{} 的进程内同形态——随后重建。
	a.sess.compactionMu.Lock()
	a.sess.compactionState.Projection = ContextProjection{}
	a.sess.compactionMu.Unlock()
	if err := prepareContext(ctx, a, CompactionTriggerPressure); err != nil {
		t.Fatalf("rebuild fold: %v", err)
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	st := a.sess.compactionState
	if st.Projection.CoveredCount != covered1 {
		t.Fatalf("fixture: rebuild covered %d != first fold covered %d — the anchor comparison needs the same folded region", st.Projection.CoveredCount, covered1)
	}
	// THE 断言（tl2042 前：fresh allowance，刷额度实锤）。
	if st.Recall == nil || st.Recall.Generation != st.Generation || st.Recall.SpentTokens != spentBefore {
		t.Fatalf("rebuild handed the model a fresh recall allowance: ledger=%+v, want generation=%d spent=%d preserved",
			st.Recall, st.Generation, spentBefore)
	}
	// 继承账本的锚必须重盖到新折的 covered hash（账本始终描述「当前折叠域」）。
	if st.Recall.FoldAnchor == "" || st.Recall.FoldAnchor != st.Projection.CoveredPrefixHash {
		t.Fatalf("carried ledger anchor %q must re-key to the rebuilt fold's covered hash %q",
			st.Recall.FoldAnchor, st.Projection.CoveredPrefixHash)
	}
}

// 对偶守卫（A 段不越界）：真增长折叠（覆盖更多 canonical → covered hash 变化）
// 仍按「每代新额度」设计发新账本——继承只允许命中同代重折，不得变成无条件携带。
func TestTL2042GrowthFoldStartsFreshRecallBudget(t *testing.T) {
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "system stays"},
		{Role: provider.RoleUser, Content: "old request one"},
		{Role: provider.RoleAssistant, Content: "old answer one"},
		{Role: provider.RoleUser, Content: "old request two"},
		{Role: provider.RoleAssistant, Content: "old answer two"},
		{Role: provider.RoleUser, Content: "live request"},
	}}
	a := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	canonical, version := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		Generation:        4,
		TranscriptVersion: version,
		Recall:            &RecallLedger{Generation: 4, SpentTokens: 777, FoldAnchor: "stale-anchor-of-the-old-fold"},
		Projection: ContextProjection{
			Messages:          []provider.Message{formatSummaryMessage(SummaryKindFull, "old digest")},
			CoveredCount:      3,
			CoveredPrefixHash: "stale-anchor-of-the-old-fold",
			ProjectionVersion: 2,
		},
	}
	a.sess.compactionMu.Unlock()

	// 增长折叠：covered 3 → 4，新 covered hash 必然不等于旧账本锚。
	if _, err := a.commitSummaryProjection(summaryProjectionCommit{
		canonical: canonical, projected: []provider.Message{formatSummaryMessage(SummaryKindFull, "new digest")},
		transcriptVersion: version, projectionVersion: 2, generation: 4,
		trigger: CompactionTriggerManual, summary: "new digest", inputHash: "ih", outputHash: "oh",
		sourceTokens: 100, projectionTokens: 50, covered: 4,
	}); err != nil {
		t.Fatalf("growth fold commit: %v", err)
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	st := a.sess.compactionState
	if st.Generation != 5 {
		t.Fatalf("fixture: growth fold must bump the generation, got %d", st.Generation)
	}
	if st.Recall != nil {
		t.Fatalf("growth fold must start a fresh per-generation budget, got carried ledger %+v", st.Recall)
	}
}

// 测试2（降级可见+破坏即红）：带 FoldRangeRecords 的 state → 重建 episode 进行中
// 登记被丢弃（lineage 重置/未来继承破洞的形态）→ 新投影安装时旧有新无 →
// 日志含 fold_ranges_degraded（旧记录条数+会话路径）。tl2042 之前无打点，必红。
func TestTL2042FoldRangesDegradedLogged(t *testing.T) {
	readLog := captureDefaultLogTL2042(t)
	gated := &gatedRecorderTL2042{entered: make(chan struct{}), release: make(chan struct{})}
	a := agentOverForceWindow(t, gated, foldableSessionOverForce(6), 6000)
	sessionPath := filepath.Join(t.TempDir(), "session.jsonl")
	a.SetSessionPath(sessionPath)
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{
		SchemaVersion: compactionStateSchemaCurrent,
		FoldRanges: []FoldRangeRecord{
			{NoteHash: "n1", RefStart: 2, RefEnd: 3, CanonicalStart: 2},
			{NoteHash: "n2", RefStart: 4, RefEnd: 5, CanonicalStart: 4},
		},
	}
	a.sess.compactionMu.Unlock()

	a.kickProjectionRebuild("tl2042_degraded_test")
	// 确定性中途丢弃：episode 协程已进入摘要请求，此刻清登记（模拟 lineage
	// 重置/继承破洞），放行后重建 commit 继承到空日志 → 安装时旧有新无。
	<-gated.entered
	a.sess.compactionMu.Lock()
	a.sess.compactionState.FoldRanges = nil
	a.sess.compactionMu.Unlock()
	close(gated.release)

	if !waitForProjection(t, a) {
		t.Fatal("fixture: rebuild episode did not install a projection")
	}
	out := readLog()
	if !strings.Contains(out, "fold_ranges_degraded") {
		t.Fatalf("fold_ranges_degraded not logged after a rebuild lost the registration:\n%s", out)
	}
	if !strings.Contains(out, "old_records=2") {
		t.Fatalf("fold_ranges_degraded log missing the old record count:\n%s", out)
	}
	if !strings.Contains(out, "session="+sessionPath) {
		t.Fatalf("fold_ranges_degraded log missing the session path %q:\n%s", sessionPath, out)
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	if n := len(a.sess.compactionState.FoldRanges); n != 0 {
		t.Fatalf("fixture: the discarded registration must stay lost, got %d records", n)
	}
}

// 对偶守卫（B 段不误报）：登记被正常继承的重建（tl2007 携带完好）不得打
// fold_ranges_degraded——打点是继承破洞的绊线，不是常规事件。
func TestTL2042FoldRangesCarriedNotDegraded(t *testing.T) {
	readLog := captureDefaultLogTL2042(t)
	a := agentOverForceWindow(t, &fakeProvider{reply: "digest"}, foldableSessionOverForce(6), 6000)
	a.SetSessionPath(filepath.Join(t.TempDir(), "carried.jsonl"))
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{
		SchemaVersion: compactionStateSchemaCurrent,
		FoldRanges:    []FoldRangeRecord{{NoteHash: "n1", RefStart: 2, RefEnd: 3, CanonicalStart: 2}},
	}
	a.sess.compactionMu.Unlock()

	a.kickProjectionRebuild("tl2042_carried_test")
	if !waitForProjection(t, a) {
		t.Fatal("fixture: rebuild episode did not install a projection")
	}
	a.sess.compactionMu.Lock()
	n := len(a.sess.compactionState.FoldRanges)
	a.sess.compactionMu.Unlock()
	if n != 1 {
		t.Fatalf("tl2007 carry regressed: %d records survive the rebuild, want 1", n)
	}
	if out := readLog(); strings.Contains(out, "fold_ranges_degraded") {
		t.Fatalf("false-positive fold_ranges_degraded on a carried rebuild:\n%s", out)
	}
}
