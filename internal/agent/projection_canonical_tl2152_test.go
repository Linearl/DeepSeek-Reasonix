package agent

// tl2152 摘要持久化权威迁移：canonical 主记录为权威、侧车降级为投影缓存。
//
// 方案 SSOT：docs/reasonix/report/摘要持久化权威迁移方案-20261209.html（rx ×
// 架构设计专家七轮定稿）。本文件承载该件的破坏即红与验收测试面：
//
//	格式层：covered 元数据行（kind 行之后、lead 之前的自描述行）——写入、
//	        解析、unwrap 摘要原文提取逐字节不变（SummaryHash 口径不变）。
//	写入侧：全量压缩 commit 尾追加 canonical（append 晚于 commit 时序约束，
//	        破坏即红①）；侧车体与 canonical 同对象同字节。
//	读取侧：modelVisibleFromProjection 拼接按键去重（出站摘要恰一份，
//	        破坏即红②）。
//	恢复道：canonical 摘要链优先、书签道兜底；删侧车自愈（outcome≠全量重算）。
//	消费者：导出剥摘要（判据 Origin==host AND 摘要身份）、局部压缩零 canonical
//	        写入（注意项④）。

import (
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// 格式层①：covered 行写入与解析往返；legacy 两参形态零新增行（逐字节同旧）。
func TestTl2152CoveredLineRoundTrip(t *testing.T) {
	msg := formatSummaryMessageCovered(SummaryKindFull, "digest of A/B/C/D", 8)
	if got := summaryCoveredOf(msg); got != 8 {
		t.Fatalf("covered round trip = %d, want 8", got)
	}
	if got := explicitSummaryKind(msg); got != SummaryKindFull {
		t.Fatalf("covered wrapper must keep the kind line first, got %q", got)
	}
	if !canonicalSummaryIdentity(msg) {
		t.Fatal("covered wrapper must satisfy the tl2152 identity judge (Origin==host AND 摘要身份)")
	}
	// legacy 两参形态：无 covered 行（逐字节与迁移前同构），解析读 0。
	legacy := formatSummaryMessage(SummaryKindFull, "digest of A/B/C/D")
	if got := summaryCoveredOf(legacy); got != 0 {
		t.Fatalf("legacy wrapper must parse covered=0, got %d", got)
	}
	if strings.Contains(legacy.Content, summaryCoveredMarkerPrefix) {
		t.Fatal("legacy wrapper must not carry the covered line (tl2128 形态零变化)")
	}
	if !strings.Contains(msg.Content, summaryKindLine(SummaryKindFull)) ||
		!strings.Contains(msg.Content, summaryCoveredLine(8)) {
		t.Fatalf("covered wrapper lines malformed:\n%s", msg.Content)
	}
}

// 格式层②：unwrapSummaryText 对带 covered 行的包装提取出的摘要原文，与
// formatSummaryMessage（无 covered 行）包同一原文的提取结果逐字节相等——
// summaryContentHash 口径跨格式不变（破坏即红：若 covered 行泄入原文，
// SummaryHash 会漂移）。
func TestTl2152UnwrapIgnoresCoveredLine(t *testing.T) {
	raw := "digest body line one\nline two"
	legacy := unwrapSummaryText(formatSummaryMessage(SummaryKindFull, raw))
	covered := unwrapSummaryText(formatSummaryMessageCovered(SummaryKindFull, raw, 19))
	if legacy != raw || covered != raw {
		t.Fatalf("unwrap must return the raw digest for both wrappers: legacy=%q covered=%q", legacy, covered)
	}
	if summaryContentHash(legacy) != summaryContentHash(covered) {
		t.Fatal("SummaryHash input must be identical across wrapper generations (covered 行不得泄入原文)")
	}
	// kind-less 存量与 range 笔记形态不受影响。
	if got := unwrapSummaryText(formatSummaryMessage("", raw)); got != raw {
		t.Fatalf("kind-less unwrap drifted: %q", got)
	}
	if got := unwrapSummaryText(formatSummaryMessage(SummaryKindRange, raw)); got != raw {
		t.Fatalf("range note unwrap drifted: %q", got)
	}
}

// 格式层③（防误读）：摘要正文引用 covered 标记字面量不得被当 coverage 解析；
// 非法值（0/负数/非数字）一律读 0 走兜底道。
func TestTl2152CoveredParseRefusesDigestQuotes(t *testing.T) {
	quoted := formatSummaryMessageCovered(SummaryKindFull,
		"the model quoted the literal "+summaryCoveredLine(99)+" inside prose", 5)
	if got := summaryCoveredOf(quoted); got != 5 {
		t.Fatalf("digest-quoted marker must not override the header coverage: got %d, want 5", got)
	}
	noWrap := provider.Message{Role: provider.RoleUser, Content: summaryCoveredLine(5)}
	if got := summaryCoveredOf(noWrap); got != 0 {
		t.Fatalf("non-summary message must parse covered=0, got %d", got)
	}
	bad := formatSummaryMessageCovered(SummaryKindRange, "note", -1)
	if got := summaryCoveredOf(bad); got != 0 {
		t.Fatalf("covered<0 wrapper must parse covered=0, got %d", got)
	}
	zero := formatSummaryMessageCovered(SummaryKindFull, "d", 0)
	if got := summaryCoveredOf(zero); got != 0 {
		t.Fatalf("covered=0 wrapper must parse covered=0, got %d", got)
	}
	if !strings.Contains(zero.Content, summaryCoveredLine(0)) {
		t.Fatal("covered=0 仍写行（写侧诚实落盘，读侧拒绝）")
	}
}

// 格式层④：identity 判据两侧同时成立——单 Origin（host 但非摘要包装）与单
// 前缀（摘要包装但 Origin 为 user，如第三方改写）都不认。
func TestTl2152IdentityJudgeNeedsBothHalves(t *testing.T) {
	hostNonSummary := provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginHost,
		Content: "<context-state>snapshot</context-state>"}
	if canonicalSummaryIdentity(hostNonSummary) {
		t.Fatal("host origin alone must not satisfy the identity judge（单 Origin 误判形态）")
	}
	summaryUserOrigin := formatSummaryMessageCovered(SummaryKindFull, "d", 5)
	summaryUserOrigin.Origin = provider.MessageOriginUser
	if canonicalSummaryIdentity(summaryUserOrigin) {
		t.Fatal("summary text alone must not satisfy the identity judge（单前缀失守形态 tl2130 族）")
	}
	if !canonicalSummaryIdentity(formatSummaryMessageCovered(SummaryKindFull, "d", 5)) {
		t.Fatal("Origin==host AND 摘要身份 must satisfy the judge")
	}
}
