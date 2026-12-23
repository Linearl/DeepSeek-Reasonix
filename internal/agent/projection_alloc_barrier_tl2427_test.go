// tl2427 CodeQL go/allocation-size-overflow barrier 对偶测试（r2 形态升级）：
// concatGraftedBody / reanchorSummaryWrapperContent 已从 tl2427 钳制式
// （len 求和+具名常量钳制，被新版 CodeQL 复标 #836-841）升级为 tl2207 认证
// 的单一 len 形态。守卫两层：go/parser 形态扫描（len 不得参与加减算术、
// make 尺寸位禁算术——改回任一形态即红）+ 行为等价回归（append 摊销兜底
// 不截断）。
package agent

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// TestTl2427ConcatGraftedBodySingleLenShape 行为等价回归（tl2427r2）：单一
// len 形态下初始 cap==len(body)，原 cap>len 断言失效，改锁行为承诺——hint
// （len(body)）小于实际需求（len(body)+len(grafted)）时 append 摊销兜底，
// 合并语义逐条不变、零截断。
func TestTl2427ConcatGraftedBodySingleLenShape(t *testing.T) {
	// 可达输入：system 头 + body，grafted 插在 system 之后。
	body := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "a"},
		{Role: provider.RoleAssistant, Content: "b"},
	}
	grafted := []provider.Message{
		{Role: provider.RoleUser, Content: "g1"},
		{Role: provider.RoleAssistant, Content: "g2"},
	}
	got := concatGraftedBody(body, grafted)
	want := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "g1"},
		{Role: provider.RoleAssistant, Content: "g2"},
		{Role: provider.RoleUser, Content: "a"},
		{Role: provider.RoleAssistant, Content: "b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reachable input behavior drift: got %v want %v", got, want)
	}

	// 兜底回归：hint 只取 len(body)（3000），实际需写入 3005 条——append
	// 必须摊销补足、零截断、保序（这是单一 len 形态的行为承诺）。
	bigBody := make([]provider.Message, 0, 3000)
	bigBody = append(bigBody, provider.Message{Role: provider.RoleSystem, Content: "sys"})
	for i := 0; i < 2999; i++ {
		bigBody = append(bigBody, provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("m%d", i)})
	}
	bigGrafted := make([]provider.Message, 0, 5)
	for i := 0; i < 5; i++ {
		bigGrafted = append(bigGrafted, provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("g%d", i)})
	}
	got = concatGraftedBody(bigBody, bigGrafted)
	if len(got) != len(bigBody)+len(bigGrafted) {
		t.Fatalf("append 兜底必须零截断: len=%d want=%d", len(got), len(bigBody)+len(bigGrafted))
	}
	if got[0].Role != provider.RoleSystem || got[1].Content != "g0" || got[5].Content != "g4" || got[6].Content != "m0" || got[len(got)-1].Content != "m2998" {
		t.Fatal("append 兜底必须保序：system 头、graft 块、body 尾逐条就位")
	}
}

// TestTl2427ReanchorWrapperSingleLenShape 行为等价回归（tl2427r2）：cap hint
// 不可观测（输出经 Join），本测试锁定单一 len 形态不得改变重锚行为——
// hint（len(lines)）小于实际输出（full wrapper +1 声明行）时 append 兜底、
// 全部行保留。
func TestTl2427ReanchorWrapperSingleLenShape(t *testing.T) {
	// 可达输入回归：full wrapper covered 平移（同 tl2366 语义）。
	small := formatSummaryMessageCovered(SummaryKindFull, "digest", 6)
	re, ok := reanchorSummaryWrapperContent(small, 2)
	if !ok || summaryCoveredOf(re) != 8 {
		t.Fatalf("reachable input behavior drift: ok=%v covered=%d want 8", ok, summaryCoveredOf(re))
	}

	// 兜底回归：wrapper 5000 行（hint=5000 < 输出 5001）——append 补足，
	// 行数 = 输入+1、covered 平移 6→8、正文首尾行逐字节保留。
	bigBody := strings.Repeat("body line\n", 5000)
	big := formatSummaryMessageCovered(SummaryKindFull, strings.TrimSuffix(bigBody, "\n"), 6)
	inLines := strings.Split(big.Content, "\n")
	re, ok = reanchorSummaryWrapperContent(big, 2)
	if !ok {
		t.Fatal("wrapper must still re-anchor (single-len hint must not refuse)")
	}
	if got := summaryCoveredOf(re); got != 8 {
		t.Fatalf("wrapper covered = %d, want 8 (6+2)", got)
	}
	outLines := strings.Split(re.Content, "\n")
	if len(outLines) != len(inLines)+1 {
		t.Fatalf("append 兜底必须零截断: out=%d want=%d (in+1 prepended declaration)", len(outLines), len(inLines)+1)
	}
	// 布局：out 比 in 多一行 prepended 声明（插在 covered 之后、正文前），
	// open/kind/covered 三行占位不变，声明行在索引 3，正文自索引 4 右移一位。
	if outLines[4] != inLines[3] {
		t.Fatalf("summary lead line must survive byte-for-byte, got %q want %q", outLines[4], inLines[3])
	}
	if outLines[5] != inLines[4] {
		t.Fatalf("body head line must survive, got %q want %q", outLines[5], inLines[4])
	}
	if outLines[len(outLines)-1] != inLines[len(inLines)-1] {
		t.Fatal("wrapper close line must survive")
	}
	if outLines[len(outLines)-2] != "body line" {
		t.Fatalf("body tail line must survive, got %q", outLines[len(outLines)-2])
	}
}

// TestTl2427AgentAllocShapeNoArithmetic 破坏即红形态守卫（tl2427r2，tl2207
// 同款 go/parser 配方）：治理函数（concatGraftedBody /
// reanchorSummaryWrapperContent）体内 ①len() 不得参与加减算术（钳制式
// `hint := len(a)+len(b)` 回归即红——新版 CodeQL alert 精确落在求和项
// #836-841，钳制救不了）②make 尺寸/容量位禁任何算术（直通形态
// `make(T,0,len(a)+1)` 回归即红）。唯一两度认证 closed 的形态 = 尺寸位无
// 算术（tl2207 #370 六轮复扫实证；linerange_edit.go:81 先例）。
func TestTl2427AgentAllocShapeNoArithmetic(t *testing.T) {
	tl2427ScanFuncAllocShape(t, "projection.go", "concatGraftedBody")
	tl2427ScanFuncAllocShape(t, "projection_graft_reanchor_tl2366.go", "reanchorSummaryWrapperContent")
}

// tl2427ScanFuncAllocShape 对单个治理函数做形态扫描；两个包内测试文件共用
// 的判据实现在 allocshape_tl2427_test.go。
