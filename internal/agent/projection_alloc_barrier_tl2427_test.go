// tl2427 CodeQL go/allocation-size-overflow barrier 对偶测试：
// concatGraftedBody / reanchorSummaryWrapperContent 的分配尺寸钳制（具名
// 常量 graftMigratedMaxMessages / summaryReanchorMaxLines）。可达输入行为
// 逐字节不变；超界输入钳制必走。
package agent

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// TestTl2427ConcatGraftedBodyClampsOversizeAllocation 破坏即红对偶（tl2427）：
// make 尺寸显式钳制。可达输入（≤ graftMigratedMaxMessages）合并语义不变；
// 超上界的敌意输入不再让 len(body)+len(grafted) 直通 make——拆掉钳制即红：
// 初始 cap 恰好等于最终 len（append 不增长，cap==len），而钳制生效时初始
// cap（graftMigratedMaxMessages）小于需写入条数，append 必然增长
// （cap>len）。
func TestTl2427ConcatGraftedBodyClampsOversizeAllocation(t *testing.T) {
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

	// 超界输入：body 500005 条（首条 system）+ grafted 6 条 → 需求
	// 500011 > graftMigratedMaxMessages → 钳制必走。结果必须完整：
	// len = 500011、system 头在前、grafted 紧随、body 其余逐条保序。
	oversizeBody := make([]provider.Message, 0, graftMigratedMaxMessages+5)
	oversizeBody = append(oversizeBody, provider.Message{Role: provider.RoleSystem, Content: "sys"})
	for i := 0; i < graftMigratedMaxMessages+4; i++ {
		oversizeBody = append(oversizeBody, provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("m%d", i)})
	}
	oversizeGrafted := make([]provider.Message, 0, 6)
	for i := 0; i < 6; i++ {
		oversizeGrafted = append(oversizeGrafted, provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("g%d", i)})
	}
	got = concatGraftedBody(oversizeBody, oversizeGrafted)
	if len(got) != len(oversizeBody)+len(oversizeGrafted) {
		t.Fatalf("oversize input must not truncate: len=%d want=%d", len(got), len(oversizeBody)+len(oversizeGrafted))
	}
	if got[0].Role != provider.RoleSystem || got[1].Content != "g0" || got[6].Content != "g5" || got[7].Content != "m0" || got[len(got)-1].Content != fmt.Sprintf("m%d", graftMigratedMaxMessages+3) {
		t.Fatal("oversize input must preserve system head, graft block and body order")
	}
	if cap(got) <= len(got) {
		t.Fatalf("拆钳制即红: 初始分配未被钳制（cap=%d len=%d — append 零增长说明 len(body)+len(grafted) 直通了 make）", cap(got), len(got))
	}
}

// TestTl2427ReanchorOversizeWrapperPreservesContent 对偶（tl2427）：
// reanchorSummaryWrapperContent 的 cap hint 钳制（summaryReanchorMaxLines）。
// cap hint 不可观测（输出经 Join），本测试锁定钳制不得改变重锚行为：超界
// wrapper（> summaryReanchorMaxLines 行）covered 平移正确、全部行保留。
// 形态门禁（len(lines)+1 不得直通 make）由 CodeQL 扫描承载。
func TestTl2427ReanchorOversizeWrapperPreservesContent(t *testing.T) {
	// 可达输入回归：full wrapper covered 平移（同 tl2366 语义）。
	small := formatSummaryMessageCovered(SummaryKindFull, "digest", 6)
	re, ok := reanchorSummaryWrapperContent(small, 2)
	if !ok || summaryCoveredOf(re) != 8 {
		t.Fatalf("reachable input behavior drift: ok=%v covered=%d want 8", ok, summaryCoveredOf(re))
	}

	// 超界输入：正文 1000005 行 > summaryReanchorMaxLines → 钳制必走。
	// 重锚必须完整：行数 = 输入+1（full wrapper 追加 prepended 声明行）、
	// covered 平移 6→8、正文首尾行逐字节保留。
	bigBody := strings.Repeat("body line\n", summaryReanchorMaxLines+5)
	big := formatSummaryMessageCovered(SummaryKindFull, strings.TrimSuffix(bigBody, "\n"), 6)
	inLines := strings.Split(big.Content, "\n")
	re, ok = reanchorSummaryWrapperContent(big, 2)
	if !ok {
		t.Fatal("oversize wrapper must still re-anchor (clamp must not refuse)")
	}
	if got := summaryCoveredOf(re); got != 8 {
		t.Fatalf("oversize wrapper covered = %d, want 8 (6+2)", got)
	}
	outLines := strings.Split(re.Content, "\n")
	if len(outLines) != len(inLines)+1 {
		t.Fatalf("oversize wrapper line drift: out=%d want=%d (in+1 prepended declaration)", len(outLines), len(inLines)+1)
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
