package effort

import (
	"sync/atomic"
	"testing"
	"time"
)

// tl2502 冷启预热对偶（read-timeout 家族第 4 次复发）：609/1161 都覆盖不了
// 冷启首读（快路径需要已有缓存条目，冷启为空）。破坏即红 = 移除预热 →
// 慢源上首读必然打满上限降级 default。

// 冷启形态：缓存为空 + 慢源（Compute 耗时超过读上限）。
// 破坏即红：直接 ForTab（无预热）→ 超时分支命中，返回 default 且落 notice。
func TestWarmupRedWithoutWarmupColdReadTimesOut(t *testing.T) {
	f := NewFetcher()
	var computes atomic.Int64
	h := &fakeFetchHost{
		compute: func(string) EffortInfo {
			computes.Add(1)
			time.Sleep(200 * time.Millisecond) // 远超下面的读上限
			return infoFor("high")
		},
	}
	f.ReadLimitOverride = 30 * time.Millisecond
	got := f.ForTab(h, "t1")
	if got.Current != "auto" {
		t.Fatalf("cold read without warmup = %q, want the defined default \"auto\" (timeout fallback)", got.Current)
	}
	if len(h.notices) != 1 {
		t.Fatalf("notices = %v, want the timeout fallback notice", h.notices)
	}
	if computes.Load() != 1 {
		t.Fatalf("computes = %d, want 1 (the abandoned read still lands)", computes.Load())
	}
}

// 修复形态：同样的冷启慢源，先 Warmup 后读 → 1161 快路径即时服务真实值，
// 不触超时分支（无 notice）。
func TestWarmupServesColdReadFromCache(t *testing.T) {
	f := NewFetcher()
	h := &fakeFetchHost{
		compute: func(string) EffortInfo {
			time.Sleep(200 * time.Millisecond) // 慢源形态同上
			return infoFor("high")
		},
	}
	f.ReadLimitOverride = 30 * time.Millisecond
	f.Warmup(h, []string{"t1"})
	if len(h.notices) != 0 {
		t.Fatalf("warmup must not emit notices, got %v", h.notices)
	}
	got := f.ForTab(h, "t1")
	if got.Current != "high" {
		t.Fatalf("post-warmup read = %q, want cached \"high\" via the stale-serve fast path", got.Current)
	}
	if len(h.notices) != 0 {
		t.Fatalf("post-warmup read timed out (notices = %v); want an instant cached serve", h.notices)
	}
}

// 预热的省力语义：已有新鲜条目的 tab 跳过重算（Warmup 幂等，不重复付磁盘账）。
func TestWarmupSkipsFreshEntries(t *testing.T) {
	f := NewFetcher()
	var computes atomic.Int64
	h := &fakeFetchHost{
		compute: func(string) EffortInfo {
			computes.Add(1)
			return infoFor("low")
		},
	}
	f.Warmup(h, []string{"t1", "", "t2"})
	if computes.Load() != 2 {
		t.Fatalf("computes = %d, want 2 (empty id skipped, two tabs warmed)", computes.Load())
	}
	f.Warmup(h, []string{"t1", "t2"})
	if computes.Load() != 2 {
		t.Fatalf("second warmup recomputed (%d computes), want 0 — fresh entries must be skipped", computes.Load())
	}
}

// 预热落库走指纹守卫：读期间指纹被换（控制器构建 bump BuildGeneration 的
// 形态），旧值条目必须被丢弃而不是带着旧值冒充新状态——回落有界读，语义
// 与无预热时一致（注释里「fingerprint 变了只是回落、不变差」的机制保证）。
func TestWarmupStoreRespectsFingerprintGuard(t *testing.T) {
	f := NewFetcher()
	h := &fakeFetchHost{fp: Fingerprint{ModelRef: "m1"}}
	h.compute = func(string) EffortInfo { return infoFor("low") }
	f.Warmup(h, []string{"t1"})
	if info, _, ok := f.CachedEffortForTab("t1"); !ok || info.Current != "low" {
		t.Fatalf("warm entry missing after warmup under stable fingerprint: %+v ok=%v", info, ok)
	}
	// 指纹被换后再预热：Store 的 now-vs-fp 对比丢弃旧态条目。
	h.fp = Fingerprint{ModelRef: "m2"}
	f.Warmup(h, []string{"t1"})
	// compute 在读取指纹之后执行——这里的序列是稳定 fp(m2) 下重算入库，
	// 断言条目 fp 已跟随新指纹（快路径可服务）。
	if _, ok := f.FreshCachedEffortForTab(h, "t1"); !ok {
		t.Fatal("re-warmup under the new fingerprint must leave a servable fresh entry")
	}
}
