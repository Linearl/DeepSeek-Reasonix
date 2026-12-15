package agent

// tl2216 R2 红证：包154 装机下「需求与计划」会话 20260927-020815 的现场四条
// 破坏即红中的 Go 侧两条（必拒候选不出 / checkpoint-rejected 判别与可观测）。
// 现场：cold cache 每 10 分钟 tick 一轮，fold plan fold_messages=1（视图 27
// 条、尾部预算把可折区压到 2 条，被折 1 条 ≈1030 tokens），摘要请求 full-send
// 64474 tokens 产出 4344-token digest，门卫拒 67126 >= 63812；拒绝走
// emitCompactionAborted——failureStreak 不涨（tl1669 熔断永不武装）、UI 零
// 失败痕迹、下一 tick 原样重烧（16:06/16:16/16:26 三轮实锤，每轮 ~60s）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// overWindowTinyFold builds the incident's shape: a cold-cache pass over a
// view whose foldable region the recent-tail budget has squeezed down to a
// sliver — the digest can only match or exceed the folded content, so the
// checkpoint candidate is rejected by construction and the whole summary
// request is a foregone spend. 130 small turns against a 60k window:
// recentTailBudget clamps to 9600, the view prices ≈17k (above the 16K arming
// floor compactNoViableSourceFloorTokens), so the fold region prices ≈7k —
// below summaryOutputBudget (8192, independent-window fake) but above the
// 400-token fold economics floor.
func overWindowTinyFold() *Session {
	s := foldFixture(32, 200)
	// A hefty system prefix pads the VIEW (it sits before head=1, never in the
	// fold region) so the view crosses the 16K arming floor while the FOLD
	// region stays the ≈7.7k sliver of small turns — the incident's exact
	// geometry (the foldable region squeezed to a doomed sliver).
	msgs := s.Messages
	msgs[0].Content = strings.Repeat("word ", 12000)
	return &Session{Messages: msgs}
}

// overWindowHealthyFold prices the fold region ABOVE the summary output
// budget (a fold worth attempting): when the digest still overshoots (calibration
// drift), the pre-spend gate lets it through and the checkpoint guard rejects —
// the rare shape the aborted-reason/streak/classify contract covers.
func overWindowHealthyFold() *Session {
	return foldFixture(20, 400)
}

func foldFixture(turns, words int) *Session {
	big := strings.Repeat("word ", words)
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "standing constraint: never change the public API"},
	}
	for range turns {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleAssistant, Content: big},
			provider.Message{Role: provider.RoleUser, Content: "continue"},
		)
	}
	return &Session{Messages: msgs}
}

// 红 3（B-1 必拒候选不出）：fold 区计费 tokens 连摘要输出预算都不到时，摘要
// 在最坏情形（吃满输出预算）必然 ≥ 被折内容——这次摘要请求注定白烧。折叠
// 计划产出后、发起摘要请求前必须判「本次无可行折叠」并跳过：零 provider
// 请求、零 CompactionStarted（候选预览根本没有机会画出）、无门卫拒绝。
func TestNoViableFoldDeclinedBeforeSummarySpend(t *testing.T) {
	prov := &fakeProvider{reply: "- kept: alpha constraint"}
	a := agentOverForceWindow(t, prov, overWindowTinyFold(), 60000)

	foldTokens := a.guardedSummaryInputTokens(foldRegionOf(a))
	budget := a.summaryOutputBudget()
	if foldTokens <= 0 || foldTokens >= budget {
		t.Fatalf("fixture fold = %d tokens against budget %d; the tiny-fold shape is not exercised", foldTokens, budget)
	}

	var started int
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionStarted {
			started++
		}
	})

	if err := a.CompactNowWithTrigger(context.Background(), "", CompactionTriggerColdCache); err != nil {
		// The ContextManager folds "declined with nothing installed" into the
		// ErrNoFoldableRegion face (the view is still above the threshold) —
		// the cold-cache loop parks on exactly that class (task 424), so the
		// decline re-arms only on new activity. What must NOT happen: a
		// doomed summary spend dressed up as a checkpoint rejection.
		if strings.Contains(err.Error(), "candidate would not reduce tokens") {
			t.Fatalf("no-viable fold surfaced as a checkpoint rejection = %v; the pre-spend gate must absorb it", err)
		}
		if !errors.Is(err, ErrNoFoldableRegion) {
			t.Fatalf("no-viable fold = %v, want the no-foldable-region face the cold-cache loop parks on", err)
		}
	}
	if len(prov.got) != 0 {
		t.Fatalf("summary request was dispatched for a fold (%d tokens) below the output budget (%d) — the doomed spend still happened; want zero provider requests", foldTokens, budget)
	}
	if started != 0 {
		t.Fatalf("CompactionStarted emitted %d times for a no-viable fold — the doomed candidate preview must never be drawn", started)
	}
	if streak := a.sess.compaction.failureStreak.Load(); streak != 0 {
		t.Fatalf("failure streak = %d after a pre-spend decline, want 0 (the guard must not have been reached)", streak)
	}
}

// 红 1（A/B-2 联动的 Go 半）：当折叠确实越过事前门、摘要请求烧掉后候选仍被
// 门卫拒绝（校准漂移等罕见形态），拒绝必须 ①以 aborted Done 携带可显示的
// reason（失败可见，不再是静默摘卡）②计入 failureStreak（tl1669 熔断的
// 计数语义——烧了请求的拒绝与烧了请求的失败同责）③错误链命中
// CompactionDeterministicallyRejected（冷缓存循环 park 的判据）。
func TestNoReductionRejectionCarriesReasonCountsStreakAndClassifies(t *testing.T) {
	// The digest overshoots: a 48k-char reply prices far above the ~9k-token
	// fold, so the checkpoint candidate grows the view and the guard rejects.
	prov := &fakeProvider{reply: strings.Repeat("digest fact ", 4000)}
	a := agentOverForceWindow(t, prov, overWindowHealthyFold(), 200000)

	var aborted []event.Compaction
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionDone && e.Compaction.Outcome == "aborted" {
			aborted = append(aborted, e.Compaction)
		}
	})

	err := a.CompactNowWithTrigger(context.Background(), "", CompactionTriggerColdCache)
	if err == nil || !strings.Contains(err.Error(), "candidate would not reduce tokens") {
		t.Fatalf("oversized digest = %v, want the checkpoint no-reduction rejection", err)
	}
	if len(aborted) != 1 {
		t.Fatalf("aborted Dones = %d, want exactly one", len(aborted))
	}
	if aborted[0].Reason == "" {
		t.Fatal("aborted Done reason = empty — the rejected candidate's preview was withdrawn with zero visible trace; want a display-safe reason")
	}
	if streak := a.sess.compaction.failureStreak.Load(); streak < 1 {
		t.Fatalf("failure streak = %d after a summary spend was rejected, want >= 1 (a burned request counts)", streak)
	}
	if !CompactionDeterministicallyRejected(err) {
		t.Fatalf("no-reduction rejection %v must classify as deterministically rejected (cold-cache park contract)", err)
	}
}
