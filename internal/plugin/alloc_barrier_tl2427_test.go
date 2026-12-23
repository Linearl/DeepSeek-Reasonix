// tl2427 CodeQL go/allocation-size-overflow barrier 对偶测试（r2 形态升级）：
// setEnvValue / mergeDefaultEnv 已从 tl2427 钳制式（len 求和+具名常量钳制，
// 被新版 CodeQL 复标 #836-841）升级为 tl2207 认证的单一 len 形态。守卫两层：
// go/parser 形态扫描（len 不得参与加减算术、make 尺寸位禁算术——改回任一
// 形态即红，见 allocshape_tl2427_test.go）+ 行为等价回归（append/map 按需
// 增长兜底，零截断）。
package plugin

import (
	"fmt"
	"reflect"
	"testing"
)

// TestTl2427SetEnvValueSingleLenShape 行为等价回归（tl2427r2）：单一 len
// 形态下初始 cap==len(env)，原 cap>len 断言失效，改锁行为承诺——hint
// （len(env)）小于实际输出（env+1 条）时 append 摊销兜底，零截断、保序。
func TestTl2427SetEnvValueSingleLenShape(t *testing.T) {
	// 可达输入：替换既有 key，行为不变。
	base := []string{"PATH=/usr/bin", "HOME=/root", "OTHER=1"}
	got := setEnvValue(base, "PATH", "/usr/local/bin")
	want := []string{"PATH=/usr/local/bin", "HOME=/root", "OTHER=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reachable input behavior drift: got %v want %v", got, want)
	}

	// 兜底回归：hint 只取 len(env)（5000），实际需写入 5001 条（全不匹配
	// 逐条 append + 末尾补 key=value）——append 必须摊销补足、零截断。
	oversize := make([]string, 0, 5000)
	for i := 0; i < 5000; i++ {
		oversize = append(oversize, fmt.Sprintf("K%d=V%d", i, i))
	}
	got = setEnvValue(oversize, "TL2427_KEY", "tl2427-value")
	if len(got) != len(oversize)+1 {
		t.Fatalf("append 兜底必须零截断: len=%d want=%d", len(got), len(oversize)+1)
	}
	if got[len(got)-1] != "TL2427_KEY=tl2427-value" {
		t.Fatalf("appended entry must land last, got %q", got[len(got)-1])
	}
	if got[0] != "K0=V0" || got[len(oversize)-1] != "K4999=V4999" {
		t.Fatal("append 兜底必须保序：每个原条目原位保留")
	}
}

// TestTl2427MergeDefaultEnvSingleLenShape 行为等价回归（tl2427r2）：map
// hint 不可观测（Go 不暴露 size hint），本测试锁定单一 len 形态不得改变
// 行为：existing 全量保留 + 新 key 落位 + 已有 key 不覆盖。
func TestTl2427MergeDefaultEnvSingleLenShape(t *testing.T) {
	// 可达输入：少量条目 + 缺失 key → 补默认值。
	small := map[string]string{"A": "1"}
	got := mergeDefaultEnv(small, "B", "2")
	if len(got) != 2 || got["A"] != "1" || got["B"] != "2" {
		t.Fatalf("reachable input behavior drift: got %v", got)
	}
	// 已有 key 不覆盖。
	got = mergeDefaultEnv(map[string]string{"B": "kept"}, "B", "2")
	if got["B"] != "kept" {
		t.Fatalf("existing key must win, got %q", got["B"])
	}

	// 兜底回归：3000 条 existing（hint=len(existing)）→ 全量保留 + 新 key。
	oversize := make(map[string]string, 3000)
	for i := 0; i < 3000; i++ {
		oversize[fmt.Sprintf("K%d", i)] = fmt.Sprintf("V%d", i)
	}
	got = mergeDefaultEnv(oversize, "TL2427_KEY", "tl2427-value")
	if len(got) != 3001 {
		t.Fatalf("map 增长必须零丢失: len=%d want=3001", len(got))
	}
	if got["TL2427_KEY"] != "tl2427-value" || got["K0"] != "V0" || got["K2999"] != "V2999" {
		t.Fatal("map 增长必须保全：每个原条目与新默认值都在")
	}
}

// TestTl2427PluginAllocShapeNoArithmetic 破坏即红形态守卫（tl2427r2，
// tl2207 同款 go/parser 配方）：治理函数（setEnvValue / mergeDefaultEnv）
// 体内 ①len() 不得参与加减算术（钳制式 `hint := len(a)+1` 回归即红——新版
// CodeQL alert 精确落在求和项 #836-841，钳制救不了）②make 尺寸/容量位禁
// 任何算术（直通形态回归即红）。
func TestTl2427PluginAllocShapeNoArithmetic(t *testing.T) {
	tl2427ScanFuncAllocShape(t, "transport_stdio.go", "setEnvValue")
	tl2427ScanFuncAllocShape(t, "known_overrides.go", "mergeDefaultEnv")
}
