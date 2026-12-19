package boot

// tl1980 模块 1：hydrate 进程级趋势计数测试。BootTimelineObs 是包级单例
// （startup_metrics_test 等既有用例也会灌事件），断言全部走 before/after
// 差量与单调语义，不假设初始值干净。

import (
	"testing"
)

func TestHydrateTrendCountersAccumulate(t *testing.T) {
	c0, max0, _ := HydrateTrendCounters()

	BootTimelineNoteFrontendEvent("kind=hydrate tab=tab_trend_a atMs=10 hydrateMs=120 epochMs=1000")
	c1, max1, last1 := HydrateTrendCounters()
	if c1 != c0+1 {
		t.Fatalf("hydrate 次数差量=%d want 1", c1-c0)
	}
	if last1 != 120 {
		t.Fatalf("最近耗时=%d want 120", last1)
	}
	wantMax := max0
	if 120 > wantMax {
		wantMax = 120
	}
	if max1 != wantMax {
		t.Fatalf("峰值=%d want max(%d,120)=%d", max1, max0, wantMax)
	}

	BootTimelineNoteFrontendEvent("kind=hydrate tab=tab_trend_b atMs=20 hydrateMs=80 epochMs=2000")
	c2, max2, last2 := HydrateTrendCounters()
	if c2 != c0+2 {
		t.Fatalf("hydrate 次数差量=%d want 2", c2-c0)
	}
	if last2 != 80 {
		t.Fatalf("最近耗时=%d want 80（最近一次覆盖）", last2)
	}
	if max2 != max1 {
		t.Fatalf("低值不得压低峰值: %d -> %d", max1, max2)
	}
}

func TestHydrateTrendCountersIgnoreNonHydrateAndZero(t *testing.T) {
	c0, max0, last0 := HydrateTrendCounters()
	BootTimelineNoteFrontendEvent("kind=ui tab=tab_trend_c atMs=30")
	BootTimelineNoteFrontendEvent("kind=hydrate tab=tab_trend_d atMs=40") // 无 hydrateMs
	c1, max1, last1 := HydrateTrendCounters()
	if c1 != c0 || max1 != max0 || last1 != last0 {
		t.Fatalf("非 hydrate/零值事件被误计: (%d,%d,%d) -> (%d,%d,%d)", c0, max0, last0, c1, max1, last1)
	}
}
