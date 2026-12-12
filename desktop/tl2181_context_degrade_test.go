package main

// tl2181（面2：上下文读数归 0）回归钉。
//
// 20261211 22:12 现场：tl1281 evict → 懒构建窗口内 tab.Ctrl==nil，
// ContextUsageForTab 原路径直接回零值 info，前端把 used=0/window=0 渲染成
// 「/-/、0%、距压缩 0」（用户两帧截图；实际投影 55.2K/1M）。
//
// 两条修复面各一枚红证：
//  - 破坏即红①（后端面）：拿不到读数必须显式带 NoReading 标识——零值 +
//    无标识 = 红（前端会把零渲染成 0%）。
//  - 破坏即红②（降级路径）：复用键失效/控制器重建窗内，切回仍必须走降级
//    路径且不丢读数——ctrl 缺席时服该 tab 上一次成功读数的缓存，读数与
//    控制器重建互不回归。

import (
	"testing"
	"time"

	"reasonix/internal/control"
)

// TestTL2181CtrlNilWithoutCacheMarksNoReading：破坏即红① 后端面。
// evict→重建窗口（Ctrl==nil）且该 tab 从未成功读过（无缓存）时，返回值必须
// 带 NoReading=true——让前端显「未知」而不是把零值渲染成 0%。
func TestTL2181CtrlNilWithoutCacheMarksNoReading(t *testing.T) {
	f := newContextUsageFixture(t)
	f.tab.Ctrl = nil // 模拟 tl1281 驱逐后的骨架态（懒构建未完成）

	got := f.app.ContextUsageForTab(f.tab.ID)
	if !got.NoReading {
		t.Fatalf("NoReading = false（used=%d window=%d）：零值读数若无「未知」标识即红——前端会渲染成 0%%/距压缩 0", got.Used, got.Window)
	}
	if got.Used != 0 || got.Window != 0 {
		t.Fatalf("used=%d window=%d：无读数时数值必须为零，不得编造", got.Used, got.Window)
	}
}

// TestTL2181TimeoutWithoutCacheMarksNoReading：破坏即红① 超时面。
// 限界读超时且缓存为空（冷启动首轮）也必须带 NoReading——原路径回零值
// compute，同样会把「读不到」伪装成「占用 0%」。
func TestTL2181TimeoutWithoutCacheMarksNoReading(t *testing.T) {
	f := newContextUsageFixture(t)
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute {
		time.Sleep(2 * time.Second)
		return contextComputeFor(1234)
	}
	got := f.app.ContextUsageForTab(f.tab.ID)
	if !got.NoReading {
		t.Fatalf("NoReading = false：超时且无缓存的读数必须标注「未知」（got used=%d window=%d）", got.Used, got.Window)
	}
	if got.Used != 0 || got.Window != 0 {
		t.Fatalf("used=%d window=%d：超时默认值必须为零，不得编造", got.Used, got.Window)
	}
}

// TestTL2181CtrlNilServesCachedGaugeDegradePath：破坏即红②。
// 人为失效控制器（模拟 evict 后懒构建/复用键失效重建中），切回该 tab 的
// 读数必须走降级路径服上一次成功读数的缓存——不丢读数（NoReading=false、
// 数字真实仅陈旧）。原路径此处回零值，即 20261211 的归 0 现场。
func TestTL2181CtrlNilServesCachedGaugeDegradePath(t *testing.T) {
	f := newContextUsageFixture(t)
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute { return contextComputeFor(55200) }
	if got := f.app.ContextUsageForTab(f.tab.ID); got.Used != 55200 {
		t.Fatalf("priming read used = %d, want 55200", got.Used)
	}

	// 控制器缺席（驱逐已落地、懒构建未完成）——缓存必须兜住读数。
	f.tab.Ctrl = nil
	got := f.app.ContextUsageForTab(f.tab.ID)
	if got.NoReading {
		t.Fatal("NoReading = true：有缓存时降级路径必须服缓存读数，不得报「未知」")
	}
	if got.Used != 55200 {
		t.Fatalf("degraded used = %d, want cached 55200（读数在重建窗内被丢了）", got.Used)
	}
	if got.Window != 200_000 || got.Maintenance == nil {
		t.Fatalf("degraded gauge incomplete: window=%d maintenance=%v, want full cached compute", got.Window, got.Maintenance)
	}
}

// TestTL2181HealthyReadClearsNoReading：恢复正常读后 NoReading 必须清零，
// 且数字回到真实值（不是缓存值）——三面互不回归的收口钉。
func TestTL2181HealthyReadClearsNoReading(t *testing.T) {
	f := newContextUsageFixture(t)

	// 先制造一次「无读数」。
	originalCtrl := f.tab.Ctrl
	f.tab.Ctrl = nil
	if got := f.app.ContextUsageForTab(f.tab.ID); !got.NoReading {
		t.Fatal("precondition: Ctrl==nil 且无缓存应报 NoReading")
	}

	// 控制器回来（懒构建完成）：真实读数取代「未知」。
	f.tab.Ctrl = originalCtrl
	f.app.contextUsageReadStub = func(control.SessionAPI) contextUsageCompute { return contextComputeFor(72000) }
	got := f.app.ContextUsageForTab(f.tab.ID)
	if got.NoReading {
		t.Fatal("NoReading = true：恢复后必须回到真实读数")
	}
	if got.Used != 72000 {
		t.Fatalf("recovered used = %d, want fresh 72000", got.Used)
	}
}
