package session

import (
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
)

// session_info_pure.go — collab 分组标题判定纯函数（tl2011 波C3' 迁移自根
// session_info_collab.go；分层归属=域服务）。4 个 App 绑定方法（③绑定方法类）
// 留根（版本链/采纳编排=宿主面）。
// SessionGroupTitleForTopic returns the title of the first group containing
// topicID, or "" — the same first-match rule the sidebar uses (normalizeGroups
// already dedups a topic across groups at write time).
func SessionGroupTitleForTopic(groups []tabcore.DesktopGroup, topicID string) string {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return ""
	}
	for _, group := range groups {
		if group.Title == "" {
			continue
		}
		for _, id := range group.TopicIDs {
			if id == topicID {
				return group.Title
			}
		}
	}
	return ""
}
