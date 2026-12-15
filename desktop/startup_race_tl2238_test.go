package main

// tl2238 启动激活竞态根治（单一真相源化）破坏即红 + 验收测试。
//
// tl2235/包154（startup_race_tl153_test.go）用 provisional/authoritative +
// tabs:restored 广播压住了启动竞态的症状面；本件消灭双真相源本体：
//
//   ① 前端 localStorage remembered（task 126 遗留）不再作为激活 tab 的
//     可执行源——useController.activeTabFromBackend 的 remembered 分支随
//     后端 publish 前种子化而退役（读取删除，镜像写入一并退役）；
//   ② 后端 settleRestoredTabSkeleton 不再无条件执行 desktop-tabs.json
//     ActiveTab——恢复意图在 restorePersistedTabs 发布骨架前一次性种子进
//     activeTabID（seedRestoredActiveTabIntent），settle 只做有效性校验：
//     存活值（种子本身或恢复窗口内落地的用户点击）优先，仅当其指向不
//     存在的 tab 时才回退持久化意图 / ordered[0]。旧形态
//     `a.activeTabID = f.ActiveTab` 无条件覆盖 = 双写竞态的第二写者：
//     它把内存 activeTabID 和 desktop-tabs.json 一起回退掉并发的
//     SetActiveTab（tl2193 事故的持久化面同型）。
//
// 竞态注入形态：恢复窗口 = restorePersistedTabs 逐 tab 发布 → settle 之间。
// 窗口内用户点击经 SetActiveTab 本地路径落点是 `a.activeTabID = tabID`
// （binds_workspace.go，saveTabsWrite 同时落盘）。测试直接把 activeTabID
// 置为存活点击值来注入同一状态（SetActiveTab 全链装配——controller build /
// registry snapshot / 防抖 kick——不属本件测试面；tl153 同形 settle 直调）。
//
// 破坏即红①（R1，实操往返）：把 settleRestoredTabSkeleton 的校验条件改成
// 恒真（= 旧形态：无条件回退到 f.ActiveTab）→ 实测 2 红：
//   TestRestoreWindowUserClickSurvivesSettle
//     「activeTabID = "tab_a" after settle, want "tab_b" … old shape reverted
//     it to the persisted intent」（内存激活态被回退）
//   TestRestoreWindowUserClickSurvivesSettleAndPersistsAliveChoice
//     「desktop-tabs.json ActiveTab = "tab_a" after settle, want "tab_b"」
//     （持久化面被回退）
// 还原后 7/7 绿。同一跑里 tl2235 的三条既有守护
// （TestSettleRestoredTabSkeleton* / TestListTabsAfterSettle*）全绿——它们
// 对「settle 覆盖恢复窗口内的用户点击」是盲的，即任务书「症状压住、双真相源
// 仍在」的实证。
// 破坏即红②（R2，接线点，实操往返）：删除 restoreOrBuildTabs 里的
// seedRestoredActiveTabIntent 调用 → 实测 1 红：
//   TestRestoreSeedsActiveTabIntentBeforeSkeletonPublish
//     「restoreOrBuildTabs is missing the seed / publish / settle call
//     (seed=-1 …)」；还原后绿。同一跑里
// TestSeedRestoredActiveTabIntentPublishesBeforeSkeletons 仍绿——它直调
// seed 函数、不经 restoreOrBuildTabs，钉不了接线（本文件首版曾误写成它能，
// 已改正）。这是源码级顺序锚而非行为测试：restoreOrBuildTabs 含
// reapOrphanCodeGraph（按特征杀进程）等不可在单测里执行的副作用，全仓零
// 测试直调它，故照 tl1387_meta_model_hover_test.go 的先例在源码级钉先后。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	desktopremote "reasonix/desktop/internal/desktop/remote"
)

// tl2238EventRecorder 与 tl153EventRecorder 同形：互斥锁下记录 runtime 事件。
type tl2238EventRecorder struct {
	mu     sync.Mutex
	events []tl153CapturedEvent
}

func (r *tl2238EventRecorder) record(_ context.Context, name string, payload ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, tl153CapturedEvent{Name: name, Payload: append([]any(nil), payload...)})
}

func (r *tl2238EventRecorder) find(name string) *tl153CapturedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.events {
		if r.events[i].Name == name {
			evt := r.events[i]
			return &evt
		}
	}
	return nil
}

func tl2238WaitForTabsRestored(t *testing.T, rec *tl2238EventRecorder) *tl153CapturedEvent {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if evt := rec.find(tabsRestoredEvent); evt != nil {
			return evt
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("tabs:restored event not emitted within timeout")
	return nil
}

func tl2238NewApp() *App {
	return &App{
		registry:         desktopremote.NewRegistry(),
		tabs:             map[string]*WorkspaceTab{},
		detachedSessions: map[string]*WorkspaceTab{},
		tabOrder:         []string{},
	}
}

// TestRestoreWindowUserClickSurvivesSettle：恢复窗口内的用户点击（快切）
// 必须在 settle 中存活。desktop-tabs.json 的恢复意图（tab_a）已在发布前
// 种子进 activeTabID；窗口内用户点走 tab_b（SetActiveTab 已写内存+盘），
// settle 只校验存活值，不得用持久化意图回退它——内存激活态与 tabs:restored
// 广播都必须是 tab_b。破坏即红①的主对偶。
func TestRestoreWindowUserClickSurvivesSettle(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := tl2238NewApp()
	rec := &tl2238EventRecorder{}
	app.runtimeEvents.EmitFn = rec.record

	tabA := &WorkspaceTab{ID: "tab_a", WorkspaceRoot: t.TempDir()}
	tabB := &WorkspaceTab{ID: "tab_b", WorkspaceRoot: t.TempDir()}
	app.tabs["tab_a"] = tabA
	app.tabs["tab_b"] = tabB
	app.tabOrder = []string{"tab_b", "tab_a"}
	app.ctx = context.Background()

	// 恢复窗口：seed 已把 f.ActiveTab=tab_a 种进 activeTabID，用户此刻快切
	// 到 tab_b（SetActiveTab 落点形态；ordered[0] 也是 tab_b，与旧形态的
	// 「settle 无视点击回退 ordered[0]」可区分）。
	f := desktopTabsFile{ActiveTab: "tab_a"}
	app.seedRestoredActiveTabIntent(f)
	app.activeTabID = "tab_b" // 竞态注入：用户点击已落（见文件头注释）

	app.settleRestoredTabSkeleton(f, []*WorkspaceTab{tabA, tabB}, time.Now())

	if app.activeTabID != "tab_b" {
		t.Fatalf("activeTabID = %q after settle, want %q (live user click must survive; old shape reverted it to the persisted intent)", app.activeTabID, "tab_b")
	}
	evt := tl2238WaitForTabsRestored(t, rec)
	if len(evt.Payload) == 0 {
		t.Fatalf("tabs:restored emitted without payload")
	}
	payload, ok := evt.Payload[0].(TabsRestoredEvent)
	if !ok {
		t.Fatalf("tabs:restored payload type = %T, want TabsRestoredEvent", evt.Payload[0])
	}
	if payload.ActiveTabID != "tab_b" {
		t.Fatalf("tabs:restored activeTabId = %q, want %q (broadcast must carry the surviving live choice)", payload.ActiveTabID, "tab_b")
	}
}

// TestRestoreWindowUserClickSurvivesSettleAndPersistsAliveChoice：同上竞态，
// 额外钉持久化面——settle 的 saveTabsLocked 必须把存活点击写进
// desktop-tabs.json，而不是把旧意图写回去覆盖用户的 SetActiveTab 落盘
// （旧形态双伤害的第二面）。
func TestRestoreWindowUserClickSurvivesSettleAndPersistsAliveChoice(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := tl2238NewApp()
	installNoopRuntimeEvents(app)

	tabA := &WorkspaceTab{ID: "tab_a", WorkspaceRoot: t.TempDir()}
	tabB := &WorkspaceTab{ID: "tab_b", WorkspaceRoot: t.TempDir()}
	app.tabs["tab_a"] = tabA
	app.tabs["tab_b"] = tabB
	app.tabOrder = []string{"tab_b", "tab_a"}
	app.ctx = context.Background()

	f := desktopTabsFile{ActiveTab: "tab_a"}
	app.seedRestoredActiveTabIntent(f)
	app.activeTabID = "tab_b" // 竞态注入：用户点击已落

	app.settleRestoredTabSkeleton(f, []*WorkspaceTab{tabA, tabB}, time.Now())

	persisted := loadTabsFile()
	if persisted.ActiveTab != "tab_b" {
		t.Fatalf("desktop-tabs.json ActiveTab = %q after settle, want %q (the live click's SetActiveTab persist must not be reverted by the old persisted intent)", persisted.ActiveTab, "tab_b")
	}
}

// TestSeedRestoredActiveTabIntentPublishesBeforeSkeletons 钉 seed 函数自身的
// 契约：有效意图 → 种进 activeTabID，之后发布的骨架在 ListTabs 里立即携带
// active 标志（恢复窗口不再存在「有 tab 无 active」快照）；空意图 → 不造源。
// 只钉函数行为，不钉接线——接线先后由下方
// TestRestoreSeedsActiveTabIntentBeforeSkeletonPublish 钉。
func TestSeedRestoredActiveTabIntentPublishesBeforeSkeletons(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := tl2238NewApp()
	installNoopRuntimeEvents(app)
	app.ctx = context.Background()

	f := desktopTabsFile{ActiveTab: "tab_a"}
	app.seedRestoredActiveTabIntent(f)
	if app.activeTabID != "tab_a" {
		t.Fatalf("activeTabID = %q after seed, want %q (persisted intent seeded before publish)", app.activeTabID, "tab_a")
	}

	// 种子后骨架才发布：ListTabs 的首个可见快照就必须报出 active。
	app.tabs["tab_a"] = &WorkspaceTab{ID: "tab_a", WorkspaceRoot: t.TempDir()}
	app.tabOrder = []string{"tab_a"}
	tabs := app.ListTabs()
	if len(tabs) != 1 || !tabs[0].Active {
		t.Fatalf("ListTabs after seed+publish = %v, want exactly tab_a active=true (restore window must never expose tabs without an active flag)", tabs)
	}

	// 空意图不种子（保持空，settle 时按有效性回退）。
	app2 := tl2238NewApp()
	app2.seedRestoredActiveTabIntent(desktopTabsFile{ActiveTab: ""})
	if app2.activeTabID != "" {
		t.Fatalf("activeTabID = %q after empty-intent seed, want \"\" (blank intent must not fabricate a source)", app2.activeTabID)
	}
}

// TestRestoreSeedsActiveTabIntentBeforeSkeletonPublish 是接线点的源码顺序锚
// （破坏即红②）：restoreOrBuildTabs 必须在 restorePersistedTabs 发布任何骨架
// 之前调 seedRestoredActiveTabIntent，且种子与发布用的是同一个（已折叠处理
// 后的）f。顺序反了或调用被删，恢复窗口就重新出现「有 tab 无 active」快照。
// restoreOrBuildTabs 不可在单测里执行（见文件头），故照
// tl1387_meta_model_hover_test.go 先例在源码级钉先后。
func TestRestoreSeedsActiveTabIntentBeforeSkeletonPublish(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("app_tabs.go"))
	if err != nil {
		t.Fatalf("read app_tabs.go: %v", err)
	}
	// 只看 restoreOrBuildTabs 函数体，避免被别处的同名调用干扰。
	bodyStart := strings.Index(string(src), "func (a *App) restoreOrBuildTabs()")
	if bodyStart < 0 {
		t.Fatalf("restoreOrBuildTabs not found in app_tabs.go")
	}
	nextFunc := strings.Index(string(src[bodyStart+1:]), "\nfunc ")
	if nextFunc < 0 {
		t.Fatalf("could not locate the end of restoreOrBuildTabs")
	}
	body := string(src[bodyStart : bodyStart+1+nextFunc])

	seed := strings.Index(body, "a.seedRestoredActiveTabIntent(f)")
	publish := strings.Index(body, "a.restorePersistedTabs(ctx, f)")
	settle := strings.Index(body, "a.settleRestoredTabSkeleton(f, toBuild, restoreStartedAt)")
	if seed < 0 || publish < 0 || settle < 0 {
		t.Fatalf("restoreOrBuildTabs is missing the seed / publish / settle call (seed=%d publish=%d settle=%d)", seed, publish, settle)
	}
	if seed > publish {
		t.Fatalf("restoreOrBuildTabs publishes restored skeletons before seeding the active-tab intent; the tabs-without-active window is back")
	}
	if seed > settle {
		t.Fatalf("restoreOrBuildTabs settles before seeding the active-tab intent")
	}
	if strings.Count(body, "a.seedRestoredActiveTabIntent(") != 1 {
		t.Fatalf("restoreOrBuildTabs must seed the active-tab intent exactly once, got %d", strings.Count(body, "a.seedRestoredActiveTabIntent("))
	}
	// 种子必须吃最终 f：singleSurfaceTabsFile 折叠发生在种子之前，否则种子
	// 的意图可能与实际发布的 tab 集合不一致。
	fold := strings.Index(body, "f = singleSurfaceTabsFile(f)")
	if fold < 0 || fold > seed {
		t.Fatalf("the single-surface fold must run before the seed (fold=%d seed=%d)", fold, seed)
	}
}
