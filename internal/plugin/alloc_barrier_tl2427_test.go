// tl2427 CodeQL go/allocation-size-overflow barrier 对偶测试：
// setEnvValue / mergeDefaultEnv 的分配尺寸钳制（具名常量 envMergeMaxEntries /
// defaultEnvMaxEntries）。可达输入行为逐字节不变；超界输入钳制必走
// （拆掉钳制即红——见各测试内注释的判据）。
package plugin

import (
	"fmt"
	"reflect"
	"testing"
)

// TestTl2427SetEnvValueClampsOversizeAllocation 破坏即红对偶（tl2427）：
// make 尺寸显式钳制。可达输入（≤ envMergeMaxEntries）结果与容量增长形态不
// 变；超上界的敌意输入不再让 len(env)+1 直通 make——拆掉钳制即红：初始
// cap 恰好等于最终 len（append 不增长，cap(got)==len(got)），而钳制生效时
// 初始 cap（envMergeMaxEntries）小于需写入条数，append 必然增长
// （cap(got)>len(got)）。
func TestTl2427SetEnvValueClampsOversizeAllocation(t *testing.T) {
	// 可达输入：替换既有 key，行为不变。
	base := []string{"PATH=/usr/bin", "HOME=/root", "OTHER=1"}
	got := setEnvValue(base, "PATH", "/usr/local/bin")
	want := []string{"PATH=/usr/local/bin", "HOME=/root", "OTHER=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reachable input behavior drift: got %v want %v", got, want)
	}

	// 超界输入：envMergeMaxEntries+5 条互不匹配的条目（全 append），末尾补
	// key=value → len(got) = envMergeMaxEntries+6，内容必须完整（钳制不得
	// 截断行为）。
	oversize := make([]string, 0, envMergeMaxEntries+5)
	for i := 0; i < envMergeMaxEntries+5; i++ {
		oversize = append(oversize, fmt.Sprintf("K%d=V%d", i, i))
	}
	got = setEnvValue(oversize, "TL2427_KEY", "tl2427-value")
	if len(got) != len(oversize)+1 {
		t.Fatalf("oversize input must not truncate: len=%d want=%d", len(got), len(oversize)+1)
	}
	if got[len(got)-1] != "TL2427_KEY=tl2427-value" {
		t.Fatalf("appended entry must land last, got %q", got[len(got)-1])
	}
	if got[0] != "K0=V0" || got[len(oversize)-1] != fmt.Sprintf("K%d=V%d", envMergeMaxEntries+4, envMergeMaxEntries+4) {
		t.Fatal("oversize input must preserve every original entry in order")
	}
	if cap(got) <= len(got) {
		t.Fatalf("拆钳制即红: 初始分配未被钳制（cap=%d len=%d — append 零增长说明 len(env)+1 直通了 make）", cap(got), len(got))
	}
}

// TestTl2427MergeDefaultEnvOversizePreservesEntries 对偶（tl2427）：
// mergeDefaultEnv 的 map size hint 钳制（defaultEnvMaxEntries）。map hint
// 本身不可观测（Go 不暴露 size hint），本测试锁定钳制不得改变行为：超界
// existing 全量保留 + 新 key 落位。形态门禁（len(existing)+1 不得直通
// make）由 CodeQL 扫描承载。
func TestTl2427MergeDefaultEnvOversizePreservesEntries(t *testing.T) {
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

	// 超界输入：defaultEnvMaxEntries+3 条 existing → 全量保留 + 新 key。
	oversize := make(map[string]string, defaultEnvMaxEntries+3)
	for i := 0; i < defaultEnvMaxEntries+3; i++ {
		oversize[fmt.Sprintf("K%d", i)] = fmt.Sprintf("V%d", i)
	}
	got = mergeDefaultEnv(oversize, "TL2427_KEY", "tl2427-value")
	if len(got) != defaultEnvMaxEntries+4 {
		t.Fatalf("oversize input must not truncate: len=%d want=%d", len(got), defaultEnvMaxEntries+4)
	}
	if got["TL2427_KEY"] != "tl2427-value" || got["K0"] != "V0" || got[fmt.Sprintf("K%d", defaultEnvMaxEntries+2)] != fmt.Sprintf("V%d", defaultEnvMaxEntries+2) {
		t.Fatal("oversize input must preserve every entry and the default")
	}
}
