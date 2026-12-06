package session

// session_ai_title.go — 包143 manage 簇二刷 M3a：AI 会话标题转写/预览纯段（迁自根
// session_ai_title.go；分层归属=域服务）。AIRenameSession 等 a.mu 下取控制器的编排半
// 留根（desktop/session_ai_title.go），经 manage_shims.go 同名垫片消费本件。
// 注释随符号走，原文零改动。

import (
	"strings"

	"reasonix/internal/sessioncatalog"
)

const (
	AITitleMaxTurns     = 3
	AITitleMaxTurnRunes = 500
)

func SessionTitleTranscript(users []string) string {
	parts := make([]string, 0, AITitleMaxTurns)
	for _, user := range users {
		if len(parts) >= AITitleMaxTurns {
			break
		}
		user = strings.TrimSpace(user)
		if runes := []rune(user); len(runes) > AITitleMaxTurnRunes {
			user = string(runes[:AITitleMaxTurnRunes])
		}
		if user != "" {
			parts = append(parts, user)
		}
	}
	return strings.Join(parts, "\n\n")
}

func TopicSessionPreview(sessions []sessioncatalog.SessionRecord, path string) string {
	// 任务 928：path 的 key 是循环不变量——原实现在循环内每次迭代都重新
	// canonicalize，1440 条记录的主题一次渲染多付 1440 次 canonical 调用
	// （每次都进 save-lock-key 漏斗）。提到循环外，每主题只算一次。
	want := callSessionRuntimeKey(path)
	if want == "" {
		return ""
	}
	for _, session := range sessions {
		if callSessionRuntimeKey(session.Path) == want {
			return strings.TrimSpace(session.Preview)
		}
	}
	return ""
}
