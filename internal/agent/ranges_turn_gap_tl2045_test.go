package agent

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2045 (ranges 二期 F) 回合尾部时序验收。
//
// 本文件钉四条:
//  1. 时序生效(验收①):回合结束钩子触发折叠安装,且检测已迁出请求路径
//     (Prepare 低于触发线零折叠)——「请求前 11 秒阻塞」的机制面断言;
//  2. 消息先到不等折叠(验收④ 破坏即红对偶):真并发形态下,fold 在飞时
//     maintaining 不抬头(任务920 三族等待者不被 park)、写入漏斗立即落盘、
//     请求 Prepare 立即用当前视图返回——三断言任一缺失本用例即红;
//  3. 开关关:回合尾钩子不武装,下轮请求照常(零请求零折叠);
//  4. 计价落盘(验收⑤):ranges_gap_timing 两半读数进 compactmetrics sidecar。

// gapGateProvider:第一条请求(全量基线摘要)即时回复;其后请求(ranges 征询)
// 阻塞在 release 上直到测试放行——真并发在飞窗口的取证面。
type gapGateProvider struct {
	mu      sync.Mutex
	got     []provider.Request
	release chan struct{}
}

func (p *gapGateProvider) Name() string { return "gap-gate" }

func (p *gapGateProvider) ContextBudgetPolicy() provider.ContextBudgetPolicy {
	return provider.ContextBudgetPolicy{WindowMode: provider.ContextWindowIndependent}
}

func (p *gapGateProvider) Stream(_ context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	p.mu.Lock()
	p.got = append(p.got, req)
	first := len(p.got) == 1
	p.mu.Unlock()
	ch := make(chan provider.Chunk, 2)
	if first {
		// 全量基线摘要:即时放行。
		ch <- provider.Chunk{Type: provider.ChunkText, Text: strings.Repeat("D", 30000)}
		ch <- provider.Chunk{Type: provider.ChunkDone}
		close(ch)
		return ch, nil
	}
	<-p.release // ranges 征询:阻塞到测试释放(在飞窗口)
	ch <- provider.Chunk{Type: provider.ChunkText, Text: "FOLD\n- " + strings.Repeat("n", 600) + " #1"}
	ch <- provider.Chunk{Type: provider.ChunkDone}
	close(ch)
	return ch, nil
}

func (p *gapGateProvider) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.got)
}

func waitForRangesGap(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// rangesGapFoldMaintenanceForTest 把生产时序分工搬进既有测试驱动面:回合尾
// gap 通道(presented 同步形态,返回即已安装/已 decline)管低于触发线的
// ranges 检测,其余(above-trigger 全量道)仍归 PrepareContext——tl2045 之前
// 这两类都从 PrepareContext 进,检测点迁移后驱动面跟着搬,断言全部原样。
func rangesGapFoldMaintenanceForTest(t *testing.T, a *Agent) bool {
	t.Helper()
	return a.rangesFoldAtTurnGapSync("test")
}

// 验收①(时序生效 + 检测点迁移):回合尾清零回合标志后钩子触发安装;安装
// 之后请求路径的 Prepare 低于触发线零折叠(检测确实不在 prepareOnce 了);
// 再补一次钩子因 below-delta 不再折(delta 门在 gap 通道同样生效)。
func TestRangesGapFoldRunsAtTurnEndAndRequestPathStaysFoldFree(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),
		"FOLD\n- " + strings.Repeat("n", 600) + " #1",
	}}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)

	// 回合结束形态:defer 链先清零回合标志,再跑回合尾钩子(注册顺序保证,
	// 见 agent.go tl2045 注册点);此处按同一时序模拟。
	a.activeTurnCreatedAt.Store(1720000000000)
	a.activeTurnCreatedAt.Store(0)
	a.rangesFoldAtTurnGap("turn-end")
	waitForRangesGap(t, "gap fold install at turn end", func() bool {
		return a.rangesFoldIndex.Load() == 1
	})
	if got := countRangesSummaries(a.modelVisibleMessages()); got != 2 {
		t.Fatalf("summaries after gap fold = %d, want 2 (digest + ranges note)", got)
	}
	if a.rangesGapFoldInstalledAt.Load() == 0 {
		t.Fatal("gap fold installed without leaving the pricing stamp (rangesGapFoldInstalledAt)")
	}
	// 检测点迁移的机制面:请求路径的 Prepare 低于触发线不得再折叠。
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("request-path Prepare: %v", err)
	}
	if a.rangesFoldIndex.Load() != 1 {
		t.Fatalf("request-path Prepare folded (index=%d): detection did not move out of prepareOnce", a.rangesFoldIndex.Load())
	}
	// 回合尾钩子再跑:增量已折空(below-delta),不再折(检测照常 armed,事务在
	// below-delta 门 decline,不发模型请求——与旧请求路径同构)。
	a.rangesFoldAtTurnGap("turn-end-again")
	time.Sleep(200 * time.Millisecond) // 给误折叠留暴露窗口
	if a.rangesFoldIndex.Load() != 1 {
		t.Fatalf("second gap hook folded again (index=%d): below-delta gate missing in the gap lane", a.rangesFoldIndex.Load())
	}
	if got := len(prov.requests()); got != 2 {
		t.Fatalf("second gap hook made model calls (%d total): decline must cost zero requests", got)
	}
}

// 验收④(破坏即红对偶,真并发形态):fold 在飞时——
//   - maintaining 不抬头(若抬头,本用例的写入与 Prepare 断言即红:任务920
//     三族等待者的语义就是「等 maintaining settle」);
//   - 用户消息写入漏斗立即落盘(不等折叠);
//   - 请求 Prepare 立即用当前视图返回(不排队等锁,响应里没有折叠笔记);
//   - 释放后在飞 fold 照常安装,迟到的消息逐字存活(rebase 头吸收 canonical
//     追加,tl2017 机制)。
func TestRangesGapFoldYieldsToArrivingMessageAndRequest(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &gapGateProvider{release: make(chan struct{})}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	a.activeTurnCreatedAt.Store(0)
	a.rangesFoldAtTurnGap("turn-end")
	waitForRangesGap(t, "gap fold to reach the consult request", func() bool {
		return a.rangesInternalTurn.Load() && prov.requestCount() >= 2
	})
	if a.CompactionInFlight() {
		t.Fatal("gap fold raised the maintaining counter — the 任务920 admission/write/steer waiters would park the next user message behind idle-window work (11s block relocated, not removed)")
	}
	// 写入漏斗:迟到的用户消息必须立即落盘,不等折叠。
	writeDone := make(chan struct{})
	go func() {
		a.appendTurnMessage(context.Background(), provider.Message{Role: provider.RoleUser, Content: "late arrival marker"})
		close(writeDone)
	}()
	select {
	case <-writeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("user message write queued behind the in-flight gap fold (消息先到不等折叠 broken)")
	}
	// 请求面:Prepare 必须立即用当前视图返回,不带折叠笔记。
	type prepared struct {
		msgs []provider.Message
		err  error
	}
	prepCh := make(chan prepared, 1)
	go func() {
		out, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure})
		prepCh <- prepared{out.Messages, err}
	}()
	select {
	case res := <-prepCh:
		if res.err != nil {
			t.Fatalf("request-path Prepare during gap fold: %v", res.err)
		}
		for _, m := range res.msgs {
			if isCompactionSummary(m) && strings.Contains(m.Content, "nnn") {
				t.Fatal("request served a view that already contains the in-flight fold note (expected the pre-fold current view)")
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request-path Prepare queued behind the in-flight gap fold (消息先到不等折叠 broken)")
	}
	// 释放征询:fold 照常安装;迟到消息逐字存活。
	close(prov.release)
	waitForRangesGap(t, "gap fold install after release", func() bool {
		return a.rangesFoldIndex.Load() == 1
	})
	viewText := viewInputText(a.modelVisibleMessages())
	if !strings.Contains(viewText, "late arrival marker") {
		t.Fatal("the message that landed mid-fold was lost from the view (rebase head must absorb canonical appends)")
	}
}

// 验收④ 场景 A:开关关 → 回合尾钩子不武装(零请求零折叠),下轮请求照常
// 用当前视图发出。
func TestRangesGapFoldSwitchOffLeavesRequestAlone(t *testing.T) {
	isolateRangesConfig(t, false)
	prov := &rangesScriptProvider{replies: []string{strings.Repeat("D", 30000)}}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	a.activeTurnCreatedAt.Store(0)
	if a.rangesFoldAtTurnGapSync("turn-end") {
		t.Fatal("gap hook armed while the ranges switch is off")
	}
	a.rangesFoldAtTurnGap("turn-end") // async form must also stay unarmed
	if _, err := a.contextManager().Prepare(context.Background(), ContextPreparePolicy{Trigger: CompactionTriggerPressure}); err != nil {
		t.Fatalf("request-path Prepare: %v", err)
	}
	if a.rangesFoldIndex.Load() != 0 || len(prov.requests()) != 1 {
		t.Fatalf("switch off: index=%d requests=%d, want 0 folds and only the baseline digest", a.rangesFoldIndex.Load(), len(prov.requests()))
	}
}

// 验收⑤(计价):install 行(相对回合尾时延+撞车标记)与 next_turn_start 行
// (相对安装点时延)落 compactmetrics sidecar。
func TestRangesGapFoldTimingMetricsRecorded(t *testing.T) {
	isolateRangesConfig(t, true)
	prov := &rangesScriptProvider{replies: []string{
		strings.Repeat("D", 30000),
		"FOLD\n- " + strings.Repeat("n", 600) + " #1",
	}}
	sess := rangesSeedSession(40)
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 50_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	sessionPath := filepath.Join(t.TempDir(), "session.jsonl")
	a.sess.path = sessionPath
	if err := a.compact(context.Background(), CompactionTriggerManual, "", true); err != nil {
		t.Fatalf("baseline compact: %v", err)
	}
	addRangesDelta(sess, 2)
	a.activeTurnCreatedAt.Store(0)
	if !a.rangesFoldAtTurnGapSync("turn-end") {
		t.Fatal("gap hook did not arm on a foldable segment")
	}
	waitForRangesGap(t, "gap fold install", func() bool {
		return a.rangesFoldIndex.Load() == 1
	})
	recs, err := ListSessionCompactMetrics(sessionPath)
	if err != nil {
		t.Fatalf("read compactmetrics sidecar: %v", err)
	}
	var install *CompactMetricsRecord
	for i := range recs {
		if recs[i].Kind == compactMetricsKindRangesGapTiming && recs[i].RangesGapPhase == rangesGapPhaseInstall {
			install = &recs[i]
		}
	}
	if install == nil {
		t.Fatalf("no ranges_gap_timing install row; kinds: %v", compactMetricsKindsOf(recs))
	}
	if install.RangesGapLeadMs < 0 {
		t.Fatalf("install lead_ms = %d, want >= 0", install.RangesGapLeadMs)
	}
	if install.RangesGapFoldIdx != 1 {
		t.Fatalf("install fold_index = %d, want 1", install.RangesGapFoldIdx)
	}
	// 下一回合 start 半边:消费安装戳,补 lead 读数。
	a.recordRangesGapFoldTurnStart()
	recs, err = ListSessionCompactMetrics(sessionPath)
	if err != nil {
		t.Fatalf("re-read compactmetrics sidecar: %v", err)
	}
	var start *CompactMetricsRecord
	for i := range recs {
		if recs[i].Kind == compactMetricsKindRangesGapTiming && recs[i].RangesGapPhase == rangesGapPhaseNextTurnStart {
			start = &recs[i]
		}
	}
	if start == nil {
		t.Fatal("no ranges_gap_timing next_turn_start row after the turn-start pricing read")
	}
	// 戳一次性消费:再跑一次不得重复记账。
	a.recordRangesGapFoldTurnStart()
	recs, _ = ListSessionCompactMetrics(sessionPath)
	n := 0
	for i := range recs {
		if recs[i].Kind == compactMetricsKindRangesGapTiming && recs[i].RangesGapPhase == rangesGapPhaseNextTurnStart {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("next_turn_start rows = %d, want 1 (stamp must be consumed once)", n)
	}
}
