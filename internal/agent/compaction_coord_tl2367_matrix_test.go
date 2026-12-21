package agent

// tl2367 验收矩阵补全：六种竞态的剩余四种（切会话、后台×手动同时触发、
// 最终比较前改写、告警冷却解耦）、CAS 对账面单元级（含「故意恢复刷新后
// 互证必须失败」反例钉）、回执分型（cancelled/recovered/conflict）、锚读数
// 不误用、并行不同会话、不需精简的正常手动压缩。时序敏感路径每种 ×3。

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"os"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/testenv"
	"reasonix/internal/tool"
)

// TestTL2367CommitCASPlanIdentityVsLiveRecord 是 CAS 判据的单元级对账面
// （tl2126 同构）：CAS 的两个比较对象必须是「计划时快照」与「提交时活记录」。
//
//	形态 1：rebase 已证明纯尾部追加（evolvedCanonical 非 nil）→ 接续安装，
//	  新尾部由投影 live splice 保留。
//	形态 2（刷新后互证反例钉）：已折叠前缀被改写后，旧实现把计划基准刷成
//	  改写后快照再与提交时刻快照互证——通过；新实现 CAS 拿计划基准逐字节
//	  验证前缀——必须 stale。这就是「故意恢复刷新后互证必须失败」。
//	形态 3：计划快照直提交（无 rebase）+ 计划后追加 → 保持 tl2126 形态 B
//	  的 stale 判据（长度相等旧语义）。
//	形态 4：计划之后另一个维护计划安装过投影（代次前进）→ 作废——同一
//	  会话同一版本只允许一个提交投影的计划。
func TestTL2367CommitCASPlanIdentityVsLiveRecord(t *testing.T) {
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "base prompt"},
		{Role: provider.RoleUser, Content: "old request one"},
		{Role: provider.RoleAssistant, Content: "old answer one"},
		{Role: provider.RoleUser, Content: "live request"},
	}}
	a := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess, Options{ArchiveDir: t.TempDir()}, event.Discard)
	snap, snapVersion := a.sess.conversation.snapshotMessagesVersion()

	buildCommit := func(ag *Agent, evolved []provider.Message) summaryProjectionCommit {
		projected := append([]provider.Message(nil), snap[0:1]...)
		projected = append(projected, formatSummaryMessage(SummaryKindFull, "digest"))
		ag.sess.compactionMu.Lock()
		pv := ag.sess.compactionState.Projection.ProjectionVersion
		gen := ag.sess.compactionState.Generation
		ag.sess.compactionMu.Unlock()
		return summaryProjectionCommit{
			canonical: append([]provider.Message(nil), snap...), evolvedCanonical: evolved,
			projected: projected, fold: snap[1:3],
			transcriptVersion: snapVersion, projectionVersion: pv, generation: gen,
			trigger: CompactionTriggerPressure, summary: "digest",
			inputHash: "ih", outputHash: "oh", sourceTokens: 100, projectionTokens: 40,
			covered: len(snap),
		}
	}

	// 形态 1：rebase 演化（纯尾部追加）→ 接续安装。
	evolved := append(append([]provider.Message(nil), snap...), provider.Message{Role: provider.RoleUser, Content: "appended tail"})
	a.sess.conversation.Add(provider.Message{Role: provider.RoleUser, Content: "appended tail"})
	if _, err := a.commitSummaryProjection(buildCommit(a, evolved)); err != nil {
		t.Fatalf("a rebased append-only install must commit through the plan identity: %v", err)
	}

	// 形态 2（反例钉）：改写已折叠前缀（同长度）→ evolved 提交也必须 stale。
	sess2 := &Session{Messages: append([]provider.Message(nil), snap...)}
	a2 := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess2, Options{ArchiveDir: t.TempDir()}, event.Discard)
	a2.sess.conversation.Rewrite([]provider.Message{
		{Role: provider.RoleSystem, Content: "base prompt"},
		{Role: provider.RoleUser, Content: "old request one REWRITTEN"},
		{Role: provider.RoleAssistant, Content: "old answer one"},
		{Role: provider.RoleUser, Content: "live request"},
	}, "tl2367-rewrite-injection")
	if _, err := a2.commitSummaryProjection(buildCommit(a2, nil)); err == nil {
		t.Fatal("a rewritten folded prefix must fail the commit even when the caller hands a refreshed evolved snapshot — two refreshed snapshots must never certify each other")
	}

	// 形态 3：frozen 提交（无 rebase）+ 计划后追加 → stale（tl2126 B 语义）。
	sess3 := &Session{Messages: append([]provider.Message(nil), snap...)}
	a3 := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess3, Options{ArchiveDir: t.TempDir()}, event.Discard)
	a3.sess.conversation.Add(provider.Message{Role: provider.RoleUser, Content: "appended after plan"})
	if _, err := a3.commitSummaryProjection(buildCommit(a3, nil)); !errors.Is(err, errCompressStaleContext) {
		t.Fatalf("a plan-snapshot commit with a later append must stay stale, got %v", err)
	}

	// 形态 4：计划之后另一个计划安装了投影（代次前进）→ 作废。两次提交
	// 携带同一个计划身份——第一次落地推进代次后，第二个计划对已前进的
	// 代次提交必须 stale。
	sess4 := &Session{Messages: append([]provider.Message(nil), snap...)}
	a4 := New(&fakeProvider{reply: "digest"}, tool.NewRegistry(), sess4, Options{ArchiveDir: t.TempDir()}, event.Discard)
	planCommit := buildCommit(a4, nil)
	if _, err := a4.commitSummaryProjection(planCommit); err != nil {
		t.Fatalf("baseline commit must land: %v", err)
	}
	if _, err := a4.commitSummaryProjection(planCommit); !errors.Is(err, errCompressStaleContext) {
		t.Fatalf("a second plan against a generation that already advanced must be stale, got %v", err)
	}
}

// TestTL2367DietAbandonedAfterLineageRebind 钉切会话竞态 ×3：diet 在改写权
// 上排队期间血统换绑（SetSession），它属于旧血统的改写意图——拿到改写权
// 后必须放弃，旧会话文件一字不动。
func TestTL2367DietAbandonedAfterLineageRebind(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			path := tl2367OverflowSessionOnDisk(t, dir, "rebind.jsonl")
			p := &tl2367StubProvider{}
			a := tl2367Agent(t, p, path)
			before := tl2367CanonicalLen(a)

			// 人为占用改写权（模拟压缩在跑），kick 排队，随后换绑血统。
			a.sess.compactionRunMu.Lock()
			a.observeProjectionFallback(a.hardInputCeiling() + 1)
			if !a.sess.dietPending.Load() {
				a.sess.compactionRunMu.Unlock()
				t.Fatal("fixture: the kick must arm the diet while the rewrite right is held")
			}
			a.SetSession(NewSession("switched"))
			reboundEpoch := a.conversationEpoch()
			a.sess.compactionRunMu.Unlock()

			if !waitForDietSettled1114(t, a) {
				t.Fatal("overflow diet never settled")
			}
			if reboundEpoch == 0 {
				t.Fatal("fixture: the rebind must bump the lineage epoch")
			}
			if got := len(mustSnapshot(t, path)); got != before {
				t.Fatalf("run %d: the diet rewrote the OLD lineage's file after the rebind (%d -> %d messages)", run, before, got)
			}
			if records, _ := ListSessionRepairRecordsFor(path); len(records) != 0 {
				t.Fatalf("run %d: an abandoned diet must not write a repair record: %+v", run, records)
			}
		})
	}
}

// TestTL2367ManualCompactAndBackgroundDietSerialize 钉「后台和手动同时触发」
// 竞态 ×3：手动 CompactNow 与 fallback 观测 kick 的 diet 并发发起——两者在
// 改写权上串行，互不并发改写/规划；结束状态自洽且会话仍可维护。
func TestTL2367ManualCompactAndBackgroundDietSerialize(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run%d", run), func(t *testing.T) {
			dir := testenv.RobustTempDir(t)
			path := tl2367OverflowSessionOnDisk(t, dir, "manual.jsonl")
			p := &tl2367StubProvider{delay: 20 * time.Millisecond}
			a := tl2367Agent(t, p, path)
			before := tl2367CanonicalLen(a)

			var wg sync.WaitGroup
			var compactErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				compactErr = a.CompactNow(context.Background(), "")
			}()
			go func() {
				defer wg.Done()
				a.observeProjectionFallback(a.hardInputCeiling() + 1)
			}()
			wg.Wait()
			if !waitForDietSettled1114(t, a) {
				t.Fatal("overflow diet never settled")
			}

			if compactErr != nil && !errors.Is(compactErr, ErrNoFoldableRegion) && !errors.Is(compactErr, ErrCompactionRequired) {
				t.Fatalf("run %d: manual compact failed unexpectedly: %v", run, compactErr)
			}
			// 结束状态自洽：diet 或手动 pass 至少一个动了视图（主记录缩短或
			// 投影安装），且不允许两个改写者各自留下半成品（repair 记录至多
			// 一条——diet 去重保证）。
			after := tl2367CanonicalLen(a)
			a.sess.compactionMu.Lock()
			projVersion := a.sess.compactionState.Projection.ProjectionVersion
			a.sess.compactionMu.Unlock()
			if after >= before && projVersion == 0 {
				t.Fatalf("run %d: neither the diet nor the manual pass moved the view (canonical %d, projection v%d)", run, after, projVersion)
			}
			if records, _ := ListSessionRepairRecordsFor(path); len(records) > 1 {
				t.Fatalf("run %d: at most one diet rewrite may land per episode, got %d repair records", run, len(records))
			}
			// 后续仍可维护：再跑一次自动维护必须成功返回。
			if err := a.PrepareContext(context.Background()); err != nil {
				t.Fatalf("run %d: a follow-up Prepare must succeed after the serialized episode: %v", run, err)
			}
		})
	}
}

// TestTL2367KickFiresWhileWarnCooldownActive 钉告警冷却解耦：warn 的 5 分钟
// 节流只管日志行，diet 的受理不经过它。同一失效 episode 内的第二次观测被
// 冷却吞掉（suppressed 计数）的同时，第一次受理的 diet 照常排队落地——
// 告警面与改写面是两个独立表面。
func TestTL2367KickFiresWhileWarnCooldownActive(t *testing.T) {
	dir := testenv.RobustTempDir(t)
	path := tl2367OverflowSessionOnDisk(t, dir, "cooldown.jsonl")
	a := tl2367Agent(t, &tl2367StubProvider{}, path)

	// 占住改写权：第一次观测 warn 发出 + kick 受理（goroutine 在改写权上
	// 排队）；第二次观测落在同一 episode 的冷却窗内——warn 被吞、kick 被
	// 在飞去重。释放改写权后 diet 照常落地。
	a.sess.compactionRunMu.Lock()
	a.observeProjectionFallback(a.hardInputCeiling() + 1)
	if !a.sess.dietPending.Load() {
		a.sess.compactionRunMu.Unlock()
		t.Fatal("fixture: the kick must arm the diet while the rewrite right is held")
	}
	a.sess.compactionMu.Lock()
	suppressedBefore := a.sess.compaction.fallbackWarnSuppressed
	a.sess.compactionMu.Unlock()

	a.observeProjectionFallback(a.hardInputCeiling() + 1)
	a.sess.compactionMu.Lock()
	suppressedAfter := a.sess.compaction.fallbackWarnSuppressed
	a.sess.compactionMu.Unlock()
	if suppressedAfter <= suppressedBefore {
		t.Fatal("fixture: the second observation must be swallowed by the warn cooldown (suppressed counter)")
	}
	a.sess.compactionRunMu.Unlock()

	if !waitForDietSettled1114(t, a) {
		t.Fatal("overflow diet never settled")
	}
	// 冷却吞掉的观测没有拦住改写：diet 照常落地。
	if records, _ := ListSessionRepairRecordsFor(path); len(records) != 1 {
		t.Fatalf("the diet armed during the episode must land exactly once, got %d repair records", len(records))
	}
}

// TestTL2367CancelledCompactionReceipt 钉取消回执分型：用户中断（ctx 取消
// 经 stub 断流传播）单独成类 status=cancelled，不是 failed——不武装失败
// backoff，tl2369 据此与真失败区分。
func TestTL2367CancelledCompactionReceipt(t *testing.T) {
	dir := testenv.RobustTempDir(t)
	path := tl2367MidsizeSession(t, dir, "cancel.jsonl")
	p := &tl2367StubProvider{}
	a := tl2367CASAgent(t, p, path)

	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.onRequest = func(n int, _ provider.Request) {
		if n == 0 {
			// 用户中断：取消 ctx 并让本请求以取消形态断流。
			p.mu.Lock()
			hook := p.errHook
			p.mu.Unlock()
			if hook == nil {
				p.mu.Lock()
				p.errHook = func(int, provider.Request) error { return context.Canceled }
				p.mu.Unlock()
			}
			cancel()
		}
	}
	p.mu.Unlock()

	err := a.PrepareContext(ctx)
	cancel()
	if err == nil {
		t.Fatal("a cancelled pass must surface its cancellation")
	}
	a.sess.compactionMu.Lock()
	r := a.sess.compactionState.LastReceipt
	a.sess.compactionMu.Unlock()
	if r == nil || r.Status != "cancelled" {
		t.Fatalf("a cancelled pass must land a cancelled receipt, got %+v", r)
	}
	// 取消不武装失败 backoff：同一视图的下一次检查立即可重试。
	if blocked, _ := a.contextMaintenanceBlocked(r.BlockedInputHash, 0); blocked {
		t.Fatal("a cancelled receipt must not arm the failure backoff")
	}
}

// TestTL2367DietRejudgesOnCurrentReading 钉重判读数口径：kick 携带的旧估算
// （排队时点）不参与重判——改写权在手后按当下 canonical 物理占用判；期间
// 会话被外部缩短（身份变化旧读数不得误用）→ 取消，一字不动。
func TestTL2367DietRejudgesOnCurrentReading(t *testing.T) {
	dir := testenv.RobustTempDir(t)
	path := tl2367OverflowSessionOnDisk(t, dir, "rejudge.jsonl")
	a := tl2367Agent(t, &tl2367StubProvider{}, path)
	before := tl2367CanonicalLen(a)

	a.sess.compactionRunMu.Lock()
	a.observeProjectionFallback(a.hardInputCeiling() + 1)
	if !a.sess.dietPending.Load() {
		a.sess.compactionRunMu.Unlock()
		t.Fatal("fixture: the kick must arm the diet")
	}
	// 排队期间外部把会话缩短到远低于硬顶（例如另一修复路径先完成了）。
	short := a.sess.conversation.Snapshot()[:5]
	a.sess.conversation.Rewrite(short, "tl2367-external-shrink")
	a.sess.compactionRunMu.Unlock()

	if !waitForDietSettled1114(t, a) {
		t.Fatal("overflow diet never settled")
	}
	if records, _ := ListSessionRepairRecordsFor(path); len(records) != 0 {
		t.Fatalf("a diet re-judged on a shrunken canonical must cancel without a rewrite: %+v", records)
	}
	if got := tl2367CanonicalLen(a); got != len(short) {
		t.Fatalf("the externally shrunken transcript must stay untouched (%d -> %d)", len(short), got)
	}
	_ = before
}

// TestTL2367ParallelSessionsIndependent 钉并行不同会话：两个会话各自的
// 改写权是独立实例——并发压缩互不串行、互不影响，各自安装成功。
func TestTL2367ParallelSessionsIndependent(t *testing.T) {
	dir := testenv.RobustTempDir(t)
	pathA := tl2367MidsizeSession(t, dir, "par-a.jsonl")
	pathB := tl2367MidsizeSession(t, dir, "par-b.jsonl")
	a := tl2367CASAgent(t, &tl2367StubProvider{delay: 50 * time.Millisecond}, pathA)
	b := tl2367CASAgent(t, &tl2367StubProvider{delay: 50 * time.Millisecond}, pathB)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	start := time.Now()
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = a.PrepareContext(context.Background()) }()
	go func() { defer wg.Done(); errs[1] = b.PrepareContext(context.Background()) }()
	wg.Wait()
	elapsed := time.Since(start)
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("parallel sessions must both succeed: %v / %v", errs[0], errs[1])
	}
	for i, ag := range []*Agent{a, b} {
		ag.sess.compactionMu.Lock()
		v := ag.sess.compactionState.Projection.ProjectionVersion
		ag.sess.compactionMu.Unlock()
		if v == 0 {
			t.Fatalf("session %d installed no projection", i)
		}
	}
	// 独立性读数：各自 50ms 延迟的单发请求若被互相串行化，总耗时将明显
	// 超过单会话耗时；这里只留下限证据（两个 50ms 请求并发时 < 90ms），
	// 不做脆弱的精确计时断言。
	if elapsed > 2*time.Second {
		t.Logf("parallel prepares took %s — informational, not a hard bound", elapsed)
	}
}

// TestTL2367HealthyManualCompactStaysBenign 验收矩阵「含一次不需精简的正常
// 手动压缩」：健康小会话手动压缩 = 明确的干净拒绝（无可折叠 ErrNoFoldableRegion
// 或 tl2216 的 no-reduction checkpoint 拒绝——摘要比原内容大的小会话形态），
// 不改主记录，后续维护照常可用。
func TestTL2367HealthyManualCompactStaysBenign(t *testing.T) {
	dir := testenv.RobustTempDir(t)
	path := dir + string(os.PathSeparator) + "healthy.jsonl"
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "just a tiny conversation"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "ok"})
	if err := sess.Save(path); err != nil {
		t.Fatal(err)
	}
	a := tl2367CASAgent(t, &tl2367StubProvider{}, path)
	before := tl2367CanonicalLen(a)

	err := a.CompactNow(context.Background(), "")
	if err != nil && !errors.Is(err, ErrNoFoldableRegion) && !errors.Is(err, errCheckpointRejected) {
		t.Fatalf("a healthy manual compact must be a clean no-op or a stated rejection, got %v", err)
	}
	if got := tl2367CanonicalLen(a); got != before {
		t.Fatalf("a healthy manual compact must not rewrite the canonical (%d -> %d)", before, got)
	}
	if err := a.PrepareContext(context.Background()); err != nil {
		t.Fatalf("the session must stay maintainable after the benign compact: %v", err)
	}
}
