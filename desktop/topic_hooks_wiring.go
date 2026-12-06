package main

// topic_hooks_wiring.go — tl2013 分包 F1 批波1 随件：topic 域服务宿主回调装配点。
//
// 分层归属=装配（D14 允许的两类之一；G 批壳收拢时并入 app.go 装配段）。
// nil 语义：包内裸测试未装配=无宿主降级（tl2010e sink-hook / tl2011 session_hooks
// 先例）；main 包（生产与包级测试）经本 init 恒装，行为与迁移前逐字一致。

import "reasonix/desktop/internal/desktop/topic"

func init() {
	topic.SetHostHooks(topic.HostHooks{
		LoadProjectsFile:         loadProjectsFile,
		UpdateProjectsFile:       updateProjectsFile,
		NormalizeProjectRoot:     normalizeProjectRoot,
		SameProjectRoot:          sameProjectRoot,
		ProjectIndexByRoot:       projectIndexByRoot,
		ProjectRootExists:        projectRootExists,
		IsDefaultTopicTitle:      isDefaultTopicTitle,
		CompleteTopicOrder:       completeTopicOrder,
		GroupsWithoutTopic:       groupsWithoutTopic,
		UnregisteredProjectError: unregisteredProjectError,
		DesktopSessionDir:        desktopSessionDir,
		GlobalWorkspaceRoot:      globalWorkspaceRoot,
		TopicTitleFromText:       topicTitleFromText,
	})
}
