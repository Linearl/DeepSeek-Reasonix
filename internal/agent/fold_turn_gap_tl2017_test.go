// tl2017 B 腿测试——fold 安装延迟到回合间隙（源头错峰）。
//
// 破坏即红对照：
//   - TestFoldInstallParksDuringActiveTurnAndFlushesAtGap 的
//     「mid-stream projection version = 0」在修复前基线读 1（mid-stream
//     安装实锤）——摘掉 park 即红；
//   - TestFoldFlushRebasesAcrossTurnAppends 的「rebased flush version = 1」
//     在无 rebase 的 park 形态下读 0（计划时 CAS 输入被回合追加打失效）。
package agent

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

type foldGapSink struct {
	mu     sync.Mutex
	events []event.Event
}

func (s *foldGapSink) Emit(e event.Event) {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
}

func (s *foldGapSink) count(kind event.Kind) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.events {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

func newFoldGapAgent(t *testing.T, sink event.Sink) *Agent {
	t.Helper()
	prov := &fakeProvider{reply: "digest for the turn gap"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	return New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "ws", ModelRef: "p/m",
	}, sink)
}

func parkedFoldCount(a *Agent) int {
	a.parkedFoldsMu.Lock()
	defer a.parkedFoldsMu.Unlock()
	return len(a.parkedFolds)
}

// foldInstallDefersToTurnGap 触发面单位表：手动族 + model_ranges 是并发道
// （park 候选）；pressure/overflow/snip 是回合自身 Prepare 道（逐字节不动）。
func TestFoldInstallDefersToTurnGapTriggerTable(t *testing.T) {
	for _, trigger := range []string{CompactionTriggerManual, CompactionTriggerUI, CompactionTriggerSlash, CompactionTriggerServe, CompactionTriggerModelRanges} {
		if !foldInstallDefersToTurnGap(trigger) {
			t.Fatalf("trigger %q should defer to the turn gap", trigger)
		}
	}
	for _, trigger := range []string{CompactionTriggerPressure, CompactionTriggerOverflow, CompactionTriggerSnip, CompactionTriggerTool} {
		if foldInstallDefersToTurnGap(trigger) {
			t.Fatalf("trigger %q must install synchronously (Prepare 道逐字节不变)", trigger)
		}
	}
}

// B1 主钉（破坏即红）：活跃回合内手动压缩 → 安装 park（零 commit、零 done
// 事件、零阶梯打转）；回合间隙 flush → commit 落地 + done 事件补发。
func TestFoldInstallParksDuringActiveTurnAndFlushesAtGap(t *testing.T) {
	sink := &foldGapSink{}
	a := newFoldGapAgent(t, sink)
	a.activeTurnCreatedAt.Store(1234) // 流式回合进行中
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow (deferred path): %v", err)
	}
	if got := a.currentProjectionVersion(); got != 0 {
		t.Fatalf("mid-stream projection version = %d, want 0 (修复前基线=1, 破坏即红)", got)
	}
	if n := sink.count(event.CompactionDone); n != 0 {
		t.Fatalf("mid-stream CompactionDone events = %d, want 0 (终端事件必须随 flush 走)", n)
	}
	if n := sink.count(event.CompactionStarted); n != 1 {
		t.Fatalf("CompactionStarted events = %d, want 1 (阶梯在 deferred 上打转=红)", n)
	}
	if parked := parkedFoldCount(a); parked != 1 {
		t.Fatalf("parked folds = %d, want 1", parked)
	}
	// 回合间隙：flush 落地。
	a.flushParkedFoldInstalls("turn-end")
	if got := a.currentProjectionVersion(); got != 1 {
		t.Fatalf("flushed projection version = %d, want 1", got)
	}
	if n := sink.count(event.CompactionDone); n != 1 {
		t.Fatalf("post-flush CompactionDone events = %d, want 1", n)
	}
	if parked := parkedFoldCount(a); parked != 0 {
		t.Fatalf("parked folds after flush = %d, want 0", parked)
	}
}

// B2 对偶（健康路径不回退）：空闲（无活跃回合）时安装立即落地——基线行为
// 逐字节不变（对照 compact_commit_emit_test.go 的既有形态）。
func TestFoldInstallImmediateWhenIdle(t *testing.T) {
	sink := &foldGapSink{}
	a := newFoldGapAgent(t, sink)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow (idle path): %v", err)
	}
	if got := a.currentProjectionVersion(); got != 1 {
		t.Fatalf("idle projection version = %d, want 1 (空闲道必须立即安装)", got)
	}
	if n := sink.count(event.CompactionDone); n != 1 {
		t.Fatalf("idle CompactionDone events = %d, want 1", n)
	}
	if parked := parkedFoldCount(a); parked != 0 {
		t.Fatalf("idle parked folds = %d, want 0", parked)
	}
}

// B3 rebase 主钉：park 后回合继续写 canonical（追加 4 条），flush 时 rebase
// 到当前快照 → CAS 过、安装成功。无 rebase 时计划时 CAS 输入已失效 → version
// 停 0（红）。
func TestFoldFlushRebasesAcrossTurnAppends(t *testing.T) {
	sink := &foldGapSink{}
	a := newFoldGapAgent(t, sink)
	a.activeTurnCreatedAt.Store(5678)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow (deferred path): %v", err)
	}
	if got := a.currentProjectionVersion(); got != 0 {
		t.Fatalf("mid-stream projection version = %d, want 0", got)
	}
	// 回合的 canonical 写入（assistant/tool 结果照常落盘）。
	a.sess.conversation.AddBatch(
		provider.Message{Role: provider.RoleUser, Content: "one more question"},
		provider.Message{Role: provider.RoleAssistant, Content: strings.Repeat("tail work\n", 400)},
		provider.Message{Role: provider.RoleUser, Content: "and another"},
		provider.Message{Role: provider.RoleAssistant, Content: "done"},
	)
	a.flushParkedFoldInstalls("turn-end")
	if got := a.currentProjectionVersion(); got != 1 {
		t.Fatalf("rebased flush projection version = %d, want 1 (无 rebase 时 CAS 必败=0)", got)
	}
	if n := sink.count(event.CompactionDone); n != 1 {
		t.Fatalf("post-flush CompactionDone events = %d, want 1", n)
	}
	// 折叠区已装：视图应携带 projection（covered 生效）。
	a.sess.compactionMu.Lock()
	projectionMessages := len(a.sess.compactionState.Projection.Messages)
	a.sess.compactionMu.Unlock()
	if projectionMessages == 0 {
		t.Fatal("expected a non-empty installed projection after the rebase flush")
	}
}

// B4 会话切换丢弃：parked 条目在 flush 时核对 conversation 身份，不匹配即
// 丢弃（旧会话的 fold 不写进新会话；下一次压缩从新视图重规划）。
func TestFoldFlushDropsParkedInstallOfSwitchedSession(t *testing.T) {
	sink := &foldGapSink{}
	a := newFoldGapAgent(t, sink)
	commits := 0
	a.parkedFoldsMu.Lock()
	a.parkedFolds = append(a.parkedFolds, parkedFoldInstall{
		trigger:      CompactionTriggerManual,
		folded:       3,
		conversation: &Session{}, // 另一个会话的指针
		commit:       func() error { commits++; return nil },
	})
	a.parkedFoldsMu.Unlock()
	a.flushParkedFoldInstalls("turn-end")
	if commits != 0 {
		t.Fatalf("switched-session commit ran %d times, want 0 (身份核对丢弃)", commits)
	}
	if parked := parkedFoldCount(a); parked != 0 {
		t.Fatalf("parked folds after drop = %d, want 0", parked)
	}
}
