// tl2427 CodeQL go/allocation-size-overflow barrier 对偶测试：
// appendUniquePaths 的 seen-set 尺寸钳制（具名常量 uniquePathsMaxEntries）。
// 可达输入行为不变；超界输入钳制必走（map hint 不可观测，行为级锁定 +
// CodeQL 形态门禁）。
package boot

import (
	"reflect"
	"testing"
)

// TestTl2427AppendUniquePathsOversizePreservesDedup 对偶（tl2427）：
// appendUniquePaths 的 make(map) size hint 钳制。map hint 本身不可观测
// （Go 不暴露 size hint），本测试锁定钳制不得改变去重语义：可达输入逐字节
// 不变；超界输入（base+extra 合计 > uniquePathsMaxEntries）去重完整、顺序
// 保持。形态门禁（len(out)+len(extra) 不得直通 make）由 CodeQL 扫描承载。
func TestTl2427AppendUniquePathsOversizePreservesDedup(t *testing.T) {
	// 可达输入：重复键去重 + 顺序保持。
	got := appendUniquePaths([]string{`C:\a`, `C:\b`}, `C:\a`, `C:\c`)
	want := []string{`C:\a`, `C:\b`, `C:\c`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reachable input behavior drift: got %v want %v", got, want)
	}

	// 超界输入：base 同键重复 60000 条 + extra 另一键重复 40006 条（合计
	// 100006 > 上界 → 钳制必走；重复键全量命中 canonical 缓存仅 2 次 walk）。
	// 锁定：base 原样保留（内部重复本就不去重）；extra 相对 seen 去重 → 60001。
	baseDup := `C:\tl2427-dup`
	base := make([]string, 0, 60_000)
	for i := 0; i < 60_000; i++ {
		base = append(base, baseDup)
	}
	extraDup := `C:\tl2427-extra-dup`
	extra := make([]string, 0, 40_006)
	for i := 0; i < 40_006; i++ {
		extra = append(extra, extraDup)
	}
	got = appendUniquePaths(base, extra...)
	if len(got) != 60_001 {
		t.Fatalf("oversize input dedup drift: len=%d want=60001", len(got))
	}
	if got[0] != baseDup {
		t.Fatalf("base must be preserved as-is, got %q", got[0])
	}
	if got[len(got)-1] != extraDup {
		t.Fatalf("first extra occurrence must survive dedup, got %q", got[len(got)-1])
	}
	for i := 1; i < len(got)-1; i++ {
		if got[i] != baseDup {
			t.Fatalf("base body must stay untouched at %d, got %q", i, got[i])
		}
	}
}
