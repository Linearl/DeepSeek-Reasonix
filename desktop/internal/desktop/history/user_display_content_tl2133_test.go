package history

import (
	"testing"

	"reasonix/internal/provider"
)

// tl2133：历史会话 UI 显示路径（UserDisplayContent 的 StripComposePrefixes
// fallback 腿）必须剥掉 tl2136 前消息尾注入器落盘的 decision-patterns 块
// ——含 "\n\n---\n\n用户消息：" 接缝（接缝在标签外，注册表专属正则连缝消费）。
// 无 display sidecar 的旧会话走本 fallback 腿，剥离按渲染时做，历史自动干净。
func TestUserDisplayContentStripsRetiredDecisionPatternsTurn(t *testing.T) {
	const userText = "帮我看看这个报错"
	histForm := "<decision-patterns>\n" +
		"以下是本工作区沉淀的决策模式（用户确认过的决策边界），处理本条消息时参考遵守；若与本条消息的明确指示冲突，以用户本条消息为准。\n\n" +
		"## DP-0001（2026-11-17 固化）\n- 场景：s\n- 决策：d\n" +
		"</decision-patterns>\n\n---\n\n用户消息：\n" +
		userText
	msg := provider.Message{Role: provider.RoleUser, Content: histForm}
	if got := ReplayUserContent(msg.Content); got != userText {
		t.Fatalf("ReplayUserContent left injection residue: got %q, want %q", got, userText)
	}
	if got := UserDisplayContent(msg, func(string) string { return "" }); got != userText {
		t.Fatalf("UserDisplayContent left injection residue: got %q, want %q", got, userText)
	}
}
