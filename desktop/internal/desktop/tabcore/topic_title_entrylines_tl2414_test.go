package tabcore

// tl2414 标题消费点集成 + 破坏即红锚：取材链移除 StripNumberedReference
// EntryLines 调用 → 本用例变红（标题取材混入条目行）。形态=tl2409 批A
// 发送组装经引用块剥离后的实况取材输入（A30 条目行逐字保留）。

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

func TestTopicTitleUserTurnsFromSessionExcludesEntryLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	s := agent.NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "第一轮普通提问"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "回答"})
	s.Add(provider.Message{Role: provider.RoleUser, Content:
		"{1} [会话指针] 会话「联网调研1」（contact_id: sc_1; topic_id: topic_1）——如需内容请自行用 session_hub 的 tail 动作读取。\n" +
			"{2} 项目 Global 的分组「1.常用」\n" +
			"\n" +
			"关于压缩问题，你可以去找一下 {1}，另外 {2} 里也有相关讨论。再回看 {1}。"})
	if err := s.SaveSnapshot(path); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}

	users := TopicTitleUserTurnsFromSession(path)
	if len(users) != 2 {
		t.Fatalf("user turns = %d (%q), want 2", len(users), users)
	}
	for i, u := range users {
		if strings.Contains(u, "会话指针") || strings.Contains(u, "会话「联网调研1」") || strings.Contains(u, "分组「1.常用」") {
			t.Fatalf("user turn %d mixed numbered entry line text into the title basis: %q", i, u)
		}
	}
	if users[0] != "第一轮普通提问" {
		t.Fatalf("first turn = %q, want verbatim prompt", users[0])
	}
	// A30 对偶：含 {N} 的正文句逐字进入取材（排除逻辑不误伤正文）。
	if !strings.Contains(users[1], "关于压缩问题，你可以去找一下 {1}") || !strings.Contains(users[1], "{2}") {
		t.Fatalf("body {N} placeholders must stay verbatim in the title basis: %q", users[1])
	}
}
