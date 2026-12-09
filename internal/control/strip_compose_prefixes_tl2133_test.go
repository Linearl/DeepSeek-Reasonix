package control

import (
	"testing"
)

// tl2133：历史落盘形态经 display fallback 链（StripComposePrefixes →
// agent.StripTransientUserBlocks）必须还原用户原文。红证=注册表漏
// decision-patterns 时输出以注入块正文开头（用户截图的 UI 可见形态）。
// fixture 逐字节镜像 tl2136 前消息尾注入器
// （desktop/decision_patterns_inject.go@5fa605839d~1 decisionPatternsBlockBody）。
func TestStripComposePrefixesTakesRetiredDecisionPatternsTurn(t *testing.T) {
	const userText = "帮我看看这个报错"
	histForm := "<decision-patterns>\n" +
		"以下是本工作区沉淀的决策模式（用户确认过的决策边界），处理本条消息时参考遵守；若与本条消息的明确指示冲突，以用户本条消息为准。\n\n" +
		"## DP-0001（2026-11-17 固化）\n- 场景：s\n- 决策：d\n" +
		"</decision-patterns>\n\n---\n\n用户消息：\n" +
		userText
	if got := StripComposePrefixes(histForm); got != userText {
		t.Fatalf("StripComposePrefixes left injection residue: got %q, want %q", got, userText)
	}
}
