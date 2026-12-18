package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/provider"
)

// tl2309 空闲驱逐两道阻断测试（报告《会话内存优化-改进建议-20261217》§3）：
//
// ① 离开序号竞态：A 在 0 秒离开、中途回来、再离开——第 10 秒的**旧回调**必须
//    被最新离开序号废弃，第二次防抖窗独立生效。破坏即红：旧回调在第 10 秒
//    释放刚再离开 1 秒的 A。
//
// ② 在途保存屏障：等待在途快照超时而放弃驱逐时，控制器仍存活但路径已被
//    SetSessionPath("") 清掉（tl2127 persistenceDetached）——中止必须恢复
//    正常持久化，否则下一条消息的快照全部静默 no-op、重开即丢内容。
//    破坏即红：中止后路径仍为空 / 磁盘收不到新消息。

// tl2309ShortenTimings swaps both eviction timings for millisecond-scale
// fault injection and restores them via t.Cleanup. Sequential-only: the two
// tl2309 tests mutate these globals and must not run concurrently.
func tl2309ShortenTimings(t *testing.T, debounce, autosaveWait time.Duration) {
	t.Helper()
	oldDebounce, oldWait := historyTabEvictionDebounce, idleTabAutosaveWaitLimit
	historyTabEvictionDebounce = debounce
	idleTabAutosaveWaitLimit = autosaveWait
	t.Cleanup(func() {
		historyTabEvictionDebounce = oldDebounce
		idleTabAutosaveWaitLimit = oldWait
	})
}

// TestTL2309StaleLeaveCallbackMustNotEvict 走真实 kickTabEviction 时序复现
// 两连离开竞态：离开①武装的回调到期时，用户已「回来又再离开」——该回调
// 相对最新离开已过期，必须弃权；第二次离开的防抖窗独立走完并正常驱逐。
func TestTL2309StaleLeaveCallbackMustNotEvict(t *testing.T) {
	// Exercise the original two-leave race independently of machine headroom.
	oldRetention := historyTabEvictionRetention
	historyTabEvictionRetention = 0
	t.Cleanup(func() { historyTabEvictionRetention = oldRetention })
	const debounce = 150 * time.Millisecond
	tl2309ShortenTimings(t, debounce, debounce)

	path := tl1281SavedSession(t)
	tl1281OverwriteCheckpointGrows(t, path, 33)
	a, tab := tl1281EvictableTab(t, path)
	a.ctx = context.Background() // kickTabEviction 只在 Wails runtime 下武装
	a.activeTabID = "other_tab"  // 离开①（t≈0）：进入防抖窗

	a.kickTabEviction(tab.ID)

	time.Sleep(40 * time.Millisecond)
	a.activeTabID = tab.ID // t≈40ms：切回（防抖窗内的悔手期）
	time.Sleep(30 * time.Millisecond)
	a.activeTabID = "other_tab" // t≈70ms：再离开②——最新离开从此刻起算
	a.kickTabEviction(tab.ID)

	// t≈200ms：离开①的回调（t≈150ms 到期）已过期，必须弃权；离开②的回调
	// （t≈220ms 到期）还没到点。此刻控制器必须仍然在位。
	time.Sleep(130 * time.Millisecond)
	if tab.Ctrl == nil {
		t.Fatal("the stale leave-① callback must be discarded once a newer leave exists: it fired only ~80ms after the second leave, well inside the second debounce window")
	}

	// 离开②的防抖走完后，驱逐正常落地（第二次防抖生效，不是永久弃权）。
	deadline := time.Now().Add(3 * time.Second)
	for tab.Ctrl != nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if tab.Ctrl != nil {
		t.Fatal("the second leave's debounce must complete on its own: eviction must still land after the stale callback is discarded")
	}
	if tab.Ready {
		t.Fatal("an evicted tab must drop the ready state")
	}
}

// TestTL2309EvictionArmedIdentityGate 直测序号门（无时序依赖）：离开①武装的
// 身份在有更新离开后必须被弃权；最新武装照常驱逐。与时序测试互为补充——时序
// 测试证竞态现场，本测试钉死门判定本身。
func TestTL2309EvictionArmedIdentityGate(t *testing.T) {
	path := tl1281SavedSession(t)
	tl1281OverwriteCheckpointGrows(t, path, 33)
	a, tab := tl1281EvictableTab(t, path)
	a.activeTabID = "other_tab"

	armedTab, seq1, ok := a.armTabEviction(tab.ID)
	if !ok || armedTab != tab || seq1 == 0 {
		t.Fatal("fixture premise: arming must return the live tab and a fresh generation")
	}
	// 离开②武装更新的序号：离开①的回调即刻过期。
	_, seq2, ok := a.armTabEviction(tab.ID)
	if !ok || seq2 != seq1+1 {
		t.Fatalf("fixture premise: consecutive arms must bump the generation, got %d then %d", seq1, seq2)
	}

	a.mu.RLock()
	current := a.tabEvictionLeaveSeq[tab.ID]
	a.mu.RUnlock()
	if current != seq2 {
		t.Fatalf("fixture premise: latest leave seq = %d, want %d", current, seq2)
	}

	// 破坏即红①的对偶：过期回调（seq1）必须弃权，控制器保持原样。
	runIdleTabEviction(a, tab.ID, armedTab, seq1, tabRevisitPolicy{})
	if tab.Ctrl == nil {
		t.Fatal("a callback armed by an older leave must be discarded: the newer leave's debounce window is still running")
	}

	// 最新武装（seq2）照常驱逐。
	runIdleTabEviction(a, tab.ID, armedTab, seq2, tabRevisitPolicy{})
	if tab.Ctrl != nil {
		t.Fatal("the latest armed eviction must still land")
	}
}

// TestTL2309EvictionAbortMustRestorePersistence 注入一个不结束的在途保存
// （tab.Saving 恒真），把等待上限压到毫秒级逼出中止分支：驱逐放弃后控制器
// 留在服务，路径必须恢复绑定、下一条消息必须能落盘。
func TestTL2309EvictionAbortMustRestorePersistence(t *testing.T) {
	const wait = 150 * time.Millisecond
	tl2309ShortenTimings(t, wait, wait)

	path := tl1281SavedSession(t)
	tl1281OverwriteCheckpointGrows(t, path, 33)
	a, tab := tl1281EvictableTab(t, path)
	a.activeTabID = "other_tab"

	// 故障注入：快照循环永远「在保存」。awaitIdleTabAutosave 只读 Saving
	// 标志（真实语义=有一笔在途快照未落），此处恒真即等价于 >5s 的在途保存。
	tab.SaveMu.Lock()
	tab.Saving = true
	tab.SaveMu.Unlock()

	ctrl, ok := tab.Ctrl.(*control.Controller)
	if !ok {
		t.Fatal("fixture premise: the tab controller is a *control.Controller")
	}

	a.evictIdleTabRuntime(tab.ID)

	// 驱逐必须已放弃（控制器仍在位），且持久化必须回到普通态。
	if tab.Ctrl == nil {
		t.Fatal("fixture premise: eviction must abort while a save is in flight, leaving the controller alive")
	}
	if got := ctrl.SessionPath(); got != path {
		t.Fatalf("aborted eviction must restore the session binding: SessionPath = %q, want %q (tl2127 persistenceDetached must not linger on a live controller)", got, path)
	}

	// 验收③：中止后下一条消息可正常保存（磁盘证据，不只看路径字段）。
	tab.SaveMu.Lock()
	tab.Saving = false // 注入的在途保存落定
	tab.SaveMu.Unlock()
	draft := "tl2309 post-abort draft must persist"
	ctrl.Executor().Session().Add(provider.Message{Role: provider.RoleUser, Content: draft})
	if err := ctrl.Snapshot(); err != nil {
		t.Fatalf("post-abort snapshot: %v", err)
	}
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	// 保存面有两个权威落点：主 checkpoint 与事件追加日志（LoadSession 优先
	// 读后者）。任一收到中止后的新消息即算持久化恢复；两处皆无才是脱离态。
	eventsPath := strings.TrimSuffix(path, filepath.Ext(path)) + ".events.jsonl"
	eventsOnDisk, eventsErr := os.ReadFile(eventsPath)
	if eventsErr != nil {
		eventsOnDisk = nil
	}
	if !strings.Contains(string(onDisk), draft) && !strings.Contains(string(eventsOnDisk), draft) {
		t.Fatalf("the post-abort message must reach disk: a persistence-detached controller silently no-ops every later snapshot and the turn would be lost on reopen (checkpoint=%d bytes, events=%d bytes)",
			len(onDisk), len(eventsOnDisk))
	}
}
