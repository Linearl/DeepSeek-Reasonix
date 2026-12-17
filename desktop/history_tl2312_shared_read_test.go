package main

import (
	"context"
	"sync"
	"testing"
	"time"

	dhist "reasonix/desktop/internal/desktop/history"
)

// tl2312 面②（报告 §5.2 后端行）验收：
//   1. 一轮空闲预取只补一页（全局最多一个猜测任务；旧世界一轮最多 4 页）；
//   2. 候选按读侧近期实际访问排序，无证据候选跳过（没有明确候选就不做推测读取）；
//   3. 同一路径+同一形状的并发冷读合并为一次底层读（在途单飞）；
//   4. 在途读发布后 warm 回写照旧，加入者拿到同一结果并记访问证据。

// ── 验收1（行为红，基线可编译）：一轮最多补一页 ────────────────────────────
//
// 三个冷候选、无任何访问证据：旧世界一轮最多 4 页（本例 3 个全暖）→ 红；
// 新世界无证据不做推测读取（0 页）且上限 1 → 绿。上限与跳过共用本断言。
func TestTl2312IdleRoundWarmsAtMostOne(t *testing.T) {
	root := t.TempDir()
	app := warmPageTestApp(t)
	tabs := make([]*WorkspaceTab, 0, 3)
	for _, name := range []string{"tl2312-a.jsonl", "tl2312-b.jsonl", "tl2312-c.jsonl"} {
		_, tab := warmPageTestSession(t, app, root, name, 20)
		tabs = append(tabs, tab)
	}
	app.mu.Lock()
	app.activeTabID = "some-other-tab"
	app.mu.Unlock()

	app.historyIdlePrefetchRound(context.Background())

	warmed := 0
	for _, tab := range tabs {
		if page := app.HistorySliceForTab(tab.ID, newWarmPageReq()); page.Source == "warm" {
			warmed++
		}
	}
	if warmed > historyIdlePrefetchMaxSessions {
		t.Fatalf("idle round must warm at most %d page(s) per round; warmed %d", historyIdlePrefetchMaxSessions, warmed)
	}
}

// ── 验收2+3+4（白盒，随实现落地）──────────────────────────────────────────

// 验收2：候选按近期实际访问排序、每轮只补最一页；无证据候选跳过。
func TestTl2312IdleRoundRanksByRecentAccess(t *testing.T) {
	root := t.TempDir()
	app := warmPageTestApp(t)
	_, tabOld := warmPageTestSession(t, app, root, "tl2312-old.jsonl", 20)
	_, tabNew := warmPageTestSession(t, app, root, "tl2312-new.jsonl", 20)
	pathOld, pathNew := tabOld.SessionPath, tabNew.SessionPath
	t.Cleanup(resetHistoryColdReadShare)
	resetHistoryColdReadShare()

	// 访问证据：old 先、new 后（new = 最近实际访问）。
	noteHistoryColdAccess(pathOld)
	time.Sleep(20 * time.Millisecond)
	noteHistoryColdAccess(pathNew)
	app.mu.Lock()
	app.activeTabID = "some-other-tab"
	app.mu.Unlock()

	app.historyIdlePrefetchRound(context.Background())

	if page := app.HistorySliceForTab(tabs_tabID(app, pathNew), newWarmPageReq()); page.Source != "warm" {
		t.Fatalf("the most recently accessed cold tab must be warmed first: source=%q err=%q", page.Source, page.Error)
	}
	if page := app.HistorySliceForTab(tabs_tabID(app, pathOld), newWarmPageReq()); page.Source == "warm" {
		t.Fatal("one round warms exactly one page — the older candidate waits for the next round")
	}

	// 下一轮补次新候选。
	app.historyIdlePrefetchRound(context.Background())
	if page := app.HistorySliceForTab(tabs_tabID(app, pathOld), newWarmPageReq()); page.Source != "warm" {
		t.Fatalf("the next round warms the remaining ranked candidate: source=%q err=%q", page.Source, page.Error)
	}
}

// 验收3+4：并发同形状冷读共用一次底层读；错误传播；warm 回写；访问证据。
func TestTl2312ColdReadShareJoinsInFlight(t *testing.T) {
	root := t.TempDir()
	app := warmPageTestApp(t)
	_, joinTab := warmPageTestSession(t, app, root, "tl2312-join.jsonl", 30)
	path := joinTab.SessionPath
	t.Cleanup(func() {
		dhist.ResetWarmPageCache(historyWarmPageCache)
		resetHistoryColdReadShare()
	})
	dhist.ResetWarmPageCache(historyWarmPageCache)
	resetHistoryColdReadShare()

	req := newWarmPageReq()
	reads := 0
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	read := func() (HistorySlice, error) {
		reads++
		entered <- struct{}{}
		<-release
		return app.coldHistorySliceRead(desktopSessionDir(root), path, req, newHistorySliceTrace("tl2312-join"))
	}

	const callers = 4
	results := make([]HistorySlice, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, e := app.coldHistorySliceShared(path, req, newHistorySliceTrace("tl2312-join"), read)
			results[i] = s
			errs[i] = e
		}(i)
	}
	// 等首个读者进入在途段；再给加入者落表（加入在途）留调度余地，然后放行。
	<-entered
	time.Sleep(150 * time.Millisecond)
	close(release)
	wg.Wait()

	if reads != 1 {
		t.Fatalf("concurrent same-shape cold reads must share ONE underlying read; got %d", reads)
	}
	joined := 0
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("caller %d must receive the shared result without error: %v", i, errs[i])
		}
		if results[i].Source == "cold-join" {
			joined++
		}
	}
	if joined != callers-1 {
		t.Fatalf("expected %d joiners marked cold-join; got %d", callers-1, joined)
	}
	if _, ok := lookupHistoryWarmPage(path, req); !ok {
		t.Fatal("the shared read must still populate the warm page cache")
	}
	if at, ok := historyRecentAccessFor(path); !ok || at.IsZero() {
		t.Fatal("a shared cold read must record recent-access evidence")
	}
}

// tabs_tabID 反查 tabID（测试辅助：按会话路径找注册的 tab）。
func tabs_tabID(app *App, sessionPath string) string {
	app.mu.RLock()
	defer app.mu.RUnlock()
	for _, tab := range app.tabs {
		if tab != nil && tab.SessionPath == sessionPath {
			return tab.ID
		}
	}
	return ""
}
