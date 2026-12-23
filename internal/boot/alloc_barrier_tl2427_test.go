// tl2427 CodeQL go/allocation-size-overflow barrier 对偶测试（r2 形态升级）：
// appendUniquePaths 已从 tl2427 钳制式（len 求和+具名常量钳制，被新版
// CodeQL 复标 #836-841，双 alert 同行）升级为 tl2207 认证的单一 len 形态。
// 守卫两层：go/parser 形态扫描（len 不得参与加减算术、make 尺寸位禁算术
// ——改回任一形态即红，见 allocshape_tl2427_test.go）+ 行为等价回归（map
// 按需增长兜底，去重语义不变）。
package boot

import (
	"reflect"
	"testing"
)

// TestTl2427AppendUniquePathsSingleLenShape 行为等价回归（tl2427r2）：map
// hint 不可观测（Go 不暴露 size hint），本测试锁定单一 len 形态不得改变
// 去重语义：可达输入逐字节不变；base 同键重复原样保留、extra 相对 seen
// 去重、顺序保持。
func TestTl2427AppendUniquePathsSingleLenShape(t *testing.T) {
	// 可达输入：重复键去重 + 顺序保持。
	got := appendUniquePaths([]string{`C:\a`, `C:\b`}, `C:\a`, `C:\c`)
	want := []string{`C:\a`, `C:\b`, `C:\c`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reachable input behavior drift: got %v want %v", got, want)
	}

	// 兜底回归（规模取 tl2427 原超界用例的收敛版）：base 同键重复 3000 条
	// + extra 另一键重复 2001 条。锁定：base 原样保留（内部重复本就不去
	// 重）；extra 相对 seen 去重 → 3001。
	baseDup := `C:\tl2427-dup`
	base := make([]string, 0, 3000)
	for i := 0; i < 3000; i++ {
		base = append(base, baseDup)
	}
	extraDup := `C:\tl2427-extra-dup`
	extra := make([]string, 0, 2001)
	for i := 0; i < 2001; i++ {
		extra = append(extra, extraDup)
	}
	got = appendUniquePaths(base, extra...)
	if len(got) != 3001 {
		t.Fatalf("dedup drift: len=%d want=3001", len(got))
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

// TestTl2427BootAllocShapeNoArithmetic 破坏即红形态守卫（tl2427r2，tl2207
// 同款 go/parser 配方）：治理函数（appendUniquePaths）体内 ①len() 不得参与
// 加减算术（钳制式 `hint := len(out)+len(extra)` 回归即红——新版 CodeQL
// alert 精确落在求和项 #836-841，钳制救不了）②make 尺寸/容量位禁任何算术
// （直通形态回归即红）。
func TestTl2427BootAllocShapeNoArithmetic(t *testing.T) {
	tl2427ScanFuncAllocShape(t, "boot.go", "appendUniquePaths")
}
