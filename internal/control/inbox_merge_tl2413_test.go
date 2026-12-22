package control

// tl2413（批 B）A28 后端面：后端自动合并（same_sender / all 档）的合并稿
// 必须按来源分段保留各段原文（R4：「开启时按既有来源分段保留文本，编号只在
// 原段有效、不跨段生成卡片」）。
//
// 语义对齐：合并稿整体以 `[合并消息 ×N]` 头开始（非编号行），每段=段头+段体
// ——前端重开识别（parseSubmitHeadRefBlock）只认提交稿**开头**的连续编号行、
// 到首个空行即停，合并稿头不是编号行 ⇒ 永不跨段认号、不跨段生成卡片。本测
// 试钉住这一形态契约：段体里的编号引用行逐字保留（破坏即红：合并丢段内引用
// 行 → 红；合并稿头部变成编号行 → 红）。

import (
	"strings"
	"testing"
	"time"

	"reasonix/internal/sessioninbox"
)

func tl2413PointerLine(title, contact, topic string) string {
	return "{1} [会话指针] 会话「" + title + "」（contact_id: " + contact + "；topic_id: " + topic + "）——如需内容请自行用 session_hub 的 tail 动作读取。"
}

// 破坏即红对偶：合并稿若把各段的编号引用行丢掉/改写（跨段重编号、剥引用
// 前缀），本测试立即红。
func TestMergeInboxEnvelopeSegmentsKeepNumberedRefs(t *testing.T) {
	atA := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	metas := []sessioninbox.InboxItemMeta{
		{ID: "a1b2c3d4-0000-4000-8000-000000000001", Source: "desktop", CreatedAt: atA},
		{ID: "a1b2c3d4-0000-4000-8000-000000000002", Source: "desktop", CreatedAt: atA.Add(time.Minute)},
	}
	segA := tl2413PointerLine("会话甲", "sc_aaa", "topic_aaa") + "\n\n对照 {1} 检查一下。"
	segB := tl2413PointerLine("会话乙", "sc_bbb", "topic_bbb") + "\n\n看 {1} 里的结论。"
	envelopes := []sessioninbox.PromptEnvelope{{SubmitText: segA}, {SubmitText: segB}}

	merged := mergeInboxEnvelope(metas, envelopes, CollabInboxMergeAll)
	body := merged.SubmitText
	if body == "" {
		t.Fatal("merged envelope SubmitText is empty")
	}

	// 1. 两段的编号引用行都逐字保留（编号只在原段有效）。
	if !strings.Contains(body, tl2413PointerLine("会话甲", "sc_aaa", "topic_aaa")) {
		t.Fatalf("红（A28）：第一段的编号引用行未逐字保留\nmerged=%s", body)
	}
	if !strings.Contains(body, tl2413PointerLine("会话乙", "sc_bbb", "topic_bbb")) {
		t.Fatalf("红（A28）：第二段的编号引用行未逐字保留\nmerged=%s", body)
	}

	// 2. 两段正文逐字保留。
	if !strings.Contains(body, "对照 {1} 检查一下。") || !strings.Contains(body, "看 {1} 里的结论。") {
		t.Fatalf("红（A28）：段正文未保留\nmerged=%s", body)
	}

	// 3. 合并稿头部不是编号行（形态契约：前端头部解析到空行停 ⇒ 不跨段认号）。
	firstLine := body
	if idx := strings.IndexByte(body, '\n'); idx >= 0 {
		firstLine = body[:idx]
	}
	if strings.HasPrefix(firstLine, "{") && !strings.HasPrefix(firstLine, "[合并消息") {
		t.Fatalf("红（形态契约）：合并稿头部变成编号行，前端头部解析会跨段认号\nfirstLine=%q", firstLine)
	}
	if !strings.HasPrefix(firstLine, "[合并消息") {
		t.Fatalf("合并稿头部形态漂移（期望 [合并消息 ×N]）\nfirstLine=%q", firstLine)
	}

	// 4. DisplayText/RawText 同体（合并稿兼作显示稿，现状语义）。
	if merged.DisplayText != body || merged.RawText != body {
		t.Fatalf("红（A28）：合并稿三文本面不一致\nsubmit=%q\ndisplay=%q\nraw=%q", merged.SubmitText, merged.DisplayText, merged.RawText)
	}
}

// off 档各自投递：mergeInboxEnvelope 不参与（由调度层 maybeMergeInboxDispatch
// 直接跳过）；此处钉 off 语义对应的分组输入形态——单封 envelope 合并结果
// 不产生跨段头部（不吞正文）。
func TestMergeInboxEnvelopeSingleSegmentStaysVerbatim(t *testing.T) {
	atA := time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	metas := []sessioninbox.InboxItemMeta{
		{ID: "a1b2c3d4-0000-4000-8000-000000000003", Source: "desktop", CreatedAt: atA},
	}
	seg := tl2413PointerLine("会话丙", "sc_ccc", "topic_ccc") + "\n\n只有一条。"
	merged := mergeInboxEnvelope(metas, []sessioninbox.PromptEnvelope{{SubmitText: seg}}, CollabInboxMergeAll)
	if !strings.Contains(merged.SubmitText, "只有一条。") || !strings.Contains(merged.SubmitText, tl2413PointerLine("会话丙", "sc_ccc", "topic_ccc")) {
		t.Fatalf("红（A28）：单段合并丢内容\nmerged=%s", merged.SubmitText)
	}
}
