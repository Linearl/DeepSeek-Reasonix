package session

// session_catalog_topic_order.go — 包144 tl2077 ①catalog 簇 C3 随件：排序谓词与
// 游标编码四件 + 项目索引定位（迁自根 session_catalog_topic_order.go 与 tabs.go
// 的 projectIndexByRoot；分层归属=域服务）。包143 交付 §2 预告的「与 C3 装配函数
// 成对」件：manualTopicOrderFor 原 inline 读 projects 文件，随迁改参数注入
// （f 由根侧包装现读传入）。

import (
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/sessioncatalog"
)

// ProjectIndexByRoot reports the index of the project whose root matches, or
// -1 (迁自根 tabs.go projectIndexByRoot；根侧经单行委托垫片续用).
func ProjectIndexByRoot(projects []tabcore.DesktopProject, root string) int {
	root = NormalizeProjectRoot(root)
	if root == "" {
		return -1
	}
	for i, project := range projects {
		if SameProjectRoot(project.Root, root) {
			return i
		}
	}
	return -1
}

func ProjectTopicLess(left, right tabcore.ProjectNode, sortMode string, manualOrder bool) bool {
	if left.Pinned != right.Pinned {
		return left.Pinned
	}
	if manualOrder {
		leftRank, rightRank := left.SortOrder, right.SortOrder
		if leftRank < 0 {
			leftRank = int(^uint(0) >> 1)
		}
		if rightRank < 0 {
			rightRank = int(^uint(0) >> 1)
		}
		if leftRank != rightRank {
			return leftRank < rightRank
		}
	}
	leftActivity := ProjectTopicSortValue(left.CreatedAt, left.LastActivityAt, sortMode)
	rightActivity := ProjectTopicSortValue(right.CreatedAt, right.LastActivityAt, sortMode)
	if leftActivity != rightActivity {
		return leftActivity > rightActivity
	}
	return left.TopicID < right.TopicID
}

func ManualTopicOrderFor(f tabcore.DesktopProjectFile, scope, workspaceRoot string) bool {
	if strings.TrimSpace(scope) != "project" {
		return f.GlobalManualTopicOrder
	}
	if index := ProjectIndexByRoot(f.Projects, workspaceRoot); index >= 0 {
		return f.Projects[index].ManualTopicOrder
	}
	return false
}

func EncodeProjectTopicCursor(topic sessioncatalog.TopicRecord, sortMode string, manualOrder bool) string {
	pinned := 0
	if topic.Pinned {
		pinned = 1
	}
	activity := ProjectTopicSortValue(topic.CreatedAt, topic.LastActivityAt, sortMode)
	if manualOrder {
		return sessioncatalog.EncodeOrderedTopicCursor(pinned, topic.SortOrder, activity, topic.TopicID)
	}
	return sessioncatalog.EncodeTopicCursor(pinned, activity, topic.TopicID)
}

func EncodeProjectNodeCursor(topic tabcore.ProjectNode, sortMode string, manualOrder bool) string {
	pinned := 0
	if topic.Pinned {
		pinned = 1
	}
	activity := ProjectTopicSortValue(topic.CreatedAt, topic.LastActivityAt, sortMode)
	if manualOrder {
		return sessioncatalog.EncodeOrderedTopicCursor(pinned, topic.SortOrder, activity, topic.TopicID)
	}
	return sessioncatalog.EncodeTopicCursor(pinned, activity, topic.TopicID)
}
